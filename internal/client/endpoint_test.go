package client

import (
	"errors"
	"strings"
	"testing"

	"github.com/rws-io/terraform-provider-rws/internal/fakeapi"
)

func TestParseEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"https://console.example.com":         "https://console.example.com",
		"https://console.example.com/":        "https://console.example.com",
		"https://example.com/console/api/v1/": "https://example.com/console",
		"http://127.0.0.1:3000":               "http://127.0.0.1:3000",
		"http://localhost:3000":               "http://localhost:3000",
		"http://[::1]:3000":                   "http://[::1]:3000",
		"http://100.64.0.1":                   "http://100.64.0.1",
		"http://100.127.255.254":              "http://100.127.255.254",
		"http://[fd7a:115c:a1e0::1]":          "http://[fd7a:115c:a1e0::1]",
		"http://host.tail1234.ts.net:3000":    "http://host.tail1234.ts.net:3000",
	} {
		if u, err := ParseEndpoint(in); err != nil || u.String() != want {
			t.Errorf("%s: %v, %v", in, u, err)
		}
	}
	for _, in := range []string{
		"", "console.example.com", "ftp://example.com", "https://", "https://u:p@example.com",
		"https://example.com?a=b", "https://example.com#a",
		"http://example.com", "http://10.0.0.1", "http://100.128.0.1", "http://100.63.255.255", "http://192.168.1.1",
		"http://[fd7a:115c:a1e1::1]", "http://ts.net", "http://evilts.net", "http://a.ts.net.example.com",
		"http://127.0.0.1.example.com", "http://0.0.0.0",
	} {
		if u, err := ParseEndpoint(in); err == nil {
			t.Errorf("%s is allowed: %v", in, u)
		}
	}
}

func TestPlainHTTPStaysPrivate(t *testing.T) {
	for _, in := range []string{"127.0.0.1:80", "[::1]:80", "100.100.1.1:80", "[fd7a:115c:a1e0::1]:80", "[::ffff:127.0.0.1]:80"} {
		if err := onlyPrivate("tcp", in, nil); err != nil {
			t.Error(in, err)
		}
	}
	for _, in := range []string{"192.0.2.1:80", "[2001:db8::1]:80", "10.0.0.1:80"} {
		if err := onlyPrivate("tcp", in, nil); !errors.Is(err, errNotPrivate) {
			t.Error(in, err)
		}
	}
}

func TestNewRefusesKeysWithoutSayingThem(t *testing.T) {
	for _, k := range [][2]string{{"RWSKshort", fakeapi.SecretKey}, {fakeapi.AccessKey, "too-short"}, {fakeapi.SecretKey, fakeapi.AccessKey}} {
		_, err := New("https://example.com", k[0], k[1], "test")
		if err == nil || strings.Contains(err.Error(), k[0]) || strings.Contains(err.Error(), k[1]) {
			t.Error(err)
		}
	}
}
