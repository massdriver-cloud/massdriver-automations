# massdriver-rollback-on-failure-ecs

Runs [rollback-on-failure](../../automations/rollback-on-failure) on Amazon ECS with Fargate. When a deployment of an opted-in instance fails, links, proposes, or approves a rollback to its last completed deployment. The instance's custom attribute picks which.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run rollback-on-failure`, serves it under `/rollback-on-failure/` of **Ingress > Host**, and creates a Massdriver event destination to `https://<host>/rollback-on-failure/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-rollback-on-failure](../massdriver-rollback-on-failure), and on Google Cloud Run [massdriver-rollback-on-failure-cloudrun](../massdriver-rollback-on-failure-cloudrun). See [Amazon ECS](../README.md#amazon-ecs) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `SLACK_BOT_TOKEN` | The `xoxb-` token of the Slack app. Posts go to the channels in the settings. |
| `SLACK_WEBHOOK_URL` | An incoming webhook, for a workspace without the Slack app. Every post goes to its one channel. Ignored when the bot token is set. |
