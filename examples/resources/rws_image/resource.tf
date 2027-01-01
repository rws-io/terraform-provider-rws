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
