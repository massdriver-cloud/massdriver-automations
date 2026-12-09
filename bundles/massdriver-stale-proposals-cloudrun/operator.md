---
templating: mustache
---
# Stale Proposals

- **Schedule:** {{#params.config.schedule}}`{{params.config.schedule}}` ({{#params.config.timezone}}{{params.config.timezone}}{{/params.config.timezone}}{{^params.config.timezone}}UTC{{/params.config.timezone}}){{/params.config.schedule}}{{^params.config.schedule}}only on request{{/params.config.schedule}}
- **Reminds after:** {{#params.config.remind_after}}{{params.config.remind_after}}{{/params.config.remind_after}}{{^params.config.remind_after}}24h{{/params.config.remind_after}}
- **Rejects after:** {{#params.config.reject_after}}{{params.config.reject_after}}{{#params.config.dry_run}} (dry run: lists only){{/params.config.dry_run}}{{/params.config.reject_after}}{{^params.config.reject_after}}never{{/params.config.reject_after}}
- **Digest goes to:** {{#params.config.slack.channel}}`#{{params.config.slack.channel}}`{{/params.config.slack.channel}}{{^params.config.slack.channel}}the logs only{{/params.config.slack.channel}}
- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`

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

Without a Slack channel or webhook, the digest is in this log.

## Send the digest now

Needs the **Run token** secret:

```bash
curl -X POST -H "Authorization: Bearer $STALE_PROPOSALS_RUN_TOKEN" "$URL/stale-proposals/run"
```

`202` means it started. A run with no stale proposals posts nothing.

## It rejected a proposal it shouldn't have

Turn on **Dry run**, or clear **Reject after**, and deploy. A rejected proposal can't be brought back; propose the deployment again from the instance in Massdriver.

## A proposal is missing from the digest

- It hasn't waited longer than **Remind after** yet. Its age counts from when it was proposed.
- Its instance doesn't match **Match**, or matches every attribute in **Exclude**.
- The service account can't see the project. It needs `project:view` there.

## A proposal wasn't rejected

The digest lists it with the reason. Usually it was approved after the run started, or the service account lacks `instance:deploy` on the instance.

## The service won't start or keeps restarting

```bash
gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='yaml(status.conditions)'
```

- **`Image '...' not found`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **The log stops right after start with a config error:** an unknown key or a bad value in the settings stops the automation. Fix the setting and deploy.
- **`The user-provided container failed the configured startup probe checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.
- **`401` or `unauthorized` from Massdriver:** the service account's key is gone. Give the **service_account** resource a new key and deploy.

## The run endpoint doesn't answer

The automation acts on no event; the event destination `{{params.md_metadata.name_prefix}}` sends nothing and is there for its signing secret.

```bash
curl -s -o /dev/null -w '%{http_code}\n' $URL/healthz
```

- **`503`, or no answer:** no instance is ready. See **The service won't start or keeps restarting**.
- **`403`:** the service refuses calls without Google credentials. The bundle grants `roles/run.invoker` to `allUsers`; an organization policy that restricts domains (`iam.allowedPolicyMemberDomains`) refuses that grant.
- **No answer or a TLS error on a custom Host:** the host doesn't route to the service yet. Point its load balancer or domain mapping at the service, or empty **Host** to use the `run.app` URL.

## Nothing posts to Slack

- Set the **Slack bot token** secret (`SLACK_BOT_TOKEN`) and a channel, or the **Slack webhook URL** secret (`SLACK_WEBHOOK_URL`). The bot token wins when both are set. Deploy after you change a secret; the service restarts with it.
- With the bot token, invite the bot to the channel: `/invite @<bot name>`. Mentions only work with the bot token.
- Slack's error is in the logs: `not_in_channel` (invite the bot), `channel_not_found` (check the channel name), `invalid_auth` (the token was revoked).
