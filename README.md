# terraform-provider-rws

The OpenTofu and Terraform provider for RWS: virtual machines of a tenant, their images,
public addresses and security groups, its buckets and its DNS, over the RWS API.

- [The provider](docs/index.md)
- Resources [`rws_vm`](docs/resources/vm.md), [`rws_public_address`](docs/resources/public_address.md),
  [`rws_security_group`](docs/resources/security_group.md), [`rws_bucket`](docs/resources/bucket.md),
  [`rws_bucket_key`](docs/resources/bucket_key.md), [`rws_image`](docs/resources/image.md),
  [`rws_dns_zone`](docs/resources/dns_zone.md) and [`rws_dns_record`](docs/resources/dns_record.md)
- Data sources [`rws_vms`](docs/data-sources/vms.md), [`rws_public_addresses`](docs/data-sources/public_addresses.md),
  [`rws_security_groups`](docs/data-sources/security_groups.md), [`rws_images`](docs/data-sources/images.md) and [`rws_tenant`](docs/data-sources/tenant.md)

## Install

Nothing to build: each [release](https://github.com/rws-io/terraform-provider-rws/releases) has the compiled provider
for macOS, Linux and Windows, on amd64 and arm64. It is not in OpenTofu's registry yet, so download it once into a
directory of your own, a local mirror, and tell OpenTofu to look there.

Download it, with your version and platform (`darwin` is macOS):

    version=0.5.0 platform=darwin_arm64
    mirror="$HOME/.local/share/tofu/mirror"

    mkdir -p "$mirror/registry.opentofu.org/rws-io/rws"
    cd "$mirror/registry.opentofu.org/rws-io/rws"
    release="https://github.com/rws-io/terraform-provider-rws/releases/download/v$version"
    curl -fLO "$release/terraform-provider-rws_${version}_$platform.zip"
    curl -fLO "$release/terraform-provider-rws_${version}_SHA256SUMS"
    shasum -a 256 --ignore-missing -c "terraform-provider-rws_${version}_SHA256SUMS"

The last line says `OK`. Leave the zip as it is: OpenTofu reads it packed. The releases are not signed yet.

Then, in `~/.tofurc` (Windows: `tofu.rc` in `%APPDATA%`), with the path in full, as `~` is not read there:

    provider_installation {
      filesystem_mirror {
        path    = "/home/me/.local/share/tofu/mirror"
        include = ["registry.opentofu.org/rws-io/*"]
      }
      direct {
        exclude = ["registry.opentofu.org/rws-io/*"]
      }
    }

Now `tofu init` finds `rws-io/rws`, and every other provider where it always did. For a newer version, download its zip
into the same directory and run `tofu init -upgrade`.

## Use

Make an access key on the tenant's page of the RWS console. Its secret is shown once.

    export RWS_ENDPOINT=https://console.example.com
    export RWS_ACCESS_KEY=RWSK...
    export RWS_SECRET_KEY=...

`main.tf`, also in [examples/complete](examples/complete/main.tf):

    terraform {
      required_providers {
        rws = {
          source  = "rws-io/rws"
          version = "~> 0.5"
        }
      }
    }

    # RWS_ENDPOINT, RWS_ACCESS_KEY and RWS_SECRET_KEY are in the environment.
    provider "rws" {}

    variable "admin_network" {
      description = "Where ssh may come from, such as 203.0.113.0/24"
      type        = string
    }

    # what may come in from outside; without it, nothing does
    resource "rws_security_group" "web" {
      name = "web"
      rules = [
        { protocol = "tcp", port = "22", from = var.admin_network },
        { protocol = "tcp", port = "443", from = "0.0.0.0/0" },
      ]
    }

    # an address that stays, whatever happens to the VM
    resource "rws_public_address" "web" {
      name = "web"
    }

    resource "rws_vm" "web" {
      name   = "web"
      image  = "debian-13"
      cores  = 1
      memory = "2G"
      disk   = "20G"

      # who logs in: this key, and no other
      ssh_public_key = file("~/.ssh/id_ed25519.pub")

      public_address_name = rws_public_address.web.name
      security_groups     = [rws_security_group.web.name]
    }

    output "ssh" {
      value = "ssh ${rws_vm.web.user}@${rws_public_address.web.address}"
    }

Then:

    export TF_VAR_admin_network=203.0.113.0/24    # where you are
    tofu init
    tofu apply     # ends when the VM answers
    tofu plan      # no changes
    tofu destroy

At a site without public addresses, leave out `rws_public_address`, `rws_security_group` and the two lines that name
them, and log in at `rws_vm.web.address`, in the tenant's network.

## Development

This is for work on the provider itself. To use it, see [Install](#install).

### Build and install it locally

Go 1.27 and OpenTofu are needed. Build it into a directory of your own, a local mirror:

    scripts/install-local ~/.local/share/tofu/mirror

Then tell OpenTofu about the mirror, in `~/.tofurc`, or in any file that `TF_CLI_CONFIG_FILE` names:

    provider_installation {
      filesystem_mirror {
        path    = "/home/me/.local/share/tofu/mirror"
        include = ["registry.opentofu.org/rws-io/*", "registry.terraform.io/rws-io/*"]
      }
      direct {
        exclude = ["registry.opentofu.org/rws-io/*", "registry.terraform.io/rws-io/*"]
      }
    }

The path is written in full: `~` is not read there. After `tofu init`, the lock file holds the hash of the build. When
the provider is built again from other source under the same version, `tofu init` refuses it: delete the
`rws-io/rws` block from `.terraform.lock.hcl` and init again.

### From a release's files

`scripts/release-mirror DOWNLOADS DIRECTORY` does the download's part of [Install](#install) for every platform at once,
and for Terraform too: it checks a release's zips against their `SHA256SUMS` and puts them in the mirror.

### Without installing

`dev_overrides` takes the built file from a directory, with no version, lock file or `tofu init`:

    go build -o bin/ .

    provider_installation {
      dev_overrides {
        "rws-io/rws" = "/path/to/terraform-provider-rws/bin"
      }
      direct {}
    }

### Test

    go test ./...                    # without tofu
    TF_ACC=1 go test ./...           # with a real tofu, against a fake of the API

`RWS_TEST_TOFU` names the tofu to run, else the one on the `PATH`. With `RWS_TEST_ENDPOINT`, `RWS_TEST_ACCESS_KEY` and
`RWS_TEST_SECRET_KEY` set, one more test makes and removes a VM called `rws-provider-test` at that API.
`RWS_TEST_MIRROR` names a mirror with the provider in it, such as a release's zips, to test that and build nothing.
No test reads or writes your own OpenTofu settings.
