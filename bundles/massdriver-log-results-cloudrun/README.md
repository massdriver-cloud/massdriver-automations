# massdriver-log-results-cloudrun

Runs [log-results](../../automations/log-results) on Google Cloud Run. Reads the logs of each finished deployment with the rules in its settings, and writes what they find, such as plan changes, Helm releases, and Checkov findings, to the deployment's stash as Deployment metadata.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run log-results`, serves it under `/log-results/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/log-results/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-log-results](../massdriver-log-results), and on Amazon ECS [massdriver-log-results-ecs](../massdriver-log-results-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.
