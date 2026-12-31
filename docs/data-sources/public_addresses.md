---
page_title: "rws_public_addresses Data Source - RWS"
description: |-
  The tenant's static public addresses at the access key's site, however they were made, and how many the site has free.
---

# rws_public_addresses (Data Source)

The tenant's static public addresses at the access key's site, however they were made, and how many the site has free.

## Example Usage

```terraform
data "rws_public_addresses" "all" {}

output "addresses" {
  value = { for a in data.rws_public_addresses.all.public_addresses : a.name => a.address }
}
```

## Schema

### Read-Only

- `public_addresses` (Attributes List) The static addresses, in the API's order. A VM's dynamic one is in [`rws_vms`](vms.md).
  - `name` (String) Its name, which is also the id to import it by.
  - `address` (String) The IPv4 address.
  - `vm` (String) The name of the VM it is on; null when it is on none.
  - `status` (String) `attached`, `detached`, or `pending` while it does not work yet.
- `pools` (Attributes List) What the whole site has.
  - `name` (String) `static` or `dynamic`; `any` at a site that does not split them.
  - `total` (Number) How many there are.
  - `free` (Number) How many nobody has.

A site without public addresses refuses this. The `features` of [`rws_tenant`](tenant.md) say what a site has.
