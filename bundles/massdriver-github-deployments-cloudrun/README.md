# massdriver-github-deployments-cloudrun

Runs [github-deployments](../../automations/github-deployments) on Google Cloud Run. Shows Massdriver deployments as GitHub Deployments on the repository that an instance names. Set the `GITHUB_TOKEN` secret.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run github-deployments`, serves it under `/github-deployments/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/github-deployments/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-github-deployments](../massdriver-github-deployments), and on Amazon ECS [massdriver-github-deployments-ecs](../massdriver-github-deployments-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `GITHUB_TOKEN` | Needs `Deployments` write and `Metadata` read, or the `repo_deployment` scope. |
