# drift

On a schedule, plan every provisioned instance that matches a set of attributes. Read each plan's logs for
changes. Alert Slack about drift. Optionally remove the drift by re-applying the configuration that is
deployed.

![Care Sessions in Tendwell development: drift detected, one change found by the drift plan, checked 17 hours ago](instance-drift.png)

![Results of the drift plan of Care Sessions: two changes](deployment-results.png)

## How it works

```mermaid
flowchart TD
  T["checks schedule<br>or POST /drift/run"] --> Q["instances query<br>PROVISIONED, checks match"]
  Q --> I["instance query"]
  I -- "deployment in progress<br>or no completed PROVISION" --> SK["Skip"]
  I -- "latestProvision" --> P["planDeployment"]
  P --> E["deployment.completed<br>deployment.failed<br>deployment.aborted<br>action PLAN"]
  E -- "completed" --> L["DeploymentLogs query<br>read with patterns"]
  E -- "failed, aborted,<br>or no event in 6h" --> SL["Slack chat.postMessage"]
  L -- "alphaSetStashEntry" --> ST["md/v1/drift on the instance<br>md/v1/changes/drift on the plan"]
  L --> M{"drifted, mode is not detect,<br>no undeployed changes?"}
  M -- "no" --> SL
  M -- "resolve_with deployed" --> RB["rollbackDeployment<br>then approveDeployment in resolve mode"]
  M -- "resolve_with saved" --> CD["createDeployment in resolve mode<br>proposeDeployment in propose mode"]
  RB -- "thread reply" --> SL
  CD -- "thread reply" --> SL
```

| | |
|---|---|
| Events in | `deployment.completed`, `deployment.failed`, `deployment.aborted`, only for `PLAN` deployments that drift started. Checks start on their `schedule` and from `POST /drift/run`. |
| Steered by | config `checks[].match` (effective attributes), `schedule`, `mode`, `resolve_with`, `max_concurrent`, `patterns`, `notify_clean`, `summary`; event metadata `deployment_action` |
| Massdriver API | `instances`, `instance`, `DeploymentLogs` (queries); `planDeployment`, `rollbackDeployment`, `approveDeployment`, `createDeployment`, `proposeDeployment`, `alphaSetStashEntry` (mutations) |
| Other APIs | Slack `chat.postMessage`, or an incoming webhook |
| Stash read | none |
| Stash written | `md/v1/drift` on the instance; `md/v1/changes/drift` on the plan deployment (immutable). `results.prefix` replaces `md/v1`. |

## How a check runs

1. The check lists the `PROVISIONED` instances whose effective attributes match `match`.
2. For each instance, it reads the latest completed `PROVISION` deployment and calls `planDeployment` on it.
   The plan uses the params of that deployment, not the instance's saved params, so unsaved and undeployed
   edits do not show up as drift. The automation skips an instance with a deployment that is pending,
   approved, or running, and an instance with no completed `PROVISION` deployment.
3. Massdriver sends `deployment.completed`, `deployment.failed`, or `deployment.aborted` for the plan. The
   automation reads the plan's logs and gives the plan one result:

   | Result | When |
   |---|---|
   | drifted | A `drift` pattern match counts one or more changes. |
   | clean | Every step has a `clean` match, or a `drift` match with zero changes. |
   | unknown | Fewer matches than the bundle has steps, for example a Helm step. |
   | failed | The plan failed or was aborted, or no event came within 6 hours. |

4. It posts drifted, unknown, and failed results to Slack. The message has the change counts of each step,
   up to 20 lines of changed resources, and a link to the plan. Clean results are posted only with
   `notify_clean: true`.
5. For a drifted result, `mode` decides what happens next. The automation never resolves an unknown or
   failed result.

`planDeployment` plans the deployed params with the instance's **current** bundle version and dependencies.
When the instance's resolved bundle version differs from the deployed version, or a dependency changed since
the last provision, the plan also shows those changes. The alert names them, and the automation does not
resolve that instance.

## Resolve modes

| `mode` | `resolve_with: deployed` (default) | `resolve_with: saved` |
|---|---|---|
| `detect` (default) | Alert only. | Alert only. |
| `resolve` | `rollbackDeployment` on the deployment that was planned, then `approveDeployment` on the proposal. | `createDeployment` `PROVISION` with the instance's saved params. |
| `propose` | `rollbackDeployment` on the deployment that was planned. A person approves it. | `proposeDeployment` `PROVISION` with the instance's saved params. A person approves it. |

`deployed` is the default because it re-applies only what was already deployed: the params, bundle version,
and dependency snapshot of the last completed `PROVISION`. The saved params can hold edits that nobody
deployed yet, and `saved` deploys those edits along with the drift fix.

`rollbackDeployment` pins the instance to the bundle version of the deployment it re-applies. Massdriver sets
the message of a rollback to `Rollback to deployment <id> (v<version>)`. A `saved` deployment has the message
`drift: <check> resolving drift found by plan <plan id>`.

When the environment has separation of duty, the service account cannot approve its own rollback. The
proposal stays open and the alert says to approve it in Massdriver.

## Configuration

| Variable | |
|---|---|
| `MASSDRIVER_SIGNING_SECRET_DRIFT` | Required. The `whsec_` signing secret of the event destination. `signing_secret_env` in the config names another variable. |
| `MASSDRIVER_ORGANIZATION_ID` | Required. Your organization's identifier. |
| `MASSDRIVER_API_KEY` | Required. An `md_` access token of a service account. |
| `MASSDRIVER_URL` | The URL of your Massdriver installation. Default: `https://api.massdriver.cloud`. |
| `CONFIG_FILE` | The config file. Default: `/etc/massdriver-automations/config.yaml`. |
| `SLACK_BOT_TOKEN` | The bot token of the [Slack app](../../README.md#slack). Posts to the channels in the config. |
| `SLACK_WEBHOOK_URL` | An incoming webhook, when there is no Slack app. Posts every message to its one channel. |
| `DRIFT_RUN_TOKEN` | Turns on `POST /drift/run`. Callers send it as `Authorization: Bearer <token>`. |
| `STATE_DIR` | A directory for the plans in progress and the queues (`drift.json`). |

`PORT`, `LOG_FORMAT`, and `LOG_LEVEL` are in the [common settings](../../README.md#common-settings).

The config is the `drift` section of the [config file](../../README.md#config-file). [`config.example.yaml`](config.example.yaml) has every key, with comments. An unknown key stops the automation at start.

| Key | Default | |
|---|---|---|
| `slack.channel` | | The channel for alerts, with `SLACK_BOT_TOKEN`. Without a channel or a webhook, alerts go to the logs only. |
| `massdriver.app_url` | `https://app.massdriver.cloud` | The Massdriver UI, for the plan links. |
| `results.prefix` | `md/v1` | The start of the [result](#results-in-the-stash) keys. |
| `checks[].name` | | Required. Unique. |
| `checks[].schedule` | | A cron expression (5 fields, or `@daily`, `@every 6h`). Without one, the check runs only from `POST /drift/run`. |
| `checks[].timezone` | `UTC` | The timezone of `schedule`. |
| `checks[].match` | | Effective attributes, such as `md-environment: prod`. A list matches any of its values. Keys are combined with AND. Empty matches every provisioned instance. |
| `checks[].mode` | `detect` | `detect`, `resolve`, or `propose`. |
| `checks[].resolve_with` | `deployed` | `deployed` or `saved`. |
| `checks[].max_concurrent` | `5` | Plans running at once for the check. |
| `checks[].slack.channel` | `slack.channel` | The channel for this check's alerts. |
| `checks[].notify_clean` | `false` | Post clean results. |
| `checks[].summary` | `false` | Post one line of totals when a run finishes. |
| `checks[].patterns.clean` | `No changes\.` | A Go regular expression that marks a step with no changes. |
| `checks[].patterns.drift` | `Plan: \d+ to \w+(?:, \d+ to \w+)*` | A Go regular expression that marks a step with changes. Each `<n> to <verb>` in the match is counted, so `import` and `forget` count too. |
| `checks[].patterns.resource` | `(?m)^\s*# \S+.* (?:will be\|must be) .*$` | A Go regular expression for the changed resource lines in the alert. |

With `resolve` or `propose`, the alert names the drift, and a reply in its thread says what drift did about it: the deployment it created, or why it did not. With only a webhook, the reply is a message of its own.

### Run a check now

```bash
curl -X POST -H "Authorization: Bearer $DRIFT_RUN_TOKEN" "https://automations.example.com/drift/run?check=prod-nightly"
```

The response is `202`. A wrong token gets `401`. A check that does not exist gets `404`. Without
`DRIFT_RUN_TOKEN`, the route does not exist.

## Service account permissions

| Mode | Permissions on the matched instances |
|---|---|
| every mode | `project:view` on their projects, and `instance:plan` |
| `resolve`, `deployed` | `instance:propose` and `instance:deploy` |
| `resolve`, `saved` | `instance:deploy` |
| `propose` | `instance:propose` |

## Results in the stash

Entries in a deployment's stash are immutable: they record what already happened, and when Massdriver sends an event again, the first value stays.

When a plan completes, drift writes two JSON entries:

| Key | Stash | Label | Value |
|---|---|---|---|
| `md/v1/drift` | The instance | Drift | `{"status": "detected", "resources": 2, "checked_at": "2026-11-27T20:03:24Z"}`. `status` is `none`, `detected`, or `unknown`. `resources` is the sum of the counts in the plan summaries. |
| `md/v1/changes/drift` | The plan deployment | Changes | `{"tool": "drift", "add": 0, "change": 1, "destroy": 1}`, summed over the bundle's steps. Not written when the result is unknown, because some steps have no count. |

The keys become widgets once the server's widget catalog has them. Until then, the server rejects an `md/` key that is not in the catalog. Set `results.prefix` to a prefix outside `md/`, such as `results/v1`, to see each result as a metadata row with its label meanwhile. A failed write is logged at `warn` and never fails the event, so Massdriver does not send it again. A deployment entry that is already set stays, and is logged at `debug`.

The service account needs `stash:write` on the instances.

## Event destination

Requires [mass](https://docs.massdriver.cloud/reference/cli/overview) 2.6.0 or later.

```bash
mass event destination create \
  --name drift \
  --url https://automations.example.com/drift/hooks/massdriver \
  --event-type deployment.completed \
  --event-type deployment.failed \
  --event-type deployment.aborted \
  --condition '.data.metadata.deployment_action == "PLAN"'
```

The condition drops `PROVISION` and `DECOMMISSION` deployments, so Massdriver marks them `SKIPPED` and does not
send them. The automation ignores plans that it did not start.

Copy the signing secret from the destination's **Overview** tab into `MASSDRIVER_SIGNING_SECRET_DRIFT`.

## Run

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -v "$PWD/state:/state" \
  -e MASSDRIVER_ORGANIZATION_ID=acme \
  -e MASSDRIVER_API_KEY=md_... \
  -e MASSDRIVER_SIGNING_SECRET_DRIFT=whsec_... \
  -e SLACK_BOT_TOKEN=xoxb-... \
  -e DRIFT_RUN_TOKEN=... \
  -e STATE_DIR=/state \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run drift
```

The image runs as user `65532`. That user must be able to write to `STATE_DIR`.

## Limits

- The API has no structured plan summary, so the result comes from log patterns. Output-only changes and
  provisioners other than OpenTofu and Terraform give `unknown` unless you set `patterns`.
- The logs do not name their step. Matches are given step names in log order.
- Run one replica. The schedule and the plans in progress live in one process.
- Without `STATE_DIR`, a restart forgets the plans in progress and the queues. Their results are not read.
- A plan that finishes before the automation records its id is not read.
