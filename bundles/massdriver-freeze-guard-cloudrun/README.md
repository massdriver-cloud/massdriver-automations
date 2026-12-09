# massdriver-freeze-guard-cloudrun

Runs [freeze-guard](../../automations/freeze-guard) on Google Cloud Run. During each window, adds deny policies for deployments to every custom group except the exempt groups, and removes them when it ends. Set the `FREEZE_ADMIN_TOKEN` secret to lift a window early with `POST https://<host>/freeze-guard/lift?window=<name>`.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run freeze-guard`, serves it under `/freeze-guard/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/freeze-guard/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-freeze-guard](../massdriver-freeze-guard), and on Amazon ECS [massdriver-freeze-guard-ecs](../massdriver-freeze-guard-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `SLACK_BOT_TOKEN` | The `xoxb-` token of the Slack app. Posts go to the channels in the settings. |
| `SLACK_WEBHOOK_URL` | An incoming webhook, for a workspace without the Slack app. Every post goes to its one channel. Ignored when the bot token is set. |
| `FREEZE_ADMIN_TOKEN` | Callers of `POST /freeze-guard/lift` send it as `Authorization: Bearer <token>`. |
