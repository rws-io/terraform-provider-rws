---
page_title: "rws_image Resource - RWS"
description: |-
  An image of the tenant's own: the disk of one of its VMs, saved to make other VMs from.
---

# rws_image (Resource)

An image of the tenant's own: the disk of one of its VMs, saved to make other VMs from.

## Example Usage

```terraform
# a VM that is set up once, by hand or by a provisioner
resource "rws_vm" "builder" {
  name           = "builder"
  image          = "debian-13"
  cores          = 1
  memory         = "2G"
  disk           = "10G"
  ssh_public_key = file("~/.ssh/id_ed25519.pub")
}

resource "rws_image" "base" {
  name = "web-base"
  vm   = rws_vm.builder.name

  lifecycle {
    prevent_destroy = true
  }
}

# and the VMs made from it
resource "rws_vm" "web" {
  name           = "web"
  image          = rws_image.base.name
  cores          = 2
  memory         = "4G"
  disk           = "20G"
  ssh_public_key = file("~/.ssh/id_ed25519.pub")
}
```

## Schema

### Required

- `name` (String) Its name, its own among the tenant's and the site's images: up to 40 lower-case letters, digits and dashes. Another name saves the VM anew, and removes this image.
- `vm` (String) The name of the VM it is saved of: `rws_vm.builder.name`. **The VM is shut down for it and started again.** Another name saves that VM, and removes this image.

### Read-Only

- `disk` (String) The disk of the VM it was saved of, such as `10G`: the least that a VM made from it can have.
- `size` (Number) How many bytes it takes up where it is kept.
- `created_at` (String) When it was saved.

It needs a site that keeps tenants' images. Another one fails the apply, and shuts nothing down.

## What saving does

- **The VM is off for about ten seconds** while its disk is copied, and then boots. One that was off stays off. The plan
  says it of a VM that runs. The apply ends when the image is kept, which takes minutes, more for a large disk.
- **In the image is all that programs keep in files, their secrets too**: a wallet's key, a token in a configuration, a
  database. Logins and passwords, ssh keys, logs and shell histories are not. Who logs in to a VM made from it is said at
  that VM, as always.
- **It is of the day it was saved.** A change of the VM after that changes no image. To save again:
  `tofu apply -replace=rws_image.base`.
- The VM can go once it is saved. Then write its name as a text, `vm = "builder"`: nothing is looked up for an image that
  is there.

## Making one anew

Another `name` or `vm` removes the image first, and then saves. If the saving fails, there is no image: there is no other
copy. To keep the old one until the new one is there, give the new one another name as a resource of its own, move the
VMs to it, and then take the old one away. `prevent_destroy`, as above, guards against an accident.

**VMs made from an image stay when it goes**, and when another is saved under the same name. To make a VM anew with its
image, write at the VM:

```terraform
  lifecycle {
    replace_triggered_by = [rws_image.base]
  }
```

That loses the VM's data.

## An apply that stops part way

RWS goes on with a save that it accepted, and the provider never asks for a second one to mend the first. The image is in
the state, and the apply ends with a warning: plan again to see how it is. An image that was not made after all is then
planned to be made, and that shuts the VM down again. A save that failed and left no image is an error, and is not in
the state: look whether the VM runs.

## Import

By its name; the site's images are not the tenant's to import:

```shell
tofu import rws_image.base web-base
```

RWS does not say which VM an image was saved of. The `vm` that is first written for an imported one is noted in the state,
unchecked, and nothing is saved for it: the first plan shows that as a change in place.
