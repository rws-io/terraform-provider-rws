---
page_title: "rws_public_address Resource - RWS"
description: |-
  A static public address: the tenant's until it is destroyed, whatever VM it is on.
---

# rws_public_address (Resource)

A static public address: the tenant's until it is destroyed, whatever VM it is on.

## Example Usage

```terraform
resource "rws_public_address" "web" {
  name = "web"
}

resource "rws_vm" "web" {
  name                = "web"
  image               = "debian-13"
  cores               = 1
  memory              = "2G"
  disk                = "20G"
  ssh_public_key      = file("~/.ssh/id_ed25519.pub")
  public_address_name = rws_public_address.web.name
}

output "address" {
  value = rws_public_address.web.address
}
```

## Schema

### Required

- `name` (String) Its name, its own among the tenant's addresses: up to 20 lower-case letters, digits and dashes. Another name takes another address, and gives this one back.

### Read-Only

- `address` (String) The IPv4 address. It never changes.

## Which VM has it

That is said at the VM: `public_address_name = rws_public_address.web.name`. There is no resource for the association.

- **Move it**: move the line to another VM. One apply does it, in one step at the site.
- **Take it off**: take the line out. The address stays yours, on no VM.
- **A VM that is made anew** has it again in the same apply.
- It is on one VM at a time, and a VM has one static address at most.

Use `rws_public_address.web.address` where the address must not change, such as a DNS record: `public_address` of a VM
says what that VM has now.

How many a tenant may have is in the quota of [`rws_tenant`](../data-sources/tenant.md), as `public_addresses`.

## Destroying it

It goes back to the site, and the next one you make is most likely another. A VM that has it loses it first. Made anew
under the same name with `-replace`, it is on no VM until the next apply.
`lifecycle { prevent_destroy = true }` guards an address that others know.

## Import

By its name:

```shell
tofu import rws_public_address.web web
```
