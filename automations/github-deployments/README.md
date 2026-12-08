# github-deployments

Show Massdriver deployments as [GitHub Deployments](https://docs.github.com/en/rest/deployments/deployments) in the
repository that holds the code of an instance.

The repository comes from the `github_repo` attribute, in the form `owner/name`. Massdriver attributes are set on
projects, environments, and components, and every instance below them gets them. Declare `github_repo` as a
custom attribute at the component scope, with one value for each repository, and set it on each component.

> [!NOTE]
> `github_repo` and `github_ref` are custom attributes you create in your organization. Massdriver doesn't
> define them; this automation reads them. Use any keys you like and set `github.repo_attribute` and
> `github.ref_attribute` to match.

## How it works

```mermaid
flowchart TD
  E["deployment.started<br>deployment.completed<br>deployment.failed<br>deployment.aborted"] --> C{"action is not PLAN,<br>github_repo is owner/name,<br>md-environment is set?"}
  C -- "no" --> X["Ignore"]
  C -- "yes" --> K{"GitHub deployment<br>in memory?"}
  K -- "no" --> F["GET /repos/{owner}/{repo}/deployments<br>task massdriver, 100 newest"]
  F -- "not found" --> R["GET /repos/{owner}/{repo}<br>default branch, when github_ref is empty"]
  R --> N["POST /repos/{owner}/{repo}/deployments"]
  F -- "found" --> S["alphaSetStashEntry<br>md/v1/source on the deployment"]
  N --> S
  S --> P{"deployment.started?"}
  K -- "yes" --> P
  P -- "yes" --> L["GET .../statuses?per_page=1<br>skip when already ended"]
  L --> ST["POST /repos/{owner}/{repo}/deployments/{id}/statuses"]
  P -- "no" --> ST
```

| | |
|---|---|
| Events in | `deployment.started`, `deployment.completed`, `deployment.failed`, `deployment.aborted` |
| Steered by | attributes `github_repo`, `github_ref`, `md-environment`, `md-project`; event metadata `deployment_action`; config `github.repo_attribute`, `github.ref_attribute`, `github.environment_name` |
| Massdriver API | `alphaSetStashEntry` (mutation), only with `MASSDRIVER_API_KEY` |
| Other APIs | GitHub REST `GET /repos/{owner}/{repo}`, `GET` and `POST /repos/{owner}/{repo}/deployments`, `GET` and `POST /repos/{owner}/{repo}/deployments/{id}/statuses` |
| Stash read | none |
| Stash written | `md/v1/source` on the deployment (immutable). `results.prefix` replaces `md/v1`. |

For each Massdriver deployment, the automation creates one GitHub deployment and adds a status at each step:

| Massdriver event | GitHub deployment status |
|---|---|
| `deployment.started` | `in_progress` |
| `deployment.completed` (`PROVISION`) | `success` |
| `deployment.completed` (`DECOMMISSION`) | `inactive` |
| `deployment.failed` | `failure` |
| `deployment.aborted` | `error` |

The automation skips `PLAN` deployments, and events without a valid repository or an `md-environment` attribute.

- The GitHub environment is the Massdriver environment, such as `prod`. Set `github.environment_name` to
  `project-environment` to use `api-prod` instead.
- The ref is the value of the `github_ref` attribute. Without it, the ref is the default branch of the repository.
- The GitHub deployment has the task `massdriver` and a payload with `massdriver_deployment_id`, `instance`,
  `bundle`, and `action`. Its description is the deployment message. Without a message, it is
  `Deploy of <instance> (<bundle>) by <person>`.
- Each status links to the deployment in the instance's history in Massdriver.
- GitHub does not merge the default branch into the ref and does not wait for commit checks, because the
  deployment already ran.

## Configuration

| Variable | |
|---|---|
| `MASSDRIVER_SIGNING_SECRET_GITHUB_DEPLOYMENTS` | Required. The `whsec_` signing secret of the event destination. `signing_secret_env` in the config names another variable. |
| `CONFIG_FILE` | The config file. Default: `/etc/massdriver-automations/config.yaml`. |
| `GITHUB_TOKEN` | Required, or the variable that `github.token_env` names. A GitHub token with the `Deployments: write` and `Metadata: read` repository permissions (fine-grained), or the `repo_deployment` scope (classic). |
| `MASSDRIVER_API_KEY` | An `md_` access token of a service account. Turns on the [source result](#results-in-the-stash). |
| `MASSDRIVER_ORGANIZATION_ID` | Your organization's identifier. Required with `MASSDRIVER_API_KEY`. |
| `MASSDRIVER_URL` | The URL of your Massdriver installation. Default: `https://api.massdriver.cloud`. |

`PORT`, `LOG_FORMAT`, and `LOG_LEVEL` are in the [common settings](../../README.md#common-settings).

The config is the `github-deployments` section of the [config file](../../README.md#config-file). [`config.example.yaml`](config.example.yaml) has every key, with comments. An unknown key stops the automation at start.

| Key | Default | |
|---|---|---|
| `github.api_url` | `https://api.github.com` | For GitHub Enterprise Server, `https://<host>/api/v3`. |
| `github.token_env` | `GITHUB_TOKEN` | The variable that holds the GitHub token. |
| `github.repo_attribute` | `github_repo` | The attribute that names the repository. |
| `github.ref_attribute` | `github_ref` | The attribute that names the ref. |
| `github.environment_name` | `environment` | `environment` or `project-environment`. |
| `massdriver.app_url` | `https://app.massdriver.cloud` | The Massdriver UI, for the status links. |
| `results.prefix` | `md/v1` | The start of the [result](#results-in-the-stash) keys. |

Every key is optional.

## Results in the stash

Entries in a deployment's stash are immutable: they record what already happened, and when Massdriver sends an event again, the first value stays.

With `MASSDRIVER_API_KEY` set, the automation writes the commit that GitHub resolved the ref to, when it creates or
finds the GitHub deployment:

| Key | Stash | Label | Value |
|---|---|---|---|
| `md/v1/source` | The deployment | Source | `{"repo": "acme/api", "ref": "main", "commit": "a41c9e2...", "url": "https://github.com/acme/api/commit/a41c9e2..."}`. `url` is left out when GitHub returns no commit, or when `github.api_url` is neither `https://api.github.com` nor a GitHub Enterprise Server `/api/v3` URL. |

The keys become widgets once the server's widget catalog has them. Until then, the server rejects an `md/` key that is not in the catalog. Set `results.prefix` to a prefix outside `md/`, such as `results/v1`, to see each result as a metadata row with its label meanwhile. A failed write is logged at `warn` and never fails the event, so Massdriver does not send it again. A deployment entry that is already set stays, and is logged at `debug`.

The service account needs `stash:write` on the instances. Without `MASSDRIVER_API_KEY`, the automation does not call the Massdriver API.

## Event destination

Requires [mass](https://docs.massdriver.cloud/reference/cli/overview) 2.6.0 or later.

```bash
mass event destination create \
  --name github-deployments \
  --url https://automations.example.com/github-deployments/hooks/massdriver \
  --event-type deployment.started \
  --event-type deployment.completed \
  --event-type deployment.failed \
  --event-type deployment.aborted \
  --condition '.data.metadata.deployment_action != "PLAN" and (.data.attributes.github_repo // "") != ""'
```

If you change `github.repo_attribute`, change `github_repo` in the condition too.

Copy the signing secret from the destination's **Overview** tab into `MASSDRIVER_SIGNING_SECRET_GITHUB_DEPLOYMENTS`.

## Run

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -e MASSDRIVER_SIGNING_SECRET_GITHUB_DEPLOYMENTS=whsec_... \
  -e GITHUB_TOKEN=github_pat_... \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run github-deployments
```

## Limits

- The automation handles one event at a time, so a `started` and a `completed` event that arrive together make
  one GitHub deployment.
- It remembers the GitHub deployment of each Massdriver deployment in memory. After a restart, it finds the
  deployment in the 100 newest `massdriver` deployments of the environment. Run one replica.
- A `started` event that arrives after the deployment ended adds no status.
- A GitHub error, or no answer within 8 seconds, returns `500`, so Massdriver sends the event again.
- Custom attribute keys allow only letters, digits, and underscores, so the keys use underscores. A custom attribute has a fixed list of values. Add each repository and ref to that list.
- GitHub marks older successful deployments in the same environment as inactive. Two components that use one
  repository and one environment replace each other's active deployment. Use separate repositories, or set
  `github.environment_name: project-environment` when the components are in different projects.
- Authentication is by token. GitHub App authentication is not supported.
