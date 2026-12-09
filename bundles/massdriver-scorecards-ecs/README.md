# massdriver-scorecards-ecs

Runs [scorecards](../../automations/scorecards) on Amazon ECS with Fargate. Scores instances against scorecards of jq checks over stash results and the API, rolls the scores up to environments and projects, and writes the facts they use: delivery, reliability, freshness, pending changes, parity, and ownership.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run scorecards`, serves it under `/scorecards/` of **Ingress > Host**, and creates a Massdriver event destination to `https://<host>/scorecards/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-scorecards](../massdriver-scorecards), and on Google Cloud Run [massdriver-scorecards-cloudrun](../massdriver-scorecards-cloudrun). See [Amazon ECS](../README.md#amazon-ecs) for what the bundle creates and needs.
