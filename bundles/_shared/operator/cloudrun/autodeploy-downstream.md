---
templating: mustache
---
# Autodeploy Downstream

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Events in:** {{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}<service URL>{{/params.ingress.host}}/autodeploy-downstream/hooks/massdriver, from the event destination `{{params.md_metadata.name_prefix}}`
- **Rules:** {{^params.config.rules}}none; dependents with `autodeploy=true` deploy{{/params.config.rules}}
{{#params.config.rules}}
  - {{name}}: {{#action}}`{{action}}`{{/action}}{{^action}}`deploy`{{/action}}
{{/params.config.rules}}

> **Note:** `autodeploy` is a custom attribute you create in your organization. Massdriver doesn't define it; this automation reads it, as do any other keys in a rule's `downstream`.

## Find the service

```bash
PROJECT={{dependencies.gcp_authentication.project_id}}
REGION={{params.region}}
SERVICE=$(gcloud run services list --project $PROJECT --region $REGION \
  --filter="metadata.labels.md-automation={{params.md_metadata.name_prefix}}" --format='value(metadata.name)')
URL={{#params.ingress.host}}https://{{params.ingress.host}}{{/params.ingress.host}}{{^params.ingress.host}}$(gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='value(status.url)'){{/params.ingress.host}}
```

## Read the logs

```bash
gcloud logging read "resource.type=cloud_run_revision AND resource.labels.service_name=$SERVICE" \
  --project $PROJECT --freshness 30m --limit 100 --format='value(timestamp,severity,textPayload,jsonPayload.msg)'
```

## A downstream instance didn't deploy

When an instance finishes a provision, each instance that depends on it and is opted in deploys with its saved params.

- **Not opted in:** it needs `autodeploy=true`, or the attributes a rule's `downstream` lists. Set them on its component, environment or project.
- **Not `PROVISIONED`:** it is skipped, so the automation never creates something for the first time.
- **Not a dependent:** one of its dependencies must resolve to a resource the upstream makes, by a link, an environment default or a remote reference.
- **The rule's action is `propose`:** a person approves the deploy in Massdriver.
- **The deploy failed to start:** the automation answers Massdriver before it deploys, so a failure is only in the logs. It is not retried.

## Deploys keep cascading

Each downstream deploy that completes sends its own event, so changes move through the graph one level at a time. To stop it, remove the attribute from the instances you want left alone, or change the rule's action to `propose`.

## The service won't start or keeps restarting

```bash
gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='yaml(status.conditions)'
```

- **`Image '...' not found`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **The log stops right after start with a config error:** an unknown key or a bad value in the settings stops the automation. Fix the setting and deploy.
- **`The user-provided container failed the configured startup probe checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.
- **`401` or `unauthorized` from Massdriver:** the service account's key is gone. Give the **service_account** resource a new key and deploy.

## Events don't arrive

Massdriver sends events to the event destination `{{params.md_metadata.name_prefix}}` (**Settings → Event Destinations**). It only sends the event types this automation needs. Massdriver pauses a destination when sends fail for a day; the next deploy of this instance resumes it.

Check that the automation answers:

```bash
curl -s -o /dev/null -w '%{http_code}\n' $URL/healthz
```

- **`503`, or no answer:** no instance is ready. See **The service won't start or keeps restarting**.
- **`403`:** the service refuses calls without Google credentials. The bundle grants `roles/run.invoker` to `allUsers`; an organization policy that restricts domains (`iam.allowedPolicyMemberDomains`) refuses that grant.
- **No answer or a TLS error on a custom Host:** the host doesn't route to the service yet. Point its load balancer or domain mapping at the service, or empty **Host** to use the `run.app` URL.
- **`200`:** the automation is up. Look for the event in the logs.
