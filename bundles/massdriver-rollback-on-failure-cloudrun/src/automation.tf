locals {
  # The same default as the automation, so the destination sends what it acts on.
  attribute_key = try(coalesce(var.config.attribute.key), "autorollback")
  policy        = ".data.attributes[${jsonencode(local.attribute_key)}]"

  automation = {
    name        = "rollback-on-failure"
    image       = local.image
    files       = { (local.config_file) = yamlencode(var.config) }
    env         = local.massdriver_env
    secrets     = merge(local.massdriver_secrets, local.slack_secrets)
    event_types = ["deployment.failed", "deployment.completed", "deployment.aborted"]
    attributes  = coalesce(var.attributes, {})
    # A failed PROVISION starts a recovery. A finished rollback is a reply in its notice's thread, and a finished
    # plan of a rollback is the auto policy's guard.
    condition = join(" ", [
      "((${local.policy} // \"\") | IN(\"manual\", \"propose\", \"auto\"))",
      "and ((.data.metadata.deployment_action == \"PROVISION\"",
      "and (.type == \"deployment.failed\" or ((.data.entity.message // \"\") | startswith(\"Rollback to deployment \"))))",
      "or (.data.metadata.deployment_action == \"PLAN\" and ${local.policy} == \"auto\"",
      "and ((.data.entity.message // \"\") | startswith(\"Planning deployment \"))))",
    ])
  }
}
