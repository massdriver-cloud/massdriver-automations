# massdriver-leaderboard-cloudrun

Runs [leaderboard](../../automations/leaderboard) on Google Cloud Run. Ranks the authors of GitHub pull requests and writes the top players to the leaderboard widget of environments on an interval. A route can also write a fixed list, to try the widget. Set the `GITHUB_TOKEN` secret for routes that read pull requests.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run leaderboard`, serves it under `/leaderboard/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/leaderboard/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-leaderboard](../massdriver-leaderboard), and on Amazon ECS [massdriver-leaderboard-ecs](../massdriver-leaderboard-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `GITHUB_TOKEN` | Needs `Pull requests` and `Contents` read, or the `repo` scope for private repositories. |
