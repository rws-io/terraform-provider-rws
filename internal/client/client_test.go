package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rws-io/terraform-provider-rws/internal/fakeapi"
)

func start(t *testing.T) (*fakeapi.Server, *Client) {
	t.Helper()
	f := fakeapi.New()
	return f, to(t, f)
}

func to(t *testing.T, h http.Handler) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	c, err := New(s.URL, fakeapi.AccessKey, fakeapi.SecretKey, "test", WithWaits(time.Millisecond, time.Millisecond, 4*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func demo(name string) NewVM {
	return NewVM{Name: name, Image: "debian-13", Cores: 1, Memory: "512M", Disk: "10G", TenantKeys: true}
}

func create(t *testing.T, c *Client, name string) {
	t.Helper()
	ch, err := c.CreateVM(t.Context(), demo(name), NewIdempotencyKey())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Wait(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
}

func TestLifeOfAVM(t *testing.T) {
	_, c := start(t)
	create(t, c, "demo")
	vm, err := c.VM(t.Context(), "demo")
	if err != nil || vm.Status != "running" || vm.Address == nil {
		t.Fatalf("%+v, %v", vm, err)
	}
	ch, err := c.UpdateVM(t.Context(), "demo", VMPatch{Cores: 2})
	if err != nil || ch == nil {
		t.Fatalf("%v, %v", ch, err)
	}
	if err := c.Wait(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	if ch, err = c.UpdateVM(t.Context(), "demo", VMPatch{Cores: 2}); err != nil || ch != nil {
		t.Fatalf("nothing differs: %v, %v", ch, err)
	}
	ch, err = c.DeleteVM(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Wait(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	if _, err = c.VM(t.Context(), "demo"); !HasCode(err, CodeNotFound) {
		t.Fatal(err)
	}
}

func TestTenantAndImages(t *testing.T) {
	_, c := start(t)
	tenant, err := c.Tenant(t.Context())
	if err != nil || tenant.Tenant != "acme" || *tenant.Quota[0].Limit != "5" || *tenant.Quota[1].Limit != "8G" || *tenant.Network.CIDR != "10.0.0.0/24" {
		t.Fatalf("%+v, %v", tenant, err)
	}
	images, err := c.Images(t.Context())
	if err != nil || len(images) != 2 || images[0].Latest != nil || *images[1].Latest != "debian-13" {
		t.Fatalf("%+v, %v", images, err)
	}
}

func TestCodesThatEndIt(t *testing.T) {
	for code, status := range map[string]int{
		CodeUnauthorized: 401, CodeNotFound: 404, CodeTaken: 409, CodeOtherChanges: 409,
		CodeInvalid: 422, CodeOverQuota: 422, CodeUnsupported: 422, CodeRefused: 502,
	} {
		f, c := start(t)
		f.Fail(fakeapi.Fault{Status: status, Code: code})
		_, err := c.CreateVM(t.Context(), demo("demo"), "k")
		var e *Error
		if !HasCode(err, code) || !errors.As(err, &e) || e.Status != status {
			t.Errorf("%s: %v", code, err)
		}
		if n := f.Count("POST", "/vms"); n != 1 {
			t.Errorf("%s: asked %d times", code, n)
		}
	}
}

func TestCodesThatPass(t *testing.T) {
	for code, status := range map[string]int{CodeBusy: 409, CodeTooMany: 429, CodeUnreachable: 503, "": 502} {
		f, c := start(t)
		fault := fakeapi.Fault{Status: status, Code: code}
		f.Fail(fault, fault)
		if _, err := c.CreateVM(t.Context(), demo("demo"), "the-key"); err != nil {
			t.Errorf("%s: %v", code, err)
		}
		f.Lock()
		if len(f.Requests) != 3 {
			t.Errorf("%s: asked %d times", code, len(f.Requests))
		}
		for _, r := range f.Requests {
			if r.Key != "the-key" {
				t.Errorf("%s: the key was %q", code, r.Key)
			}
		}
		f.Unlock()
	}
}

func TestGivesUp(t *testing.T) {
	f, c := start(t)
	for range 20 {
		f.Fail(fakeapi.Fault{Status: 503, Code: CodeUnreachable})
	}
	if _, err := c.VM(t.Context(), "demo"); !HasCode(err, CodeUnreachable) {
		t.Fatal(err)
	}
	if n := f.Count("GET", "/vms"); n != 7 {
		t.Fatalf("asked %d times", n)
	}
}

func TestBusyIsAskedUntilTheTimeIsUp(t *testing.T) {
	f, c := start(t)
	for range 1000 {
		f.Fail(fakeapi.Fault{Status: 409, Code: CodeBusy})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err := c.DeleteVM(ctx, "demo")
	if !errors.Is(err, context.DeadlineExceeded) || !HasCode(err, CodeBusy) {
		t.Fatal(err)
	}
	if n := f.Count("DELETE", "/vms"); n < 10 {
		t.Fatalf("asked %d times", n)
	}
}

func TestRetryAfter(t *testing.T) {
	f, c := start(t)
	f.Fail(fakeapi.Fault{Status: 429, Code: CodeTooMany, Header: map[string]string{"Retry-After": "1"}})
	begun := time.Now()
	if _, err := c.Tenant(t.Context()); err != nil || time.Since(begun) < time.Second {
		t.Fatal(err, time.Since(begun))
	}
}

func TestLostConnections(t *testing.T) {
	f, c := start(t)
	// done, but the answer is lost: the same key gives the same change, and one VM
	f.Fail(fakeapi.Fault{Method: "POST", DropAfter: true}, fakeapi.Fault{Method: "POST", DropBefore: true})
	create(t, c, "demo")
	if vm := f.Get("demo"); vm == nil || vm.Made != 1 {
		t.Fatalf("%+v", vm)
	}
	f.Fail(fakeapi.Fault{Method: "GET", DropBefore: true})
	if _, err := c.VM(t.Context(), "demo"); err != nil {
		t.Fatal(err)
	}
	// the second DELETE waits for the first, and then finds nothing
	f.Fail(fakeapi.Fault{Method: "DELETE", DropAfter: true})
	if _, err := c.DeleteVM(t.Context(), "demo"); !HasCode(err, CodeNotFound) {
		t.Fatal(err)
	}
}

func TestLostForGood(t *testing.T) {
	f, c := start(t)
	for range 20 {
		f.Fail(fakeapi.Fault{DropBefore: true})
	}
	if _, err := c.CreateVM(t.Context(), demo("demo"), "k"); err == nil || !MaybeDone(err) {
		t.Fatal(err)
	}
	s := httptest.NewServer(f)
	s.Close()
	c, _ = New(s.URL, fakeapi.AccessKey, fakeapi.SecretKey, "test", WithWaits(1, 1, 1))
	if _, err := c.CreateVM(t.Context(), demo("demo"), "k"); err == nil || MaybeDone(err) {
		t.Fatalf("nothing listens, so nothing was done: %v", err)
	}
}

func TestSlowAnswer(t *testing.T) {
	c := to(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	WithRequestTimeout(5 * time.Millisecond)(c)
	if _, err := c.Tenant(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestCancel(t *testing.T) {
	f, c := start(t)
	f.Work = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	ch, err := c.CreateVM(ctx, demo("demo"), "k")
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(20*time.Millisecond, cancel)
	if err := c.Wait(ctx, ch); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := c.CreateVM(ctx, demo("other"), "k2"); !errors.Is(err, context.Canceled) || f.Get("other") != nil {
		t.Fatal("nothing is begun after a cancel:", err)
	}
}

func TestCancelHearsTheAnswerToAChange(t *testing.T) {
	f := fakeapi.New()
	in := make(chan struct{})
	c := to(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(in)
		time.Sleep(30 * time.Millisecond)
		f.ServeHTTP(w, r)
	}))
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-in; cancel() }()
	if ch, err := c.CreateVM(ctx, demo("demo"), "k"); err != nil || ch == nil {
		t.Fatal(ch, err)
	}
}

func TestWait(t *testing.T) {
	f, c := start(t)
	f.FailNext = &fakeapi.Error{Code: CodeOtherChanges, Message: "web1 waits too"}
	ch, err := c.CreateVM(t.Context(), demo("demo"), "k")
	if err != nil {
		t.Fatal(err)
	}
	err = c.Wait(t.Context(), ch)
	var failed *ChangeError
	if !errors.As(err, &failed) || !HasCode(err, CodeOtherChanges) || !strings.Contains(err.Error(), "web1 waits too") {
		t.Fatal(err)
	}
	// the API away for longer than one request is tried
	f.Work = 20 * time.Millisecond
	ch, err = c.CreateVM(t.Context(), demo("demo"), "k2")
	if err != nil {
		t.Fatal(err)
	}
	for range 30 {
		f.Fail(fakeapi.Fault{Method: "GET", Prefix: "/changes", Status: 503, Code: CodeUnreachable})
	}
	if err := c.Wait(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	if err := c.Wait(t.Context(), &Change{ID: "x", State: "odd"}); err == nil {
		t.Fatal("a state that is not known ends it")
	}
}

func TestNotTheAPI(t *testing.T) {
	f, c := start(t)
	f.Fail(fakeapi.Fault{Status: 404})
	if _, err := c.VM(t.Context(), "demo"); err == nil || HasCode(err, CodeNotFound) {
		t.Fatal("another server's 404 is not a VM that is gone:", err)
	}
	f.Fail(fakeapi.Fault{Status: 200})
	if _, err := c.VM(t.Context(), "demo"); err == nil || !strings.Contains(err.Error(), "check the endpoint") {
		t.Fatal(err)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	var reached atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }))
	defer other.Close()
	c := to(t, http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	if _, err := c.Tenant(t.Context()); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatal(err)
	}
	if _, err := c.CreateVM(t.Context(), demo("demo"), "k"); err == nil {
		t.Fatal("a redirect is not an answer")
	}
	if reached.Load() {
		t.Fatal("the credential went elsewhere")
	}
}

func TestErrorsNeverHoldTheSecret(t *testing.T) {
	c := to(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(422)
		_, _ = w.Write([]byte(`{"error":{"code":"invalid","message":"you sent ` + r.Header.Get("Authorization") + `","field":null}}`))
	}))
	_, err := c.Tenant(t.Context())
	if !HasCode(err, CodeInvalid) || strings.Contains(err.Error(), fakeapi.SecretKey) {
		t.Fatal(err)
	}
}

func TestLock(t *testing.T) {
	_, c := start(t)
	unlock, err := c.Lock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := c.Lock(ctx); err == nil {
		t.Fatal("two at once")
	}
	unlock()
	if _, err := c.Lock(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestWhoLogsIn(t *testing.T) {
	for body, want := range map[string]OwnKey{
		`{}`: {}, `{"ssh_public_key":null}`: {Said: true}, `{"ssh_public_key":"ssh-ed25519 AAAA"}`: {Said: true, Text: "ssh-ed25519 AAAA"},
	} {
		var vm VM
		if err := json.Unmarshal([]byte(body), &vm); err != nil || vm.SSHPublicKey != want || vm.TenantKeys != nil {
			t.Errorf("%s: %+v, %v", body, vm, err)
		}
	}
}

func TestPublicAddressesAndGroups(t *testing.T) {
	f, c := start(t)
	create(t, c, "demo")
	done := func(ch *Change, err error) {
		t.Helper()
		if err != nil || ch == nil {
			t.Fatal(ch, err)
		}
		if err := c.Wait(t.Context(), ch); err != nil || ch.State != StateDone {
			t.Fatal(ch, err)
		}
	}
	// lost on the way, it is asked for once
	f.Fail(fakeapi.Fault{Method: "POST", DropAfter: true})
	done(c.CreatePublicAddress(t.Context(), "www", "k1"))
	done(c.AttachPublicAddress(t.Context(), "www", "demo"))
	if ch, err := c.AttachPublicAddress(t.Context(), "www", "demo"); ch != nil || err != nil {
		t.Fatal("it is so already:", ch, err)
	}
	if ch, err := c.DetachPublicAddress(t.Context(), "www", "other"); ch != nil || err != nil || f.On("www") != "demo" {
		t.Fatal("it is on another:", ch, err)
	}
	a, err := c.PublicAddress(t.Context(), "www")
	if err != nil || *a.VM != "demo" || a.Status != "attached" || a.Address == "" {
		t.Fatal(a, err)
	}
	done(c.DetachPublicAddress(t.Context(), "www", "demo"))
	all, pools, err := c.PublicAddresses(t.Context())
	if err != nil || len(all) != 1 || all[0].VM != nil || len(pools) != 2 || pools[1].Free != 7 {
		t.Fatal(all, pools, err)
	}

	port := "443"
	done(c.CreateSecurityGroup(t.Context(), "web", []Rule{{"tcp", &port, "0.0.0.0/0"}, {"icmp", nil, "0.0.0.0/0"}}, "k2"))
	done(c.UpdateVM(t.Context(), "demo", VMPatch{SecurityGroups: &[]string{"web"}}))
	if ch, err := c.UpdateSecurityGroup(t.Context(), "web", []Rule{{"icmp", nil, "0.0.0.0/0"}, {"tcp", &port, "0.0.0.0/0"}}); ch != nil || err != nil {
		t.Fatal("rules are a set:", ch, err)
	}
	g, err := c.SecurityGroup(t.Context(), "web")
	if err != nil || len(g.Rules) != 2 || len(g.VMs) != 1 {
		t.Fatal(g, err)
	}
	done(c.UpdateVM(t.Context(), "demo", VMPatch{SecurityGroups: &[]string{}}))
	if v := f.Get("demo"); len(v.Groups) != 0 {
		t.Fatal("an empty list is said:", v.Groups)
	}
	done(c.DeleteSecurityGroup(t.Context(), "web"))
	done(c.DeletePublicAddress(t.Context(), "www"))
	if _, err := c.DeletePublicAddress(t.Context(), "www"); !HasCode(err, CodeNotFound) {
		t.Fatal(err)
	}
}

func TestHasFeature(t *testing.T) {
	f, c := start(t)
	f.Fail(fakeapi.Fault{Status: 401, Code: CodeUnauthorized})
	if _, err := c.HasFeature(t.Context(), FeaturePublicAddresses); err == nil {
		t.Fatal("it was not read")
	}
	for range 2 {
		if ok, err := c.HasFeature(t.Context(), FeaturePublicAddresses); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	if n := f.Count("GET", "/tenant"); n != 2 {
		t.Fatal("asked", n, "times")
	}
	f, c = start(t)
	f.Site = fakeapi.OldAPI
	if ok, err := c.HasFeature(t.Context(), FeatureSecurityGroups); ok || err != nil {
		t.Fatal(ok, err)
	}
}
