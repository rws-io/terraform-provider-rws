package fakeapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Public addresses and security groups.

// the fields of a VM that a request may set
type publicFields struct {
	DynamicAddress *bool     `json:"dynamic_address"`
	SecurityGroups *[]string `json:"security_groups"`
}

func set(all []string) []string {
	all = slices.Clone(all)
	slices.Sort(all)
	return slices.Compact(all)
}

func (s *Server) publicOK(f publicFields) bool { status, _ := s.publicRefusal(f); return status == 0 }

func (s *Server) publicRefusal(f publicFields) (int, any) {
	named := f.SecurityGroups != nil && len(*f.SecurityGroups) > 0
	switch {
	case s.Site == OldAPI && (f.DynamicAddress != nil || f.SecurityGroups != nil):
		return 422, refuse("invalid", "not something to set here", "")
	case s.Site != SiteHasThem && f.DynamicAddress != nil && *f.DynamicAddress:
		return 422, refuse("unsupported", "this site has no public addresses", "dynamic_address")
	case s.Site != SiteHasThem && named:
		return 422, refuse("unsupported", "this site has no security groups", "security_groups")
	case named:
		for _, g := range *f.SecurityGroups {
			if _, ok := s.Groups[g]; !ok {
				return 422, refuse("invalid", "no security group "+g, "security_groups")
			}
		}
	}
	return 0, nil
}

// static is the address that a VM has.
func (s *Server) static(vm string) *Address {
	for _, a := range s.Addresses {
		if a.VM == vm && vm != "" {
			return a
		}
	}
	return nil
}

// dynamic gives a VM the dynamic address it is to have, or takes it back.
func (s *Server) dynamic(v *VM) {
	wants := v.WantsDynamic && v.Status == "running" && s.static(v.Name) == nil && !s.NoLeg
	switch {
	case wants && v.Dynamic == "" && s.FreeMoving > 0:
		s.FreeMoving--
		s.lent++
		v.Dynamic = fmt.Sprintf("198.51.100.%d", s.lent)
	case !wants && v.Dynamic != "":
		s.FreeMoving++
		v.Dynamic = ""
	}
}

// Move gives a VM another dynamic address, as happens by itself.
func (s *Server) Move(name string) {
	s.Lock()
	defer s.Unlock()
	v := s.VMs[name]
	had := v.WantsDynamic
	v.WantsDynamic = false
	s.dynamic(v)
	v.WantsDynamic = had
	s.dynamic(v)
}

// On is the VM that a static address is on; "none" when there is no such address.
func (s *Server) On(address string) string {
	s.Lock()
	defer s.Unlock()
	if a := s.Addresses[address]; a != nil {
		return a.VM
	}
	return "none"
}

// RulesOf is a copy of a group's rules, as protocol, port and network; nil when there is no such group.
func (s *Server) RulesOf(group string) (all []string) {
	s.Lock()
	defer s.Unlock()
	rules, ok := s.Groups[group]
	if !ok {
		return nil
	}
	all = []string{}
	for _, r := range rules {
		all = append(all, ruleKey(r))
	}
	slices.Sort(all)
	return all
}

// gone removes a VM; its static address stays, on no VM.
func (s *Server) gone(name string) {
	if v := s.VMs[name]; v != nil && v.Dynamic != "" {
		s.FreeMoving++
	}
	if a := s.static(name); a != nil {
		a.VM = ""
	}
	delete(s.VMs, name)
}

func (s *Server) open(v *VM) []Rule {
	all := []Rule{}
	for _, g := range v.Groups {
		all = append(all, s.Groups[g]...)
	}
	return unique(all)
}

func ruleKey(r Rule) string {
	port := ""
	if r.Port != nil {
		port = *r.Port
	}
	return r.Protocol + " " + port + " " + r.From
}

// unique has each rule once, in another order than they came: they are a set.
func unique(rules []Rule) []Rule {
	all := slices.Clone(rules)
	slices.SortFunc(all, func(a, b Rule) int { return -strings.Compare(ruleKey(a), ruleKey(b)) })
	return append([]Rule{}, slices.CompactFunc(all, func(a, b Rule) bool { return ruleKey(a) == ruleKey(b) })...)
}

var portForm = regexp.MustCompile(`^([0-9]{1,5})(?:-([0-9]{1,5}))?$`)

func badRule(r Rule) string {
	if p, err := netip.ParsePrefix(r.From); err != nil || !p.Addr().Is4() || p.Masked() != p {
		return "not a network: " + r.From
	}
	if r.Protocol == "icmp" {
		if r.Port != nil {
			return "icmp has no port"
		}
		return ""
	}
	if r.Protocol != "tcp" && r.Protocol != "udp" {
		return "not a protocol: " + r.Protocol
	}
	if r.Port == nil {
		return "no port"
	}
	m := portForm.FindStringSubmatch(*r.Port)
	if m == nil {
		return "not a port: " + *r.Port
	}
	first, _ := strconv.Atoi(m[1])
	last := first
	if m[2] != "" {
		last, _ = strconv.Atoi(m[2])
	}
	if first < 1 || last < first || last > 65535 {
		return "not a port: " + *r.Port
	}
	return ""
}

func (s *Server) saidAddress(a *Address) any {
	said := map[string]any{"name": a.Name, "address": a.Address, "vm": nil, "status": "detached"}
	if a.VM != "" {
		said["vm"], said["status"] = a.VM, "attached"
		if s.NoLeg {
			said["status"] = "pending"
		}
	}
	return said
}

func (s *Server) saidGroup(name string) any {
	vms := []string{}
	for _, v := range s.VMs {
		if slices.Contains(v.Groups, name) {
			vms = append(vms, v.Name)
		}
	}
	slices.Sort(vms)
	return map[string]any{"name": name, "rules": unique(s.Groups[name]), "vms": vms}
}

func sorted[V any](m map[string]V) (names []string) {
	for n := range m {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

func (s *Server) public(r *http.Request, what, name string, body []byte) (int, any) {
	if s.Site != SiteHasThem {
		return 422, refuse("unsupported", "this site has no public addresses", "")
	}
	key := r.Header.Get("Idempotency-Key")
	if had, ok := s.replies[key]; ok && key != "" && r.Method == "POST" {
		if had[0] != string(body) {
			return 409, refuse("taken", "this Idempotency-Key was used for another", "")
		}
		return 202, *s.changes[had[1]]
	}
	status, a := s.publicAnswer(r.Method, what, name, body)
	if c, ok := a.(change); ok && key != "" {
		s.replies[key] = [2]string{string(body), c.ID}
	}
	return status, a
}

func (s *Server) publicAnswer(method, what, name string, body []byte) (int, any) {
	var in map[string]json.RawMessage
	if method == "POST" || method == "PATCH" {
		if json.Unmarshal(body, &in) != nil {
			return 422, refuse("invalid", "not JSON", "")
		}
	}
	busy := func() (int, any) { return 409, refuse("busy", "ctm is at work on this tenant", "") }
	if what == "security_groups" {
		return s.group(method, name, in, busy)
	}
	a := s.Addresses[name]
	switch {
	case method == "GET" && name == "":
		all := []any{}
		for _, n := range sorted(s.Addresses) {
			all = append(all, s.saidAddress(s.Addresses[n]))
		}
		return 200, map[string]any{"public_addresses": all, "pools": []map[string]any{
			{"name": "dynamic", "total": 8, "free": s.FreeMoving}, {"name": "static", "total": 8, "free": s.FreeStatic}}}
	case method == "POST" && name == "":
		var new, vm string
		_ = json.Unmarshal(in["name"], &new)
		_ = json.Unmarshal(in["vm"], &vm)
		switch {
		case !nameForm.MatchString(new):
			return 422, refuse("invalid", "not a name", "name")
		case s.busy():
			return busy()
		case s.Addresses[new] != nil:
			return 409, refuse("taken", "there is an address called "+new, "name")
		case vm != "" && s.VMs[vm] == nil:
			return 422, refuse("invalid", "no VM "+vm, "vm")
		case vm != "" && s.static(vm) != nil:
			return 409, refuse("taken", vm+" has a static address", "vm")
		case len(s.Addresses) >= s.MaxStatic:
			return 422, refuse("over_quota", fmt.Sprintf("the quota is %d static addresses", s.MaxStatic), "name")
		case s.FreeStatic == 0:
			return 409, refuse("exhausted", "no static address is free", "name")
		}
		return 202, s.start("public_address", "create", new, vm, func() {
			s.FreeStatic--
			s.lent++
			s.Addresses[new] = &Address{Name: new, Address: fmt.Sprintf("203.0.113.%d", s.lent), VM: vm}
			if vm != "" {
				s.dynamic(s.VMs[vm])
			}
		}, func() {})
	case a == nil:
	case method == "GET":
		return 200, s.saidAddress(a)
	case method == "PATCH":
		var vm, from *string
		if in["vm"] == nil || json.Unmarshal(in["vm"], &vm) != nil {
			return 422, refuse("invalid", "say vm, a name or null", "vm")
		}
		_ = json.Unmarshal(in["from"], &from)
		to := ""
		if vm != nil {
			to = *vm
		}
		switch {
		case from != nil && vm != nil:
			return 422, refuse("invalid", "from goes with vm null alone", "from")
		case from != nil && a.VM != *from, a.VM == to:
			return 200, s.saidAddress(a)
		case to != "" && s.VMs[to] == nil:
			return 422, refuse("invalid", "no VM "+to, "vm")
		case to != "" && s.static(to) != nil:
			return 409, refuse("taken", to+" has a static address", "vm")
		case s.busy():
			return busy()
		}
		was := a.VM
		at := to
		if at == "" {
			at = was
		}
		return 202, s.start("public_address", "update", name, at, func() {
			a.VM = to
			for _, n := range []string{was, to} {
				if v := s.VMs[n]; v != nil {
					s.dynamic(v)
				}
			}
		}, func() {})
	case method == "DELETE":
		if s.busy() {
			return busy()
		}
		was := a.VM
		return 202, s.start("public_address", "remove", name, was, func() {
			delete(s.Addresses, name)
			s.FreeStatic++
			if v := s.VMs[was]; v != nil {
				s.dynamic(v)
			}
		}, func() {})
	}
	return 404, refuse("not_found", "nothing here by that name", "")
}

func (s *Server) group(method, name string, in map[string]json.RawMessage, busy func() (int, any)) (int, any) {
	var rules []Rule
	if method == "POST" || method == "PATCH" {
		if json.Unmarshal(in["rules"], &rules) != nil || rules == nil {
			return 422, refuse("invalid", "say the rules, [] for none", "rules")
		}
		for _, r := range rules {
			if why := badRule(r); why != "" {
				return 422, refuse("invalid", why, "rules")
			}
		}
		if rules = unique(rules); len(rules) > 50 {
			return 422, refuse("invalid", "at most 50 rules", "rules")
		}
	}
	had, there := s.Groups[name]
	switch {
	case method == "GET" && name == "":
		all := []any{}
		for _, n := range sorted(s.Groups) {
			all = append(all, s.saidGroup(n))
		}
		return 200, map[string]any{"security_groups": all}
	case method == "POST" && name == "":
		var new string
		_ = json.Unmarshal(in["name"], &new)
		switch _, taken := s.Groups[new]; {
		case !nameForm.MatchString(new):
			return 422, refuse("invalid", "not a name", "name")
		case s.busy():
			return busy()
		case taken:
			return 409, refuse("taken", "there is a group called "+new, "name")
		}
		return 202, s.start("security_group", "create", new, "", func() { s.Groups[new] = rules }, func() {})
	case !there:
	case method == "GET":
		return 200, s.saidGroup(name)
	case method == "PATCH":
		if reflect.DeepEqual(unique(had), rules) {
			return 200, s.saidGroup(name)
		}
		if s.busy() {
			return busy()
		}
		return 202, s.start("security_group", "update", name, "", func() { s.Groups[name] = rules }, func() {})
	case method == "DELETE":
		if s.busy() {
			return busy()
		}
		return 202, s.start("security_group", "remove", name, "", func() {
			delete(s.Groups, name)
			for _, v := range s.VMs {
				v.Groups = slices.DeleteFunc(slices.Clone(v.Groups), func(g string) bool { return g == name })
			}
		}, func() {})
	}
	return 404, refuse("not_found", "nothing here by that name", "")
}
