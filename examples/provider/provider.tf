terraform {
  required_providers {
    rws = {
      source  = "rws-io/rws"
      version = "~> 0.2"
    }
  }
}

# The keys come from RWS_ACCESS_KEY and RWS_SECRET_KEY.
provider "rws" {
  endpoint = "https://console.example.com"
}
