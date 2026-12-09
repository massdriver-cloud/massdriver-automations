---
templating: mustache
---
# Leaderboard

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Settings:**

```yaml
{{{params.config}}}
```

## Find the service

```bash
PROJECT={{dependencies.gcp_authentication.project_id}}
REGION={{params.region}}
SERVICE=$(gcloud run services list --project $PROJECT --region $REGION \
  --filter="metadata.labels.md-automation={{params.md_metadata.name_prefix}}" --format='value(metadata.name)')
URL={{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}$(gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='value(status.url)'){{/params.ingress.host}}
```

## An environment's leaderboard widget is empty or old

The automation writes `md/v1/leaderboard` on each environment in its routes every interval. Each write lasts three intervals, so the widget empties soon after the automation stops.

- **Every environment is empty:** the automation is down. See **Read the logs** and **Check that it answers**.
- **One environment is empty:** it isn't in any route, or the server refused the write. The log line `leaderboard write failed` names the environment and the server's reason.
- **A ranked route's list stops changing:** `github query failed` means `GITHUB_TOKEN` is missing, expired, or can't read a repository in the route. `github query truncated` means a repository had more pull requests in the window than one query reads; shorten `window`.

## Read what it wrote

```bash
mass alpha stash get <environment>.md/v1/leaderboard
```

## Read the logs

```bash
gcloud logging read "resource.type=cloud_run_revision AND resource.labels.service_name=$SERVICE" \
  --project $PROJECT --freshness 30m --limit 100 --format='value(timestamp,severity,textPayload,jsonPayload.msg)'
```

## Errors from Massdriver

- **`does not match md/v1/leaderboard`:** an entry in a `static` list doesn't fit the widget, such as a name longer than 64 characters or more than 25 players. Fix the setting and deploy.
- **`forbidden` on a write:** the service account needs `stash:write` on each environment in the routes.
- **`401` or `unauthorized`:** the service account's key is gone. Give the **service_account** resource a new key and deploy.

## The service won't start or keeps restarting

```bash
gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='yaml(status.conditions)'
```

- **`Image '...' not found`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **The log stops right after start with a config error:** an unknown key, an environment in two routes, or a route with no source stops the automation. Fix the setting and deploy.
- **`The user-provided container failed the configured startup probe checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.

## Check that it answers

```bash
curl -s -o /dev/null -w '%{http_code}\n' $URL/healthz
```

- **`503`, or no answer:** no instance is ready. See **The service won't start or keeps restarting**.
- **`403`:** the service refuses calls without Google credentials. The bundle grants `roles/run.invoker` to `allUsers`; an organization policy that restricts domains (`iam.allowedPolicyMemberDomains`) refuses that grant.
- **No answer or a TLS error on a custom Host:** the host doesn't route to the service yet. Point its load balancer or domain mapping at the service, or empty **Host** to use the `run.app` URL.
- **`204`:** the automation is up.
