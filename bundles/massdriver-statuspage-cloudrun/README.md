# massdriver-statuspage-cloudrun

Runs [statuspage](../../automations/statuspage) on Google Cloud Run. Serves a public status page from the alarms, instances, deployments, and stash health and banners of the environments on its pages.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run statuspage`, serves it under `/statuspage/` of the service's `run.app` URL, or of **Ingress > Host** when it is set, and creates a Massdriver event destination to `https://<host>/statuspage/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-statuspage](../massdriver-statuspage), and on Amazon ECS [massdriver-statuspage-ecs](../massdriver-statuspage-ecs). See [Google Cloud Run](../README.md#google-cloud-run) for what the bundle creates and needs.

It produces a `website` resource with the URL to open: the status page. The type is an example in [examples/resource-types/website](../../examples/resource-types/website). Publish it to your organization before you publish the bundle.
