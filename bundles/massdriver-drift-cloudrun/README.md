# massdriver-drift-cloudrun

Runs [drift](../../automations/drift) on Google Cloud Run. Plans the instances of each check on a schedule, and alerts Slack when the cloud no longer matches the last deployment. Set the `DRIFT_RUN_TOKEN` secret to start checks with `POST https://<host>/drift/run?check=<name>`.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run drift`, serves it under `/drift/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/drift/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-drift](../massdriver-drift), and on Amazon ECS [massdriver-drift-ecs](../massdriver-drift-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `SLACK_BOT_TOKEN` | The `xoxb-` token of the Slack app. Posts go to the channels in the settings. |
| `SLACK_WEBHOOK_URL` | An incoming webhook, for a workspace without the Slack app. Every post goes to its one channel. Ignored when the bot token is set. |
| `DRIFT_RUN_TOKEN` | Callers of `POST /drift/run` send it as `Authorization: Bearer <token>`. |
