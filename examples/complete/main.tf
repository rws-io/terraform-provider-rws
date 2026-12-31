terraform {
  required_providers {
    rws = {
      source  = "rws-io/rws"
      version = "~> 0.3"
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
