# massdriver-oncall-cloudrun

Runs [oncall](../../automations/oncall) on Google Cloud Run. Writes who is on call now, from PagerDuty or incident.io, to the on-call widget of environments on an interval. A route can also write a fixed list, to try the widget. Set the `PAGERDUTY_TOKEN` or `INCIDENT_IO_API_KEY` secret for the provider that routes use.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run oncall`, serves it under `/oncall/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/oncall/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-oncall](../massdriver-oncall), and on Amazon ECS [massdriver-oncall-ecs](../massdriver-oncall-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `PAGERDUTY_TOKEN` | A read-only PagerDuty REST API key. |
| `INCIDENT_IO_API_KEY` | Needs `schedules.view` and `escalation_paths.view`. |
