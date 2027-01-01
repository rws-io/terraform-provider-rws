package acceptance

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rws-io/terraform-provider-rws/internal/fakeapi"
)

const zone = `
resource "rws_dns_zone" "main" { name = "acme.example.com" }
`

func record(label, name, typ, rest string) string {
	return fmt.Sprintf("resource \"rws_dns_record\" %q {\n  zone = rws_dns_zone.main.name\n  name = %q\n  type = %q\n%s\n}\n", label, name, typ, rest)
}

func TestAZoneAndItsRecords(t *testing.T) {
	p := newPlace(t)
	out := "output \"at\" { value = \"${rws_dns_record.www.fqdn} ${rws_dns_zone.main.server} ${rws_dns_zone.main.nameservers[0]}\" }\n"
	all := address + zone +
		record("www", "www", "A", "values = [rws_public_address.www.address]") +
		record("apex", "@", "MX", `values = ["20 b.example.net", "10 a.example.net"]`) +
		record("text", "@", "TXT", `values = ["v=spf1 \"x\" -all", "two"]`) +
		record("srv", "_https._tcp", "SRV", "values = [\"10 5 443 web.example.net\"]\n ttl = 60") +
		record("any", "*.dev", "AAAA", `values = ["2001:db8::1"]`) +
		record("docs", "docs", "CNAME", `values = ["www.acme.example.com"]`) + out
	p.write(all)
	if said := p.apply(); !strings.Contains(said, `at = "www.acme.example.com 192.0.2.53 ns.cloud.example.com"`) {
		t.Fatal(said)
	}
	p.empty()
	at := p.is("rws_public_address.www")["address"]
	r := p.fake.RecordAt(fakeapi.GivenDomain, "www", "A")
	if r.TTL != 300 || !slices.Equal(r.Values, []string{at.(string)}) || p.fake.RecordAt(fakeapi.GivenDomain, "_https._tcp", "SRV").TTL != 60 ||
		p.fake.RecordAt(fakeapi.GivenDomain, "@", "TXT").Values[1] != `v=spf1 "x" -all` || p.fake.RecordAt(fakeapi.GivenDomain, "*.dev", "AAAA") == nil {
		t.Fatal(r)
	}

	// in place: the values, and the seconds
	p.write(strings.Replace(all, "values = [rws_public_address.www.address]", "values = [\"192.0.2.9\"]\n ttl = 30", 1))
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	if now := p.fake.RecordAt(fakeapi.GivenDomain, "www", "A"); now.Made != r.Made || now.TTL != 30 || now.Values[0] != "192.0.2.9" {
		t.Fatal(now)
	}
	// another name or type is another record
	p.write(strings.Replace(all, `"docs"
  type`, `"help"
  type`, 1))
	p.plans("1 to add, 1 to change, 1 to destroy")
	p.apply()
	p.empty()
	if p.fake.RecordAt(fakeapi.GivenDomain, "docs", "CNAME") != nil || p.fake.RecordAt(fakeapi.GivenDomain, "help", "CNAME") == nil {
		t.Fatal("not moved")
	}
	p.ok("destroy", "-auto-approve")
	if p.fake.HasZone(fakeapi.GivenDomain) {
		t.Fatal("still there")
	}
}

func TestTheSameDNSWrittenAnotherWay(t *testing.T) {
	plain := zone + record("www", "www", "AAAA", `values = ["2001:db8::1", "2001:db8::2"]`) + record("mail", "@", "MX", `values = ["10 mail.example.net"]`)
	other := strings.Replace(zone, "acme.example.com", "Acme.Example.com.", 1) +
		record("www", "WWW.acme.example.com.", "AAAA", `values = ["2001:DB8:0::2", "2001:db8::1"]`) +
		record("mail", "acme.example.com", "MX", `values = ["010  Mail.example.net."]`)
	for _, ways := range [][2]string{{plain, other}, {other, plain}} {
		p := newPlace(t)
		p.write(ways[0])
		p.apply()
		p.empty()
		if r := p.fake.RecordAt(fakeapi.GivenDomain, "www", "AAAA"); r == nil || r.Values[1] != "2001:db8::2" ||
			p.fake.RecordAt(fakeapi.GivenDomain, "@", "MX").Values[0] != "10 mail.example.net" {
			t.Fatal(r)
		}
		p.fake.Forget()
		p.write(ways[1])
		p.empty()
		// a real change beside it
		p.write(strings.Replace(ways[1], "::1\"", "::3\"", 1))
		p.plans("0 to add, 1 to change, 0 to destroy")
		p.apply()
		p.empty()
	}
}

func TestWhatIsNoRecord(t *testing.T) {
	p := newPlace(t)
	for want, wrong := range map[string]string{
		"is not an IPv4 address":            record("r", "www", "A", `values = ["web"]`),
		"is not an IPv6 address":            record("r", "www", "AAAA", `values = ["192.0.2.1"]`),
		"is not written as":                 record("r", "www", "MX", `values = ["mail.example.net"]`),
		"not the full name of a host":       record("r", "www", "CNAME", `values = ["web"]`),
		"A CNAME has one value":             record("r", "www", "CNAME", `values = ["a.example.net", "b.example.net"]`),
		"The zone itself cannot be a CNAME": record("r", "@", "CNAME", `values = ["a.example.net"]`),
		"1 to 2048 characters":              record("r", "www", "TXT", `values = [""]`),
		"value must be between 30 and 8640": record("r", "www", "A", "values = [\"192.0.2.1\"]\n ttl = 5"),
		"at least 1 elements":               record("r", "www", "A", `values = []`),
		"is not a name in a zone":           record("r", "a b", "A", `values = ["192.0.2.1"]`),
		"value must be one of":              record("r", "www", "NS", `values = ["ns.example.net"]`),
		"is not a domain of two parts":      `resource "rws_dns_zone" "z" { name = "acme" }`,
	} {
		p.write(zone + wrong)
		p.fails(want, "plan")
	}
}

func TestWhatRWSRefusesOfDNS(t *testing.T) {
	p := newPlace(t)
	p.write(`resource "rws_dns_zone" "other" { name = "other.example.org" }`)
	p.fails("acme may not have a zone other.example.org", "apply", "-auto-approve")
	if p.is("rws_dns_zone.other") != nil {
		t.Fatal("one that was not made is in the state")
	}
	p.write(zone + record("www", "www", "A", `values = ["192.0.2.1"]`))
	p.apply()
	p.write(zone + record("www", "www", "A", `values = ["192.0.2.1"]`) + record("c", "www", "CNAME", `values = ["a.example.net"]`))
	p.fails("a CNAME is the only record of its name", "apply", "-auto-approve")
	p.write(zone + record("www", "www", "A", `values = ["192.0.2.1"]`) + record("again", "www", "A", `values = ["192.0.2.2"]`))
	p.fails("tofu import rws_dns_record.<label> acme.example.com/www/A", "apply", "-auto-approve")
	if r := p.fake.RecordAt(fakeapi.GivenDomain, "www", "A"); r.Values[0] != "192.0.2.1" {
		t.Fatal("another's was changed")
	}
	p.write(zone + `resource "rws_dns_record" "r" {
  zone = "dev.acme.example.com"
  name = "www"
  type = "A"
  values = ["192.0.2.1"]
}`)
	p.fails("the tenant has no zone dev.acme.example.com", "apply", "-auto-approve")
}

func TestAZoneWithRecordsOfOthers(t *testing.T) {
	p := newPlace(t)
	p.write(zone + record("www", "www", "A", `values = ["192.0.2.1"]`))
	p.apply()
	p.fake.PutRecord(fakeapi.GivenDomain, "theirs", "A", "192.0.2.7")
	p.empty()
	p.fails("force_destroy = true", "destroy", "-auto-approve")
	if p.fake.RecordAt(fakeapi.GivenDomain, "theirs", "A") == nil || p.is("rws_dns_zone.main") == nil {
		t.Fatal("something of it is gone")
	}
	p.write("resource \"rws_dns_zone\" \"main\" {\n  name = \"acme.example.com\"\n  force_destroy = true\n}\n")
	p.fake.Forget()
	p.apply()
	if p.fake.Count("POST", "/dns")+p.fake.Count("DELETE", "/dns") != 0 {
		t.Fatal("asked for more than the state")
	}
	p.empty()
	p.ok("destroy", "-auto-approve")
	if p.fake.HasZone(fakeapi.GivenDomain) {
		t.Fatal("still there")
	}
}

func TestDNSIsImported(t *testing.T) {
	p := newPlace(t)
	p.write(zone + record("www", "www", "A", `values = ["192.0.2.2", "192.0.2.1"]`) + record("any", "*", "TXT", `values = ["x"]`))
	p.apply()
	if err := os.Remove(filepath.Join(p.dir, "terraform.tfstate")); err != nil {
		t.Fatal(err)
	}
	p.ok("import", "rws_dns_zone.main", "acme.example.com")
	p.ok("import", "rws_dns_record.www", "acme.example.com/www/a")
	p.ok("import", "rws_dns_record.any", "acme.example.com/*/TXT")
	p.empty()
	p.write(zone + record("www", "www", "A", `values = ["192.0.2.2", "192.0.2.1"]`) + record("any", "*", "TXT", `values = ["x"]`) + record("more", "m", "A", `values = ["192.0.2.1"]`))
	p.fails("<zone>/<name>/<type>", "import", "rws_dns_record.more", "www.acme.example.com")
}

func TestTheDNSServerThatDoesNotAnswer(t *testing.T) {
	p := newPlace(t)
	www := func(at string) string { return zone + record("www", "www", "A", `values = ["`+at+`"]`) }
	p.write(zone)
	p.failNext("unconfirmed", "the DNS server did not answer")
	p.apply() // it is there
	p.write(www("192.0.2.1"))
	p.failNext("unconfirmed", "the DNS server did not answer")
	p.apply()
	p.empty()
	made := p.fake.RecordAt(fakeapi.GivenDomain, "www", "A").Made
	p.write(www("192.0.2.2"))
	p.failNext("unconfirmed", "the DNS server did not answer")
	p.apply()
	p.empty()
	if r := p.fake.RecordAt(fakeapi.GivenDomain, "www", "A"); r.Made != made || r.Values[0] != "192.0.2.2" {
		t.Fatal(r)
	}
	// said to be done, and is not
	p.fake.Lock()
	p.fake.Forgets = true
	p.fake.Unlock()
	p.write(www("192.0.2.3"))
	p.fails("the record is not as asked", "apply", "-auto-approve")
	p.plans("0 to add, 1 to change, 0 to destroy")

	// down, said in the old way and in a code of its own: nothing is forgotten
	p.write(www("192.0.2.2"))
	for _, code := range []string{"unsupported", "unavailable"} {
		p.fake.Lock()
		p.fake.DNSDown = code
		p.fake.Unlock()
		p.fails("the DNS server is down", "plan")
		p.fake.Lock()
		p.fake.DNSDown = ""
		p.fake.Unlock()
		p.empty()
	}
	// what is asked for meanwhile is not made, and not in the state
	p.fake.Lock()
	p.fake.DNSDown = "unavailable"
	p.fake.Unlock()
	p.write(zone + record("www", "www", "A", `values = ["192.0.2.2"]`) + record("more", "more", "A", `values = ["192.0.2.2"]`))
	p.fails("does not answer now", "apply", "-auto-approve", "-refresh=false")
	p.fake.Lock()
	p.fake.DNSDown = ""
	p.fake.Unlock()
	if p.is("rws_dns_record.more") != nil {
		t.Fatal("one that was not made is in the state")
	}
	p.write(www("192.0.2.2"))
	p.failNext("unconfirmed", "the DNS server did not answer")
	p.write(zone)
	p.apply()
	if p.fake.RecordAt(fakeapi.GivenDomain, "www", "A") != nil {
		t.Fatal("still there")
	}
}

func TestASiteWithoutDNS(t *testing.T) {
	for kind, why := range map[int]string{fakeapi.SiteHasNone: "lab has no DNS", fakeapi.OldCTM: "lab has no DNS", fakeapi.OldAPI: "this RWS has no DNS for its tenants yet"} {
		p := newPlace(t)
		p.site(kind)
		p.write(zone)
		out := p.ok("plan")
		warned(t, out, "This site has no DNS now")
		warned(t, out, why)
		p.fails(why, "apply", "-auto-approve")
	}
	p := newPlace(t)
	p.fake.DNSDown = "unsupported"
	p.write(zone + "data \"rws_tenant\" \"me\" {}\noutput \"domains\" { value = data.rws_tenant.me.domains[0] }\n")
	warned(t, p.ok("plan"), "the DNS server is down")
	p.fake.Lock()
	p.fake.DNSDown = ""
	p.fake.Unlock()
	if out := p.apply(); !strings.Contains(out, `domains = "acme.example.com"`) {
		t.Fatal(out)
	}
}

func TestARecordGoneElsewhere(t *testing.T) {
	p := newPlace(t)
	p.write(zone + record("www", "www", "A", `values = ["192.0.2.1"]`))
	p.apply()
	p.fake.Lock()
	delete(p.fake.Zones, fakeapi.GivenDomain)
	p.fake.Unlock()
	p.plans("2 to add, 0 to change, 0 to destroy")
	p.apply()
	p.empty()
	p.fake.Lock()
	delete(p.fake.Zones, fakeapi.GivenDomain)
	p.fake.Unlock()
	p.ok("destroy", "-auto-approve")
}

// TestRealAPIDNS makes, changes and removes a zone, provider-test in the first domain that the tenant was given, and its
// records, at the API that the environment names, as TestRealAPI.
func TestRealAPIDNS(t *testing.T) {
	endpoint := os.Getenv("RWS_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("RWS_TEST_ENDPOINT is not set")
	}
	p := placeAt(t, endpoint, os.Getenv("RWS_TEST_ACCESS_KEY"), os.Getenv("RWS_TEST_SECRET_KEY"))
	const me = "data \"rws_tenant\" \"me\" {}\n"
	p.write(me + "output \"has\" { value = join(\" \", concat(data.rws_tenant.me.features, [\"domains:${length(data.rws_tenant.me.domains)}\"])) }\n")
	if out := p.apply(); !strings.Contains(out, "dns") || strings.Contains(out, "domains:0") {
		t.Skip("this site has no DNS, or the tenant no domain")
	}
	t.Cleanup(func() {
		if out, code := p.run("destroy", "-auto-approve"); code != 0 {
			t.Errorf("destroy: %s", out)
		}
	})
	zone := me + "resource \"rws_dns_zone\" \"main\" { name = \"provider-test.${data.rws_tenant.me.domains[0]}\" }\n"
	step := func(what, text string) {
		t.Helper()
		p.write(text)
		if out, code := p.run("apply", "-auto-approve"); code != 0 {
			t.Fatalf("%s: %s", what, out)
		}
		p.empty()
		t.Logf("%s: done", what)
	}
	all := record("www", "www", "A", `values = ["192.0.2.2", "192.0.2.1"]`) + record("six", "*.dev", "AAAA", `values = ["2001:DB8:0::1"]`) +
		record("mail", "@", "MX", `values = ["010 Mail.example.net."]`) + record("text", "@", "TXT", `values = ["v=spf1 \"x\" -all; \\ y"]`) +
		record("srv", "_https._tcp", "SRV", `values = ["10 5 443 web.example.net"]`) + record("docs", "Docs", "CNAME", `values = ["www.example.net."]`)
	step("zone and records", zone+all)
	step("values and ttl", zone+strings.Replace(all, `"192.0.2.2", "192.0.2.1"]`, "\"192.0.2.3\"]\n ttl = 60", 1))
	name, _ := p.is("rws_dns_zone.main")["name"].(string)
	for id, what := range map[string]string{"rws_dns_zone.main": name, "rws_dns_record.six": name + "/*.dev/AAAA", "rws_dns_record.text": name + "/@/TXT"} {
		p.ok("state", "rm", id)
		p.ok("import", id, what)
	}
	p.empty()
	p.write(zone + all + record("also", "www", "CNAME", `values = ["a.example.net"]`))
	p.fails("(taken)", "apply", "-auto-approve")
	p.write(zone + `resource "rws_dns_zone" "other" { name = "provider-test.example.org" }`)
	p.fails("was not made", "apply", "-auto-approve")
	step("all away", me)
}
