---
templating: mustache
---
# Audit Archiver

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/audit-archiver/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
{{#params.config.s3.enabled}}
- **S3:** `{{params.config.s3.bucket}}`{{#params.config.s3.prefix}}, prefix `{{params.config.s3.prefix}}`{{/params.config.s3.prefix}}
{{/params.config.s3.enabled}}
{{#params.config.splunk.enabled}}
- **Splunk:** {{params.config.splunk.url}}{{#params.config.splunk.index}}, index `{{params.config.splunk.index}}`{{/params.config.splunk.index}}
{{/params.config.splunk.enabled}}
{{#params.config.datadog.enabled}}
- **Datadog:** {{params.config.datadog.site}}
{{/params.config.datadog.enabled}}
{{#params.config.disk.enabled}}
- **Disk:** `{{params.config.disk.dir}}`, lost when the service restarts
{{/params.config.disk.enabled}}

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

## Events are missing from a sink

Massdriver gets a success only after every sink accepts the event. When one fails, Massdriver sends the event again, and the retry writes only to the sinks that failed. The logs name the sink and its error.

- **Each sink has 8 seconds** to accept an event. A slower sink fails the event.
- **S3 `AccessDenied` or no credentials:** Cloud Run has no AWS role, so S3 needs the **AWS access key ID** and **AWS secret access key** secrets, with `s3:PutObject` on the bucket. Set them and deploy.
- **Splunk:** check the **Splunk HEC token** secret. Splunk accepts an event before it indexes it, so a `200` doesn't prove it is searchable.
- **Datadog:** check the **Datadog API key** secret and the site.
- **Bodies over 1 MB** are refused.

## Duplicate events in Splunk or Datadog

After a restart, a retry writes to every sink again. S3 writes the same key. Splunk and Datadog can hold a copy; drop it in a search with `webhook_id`.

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
