---
templating: mustache
---
# Upgrade Train

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/upgrade-train/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Posts go to:** {{#params.config.slack.channel}}`#{{params.config.slack.channel}}`{{/params.config.slack.channel}}{{^params.config.slack.channel}}the logs only{{/params.config.slack.channel}}
- **Trains:**
{{#params.config.trains}}
  - {{name}}: {{#bundles}}`{{.}}` {{/bundles}}{{#include_development}}(dev releases too){{/include_development}}
{{#stages}}
    - {{name}}: {{#mode}}`{{mode}}`{{/mode}}{{^mode}}`propose`{{/mode}}, soak {{#soak}}{{soak}}{{/soak}}{{^soak}}1h{{/soak}}
{{/stages}}
{{/params.config.trains}}

## Find the service

```bash
PROJECT={{dependencies.gcp_authentication.project_id}}
REGION={{params.region}}
SERVICE=$(gcloud run services list --project $PROJECT --region $REGION \
  --filter="metadata.labels.md-automation={{params.md_metadata.name_prefix}}" --format='value(metadata.name)')
URL={{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}$(gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='value(status.url)'){{/params.ingress.host}}
```

## Stop a train now

Needs the **Run token** secret:

```bash
curl -X POST -H "Authorization: Bearer $UPGRADE_TRAIN_TOKEN" "$URL/upgrade-train/halt?train=<train name>"
```

Add `&bundle=<bundle>` to stop one bundle only. Without the token, remove the train from **Settings** and deploy; deployments it already created keep going.

## Read the logs

```bash
gcloud logging read "resource.type=cloud_run_revision AND resource.labels.service_name=$SERVICE" \
  --project $PROJECT --freshness 30m --limit 100 --format='value(timestamp,severity,textPayload,jsonPayload.msg)'
```

Every deployment the train creates has the message `upgrade-train: <train> <bundle>@<version> stage <stage>`. Search the instance's history for it.

## A train stopped

The post and the log say why. Fix the cause, then resume at the stage where it stopped:

```bash
curl -X POST -H "Authorization: Bearer $UPGRADE_TRAIN_TOKEN" \
  "$URL/upgrade-train/run?train=<train name>&bundle=<bundle>&version=<version>"
```

- **A deployment failed, was aborted, or was rejected:** open it in Massdriver for the reason.
- **An alarm fired during the soak:** look at the instance's alarms. The run waits until you resume it.
- **An instance left the version during the soak:** someone deployed another version. Resume when it is back, or let the next release start a new run.

A newer version of the bundle replaces the stopped run, so a fix released as a new version needs no resume.

## A new version didn't start a run

- The bundle isn't in the train's **Bundles**. Names are the repository names, such as `aws-rds-mysql`.
- It is a development release and **Include development versions** is off.
- The instance isn't `PROVISIONED`, or its attributes don't match the stage.
- The instance's version constraint doesn't resolve to the new version, for example it is pinned to an exact version. The post names these instances. The train never changes a version constraint.
- The instance had a deployment pending or running for an hour. The stage leaves it out and says so.

## A prod stage is waiting

Stages in `propose` mode create a proposal for each instance. A person approves each one in Massdriver; the soak starts when all of them complete. A proposal nobody approves stops nothing and waits.

## The service won't start or keeps restarting

```bash
gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='yaml(status.conditions)'
```

- **`Image '...' not found`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **The log stops right after start with a config error:** an unknown key or a bad value in the settings stops the automation. Fix the setting and deploy.
- **`The user-provided container failed the configured startup probe checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.
- **`401` or `unauthorized` from Massdriver:** the service account's key is gone. Give the **service_account** resource a new key and deploy.

## Events don't arrive

Massdriver sends events to the event destination `{{params.md_metadata.name_prefix}}` (**Settings → Event Destinations**). It sends bundle releases and the train's own deployments only. Massdriver pauses a destination when sends fail for a day; the next deploy of this instance resumes it.

Check that the automation answers:

```bash
curl -s -o /dev/null -w '%{http_code}\n' $URL/healthz
```

- **`503`, or no answer:** no instance is ready. See **The service won't start or keeps restarting**.
- **`403`:** the service refuses calls without Google credentials. The bundle grants `roles/run.invoker` to `allUsers`; an organization policy that restricts domains (`iam.allowedPolicyMemberDomains`) refuses that grant.
- **No answer or a TLS error on a custom Host:** the host doesn't route to the service yet. Point its load balancer or domain mapping at the service, or empty **Host** to use the `run.app` URL.
- **`204`:** the automation is up. Look for the event in the logs.

## Nothing posts to Slack

- Set the **Slack bot token** secret (`SLACK_BOT_TOKEN`) and a channel, or the **Slack webhook URL** secret (`SLACK_WEBHOOK_URL`). The bot token wins when both are set. Deploy after you change a secret; the service restarts with it.
- With the bot token, invite the bot to the channel: `/invite @<bot name>`.
- Slack's error is in the logs: `not_in_channel` (invite the bot), `channel_not_found` (check the channel name), `invalid_auth` (the token was revoked).
