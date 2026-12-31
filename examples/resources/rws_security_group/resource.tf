resource "rws_security_group" "web" {
  name = "web"
  rules = [
    { protocol = "tcp", port = "22", from = "203.0.113.0/24" },
    { protocol = "tcp", port = "443", from = "0.0.0.0/0" },
    { protocol = "icmp", from = "0.0.0.0/0" },
  ]
}

resource "rws_vm" "web" {
  name            = "web"
  image           = "debian-13"
  cores           = 1
  memory          = "2G"
  disk            = "20G"
  ssh_public_key  = file("~/.ssh/id_ed25519.pub")
  security_groups = [rws_security_group.web.name]
}
