package provider

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
	"github.com/rws-io/terraform-provider-rws/internal/sizes"
)

var (
	_ resource.ResourceWithConfigure   = &bucketResource{}
	_ resource.ResourceWithImportState = &bucketResource{}
	_ resource.ResourceWithModifyPlan  = &bucketResource{}
)

// emptyingTimeout is how long a bucket may take to be emptied: RWS's own limit, and a little.
const emptyingTimeout = 65 * time.Minute

// bucketResource is a bucket. What is in it is not in the state: it would differ at each plan.
type bucketResource struct{ *session }

type bucketModel struct {
	Name         types.String `tfsdk:"name"`
	MaxSize      types.String `tfsdk:"max_size"`
	Public       types.Bool   `tfsdk:"public"`
	CORSOrigins  types.Set    `tfsdk:"cors_origins"`
	ForceDestroy types.Bool   `tfsdk:"force_destroy"` // the provider's own: RWS does not know it
	URL          types.String `tfsdk:"url"`
	Endpoint     types.String `tfsdk:"endpoint"`
	Region       types.String `tfsdk:"region"`
}

func (m bucketModel) settings(ctx context.Context, diags *diag.Diagnostics) client.BucketSettings {
	origins := []string{}
	diags.Append(m.CORSOrigins.ElementsAs(ctx, &origins, false)...)
	return client.BucketSettings{MaxSize: m.MaxSize.ValueString(), Public: m.Public.ValueBool(), CORSOrigins: origins}
}

func (m *bucketModel) read(ctx context.Context, b *client.Bucket) diag.Diagnostics {
	if !sizes.Equal(b.MaxSize, m.MaxSize.ValueString()) { // 1T stays as it was written
		m.MaxSize = types.StringValue(b.MaxSize)
	}
	m.Public = types.BoolValue(b.Public)
	origins, diags := types.SetValueFrom(ctx, types.StringType, append([]string{}, b.CORSOrigins...))
	m.CORSOrigins = origins
	m.ForceDestroy = types.BoolValue(m.ForceDestroy.ValueBool()) // an imported one's is null
	m.URL, m.Endpoint, m.Region = types.StringValue(b.URL), types.StringValue(b.Endpoint), types.StringValue(b.Region)
	return diags
}

func (r *bucketResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "rws_bucket"
}

func (r *bucketResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	known := []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A bucket: storage for files, used with S3's protocol.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Its name, its own among those of **all** tenants, as it is a part of its address: 3 to 63 lower-case " +
					"letters, digits and dashes. Another name makes another bucket, and removes this one.",
				Validators:    []validator.String{bucketNameValidator()},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"max_size": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("1G"),
				MarkdownDescription: "The most it holds, such as `5G` or `1T`; `1G` when left out. It counts in the quota whole, whatever " +
					"is in the bucket. Changed in place.",
				Validators:    []validator.String{diskValidator()},
				PlanModifiers: []planmodifier.String{sameSize()},
			},
			"public": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Whether anyone reads an object who has its address, with no key; `false` when left out. Listing and " +
					"writing always need a key. Changed in place.",
			},
			"cors_origins": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				Default: setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
				MarkdownDescription: "The sites whose pages may use it from a browser, such as `https://app.example.com`, up to 10; none when " +
					"left out. Changed in place.",
				Validators: []validator.Set{setvalidator.SizeAtMost(10), setvalidator.ValueStringsAre(originValidator())},
			},
			"force_destroy": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Whether destroying it also removes every object in it, for good; `false` when left out, and then a " +
					"bucket with objects is not destroyed. It counts once it is applied.",
			},
			"url":      schema.StringAttribute{Computed: true, PlanModifiers: known, MarkdownDescription: "Its address. An object's is this, `/` and its key."},
			"endpoint": schema.StringAttribute{Computed: true, PlanModifiers: known, MarkdownDescription: "What an S3 client is given as its endpoint."},
			"region":   schema.StringAttribute{Computed: true, PlanModifiers: known, MarkdownDescription: "What an S3 client is given as its region."},
		},
	}
}

func (r *bucketResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.session = sessionOf(req.ProviderData, &resp.Diagnostics)
}

func (r *bucketResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() {
		r.needs(ctx, client.FeatureBuckets, false, &resp.Diagnostics)
		return
	}
	var state bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	name := state.Name
	if !req.Plan.Raw.IsNull() {
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("name"), &name)...)
	}
	if resp.Diagnostics.HasError() || !req.Plan.Raw.IsNull() && name.Equal(state.Name) || state.ForceDestroy.ValueBool() {
		return
	}
	// It is to go. RWS refuses one with objects, but what depends on it goes first: its keys would be gone, and it not
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	b, err := r.Bucket(ctx, state.Name.ValueString())
	if err == nil && b.Objects != nil && *b.Objects > 0 {
		say(&resp.Diagnostics, "The bucket "+b.Name+" is not empty", &client.Error{Code: client.CodeNotEmpty,
			Message: fmt.Sprintf("%d objects are in it, so it is not destroyed, nor made anew under another name", *b.Objects)})
	}
}

// same says whether a bucket is as it was asked for.
func same(b *client.Bucket, s client.BucketSettings) bool {
	had, want := slices.Clone(b.CORSOrigins), slices.Clone(s.CORSOrigins)
	slices.Sort(had)
	slices.Sort(want)
	return b.Status == "ok" && sizes.Equal(b.MaxSize, s.MaxSize) && b.Public == s.Public && slices.Equal(had, want)
}

func (r *bucketResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	r.needs(ctx, client.FeatureBuckets, true, &resp.Diagnostics)
	settings := m.settings(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	name, key := m.Name.ValueString(), client.NewIdempotencyKey()
	begun := m
	begun.URL, begun.Endpoint, begun.Region = types.StringNull(), types.StringNull(), types.StringNull()
	r.create(ctx, making{
		kind: "bucket", typ: "rws_bucket", name: name, unsure: true,
		ask:   func(ctx context.Context) (*client.Change, error) { return r.CreateBucket(ctx, name, settings, key) },
		begun: &begun,
		read: func(ctx context.Context) (any, error) {
			b, err := r.Bucket(ctx, name)
			if err != nil {
				return nil, err
			}
			if !same(b, settings) {
				return nil, fmt.Errorf("the bucket is there, and not as asked: its making did not end")
			}
			made := m
			made.URL, made.Endpoint, made.Region = types.StringValue(b.URL), types.StringValue(b.Endpoint), types.StringValue(b.Region)
			return &made, nil
		},
	}, resp)
}

func (r *bucketResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	if b := look(ctx, r.session, "The bucket "+name, req, resp, func(ctx context.Context) (*client.Bucket, error) {
		return r.Bucket(ctx, name)
	}); b != nil {
		resp.Diagnostics.Append(m.read(ctx, b)...)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *bucketResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	settings := m.settings(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	name := m.Name.ValueString()
	unlock, err := r.Lock(ctx)
	var b *client.Bucket
	if err == nil {
		defer unlock()
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, updateTimeout)
		defer cancel()
		if _, err = r.settle(ctx, req.Private, true); err == nil {
			var ch *client.Change
			if ch, err = r.UpdateBucket(ctx, name, settings); err == nil && ch != nil { // none: only force_destroy changed
				err = r.Wait(ctx, ch)
			}
			if err == nil || client.HasCode(err, client.CodeUnconfirmed) {
				var readErr error
				switch b, readErr = r.Bucket(ctx, name); {
				case readErr == nil && same(b, settings):
					err = nil
				case err == nil && readErr == nil:
					err = fmt.Errorf("the change is done, and the bucket is not as asked. Plan again to see what it is now")
				case err == nil:
					err = readErr
				}
			}
		}
	}
	if err != nil {
		say(&resp.Diagnostics, "The bucket "+name+" was not changed as asked", err)
		return
	}
	m.URL, m.Endpoint, m.Region = types.StringValue(b.URL), types.StringValue(b.Endpoint), types.StringValue(b.Region)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *bucketResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name, force, limit := m.Name.ValueString(), m.ForceDestroy.ValueBool(), deleteTimeout
	if force {
		limit = emptyingTimeout
	}
	r.remove(ctx, limit, "The bucket "+name, req.Private, func(ctx context.Context) (*client.Change, error) {
		ch, err := r.DeleteBucket(ctx, name, force)
		if err != nil {
			return nil, err
		}
		if err = r.Wait(ctx, ch); client.HasCode(err, client.CodeUnconfirmed) {
			// not done and kept, as an address is: whether it is done is seen at the bucket
			if _, readErr := r.Bucket(ctx, name); client.HasCode(readErr, client.CodeNotFound) {
				return nil, nil
			}
			return nil, fmt.Errorf("the storage did not answer, and the bucket is there still. Destroy it again: %s", err)
		}
		return nil, err
	}, &resp.Diagnostics)
}

func (r *bucketResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}
