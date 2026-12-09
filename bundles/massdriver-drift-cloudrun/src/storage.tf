locals {
  sites = { for name, a in local.enabled : name => a if a.site_dir != "" }
}

resource "google_storage_bucket" "state" {
  for_each = local.stateful

  name                        = "${local.names[each.key]}-state-${local.hash}"
  location                    = upper(var.region)
  force_destroy               = true
  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"

  versioning {
    enabled = true
  }

  # Versioning keeps every overwrite of a state file. A week of them is enough to recover from a bad write.
  lifecycle_rule {
    condition {
      days_since_noncurrent_time = 7
    }
    action {
      type = "Delete"
    }
  }

  depends_on = [google_project_service.main]
}

resource "google_storage_bucket_iam_member" "state" {
  for_each = local.stateful

  bucket = google_storage_bucket.state[each.key].name
  role   = "roles/storage.objectUser"
  member = google_service_account.main[each.key].member
}

# Holds the static site, to serve from a load balancer's backend bucket or to copy elsewhere.
resource "google_storage_bucket" "site" {
  for_each = local.sites

  name                        = "${local.names[each.key]}-site-${local.hash}"
  location                    = upper(var.region)
  force_destroy               = true
  uniform_bucket_level_access = true

  depends_on = [google_project_service.main]

  lifecycle {
    precondition {
      condition = (startswith(each.value.site_dir, "/")
      && !contains(["/", "/tmp", local.state_dir, local.config_dir, local.scripts_dir], each.value.site_dir))
      error_message = "The output directory must be an absolute path other than /, /tmp, ${local.state_dir}, ${local.config_dir}, and ${local.scripts_dir}."
    }
  }
}

resource "google_storage_bucket_iam_member" "site" {
  for_each = local.sites

  bucket = google_storage_bucket.site[each.key].name
  role   = "roles/storage.objectUser"
  member = google_service_account.main[each.key].member
}
