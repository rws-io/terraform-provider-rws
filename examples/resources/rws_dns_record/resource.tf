resource "rws_dns_zone" "main" {
  name = "acme.example.com"
}

# a static address: a dynamic one changes, and the record does not follow until the next apply
resource "rws_public_address" "web" {
  name = "web"
}

resource "rws_dns_record" "web" {
  zone   = rws_dns_zone.main.name
  name   = "www"
  type   = "A"
  values = [rws_public_address.web.address]
}

resource "rws_dns_record" "mail" {
  zone   = rws_dns_zone.main.name
  name   = "@"
  type   = "MX"
  ttl    = 3600
  values = ["10 mail.example.net", "20 backup.example.net"]
}
