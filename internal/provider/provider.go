// Package provider is the RWS provider: its configuration, resource and data sources.
package provider

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

const readTimeout = 2 * time.Minute

type rwsProvider struct{ version string }

type providerModel struct {
	Endpoint  types.String `tfsdk:"endpoint"`
	AccessKey types.String `tfsdk:"access_key"`
	SecretKey types.String `tfsdk:"secret_key"`
}

// New answers how to make the provider.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &rwsProvider{version} }
}

func (p *rwsProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName, resp.Version = "rws", p.version
}

func (p *rwsProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Virtual machines at RWS, their images, public addresses and security groups, buckets and DNS, for the one tenant and site that the access key is of.",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The address of the RWS console, such as `https://console.example.com`. Or `RWS_ENDPOINT`. " +
					"Plain `http` is allowed only to this machine and over a tailnet.",
			},
			"access_key": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "The access key's id, `RWSK...`. Or `RWS_ACCESS_KEY`.",
			},
			"secret_key": schema.StringAttribute{
				Optional: true, Sensitive: true,
				MarkdownDescription: "The access key's secret. Or `RWS_SECRET_KEY`, which keeps it out of the files.",
			},
		},
	}
}

func (p *rwsProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var m providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	endpoint := setting(m.Endpoint, "endpoint", "RWS_ENDPOINT", &resp.Diagnostics)
	access := setting(m.AccessKey, "access_key", "RWS_ACCESS_KEY", &resp.Diagnostics)
	secret := setting(m.SecretKey, "secret_key", "RWS_SECRET_KEY", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := client.ParseEndpoint(endpoint); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "The endpoint cannot be used", err.Error())
	}
	// neither is quoted: they may have been swapped
	if !client.ValidAccessKey(access) {
		resp.Diagnostics.AddAttributeError(path.Root("access_key"), "Not an access key",
			"An access key is RWSK and 16 characters of A-Z and 2-7. Is it the secret key?")
	}
	if !client.ValidSecretKey(secret) {
		resp.Diagnostics.AddAttributeError(path.Root("secret_key"), "Not a secret key",
			"A secret key is 43 letters, digits, - and _, shown once when the access key is made.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := client.New(endpoint, access, secret, p.version)
	if err != nil {
		resp.Diagnostics.AddError("The provider cannot start", err.Error())
		return
	}
	resp.ResourceData, resp.DataSourceData = &session{Client: c}, c
}

func setting(v types.String, name, env string, diags *diag.Diagnostics) string {
	if v.IsUnknown() {
		diags.AddAttributeError(path.Root(name), "The provider's "+name+" is not known yet",
			"It depends on something that is made by the same apply. Write it, make that first, or set "+env+".")
		return ""
	}
	s := v.ValueString()
	if s == "" {
		s = os.Getenv(env)
	}
	if s == "" {
		diags.AddAttributeError(path.Root(name), "The provider has no "+name,
			"Set "+name+" in the provider's block, or "+env+" in the environment. "+
				"An access key is made on the tenant's page of the RWS console.")
	}
	return s
}

func (p *rwsProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		func() resource.Resource { return &vmResource{} },
		func() resource.Resource { return &addressResource{} },
		func() resource.Resource { return &groupResource{} },
		func() resource.Resource { return &bucketResource{} },
		func() resource.Resource { return &bucketKeyResource{} },
		func() resource.Resource { return &imageResource{} },
		func() resource.Resource { return &zoneResource{} },
		func() resource.Resource { return &recordResource{} },
	}
}

func (p *rwsProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		func() datasource.DataSource { return &imagesDataSource{} },
		func() datasource.DataSource { return &addressesDataSource{} },
		func() datasource.DataSource { return &groupsDataSource{} },
		func() datasource.DataSource { return &tenantDataSource{} },
		func() datasource.DataSource { return &vmsDataSource{} },
	}
}

// clientOf reads what Configure left for a data source, and sessionOf for a resource; nil before it ran.
func clientOf(data any, diags *diag.Diagnostics) *client.Client {
	return left[*client.Client](data, diags)
}

func sessionOf(data any, diags *diag.Diagnostics) *session { return left[*session](data, diags) }

func left[T any](data any, diags *diag.Diagnostics) (c T) {
	if data == nil {
		return c
	}
	c, ok := data.(T)
	if !ok {
		diags.AddError("A fault in the provider", fmt.Sprintf("The provider's data is a %T.", data))
	}
	return c
}
