data "rws_vms" "all" {}

output "vms" {
  value = data.rws_vms.all.vms
}

output "running" {
  value = { for vm in data.rws_vms.all.vms : vm.name => vm.address if vm.status == "running" }
}
