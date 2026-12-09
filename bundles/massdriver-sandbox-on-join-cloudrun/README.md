# massdriver-sandbox-on-join-cloudrun

Runs [sandbox-on-join](../../automations/sandbox-on-join) on Google Cloud Run. Forks a template environment for each person who joins a group, and removes it when they leave.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run sandbox-on-join`, serves it under `/sandbox-on-join/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/sandbox-on-join/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-sandbox-on-join](../massdriver-sandbox-on-join), and on Amazon ECS [massdriver-sandbox-on-join-ecs](../massdriver-sandbox-on-join-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.
