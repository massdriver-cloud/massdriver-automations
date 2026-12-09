---
templating: mustache
---
# Bundle Scanner

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/bundle-scanner/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Scanners:** {{#params.config.scanners}}`{{.}}` {{/params.config.scanners}}{{^params.config.scanners}}`trivy` `checkov`{{/params.config.scanners}}
- **A version fails at:** {{#params.config.fail_severity}}`{{params.config.fail_severity}}`{{/params.config.fail_severity}}{{^params.config.fail_severity}}`HIGH`{{/params.config.fail_severity}}
{{#params.config.result_attribute}}
- **Result attribute:** `{{params.config.result_attribute}}` on the bundle's repo
{{/params.config.result_attribute}}
- **Posts to:** {{#params.config.slack.channel}}`#{{params.config.slack.channel}}`{{/params.config.slack.channel}}{{^params.config.slack.channel}}the logs only{{/params.config.slack.channel}}

> **Note:** {{#params.config.result_attribute}}`{{params.config.result_attribute}}` is a custom attribute you create in your organization at the repo scope. Massdriver doesn't define it; this automation writes it.{{/params.config.result_attribute}}{{^params.config.result_attribute}}A result attribute is a custom attribute you create in your organization at the repo scope. Massdriver doesn't define it; this automation writes it.{{/params.config.result_attribute}}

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

## A version wasn't scanned

- **Busy:** scans run one at a time from a queue of 100. A full queue makes Massdriver send the event again later. A restart loses the queue.
- **Already scanned:** each version is scanned once while the service runs.
- **Too big:** a bundle over 512 MiB isn't scanned.
- **Pull or scanner failed:** the error is posted to Slack and logged. Massdriver doesn't send the event again; publish a new version to scan.

## Checkov findings never fail a version

Checkov reports no severity without a Prisma Cloud key, so its findings count as `unrated`. Only Trivy findings at or above the failing severity fail a version.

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

## Nothing posts to Slack

- Set the **Slack bot token** secret (`SLACK_BOT_TOKEN`) and a channel, or the **Slack webhook URL** secret (`SLACK_WEBHOOK_URL`). The bot token wins when both are set. Deploy after you change a secret; the service restarts with it.
- With the bot token, invite the bot to the channel: `/invite @<bot name>`.
- Slack's error is in the logs: `not_in_channel` (invite the bot), `channel_not_found` (check the channel name), `invalid_auth` (the token was revoked).
