---
templating: mustache
---
# Chaos Monkey

- **Mode:** {{#params.config.mode}}`{{params.config.mode}}`{{/params.config.mode}}{{^params.config.mode}}`propose`{{/params.config.mode}} (`plan` changes nothing; `propose` waits for a person; `deploy` changes things now)
- **Schedule:** {{#params.config.schedule}}`{{params.config.schedule}}` ({{#params.config.timezone}}{{params.config.timezone}}{{/params.config.timezone}}{{^params.config.timezone}}UTC{{/params.config.timezone}}){{/params.config.schedule}}{{^params.config.schedule}}only on request{{/params.config.schedule}}
- **Targets:** instances whose attributes match {{#params.config.match}}`{{.}}`{{/params.config.match}}
- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`

> **Note:** Keys in **Match** other than `md-` ones, such as `chaos`, are custom attributes you create in your organization. Massdriver doesn't define them; this automation reads them.

## Find the service

```bash
PROJECT={{dependencies.gcp_authentication.project_id}}
REGION={{params.region}}
SERVICE=$(gcloud run services list --project $PROJECT --region $REGION \
  --filter="metadata.labels.md-automation={{params.md_metadata.name_prefix}}" --format='value(metadata.name)')
URL={{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}$(gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='value(status.url)'){{/params.ingress.host}}
```

## Stop it now

Turn the automation off without losing its settings: set **Mode** to `plan`, or clear **Schedule**, and deploy. To stop it outright, decommission this instance; nothing else depends on it.

## What did it just do?

Every deployment it creates has a message starting with `chaos-monkey: `, naming the strategy and the params it changed. In Massdriver, open the instance it hit and read the deployment's message and plan. Its own log has each run:

```bash
gcloud logging read "resource.type=cloud_run_revision AND resource.labels.service_name=$SERVICE" \
  --project $PROJECT --freshness 2h --limit 200 --format='value(timestamp,severity,textPayload,jsonPayload.msg)'
```

## It hits something it shouldn't

Its targets come only from **Match**. Narrow it, for example to `md-environment` = `dev` plus a custom attribute such as `chaos` = `true` on the components you're willing to break, and deploy.
