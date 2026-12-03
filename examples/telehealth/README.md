# Telehealth example

Configs for Tendwell Health, a telehealth company with three teams and an app each: Visits (booking and
reminders), Care (charting), and Billing (claims). Each app has a `dev` and a `prod` environment.

Each file is a config file with one automation's section. To run several automations in one process, put their
sections in one file:

```bash
cat autodeploy-downstream.yaml rollback-on-failure.yaml drift.yaml > config.yaml
CONFIG_FILE=config.yaml massdriver-automations run
```

| Config | What it does for Tendwell |
|---|---|
| [autodeploy-downstream](autodeploy-downstream.yaml) | Dev apps redeploy when a database, queue, or bucket they use changes. Prod gets a proposal for a person to approve. |
| [rollback-on-failure](rollback-on-failure.yaml) | A failed deploy of an app goes back to its last good deployment, unless the rollback would delete or replace a resource. |
| [drift](drift.yaml) | Prod is checked every night, and drift becomes a proposal that restores the deployed configuration. Dev is checked on request. |
| [freeze-guard](freeze-guard.yaml) | Prod changes wait for West Coast business hours. Platform Engineering stays exempt for overnight fixes. |
| [sandbox-on-join](sandbox-on-join.yaml) | Each person who joins a team gets a sandbox environment, deleted when they leave. |
| [statuspage](statuspage.yaml) | A status page for dev and one for prod, with the components patients and clinicians use. |
| [audit-archiver](audit-archiver.yaml) | Every event, as one JSON file, on disk. |
| [scorecards](scorecards.yaml) | Each prod instance is scored for production readiness: no drift, alarms in place and quiet, deployed from a commit, Checkov clean, tests passed, no critical vulnerabilities, recently deployed, and owned. Each prod environment lists how it differs from dev. |
| [stash-sync](stash-sync.yaml) | A live Postgres migration on the billing-dev canvas: banners, replication lag, health dots, and traffic moving from the old database to the new one. With no cloud access. |
| [stash-sync-incident](stash-sync-incident.yaml) | The billing-dev ledger slows down, fails, and recovers. |
| [stash-sync-rollout](stash-sync-rollout.yaml) | A security fix rolls out to billing-dev, then billing-prod. |
| [stash-sync-steady](stash-sync-steady.yaml) | Healthy traffic and usage on every billing-dev instance. |
| [router](router.yaml) | Prints deploys, proposals, alarms, and team changes to the terminal, in color. |

> [!NOTE]
> `autodeploy` and `autorollback` are custom attributes Tendwell created in its organization. Massdriver doesn't
> define them; the automations read them. Tendwell sets `autodeploy=true` and `autorollback=auto` on its app
> components.

The tests load every file here, so they stay valid.
