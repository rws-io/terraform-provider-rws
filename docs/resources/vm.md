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
- `disk` (String) Its disk, in `G` or `T`, such as `20G`. It grows in place and keeps its data. A smaller one is refused: the plan warns, and the apply changes nothing at that VM. A VM that is made anew may have a smaller one.

### Optional

- `ssh_public_key` (String) A public ssh key for this VM alone: the one line of a `.pub` file. Needed for a new VM, unless `tenant_keys` is true. Another key makes another VM, another comment after it does not; left out, a VM keeps the one it was made with.
- `tenant_keys` (Boolean) Whether the tenant's ssh keys log in to it too, as they are when it is made. By default `false`. Another value makes another VM; left out, a VM keeps what it was made with.
- `power` (String) `running` (the default) or `stopped`. Changed in place.
- `timeouts` (Attributes) How long each may take, such as `"15m"`: `create`, `update` and `delete`. By default 10 minutes each.

### Read-Only

- `address` (String) Its address in the tenant's network.
- `user` (String) Who logs in to it over ssh.
- `node` (String) The node it runs on.
- `status` (String) What it is now: `running`, `stopped`, `pending`, `removing` or `unknown`. It is only read: `power` is what is asked for, so a VM that stopped by itself is no change to a plan.

## Who logs in

A new VM needs `ssh_public_key`, `tenant_keys = true`, or both. With neither, the plan is refused, also when it would
make a VM anew.

The keys are put in as the VM is made. **Leaving an attribute out changes nothing at a VM there is**: taking
`ssh_public_key` away does not lock that key out. To do that, remove it inside the VM, or make the VM anew
(`tofu apply -replace=rws_vm.web`). A VM made anew has only what is written.

## Making a VM anew loses its data

A VM has one disk. Another `name`, `image`, `ssh_public_key` or `tenant_keys` makes a new VM, and what was on the old one is lost.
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

Its `ssh_public_key` and `tenant_keys` are read from RWS. Written, they must be the same, else the plan makes the VM
anew; left out, the VM keeps them. An `import` block with `tofu plan -generate-config-out=web.tf` writes them for you.

An RWS from before `tenant_keys` does not say them. Then what is first written for an imported VM is noted in the
state, unchecked, and is not put on the VM.
