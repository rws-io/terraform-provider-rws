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
	// All of these are nil at a site without public addresses, and from an API that does not know them.
	PublicAddress     *string   `json:"public_address"`      // a dynamic one may change by itself
	PublicAddressKind *string   `json:"public_address_kind"` // dynamic, static
	PublicAddressName *string   `json:"public_address_name"` // the static one's
	DynamicAddress    *bool     `json:"dynamic_address"`     // asked for: one whenever it runs without a static one
	SecurityGroups    *[]string `json:"security_groups"`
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
	// nil: not given
	DynamicAddress *bool     `json:"dynamic_address,omitempty"`
	SecurityGroups *[]string `json:"security_groups,omitempty"`
}

// VMPatch is what to change of a VM; what is empty stays.
type VMPatch struct {
	Cores  int64  `json:"cores,omitempty"`
	Memory string `json:"memory,omitempty"`
	Disk   string `json:"disk,omitempty"`
	Power  string `json:"power,omitempty"`
	// nil stays; an empty list takes all groups off
	DynamicAddress *bool     `json:"dynamic_address,omitempty"`
	SecurityGroups *[]string `json:"security_groups,omitempty"`
}

// PublicAddress is a static one, the tenant's until it gives it back.
type PublicAddress struct {
	Name    string  `json:"name"`
	Address string  `json:"address"`
	VM      *string `json:"vm"`
	Status  string  `json:"status"` // attached, detached, pending
}

// Pool is what a site has of public addresses.
type Pool struct {
	Name  string `json:"name"` // dynamic and static, or any
	Total int64  `json:"total"`
	Free  int64  `json:"free"`
}

// Rule lets something in.
type Rule struct {
	Protocol string  `json:"protocol"` // tcp, udp, icmp
	Port     *string `json:"port"`     // one or a range; nil for icmp
	From     string  `json:"from"`     // an IPv4 network
}

// SecurityGroup is a name and rules, which are a set.
type SecurityGroup struct {
	Name  string   `json:"name"`
	Rules []Rule   `json:"rules"`
	VMs   []string `json:"vms"`
}

// Bucket is storage with S3's protocol.
type Bucket struct {
	Name        string   `json:"name"`
	Status      string   `json:"status"` // ok, pending (its making did not end), removing
	MaxSize     string   `json:"max_size"`
	Public      bool     `json:"public"`
	CORSOrigins []string `json:"cors_origins"` // a set
	URL         string   `json:"url"`
	Endpoint    string   `json:"endpoint"`
	Region      string   `json:"region"`
	Objects     *int64   `json:"objects"` // nil: the storage did not say
}

// BucketSettings are those of a bucket that can change.
type BucketSettings struct {
	MaxSize     string   `json:"max_size"`
	Public      bool     `json:"public"`
	CORSOrigins []string `json:"cors_origins"` // never nil
}

// BucketKey opens one bucket. Its secret is known only from the answer to its create.
type BucketKey struct {
	Name            string `json:"name"`
	Bucket          string `json:"bucket"`
	Access          string `json:"access"` // read_write, read_only
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
}

// The features a site may have.
const (
	FeaturePublicAddresses = "public_addresses"
	FeatureSecurityGroups  = "security_groups"
	FeatureBuckets         = "buckets"
	FeatureDNS             = "dns"    // not there either while the DNS server is down
	FeatureImages          = "images" // the site keeps tenants' own; not there either when RWS cannot tell, as with a tenant without VMs
)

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
	// whether a VM that was made, resized or started answered by the end; nil when that was not looked at
	Answers *bool `json:"answers"`
}

// Image is one a VM can be made from. All but its name are nil where the API does not say them.
type Image struct {
	Name      string  `json:"name"`
	Latest    *string `json:"latest"`
	Kind      *string `json:"kind"` // own, site
	Disk      *string `json:"disk"` // the least a VM's made from it can be; a tenant's own alone, as what follows
	Size      *int64  `json:"size"` // bytes
	CreatedAt *string `json:"created_at"`
}

// ImageOwn is the kind of an image that the tenant saved.
const ImageOwn = "own"

// DNSZone is a domain whose names the tenant gives out.
type DNSZone struct {
	Name        string   `json:"name"`
	Server      string   `json:"server"` // the address that answers for it
	Nameservers []string `json:"nameservers"`
}

// DNSRecord is all the values of one name and type.
type DNSRecord struct {
	Zone string `json:"zone"`
	Name string `json:"name"` // in the zone; @ is the zone itself
	Type string `json:"type"`
	FQDN string `json:"fqdn"`
	DNSSettings
}

// DNSSettings are those of a record that can change.
type DNSSettings struct {
	TTL    int64    `json:"ttl"`
	Values []string `json:"values"` // a set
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
	// The domains that its DNS zones can be in
	Domains []string `json:"domains"`
	// nil from an API that does not say
	Features []string `json:"features"`
}
