---
templating: mustache
---
# Log Results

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

## A deployment has no step, changes, or compliance widget

The automation reads the logs of each finished `PROVISION` and `PLAN` deployment and writes `md/v1/*` entries on it.

- **No deployment gets them:** the automation is down, or its event destination is gone. See **Read the logs**.
- **One deployment has none:** its logs did not match any rule, or the server refused an entry. The log line `stash write failed` names the rule, the key, and the server's reason. `logs unavailable` means the logs never arrived.

## Check a rule on a saved log

```bash
mass deployment logs <deployment-id> > deploy.log
docker run --rm -i -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  {{params.image.repository}}:{{params.image.tag}} test log-results -action PROVISION < deploy.log
```

## Read the logs

```bash
gcloud logging read "resource.type=cloud_run_revision AND resource.labels.service_name=$SERVICE" \
  --project $PROJECT --freshness 30m --limit 100 --format='value(timestamp,severity,textPayload,jsonPayload.msg)'
```

## Errors from Massdriver

- **`does not match md/v1/...`:** a rule's value doesn't fit the widget, such as an extra field or a message longer than 280 characters. Check the rule on a saved log and deploy.
- **`forbidden` on a write:** the service account needs `stash:write` on the instance whose deployment it writes to.
- **`401` or `unauthorized`:** the service account's key is gone. Give the **service_account** resource a new key and deploy.

## The service won't start or keeps restarting

```bash
gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='yaml(status.conditions)'
```

- **`Image '...' not found`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **The log stops right after start with a config error:** an unknown key, a pattern that doesn't compile, or a value that isn't valid jq stops the automation. Fix the setting and deploy.
- **`The user-provided container failed the configured startup probe checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.

## Check that it answers

```bash
curl -s -o /dev/null -w '%{http_code}\n' $URL/healthz
```

- **`503`, or no answer:** no instance is ready. See **The service won't start or keeps restarting**.
- **`403`:** the service refuses calls without Google credentials. The bundle grants `roles/run.invoker` to `allUsers`; an organization policy that restricts domains (`iam.allowedPolicyMemberDomains`) refuses that grant.
- **No answer or a TLS error on a custom Host:** the host doesn't route to the service yet. Point its load balancer or domain mapping at the service, or empty **Host** to use the `run.app` URL.
- **`204`:** the automation is up.
