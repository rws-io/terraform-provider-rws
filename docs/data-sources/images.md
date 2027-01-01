---
page_title: "rws_images Data Source - RWS"
description: |-
  The images a VM can be made from: the site's, and the tenant's own.
---

# rws_images (Data Source)

The images a VM can be made from: the site's, and the tenant's own.

## Example Usage

```terraform
data "rws_images" "all" {}

output "newest" {
  value = [for i in data.rws_images.all.images : i.latest if i.latest != null]
}

output "own" {
  value = { for i in data.rws_images.all.images : i.name => i.disk if i.kind == "own" }
}
```

## Schema

### Read-Only

- `images` (Attributes List) The images, in the API's order.
  - `name` (String) Its name; of a site's, the full one, with its date.
  - `latest` (String) The short name it answers to while it is the newest of its kind, such as `debian-13`. Null for the others.
  - `kind` (String) `site`, or `own` for one that the tenant saved.
  - `disk` (String) The least disk of a VM made from it, such as `10G`; null for a site's.
  - `size` (Number) How many bytes it takes up; null for a site's.
  - `created_at` (String) When it was saved; null for a site's.

An own image is made with [`rws_image`](../resources/image.md). An RWS from before them says only `name` and `latest`, and the
others are null.
