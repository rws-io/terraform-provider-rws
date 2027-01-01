package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

func nameValidator() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`),
		"up to 20 lower-case letters, digits and dashes, a letter first and no dash last")
}

func imageNameValidator() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`),
		"up to 40 lower-case letters, digits and dashes, a letter first and no dash last")
}

func bucketNameValidator() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`),
		"3 to 63 lower-case letters, digits and dashes, a letter or digit first and last")
}

func originValidator() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^(\*|https?://[a-z0-9.-]+(:[0-9]{1,5})?)$`),
		"an origin, such as https://app.example.com, with no path and no slash at its end, or *")
}

// formValidator: a text that a function knows.
type formValidator struct {
	what  string
	valid func(string) bool
}

func (v formValidator) Description(context.Context) string         { return v.what }
func (v formValidator) MarkdownDescription(context.Context) string { return v.what }

func (v formValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if has(req.ConfigValue) && !v.valid(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Attribute Value", fmt.Sprintf("%q is not %s.", req.ConfigValue.ValueString(), v.what))
	}
}

func zoneNameValidator() validator.String {
	return formValidator{"a domain of two parts or more, such as acme.example.com: letters, digits and dashes, with dots between", validZone}
}

func recordNameValidator() validator.String {
	return formValidator{"a name in a zone, such as www or _acme-challenge.www; @ for the zone itself; * or *.dev for every name there", validRecordName}
}

// networkValidator: one IPv4 network, by its first address.
type networkValidator struct{}

func (networkValidator) Description(context.Context) string {
	return "one IPv4 network, such as 203.0.113.0/24; a single address is 203.0.113.7/32, and anywhere is 0.0.0.0/0"
}

func (v networkValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v networkValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if !has(req.ConfigValue) {
		return
	}
	said := req.ConfigValue.ValueString()
	p, err := netip.ParsePrefix(said)
	switch {
	case err != nil || !p.Addr().Is4():
		resp.Diagnostics.AddAttributeError(req.Path, "Not an IPv4 network", fmt.Sprintf("%q is not %s.", said, v.Description(ctx)))
	case p.Masked() != p:
		resp.Diagnostics.AddAttributeError(req.Path, "Not the first address of the network",
			fmt.Sprintf("%s is in the network %s: write that, or %s/32 for the one address.", said, p.Masked(), p.Addr()))
	}
}

// ruleValidator: tcp and udp have a port, icmp has none.
type ruleValidator struct{}

func (ruleValidator) Description(context.Context) string {
	return "a port, or a range such as 8000-8100, for tcp and udp; none for icmp"
}

func (v ruleValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

var portForm = regexp.MustCompile(`^([1-9][0-9]{0,4})(?:-([1-9][0-9]{0,4}))?$`)

func validPort(s string) bool {
	m := portForm.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	first, _ := strconv.Atoi(m[1])
	last := first
	if m[2] != "" {
		last, _ = strconv.Atoi(m[2])
	}
	return first <= last && last <= 65535
}

func (ruleValidator) ValidateObject(ctx context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if !has(req.ConfigValue) {
		return
	}
	var r ruleModel
	resp.Diagnostics.Append(req.ConfigValue.As(ctx, &r, basetypes.ObjectAsOptions{})...)
	if resp.Diagnostics.HasError() || r.Protocol.IsUnknown() || r.Port.IsUnknown() {
		return
	}
	switch icmp := r.Protocol.ValueString() == "icmp"; {
	case icmp && !r.Port.IsNull():
		resp.Diagnostics.AddAttributeError(req.Path, "A rule for icmp has no port", "Leave port out: icmp is ping, and has no ports.")
	case !icmp && r.Port.IsNull():
		resp.Diagnostics.AddAttributeError(req.Path, "The rule has no port",
			"Write a port, such as \"443\", or a range, such as \"8000-8100\". All of them are \"1-65535\".")
	case !icmp && !validPort(r.Port.ValueString()):
		resp.Diagnostics.AddAttributeError(req.Path, "Not a port",
			fmt.Sprintf("%q is not a port from 1 to 65535, such as \"443\", or a range, such as \"8000-8100\".", r.Port.ValueString()))
	}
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
