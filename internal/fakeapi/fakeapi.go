// Package fakeapi answers the contract of the RWS API, version 1, from memory. For tests.
package fakeapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rws-io/terraform-provider-rws/internal/sizes"
)

// The one key it knows. It opens nothing.
const (
	AccessKey = "RWSKFAKEFAKEFAKEFAKE"
	SecretKey = "fake-fake-fake-fake-fake-fake-fake-fake-fak"
)

var nameForm = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`)

// VM is a VM as it is kept here.
type VM struct {
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	Power   string  `json:"power"`
	Image   string  `json:"image"`
	Cores   int64   `json:"cores"`
	Memory  string  `json:"memory"`
	Disk    string  `json:"disk"`
	Address *string `json:"address"`
	User    *string `json:"user"`
	Node    *string `json:"node"`
	Made    int     `json:"-"` // counts up: two VMs of one name differ in it
	// who logs in, which a Silent server does not say
	SSHKey     string `json:"-"`
	TenantKeys bool   `json:"-"`
	// its public address and groups, which a site without them does not say
	WantsDynamic bool     `json:"-"`
	Dynamic      string   `json:"-"` // the address it has; empty: none
	Groups       []string `json:"-"`
}

// Address is a static public address.
type Address struct{ Name, Address, VM string }

// Rule is one of a security group.
type Rule struct {
	Protocol string  `json:"protocol"`
	Port     *string `json:"port"`
	From     string  `json:"from"`
}

// What a site can be like, as to public addresses and security groups.
const (
	SiteHasThem = iota
	SiteHasNone // ctm knows them, and the site has none
	OldCTM      // the API knows them, and its ctm does not: a VM's fields are null
	OldAPI      // an API of before them
)

// said is a VM as it is answered: a copy, since it is written out after the lock.
func (s *Server) said(v *VM) any {
	if s.Silent {
		return *v
	}
	a := struct {
		VM
		SSHPublicKey *string `json:"ssh_public_key"`
		TenantKeys   bool    `json:"tenant_keys"`
	}{VM: *v, TenantKeys: v.TenantKeys}
	if v.SSHKey != "" {
		key := v.SSHKey
		a.SSHPublicKey = &key
	}
	if s.Site == OldAPI {
		return a
	}
	var b struct{ Address, Kind, Name *string }
	groups, wants, open := any(nil), any(nil), any(nil)
	if s.Site != OldCTM {
		groups, wants, open = append([]string{}, v.Groups...), v.WantsDynamic, s.open(v)
	}
	if on := s.static(v.Name); on != nil {
		static, address, name := "static", on.Address, on.Name
		b.Address, b.Kind, b.Name = &address, &static, &name
	} else if v.Dynamic != "" {
		dynamic, address := "dynamic", v.Dynamic
		b.Address, b.Kind = &address, &dynamic
	}
	all := map[string]any{}
	text, _ := json.Marshal(a)
	_ = json.Unmarshal(text, &all)
	all["public_address"], all["public_address_kind"], all["public_address_name"] = b.Address, b.Kind, b.Name
	all["dynamic_address"], all["security_groups"], all["open"] = wants, groups, open
	return all
}

// Error is the body of a refusal.
type Error struct {
	Code    string  `json:"code"`
	Message string  `json:"message"`
	Field   *string `json:"field"`
}

type change struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	VM         *string    `json:"vm"`
	Action     string     `json:"action"`
	State      string     `json:"state"`
	Error      *Error     `json:"error"`
	Answers    *bool      `json:"answers"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	apply      func()
	undo       func()
	quiet      bool // whether the VM answers is not looked at
}

// Request is one that came.
type Request struct {
	Method, Path, Key, Auth, Body string
}

// Fault is something that goes wrong with the next request it matches.
type Fault struct {
	Method string // empty: any
	Prefix string // of the path after /api/v1
	// One of these:
	Status     int    // answer this, with Code
	Code       string // the error's code; empty: a body that is not the API's
	Header     map[string]string
	DropBefore bool // close the connection, nothing done
	DropAfter  bool // do it, then close the connection
}

// Server is the fake. Its fields are read and changed under Lock.
type Server struct {
	sync.Mutex
	Work       time.Duration // how long a change takes
	VMs        map[string]*VM
	MaxVMs     int
	Dated      bool   // answer an image's dated name
	Late       bool   // a new VM is not found until its change is done
	FailNext   *Error // the next change fails with this
	FailKeeps  bool   // and its VM stays
	NoKeys     bool   // ssh_public_key is unsupported
	Silent     bool   // an API from before tenant_keys: every VM has them, and none says who logs in
	Site       int    // SiteHasThem, or another
	NoAnswer   bool   // a VM does not answer in time
	NoLeg      bool   // the tenant's network is new: an address is taken, and a VM has none yet
	MaxStatic  int    // the tenant's quota of static addresses
	FreeStatic int    // what the site has left
	FreeMoving int    // and of dynamic ones
	Addresses  map[string]*Address
	Groups     map[string][]Rule
	Buckets    map[string]*Bucket
	MaxStorage int64 // the quota, in GiB
	Forgets    bool  // a bucket's or a record's change is said to be done, and is not
	Images     map[string]*Image
	NoImages   bool                          // the site keeps none of its tenants'
	SaysImages bool                          // the quota has an entry images, and the features do not wait for a VM
	Stops      int                           // how often a VM was shut down to be saved
	Zones      map[string]map[string]*Record // by zone, then name/type
	DNSDown    string                        // the DNS server does not run: the code that says so
	Requests   []Request
	faults     []Fault
	changes    map[string]*change
	replies    map[string][2]string // idempotency key: body, change
	made, last int
	lent       int // counts public addresses up: none is given twice
}

// New is a server without VMs.
func New() *Server {
	return &Server{VMs: map[string]*VM{}, MaxVMs: 5, MaxStatic: 2, FreeStatic: 8, FreeMoving: 8,
		Addresses: map[string]*Address{}, Groups: map[string][]Rule{}, Buckets: map[string]*Bucket{}, MaxStorage: 10,
		Images: map[string]*Image{}, Zones: map[string]map[string]*Record{},
		changes: map[string]*change{}, replies: map[string][2]string{}}
}

// Fail adds faults, used up one by one in their order.
func (s *Server) Fail(f ...Fault) {
	s.Lock()
	defer s.Unlock()
	s.faults = append(s.faults, f...)
}

// Count is how many requests of a method came for paths with a prefix.
func (s *Server) Count(method, prefix string) (n int) {
	s.Lock()
	defer s.Unlock()
	for _, r := range s.Requests {
		if r.Method == method && strings.HasPrefix(r.Path, prefix) {
			n++
		}
	}
	return n
}

// Forget empties the list of requests.
func (s *Server) Forget() {
	s.Lock()
	defer s.Unlock()
	s.Requests = nil
}

// Get is a copy of a VM; nil when there is none.
func (s *Server) Get(name string) *VM {
	s.Lock()
	defer s.Unlock()
	if v := s.VMs[name]; v != nil {
		c := *v
		return &c
	}
	return nil
}

// Remove takes a VM away without the API, as someone else would.
func (s *Server) Remove(name string) {
	s.Lock()
	defer s.Unlock()
	s.gone(name)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	s.Lock()
	s.Requests = append(s.Requests, Request{r.Method, path, r.Header.Get("Idempotency-Key"), r.Header.Get("Authorization"), string(body)})
	var fault *Fault
	for i, f := range s.faults {
		if (f.Method == "" || f.Method == r.Method) && strings.HasPrefix(path, f.Prefix) {
			fault = &f
			s.faults = append(s.faults[:i:i], s.faults[i+1:]...)
			break
		}
	}
	s.Unlock()
	if fault != nil {
		switch {
		case fault.DropBefore:
			panic(http.ErrAbortHandler)
		case fault.DropAfter:
			s.answer(r, path, body)
			panic(http.ErrAbortHandler)
		}
		for k, v := range fault.Header {
			w.Header().Set(k, v)
		}
		if fault.Code == "" {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(fault.Status)
			_, _ = io.WriteString(w, "<html>not the API</html>")
			return
		}
		reply(w, fault.Status, refuse(fault.Code, "injected: "+fault.Code, ""))
		return
	}
	status, a := s.answer(r, path, body)
	reply(w, status, a)
}

func reply(w http.ResponseWriter, status int, a any) {
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(a)
}

func refuse(code, message, field string) map[string]*Error {
	e := &Error{Code: code, Message: message}
	if field != "" {
		e.Field = &field
	}
	return map[string]*Error{"error": e}
}

func (s *Server) answer(r *http.Request, path string, body []byte) (int, any) {
	if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
		return 404, "no such page"
	}
	if r.Header.Get("Authorization") != "Bearer "+AccessKey+":"+SecretKey {
		return 401, refuse("unauthorized", "no such access key", "")
	}
	s.Lock()
	defer s.Unlock()
	what, name, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch {
	case r.Method == "GET" && path == "/tenant":
		quota := []map[string]any{{"name": "instances", "used": len(s.VMs), "limit": s.MaxVMs}, {"name": "memory", "used": "1G", "limit": "8G"}}
		t := map[string]any{"tenant": "acme", "site": "lab", "status": "ready",
			"network": map[string]any{"cidr": "10.0.0.0/24", "gateway": "10.0.0.1"}}
		switch s.Site {
		case SiteHasThem:
			quota = append(quota, map[string]any{"name": "public_addresses", "used": len(s.Addresses), "limit": s.MaxStatic})
			quota = append(quota, map[string]any{"name": "storage", "used": fmt.Sprintf("%dG", s.stored("")), "limit": fmt.Sprintf("%dG", s.MaxStorage)})
			features := []string{"public_addresses", "security_groups", "buckets"}
			if s.knowsImages() {
				features = append(features, "images")
			}
			if s.DNSDown == "" {
				features = append(features, "dns")
			}
			if s.SaysImages && !s.NoImages {
				quota = append(quota, map[string]any{"name": "images", "used": len(s.Images), "limit": 5})
			}
			t["features"], t["domains"] = features, []string{GivenDomain}
		case SiteHasNone, OldCTM:
			t["features"] = []string{}
		}
		t["quota"] = quota
		return 200, t
	case r.Method == "GET" && path == "/images":
		return s.allImages()
	case r.Method == "GET" && path == "/vms":
		all := []any{}
		for _, v := range s.VMs {
			all = append(all, s.said(v))
		}
		return 200, map[string]any{"vms": all}
	case r.Method == "GET" && what == "changes":
		if c := s.changes[name]; c != nil {
			copied := *c
			return 200, copied
		}
	case what == "public_addresses" || what == "security_groups":
		if s.Site != OldAPI {
			return s.public(r, what, name, body)
		}
	case what == "images":
		if s.Site != OldAPI {
			return s.images(r, name, body)
		}
	case what == "dns_zones":
		if s.Site != OldAPI {
			return s.dns(r, body)
		}
	case what == "buckets":
		if s.Site != OldAPI {
			return s.buckets(r, name, body)
		}
	case r.Method == "POST" && path == "/vms":
		return s.create(r.Header.Get("Idempotency-Key"), body)
	case what == "vms" && s.VMs[name] != nil && (!s.Late || s.VMs[name].Status != "pending"):
		v := s.VMs[name]
		switch r.Method {
		case "GET":
			return 200, s.said(v)
		case "PATCH":
			return s.update(v, body)
		case "DELETE":
			if s.busy() {
				return 409, refuse("busy", "ctm is at work on this tenant", "")
			}
			was := v.Status
			v.Status = "removing"
			return 202, s.start("vm", "remove", name, name, func() { s.gone(name) }, func() { v.Status = was })
		}
	}
	return 404, refuse("not_found", "nothing here by that name", "")
}

func (s *Server) create(key string, body []byte) (int, any) {
	if had, ok := s.replies[key]; ok && key != "" {
		if had[0] != string(body) {
			return 409, refuse("taken", "this Idempotency-Key was used for another VM", "")
		}
		return 202, *s.changes[had[1]]
	}
	var in struct {
		Name, Image, Memory, Disk string
		Cores                     int64
		SSHPublicKey              *string `json:"ssh_public_key"`
		TenantKeys                bool    `json:"tenant_keys"`
		publicFields
	}
	if json.Unmarshal(body, &in) != nil {
		return 422, refuse("invalid", "not JSON", "")
	}
	mem, okMem := sizes.MiB(in.Memory)
	disk, okDisk := sizes.MiB(in.Disk)
	switch {
	case !nameForm.MatchString(in.Name):
		return 422, refuse("invalid", "not a name", "name")
	case !slices.Contains(siteImages, in.Image) && s.Images[in.Image] == nil:
		return 422, refuse("invalid", "no such image: "+in.Image, "image")
	case !okMem || mem < 256:
		return 422, refuse("invalid", "at least 256M", "memory")
	case !okDisk || disk < 3*1024:
		return 422, refuse("invalid", "at least 3G", "disk")
	case s.Images[in.Image] != nil && sizes.Less(in.Disk, s.Images[in.Image].Disk):
		return 422, refuse("invalid", "a VM of "+in.Image+" needs a disk of "+s.Images[in.Image].Disk+" or more", "disk")
	case s.busy():
		return 409, refuse("busy", "ctm is at work on this tenant", "")
	case s.VMs[in.Name] != nil:
		return 409, refuse("taken", "there is a VM called "+in.Name, "name")
	case s.Silent && in.TenantKeys:
		return 422, refuse("invalid", "tenant_keys is not something to set here", "tenant_keys")
	case !s.Silent && in.SSHPublicKey == nil && !in.TenantKeys:
		return 422, refuse("invalid", "nobody could log in", "ssh_public_key")
	case s.NoKeys && in.SSHPublicKey != nil:
		return 422, refuse("unsupported", "this ctm cannot give one VM a key", "ssh_public_key")
	case !s.publicOK(in.publicFields):
		return s.publicRefusal(in.publicFields)
	case s.Site == SiteHasThem && (in.DynamicAddress == nil || *in.DynamicAddress) && s.FreeMoving == 0:
		return 409, refuse("exhausted", "no dynamic address is free", "dynamic_address")
	case len(s.VMs) >= s.MaxVMs:
		return 422, refuse("over_quota", fmt.Sprintf("the quota is %d instances", s.MaxVMs), "")
	}
	s.made++
	address, user, node := fmt.Sprintf("10.0.0.%d", 9+s.made), "debian", "n1"
	v := &VM{Name: in.Name, Status: "pending", Power: "running", Image: in.Image, Cores: in.Cores,
		Memory: in.Memory, Disk: in.Disk, TenantKeys: in.TenantKeys || s.Silent, Made: s.made}
	if in.SSHPublicKey != nil {
		v.SSHKey = *in.SSHPublicKey
	}
	v.WantsDynamic = s.Site == SiteHasThem && (in.DynamicAddress == nil || *in.DynamicAddress)
	if in.SecurityGroups != nil {
		v.Groups = set(*in.SecurityGroups)
	}
	if s.Dated && in.Image == "debian-13" {
		v.Image = "debian-13-20261217"
	}
	s.VMs[in.Name] = v
	c := s.start("vm", "create", in.Name, in.Name, func() {
		v.Status, v.Address, v.User, v.Node = "running", &address, &user, &node
		s.dynamic(v)
	}, func() {
		if s.VMs[in.Name] == v {
			s.gone(in.Name)
		}
	})
	if key != "" {
		s.replies[key] = [2]string{string(body), c.ID}
	}
	return 202, c
}

func (s *Server) update(v *VM, body []byte) (int, any) {
	var in struct {
		Cores               *int64
		Memory, Disk, Power *string
		publicFields
	}
	if json.Unmarshal(body, &in) != nil {
		return 422, refuse("invalid", "not JSON", "")
	}
	next := *v
	if in.Cores != nil {
		next.Cores = *in.Cores
	}
	if in.Memory != nil {
		next.Memory = *in.Memory
	}
	if in.Disk != nil {
		if sizes.Less(*in.Disk, v.Disk) {
			return 422, refuse("invalid", "a disk does not shrink", "disk")
		}
		next.Disk = *in.Disk
	}
	if in.Power != nil {
		next.Power, next.Status = *in.Power, *in.Power
	}
	if !s.publicOK(in.publicFields) {
		return s.publicRefusal(in.publicFields)
	}
	if in.DynamicAddress != nil {
		next.WantsDynamic = *in.DynamicAddress
	}
	if in.SecurityGroups != nil {
		next.Groups = set(*in.SecurityGroups)
	}
	if s.busy() {
		return 409, refuse("busy", "ctm is at work on this tenant", "")
	}
	if len(next.Groups) == 0 && len(v.Groups) == 0 {
		next.Groups = v.Groups
	}
	if reflect.DeepEqual(next, *v) {
		return 200, s.said(v)
	}
	c := s.start("vm", "update", v.Name, v.Name, func() { *v = next; s.dynamic(v) }, func() {})
	s.changes[c.ID].quiet = next.Cores == v.Cores && next.Memory == v.Memory && next.Disk == v.Disk &&
		(next.Power == v.Power || next.Power != "running")
	return 202, c
}

func (s *Server) busy() bool {
	for _, c := range s.changes {
		if c.State == "running" {
			return true
		}
	}
	return false
}

// start answers a copy of a change that ends by itself.
func (s *Server) start(kind, action, name, vm string, apply, undo func()) change {
	s.last++
	c := &change{ID: fmt.Sprint("c", s.last), Kind: kind, Name: name, Action: action, State: "running", CreatedAt: time.Now(), apply: apply, undo: undo}
	if vm != "" {
		c.VM = &vm
	}
	s.changes[c.ID] = c
	copied := *c
	fail, keeps := s.FailNext, s.FailKeeps
	s.FailNext = nil
	time.AfterFunc(s.Work, func() {
		s.Lock()
		defer s.Unlock()
		now := time.Now()
		c.FinishedAt = &now
		if fail != nil && fail.Code == "unconfirmed" { // done and kept
			c.State, c.Error = "failed", fail
			c.apply()
			return
		}
		if fail != nil {
			c.State, c.Error = "failed", fail
			switch {
			case !keeps:
				c.undo()
			case kind == "image": // it is kept, and its VM did not start
				c.apply()
			}
			return
		}
		if (kind == "vm" || kind == "image") && action != "remove" && !c.quiet && s.Site == SiteHasThem {
			answers := !s.NoAnswer
			c.Answers = &answers
		}
		c.State = "done"
		c.apply()
	})
	return copied
}
