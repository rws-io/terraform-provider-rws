// Package fakeapi answers the contract of the RWS API, version 1, from memory. For tests.
package fakeapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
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
}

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
	return a
}

// Error is the body of a refusal.
type Error struct {
	Code    string  `json:"code"`
	Message string  `json:"message"`
	Field   *string `json:"field"`
}

type change struct {
	ID         string     `json:"id"`
	VM         string     `json:"vm"`
	Action     string     `json:"action"`
	State      string     `json:"state"`
	Error      *Error     `json:"error"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	apply      func()
	undo       func()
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
	Requests   []Request
	faults     []Fault
	changes    map[string]*change
	replies    map[string][2]string // idempotency key: body, change
	made, last int
}

// New is a server without VMs.
func New() *Server {
	return &Server{VMs: map[string]*VM{}, MaxVMs: 5, changes: map[string]*change{}, replies: map[string][2]string{}}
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
	delete(s.VMs, name)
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
		return 200, map[string]any{"tenant": "acme", "site": "lab", "status": "ready",
			"quota":   []map[string]any{{"name": "instances", "used": len(s.VMs), "limit": s.MaxVMs}, {"name": "memory", "used": "1G", "limit": "8G"}},
			"network": map[string]any{"cidr": "10.0.0.0/24", "gateway": "10.0.0.1"}}
	case r.Method == "GET" && path == "/images":
		return 200, map[string]any{"images": []map[string]any{
			{"name": "debian-13-20261101", "latest": nil}, {"name": "debian-13-20261217", "latest": "debian-13"}}}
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
			return 202, s.start("remove", name, func() { delete(s.VMs, name) }, func() { v.Status = was })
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
	}
	if json.Unmarshal(body, &in) != nil {
		return 422, refuse("invalid", "not JSON", "")
	}
	mem, okMem := sizes.MiB(in.Memory)
	disk, okDisk := sizes.MiB(in.Disk)
	switch {
	case !nameForm.MatchString(in.Name):
		return 422, refuse("invalid", "not a name", "name")
	case in.Image != "debian-13" && in.Image != "debian-13-20261101" && in.Image != "debian-13-20261217":
		return 422, refuse("invalid", "no such image: "+in.Image, "image")
	case !okMem || mem < 256:
		return 422, refuse("invalid", "at least 256M", "memory")
	case !okDisk || disk < 3*1024:
		return 422, refuse("invalid", "at least 3G", "disk")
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
	if s.Dated && in.Image == "debian-13" {
		v.Image = "debian-13-20261217"
	}
	s.VMs[in.Name] = v
	c := s.start("create", in.Name, func() {
		v.Status, v.Address, v.User, v.Node = "running", &address, &user, &node
	}, func() {
		if s.VMs[in.Name] == v {
			delete(s.VMs, in.Name)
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
	if s.busy() {
		return 409, refuse("busy", "ctm is at work on this tenant", "")
	}
	if next == *v {
		return 200, s.said(v)
	}
	return 202, s.start("update", v.Name, func() { *v = next }, func() {})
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
func (s *Server) start(action, vm string, apply, undo func()) change {
	s.last++
	c := &change{ID: fmt.Sprint("c", s.last), VM: vm, Action: action, State: "running", CreatedAt: time.Now(), apply: apply, undo: undo}
	s.changes[c.ID] = c
	copied := *c
	fail, keeps := s.FailNext, s.FailKeeps
	s.FailNext = nil
	time.AfterFunc(s.Work, func() {
		s.Lock()
		defer s.Unlock()
		now := time.Now()
		c.FinishedAt = &now
		if fail != nil {
			c.State, c.Error = "failed", fail
			if !keeps {
				c.undo()
			}
			return
		}
		c.State = "done"
		c.apply()
	})
	return copied
}
