locals {
  # https://github.com/GoogleCloudPlatform/prometheus-engine/tree/main/cmd/frontend
  prometheus_image = "gke.gcr.io/prometheus-engine/frontend:v0.20.1-gke.1"

  # Cloud Run refuses a service that mixes ghcr.io images with images from other registries, so with the frontend
  # beside it the automation's image comes through an Artifact Registry repository that proxies ghcr.io.
  ghcr_proxied = { for name, a in local.enabled : name => a if a.cloud_monitoring && startswith(a.image, "ghcr.io/") }
  images = {
    for name, a in local.enabled : name => contains(keys(local.ghcr_proxied), name) ? (
      "${var.region}-docker.pkg.dev/${local.project}/${google_artifact_registry_repository.ghcr[name].repository_id}/${trimprefix(a.image, "ghcr.io/")}"
    ) : a.image
  }

  apis = toset(concat(
    ["run.googleapis.com", "secretmanager.googleapis.com", "iam.googleapis.com"],
    length(local.stateful) > 0 || length(local.sites) > 0 ? ["storage.googleapis.com"] : [],
    anytrue([for a in local.enabled : a.cloud_monitoring]) ? ["monitoring.googleapis.com"] : [],
    length(local.ghcr_proxied) > 0 ? ["artifactregistry.googleapis.com"] : [],
  ))
}

resource "google_project_service" "main" {
  for_each = local.apis

  service            = each.value
  disable_on_destroy = false
}

# It reads its own secrets and writes its own buckets. Only the Managed Prometheus frontend has a project role, to
# read Cloud Monitoring.
resource "google_service_account" "main" {
  for_each = local.enabled

  account_id   = local.service_account
  display_name = "${local.name_prefix} (${each.key})"

  depends_on = [google_project_service.main]
}

resource "google_project_iam_member" "monitoring" {
  for_each = { for name, a in local.enabled : name => a if a.cloud_monitoring }

  project = local.project
  role    = "roles/monitoring.viewer"
  member  = google_service_account.main[each.key].member
}

resource "google_artifact_registry_repository" "ghcr" {
  for_each = local.ghcr_proxied

  location      = var.region
  repository_id = "${local.names[each.key]}-ghcr"
  description   = "ghcr.io images of ${local.name_prefix}"
  format        = "DOCKER"
  mode          = "REMOTE_REPOSITORY"

  remote_repository_config {
    description = "ghcr.io"
    docker_repository {
      custom_repository {
        uri = "https://ghcr.io"
      }
    }
  }

  depends_on = [google_project_service.main]
}

# Cloud Run pulls images as its service agent.
resource "google_artifact_registry_repository_iam_member" "ghcr" {
  for_each = local.ghcr_proxied

  location   = google_artifact_registry_repository.ghcr[each.key].location
  repository = google_artifact_registry_repository.ghcr[each.key].name
  role       = "roles/artifactregistry.reader"
  member     = "serviceAccount:service-${data.google_project.main.number}@serverless-robot-prod.iam.gserviceaccount.com"
}

resource "google_cloud_run_v2_service" "main" {
  for_each = local.enabled

  name     = local.names[each.key]
  location = var.region
  # Massdriver and Slack send requests from the internet. The automation rejects events without a valid signature.
  ingress = "INGRESS_TRAFFIC_ALL"
  labels  = { md-automation = substr(local.name_prefix, 0, 63) }

  # Cloud Run v2 defaults this to true, which makes decommission fail.
  deletion_protection = false

  template {
    service_account = google_service_account.main[each.key].email
    labels          = local.image_moves ? { md-image-pulled = formatdate("YYYYMMDDhhmmss", plantimestamp()) } : {}

    # The automation drops repeated events in memory and runs its schedules in process, so exactly one instance
    # runs, with CPU between requests.
    scaling {
      min_instance_count = 1
      max_instance_count = 1
    }

    containers {
      name       = "automation"
      image      = local.images[each.key]
      args       = ["run", each.key]
      depends_on = each.value.cloud_monitoring ? ["prometheus"] : []

      ports {
        container_port = 8080
      }

      resources {
        # Trivy and Checkov write their databases and caches to the in-memory file system.
        limits = {
          cpu    = each.value.large ? "2" : "1"
          memory = each.value.large ? "4Gi" : "512Mi"
        }
        cpu_idle          = false
        startup_cpu_boost = true
      }

      startup_probe {
        period_seconds    = 5
        timeout_seconds   = 3
        failure_threshold = 24
        http_get {
          path = "/healthz"
        }
      }

      dynamic "env" {
        for_each = local.settings[each.key]
        content {
          name  = env.key
          value = env.value
        }
      }

      dynamic "env" {
        for_each = local.secret_env[each.key]
        content {
          name = env.key
          value_source {
            secret_key_ref {
              secret = google_secret_manager_secret.env["${each.key}/${env.key}"].secret_id
              # Pinned, so a new value starts a new revision.
              version = google_secret_manager_secret_version.env["${each.key}/${env.key}"].version
            }
          }
        }
      }

      volume_mounts {
        name       = "config"
        mount_path = local.config_dir
      }

      dynamic "volume_mounts" {
        for_each = length(each.value.scripts) > 0 ? [1] : []
        content {
          name       = "scripts"
          mount_path = local.scripts_dir
        }
      }

      dynamic "volume_mounts" {
        for_each = each.value.state ? [1] : []
        content {
          name       = "state"
          mount_path = local.state_dir
        }
      }

      dynamic "volume_mounts" {
        for_each = each.value.site_dir != "" ? [1] : []
        content {
          name       = "site"
          mount_path = each.value.site_dir
        }
      }
    }

    # Serves the Prometheus API on localhost, and forwards each query to Cloud Monitoring with the service account's
    # token.
    dynamic "containers" {
      for_each = each.value.cloud_monitoring ? [1] : []
      content {
        name  = "prometheus"
        image = local.prometheus_image
        args  = ["--web.listen-address=:${local.prometheus_port}", "--query.project-id=${local.project}"]
        resources {
          limits = {
            cpu    = "1"
            memory = "256Mi"
          }
          cpu_idle = false
        }
        startup_probe {
          period_seconds    = 2
          timeout_seconds   = 1
          failure_threshold = 30
          http_get {
            path = "/-/ready"
            port = local.prometheus_port
          }
        }
      }
    }

    volumes {
      name = "config"
      secret {
        secret = google_secret_manager_secret.config[each.key].secret_id
        items {
          path    = local.config_file
          version = google_secret_manager_secret_version.config[each.key].version
        }
      }
    }

    # Every script is a version of one secret, because a secret volume mounts the versions of one secret.
    dynamic "volumes" {
      for_each = length(each.value.scripts) > 0 ? [1] : []
      content {
        name = "scripts"
        secret {
          secret = google_secret_manager_secret.scripts[each.key].secret_id
          dynamic "items" {
            for_each = each.value.scripts
            content {
              path    = items.key
              version = google_secret_manager_secret_version.scripts["${each.key}/${items.key}"].version
              mode    = 493 # 0755
            }
          }
        }
      }
    }

    dynamic "volumes" {
      for_each = each.value.state ? [1] : []
      content {
        name = "state"
        gcs {
          bucket    = google_storage_bucket.state[each.key].name
          read_only = false
          # The image runs as distroless nonroot.
          mount_options = ["uid=65532", "gid=65532"]
        }
      }
    }

    dynamic "volumes" {
      for_each = each.value.site_dir != "" ? [1] : []
      content {
        name = "site"
        gcs {
          bucket        = google_storage_bucket.site[each.key].name
          read_only     = false
          mount_options = ["uid=65532", "gid=65532"]
        }
      }
    }
  }

  depends_on = [
    google_project_service.main,
    google_secret_manager_secret_iam_member.env,
    google_secret_manager_secret_iam_member.config,
    google_secret_manager_secret_iam_member.scripts,
    google_storage_bucket_iam_member.state,
    google_storage_bucket_iam_member.site,
    google_project_iam_member.monitoring,
    google_artifact_registry_repository_iam_member.ghcr,
  ]
}

check "url" {
  assert {
    condition     = alltrue([for s in google_cloud_run_v2_service.main : contains(s.urls, "https://${local.run_host}")])
    error_message = "The service's URLs do not include https://${local.run_host}, so the event destination cannot reach it."
  }
}

# Massdriver and Slack call the service without Google credentials.
resource "google_cloud_run_v2_service_iam_member" "public" {
  for_each = local.enabled

  name     = google_cloud_run_v2_service.main[each.key].name
  location = google_cloud_run_v2_service.main[each.key].location
  role     = "roles/run.invoker"
  member   = "allUsers"
}
