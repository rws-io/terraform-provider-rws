package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

type groupsDataSource struct{ client *client.Client }

type groupsModel struct {
	Groups []listedGroup `tfsdk:"security_groups"`
}

type listedGroup struct {
	Name  types.String   `tfsdk:"name"`
	Rules []ruleModel    `tfsdk:"rules"`
	VMs   []types.String `tfsdk:"vms"`
}

func (d *groupsDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = "rws_security_groups"
}

func (d *groupsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	text := func(says string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: says}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The tenant's security groups at the access key's site, however they were made.",
		Attributes: map[string]schema.Attribute{
			"security_groups": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The groups, in the API's order.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name": text("Its name, which is also the id to import it by."),
					"rules": schema.SetNestedAttribute{
						Computed:            true,
						MarkdownDescription: "What it lets in.",
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"protocol": text("`tcp`, `udp` or `icmp`."),
							"port":     text("A port or a range; null for `icmp`."),
							"from":     text("The network it may come from."),
						}},
					},
					"vms": schema.ListAttribute{Computed: true, ElementType: types.StringType,
						MarkdownDescription: "The names of the VMs that have it."},
				}},
			},
		},
	}
}

func (d *groupsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *groupsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	groups, err := d.client.SecurityGroups(ctx)
	if err != nil {
		say(&resp.Diagnostics, "The security groups cannot be read", err)
		return
	}
	m := groupsModel{Groups: []listedGroup{}}
	for _, g := range groups {
		m.Groups = append(m.Groups, listedGroup{types.StringValue(g.Name), rulesOf(g.Rules), texts(g.VMs)})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
