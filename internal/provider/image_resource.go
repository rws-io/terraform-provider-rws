package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &imageResource{}
	_ resource.ResourceWithImportState = &imageResource{}
	_ resource.ResourceWithModifyPlan  = &imageResource{}
)

// imageResource is an image that the tenant saves of one of its VMs. Making one shuts the VM down, so nothing makes one
// anew that need not be.
type imageResource struct{ *session }

type ownImageModel struct {
	Name      types.String `tfsdk:"name"`
	VM        types.String `tfsdk:"vm"` // null for an imported one: RWS does not say it
	Disk      types.String `tfsdk:"disk"`
	Size      types.Int64  `tfsdk:"size"`
	CreatedAt types.String `tfsdk:"created_at"`
}

func (m *ownImageModel) read(i *client.Image) {
	m.Disk, m.Size, m.CreatedAt = types.StringPointerValue(i.Disk), types.Int64PointerValue(i.Size), types.StringPointerValue(i.CreatedAt)
}

func (r *imageResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "rws_image"
}

func (r *imageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	known := []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An image of the tenant's own: the disk of one of its VMs, saved to make other VMs from.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Its name, its own among the tenant's and the site's images: up to 40 lower-case letters, digits and " +
					"dashes. Another name saves the VM anew, and removes this image.",
				Validators:    []validator.String{imageNameValidator()},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"vm": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The name of the VM it is saved of: `rws_vm.builder.name`. **The VM is shut down for it and started " +
					"again.** Another name saves that VM, and removes this image.",
				Validators:    []validator.String{nameValidator()},
				PlanModifiers: []planmodifier.String{savedOfModifier{}},
			},
			"disk": schema.StringAttribute{Computed: true, PlanModifiers: known,
				MarkdownDescription: "The disk of the VM it was saved of, such as `10G`: the least that a VM made from it can have."},
			"size": schema.Int64Attribute{Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseNonNullStateForUnknown()},
				MarkdownDescription: "How many bytes it takes up where it is kept."},
			"created_at": schema.StringAttribute{Computed: true, PlanModifiers: known, MarkdownDescription: "When it was saved."},
		},
	}
}

func (r *imageResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.session = sessionOf(req.ProviderData, &resp.Diagnostics)
}

// savedOfModifier replaces the image for another VM. An imported one's is not known, and what is first written is
// believed: to save a VM again for it would shut that down and lose the image.
type savedOfModifier struct{}

const savedOfRule = "Another VM makes another image. What is first written for an imported image is noted, and makes none."

func (savedOfModifier) Description(context.Context) string         { return savedOfRule }
func (savedOfModifier) MarkdownDescription(context.Context) string { return savedOfRule }

func (savedOfModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.State.Raw.IsNull() && !req.Plan.Raw.IsNull() {
		resp.RequiresReplace = !req.StateValue.IsNull() && !req.PlanValue.Equal(req.StateValue)
	}
}

// ModifyPlan says before an apply what it does to the VM.
func (r *imageResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan, state ownImageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if !req.State.Raw.IsNull() && plan.Name.Equal(state.Name) {
		if state.VM.IsNull() {
			resp.Diagnostics.AddAttributeWarning(path.Root("vm"), "The VM of an imported image is not checked",
				"RWS does not say which VM the image "+state.Name.ValueString()+" was saved of. This one is noted in the state, and nothing is saved.")
		}
		if state.VM.IsNull() || plan.VM.Equal(state.VM) {
			return
		}
	}
	if !has(plan.VM) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	vm, err := r.VM(ctx, plan.VM.ValueString())
	if err != nil {
		return // it may be made by the same apply, and the apply says what is wrong
	}
	// With a VM to ask it of, RWS knows whether the site keeps images
	if ok, err := r.HasFeature(ctx, client.FeatureImages); err == nil && !ok {
		resp.Diagnostics.AddWarning("This site may keep no images of its tenants' VMs", "RWS does not say that it does. If so, the apply "+
			"fails and shuts nothing down. The data source rws_tenant lists what a site has, in features.")
	}
	if vm.Power == powerRunning {
		resp.Diagnostics.AddAttributeWarning(path.Root("vm"), "The VM "+vm.Name+" is shut down to be saved",
			"It is off for about ten seconds while its disk is copied, and then starts again. All that programs keep in files goes into "+
				"the image, their secrets too; logins, ssh keys and logs do not.")
	}
}

func (r *imageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m ownImageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name, vm, key := m.Name.ValueString(), m.VM.ValueString(), client.NewIdempotencyKey()
	begun := m
	begun.read(&client.Image{})
	var ch *client.Change
	r.create(ctx, making{
		kind: "image", typ: "rws_image", name: name, unsure: true, limit: savingTimeout, keeps: true,
		ask: func(ctx context.Context) (_ *client.Change, err error) {
			ch, err = r.CreateImage(ctx, name, vm, key)
			return ch, err
		},
		begun: &begun,
		read: func(ctx context.Context) (any, error) {
			i, err := r.Image(ctx, name)
			if err != nil {
				return nil, err
			}
			made := m
			made.read(i)
			return &made, nil
		},
	}, resp)
	slow(vm, ch, &resp.Diagnostics)
}

func (r *imageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m ownImageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	if i := look(ctx, r.session, "The image "+name, req, resp, func(ctx context.Context) (*client.Image, error) {
		return r.Image(ctx, name)
	}); i != nil {
		m.read(i)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

// Update notes the VM of an imported image: nothing else of one changes in place.
func (r *imageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var vm types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("vm"), &vm)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vm"), vm)...)
}

func (r *imageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m ownImageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	r.remove(ctx, deleteTimeout, "The image "+name, req.Private, r.sure(
		func(ctx context.Context) (*client.Change, error) { return r.DeleteImage(ctx, name) },
		func(ctx context.Context) error { _, err := r.Image(ctx, name); return err },
	), &resp.Diagnostics)
}

func (r *imageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

// sure is a removal that an unconfirmed answer leaves open: whether it is done is seen at the thing.
func (s *session) sure(ask func(context.Context) (*client.Change, error), get func(context.Context) error) func(context.Context) (*client.Change, error) {
	return func(ctx context.Context) (*client.Change, error) {
		ch, err := ask(ctx)
		if err != nil {
			return nil, err
		}
		if err = s.Wait(ctx, ch); !client.HasCode(err, client.CodeUnconfirmed) {
			return nil, err
		}
		if client.HasCode(get(ctx), client.CodeNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("RWS could not confirm it, and it may be there still. Destroy it again: %s", err)
	}
}
