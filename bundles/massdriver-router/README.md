# massdriver-router

Runs [router](../../automations/router) on a Kubernetes cluster. Runs HTTP requests, commands, and Massdriver API calls for the events that match its routes. The event destination sends the event types of every route. The `ROUTER_ENV` secret is a JSON object of extra environment variables, for `env.NAME` in jq or `{{ env "NAME" }}` in Go templates.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run router`, serves it under `/router/` of **Ingress > Host**, and creates a Massdriver event destination to `https://<host>/router/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Amazon ECS is [massdriver-router-ecs](../massdriver-router-ecs), and on Google Cloud Run [massdriver-router-cloudrun](../massdriver-router-cloudrun). See [Kubernetes](../README.md#kubernetes) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `ROUTER_ENV` | A JSON object of environment variables for routes, such as `{"PAGERDUTY_ROUTING_KEY": "..."}`. |
