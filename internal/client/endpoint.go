package client

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
)

const apiPath = "/api/v1"

// The networks where plain http is allowed: this machine, and a tailnet, which encrypts by itself.
var private = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fd7a:115c:a1e0::/48"),
}

func isPrivate(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	for _, p := range private {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// ParseEndpoint checks the address of the API and answers its base, without a slash at the end.
func ParseEndpoint(s string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("write the address of the RWS console, such as https://console.example.com")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("write the address alone, without a user, a query or a fragment")
	}
	if u.Scheme == "http" && !plainAllowed(u.Hostname()) {
		return nil, fmt.Errorf("plain http to %s would send the secret key in the clear: use https "+
			"(http is allowed only to this machine and to a tailnet's addresses and *.ts.net names)", u.Hostname())
	}
	u.Path = strings.TrimRight(strings.TrimSuffix(strings.TrimRight(u.Path, "/"), apiPath), "/")
	u.RawPath = ""
	return u, nil
}

func plainAllowed(host string) bool {
	if a, err := netip.ParseAddr(host); err == nil {
		return isPrivate(a)
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "localhost" || strings.HasSuffix(host, ".ts.net")
}

// errNotPrivate: a name allowed for plain http stands for an address outside.
var errNotPrivate = errors.New("plain http is allowed only to this machine and to a tailnet, and this address is neither: use https")

// onlyPrivate runs after the name is looked up and before anything is sent. A *.ts.net name can have a
// public address, and a name server can lie.
func onlyPrivate(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	a, err := netip.ParseAddr(host)
	if err != nil || !isPrivate(a) {
		return fmt.Errorf("%s: %w", host, errNotPrivate)
	}
	return nil
}
