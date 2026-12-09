# massdriver-bundle-scanner-cloudrun

Runs [bundle-scanner](../../automations/bundle-scanner) on Google Cloud Run. Scans each new bundle version with Trivy and Checkov, and posts the results.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run bundle-scanner`, serves it under `/bundle-scanner/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/bundle-scanner/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-bundle-scanner](../massdriver-bundle-scanner), and on Amazon ECS [massdriver-bundle-scanner-ecs](../massdriver-bundle-scanner-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `SLACK_BOT_TOKEN` | The `xoxb-` token of the Slack app. Posts go to the channels in the settings. |
| `SLACK_WEBHOOK_URL` | An incoming webhook, for a workspace without the Slack app. Every post goes to its one channel. Ignored when the bot token is set. |
