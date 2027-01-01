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
