locals {
  # Bundle secrets are not OpenTofu variables. The provisioner writes them to this file.
  secrets = try(jsondecode(file("/massdriver/secrets.json")), {})

  name_prefix = var.md_metadata.name_prefix
  project     = var.gcp_authentication.project_id
  config_dir  = "/etc/massdriver-automations"
  state_dir   = "/var/lib/massdriver-automations"
  scripts_dir = "/scripts"
  config_file = "config.yaml"

  image = "${var.image.repository}:${var.image.tag}"
  # A tag such as latest or 0.2 moves to new images. A deploy restarts the automation so it runs the image the tag
  # names now, the same as a deploy of a full version such as 0.2.1.
  image_moves = !can(regex("^v?[0-9]+\\.[0-9]+\\.[0-9]+$", var.image.tag))

  # The service's host is <name>-<project number>.<region>.run.app, one DNS label of at most 63 characters, so the
  # name stops at 40. Service account IDs are 6 to 30 characters. Longer names end in a hash of the whole prefix.
  hash            = substr(sha1(local.name_prefix), 0, 6)
  service_name    = length(local.name_prefix) <= 40 ? local.name_prefix : "${trimsuffix(substr(local.name_prefix, 0, 33), "-")}-${local.hash}"
  service_account = length(local.name_prefix) >= 6 && length(local.name_prefix) <= 30 ? local.name_prefix : "${trimsuffix(substr(local.name_prefix, 0, 23), "-")}-${local.hash}"

  # The destination needs the service's host, and the service needs the destination's signing secret, which only
  # the provider computes. Cloud Run's URL is known before the service exists, so there is no cycle.
  run_host = "${local.service_name}-${data.google_project.main.number}.${var.region}.run.app"
  host     = try(coalesce(var.ingress.host), local.run_host)

  massdriver_env = {
    MASSDRIVER_ORGANIZATION_ID = var.service_account.organization_id
    MASSDRIVER_URL             = var.service_account.url
  }
  massdriver_secrets = {
    MASSDRIVER_API_KEY = var.service_account.api_key
  }
  # One Slack app serves every automation that posts.
  slack_secrets = {
    SLACK_BOT_TOKEN   = lookup(local.secrets, "SLACK_BOT_TOKEN", "")
    SLACK_WEBHOOK_URL = lookup(local.secrets, "SLACK_WEBHOOK_URL", "")
  }

  # Prometheus metrics with no URL, or this one, query the project's Cloud Monitoring through a Managed Prometheus
  # frontend beside the automation.
  prometheus_port = 9090
  prometheus_url  = "http://localhost:${local.prometheus_port}"
  cloud_monitoring = try(local.automation.prometheus_metrics, false) && contains(
    ["", local.prometheus_url], try(local.automation.prometheus_url, "")
  )

  enabled = {
    (local.automation.name) = merge({
      host             = local.host
      state            = false
      env              = {}
      secrets          = {}
      attributes       = {}
      condition        = ""
      scripts          = {}
      site_dir         = ""
      large            = false
      cloud_monitoring = local.cloud_monitoring
      }, local.automation, {
      # The config file holds each automation's config under its name.
      files = {
        for f, content in local.automation.files :
        f => f == local.config_file ? "${local.automation.name}:\n  ${indent(2, local.cloud_monitoring ? yamlencode(merge(
          yamldecode(content),
          { prometheus = merge(try(coalesce(yamldecode(content).prometheus), {}), { url = local.prometheus_url }) },
        )) : content)}" : content
      }
    })
  }
  stateful = { for name, a in local.enabled : name => a if a.state }

  # Unset settings are left out, so the automation uses its own default.
  settings = {
    for name, a in local.enabled : name => {
      for k, v in merge(a.env, { OTEL_EXPORTER_OTLP_ENDPOINT = try(var.otel.endpoint, null) }) :
      k => tostring(v) if v != null && v != ""
    }
  }

  # A Secret Manager version cannot be empty, so only the secrets that are set are kept.
  secret_env = {
    for name, a in local.enabled : name => merge(
      {
        for k, v in merge(a.secrets, { OTEL_EXPORTER_OTLP_HEADERS = lookup(local.secrets, "OTEL_EXPORTER_OTLP_HEADERS", "") }) :
        k => tostring(v) if v != null && v != ""
      },
      { "MASSDRIVER_SIGNING_SECRET_${upper(replace(name, "-", "_"))}" = massdriver_event_destination.main[name].signing_secret }
    )
  }

  # One automation runs in each bundle, so its names are the instance's.
  names = { for name, _ in local.enabled : name => local.service_name }
}
