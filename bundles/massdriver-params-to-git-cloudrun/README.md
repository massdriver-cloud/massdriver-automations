# massdriver-params-to-git-cloudrun

Runs [params-to-git](../../automations/params-to-git) on Google Cloud Run. Writes the params of each successful deployment to `params.json` in a GitHub repository, by push or pull request. Set the `GITHUB_TOKEN` secret.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run params-to-git`, serves it under `/params-to-git/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/params-to-git/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-params-to-git](../massdriver-params-to-git), and on Amazon ECS [massdriver-params-to-git-ecs](../massdriver-params-to-git-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `GITHUB_TOKEN` | Needs `Contents` write, and `Pull requests` write for the pull request strategy, or the `repo` scope. |
| `PARAMS_MASK_KEY` | A random key. With it, each masked param is a fingerprint of the secret, so a diff shows that it changed. |
