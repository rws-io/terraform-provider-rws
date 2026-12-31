# terraform-provider-rws

The OpenTofu and Terraform provider for RWS: virtual machines of a tenant, over the RWS API.

- [The provider](docs/index.md)
- Resource [`rws_vm`](docs/resources/vm.md)
- Data sources [`rws_vms`](docs/data-sources/vms.md), [`rws_images`](docs/data-sources/images.md) and [`rws_tenant`](docs/data-sources/tenant.md)

## Install

Nothing to build: OpenTofu downloads the compiled provider on `tofu init`. Your configuration only names it:

    terraform {
      required_providers {
        rws = { source = "rws-io/rws" }
      }
    }

Then `tofu init`. Each release has it for macOS, Linux and Windows, on amd64 and arm64.

The provider is not in OpenTofu's registry yet, and `tofu init` does not find it before it is. To try it until then,
see [Development](#development).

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
          version = "~> 0.2"
        }
      }
    }

    provider "rws" {}

    resource "rws_vm" "demo" {
      name   = "demo"
      image  = "debian-13"
      cores  = 1
      memory = "2G"
      disk   = "20G"

      # who logs in: this key, and no other
      ssh_public_key = file("~/.ssh/id_ed25519.pub")
    }

    output "ssh" {
      value = "${rws_vm.demo.user}@${rws_vm.demo.address}"
    }

Then:

    tofu init
    tofu apply
    tofu plan      # no changes
    tofu destroy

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

The same mirror, with nothing to build: download a release's zips and its `SHA256SUMS` from GitHub into a directory.
This checks them and puts them in the mirror as they are:

    scripts/release-mirror DOWNLOADS ~/.local/share/tofu/mirror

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
