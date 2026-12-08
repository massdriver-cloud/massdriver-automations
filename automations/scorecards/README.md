# scorecards

Scores instances against scorecards, and writes the scores and the facts they use to the stash, where Massdriver
widgets show them. A scorecard is a list of checks. Each check reads one stash entry, such as the drift result
that [drift](../drift) writes or the Checkov counts that [log-results](../log-results) writes, or the instance
itself, and passes when a jq expression is true. The score is the part of the decided checks that passed, and the
level is the highest one the score reaches. Each environment and project gets a roll-up of its instances.

![Scorecards on Tendwell Visits: Dev hygiene clean at 100, Production readiness silver at 87.5 with each check, and the delivery, reliability, and freshness facts](instance-scorecards.png)

<img src="environment-rollup.png" alt="The scorecard roll-up on Tendwell Visits development: the levels of its 5 instances" width="300">

Every event and every interval reads the current state from the API and computes everything again. A late,
repeated, or lost event cannot leave an old value behind: the next event or interval writes the right one.

## How it works

```mermaid
flowchart LR
    ev["deployment.completed, failed, aborted, rejected<br>alarm.*, alarm_state.created, instance.*"] -- "md-instance" --> inst
    sev["stash_entry.set, stash_entry.deleted<br>keys that a check reads"] --> inst
    repo["repo.published"] -- "instances (query) of the bundle" --> inst
    tick["every interval"] -- "instances (query)" --> inst
    tick --> own
    gm["group_membership.*"] --> own
    inst["instance (query)<br>scorecards whose match fits"] -- "deployments, auditLogs,<br>instanceAlarms, ociRepo tags" --> facts["md/v1/delivery, reliability,<br>freshness, pending on the instance"]
    facts --> checks["checks: jq pass on<br>alphaStashEntriesForScopes and the instance"]
    checks --> score["md/v1/scorecard/name<br>on the instance"]
    score --> roll["md/v1/scorecard/name roll-up<br>on environment and project"]
    score --> parity["compareEnvironments (query)<br>md/v1/parity on the environment"]
    own["groups, group members,<br>environment groupAllowedActions"] --> ownw["md/v1/ownership<br>on environment and project"]
```

| | |
|---|---|
| Events in | `deployment.completed`, `deployment.failed`, `deployment.aborted`, `deployment.rejected`, `alarm_state.created`, `alarm.created`, `alarm.updated`, `alarm.deleted`, `instance.created`, `instance.updated`, `instance.deleted`, `instance.moved`, `instance.orphaned`, `instance.copied`, `repo.published`, `group_membership.added`, `group_membership.removed`, `stash_entry.set`, `stash_entry.deleted`; also a pass every `interval` |
| Steered by | effective attributes in `scorecards[].match`; config `scorecards[].checks`, `levels`, `interval`, `delivery.window`, `reliability.window`, `ownership`, `parity`, `results.prefix` |
| Massdriver API | queries `instance`, `instances`, `deployments`, `instanceAlarms`, `auditLogs`, `ociRepo` (its `tags`), `alphaStashEntriesForScopes`, `compareEnvironments`, `groups`, `group` (its `members`), `environment` (its `groupAllowedActions`); mutations `alphaSetStashEntry`, `alphaDeleteStashEntry` |
| Other APIs | none |
| Stash read | the keys that checks name, on the instance, its latest provision, its environment, or its project; `md/v1/scorecard/<name>` of each instance for roll-ups; its own keys before the first write and before a delete |
| Stash written | on instances: `md/v1/scorecard/<name>`, `md/v1/delivery`, `md/v1/reliability`, `md/v1/freshness`, `md/v1/pending`; on environments: `md/v1/scorecard/<name>` roll-up, `md/v1/parity`, `md/v1/ownership`; on projects: `md/v1/scorecard/<name>` roll-up, `md/v1/ownership`. No TTL, not immutable |

## The entries

| Key | On | |
|---|---|---|
| `md/v1/scorecard/<name>` | instance | The checks of one instance, its score, and its level. |
| `md/v1/scorecard/<name>` | environment, project | How many instances are at each level, the lowest level, and the level of the mean score. |
| `md/v1/delivery` | instance | Deployments in the window, how many failed, rolled back, or were started by a service account, the failure rate, the median duration, and how the last one ended. |
| `md/v1/reliability` | instance | Alarms, how many fire now, how often they fired in the window, the time spent in alarm, and the median recovery time. |
| `md/v1/freshness` | instance | The bundle version the instance runs, the latest version, and how many versions and days it is behind. |
| `md/v1/pending` | instance | Whether the instance's params or resolved version differ from what was last deployed. |
| `md/v1/parity` | environment | The differences from a reference environment: components on one side only, other bundle versions, and params that differ. |
| `md/v1/ownership` | environment, project | The groups that own it, and how many people are in them. |

An instance scorecard:

```json
{
  "tool": "scorecards",
  "level": "silver",
  "score": 82,
  "passed": 9,
  "failed": 2,
  "unknown": 1,
  "checks": [
    {"id": "no-drift", "status": "passed"},
    {"id": "has-alarms", "status": "failed"},
    {"id": "tests", "status": "unknown", "message": "No value for md/v1/tests."}
  ],
  "evaluated_at": "2026-11-27T22:40:03Z"
}
```

A roll-up:

```json
{
  "tool": "scorecards",
  "level": "silver",
  "score": 84.5,
  "instances": 4,
  "levels": {"gold": 1, "silver": 2, "none": 1},
  "lowest_level": "none",
  "evaluated_at": "2026-11-27T22:40:03Z"
}
```

## Checks

A check is `passed`, `failed`, or `unknown`. It is unknown when its entry is missing, expired, or older than
`max_age`, or when its expression fails or returns nothing. Missing data is not a failure: an unknown check counts
in `unknown`, and not in the score:

```text
score = passed / (passed + failed) x 100
```

The level is the highest level whose threshold the score reaches. A score below every threshold, or a scorecard
whose checks are all unknown, has the level `none`, and the latter the score 0. A roll-up's score is the mean of
its instances' scores, its level is the level of that mean, and `lowest_level` is the lowest level of any of them.

The expression gets the entry's value: a JSON entry as an object, a TEXT entry as a string. It passes when it
returns anything but `false` or `null`, as in jq. It cannot read environment variables, and it stops after two
seconds.

| Input | Reads |
|---|---|
| `stash: <key>` | The key on the instance. |
| `stash: {key: <key>, scope: deployment}` | The key on the instance's latest provision, such as `md/v1/compliance/src/checkov`. |
| `stash: {key: <key>, scope: environment}` | The key on the instance's environment, such as `md/v1/oncall`. |
| `stash: {key: <key>, scope: project}` | The key on the instance's project. |
| `query: instance` | The instance: `id`, `status`, `deployedVersion`, `resolvedVersion`, `firingAlarmCount`, `effectiveAttributes`, `params`, `environment`, and `project`. |

A check can read the facts that scorecards writes, such as `md/v1/delivery`. It reads the values just computed,
not the ones in the stash.

Examples:

```yaml
- id: no-drift                 # drift ran within a week and found nothing
  stash: md/v1/drift
  pass: .status == "none"
  max_age: 7d
- id: checkov-clean            # log-results counted no failed Checkov checks in the last provision
  stash: {key: md/v1/compliance/src/checkov, scope: deployment}
  pass: .failed == 0
- id: recently-deployed        # deployed in the delivery window
  stash: md/v1/delivery
  pass: .deployments > 0
- id: on-call-set
  stash: {key: md/v1/oncall, scope: environment}
  pass: (.entries | length) > 0
- id: has-alarms
  stash: md/v1/reliability
  pass: .alarms > 0
```

## Which instances

A scorecard scores the instances whose effective attributes match its `match`. An instance that was never
deployed, or was decommissioned, has no infrastructure to score and is skipped. The roll-up of an environment or a
project counts the instances it has that the scorecard scores.

## How the facts are counted

- **delivery** counts the provisions and decommissions created in the window that ran: completed, failed, or
  aborted. A rejected deployment never ran, so it is only `last_status`. A rollback is a completed provision of a
  lower version than the completed provision before it. `automated` counts the deployments that a service account
  created or proposed.
- **reliability** reads the alarm state changes of the window from the audit log. An alarm that was firing when
  the window started counts from the start of the window.
- **freshness** compares a stable version with the stable versions, by semantic version. A development build, such
  as `1.2.0-dev.20261126T214340Z`, is newer work than the `1.2.0` it is named after, so it is compared with every
  version published after it.
- **pending** compares the instance's params with those of its latest provision, and its resolved version with
  the deployed one.
- **ownership**: a group owns an environment when its policies allow `ownership.environment_action` there, and a
  project when they allow `ownership.project_action` in any of its environments. Organization admin groups can do
  everything, so they own nothing. `members` counts each person once.
- **parity** uses the environment comparison of the API, for each pair in `parity`.

## How it writes

- An entry is set when its value changes, and again on each interval pass, so `evaluated_at` is never much more
  than one interval old. Entries have no TTL.
- Before its first write of an entry, the automation reads it, so a restart does not rewrite every entry. Each
  interval reads every entry again, so an entry that someone deleted or changed is written again.
- What no longer applies is deleted: the scores and facts of a decommissioned instance, a scorecard whose `match`
  the instance's attributes stopped meeting, and a roll-up with no scored instance left.
- Only entries that scorecards wrote are deleted: those whose value has `"tool": "scorecards"`. An entry that a
  person or another automation set under the same key stays. Nothing is deleted on an instance that was never
  deployed, or from a roll-up on an environment or project where the scorecard matches no instance that was ever
  deployed: scorecards never wrote there.
- A failed read leaves out the fact it was for, and the other facts and the scores are still written. A failed
  write is logged, and the next event or interval writes it again. Neither makes Massdriver send the event again.
- The automation answers each event at once, and computes in the background. An instance named by many events
  while its computation waits is computed once. Roll-ups and parity wait until no instance waits, so a pass over
  many instances runs each of them a few times at most.

## Events

| Event | Computes again |
|---|---|
| `deployment.completed`, `.failed`, `.aborted`, `.rejected` | The instance |
| `alarm_state.created`, `alarm.created`, `.updated`, `.deleted` | The instance |
| `instance.created`, `.updated`, `.moved`, `.orphaned`, `.copied` | The instance |
| `instance.deleted` | The roll-ups of its environment and project |
| `repo.published` | Every instance of the bundle |
| `group_membership.added`, `.removed` | Ownership |
| `stash_entry.set`, `.deleted` | The instance whose stash, or whose deployment's stash, has the key. A key on an environment or project computes each of its instances again. Only keys that a check reads count. |

After an instance, the automation computes the roll-ups of its environment and project, and the parity of its
environment.

## Configuration

| Variable | |
|---|---|
| `MASSDRIVER_SIGNING_SECRET_SCORECARDS` | Required. The `whsec_` signing secret of the event destination. `signing_secret_env` in the config names another variable. |
| `MASSDRIVER_ORGANIZATION_ID` | Required. Your organization's identifier. |
| `MASSDRIVER_API_KEY` | Required. An `md_` access token of a service account. |
| `MASSDRIVER_URL` | The URL of your Massdriver installation. Default: `https://api.massdriver.cloud`. |
| `CONFIG_FILE` | The config file. Default: `/etc/massdriver-automations/config.yaml`. |

`PORT`, `LOG_FORMAT`, and `LOG_LEVEL` are in the [common settings](../../README.md#common-settings).

The config is the `scorecards` section of the [config file](../../README.md#config-file). [`config.example.yaml`](config.example.yaml) has every key, with comments. An unknown key
stops the automation at start.

| Key | Default | |
|---|---|---|
| `interval` | `1h` | How often every scored instance is computed again. Catches what time changes, such as a deployment that leaves the window or an entry that passes `max_age`. A Go duration, at least `1m`. |
| `delivery.window` | `30d` | The days of deployments that `md/v1/delivery` counts. Whole days, such as `14d`. |
| `reliability.window` | `30d` | The days of alarm changes that `md/v1/reliability` counts. Whole days. |
| `ownership.environment_action` | `environment:deploy` | The action that makes a group an owner of an environment. |
| `ownership.project_action` | `project:update` | The action that makes a group an owner of a project. |
| `parity[].environment` | | An environment to compare, such as `api-prod`. |
| `parity[].reference` | | The environment it is compared with, such as `api-staging`. |
| `scorecards[].name` | | Required. Unique. 1 to 63 lowercase letters, digits, `_`, and `-`, starting with a letter or digit. The key is `md/v1/scorecard/<name>`. |
| `scorecards[].match` | | Effective attributes an instance must have, such as `md-environment: [prod, staging]`. A list matches any of its values. Empty matches every instance. |
| `scorecards[].checks` | | Required. 1 to 50 checks. |
| `scorecards[].checks[].id` | | Required. 1 to 64 characters, unique in the scorecard. |
| `scorecards[].checks[].stash` | | A key, or `{key, scope}`. `scope` is `instance` (the default), `deployment`, `environment`, or `project`. See [Checks](#checks). |
| `scorecards[].checks[].query` | | `instance`. A check sets `stash` or `query`. |
| `scorecards[].checks[].pass` | | Required. A jq expression. |
| `scorecards[].checks[].max_age` | | A stash entry older than this is unknown, such as `2d` or `12h`. Stash checks only. |
| `scorecards[].levels` | `gold: 100`, `silver: 80`, `bronze: 50` | Up to 9 level names, each 1 to 32 characters and not `none`, and the score each needs, from 0 to 100. A score below every level is `none`. |
| `results.prefix` | `md/v1` | Replaces `md/v1` in the keys that scorecards writes. The server rejects an `md/` key until its widget catalog has it; a prefix outside `md/`, such as `results/v1`, shows each value as a labeled metadata row until then. |

The [telehealth example](../../examples/telehealth/scorecards.yaml) scores Tendwell Health's prod instances for
production readiness, from what drift, github-deployments, bundle-scanner, and the automation's own facts write.

## Permissions

The service account needs:

- `project:view` on the projects of the scored instances, to read instances, deployments, alarms, bundle versions,
  the stash, and the audit log
- `stash:write` on the scored instances, their environments, and their projects
- `organization:manageGroups`, to read which groups own an environment. Without it, each environment logs
  `ownership skipped` and gets no ownership entry.

## Event destination

```bash
mass event destination create \
  --name scorecards \
  --url https://automations.example.com/scorecards/hooks/massdriver \
  --event-type deployment.completed --event-type deployment.failed \
  --event-type deployment.aborted --event-type deployment.rejected \
  --event-type 'alarm.*' --event-type alarm_state.created \
  --event-type 'instance.*' --event-type repo.published \
  --event-type 'group_membership.*' \
  --event-type stash_entry.set --event-type stash_entry.deleted \
  --condition '(.type | startswith("stash_entry.") | not) or (.data.entity.key | IN("md/v1/drift", "md/v1/compliance/src/checkov", "md/v1/oncall"))'
```

List in the condition the keys your checks read, so that other automations' frequent writes, such as stash-sync's
traffic every minute, are not sent. The automation drops a stash event of a key no check reads, and of the keys it
writes itself, on its own as well.

Copy the signing secret from the destination's **Overview** tab into `MASSDRIVER_SIGNING_SECRET_SCORECARDS`.

## Run

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -e MASSDRIVER_ORGANIZATION_ID=acme \
  -e MASSDRIVER_API_KEY=md_... \
  -e MASSDRIVER_SIGNING_SECRET_SCORECARDS=whsec_... \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run scorecards
```

## Limits

- The stash API is alpha. Its names start with `alpha` and can change.
- A list reads at most 5,000 items, such as instances, deployments in the window, or versions of a bundle. When an
  instance has more than 5,000 audit records of one kind in the window, delivery or reliability is skipped, because
  a cut list would undercount.
- Ownership asks the API once for each environment and group that is not an organization admin group, each
  interval and each `group_membership.*` event. An environment it cannot read is logged with `ownership skipped`
  and keeps its last value, and so does its project.
