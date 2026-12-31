data "rws_security_groups" "all" {}

output "rules" {
  value = { for g in data.rws_security_groups.all.security_groups : g.name => g.rules }
}
