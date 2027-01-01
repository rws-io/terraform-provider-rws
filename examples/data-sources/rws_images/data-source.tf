data "rws_images" "all" {}

output "newest" {
  value = [for i in data.rws_images.all.images : i.latest if i.latest != null]
}

output "own" {
  value = { for i in data.rws_images.all.images : i.name => i.disk if i.kind == "own" }
}
