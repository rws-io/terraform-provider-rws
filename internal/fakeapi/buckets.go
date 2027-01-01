package fakeapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Buckets and their keys: the console's docs/buckets.md.

// Bucket is one as it is kept here.
type Bucket struct {
	GiB     int64
	Public  bool
	Origins []string
	Objects int
	Keys    map[string]*BucketKey
	Made    int // counts up: two buckets of one name differ in it
}

// BucketKey is one key. Its secret is kept to compare with what a client has.
type BucketKey struct{ ID, Secret, Access string }

// TakenBucket is another tenant's.
const TakenBucket = "somebody-elses"

var (
	bucketForm = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
	sizeForm   = regexp.MustCompile(`^([1-9][0-9]*)([GT])$`)
	originForm = regexp.MustCompile(`^(\*|https?://[a-z0-9.-]+(:[0-9]{1,5})?)$`)
)

// BucketAt is a copy of a bucket, its keys too; nil when there is none.
func (s *Server) BucketAt(name string) *Bucket {
	s.Lock()
	defer s.Unlock()
	b := s.Buckets[name]
	if b == nil {
		return nil
	}
	c := *b
	c.Keys = map[string]*BucketKey{}
	for n, k := range b.Keys {
		had := *k
		c.Keys[n] = &had
	}
	return &c
}

// Put puts objects in a bucket.
func (s *Server) Put(bucket string, objects int) {
	s.Lock()
	defer s.Unlock()
	s.Buckets[bucket].Objects = objects
}

// stored is the sizes of the buckets but one together.
func (s *Server) stored(but string) (all int64) {
	for n, b := range s.Buckets {
		if n != but {
			all += b.GiB
		}
	}
	return all
}

func (s *Server) saidBucket(name string) any {
	b := s.Buckets[name]
	return map[string]any{"name": name, "status": "ok", "max_size": fmt.Sprintf("%dG", b.GiB), "used": b.Objects * 10, "objects": b.Objects,
		"public": b.Public, "cors_origins": append([]string{}, b.Origins...), "url": "https://" + name + ".storage.sin.example.com",
		"endpoint": "https://storage.sin.example.com", "region": "sin", "certificate": "site"}
}

func (s *Server) buckets(r *http.Request, rest string, body []byte) (int, any) {
	if s.Site != SiteHasThem {
		return 422, refuse("unsupported", "this site has no storage", "")
	}
	name, more, keys := strings.Cut(rest, "/keys")
	if keys {
		return s.bucketKeys(r.Method, name, strings.TrimPrefix(more, "/"), body)
	}
	idem := r.Header.Get("Idempotency-Key")
	if had, ok := s.replies[idem]; ok && idem != "" && r.Method == "POST" {
		if had[0] != string(body) {
			return 409, refuse("taken", "this Idempotency-Key was used for another", "")
		}
		return 202, *s.changes[had[1]]
	}
	status, a := s.bucket(r, name, body)
	if c, ok := a.(change); ok && idem != "" {
		s.replies[idem] = [2]string{string(body), c.ID}
	}
	return status, a
}

func (s *Server) bucket(r *http.Request, name string, body []byte) (int, any) {
	var in struct {
		Name    string    `json:"name"`
		MaxSize *string   `json:"max_size"`
		Public  *bool     `json:"public"`
		Origins *[]string `json:"cors_origins"`
	}
	if r.Method == "POST" || r.Method == "PATCH" {
		if json.Unmarshal(body, &in) != nil {
			return 422, refuse("invalid", "not JSON", "")
		}
	}
	b := s.Buckets[name]
	next := Bucket{GiB: 1, Keys: map[string]*BucketKey{}}
	if b != nil {
		next = *b
	}
	if in.MaxSize != nil {
		m := sizeForm.FindStringSubmatch(*in.MaxSize)
		if m == nil {
			return 422, refuse("invalid", "not a size", "max_size")
		}
		next.GiB, _ = strconv.ParseInt(m[1], 10, 64)
		if m[2] == "T" {
			next.GiB *= 1024
		}
	}
	if in.Public != nil {
		next.Public = *in.Public
	}
	if in.Origins != nil {
		for _, o := range *in.Origins {
			if !originForm.MatchString(o) {
				return 422, refuse("invalid", "not an origin: "+o, "cors_origins")
			}
		}
		next.Origins = set(*in.Origins)
	}
	over := func(name string) *Error {
		if all := s.stored(name) + next.GiB; all > s.MaxStorage {
			field := "max_size"
			return &Error{Code: "over_quota", Message: fmt.Sprintf("over the quota: storage: %dG asked for, the quota is %dG", all, s.MaxStorage), Field: &field}
		}
		return nil
	}
	// what ctm refuses comes in the change
	refused := func(e *Error, apply func()) func() {
		if e != nil {
			s.FailNext = e
			return func() {}
		}
		return apply
	}
	switch {
	case r.Method == "GET" && name == "":
		all := []any{}
		for _, n := range sorted(s.Buckets) {
			all = append(all, s.saidBucket(n))
		}
		return 200, map[string]any{"buckets": all}
	case r.Method == "POST" && name == "":
		switch {
		case !bucketForm.MatchString(in.Name):
			return 422, refuse("invalid", "not a bucket's name", "name")
		case s.busy():
			return 409, refuse("busy", "ctm is at work on this tenant", "")
		case s.Buckets[in.Name] != nil:
			return 409, refuse("taken", "there is a bucket "+in.Name, "name")
		}
		e := over(in.Name)
		if in.Name == TakenBucket {
			field := "name"
			e = &Error{Code: "taken", Message: "the name " + in.Name + " is taken: a bucket's name is its own among all tenants'", Field: &field}
		}
		return 202, s.start("bucket", "create", in.Name, "", refused(e, func() {
			s.made++
			next.Made = s.made
			s.Buckets[in.Name] = &next
		}), func() {})
	case b == nil:
	case r.Method == "GET":
		return 200, s.saidBucket(name)
	case r.Method == "PATCH":
		if next.GiB == b.GiB && next.Public == b.Public && slices.Equal(next.Origins, b.Origins) {
			return 200, s.saidBucket(name)
		}
		if s.busy() {
			return 409, refuse("busy", "ctm is at work on this tenant", "")
		}
		return 202, s.start("bucket", "update", name, "", refused(over(name), func() {
			if s.Forgets {
				return
			}
			b.GiB, b.Public, b.Origins = next.GiB, next.Public, next.Origins
		}), func() {})
	case r.Method == "DELETE":
		if s.busy() {
			return 409, refuse("busy", "ctm is at work on this tenant", "")
		}
		var e *Error
		if b.Objects > 0 && r.URL.Query().Get("force") != "true" {
			e = &Error{Code: "not_empty", Message: fmt.Sprintf("%s has %d objects in it", name, b.Objects)}
		}
		return 202, s.start("bucket", "remove", name, "", refused(e, func() { delete(s.Buckets, name) }), func() {})
	}
	return 404, refuse("not_found", "nothing here by that name", "")
}

func (s *Server) bucketKeys(method, bucket, name string, body []byte) (int, any) {
	b := s.Buckets[bucket]
	if b == nil {
		return 404, refuse("not_found", "nothing here by that name", "")
	}
	said := func(n string) map[string]any {
		return map[string]any{"name": n, "bucket": bucket, "access": b.Keys[n].Access, "access_key_id": b.Keys[n].ID}
	}
	switch {
	case method == "GET" && name == "":
		all := []any{}
		for _, n := range sorted(b.Keys) {
			all = append(all, said(n))
		}
		return 200, map[string]any{"keys": all}
	case method == "POST" && name == "":
		in := struct{ Name, Access string }{Access: "read_write"}
		if json.Unmarshal(body, &in) != nil || !nameForm.MatchString(in.Name) {
			return 422, refuse("invalid", "not a name", "name")
		}
		if b.Keys[in.Name] != nil {
			return 409, refuse("taken", "there is a key "+in.Name, "name")
		}
		s.made++
		b.Keys[in.Name] = &BucketKey{fmt.Sprintf("GK%024d", s.made), fmt.Sprintf("bucket-secret-%d", s.made), in.Access}
		a := said(in.Name)
		a["secret_access_key"] = b.Keys[in.Name].Secret
		return 201, a
	case b.Keys[name] == nil:
	case method == "GET":
		return 200, said(name)
	case method == "DELETE":
		delete(b.Keys, name)
		return 204, nil
	}
	return 404, refuse("not_found", "nothing here by that name", "")
}
