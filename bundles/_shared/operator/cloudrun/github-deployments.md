---
templating: mustache
---
# GitHub Deployments

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/github-deployments/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Repository from attribute:** {{#params.config.github.repo_attribute}}`{{params.config.github.repo_attribute}}`{{/params.config.github.repo_attribute}}{{^params.config.github.repo_attribute}}`github_repo`{{/params.config.github.repo_attribute}}
- **Ref from attribute:** {{#params.config.github.ref_attribute}}`{{params.config.github.ref_attribute}}`{{/params.config.github.ref_attribute}}{{^params.config.github.ref_attribute}}`github_ref`{{/params.config.github.ref_attribute}}, else the default branch
- **GitHub environment:** {{#params.config.github.environment_name}}`{{params.config.github.environment_name}}`{{/params.config.github.environment_name}}{{^params.config.github.environment_name}}`environment`{{/params.config.github.environment_name}}

> **Note:** {{#params.config.github.repo_attribute}}`{{params.config.github.repo_attribute}}`{{/params.config.github.repo_attribute}}{{^params.config.github.repo_attribute}}`github_repo`{{/params.config.github.repo_attribute}} and {{#params.config.github.ref_attribute}}`{{params.config.github.ref_attribute}}`{{/params.config.github.ref_attribute}}{{^params.config.github.ref_attribute}}`github_ref`{{/params.config.github.ref_attribute}} are custom attributes you create in your organization. Massdriver doesn't define them; this automation reads them.

## Find the service

```bash
PROJECT={{dependencies.gcp_authentication.project_id}}
REGION={{params.region}}
SERVICE=$(gcloud run services list --project $PROJECT --region $REGION \
  --filter="metadata.labels.md-automation={{params.md_metadata.name_prefix}}" --format='value(metadata.name)')
URL={{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}$(gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='value(status.url)'){{/params.ingress.host}}
```

## Read the logs

```bash
gcloud logging read "resource.type=cloud_run_revision AND resource.labels.service_name=$SERVICE" \
  --project $PROJECT --freshness 30m --limit 100 --format='value(timestamp,severity,textPayload,jsonPayload.msg)'
```

## Nothing shows in GitHub

- **The instance has no repository attribute:** set it on the component as `owner/name`. It is a custom attribute with a fixed list of values, so add each repository to the list first.
- **`401` or `404` from GitHub in the logs:** the **GitHub token** secret is wrong, or can't write deployments to that repository. Set a new one and deploy.
- **Plans don't show:** `PLAN` deployments are skipped on purpose.
- **A GitHub error** makes Massdriver send the event again, so it usually fixes itself.

## An older deployment shows as inactive

GitHub marks older successful deployments in the same environment inactive. Two components that use one repository and one environment replace each other. Use separate repositories, or set **GitHub environment** to `project-environment`.

## The service won't start or keeps restarting

```bash
gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='yaml(status.conditions)'
```

- **`Image '...' not found`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **The log stops right after start with a config error:** an unknown key or a bad value in the settings stops the automation. Fix the setting and deploy.
- **`The user-provided container failed the configured startup probe checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.
- **`401` or `unauthorized` from Massdriver:** the service account's key is gone. Give the **service_account** resource a new key and deploy.

## Events don't arrive

Massdriver sends events to the event destination `{{params.md_metadata.name_prefix}}` (**Settings → Event Destinations**). It only sends the event types this automation needs. Massdriver pauses a destination when sends fail for a day; the next deploy of this instance resumes it.

Check that the automation answers:

```bash
curl -s -o /dev/null -w '%{http_code}\n' $URL/healthz
```

- **`503`, or no answer:** no instance is ready. See **The service won't start or keeps restarting**.
- **`403`:** the service refuses calls without Google credentials. The bundle grants `roles/run.invoker` to `allUsers`; an organization policy that restricts domains (`iam.allowedPolicyMemberDomains`) refuses that grant.
- **No answer or a TLS error on a custom Host:** the host doesn't route to the service yet. Point its load balancer or domain mapping at the service, or empty **Host** to use the `run.app` URL.
- **`200`:** the automation is up. Look for the event in the logs.
