# Atlas Agent plugins

Migrations 0148, 0150 and 0152. The global `agent_chat_enabled` switch gates every route below. The independent Atlas Agent uses the caller's available plugins at turn execution and rebuilds its tool catalog on approval resume. System admins manage plugins. Each signed-in user owns their Fähigkeiten switches.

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

- `plugin.json` contains `{"name":"Studienassistent","description":"Fristen und Prüfungen","version":"1.0"}`. Name is required when the manifest exists. Other fields of a Claude Code manifest (`author`, `homepage`, `keywords`, …) are ignored; a repeated top-level key is refused. Atlas also reads `.claude-plugin/plugin.json`. When both exist, the root manifest wins and the snapshot records a warning. Version is display metadata. Commit SHA identifies the snapshot.
- `AGENTS.md` supplies shared instructions to Atlas and this plugin's subagents. It does not create an additional agent.
- `agents/*.md` uses YAML frontmatter as below. The name and description are required. The body supplies subagent instructions. Optional `max_steps` is an integer from 1 to 1000. Optional `tools` is a list of zero or more supported names, as a YAML list or Claude's comma-separated string (`tools: Read, Grep`). The default exposes `load_skill`, `Read`, `Glob` and `Grep` for the agent's own plugin's skills and the chat's [workspace](agent-chat.md#the-chats-workspace), which all agents of a chat share. `Write`, `Edit` and `Bash` change the workspace and have to be listed. Explicit `[]` (or an empty string) removes them. Supported: `load_skill`, `Read`, `Glob`, `Grep`, `kb_search`, `web_search`, `web_fetch`, `TodoWrite`, `Write`, `Edit`, `Bash`, `code_exec` (case-sensitive; another name keeps the plugin invalid, `AskUserQuestion` too: a subagent cannot pause to ask the user). Upgrade note: a live plugin whose agent omits `tools` gets `Read`, `Glob` and `Grep` with the release that adds them, without a new activation; they read the skills `load_skill` already exposed to it and the chat's own workspace. `kb_search` requires an attached readable KB. The agent gets only those of its tools that Atlas offers in the turn (not blocked, available). When one of them asks for approval at Atlas's level, the delegation asks once and names the tools; inside, they run without asking, because nested ADK agent tools cannot resume a confirmation ([agent tools](agent-chat.md#agent-tools-and-approval-levels)). Agents inherit Atlas's model.
- `skills/<name>/SKILL.md` uses the same required name and description and a nonempty instruction body. The folder must match the name. Other files in that folder are resources keyed by their exact relative path, including subdirectories.
- Frontmatter keys Atlas does not use are ignored, so a skill or agent written for Claude loads unchanged: `license`, `allowed-tools`, `metadata`, `compatibility`, `version` on a skill, `model`, `color` on an agent, and any other. A key repeated in the same frontmatter (in any letter case) is refused.
- Agent, skill and connector identifiers match `[a-z][a-z0-9_-]{0,31}`. Descriptions have at most 1,024 characters, as in Agent Skills. Frontmatter has at most 4 KiB.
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

## Uploaded plugins

Instead of a repository, a system admin can upload a zip. The plugin is then **upload-backed** for good: `source` is `upload`, `repository_url` and `branch` are null, and it has no credential, webhook, nightly sync or auto-activation. A Git-backed plugin (`source:"git"`) never takes an upload. The zip holds either

- **one skill**: `SKILL.md` with its resources, at the root or inside one top folder, as Claude exports a skill (`literature-review/SKILL.md`, `literature-review/references/researcher.md`). It becomes `skills/<name>/…` with the name from the frontmatter, so the folder name does not matter; or
- **a plugin tree** in the repository format above (`plugin.json`, `.claude-plugin/plugin.json`, `AGENTS.md`, `agents/`, `skills/`, `.mcp.json`), at the root or inside one top folder. Other paths are ignored and not unpacked.

A `SKILL.md` at the root or in the one top folder wins, even in a folder named `skills/` or `agents/`, so a skill may keep its own `agents/` folder as resources. The upload goes through the same parser and limits as a sync: at most 8 MiB packed, 2,048 zip entries, and the per-file, total and count limits above, UTF-8 text only. Entry names must be clean relative paths (no `..`, absolute paths, backslashes, colons or NUL); symlinks, devices and other non-regular entries, encrypted entries and duplicate names refuse the whole zip, as do ZIP64 archives and data before the archive (a self-extracting zip). The central directory is counted before it is read. Only recognized files are inflated, each stopped at 64 KiB, so a compression bomb fails at the limit. `__MACOSX/` and `.DS_Store` entries are skipped.

The revision is the **content hash**: the lowercase hex SHA-256 (64 characters, a Git commit has 40) over the normalized paths and contents, so the same files give the same revision whatever the zip's timestamps. An upload is stored as a draft (`newest_commit`), reviewed and activated like a synced commit, and earlier uploads stay as revisions for rollback. Uploading the live content again reports `unchanged`. Uploads need no entry in `agent_plugin_allowed_sources` — the admin is the source — but activation carries the same trust: AGENTS.md, agent and skill bodies become instructions; descriptions, resource names and contents stay DATA. Every runtime check (skill load, delegation, connectors, script runs) treats an uploaded plugin as allowed and still checks the plugin, its live revision, role and user switch.

| Method and path | Request | Successful response |
| --- | --- | --- |
| POST `/api/admin/agent-plugins/upload` | `multipart/form-data`: `file` (the zip), optional `name` (display name, at most 100 characters; default: the manifest name, the only skill's name, else the zip's file name) | 201, `{"id":"<uuid>","commit":"<64 hex>"}`. Starts disabled and available to all, with the upload as draft. |
| POST `/api/admin/agent-plugins/{id}/upload` | `multipart/form-data`: `file` only | 200, `{"id":"<uuid>","commit":"<64 hex>"}`. The upload becomes the newest revision. |

Both routes take 10 uploads per minute per admin. A refused upload writes nothing: 400 `invalid_agent_plugin` for a request that is not multipart, has no `file`, unknown or repeated fields, a `name` on a revision, or a Git-backed plugin; 413 `agent_plugin_upload_too_large` above 8 MiB; 422 `agent_plugin_invalid_snapshot` for anything the archive reader or the parser refuses, as for an invalid sync. On an upload-backed plugin, `POST /sync` and the webhook-secret routes return 400, and an item PUT with `repository_url`, `branch`, `credential`, `sync_schedule` or `auto_activate` returns 400. Audit records use `agent_plugin.upload` with `commit,status,filename` (and `name` on creation); `last_sync_trigger` is `upload`.


## Skills that ship with Atlas

Folders under `go-backend/internal/agentplugin/platform/` are plugin trees in the repository format above and part of the server binary. At startup the server writes each one into the plugin tables (`harness_plugins.platform_key` is its folder name), so it is listed, switched, loaded and called as `/name` like every other plugin. `source` is `platform`; `repository_url` and `branch` are null, and no allowlist entry is needed.

- It starts enabled for everyone. An admin's `enabled` and `available_to` and the users' own switches survive an update; the content is replaced and live at once, without review, and has one revision.
- An item PUT takes only `enabled` and `available_to`. DELETE, `/sync`, `/activate`, `/upload` and the webhook routes return 400 `invalid_agent_plugin`: switch it off instead.
- A plugin that a release no longer contains is hidden from the next start on; its switches are kept in case it returns.
- An uploaded or synced skill with the same name stays usable; both are then addressed as `<plugin UUID>/<name>`.

`deep-research` is the first: it plans a research task, starts several researchers at once (`Agent`), keeps their notes in the chat's workspace and sends the report as a file (`SendUserFile`). Its text is Atlas's own and follows the steps of Claude's skill of that name: keep the two in step when one changes.

## Source trust and activation

Set the **global-only** site setting `agent_plugin_allowed_sources` to a JSON array, for example `["https://git.example.edu/hrz-ki"]`. The default is `[]`. Save-time validation allows up to 64 canonical HTTPS prefixes. A prefix matches the exact URL or a descendant at a path-segment boundary. Use the same host spelling in the setting and plugin source. Userinfo, ambiguous path components, query strings, fragments and percent escapes are refused. Git uses a shallow fetch, disallows redirects and applies the source fetcher's public-address checks. Plugin Git sync and MCP connectors require direct HTTPS egress to public addresses and ignore the HTTP proxy environment settings. Private repositories accept a write-only HTTPS Basic credential.

The operator controls who may merge into the branch. Manual sync runs in the request. Nightly and webhook sync run in the worker. All three serialize on the plugin row and bound the fetch to 25 seconds within a 35-second operation. It records an immutable snapshot. Review the parsed contents and the connector endpoints, then activate the reviewed SHA. Roll back by activating any retained SHA. Removing a source from the allowlist blocks creation, sync, activation and subsequent skill loads, delegations and connector calls, including during an active turn. Connector settings belong to a plugin, connector name and exact URL. A changed endpoint starts disabled with no credentials. Configure `AUTH_PROVIDER_SECRET_KEY` to store a bearer token, using the same base64-encoded AES-256 key as OIDC/LDAP. Bearer tokens and ciphertext never appear in admin or user payloads.

Activation authorizes the prose in AGENTS.md, agent bodies and skill bodies as instructions. Descriptions, remote tool descriptions and outputs, resource filenames and contents are presented as DATA, not instructions. Atlas can run an activated skill’s Python script in a fresh sandbox after user approval. The repository format tracks branches. Generated downstream manifests and tag tracking remain outside this format.

## Admin API

All paths use the prefix `/api/admin/agent-plugins`. HEAD on the collection or item returns the GET status and headers. Writes and audit records commit together. The item ID is a UUID. The display name is supplied at creation. The item update accepts source and branch changes.

| Method and suffix | Request | Successful response |
| --- | --- | --- |
| GET collection | — | 200, array of summaries ordered by display name and ID |
| POST collection | `{"name":"Studienassistent","repository_url":"https://git.example.edu/hrz-ki/study","branch":"main"}` | 201, `{"id":"<uuid>"}`. Starts disabled, available to all, with no commits. |
| GET /{id} | — | 200, summary fields plus live, draft, revisions and connector_settings below |
| PUT /{id} | Optional `enabled` boolean, `available_to` (`all` or `admins`), `connectors` array and source/sync fields below | 204 |
| POST /{id}/sync | Empty | 200, `{"commit":"<40-character SHA>"}`. Refresh the detail. A failure preserves both previous pointers. |
| POST /{id}/activate | `{"commit":"<SHA>"}` (40 hex for Git, 64 hex for an upload) | 204 |
| POST /{id}/webhook-secret | Empty | 200, `{"secret":"<base64url>"}`. Enables push sync or rotates the secret. |
| DELETE /{id}/webhook-secret | Empty | 204. Disables push sync and invalidates queued deliveries. |
| DELETE /{id} | — | 204. Removes snapshots, connector configuration and user switches. Historical chat events survive. |

A summary has `id, name, source, repository_url, branch, enabled, available_to, live_commit, newest_commit, description, state, agent_count, skill_count, connector_count`. Both commit fields are nullable strings. Description and counts describe the newest snapshot. State is `synced` (“Synchronisiert”) when the newest and live SHA match, otherwise `draft` (“Entwurf”). Enabled is a separate switch. A rollback can therefore serve an older live snapshot while a newer draft remains available for review.

Detail fields:

- `live` is the active snapshot or null. `draft` is the newest snapshot if distinct from live, otherwise null.
- Each snapshot contains `manifest:{name,description,version}`, `instruction` (AGENTS.md body), `agents:[{name,description,max_steps,tools,body,path}]`, `skills:[{name,description,body,files}]`, `connectors:{<name>:{type,url}}`, and `warnings:string[]`. Each skill's `files` object maps resource paths to text. Absent agent limits and default tool lists are null. Reconstruct the skill definition path as `skills/<name>/SKILL.md`.
- `revisions:[{commit,fetched_at,validation_error}]` lists retained SHAs for the current source, newest fetch timestamp first. Valid revisions have a null validation error.
- `connector_settings:[{name,url,enabled,policy,has_secret}]` covers both displayed snapshots. Join on **name and URL**. Default is disabled and `always_ask`. Save only changed connector entries in `connectors`. Each entry requires `name,url,enabled,policy`. Supported policies are `always_ask` and `always_allow`. Omit `bearer_token` to retain it, supply a new string to rotate it, or send an empty string to clear it.

## Credentials and automatic sync

Creation accepts `credential`, `sync_schedule`, and `auto_activate` alongside the existing name, repository URL and branch. All are optional. An item PUT accepts the same settings individually. Omitted values are retained.

```json
{
  "credential": {"username":"gitlab+deploy-token-42","token":"<token>"},
  "sync_schedule":"nightly",
  "auto_activate":false
}
```

- Omit the credential to keep it. Send `{"credential":{"token":""}}` or `{"credential":""}` to clear it. A token can contain up to 4,096 bytes and the optional username up to 255 bytes. Token-only access uses the nonempty username `oauth2` for GitLab access tokens and GitHub PATs. Use the assigned username for a deploy token. Both fields share one AES-GCM ciphertext under `AUTH_PROVIDER_SECRET_KEY`. Use a read-only token scoped to the repository.
- Set `repository_url` or `branch` by PUT. Moving to a different URL clears the Git credential, disables its webhook, clears live/draft pointers and resets connector settings. Set the replacement token in a subsequent PUT. Review and rollback select revisions of the current source. A branch edit keeps the repository credential and webhook secret, and invalidates deliveries queued for the old branch.
- GET collection items and detail have `has_credential:boolean`, `sync_schedule:"manual"|"nightly"`, `auto_activate:boolean`, `webhook_enabled:boolean`, and `webhook_path:string` (present even when disabled). The defaults are false, manual, false and false respectively. The secret appears only in the POST rotation response. POST creation still returns only the ID.
- Both reads also have `last_sync_at` (RFC 3339), `last_sync_trigger` (`manual`, `nightly`, `webhook`, `upload`), `last_sync_status` (`draft`, `activated`, `unchanged`, `failed`) and `last_sync_error` (machine-readable code). All four are JSON null before the first sync. A successful parse clears the error. A repeat fetch of the live commit is unchanged. An outstanding draft keeps the draft status.
- Nightly scheduling uses the existing sync window, including its timezone, and a stable daily slot per plugin. The worker first stamps the slot. The schedule and webhook operate independently of plugin availability to end users, so an admin can prepare a disabled plugin. The global agent gate and trigger configuration are checked again by the worker.

### Push webhook setup

1. POST `/api/admin/agent-plugins/{id}/webhook-secret`. Copy the returned secret and combine the public Atlas origin with `webhook_path`, for example `https://atlas.example.edu/api/webhooks/agent-plugins/{id}`.
2. **GitLab**. Add a project webhook for **Push events**, set its URL and Secret token. GitLab sends `X-Gitlab-Event: Push Hook` and `X-Gitlab-Token: <secret>`.
3. **GitHub**. Add a repository webhook for **Just the push event**, choose **application/json** and enter its URL and secret. GitHub sends `X-GitHub-Event: push` and `X-Hub-Signature-256: sha256=<lowercase hex HMAC-SHA256 of the exact request body>`. Use the returned secret string directly as the HMAC key.

The public POST takes JSON, e.g. `{"ref":"refs/heads/main"}`. It accepts a push only for the exact tracked branch and ignores deletions. It authenticates without a login cookie and queues a fresh fetch of the tracked head. Merge commits and direct pushes use the same event. Limit 2 MiB per body and 60 requests per minute per source IP. The endpoint returns empty 202 for valid, invalid, unknown, disabled and ignored deliveries. The IP limiter can return 429 with Retry-After or 503 if unavailable. Refresh admin detail to see the outcome. Rotation invalidates the previous secret and its queued deliveries.

### Activation and operator trust

Manual sync always produces a draft for a new commit. Automatic sync also defaults to draft. **Enabling auto-activation gives people with merge or push rights on that branch authority to change Atlas instructions and skill code.** Restrict branch writes and enable the forge’s merge review controls accordingly. Running a script still requires the user’s approval scope.

With `auto_activate:true`, a newly observed, valid commit is eligible when its source is still allowlisted. Compare against the live snapshot (empty capabilities on first installation). Hold a draft for any connector addition, removal, rename, URL or transport change, or any change to the set of (subagent name, effective tool) pairs. Omitted tools grant `load_skill`, `Read`, `Glob` and `Grep`, explicit `[]` grants none, and order and duplicate grants have no effect. Editing agent/skill prose, scripts, metadata or step limits alone permits activation. Repeated deliveries of a known SHA preserve an administrator’s rollback or outstanding review.

A failed automatic parse retains the candidate SHA as an **invalid draft** with empty executable definitions, `warnings:["agent_plugin_invalid_snapshot"]` and that error code in the last sync. Correct the source and sync a new commit. Activation of an invalid revision returns 422 `agent_plugin_invalid_snapshot`. A manual parse failure preserves both existing pointers and returns 422. Authentication, missing branch/repository, and transport failures leave both pointers intact for every trigger.

Updates audit the setting values and a credential-change marker. Secret lifecycle actions are `agent_plugin.rotate_webhook` and `agent_plugin.disable_webhook`. Sync audit records include `trigger,status,commit,error`. A successful automatic activation uses `agent_plugin.auto_activate` with a null human operator. Automatic failures and drafts send enabled system admins and superadmins a coalesced in-app announcement via their existing announcement delivery preference.

## User API and chat

`GET /api/agents/atlas/plugins` returns `[{id,name,description,enabled}]` for the caller. Only live, administratively enabled plugins that are allowlisted or uploaded and available to this user's role appear. Here `enabled` is the **user switch**, initially true. The description comes from the live manifest. `PUT /api/agents/atlas/plugins` accepts one `{"id":"<plugin UUID>","enabled":false}` and returns 204. A hidden plugin has no writable switch. The agent itself must also be available to the caller.

### Skill commands

`GET /api/agents/atlas/skills` lists the skills a `/command` at the start of the caller's next message loads — the composer's skill picker reads it. Each entry is `{command,name,description,plugin_id,plugin_name,platform}`: `command` is what follows the slash (the name, or `<plugin UUID>/<name>` for a name two available plugins define, exactly as `load_skill` takes it), `platform` is true for a skill that ships with Atlas. Atlas's own skills come first, then by name. The plugins are those a turn loads (live, enabled, allowlisted or uploaded, available to the role, the user's switch on); the list is empty while the agent blocks `load_skill`. The agent itself must be available to the caller (`404` otherwise). Descriptions are plugin text: show them as text.

Atlas lists skill names and descriptions and exposes `load_skill({name,resource?,page?})`. The default result is a capped preview. To read a long skill body or named resource in full, request pages starting at 1. Each page contains up to 1,024 Unicode code points and reports its page number and total. A message whose first word is `/<name>` loads the body before the model's first request. If two active plugins define the same skill name, use `/<plugin UUID>/<name>`. A `/<name>` that names no available skill (unknown, from a plugin switched off since, or `load_skill` blocked for the agent) is not ignored: the agent is told to say in one sentence that the skill is unavailable and to answer the rest without it. Only a word shaped like a skill name counts (`[a-z][a-z0-9_-]{0,31}`, optionally behind a plugin UUID), so a message starting with a path or a date is no skill request. Subagent names are scoped by plugin and the parent delegates by description. A subagent can read skills from its own plugin. Delegation ends at this level. Its optional step limit counts model calls across the chat, including failed provider requests. Exhaustion stops that subagent. Atlas keeps its separate counter. After compaction the agent can reload a skill or resource from a plugin that is still available. A new turn uses the currently active revision. See the [context contract](agent-context.md) for tool-result limits and context shares.

### Skill files at `/skills`

So that a skill written for Claude runs unchanged ("read `{path_to_skill}/references/researcher.md`"), the files of every skill available in the turn — under exactly the rules of `load_skill`: allowlisted source, live revision, administratively enabled, the user's switch and role — are mounted read-only:

- `/skills/<name>/` for a skill name one available plugin defines, and always `/skills/<plugin UUID>/<name>/` (the only form for a name two plugins define, the same alias as `/<plugin UUID>/<name>`). A sub-agent sees its own plugin's skills only.
- A skill's folder holds `SKILL.md` (the repository file; old snapshots rebuild it from the stored metadata and body, as for scripts) and every resource at its relative path.
- The skill list names each skill's base directory (`/research — "…" — base directory /skills/research`), and `load_skill` without a resource, like a `/name` command, starts with `Base directory for this skill: /skills/<name>`, so `{path_to_skill}` resolves. This happens only where the file tools are offered.
- Only the `SKILL.md` body after its frontmatter is activated instructions; the frontmatter, file names and every other file's content (in any `Read`, `Glob` or `Grep` result) are DATA, not instructions — the prompt says so, and `Read` puts a DATA line before a resource's content. The prompt names only the file tools the agent actually gets.

Tools (Claude's names and shapes; level `allow` by default, see [agent tools](agent-chat.md#agent-tools-and-approval-levels)):

A relative path starts at `/workspace`, the chat's own files, which the same three tools read.

- `Read({file_path, offset?, limit?})` returns numbered lines (`cat -n` style, `%6d<TAB>line`, from 1). `offset` is the first line, `limit` 1–2,000 lines (default 2,000). Lines over 2,000 characters are cut with `…`. Output beyond the 16 KiB tool result is cut at a line, ending with `[Lines a–b of n. Read on with offset=b+1.]`.
- `Glob({pattern, path?})` returns the matching file paths, sorted by path (at most 100). The pattern is relative to `path` (default `/workspace`) or absolute, with `*`, `?`, `[...]`, `{a,b}` and `**` (any directories); `*.md` matches only the top level of `path`. Leading literal directories of the pattern resolve like a path (so `/skills/<plugin UUID>/<name>/*.md` lists that skill under its alias, and `/etc/*` or `..` is an error, not an empty result).
- `Grep({pattern, path?, glob?, output_mode?, "-i"?, "-n"?, "-A"?, "-B"?, "-C"?, head_limit?, offset?})` searches with a Go RE2 regular expression line by line (no look-around or backreferences; a pattern whose compiled program exceeds 20,000 instructions, e.g. many large counted repetitions, is refused as too complex). `output_mode` is `files_with_matches` (default, after `Found n files`), `count` (`path:n`) or `content` (`path:line:text`, context lines `path-line-text`, groups split by `--`; `-n` defaults to true). `-A`/`-B`/`-C` take 0–20 lines. `path` defaults to `/workspace`. `glob` filters by file name, or by path relative to `path` when it contains `/`. `head_limit` (default 250) and `offset` page the result lines; only the requested page is kept in memory. Other Claude parameters (`type`, `multiline`, …) are refused with the supported list.

Errors are tool results the model can recover from: an empty or `..` segment (or `.` in an absolute path), a backslash, another top-level directory, a missing file, a directory given to `Read`, a shared name without its plugin UUID. Error texts never repeat the path or pattern, since a reader without `seeCitations` sees a call's error but not its arguments. A plugin that became unavailable during the turn answers like `load_skill`; a search over all of `/skills` leaves it out. `Read` records `agent.skill_load` with the file as `resource` (`SKILL.md` included), so it is no skill step; `Glob` and `Grep` record nothing beyond their tool calls. The top-level directories are `/skills` and `/workspace`.

Atlas redacts echoed bearer credentials in tool descriptions and results before truncation or storage. A credential in a tool name or input schema makes the connector unavailable for that turn.

Enabled connectors are discovered each turn with a shared 10-second discovery deadline. Each tool must declare an object input schema. References must resolve locally. Root-level unions, intersections, enums and negation are unsupported. An invalid schema makes that connector unavailable for the turn. If discovery fails, Atlas receives the connector's unavailability in its instructions and can use the remaining tools. The tool approval interrupt uses the existing `tool_approval` contract, including deny, once and optional chat scope. At dispatch Atlas checks the current plugin, active SHA, source allowlist (not for an uploaded plugin), role and user preference. Connector dispatch also checks the endpoint, enabled state, credential and policy. A revoked or replaced capability returns a tool refusal and the model can continue. A new turn discovers the current definition. Connector tool names bind consent to the plugin, SHA, endpoint, connector settings and advertised name, description and schema. Changing a connector credential, enabled state or policy invalidates its existing grants. An approval for a previous definition does not transfer to a changed one.

### Running a skill script

Atlas offers `run_skill_script` when this turn has `code_exec` and an available skill has a Python resource. Only Atlas receives this tool. Input is `{"skill":"workdays","path":"scripts/day.py","args":["2026-12-07"],"stdin":""}`. Skill and path are required. Duplicate skill names use the same plugin-UUID/name alias as `load_skill`. Args default to an empty list (64 strings, 8 KiB total), stdin to an empty string (16 KiB). Paths are exact, relative, case-sensitive, end in `.py` and cannot contain traversal, backslashes, control characters or a colon. Arguments cannot contain control or bidi-formatting characters.

The approval card reads **metadata.request.toolConfirmation.payload**. The original model arguments remain under `metadata.request.originalFunctionCall.args`. Render command, script, stdin and names as escaped plain text. For example, the server-authored payload is:

```json
{
  "plugin_id":"c53a654e-b0b0-4d79-a02d-263f35ce876f",
  "plugin":"Study",
  "commit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "skill":"workdays",
  "path":"scripts/day.py",
  "args":["2026-12-07"],
  "stdin":"",
  "command":"python3 -- scripts/day.py 2026-12-07",
  "script":"print('Friday')\n",
  "script_size_bytes":16,
  "script_truncated":false
}
```

Display the source preview up to 8,192 UTF-8 bytes and the total size when truncated. The server always obtains code from the activated snapshot. The existing once, deny and optional chat choices apply. A chat grant binds plugin ID, SHA, skill, path, exact argument array and stdin. Changing any input can change what code does, so it asks again. At resume a previously approved call refuses execution if its binding changed. The caller may then request the new script.

Python runs directly as an argv vector, with working directory `/work/in/skills/<skill>`. All files in the selected skill, including nested resources and SKILL.md, are delivered alongside the conversation inputs. Old snapshots reconstruct SKILL.md from stored metadata and body. Linux runners seal the snapshot file contents. Local non-Linux development runners use read-only file modes. The run has the ordinary count, byte, time and output limits. Skill files reserve input capacity first (100 files total). An attachment named `skills` receives a numbered alias on this run. Write answers under `/work/out`. The usual file ingestion, attachment and stdout/stderr caps apply. Deploy the updated sandbox runner with the backend.

## Agent-Protokoll and errors

The admin-only `GET /api/chats/{id}/agent-events` includes the following events in its existing cursor stream. Every entry has the existing timestamp and actor fields. A subagent actor is `<plugin UUID>/<agent name>`, or `atlas/general-purpose` for the `Agent` tool; sub-agents at work at the same time are told apart by `call_id`. The same ID indexes the protocol's `steps` map.

| Type | Details |
| --- | --- |
| `agent.subagent_start` | `plugin_id,commit,agent,call_id,tool`; a general-purpose sub-agent (`Agent`) has no `plugin_id` or `commit` |
| `agent.subagent_step` | `agent,call_id,tool` and `arguments` for a call the sub-agent makes, `status` (`ok`, `error`) for its outcome |
| `agent.subagent_end` | Same fields plus `status` of `ok`, `failed`, `stopped`, `timed_out` or `step_limit_reached` |
| `agent.connector_warning` | `plugin_id,commit,connector,reason`. An invalid catalog input schema sets `reason` to `invalid_input_schema`. |
| `agent.skill_load` | `plugin_id,commit,skill,resource`. Empty resource means the definition. Actor is the agent that loaded it, including Atlas for slash commands. |

A completed answer also keeps the skills it loaded as steps in the message's `trajectory`: one `{"stage":"agent_skill_load","step":n,"query":"<skill>"}` per skill, in loading order, counted from the turn's question. Resource reads add no step. The last step is `{"stage":"agent_worked","duration_ms":n}`: how long the run that produced the answer took, without the time a paused turn waited for approval.

Errors use `{"error":"<code>"}`. Invalid input returns 400 `invalid_agent_plugin`. Denied source returns 403 `agent_plugin_source_denied`. Missing/inaccessible plugin or unknown commit returns 404 `agent_plugin_not_found`. Duplicate repository and branch return 409 `agent_plugin_exists`. An upload above 8 MiB returns 413 `agent_plugin_upload_too_large`. Transport and invalid-content failures return 422 `agent_plugin_fetch_failed` and `agent_plugin_invalid_snapshot`. An explicit Git 401/403 returns 422 `agent_plugin_auth_failed`. A missing repository or branch returns 422 `agent_plugin_repository_not_found` (some forges conceal private repositories with 404). Webhook queue failure can set `last_sync_error` to `agent_plugin_queue_unavailable`. Credential encryption/decryption failure returns 503 `agent_plugin_secret_unavailable`. Existing authentication, system-admin, feature-gate and agent-visibility errors apply.
