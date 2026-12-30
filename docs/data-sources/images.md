---
page_title: "rws_images Data Source - RWS"
description: |-
  The images a VM can be made from.
---

# rws_images (Data Source)

The images a VM can be made from.

## Example Usage

```terraform
data "rws_images" "all" {}

output "newest" {
  value = [for i in data.rws_images.all.images : i.latest if i.latest != null]
}
```

## Schema

### Read-Only

- `images` (Attributes List) The images, in the API's order.
  - `name` (String) Its full name, with its date.
  - `latest` (String) The short name it answers to while it is the newest of its kind, such as `debian-13`. Null for the others.
