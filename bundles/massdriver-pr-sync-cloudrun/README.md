# massdriver-pr-sync-cloudrun

Runs [pr-sync](../../automations/pr-sync) on Google Cloud Run. Writes the pull requests of a project's GitHub repositories to a JSON entry in the project's stash on an interval, so a note on the project lists their review, check, and merge state. Set the `GITHUB_TOKEN` secret.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run pr-sync`, serves it under `/pr-sync/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/pr-sync/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-pr-sync](../massdriver-pr-sync), and on Amazon ECS [massdriver-pr-sync-ecs](../massdriver-pr-sync-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `GITHUB_TOKEN` | Needs `Pull requests`, `Commit statuses`, and `Contents` read, or the `repo` scope for private repositories. |
