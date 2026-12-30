---
page_title: "rws_vm Resource - RWS"
description: |-
  A virtual machine.
---

# rws_vm (Resource)

A virtual machine.

## Example Usage

```terraform
resource "rws_vm" "web" {
  name           = "web"
  image          = "debian-13"
  cores          = 1
  memory         = "2G"
  disk           = "20G"
  ssh_public_key = file("~/.ssh/id_ed25519.pub")
}

output "ssh" {
  value = "${rws_vm.web.user}@${rws_vm.web.address}"
}
```

## Schema

### Required

- `name` (String) Its name, its own among the tenant's: up to 20 lower-case letters, digits and dashes. Another name makes another VM.
- `image` (String) The image it is made from: `debian-13` for the newest one, or a name with its date. Another image makes another VM. A newer image of the same name does not.
- `cores` (Number) How many cores. Changed in place, with a restart.
- `memory` (String) Its memory, in `M` or `G`, such as `512M` or `2G`. Changed in place, with a restart.
- `disk` (String) Its disk, in `G` or `T`, such as `20G`. It grows in place and keeps its data. A smaller one is refused at plan time.

### Optional

- `ssh_public_key` (String) One public ssh key for this VM, beside the tenant's: the one line of a `.pub` file. Another key makes another VM.
- `power` (String) `running` (the default) or `stopped`. Changed in place.
- `timeouts` (Attributes) How long each may take, such as `"15m"`: `create`, `update` and `delete`. By default 10 minutes each.

### Read-Only

- `address` (String) Its address in the tenant's network.
- `user` (String) Who logs in to it over ssh.
- `node` (String) The node it runs on.
- `status` (String) What it is now: `running`, `stopped`, `pending`, `removing` or `unknown`. It is only read: `power` is what is asked for, so a VM that stopped by itself is no change to a plan.

## Making a VM anew loses its data

A VM has one disk. Another `name`, `image` or `ssh_public_key` makes a new VM, and what was on the old one is lost.
`prevent_destroy` guards against it:

```terraform
resource "rws_vm" "web" {
  # ...
  lifecycle {
    prevent_destroy = true
  }
}
```

## An apply that stops part way

RWS goes on with what it accepted.

- **Interrupted** (Ctrl-C once): the VM is in the state. Plan again to see how it is.
- **Out of time**: the VM is in the state, marked to be made anew. If it is well after all, keep it with `tofu untaint rws_vm.web`.
- **Killed** (Ctrl-C twice, or the machine went down): the state may not have it. The next apply says that the name is taken: import it.

## Import

By its name:

```shell
tofu import rws_vm.web web
```

RWS does not say which `ssh_public_key` a VM was made with. The one written for an imported VM is noted in the state
once, and is not put on the VM.
