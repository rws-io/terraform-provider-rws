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
	Name   types.String `tfsdk:"name"`
	Latest types.String `tfsdk:"latest"`
}

func (d *imagesDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = "rws_images"
}

func (d *imagesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The images a VM can be made from.",
		Attributes: map[string]schema.Attribute{
			"images": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The images, in the API's order.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name": schema.StringAttribute{Computed: true, MarkdownDescription: "Its full name, with its date."},
					"latest": schema.StringAttribute{Computed: true,
						MarkdownDescription: "The short name it answers to while it is the newest of its kind, such as `debian-13`. Null for the others."},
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
		m.Images = append(m.Images, imageModel{types.StringValue(i.Name), types.StringPointerValue(i.Latest)})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
