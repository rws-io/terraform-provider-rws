package fakeapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
)

// A tenant's DNS zones and their records: the console's docs/dns.md. It takes names and values in the one way the API
// writes them alone, so that a provider which sends them otherwise is found out.

// Record is one as it is kept here.
type Record struct {
	TTL    int64
	Values []string
	Made   int
}

// GivenDomain is the one domain that the tenant may have zones in.
const GivenDomain = "acme.example.com"

// RecordAt is a copy of a record, by its name and type in a zone; nil when there is none.
func (s *Server) RecordAt(zone, name, typ string) *Record {
	s.Lock()
	defer s.Unlock()
	if r := s.Zones[zone][name+"/"+typ]; r != nil {
		c := *r
		return &c
	}
	return nil
}

// HasZone says whether there is a zone.
func (s *Server) HasZone(zone string) bool {
	s.Lock()
	defer s.Unlock()
	return s.Zones[zone] != nil
}

// PutRecord makes a record without the API, as someone else would.
func (s *Server) PutRecord(zone, name, typ string, values ...string) {
	s.Lock()
	defer s.Unlock()
	s.made++
	s.Zones[zone][name+"/"+typ] = &Record{300, values, s.made}
}

func (s *Server) saidZone(zone string) any {
	return map[string]any{"name": zone, "records": len(s.Zones[zone]), "server": "192.0.2.53", "nameservers": []string{"ns.cloud.example.com"}}
}

func (s *Server) saidRecord(zone, id string) any {
	name, typ, _ := strings.Cut(id, "/")
	full := name + "." + zone
	if name == "@" {
		full = zone
	}
	r := s.Zones[zone][id]
	return map[string]any{"zone": zone, "name": name, "type": typ, "ttl": r.TTL, "values": slices.Clone(r.Values), "fqdn": full}
}

func (s *Server) dns(r *http.Request, body []byte) (int, any) {
	switch {
	case s.DNSDown != "":
		status := 422
		if s.DNSDown != "unsupported" {
			status = 503
		}
		return status, refuse(s.DNSDown, "the DNS server is down; nothing is changed", "")
	case s.Site != SiteHasThem:
		return 422, refuse("unsupported", "lab has no DNS for its tenants", "")
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/api/v1/dns_zones"), "/")[1:]
	for i := range parts {
		parts[i], _ = url.PathUnescape(parts[i])
	}
	none := func() (int, any) { return 404, refuse("not_found", "nothing here by that name", "") }
	if len(parts) == 0 {
		if r.Method == "POST" {
			return s.again(r, body, func() (int, any) { return s.makeZone(body) })
		}
		all := []any{}
		for _, z := range sorted(s.Zones) {
			all = append(all, s.saidZone(z))
		}
		return 200, map[string]any{"dns_zones": all}
	}
	zone := parts[0]
	if s.Zones[zone] == nil {
		return none()
	}
	if r.Method != "GET" && s.busy() {
		return 409, refuse("busy", "ctm is at work on this tenant", "")
	}
	switch {
	case len(parts) == 1 && r.Method == "GET":
		return 200, s.saidZone(zone)
	case len(parts) == 1 && r.Method == "DELETE":
		if n := len(s.Zones[zone]); n > 0 && r.URL.Query().Get("force") != "true" {
			s.FailNext = &Error{Code: "not_empty", Message: fmt.Sprintf("%s has %d records", zone, n)}
		}
		return 202, s.start("dns_zone", "remove", zone, "", func() { delete(s.Zones, zone) }, func() {})
	case len(parts) == 2 && r.Method == "POST":
		return s.again(r, body, func() (int, any) { return s.makeRecord(zone, body) })
	case len(parts) != 4 || s.Zones[zone][parts[2]+"/"+parts[3]] == nil:
		return none()
	}
	id := parts[2] + "/" + parts[3]
	switch had := s.Zones[zone][id]; r.Method {
	case "GET":
		return 200, s.saidRecord(zone, id)
	case "DELETE":
		return 202, s.start("dns_record", "remove", zone+"/"+id, "", func() { delete(s.Zones[zone], id) }, func() {})
	case "PATCH":
		next := *had
		next.Values = slices.Clone(had.Values) // what is read goes into the same array
		if json.Unmarshal(body, &next) != nil {
			return 422, refuse("invalid", "not JSON", "")
		}
		if next.Values = set(next.Values); reflect.DeepEqual(next, *had) {
			return 200, s.saidRecord(zone, id)
		}
		return 202, s.start("dns_record", "update", zone+"/"+id, "", func() {
			if !s.Forgets {
				*had = next
			}
		}, func() {})
	}
	return none()
}

func (s *Server) makeZone(body []byte) (int, any) {
	var in struct{ Name string }
	if json.Unmarshal(body, &in) != nil || in.Name != strings.ToLower(in.Name) || strings.HasSuffix(in.Name, ".") {
		return 422, refuse("invalid", "not a domain", "name")
	}
	if s.Zones[in.Name] != nil {
		return 409, refuse("taken", "there is a zone "+in.Name+" already", "name")
	}
	if s.busy() {
		return 409, refuse("busy", "ctm is at work on this tenant", "")
	}
	if in.Name != GivenDomain && !strings.HasSuffix(in.Name, "."+GivenDomain) {
		s.FailNext = &Error{Code: "refused", Message: "acme may not have a zone " + in.Name}
	}
	return 202, s.start("dns_zone", "create", in.Name, "", func() { s.Zones[in.Name] = map[string]*Record{} }, func() {})
}

func (s *Server) makeRecord(zone string, body []byte) (int, any) {
	var in struct {
		Name, Type string
		Record
	}
	if json.Unmarshal(body, &in) != nil || in.Name == "" || strings.HasSuffix(in.Name, zone) || len(in.Values) == 0 || in.TTL < 30 {
		return 422, refuse("invalid", "not a record", "name")
	}
	id := in.Name + "/" + in.Type
	if s.Zones[zone][id] != nil {
		return 409, refuse("taken", "there is a record "+id+" already", "name")
	}
	for had := range s.Zones[zone] {
		if name, typ, _ := strings.Cut(had, "/"); name == in.Name && (typ == "CNAME" || in.Type == "CNAME") {
			field := "type"
			s.FailNext = &Error{Code: "taken", Message: in.Name + " has " + typ + " already: a CNAME is the only record of its name", Field: &field}
		}
	}
	return 202, s.start("dns_record", "create", zone+"/"+id, "", func() {
		s.made++
		s.Zones[zone][id] = &Record{in.TTL, set(in.Values), s.made}
	}, func() {})
}
