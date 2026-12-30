package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
	"github.com/rws-io/terraform-provider-rws/internal/sizes"
)

const (
	createTimeout = 10 * time.Minute
	updateTimeout = 10 * time.Minute
	deleteTimeout = 10 * time.Minute

	powerRunning = "running"
	powerStopped = "stopped"
)

var (
	_ resource.ResourceWithConfigure   = &vmResource{}
	_ resource.ResourceWithImportState = &vmResource{}
	_ resource.ResourceWithModifyPlan  = &vmResource{}
)

type vmResource struct{ client *client.Client }

type vmModel struct {
	Name         types.String   `tfsdk:"name"`
	Image        types.String   `tfsdk:"image"`
	Cores        types.Int64    `tfsdk:"cores"`
	Memory       types.String   `tfsdk:"memory"`
	Disk         types.String   `tfsdk:"disk"`
	SSHPublicKey types.String   `tfsdk:"ssh_public_key"`
	Power        types.String   `tfsdk:"power"`
	Address      types.String   `tfsdk:"address"`
	User         types.String   `tfsdk:"user"`
	Node         types.String   `tfsdk:"node"`
	Status       types.String   `tfsdk:"status"`
	Timeouts     timeouts.Value `tfsdk:"timeouts"`
}

func (r *vmResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "rws_vm"
}

func (r *vmResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A virtual machine.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Its name, its own among the tenant's: up to 20 lower-case letters, digits and dashes. " +
					"Another name makes another VM.",
				Validators:    []validator.String{nameValidator()},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"image": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The image it is made from: `debian-13` for the newest one, or a name with its date. " +
					"Another image makes another VM. A newer image of the same name does not.",
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{imageModifier{}},
			},
			"cores": schema.Int64Attribute{
				Required:            true,
				MarkdownDescription: "How many cores. Changed in place, with a restart.",
				Validators:          []validator.Int64{int64validator.Between(1, 99999)},
			},
			"memory": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Its memory, such as `512M` or `2G`. Changed in place, with a restart.",
				Validators:          []validator.String{memoryValidator()},
				PlanModifiers:       []planmodifier.String{sameSize()},
			},
			"disk": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Its disk, such as `20G`. It grows in place and keeps its data. A smaller one is refused.",
				Validators:          []validator.String{diskValidator()},
				PlanModifiers:       []planmodifier.String{sameSize()},
			},
			"ssh_public_key": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "One public ssh key for this VM, beside the tenant's: the one line of a `.pub` file. " +
					"Another key makes another VM.",
				Validators:    []validator.String{publicKeyValidator{}},
				PlanModifiers: []planmodifier.String{sameKey(), stringplanmodifier.RequiresReplaceIf(keyReplaces, keyRule, keyRule)},
			},
			"power": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "`running` (the default) or `stopped`. Changed in place.",
				Default:             stringdefault.StaticString(powerRunning),
				Validators:          []validator.String{stringvalidator.OneOf(powerRunning, powerStopped)},
			},
			"address": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Its address in the tenant's network.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
			},
			"user": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Who logs in to it over ssh.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
			},
			"node": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The node it runs on.",
			},
			"status": schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "What it is now: `running`, `stopped`, `pending`, `removing` or `unknown`. " +
					"It is only read: `power` is what is asked for.",
			},
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{
				Create: true, Update: true, Delete: true,
				CreateDescription: "How long making it may take, such as `15m`. By default `10m`.",
				UpdateDescription: "How long a change of it may take. By default `10m`.",
				DeleteDescription: "How long removing it may take. By default `10m`.",
			}),
		},
	}
}

func (r *vmResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientOf(req.ProviderData, &resp.Diagnostics)
}

const keyRule = "Another key makes another VM, except that the key of an imported VM is taken as it is written."

// keyReplaces: the API does not say a VM's own key, so after an import the first one written is believed.
func keyReplaces(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() || !getPrivate[bool](ctx, req.Private, privateImported)
}

// imageModifier replaces the VM for another image, but not for another way to say its own.
type imageModifier struct{}

func (imageModifier) Description(context.Context) string {
	return "Another image makes another VM. The same image with or without its date does not."
}

func (m imageModifier) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

func (imageModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	switch {
	case req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.Equal(req.StateValue):
	case has(req.PlanValue) && dated(req.StateValue.ValueString(), req.PlanValue.ValueString()):
		// an imported VM has the dated name
		resp.PlanValue = req.StateValue
	default:
		resp.RequiresReplace = !has(req.PlanValue) || req.PlanValue.ValueString() != getPrivate[string](ctx, req.Private, privateImage)
	}
}

func (r *vmResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !replaces(ctx, req, plan, state) &&
		has(plan.Disk) && sizes.Less(plan.Disk.ValueString(), state.Disk.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("disk"), "A disk does not shrink",
			fmt.Sprintf("The VM %s has a disk of %s, and %s is smaller. Write %s or more. To have a smaller disk, "+
				"make a new VM: its data is lost.", state.Name.ValueString(), state.Disk.ValueString(), plan.Disk.ValueString(), state.Disk.ValueString()))
		return
	}
	if state.SSHPublicKey.IsNull() && has(plan.SSHPublicKey) && getPrivate[bool](ctx, req.Private, privateImported) {
		resp.Diagnostics.AddAttributeWarning(path.Root("ssh_public_key"), "The key of an imported VM is not checked",
			"The API does not say which key the VM "+state.Name.ValueString()+" was made with. This one is noted in the state "+
				"as its key, and not put on the VM.")
	}
	// The framework says "known after apply" for what is computed as soon as the files differ from the state,
	// be it only in how a size is written. Without a real change, all stays.
	if plan.sameSettings(state) {
		resp.Diagnostics.Append(resp.Plan.Set(ctx, &state)...)
	}
}

// replaces repeats the attributes' own rules: the framework does not say here what they decided.
func replaces(ctx context.Context, req resource.ModifyPlanRequest, plan, state vmModel) bool {
	if !plan.Name.Equal(state.Name) {
		return true
	}
	if !plan.Image.Equal(state.Image) && (!has(plan.Image) || plan.Image.ValueString() != getPrivate[string](ctx, req.Private, privateImage)) {
		return true
	}
	return !plan.SSHPublicKey.Equal(state.SSHPublicKey) &&
		(!state.SSHPublicKey.IsNull() || !getPrivate[bool](ctx, req.Private, privateImported))
}

func (m vmModel) sameSettings(o vmModel) bool {
	return m.Name.Equal(o.Name) && m.Image.Equal(o.Image) && m.Cores.Equal(o.Cores) && m.Memory.Equal(o.Memory) &&
		m.Disk.Equal(o.Disk) && m.SSHPublicKey.Equal(o.SSHPublicKey) && m.Power.Equal(o.Power) && m.Timeouts.Equal(o.Timeouts)
}

// read takes over what the API says, and keeps how the files write it where that means the same.
func (m *vmModel) read(vm *client.VM) {
	m.Name = types.StringValue(vm.Name)
	if !sameImage(vm.Image, m.Image.ValueString()) {
		m.Image = types.StringValue(vm.Image)
	}
	m.Cores = types.Int64Value(vm.Cores)
	if !sizes.Equal(vm.Memory, m.Memory.ValueString()) {
		m.Memory = types.StringValue(vm.Memory)
	}
	if !sizes.Equal(vm.Disk, m.Disk.ValueString()) {
		m.Disk = types.StringValue(vm.Disk)
	}
	m.Power = types.StringValue(vm.Power)
	m.live(vm)
}

// live takes over only what the files do not say.
func (m *vmModel) live(vm *client.VM) {
	m.Address = types.StringPointerValue(vm.Address)
	m.User = types.StringPointerValue(vm.User)
	m.Node = types.StringPointerValue(vm.Node)
	m.Status = types.StringValue(vm.Status)
}

func (r *vmResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	limit, diags := m.Timeouts.Create(ctx, createTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	summary := "The VM " + name + " was not made"
	unlock, err := r.client.Lock(ctx)
	if err != nil {
		say(&resp.Diagnostics, summary, err)
		return
	}
	defer unlock()
	asked := ctx
	ctx, cancel := context.WithTimeout(ctx, limit) // from here: the turns before are not this VM's time
	defer cancel()

	ch, err := r.client.CreateVM(ctx, client.NewVM{
		Name: name, Image: m.Image.ValueString(), Cores: m.Cores.ValueInt64(), Memory: m.Memory.ValueString(),
		Disk: m.Disk.ValueString(), SSHPublicKey: strings.TrimSpace(m.SSHPublicKey.ValueString()),
	}, client.NewIdempotencyKey())
	if err != nil {
		switch {
		case client.HasCode(err, client.CodeTaken):
			err = fmt.Errorf("%w\n\nIf it is the VM meant here, take it over: tofu import rws_vm.<label> %s", err, name)
		case client.MaybeDone(err):
			err = fmt.Errorf("%w\n\nIt may have been made all the same. If the next apply says the name is taken, "+
				"look at it in the RWS console and take it over with tofu import", err)
		}
		say(&resp.Diagnostics, summary, err)
		return
	}

	// It is accepted, so it is in the state from now on, whatever comes.
	m.live(&client.VM{Status: "pending"})
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateChange, ch.ID)...)

	err = r.client.Wait(ctx, ch)
	if errors.As(err, new(*client.ChangeError)) && client.HasCode(err, client.CodeTaken) {
		resp.State.RemoveResource(ctx) // the VM there is another's: kept in the state, it would be removed
		say(&resp.Diagnostics, summary, err)
		return
	}
	var vm *client.VM
	if err == nil || errors.As(err, new(*client.ChangeError)) {
		var readErr error
		vm, readErr = r.client.VM(ctx, name)
		if err != nil && client.HasCode(readErr, client.CodeNotFound) {
			resp.State.RemoveResource(ctx) // it failed and left nothing
			say(&resp.Diagnostics, summary, err)
			return
		}
		if err == nil {
			err = readErr
		}
	}
	if err == nil {
		m.live(vm)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
		resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateChange, "")...)
		resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateImage, vm.Image)...)
		if m.Power.ValueString() == powerStopped {
			vm, err = r.update(ctx, name, client.VMPatch{Power: powerStopped})
			if err == nil {
				m.live(vm)
				resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			}
		}
	}
	switch {
	case err == nil:
	case asked.Err() != nil:
		// An error here would have the next apply make the VM anew. It is known, and the next plan reads how it is.
		resp.Diagnostics.AddWarning("The VM "+name+" was still being made",
			"The apply was interrupted. RWS goes on with it, and it is in the state: plan again to see how it is.")
	case errors.Is(err, context.DeadlineExceeded):
		say(&resp.Diagnostics, "The VM "+name+" was not ready in "+limit.String(), fmt.Errorf(
			"%w\n\nRWS goes on with it. It is in the state, marked to be made anew. If it is well after all, keep it with tofu untaint", err))
	default:
		say(&resp.Diagnostics, "The VM "+name+" was not made as asked", err)
	}
}

// errNotOurs: the name was taken by another VM after the create was accepted. That VM is never touched.
var errNotOurs = errors.New("the VM of this name is not the one that was asked for here")

// settle looks at the create of an apply that stopped early, and with wait waits for its end. Until RWS has it
// written down, it says that the VM is not found, and a removal asked for then would leave the VM behind.
func (r *vmResource) settle(ctx context.Context, p privateGetter, wait bool) (running bool, err error) {
	id := getPrivate[client.ID](ctx, p, privateChange)
	if id == "" {
		return false, nil
	}
	ch, err := r.client.Change(ctx, id)
	if err == nil && ch.State == client.StateRunning && !wait {
		return true, nil
	}
	if err == nil {
		err = r.client.Wait(ctx, ch)
	}
	switch {
	case errors.As(err, new(*client.ChangeError)) && client.HasCode(err, client.CodeTaken):
		return false, errNotOurs
	case errors.As(err, new(*client.ChangeError)), client.HasCode(err, client.CodeNotFound):
		return false, nil // how it went is seen at the VM
	}
	return false, err
}

// update asks for a change and answers the VM after it.
func (r *vmResource) update(ctx context.Context, name string, p client.VMPatch) (*client.VM, error) {
	if p != (client.VMPatch{}) {
		ch, err := r.client.UpdateVM(ctx, name, p)
		if err == nil && ch != nil {
			err = r.client.Wait(ctx, ch)
		}
		if err != nil {
			return nil, err
		}
	}
	return r.client.VM(ctx, name)
}

func (r *vmResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	name := m.Name.ValueString()
	making, err := r.settle(ctx, req.Private, false)
	if errors.Is(err, errNotOurs) {
		resp.State.RemoveResource(ctx)
		return
	}
	var vm *client.VM
	if err == nil {
		vm, err = r.client.VM(ctx, name)
	}
	if client.HasCode(err, client.CodeNotFound) {
		if !making { // else it may not be there yet
			resp.State.RemoveResource(ctx)
		}
		return
	}
	if err != nil {
		say(&resp.Diagnostics, "The VM "+name+" cannot be read", err)
		return
	}
	m.read(vm)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateImage, vm.Image)...)
	if !making && getPrivate[client.ID](ctx, req.Private, privateChange) != "" {
		resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateChange, "")...)
	}
}

func (r *vmResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	limit, diags := plan.Timeouts.Update(ctx, updateTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()
	summary := "The VM " + name + " was not changed as asked"
	unlock, err := r.client.Lock(ctx)
	if err != nil {
		say(&resp.Diagnostics, summary, err)
		return
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	// on an error the old state stays, and the next plan reads what became of it
	var vm *client.VM
	if _, err = r.settle(ctx, req.Private, true); err == nil {
		vm, err = r.update(ctx, name, patch(plan, state))
	}
	if err != nil {
		say(&resp.Diagnostics, summary, err)
		return
	}
	address, user := plan.Address, plan.User
	plan.live(vm)
	// a plan's word is kept, even if they moved since: the next read says so
	if !address.IsUnknown() {
		plan.Address = address
	}
	if !user.IsUnknown() {
		plan.User = user
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateImage, vm.Image)...)
	if !plan.SSHPublicKey.Equal(state.SSHPublicKey) {
		resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateImported, false)...)
	}
}

func patch(plan, state vmModel) (p client.VMPatch) {
	if !plan.Cores.Equal(state.Cores) {
		p.Cores = plan.Cores.ValueInt64()
	}
	if !sizes.Equal(plan.Memory.ValueString(), state.Memory.ValueString()) {
		p.Memory = plan.Memory.ValueString()
	}
	if !sizes.Equal(plan.Disk.ValueString(), state.Disk.ValueString()) {
		p.Disk = plan.Disk.ValueString()
	}
	if !plan.Power.Equal(state.Power) {
		p.Power = plan.Power.ValueString()
	}
	return p
}

func (r *vmResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	limit, diags := m.Timeouts.Delete(ctx, deleteTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	unlock, err := r.client.Lock(ctx)
	if err == nil {
		defer unlock()
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
		if _, err = r.settle(ctx, req.Private, true); errors.Is(err, errNotOurs) {
			return // there is nothing of ours
		}
		if err == nil {
			var ch *client.Change
			if ch, err = r.client.DeleteVM(ctx, name); err == nil {
				err = r.client.Wait(ctx, ch)
			}
		}
	}
	if err != nil && !client.HasCode(err, client.CodeNotFound) {
		say(&resp.Diagnostics, "The VM "+name+" was not removed", err)
	}
}

func (r *vmResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
	resp.Diagnostics.Append(setPrivate(ctx, resp.Private, privateImported, true)...)
}
