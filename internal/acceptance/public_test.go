package acceptance

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rws-io/terraform-provider-rws/internal/fakeapi"
)

// named is a VM labelled as it is called.
func named(name, rest string) string {
	return fmt.Sprintf("resource \"rws_vm\" %q {\n  name = %q\n%s%s\n}\n", name, name, bare+withKey, rest)
}

const address = `
resource "rws_public_address" "www" { name = "www" }
`

const group = `
resource "rws_security_group" "web" {
  name = "web"
  rules = [
    { protocol = "tcp", port = 22, from = "203.0.113.0/24" },
    { protocol = "tcp", port = "443", from = "0.0.0.0/0" },
  ]
}
`

const (
	hasAddress = "  public_address_name = rws_public_address.www.name\n"
	hasGroup   = "  security_groups = [rws_security_group.web.name]\n"
	sshLine    = "output \"ssh\" { value = \"${rws_vm.web1.user}@${rws_public_address.www.address}\" }\n"
)

// is what the state says of one resource; nil when it is not there.
func (p *place) is(address string) map[string]any {
	p.t.Helper()
	var s struct {
		Values struct {
			RootModule struct {
				Resources []struct {
					Address string
					Values  map[string]any
				}
			} `json:"root_module"`
		}
	}
	if err := json.Unmarshal([]byte(p.ok("show", "-json")), &s); err != nil {
		p.t.Fatal(err)
	}
	for _, r := range s.Values.RootModule.Resources {
		if r.Address == address {
			return r.Values
		}
	}
	return nil
}

func (p *place) site(kind int) {
	p.fake.Lock()
	p.fake.Site = kind
	p.fake.Unlock()
}

func (p *place) failNext(code, message string) {
	p.fake.Lock()
	p.fake.FailNext = &fakeapi.Error{Code: code, Message: message}
	p.fake.Unlock()
}

func warned(t *testing.T, out, want string) {
	t.Helper()
	if !strings.Contains(strings.Join(strings.Fields(strings.ReplaceAll(out, "│", " ")), " "), want) {
		t.Fatalf("%q is not in\n%s", want, out)
	}
}

func TestTheWholeFlow(t *testing.T) {
	p := newPlace(t)
	p.write(group + address + named("web1", hasAddress+hasGroup) + sshLine +
		"output \"same\" { value = rws_vm.web1.public_address == rws_public_address.www.address }\n")
	out := p.apply()
	at := p.is("rws_public_address.www")["address"].(string)
	if !strings.Contains(out, "ssh = \"debian@"+at+"\"") || !strings.Contains(out, "same = true") || !strings.HasPrefix(at, "203.0.113.") {
		t.Fatal(at, out)
	}
	p.empty()
	if is := p.is("rws_vm.web1"); is["public_address_kind"] != "static" || is["public_address"] != at || is["dynamic_address"] != true {
		t.Fatal(is)
	}
	if v := p.fake.Get("web1"); !slices.Equal(v.Groups, []string{"web"}) || v.Dynamic != "" || p.fake.On("www") != "web1" {
		t.Fatalf("%+v", v)
	}

	// a rule, in place
	p.write(strings.Replace(group, "\"443\"", "\"8000-8100\"", 1) + address + named("web1", hasAddress+hasGroup) + sshLine)
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	if r := p.fake.RulesOf("web"); !slices.Equal(r, []string{"tcp 22 203.0.113.0/24", "tcp 8000-8100 0.0.0.0/0"}) {
		t.Fatal(r)
	}

	// the address to another VM, which is made in the same apply
	p.write(group + address + named("web1", hasGroup) + named("web2", hasGroup+hasAddress) + sshLine)
	p.plans("1 to add, 2 to change, 0 to destroy")
	p.apply()
	p.empty()
	one, two := p.is("rws_vm.web1"), p.is("rws_vm.web2")
	if p.fake.On("www") != "web2" || two["public_address"] != at || one["public_address_kind"] != "dynamic" || one["public_address_name"] != nil {
		t.Fatal(one, two)
	}
	// and back, between two that are there
	p.write(group + address + named("web1", hasGroup+hasAddress) + named("web2", hasGroup) + sshLine)
	p.plans("0 to add, 2 to change, 0 to destroy")
	p.apply()
	p.empty()
	if p.fake.On("www") != "web1" {
		t.Fatal(p.fake.On("www"))
	}

	p.ok("destroy", "-auto-approve")
	if p.fake.Get("web1") != nil || p.fake.Get("web2") != nil || p.fake.On("www") != "none" || p.fake.RulesOf("web") != nil {
		t.Fatal("something is left")
	}
}

func TestTheExample(t *testing.T) {
	text, err := os.ReadFile("../../examples/complete/main.tf")
	if err != nil {
		t.Fatal(err)
	}
	p := newPlace(t)
	p.file("main.tf", strings.Replace(string(text), `file("~/.ssh/id_ed25519.pub")`, `"`+key+`"`, 1))
	p.env = append(p.env, "TF_VAR_admin_network=203.0.113.0/24")
	p.ok("init") // the version it asks for is this one
	if out := p.apply(); !strings.Contains(out, "ssh = \"ssh debian@203.0.113.") {
		t.Fatal(out)
	}
	p.empty()
	p.ok("destroy", "-auto-approve")
}

// Nothing is to be known or written for it: the new VM has the address and the groups in the same apply.
func TestAVMMadeAnewHasItsAddressAgain(t *testing.T) {
	p := newPlace(t)
	p.write(group + address + named("web1", hasAddress+hasGroup))
	p.apply()
	at := p.is("rws_public_address.www")["address"]
	first := p.fake.Get("web1").Made
	p.ok("apply", "-auto-approve", "-replace=rws_vm.web1")
	p.empty()
	if v := p.fake.Get("web1"); v.Made == first || p.fake.On("www") != "web1" || p.is("rws_vm.web1")["public_address"] != at || len(v.Groups) != 1 {
		t.Fatalf("%+v", v)
	}
	// also under another name
	p.write(group + address + strings.Replace(named("web1", hasAddress+hasGroup), "name = \"web1\"", "name = \"web9\"", 1))
	p.apply()
	p.empty()
	if p.fake.On("www") != "web9" {
		t.Fatal(p.fake.On("www"))
	}
	// removed by someone else
	p.fake.Remove("web9")
	p.apply()
	p.empty()
	if p.fake.On("www") != "web9" {
		t.Fatal(p.fake.On("www"))
	}
}

func TestADynamicAddress(t *testing.T) {
	p := newPlace(t)
	p.write(named("web1", ""))
	p.apply()
	p.empty()
	had := p.is("rws_vm.web1")
	if had["public_address_kind"] != "dynamic" || !strings.HasPrefix(had["public_address"].(string), "198.51.100.") {
		t.Fatal(had)
	}
	p.fake.Move("web1")
	p.empty()
	p.fake.Move("web1")
	p.ok("apply", "-auto-approve", "-refresh-only")
	if is := p.is("rws_vm.web1"); is["public_address"] == had["public_address"] {
		t.Fatal(is)
	}
	if n := p.fake.Count("PATCH", ""); n != 0 {
		t.Fatal("asked for", n, "changes")
	}
	p.write(named("web1", "  dynamic_address = false\n"))
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	if is := p.is("rws_vm.web1"); is["public_address"] != nil || is["public_address_kind"] != nil {
		t.Fatal(is)
	}
	p.write(named("web1", "")) // left out, it stays
	p.empty()
	p.write(named("web1", "  power = \"stopped\"\n  dynamic_address = true\n"))
	p.apply()
	p.empty()
	p.write(named("web1", ""))
	p.apply()
	p.empty()
	if is := p.is("rws_vm.web1"); is["public_address_kind"] != "dynamic" {
		t.Fatal(is)
	}
}

func TestTwoAddressesChangePlaces(t *testing.T) {
	const two = address + "resource \"rws_public_address\" \"api\" { name = \"api\" }\n"
	const api = "  public_address_name = rws_public_address.api.name\n"
	p := newPlace(t)
	p.write(two + named("web1", hasAddress) + named("web2", api))
	p.apply()
	p.empty()
	p.write(two + named("web1", api) + named("web2", hasAddress))
	p.apply()
	p.empty()
	if p.fake.On("www") != "web2" || p.fake.On("api") != "web1" {
		t.Fatal(p.fake.On("www"), p.fake.On("api"))
	}
	p.write(two + named("web1", hasAddress) + named("web2", hasAddress))
	p.plans("One public address on two VMs")
}

// What someone else gave a VM stays; what the files gave it goes with the line.
func TestLinesLeftOut(t *testing.T) {
	p := newPlace(t)
	p.write(group + address + named("web1", ""))
	p.apply()
	p.fake.Lock()
	p.fake.Addresses["www"].VM, p.fake.VMs["web1"].Groups = "web1", []string{"web"}
	p.fake.Unlock()
	p.empty()
	p.write(group + address + strings.Replace(named("web1", ""), "= 1\n", "= 2\n", 1))
	p.apply()
	p.empty()
	if p.fake.On("www") != "web1" || len(p.fake.Get("web1").Groups) != 1 {
		t.Fatal("taken away")
	}
	p.write(group + address + named("web1", "  security_groups = []\n"))
	p.apply()
	p.empty()
	if len(p.fake.Get("web1").Groups) != 0 {
		t.Fatal("not closed")
	}
	p.write(group + address + named("web1", hasAddress+hasGroup))
	p.apply()
	p.empty()
	p.write(group + address + named("web1", ""))
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	if p.fake.On("www") != "" || len(p.fake.Get("web1").Groups) != 0 {
		t.Fatal("not taken back", p.fake.On("www"))
	}
	// the line and the thing go together
	p.write(group + address + named("web1", hasAddress+hasGroup))
	p.apply()
	p.write(named("web1", ""))
	p.apply()
	p.empty()
	if v := p.fake.Get("web1"); v.Dynamic == "" || len(v.Groups) != 0 || p.fake.On("www") != "none" || p.fake.RulesOf("web") != nil {
		t.Fatalf("%+v", v)
	}
}

func TestImportThemAll(t *testing.T) {
	p := newPlace(t)
	all := strings.Replace(group, "  ]", "    { protocol = \"icmp\", from = \"0.0.0.0/0\" },\n  ]", 1) + address + named("web1", hasAddress+hasGroup)
	p.write(all)
	p.apply()
	p.empty()
	for id, name := range map[string]string{"rws_public_address.www": "www", "rws_security_group.web": "web", "rws_vm.web1": "web1"} {
		p.ok("state", "rm", id)
		p.fails("tofu import "+strings.Split(id, ".")[0]+".<label> "+name, "apply", "-auto-approve")
		p.ok("import", id, name)
		p.empty()
	}
	p.fake.Forget()
	p.ok("state", "rm", "rws_public_address.www", "rws_security_group.web", "rws_vm.web1")
	p.write(`
import {
  to = rws_public_address.www
  id = "www"
}
import {
  to = rws_security_group.web
  id = "web"
}
import {
  to = rws_vm.web1
  id = "web1"
}
`)
	if out := p.ok("plan", "-generate-config-out=made.tf"); !strings.Contains(out, "3 to import, 0 to add, 0 to change, 0 to destroy") {
		t.Fatal(out)
	}
	p.apply()
	p.empty()
	for _, m := range []string{"POST", "PATCH", "DELETE"} {
		if n := p.fake.Count(m, ""); n != 0 {
			t.Fatal(m, n)
		}
	}
}

// The files of 0.2.0, at every kind of site and with a state of 0.2.0.
func TestFilesOfBefore(t *testing.T) {
	for _, site := range []int{fakeapi.SiteHasThem, fakeapi.SiteHasNone, fakeapi.OldCTM, fakeapi.OldAPI} {
		p := newPlace(t)
		p.site(site)
		p.write(named("web1", ""))
		p.apply()
		p.empty()
		text, err := os.ReadFile(p.dir + "/terraform.tfstate")
		if err != nil {
			t.Fatal(err)
		}
		var s map[string]any
		if err := json.Unmarshal(text, &s); err != nil {
			t.Fatal(err)
		}
		i := s["resources"].([]any)[0].(map[string]any)["instances"].([]any)[0].(map[string]any)
		for _, a := range []string{"public_address", "public_address_kind", "public_address_name", "dynamic_address", "security_groups"} {
			delete(i["attributes"].(map[string]any), a)
		}
		text, _ = json.Marshal(s)
		p.file("terraform.tfstate", string(text))
		p.empty()
		if out, code := p.run("plan", "-refresh=false", "-detailed-exitcode"); code != 0 {
			t.Fatal(site, out)
		}
		p.write(strings.Replace(named("web1", ""), "= 1\n", "= 2\n", 1))
		p.ok("apply", "-auto-approve", "-refresh=false")
		p.empty()
		p.fake.Lock()
		for _, r := range p.fake.Requests {
			if strings.Contains(r.Body, "dynamic_address") || strings.Contains(r.Body, "security_groups") {
				t.Error(site, r)
			}
		}
		p.fake.Unlock()
		p.ok("destroy", "-auto-approve")
	}
}

func TestASiteWithoutThem(t *testing.T) {
	for _, site := range []int{fakeapi.SiteHasNone, fakeapi.OldCTM, fakeapi.OldAPI} {
		p := newPlace(t)
		p.site(site)
		p.write(named("web1", ""))
		p.apply()
		p.write(group + named("web1", ""))
		p.plans("This site has no security groups")
		p.fails("This site has no security groups", "apply", "-auto-approve")
		p.write(address + named("web1", ""))
		p.plans("This site has no public addresses")
		p.fails("This site has no public addresses", "apply", "-auto-approve")
		for _, line := range []string{"  security_groups = [\"web\"]\n", "  public_address_name = \"www\"\n", "  dynamic_address = true\n"} {
			p.write(named("web1", line))
			p.fails("This site has no", "apply", "-auto-approve")
			p.fails("This site has no", "plan", "-replace=rws_vm.web1") // before the VM is lost
		}
		if v := p.fake.Get("web1"); v == nil || v.Made != 1 || p.fake.Count("PATCH", "")+p.fake.Count("DELETE", "") != 0 {
			t.Fatalf("%+v", v)
		}
		if site != fakeapi.OldAPI { // it is so already
			p.write(named("web1", "  security_groups = []\n  dynamic_address = false\n"))
			p.apply()
			p.empty()
		}
		p.write("data \"rws_tenant\" \"me\" {}\noutput \"n\" { value = \"has ${length(data.rws_tenant.me.features)}\" }\n" + named("web1", ""))
		if out := p.apply(); !strings.Contains(out, "has 0") {
			t.Fatal(out)
		}
		p.write(group + address + named("web1", hasGroup+hasAddress))
		p.ok("destroy", "-auto-approve") // whatever the files say
	}
}

func TestWhatAnApplySaysOfAVM(t *testing.T) {
	p := newPlace(t)
	p.fake.NoAnswer = true
	p.write(named("web1", ""))
	warned(t, p.apply(), "The VM web1 does not answer yet")
	p.empty()
	p.write(named("web1", "  security_groups = []\n  dynamic_address = false\n"))
	if out := p.apply(); strings.Contains(out, "Warning") {
		t.Fatal("nobody looked whether it answers\n", out)
	}
	p.write(strings.Replace(named("web1", ""), "= 1\n", "= 2\n", 1))
	warned(t, p.apply(), "The VM web1 does not answer yet")
	p.empty()

	p.fake.Lock()
	p.fake.NoAnswer, p.fake.NoLeg = false, true
	p.fake.Unlock()
	p.write(named("web2", ""))
	warned(t, p.apply(), "The VM web2 has no public address yet")
	p.empty()
}

// It is done and kept, so it is neither made anew nor asked for again.
func TestARouterThatDidNotConfirm(t *testing.T) {
	p := newPlace(t)
	for _, body := range []string{
		group, group + address, group + address + named("web1", hasGroup), group + address + named("web1", hasGroup+hasAddress),
		strings.Replace(group, "443", "80", 1) + address + named("web1", hasGroup+hasAddress), "",
	} {
		p.failNext("unconfirmed", "router 2 did not answer")
		p.write(body)
		out := p.apply()
		if body != "" { // in a destroy that is one of several
			warned(t, out, "router 2 did not answer")
		}
		p.empty()
	}
	p.fake.Fail(fakeapi.Fault{Method: "POST", Prefix: "/security_groups", Status: 502, Code: "unconfirmed"})
	p.write(group)
	p.fails("not_found", "apply", "-auto-approve") // it says that it is done, and it is not there
}

func TestRefusedAddressesAndGroups(t *testing.T) {
	p := newPlace(t)
	p.fake.Lock()
	p.fake.MaxStatic, p.fake.FreeMoving = 0, 0
	p.fake.Unlock()
	p.write(address)
	p.fails("(over_quota)", "apply", "-auto-approve")
	p.fake.Lock()
	p.fake.MaxStatic, p.fake.FreeStatic = 2, 0
	p.fake.Unlock()
	p.fails("(exhausted)", "apply", "-auto-approve")
	p.write(named("web1", ""))
	p.fails("dynamic_address = false", "apply", "-auto-approve")
	p.write(named("web1", "  dynamic_address = false\n  public_address_name = \"nobody\"\n"))
	p.fails("(not_found)", "apply", "-auto-approve")
	if p.fake.Count("POST", "/vms") != 1 || p.fake.Get("web1") != nil || p.is("rws_vm.web1") != nil {
		t.Fatal("a VM was asked for that cannot have its address")
	}
	p.write(named("web1", "  dynamic_address = false\n  security_groups = [\"nobody\"]\n"))
	p.fails("no security group nobody", "apply", "-auto-approve")

	rule := func(s string) string {
		return "resource \"rws_security_group\" \"web\" {\n name = \"web\"\n rules = [{ " + s + " }]\n}\n"
	}
	for want, s := range map[string]string{
		"attribute \"from\" is required":   `protocol = "tcp", port = 22`,
		"is in the network 203.0.113.0/24": `protocol = "tcp", port = 22, from = "203.0.113.5/24"`,
		"Not an IPv4 network":              `protocol = "tcp", port = 22, from = "203.0.113.7"`,
		"\"::/0\" is not one IPv4 network": `protocol = "tcp", port = 22, from = "::/0"`,
		"The rule has no port":             `protocol = "tcp", from = "0.0.0.0/0"`,
		"\"100-20\" is not a port":         `protocol = "udp", port = "100-20", from = "0.0.0.0/0"`,
		"\"65536\" is not a port":          `protocol = "udp", port = 65536, from = "0.0.0.0/0"`,
		"A rule for icmp has no port":      `protocol = "icmp", port = 1, from = "0.0.0.0/0"`,
		`one of: ["tcp" "udp" "icmp"]`:     `protocol = "all", port = 1, from = "0.0.0.0/0"`,
	} {
		p.write(rule(s))
		p.fails(want, "plan")
	}
	p.write(rule(`protocol = "tcp", port = "1-65535", from = "203.0.113.7/32"`))
	p.apply()
	p.empty()
	p.write("resource \"rws_security_group\" \"web\" {\n name = \"web\"\n rules = []\n}\n")
	p.apply()
	p.empty()
	if r := p.fake.RulesOf("web"); r == nil || len(r) != 0 {
		t.Fatal(r)
	}
}

func TestAnAttachThatFails(t *testing.T) {
	p := newPlace(t)
	p.write(address + named("web1", ""))
	p.apply()
	p.write(address + named("web1", hasAddress))
	p.failNext("refused", "not now")
	p.fails("not now", "apply", "-auto-approve")
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	// a new VM is there all the same, and can be kept
	p.write(address + named("web1", "") + named("web2", hasAddress))
	p.fake.Fail(fakeapi.Fault{Method: "PATCH", Prefix: "/public_addresses", Status: 502, Code: "refused"},
		fakeapi.Fault{Method: "PATCH", Prefix: "/public_addresses", Status: 502, Code: "refused"})
	p.fails("without its public address www", "apply", "-auto-approve")
	p.ok("untaint", "rws_vm.web2")
	made := p.fake.Get("web2").Made
	p.apply()
	p.empty()
	if p.fake.Get("web2").Made != made || p.fake.On("www") != "web2" {
		t.Fatal(p.fake.On("www"))
	}
}

func TestAddressesAndGroupsListed(t *testing.T) {
	p := newPlace(t)
	p.write(group + address + named("web1", hasAddress+hasGroup))
	p.apply()
	p.write(group + address + named("web1", hasAddress+hasGroup) + `
data "rws_public_addresses" "all" {}
data "rws_security_groups" "all" {}
data "rws_vms" "all" {}
data "rws_tenant" "me" {}
output "a" { value = join(" ", [for a in data.rws_public_addresses.all.public_addresses : "${a.name}/${a.vm}/${a.status}"]) }
output "p" { value = join(" ", [for p in data.rws_public_addresses.all.pools : "${p.name}=${p.free}of${p.total}"]) }
output "g" { value = join(" ", [for g in data.rws_security_groups.all.security_groups : "${g.name}/${length(g.rules)}/${g.vms[0]}"]) }
output "v" { value = join(" ", [for v in data.rws_vms.all.vms : "${v.public_address_name}/${v.public_address_kind}/${v.security_groups[0]}/${v.dynamic_address}"]) }
output "t" { value = join(" ", data.rws_tenant.me.features) }
`)
	out := p.apply()
	for _, want := range []string{"www/web1/attached", "dynamic=8of8 static=7of8", "web/2/web1", "www/static/web/true", "public_addresses security_groups"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is not in\n%s", want, out)
		}
	}
	p.empty()
}

func TestAnInterruptedAddress(t *testing.T) {
	p := newPlace(t)
	p.fake.Work = 4e9
	p.write(address)
	p.interrupt()
	if is := p.is("rws_public_address.www"); is == nil {
		t.Fatal("not in the state")
	}
	p.empty() // while it is still being made
	p.fake.Lock()
	p.fake.Work = 0
	p.fake.Unlock()
	p.ok("destroy", "-auto-approve")
	if p.fake.On("www") != "none" || p.fake.Count("POST", "") != 1 {
		t.Fatal("left behind")
	}
}
