<div align="center">

# massdriver-automations

**Event-driven automations for [Massdriver](https://www.massdriver.cloud).**
Deploy downstream on upstream changes, catch drift, freeze prod, approve from Slack, archive every event.

[![CI](https://github.com/massdriver-cloud/massdriver-automations/actions/workflows/ci.yml/badge.svg)](https://github.com/massdriver-cloud/massdriver-automations/actions/workflows/ci.yml)
[![Publish](https://github.com/massdriver-cloud/massdriver-automations/actions/workflows/publish.yml/badge.svg)](https://github.com/massdriver-cloud/massdriver-automations/actions/workflows/publish.yml)
[![Release](https://img.shields.io/github/v/release/massdriver-cloud/massdriver-automations?sort=semver)](https://github.com/massdriver-cloud/massdriver-automations/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/massdriver-cloud/massdriver-automations.svg)](https://pkg.go.dev/github.com/massdriver-cloud/massdriver-automations)
[![Go Report Card](https://goreportcard.com/badge/github.com/massdriver-cloud/massdriver-automations)](https://goreportcard.com/report/github.com/massdriver-cloud/massdriver-automations)
[![License](https://img.shields.io/github/license/massdriver-cloud/massdriver-automations)](LICENSE)

[Automations](#automations) ·
[Gallery](#gallery) ·
[Quick start](#quick-start) ·
[Deploy](#deploy) ·
[Write your own](#write-an-automation) ·
[Event destinations docs](https://docs.massdriver.cloud/platform-operations/event-destinations)

</div>

---

Massdriver sends an event for every change in your organization: deployments, instances, alarms, bundle versions,
groups, and more. An [event destination](https://docs.massdriver.cloud/platform-operations/event-destinations)
posts those events to an HTTP endpoint, signed with [Standard Webhooks](https://www.standardwebhooks.com).

This repository is a set of automations that receive those events and act on them. They ship as one image. One
process runs any set of them from one config file, each under its own path, and three Massdriver bundles run each
one on Kubernetes, Amazon ECS, or Google Cloud Run.

```mermaid
flowchart LR
    MD["Massdriver"] -- "signed CloudEvent" --> DEST["Event destination"]
    DEST -- "POST /<name>/hooks/massdriver" --> AUTO["Automation"]
    TIMER["Schedule or interval"] --> AUTO
    AUTO -- "GraphQL API" --> MD
    AUTO -- "alphaSetStashEntry" --> STASH["Stash on projects, environments,<br>instances, and deployments"]
    AUTO --> SLACK["Slack / Teams"]
    AUTO --> GH["GitHub"]
    AUTO --> STORE["S3 / Splunk / Datadog / disk"]
    SRC["PagerDuty / incident.io<br>CloudWatch / Prometheus"] --> AUTO
```

## Automations

| Automation | Events | Does |
|---|---|---|
| 🗄️ [audit-archiver](automations/audit-archiver) | every event | Archives every event, unchanged, in S3, Splunk, Datadog, or on disk. |
| ⛓️ [autodeploy-downstream](automations/autodeploy-downstream) | `deployment.completed` | Deploys opted-in dependents when an instance deploys. |
| 🔍 [bundle-scanner](automations/bundle-scanner) | `repo.published` | Scans each new bundle version with Trivy and Checkov. Uses the `-scanner` image tag. |
| 🐒 [chaos-monkey](automations/chaos-monkey) | none to start a run (cron `schedule` or `POST /chaos-monkey/run`); `deployment.completed`, `deployment.failed`, `deployment.aborted`, `deployment.rejected` to report outcomes | Sends random presets, merged presets, mutated params, and gibberish to the instances that match its attributes, as proposals, plans, or deployments, and posts the outcomes to Slack. |
| 💸 [cost-explorer](automations/cost-explorer) | `deployment.completed` | Serves a dashboard of instance costs that you can group, filter, and chart over time. |
| 🧭 [drift](automations/drift) | `deployment.completed`, `deployment.failed`, `deployment.aborted` | Plans instances on a schedule, alerts Slack about drift, and can re-apply the deployed or the saved configuration. |
| 🥶 [freeze-guard](automations/freeze-guard) | `group.created`, `group.updated`, `group.deleted`, and a check every minute | Adds deny policies for deployment actions to groups during change freeze windows, and removes them when the window ends or is lifted. |
| 🐙 [github-deployments](automations/github-deployments) | `deployment.started`, `deployment.completed`, `deployment.failed`, `deployment.aborted` | Shows Massdriver deployments as GitHub Deployments, and writes the deployed commit to the deployment's stash. |
| 🏆 [leaderboard](automations/leaderboard) | none (reads GitHub on an interval) | Ranks the authors of GitHub pull requests, with routes for repositories, branches, labels, paths, window, and score, and writes the top players to environment leaderboards. A static route writes a fixed list for trying it out. |
| 🧾 [log-results](automations/log-results) | `deployment.completed`, `deployment.failed` | Reads each finished deployment's logs with your rules, such as plan changes, Helm releases, and Checkov findings, and writes the results to the deployment's stash. |
| 📟 [oncall](automations/oncall) | none (reads PagerDuty or incident.io on an interval) | Writes who is on call now, by escalation level, to environment on-call cards. A static route writes a fixed list for trying it out. |
| 🗂️ [params-to-git](automations/params-to-git) | `deployment.completed` | Writes the params of each successful deployment to `params.json` in a GitHub repository, by push or pull request, and deletes the file on decommission. |
| 🔃 [pr-sync](automations/pr-sync) | none (reads GitHub on an interval) | Writes the pull requests of a project's GitHub repositories to the project's stash, so a note on the project lists their review, check, and merge state. |
| 💬 [proposal-chatops](automations/proposal-chatops) | `deployment.proposed`, `deployment.approved`, `deployment.rejected` | Approve or reject proposed deployments from Slack. |
| 📣 [release-notes](automations/release-notes) | `repo.published` | Posts new bundle versions, and the instances that can upgrade, to Slack and Teams. |
| ⏪ [rollback-on-failure](automations/rollback-on-failure) | `deployment.failed`, `deployment.completed`, `deployment.aborted` | Links, proposes, or approves a rollback to an opted-in instance's last completed deployment when a deployment fails. Before it approves, it plans the rollback, and leaves one that deletes or replaces resources for a person. |
| 🔀 [router](automations/router) | configured per route | Runs HTTP requests, commands, and Massdriver API calls for the events that match configured routes. Commands use the `-scripts` image tag. |
| 🏖️ [sandbox-on-join](automations/sandbox-on-join) | `group_membership.added`, `group_membership.removed`, `deployment.completed` | Forks a sandbox environment for each new group member, and removes it when they leave. |
| 🏅 [scorecards](automations/scorecards) | `deployment.completed`, `deployment.failed`, `deployment.aborted`, `deployment.rejected`, `alarm.*`, `alarm_state.created`, `instance.*`, `repo.published`, `group_membership.*`, `stash_entry.*` | Scores instances against scorecards of jq checks over stash results and the API, rolls the scores up to environments and projects, and writes the facts they use: delivery, reliability, freshness, pending changes, parity, and ownership. |
| ⏰ [stale-proposals](automations/stale-proposals) | none (reads the API on a schedule) | Posts a digest of proposed deployments that wait too long for approval, with Slack mentions, and can reject the oldest. |
| 📈 [stash-sync](automations/stash-sync) | none (reads metrics on an interval) | Copies CloudWatch and Prometheus metrics into stash entries, so widgets show health, usage, traffic, and banners. A simulate mode writes changing values for demos. |
| 🚦 [statuspage](automations/statuspage) | `alarm.*`, `alarm_state.created`, `deployment.started`, `deployment.completed`, `deployment.failed`, `deployment.aborted`, `instance.created`, `instance.updated`, `instance.deleted`, `instance.moved`, `instance.orphaned`, `stash_entry.*` | Serves a public status page from alarms, instances, deployments, and stash health and banners. |
| 🚂 [upgrade-train](automations/upgrade-train) | `repo.published`, `deployment.completed`, `deployment.failed`, `deployment.aborted`, `deployment.rejected` | Moves each new bundle version through stages of instances, such as dev, staging, and prod, with a soak time and an alarm check between stages. |

Each automation's README has its config, its environment variables, and the `mass event destination create`
command that sends it only the events it uses.

For a full set of configs for one company, see the [telehealth example](examples/telehealth).

## Gallery

<table>
  <tr>
    <td align="center" valign="top" width="33%">
      <a href="automations/autodeploy-downstream"><img src="automations/autodeploy-downstream/deployment-results.png" alt="Autodeploy result on a deployment" width="280"></a><br>
      <a href="automations/autodeploy-downstream"><b>autodeploy-downstream</b></a>
    </td>
    <td align="center" valign="top" width="33%">
      <a href="automations/chaos-monkey"><img src="automations/chaos-monkey/deployment.png" alt="Plan started by chaos-monkey" width="280"></a><br>
      <a href="automations/chaos-monkey"><b>chaos-monkey</b></a>
    </td>
    <td align="center" valign="top" width="33%">
      <a href="automations/cost-explorer"><img src="automations/cost-explorer/dashboard.png" alt="Costs grouped by project" width="280"></a><br>
      <a href="automations/cost-explorer"><b>cost-explorer</b></a>
    </td>
  </tr>
  <tr>
    <td align="center" valign="top" width="33%">
      <a href="automations/drift"><img src="automations/drift/instance-drift.png" alt="Drift detected on an instance" width="280"></a><br>
      <a href="automations/drift"><b>drift</b></a>
    </td>
    <td align="center" valign="top" width="33%">
      <a href="automations/freeze-guard"><img src="automations/freeze-guard/group-policies.png" alt="Deny policy during a freeze" width="280"></a><br>
      <a href="automations/freeze-guard"><b>freeze-guard</b></a>
    </td>
    <td align="center" valign="top" width="33%">
      <a href="automations/leaderboard"><img src="automations/leaderboard/environment-card.png" alt="Leaderboard card on an environment" width="280"></a><br>
      <a href="automations/leaderboard"><b>leaderboard</b></a>
    </td>
  </tr>
  <tr>
    <td align="center" valign="top" width="33%">
      <a href="automations/log-results"><img src="automations/log-results/deployment-results.png" alt="OpenTofu and Checkov results on a deployment" width="280"></a><br>
      <a href="automations/log-results"><b>log-results</b></a>
    </td>
    <td align="center" valign="top" width="33%">
      <a href="automations/oncall"><img src="automations/oncall/environment-card.png" alt="On-call card on an environment" width="280"></a><br>
      <a href="automations/oncall"><b>oncall</b></a>
    </td>
    <td align="center" valign="top" width="33%">
      <a href="automations/rollback-on-failure"><img src="automations/rollback-on-failure/rollback-deployment.png" alt="Rollback deployment" width="280"></a><br>
      <a href="automations/rollback-on-failure"><b>rollback-on-failure</b></a>
    </td>
  </tr>
  <tr>
    <td align="center" valign="top" width="33%">
      <a href="automations/scorecards"><img src="automations/scorecards/instance-scorecards.png" alt="Scorecards on an instance" width="280"></a><br>
      <a href="automations/scorecards"><b>scorecards</b></a>
    </td>
    <td align="center" valign="top" width="33%">
      <a href="automations/stash-sync"><img src="automations/stash-sync/environment-canvas.png" alt="Health, usage, traffic, and links on the canvas" width="280"></a><br>
      <a href="automations/stash-sync"><b>stash-sync</b></a>
    </td>
    <td align="center" valign="top" width="33%">
      <a href="automations/statuspage"><img src="automations/statuspage/status-page.png" alt="Public status page" width="280"></a><br>
      <a href="automations/statuspage"><b>statuspage</b></a>
    </td>
  </tr>
</table>

## Quick start

One config file holds the config of every automation to run, under its name:

```yaml
# config.yaml
autodeploy-downstream:
  rules:
    - name: dev
      downstream: {autodeploy: "true"}
rollback-on-failure:
  slack:
    channel: "#deploys"
```

> [!NOTE]
> `autodeploy` here, and keys such as `autorollback`, `chaos`, and `status_hidden` in other automations, are custom
> attributes you create in your organization. Massdriver doesn't define them; the automations read them. Use any
> keys you like and set them in each automation's config.

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -e MASSDRIVER_ORGANIZATION_ID=acme \
  -e MASSDRIVER_API_KEY=md_... \
  -e MASSDRIVER_SIGNING_SECRET_AUTODEPLOY_DOWNSTREAM=whsec_... \
  -e MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE=whsec_... \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run
```

`run` starts every automation in the config file. `run autodeploy-downstream` starts only the ones it names, and
`list` prints every automation.

Environment variables hold credentials and deployment wiring only. Everything else is in the config file, and each
automation has a commented `config.example.yaml` that is a config file for it alone. To try an automation from your
computer, see [Run locally](#run-locally).

Images are multi-arch (`linux/amd64`, `linux/arm64`), run as non-root on distroless, and carry an SBOM and a signed
build provenance attestation. See [SECURITY.md](SECURITY.md) to verify one.

## Deploy

Each automation has three Massdriver bundles: `massdriver-<automation>` for Kubernetes,
`massdriver-<automation>-ecs` for Amazon ECS with Fargate, and `massdriver-<automation>-cloudrun` for Google Cloud
Run. Each one runs the automation and creates the event destination that sends it only the events it uses. The status
page and the cost dashboard also produce a `website` resource with the URL to open. See [bundles](bundles) for the list and what each platform needs.

The bundles depend on and produce these resource types. Publish the ones your bundles use to your organization
before you publish a bundle:

| Type | Used by | Where it comes from |
|---|---|---|
| `massdriver-service-account` | every bundle | Official, in [massdriver-resource-types](https://github.com/massdriver-cloud/massdriver-resource-types) |
| `massdriver-kubernetes-cluster` | Kubernetes bundles | Official, in [massdriver-resource-types](https://github.com/massdriver-cloud/massdriver-resource-types) |
| `aws-iam-role` | `-ecs` bundles | The AWS credential type in [massdriver-catalog](https://github.com/massdriver-cloud/massdriver-catalog/tree/main/platforms/aws), or your own |
| `aws-ecs-cluster` | `-ecs` bundles | Example in this repo: [examples/resource-types/aws-ecs-cluster](examples/resource-types/aws-ecs-cluster) |
| `gcp-service-account` | `-cloudrun` bundles | The GCP credential type in [massdriver-catalog](https://github.com/massdriver-cloud/massdriver-catalog/tree/main/platforms/gcp), or your own |
| `website` | statuspage and cost-explorer bundles | Example in this repo: [examples/resource-types/website](examples/resource-types/website) |

The official types:

```bash
git clone https://github.com/massdriver-cloud/massdriver-resource-types.git
cd massdriver-resource-types
for type in massdriver-service-account massdriver-kubernetes-cluster; do
  mass resource-type create "$type"
  mass resource-type publish "$type"
done
```

The examples are not official Massdriver types. Use them as they are, or change them to match how your
organization runs things and change the bundles to match:

```bash
for type in website aws-ecs-cluster; do
  mass resource-type create "$type"
  mass resource-type publish "examples/resource-types/$type"
done
```

Then build and publish a bundle:

```bash
cd bundles/massdriver-drift
mass bundle build
mass bundle publish
```

## Common settings

| Variable | Default | |
|---|---|---|
| `MASSDRIVER_SIGNING_SECRET_<NAME>` | | Required for each automation that runs. The `whsec_` signing secret of its event destination. `<NAME>` is the automation's name in upper case with underscores, such as `MASSDRIVER_SIGNING_SECRET_STASH_SYNC`. Its `signing_secret_env` setting names another variable. |
| `MASSDRIVER_ORGANIZATION_ID` | | Your organization's identifier. Required by automations that call the API. |
| `MASSDRIVER_API_KEY` | | An `md_` access token of a service account. Required by automations that call the API. |
| `MASSDRIVER_URL` | `https://api.massdriver.cloud` | The URL of your Massdriver installation. |
| `CONFIG_FILE` | `/etc/massdriver-automations/config.yaml` | The config file. |
| `PORT` | `8080` | |
| `LOG_FORMAT` | `auto` | `auto`, `json`, or `text`. `auto` writes colored text when stderr is a terminal and JSON otherwise, such as in a container or a pipe. `text` always writes colored text. Set `NO_COLOR` to any value to turn off the colors (see [no-color.org](https://no-color.org)). |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`. |

`MASSDRIVER_API_KEY`, `MASSDRIVER_ORGANIZATION_ID`, `MASSDRIVER_URL`, and the Slack variables are shared by every
automation in the process.

### Routes

One server on `PORT` serves every automation under its name. Each automation receives events on
`POST /<name>/hooks/massdriver`, such as `/statuspage/hooks/massdriver`, and serves its other routes under
`/<name>/`, such as the status page at `/statuspage/` and `POST /drift/run`. `GET /healthz` answers `204` for the
process once every automation has started.

### Config file

The config file is YAML. Each top-level key is the name of an automation, and its value is that automation's
config. The process reads the file once, at start. A top-level key that is not an automation, a key that the
automation does not know, a value of the wrong type, or a value that does not validate stops the process with one
`invalid config` log record, which names the file, the automation, the line or the key, and the problem, never the
value. An automation whose config needs no setting runs with an empty section, such as `rollback-on-failure:`.

Besides its own settings, each automation's section takes `signing_secret_env`, the environment variable that holds
the signing secret of its event destination:

```yaml
stash-sync:
  signing_secret_env: STASH_SYNC_WHSEC   # default: MASSDRIVER_SIGNING_SECRET_STASH_SYNC
  interval: 1m
```

### Failures

An automation that fails to start, from its config or a missing variable, stops the process with a `start failed`
or `invalid config` record that names it; the others do not start either. After start, an automation's errors are
its own: a failed event answers `500` to its destination only, a panic in a request answers `500` and is logged, and
the loops of interval-based automations log a failed cycle and try again on the next one. A panic outside a request
stops the process, and the platform restarts it with every automation.

A setting that needs a credential names the environment variable that holds it, such as `token_env:
GITHUB_TOKEN`. A config file never holds a credential.

### Logs

Each log record is one line on stderr. Every record has `time`, `level`, `msg`, and `version`, and every record of
an automation's work has `automation`. Records about an event also have `event_id` and `event_type`. Each request writes one `request` record; health checks
write theirs at `debug`.

```json
{"time":"2026-11-25T22:05:42.539271Z","level":"INFO","msg":"request","version":"v1.4.0","automation":"router","method":"POST","path":"/router/hooks/massdriver","status":204,"duration_ms":10.42,"bytes":0,"event_id":"evt-local-1","event_type":"deployment.completed"}
```

The same record as text. In color, the level and the `status` value are green, and the time and the keys are dim:

```text
22:05:42.539 INF request version=v1.4.0 automation=router method=POST path=/router/hooks/massdriver status=204 duration_ms=10.42 bytes=0 event_id=evt-local-1 event_type=deployment.completed
```

### Tracing

Every automation can send [OpenTelemetry](https://opentelemetry.io) traces to an OTLP endpoint. Tracing is off until
`OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` is set.

| Variable | Default | |
|---|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | | The base URL of an OTLP collector, such as `http://otel-collector:4318`. Spans go to `<endpoint>/v1/traces`. |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | | The full URL for spans, in place of the base URL. |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `http/protobuf` | `http/protobuf` or `grpc`. With `grpc`, the endpoint is the collector's gRPC port, such as `http://otel-collector:4317`. |
| `OTEL_EXPORTER_OTLP_HEADERS` | | Headers for the collector, such as `authorization=Bearer abc123`. |
| `OTEL_SERVICE_NAME` | `massdriver-automations` | |
| `OTEL_RESOURCE_ATTRIBUTES` | | More resource attributes, such as `deployment.environment.name=prod`. |

The other standard `OTEL_*` variables of the OTLP exporter, the batch span processor, and the sampler also apply.
`OTEL_SDK_DISABLED=true` or `OTEL_TRACES_EXPORTER=none` turns tracing off. Each span has the resource attributes
`service.name` and `service.version`.

The traces have these spans:

- One server span for each request, such as `POST /router/hooks/massdriver` or `GET /statuspage/`, with
  `automation`, `http.request.method`, `http.route`, and `http.response.status_code`. `/healthz` has none. The span of an event also has
  `cloudevents.event_id`, `cloudevents.event_type`, and `cloudevents.event_subject`. A handler error marks the span
  as failed.
- One client span for each outgoing HTTP request: to the Massdriver API, Slack, GitHub, Splunk, Datadog, Teams, and
  the `http` steps of router. A Massdriver API call is named for its operation, such as `graphql Groups`, and a
  Slack Web API call for its method, such as `slack chat.postMessage`. Other calls are named `<method> <host>`.
  `url.full` is the scheme and host only, and spans never hold variables, bodies, or headers.

The span of an event continues the trace in the event's `traceparent` and `tracestate` attributes (the
[CloudEvents distributed tracing extension](https://github.com/cloudevents/spec/blob/main/cloudevents/extensions/distributed-tracing.md)),
then in a `traceparent` header, and otherwise starts a trace. Massdriver sends both, so an automation's spans join
the trace of the work that caused the event. Each outgoing request sends a `traceparent` header. The Massdriver API
does not join that trace: it starts its own trace with a link to the calling span. Work that an automation starts after it responds, from `context.WithoutCancel(ctx)`, stays in
the trace of its event.

While a span is active, log records also have `trace_id` and `span_id`.

## Slack

Create one Slack app for all of the automations:

1. Create a Slack app from scratch at [api.slack.com/apps](https://api.slack.com/apps).
2. Under **OAuth & Permissions**, add the bot scopes `chat:write` and `chat:write.public`. Without
   `chat:write.public`, invite the app to each channel that it posts to.
3. For proposal-chatops, under **Interactivity & Shortcuts**, turn on interactivity and set the request URL to
   `https://<host>/proposal-chatops/slack/interactions`.
4. Install the app in your workspace. Set the bot token (`xoxb-...`) as `SLACK_BOT_TOKEN` and the signing secret
   from **Basic Information** as `SLACK_SIGNING_SECRET`, for every automation that posts.

Each automation posts to the channel in its config, `slack.channel`, and some accept a channel for each check,
window, or instance. A channel is a name, such as `#infra`, or a channel ID. Without a channel, an automation
does not post to Slack. drift and rollback-on-failure reply in the thread of an alert with its outcome.

| Automation | Posts | Channel settings |
|---|---|---|
| bundle-scanner | Scan results | `slack.channel` |
| chaos-monkey | What each run sent, and how each of its deployments ended | `slack.channel` |
| drift | Drift alerts, the outcome of each resolution in the alert's thread, and run totals | `slack.channel`, `checks[].slack.channel` |
| freeze-guard | Window starts, ends, and lifts | `slack.channel`, `windows[].slack.channel` |
| proposal-chatops | Proposals with Approve and Reject buttons | `slack.channel`, `slack.channel_attribute` |
| stale-proposals | A digest of proposals that wait too long, and the ones it rejected | `slack.channel` |
| release-notes | New bundle versions | `slack.channel` |
| rollback-on-failure | Rollback notices, and the result of each rollback in the notice's thread | `slack.channel` |
| upgrade-train | Each stage start, soak, and stop, and the end of each run | `slack.channel`, `trains[].slack.channel` |

### Webhook

For a workspace without the app, set `SLACK_WEBHOOK_URL` to an
[incoming webhook](https://api.slack.com/messaging/webhooks). Every message goes to the webhook's one channel, and
the channels in the config do nothing; an automation logs one `slack channels ignored` warning at start when its
config names any. A webhook cannot reply in a thread, so a reply is a message of its own. proposal-chatops needs the
app: a webhook cannot update a message or receive a click. When both are set, the bot token is used.

Errors and logs never hold the bot token or the webhook URL.

## Run locally

Run automations on your computer, and give Massdriver a public URL with a tunnel.

### 1. Start the automation

From a clone of this repository:

```bash
export MASSDRIVER_ORGANIZATION_ID=acme
export MASSDRIVER_API_KEY=md_...
export MASSDRIVER_SIGNING_SECRET_AUTODEPLOY_DOWNSTREAM=whsec_...   # set after step 3; any whsec_ value works until then
export CONFIG_FILE=automations/autodeploy-downstream/config.example.yaml
go run ./cmd/massdriver-automations run
```

Or with Docker:

```bash
docker run --rm -p 8080:8080 \
  -v "$PWD/automations/autodeploy-downstream/config.example.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -e MASSDRIVER_ORGANIZATION_ID -e MASSDRIVER_API_KEY -e MASSDRIVER_SIGNING_SECRET_AUTODEPLOY_DOWNSTREAM \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run
```

To run more automations, put their sections in one file. The process listens on port 8080. Set `PORT` to change
it.

### 2. Open a tunnel

Each of these prints a public `https://` URL that forwards to port 8080.

<details>
<summary><b>ngrok</b></summary>

Install [ngrok](https://ngrok.com/download) and add your auth token.

```bash
ngrok http 8080
```

The `Forwarding` line shows the URL. The inspector at `http://localhost:4040` shows each request and response, and
can replay a request.

</details>

<details>
<summary><b>Cloudflare Tunnel</b></summary>

Install
[`cloudflared`](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/). A quick
tunnel needs no account.

```bash
cloudflared tunnel --url http://localhost:8080
```

The output shows a `https://<words>.trycloudflare.com` URL.

</details>

<details>
<summary><b>localhost.run</b></summary>

No install; it uses SSH.

```bash
ssh -R 80:localhost:8080 nokey@localhost.run
```

</details>

<details>
<summary><b>Tailscale Funnel</b></summary>

On a machine in your tailnet with Funnel turned on:

```bash
tailscale funnel 8080
```

</details>

These URLs change each time the tunnel starts, unless you have a fixed domain.

### 3. Create the event destination

Use the command in the automation's README, with the tunnel URL and the automation's `/<name>/hooks/massdriver`
path:

```bash
mass event destination create \
  --name autodeploy-downstream-local \
  --url https://<tunnel-host>/autodeploy-downstream/hooks/massdriver \
  --event-type deployment.completed \
  --condition '.data.metadata.deployment_action == "PROVISION"'
```

Copy the signing secret from the destination's **Overview** tab into
`MASSDRIVER_SIGNING_SECRET_AUTODEPLOY_DOWNSTREAM`, and restart the process. Click **Send test event** on the destination: the automation answers `204` to the
`event_destination.tested` event, which shows that the URL and the secret work.

When the tunnel URL changes, update the destination:

```bash
mass event destination update <id> --url https://<new-tunnel-host>/autodeploy-downstream/hooks/massdriver
```

Events that arrived while the tunnel was down wait as failed deliveries. Send them again with
`mass event destination redeliver <id>`.

### Send an event without Massdriver

`scripts/send-event.sh` signs a CloudEvent file the way Massdriver does and posts it. It needs `jq`, `openssl`,
`xxd`, and `curl`.

```bash
cat > event.json <<'JSON'
{"specversion":"1.0","id":"4b0b5a8e-0f6c-4a53-9d0c-5a1f4ad5c1c2","type":"deployment.completed",
 "subject":"mri:acme:api:prod:database","time":"2026-11-24T05:54:03Z",
 "data":{"entity":{"id":"b9dc3d18-19fc-429c-8d36-6753615fe17c","action":"PROVISION"},
         "attributes":{"md-instance":"api-prod-database"},
         "metadata":{"deployment_action":"PROVISION"}}}
JSON
MASSDRIVER_SIGNING_SECRET=whsec_... scripts/send-event.sh event.json http://localhost:8080/autodeploy-downstream/hooks/massdriver
```

It prints the status code. Each automation drops an event id it has already handled, so change `id` to send the
same event again. To copy real events, run `mass event destination preview --event-type <type> -o json`.

## Write an automation

An automation is a Go package that implements one method:

```go
type Automation interface {
	Handle(ctx context.Context, ev automation.Event) error
}
```

- `pkg/automation` verifies the signature, drops repeated event ids, and calls `Handle`. Return an error to
  respond `500`, so Massdriver sends the event again. Massdriver waits 10 seconds for a response, so start long
  work in a goroutine.
- Implement `Routes(mux *http.ServeMux)` to serve more routes, such as a callback from Slack or a web page. The
  runner serves them under `/<name>/`, so register `/run`, not `/<name>/run`, and link pages with relative URLs.
- `Definition.New` gets a context and the automation's section of the config file. Decode it with
  `section.Decode(&cfg)`, which refuses unknown keys. Give the config a `Validate() error` method to check it and
  fill its defaults. Start background loops from the context: it carries a logger with the automation's name, and
  ends at shutdown. Read only credentials and deployment wiring from the environment.
- Call other services with `automation.HTTPClient(timeout)`, so the calls are in the event's trace.
- `pkg/slack` posts to Slack with the bot token or the webhook. Give the config a `slack` section of type
  `slack.Config`.
- `pkg/massdriver` calls the V2 GraphQL API. Put each operation in a `.graphql` file under `queries/` and load it
  with `//go:embed`.
- Export a `Definition` and add it to [`automations/registry.go`](automations/registry.go). Set its `Test` to give
  the automation a `massdriver-automations test <name>` command that checks a config against local input.
- Test with `automation.Handler` and `automation.SignRequest`, against `httptest` fakes of the APIs you call.

[`autodeploy-downstream`](automations/autodeploy-downstream) is a short, complete example.

`pkg/automation`, `pkg/massdriver`, and `pkg/slack` are importable, so you can also build automations in your own repository.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Report security problems privately, as [SECURITY.md](SECURITY.md) says.

## License

[Apache License 2.0](LICENSE)
