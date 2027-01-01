# Changelog

## Unreleased

Images of your own, and DNS, at the sites that have them. The files of 0.4.0 go on working as they are.

- New `rws_image`: the disk of one of your VMs, saved to make others from: `image = rws_image.base.name`. **The VM is shut
  down for it and started again**, which the plan says. What programs keep in files goes along, their secrets too.
- `rws_vm` says in the plan when its disk is smaller than its image's.
- New `rws_dns_zone` and `rws_dns_record`: names of your own, in a domain that the operator gave you, answered in the
  site's network. Types A, AAAA, CNAME, MX, SRV and TXT.
- `rws_images` has the `kind`, `disk`, `size` and `created_at` of each image, your own among them. `rws_tenant` has `domains`,
  and says `images` and `dns` in `features`. An output of all of either shows these once.

## 0.4.0

Buckets: storage for files with S3's protocol, at the sites that have it. The files of 0.3.0 go on working as they are.

- New `rws_bucket`: its size, who reads it, and the sites whose pages use it from a browser. One with objects in it is not
  destroyed unless `force_destroy = true` is applied. Its name is its own among all tenants: begin it with yours.
- New `rws_bucket_key`: what an S3 client opens one bucket with. Its secret is in the state, and nowhere at RWS.
- `rws_tenant` says `buckets` in `features`, and has `storage` in its quota.

## 0.3.0

Public addresses and security groups, at the sites that have them. The files of 0.2.0 go on working as they are.

- New `rws_public_address`: a static address that is yours until you destroy it. A VM has it with
  `public_address_name = rws_public_address.web.name`. Move the line to move the address; a VM that is made anew has it
  again in the same apply.
- New `rws_security_group`: what may come in, as rules of protocol, port and network. VMs have it with
  `security_groups = [rws_security_group.web.name]`. A rule is changed in place, without a restart.
- **A new VM at such a site has a dynamic public address by itself**, and is closed until a security group opens it.
  `dynamic_address = false` makes it without. A VM there already is as it was.
- `rws_vm` has `public_address` and `public_address_kind`. A dynamic address that changes is no change to a plan.
- An apply ends when a new, resized or started VM answers, so that `ssh` works at once. If it does not in two minutes,
  the apply ends well with a warning. It needs an RWS that looks; with an older one it ends as before.
- New data sources `rws_public_addresses` and `rws_security_groups`. `rws_tenant` has `features`, what the site has, and
  `rws_vms` has the addresses and groups of each VM. An output of all of `rws_tenant` or `rws_vms` shows these once.
- `tofu destroy` is no longer refused when the files give a VM a smaller disk than it has, nor is
  `tofu apply -replace`. A plan now warns of a disk that would shrink in place, and the apply refuses it, before it
  changes anything at that VM: OpenTofu plans before a destroy too, and does not say so.

## 0.2.0

- `rws_vm` says who logs in: `ssh_public_key`, a key for that VM alone, or `tenant_keys = true`, the tenant's. A new VM
  needs one, which the plan says. Before, the tenant's keys were always there. `tenant_keys` needs an RWS that knows it.
- The VMs there are stay: left out, `ssh_public_key` and `tenant_keys` are what a VM was made with. So taking
  `ssh_public_key` out of the files no longer makes the VM anew, nor does another comment after the key.
- An imported VM's `ssh_public_key` is read from RWS, and one that differs makes the VM anew. It was noted unchecked.
- `rws_vms` has `ssh_public_key` and `tenant_keys` of each VM.
- Compiled releases, for macOS, Linux and Windows on amd64 and arm64: nobody builds the provider to use it.

## 0.1.0

The first version, for version 1 of the RWS API.

- Resource `rws_vm`: create, read, change in place, replace, remove, import, power, timeouts.
- Data sources `rws_vms`, `rws_images` and `rws_tenant`.
- `scripts/install-local` builds it into a local filesystem mirror.
