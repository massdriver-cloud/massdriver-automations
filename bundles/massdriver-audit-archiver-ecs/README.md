# massdriver-audit-archiver-ecs

Runs [audit-archiver](../../automations/audit-archiver) on Amazon ECS with Fargate. Archives every event, unchanged, to disk, S3, Splunk, or Datadog. Every event goes to every sink that is on.

The bundle runs one replica of `ghcr.io/massdriver-cloud/massdriver-automations:<tag> run audit-archiver`, serves it under `/audit-archiver/` of **Ingress > Host**, and creates a Massdriver event destination to `https://<host>/audit-archiver/hooks/massdriver` with only the events the automation uses. **Settings** has the keys of the automation's section of the config file.

The same automation on Kubernetes is [massdriver-audit-archiver](../massdriver-audit-archiver), and on Google Cloud Run [massdriver-audit-archiver-cloudrun](../massdriver-audit-archiver-cloudrun). See [Amazon ECS](../README.md#amazon-ecs) for what the bundle creates and needs.

## Secrets

| Secret | |
|---|---|
| `AWS_ACCESS_KEY_ID` | AWS access key ID. |
| `AWS_SECRET_ACCESS_KEY` | AWS secret access key. |
| `SPLUNK_HEC_TOKEN` | Splunk HEC token. |
| `DD_API_KEY` | Datadog API key. |
