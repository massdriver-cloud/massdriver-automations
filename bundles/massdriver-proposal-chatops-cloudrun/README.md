# massdriver-proposal-chatops-cloudrun

Runs [proposal-chatops](../../automations/proposal-chatops) on Google Cloud Run. Posts each proposed deployment to Slack with Approve and Reject buttons. Needs the `SLACK_BOT_TOKEN` and `SLACK_SIGNING_SECRET` secrets. Set the Slack app's interactivity URL to `https://<host>/proposal-chatops/slack/interactions`.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run proposal-chatops`, serves it under `/proposal-chatops/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/proposal-chatops/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-proposal-chatops](../massdriver-proposal-chatops), and on Amazon ECS [massdriver-proposal-chatops-ecs](../massdriver-proposal-chatops-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `SLACK_BOT_TOKEN` | The `xoxb-` token of the Slack app. Posts go to the channels in the settings. |
| `SLACK_SIGNING_SECRET` | The signing secret of the Slack app, to check button clicks. |
