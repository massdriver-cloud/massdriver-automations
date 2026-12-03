---
templating: mustache
---
# GitHub Deployments

- **Runs on:** `{{dependencies.ecs_cluster.name}}`, {{dependencies.ecs_cluster.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** https://{{#params.ingress.host}}{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}{{#dependencies.ecs_cluster.zone}}github-deployments.{{dependencies.ecs_cluster.zone.domain}}{{/dependencies.ecs_cluster.zone}}{{/params.ingress.host}}/github-deployments/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Repository from attribute:** {{#params.config.github.repo_attribute}}`{{params.config.github.repo_attribute}}`{{/params.config.github.repo_attribute}}{{^params.config.github.repo_attribute}}`github_repo`{{/params.config.github.repo_attribute}}
- **Ref from attribute:** {{#params.config.github.ref_attribute}}`{{params.config.github.ref_attribute}}`{{/params.config.github.ref_attribute}}{{^params.config.github.ref_attribute}}`github_ref`{{/params.config.github.ref_attribute}}, else the default branch
- **GitHub environment:** {{#params.config.github.environment_name}}`{{params.config.github.environment_name}}`{{/params.config.github.environment_name}}{{^params.config.github.environment_name}}`environment`{{/params.config.github.environment_name}}

> **Note:** {{#params.config.github.repo_attribute}}`{{params.config.github.repo_attribute}}`{{/params.config.github.repo_attribute}}{{^params.config.github.repo_attribute}}`github_repo`{{/params.config.github.repo_attribute}} and {{#params.config.github.ref_attribute}}`{{params.config.github.ref_attribute}}`{{/params.config.github.ref_attribute}}{{^params.config.github.ref_attribute}}`github_ref`{{/params.config.github.ref_attribute}} are custom attributes you create in your organization. Massdriver doesn't define them; this automation reads them.

## Read the logs

The service name is cut short to fit AWS limits, so look it up:

```bash
SVC=$(aws ecs list-services --region {{dependencies.ecs_cluster.region}} --cluster {{dependencies.ecs_cluster.name}} \
  --query "serviceArns[?ends_with(@, '-github-deployments')] | [0]" --output text | awk -F/ '{print $NF}')
aws logs tail /ecs/$SVC --region {{dependencies.ecs_cluster.region}} --since 30m --follow
```

Lines from the `files` stream come from the helper that writes the settings to disk before the automation starts.

## Nothing shows in GitHub

- **The instance has no repository attribute:** set it on the component as `owner/name`. It is a custom attribute with a fixed list of values, so add each repository to the list first.
- **`401` or `404` from GitHub in the logs:** the **GitHub token** secret is wrong, or can't write deployments to that repository. Set a new one and deploy.
- **Plans don't show:** `PLAN` deployments are skipped on purpose.
- **A GitHub error** makes Massdriver send the event again, so it usually fixes itself.

## An older deployment shows as inactive

GitHub marks older successful deployments in the same environment inactive. Two components that use one repository and one environment replace each other. Use separate repositories, or set **GitHub environment** to `project-environment`.

## The task won't start or keeps restarting

```bash
aws ecs describe-services --region {{dependencies.ecs_cluster.region}} --cluster {{dependencies.ecs_cluster.name}} --services $SVC \
  --query 'services[0].events[:10].[createdAt,message]' --output text
```

- **`CannotPullContainerError`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **The log stops right after start with a config error:** an unknown key or a bad value in the settings stops the automation. Fix the setting and deploy.
- **`Task failed ELB health checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.
- **`401` or `unauthorized` from Massdriver:** the service account's key is gone. Give the **service_account** resource a new key and deploy.

## Deploy fails: Set Ingress > Host

The cluster has no DNS zone, so there is no default host. Set **Host** to a name the cluster's HTTPS listener has a certificate for, or connect a DNS zone to the cluster.

## Events don't arrive

Massdriver sends events to the event destination `{{params.md_metadata.name_prefix}}` (**Settings → Event Destinations**). It only sends the event types this automation needs. Massdriver pauses a destination when sends fail for a day; the next deploy of this instance resumes it.

Check that the automation answers:

```bash
dig +short {{#params.ingress.host}}{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}{{#dependencies.ecs_cluster.zone}}github-deployments.{{dependencies.ecs_cluster.zone.domain}}{{/dependencies.ecs_cluster.zone}}{{/params.ingress.host}}
curl -s -o /dev/null -w '%{http_code}\n' https://{{#params.ingress.host}}{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}{{#dependencies.ecs_cluster.zone}}github-deployments.{{dependencies.ecs_cluster.zone.domain}}{{/dependencies.ecs_cluster.zone}}{{/params.ingress.host}}/healthz
```

- **`dig` returns nothing:** the DNS record is made only when **Create a DNS record** is on and the host is in the cluster's zone{{#dependencies.ecs_cluster.zone}} (`{{dependencies.ecs_cluster.zone.domain}}`){{/dependencies.ecs_cluster.zone}}. Otherwise point the name at the cluster's load balancer yourself.
- **TLS error:** the cluster's HTTPS listener has no certificate for the host. A host outside the cluster's zone needs its own certificate on the listener.
- **`503`:** no task is healthy. See **The task won't start or keeps restarting**.
- **`200`:** the automation is up. Look for the event in the logs.
