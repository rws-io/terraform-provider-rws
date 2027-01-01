package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &bucketKeyResource{}
	_ resource.ResourceWithImportState = &bucketKeyResource{}
)

// bucketKeyResource is a key to one bucket. RWS answers its secret once, as it is made; from then on only the state
// has it.
type bucketKeyResource struct{ *session }

type bucketKeyModel struct {
	Bucket          types.String `tfsdk:"bucket"`
	Name            types.String `tfsdk:"name"`
	Access          types.String `tfsdk:"access"`
	AccessKeyID     types.String `tfsdk:"access_key_id"`
	SecretAccessKey types.String `tfsdk:"secret_access_key"`
}

func (r *bucketKeyResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "rws_bucket_key"
}

func (r *bucketKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replaced := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A key to one bucket, for what uses it: an access key ID and its secret, as an S3 client takes them.",
		Attributes: map[string]schema.Attribute{
			"bucket": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The bucket it opens, and no other. Another bucket makes another key.",
				PlanModifiers:       replaced,
			},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Its name, its own among the bucket's keys: up to 20 lower-case letters, digits and dashes. Another name " +
					"makes another key.",
				Validators:    []validator.String{nameValidator()},
				PlanModifiers: replaced,
			},
			"access": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("read_write"),
				MarkdownDescription: "`read_write`, also when left out, or `read_only`. Another access makes another key.",
				Validators:          []validator.String{stringvalidator.OneOf("read_write", "read_only")},
				PlanModifiers:       replaced,
			},
			"access_key_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The key's ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"secret_access_key": schema.StringAttribute{
				Computed: true, Sensitive: true,
				MarkdownDescription: "Its secret. It is in the state, so keep the state as you keep a secret. Null for a key that was imported.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *bucketKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.session = sessionOf(req.ProviderData, &resp.Diagnostics)
}

func (m bucketKeyModel) what() string {
	return "The key " + m.Name.ValueString() + " of the bucket " + m.Bucket.ValueString()
}

func (r *bucketKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m bucketKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	r.needs(ctx, client.FeatureBuckets, true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	unlock, err := r.Lock(ctx)
	if err == nil {
		defer unlock()
		ctx, cancel := context.WithTimeout(ctx, createTimeout)
		defer cancel()
		var k *client.BucketKey
		if k, err = r.CreateBucketKey(ctx, m.Bucket.ValueString(), m.Name.ValueString(), m.Access.ValueString()); err == nil {
			m.AccessKeyID, m.SecretAccessKey = types.StringValue(k.AccessKeyID), types.StringValue(k.SecretAccessKey)
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			return
		}
	}
	say(&resp.Diagnostics, m.what()+" was not made", err)
}

func (r *bucketKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m bucketKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	k, err := r.BucketKey(ctx, m.Bucket.ValueString(), m.Name.ValueString())
	switch {
	case client.HasCode(err, client.CodeNotFound):
		resp.State.RemoveResource(ctx)
	case err != nil:
		say(&resp.Diagnostics, m.what()+" cannot be read", err)
	case has(m.AccessKeyID) && k.AccessKeyID != m.AccessKeyID.ValueString():
		resp.Diagnostics.AddWarning(m.what()+" is another one now",
			"It was removed, and another of its name made, whose secret is not known here. This one is taken out of the state. "+
				"Remove the other in the RWS console, or give this one another name, then apply.")
		resp.State.RemoveResource(ctx)
	default:
		m.Access, m.AccessKeyID = types.StringValue(k.Access), types.StringValue(k.AccessKeyID)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

// Update is never planned: every change makes another key.
func (r *bucketKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m bucketKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *bucketKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m bucketKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	unlock, err := r.Lock(ctx)
	if err == nil {
		defer unlock()
		ctx, cancel := context.WithTimeout(ctx, deleteTimeout)
		defer cancel()
		err = r.DeleteBucketKey(ctx, m.Bucket.ValueString(), m.Name.ValueString())
	}
	if err != nil && !client.HasCode(err, client.CodeNotFound) {
		say(&resp.Diagnostics, m.what()+" was not removed", err)
	}
}

// ImportState takes <bucket>/<name>.
func (r *bucketKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	bucket, name, ok := strings.Cut(req.ID, "/")
	if !ok || bucket == "" || name == "" {
		resp.Diagnostics.AddError("Not a bucket's key", "Write <bucket>/<name>, such as acme-uploads/app.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("bucket"), bucket)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
}
