package client

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// VM is a virtual machine, as the API says it.
type VM struct {
	Name    string  `json:"name"`
	Status  string  `json:"status"` // live: running, stopped, pending, removing, unknown
	Power   string  `json:"power"`  // asked for: running, stopped
	Image   string  `json:"image"`
	Cores   int64   `json:"cores"`
	Memory  string  `json:"memory"`
	Disk    string  `json:"disk"`
	Address *string `json:"address"`
	User    *string `json:"user"`
	Node    *string `json:"node"`
	// whether the tenant's keys log in to it; nil from an API that does not say
	TenantKeys   *bool  `json:"tenant_keys"`
	SSHPublicKey OwnKey `json:"ssh_public_key"`
}

// OwnKey is a VM's own public ssh key. An API that says it has none differs from one that does not say.
type OwnKey struct {
	Said bool
	Text string // empty: none
}

// UnmarshalJSON is called for a null too, and not for a field that is not there.
func (k *OwnKey) UnmarshalJSON(b []byte) error {
	k.Said = true
	return json.Unmarshal(b, &k.Text)
}

// NewVM asks for a VM.
type NewVM struct {
	Name         string `json:"name"`
	Image        string `json:"image"`
	Cores        int64  `json:"cores"`
	Memory       string `json:"memory"`
	Disk         string `json:"disk"`
	SSHPublicKey string `json:"ssh_public_key,omitempty"`
	TenantKeys   bool   `json:"tenant_keys,omitempty"`
}

// VMPatch is what to change of a VM; what is empty stays.
type VMPatch struct {
	Cores  int64  `json:"cores,omitempty"`
	Memory string `json:"memory,omitempty"`
	Disk   string `json:"disk,omitempty"`
	Power  string `json:"power,omitempty"`
}

// The states of a change.
const (
	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
)

// ID is a change's id. The contract does not say if it is a number or a text, so both are read.
type ID string

func (i *ID) UnmarshalJSON(b []byte) error {
	var s Scalar
	if err := s.UnmarshalJSON(b); err != nil {
		return err
	}
	*i = ID(s)
	return nil
}

// Change is work the API accepted. It goes on when nobody asks.
type Change struct {
	ID     ID     `json:"id"`
	VM     string `json:"vm"`
	Action string `json:"action"`
	State  string `json:"state"`
	Error  *Error `json:"error"`
}

// Image is one a VM can be made from.
type Image struct {
	Name   string  `json:"name"`
	Latest *string `json:"latest"`
}

// Scalar is a number or a text, kept as a text: a quota counts cores and says memory as 2G.
type Scalar string

func (s *Scalar) UnmarshalJSON(b []byte) error {
	var v any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return err
	}
	switch v := v.(type) {
	case string:
		*s = Scalar(v)
	case json.Number:
		*s = Scalar(v.String())
	default:
		return fmt.Errorf("neither a number nor a text: %s", b)
	}
	return nil
}

// Quota is how much of one thing the tenant has and may have.
type Quota struct {
	Name  string  `json:"name"`
	Used  *Scalar `json:"used"`
	Limit *Scalar `json:"limit"`
}

// Network is the tenant's own.
type Network struct {
	CIDR    *string `json:"cidr"`
	Gateway *string `json:"gateway"`
}

// Tenant is whose the access key is.
type Tenant struct {
	Tenant  string   `json:"tenant"`
	Site    string   `json:"site"`
	Status  *string  `json:"status"`
	Quota   []Quota  `json:"quota"`
	Network *Network `json:"network"`
}
