# massdriver-autodeploy-downstream-ecs

Runs [autodeploy-downstream](../../automations/autodeploy-downstream) on Amazon ECS with Fargate. Deploys the dependents of an instance after it deploys. Each rule selects dependents by their attributes. The first rule that matches a dependent applies.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run autodeploy-downstream`, serves it under `/autodeploy-downstream/` of **Ingress > Host**, and creates a Massdriver event destination to `https://<host>/autodeploy-downstream/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-autodeploy-downstream](../massdriver-autodeploy-downstream), and on Google Cloud Run [massdriver-autodeploy-downstream-cloudrun](../massdriver-autodeploy-downstream-cloudrun). See [Amazon ECS](../README.md#amazon-ecs) for what the bundle creates and needs.
