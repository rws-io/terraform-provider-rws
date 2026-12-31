---
page_title: "rws_security_groups Data Source - RWS"
description: |-
  The tenant's security groups at the access key's site, however they were made.
---

# rws_security_groups (Data Source)

The tenant's security groups at the access key's site, however they were made.

## Example Usage

```terraform
data "rws_security_groups" "all" {}

output "rules" {
  value = { for g in data.rws_security_groups.all.security_groups : g.name => g.rules }
}
```

## Schema

### Read-Only

- `security_groups` (Attributes List) The groups, in the API's order.
  - `name` (String) Its name, which is also the id to import it by.
  - `rules` (Attributes Set) What it lets in.
    - `protocol` (String) `tcp`, `udp` or `icmp`.
    - `port` (String) A port or a range; null for `icmp`.
    - `from` (String) The network it may come from.
  - `vms` (List of String) The names of the VMs that have it.

A site without security groups refuses this. The `features` of [`rws_tenant`](tenant.md) say what a site has.
