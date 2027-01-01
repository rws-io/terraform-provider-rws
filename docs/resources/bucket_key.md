---
page_title: "rws_bucket_key Resource - RWS"
description: |-
  A key to one bucket, for what uses it: an access key ID and its secret, as an S3 client takes them.
---

# rws_bucket_key (Resource)

A key to one bucket, for what uses it: an access key ID and its secret, as an S3 client takes them.

## Example Usage

```terraform
resource "rws_bucket" "uploads" {
  name = "acme-uploads"
}

resource "rws_bucket_key" "app" {
  bucket = rws_bucket.uploads.name
  name   = "app"
}

# tofu output -json app_storage
output "app_storage" {
  sensitive = true
  value = {
    AWS_ENDPOINT_URL      = rws_bucket.uploads.endpoint
    AWS_REGION            = rws_bucket.uploads.region
    AWS_ACCESS_KEY_ID     = rws_bucket_key.app.access_key_id
    AWS_SECRET_ACCESS_KEY = rws_bucket_key.app.secret_access_key
  }
}
```

## Schema

### Required

- `bucket` (String) The bucket it opens, and no other. Another bucket makes another key.
- `name` (String) Its name, its own among the bucket's keys: up to 20 lower-case letters, digits and dashes. Another name makes another key.

### Optional

- `access` (String) `read_write`, also when left out, or `read_only`. Another access makes another key.

### Read-Only

- `access_key_id` (String) The key's ID.
- `secret_access_key` (String, Sensitive) Its secret. It is in the state, so keep the state as you keep a secret. Null for a key that was imported.

## What it does

- RWS says the secret once, as the key is made, and keeps it nowhere. From then on it is in your state alone.
- **For a new secret** make another key, give it to what uses the bucket, then remove the first. In one step, with the
  old one gone at once: `tofu apply -replace=rws_bucket_key.app`.
- A bucket has 10 keys at most. Give each thing that uses it its own.

## Import

The secret cannot be imported.

```shell
tofu import rws_bucket_key.app acme-uploads/app
```
