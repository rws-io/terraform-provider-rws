package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

type tenantDataSource struct{ client *client.Client }

type tenantModel struct {
	Tenant  types.String  `tfsdk:"tenant"`
	Site    types.String  `tfsdk:"site"`
	Status  types.String  `tfsdk:"status"`
	Quota   []quotaModel  `tfsdk:"quota"`
	Network *networkModel `tfsdk:"network"`

	Features []types.String `tfsdk:"features"`
	Domains  []types.String `tfsdk:"domains"`
}

type quotaModel struct {
	Name  types.String `tfsdk:"name"`
	Used  types.String `tfsdk:"used"`
	Limit types.String `tfsdk:"limit"`
}

type networkModel struct {
	CIDR    types.String `tfsdk:"cidr"`
	Gateway types.String `tfsdk:"gateway"`
}

func (d *tenantDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = "rws_tenant"
}

func (d *tenantDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	text := func(s string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: s}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The tenant that the access key is of, with its quota, its network and what its site has.",
		Attributes: map[string]schema.Attribute{
			"tenant": text("The tenant's name."),
			"site":   text("The site the access key is for."),
			"status": text("The tenant's status."),
			"quota": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "What the tenant has and may have at this site.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":  text("What is counted, such as `cores` or `memory`."),
					"used":  text("How much is used, as a text: a number, or a size such as `2G`."),
					"limit": text("How much there may be, written the same way."),
				}},
			},
			"features": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "What the site has now: `public_addresses`, `security_groups`, `buckets`, `images` (it keeps tenants' own), `dns`.",
			},
			"domains": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "The domains that the operator gave the tenant: its DNS zones are these, or names in them.",
			},
			"network": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The tenant's network.",
				Attributes: map[string]schema.Attribute{
					"cidr":    text("Its range of addresses."),
					"gateway": text("The address of its router."),
				},
			},
		},
	}
}

func (d *tenantDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *tenantDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	t, err := d.client.Tenant(ctx)
	if err != nil {
		say(&resp.Diagnostics, "The tenant cannot be read", err)
		return
	}
	m := tenantModel{
		Tenant: types.StringValue(t.Tenant), Site: types.StringValue(t.Site), Status: types.StringPointerValue(t.Status),
		Quota: []quotaModel{}, Features: texts(t.Features), Domains: texts(t.Domains),
	}
	for _, q := range t.Quota {
		m.Quota = append(m.Quota, quotaModel{types.StringValue(q.Name),
			types.StringPointerValue((*string)(q.Used)), types.StringPointerValue((*string)(q.Limit))})
	}
	if t.Network != nil {
		m.Network = &networkModel{types.StringPointerValue(t.Network.CIDR), types.StringPointerValue(t.Network.Gateway)}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
