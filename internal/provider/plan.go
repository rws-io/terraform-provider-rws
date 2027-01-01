package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
	"github.com/rws-io/terraform-provider-rws/internal/sizes"
)

// What the private state holds beside a VM; privateChange beside the others too.
const (
	privateImage    = "image"    // the image as the API last said it, perhaps with its date
	privateChange   = "change"   // the change that makes it, while its end was not seen
	privateImported = "imported" // true when the VM was imported and the API did not say its own ssh key
	privateGiven    = "given"    // what the files gave the VM at the last apply, see given
)

type privateGetter interface {
	GetKey(context.Context, string) ([]byte, diag.Diagnostics)
}

func getPrivate[T any](ctx context.Context, p privateGetter, key string) (v T) {
	if b, _ := p.GetKey(ctx, key); len(b) > 0 {
		_ = json.Unmarshal(b, &v)
	}
	return v
}

type privateSetter interface {
	SetKey(context.Context, string, []byte) diag.Diagnostics
}

func setPrivate(ctx context.Context, p privateSetter, key string, v any) diag.Diagnostics {
	b, _ := json.Marshal(v)
	return p.SetKey(ctx, key, b)
}

var imageDate = regexp.MustCompile(`^-[0-9]{8}$`)

// dated says whether full is the image name with a date: debian-13-20261217 is debian-13.
func dated(full, name string) bool {
	rest, ok := strings.CutPrefix(full, name)
	return ok && name != "" && imageDate.MatchString(rest)
}

// images are those a VM can be made from; none when they cannot be read, as the create says what is wrong.
func (s *session) images(ctx context.Context) []client.Image {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	all, err := s.Images(ctx)
	if err != nil {
		return nil
	}
	return all
}

func (r *vmResource) ownImage(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, plan *vmModel, state vmModel) {
	var written types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("image"), &written)...)
	if !has(written) || !dated(state.Image.ValueString(), written.ValueString()) {
		return
	}
	// A name with a date is the one without it for a site's image alone: two of the tenant's own are two
	if slices.ContainsFunc(r.images(ctx), func(i client.Image) bool {
		return i.Kind != nil && *i.Kind == client.ImageOwn && (i.Name == written.ValueString() || i.Name == state.Image.ValueString())
	}) {
		plan.Image = written
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("image"), written)...)
		resp.RequiresReplace.Append(path.Root("image"))
	}
}

// fits says that a disk is smaller than its image's. It is an error where a VM would be destroyed before RWS refuses to
// make the new one, see destroyAnyway.
func (r *vmResource) fits(images []client.Image, plan vmModel, anew bool, diags *diag.Diagnostics) {
	for _, i := range images {
		if i.Name != plan.Image.ValueString() || i.Disk == nil || !has(plan.Disk) || !sizes.Less(plan.Disk.ValueString(), *i.Disk) {
			continue
		}
		const summary = "The disk is smaller than the image's"
		text := fmt.Sprintf("The image %s was saved of a disk of %s. Write %s or more.", i.Name, *i.Disk, *i.Disk)
		if anew {
			diags.AddAttributeError(path.Root("disk"), summary, text+destroyAnyway)
		} else {
			diags.AddAttributeWarning(path.Root("disk"), summary, "An apply will refuse this. "+text)
		}
	}
}

func sameImage(said, written string) bool { return said == written || dated(said, written) }

// sameText is a plan modifier for a text that can be written in more than one way.
type sameText struct {
	description string
	same        func(state, config string) bool
}

func (m sameText) Description(context.Context) string         { return m.description }
func (m sameText) MarkdownDescription(context.Context) string { return m.description }

// PlanModifyString keeps the state's text where the new one means the same, so there is nothing to change.
func (m sameText) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if has(req.StateValue) && has(req.PlanValue) && m.same(req.StateValue.ValueString(), req.PlanValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

func sameSize() planmodifier.String {
	return sameText{"The same amount written in another unit is no change.", sizes.Equal}
}

// sameKey: the comment after a key, and space around it, let nobody else in.
func sameKey(a, b string) bool {
	x, y := strings.Fields(a), strings.Fields(b)
	return len(x) > 1 && len(y) > 1 && x[0] == y[0] && x[1] == y[1]
}

func has(v interface {
	IsNull() bool
	IsUnknown() bool
}) bool {
	return !v.IsNull() && !v.IsUnknown()
}
