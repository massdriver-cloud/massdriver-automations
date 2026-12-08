# stale-proposals

On a schedule, reads every proposed deployment in the organization and posts one digest to Slack of those that have
waited longer than `remind_after` for approval. Each line links to the proposal in the instance's history. It says
how long the proposal has waited, who proposed it, and the first line of its message. Mention rules add Slack
mentions to the proposals they match, so the people who can approve them see them.

With `reject_after`, the automation also rejects the proposals that have waited that long, and lists them under
their own heading. When a reject fails, such as for a proposal that someone approved after the run started, the
line gives the reason. With `dry_run`, it lists what it would reject and rejects nothing.

## How it works

```mermaid
flowchart LR
    cron["schedule (cron)"] --> run["run"]
    post["POST /stale-proposals/run"] --> run
    run -- "deployments (query)<br>status PROPOSED" --> filter{"match and exclude<br>on effective attributes"}
    filter --> age{"age of proposal"}
    age -- "at least reject_after" --> reject["rejectDeployment (mutation)<br>skipped with dry_run"]
    age -- "at least remind_after" --> digest["digest by group_by<br>with mentions"]
    reject --> digest
    digest -- "chat.postMessage or webhook" --> slack["Slack"]
    digest -- "no channel" --> logs["logs"]
```

| | |
|---|---|
| Events in | none. The destination sends nothing; runs come from `schedule` or `POST /stale-proposals/run` |
| Steered by | effective attributes `md-project`, `md-environment`, `md-component`, `md-instance` (grouping and links); config `schedule`, `timezone`, `remind_after`, `reject_after`, `dry_run`, `group_by`, `match`, `exclude`, `mentions`, `slack.channel` |
| Massdriver API | `deployments` (query), `rejectDeployment` (mutation) |
| Other APIs | Slack `chat.postMessage`, or an incoming webhook |
| Stash read | none |
| Stash written | none |

```text
2 proposed deployments have waited more than 1d for approval.

*api / prod*
- api-prod-db waiting 2d 2h, proposed by sam@acme.com: "Bump storage" @platform-oncall
- api-prod-cache waiting 1d 6h, proposed by lee@acme.com

*Rejected: waited more than 14d*
- web-dev-cdn waited 15d 3h, proposed by drift
```

A run with no stale proposals posts nothing.

## Configuration

| Variable | |
|---|---|
| `MASSDRIVER_SIGNING_SECRET_STALE_PROPOSALS` | Required. The `whsec_` signing secret of the event destination. `signing_secret_env` in the config names another variable. |
| `MASSDRIVER_ORGANIZATION_ID` | Required. Your organization's identifier. |
| `MASSDRIVER_API_KEY` | Required. An `md_` access token of a service account. |
| `MASSDRIVER_URL` | The URL of your Massdriver installation. Default: `https://api.massdriver.cloud`. |
| `CONFIG_FILE` | The config file. Default: `/etc/massdriver-automations/config.yaml`. |
| `STALE_PROPOSALS_RUN_TOKEN` | Serves `POST /stale-proposals/run`. Callers send it as `Authorization: Bearer <token>`. |
| `SLACK_BOT_TOKEN` | The bot token of the [Slack app](../../README.md#slack). Posts to the channel in the config. |
| `SLACK_WEBHOOK_URL` | An incoming webhook, when there is no Slack app. Posts every message to its one channel. |

`PORT`, `LOG_FORMAT`, and `LOG_LEVEL` are in the [common settings](../../README.md#common-settings).

The config is the `stale-proposals` section of the [config file](../../README.md#config-file). [`config.example.yaml`](config.example.yaml) has every key, with comments. An unknown key
stops the automation at start.

| Key | Default | |
|---|---|---|
| `schedule` | | Standard cron, `@daily`, or `@every 4h`. Empty runs only from `POST /stale-proposals/run`. |
| `timezone` | `UTC` | An IANA zone for the schedule. |
| `remind_after` | `24h` | How long a proposal waits before it is in the digest. A Go duration, such as `36h`, or days, such as `2d`. |
| `reject_after` | | Reject proposals that have waited this long. Same format as `remind_after`, and not shorter. Empty rejects none. |
| `dry_run` | `false` | List what `reject_after` would reject, and reject nothing. |
| `group_by` | `environment` | `environment`: a heading for each project and environment. `project`: a heading for each project. |
| `match` | | Effective attributes that a proposal's instance must have. A list matches any of its values. Empty matches every proposal. |
| `exclude` | | Skip the proposals whose instance has every one of these attributes. |
| `mentions[].match` | | Effective attributes of the proposals that get the mentions. Empty matches every proposal. A proposal gets the mentions of every rule it matches. |
| `mentions[].mentions` | | Slack mentions, such as `<@U123>`, `<!subteam^S123>`, or `<!here>`. |
| `slack.channel` | | The channel for the digest, with `SLACK_BOT_TOKEN`. Ignored with only `SLACK_WEBHOOK_URL`. With a bot token and no channel, or with no Slack at all, the digest goes to the logs only, without its mentions. |
| `massdriver.app_url` | `https://app.massdriver.cloud` | The Massdriver UI, for the links in the digest. |

### Run now

The route exists only when `STALE_PROPOSALS_RUN_TOKEN` is set. It answers `202` and runs in the background.

```bash
curl -X POST -H "Authorization: Bearer $STALE_PROPOSALS_RUN_TOKEN" https://automations.example.com/stale-proposals/run
```

The service account needs these permissions:

- `project:view` on the projects to watch, to list their deployments
- `instance:deploy` on their instances, for `reject_after`. Massdriver gates rejection with it, as it does approval.

## Event destination

The automation reads proposals from the API, and acts on no event. Every automation receives events from a
destination, so create one that sends nothing:

```bash
mass event destination create \
  --name stale-proposals \
  --url https://automations.example.com/stale-proposals/hooks/massdriver \
  --event-type deployment.proposed \
  --condition 'false'
```

Copy the signing secret from the destination's **Overview** tab into `MASSDRIVER_SIGNING_SECRET_STALE_PROPOSALS`.

## Run

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -e MASSDRIVER_ORGANIZATION_ID=acme \
  -e MASSDRIVER_API_KEY=md_... \
  -e MASSDRIVER_SIGNING_SECRET_STALE_PROPOSALS=whsec_... \
  -e SLACK_BOT_TOKEN=xoxb-... \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run stale-proposals
```

## Limits

- The digest is one Slack message. Slack cuts a message at 40,000 characters, so with hundreds of stale proposals
  the end of the digest is lost. Narrow `match`, or lower `reject_after`.
- Runs do not overlap. A run that starts while another is going waits for it.
- A proposal waits from when it was created. Editing the instance does not reset its age.
