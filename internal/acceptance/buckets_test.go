package acceptance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rws-io/terraform-provider-rws/internal/fakeapi"
)

const bucket = `
resource "rws_bucket" "files" {
  name         = "acme-files"
  max_size     = "5G"
  cors_origins = ["https://b.example", "https://a.example"]
}
`

const bucketKey = `
resource "rws_bucket_key" "app" {
  bucket = rws_bucket.files.name
  name   = "app"
}
`

func (p *place) hides(out, secret string) {
	p.t.Helper()
	if secret == "" || strings.Contains(out, secret) {
		p.t.Fatalf("the secret is said, or there is none:\n%s", out)
	}
}

func TestABucketAndItsKey(t *testing.T) {
	p := newPlace(t)
	p.write(bucket + bucketKey + "output \"at\" { value = rws_bucket.files.url }\n")
	out := p.apply()
	if !strings.Contains(out, `at = "https://acme-files.storage.sin.example.com"`) {
		t.Fatal(out)
	}
	k := p.fake.BucketAt("acme-files").Keys["app"]
	is := p.is("rws_bucket_key.app")
	if is["secret_access_key"] != k.Secret || is["access_key_id"] != k.ID || is["access"] != "read_write" {
		t.Fatal("not the key that was made")
	}
	p.hides(out, k.Secret)
	p.empty()

	// in place, and the key stays
	p.write(strings.Replace(bucket, `"5G"`, "\"6G\"\n  public = true", 1) + bucketKey)
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	b := p.fake.BucketAt("acme-files")
	if b.GiB != 6 || !b.Public || b.Keys["app"] == nil || b.Keys["app"].ID != k.ID {
		t.Fatal(b)
	}
	p.empty()

	// another access is another key
	p.write(bucket + strings.Replace(bucketKey, `"app"`+"\n}", "\"app\"\n  access = \"read_only\"\n}", 1))
	p.apply()
	now := p.fake.BucketAt("acme-files").Keys["app"]
	if now.ID == k.ID || now.Access != "read_only" || p.is("rws_bucket_key.app")["secret_access_key"] != now.Secret {
		t.Fatal(now)
	}
	p.empty()
	p.ok("destroy", "-auto-approve")
	if p.fake.BucketAt("acme-files") != nil {
		t.Fatal("still there")
	}
}

func TestDefaultsAndASizeWrittenAnotherWay(t *testing.T) {
	p := newPlace(t)
	p.fake.Lock()
	p.fake.MaxStorage = 4096
	p.fake.Unlock()
	p.write(`resource "rws_bucket" "b" { name = "plain" }`)
	p.apply()
	p.empty()
	if b := p.fake.BucketAt("plain"); b.GiB != 1 || b.Public || len(b.Origins) != 0 {
		t.Fatal(b)
	}
	p.write("resource \"rws_bucket\" \"b\" {\n  name = \"plain\"\n  max_size = \"1T\"\n}")
	p.apply()
	p.empty() // the API says 1024G
	// opened by another: seen, and put back
	p.fake.Lock()
	p.fake.Buckets["plain"].Public = true
	p.fake.Unlock()
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.apply()
	if p.fake.BucketAt("plain").Public {
		t.Fatal("still public")
	}
}

func TestABucketWithObjectsIsKept(t *testing.T) {
	p := newPlace(t)
	p.write(bucket + bucketKey)
	p.apply()
	p.fake.Put("acme-files", 3)
	p.empty()
	// before anything goes: what uses it keeps its key
	p.fake.Forget()
	p.fails("force_destroy = true", "destroy", "-auto-approve")
	p.write(strings.Replace(bucket, `"acme-files"`, `"acme-other"`, 1) + bucketKey)
	p.fails("force_destroy = true", "apply", "-auto-approve")
	if b := p.fake.BucketAt("acme-files"); b == nil || b.Objects != 3 || b.Keys["app"] == nil || p.fake.Count("DELETE", "/") != 0 {
		t.Fatal("something of it is gone")
	}
	// filled after the plan: RWS refuses it
	p.fake.Put("acme-files", 0)
	p.write("")
	p.ok("plan", "-out=late")
	p.fake.Put("acme-files", 1)
	p.fails("not_empty", "apply", "late")
	p.fake.Lock()
	p.fake.Buckets["acme-files"].Objects = 3
	p.fake.Unlock()
	p.write(strings.Replace(bucket, "max_size", "force_destroy = true\n  max_size", 1))
	p.fake.Forget()
	p.apply()
	if p.fake.Count("DELETE", "/buckets") != 0 {
		t.Fatal("asked for more than the state")
	}
	p.empty()
	p.ok("destroy", "-auto-approve")
	if p.fake.BucketAt("acme-files") != nil {
		t.Fatal("still there")
	}
}

func TestANameThatIsTaken(t *testing.T) {
	p := newPlace(t)
	p.write(`resource "rws_bucket" "b" { name = "` + fakeapi.TakenBucket + `" }`)
	p.fails("its own among all tenants", "apply", "-auto-approve")
	if p.is("rws_bucket.b") != nil {
		t.Fatal("another's is in the state")
	}
	p.write(strings.Replace(bucket, "5G", "11G", 1))
	p.fails("over the quota", "apply", "-auto-approve")
	if p.is("rws_bucket.files") != nil {
		t.Fatal("one that was not made is in the state")
	}
	for _, wrong := range []string{`name = "No"`, `name = "a.b"`, "name = \"abc\"\n max_size = \"5\"", "name = \"abc\"\n cors_origins = [\"https://a.example/\"]"} {
		p.write("resource \"rws_bucket\" \"b\" {\n" + wrong + "\n}")
		p.fails("Invalid Attribute Value", "plan")
	}
}

// A POST whose answer is lost has made a key that nobody knows the secret of.
func TestAKeyWhoseAnswerIsLost(t *testing.T) {
	p := newPlace(t)
	p.write(bucket)
	p.apply()
	p.write(bucket + bucketKey)
	p.fake.Forget()
	p.fake.Fail(fakeapi.Fault{Method: "POST", Prefix: "/buckets/acme-files/keys", DropAfter: true},
		fakeapi.Fault{Method: "POST", Prefix: "/buckets/acme-files/keys", Status: 502},
		fakeapi.Fault{Method: "POST", Prefix: "/buckets/acme-files/keys", Status: 502, Code: "unconfirmed"})
	p.apply()
	keys := p.fake.BucketAt("acme-files").Keys
	if len(keys) != 1 || p.is("rws_bucket_key.app")["secret_access_key"] != keys["app"].Secret {
		t.Fatal("the state has not the secret of the key there is")
	}
	if n := p.fake.Count("POST", "/buckets/acme-files/keys"); n != 4 {
		t.Fatal(n, "times asked")
	}
	p.empty()
}

// One of that name that is not this state's is never removed.
func TestAKeyThatIsAnothers(t *testing.T) {
	p := newPlace(t)
	p.write(bucket)
	p.apply()
	p.fake.Lock()
	p.fake.Buckets["acme-files"].Keys["app"] = &fakeapi.BucketKey{ID: "GKother", Secret: "x", Access: "read_only"}
	p.fake.Unlock()
	p.write(bucket + bucketKey)
	p.fake.Forget()
	p.fails("has a key app already", "apply", "-auto-approve")
	if p.fake.Count("DELETE", "/buckets") != 0 || p.fake.BucketAt("acme-files").Keys["app"].ID != "GKother" {
		t.Fatal("it was touched")
	}
	// taken over: no secret, and another access makes it anew
	p.write(bucket + strings.Replace(bucketKey, `"app"`+"\n}", "\"app\"\n  access = \"read_only\"\n}", 1))
	p.ok("import", "rws_bucket_key.app", "acme-files/app")
	if p.is("rws_bucket_key.app")["secret_access_key"] != nil {
		t.Fatal("a secret from nowhere")
	}
	p.empty()
	p.write(bucket + bucketKey + strings.ReplaceAll(bucketKey, "app", "other"))
	p.fails("<bucket>/<name>", "import", "rws_bucket_key.other", "app")
}

func TestABucketIsImported(t *testing.T) {
	p := newPlace(t)
	p.write(bucket)
	p.apply()
	if err := os.Remove(filepath.Join(p.dir, "terraform.tfstate")); err != nil {
		t.Fatal(err)
	}
	p.ok("import", "rws_bucket.files", "acme-files")
	p.empty()
}

func TestTheStorageThatDoesNotAnswer(t *testing.T) {
	p := newPlace(t)
	p.write(bucket)
	p.failNext("unconfirmed", "the storage did not answer")
	p.apply() // it is there, and as asked
	p.empty()
	made := p.fake.BucketAt("acme-files").Made
	p.write(strings.Replace(bucket, "5G", "6G", 1))
	p.failNext("unconfirmed", "the storage did not answer")
	p.apply()
	if b := p.fake.BucketAt("acme-files"); b.Made != made || b.GiB != 6 {
		t.Fatal(b)
	}
	// not done, and said so
	p.write(strings.Replace(bucket, "5G", "7G", 1))
	p.failNext("refused", "the storage refused it")
	p.fails("was not changed as asked", "apply", "-auto-approve")
	p.plans("0 to add, 1 to change, 0 to destroy")
	p.failNext("unconfirmed", "the storage did not answer")
	p.ok("destroy", "-auto-approve")
	if p.fake.BucketAt("acme-files") != nil {
		t.Fatal("still there")
	}
}

func TestAChangeThatIsDoneAndNotThere(t *testing.T) {
	p := newPlace(t)
	p.write(bucket)
	p.apply()
	forgets := func(is bool) {
		p.fake.Lock()
		defer p.fake.Unlock()
		p.fake.Forgets = is
	}
	p.write(strings.Replace(bucket, "5G", "6G", 1))
	forgets(true)
	p.fails("the bucket is not as asked", "apply", "-auto-approve")
	p.plans("0 to add, 1 to change, 0 to destroy") // the state does not say it is
	forgets(false)
	p.apply()
	p.empty()
}

func TestASiteWithoutStorage(t *testing.T) {
	for _, kind := range []int{fakeapi.SiteHasNone, fakeapi.OldCTM, fakeapi.OldAPI} {
		p := newPlace(t)
		p.site(kind)
		p.write(bucket)
		warned(t, p.ok("plan"), "This site has no buckets")
		p.fails("This site has no buckets", "apply", "-auto-approve")
	}
}

func TestABucketGoneElsewhere(t *testing.T) {
	p := newPlace(t)
	p.write(bucket + bucketKey)
	p.apply()
	p.fake.Lock()
	delete(p.fake.Buckets, "acme-files")
	p.fake.Unlock()
	p.plans("2 to add, 0 to change, 0 to destroy")
	p.apply()
	p.empty()
	p.fake.Lock()
	delete(p.fake.Buckets, "acme-files")
	p.fake.Unlock()
	p.ok("destroy", "-auto-approve")
}

// TestRealAPIBuckets makes, changes and removes one bucket, <tenant>-provider-test, and its keys, at the API that the
// environment names, as TestRealAPI. What is done with the keys is not tried here.
func TestRealAPIBuckets(t *testing.T) {
	endpoint := os.Getenv("RWS_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("RWS_TEST_ENDPOINT is not set")
	}
	p := placeAt(t, endpoint, os.Getenv("RWS_TEST_ACCESS_KEY"), os.Getenv("RWS_TEST_SECRET_KEY"))
	const me = "data \"rws_tenant\" \"me\" {}\n"
	p.write(me + "output \"has\" { value = join(\" \", data.rws_tenant.me.features) }\n")
	if !strings.Contains(p.apply(), "buckets") {
		t.Skip("this site has no buckets")
	}
	t.Cleanup(func() {
		if out, code := p.run("destroy", "-auto-approve"); code != 0 {
			t.Errorf("destroy: %s", out)
		}
	})
	files := func(more string) string {
		return me + `
resource "rws_bucket" "files" {
  name = "${element(split("/", data.rws_tenant.me.tenant), 1)}-provider-test"
` + more + "\n}\n"
	}
	step := func(what, text string) {
		t.Helper()
		p.write(text)
		if out, code := p.run("apply", "-auto-approve"); code != 0 {
			t.Fatalf("%s: %s", what, out)
		}
		p.empty()
		t.Logf("%s: done", what)
	}
	step("bucket and key", files("")+bucketKey)
	key := p.is("rws_bucket_key.app")
	if s, _ := key["secret_access_key"].(string); len(s) < 32 || key["access_key_id"] == "" {
		t.Error("no key, or no secret")
	}
	step("public, with an origin", files("public = true\n cors_origins = [\"https://app.example.com\"]")+bucketKey)
	step("private again", files("")+bucketKey)
	if p.is("rws_bucket_key.app")["access_key_id"] != key["access_key_id"] {
		t.Error("the key is another")
	}
	step("a key that reads", files("")+strings.Replace(bucketKey, `"app"`+"\n}", "\"app\"\n  access = \"read_only\"\n}", 1))
	name, _ := p.is("rws_bucket.files")["name"].(string)
	p.ok("state", "rm", "rws_bucket.files")
	p.ok("import", "rws_bucket.files", name)
	p.empty()
	p.write(files("max_size = \"900T\""))
	p.fails("over_quota", "apply", "-auto-approve")
	step("all away", "")
}
