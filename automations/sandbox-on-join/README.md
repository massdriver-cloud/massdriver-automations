# sandbox-on-join

When a person joins a configured group, fork a template environment for them. When they leave, decommission
the fork and, if configured, delete it.

## How it works

```mermaid
flowchart TD
  A["group_membership.added"] --> C1["AccountGroups query<br>Sandboxes query"]
  C1 -- "still in the group,<br>no sandbox from this template" --> I["EnvironmentIds query<br>first free identifier"]
  I --> F["forkEnvironment mutation<br>attributes owner and sandbox=true"]
  F -- "deploy: true" --> D["deployEnvironment mutation"]
  B["group_membership.removed"] --> C2["AccountGroups query<br>Sandboxes query"]
  C2 -- "no other group gives the template" --> K{"instance PROVISIONED or FAILED?"}
  K -- "yes" --> DC["decommissionEnvironment mutation"]
  K -- "no, and deleteAfterDecommission" --> DEL["deleteEnvironment mutation"]
  DC -. "deployment.completed DECOMMISSION<br>attribute sandbox=true" .-> E["Environment query<br>MembersByEmail query<br>AccountGroups query"]
  E -- "nothing active, owner not in the group,<br>deletable, deleteAfterDecommission" --> DEL
```

| | |
|---|---|
| Events in | `group_membership.added`, `group_membership.removed`, `deployment.completed` with `deployment_action` `DECOMMISSION` and attribute `sandbox=true` |
| Steered by | config `sandboxes[]` (`group`, `project`, `environment`, `deploy`, `deleteAfterDecommission`, `copy*`), environment attributes `owner` and `sandbox` |
| Massdriver API | `groups`, `organization.members`, `environments`, `environment` (queries), `forkEnvironment`, `deployEnvironment`, `decommissionEnvironment`, `deleteEnvironment` (mutations) |
| Other APIs | none |
| Stash read | none |
| Stash written | none |

The fork gets two attributes:

- `owner=<email>`, the email of the person
- `sandbox=true`

> [!NOTE]
> `owner` and `sandbox` are custom attributes, not Massdriver features. This automation sets them on each fork,
> and the event destination reads `sandbox`. See [Configuration](#configuration) for when you must create them first.

The fork identifier comes from the local part of the email, lowercased, with every character other than `a-z`
and `0-9` removed, and cut to 20 characters. An email with none of those characters gets `sandbox`.
`Sam.Lee@example.com` in project `api` gets `api-samlee`. When the project already has that environment, the
first free one of `samlee2` to `samlee99` is used. The fork's name is the person's name and the identifier, such as
`Sam Lee (samlee)`.

A person gets one sandbox for each template. When they join a group and already have a sandbox from the same
template, nothing happens.

When a person leaves a group, every sandbox they own from that group's templates is decommissioned, unless
another of their groups gives them the same template. A sandbox with no `PROVISIONED` or `FAILED` instances
is deleted right away if `deleteAfterDecommission` is set.

Each instance that finishes a `DECOMMISSION` sends a `deployment.completed` event. The sandbox is deleted when
all of these are true:

- a rule for its template sets `deleteAfterDecommission`
- it has no `PROVISIONED` or `FAILED` instances
- its owner is in no group that gives its template
- Massdriver reports it as deletable

A sandbox that the owner decommissions while still in the group is kept.

Before each action, the automation reads the person's current groups from the API. Events that arrive out of
order or twice do not fork or tear down a second time.

The automation ignores service accounts that join a group.

## Configuration

| Variable | |
|---|---|
| `MASSDRIVER_SIGNING_SECRET_SANDBOX_ON_JOIN` | Required. The `whsec_` signing secret of the event destination. `signing_secret_env` in the config names another variable. |
| `MASSDRIVER_ORGANIZATION_ID` | Required. Your organization's identifier. |
| `MASSDRIVER_API_KEY` | Required. An `md_` access token of a service account. |
| `MASSDRIVER_URL` | The URL of your Massdriver installation. Default: `https://api.massdriver.cloud`. |
| `CONFIG_FILE` | The config file. Default: `/etc/massdriver-automations/config.yaml`. |

`PORT`, `LOG_FORMAT`, and `LOG_LEVEL` are in the [common settings](../../README.md#common-settings).

The config is the `sandbox-on-join` section of the [config file](../../README.md#config-file). [`config.example.yaml`](config.example.yaml) has every key, with comments. An unknown key stops the automation at start.

| Key | Default | |
|---|---|---|
| `sandboxes[].group` | | Required. The group name, as shown in Massdriver, or the group ID. |
| `sandboxes[].project` | | Required. The project of the template environment. Forks go into the same project. |
| `sandboxes[].environment` | | Required. The template environment. |
| `sandboxes[].deploy` | `false` | Deploy the fork after it is created. |
| `sandboxes[].deleteAfterDecommission` | `false` | Delete the fork after the person leaves and its decommission completes. |
| `sandboxes[].copyEnvironmentDefaults` | `false` | Copy the template's environment defaults. |
| `sandboxes[].copySecrets` | `false` | Copy the secrets of the template's instances. |
| `sandboxes[].copyRemoteReferences` | `false` | Copy the template's remote references. |

At least one rule is required. A group can have more than one rule.

The service account needs:

- `project:view` on the template's project and `environment:create` for environments with the attributes
  `owner` and `sandbox`
- `environment:deploy`, `environment:decommission`, and `environment:delete` on the forks
- with the `copy*` options: `resource:view` and a resource grant for each copied environment default and remote
  reference, and `instance:configure` on each template instance with secrets

If your organization declares any custom attributes, at any scope, Massdriver accepts only declared keys with
declared values on an environment. Declare `owner` at the `ENVIRONMENT` scope with the email of every person who can
get a sandbox, and `sandbox` with the value `true`. Without them, every fork fails with the message `rollback`. An
organization with no custom attributes accepts any key and value.

## Event destination

```bash
mass event destination create \
  --name sandbox-on-join \
  --url https://automations.example.com/sandbox-on-join/hooks/massdriver \
  --event-type group_membership.added \
  --event-type group_membership.removed \
  --event-type deployment.completed \
  --condition '((.type | startswith("group_membership.")) and .data.entity.account_id != null and .data.entity.group_name == "Developers") or (.type == "deployment.completed" and .data.metadata.deployment_action == "DECOMMISSION" and .data.attributes.sandbox == "true")'
```

List each configured group in the condition, for example
`(.data.entity.group_name | IN("Developers", "Contractors"))`, or `.data.entity.group_id` for a group named by ID. Do not set `--attribute`: group membership events
have no attributes, so an attribute filter drops them.

Copy the signing secret from the destination into `MASSDRIVER_SIGNING_SECRET_SANDBOX_ON_JOIN`.

## Run

```bash
docker run -p 8080:8080 \
  -v "$PWD/config.yaml:/etc/massdriver-automations/config.yaml:ro" \
  -e MASSDRIVER_ORGANIZATION_ID=acme \
  -e MASSDRIVER_API_KEY=md_... \
  -e MASSDRIVER_SIGNING_SECRET_SANDBOX_ON_JOIN=whsec_... \
  ghcr.io/massdriver-cloud/massdriver-automations:0.4 run sandbox-on-join
```

## Limits

- Duplicate events are dropped by id for one hour, in memory. Run one replica.
- The automation responds before it forks, deploys, decommissions, or deletes. A failed call is logged, and
  Massdriver does not retry it.
- Deleting a group does not send `group_membership.removed` for its members. Their sandboxes stay.
- A person who joins a group before they register gets their sandbox when they accept the invitation.
- A decommission that fails leaves a `FAILED` instance, and the sandbox is not deleted. Decommission it again to
  finish the teardown.
- The owner is matched by email. When a person changes their email, the old sandbox is not found.
