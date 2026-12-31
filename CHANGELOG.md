# Changelog

## 0.3.0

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
