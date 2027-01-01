package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

const noDNS = "this RWS has no DNS for its tenants yet"

func zonePath(zone string) string { return "/dns_zones/" + url.PathEscape(zone) }

func recordPath(zone, name, typ string) string {
	return zonePath(zone) + "/records/" + url.PathEscape(name) + "/" + url.PathEscape(typ)
}

// DNSZones are the tenant's, all of them. An error with CodeUnsupported says why there is no DNS now.
func (c *Client) DNSZones(ctx context.Context) ([]DNSZone, error) {
	var a struct {
		Zones []DNSZone `json:"dns_zones"`
	}
	_, err := c.do(ctx, http.MethodGet, "/dns_zones", "", nil, only(http.StatusOK, &a))
	return a.Zones, known(err, noDNS)
}

// DNSZone is one zone by its name.
func (c *Client) DNSZone(ctx context.Context, name string) (*DNSZone, error) {
	var z DNSZone
	_, err := c.do(ctx, http.MethodGet, zonePath(name), "", nil, only(http.StatusOK, &z))
	if err == nil && z.Name != name {
		return nil, fmt.Errorf("the API answered the zone %q when asked for %q", z.Name, name)
	}
	return &z, err
}

// CreateDNSZone makes a zone, in a domain that the tenant was given.
func (c *Client) CreateDNSZone(ctx context.Context, name, idempotencyKey string) (*Change, error) {
	ch, err := c.change(ctx, http.MethodPost, "/dns_zones", idempotencyKey, map[string]string{"name": name})
	return ch, known(err, noDNS)
}

// DeleteDNSZone removes a zone; one with records only with force, and the records too.
func (c *Client) DeleteDNSZone(ctx context.Context, name string, force bool) (*Change, error) {
	path := zonePath(name)
	if force {
		path += "?force=true"
	}
	return c.change(ctx, http.MethodDelete, path, "", nil)
}

// DNSRecord is one record: all the values of a name and a type in a zone.
func (c *Client) DNSRecord(ctx context.Context, zone, name, typ string) (*DNSRecord, error) {
	var r DNSRecord
	_, err := c.do(ctx, http.MethodGet, recordPath(zone, name, typ), "", nil, only(http.StatusOK, &r))
	if err == nil && (r.Zone != zone || r.Name != name || r.Type != typ) {
		return nil, fmt.Errorf("the API answered the record %s/%s/%s when asked for %s/%s/%s", r.Zone, r.Name, r.Type, zone, name, typ)
	}
	return &r, err
}

// CreateDNSRecord makes a record. A zone that is not there is an error with CodeNotFound.
func (c *Client) CreateDNSRecord(ctx context.Context, zone, name, typ string, s DNSSettings, idempotencyKey string) (*Change, error) {
	return c.change(ctx, http.MethodPost, zonePath(zone)+"/records", idempotencyKey, struct {
		Name string `json:"name"`
		Type string `json:"type"`
		DNSSettings
	}{name, typ, s})
}

// UpdateDNSRecord gives a record these seconds and values, and no other; no change is answered when it has them already.
func (c *Client) UpdateDNSRecord(ctx context.Context, zone, name, typ string, s DNSSettings) (*Change, error) {
	return c.patch(ctx, recordPath(zone, name, typ), s)
}

// DeleteDNSRecord removes a record.
func (c *Client) DeleteDNSRecord(ctx context.Context, zone, name, typ string) (*Change, error) {
	return c.change(ctx, http.MethodDelete, recordPath(zone, name, typ), "", nil)
}
