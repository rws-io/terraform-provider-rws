terraform {
  required_providers {
    rws = {
      source  = "rws-io/rws"
      version = "~> 0.2"
    }
  }
}

# RWS_ENDPOINT, RWS_ACCESS_KEY and RWS_SECRET_KEY are in the environment.
provider "rws" {}

data "rws_tenant" "me" {}

resource "rws_vm" "demo" {
  name   = "demo"
  image  = "debian-13"
  cores  = 1
  memory = "2G"
  disk   = "20G"

  # who logs in: this key, and no other
  ssh_public_key = file("~/.ssh/id_ed25519.pub")

  timeouts = {
    create = "15m"
  }
}

output "ssh" {
  value = "${rws_vm.demo.user}@${rws_vm.demo.address}"
}

output "quota" {
  value = { for q in data.rws_tenant.me.quota : q.name => "${q.used} of ${q.limit}" }
}
