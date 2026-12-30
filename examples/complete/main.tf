terraform {
  required_providers {
    rws = {
      source  = "rws-io/rws"
      version = "~> 0.1"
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
