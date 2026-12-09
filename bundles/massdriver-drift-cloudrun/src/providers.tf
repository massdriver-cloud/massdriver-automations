terraform {
  required_version = ">= 1.10"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 8.0"
    }
    massdriver = {
      source = "massdriver-cloud/massdriver"
      # 2.7.0 adds signing_secret on massdriver_event_destination.
      version = "~> 2.7"
    }
  }
}

provider "google" {
  project     = var.gcp_authentication.project_id
  region      = var.region
  credentials = jsonencode(var.gcp_authentication)
  # Label keys and values are lowercase, and at most 63 characters.
  default_labels = {
    for k, v in var.md_metadata.default_tags :
    substr(lower(replace(k, "/[^a-zA-Z0-9_-]/", "_")), 0, 63) => substr(lower(replace(v, "/[^a-zA-Z0-9_-]/", "_")), 0, 63)
  }
}

# A deployment's own token cannot create event destinations, so the provider uses the service account.
provider "massdriver" {
  url             = var.service_account.url
  organization_id = var.service_account.organization_id
  api_key         = var.service_account.api_key
}

data "google_project" "main" {
  project_id = var.gcp_authentication.project_id
}
