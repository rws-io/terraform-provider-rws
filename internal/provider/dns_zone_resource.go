package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &zoneResource{}
	_ resource.ResourceWithImportState = &zoneResource{}
	_ resource.ResourceWithModifyPlan  = &zoneResource{}
)

// zoneResource is a DNS zone. How many records are in it is not in the state: it would differ at each plan.
type zoneResource struct{ *session }

type zoneModel struct {
	Name         types.String `tfsdk:"name"`
	ForceDestroy types.Bool   `tfsdk:"force_destroy"` // the provider's own: RWS does not know it
	Server       types.String `tfsdk:"server"`
	Nameservers  types.List   `tfsdk:"nameservers"`
}

func (m *zoneModel) read(ctx context.Context, z *client.DNSZone) diag.Diagnostics {
	m.ForceDestroy = types.BoolValue(m.ForceDestroy.ValueBool()) // an imported one's is null
	m.Server = types.StringValue(z.Server)
	servers, diags := types.ListValueFrom(ctx, types.StringType, append([]string{}, z.Nameservers...))
	m.Nameservers = servers
	return diags
}

func (r *zoneResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "rws_dns_zone"
}

func sameZoneName() planmodifier.String {
	return sameText{"Capitals and a dot at the end make no other domain.", sameZone}
}

func (r *zoneResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A DNS zone: a domain whose names the tenant gives out, in the site's network.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The domain: one that the operator gave the tenant, or a name in one. Another name makes another zone, " +
					"and removes this one.",
				Validators:    []validator.String{zoneNameValidator()},
				PlanModifiers: []planmodifier.String{sameZoneName(), stringplanmodifier.RequiresReplace()},
			},
			"force_destroy": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Whether destroying it also removes the records in it that these files do not have; `false` when left " +
					"out, and then a zone with such records is not destroyed. It counts once it is applied.",
			},
			"server": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
				MarkdownDescription: "The address of the DNS server that answers for it."},
			"nameservers": schema.ListAttribute{Computed: true, ElementType: types.StringType,
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseNonNullStateForUnknown()},
				MarkdownDescription: "The names of its DNS servers."},
		},
	}
}

func (r *zoneResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.session = sessionOf(req.ProviderData, &resp.Diagnostics)
}

func (r *zoneResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() {
		r.hasDNS(ctx, &resp.Diagnostics)
	}
}

// hasDNS warns in a plan that an apply would be refused, in RWS's own words: a site without DNS and a server that is
// down are not the same. The apply itself asks for the thing, and is told.
func (s *session) hasDNS(ctx context.Context, diags *diag.Diagnostics) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	ok, err := s.HasFeature(ctx, client.FeatureDNS)
	if err == nil && !ok {
		_, err = s.DNSZones(ctx)
	}
	if err != nil {
		diags.AddWarning("This site has no DNS now", "An apply will fail, if this is so still: "+err.Error())
	}
}

func (r *zoneResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m zoneModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name, key := bare(m.Name.ValueString()), client.NewIdempotencyKey()
	begun := m
	begun.Server, begun.Nameservers = types.StringNull(), types.ListNull(types.StringType)
	r.create(ctx, making{
		kind: "DNS zone", typ: "rws_dns_zone", name: name, unsure: true,
		ask:   func(ctx context.Context) (*client.Change, error) { return r.CreateDNSZone(ctx, name, key) },
		begun: &begun,
		read: func(ctx context.Context) (any, error) {
			z, err := r.DNSZone(ctx, name)
			if err != nil {
				return nil, err
			}
			made := m
			resp.Diagnostics.Append(made.read(ctx, z)...)
			return &made, nil
		},
	}, resp)
}

func (r *zoneResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m zoneModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := bare(m.Name.ValueString())
	if z := look(ctx, r.session, "The DNS zone "+name, req, resp, func(ctx context.Context) (*client.DNSZone, error) {
		return r.DNSZone(ctx, name)
	}); z != nil {
		resp.Diagnostics.Append(m.read(ctx, z)...)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

// Update notes force_destroy: nothing of a zone at RWS changes in place.
func (r *zoneResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var force types.Bool
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("force_destroy"), &force)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("force_destroy"), force)...)
}

func (r *zoneResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m zoneModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name, force := bare(m.Name.ValueString()), m.ForceDestroy.ValueBool()
	r.remove(ctx, deleteTimeout, "The DNS zone "+name, req.Private, r.sure(
		func(ctx context.Context) (*client.Change, error) { return r.DeleteDNSZone(ctx, name, force) },
		func(ctx context.Context) error { _, err := r.DNSZone(ctx, name); return err },
	), &resp.Diagnostics)
}

func (r *zoneResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), bare(req.ID))...)
}
