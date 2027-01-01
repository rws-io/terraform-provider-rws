// Package client speaks version 1 of the RWS API.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	jitter "math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var (
	accessKeyForm = regexp.MustCompile(`^RWSK[A-Z2-7]{16}$`)
	secretKeyForm = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

// ValidAccessKey says whether s has the form of a key's id.
func ValidAccessKey(s string) bool { return accessKeyForm.MatchString(s) }

// ValidSecretKey says whether s has the form of a key's secret.
func ValidSecretKey(s string) bool { return secretKeyForm.MatchString(s) }

const maxBody = 4 << 20

// Client asks the API for one tenant at one site: the access key's.
type Client struct {
	base          string
	access        string
	secret        string
	userAgent     string
	http          *http.Client
	write         chan struct{}
	poll          time.Duration
	first, most   time.Duration // the wait before asking again: it doubles from first to most
	tries         int           // for what may be over soon; busy is asked until the context ends
	readT, writeT time.Duration // for one request

	featuresLock sync.Mutex
	features     []string // nil until they were asked for
}

// Option changes how a client waits.
type Option func(*Client)

// WithWaits sets the time between two looks at a change, and the shortest and longest before a request is made again.
func WithWaits(poll, first, most time.Duration) Option {
	return func(c *Client) { c.poll, c.first, c.most = poll, first, most }
}

// WithRequestTimeout sets the time one request may take.
func WithRequestTimeout(d time.Duration) Option {
	return func(c *Client) { c.readT, c.writeT = d, d }
}

// New makes a client. The errors never hold the secret.
func New(endpoint, accessKey, secretKey, version string, opts ...Option) (*Client, error) {
	u, err := ParseEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	if !ValidAccessKey(accessKey) || !ValidSecretKey(secretKey) {
		return nil, errors.New("the access key or the secret key does not have the form of one")
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if u.Scheme == "http" {
		// a proxy would read the secret
		transport.Proxy = nil
		dialer.Control = onlyPrivate
	}
	transport.DialContext = dialer.DialContext
	c := &Client{
		base:      u.String() + apiPath,
		access:    accessKey,
		secret:    secretKey,
		userAgent: "terraform-provider-rws/" + version,
		http: &http.Client{
			Transport: transport,
			// The API sends nobody elsewhere. Following would carry the credential along.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		write:  make(chan struct{}, 1),
		poll:   2 * time.Second,
		first:  500 * time.Millisecond,
		most:   10 * time.Second,
		tries:  7,
		readT:  30 * time.Second,
		writeT: 2 * time.Minute, // the API plans before it answers
	}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// Lock waits for this process's turn to change the tenant, and answers how to give it back. ctm does one
// change of a tenant at a time: without turns, VMs asked for together would use up each other's time.
func (c *Client) Lock(ctx context.Context) (func(), error) {
	select {
	case c.write <- struct{}{}:
		return func() { <-c.write }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// NewIdempotencyKey is made once for each create, and sent with each try of it.
func NewIdempotencyKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // it never fails
	return hex.EncodeToString(b)
}

// Tenant is the access key's tenant, its quota and network.
func (c *Client) Tenant(ctx context.Context) (*Tenant, error) {
	var t Tenant
	_, err := c.do(ctx, http.MethodGet, "/tenant", "", nil, only(http.StatusOK, &t))
	return &t, err
}

// HasFeature says whether the site has a feature. It asks the API once.
func (c *Client) HasFeature(ctx context.Context, name string) (bool, error) {
	c.featuresLock.Lock()
	defer c.featuresLock.Unlock()
	if c.features == nil {
		t, err := c.Tenant(ctx)
		if err != nil {
			return false, err
		}
		c.features = append([]string{}, t.Features...)
	}
	return slices.Contains(c.features, name), nil
}

// Images are those a VM can be made from.
func (c *Client) Images(ctx context.Context) ([]Image, error) {
	var a struct {
		Images []Image `json:"images"`
	}
	_, err := c.do(ctx, http.MethodGet, "/images", "", nil, only(http.StatusOK, &a))
	return a.Images, err
}

// VMs are the tenant's, all of them.
func (c *Client) VMs(ctx context.Context) ([]VM, error) {
	var a struct {
		VMs []VM `json:"vms"`
	}
	_, err := c.do(ctx, http.MethodGet, "/vms", "", nil, only(http.StatusOK, &a))
	return a.VMs, err
}

// VM is one VM by its name.
func (c *Client) VM(ctx context.Context, name string) (*VM, error) {
	var v VM
	_, err := c.do(ctx, http.MethodGet, vmPath(name), "", nil, only(http.StatusOK, &v))
	if err == nil && v.Name != name {
		return nil, fmt.Errorf("the API answered the VM %q when asked for %q", v.Name, name)
	}
	return &v, err
}

// CreateVM asks for a VM. The same key and VM again answers the same change.
func (c *Client) CreateVM(ctx context.Context, vm NewVM, idempotencyKey string) (*Change, error) {
	return c.change(ctx, http.MethodPost, "/vms", idempotencyKey, vm)
}

// UpdateVM changes a VM; no change is answered when it is so already.
func (c *Client) UpdateVM(ctx context.Context, name string, p VMPatch) (*Change, error) {
	return c.patch(ctx, vmPath(name), p)
}

// DeleteVM removes a VM.
func (c *Client) DeleteVM(ctx context.Context, name string) (*Change, error) {
	return c.change(ctx, http.MethodDelete, vmPath(name), "", nil)
}

// PublicAddresses are the tenant's static ones, and what the site has.
func (c *Client) PublicAddresses(ctx context.Context) ([]PublicAddress, []Pool, error) {
	var a struct {
		PublicAddresses []PublicAddress `json:"public_addresses"`
		Pools           []Pool          `json:"pools"`
	}
	_, err := c.do(ctx, http.MethodGet, "/public_addresses", "", nil, only(http.StatusOK, &a))
	return a.PublicAddresses, a.Pools, err
}

// PublicAddress is one static address by its name.
func (c *Client) PublicAddress(ctx context.Context, name string) (*PublicAddress, error) {
	var a PublicAddress
	_, err := c.do(ctx, http.MethodGet, addressPath(name), "", nil, only(http.StatusOK, &a))
	if err == nil && a.Name != name {
		return nil, fmt.Errorf("the API answered the public address %q when asked for %q", a.Name, name)
	}
	return &a, err
}

// CreatePublicAddress takes a static address.
func (c *Client) CreatePublicAddress(ctx context.Context, name, idempotencyKey string) (*Change, error) {
	return c.change(ctx, http.MethodPost, "/public_addresses", idempotencyKey, map[string]string{"name": name})
}

// AttachPublicAddress puts an address on a VM, also when it is on another; no change is answered when it is so already.
func (c *Client) AttachPublicAddress(ctx context.Context, name, vm string) (*Change, error) {
	return c.patch(ctx, addressPath(name), map[string]any{"vm": vm})
}

// DetachPublicAddress takes an address off a VM, if it is still on that one.
func (c *Client) DetachPublicAddress(ctx context.Context, name, from string) (*Change, error) {
	return c.patch(ctx, addressPath(name), map[string]any{"vm": nil, "from": from})
}

// DeletePublicAddress gives an address back.
func (c *Client) DeletePublicAddress(ctx context.Context, name string) (*Change, error) {
	return c.change(ctx, http.MethodDelete, addressPath(name), "", nil)
}

// SecurityGroups are the tenant's, all of them.
func (c *Client) SecurityGroups(ctx context.Context) ([]SecurityGroup, error) {
	var a struct {
		SecurityGroups []SecurityGroup `json:"security_groups"`
	}
	_, err := c.do(ctx, http.MethodGet, "/security_groups", "", nil, only(http.StatusOK, &a))
	return a.SecurityGroups, err
}

// SecurityGroup is one group by its name.
func (c *Client) SecurityGroup(ctx context.Context, name string) (*SecurityGroup, error) {
	var g SecurityGroup
	_, err := c.do(ctx, http.MethodGet, groupPath(name), "", nil, only(http.StatusOK, &g))
	if err == nil && g.Name != name {
		return nil, fmt.Errorf("the API answered the security group %q when asked for %q", g.Name, name)
	}
	return &g, err
}

// CreateSecurityGroup makes a group. The rules are never nil.
func (c *Client) CreateSecurityGroup(ctx context.Context, name string, rules []Rule, idempotencyKey string) (*Change, error) {
	return c.change(ctx, http.MethodPost, "/security_groups", idempotencyKey, map[string]any{"name": name, "rules": rules})
}

// UpdateSecurityGroup gives a group these rules and no other; no change is answered when it has them already.
func (c *Client) UpdateSecurityGroup(ctx context.Context, name string, rules []Rule) (*Change, error) {
	return c.patch(ctx, groupPath(name), map[string]any{"rules": rules})
}

// DeleteSecurityGroup takes a group off its VMs and removes it.
func (c *Client) DeleteSecurityGroup(ctx context.Context, name string) (*Change, error) {
	return c.change(ctx, http.MethodDelete, groupPath(name), "", nil)
}

// Change is one change by its id.
func (c *Client) Change(ctx context.Context, id ID) (*Change, error) {
	var ch Change
	if _, err := c.do(ctx, http.MethodGet, "/changes/"+url.PathEscape(string(id)), "", nil, only(http.StatusOK, &ch)); err != nil {
		return nil, err
	}
	return checked(&ch)
}

// Wait follows a change until it is done, it failed (a ChangeError) or the context ends, and leaves in ch how it
// was last seen. The API being away for a while does not end it: the change goes on without us.
func (c *Client) Wait(ctx context.Context, ch *Change) error {
	var last error
	for {
		if last == nil {
			switch ch.State {
			case StateDone:
				return nil
			case StateFailed:
				e := ch.Error
				if e == nil {
					e = &Error{Message: "the API does not say why"}
				}
				e.Message = c.clean(e.Message)
				return &ChangeError{Change: ch, Err: e}
			case StateRunning:
			default:
				return fmt.Errorf("change %s is in a state this provider does not know: %q", ch.ID, ch.State)
			}
		}
		if !sleep(ctx, c.poll) {
			return stopped(ctx, last)
		}
		next, err := c.Change(ctx, ch.ID)
		switch {
		case err == nil:
			*ch, last = *next, nil
		case ctx.Err() != nil:
			return stopped(ctx, last)
		case passing(err):
			last = err
		default:
			return err
		}
	}
}

func (c *Client) change(ctx context.Context, method, path, key string, body any) (*Change, error) {
	var ch Change
	if _, err := c.do(ctx, method, path, key, body, only(http.StatusAccepted, &ch)); err != nil {
		return nil, err
	}
	return checked(&ch)
}

// patch says how a thing is to be. No change is answered when it is so already.
func (c *Client) patch(ctx context.Context, path string, body any) (*Change, error) {
	var ch Change
	var thing json.RawMessage
	status, err := c.do(ctx, http.MethodPatch, path, "", body,
		map[int]any{http.StatusAccepted: &ch, http.StatusOK: &thing})
	if err != nil || status == http.StatusOK {
		return nil, err
	}
	return checked(&ch)
}

func checked(ch *Change) (*Change, error) {
	if ch.ID == "" {
		return nil, errors.New("the API answered a change without an id")
	}
	return ch, nil
}

func vmPath(name string) string { return "/vms/" + url.PathEscape(name) }

func addressPath(name string) string { return "/public_addresses/" + url.PathEscape(name) }

func groupPath(name string) string { return "/security_groups/" + url.PathEscape(name) }

func only(status int, into any) map[int]any { return map[int]any{status: into} }

// do sends a request until it has an answer that asking again would not change. Each request here is safe to
// repeat: a PATCH says how a thing is to be, a second DELETE finds nothing, a POST has its key. A bucket's key has none
// (CreateBucketKey).
func (c *Client) do(ctx context.Context, method, path, key string, body any, answers map[int]any) (int, error) {
	var sent []byte
	if body != nil {
		var err error
		if sent, err = json.Marshal(body); err != nil {
			return 0, err
		}
	}
	var last error
	wait, tries := c.first, 0
	for {
		if ctx.Err() != nil {
			return 0, stopped(ctx, last)
		}
		status, after, err := c.once(ctx, method, path, key, sent, answers)
		if err == nil {
			return status, nil
		}
		last = err
		if !passing(err) {
			return status, err
		}
		if !HasCode(err, CodeBusy) {
			if tries++; tries >= c.tries {
				return status, err
			}
		}
		d := wait/2 + jitter.N(wait/2+1)
		if after > d {
			d = min(after, time.Minute)
		}
		wait = min(wait*2, c.most)
		tflog.Debug(ctx, "RWS API: asking again", map[string]any{"method": method, "path": path, "after": d.String()})
		if !sleep(ctx, d) {
			return status, stopped(ctx, last)
		}
	}
}

// once sends a request one time.
func (c *Client) once(ctx context.Context, method, path, key string, body []byte, answers map[int]any) (int, time.Duration, error) {
	limit := c.readT
	if method != http.MethodGet {
		// An interrupted apply hears the answer to a change it has sent, so that it knows what it started.
		limit = c.writeT
		ctx = context.WithoutCancel(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, r)
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.access+":"+c.secret)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	start := time.Now()
	res, err := c.http.Do(req)
	if err != nil {
		return 0, 0, &lostError{err}
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	// never the headers or the bodies: they hold the credential and keys
	tflog.Debug(ctx, "RWS API", map[string]any{"method": method, "path": path, "status": res.StatusCode, "took": time.Since(start).String()})
	if err != nil {
		return 0, 0, &lostError{err}
	}
	if into, ok := answers[res.StatusCode]; ok {
		if into != nil && json.Unmarshal(data, into) != nil {
			return res.StatusCode, 0, c.strange(res)
		}
		return res.StatusCode, 0, nil
	}
	after := time.Duration(0)
	if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && n > 0 {
		after = time.Duration(min(n, 60)) * time.Second
	}
	return res.StatusCode, after, c.refusal(res, data)
}

func (c *Client) refusal(res *http.Response, data []byte) error {
	var a struct {
		Error *Error `json:"error"`
	}
	if json.Unmarshal(data, &a) != nil || a.Error == nil || a.Error.Code == "" || res.StatusCode < 400 {
		return c.strange(res)
	}
	a.Error.Status = res.StatusCode
	a.Error.Message = c.clean(a.Error.Message)
	return a.Error
}

// strange is for an answer that is not the API's. It has no code, so a 404 of some other server is never
// read as a VM that is gone.
func (c *Client) strange(res *http.Response) *Error {
	what := "HTTP " + strconv.Itoa(res.StatusCode)
	if to, err := res.Location(); err == nil {
		what += ", a redirect to " + to.Scheme + "://" + to.Host + ", which is not followed"
	} else if t := res.Header.Get("Content-Type"); t != "" {
		what += ", " + t
	}
	return &Error{Status: res.StatusCode, Message: c.clean("the answer is not the RWS API's (" + what + "): check the endpoint")}
}

func (c *Client) clean(s string) string { return strings.ReplaceAll(s, c.secret, "[secret key]") }

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
