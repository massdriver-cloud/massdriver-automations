# massdriver-autodeploy-downstream-cloudrun

Runs [autodeploy-downstream](../../automations/autodeploy-downstream) on Google Cloud Run. Deploys the dependents of an instance after it deploys. Each rule selects dependents by their attributes. The first rule that matches a dependent applies.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run autodeploy-downstream`, serves it under `/autodeploy-downstream/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/autodeploy-downstream/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-autodeploy-downstream](../massdriver-autodeploy-downstream), and on Amazon ECS [massdriver-autodeploy-downstream-ecs](../massdriver-autodeploy-downstream-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.
