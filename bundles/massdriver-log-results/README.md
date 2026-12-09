# massdriver-log-results

Runs [log-results](../../automations/log-results) on a Kubernetes cluster. Reads the logs of each finished deployment with the rules in its settings, and writes what they find, such as plan changes, Helm releases, and Checkov findings, to the deployment's stash as Deployment metadata.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run log-results`, serves it under `/log-results/` of **Ingress > Host**, and creates a Massdriver event destination to `https://<host>/log-results/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Amazon ECS is [massdriver-log-results-ecs](../massdriver-log-results-ecs), and on Google Cloud Run [massdriver-log-results-cloudrun](../massdriver-log-results-cloudrun). See [Kubernetes](../README.md#kubernetes) for what the bundle creates and needs.
