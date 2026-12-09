---
templating: mustache
---
# Proposal ChatOps

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/proposal-chatops/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Posts to:** {{#params.config.slack.channel}}`#{{params.config.slack.channel}}`{{/params.config.slack.channel}}{{^params.config.slack.channel}}no channel set{{/params.config.slack.channel}}{{#params.config.slack.channel_attribute}}, or the channel in the `{{params.config.slack.channel_attribute}}` attribute{{/params.config.slack.channel_attribute}}
- **Who can approve:** {{#params.config.slack.allowed_users}}`{{.}}` {{/params.config.slack.allowed_users}}{{^params.config.slack.allowed_users}}anyone in the channel{{/params.config.slack.allowed_users}}
- **Slack interactions:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/proposal-chatops/slack/interactions

> **Note:** A channel attribute, such as `slack_channel`, is a custom attribute you create in your organization. Massdriver doesn't define it; this automation reads it.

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

## Nothing posts to Slack

- It needs the **Slack bot token** secret. A webhook can't update a message or take a click. Deploy after you set it.
- Invite the bot to the channel: `/invite @<bot name>`.
- When Slack refuses a message, Massdriver sends the event again. Slack's error is in the logs.

## The buttons do nothing

- In the Slack app, the interactivity request URL must be `{{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/proposal-chatops/slack/interactions`.
- The **Slack signing secret** must be the app's signing secret. Set it and deploy.
- **The person who clicked sees an error:** usually the deployment is no longer `PROPOSED`. Only they see it.

## Who approved it

Massdriver records the service account as the approver. The Slack user is in the Slack message and in the log line `deployment decided`.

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
