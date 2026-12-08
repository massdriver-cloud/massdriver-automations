# cost-explorer

Serves a dashboard of the cloud costs of every instance in your organization. Group and filter the costs by any
instance attribute, such as project, environment, component, bundle, or your own `team` and `cost_center`
attributes, and see how daily spend changes.

![Tendwell Health costs grouped by project: last month, projected month, last day, a ranked list of projects, and daily cost by project](dashboard.png)

The dashboard has:

- the total of the chosen measure for the instances in view: last month, monthly average, daily average, or
  last day, and the change in daily spend over the last 7 days
- the projected cost of this month, from the daily average
- a ranked list of the groups. Select a group to filter to it.
- a daily cost chart, stacked by group, over 7, 30, 90 days, or all history
- a table of the groups, with each group's instances and links to them in Massdriver
- a CSV download of the instances in view

Filters, grouping, the measure, and the date range are in the URL, so you can share a view.

## How it works

```mermaid
flowchart LR
  START["Start, and every refresh"] --> Q["instances query<br>CostExplorerInstances<br>cost, effectiveAttributes, bundle"]
  EV["deployment.completed<br>PROVISION or DECOMMISSION"] -- "wait 30 seconds" --> Q
  Q --> DIM["Keep only the attributes<br>in dimensions"]
  DIM --> HIST["Save each lastDay amount<br>for today, UTC<br>STATE_DIR cost-explorer.json"]
  DIM --> API["GET /cost-explorer/api/costs.json"]
  HIST --> API
  API --> UI["GET /cost-explorer/<br>dashboard, basic auth"]
```

| | |
|---|---|
| Events in | `deployment.completed` with `deployment_action` `PROVISION` or `DECOMMISSION`. Also reads on a timer (`refresh`). |
| Steered by | instance effective attributes named in config `dimensions`, config `refresh`, `history_days`, `public`, `username` |
| Massdriver API | `instances` (query `CostExplorerInstances`) |
| Other APIs | none |
| Stash read | none |
| Stash written | none |

1. At start, every `refresh` interval, and 30 seconds after a provision or decommission completes, the automation
   reads the cost summary of every instance from the Massdriver API. One read covers a burst of deployments.
2. It keeps each instance's last-day cost for each UTC day in `STATE_DIR/cost-explorer.json`. Each read replaces
   the value for today. The daily chart comes from this history. A deleted instance stays in the history under
   the group it had.
3. It serves the dashboard at `/cost-explorer/` and the data at `/cost-explorer/api/costs.json`, behind basic auth.

Only the attributes in `dimensions` reach the browser.

## Configuration

| Variable | |
|---|---|
| `MASSDRIVER_SIGNING_SECRET_COST_EXPLORER` | Required. The `whsec_` signing secret of the event destination. `signing_secret_env` in the config names another variable. |
| `MASSDRIVER_ORGANIZATION_ID` | Required. Your organization's identifier. |
| `MASSDRIVER_API_KEY` | Required. An `md_` access token of a service account. It needs `project:view` on the projects whose costs it shows. |
| `MASSDRIVER_URL` | The URL of your Massdriver installation. Default: `https://api.massdriver.cloud`. |
| `CONFIG_FILE` | The config file. Default: `/etc/massdriver-automations/config.yaml`. |
| `COST_EXPLORER_PASSWORD` | The basic auth password. Required unless `public` is `true`. |
| `STATE_DIR` | Where the daily history is kept. Without it, history starts again at each restart. |

`PORT`, `LOG_FORMAT`, and `LOG_LEVEL` are in the [common settings](../../README.md#common-settings).

The config is the `cost-explorer` section of the [config file](../../README.md#config-file). Every key is optional. [`config.example.yaml`](config.example.yaml) has every key, with comments. An unknown key stops the automation at start.

| Key | Default | |
|---|---|---|
| `title` | `Cloud costs` | The dashboard's title. |
| `dimensions` | `md-project`, `md-environment`, `md-component`, `bundle` | The instance attributes to group and filter by, in this order. `bundle` is the bundle name. |
| `refresh` | `1h` | How often to read the costs. At least `1m`. |
| `history_days` | `90` | Days of daily history to keep, from 1 to 731. Needs `STATE_DIR` to last past a restart. |
| `public` | `false` | Serves the dashboard without a password. |
| `username` | `massdriver` | The basic auth user. |
| `massdriver.app_url` | `https://app.massdriver.cloud` | The Massdriver UI, for the instance links. |

> [!NOTE]
> Keys such as `team` and `cost_center` are custom attributes you create in your organization. Massdriver
> doesn't define them; add any of yours to `dimensions`.

## Event destination

Without events, costs refresh every `refresh` interval. With them, a new or removed instance shows up 30 seconds
after its deployment. The signing secret is required either way.

```bash
mass event destination create \
  --name cost-explorer \
  --url https://automations.example.com/cost-explorer/hooks/massdriver \
  --event-type deployment.completed \
  --condition '.data.metadata.deployment_action == "PROVISION" or .data.metadata.deployment_action == "DECOMMISSION"'
```

Copy the signing secret from the destination's **Overview** tab into `MASSDRIVER_SIGNING_SECRET_COST_EXPLORER`.

## Run

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -v "$PWD/state:/state" \
  -e MASSDRIVER_ORGANIZATION_ID=acme \
  -e MASSDRIVER_API_KEY=md_... \
  -e MASSDRIVER_SIGNING_SECRET_COST_EXPLORER=whsec_... \
  -e COST_EXPLORER_PASSWORD=... \
  -e STATE_DIR=/state \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run cost-explorer
```

Open `http://localhost:8080/cost-explorer/` and sign in as `massdriver`.

## Limits

- Massdriver gives four numbers for each instance: last day, daily average over 7 days, last month, and monthly
  average. The daily chart is built from the last-day number, read once a day, so it starts when the service
  first runs and has no data from before.
- Costs come from the cloud billing integrations that your organization has set up. An instance without billing
  data shows `-`.
- The dashboard shows amounts in the currency of the first instance that has one, or USD. It does not convert
  currencies.
- Run one replica. History is in memory and in one file.
- A read that takes more than 5 minutes fails. The dashboard keeps the last good read.
