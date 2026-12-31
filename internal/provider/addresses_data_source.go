package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

type addressesDataSource struct{ client *client.Client }

type addressesModel struct {
	Addresses []listedAddress `tfsdk:"public_addresses"`
	Pools     []poolModel     `tfsdk:"pools"`
}

type listedAddress struct {
	Name    types.String `tfsdk:"name"`
	Address types.String `tfsdk:"address"`
	VM      types.String `tfsdk:"vm"`
	Status  types.String `tfsdk:"status"`
}

type poolModel struct {
	Name  types.String `tfsdk:"name"`
	Total types.Int64  `tfsdk:"total"`
	Free  types.Int64  `tfsdk:"free"`
}

func (d *addressesDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = "rws_public_addresses"
}

func (d *addressesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	text := func(says string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: says}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The tenant's static public addresses at the access key's site, however they were made, and how many the site has free.",
		Attributes: map[string]schema.Attribute{
			"public_addresses": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The static addresses, in the API's order. A VM's dynamic one is in rws_vms.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":    text("Its name, which is also the id to import it by."),
					"address": text("The IPv4 address."),
					"vm":      text("The name of the VM it is on; null when it is on none."),
					"status":  text("`attached`, `detached`, or `pending` while it does not work yet."),
				}},
			},
			"pools": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "What the whole site has.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":  text("`static` or `dynamic`; `any` at a site that does not split them."),
					"total": schema.Int64Attribute{Computed: true, MarkdownDescription: "How many there are."},
					"free":  schema.Int64Attribute{Computed: true, MarkdownDescription: "How many nobody has."},
				}},
			},
		},
	}
}

func (d *addressesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *addressesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	addresses, pools, err := d.client.PublicAddresses(ctx)
	if err != nil {
		say(&resp.Diagnostics, "The public addresses cannot be read", err)
		return
	}
	m := addressesModel{Addresses: []listedAddress{}, Pools: []poolModel{}}
	for _, a := range addresses {
		m.Addresses = append(m.Addresses, listedAddress{
			types.StringValue(a.Name), types.StringValue(a.Address), types.StringPointerValue(a.VM), types.StringValue(a.Status)})
	}
	for _, p := range pools {
		m.Pools = append(m.Pools, poolModel{types.StringValue(p.Name), types.Int64Value(p.Total), types.Int64Value(p.Free)})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
