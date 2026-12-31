package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &addressResource{}
	_ resource.ResourceWithImportState = &addressResource{}
	_ resource.ResourceWithModifyPlan  = &addressResource{}
)

// addressResource is a static public address. Which VM has it is said at the VM, so that a VM made anew has it again
// in the same apply; what the address says of its VM would be old as soon as the VM is made after it.
type addressResource struct{ *session }

type addressModel struct {
	Name    types.String `tfsdk:"name"`
	Address types.String `tfsdk:"address"`
}

func (r *addressResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "rws_public_address"
}

func (r *addressResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A static public address: the tenant's until it is destroyed, whatever VM it is on.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Its name, its own among the tenant's addresses: up to 20 lower-case letters, digits and dashes. " +
					"Another name takes another address, and gives this one back.",
				Validators:    []validator.String{nameValidator()},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"address": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The IPv4 address. It never changes.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
			},
		},
	}
}

func (r *addressResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.session = sessionOf(req.ProviderData, &resp.Diagnostics)
}

func (r *addressResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() {
		r.needs(ctx, client.FeaturePublicAddresses, false, &resp.Diagnostics)
	}
}

func (r *addressResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m addressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	r.needs(ctx, client.FeaturePublicAddresses, true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	name, key := m.Name.ValueString(), client.NewIdempotencyKey()
	r.create(ctx, making{
		kind: "public address", typ: "rws_public_address", name: name,
		ask:   func(ctx context.Context) (*client.Change, error) { return r.CreatePublicAddress(ctx, name, key) },
		begun: &addressModel{Name: m.Name},
		read: func(ctx context.Context) (any, error) {
			a, err := r.PublicAddress(ctx, name)
			return &addressModel{Name: m.Name, Address: types.StringValue(a.Address)}, err
		},
	}, resp)
}

func (r *addressResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m addressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	if a := look(ctx, r.session, "The public address "+name, req, resp, func(ctx context.Context) (*client.PublicAddress, error) {
		return r.PublicAddress(ctx, name)
	}); a != nil {
		m.Address = types.StringValue(a.Address)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

// Update is never planned: another name makes another address.
func (r *addressResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m addressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *addressResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m addressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	r.remove(ctx, deleteTimeout, "The public address "+name, req.Private, func(ctx context.Context) (*client.Change, error) {
		return r.DeletePublicAddress(ctx, name)
	}, &resp.Diagnostics)
}

func (r *addressResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}
