# bundle-scanner

When a new bundle version is published, pull it from the Massdriver OCI registry and scan its IaC with
[Trivy](https://trivy.dev) (`trivy config`) and [Checkov](https://www.checkov.io). Post a summary of the findings
to Slack.

The `repo.published` event names the bundle but not the version. The automation scans the newest version of the
bundle that was published at or before the time of the event.

A version fails when a finding has the severity in `fail_severity` or higher. Checkov reports no severity
without a Prisma Cloud API key, so its findings count as `unrated` (`UNKNOWN`). They fail a version only when
`fail_severity` is `UNKNOWN`. The Slack message has the count for each severity and lists the first 10 findings
that cause a failure.

Scans run one at a time, after the automation responds to Massdriver. Each bundle version is scanned once, unless
the scan fails.

## How it works

```mermaid
flowchart TD
  EV["repo.published"] --> TYPE{"artifact_type is a bundle?"}
  TYPE -- "no" --> SKIP["Skip"]
  TYPE -- "yes" --> Q["Queue, 100 jobs"]
  Q --> RV["ociRepo query RecentVersions<br>newest tag at or before the event time"]
  RV --> PULL["OCI registry<br>GET /v2/org/repo/manifests and blobs"]
  PULL --> SCAN["trivy config and checkov<br>per config scanners"]
  SCAN --> SEV{"A finding at fail_severity<br>or higher?"}
  SEV --> SLACK["Slack post<br>passed or failed"]
  SEV --> ATTR{"result_attribute set?"}
  ATTR -- "yes" --> UPD["updateOciRepo<br>key passed or failed"]
```

| | |
|---|---|
| Events in | `repo.published` for bundle repos |
| Steered by | config `scanners`, `fail_severity`, `result_attribute`, `timeout`, `slack.channel` |
| Massdriver API | `ociRepo` (query `RecentVersions`), `updateOciRepo` (mutation), OCI registry `GET /v2/{org}/{repo}/manifests/{version}` and `GET /v2/{org}/{repo}/blobs/{digest}` |
| Other APIs | Slack `chat.postMessage` or an incoming webhook; the `trivy` and `checkov` commands |
| Stash read | none |
| Stash written | none |

## Scan attribute

Set `result_attribute` to record the result on the bundle's repo as the attribute `<key>=passed` or
`<key>=failed`. The automation keeps the repo's other attributes. A scan that cannot finish does not change the
attribute.

> [!NOTE]
> The key, such as `iac_scan`, is a custom attribute you create in your organization at the repo scope.
> Massdriver doesn't define it; this automation writes it. Use any key you like and set `result_attribute` to match.

The attribute is on the repo, not on the bundle version, so it shows the result of the newest scanned version
only. Bundle versions do not carry attributes of their own. Repo attributes do not cascade to instances, so a
policy on `instance:deploy` cannot use the attribute to block a deploy of a failed version. Use the attribute to
find failed bundles, and use the Slack message to act.

## Configuration

| Variable | |
|---|---|
| `MASSDRIVER_SIGNING_SECRET_BUNDLE_SCANNER` | Required. The `whsec_` signing secret of the event destination. `signing_secret_env` in the config names another variable. |
| `MASSDRIVER_ORGANIZATION_ID` | Required. Your organization's identifier. |
| `MASSDRIVER_API_KEY` | Required. An `md_` access token of a service account. |
| `MASSDRIVER_URL` | The URL of your Massdriver installation. Default: `https://api.massdriver.cloud`. |
| `CONFIG_FILE` | The config file. Default: `/etc/massdriver-automations/config.yaml`. |
| `SLACK_BOT_TOKEN` | The bot token of the [Slack app](../../README.md#slack). Posts to the channels in the config. |
| `SLACK_WEBHOOK_URL` | An incoming webhook, when there is no Slack app. Posts every message to its one channel. |

`PORT`, `LOG_FORMAT`, and `LOG_LEVEL` are in the [common settings](../../README.md#common-settings).

The config is the `bundle-scanner` section of the [config file](../../README.md#config-file). [`config.example.yaml`](config.example.yaml) has every key, with comments. An unknown key stops the automation at start.

| Key | Default | |
|---|---|---|
| `scanners` | `[trivy, checkov]` | The scanners to run. |
| `fail_severity` | `HIGH` | `UNKNOWN`, `LOW`, `MEDIUM`, `HIGH`, or `CRITICAL`. A version fails at this severity or above. |
| `result_attribute` | | The repo attribute that records the result. Empty sets no attribute. |
| `timeout` | `10m` | The longest time for one bundle version: the pull and every scanner. |
| `slack.channel` | | The channel for results, with `SLACK_BOT_TOKEN`. With `SLACK_WEBHOOK_URL` only, it is ignored. Without a channel or a webhook, results go to the logs only. |

The service account needs `repo:view` and `repo:pull` on the bundle repos. With `result_attribute`, it also needs `repo:update`, and the key must be a custom attribute of your organization for repos.

A `.checkov.yml` at the root of the bundle applies to the Checkov scan. Trivy uses the checks built into its pinned version.

## Event destination

Requires [mass](https://docs.massdriver.cloud/reference/cli/overview) 2.6.0 or later.

```bash
mass event destination create \
  --name bundle-scanner \
  --url https://automations.example.com/bundle-scanner/hooks/massdriver \
  --event-type repo.published \
  --condition '.data.entity.artifact_type == "application/vnd.massdriver.bundle.v1+json"'
```

To scan one bundle only, add `--attribute md-repo=aws-aurora`.

Copy the signing secret from the destination's **Overview** tab into `MASSDRIVER_SIGNING_SECRET_BUNDLE_SCANNER`.

## Run

The scanners are not in the default image. Use the image with the `-scanner` tag, which runs `bundle-scanner`:

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -e MASSDRIVER_ORGANIZATION_ID=acme \
  -e MASSDRIVER_API_KEY=md_... \
  -e MASSDRIVER_SIGNING_SECRET_BUNDLE_SCANNER=whsec_... \
  -e SLACK_BOT_TOKEN=xoxb-... \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4-scanner
```

The image pins Trivy 0.76.2 and Checkov 3.4.11. To change the versions, edit the
[`Dockerfile`](Dockerfile) and build from the root of the repository:

```bash
docker build -f automations/bundle-scanner/Dockerfile -t bundle-scanner .
```

## Limits

- The queue holds 100 bundle versions, in memory. When it is full, the automation responds `500`, and Massdriver
  sends the event again later. A restart loses the queue.
- Duplicate events are dropped by id for one hour, and each version is scanned once per process unless its scan fails. Run one replica.
- A failed pull or scanner is posted to Slack and logged. A failed version lookup is only logged. Massdriver does
  not send the event again on its own. If the event arrives again, after the hour that drops duplicates, the version
  is scanned again.
- A bundle larger than 512 MiB is not scanned.
