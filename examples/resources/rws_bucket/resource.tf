resource "rws_bucket" "uploads" {
  name         = "acme-uploads"
  max_size     = "5G"
  cors_origins = ["https://app.example.com"]
}

resource "rws_bucket_key" "app" {
  bucket = rws_bucket.uploads.name
  name   = "app"
}
