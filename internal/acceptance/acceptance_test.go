// Package acceptance runs the built provider with a real tofu. TF_ACC=1 turns it on.
//
// It speaks to the fake in internal/fakeapi, or, for the tests that can, to a real API when RWS_TEST_ENDPOINT,
// RWS_TEST_ACCESS_KEY and RWS_TEST_SECRET_KEY are set. RWS_TEST_TOFU is the tofu to run, else the one on the PATH.
// RWS_TEST_MIRROR is a mirror that has the provider already, such as a release's zips; else it is built.
package acceptance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rws-io/terraform-provider-rws/internal/fakeapi"
)

var tofu, mirror string

func TestMain(m *testing.M) {
	if os.Getenv("TF_ACC") == "" {
		fmt.Println("acceptance tests skipped: TF_ACC is not set")
		os.Exit(0)
	}
	os.Exit(run(m))
}

func run(m *testing.M) int {
	if tofu = os.Getenv("RWS_TEST_TOFU"); tofu == "" {
		tofu = "tofu"
	}
	if mirror = os.Getenv("RWS_TEST_MIRROR"); mirror != "" {
		return m.Run()
	}
	var err error
	if mirror, err = os.MkdirTemp("", "rws-mirror"); err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(mirror) }()
	if out, err := exec.Command("../../scripts/install-local", mirror).CombinedOutput(); err != nil {
		fmt.Printf("%s%v\n", out, err)
		return 1
	}
	return m.Run()
}

type place struct {
	t    *testing.T
	dir  string
	env  []string
	fake *fakeapi.Server // nil against a real API
}

const head = `
terraform {
  required_providers {
    rws = { source = "rws-io/rws" }
  }
}
`

// newPlace is a directory with the provider installed from the mirror, against a new fake.
func newPlace(t *testing.T) *place {
	t.Helper()
	f := fakeapi.New()
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	p := placeAt(t, s.URL, fakeapi.AccessKey, fakeapi.SecretKey)
	p.fake = f
	return p
}

func placeAt(t *testing.T, endpoint, access, secret string) *place {
	t.Helper()
	p := &place{t: t, dir: t.TempDir()}
	rc := filepath.Join(p.dir, "test.tofurc")
	p.file("test.tofurc", fmt.Sprintf("provider_installation {\n  filesystem_mirror {\n    path = %q\n  }\n}\n", mirror))
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TF_") && !strings.HasPrefix(e, "RWS_") {
			p.env = append(p.env, e)
		}
	}
	p.env = append(p.env, "TF_CLI_CONFIG_FILE="+rc, "TF_IN_AUTOMATION=1", "CHECKPOINT_DISABLE=1",
		"RWS_ENDPOINT="+endpoint, "RWS_ACCESS_KEY="+access, "RWS_SECRET_KEY="+secret)
	p.write("")
	p.ok("init")
	return p
}

func (p *place) file(name, text string) {
	p.t.Helper()
	if err := os.WriteFile(filepath.Join(p.dir, name), []byte(text), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

func (p *place) write(body string) { p.t.Helper(); p.file("main.tf", head+body) }

func (p *place) command(args ...string) (*exec.Cmd, *bytes.Buffer) {
	var out bytes.Buffer
	c := exec.Command(tofu, append(args, "-no-color")...)
	c.Dir, c.Env, c.Stdout, c.Stderr = p.dir, p.env, &out, &out
	return c, &out
}

func (p *place) run(args ...string) (string, int) {
	p.t.Helper()
	c, out := p.command(args...)
	err := c.Run()
	if exit := new(exec.ExitError); err != nil && !errors.As(err, &exit) {
		p.t.Fatal(err)
	}
	return out.String(), c.ProcessState.ExitCode()
}

func (p *place) ok(args ...string) string {
	p.t.Helper()
	out, code := p.run(args...)
	if code != 0 {
		p.t.Fatalf("tofu %v: exit %d\n%s", args, code, out)
	}
	return out
}

// fails runs what must fail, and checks what it says. Lines are joined: tofu wraps them.
func (p *place) fails(want string, args ...string) {
	p.t.Helper()
	out, code := p.run(args...)
	flat := strings.Join(strings.Fields(strings.ReplaceAll(out, "│", " ")), " ")
	if code != 1 || !strings.Contains(flat, want) {
		p.t.Fatalf("tofu %v: exit %d, want 1 and %q\n%s", args, code, want, out)
	}
}

func (p *place) apply() string { p.t.Helper(); return p.ok("apply", "-auto-approve") }

func (p *place) empty() {
	p.t.Helper()
	if out, code := p.run("plan", "-detailed-exitcode"); code != 0 {
		p.t.Fatalf("the plan is not empty: exit %d\n%s", code, out)
	}
}

func (p *place) plans(want string) {
	p.t.Helper()
	out, code := p.run("plan", "-detailed-exitcode")
	if code != 2 || !strings.Contains(out, want) {
		p.t.Fatalf("exit %d, want a plan with %q\n%s", code, want, out)
	}
}

// vm is the VM in the state; nil when there is none.
func (p *place) vm() map[string]any {
	p.t.Helper()
	var s struct {
		Values struct {
			RootModule struct {
				Resources []struct {
					Type    string
					Tainted bool
					Values  map[string]any
				}
			} `json:"root_module"`
		}
	}
	if err := json.Unmarshal([]byte(p.ok("show", "-json")), &s); err != nil {
		p.t.Fatal(err)
	}
	for _, r := range s.Values.RootModule.Resources {
		if r.Type == "rws_vm" {
			r.Values["tainted"] = r.Tainted
			return r.Values
		}
	}
	return nil
}

func vm(name, rest string) string {
	return fmt.Sprintf("resource \"rws_vm\" \"demo\" {\n  name = %q\n%s\n}\n", name, rest)
}

// bare says of nobody that they log in, which is refused for a new VM
const bare = `
  image  = "debian-13"
  cores  = 1
  memory = "1024M"
  disk   = "10G"
`

const small = bare + "  tenant_keys = true\n"

// a whole key: Proxmox refuses another, once the VM is half made
const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINovesILIKWKfXNyA3YZyhCURCtq34OZTBzT7/LCMTtl test"

const withKey = "\n ssh_public_key = \"" + key + "\"\n"

// All that are there are listed, one that this configuration did not make too, and nothing is to change
func TestVMs(t *testing.T) {
	const list = `
data "rws_vms" "all" {}
output "list" { value = join(" ", [for v in data.rws_vms.all.vms : "${v.name}=${v.status}/${v.cores}/${v.memory}/${v.address}/${v.user}/${v.tenant_keys}/${v.ssh_public_key == null ? "none" : v.ssh_public_key}"]) }
output "count" { value = "there are ${length(data.rws_vms.all.vms)}" }
`
	p := newPlace(t)
	p.write(list)
	if out := p.apply(); !strings.Contains(out, "there are 0") {
		t.Fatal(out)
	}
	p.write(vm("demo", small))
	p.apply()
	p.write(vm("demo", small) + list)
	if out := p.apply(); !strings.Contains(out, "there are 1") || !strings.Contains(out, "demo=running/1/1024M/10.0.0.10/debian/true/none") {
		t.Fatal(out)
	}
	p.empty()
	p.write(vm("demo", bare+withKey) + list)
	p.apply()
	if out := p.apply(); !strings.Contains(out, "/debian/false/"+key) {
		t.Fatal(out)
	}
	p.fake.Lock()
	p.fake.Silent = true
	p.fake.Unlock()
	p.write("output \"unsaid\" { value = data.rws_vms.all.vms[0].tenant_keys == null && data.rws_vms.all.vms[0].ssh_public_key == null }\ndata \"rws_vms\" \"all\" {}\n" +
		vm("demo", bare+withKey))
	if out := p.apply(); !strings.Contains(out, "unsaid = true") {
		t.Fatal(out)
	}
}

func TestLife(t *testing.T) {
	p := newPlace(t)
	p.fake.Dated = true
	p.write(vm("demo", bare+"\n ssh_public_key = \""+key+"\\n\"") + `
data "rws_images" "all" {}
data "rws_tenant" "me" {}
output "found" { value = "${data.rws_images.all.images[1].latest} ${data.rws_tenant.me.tenant} ${data.rws_tenant.me.quota[1].limit} ${data.rws_tenant.me.network.cidr}" }
`)
	if out := p.apply(); !strings.Contains(out, "debian-13 acme 8G 10.0.0.0/24") {
		t.Fatal(out)
	}
	p.empty()
	got := p.vm()
	if got["image"] != "debian-13" || got["memory"] != "1024M" || got["address"] != "10.0.0.10" || got["user"] != "debian" ||
		got["node"] != "n1" || got["status"] != "running" || got["power"] != "running" {
		t.Fatal(got)
	}
	if k := p.fake.Get("demo").SSHKey; k != key {
		t.Fatalf("the key went as %q", k)
	}

	// other ways to write the same
	p.write(vm("demo", strings.Replace(bare, "1024M", "1G", 1)+"\n ssh_public_key = \""+strings.Replace(key, "test", "another comment", 1)+"\""))
	p.ok("apply", "-auto-approve", "-refresh=false") // drops the output
	p.empty()
	if n := p.fake.Count("PATCH", ""); n != 0 {
		t.Fatal("nothing was to be changed", n)
	}

	// in place
	big := "\n image = \"debian-13\"\n cores = 2\n memory = \"2G\"\n disk = \"20G\"\n ssh_public_key = \"" + key + "\""
	p.write(vm("demo", big+"\n power = \"stopped\""))
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	is := p.fake.Get("demo")
	if is.Made != 1 || is.Cores != 2 || is.Memory != "2G" || is.Disk != "20G" || is.Power != "stopped" || p.vm()["status"] != "stopped" {
		t.Fatalf("%+v", is)
	}
	p.write(vm("demo", big))
	p.apply()
	p.empty()
	if is = p.fake.Get("demo"); is.Made != 1 || is.Power != "running" {
		t.Fatalf("%+v", is)
	}

	// a smaller disk, at plan time; not for a VM that is made anew
	shrunk := strings.Replace(big, "20G", "10G", 1)
	p.write(vm("demo", shrunk))
	p.plans("A disk does not shrink")
	p.fails("Nothing was changed at this VM", "apply", "-auto-approve")
	if is = p.fake.Get("demo"); is.Made != 1 || is.Disk != "20G" {
		t.Fatalf("%+v", is)
	}
	p.write(vm("demo2", shrunk))
	p.plans("1 to add, 0 to change, 1 to destroy")

	// the image pinned to the one it has is no change; another one is
	p.write(vm("demo", strings.Replace(big, "debian-13", "debian-13-20261217", 1)))
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	p.write(vm("demo", strings.Replace(big, "debian-13", "debian-13-20261101", 1)))
	p.plans("forces replacement")
	p.apply()
	p.empty()
	if is = p.fake.Get("demo"); is.Made != 2 {
		t.Fatalf("%+v", is)
	}

	p.write("")
	p.apply()
	if p.fake.Get("demo") != nil {
		t.Fatal("still there")
	}
}

// What the files say of a VM never stands in the way of its end.
func TestDestroyWhateverTheFilesSay(t *testing.T) {
	smaller := strings.Replace(small, "10G", "5G", 1)
	p := newPlace(t)
	p.write(vm("demo", small))
	p.apply()
	p.write(vm("demo", smaller))
	p.ok("destroy", "-auto-approve")
	if p.fake.Get("demo") != nil {
		t.Fatal("still there")
	}
	// one that is made anew may be smaller, whatever makes it so
	p.write(vm("demo", small))
	p.apply()
	p.write(vm("demo", smaller))
	p.ok("apply", "-auto-approve", "-replace=rws_vm.demo")
	p.empty()
	p.write(vm("demo", strings.Replace(smaller, "5G", "4G", 1)))
	p.ok("taint", "rws_vm.demo")
	p.apply()
	p.empty()
	if v := p.fake.Get("demo"); v.Made != 4 || v.Disk != "4G" {
		t.Fatalf("%+v", v)
	}
	// a VM that could not be made again is not destroyed first: the plan refuses, and says how to destroy it
	p.write(vm("demo", bare))
	p.fails("tofu destroy -refresh=false", "plan", "-replace=rws_vm.demo")
	p.write(vm("other", bare))
	p.fails("tofu destroy -refresh=false", "destroy", "-auto-approve")
	p.ok("destroy", "-auto-approve", "-refresh=false")
	if p.fake.Get("demo") != nil {
		t.Fatal("still there")
	}
}

func TestReplacedByNameAndKey(t *testing.T) {
	p := newPlace(t)
	p.write(vm("one", small))
	p.apply()
	p.write(vm("two", small))
	p.apply()
	p.empty()
	if p.fake.Get("one") != nil || p.fake.Get("two") == nil {
		t.Fatal("not replaced")
	}
	p.write(vm("two", small+"\n ssh_public_key = \""+key+"\""))
	p.plans("forces replacement")
}

func TestMadeStopped(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small+"\n power = \"stopped\""))
	p.apply()
	p.empty()
	if v := p.fake.Get("demo"); v.Status != "stopped" {
		t.Fatalf("%+v", v)
	}
}

func TestImport(t *testing.T) {
	p := newPlace(t)
	p.fake.Dated = true
	p.write(vm("demo", small+"\n ssh_public_key = \""+key+"\""))
	p.apply()
	p.ok("state", "rm", "rws_vm.demo")
	p.fails("tofu import rws_vm.<label> demo", "apply", "-auto-approve") // the name is taken
	p.ok("import", "rws_vm.demo", "demo")
	p.empty()
	if v := p.fake.Get("demo"); v.Made != 1 || p.fake.Count("PATCH", "") != 0 {
		t.Fatalf("%+v", v)
	}
	p.ok("state", "rm", "rws_vm.demo")
	p.write(vm("demo", small))
	p.ok("import", "rws_vm.demo", "demo")
	p.empty()
	p.ok("state", "rm", "rws_vm.demo")
	p.fails("non-existent remote object", "import", "rws_vm.demo", "nobody")
}

// An API that does not say who logs in: what the files say is noted, and is no reason to make a VM anew.
func TestAnAPIThatDoesNotSayTheKeys(t *testing.T) {
	p := newPlace(t)
	p.fake.Silent = true
	p.write(vm("demo", bare+withKey))
	p.apply()
	p.empty()
	p.ok("state", "rm", "rws_vm.demo")
	p.ok("import", "rws_vm.demo", "demo")
	p.plans("is not checked")
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	if p.vm()["ssh_public_key"] != key {
		t.Fatal(p.vm())
	}
	p.write(vm("demo", bare+strings.Replace(withKey, "tl test", "tm test", 1)))
	p.plans("forces replacement")

	p.ok("state", "rm", "rws_vm.demo")
	p.write(vm("demo", bare))
	p.ok("import", "rws_vm.demo", "demo")
	p.empty()
	p.write(vm("demo", small))
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	if v := p.fake.Get("demo"); v.Made != 1 || p.fake.Count("PATCH", "") != 0 {
		t.Fatalf("%+v", v)
	}
}

func TestNobodyCouldLogIn(t *testing.T) {
	const nobody = "Nobody could log in to the VM"
	p := newPlace(t)
	p.write(vm("demo", bare))
	p.fails(nobody, "plan")
	p.write(vm("demo", bare+"\n tenant_keys = false"))
	p.fails(nobody, "plan")
	p.write(vm("demo", small))
	p.apply()
	p.write(vm("demo", bare)) // left out, it keeps them
	p.empty()
	p.write(vm("demo2", bare)) // but a new VM has none
	p.fails(nobody, "plan")
	p.write(vm("demo", bare+"\n tenant_keys = false"))
	p.fails(nobody, "apply", "-auto-approve")
	if v := p.fake.Get("demo"); v == nil || v.Made != 1 || p.fake.Count("DELETE", "") != 0 {
		t.Fatalf("it was destroyed first: %+v", v)
	}
	// a key that is known only once something else is made
	p.write("resource \"terraform_data\" \"key\" { input = \"" + key + "\" }\n" +
		"resource \"rws_vm\" \"late\" {\n name = \"late\"\n" + bare + " ssh_public_key = terraform_data.key.output\n}\n" + vm("demo", bare))
	p.apply()
	p.empty()
	if v := p.fake.Get("late"); v == nil || v.SSHKey != key || v.TenantKeys {
		t.Fatalf("%+v", v)
	}
}

func TestWhoLogsIn(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", bare+withKey))
	p.apply()
	p.empty()
	p.fake.Lock()
	for _, r := range p.fake.Requests {
		if r.Method == "POST" && strings.Contains(r.Body, "tenant_keys") {
			t.Error("tenant_keys was sent:", r.Body)
		}
	}
	p.fake.Unlock()
	if p.vm()["tenant_keys"] != false {
		t.Fatal(p.vm())
	}
	p.write(vm("demo", bare)) // left out, it keeps its key
	p.empty()
	p.write(vm("demo", bare+withKey+" tenant_keys = false"))
	p.empty()
	p.write(vm("demo", small+withKey))
	p.plans("forces replacement")
	p.apply()
	p.empty()
	p.write(vm("demo", bare+withKey+" tenant_keys = false"))
	p.plans("1 to add, 0 to change, 1 to destroy")
	p.apply()
	p.empty()
	if v := p.fake.Get("demo"); v.Made != 3 || v.TenantKeys || v.SSHKey != key {
		t.Fatalf("%+v", v)
	}
	p.write(vm("demo", small)) // the tenant's in place of its own
	p.apply()
	p.empty()
	if v := p.fake.Get("demo"); v.Made != 4 || !v.TenantKeys || v.SSHKey != "" {
		t.Fatalf("%+v", v)
	}
}

func TestImportKeepsWhoLogsIn(t *testing.T) {
	p := newPlace(t)
	p.fake.Dated = true
	p.write(vm("demo", small+withKey))
	p.apply()
	p.ok("state", "rm", "rws_vm.demo")
	p.write(vm("demo", bare))
	p.ok("import", "rws_vm.demo", "demo")
	p.empty()
	if v := p.vm(); v["tenant_keys"] != true || v["ssh_public_key"] != key {
		t.Fatal(v)
	}
	p.write(vm("demo", strings.Replace(bare, "= 1\n", "= 2\n", 1)))
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	p.write(vm("demo", bare+strings.Replace(withKey, "tl test", "tm test", 1)))
	p.plans("forces replacement") // the API said that it is another
	if v := p.fake.Get("demo"); v.Made != 1 {
		t.Fatalf("%+v", v)
	}
}

func TestGeneratedConfiguration(t *testing.T) {
	for what, body := range map[string]string{"the tenant's": small, "its own": bare + withKey, "both": small + withKey} {
		p := newPlace(t)
		p.fake.Dated = true
		p.write(vm("demo", body))
		p.apply()
		p.ok("state", "rm", "rws_vm.demo")
		p.write("import {\n  to = rws_vm.demo\n  id = \"demo\"\n}\n")
		if out := p.ok("plan", "-generate-config-out=made.tf"); !strings.Contains(out, "1 to import, 0 to add, 0 to change, 0 to destroy") {
			t.Fatal(what, out)
		}
		p.apply()
		p.write("")
		p.empty()
		if v := p.fake.Get("demo"); v.Made != 1 {
			t.Fatalf("%s: %+v", what, v)
		}
		// it is good for a new VM too
		p.fake.Remove("demo")
		p.apply()
		p.empty()
		if v := p.fake.Get("demo"); v.TenantKeys != strings.Contains(body, "tenant_keys") || (v.SSHKey != "") != strings.Contains(body, "ssh_public_key") {
			t.Fatalf("%s: %+v", what, v)
		}
	}
}

// age makes the state one of 0.1.0, which has no tenant_keys, or one that has it as null.
func (p *place) age(null bool) {
	p.t.Helper()
	text, err := os.ReadFile(filepath.Join(p.dir, "terraform.tfstate"))
	if err != nil {
		p.t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(text, &s); err != nil {
		p.t.Fatal(err)
	}
	a := s["resources"].([]any)[0].(map[string]any)["instances"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
	delete(a, "tenant_keys")
	if null {
		a["tenant_keys"] = nil
	}
	if text, err = json.Marshal(s); err != nil {
		p.t.Fatal(err)
	}
	p.file("terraform.tfstate", string(text))
}

func TestAStateOfAnOlderVersion(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small+withKey))
	p.apply()
	for _, null := range []bool{false, true} {
		for _, silent := range []bool{false, true} {
			p.fake.Lock()
			p.fake.Silent = silent
			p.fake.Unlock()
			for _, body := range []string{bare + withKey, small + withKey, bare} {
				p.write(vm("demo", body))
				for _, refresh := range []string{"-refresh=true", "-refresh=false"} {
					p.age(null)
					out, code := p.run("plan", refresh)
					if code != 0 || strings.Contains(out, "replace") || strings.Contains(out, "to destroy") && !strings.Contains(out, "0 to destroy") {
						t.Fatalf("null %v, silent %v, %s: exit %d\n%s%s", null, silent, refresh, code, body, out)
					}
				}
				p.apply()
				p.empty()
			}
			p.write(vm("demo", bare+withKey))
			p.age(null)
			p.empty()
			p.write(vm("demo", small+withKey))
			p.apply() // so that the state has it again
		}
	}
	if v := p.fake.Get("demo"); v.Made != 1 || p.fake.Count("PATCH", "") != 0 {
		t.Fatalf("%+v", v)
	}
}

func TestRemovedOutside(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small))
	p.apply()
	p.fake.Remove("demo")
	p.plans("1 to add, 0 to change, 0 to destroy")
	p.apply()
	p.empty()
	p.fake.Remove("demo")
	p.ok("destroy", "-auto-approve", "-refresh=false") // gone already
}

func TestChangedOutside(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small))
	p.apply()
	p.fake.Lock()
	p.fake.VMs["demo"].Cores, p.fake.VMs["demo"].Status = 3, "unknown"
	p.fake.Unlock()
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
}

func TestAnotherServersAnswerForgetsNothing(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small))
	p.apply()
	p.fake.Fail(fakeapi.Fault{Method: "GET", Prefix: "/vms", Status: 404})
	p.fails("check the endpoint", "plan")
	p.fake.Fail(fakeapi.Fault{Method: "GET", Prefix: "/vms", Status: 401, Code: "unauthorized"})
	p.fails("it was revoked", "plan")
	p.empty()
}

// interrupt stops an apply as Ctrl-C does, once the create is accepted.
func (p *place) interrupt() string {
	p.t.Helper()
	p.fake.Forget()
	return p.interruptWhen(func() bool { return p.fake.Count("GET", "/changes") > 0 })
}

func (p *place) interruptWhen(now func() bool) string {
	p.t.Helper()
	c, out := p.command("apply", "-auto-approve")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		p.t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); !now(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			_ = c.Process.Kill()
			_ = c.Wait()
			p.t.Fatal("it was never asked for\n", out)
		}
	}
	if err := c.Process.Signal(syscall.SIGINT); err != nil {
		p.t.Fatal(err)
	}
	if err := c.Wait(); err == nil {
		p.t.Fatal("an interrupted apply is not a good one\n", out)
	}
	return out.String()
}

func TestInterrupted(t *testing.T) {
	p := newPlace(t)
	p.fake.Work = 6 * time.Second
	p.write(vm("demo", small))
	out := p.interrupt()
	got := p.vm()
	if got == nil || got["name"] != "demo" || got["tainted"] != false {
		t.Fatal(got, out)
	}
	p.empty() // while it is still being made
	time.Sleep(6 * time.Second)
	p.fake.Lock()
	p.fake.Work = 0
	p.fake.Unlock()
	p.empty()
	p.apply()
	if v := p.fake.Get("demo"); v.Made != 1 || p.vm()["address"] != "10.0.0.10" {
		t.Fatalf("%+v %v", v, p.vm())
	}
	p.ok("destroy", "-auto-approve")
}

// The real API knows a VM only when its job has written it down.
func TestInterruptedBeforeTheVMIsKnown(t *testing.T) {
	p := newPlace(t)
	p.fake.Work, p.fake.Late = 8*time.Second, true
	p.write(vm("demo", small))
	p.interrupt()
	p.empty()
	p.ok("destroy", "-auto-approve")
	if v := p.fake.Get("demo"); v != nil || p.vm() != nil {
		t.Fatalf("left behind: %+v", v)
	}
	if n := p.fake.Count("POST", ""); n != 1 {
		t.Fatal("asked for", n, "times")
	}
}

// Someone else makes a VM of the name between the acceptance and the work.
func TestTakenAfterItWasAccepted(t *testing.T) {
	taken := &fakeapi.Error{Code: "taken", Message: "there is a VM called demo"}
	p := newPlace(t)
	p.write(vm("demo", small))
	p.fake.FailNext, p.fake.FailKeeps = taken, true
	p.fails("(taken)", "apply", "-auto-approve")
	if p.vm() != nil {
		t.Fatal("another's VM is in the state")
	}
	p.fake.Remove("demo")
	p.fake.Lock()
	p.fake.FailNext, p.fake.Work = taken, 5*time.Second
	p.fake.Unlock()
	p.interrupt()
	time.Sleep(5 * time.Second)
	p.ok("destroy", "-auto-approve", "-refresh=false")
	if p.vm() != nil || p.fake.Get("demo") == nil || p.fake.Count("DELETE", "") != 0 {
		t.Fatal("another's VM was touched")
	}
}

func TestTimeout(t *testing.T) {
	p := newPlace(t)
	p.fake.Work = 5 * time.Second
	p.write(vm("demo", small+"\n timeouts = { create = \"1s\" }"))
	p.fails("was not ready in 1s", "apply", "-auto-approve")
	if got := p.vm(); got == nil || got["tainted"] != true {
		t.Fatal(got)
	}
	p.ok("untaint", "rws_vm.demo")
	time.Sleep(5 * time.Second)
	p.empty()
}

func TestAChangeThatFails(t *testing.T) {
	p := newPlace(t)
	field := "disk"
	p.fake.FailNext = &fakeapi.Error{Code: "over_quota", Message: "no room for it", Field: &field}
	p.write(vm("demo", small))
	p.fails("no room for it (over_quota)", "apply", "-auto-approve")
	if got := p.vm(); got != nil {
		t.Fatal("nothing was made:", got)
	}
	p.fake.Lock()
	p.fake.FailNext, p.fake.FailKeeps = &fakeapi.Error{Code: "refused", Message: "it does not start"}, true
	p.fake.Unlock()
	p.fails("it does not start", "apply", "-auto-approve")
	if got := p.vm(); got == nil || got["tainted"] != true {
		t.Fatal("a VM is there:", got)
	}
	p.apply()
	p.empty()
	if v := p.fake.Get("demo"); v.Made != 3 {
		t.Fatalf("%+v", v)
	}
	// a change that fails leaves the VM as it was, and the next plan has it again
	p.fake.Lock()
	p.fake.FailNext = &fakeapi.Error{Code: "refused", Message: "not now"}
	p.fake.Unlock()
	p.write(vm("demo", strings.Replace(small, "= 1\n", "= 2\n", 1)))
	p.fails("not now", "apply", "-auto-approve")
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	p.fake.Lock()
	p.fake.FailNext = &fakeapi.Error{Code: "refused", Message: "it stays"}
	p.fake.Unlock()
	p.fails("it stays", "destroy", "-auto-approve")
	p.empty()
}

func TestTroubleOnTheWay(t *testing.T) {
	p := newPlace(t)
	p.fake.Fail(
		fakeapi.Fault{Method: "POST", DropAfter: true}, fakeapi.Fault{Method: "POST", Status: 503, Code: "unreachable"},
		fakeapi.Fault{Method: "GET", Prefix: "/changes", DropBefore: true},
		fakeapi.Fault{Method: "GET", Prefix: "/changes", Status: 429, Code: "too_many"},
		fakeapi.Fault{Method: "DELETE", DropAfter: true})
	p.write(vm("demo", small))
	p.apply()
	p.empty()
	if v := p.fake.Get("demo"); v.Made != 1 {
		t.Fatalf("%+v", v)
	}
	p.ok("destroy", "-auto-approve")
}

func TestSeveralAtOnce(t *testing.T) {
	p := newPlace(t)
	p.fake.Work = time.Second
	p.write(`resource "rws_vm" "many" {
  count  = 4
  name   = "web${count.index}"` + small + "}\n")
	p.apply()
	p.empty()
	if n := p.fake.Count("POST", "/vms"); n != 4 {
		t.Fatalf("they did not take turns: %d requests", n)
	}
	p.write("")
	p.apply()
}

func TestRefusals(t *testing.T) {
	p := newPlace(t)
	for want, body := range map[string]string{
		"such as 512M or 2G":           strings.Replace(small, "1024M", "1024", 1),
		"such as 20G":                  strings.Replace(small, "10G", "10240M", 1),
		"between 1 and 99999":          strings.Replace(small, "= 1\n", "= 0\n", 1),
		"Not a public ssh key":         small + "\n ssh_public_key = \"nonsense\"",
		`"running" "stopped"`:          small + "\n power = \"off\"",
		"no such image: debian-9":      strings.Replace(small, "debian-13", "debian-9", 1),
		"at least 3G (invalid)":        strings.Replace(small, "10G", "2G", 1),
		"key (unsupported)":            small + "\n ssh_public_key = \"" + key + "\"",
		"the quota is 0 instances (ov": small,
	} {
		p.fake.Lock()
		p.fake.NoKeys, p.fake.MaxVMs = true, 0
		p.fake.Unlock()
		p.write(vm("demo", body))
		p.fails(want, "apply", "-auto-approve")
	}
	p.write(vm("Demo_", small))
	p.fails("lower-case letters", "plan")
	if len(p.fake.VMs) != 0 || p.vm() != nil {
		t.Fatal("something was made")
	}
	p.write(vm("demo", small))
	p.fake.Fail(fakeapi.Fault{Method: "POST", Status: 409, Code: "other_changes"})
	p.fails("Nothing was applied", "apply", "-auto-approve")
}

func TestProviderSettings(t *testing.T) {
	p := newPlace(t)
	good := p.env
	p.write(vm("demo", small))
	p.env = good[:len(good)-3]
	out, code := p.run("plan")
	for _, want := range []string{"no endpoint", "no access_key", "no secret_key", "RWS_SECRET_KEY"} {
		if code != 1 || !strings.Contains(out, want) {
			t.Errorf("%q is not in\n%s", want, out)
		}
	}
	// the block, without the environment
	p.write(fmt.Sprintf("provider \"rws\" {\n endpoint = %q\n access_key = %q\n secret_key = %q\n}\n",
		strings.TrimPrefix(good[len(good)-3], "RWS_ENDPOINT="), fakeapi.AccessKey, fakeapi.SecretKey) + vm("demo", small))
	p.plans("1 to add")
	p.env = good
	p.write("provider \"rws\" {\n endpoint = \"http://example.com\"\n}\n" + vm("demo", small))
	p.fails("in the clear", "plan")
	p.write("provider \"rws\" {\n access_key = \"" + fakeapi.SecretKey + "\"\n}\n" + vm("demo", small))
	p.fails("Is it the secret key?", "plan")
	p.write("resource \"terraform_data\" \"a\" {}\nprovider \"rws\" {\n endpoint = \"https://${terraform_data.a.id}\"\n}\n" + vm("demo", small))
	p.fails("is not known yet", "plan")
}

func TestLogsHoldNoSecret(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small))
	p.env = append(p.env, "TF_LOG=TRACE")
	out := p.apply()
	if !strings.Contains(out, "RWS API") {
		t.Fatal("there is no log to look at")
	}
	if strings.Contains(out, fakeapi.SecretKey) || strings.Contains(out, "Bearer") {
		t.Fatal("the log holds the credential")
	}
}

// TestRealAPI makes, changes and removes one VM, rws-provider-test, at the API that the environment names.
// RWS_TEST_IMAGE is its image, else debian-13. What this API does not support yet is said and left out.
func TestRealAPI(t *testing.T) {
	endpoint := os.Getenv("RWS_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("RWS_TEST_ENDPOINT is not set")
	}
	p := placeAt(t, endpoint, os.Getenv("RWS_TEST_ACCESS_KEY"), os.Getenv("RWS_TEST_SECRET_KEY"))
	image := os.Getenv("RWS_TEST_IMAGE")
	if image == "" {
		image = "debian-13"
	}
	const name = "rws-provider-test"
	body := strings.Replace(small, "debian-13", image, 1)
	body = strings.Replace(body, "1024M", "512M", 1)
	try := func(what, body string) bool {
		t.Helper()
		p.write(vm(name, body))
		out, code := p.run("apply", "-auto-approve")
		if code != 0 && strings.Contains(out, "(unsupported)") {
			t.Logf("%s: not supported by this API yet", what)
			return false
		}
		if code != 0 {
			t.Errorf("%s: %s", what, out)
			return false
		}
		p.empty()
		t.Logf("%s: done", what)
		return true
	}

	p.write("data \"rws_images\" \"all\" {}\ndata \"rws_tenant\" \"me\" {}\noutput \"all\" { value = [data.rws_images.all, data.rws_tenant.me] }\n")
	t.Log(p.apply())
	t.Cleanup(func() {
		if out, code := p.run("destroy", "-auto-approve"); code != 0 {
			t.Errorf("destroy: %s", out)
		}
	})
	if !try("create", body) {
		t.FailNow()
	}
	t.Log(p.vm())
	made := p.vm()["address"]
	if made == nil || made == "" {
		t.Error("the VM has no address")
	}
	try("stop", body+"\n power = \"stopped\"")
	try("start", body)
	try("more cores", strings.Replace(body, "= 1\n", "= 2\n", 1))
	try("a larger disk", strings.Replace(body, "10G", "12G", 1))

	p.ok("state", "rm", "rws_vm.demo")
	p.fails("(taken)", "apply", "-auto-approve")
	p.ok("import", "rws_vm.demo", name)
	if p.vm()["address"] != made {
		t.Error("the import found another VM:", p.vm())
	}
	p.write(vm(name, body))
	if out, code := p.run("plan", "-detailed-exitcode"); code == 1 && !strings.Contains(out, "does not shrink") || strings.Contains(out, "replace") {
		t.Error("after the import:", out)
	}
	p.write("")
	p.apply()
	if p.vm() != nil {
		t.Error("it is still in the state")
	}
	p.write(vm(name, body))
	p.fails("non-existent remote object", "import", "rws_vm.demo", name)

	// two applies of one tenant at once: the second is told to ask again
	other := placeAt(t, endpoint, os.Getenv("RWS_TEST_ACCESS_KEY"), os.Getenv("RWS_TEST_SECRET_KEY"))
	other.write(vm(name+"-b", body))
	c, out := other.command("apply", "-auto-approve")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	try("beside another apply", body)
	if err := c.Wait(); err != nil {
		t.Error("the other apply:", out)
	}
	other.ok("destroy", "-auto-approve")
	p.empty()
	p.write("")
	p.apply()

	// interrupted once it is accepted, and removed at once
	p.write(vm(name, body))
	begun := time.Now()
	if out := p.interruptWhen(func() bool { return time.Since(begun) > 2*time.Second }); p.vm() == nil {
		t.Error("the interrupted VM is not in the state:", out)
	} else if p.vm()["tainted"] != false {
		t.Error("the interrupted VM is tainted:", out)
	}
	p.empty()
	p.ok("destroy", "-auto-approve")
	p.write(vm(name, body))
	p.fails("non-existent remote object", "import", "rws_vm.demo", name)
	t.Log("interrupted: done")

	p.write(`resource "rws_vm" "many" {
  count = 3
  name  = "rws-provider-test${count.index}"` + body + "}\n")
	if out, code := p.run("apply", "-auto-approve"); code != 0 && strings.Contains(out, "(over_quota)") {
		t.Log("three at once: the tenant's quota has no room for them")
	} else if code != 0 {
		t.Error("three at once:", out)
	} else {
		p.empty()
		t.Log("three at once: done")
	}
	try("create with its own key", body+"\n ssh_public_key = \""+key+"\"")
	p.write("")
	p.apply()

	p.write("data \"rws_tenant\" \"me\" {}\noutput \"has\" { value = join(\" \", data.rws_tenant.me.features) }\n")
	if out := p.apply(); !strings.Contains(out, "public_addresses") {
		t.Log("public addresses and security groups: this site has none")
		return
	}
	public := func(port string) string {
		return `
resource "rws_security_group" "test" {
  name  = "rws-provider-test"
  rules = [{ protocol = "tcp", port = "` + port + `", from = "203.0.113.0/24" }, { protocol = "icmp", from = "203.0.113.7/32" }]
}
resource "rws_public_address" "test" { name = "rws-provider-test" }
`
	}
	const both = "\n security_groups = [rws_security_group.test.name]\n public_address_name = rws_public_address.test.name\n"
	step := func(what, text string) {
		t.Helper()
		p.write(text)
		if out, code := p.run("apply", "-auto-approve"); code != 0 {
			t.Errorf("%s: %s", what, out)
			return
		}
		p.empty()
		t.Logf("%s: done", what)
	}
	step("address, group and VM", public("22")+vm(name, body+both))
	at := p.is("rws_public_address.test")["address"]
	if is := p.vm(); is["public_address"] != at || is["public_address_kind"] != "static" {
		t.Error("the VM does not have the address", at, is)
	}
	step("a rule", public("8000-8100")+vm(name, body+both))
	p.ok("apply", "-auto-approve", "-replace=rws_vm.demo")
	p.empty()
	if is := p.vm(); is["public_address"] != at {
		t.Error("the new VM does not have the address", at, is)
	}
	step("lines taken out", public("22")+vm(name, body))
	if is := p.vm(); is["public_address"] == at || is["public_address_name"] != nil {
		t.Error("the VM has the address still", at, is)
	}
	for id, what := range map[string]string{"rws_public_address.test": name, "rws_security_group.test": name} {
		p.ok("state", "rm", id)
		p.ok("import", id, what)
		p.empty()
	}
	step("all together away", "")
}
