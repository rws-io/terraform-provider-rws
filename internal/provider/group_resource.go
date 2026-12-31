package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	_ resource.ResourceWithConfigure   = &groupResource{}
	_ resource.ResourceWithImportState = &groupResource{}
	_ resource.ResourceWithModifyPlan  = &groupResource{}
)

type groupResource struct{ *session }

type groupModel struct {
	Name  types.String `tfsdk:"name"`
	Rules types.Set    `tfsdk:"rules"` // of ruleModel
}

type ruleModel struct {
	Protocol types.String `tfsdk:"protocol"`
	Port     types.String `tfsdk:"port"`
	From     types.String `tfsdk:"from"`
}

var ruleType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"protocol": types.StringType, "port": types.StringType, "from": types.StringType,
}}

func rulesOf(rules []client.Rule) []ruleModel {
	all := make([]ruleModel, 0, len(rules)) // null is not the same as none
	for _, r := range rules {
		all = append(all, ruleModel{types.StringValue(r.Protocol), types.StringPointerValue(r.Port), types.StringValue(r.From)})
	}
	return all
}

func (m groupModel) rules(ctx context.Context, diags *diag.Diagnostics) []client.Rule {
	var rules []ruleModel
	diags.Append(m.Rules.ElementsAs(ctx, &rules, false)...)
	all := make([]client.Rule, 0, len(rules))
	for _, r := range rules {
		all = append(all, client.Rule{Protocol: r.Protocol.ValueString(), Port: r.Port.ValueStringPointer(), From: r.From.ValueString()})
	}
	return all
}

func (m *groupModel) read(ctx context.Context, g *client.SecurityGroup) diag.Diagnostics {
	rules, diags := types.SetValueFrom(ctx, ruleType, rulesOf(g.Rules))
	m.Rules = rules
	return diags
}

func (r *groupResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "rws_security_group"
}

func (r *groupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A security group: what may come in from outside to the VMs that have it.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Its name, its own among the tenant's groups: up to 20 lower-case letters, digits and dashes. " +
					"Another name makes another group.",
				Validators:    []validator.String{nameValidator()},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"rules": schema.SetNestedAttribute{
				Required: true,
				MarkdownDescription: "What comes in, up to 50 rules, in any order; `[]` lets nothing in. Changed in place, " +
					"at once for every VM that has the group.",
				Validators: []validator.Set{setvalidator.SizeAtMost(50)},
				NestedObject: schema.NestedAttributeObject{
					Validators: []validator.Object{ruleValidator{}},
					Attributes: map[string]schema.Attribute{
						"protocol": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "`tcp`, `udp` or `icmp` (ping).",
							Validators:          []validator.String{stringvalidator.OneOf("tcp", "udp", "icmp")},
						},
						"port": schema.StringAttribute{
							Optional: true,
							MarkdownDescription: "The VM's port, such as `443`, or a range, such as `8000-8100`; all are `1-65535`. " +
								"Needed for `tcp` and `udp`, and left out for `icmp`.",
						},
						"from": schema.StringAttribute{
							Required: true,
							MarkdownDescription: "The IPv4 network it may come from, such as `203.0.113.0/24`. One address is " +
								"`203.0.113.7/32`, anywhere is `0.0.0.0/0`.",
							Validators: []validator.String{networkValidator{}},
						},
					},
				},
			},
		},
	}
}

func (r *groupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.session = sessionOf(req.ProviderData, &resp.Diagnostics)
}

func (r *groupResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() {
		r.needs(ctx, client.FeatureSecurityGroups, false, &resp.Diagnostics)
	}
}

func (r *groupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m groupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	r.needs(ctx, client.FeatureSecurityGroups, true, &resp.Diagnostics)
	rules := m.rules(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	name, key := m.Name.ValueString(), client.NewIdempotencyKey()
	r.create(ctx, making{
		kind: "security group", typ: "rws_security_group", name: name,
		ask:   func(ctx context.Context) (*client.Change, error) { return r.CreateSecurityGroup(ctx, name, rules, key) },
		begun: &m,
		read: func(ctx context.Context) (any, error) {
			_, err := r.SecurityGroup(ctx, name)
			return &m, err // the plan's word; the next read says what differs
		},
	}, resp)
}

func (r *groupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m groupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	if g := look(ctx, r.session, "The security group "+name, req, resp, func(ctx context.Context) (*client.SecurityGroup, error) {
		return r.SecurityGroup(ctx, name)
	}); g != nil {
		resp.Diagnostics.Append(m.read(ctx, g)...)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *groupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m groupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	rules := m.rules(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	what := "The security group " + m.Name.ValueString()
	unlock, err := r.Lock(ctx)
	if err == nil {
		defer unlock()
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, updateTimeout)
		defer cancel()
		if _, err = r.settle(ctx, req.Private, true); err == nil {
			var ch *client.Change
			ch, err = r.UpdateSecurityGroup(ctx, m.Name.ValueString(), rules)
			err = r.follow(ctx, what, ch, err, &resp.Diagnostics)
		}
	}
	if err != nil {
		say(&resp.Diagnostics, what+" was not changed as asked", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *groupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m groupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	r.remove(ctx, deleteTimeout, "The security group "+name, req.Private, func(ctx context.Context) (*client.Change, error) {
		return r.DeleteSecurityGroup(ctx, name)
	}, &resp.Diagnostics)
}

func (r *groupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}
