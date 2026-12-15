# stash-sync

On an interval, reads metrics from AWS CloudWatch and Prometheus and writes them to Massdriver stash entries. The
widget keys under `md/v1/` then show on the canvas for everyone who can view the project:

| Key | Stash | Format | Widget |
|---|---|---|---|
| `md/v1/health` | instance | JSON `{state, color?}` | A dot on the instance, with `state` as its word, 1 to 64 characters. `color` is `green`, `amber`, `red`, `blue`, `purple`, `gray`, or a hex color such as `#7C3AED`. Without a color, `healthy`, `ok`, and `up` are green; `degraded`, `warning`, and `recovering` are amber; `down`, `failed`, and `error` are red; and other states are gray. |
| `md/v1/usage` | instance | JSON `{value, max, label?}` | A bar on the instance. |
| `md/v1/traffic` | connection | JSON `{rps, errors_5m, p95_ms?}` | Traffic on one line between two instances. Each line, in each environment, has its own. |
| `md/v1/banner` | environment | JSON `{message, level?}` | A message across the top of the environment. `level` is `info`, `warning`, or `error`. |
| `md/v1/links` | environment | JSON `{links: [{label, url}]}` | Up to 8 links in the environment's header. |

![Tendwell Visits development: health dots and usage bars on the instances, traffic on the lines, and Booking and Status page links in the header](environment-canvas.png)

The automation runs in your cloud, next to your metrics, with your credentials. Massdriver does not need access to
CloudWatch or Prometheus.

In simulate mode, it writes changing values from a scenario, with no cloud access, for demos and tests.

## How it works

```mermaid
flowchart LR
    tick["every interval"] --> mode{"mode"}
    mode -- "simulate" --> sim["scenario step<br>simulate.roles"]
    mode -- "sync" --> list["resources (query)<br>by resource_type, every 5m"]
    list --> jq["jq cloud_id and stash<br>for each resource"]
    jq --> src{"metric source"}
    src -- "cloudwatch" --> cw["CloudWatch<br>GetMetricData or DescribeAlarms"]
    src -- "prometheus" --> prom["Prometheus<br>POST /api/v1/query"]
    src -- "value" --> fixed["fixed value"]
    cw --> build["scale, default, text<br>one value per key and stash"]
    prom --> build
    fixed --> build
    build --> check["alphaWidgetCatalog (query)<br>schema check of md/ keys"]
    sim --> check
    check -- "changed or due again" --> write["alphaSetStashEntry (mutation)<br>TTL 3 intervals"]
```

| | |
|---|---|
| Events in | none. The destination sends nothing; cycles run on `interval` |
| Steered by | config `mode`, `interval`, `metrics[]` (`resource_type`, `cloud_id`, `stash`, `key`, `field`, `text`), `cloudwatch`, `prometheus`, `simulate`; resource payloads through jq |
| Massdriver API | `resources` (query, with each resource's `connections`), `instance` (query, simulate mode), `alphaWidgetCatalog` (query), `alphaSetStashEntry` (mutation) |
| Other APIs | AWS CloudWatch `GetMetricData`, `DescribeAlarms`; Prometheus `POST /api/v1/query` |
| Stash read | none |
| Stash written | each `metrics[].key` on the instance that produced the resource, or the project, environment, instance, deployment, or connections from `stash`, with a TTL of three intervals. Simulate mode: `md/v1/health` and `md/v1/usage` on instances, `md/v1/traffic` on the connections that leave them, and `md/v1/banner` on environments |

## Example

Every instance that produces an `aws-rds-postgres` or `aws-alb` resource gets these widgets, in every environment.
A new instance gets them within 5 minutes of its first deploy, with no change to the config.

```yaml
stash-sync:
  interval: 60s
  cloudwatch:
    region: us-east-1

  metrics:
    # A usage bar on each database: connections out of 200.
    - resource_type: aws-rds-postgres@~1
      cloud_id: .payload.arn | split(":") | last
      key: md/v1/usage
      field: value
      cloudwatch:
        namespace: AWS/RDS
        metric: DatabaseConnections
        dimensions: {DBInstanceIdentifier: "{{cloud_id}}"}
    - {resource_type: aws-rds-postgres@~1, key: md/v1/usage, field: max, value: 200}
    - {resource_type: aws-rds-postgres@~1, key: md/v1/usage, field: label, value: connections}

    # A health dot on each database, from the alarm that its bundle names <database>-cpu.
    - resource_type: aws-rds-postgres@~1
      cloud_id: .payload.arn | split(":") | last
      key: md/v1/health
      field: state
      cloudwatch: {alarm: "{{cloud_id}}-cpu"}
      text:
        - {below: 1, text: healthy}
        - {below: 2, text: no data, color: gray}
        - {text: down}

    # Traffic on every line out of each load balancer.
    - resource_type: aws-alb@~1
      cloud_id: .payload.arn | split(":loadbalancer/") | last
      stash: {connection: '.connections[]'}
      key: md/v1/traffic
      field: rps
      cloudwatch: {namespace: AWS/ApplicationELB, metric: RequestCount, stat: Sum, dimensions: {LoadBalancer: "{{cloud_id}}"}}
      scale: 0.0166667   # A sum over 60 seconds, per second.
      default: 0         # A minute with no requests has no data point.
    - resource_type: aws-alb@~1
      cloud_id: .payload.arn | split(":loadbalancer/") | last
      stash: {connection: '.connections[]'}
      key: md/v1/traffic
      field: errors_5m
      cloudwatch: {namespace: AWS/ApplicationELB, metric: HTTPCode_Target_5XX_Count, stat: Sum, period: 5m, dimensions: {LoadBalancer: "{{cloud_id}}"}}
      default: 0
    - resource_type: aws-alb@~1
      cloud_id: .payload.arn | split(":loadbalancer/") | last
      stash: {connection: '.connections[]'}
      key: md/v1/traffic
      field: p95_ms
      cloudwatch: {namespace: AWS/ApplicationELB, metric: TargetResponseTime, stat: p95, dimensions: {LoadBalancer: "{{cloud_id}}"}}
      scale: 1000        # Seconds to milliseconds.
```

For each metric, and each resource of its type:

1. `cloud_id`, a [jq](https://jqlang.org) query on the resource, finds the name or ARN that the cloud knows it by.
   `{{cloud_id}}` in the query is replaced with it.
2. `stash` finds whose stash to write. Without it, that is the instance that produced the resource. A query with
   several results, such as `.connections[]`, writes the same entry to each.
3. The query runs each cycle, and its number goes in `field` of `key`. Metrics for the same key and stash make one
   JSON value.

## How it writes

- The resources of each resource type are listed at the first cycle, and again every 5 minutes. A list that fails
  is logged, and the resources found before are kept.
- Each cycle, the automation runs every query, builds the value of each entry, and writes the entries whose value
  changed. Several metrics can fill the fields of one JSON entry, which is written once.
- An entry that does not change is written again in the second cycle after its last write.
- Every write sets a TTL of three intervals. When the automation stops, or a resource goes away, its entries expire,
  and their widgets go away.
- Before it writes an `md/` key, the automation checks the value against the key's JSON Schema from
  `alphaWidgetCatalog`. A field that the schema says is an integer, such as `errors_5m`, is rounded. A value that
  does not match is logged and skipped. An `md/` key that is not in the catalog, such as the unversioned `md/health`,
  is skipped.
- A query that fails is logged, and the other entries are still written. A JSON entry leaves out the fields whose
  queries failed. A query with no data uses the metric's `default`, or is skipped.
- Values have at most two decimal places, so small changes do not cause a write.

The automation keeps what it wrote in memory. In sync mode a second replica is safe: each one writes the whole
value of an entry, so the last write wins, and both write the same value. In simulate mode, two replicas write
different random values to the same entries.

## Configuration

| Variable | |
|---|---|
| `MASSDRIVER_SIGNING_SECRET_STASH_SYNC` | Required. The `whsec_` signing secret of the event destination. `signing_secret_env` in the config names another variable. |
| `MASSDRIVER_ORGANIZATION_ID` | Required. Your organization's identifier. |
| `MASSDRIVER_API_KEY` | Required. An `md_` access token of a service account. |
| `MASSDRIVER_URL` | The URL of your Massdriver installation. Default: `https://api.massdriver.cloud`. |
| `CONFIG_FILE` | The config file. Default: `/etc/massdriver-automations/config.yaml`. |
| `AWS_REGION`, `AWS_ACCESS_KEY_ID`, ... | The [default AWS credential chain](https://docs.aws.amazon.com/sdkref/latest/guide/standardized-credentials.html): keys, a profile, IRSA, or an ECS task role. Only CloudWatch metrics use it. |
| The variables in `token_env` and `password_env` | The Prometheus bearer token or basic auth password. |

`PORT`, `LOG_FORMAT`, and `LOG_LEVEL` are in the [common settings](../../README.md#common-settings).

The config is the `stash-sync` section of the [config file](../../README.md#config-file). [`config.example.yaml`](config.example.yaml) has every key, with comments. An unknown key
stops the automation at start.

| Key | Default | |
|---|---|---|
| `mode` | `sync` | `sync` reads the metrics. `simulate` writes values from a scenario. |
| `interval` | `60s` (`5s` in simulate mode) | How often a cycle runs. A Go duration, at least `1s`. |
| `cloudwatch.region` | the credential chain's | The region of the metrics and alarms. |
| `prometheus.url` | | The base URL of the Prometheus HTTP API, such as `http://prometheus:9090`. Required for Prometheus metrics. |
| `prometheus.token_env` | | The variable with a bearer token. |
| `prometheus.username` | | A basic auth user. Ignored with a token. |
| `prometheus.password_env` | | The variable with the basic auth password. |
| `prometheus.timeout` | `10s` | How long one query can take. |
| `metrics[]` | | Required in sync mode. See [Metrics](#metrics). |
| `simulate` | | The scenario for simulate mode. See [Simulate](#simulate). |

### Metrics

A metric fills one stash entry, or one field of a JSON entry, for every resource of a resource type. It has exactly
one of `cloudwatch`, `prometheus`, or `value`.

| Key | Default | |
|---|---|---|
| `resource_type` | | Required. A resource type, such as `aws-rds-postgres`. `aws-rds-postgres@~1` matches every `1.x` version. |
| `cloud_id` | | A jq query for the resource's cloud ID, such as `.payload.arn` or `.payload.name`. Required when the metric uses `{{cloud_id}}`. |
| `stash.instance`, `.environment`, `.project`, `.deployment` | `instance: .instance.id` | At most one: a jq query for the identifier of the stash to write. The default is the instance that produced the resource. |
| `key` | | Required. Letters, digits, and `_ . / -`, up to 255 characters. |
| `field` | | A field of a JSON value. Metrics for the same key and stash with different fields make one value. Without a field, the metric writes the whole value, and must be the only metric for its key. |
| `format` | `JSON` with a field or an object, `TEXT` otherwise | `TEXT` or `JSON`. |
| `label` | | The entry's name in the Massdriver UI. |
| `cloudwatch.namespace`, `.metric`, `.dimensions` | | The metric. |
| `cloudwatch.stat` | `Average` | `Average`, `Sum`, `Minimum`, `Maximum`, `SampleCount`, or a percentile, such as `p95`. |
| `cloudwatch.period` | `60s` | Whole minutes, up to `24h`. The latest data point in the last three periods is used. |
| `cloudwatch.alarm` | | An alarm name, in place of a metric. The state is a number: `OK` is 0, `INSUFFICIENT_DATA` is 1, and `ALARM` is 2. When the alarm does not exist, an `md/v1/health` `state` with `text` rules is `unknown` with `color: gray`, and any other entry or field is skipped with a warning that names the alarm. |
| `prometheus.query` | | PromQL that returns a scalar or one series. More than one series is an error: aggregate it, such as with `sum()`. |
| `value` | | A fixed value: a string, number, list, or object. |
| `scale` | | Multiplies the number, such as `1000` for seconds to milliseconds. |
| `default` | | The number to use when the query has no data. |
| `text` | | Turns the number into text: the first rule whose `below` is more than the number gives the text. A last rule without `below` matches every number. Without `text`, a TEXT entry gets the number as text, and a field gets the number. A rule's `color` also sets the entry's `color` field, for example `amber` or `#b00020` for `md/v1/health`. Without a `color`, the entry has no color, and the dot takes its color from the state. |

`{{cloud_id}}` is replaced with the result of `cloud_id` in CloudWatch dimension values, `cloudwatch.alarm`,
`prometheus.query`, and the strings of `value`. In PromQL, a cloud ID with a quote, a backslash, or a line break
is skipped, so it cannot change the query.

The jq queries read the resource as:

```json
{
  "id": "billing-prod-ledger.database",
  "name": "ledger",
  "field": "database",
  "payload": {"arn": "arn:aws:rds:us-east-1:111111111111:db:billing-prod-ledger"},
  "attributes": {},
  "instance": {
    "id": "billing-prod-ledger",
    "environment": {"id": "billing-prod", "project": {"id": "billing"}},
    "component": {"id": "billing-ledger"}
  },
  "connections": ["7f0c2a4e-…", "b81d90c3-…"]
}
```

`payload` is the resource's data, with fields that its type marks sensitive masked. `instance` is null for an
imported resource. `connections` are the lines that consume the resource, up to 50. A query's first result is
used, and must be a string or a number; a `stash` query writes to every result.

- A resource whose `cloud_id` or `stash` query has no result is skipped. An imported resource has no instance, so
  the default `stash` skips it.
- When two resources write the same field of the same entry, such as two databases of one instance, the first one
  listed wins, and the other is logged and skipped.

`md/v1/traffic` belongs on a connection. `stash: {connection: '.connections[]'}` writes the resource's numbers to
every line that consumes it. Quote the query: `[]` is a list in YAML flow style.

To write to the environment of each resource's instance, such as links in its header:

```yaml
  - resource_type: aws-alb@~1
    stash: {environment: .instance.environment.id}
    key: md/v1/links
    value:
      links:
        - {label: Runbook, url: "https://wiki.example.com/runbook"}
```

### Simulate

```yaml
stash-sync:
  mode: simulate
  interval: 5s
  simulate:
    scenario: postgres-cutover
    duration: 3m
    loop: true
    roles:
      environment: billing-dev
      old_database: billing-dev-claims
      new_database: billing-dev-ledger
```

| Key | Default | |
|---|---|---|
| `simulate.scenario` | | Required. `steady`, `incident`, `postgres-cutover`, or `rollout`. |
| `simulate.duration` | `3m` | How long one pass of the scenario takes. At least `10s`. |
| `simulate.loop` | `true` | Start again after each pass. `false` stops writing after one pass, and the entries expire. |
| `simulate.seed` | the clock | A seed for the random values. The same seed writes the same values. |
| `simulate.roles` | | The environments and instances of the scenario. |

A scenario's traffic for an instance goes on every connection that leaves it. The connections are listed again
every 5 minutes.

Values move in four ways: a random walk between bounds, bursts of errors, idle stretches with no traffic, and
slow drift, such as usage that climbs past 80% and then 95%.

| Scenario | Roles | What happens |
|---|---|---|
| `steady` | `instances` | Each instance is `healthy`, with traffic and CPU usage that change a little. |
| `incident` | `environment`, `instance`, `instances` (optional) | `instance` goes from `healthy` to `degraded` as latency and usage climb past 80%, then `down` with an error burst and usage past 95%, then `recovering`, then `healthy`. The banner goes from warning to error to info. The other `instances` stay steady. |
| `postgres-cutover` | `environment`, `old_database`, `new_database`, `max_lag` (default 120), `instances` (optional) | The banner shows "Replicating...", then "Catching up: lag Ns", "Cutover in progress", and "Cutover complete". The replication lag is a usage bar on the new database that counts down from `max_lag` seconds. At cutover, traffic on the old database's lines drops to idle while the new database's rises. Each database's health dot follows the phases. |
| `rollout` | `environments` (each with `environment` and `instances`), `advisory` (optional) | Every environment starts `vulnerable`, with the advisory as a warning banner. One environment at a time, its instances go to `patching`, with more errors, and then `patched`. The banner shows the progress, then "Patched". |

The [telehealth example](../../examples/telehealth) has a config for each scenario on the `billing-dev` environment
of Tendwell Health.

## Permissions

The service account needs:

- `stash:write` on the instances, environments and projects it writes to. A connection's stash is checked against
  the instance the line feeds
- `resource:view` on the resources of each resource type, and view access to the projects of the instances that
  produced them. Without it, a resource's `instance` is null

With CloudWatch metrics, the AWS credentials need `cloudwatch:GetMetricData` and, for alarms,
`cloudwatch:DescribeAlarms`. CloudWatch bills `GetMetricData` for each metric it returns.

## Event destination

The automation reads its sources on an interval, and acts on no event. Every automation receives events from a
destination, so create one that sends nothing:

```bash
mass event destination create \
  --name stash-sync \
  --url https://automations.example.com/stash-sync/hooks/massdriver \
  --event-type deployment.completed \
  --condition 'false'
```

Copy the signing secret from the destination's **Overview** tab into `MASSDRIVER_SIGNING_SECRET_STASH_SYNC`.

## Run

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -e MASSDRIVER_ORGANIZATION_ID=acme \
  -e MASSDRIVER_API_KEY=md_... \
  -e MASSDRIVER_SIGNING_SECRET_STASH_SYNC=whsec_... \
  -e AWS_REGION=us-east-1 \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run stash-sync
```

## Limits

- The stash API is alpha. Its names start with `alpha` and can change.
- Each metric is one query for each resource each cycle, eight at a time. A query that takes longer than 30 seconds fails.
- A CloudWatch metric is often a few minutes behind. The automation uses the latest data point in the last three
  periods.
- The widget catalog is read once, at the first cycle that writes an `md/` key. After a change to the catalog,
  restart the automation.
