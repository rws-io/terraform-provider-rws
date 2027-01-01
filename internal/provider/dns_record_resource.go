package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = &recordResource{}
	_ resource.ResourceWithImportState    = &recordResource{}
	_ resource.ResourceWithModifyPlan     = &recordResource{}
	_ resource.ResourceWithValidateConfig = &recordResource{}
)

// recordResource is a DNS record: all the values of a name and a type.
type recordResource struct{ *session }

type recordModel struct {
	Zone   types.String `tfsdk:"zone"`
	Name   types.String `tfsdk:"name"`
	Type   types.String `tfsdk:"type"`
	TTL    types.Int64  `tfsdk:"ttl"`
	Values types.Set    `tfsdk:"values"`
	FQDN   types.String `tfsdk:"fqdn"`
}

// id is the zone, the name in it and the type, as RWS writes them.
func (m recordModel) id() (zone, name, typ string) {
	zone = bare(m.Zone.ValueString())
	return zone, nameIn(zone, m.Name.ValueString()), m.Type.ValueString()
}

func (m recordModel) what() string {
	zone, name, typ := m.id()
	return "The DNS record " + strings.Join([]string{zone, name, typ}, "/")
}

func (m recordModel) settings() client.DNSSettings {
	s := client.DNSSettings{TTL: m.TTL.ValueInt64()}
	if all := groupNames(m.Values); all != nil {
		s.Values = dnsValues(m.Type.ValueString(), *all)
	}
	return s
}

// read takes over what RWS says, and keeps how the files write the values where they are the same.
func (m *recordModel) read(r *client.DNSRecord) {
	m.TTL, m.FQDN = types.Int64Value(r.TTL), types.StringValue(r.FQDN)
	if m.Values.IsNull() || !slices.Equal(m.settings().Values, dnsValues(r.Type, r.Values)) {
		m.Values = names(r.Values)
	}
}

func sameRecord(r *client.DNSRecord, s client.DNSSettings) bool {
	return r.TTL == s.TTL && slices.Equal(dnsValues(r.Type, r.Values), s.Values)
}

func (r *recordResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "rws_dns_record"
}

func (r *recordResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A DNS record: what one name of a zone answers, for one type.",
		Attributes: map[string]schema.Attribute{
			"zone": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The zone it is in: `rws_dns_zone.main.name`. Another zone makes another record.",
				Validators:          []validator.String{zoneNameValidator()},
				PlanModifiers:       []planmodifier.String{sameZoneName(), stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Its name in the zone, such as `www`; `@` is the zone itself, and `*` every name that has no record of its " +
					"own. Another name makes another record.",
				Validators:    []validator.String{recordNameValidator()},
				PlanModifiers: []planmodifier.String{recordNameModifier{}, stringplanmodifier.RequiresReplace()},
			},
			"type": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "`A`, `AAAA`, `CNAME`, `MX`, `SRV` or `TXT`. Another type makes another record.",
				Validators:          []validator.String{stringvalidator.OneOf(dnsTypes...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"values": schema.SetAttribute{
				Required: true, ElementType: types.StringType,
				MarkdownDescription: "All that it answers, 1 to 20, in any order; how each is written is below. Changed in place.",
				Validators:          []validator.Set{setvalidator.SizeBetween(1, 20)},
				PlanModifiers:       []planmodifier.Set{valuesModifier{}},
			},
			"ttl": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(300),
				MarkdownDescription: "For how many seconds others may go on with an answer, 30 to 86400; 300 when left out. Changed in place.",
				Validators:          []validator.Int64{int64validator.Between(30, 86400)},
			},
			"fqdn": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
				MarkdownDescription: "Its full name, such as `www.acme.example.com`."},
		},
	}
}

// recordNameModifier: the full name is the name in the zone, as long as the zone is the same.
type recordNameModifier struct{}

const recordNameRule = "The name in the zone and the full name are the same record."

func (recordNameModifier) Description(context.Context) string         { return recordNameRule }
func (recordNameModifier) MarkdownDescription(context.Context) string { return recordNameRule }

func (recordNameModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !has(req.StateValue) || !has(req.PlanValue) {
		return
	}
	var was, zone types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("zone"), &was)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("zone"), &zone)...)
	if has(zone) && sameZone(was.ValueString(), zone.ValueString()) &&
		nameIn(zone.ValueString(), req.StateValue.ValueString()) == nameIn(zone.ValueString(), req.PlanValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

// valuesModifier: the same values written another way are no change.
type valuesModifier struct{}

const valuesRule = "The same values written in another way are no change."

func (valuesModifier) Description(context.Context) string         { return valuesRule }
func (valuesModifier) MarkdownDescription(context.Context) string { return valuesRule }

func (valuesModifier) PlanModifySet(ctx context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if !has(req.StateValue) || !whole(req.PlanValue) {
		return
	}
	var typ types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("type"), &typ)...)
	had, want := *groupNames(req.StateValue), *groupNames(req.PlanValue)
	if slices.Equal(dnsValues(typ.ValueString(), had), dnsValues(typ.ValueString(), want)) {
		resp.PlanValue = req.StateValue
	}
}

// whole says whether all of a set is known.
func whole(s types.Set) bool {
	all := groupNames(s)
	return all != nil && len(*all) == len(s.Elements())
}

func (r *recordResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.session = sessionOf(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig looks at the values, which are written as their type says.
func (r *recordResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m recordModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !has(m.Type) || !slices.Contains(dnsTypes, m.Type.ValueString()) {
		return
	}
	typ := m.Type.ValueString()
	if all := groupNames(m.Values); all != nil {
		for _, v := range *all {
			if _, err := dnsValue(typ, v); err != nil {
				resp.Diagnostics.AddAttributeError(path.Root("values"), "Not a value of the type "+typ, err.Error()+".")
			}
		}
	}
	if typ != "CNAME" {
		return
	}
	if whole(m.Values) && len(dnsValues(typ, *groupNames(m.Values))) > 1 {
		resp.Diagnostics.AddAttributeError(path.Root("values"), "A CNAME has one value", "It says that a name is another name's: one.")
	}
	if has(m.Name) && nameIn(m.Zone.ValueString(), m.Name.ValueString()) == "@" {
		resp.Diagnostics.AddAttributeError(path.Root("type"), "The zone itself cannot be a CNAME",
			"A CNAME is the only record of its name, and the zone itself has others. Write an A record with the address.")
	}
}

func (r *recordResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() {
		r.hasDNS(ctx, &resp.Diagnostics)
	}
}

func (r *recordResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m recordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	zone, name, typ := m.id()
	settings, key := m.settings(), client.NewIdempotencyKey()
	begun := m
	begun.FQDN = types.StringNull()
	r.create(ctx, making{
		kind: "DNS record", typ: "rws_dns_record", name: zone + "/" + name + "/" + typ, unsure: true,
		ask: func(ctx context.Context) (*client.Change, error) {
			ch, err := r.CreateDNSRecord(ctx, zone, name, typ, settings, key)
			if client.HasCode(err, client.CodeNotFound) {
				err = &client.Error{Code: client.CodeNotFound, Field: "zone", Message: "the tenant has no zone " + zone}
			}
			return ch, err
		},
		begun: &begun,
		read: func(ctx context.Context) (any, error) {
			d, err := r.DNSRecord(ctx, zone, name, typ)
			if err != nil {
				return nil, err
			}
			if !sameRecord(d, settings) {
				return nil, fmt.Errorf("the record is there, and not as asked")
			}
			made := m
			made.FQDN = types.StringValue(d.FQDN)
			return &made, nil
		},
	}, resp)
}

func (r *recordResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m recordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	zone, name, typ := m.id()
	if d := look(ctx, r.session, m.what(), req, resp, func(ctx context.Context) (*client.DNSRecord, error) {
		return r.DNSRecord(ctx, zone, name, typ)
	}); d != nil {
		m.read(d)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *recordResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m recordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	d, err := r.change(ctx, m, req.Private)
	if err != nil {
		say(&resp.Diagnostics, m.what()+" was not changed as asked", err)
		return
	}
	m.FQDN = types.StringValue(d.FQDN)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// change gives a record its settings. Whether an unconfirmed one is done is seen at the record.
func (r *recordResource) change(ctx context.Context, m recordModel, p privateGetter) (*client.DNSRecord, error) {
	zone, name, typ := m.id()
	settings := m.settings()
	unlock, err := r.Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	if _, err = r.settle(ctx, p, true); err != nil {
		return nil, err
	}
	ch, err := r.UpdateDNSRecord(ctx, zone, name, typ, settings)
	if err == nil && ch != nil {
		err = r.Wait(ctx, ch)
	}
	if err != nil && !client.HasCode(err, client.CodeUnconfirmed) {
		return nil, err
	}
	d, readErr := r.DNSRecord(ctx, zone, name, typ)
	switch {
	case readErr == nil && sameRecord(d, settings):
		return d, nil
	case err != nil:
		return nil, err
	case readErr != nil:
		return nil, readErr
	}
	return nil, fmt.Errorf("the change is done, and the record is not as asked. Plan again to see what it is now")
}

func (r *recordResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m recordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	zone, name, typ := m.id()
	r.remove(ctx, deleteTimeout, m.what(), req.Private, r.sure(
		func(ctx context.Context) (*client.Change, error) { return r.DeleteDNSRecord(ctx, zone, name, typ) },
		func(ctx context.Context) error { _, err := r.DNSRecord(ctx, zone, name, typ); return err },
	), &resp.Diagnostics)
}

func (r *recordResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := strings.Split(req.ID, "/")
	if len(p) != 3 || slices.Contains(p, "") {
		resp.Diagnostics.AddError("Not the id of a DNS record", fmt.Sprintf("Write <zone>/<name>/<type>, such as acme.example.com/www/A, not %q.", req.ID))
		return
	}
	for attribute, v := range map[string]string{"zone": bare(p[0]), "name": nameIn(p[0], p[1]), "type": strings.ToUpper(p[2])} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attribute), v)...)
	}
}
