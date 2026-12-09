---
templating: mustache
---
# Freeze Guard

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/freeze-guard/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Time zone:** {{#params.config.timezone}}{{params.config.timezone}}{{/params.config.timezone}}{{^params.config.timezone}}UTC{{/params.config.timezone}}
- **Windows:** {{#params.config.windows}}`{{name}}` {{/params.config.windows}}{{^params.config.windows}}none{{/params.config.windows}}
- **Exempt groups:** {{#params.config.exempt_groups}}`{{.}}` {{/params.config.exempt_groups}}{{^params.config.exempt_groups}}none{{/params.config.exempt_groups}}
- **Announces in:** {{#params.config.slack.channel}}`#{{params.config.slack.channel}}`{{/params.config.slack.channel}}{{^params.config.slack.channel}}no Slack channel{{/params.config.slack.channel}}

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

## Lift a freeze in an emergency

Needs the **Admin token** secret. Anyone with it can lift a freeze.

```bash
curl -X POST -H "Authorization: Bearer $FREEZE_ADMIN_TOKEN" \
  "$URL/freeze-guard/lift?window=<window name>"
```

- **`200`:** lifted. The deny policies are deleted. A weekly window comes back at its next start. A fixed window stays lifted until it ends.
- **`202`:** lifted, but deleting a policy failed. It retries every minute.
- **`401`:** wrong token. **`404`:** no window has that name. **`409`:** the window isn't active.

## Someone can't deploy, or can deploy when they shouldn't

During a window, each custom group that isn't exempt gets a deny policy for `instance:deploy`, `instance:decommission`, `environment:deploy` and `environment:decommission` (unless the window lists its own actions). Policies change within a minute of a window starting or ending.

- **Deny wins:** a person in an exempt group and also in a frozen group is denied. Put people who must deploy during a freeze only in exempt groups.
- **Service accounts are frozen like people.** Put a CI service account that must deploy only in an exempt group.
- **Administrators are never frozen.** Massdriver doesn't allow policies on that group.
- **Planning, proposing and editing still work.** A frozen member can't approve a proposal until the window ends.
- **A deleted policy comes back** within a minute while the window is active. To let a group deploy, make it exempt or lift the window.

## A deployment ran during a freeze

A freeze blocks new requests only. A running deployment finishes. A deployment that was already waiting (`PENDING` or `APPROVED`), and the rest of an environment deploy that had started, still run. Abort it in Massdriver to stop it.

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
