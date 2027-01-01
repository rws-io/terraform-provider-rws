---
page_title: "rws_bucket Resource - RWS"
description: |-
  A bucket: storage for files, used with S3's protocol.
---

# rws_bucket (Resource)

A bucket: storage for files, used with S3's protocol.

## Example Usage

```terraform
resource "rws_bucket" "uploads" {
  name         = "acme-uploads"
  max_size     = "5G"
  cors_origins = ["https://app.example.com"]
}

resource "rws_bucket_key" "app" {
  bucket = rws_bucket.uploads.name
  name   = "app"
}
```

## Schema

### Required

- `name` (String) Its name, its own among those of **all** tenants, as it is a part of its address: 3 to 63 lower-case letters, digits and dashes. Another name makes another bucket, and removes this one.

### Optional

- `max_size` (String) The most it holds, such as `5G` or `1T`; `1G` when left out. It counts in the quota whole, whatever is in the bucket. Changed in place.
- `public` (Boolean) Whether anyone reads an object who has its address, with no key; `false` when left out. Listing and writing always need a key. Changed in place.
- `cors_origins` (Set of String) The sites whose pages may use it from a browser, such as `https://app.example.com`, up to 10; none when left out. Changed in place.
- `force_destroy` (Boolean) Whether destroying it also removes every object in it, for good; `false` when left out, and then a bucket with objects is not destroyed. It counts once it is applied.

### Read-Only

- `url` (String) Its address. An object's is this, `/` and its key.
- `endpoint` (String) What an S3 client is given as its endpoint.
- `region` (String) What an S3 client is given as its region.

## What it does

- **What uses it needs a key**: [`rws_bucket_key`](bucket_key.md). The access key of this provider does not open a bucket.
- **Begin the name with your tenant's.** `uploads` is probably taken, and the refusal does not say by whom. The name of a
  bucket that you remove is kept for you for 30 days.
- **A new name destroys the bucket** and makes an empty one. With objects in it that is refused, unless `force_destroy` is
  applied. The plan refuses it, and `tofu destroy` too, so its keys stay.
- There is one copy of what is in it, on the site's storage. Keep another of what must not be lost.
- How much is in it is not here, as it would differ at each plan. The RWS console shows it.
- Versions of an object, bucket policies and object lock are not there. Do not keep OpenTofu's state in a bucket with
  `use_lockfile`: the storage does not do what that needs.

## Import

```shell
tofu import rws_bucket.uploads acme-uploads
```
