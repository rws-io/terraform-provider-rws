package provider

import (
	"errors"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

// what to do about each code, where there is something to add to the API's own words
var advice = map[string]string{
	client.CodeUnauthorized: "The access key is wrong, or it was revoked. Nothing was read or changed.",
	client.CodeBusy:         "Another change of this tenant is still at work. Apply again later, or give it longer in timeouts.",
	client.CodeOtherChanges: "The tenant has other changes waiting beside this one. Nothing was applied. " +
		"Have them applied or taken back in the RWS console, then apply again.",
	client.CodeOverQuota:   "The data source rws_tenant shows the quota and what is used of it.",
	client.CodeUnsupported: "This RWS cannot do that, or not now.",
	client.CodeExhausted: "The site has none left, whatever your quota says. A VM can do without a dynamic address: write " +
		"dynamic_address = false. A bucket can ask for a smaller max_size.",
	client.CodeNotEmpty:    "To destroy it with everything in it, for good: write force_destroy = true, apply that, then destroy.",
	client.CodeUnavailable: "The site has it, and it does not answer now. Nothing was changed: try again later.",
	client.CodeUnreachable: "The API is up, but what does its work does not answer. Try again later.",
}

var fields = []string{"name", "image", "cores", "memory", "disk", "ssh_public_key", "tenant_keys", "power",
	"dynamic_address", "security_groups", "rules", "max_size", "public",
	"cors_origins", "bucket", "access", "vm", "zone", "type", "ttl", "values"}

// say adds an error of the API, at the attribute it names.
func say(diags *diag.Diagnostics, summary string, err error) {
	text := err.Error()
	var e *client.Error
	if errors.As(err, &e) {
		if more := advice[e.Code]; more != "" {
			text += "\n\n" + more
		}
		if slices.Contains(fields, e.Field) {
			diags.AddAttributeError(path.Root(e.Field), summary, text)
			return
		}
	}
	diags.AddError(summary, text)
}
