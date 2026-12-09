---
templating: mustache
---
# Rollback on Failure

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/rollback-on-failure/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Policy attribute:** `{{#params.config.attribute.key}}{{params.config.attribute.key}}{{/params.config.attribute.key}}{{^params.config.attribute.key}}autorollback{{/params.config.attribute.key}}` = `manual`, `propose`, or `auto`
- **Guard allows deletes and replacements:** {{#params.config.guard.allow_replace}}yes, on every instance{{/params.config.guard.allow_replace}}{{^params.config.guard.allow_replace}}no{{#params.config.guard.allow_replace_attribute}}, except on instances with `{{params.config.guard.allow_replace_attribute}}=true`{{/params.config.guard.allow_replace_attribute}}{{/params.config.guard.allow_replace}}
- **Posts to:** {{#params.config.slack.channel}}`#{{params.config.slack.channel}}`{{/params.config.slack.channel}}{{^params.config.slack.channel}}no Slack channel{{/params.config.slack.channel}}

> **Note:** `{{#params.config.attribute.key}}{{params.config.attribute.key}}{{/params.config.attribute.key}}{{^params.config.attribute.key}}autorollback{{/params.config.attribute.key}}` is a custom attribute you create in your organization. Massdriver doesn't define it; this automation reads it. The key is the **Policy attribute** setting.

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

## A failed deploy wasn't rolled back

- **Not opted in:** the instance's component needs the policy attribute set to `manual`, `propose`, or `auto`. Any other value, such as `true`, does nothing. The attribute must be a component custom attribute first.
- **The policy is `manual` or `propose`:** that is the policy working. `manual` only posts a link; `propose` waits for a person.
- **The failed deploy was itself a rollback:** that needs a person. A notice is posted and nothing else happens.
- **Another deployment was pending, approved or running**, or a newer provision already completed.
- **No completed provision:** there is nothing to go back to.
- **A Massdriver API error:** Massdriver sends the event again, and the retry uses the earlier proposal.

## The rollback waits for approval

The notice in Slack, and the **Rollback** result on the failed deployment, say why. Approve the proposal in Massdriver after you read the reason.

- **The plan deletes or replaces resources:** the notice lists them. Check that losing them is fine, then approve. To let `auto` approve these, turn on **Allow deletes and replacements**, or set the allow attribute to `true` on the instance.
- **The bundle version or a dependency changed:** Massdriver plans with the instance's current version and dependencies, so the plan can't show what the rollback does. The automation doesn't plan it.
- **The plan failed, was aborted, or has no OpenTofu plan summary** (a Helm bundle, for example): open the plan deployment in the History tab.
- **Separation of duty:** the service account can't approve its own proposal. A person approves it.
- **The plan's logs could not be read:** the automation retries for 15 minutes after the plan ends, then leaves the proposal.

## The rollback plan never finished

`auto` waits for the plan deployment's completed, failed or aborted event. Look for `rollback plan started` in the logs, and find the plan deployment in the instance's History tab. If the event was dropped, approve or reject the proposal yourself.

## After a rollback

The instance is pinned to the old bundle version, with the old params saved. Data and changes made outside Massdriver are not rolled back. The rollback plans again when it runs, so it can differ from the guard's plan if the cloud changed in between. To move forward, set the instance's version and params and deploy.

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
