---
page_title: "rws_dns_zone Resource - RWS"
description: |-
  A DNS zone: a domain whose names the tenant gives out, in the site's network.
---

# rws_dns_zone (Resource)

A DNS zone: a domain whose names the tenant gives out, in the site's network.

## Example Usage

```terraform
resource "rws_dns_zone" "main" {
  name = "acme.example.com"
}
```

## Schema

### Required

- `name` (String) The domain: one that the operator gave the tenant, or a name in one. Another name makes another zone, and removes this one.

### Optional

- `force_destroy` (Boolean) Whether destroying it also removes the records in it that these files do not have; `false` when left out, and then a zone with such records is not destroyed. It counts once it is applied.

### Read-Only

- `server` (String) The address of the DNS server that answers for it.
- `nameservers` (List of String) The names of its DNS servers.

## What it does

- **Only a domain that the operator gave the tenant**, or a name in one, can be a zone: [`rws_tenant`](../data-sources/tenant.md)
  has them in `domains`. Any other is refused, in the same words whoever it belongs to.
- One zone is not inside another. A record's name may have dots in it instead: `www.dev`.
- It is answered in the site's network, not on the internet: ask with `dig @<server> www.acme.example.com`.
- Its records are [`rws_dns_record`](dns_record.md). Those of the same files go first when it is destroyed. Records that
  were made elsewhere keep it, unless `force_destroy` is applied.

## When the DNS server is down

The plan fails, as how things are cannot be read, and nothing is forgotten. To work on the rest meanwhile, name it with
`-target`, or plan with `-refresh=false`.

## Import

```shell
tofu import rws_dns_zone.main acme.example.com
```
