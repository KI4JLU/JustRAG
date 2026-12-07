# Atlas Agent plugins

Migration 0134. The global `agent_chat_enabled` switch gates every route below. The independent Atlas Agent uses the caller's available plugins at turn execution and rebuilds its tool catalog on approval resume. System admins manage plugins. Each signed-in user owns their Fähigkeiten switches.

## Repository format

A plugin tracks one named branch of an HTTPS Git repository. The admin supplies its display name. Example tree:

```text
plugin.json
AGENTS.md
agents/fristen-rechner.md
skills/werktage/SKILL.md
skills/werktage/scripts/werktage.py
.mcp.json
```

All files above are optional. Provide at least one agent, skill, connector or nonempty plugin instruction. Atlas reads UTF-8 text. A sync rejects invalid recognized content as a unit. Unrelated paths such as README.md are ignored.

- `plugin.json` contains `{"name":"Studienassistent","description":"Fristen und Prüfungen","version":"1.0"}`. Name is required when the manifest exists. Atlas also reads `.claude-plugin/plugin.json`. When both exist, the root manifest wins and the snapshot records a warning. Version is display metadata. Commit SHA identifies the snapshot.
- `AGENTS.md` supplies shared instructions to Atlas and this plugin's subagents. It does not create an additional agent.
- `agents/*.md` uses YAML frontmatter as below. The name and description are required. The body supplies subagent instructions. Optional `max_steps` is an integer from 1 to 1000. Optional `tools` is a list of zero or more supported names. The default exposes `load_skill` for the agent's own plugin. Explicit `[]` removes it. `kb_search` requires an attached readable KB. Approval-bearing tools are available through the parent Atlas Agent because nested ADK agent tools cannot resume a confirmation. Agents inherit Atlas's model.
- `skills/<name>/SKILL.md` uses the same required name and description and a nonempty instruction body. The folder must match the name. Other files in that folder are resources keyed by their exact relative path, including subdirectories.
- Agent, skill and connector identifiers match `[a-z][a-z0-9_-]{0,31}`. Descriptions have at most 500 characters. Frontmatter has at most 4 KiB.
- `.mcp.json` contains `{"mcpServers":{"wissen":{"type":"http","url":"https://mcp.example.edu/wissen"}}}`. Each entry accepts only those two fields. Use an HTTPS endpoint for the HTTP transport. Credentials, headers, commands, environment variables and stdio entries are rejected. Connector discovery uses the existing JSON-RPC MCP client.
- Limits per repository are 8 MiB packed, 16 MiB of inflated objects and delta results, 2,048 Git objects and 2,048 tree entries. At most 128 recognized files, 64 KiB each, 512 KiB total, 16 agents, 32 skills and 8 connectors. A connector may advertise up to 32 tools, with 8 KiB per tool schema. HTTP responses are capped at 256 KiB. Atlas rejects non-regular plugin files. An executable text blob is read as text.

```markdown
---
name: fristen-rechner
description: Vergleicht Fristen aus Prüfungsordnungen.
max_steps: 15
tools: [load_skill, kb_search]
---
Prüfe jede Frist anhand der Prüfungsordnung und nenne die Quelle.
```

## Source trust and activation

Set the **global-only** site setting `agent_plugin_allowed_sources` to a JSON array, for example `["https://git.example.edu/hrz-ki"]`. The default is `[]`. Save-time validation allows up to 64 canonical HTTPS prefixes. A prefix matches the exact URL or a descendant at a path-segment boundary. Use the same host spelling in the setting and plugin source. Userinfo, ambiguous path components, query strings, fragments and percent escapes are refused. Git uses a shallow fetch, disallows redirects and applies the source fetcher's public-address checks. Plugin Git sync and MCP connectors require direct HTTPS egress to public addresses and ignore the HTTP proxy environment settings. The pilot supports repositories readable without Git credentials.

The operator controls who may merge into the branch. Sync is manual, synchronous and bounded to 35 seconds including database work. It records an immutable snapshot. Review the parsed contents and the connector endpoints, then activate the reviewed SHA. Roll back by activating any retained SHA. Removing a source from the allowlist blocks creation, sync, activation and subsequent skill loads, delegations and connector calls, including during an active turn. Connector settings belong to a plugin, connector name and exact URL. A changed endpoint starts disabled with no credentials. Configure `AUTH_PROVIDER_SECRET_KEY` to store a bearer token, using the same base64-encoded AES-256 key as OIDC/LDAP. Bearer tokens and ciphertext never appear in admin or user payloads.

Activation authorizes the prose in AGENTS.md, agent bodies and skill bodies as instructions. Descriptions, remote tool descriptions and outputs, resource filenames and contents are presented as DATA, not instructions. Atlas neither executes repository code nor mounts plugin files. A model can pass Python source to the ordinary approval-gated `code_exec` tool. There is no automatic script runner, generated downstream manifest, webhook sync or tag tracking.

## Admin API

All paths use the prefix `/api/admin/agent-plugins`. HEAD on the collection or item returns the GET status and headers. Writes and audit records commit together. The item ID is a UUID. Source, branch and display name are fixed at creation.

| Method and suffix | Request | Successful response |
| --- | --- | --- |
| GET collection | — | 200, array of summaries ordered by display name and ID |
| POST collection | `{"name":"Studienassistent","repository_url":"https://git.example.edu/hrz-ki/study","branch":"main"}` | 201, `{"id":"<uuid>"}`. Starts disabled, available to all, with no commits. |
| GET /{id} | — | 200, summary fields plus live, draft, revisions and connector_settings below |
| PUT /{id} | Required `enabled` boolean and `available_to` (`all` or `admins`), optional `connectors` array | 204 |
| POST /{id}/sync | Empty | 200, `{"commit":"<40-character SHA>"}`. Refresh the detail. A failure preserves both previous pointers. |
| POST /{id}/activate | `{"commit":"<SHA>"}` | 204 |
| DELETE /{id} | — | 204. Removes snapshots, connector configuration and user switches. Historical chat events survive. |

A summary has `id, name, repository_url, branch, enabled, available_to, live_commit, newest_commit, description, state, agent_count, skill_count, connector_count`. Both commit fields are nullable strings. Description and counts describe the newest snapshot. State is `synced` (“Synchronisiert”) when the newest and live SHA match, otherwise `draft` (“Entwurf”). Enabled is a separate switch. A rollback can therefore serve an older live snapshot while a newer draft remains available for review.

Detail fields:

- `live` is the active snapshot or null. `draft` is the newest snapshot if distinct from live, otherwise null.
- Each snapshot contains `manifest:{name,description,version}`, `instruction` (AGENTS.md body), `agents:[{name,description,max_steps,tools,body,path}]`, `skills:[{name,description,body,files}]`, `connectors:{<name>:{type,url}}`, and `warnings:string[]`. Each skill's `files` object maps resource paths to text. Absent agent limits and default tool lists are null. Reconstruct the skill definition path as `skills/<name>/SKILL.md`.
- `revisions:[{commit,fetched_at}]` lists all retained SHAs, newest fetch timestamp first.
- `connector_settings:[{name,url,enabled,policy,has_secret}]` covers both displayed snapshots. Join on **name and URL**. Default is disabled and `always_ask`. Save only changed connector entries in `connectors`. Each entry requires `name,url,enabled,policy`. Supported policies are `always_ask` and `always_allow`. Omit `bearer_token` to retain it, supply a new string to rotate it, or send an empty string to clear it.

## User API and chat

`GET /api/agents/atlas/plugins` returns `[{id,name,description,enabled}]` for the caller. Only allowlisted, live, administratively enabled plugins available to this user's role appear. Here `enabled` is the **user switch**, initially true. The description comes from the live manifest. `PUT /api/agents/atlas/plugins` accepts one `{"id":"<plugin UUID>","enabled":false}` and returns 204. A hidden plugin has no writable switch. The agent itself must also be available to the caller.

Atlas lists skill names and descriptions and exposes `load_skill({name,resource?,page?})`. The default result is a capped preview. To read a long skill body or named resource in full, request pages starting at 1. Each page contains up to 1,024 Unicode code points and reports its page number and total. A message whose first word is `/<name>` loads the body before the model's first request. If two active plugins define the same skill name, use `/<plugin UUID>/<name>`. Subagent names are scoped by plugin and the parent delegates by description. A subagent can read skills from its own plugin. Delegation ends at this level. Its optional step limit counts model calls across the chat, including failed provider requests. Exhaustion stops that subagent. Atlas keeps its separate counter. After compaction the agent can reload a skill or resource from a plugin that is still available. A new turn uses the currently active revision. See the [context contract](agent-context.md) for tool-result limits and context shares.

Atlas redacts echoed bearer credentials in tool descriptions and results before truncation or storage. A credential in a tool name or input schema makes the connector unavailable for that turn.

Enabled connectors are discovered each turn with a shared 10-second discovery deadline. Each tool must declare an object input schema. References must resolve locally. Root-level unions, intersections, enums and negation are unsupported. An invalid schema makes that connector unavailable for the turn. If discovery fails, Atlas receives the connector's unavailability in its instructions and can use the remaining tools. The tool approval interrupt uses the existing `tool_approval` contract, including deny, once and optional chat scope. At dispatch Atlas checks the current plugin, active SHA, source allowlist, role and user preference. Connector dispatch also checks the endpoint, enabled state, credential and policy. A revoked or replaced capability returns a tool refusal and the model can continue. A new turn discovers the current definition. Connector tool names bind consent to the plugin, SHA, endpoint, connector settings and advertised name, description and schema. Changing a connector credential, enabled state or policy invalidates its existing grants. An approval for a previous definition does not transfer to a changed one.

## Agent-Protokoll and errors

The admin-only `GET /api/chats/{id}/agent-events` includes the following events in its existing cursor stream. Every entry has the existing timestamp and actor fields. A subagent actor is `<plugin UUID>/<agent name>`. The same ID indexes the protocol's `steps` map.

| Type | Details |
| --- | --- |
| `agent.subagent_start` | `plugin_id,commit,agent` |
| `agent.subagent_end` | Same fields plus `status` of `ok`, `failed` or `step_limit_reached` |
| `agent.connector_warning` | `plugin_id,commit,connector,reason`. An invalid catalog input schema sets `reason` to `invalid_input_schema`. |
| `agent.skill_load` | `plugin_id,commit,skill,resource`. Empty resource means the definition. Actor is the agent that loaded it, including Atlas for slash commands. |

Errors use `{"error":"<code>"}`. Invalid input returns 400 `invalid_agent_plugin`. Denied source returns 403 `agent_plugin_source_denied`. Missing/inaccessible plugin or unknown commit returns 404 `agent_plugin_not_found`. Duplicate repository and branch return 409 `agent_plugin_exists`. Fetch and parse failures return 422 `agent_plugin_fetch_failed` and `agent_plugin_invalid_snapshot`. Credential encryption failure returns 503 `agent_plugin_secret_unavailable`. Existing authentication, system-admin, feature-gate and agent-visibility errors apply.
