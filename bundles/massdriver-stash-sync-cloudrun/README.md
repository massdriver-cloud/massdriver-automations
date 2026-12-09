# massdriver-stash-sync-cloudrun

Runs [stash-sync](../../automations/stash-sync) on Google Cloud Run. Copies CloudWatch and Prometheus metrics into Massdriver stash entries on an interval, so widgets show health, usage, traffic, and banners. In simulate mode it writes changing values from a scenario, for demos. Prometheus metrics with no `prometheus.url` query the project's Cloud Monitoring in PromQL, through a Managed Prometheus frontend beside the automation. CloudWatch metrics need the `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` secrets, because Cloud Run has no AWS role.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run stash-sync`, serves it under `/stash-sync/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/stash-sync/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-stash-sync](../massdriver-stash-sync), and on Amazon ECS [massdriver-stash-sync-ecs](../massdriver-stash-sync-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `AWS_ACCESS_KEY_ID` | AWS access key ID. |
| `AWS_SECRET_ACCESS_KEY` | AWS secret access key. |
| `PROMETHEUS_TOKEN` | A bearer token for the Prometheus HTTP API, for `prometheus.token_env: PROMETHEUS_TOKEN`. |
| `PROMETHEUS_PASSWORD` | The basic auth password of `prometheus.username`, for `prometheus.password_env: PROMETHEUS_PASSWORD`. |
