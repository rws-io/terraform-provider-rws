---
page_title: "rws_vms Data Source - RWS"
description: |-
  All VMs of the tenant at the access key's site, however they were made. Reading them changes nothing.
---

# rws_vms (Data Source)

All VMs of the tenant at the access key's site, however they were made. Reading them changes nothing.

## Example Usage

```terraform
data "rws_vms" "all" {}

output "vms" {
  value = data.rws_vms.all.vms
}

output "running" {
  value = { for vm in data.rws_vms.all.vms : vm.name => vm.address if vm.status == "running" }
}
```

## Schema

### Read-Only

- `vms` (Attributes List) The VMs, in the API's order.
  - `name` (String) Its name, which is also the id to import it by.
  - `status` (String) What it is now: `running`, `stopped`, `pending`, `removing` or `unknown`.
  - `power` (String) What it is meant to be: `running` or `stopped`.
  - `image` (String) The image it was made from.
  - `cores` (Number) How many cores it has.
  - `memory` (String) Its memory, such as `2G`.
  - `disk` (String) Its disk, such as `20G`.
  - `address` (String) Its address in the tenant's network.
  - `user` (String) The user to log in as.
  - `node` (String) The machine it runs on.
  - `ssh_public_key` (String) The public ssh key it was made with for itself alone; null when it has none, or the API does not say.
  - `tenant_keys` (Boolean) Whether it was made with the tenant's ssh keys; null when the API does not say.
  - `public_address` (String) Its public address now; null when it has none.
  - `public_address_kind` (String) `static` or `dynamic`; null with no public address.
  - `public_address_name` (String) The name of its static address; null when it has none.
  - `dynamic_address` (Boolean) Whether it is given a dynamic public address when it has no static one; null when the API does not say.
  - `security_groups` (List of String) The names of its security groups; null when the API does not say.
