---
page_title: "RWS Provider"
description: |-
  Virtual machines at RWS, their images, public addresses and security groups, buckets and DNS, for the one tenant and site that the access key is of.
---

# RWS Provider

Virtual machines at RWS, their images, public addresses and security groups, buckets and DNS, for the one tenant and site that the access key is of.

An access key is made on the tenant's page of the RWS console. Its secret is shown once.

## Example Usage

```terraform
terraform {
  required_providers {
    rws = {
      source  = "rws-io/rws"
      version = "~> 0.5"
    }
  }
}

# The keys come from RWS_ACCESS_KEY and RWS_SECRET_KEY.
provider "rws" {
  endpoint = "https://console.example.com"
}
```

## Schema

### Optional

Each can be set in the environment. What is written in the block comes first. All three must be set in one of the two ways.

- `endpoint` (String) The address of the RWS console, such as `https://console.example.com`. Or `RWS_ENDPOINT`.
- `access_key` (String) The access key's id, `RWSK...`. Or `RWS_ACCESS_KEY`.
- `secret_key` (String, Sensitive) The access key's secret. Or `RWS_SECRET_KEY`, which keeps it out of the files.

## Plain http

The endpoint must be `https`. Plain `http` is allowed only to this machine (`localhost`, `127.0.0.0/8`, `::1`) and over
a tailnet (`100.64.0.0/10`, `fd7a:115c:a1e0::/48` and `*.ts.net` names), which encrypts by itself. A name is held to
the same addresses when it is looked up. Redirects are not followed.

## Sites that do not have everything

`rws_public_address`, `rws_security_group` and what goes with them at a VM, `rws_bucket` with its keys, `rws_image`, and
`rws_dns_zone` with its records need a site that has them. At another one the plan warns, and the apply refuses them;
everything else works. [`rws_tenant`](data-sources/tenant.md) lists what a site has, in `features`.

## Several VMs at once

RWS does one change of a tenant at a time, so the provider asks for them in turn, and for addresses and groups too.
The time in `timeouts` counts from a VM's own turn.

## Another tenant's key

What is not the key's tenant's is not found. With the key of another tenant in its place, a plan says that all VMs are
gone and are to be made. Look at the plan before you apply it.
