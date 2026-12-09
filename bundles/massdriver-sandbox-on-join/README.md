# massdriver-sandbox-on-join

Runs [sandbox-on-join](../../automations/sandbox-on-join) on a Kubernetes cluster. Forks a template environment for each person who joins a group, and removes it when they leave.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run sandbox-on-join`, serves it under `/sandbox-on-join/` of **Ingress > Host**, and creates a Massdriver event destination to `https://<host>/sandbox-on-join/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Amazon ECS is [massdriver-sandbox-on-join-ecs](../massdriver-sandbox-on-join-ecs), and on Google Cloud Run [massdriver-sandbox-on-join-cloudrun](../massdriver-sandbox-on-join-cloudrun). See [Kubernetes](../README.md#kubernetes) for what the bundle creates and needs.
