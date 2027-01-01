package acceptance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rws-io/terraform-provider-rws/internal/fakeapi"
)

const ownImage = `
resource "rws_image" "base" {
  name = "web-base"
  vm   = rws_vm.demo.name
}
`

func fromOwn(disk string) string {
	return `
resource "rws_vm" "web" {
  name        = "web"
  image       = rws_image.base.name
  cores       = 1
  memory      = "512M"
  disk        = "` + disk + `"
  tenant_keys = true
}
`
}

func TestAnImageAndAVMOfIt(t *testing.T) {
	p := newPlace(t)
	const list = `
data "rws_images" "all" { depends_on = [rws_image.base] }
output "all" { value = join(" ", [for i in data.rws_images.all.images : "${i.name}=${i.kind}/${i.disk == null ? "-" : i.disk}"]) }
`
	// all in one apply, when RWS cannot say yet whether the site keeps images
	p.write(vm("demo", small) + ownImage + fromOwn("20G") + list)
	if out := p.apply(); !strings.Contains(out, "debian-13-20261217=site/- web-base=own/10G") {
		t.Fatal(out)
	}
	p.empty()
	is := p.is("rws_image.base")
	if is["disk"] != "10G" || is["size"] != float64(300<<20) || is["created_at"] != "2027-01-02T09:00:00Z" || p.fake.Get("web").Image != "web-base" {
		t.Fatal(is)
	}
	made, web := p.fake.ImageAt("web-base").Made, p.fake.Get("web").Made

	// a change of its VM saves nothing anew
	p.write(vm("demo", strings.Replace(small, "1024M", "2G", 1)) + ownImage + fromOwn("20G"))
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	if p.fake.Stops != 1 || p.fake.ImageAt("web-base").Made != made {
		t.Fatal("saved again")
	}

	// another VM saved under its name is another image, and VMs made from the first stay
	other := strings.Replace(ownImage, "rws_vm.demo.name", `"web"`, 1)
	p.write(vm("demo", strings.Replace(small, "1024M", "2G", 1)) + other + `
resource "rws_vm" "web" {
  name        = "web"
  image       = "web-base"
  cores       = 1
  memory      = "512M"
  disk        = "20G"
  tenant_keys = true
}
`)
	warned(t, p.ok("plan"), "The VM web is shut down to be saved")
	p.plans("1 to add, 0 to change, 1 to destroy")
	p.apply()
	p.empty()
	if i := p.fake.ImageAt("web-base"); i.Made == made || i.VM != "web" || i.Disk != "20G" || p.fake.Get("web").Made != web {
		t.Fatal(i)
	}
	p.ok("destroy", "-auto-approve")
	if p.fake.ImageAt("web-base") != nil {
		t.Fatal("still there")
	}
}

func TestADiskSmallerThanItsImages(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small) + ownImage)
	p.apply()
	p.write(vm("demo", small) + ownImage + fromOwn("5G"))
	warned(t, p.ok("plan"), "The disk is smaller than the image's")
	p.fails("needs a disk of 10G or more", "apply", "-auto-approve")
	// a VM that would be destroyed for it is not
	p.write(vm("demo", small) + ownImage + strings.Replace(fromOwn("5G"), "rws_image.base.name", `"debian-13"`, 1))
	p.apply()
	made := p.fake.Get("web").Made
	p.write(vm("demo", small) + ownImage + fromOwn("5G"))
	p.fails("Write 10G or more", "apply", "-auto-approve")
	if p.fake.Get("web").Made != made {
		t.Fatal("made anew")
	}
	p.write(vm("demo", small) + ownImage + fromOwn("10G"))
	p.plans("forces replacement")
	p.apply()
	p.empty()
}

// For the site's images a date is no other image; the tenant's own are what they are called.
func TestTwoOwnImagesThatDifferInADate(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small))
	p.apply()
	p.fake.Lock()
	p.fake.Images["base"], p.fake.Images["base-20270101"] = &fakeapi.Image{VM: "demo", Disk: "10G"}, &fakeapi.Image{VM: "demo", Disk: "10G"}
	p.fake.Unlock()
	of := func(image string) string {
		return vm("demo", small) + strings.Replace(fromOwn("10G"), "rws_image.base.name", `"`+image+`"`, 1)
	}
	p.write(of("base-20270101"))
	p.apply()
	p.empty()
	for _, next := range []string{"base", "base-20270101"} {
		p.write(of(next))
		p.plans("1 to add, 0 to change, 1 to destroy")
		p.apply()
		p.empty()
		if v := p.fake.Get("web"); v.Image != next {
			t.Fatal(v.Image)
		}
	}
}

func TestAnImageIsImported(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small) + ownImage)
	p.apply()
	if err := os.Remove(filepath.Join(p.dir, "terraform.tfstate")); err != nil {
		t.Fatal(err)
	}
	p.ok("import", "rws_vm.demo", "demo")
	p.ok("import", "rws_image.base", "web-base")
	// its VM is not known: what is written is noted, and nothing is shut down
	warned(t, p.ok("plan"), "The VM of an imported image is not checked")
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	p.empty()
	if p.fake.Stops != 1 || p.is("rws_image.base")["vm"] != "demo" || p.is("rws_image.base")["disk"] != "10G" {
		t.Fatal(p.fake.Stops, p.is("rws_image.base"))
	}
	// one of the site's is not the tenant's
	p.write(vm("demo", small) + strings.ReplaceAll(ownImage, "base\"", "site\"") + ownImage)
	p.fails("non-existent remote object", "import", "rws_image.site", "debian-13-20261217")
}

// What makes an image anew shuts a VM down: whatever can be kept is kept.
func TestAnImageIsNotSavedTwice(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small))
	p.apply()
	all := vm("demo", small) + ownImage
	p.write(all)
	// the answer to the POST is lost
	p.fake.Fail(fakeapi.Fault{Method: "POST", Prefix: "/images", DropAfter: true})
	p.apply()
	p.empty()
	if p.fake.Stops != 1 {
		t.Fatal(p.fake.Stops)
	}
	p.write(vm("demo", small))
	p.apply()

	// its change failed, and it is there
	p.write(all)
	p.failNext("unconfirmed", "the store did not answer")
	p.apply()
	p.empty()
	p.write(vm("demo", small))
	p.apply()

	p.write(all)
	p.fake.Lock()
	p.fake.FailKeeps = true
	p.fake.Unlock()
	p.failNext("refused", "the VM could not be started again")
	warned(t, p.apply(), "is there, but not all went well")
	p.empty()
	p.fake.Lock()
	p.fake.FailKeeps = false
	p.fake.Unlock()
	p.write(vm("demo", small))
	p.apply()

	// failed, and not there: an error, and not in the state
	p.write(all)
	p.failNext("refused", "how it ended was not heard")
	p.fails("how it ended was not heard", "apply", "-auto-approve")
	if p.is("rws_image.base") != nil {
		t.Fatal("one that is not there is in the state")
	}
	stops := p.fake.Stops

	// how it ended cannot be asked
	p.fake.Lock()
	p.fake.Work = time.Second
	p.fake.Unlock()
	p.fake.Fail(fakeapi.Fault{Method: "GET", Prefix: "/changes", Status: 404})
	warned(t, p.apply(), "how it ended was not seen")
	time.Sleep(time.Second)
	p.empty()
	p.apply()
	if p.fake.Stops != stops+1 || p.is("rws_image.base")["disk"] != "10G" {
		t.Fatal(p.fake.Stops, stops, p.is("rws_image.base"))
	}
}

func TestASaveThatIsInterrupted(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small))
	p.apply()
	p.fake.Lock()
	p.fake.Work = 5 * time.Second
	p.fake.Unlock()
	p.write(vm("demo", small) + ownImage)
	p.interrupt()
	p.empty() // while it goes on
	time.Sleep(5 * time.Second)
	p.fake.Lock()
	p.fake.Work = 0
	p.fake.Unlock()
	p.empty()
	if p.fake.Stops != 1 || p.fake.ImageAt("web-base") == nil {
		t.Fatal(p.fake.Stops)
	}
}

func TestAVMThatDoesNotAnswerAfterItsSave(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small))
	p.apply()
	p.fake.Lock()
	p.fake.NoAnswer = true
	p.fake.Unlock()
	p.write(vm("demo", small) + ownImage)
	warned(t, p.apply(), "The VM demo does not answer yet")
	p.empty()
}

func TestWhatRWSRefusesOfAnImage(t *testing.T) {
	p := newPlace(t)
	p.write("resource \"rws_image\" \"b\" {\n name = \"debian-13\"\n vm = \"none\"\n}")
	p.fails("there is no VM none", "apply", "-auto-approve")
	p.write(vm("demo", small) + strings.Replace(ownImage, "web-base", "debian-13", 1))
	p.fails("(taken)", "apply", "-auto-approve")
	for _, wrong := range []string{"No", "a_b", strings.Repeat("a", 41)} {
		p.write("resource \"rws_image\" \"b\" {\n name = \"" + wrong + "\"\n vm = \"demo\"\n}")
		p.fails("Invalid Attribute Value", "plan")
	}
}

func TestASiteThatKeepsNoImages(t *testing.T) {
	p := newPlace(t)
	p.fake.NoImages = true
	p.write(vm("demo", small))
	p.apply()
	p.write(vm("demo", small) + ownImage)
	warned(t, p.ok("plan"), "This site may keep no images")
	p.fails("this site keeps no images", "apply", "-auto-approve")
	if p.fake.Stops != 0 || p.is("rws_image.base") != nil {
		t.Fatal(p.fake.Stops)
	}
	// RWS of before them
	p = newPlace(t)
	p.site(fakeapi.OldAPI)
	p.write(vm("demo", small) + ownImage + "data \"rws_images\" \"all\" {}\noutput \"kind\" { value = data.rws_images.all.images[0].kind == null }\n")
	p.fails("this RWS keeps no images of its tenants' VMs yet", "apply", "-auto-approve")
	// one that says it in the quota
	p = newPlace(t)
	p.fake.SaysImages = true
	p.write(vm("demo", small) + ownImage)
	p.apply()
	p.write(vm("demo", small) + ownImage + "data \"rws_tenant\" \"me\" {}\noutput \"images\" { value = [for q in data.rws_tenant.me.quota : \"${q.used} of ${q.limit}\" if q.name == \"images\"][0] }\n")
	if out := p.apply(); !strings.Contains(out, `images = "1 of 5"`) {
		t.Fatal(out)
	}
}

func TestAnImageGoneElsewhere(t *testing.T) {
	p := newPlace(t)
	p.write(vm("demo", small) + ownImage)
	p.apply()
	gone := func() {
		p.fake.Lock()
		delete(p.fake.Images, "web-base")
		p.fake.Unlock()
	}
	gone()
	p.plans("1 to add, 0 to change, 0 to destroy")
	p.apply()
	p.failNext("unconfirmed", "the store did not answer")
	p.write(vm("demo", small))
	p.apply()
	if p.fake.ImageAt("web-base") != nil {
		t.Fatal("still there")
	}
}

// TestRealAPIImages makes a VM, rws-provider-test, saves it, makes a VM from the image and removes them all, at the API
// that the environment names, as TestRealAPI.
func TestRealAPIImages(t *testing.T) {
	endpoint := os.Getenv("RWS_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("RWS_TEST_ENDPOINT is not set")
	}
	p := placeAt(t, endpoint, os.Getenv("RWS_TEST_ACCESS_KEY"), os.Getenv("RWS_TEST_SECRET_KEY"))
	const body = "\n image = \"debian-13\"\n cores = 1\n memory = \"512M\"\n disk = \"10G\"\n tenant_keys = true\n"
	t.Cleanup(func() {
		if out, code := p.run("destroy", "-auto-approve"); code != 0 {
			t.Errorf("destroy: %s", out)
		}
	})
	builder := vm("rws-provider-test", body)
	p.write(builder + "data \"rws_tenant\" \"me\" { depends_on = [rws_vm.demo] }\noutput \"has\" { value = join(\" \", data.rws_tenant.me.features) }\n")
	if out := p.apply(); !strings.Contains(out, "images") {
		t.Skip("this site keeps no images")
	}
	image := strings.Replace(ownImage, "web-base", "rws-provider-test", 1)
	web := strings.Replace(fromOwn("10G"), `"web"
  image`, `"rws-provider-tes2"
  image`, 1)
	step := func(what, text string) {
		t.Helper()
		p.write(text)
		if out, code := p.run("apply", "-auto-approve"); code != 0 {
			t.Fatalf("%s: %s", what, out)
		}
		p.empty()
		t.Logf("%s: done", what)
	}
	step("image", builder+image)
	if is := p.is("rws_image.base"); is["disk"] != "10G" || is["size"] == nil || is["created_at"] == nil {
		t.Error(is)
	}
	p.write(builder + image + strings.Replace(web, `"10G"`, `"5G"`, 1))
	p.fails("or more", "apply", "-auto-approve")
	step("a VM of it", builder+image+web)
	p.ok("state", "rm", "rws_image.base")
	p.ok("import", "rws_image.base", "rws-provider-test")
	step("imported, and its VM noted", builder+image+web)
	p.write(builder + image + web + strings.Replace(image, `"base"`, `"again"`, 1))
	p.fails("(taken)", "apply", "-auto-approve")
	step("the image away, and the VM stays", builder+strings.Replace(web, "rws_image.base.name", `"rws-provider-test"`, 1))
}
