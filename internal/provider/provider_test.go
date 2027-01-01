package provider

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rws-io/terraform-provider-rws/internal/client"
)

func TestSchemasAndTheirDocs(t *testing.T) {
	ctx := t.Context()
	p := New("test")()
	var ps provider.SchemaResponse
	p.Schema(ctx, provider.SchemaRequest{}, &ps)
	check(t, ps.Schema.ValidateImplementation(ctx))
	documented(t, "index.md", keys(ps.Schema.Attributes))
	for _, f := range p.Resources(ctx) {
		r := f()
		var m resource.MetadataResponse
		r.Metadata(ctx, resource.MetadataRequest{}, &m)
		var s resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &s)
		check(t, s.Schema.ValidateImplementation(ctx))
		documented(t, "resources/"+strings.TrimPrefix(m.TypeName, "rws_")+".md", keys(s.Schema.Attributes))
	}
	for _, f := range p.DataSources(ctx) {
		d := f()
		var m datasource.MetadataResponse
		d.Metadata(ctx, datasource.MetadataRequest{}, &m)
		var s datasource.SchemaResponse
		d.Schema(ctx, datasource.SchemaRequest{}, &s)
		check(t, s.Schema.ValidateImplementation(ctx))
		documented(t, "data-sources/"+strings.TrimPrefix(m.TypeName, "rws_")+".md", keys(s.Schema.Attributes))
	}
}

func keys[V any](m map[string]V) (all []string) {
	for k := range m {
		all = append(all, k)
	}
	return all
}

func check(t *testing.T, d diag.Diagnostics) {
	t.Helper()
	if d.HasError() {
		t.Error(d)
	}
}

func documented(t *testing.T, file string, names []string) {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("../../docs", file))
	if err != nil {
		t.Error(err)
		return
	}
	for _, n := range names {
		if !strings.Contains(string(text), "- `"+n+"` (") {
			t.Errorf("docs/%s does not have %s", file, n)
		}
	}
}

func TestDated(t *testing.T) {
	if !dated("debian-13-20261217", "debian-13") || dated("debian-13", "debian-13") || dated("debian-13-20261217", "debian-1") ||
		dated("debian-13-20261217", "") || dated("debian-13-2026", "debian-13") || dated("debian-12-20261217", "debian-13") {
		t.Error("a dated name is the name, a dash and eight digits")
	}
}

func validate(v validator.String, s string) diag.Diagnostics {
	var resp validator.StringResponse
	v.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("x"), ConfigValue: types.StringValue(s)}, &resp)
	return resp.Diagnostics
}

func TestValidators(t *testing.T) {
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIA"
	for _, c := range []struct {
		v         validator.String
		good, bad []string
	}{
		{nameValidator(), []string{"a", "web-1", strings.Repeat("a", 20)}, []string{"", "1a", "a-", "A", "a_b", strings.Repeat("a", 21)}},
		{memoryValidator(), []string{"512M", "2G"}, []string{"", "2", "2T", "0G", "2g", "2GB", "1.5G"}},
		{diskValidator(), []string{"20G", "1T"}, []string{"", "20", "20480M", "020G"}},
		{publicKeyValidator{}, []string{key, key + " a comment", key + "\n"},
			[]string{"", "ssh-ed25519", key + "\n" + key, "-----BEGIN OPENSSH PRIVATE KEY-----", "ssh-dss AAAA"}},
	} {
		for _, s := range c.good {
			if d := validate(c.v, s); d.HasError() {
				t.Errorf("%q is refused: %v", s, d)
			}
		}
		for _, s := range c.bad {
			if d := validate(c.v, s); !d.HasError() {
				t.Errorf("%q is allowed", s)
			}
		}
	}
	for _, d := range validate(publicKeyValidator{}, "PRIVATE-STUFF") {
		if strings.Contains(d.Summary()+d.Detail(), "PRIVATE-STUFF") {
			t.Error("the value is said")
		}
	}
}

func TestNetworksAndPorts(t *testing.T) {
	for s, good := range map[string]bool{
		"0.0.0.0/0": true, "203.0.113.0/24": true, "203.0.113.7/32": true,
		"203.0.113.7/24": false, "203.0.113.7": false, "::/0": false, "": false, "203.0.113.0/33": false, "::ffff:203.0.113.0/120": false,
	} {
		if d := validate(networkValidator{}, s); d.HasError() == good {
			t.Errorf("%q: %v", s, d)
		}
	}
	for s, good := range map[string]bool{
		"1": true, "65535": true, "1-65535": true, "80-80": true, "0": false, "65536": false, "20-10": false, "080": false, "80,81": false, "": false, "-1": false,
	} {
		if validPort(s) != good {
			t.Errorf("%q", s)
		}
	}
}

func TestReadPublic(t *testing.T) {
	yes, address, kind, name := true, "203.0.113.7", "static", "www"
	m := vmModel{DynamicAddress: types.BoolValue(false), SecurityGroups: names(nil), PublicAddressName: types.StringNull()}
	vm := &client.VM{Name: "a"}
	m.read(vm)
	if m.SecurityGroups.IsNull() || m.DynamicAddress.IsNull() || !m.PublicAddress.IsNull() {
		t.Error("what is not said is no difference:", m)
	}
	vm.DynamicAddress, vm.SecurityGroups = &yes, &[]string{"web"}
	vm.PublicAddress, vm.PublicAddressKind, vm.PublicAddressName = &address, &kind, &name
	m.read(vm)
	if !m.DynamicAddress.ValueBool() || !m.SecurityGroups.Equal(names([]string{"web"})) || m.PublicAddressName.ValueString() != name ||
		m.PublicAddress.ValueString() != address || m.PublicAddressKind.ValueString() != kind {
		t.Error("what is said is taken over:", m)
	}
}

func TestSay(t *testing.T) {
	var d diag.Diagnostics
	say(&d, "Not made", &client.Error{Code: client.CodeInvalid, Message: "too small", Field: "disk"})
	say(&d, "Not made", &client.Error{Code: client.CodeOverQuota, Message: "no room", Field: "elsewhere"})
	say(&d, "Not made", errors.New("plain"))
	if at, ok := d[0].(diag.DiagnosticWithPath); !ok || !at.Path().Equal(path.Root("disk")) {
		t.Error("the error is not at its field")
	}
	if _, ok := d[1].(diag.DiagnosticWithPath); ok || !strings.Contains(d[1].Detail(), "rws_tenant") {
		t.Error(d[1])
	}
}

func TestRead(t *testing.T) {
	m := vmModel{Image: types.StringValue("debian-13"), Memory: types.StringValue("1024M"), Disk: types.StringValue("10G")}
	vm := &client.VM{Name: "a", Image: "debian-13-20261217", Memory: "1G", Disk: "10G", Cores: 1, Power: "running", Status: "running"}
	m.read(vm)
	if m.Image.ValueString() != "debian-13" || m.Memory.ValueString() != "1024M" {
		t.Error("what is written stays:", m.Image, m.Memory)
	}
	vm.Image, vm.Memory = "debian-12", "2G"
	m.read(vm)
	if m.Image.ValueString() != "debian-12" || m.Memory.ValueString() != "2G" {
		t.Error("what differs is taken over:", m.Image, m.Memory)
	}
	if !m.TenantKeys.IsNull() || !m.SSHPublicKey.IsNull() {
		t.Error("the API did not say who logs in:", m.TenantKeys, m.SSHPublicKey)
	}
	yes := true
	vm.TenantKeys, vm.SSHPublicKey = &yes, client.OwnKey{Said: true, Text: "ssh-ed25519 AAAA"}
	m.read(vm)
	if !m.TenantKeys.ValueBool() || m.SSHPublicKey.ValueString() != "ssh-ed25519 AAAA" {
		t.Error("what it says is taken over:", m.TenantKeys, m.SSHPublicKey)
	}
	vm.TenantKeys, vm.SSHPublicKey = nil, client.OwnKey{Said: true}
	m.read(vm)
	if !m.TenantKeys.ValueBool() || m.SSHPublicKey.IsNull() {
		t.Error("what is known stays:", m.TenantKeys, m.SSHPublicKey)
	}
}

func TestSameKey(t *testing.T) {
	const a = "ssh-ed25519 AAAA me"
	if !sameKey(a, " ssh-ed25519  AAAA\n") || sameKey(a, "ssh-ed25519 AAAB me") || sameKey(a, "ssh-rsa AAAA me") || sameKey("", "") {
		t.Error("a key is its kind and its text")
	}
}

func TestDNSText(t *testing.T) {
	for _, c := range [][3]string{
		{"A", " 192.0.2.1 ", "192.0.2.1"}, {"AAAA", "2001:DB8:0:0::1", "2001:db8::1"}, {"CNAME", "Web.Example.com.", "web.example.com"},
		{"MX", "010  Mail.example.com.", "10 mail.example.com"}, {"SRV", "0 5 443 a.example.com", "0 5 443 a.example.com"}, {"TXT", ` V="x" `, ` V="x" `},
		{"A", "192.0.2.01", ""}, {"A", "::1", ""}, {"AAAA", "fe80::1%en0", ""}, {"CNAME", "web", ""}, {"CNAME", "a..example.com", ""},
		{"MX", "mail.example.com", ""}, {"MX", "65536 a.example.com", ""}, {"SRV", "1 2 a.example.com", ""}, {"TXT", "", ""}, {"TXT", "é", ""}, {"NS", "a.example.com", ""},
		{"TXT", strings.Repeat("x", 2049), ""},
	} {
		if v, err := dnsValue(c[0], c[1]); v != c[2] && err == nil || (err != nil) != (c[2] == "") {
			t.Errorf("%s %q: %q %v", c[0], c[1], v, err)
		}
	}
	for s, want := range map[string]string{"www": "www", "WWW.acme.example.com.": "www", "acme.example.com": "@", "@": "@", "*.dev": "*.dev", "notacme.example.com": "notacme.example.com"} {
		if n := nameIn("Acme.example.com.", s); n != want {
			t.Errorf("%q is %q", s, n)
		}
	}
	for s, good := range map[string]bool{"@": true, "*": true, "*.dev": true, "_acme-challenge.www": true, "www": true, "": false, "a b": false, "a.*": false, "-a": false, "a..b": false} {
		if validRecordName(s) != good {
			t.Errorf("name %q", s)
		}
	}
	for s, good := range map[string]bool{"acme.example.com": true, "Acme.example.com.": true, "com": false, "_a.example.com": false, "": false, "a b.com": false} {
		if validZone(s) != good {
			t.Errorf("zone %q", s)
		}
	}
}
