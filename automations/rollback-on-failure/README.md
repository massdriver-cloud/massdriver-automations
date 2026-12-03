# rollback-on-failure

When a `PROVISION` deployment of an opted-in instance fails, help it back to its most recent `COMPLETED` `PROVISION`
deployment. The instance's `autorollback` attribute picks how much the automation does: post a link, propose the
rollback, or propose and approve it.

> [!NOTE]
> `autorollback` is a custom attribute you create in your organization. Massdriver doesn't define it; this
> automation reads it. Use any key you like and set `attribute.key` to match.

![A Visits deployment in Tendwell development that rollback-on-failure started, rolling back to deployment 43364bdbcfdb](rollback-deployment.png)

![The rollback result on that deployment, above the OpenTofu apply result](deployment-results.png)

## Policies

| `autorollback` | What happens when a deployment fails |
|---|---|
| `manual` | A notice links to the last completed deployment, where a person can roll back. Nothing else. |
| `propose` | `rollbackDeployment` proposes a new `PROVISION` deployment with the bundle version, params, and dependency connections of the completed deployment. A person approves it. |
| `auto` | The automation proposes the rollback, plans it, and approves it when the plan deletes and replaces nothing. Otherwise the rollback stays a proposal, as with `propose`. |
| anything else, or no value | Nothing. The instance has not opted in. |

The automation does nothing when:

- the failed deployment is itself a rollback. A failed rollback needs a person, so the automation posts a notice
  and stops.
- a deployment of the instance is `PENDING`, `APPROVED`, or `RUNNING`.
- the instance has no `COMPLETED` `PROVISION` deployment.
- a `PROVISION` that started after the failed one has completed.

When the environment has separation of duty turned on, the service account cannot approve its own proposal. With
`auto`, the proposal stays `PROPOSED` for a person to approve, and the notice says so.

## The destructive-change guard

A rollback can destroy things. Going back to an older version can delete a resource that the newer version added, or
replace a database whose engine version went up. Before `auto` approves a rollback, the automation checks:

1. It proposes the rollback, then runs `planDeployment` on the proposal. The plan is a `PLAN` deployment in the
   instance's history.
2. When the plan finishes, it reads the plan's logs with the `opentofu-changes` rule of
   [log-results](../log-results), the same rule that fills the changes widget.
3. If the plan deletes or replaces any resource, the rollback stays a proposal, and the notice lists each resource
   and its action. Otherwise the automation approves it.

A replacement of a type in `guard.replaceable_types` loses nothing, so it does not stop the approval. The default is
`aws_ecs_task_definition`: every image or task change replaces the task definition, and each revision is immutable,
so the old one stays registered. The rest of the plan is still checked. When the plan's resource list is cut off at
50 and some destroys cannot be matched to those replacements, the rollback stays a proposal.

The rollback stays a proposal, and the notice says why, when:

- the plan deletes or replaces a resource, other than a replacement of a type in `guard.replaceable_types`, unless
  `guard.allow_replace` is `true`, or the instance's `guard.allow_replace_attribute` attribute is `true`.
- the plan fails, is aborted, or cannot start.
- the plan's logs have no OpenTofu or Terraform plan summary, such as the logs of a Helm bundle, or cannot be read.
- the rollback changes the bundle version, or a dependency changed since the completed deployment. Massdriver plans
  a proposal with the instance's current bundle version and dependencies, not the rollback's, so the plan would not
  show what the rollback does. The automation does not plan these, and leaves the proposal at once.

> [!NOTE]
> `guard.allow_replace_attribute` names another custom attribute you create, such as `rollback_allow_replace`.
> Massdriver doesn't define it; an instance with the value `true` accepts deletes and replacements.

> [!IMPORTANT]
> The guard plans first, but Massdriver can't yet apply a saved plan. The approved rollback plans again when it
> runs, and that plan could differ if the cloud changed in between. "Apply this exact plan" is on the Massdriver
> roadmap.

- The guard adds a few minutes to automatic recovery: the time the plan takes to run.
- A failed deployment can leave partial state, such as a resource it created before it failed. The plan, and the
  rollback, start from that state, so the plan can delete what the failed deployment left behind.

## Opt in

Attribute keys must match `^[A-Za-z_][A-Za-z0-9_]{0,63}$`, and a key must be a custom attribute before you set it.
Create a component-scope custom attribute with the key `autorollback` and the values `manual`, `propose`, and
`auto`. Set **Required** to off, so that components without it stay valid. Then set the attribute on each component
to recover. The attribute applies to the instances of the component in every environment.

## Configuration

| Variable | |
|---|---|
| `MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE` | Required. The `whsec_` signing secret of the event destination. `signing_secret_env` in the config names another variable. |
| `MASSDRIVER_ORGANIZATION_ID` | Required. Your organization's identifier. |
| `MASSDRIVER_API_KEY` | Required. An `md_` access token of a service account. |
| `MASSDRIVER_URL` | The URL of your Massdriver installation. Default: `https://api.massdriver.cloud`. |
| `CONFIG_FILE` | The config file. Default: `/etc/massdriver-automations/config.yaml`. |
| `SLACK_BOT_TOKEN` | The bot token of the [Slack app](../../README.md#slack). Posts to the channels in the config. |
| `SLACK_WEBHOOK_URL` | An incoming webhook, when there is no Slack app. Posts every message to its one channel. |

`PORT`, `LOG_FORMAT`, and `LOG_LEVEL` are in the [common settings](../../README.md#common-settings).

The config is the `rollback-on-failure` section of the [config file](../../README.md#config-file). [`config.example.yaml`](config.example.yaml) has every key, with comments. An unknown key stops the automation at start.

| Key | Default | |
|---|---|---|
| `attribute.key` | `autorollback` | The custom attribute whose value is the instance's policy. |
| `guard.allow_replace` | `false` | `true` lets `auto` approve a rollback whose plan deletes or replaces resources, on every instance. |
| `guard.allow_replace_attribute` | | A custom attribute key. An instance whose value for it is `true` lets `auto` approve deletes and replacements. Empty reads no attribute. |
| `guard.replaceable_types` | `["aws_ecs_task_definition"]` | Resource types whose replacement loses nothing. `auto` approves a plan that replaces them. `[]` treats every replacement as destructive. |
| `slack.channel` | | The channel for notices, with `SLACK_BOT_TOKEN`. Without a channel or a webhook, notices go to the logs only. |
| `massdriver.app_url` | `https://app.massdriver.cloud` | The Massdriver UI, for the links in notices. |
| `results.prefix` | `md/v1` | The start of the [result](#results-in-the-stash) keys. |

With the bot token, the guard's decision and the result of each rollback, completed or failed, are replies in the
thread of its notice.

The service account needs these permissions on the opted-in instances:

- `project:view` on their projects, to read the deployment history
- `instance:propose`, for `rollbackDeployment`, with `propose` and `auto`
- `instance:plan`, for `planDeployment`, with `auto`
- `instance:deploy`, for `approveDeployment`, with `auto`

## Results in the stash

Entries in a deployment's stash are immutable: they record what already happened, and when Massdriver sends an event again, the first value stays.

| Key | Stash | Label | Value |
|---|---|---|---|
| `md/v1/step/rollback` | The failed deployment | Rollback | `{"tool": "rollback-on-failure", "action": "apply", "status": "succeeded", "finished_at": "...", "message": "Policy: auto. Outcome: approved by rollback-on-failure. Rollback <id> to deployment <id> (v1.2.3). Plan <id>: 0 to add, 1 to change, 0 to destroy."}`. The message starts with the policy and the outcome: `manual`, `proposed`, or `approved`. It ends with why a rollback waits for approval. `status` is `skipped` for `manual`. |
| `md/v1/changes/rollback` | The failed deployment | Rollback plan | With `auto`, when the plan was read: `{"tool": "opentofu", "add": 1, "change": 1, "destroy": 2, "replace": 1, "resources": [{"address": "aws_db_instance.main", "action": "replace"}]}`. `resources` lists only the deletes and replacements. |
| `md/v1/step/rollback` | The rollback deployment | Rollback | `{"tool": "rollback-on-failure", "action": "apply", "status": "succeeded", "finished_at": "...", "message": "Rolls back failed deployment <id> to deployment <id> (v1.2.3)"}`. The message says when the rollback waits for approval. |

The values fit the step and changes widgets of the server's widget catalog. Set `results.prefix` to a prefix
outside `md/`, such as `results/v1`, to see each result as a metadata row with its label instead. A failed write is
logged at `debug` and never fails the event, so Massdriver does not send it again.

The service account needs `stash:write` on the instances.

## Event destination

Requires [mass](https://docs.massdriver.cloud/reference/cli/overview) 2.6.0 or later.

```bash
mass event destination create \
  --name rollback-on-failure \
  --url https://automations.example.com/rollback-on-failure/hooks/massdriver \
  --event-type deployment.failed \
  --event-type deployment.completed \
  --event-type deployment.aborted \
  --condition '((.data.attributes["autorollback"] // "") | IN("manual", "propose", "auto")) and ((.data.metadata.deployment_action == "PROVISION" and (.type == "deployment.failed" or ((.data.entity.message // "") | startswith("Rollback to deployment ")))) or (.data.metadata.deployment_action == "PLAN" and .data.attributes["autorollback"] == "auto" and ((.data.entity.message // "") | startswith("Planning deployment "))))'
```

The condition sends a failed `PROVISION`, a finished rollback, and, for `auto`, a finished plan of a proposal. It
drops instances that did not opt in, so Massdriver marks those events `SKIPPED` and does not send them. If you
change `attribute.key`, change the condition to match. To act on one environment only, add
`--attribute md-environment=prod`.

Copy the signing secret from the destination's **Overview** tab into `MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE`.

## Run

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -e MASSDRIVER_ORGANIZATION_ID=acme \
  -e MASSDRIVER_API_KEY=md_... \
  -e MASSDRIVER_SIGNING_SECRET_ROLLBACK_ON_FAILURE=whsec_... \
  -e SLACK_BOT_TOKEN=xoxb-... \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run rollback-on-failure
```

## Limits

- Duplicate events are dropped by id for one hour, in memory. Run one replica.
- The rollback restores the bundle version, params, and dependency connections of the completed deployment. It
  does not restore data, or changes made outside Massdriver.
- The approval pins the instance to the bundle version of the completed deployment and saves its params on the
  instance. To move forward again, set the instance's version and params.
- When the API call fails, the automation responds `500` and Massdriver retries the event. A retry uses the
  proposal from the earlier attempt instead of proposing a second one.
- The guard acts only on a plan that the automation's service account started for its own proposal. A person who
  plans the proposal to preview it does not approve it.
- The guard reads OpenTofu and Terraform plans. A bundle with another provisioner, such as Helm, always stays a
  proposal under `auto`.
