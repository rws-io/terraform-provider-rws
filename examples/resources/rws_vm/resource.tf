resource "rws_vm" "web" {
  name           = "web"
  image          = "debian-13"
  cores          = 1
  memory         = "2G"
  disk           = "20G"
  ssh_public_key = file("~/.ssh/id_ed25519.pub")
}

output "ssh" {
  value = "${rws_vm.web.user}@${rws_vm.web.address}"
}
