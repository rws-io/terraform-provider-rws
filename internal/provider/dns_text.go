package provider

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// How names and values of DNS are written in one way, so that another way to write the same is no change. RWS reads
// them again, and its word is the last.

var (
	dnsTypes  = []string{"A", "AAAA", "CNAME", "MX", "SRV", "TXT"}
	zoneLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	nameLabel = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)
	textForm  = regexp.MustCompile(`^[ -~]+$`)
)

func bare(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".") }

func labels(name string, form *regexp.Regexp, least, most int) bool {
	all := strings.Split(name, ".")
	return len(all) >= least && len(name) <= most && !slices.ContainsFunc(all, func(l string) bool { return !form.MatchString(l) })
}

func validZone(s string) bool { return labels(bare(s), zoneLabel, 2, 200) }

// validRecordName: @, a name with a * as its first part, or a name.
func validRecordName(s string) bool {
	n := bare(s)
	return n == "@" || n == "*" || labels(strings.TrimPrefix(n, "*."), nameLabel, 1, 253)
}

// nameIn is a record's name as it is in its zone: www for www.acme.example.com too.
func nameIn(zone, name string) string {
	z, n := bare(zone), bare(name)
	if n == z {
		return "@"
	}
	return strings.TrimSuffix(n, "."+z)
}

func sameZone(a, b string) bool { return bare(a) == bare(b) }

const anInt = "a whole number from 0 to 65535"

// dnsValue is a value of a type in the one way RWS writes it.
func dnsValue(typ, s string) (string, error) {
	switch typ {
	case "A", "AAAA":
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil || a.Is4() != (typ == "A") || a.Zone() != "" {
			return "", fmt.Errorf("%q is not an IPv%s address, such as %s", s, map[string]string{"A": "4", "AAAA": "6"}[typ],
				map[string]string{"A": "192.0.2.10", "AAAA": "2001:db8::10"}[typ])
		}
		return a.String(), nil
	case "CNAME":
		return dnsHost(s)
	case "MX", "SRV":
		want := map[string]string{"MX": "10 mail.example.com", "SRV": "10 5 443 web.example.com"}[typ]
		parts := strings.Fields(s)
		if len(parts) != len(strings.Fields(want)) {
			return "", fmt.Errorf("%q is not written as %q", s, want)
		}
		last := len(parts) - 1
		for i, p := range parts[:last] {
			n, err := strconv.ParseUint(p, 10, 16)
			if err != nil {
				return "", fmt.Errorf("%q is not written as %q: %s is not %s", s, want, p, anInt)
			}
			parts[i] = strconv.FormatUint(n, 10)
		}
		host, err := dnsHost(parts[last])
		parts[last] = host
		return strings.Join(parts, " "), err
	case "TXT":
		if len(s) > 2048 || !textForm.MatchString(s) {
			return "", fmt.Errorf("a text is 1 to 2048 characters, printable ASCII")
		}
		return s, nil
	}
	return "", fmt.Errorf("%q is none of the types %s", typ, strings.Join(dnsTypes, ", "))
}

func dnsHost(s string) (string, error) {
	h := bare(s)
	if !labels(h, nameLabel, 2, 253) {
		return "", fmt.Errorf("%q is not the full name of a host, such as web.example.com", s)
	}
	return h, nil
}

// dnsValues are all of a record's in RWS's way, sorted, each once. One that is none is left as it is written, and RWS
// refuses it.
func dnsValues(typ string, all []string) []string {
	said := make([]string, 0, len(all))
	for _, s := range all {
		if v, err := dnsValue(typ, s); err == nil {
			s = v
		}
		said = append(said, s)
	}
	slices.Sort(said)
	return slices.Compact(said)
}
