---
page_title: "rws_tenant Data Source - RWS"
description: |-
  The tenant that the access key is of, with its quota, its network and what its site has.
---

# rws_tenant (Data Source)

The tenant that the access key is of, with its quota, its network and what its site has.

## Example Usage

```terraform
data "rws_tenant" "me" {}

output "quota" {
  value = { for q in data.rws_tenant.me.quota : q.name => "${q.used} of ${q.limit}" }
}
```

## Schema

### Read-Only

- `tenant` (String) The tenant's name.
- `site` (String) The site the access key is for.
- `status` (String) The tenant's status.
- `quota` (Attributes List) What the tenant has and may have at this site.
  - `name` (String) What is counted, such as `cores` or `memory`.
  - `used` (String) How much is used, as a text: a number, or a size such as `2G`.
  - `limit` (String) How much there may be, written the same way.
- `network` (Attributes) The tenant's network.
  - `cidr` (String) Its range of addresses.
  - `gateway` (String) The address of its router.
- `features` (List of String) What the site has now: `public_addresses`, `security_groups`, `buckets`, `images` (it keeps tenants' own), `dns`.
- `domains` (List of String) The domains that the operator gave the tenant: its DNS zones are these, or names in them.

`dns` is not there either while the DNS server is down. Nor is `images` when RWS cannot tell yet, as for a tenant without
a VM: [`rws_image`](../resources/image.md) is tried all the same.

## The quota beside a change

It is read before an apply changes anything. An output of it is therefore one apply behind: after a VM or an address is
made, the next plan shows the output's new value, and no change to anything else.
