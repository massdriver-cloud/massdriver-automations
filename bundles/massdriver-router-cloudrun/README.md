# massdriver-router-cloudrun

Runs [router](../../automations/router) on Google Cloud Run. Runs HTTP requests, commands, and Massdriver API calls for the events that match its routes. The event destination sends the event types of every route. The `ROUTER_ENV` secret is a JSON object of extra environment variables, for `env.NAME` in jq or `{{ env "NAME" }}` in Go templates.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run router`, serves it under `/router/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/router/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-router](../massdriver-router), and on Amazon ECS [massdriver-router-ecs](../massdriver-router-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `ROUTER_ENV` | A JSON object of environment variables for routes, such as `{"PAGERDUTY_ROUTING_KEY": "..."}`. |
