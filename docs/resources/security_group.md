---
page_title: "rws_security_group Resource - RWS"
description: |-
  A security group: what may come in from outside to the VMs that have it.
---

# rws_security_group (Resource)

A security group: what may come in from outside to the VMs that have it.

## Example Usage

```terraform
resource "rws_security_group" "web" {
  name = "web"
  rules = [
    { protocol = "tcp", port = "22", from = "203.0.113.0/24" },
    { protocol = "tcp", port = "443", from = "0.0.0.0/0" },
    { protocol = "icmp", from = "0.0.0.0/0" },
  ]
}

resource "rws_vm" "web" {
  name            = "web"
  image           = "debian-13"
  cores           = 1
  memory          = "2G"
  disk            = "20G"
  ssh_public_key  = file("~/.ssh/id_ed25519.pub")
  security_groups = [rws_security_group.web.name]
}
```

## Schema

### Required

- `name` (String) Its name, its own among the tenant's groups: up to 20 lower-case letters, digits and dashes. Another name makes another group.
- `rules` (Attributes Set) What comes in, up to 50 rules, in any order; `[]` lets nothing in. Changed in place, at once for every VM that has the group.
  - `protocol` (String, Required) `tcp`, `udp` or `icmp` (ping).
  - `port` (String) The VM's port, such as `443`, or a range, such as `8000-8100`; all are `1-65535`. Needed for `tcp` and `udp`, and left out for `icmp`.
  - `from` (String, Required) The IPv4 network it may come from, such as `203.0.113.0/24`. One address is `203.0.113.7/32`, anywhere is `0.0.0.0/0`.

## What it does

- **Nothing comes in by itself.** A VM with a public address and no group is closed, for ssh too.
- Rules only open. A VM with several groups has the rules of all of them.
- They are about what comes in at the public address. What a VM asks for outside is answered without a rule.
- A port that is closed ends the connections that are open through it.
- Two networks are two rules. For a list of them:

```terraform
rules = [for n in ["203.0.113.0/24", "198.51.100.7/32"] : { protocol = "tcp", port = "22", from = n }]
```

## Destroying it

It is taken off every VM that has it, so what it let in is closed. Another `name` makes the new group after the old one
is gone; with `lifecycle { create_before_destroy = true }` the VMs are not closed in between. Made anew under the same
name with `-replace`, it is on no VM until the next apply.

## Import

By its name:

```shell
tofu import rws_security_group.web web
```
