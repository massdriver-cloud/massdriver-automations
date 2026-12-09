---
templating: mustache
---
# Drift Checks

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/drift/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Alerts go to:** {{#params.config.slack.channel}}`#{{params.config.slack.channel}}`{{/params.config.slack.channel}}{{^params.config.slack.channel}}the logs only{{/params.config.slack.channel}}
- **Checks:**
{{#params.config.checks}}
  - {{name}}: `{{schedule}}`{{#timezone}} {{timezone}}{{/timezone}}, {{#mode}}`{{mode}}`{{/mode}}{{^mode}}`detect`{{/mode}}
{{/params.config.checks}}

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

## Run a check now

Needs the **Run token** secret. Use the check's name:

```bash
curl -X POST -H "Authorization: Bearer $DRIFT_RUN_TOKEN" "$URL/drift/run?check=<check name>"
```

`202` means it started. `404` means no check has that name.

## A result says unknown or failed

- **unknown:** the logs matched fewer patterns than the bundle has steps, for example a Helm step. Output-only changes also give `unknown`.
- **failed:** the plan failed or was aborted, or no event came back within 6 hours. Open the plan's deployment in Massdriver for the reason.

Drift is never fixed on an unknown or failed result.

## Drift was found but not fixed

- **Mode `detect`:** alerts only.
- **Mode `propose`:** a person must approve the proposal in Massdriver.
- **Mode `resolve` with separation of duty:** the service account can't approve its own rollback. Approve it in Massdriver.
- **The bundle version or a dependency changed since the last deploy:** the plan shows those changes too, so the instance is not fixed automatically.
- **The instance had a deployment pending, approved or running:** it was skipped. It is checked again on the next run.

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
