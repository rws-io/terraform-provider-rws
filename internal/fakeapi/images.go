package fakeapi

import (
	"encoding/json"
	"net/http"
	"regexp"
)

// A tenant's own images: the console's docs/images.md.

// Image is one as it is kept here.
type Image struct {
	VM, Disk string
	Made     int // counts up: two images of one name differ in it
}

var imageForm = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`)

var siteImages = []string{"debian-13", "debian-13-20261101", "debian-13-20261217"}

// ImageAt is a copy of an image; nil when there is none.
func (s *Server) ImageAt(name string) *Image {
	s.Lock()
	defer s.Unlock()
	if i := s.Images[name]; i != nil {
		c := *i
		return &c
	}
	return nil
}

// knowsImages says whether the features have images: RWS can tell by a VM or an image alone.
func (s *Server) knowsImages() bool {
	return !s.NoImages && (len(s.VMs) > 0 || len(s.Images) > 0 || s.SaysImages)
}

func (s *Server) saidImage(name string) map[string]any {
	i := s.Images[name]
	return map[string]any{"name": name, "latest": nil, "kind": "own", "disk": i.Disk, "size": 300 << 20, "created_at": "2027-01-02T09:00:00Z"}
}

func (s *Server) allImages() (int, any) {
	all := []map[string]any{}
	for _, n := range siteImages[1:] {
		i := map[string]any{"name": n, "latest": nil}
		if n == "debian-13-20261217" {
			i["latest"] = "debian-13"
		}
		if s.Site != OldAPI {
			i["kind"], i["disk"], i["size"], i["created_at"] = "site", nil, nil, nil
		}
		all = append(all, i)
	}
	for _, n := range sorted(s.Images) {
		all = append(all, s.saidImage(n))
	}
	return 200, map[string]any{"images": all}
}

func (s *Server) images(r *http.Request, name string, body []byte) (int, any) {
	switch {
	case r.Method == "POST" && name == "":
		return s.again(r, body, func() (int, any) { return s.saveImage(body) })
	case s.Images[name] == nil:
	case r.Method == "GET":
		return 200, s.saidImage(name)
	case r.Method == "DELETE":
		if s.busy() {
			return 409, refuse("busy", "ctm is at work on this tenant", "")
		}
		return 202, s.start("image", "remove", name, "", func() { delete(s.Images, name) }, func() {})
	}
	return 404, refuse("not_found", "nothing here by that name", "")
}

func (s *Server) saveImage(body []byte) (int, any) {
	var in struct{ Name, VM string }
	if json.Unmarshal(body, &in) != nil || !imageForm.MatchString(in.Name) {
		return 422, refuse("invalid", "not an image's name", "name")
	}
	v := s.VMs[in.VM]
	switch {
	case s.NoImages || s.Site != SiteHasThem:
		return 422, refuse("unsupported", "this site keeps no images of its tenants' own", "")
	case v == nil:
		return 422, refuse("invalid", "there is no VM "+in.VM, "vm")
	case s.Images[in.Name] != nil || in.Name == siteImages[0]:
		return 409, refuse("taken", "there is an image "+in.Name+" already", "name")
	case s.busy():
		return 409, refuse("busy", "ctm is at work on this tenant", "")
	}
	s.Stops++
	disk := v.Disk
	c := s.start("image", "create", in.Name, in.VM, func() {
		s.made++
		s.Images[in.Name] = &Image{in.VM, disk, s.made}
	}, func() {})
	return 202, c
}

// again answers the same Idempotency-Key with the same change.
func (s *Server) again(r *http.Request, body []byte, ask func() (int, any)) (int, any) {
	idem := r.Header.Get("Idempotency-Key")
	said := r.URL.Path + " " + string(body)
	if had, ok := s.replies[idem]; ok && idem != "" {
		if had[0] != said {
			return 409, refuse("taken", "this Idempotency-Key was used for another", "")
		}
		return 202, *s.changes[had[1]]
	}
	status, a := ask()
	if c, ok := a.(change); ok && idem != "" {
		s.replies[idem] = [2]string{said, c.ID}
	}
	return status, a
}
