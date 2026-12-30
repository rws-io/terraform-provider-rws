package provider

import (
	"context"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

func nameValidator() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`),
		"up to 20 lower-case letters, digits and dashes, a letter first and no dash last")
}

func memoryValidator() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^[1-9][0-9]{0,6}[MG]$`), "a whole number and M or G, such as 512M or 2G")
}

func diskValidator() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^[1-9][0-9]{0,6}[GT]$`), "a whole number and G or T, such as 20G")
}

var publicKeyForm = regexp.MustCompile(`^(ssh-(ed25519|rsa)|ecdsa-sha2-[^ ]+|sk-[^ ]+) [A-Za-z0-9+/=]+( [^"\\[:cntrl:]]*)?$`)

// publicKeyValidator never says the value: it may be a private key.
type publicKeyValidator struct{}

func (publicKeyValidator) Description(context.Context) string {
	return "one public ssh key: the one line of a .pub file"
}

func (v publicKeyValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v publicKeyValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || publicKeyForm.MatchString(strings.TrimSpace(req.ConfigValue.ValueString())) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Not a public ssh key",
		"Write "+v.Description(ctx)+". The value is not shown here, in case it is a private key.")
}
