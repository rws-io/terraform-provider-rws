package provider

import (
	"context"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

// A VM's public address and its security groups.

// given is what the files gave a VM at the last apply. Left out, the address and the groups stay as they are, since
// someone else may have set them; but a line that is taken out of the files takes back what it gave.
type given struct {
	Address string   `json:"address,omitempty"`
	Groups  []string `json:"groups,omitempty"`
}

func givenBy(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) (g given) {
	var m vmModel
	diags.Append(config.Get(ctx, &m)...)
	g.Address = m.PublicAddressName.ValueString()
	if all := groupNames(m.SecurityGroups); all != nil {
		g.Groups = *all
	}
	return g
}

const leftOutRule = "Left out, it stays as it is, but what the files gave before is taken back."

type addressNameModifier struct{}

func (addressNameModifier) Description(context.Context) string         { return leftOutRule }
func (addressNameModifier) MarkdownDescription(context.Context) string { return leftOutRule }

func (addressNameModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	resp.PlanValue = req.StateValue // null for a new VM
	if a := getPrivate[given](ctx, req.Private, privateGiven).Address; a != "" && a == req.StateValue.ValueString() {
		resp.PlanValue = types.StringNull()
	}
}

type groupsModifier struct{}

func (groupsModifier) Description(context.Context) string         { return leftOutRule }
func (groupsModifier) MarkdownDescription(context.Context) string { return leftOutRule }

func (groupsModifier) PlanModifySet(ctx context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	resp.PlanValue = req.StateValue
	had := groupNames(req.StateValue)
	if had == nil {
		return
	}
	g := getPrivate[given](ctx, req.Private, privateGiven).Groups
	resp.PlanValue = names(slices.DeleteFunc(*had, func(n string) bool { return slices.Contains(g, n) }))
}

type dynamicModifier struct{}

const dynamicRule = "Left out, it stays as it is."

func (dynamicModifier) Description(context.Context) string         { return dynamicRule }
func (dynamicModifier) MarkdownDescription(context.Context) string { return dynamicRule }

func (dynamicModifier) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if !req.Plan.Raw.IsNull() && !req.State.Raw.IsNull() && req.ConfigValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}

func names(all []string) types.Set {
	v := make([]attr.Value, 0, len(all))
	for _, n := range all {
		v = append(v, types.StringValue(n))
	}
	return types.SetValueMust(types.StringType, v)
}

// groupNames are those in a set; nil when it is null or not known.
func groupNames(s types.Set) *[]string {
	if !has(s) {
		return nil
	}
	all := []string{}
	for _, e := range s.Elements() {
		if n, ok := e.(types.String); ok && has(n) {
			all = append(all, n.ValueString())
		}
	}
	return &all
}

func said(b types.Bool) *bool {
	if !has(b) {
		return nil
	}
	return b.ValueBoolPointer()
}

// possible says what an apply would refuse of a VM's address and groups. With refuse it is an error: in an apply,
// and in a plan that would destroy a VM first. Else a plan only warns, see destroyAnyway.
func (r *vmResource) possible(ctx context.Context, plan vmModel, refuse bool, diags *diag.Diagnostics) {
	if plan.PublicAddressName.ValueString() != "" || plan.DynamicAddress.ValueBool() {
		r.needs(ctx, client.FeaturePublicAddresses, refuse, diags)
	}
	if all := groupNames(plan.SecurityGroups); all != nil && len(*all) > 0 {
		r.needs(ctx, client.FeatureSecurityGroups, refuse, diags)
	}
}

// alone warns of an address that the files put on two VMs. It is never refused: a VM that has it already is not
// looked at by an apply, so an apply cannot tell.
func (r *vmResource) alone(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) {
	var m vmModel
	diags.Append(config.Get(ctx, &m)...)
	if !has(m.PublicAddressName) || !has(m.Name) {
		return
	}
	address, vm := m.PublicAddressName.ValueString(), m.Name.ValueString()
	if other := r.give(address, vm); other != "" {
		diags.AddAttributeWarning(path.Root("public_address_name"), "One public address on two VMs",
			"The files put "+address+" on the VMs "+other+" and "+vm+". It is on one at a time, so each apply would move it.")
	}
}

// attach puts a static address on a VM. What the VM has now is asked, as it may have been given another one meanwhile.
func (r *vmResource) attach(ctx context.Context, address, vm string, diags *diag.Diagnostics) error {
	now, err := r.VM(ctx, vm)
	if err != nil {
		return err
	}
	if now.PublicAddressName != nil {
		had := *now.PublicAddressName
		if had == address {
			return nil
		}
		if err = r.detach(ctx, had, vm, diags); err != nil {
			return err
		}
	}
	ch, err := r.AttachPublicAddress(ctx, address, vm)
	return r.follow(ctx, "The public address "+address+" on the VM "+vm, ch, err, diags)
}

// detach takes a static address off a VM, if it is still on that one.
func (r *vmResource) detach(ctx context.Context, address, vm string, diags *diag.Diagnostics) error {
	ch, err := r.DetachPublicAddress(ctx, address, vm)
	err = r.follow(ctx, "The public address "+address+" off the VM "+vm, ch, err, diags)
	if client.HasCode(err, client.CodeNotFound) {
		return nil // it was given back
	}
	return err
}

// sayAddress is for an error of a VM's static address: the API's fields are that request's, not the VM's.
func sayAddress(diags *diag.Diagnostics, summary string, err error) {
	var d diag.Diagnostics
	say(&d, summary, err)
	diags.AddAttributeError(path.Root("public_address_name"), summary, d[0].Detail())
}

// slow warns of a VM that did not answer by the end of its change.
func slow(name string, ch *client.Change, diags *diag.Diagnostics) {
	if ch != nil && ch.Answers != nil && !*ch.Answers {
		diags.AddWarning("The VM "+name+" does not answer yet",
			"It is there as asked, but RWS waited two minutes and it did not answer. It may still be starting: "+
				"try ssh again in a while, or look at its terminal in the RWS console.")
	}
}

// noAddress warns of a VM that is to have a public address and has none yet.
func noAddress(vm *client.VM, diags *diag.Diagnostics) {
	wants := vm.PublicAddressName != nil || vm.DynamicAddress != nil && *vm.DynamicAddress
	if wants && vm.PublicAddress == nil && vm.Power == powerRunning {
		diags.AddWarning("The VM "+vm.Name+" has no public address yet",
			"It is to have one, and is given it by itself: a tenant's new network is connected by the operator first. "+
				"Plan again later to see it.")
	}
}
