resource "rws_public_address" "web" {
  name = "web"
}

resource "rws_vm" "web" {
  name                = "web"
  image               = "debian-13"
  cores               = 1
  memory              = "2G"
  disk                = "20G"
  ssh_public_key      = file("~/.ssh/id_ed25519.pub")
  public_address_name = rws_public_address.web.name
}

output "address" {
  value = rws_public_address.web.address
}
