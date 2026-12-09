locals {
  # Cloud Run reads an environment variable from the whole of one secret version, so each variable has its own secret.
  env_secrets = merge([
    for name, env in local.secret_env : {
      for k in keys(env) : "${name}/${k}" => {
        automation = name
        env        = k
        id         = "${local.names[name]}-env-${lower(replace(k, "_", "-"))}"
      }
    }
  ]...)

  script_files = merge([
    for name, a in local.enabled : { for f, content in a.scripts : "${name}/${f}" => { automation = name, content = content } }
  ]...)
}

resource "google_secret_manager_secret" "env" {
  for_each = local.env_secrets

  secret_id = each.value.id

  replication {
    auto {}
  }

  depends_on = [google_project_service.main]
}

resource "google_secret_manager_secret_version" "env" {
  for_each = local.env_secrets

  secret      = google_secret_manager_secret.env[each.key].id
  secret_data = local.secret_env[each.value.automation][each.value.env]
}

resource "google_secret_manager_secret_iam_member" "env" {
  for_each = local.env_secrets

  secret_id = google_secret_manager_secret.env[each.key].id
  role      = "roles/secretmanager.secretAccessor"
  member    = google_service_account.main[each.value.automation].member
}

resource "google_secret_manager_secret" "config" {
  for_each = local.enabled

  secret_id = "${local.names[each.key]}-config"

  replication {
    auto {}
  }

  depends_on = [google_project_service.main]
}

resource "google_secret_manager_secret_version" "config" {
  for_each = local.enabled

  secret      = google_secret_manager_secret.config[each.key].id
  secret_data = each.value.files[local.config_file]
}

resource "google_secret_manager_secret_iam_member" "config" {
  for_each = local.enabled

  secret_id = google_secret_manager_secret.config[each.key].id
  role      = "roles/secretmanager.secretAccessor"
  member    = google_service_account.main[each.key].member
}

resource "google_secret_manager_secret" "scripts" {
  for_each = { for name, a in local.enabled : name => a if length(a.scripts) > 0 }

  secret_id = "${local.names[each.key]}-scripts"

  replication {
    auto {}
  }

  depends_on = [google_project_service.main]
}

resource "google_secret_manager_secret_version" "scripts" {
  for_each = local.script_files

  secret      = google_secret_manager_secret.scripts[each.value.automation].id
  secret_data = each.value.content

  lifecycle {
    precondition {
      condition     = trimspace(each.value.content) != ""
      error_message = "The script ${each.key} is empty."
    }
  }
}

resource "google_secret_manager_secret_iam_member" "scripts" {
  for_each = google_secret_manager_secret.scripts

  secret_id = each.value.id
  role      = "roles/secretmanager.secretAccessor"
  member    = google_service_account.main[each.key].member
}
