package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

type imagesDataSource struct{ client *client.Client }

type imagesModel struct {
	Images []imageModel `tfsdk:"images"`
}

type imageModel struct {
	Name      types.String `tfsdk:"name"`
	Latest    types.String `tfsdk:"latest"`
	Kind      types.String `tfsdk:"kind"`
	Disk      types.String `tfsdk:"disk"`
	Size      types.Int64  `tfsdk:"size"`
	CreatedAt types.String `tfsdk:"created_at"`
}

func (d *imagesDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = "rws_images"
}

func (d *imagesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The images a VM can be made from: the site's, and the tenant's own.",
		Attributes: map[string]schema.Attribute{
			"images": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The images, in the API's order.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name": schema.StringAttribute{Computed: true, MarkdownDescription: "Its name; of a site's, the full one, with its date."},
					"latest": schema.StringAttribute{Computed: true,
						MarkdownDescription: "The short name it answers to while it is the newest of its kind, such as `debian-13`. Null for the others."},
					"kind":       schema.StringAttribute{Computed: true, MarkdownDescription: "`site`, or `own` for one that the tenant saved."},
					"disk":       schema.StringAttribute{Computed: true, MarkdownDescription: "The least disk of a VM made from it, such as `10G`; null for a site's."},
					"size":       schema.Int64Attribute{Computed: true, MarkdownDescription: "How many bytes it takes up; null for a site's."},
					"created_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it was saved; null for a site's."},
				}},
			},
		},
	}
}

func (d *imagesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *imagesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	images, err := d.client.Images(ctx)
	if err != nil {
		say(&resp.Diagnostics, "The images cannot be read", err)
		return
	}
	m := imagesModel{Images: []imageModel{}}
	for _, i := range images {
		m.Images = append(m.Images, imageModel{types.StringValue(i.Name), types.StringPointerValue(i.Latest),
			types.StringPointerValue(i.Kind), types.StringPointerValue(i.Disk), types.Int64PointerValue(i.Size), types.StringPointerValue(i.CreatedAt)})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
