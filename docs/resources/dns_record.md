---
page_title: "rws_dns_record Resource - RWS"
description: |-
  A DNS record: what one name of a zone answers, for one type.
---

# rws_dns_record (Resource)

A DNS record: what one name of a zone answers, for one type.

## Example Usage

```terraform
resource "rws_dns_zone" "main" {
  name = "acme.example.com"
}

# a static address: a dynamic one changes, and the record does not follow until the next apply
resource "rws_public_address" "web" {
  name = "web"
}

resource "rws_dns_record" "web" {
  zone   = rws_dns_zone.main.name
  name   = "www"
  type   = "A"
  values = [rws_public_address.web.address]
}

resource "rws_dns_record" "mail" {
  zone   = rws_dns_zone.main.name
  name   = "@"
  type   = "MX"
  ttl    = 3600
  values = ["10 mail.example.net", "20 backup.example.net"]
}
```

## Schema

### Required

- `zone` (String) The zone it is in: `rws_dns_zone.main.name`. Another zone makes another record.
- `name` (String) Its name in the zone, such as `www`; `@` is the zone itself, and `*` every name that has no record of its own. Another name makes another record.
- `type` (String) `A`, `AAAA`, `CNAME`, `MX`, `SRV` or `TXT`. Another type makes another record.
- `values` (Set of String) All that it answers, 1 to 20, in any order; how each is written is below. Changed in place.

### Optional

- `ttl` (Number) For how many seconds others may go on with an answer, 30 to 86400; 300 when left out. Changed in place.

### Read-Only

- `fqdn` (String) Its full name, such as `www.acme.example.com`.

## Values

One record has all the values of its name and type: two resources of one name and type are one too many, and the second
is refused.

| Type | A value |
|---|---|
| `A`, `AAAA` | `192.0.2.10`, `2001:db8::10` |
| `CNAME` | `web.example.com`: a full name, and one value. It is the only record of its name, and the zone itself (`@`) has none |
| `TXT` | the text itself, with no quotes put around it: up to 2048 printable ASCII characters |
| `MX` | `10 mail.example.com`: priority, host |
| `SRV` | `10 5 443 web.example.com`: priority, weight, port, host |

What means the same is no change: capitals in a name, a dot at its end, the full name in place of the name in the zone,
another way to write an IPv6 address, another order.

## A name for a VM

Point it at a static address, [`rws_public_address`](public_address.md), as above. A VM's `public_address` may be dynamic:
it changes when the VM is shut down, and the record has the old one until the next apply.

After a change, who asked before goes on with the old answer for as long as `ttl` said. Make it small before a move.

A record that was made or changed elsewhere is shown by the next plan, and put back by an apply. When the DNS server is
down, see [`rws_dns_zone`](dns_zone.md).

## Import

By its zone, name and type:

```shell
tofu import rws_dns_record.web acme.example.com/www/A
```

The zone itself is `acme.example.com/@/MX`.
