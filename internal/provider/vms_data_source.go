package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

type vmsDataSource struct{ client *client.Client }

type vmsModel struct {
	VMs []listedVM `tfsdk:"vms"`
}

type listedVM struct {
	Name    types.String `tfsdk:"name"`
	Status  types.String `tfsdk:"status"`
	Power   types.String `tfsdk:"power"`
	Image   types.String `tfsdk:"image"`
	Cores   types.Int64  `tfsdk:"cores"`
	Memory  types.String `tfsdk:"memory"`
	Disk    types.String `tfsdk:"disk"`
	Address types.String `tfsdk:"address"`
	User    types.String `tfsdk:"user"`
	Node    types.String `tfsdk:"node"`

	SSHPublicKey types.String `tfsdk:"ssh_public_key"`
	TenantKeys   types.Bool   `tfsdk:"tenant_keys"`
}

func (d *vmsDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = "rws_vms"
}

func (d *vmsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	text := func(says string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: says}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "All VMs of the tenant at the access key's site, however they were made. Reading them changes nothing.",
		Attributes: map[string]schema.Attribute{
			"vms": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The VMs, in the API's order.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":    text("Its name, which is also the id to import it by."),
					"status":  text("What it is now: `running`, `stopped`, `pending`, `removing` or `unknown`."),
					"power":   text("What it is meant to be: `running` or `stopped`."),
					"image":   text("The image it was made from."),
					"cores":   schema.Int64Attribute{Computed: true, MarkdownDescription: "How many cores it has."},
					"memory":  text("Its memory, such as `2G`."),
					"disk":    text("Its disk, such as `20G`."),
					"address": text("Its address in the tenant's network."),
					"user":    text("The user to log in as."),
					"node":    text("The machine it runs on."),

					"ssh_public_key": text("The public ssh key it was made with for itself alone; null when it has none, or the API does not say."),
					"tenant_keys": schema.BoolAttribute{Computed: true,
						MarkdownDescription: "Whether it was made with the tenant's ssh keys; null when the API does not say."},
				}},
			},
		},
	}
}

func (d *vmsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *vmsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	vms, err := d.client.VMs(ctx)
	if err != nil {
		say(&resp.Diagnostics, "The VMs cannot be read", err)
		return
	}
	m := vmsModel{VMs: []listedVM{}}
	for _, v := range vms {
		l := listedVM{
			Name: types.StringValue(v.Name), Status: types.StringValue(v.Status), Power: types.StringValue(v.Power),
			Image: types.StringValue(v.Image), Cores: types.Int64Value(v.Cores), Memory: types.StringValue(v.Memory), Disk: types.StringValue(v.Disk),
			Address: types.StringPointerValue(v.Address), User: types.StringPointerValue(v.User), Node: types.StringPointerValue(v.Node),
			TenantKeys: types.BoolPointerValue(v.TenantKeys),
		}
		if v.SSHPublicKey.Text != "" {
			l.SSHPublicKey = types.StringValue(v.SSHPublicKey.Text)
		}
		m.VMs = append(m.VMs, l)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
