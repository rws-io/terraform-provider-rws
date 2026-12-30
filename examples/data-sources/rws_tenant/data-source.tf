data "rws_tenant" "me" {}

output "quota" {
  value = { for q in data.rws_tenant.me.quota : q.name => "${q.used} of ${q.limit}" }
}
