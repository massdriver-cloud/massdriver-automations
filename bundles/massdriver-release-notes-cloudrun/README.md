# massdriver-release-notes-cloudrun

Runs [release-notes](../../automations/release-notes) on Google Cloud Run. Posts each new bundle version, and the instances that can upgrade, to Slack or Microsoft Teams.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run release-notes`, serves it under `/release-notes/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/release-notes/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-release-notes](../massdriver-release-notes), and on Amazon ECS [massdriver-release-notes-ecs](../massdriver-release-notes-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `SLACK_BOT_TOKEN` | The `xoxb-` token of the Slack app. Posts go to the channels in the settings. |
| `SLACK_WEBHOOK_URL` | An incoming webhook, for a workspace without the Slack app. Every post goes to its one channel. Ignored when the bot token is set. |
| `TEAMS_WEBHOOK_URL` | A Microsoft Teams Workflows webhook, for `teams.enabled`. |
