---
templating: mustache
---
# Stash Sync

- **Runs on:** Cloud Run in `{{dependencies.gcp_authentication.project_id}}`, {{params.region}}
- **Image:** `{{params.image.repository}}:{{params.image.tag}}`
- **Cloud Monitoring:** Prometheus metrics with no `prometheus.url`, or `http://localhost:9090`, query `{{dependencies.gcp_authentication.project_id}}` through the Managed Prometheus frontend beside the automation
- **AWS access:** only with the **AWS access key ID** and **AWS secret access key** secrets. Cloud Run has no AWS role.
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

## A widget went away

Every entry expires after three intervals without a write, so a widget that disappears means the automation stopped writing it.

- **Every widget is gone:** the automation is down. See **The service won't start or keeps restarting**.
- **One widget is gone:** its query failed or found no data, and the rule has no `default`. The log names the rule and the error.

## Read the logs

```bash
gcloud logging read "resource.type=cloud_run_revision AND resource.labels.service_name=$SERVICE" \
  --project $PROJECT --freshness 30m --limit 100 --format='value(timestamp,severity,textPayload,jsonPayload.msg)'
```

## A widget shows the wrong value

- **No widget on an instance:** the metric's `resource_type` doesn't match the instance's resource, or its `cloud_id` or `stash` query has no result for it. With `LOG_LEVEL=debug`, the log says why each resource is skipped. Run the query on the resource with `mass resource get <id> -o json | jq '<query>'`.
- **A Cloud Monitoring query has no data:** Google Cloud metrics take their [PromQL names](https://cloud.google.com/monitoring/promql/promql-mapping), with `.` and `/` as `_` and the domain followed by `:`, such as `run_googleapis_com:request_count{monitored_resource="cloud_run_revision"}`. Try the query in **Metrics Explorer > PromQL** of the project.
- **A CloudWatch dimension is wrong:** CloudWatch returns no data, not an error. Compare the dimensions, with the cloud ID in place of the placeholder, with the metric in the CloudWatch console. A load balancer's `LoadBalancer` dimension is the end of its ARN, such as `app/name/0123456789abcdef`.
- **The value is a few minutes old:** CloudWatch metrics lag. The automation uses the latest data point in the last three periods.
- **The log says a value does not match the schema:** the value doesn't fit the widget, for example an `md/v1/health` state longer than 64 characters. Fix the metric and deploy.

## Errors from Cloud Monitoring

- **`connection refused` on `localhost:9090`:** the frontend runs only when the settings have a Prometheus metric in `sync` mode, with no `prometheus.url` or `http://localhost:9090`. Deploy after adding the first one.
- **`403` or `PERMISSION_DENIED`:** the service's account has `roles/monitoring.viewer` on the project only while the frontend runs. Deploy again to restore it.
- **Queries time out:** Cloud Monitoring can take more than the default `10s`. Raise `prometheus.timeout`, such as to `20s`.

## Errors from CloudWatch

- **No credentials, or `AccessDenied` for `GetMetricData` or `DescribeAlarms`:** set the access key secrets, for keys that have those permissions, and `cloudwatch.region`.
- **The AWS bill grew:** CloudWatch bills `GetMetricData` for each metric, each cycle. Each metric runs once for each resource of its type. Raise `interval` or drop metrics.

## Errors from Massdriver

- **`forbidden` on a write:** the service account needs `instance:configure` on the instance, or `environment:update` on the environment, that the metric writes to, and `resource:view` on the resources of each resource type.
- **`401` or `unauthorized`:** the service account's key is gone. Give the **service_account** resource a new key and deploy.

## The service won't start or keeps restarting

```bash
gcloud run services describe $SERVICE --project $PROJECT --region $REGION --format='yaml(status.conditions)'
```

- **`Image '...' not found`:** the image tag `{{params.image.tag}}` doesn't exist. Pick a published tag and deploy.
- **`Mixing ghcr.io container images with images from other registries`:** with the frontend, the automation's image comes through the Artifact Registry repository `<service>-ghcr`, which proxies ghcr.io. An **Image > Repository** on ghcr.io is rewritten to it; an image on another registry is not, and Cloud Run refuses that mix only for ghcr.io.
- **The `prometheus` container fails its startup probe:** read its log with `AND labels.container_name=prometheus` added to the filter of **Read the logs**.
- **The log stops right after start with a config error:** an unknown key, a jq query that doesn't parse, or a metric with two sources stops the automation. Fix the setting and deploy.
- **`The user-provided container failed the configured startup probe checks`:** the automation answers `/healthz` on port 8080 once it is ready. The log says why it isn't.

## Check that it answers

The automation acts on no event; the event destination `{{params.md_metadata.name_prefix}}` sends nothing and is there for its signing secret.

```bash
curl -s -o /dev/null -w '%{http_code}\n' $URL/healthz
```

- **`503`, or no answer:** no instance is ready. See **The service won't start or keeps restarting**.
- **`403`:** the service refuses calls without Google credentials. The bundle grants `roles/run.invoker` to `allUsers`; an organization policy that restricts domains (`iam.allowedPolicyMemberDomains`) refuses that grant.
- **No answer or a TLS error on a custom Host:** the host doesn't route to the service yet. Point its load balancer or domain mapping at the service, or empty **Host** to use the `run.app` URL.
- **`204`:** the automation is up.
