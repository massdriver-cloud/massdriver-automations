---
templating: mustache
---
# Status Page

{{#resources.website.url}}
**URL:** {{resources.website.url}}
{{/resources.website.url}}

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/statuspage/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Title:** {{#params.config.site.title}}{{params.config.site.title}}{{/params.config.site.title}}{{^params.config.site.title}}Status{{/params.config.site.title}}
- **Alarms count after:** {{#params.config.min_duration}}`{{params.config.min_duration}}`{{/params.config.min_duration}}{{^params.config.min_duration}}`2m`{{/params.config.min_duration}}
- **Pages:**
{{#params.config.pages}}
  - {{title}}: {{#environments}}`{{id}}` {{/environments}}
{{/params.config.pages}}

> **Note:** `status_title`, `status_hidden`, and `status_impact` (or the keys in **Instance attributes**) are custom attributes you create in your organization. Massdriver doesn't define them; this automation reads them.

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

## A component is missing or shows the wrong status

- Only instances that are `PROVISIONED` or `FAILED` show. `INITIALIZED` and `DECOMMISSIONED` instances are hidden, and so is any instance with the attribute `status_hidden=true`.
- With components, an instance shows in the first component whose `match` attributes it has. An instance that matches no component doesn't show. A component with no visible instance doesn't show.
- An alarm counts only after it fires for the minimum alarm duration. An alarm that clears sooner leaves no incident.
- An environment that isn't on a page sends no events here. Add it to a page and deploy.
- A row takes the worst status of its instances. An outage beats maintenance, so an alarm during a deploy still shows.

## The service won't start or keeps restarting

```bash
gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='yaml(status.conditions)'
```

- **`Image '...' not found`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **The log stops right after start with a config error:** an unknown key or a bad value in the settings stops the automation. Fix the setting and deploy.
- **`The user-provided container failed the configured startup probe checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.
- **`401` or `unauthorized` from Massdriver:** the service account's key is gone. Give the **service_account** resource a new key and deploy.
- **The log says it can't load an environment:** an environment on a page doesn't exist, or the service account can't view its project. The automation exits at start until every environment loads.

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
