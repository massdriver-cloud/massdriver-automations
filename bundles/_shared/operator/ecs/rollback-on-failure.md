---
templating: mustache
---
# Rollback on Failure

- **Runs on:** `{{dependencies.ecs_cluster.name}}`, {{dependencies.ecs_cluster.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** https://{{#params.ingress.host}}{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}{{#dependencies.ecs_cluster.zone}}rollback-on-failure.{{dependencies.ecs_cluster.zone.domain}}{{/dependencies.ecs_cluster.zone}}{{/params.ingress.host}}/rollback-on-failure/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Policy attribute:** `{{#params.config.attribute.key}}{{params.config.attribute.key}}{{/params.config.attribute.key}}{{^params.config.attribute.key}}autorollback{{/params.config.attribute.key}}` = `manual`, `propose`, or `auto`
- **Guard allows deletes and replacements:** {{#params.config.guard.allow_replace}}yes, on every instance{{/params.config.guard.allow_replace}}{{^params.config.guard.allow_replace}}no{{#params.config.guard.allow_replace_attribute}}, except on instances with `{{params.config.guard.allow_replace_attribute}}=true`{{/params.config.guard.allow_replace_attribute}}{{/params.config.guard.allow_replace}}
- **Posts to:** {{#params.config.slack.channel}}`#{{params.config.slack.channel}}`{{/params.config.slack.channel}}{{^params.config.slack.channel}}no Slack channel{{/params.config.slack.channel}}

> **Note:** `{{#params.config.attribute.key}}{{params.config.attribute.key}}{{/params.config.attribute.key}}{{^params.config.attribute.key}}autorollback{{/params.config.attribute.key}}` is a custom attribute you create in your organization. Massdriver doesn't define it; this automation reads it. The key is the **Policy attribute** setting.

## Read the logs

The service name is cut short to fit AWS limits, so look it up:

```bash
SVC=$(aws ecs list-services --region {{dependencies.ecs_cluster.region}} --cluster {{dependencies.ecs_cluster.name}} \
  --query "serviceArns[?ends_with(@, '-rollback-on-failure')] | [0]" --output text | awk -F/ '{print $NF}')
aws logs tail /ecs/$SVC --region {{dependencies.ecs_cluster.region}} --since 30m --follow
```

Lines from the `files` stream come from the helper that writes the settings to disk before the automation starts.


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

## The task won't start or keeps restarting

```bash
aws ecs describe-services --region {{dependencies.ecs_cluster.region}} --cluster {{dependencies.ecs_cluster.name}} --services $SVC \
  --query 'services[0].events[:10].[createdAt,message]' --output text
```

- **`CannotPullContainerError`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **The log stops right after start with a config error:** an unknown key or a bad value in the settings stops the automation. Fix the setting and deploy.
- **`Task failed ELB health checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.
- **`401` or `unauthorized` from Massdriver:** the service account's key is gone. Give the **service_account** resource a new key and deploy.

## Deploy fails: Set Ingress > Host

The cluster has no DNS zone, so there is no default host. Set **Host** to a name the cluster's HTTPS listener has a certificate for, or connect a DNS zone to the cluster.

## Events don't arrive

Massdriver sends events to the event destination `{{params.md_metadata.name_prefix}}` (**Settings → Event Destinations**). It only sends the event types this automation needs. Massdriver pauses a destination when sends fail for a day; the next deploy of this instance resumes it.

Check that the automation answers:

```bash
dig +short {{#params.ingress.host}}{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}{{#dependencies.ecs_cluster.zone}}rollback-on-failure.{{dependencies.ecs_cluster.zone.domain}}{{/dependencies.ecs_cluster.zone}}{{/params.ingress.host}}
curl -s -o /dev/null -w '%{http_code}\n' https://{{#params.ingress.host}}{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}{{#dependencies.ecs_cluster.zone}}rollback-on-failure.{{dependencies.ecs_cluster.zone.domain}}{{/dependencies.ecs_cluster.zone}}{{/params.ingress.host}}/healthz
```

- **`dig` returns nothing:** the DNS record is made only when **Create a DNS record** is on and the host is in the cluster's zone{{#dependencies.ecs_cluster.zone}} (`{{dependencies.ecs_cluster.zone.domain}}`){{/dependencies.ecs_cluster.zone}}. Otherwise point the name at the cluster's load balancer yourself.
- **TLS error:** the cluster's HTTPS listener has no certificate for the host. A host outside the cluster's zone needs its own certificate on the listener.
- **`503`:** no task is healthy. See **The task won't start or keeps restarting**.
- **`200`:** the automation is up. Look for the event in the logs.

## Nothing posts to Slack

- Set the **Slack bot token** secret (`SLACK_BOT_TOKEN`) and a channel, or the **Slack webhook URL** secret (`SLACK_WEBHOOK_URL`). The bot token wins when both are set. Deploy after you change a secret; the task restarts with it.
- With the bot token, invite the bot to the channel: `/invite @<bot name>`.
- Slack's error is in the logs: `not_in_channel` (invite the bot), `channel_not_found` (check the channel name), `invalid_auth` (the token was revoked).
