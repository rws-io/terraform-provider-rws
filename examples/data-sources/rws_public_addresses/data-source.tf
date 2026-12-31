data "rws_public_addresses" "all" {}

output "addresses" {
  value = { for a in data.rws_public_addresses.all.public_addresses : a.name => a.address }
}
