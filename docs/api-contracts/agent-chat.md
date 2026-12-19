# Agent chat API contract (AG-UI, ADK phase 2)

Independent threads expose context shares, manual compaction, and replayable progress events. See the [agent context contract](agent-context.md).

Backend: `go-backend/internal/chat/agentchat_*.go` (flow, handler, hooks, dead-end actions), `internal/agui` (AG-UI wire: request decoding, event translation, status codes), `internal/adkbridge` (tool policy, run lifecycle, sessions).
The event sequences below describe the request-bound stream. The async section describes the additional admission and replay behavior when the global flag is enabled.

Protocol: [AG-UI](https://docs.ag-ui.com). Any AG-UI client (for example `@ag-ui/client`'s `HttpAgent`) can drive this endpoint. This document describes only what this server sends and accepts.

## Independent agents

All three agent routes require the usual authenticated session. Global-only
`agent_chat_enabled` defaults to `false`. A client discovers the surface with
`GET /api/agents`. It returns `[]` when disabled or a JSON array of
`{id, name, description}` when enabled. The built-in entry is `atlas`
(“Atlas Agent”). Discovery exposes only those three fields to all callers.

Start a conversation with `POST /api/agents/atlas/agui/chat` and an AG-UI
`RunAgentInput`, for example:

```json
{"threadId":"","runId":"","messages":[{"id":"q1","role":"user","content":"Hello!"}]}
```

- An Atlas chat holds no topic of its own (Atlas#357): it has a **topic set**
  (`agent_chat_topics`, migration 0157), and `chats.kb_id` stays empty. A
  question can add topics: `"forwardedProps":{"topicIds":["<KB UUID>", …]}`
  (the older single `"kbId"` is read as one of them), on the first question of
  a new chat or a later one. Each must be a topic the running user may search
  now: `404 kb_not_found` when they cannot open it, `403 topic_join_required`
  for a public topic they have not joined, `409 topic_unavailable` for a
  withdrawn one, `409 too_many_topics` past 20. They are added in the same
  transaction as the question, as the user's. A resume adds none.
- `PUT /api/chats/{id}/topics/{kbId}` attaches a topic to an existing chat (the
  same checks; it also takes a stop back) and `DELETE …` stops using one: it
  stays in the set, marked `stopped`, and the agent no longer prefers it
  (`404 topic_not_attached` for one the chat does not have). Both answer
  `{"topics":[{"kbId","addedBy":"user"|"agent","stopped"?}]}`, the chat's set;
  owner only, `404 thread_not_found` otherwise. A turn already running keeps
  the topics it started with. Chat rows (`GET /api/chats`, `GET /api/chats/{id}`,
  `GET /api/agents/atlas/chats`) carry `topics` too.
- There is no automatic first search: the agent decides when to search. Its
  instruction names the chat's active topics (searched by `kb_search` without
  `topicIds`, up to three), the stopped ones (not searched unless the user asks),
  and those it may not search now. A topic the agent searches that is not in the
  set joins it as the agent's (`addedBy: "agent"`); a stopped one stays stopped.
  Atlas keeps its agent instructions and the globally resolved answer model.
  Topics stay read-only even for their owners. The client resumes an interrupt
  on the same agent POST with the server's `threadId` and AG-UI `resume` payload
  as described below.
- All sends and resumes are detached `kind: "agent"` turns. The global
  `chat_async_turns_enabled` and per-KB `chat_agent_chat_enabled` switches
  govern the existing KB routes independently. Use a quoted `Idempotency-Key`
  for retries. Keep `X-Chat-Id` and `X-Chat-Turn-Id` from admission. Disconnecting
  ends only the attachment. Numbered AG-UI events, snapshots, replay cursors,
  gaps, timeouts, queue limits and cancellation follow the async contract.
- Sends and resumes share 20 requests per minute per authenticated user (`agent_chat`).
  Generate-class agent actions use their own 10/minute per-user budget (`agent_generate`).
  Both return 429 with `Retry-After` when exhausted.
- List the owner's threads with `GET /api/agents/atlas/chats` (array, newest
  activity first). Each row has `type: "agent"`, `agentId: "atlas"`, the
  standard turn/read state, `kbId` (always empty) and `topics`.
  The merged history also includes owned KB-less agent threads while the global gate is on. Continue a sendable thread using its chat ID as `threadId` on the same agent POST.
- Reload the transcript at `GET /api/chats/{id}/messages` and snapshots at
  `GET /api/chats/{id}/turns`. Reattach with
  `GET /api/chats/{id}/turns/{turnId}/stream?after={cursor}` or
  `Last-Event-ID`. Explicitly stop via `POST /api/chats/{id}/turns/{turnId}/cancel`.
  These existing owner-scoped routes remain available after disabling discovery.
  A topic's state never hides the chat: each search checks the topic's current
  access, a topic the user cannot open any more answers as not found, and the
  turn goes on. What the chat's answers cite of a topic whose citations the
  reader may not see (or no longer sees) is read without citations.
- A public topic taken offline (`isPublished: false`) is withdrawn for an owner who only joined it
  themselves. The chat stays usable: sends, resumes, branches and compaction work, and its history row is
  never `chatReadOnly`. The topic is not searched: the automatic first search is skipped, `kb_search` returns
  a text saying that it is being revised, results saved from it are not listed in `/results`, and the
  agent's instruction says so. Explicit members and topic admins keep searching it. A topic withdrawn
  while a search runs gives that search no result, and what the turn found in it before goes too: the
  first search's context, and every earlier `kb_search` result the model sees again (also from earlier
  turns), which reads as removed. A paused answer resumed after the withdrawal keeps its source numbers,
  but its topic sources lose their text (file name only). A failed access check fails the turn. Web
  results saved while the topic cannot be searched are not tied to it; other results keep the topic.
- A published public topic the owner has not joined (left it, chats kept) is not searched or cited
  either: `kb_search` says so, and the agent's instruction (`topicNotJoinedInstruction`) tells it to
  recommend the topic and ask the user to join. The web app shows a join button above the composer.
- **The user's topics (Atlas#357).** Every Atlas chat, with or without an attached topic, has
  `topic_search` (`{"query"}`: the user's topics whose title or description matches, most matching
  words first, at most 8; an empty query lists the topics the agent may search) and `kb_search` with
  `topicIds` (up to 3 topic ids, one call for all topics of a query; without them the attached topics
  are searched, and a chat without one is told to find topics first). The step of such a search
  carries `topics` (the ids it searched), which the step list shows by name; a topic chat's
  `kb_search` searches its one topic, has no `topicIds` and names none. Each topic is checked at each search, as the attached one is: a topic the
  user cannot open answers as not found and the turn goes on; a withdrawn or unjoined one is refused.
  Visibility is `kbaccess.UserVisibleKBsCTE`'s, join and withdrawal `kbaccess.RequiresJoin` /
  `StagedReadOnly`. Published public topics the user has not joined are listed as such; the agent
  recommends them with `recommend_topic` (`{"topicIds"}`), never searches or cites them. Its step
  carries `topics` (the ids, kept for a reader without citations too), and the web app shows a join
  button for each recommended topic the user has not joined. Both tools follow `kb_search`'s level.
- Each source an agent chat's `kb_search` finds carries `kbId`, the topic it was found in; the web app
  previews and downloads it with that topic's rights. An answer that cites a topic hiding its citations
  from the reader (`seeCitations`) is read without citations, as a topic chat's: on the stream from the
  search on (every reader gets the filtered events), and on reading the chat (`GET …/messages` per
  answer, the context view's sources). A saved `kb_search` result is tied to the one topic it quotes; one
  quoting several topics is not saved. Topics that earlier answers cite and that cannot be searched now
  are named in the agent's instruction, and their earlier results are removed from what the model sees.
- In a chat with answers from before the topic was released again (`republishedAt`), the agent's
  instruction says that they, and search results from that time, may be outdated. Changes to the
  sources of a topic that stays online are not noticed.

Before streaming, the agent POST returns `404 not_found` for a disabled or
unknown or unavailable agent, `404 thread_not_found` for
a foreign, unknown or non-agent thread, `400 invalid_kb_id` for a non-UUID
attachment, `404 kb_not_found` for a missing KB, `403 forbidden` for inadequate
view access, and `409 thread_kb_mismatch` for a different bound KB.
These identifiers are in the JSON `error` field. KB role previews return
`409 not_available_in_preview`. Other input, pause and capacity errors follow
the existing AG-UI and async contracts.

### Fork, regenerate, retry and edit

`POST /api/chats/{id}/branch` creates an independent agent chat for the same
owner, agent and optional topic. A bound topic requires current view access (403 after revocation).
The JSON body is `{"messageId":"<source message UUID>"}` or `{}` for an empty
branch. HTTP 201 returns the new chat row with `id`, `branchedFromChatId`,
`type: "agent"`, `agentId`, `kbId`, and the selected message's new
`copiedMessageId`. An empty branch omits `copiedMessageId`. `workspaceOmitted: true` means the
agent's files were not copied ([workspace](#the-chats-workspace)).

| Action | Branch at | Next POST to `/api/agents/{agentId}/agui/chat` |
| --- | --- | --- |
| Fork | The chosen answer or question | Open the returned chat. For a follow-up send `{"threadId":"<new chat id>","messages":[{"id":"q1","role":"user","content":"Follow-up"}],"forwardedProps":{"parentId":"<copiedMessageId>"}}`. |
| Regenerate an answer | Its user question | Send `{"threadId":"<new chat id>","forwardedProps":{"regenerateOfMessageId":"<copiedMessageId>"}}`. The server reads the stored question and its existing attachment links and creates one new answer beneath it. |
| Edit a question | Its parent answer, or `{}` for the first question | Send the edited text as a new user message using the fork follow-up shape. Omit `parentId` for the first question in an empty branch. Pass any attachments for the edited question through `forwardedProps.attachmentIds` as on a normal send. |

**Retry a failed answer** in the same chat, without a branch: send
`{"threadId":"<chat id>","forwardedProps":{"retryOfMessageId":"<failed answer id>"}}` with an empty or omitted
`messages` array. The answer must be the chat's last message with `turnStatus: "failed"`, else the request
returns 409 `message_anchor_changed`; a refused request changes nothing. Independent agents only.

- The new turn continues the failed run: its finished calls, their sources and numbers, and the files it handed over
  stay, in the model's history and in the steps. The text it had begun is dropped, and the failed answer is removed once the new turn is admitted.
- A call without a result gets an error result that says it was interrupted. A sub-agent that had ended before its
  siblings keeps its result. A run that had finished no call, and no step of a sub-agent, is asked its question again.
- A sub-agent that was still working saves its messages (without thinking) and every finished call as it goes. The
  result of an interrupted `Agent` call names a `resume` value: `Agent` with it goes on from there. So does any
  sub-agent call with the same task, which is the only way for a plugin's `delegate_` tools; a plugin sub-agent only goes
  on in the plugin revision it started in. A general-purpose sub-agent has new step and tool limits; a
  plugin sub-agent counts on, as its steps count per chat. It needs the tool's usual approval again.
  Its finished steps stay under the interrupted call, the new ones are under the new call.
- The saved rows are no part of the agent log. They outlive a pause and a failed run, and go when the answer is
  written, the turn is stopped or the chat gets a new question.
- The turn has a new time budget and new tool caps; the chat's step count goes on. `agent_worked` counts all attempts.
- The agent log records `agent.retry` with the failed run's `reason` and `continued`.
- A failed or stopped answer also shows the sources and files it had, as far as the server could save them.

The branch anchor fields take a message UUID from the destination chat. Each send
uses at most one anchor. Regeneration takes an unanswered user message at
the tip of the thread and accepts an empty or omitted `messages` array.
Resume requests use the usual interrupt protocol. A stale anchor returns
409 with `error: "message_anchor_changed"`. A missing or foreign regenerate
question returns 404 with `error: "question_not_found"`. Malformed or
incompatible anchor fields return 400 with `error: "invalid_message_anchor"`.
The agent POST supports the usual quoted `Idempotency-Key` for a send retry.

The branch copies the selected message and its ancestors, with new message
IDs, remapped parent links and links to their attached files. Its own ADK
session keeps the selected answers' raw run events, including tool calls,
results and the parent invocations of resumed approvals. Compaction cards
survive when their coverage fits the copied history, even if the card was
written after the cut. The model and context view use the copied history,
including copied questions whose answers are outside the path and the committed
partial text of stopped answers. Regeneration supplies its stored question once.
The branch inherits the source chat's current agent step count. Chat-wide tool grants and the
paused-limit flag start fresh. The current agent step limit still applies.
Run replay, historical approval badges and per-chat plugin execution records
stay with the chat that executed the turns. Stored message trajectories travel
with their messages.

Branching a queued or running turn or an agent awaiting approval returns
HTTP 409 with `code: "agent_branch_busy"`. The owner can retry when the turn
settles or the approval is resolved or expires. Unknown, unowned and
unsupported source chats and messages outside the source chat return 404.

### Historical chats and current send access

With the global gate on, use `GET /api/chats/{id}` for a deep link and
`GET /api/chats` (array or paged) for merged history, including when
discovery returns `[]`. The chat detail, merged history, topic history and
`GET /api/agents/{agentId}/chats` all carry the same fields on each
independent agent chat. Example fields for an owner who can read the thread:

```json
{"type":"agent","agentId":"atlas","agentName":"Atlas Agent","kbId":"","canSend":false,"sendDisabledReason":"agent_unavailable"}
```

- `agentName` is the current display name. Render the composer when
  `canSend:true`; `sendDisabledReason` is omitted then. These fields describe
  availability and the step limit. Normal turn admission checks still apply.
- `agent_unavailable` means sends and resumes return 404 for this caller
  (`off` for everyone, or `admins` for ordinary users). The agent history
  route returns 200 with the owner's readable threads, or `[]`.
- `step_limit_reached` means this otherwise available chat has paused or
  already spent the current limit. Sends and resumes return 409.
  Unavailability takes priority when both conditions apply.
- Unbound rows in merged history have empty `kbId`, `kbName`,
  `kbVisibility` and `kbRole`. Topic filters exclude them from plain
  results. Kept rows keep their existing first-page placement.
- With global `agent_chat_enabled` off, discovery returns `[]` and the
  agent-specific history route returns 404. The ordinary owner detail
  and transcript stay readable with the existing topic access checks.
  The detail keeps `type` and `agentId` and omits the three new send-policy
  and display fields. Merged history reverts to topic-bound rows.

## Admin Agenten settings

All admin routes in this section and the protocol below use the authenticated
system `admin` / `superadmin` role chain (401 without a session, 403 for other
roles). They return 404 `not_found` while global `agent_chat_enabled` is off.

`GET /api/admin/agents` returns a JSON array, including agents with availability
`off`. Each item has this shape (model and tools here are illustrative).

```json
{
  "id": "atlas",
  "settings": {"name": "Atlas Agent", "description": "Unser Assistent", "max_steps": 25, "availability": "admins"},
  "defaults": {"name": "Atlas Agent", "description": "Ein Assistent für Gespräche und Fragen zu einem angehängten Thema.", "max_steps": null, "availability": "all"},
  "model": "configured-global-model",
  "tools": ["kb_search", "load_skill", "Read", "Glob", "Grep", "memory_read", "memory_write", "web_search", "web_fetch", "TodoWrite", "Write", "Edit", "Bash", "SendUserFile", "Agent", "code_exec", "AskUserQuestion"],
  "tool_status": [
    {"name": "kb_search", "group": "read", "level": "allow", "default": "allow", "available": true, "condition": "needs_topic"},
    {"name": "web_search", "group": "read", "level": "ask_chat", "default": "ask_chat", "available": false, "reason": "web_search_not_configured"},
    {"name": "code_exec", "group": "act", "level": "block", "default": "ask_chat", "available": false, "reason": "blocked"},
    {"name": "AskUserQuestion", "group": "act", "level": "allow", "default": "allow", "levels": ["allow", "block"], "available": true}
  ],
  "code_exec_available": false,
  "kb_tools_available": true
}
```

`settings` and `defaults` also carry `tools` (tool name → level, one entry per listed tool) and
`web`:

```json
"tools": {"kb_search": "allow", "web_search": "ask_chat", "code_exec": "block"},
"web": {"search_max_uses": 10, "fetch_max_uses": 10, "allowed_domains": [], "blocked_domains": [],
        "location": {"city": "Gießen", "region": "", "country": "DE"}}
```

- `settings` holds the effective editable fields. `defaults` holds the values shipped with the definition. To restore defaults, PUT that object.
- `model` is the globally resolved answer model, or an empty string when no provider is active. `tools` is the definition's allowlist.
- `tool_status` has one row per listed tool in display order, grouped `read` (reads only) or `act` (writes or runs something). `level` is the effective level, `default` the shipped one and `levels`, only where not all four are possible, the ones the tool can be set to (`AskUserQuestion`: `allow` and `block`). `available: false` means the model cannot get the tool on this deployment now; `reason` is `blocked`, `web_search_disabled` (`web_search_enabled` off), `web_search_not_configured` (Google key or engine id missing; `web_search` only), `web_options_invalid` (the stored web options fail validation; the web tools stay off until an admin saves valid ones), `sandbox_unavailable` or `not_available` (not wired on this server). An available tool with a `condition` reaches the model only in a chat that meets it: `needs_topic` (an attached topic), `needs_session_memory` (a topic with session memory on) or `needs_skills` (the user has activated plugin skills). Show this list instead of `tools`; it never shows a tool as usable that the model does not get.
- `web_invalid: true` means the stored web options could not be read or validated: both web tools are off (`reason: web_options_invalid`) and `settings.web` shows the defaults; a PUT with `web` repairs it, a PUT without `web` leaves it off. Unreadable stored tool levels block every tool until the next PUT with `tools`.
- `code_exec_available` and `kb_tools_available` are kept for older clients: the tool is not blocked (and for code, the sandbox is configured).
- `PUT /api/admin/agents/{agentId}` replaces `name`, `description`, `max_steps` and `availability`. Trimmed `name` must be 1–100 Unicode code points and trimmed `description` 0–1,000. `max_steps` must be an integer from 1 through 1,000 or explicit JSON `null` for unlimited. Availability is `all` (all authenticated users), `admins` (both system admin roles), or `off` (no one). The request body limit is 32 KiB.
- The PUT body may also carry `tools` and `web`. Left out, the stored ones stay. `tools` maps a listed tool to `allow`, `ask_chat`, `ask` or `block`, within the tool's `levels`; a tool it leaves out keeps its default. `web`: `search_max_uses` and `fetch_max_uses` 1–20 (0 or missing → 10), `allowed_domains` **or** `blocked_domains` (never both; at most 50 bare host names such as `uni-giessen.de`, each matching the host and its subdomains), `location` with optional `city` and `region` (≤100 code points) and `country` (ISO 3166-1 alpha-2). Anything else is 400 `invalid_agent_settings`.
- A successful replacement returns 200 with the normalized settings object and records `agent_settings.update` in the admin audit log in the same transaction. Unknown agents return 404 `not_found`. Malformed or incomplete bodies and out-of-range values return 400 `invalid_agent_settings`. The last successful write wins.
- Every discovery and admission reads current settings. `GET /api/agents` omits unavailable agents and exposes only `id`, `name`, and `description`. New sends and resumes return 404 `not_found` for unavailable agents. In-flight turns keep the definition selected at admission.

## Admin Agent-Protokoll

`GET /api/chats/{id}/agent-events?limit=50&cursor=…` reads an independent
agent chat owned by the caller. A bound KB also requires current view access.
The ordinary chat access check returns 404 for foreign or missing chats and
403 for insufficient KB access. A legacy or ordinary chat returns 404.
Admins may inspect their historical agent chats after setting availability to
`off`, provided the global feature is enabled.

```json
{
  "chat_id": "0ccbe106-d1ef-4506-8fb2-22222cb6daf8",
  "steps": {"atlas": 2},
  "events": [{
    "id": "0/e1/0",
    "timestamp": "2026-12-07T18:10:03.123456Z",
    "type": "span.model_request_end",
    "actor": "atlas",
    "details": {"model": "model-at-request-time", "prompt_tokens": 1204, "cached_tokens": 320, "completion_tokens": 92}
  }],
  "next_cursor": null
}
```

Events are oldest first with stable IDs. Pass the opaque `next_cursor` back
unchanged for the same chat. A null cursor ends the available history. The
default page size is 50 and the allowed range is 1–100. Invalid pagination
returns 400 `invalid_agent_pagination`. Each page reports session-wide
`steps` keyed by agent ID, including zero for an idle root. The root count
includes calls reserved by step enforcement, including a failed call.
Plugin subagents have their own reservation counters, including failed provider calls. Stored answer-model responses supply counts for histories without a reservation counter. Compaction calls consume zero steps for every agent.
A response and its tool calls are distinct rows, even when they share an ADK
event. An automatic confirmation uses its tool call's timestamp and appears
after that call. Refresh from the first page when a live turn settles to pick
up newly committed checkpoint details. `actor` identifies the participating agent, including on user actions.
Use the type to label the human role. The current root limit is in the admin
agent settings, and the current chat status is in the latest turn snapshot. Treat previews and arguments as plain
text. Unknown future event types can be skipped.

| Type | Fields in `details` |
| --- | --- |
| `user.message` | `preview` of message text |
| `span.model_request_end` | `model` selected for this provider request, plus `prompt_tokens`, `cached_tokens`, `completion_tokens` when usage metadata was stored. Missing historical model or usage fields are omitted. |
| `agent.tool_use` | `tool`, `call_id`, `arguments` (JSON rendered as a text summary) |
| `agent.confirmation_requested` | `interrupt_id` and the originating `tool` and `call_id` when known |
| `agent.question` | an `AskUserQuestion` call's pause: `interrupt_id`, `call_id`, `tool` and `questions` (`[{question, options: [label], multiSelect}]`) |
| `user.question_answer` | `interrupt_id`, `call_id`, `tool`, `answered` (`false` = skipped) and `answers` (question → answer, each up to 512 characters) |
| `user.tool_confirmation` | `interrupt_id`, `approved`, `scope` (`once` or `chat`). An automatic approval supplies `automatic: true`, `tool`, `call_id`, `approved: true`, `scope: "chat"`. |
| `agent.tool_result` | `tool`, `call_id`, `status` (`ok` or `error`), `size_bytes` of the output text, `preview`, `truncated` |
| `session.turn_end` | Durable turn checkpoint with `status` (`finished`, `failed` or `stopped`), optional failure `reason`, and boolean `requires_action` indicating a pause at that time |
| `session.context_compaction` | `model` identifies the summarizer. Stored usage supplies `prompt_tokens`, `cached_tokens`, and `completion_tokens`. `summarized_messages` counts covered messages when recorded. Missing fields are omitted. |
| `agent.subagent_start`, `agent.subagent_end`, `agent.skill_load` | Subagent and skill events are defined in the [plugin contract](agent-plugins.md#agent-protokoll-and-errors). |

Message, argument and result previews are limited to 512 Unicode code points.
A successful `Read` or `Grep` result also carries `redacted: true` without a preview, since it is file content.
For a KB reader without citation visibility, successful non-memory tool results
carry `redacted: true` and omit the preview. Model names, tool names and call IDs are limited to 256. The reader uses
PostgreSQL ADK session events and turn checkpoints, independent of replay
buffer retention and prompt-history projection. For a participating
subagent the durable ADK event may carry `customMetadata.harness_agent_id`.
The ordinary transcript and AG-UI stream keep their existing public shapes.

## KB route conventions

- KB endpoint: `POST /api/kb/{id}/agui/chat`. Auth as for the other chat routes (`Authorization: Bearer <jwt>` or the session cookie). KB role `view` or higher.
- It is a **separate endpoint** from the legacy `POST /api/kb/{id}/chat`. Both write into the same `chats`/`messages` tables, so an agent chat shows up in `GET /api/kb/{id}/chats` and its messages in `GET /api/chats/{id}/messages` like any other chat.
- **Feature flag:** per KB, `chat_agent_chat_enabled` (default off). It is set per KB via `PUT /api/kb/{id}/settings` `{"configs":{"chat_agent_chat_enabled":"true"}}`; that route needs **both** a system role `api-user`, `admin` or `superadmin` **and** KB role `admin` (the KB advanced-settings gate). While it is off the endpoint answers `404 {"error":"not_found"}` for that KB. Hide the agent-chat UI then.
- Errors before the stream starts are JSON `{"error":"<string>"}` with a non-200 status (table below). Once the response is `200 text/event-stream`, errors arrive as a `RUN_ERROR` event instead.
- Provider and database error text never reaches the client. Show a generic failure text for `500`, `RUN_ERROR` and tool errors reading `tool failed`.
- Rate limit: shared with the legacy chat send route (the `chat` limiter, 20 requests per minute). `429 {"error":"Too many requests from this IP, please try again later."}` with a `Retry-After` header. A resume counts as a request.

## KB threads

`threadId` **is** the chat id (a UUID).

- New conversation: send `threadId: ""` (or omit it). The server mints a chat id and creates the chat (title = the first 50 characters of the question) only once the turn actually starts. `RUN_STARTED.threadId` carries the new id. Keep it and send it on every later turn and resume.
- Continuing: send the chat id. It must be a chat the caller owns **in this KB** (a chat started in the legacy chat qualifies too; its earlier legacy turns are not part of the agent's history). Anything else (a non-UUID, an unknown id, another user's chat, a chat of another KB) answers `404 {"error":"thread_not_found"}`.
- History: the server keeps the conversation (ADK session + `messages`). It never trusts history from the client (see Request).
- Reload: read the transcript through the existing `GET /api/chats/{id}/messages`. Agent turns are ordinary messages: the user message (`role: "user"`) and, for a completed turn, the answer (`role: "ai"`, with `sources` and `reasoning`). A request-bound turn stores only its question if it pauses. An async turn also creates an answer placeholder and records the pause in its turn snapshot.

## Request: `RunAgentInput`

Body cap 1 MiB. `Content-Type: application/json`.

```json
{
  "threadId": "a9670fd6-3162-41e6-b1c6-0438cc913c15",
  "runId": "",
  "messages": [{"id": "m2", "role": "user", "content": "Wie viele Urlaubstage habe ich?"}],
  "tools": [], "context": [], "state": {},
  "forwardedProps": {"reasoning": "low", "language": "de"}
}
```

| Field | Used? | Meaning |
|---|---|---|
| `threadId` | yes | chat id, or `""` for a new chat (see above) |
| `runId` | yes | optional. Any id that parses as a UUID (also upper-case, braced or `urn:uuid:` forms) is used in its canonical lower-case form; an empty or malformed id, or one that already exists, is replaced by a fresh one. `RUN_STARTED.runId` is the id actually used |
| `messages` | **only the newest `role: "user"` message with non-blank text** | `content` may be a string or an array of parts; only `{"type":"text","text":"..."}` parts are read. Every other message, including earlier turns and any `assistant`/`tool` message, is ignored: the server builds history from its own store. Sending only the new message is enough |
| `resume` | yes | answers an interrupt (see "Resume") |
| `forwardedProps.reasoning` | yes | `"low"`, `"medium"` or `"high"` turns model reasoning on at that effort (then `REASONING_*` events stream before the text). Anything else, or absent: off |
| `forwardedProps.language` | yes | `"de"` or `"en"`: language of the retrieval prompt and of the fixed texts the server writes (dead-end messages, action labels, outcome texts; see "Dead end with an interrupt" and "Resume"). Anything else, or absent: `"de"`. Send it on a resume too: a resume is its own request and its outcome text follows the resume's `language`, not the paused turn's |
| `tools`, `context`, `state`, `parentRunId` | **ignored** | Client-side tools are not offered to the model in this phase. The frontend "tools" of a dead end (below) are run by the client before it resumes, not declared here |

**Message validation** (new messages only, before anything is written or sent to a model): the same checks as the legacy chat.

| Status | Body |
|---|---|
| 400 | `{"error":"message exceeds maximum length of 32,000 characters"}`: the limit is 32 000 **bytes** of UTF-8 (as in the legacy chat; an umlaut counts twice) |
| 400 | `{"error":"message contains disallowed content"}`: the prompt-injection heuristic matched (for example "ignore all previous instructions") |

## Status codes before the stream

| Status | `error` | Cause |
|---|---|---|
| 401 | `Authentication required` | no or invalid token (auth middleware) |
| 403 | `Insufficient permissions` | no `view` role on the KB (KB middleware) |
| 404 | `Knowledge base not found` | unknown KB id (KB middleware) |
| 404 | `not_found` | `chat_agent_chat_enabled` is off for this KB |
| 400 | `bad_request` | body is not valid JSON, or larger than 1 MiB |
| 400 | `message exceeds maximum length of 32,000 characters`, `message contains disallowed content` | see above |
| 400 | `no_input` | no resume and no user message with text |
| 400 | `resume_requires_thread` | `resume` without `threadId` |
| 400 | `bad_resume` | the thread has an open interrupt, but `resume` names a different (or unknown) interrupt id |
| 404 | `thread_not_found` | `threadId` is not a chat the caller owns in this KB |
| 404 | `no_open_interrupt` | `resume` on a thread with nothing open. Also the answer to a **second** resume of the same interrupt: the first resume won, nothing is open any more (exactly-once) |
| 409 | `thread_has_open_interrupt` | a new message on a thread that is paused at a dead end. Resume (or cancel) the interrupt first, or start a new chat |
| 409 | `interrupt_expired` | the interrupt is older than 24 h. The server then closes it; a retry answers `404 no_open_interrupt`, and a new message on the thread works again |
| 409 | `paused_question_unresolved` | async admission could not identify the original question for an older inline pause. The approval is not executed and the pause stays open |
| 409 | `interrupt_mismatch` | `resume` does not answer exactly the set of open interrupts. Unreachable with this flow (one interrupt per pause); listed for completeness |
| 409 | `thread_kb_mismatch` | defensive: a thread bound to another KB. In practice a foreign-KB thread is already refused as `404 thread_not_found` |
| 429 | `Too many requests from this IP, please try again later.` | rate limit |
| 500 | `internal_error` | anything else (logged server-side) |
| 200 | (SSE stream) | |

Only `POST` is routed. Other methods do not reach this handler.

## Async execution and replay

With global `chat_async_turns_enabled` on, the same POST admits an agent turn
and attaches to it. The model runs under the API process's deadline
`chat_turn_max_runtime_agent_seconds` (default 3,600 seconds). The POST exposes
`X-Chat-Id` and `X-Chat-Turn-Id`. Send an optional quoted `Idempotency-Key`
as described in the [async turns contract](async-chat-turns.md). Retrying
with the same key reattaches to the admitted turn, including a resume whose
approval was already claimed. A new question counts once at admission.

Before opening SSE, this path can return 409 `chat_turn_busy` with
`runningTurnId`, 429 `chat_turn_limit` when the user's queue is full, or 503
while admission is unavailable. Over the concurrency limit the turn is queued:
the POST carries `X-Chat-Turn-Queued: true` and the snapshot `queued: true`,
and the stream stays silent until `RUN_STARTED`.
A failed global flag read returns 503 `chat_turn_config_unavailable`.
The POST is the first attachment. Closing it leaves generation running.
Work events carry decimal SSE IDs. Reconnect to
`GET /api/chats/{id}/turns/{turnId}/stream` with `Last-Event-ID` to replay
strictly after the last applied event. Treat IDs as opaque strings. The
committed AG-UI terminal suffix has its own ID range.

When the stream sends a named `gap` control, close it and load
`GET /api/chats/{id}/turns?turnId={turnId}`. Replace the turn's assistant
text with snapshot `content`, using `answerMessageId` as its AG-UI message
ID. Apply the snapshot's `stateSnapshot` as a replacement for run state.
It is an AG-UI `STATE_SNAPSHOT` containing `runId`, `status`, the
`parentRunId` for an approval resume, and any currently claimable interrupts.
For a running turn, `started` reports whether `RUN_STARTED` was checkpointed.
`step` and `reasoningId` name the active step and reasoning stream when set.
`reasoningOpen` and `textOpen` report whether their message streams are open.
`openToolCallIds` lists calls waiting for results, and `openToolArgs` lists
the calls whose argument streams are still open. A stopped or failed
snapshot can include `cancelledToolCallIds`.
Resume a running snapshot with `?after=<cursor>`. Use the transcript
endpoint for the full conversation. An AG-UI `MESSAGES_SNAPSHOT` replaces
a complete conversation, so the turn-scoped endpoint supplies its answer
directly.

To stop, call `POST /api/chats/{id}/turns/{turnId}/cancel`. The async stream
ends with `RUN_FINISHED` after a successful completion or pause commits, or
`RUN_ERROR` with a code for a stopped or failed turn. Pending tools on a
stopped or failed run receive `TOOL_CALL_RESULT` with content
`{"error":"cancelled"}`. Stopped text enters later model history as incomplete.
Failed text stays visible in the transcript. The question stays in model
history in both cases. The async agent stream ends on its AG-UI terminal
event.

A pause settles the turn as `finished` with its open interrupts. Submit the
answer to the interrupt through the usual AG-UI `resume` input. This creates
a new turn under the original question with no additional usage event.
`RUN_STARTED.parentRunId` names the claimed run even if settlement precedes
the first streamed frame. A replay of the old run can
still carry its original interrupt outcome. Use the current snapshot's
`approvalPending` to decide whether it can still be answered.

## The stream

`200`, `Content-Type: text/event-stream`, `Cache-Control: no-cache`. On the request-bound path each event is one SSE frame with `id: <TYPE>_<unix-ms>` and `data: <json>`. Every JSON object carries `type` and `timestamp` (unix ms). The examples below omit `id:` lines and `timestamp`.

While the run is silent (model reasoning, tool calls), the stream carries keep-alive comment lines `: ping` — a line starting with `:` that the WHATWG SSE spec says clients ignore, with no `data:` payload and no `id:`. A stream silent for at least 15 s gets one (checked once per 15 s). Clients must not treat comment lines as events.

Event types this server sends:

| Event | Notes |
|---|---|
| `RUN_STARTED` | always first. `threadId` (the chat id, also for a new chat) and `runId` |
| `STEP_STARTED` / `STEP_FINISHED` | `stepName` is the workflow node. On a fresh turn the names are `agentchat/retrieve`, `agentchat/answer`, `agentchat/sources`, `agentchat/suggest`, `agentchat/dead_end`; on a resume they are `act` and the node after it (for example `web_answer`), without the `agentchat/` prefix. **Match on the last path segment**: `retrieve`, `answer`, `sources`, `suggest`, `dead_end`, `act`, `web_answer` |
| `TEXT_MESSAGE_START` / `_CONTENT` / `_END` | the assistant text, `role: "assistant"`. Streamed in deltas for model answers; fixed texts (dead ends, action outcomes) arrive as one delta |
| `REASONING_START` / `REASONING_MESSAGE_START` (`role: "reasoning"`) / `REASONING_MESSAGE_CONTENT` / `REASONING_MESSAGE_END` / `REASONING_END` | only with `forwardedProps.reasoning`; before the text |
| `TOOL_CALL_START` / `_ARGS` / `_END` / `TOOL_CALL_RESULT` | an answer-time tool call by the model (`kb_search`, `topic_search`, `recommend_topic`, `memory_read`, `memory_write`). `TOOL_CALL_RESULT.content` is a JSON **string**: `{"result":"<text>","chunks":[...]}` (chunks only for `kb_search` with hits) or `{"error":"<text>"}` |
| `CUSTOM` `justrag.tool_chunks.v1` | right after a `TOOL_CALL_RESULT` that carried chunks (see Custom events) |
| `CUSTOM` `justrag.subagent_step.v1` | independent agents: one step of a running sub-agent, or its end (see Tool calls as steps) |
| `CUSTOM` `justrag.sources.v1` | once per answered turn, in the `sources` step: the turn's numbered sources |
| `CUSTOM` `justrag.message.v1` | once per **completed** turn whose answer was stored: the stored message id. Comes right before `RUN_FINISHED` |
| `RUN_FINISHED` | `outcome: {"type":"success"}`, or `outcome: {"type":"interrupt","interrupts":[...]}` at a dead end |
| `RUN_ERROR` | `{"type":"RUN_ERROR","message":"run failed"}`. Ends the stream instead of `RUN_FINISHED` |

The request-bound stream has no snapshot or state events. The async snapshot endpoint carries `STATE_SNAPSHOT`. This endpoint runs no follow-up, verification or confidence work.

### 1. Normal answer

Recorded (text deltas shortened):

```
data: {"type":"RUN_STARTED","threadId":"a9670fd6-3162-41e6-b1c6-0438cc913c15","runId":"7b96267e-12b3-4eae-b021-916e39139a97"}
data: {"type":"STEP_STARTED","stepName":"agentchat/retrieve"}
data: {"type":"STEP_FINISHED","stepName":"agentchat/retrieve"}
data: {"type":"STEP_STARTED","stepName":"agentchat/answer"}
data: {"type":"TEXT_MESSAGE_START","messageId":"1be3c26f-2185-46a2-b53b-5156bf864738","role":"assistant"}
data: {"type":"TEXT_MESSAGE_CONTENT","messageId":"1be3c26f-…","delta":"Basierend auf dem Handbuch"}
  … 83 deltas in total …
data: {"type":"TEXT_MESSAGE_END","messageId":"1be3c26f-…"}
data: {"type":"STEP_FINISHED","stepName":"agentchat/answer"}
data: {"type":"STEP_STARTED","stepName":"agentchat/sources"}
data: {"type":"CUSTOM","name":"justrag.sources.v1","value":[{"index":1,"fileName":"urlaub.md","fileId":"077db233-f2bd-4b58-b12b-3ccb460f6a19","content":"# Handbuch Urlaubsregelung\n\nBeschäftigte haben Anspruch auf 30 Arbeitstage …","score":1,"pages":null,"nodeKind":"leaf"}]}
data: {"type":"STEP_FINISHED","stepName":"agentchat/sources"}
data: {"type":"CUSTOM","name":"justrag.message.v1","value":{"aiMessageId":"5e57aaa6-c5f2-4107-be00-f28b48d0e77a","chatId":"a9670fd6-3162-41e6-b1c6-0438cc913c15"}}
data: {"type":"RUN_FINISHED","threadId":"a9670fd6-3162-41e6-b1c6-0438cc913c15","runId":"7b96267e-12b3-4eae-b021-916e39139a97","outcome":{"type":"success"}}
```

The answer cites sources as `[n]`; `n` is `index` in `justrag.sources.v1`. If the model searches again mid-answer, `TOOL_CALL_*` + `justrag.tool_chunks.v1` appear inside the `answer` step, and the extra hits continue the numbering in the final `justrag.sources.v1` (a chunk seen twice keeps its first number).

With `forwardedProps.reasoning`, the `answer` step starts with the `REASONING_*` block (recorded: `REASONING_START`, `REASONING_MESSAGE_START`, 180 × `REASONING_MESSAGE_CONTENT`, `REASONING_MESSAGE_END`, `REASONING_END`), then the text.

### 2. Dead end with an interrupt

The `retrieve` step routes a turn to a dead end when the KB has no files (`no_files`) or retrieval finds nothing (`no_evidence`). In an independent agent chat that has attached files and may run code there is no dead end: the agent answers from the files, and says so when they have nothing either. Otherwise the run then pauses with suggestions. Recorded on an empty KB, as the KB owner:

```
data: {"type":"RUN_STARTED","threadId":"a9670fd6-3162-41e6-b1c6-0438cc913c15","runId":"142708f3-9f92-4fd7-854a-d80c001490ae"}
data: {"type":"STEP_STARTED","stepName":"agentchat/retrieve"}
data: {"type":"STEP_FINISHED","stepName":"agentchat/retrieve"}
data: {"type":"STEP_STARTED","stepName":"agentchat/suggest"}
data: {"type":"STEP_FINISHED","stepName":"agentchat/suggest"}
data: {"type":"RUN_FINISHED", …}
```

The `RUN_FINISHED` in full:

```json
{
  "type": "RUN_FINISHED",
  "timestamp": 1791471065690,
  "threadId": "a9670fd6-3162-41e6-b1c6-0438cc913c15",
  "runId": "142708f3-9f92-4fd7-854a-d80c001490ae",
  "outcome": {
    "type": "interrupt",
    "interrupts": [{
      "id": "suggest-44544675-864c-4e50-a90d-76e7152116d3",
      "reason": "no_files",
      "message": "Dieses Thema enthält noch keine Quellen. Was möchtest du tun?",
      "expiresAt": "2026-10-09T14:51:05Z",
      "metadata": {
        "reason": "no_files",
        "query": "Was steht im Handbuch zur Urlaubsregelung?",
        "actions": [
          {"id": "library", "tool": "library_add_to_kb", "frontendTool": "pick_library_file",
           "label": "Datei aus meiner Bibliothek hinzufügen", "sideEffect": "kb_write", "requiresRole": "edit", "requiresCapability": "addSources"},
          {"id": "upload", "tool": "library_add_to_kb", "frontendTool": "upload_file",
           "label": "Datei hochladen", "sideEffect": "kb_write", "requiresRole": "edit", "requiresCapability": "addSources"},
          {"id": "confluence", "tool": "confluence_import", "frontendTool": "choose_confluence_space",
           "label": "Confluence-Bereich importieren", "sideEffect": "kb_write", "requiresRole": "edit", "requiresCapability": "addSources"}
        ]
      }
    }]
  }
}
```

Shapes:

```
Interrupt = {
  id: string,              // "suggest-<uuid>"; echo it in the resume
  reason: "no_files" | "no_evidence",
  message: string,         // in the request's language; show it as the assistant's text for this turn
  expiresAt: string,       // RFC 3339 UTC; 24 h after the pause
  metadata: { reason: string, query: string, actions: Action[] }
}
Action = {
  id: "web" | "library" | "upload" | "confluence",   // send back as actionId
  tool: string,            // informational; the server resolves the action by id, never by tool
  frontendTool?: "pick_library_file" | "upload_file" | "choose_confluence_space",
                           // present = the client must run this UI step before resuming
  label: string,           // button label in the request's language
  sideEffect: "external_read" | "kb_write",
  requiresRole: "view" | "edit",
  requiresCapability?: "addSources",   // present on the KB-writing actions
  args?: object            // server-set (web: {query}); never needs to be sent back
}
```

Messages (`de` / `en`): `no_files`: "Dieses Thema enthält noch keine Quellen. Was möchtest du tun?" / "This topic has no sources yet. What would you like to do?"; `no_evidence`: "Dazu habe ich in den Quellen dieses Themas nichts gefunden. Was möchtest du tun?" / "I found nothing about this in the sources of this topic. What would you like to do?".

Action labels (`de` / `en`): `web` "Im Web suchen" / "Search the web"; `library` "Datei aus meiner Bibliothek hinzufügen" / "Add a file from my library"; `upload` "Datei hochladen" / "Upload a file"; `confluence` "Confluence-Bereich importieren" / "Import a Confluence space".

Which actions are offered (display them in this order):

| Action | `no_evidence` | `no_files` | Who sees it |
|---|---|---|---|
| `web` | yes | never (an empty KB is a setup problem, not a missing fact) | `view` and up, only if the deployment has the built-in `web_search` tool **and** web search is switched on and configured (`web_search_enabled` plus both Google search keys) |
| `library`, `upload` | yes | yes | KB role `edit` and up holding `addSources` (they write to the KB; for an editor the KB's `editorAddSources` and `editorSeeSources`, KB admin and above always, a viewer never — see API.md § Source permissions) |
| `confluence` | yes | yes | KB role `edit` and up holding `addSources`, only if Confluence is switched on (`confluence_enabled`) **and** the user has a Confluence connection |

The server checks availability when it pauses and again when the resume arrives.
Immediately before a KB write, it revalidates the authenticated session and reloads
the user's effective KB role and the KB's current source permissions. If an action stopped being available in between (web search switched off, connection deleted), choosing it answers "Diese Aktion kann ich hier leider nicht ausführen." ("Sorry, I can't run this action here.") like any action that was not offered.

When nothing is left to offer, there is **no pause**: the turn completes with the plain dead-end text. Recorded for a `view` member on an empty KB:

```
data: {"type":"RUN_STARTED","threadId":"91d9c823-8d13-4d4d-96a1-7a940df8875e","runId":"6e99d9bd-…"}
data: {"type":"STEP_STARTED","stepName":"agentchat/retrieve"}
data: {"type":"STEP_FINISHED","stepName":"agentchat/retrieve"}
data: {"type":"STEP_STARTED","stepName":"agentchat/suggest"}
data: {"type":"STEP_FINISHED","stepName":"agentchat/suggest"}
data: {"type":"STEP_STARTED","stepName":"agentchat/dead_end"}
data: {"type":"STEP_FINISHED","stepName":"agentchat/dead_end"}
data: {"type":"TEXT_MESSAGE_START","messageId":"13dbba3b-…","role":"assistant"}
data: {"type":"TEXT_MESSAGE_CONTENT","messageId":"13dbba3b-…","delta":"Dieses Thema enthält noch keine Quellen."}
data: {"type":"TEXT_MESSAGE_END","messageId":"13dbba3b-…"}
data: {"type":"CUSTOM","name":"justrag.message.v1","value":{"aiMessageId":"5b13d048-3ca5-44d2-809c-06c9333ee23b","chatId":"91d9c823-8d13-4d4d-96a1-7a940df8875e"}}
data: {"type":"RUN_FINISHED","threadId":"91d9c823-…","runId":"6e99d9bd-…","outcome":{"type":"success"}}
```

So a `view` user gets: on `no_files` this plain text, on `no_evidence` only `web` (or plain "Dazu habe ich in den Quellen dieses Themas nichts gefunden." when web search is not available).

### 3. Resume

A resume is a new POST on the same thread with `resume` and no new message:

```json
{
  "threadId": "a9670fd6-3162-41e6-b1c6-0438cc913c15",
  "messages": [],
  "resume": [{
    "interruptId": "suggest-44544675-864c-4e50-a90d-76e7152116d3",
    "status": "resolved",
    "payload": {"actionId": "upload", "args": {"userFileIds": ["e858f665-8145-442a-868a-f17a0495b1a7"]}}
  }]
}
```

- `status: "resolved"` + `payload: {actionId, args?}` runs the chosen action. **The click is the approval**: there is no second confirmation step.
- `status: "cancelled"` (or a payload `{"cancelled": true}`, or a payload without `actionId`) cancels: the turn ends with "Okay, ich habe nichts unternommen." ("Okay, I haven't done anything.")
- Only these `args` keys are read; everything else is dropped: `library_add_to_kb`: `userFileIds` (array of library file ids); `confluence_import`: `spaceKey`, `rootPageId`; `web`: none.
- The server re-derives the offered actions from its own state and re-checks the caller's role at execution. An `actionId` that was not offered answers "Diese Aktion kann ich hier leider nicht ausführen." ("Sorry, I can't run this action here.") as a normal completed turn.
- A resume stores no user message and is not counted in the usage ledger again (the turn was counted when the question came in). The outcome text is stored as the turn's AI message.

Per action, what the client does first and what it sends:

| `actionId` | Client step before resuming | `payload` |
|---|---|---|
| `web` | none | `{"actionId":"web"}` |
| `library` | `pick_library_file`: let the user pick files from `GET /api/library/files` | `{"actionId":"library","args":{"userFileIds":["<id>", …]}}` |
| `upload` | `upload_file`: upload the file into the library with `POST /api/library/files` (see `docs/api-contracts/user-file-library.md`; a `200` deduplicated answer is fine), take the returned `id` | `{"actionId":"upload","args":{"userFileIds":["<id>"]}}` |
| `confluence` | `choose_confluence_space`: let the user pick a space (the existing Confluence UI/API of the KB settings) | `{"actionId":"confluence","args":{"spaceKey":"HRZ"}}` (`rootPageId` optional) |

Outcome texts (one `TEXT_MESSAGE` in the `act` step; the turn then completes), in the resume's `forwardedProps.language` (`de` / `en`):

| Action | Outcome | Text |
|---|---|---|
| `library` / `upload` | added | "Datei hinzugefügt – sie wird gerade verarbeitet. Frag gleich noch einmal." / "File added – it is being processed. Ask again in a moment." |
| | some added, some not | "N von M Dateien hinzugefügt – sie werden gerade verarbeitet. Die übrigen konnten nicht hinzugefügt werden. Frag gleich noch einmal." / "N of M files added – they are being processed. The others could not be added. Ask again in a moment." |
| | already in the KB | "Die Datei ist bereits eine Quelle dieses Themas." / "The file is already a source in this topic." |
| | none added: some already in the KB, the others failed | "Keine Datei hinzugefügt: N von M Dateien sind bereits Quellen dieses Themas, die übrigen konnten nicht hinzugefügt werden." / "No file added: N of M files are already sources in this topic, the others could not be added." |
| | not added (not in the caller's library, KB full) | "Die Datei konnte nicht hinzugefügt werden." / "The file could not be added." |
| | empty `userFileIds` | "Keine Datei ausgewählt – es wurde nichts hinzugefügt." / "No file selected – nothing was added." |
| `confluence` | import started | "Import gestartet – die Confluence-Seiten werden im Hintergrund importiert. Frag gleich noch einmal." / "Import started – the Confluence pages are being imported in the background. Ask again in a moment." |
| | source created, first sync not queued | "Der Confluence-Import wurde angelegt, aber noch nicht gestartet. Bitte starte die Synchronisierung in den Einstellungen des Themas." / "The Confluence import was created but has not started yet. Please start the sync in the topic settings." |
| | user has no Confluence connection | "Keine Confluence-Verbindung — bitte zuerst in den Einstellungen verbinden" / "No Confluence connection — please connect in the settings first" |
| | empty `spaceKey` | "Kein Confluence-Bereich ausgewählt – es wurde nichts importiert." / "No Confluence space selected – nothing was imported." |
| any | failure | "Das hat leider nicht geklappt. Bitte versuche es später noch einmal." / "Sorry, that didn't work. Please try again later." |

The added files are ingested in the background. The question is **not** re-run automatically: the user asks again once the file is processed (poll `GET /api/kb/{id}/files` for `status` if you want to show progress).

Recorded resume with `upload`:

```
data: {"type":"RUN_STARTED","threadId":"a9670fd6-3162-41e6-b1c6-0438cc913c15","runId":"a4664f42-30d5-482c-878d-8bc25fc1c436"}
data: {"type":"STEP_STARTED","stepName":"act"}
data: {"type":"STEP_FINISHED","stepName":"act"}
data: {"type":"TEXT_MESSAGE_START","messageId":"9cdd6ab8-…","role":"assistant"}
data: {"type":"TEXT_MESSAGE_CONTENT","messageId":"9cdd6ab8-…","delta":"Datei hinzugefügt – sie wird gerade verarbeitet. Frag gleich noch einmal."}
data: {"type":"TEXT_MESSAGE_END","messageId":"9cdd6ab8-…"}
data: {"type":"CUSTOM","name":"justrag.message.v1","value":{"aiMessageId":"013c53d5-5648-4e1d-9454-7cb6772ca239","chatId":"a9670fd6-3162-41e6-b1c6-0438cc913c15"}}
data: {"type":"RUN_FINISHED","threadId":"a9670fd6-…","runId":"a4664f42-…","outcome":{"type":"success"}}
```

`library` and `confluence` look the same with their texts. `web` runs the search and then streams a model answer from the web results in a `web_answer` step (`STEP_STARTED act`, `STEP_FINISHED act`, `STEP_STARTED web_answer`, `TEXT_MESSAGE_*` deltas, `STEP_FINISHED web_answer`, `justrag.message.v1`, `RUN_FINISHED`). The answer says that it comes from the web, names the URLs, and has **no** `justrag.sources.v1` (web results are not KB sources). The web search runs on the paused turn's query; on a follow-up that is the standalone (condensed) rewrite of the question, not its literal text (see `metadata.query`). The web answer sees only that query and the web results, never the earlier turns of the chat.

**Do not auto-load remote content from agent answers.** Web results are attacker-controllable text, and any model answer can echo a link or a Markdown image. Render images in agent answers as links (or not at all) instead of fetching them, and do not prefetch or unfurl links; open a link only on a user click.

Sending the same resume twice: the second answers `404 {"error":"no_open_interrupt"}` (recorded).

### Agent tools and approval levels

Each built-in tool of an agent has one of four levels, set on the admin page:

| Level | The model gets the tool | Before a call |
|---|---|---|
| `allow` | yes | runs at once |
| `ask_chat` | yes | approval card with **Allow once**, **Allow in this chat** (when `metadata.allowChat`) and **Deny** |
| `ask` | yes | approval card on every call; `metadata.allowChat` is `false` and a stored chat allowance is not used |
| `block` | no | — |

Defaults: `kb_search`, `load_skill`, `Read`, `Glob`, `Grep`, `memory_read`, `memory_write`, `TodoWrite`, `Write`, `Edit`, `Bash`, `SendUserFile`, `Agent` and `AskUserQuestion` start at `allow`; `web_search`,
`web_fetch` and `code_exec` at `ask_chat`. `Read`, `Glob` and `Grep` read what `load_skill` reads (and the chat's workspace): until
they have a saved level of their own they follow a saved `load_skill` level (`level` in `tool_status`;
`default` stays the catalog default). A save stores a file tool's level only when it differs from the one it would follow, so an unrelated edit on the admin page does not pin it. The next turn follows a change; a paused call whose tool
was blocked meanwhile resolves with "Tool call did not run" when resumed, and a denied call stays
denied even if its tool was set to `allow` in between. A resume that sends `scope:"chat"` for a tool
that no longer offers the chat allowance (now `ask` or blocked) approves that one call and stores
nothing; a resume is never refused for it, and the transcript records `scope:"once"`. The `kb_search` level governs the model's own
searches; an attached topic's first, automatic retrieval runs whenever a topic is attached. A
blocked `load_skill` also ignores a `/skill` command. Every approval card uses the
interrupt, resume and `justrag.tool_approval.v1` shapes described for Python below; `metadata.tool`
names the tool and `metadata.request.originalFunctionCall.args` holds the model's arguments (`query`
for `web_search`, `url` for `web_fetch`). A denied call is a tool result the model answers from.

**`Read`, `Glob`, `Grep`** read the chat's [workspace](#the-chats-workspace) and the files of the
skills available in the turn, mounted read-only at `/skills/<name>/` (rules and path layout in
[agent plugins](agent-plugins.md#skill-files-at-skills)). They are internal reads (group `read`,
default `allow`) and the model gets them in every independent agent chat, also without a plugin. Each result is capped at 16 KiB; a tool cuts
its own output first and says how to continue (`offset`).

**`web_search`** needs `web_search_enabled` plus both Google search keys. The model decides when
and how often to search (search, read, search again), up to `web.search_max_uses` calls per turn.
Each call fetches the top hits (up to 5) and gives the model each page's URL, title, fetch date and
extracted text (5,000 bytes per page), framed as untrusted data. `allowed_domains` /
`blocked_domains` drop hits before they are fetched; `location.country` narrows the search, city and
region are told to the model. Quota, switched-off and empty results come back to the model as a tool
result, not as a failed turn. Each page gets an equal share of the 24 KiB tool result, so every
returned page arrives whole in its fence. The dead-end `web` action of a topic turn uses the same
domain lists and location.

**`web_fetch`** needs `web_search_enabled` (no Google keys). It reads one URL in full: HTML as
extracted text, a PDF (up to 20 MiB) as its text, trimmed to 20,000 bytes. It reads only a URL from a
user message of the chat, from an earlier cited web page of the chat, or from this turn's
`web_search`/`web_fetch` results — never one the model made up (the comparison keeps path escaping,
a trailing slash and the fragment; a search hit that redirected may be read under its own address or
the final one). A page answering HTTP 400 or above is not read or cited. Domain lists apply to the URL, every redirect hop and every request the
rendering browser makes; the SSRF guard of `internal/fetcher` applies to every request. Both web
tools fetch without cookies (no state is shared between users). Up to
`web.fetch_max_uses` calls per turn. A refused URL, a blocked domain, an unreadable page or a timeout
is a tool result.

**`TodoWrite`** (group `act`) is the agent's task list, with Claude's name and input so skills written
for Claude use it: `{"todos":[{"content":"Search the web","activeForm":"Searching the web","status":"in_progress"}]}`,
`status` one of `pending`, `in_progress`, `completed`, the whole list each call (`[]` clears it). It
touches nothing outside the conversation and returns a short confirmation; at most 50 tasks of at
most 300 characters per text, `content` and `activeForm` not blank — anything else is a failed call
the model can correct. A call does not count against the turn's tool call cap
(`chat_answer_tools_max_rounds`); it has its own cap of 20 calls per turn (plugin sub-agents share it), is no longer offered once that
is spent, and stays offered after the other tools' cap is spent so the model can tick off its last task. The list lives in the call's arguments; the work log shows it
(see "Tool calls as steps").

#### The chat's workspace

Every independent agent chat has a small file tree at `/workspace`, the working directory of all its
agents: relative paths in every file tool start there. It is the agent's scratch space (notes, drafts,
intermediate results). It lasts for the whole chat, across answers, and is deleted with it. The user
has no view or download of it, and the prompt says so, so results belong in the answer. It is stored
in Postgres (`harness_workspace_files`), apart from the library and the code sandbox.

- **`Write`** `{file_path, content}` creates or replaces a text file; missing parent directories are created.
- **`Edit`** `{file_path, old_string, new_string, replace_all?}` replaces exact text. `old_string` must exist
  and, without `replace_all`, occur once.
- **`Bash`** `{command, description?, timeout?}` is **no shell**. It runs `mkdir [-p]`, `ls [-l -a -R]`, `mv`,
  `cp [-r]`, `rm [-r -f]` (for good) and `pwd`, joined by `&&`, `;` or newlines, with single or double quotes. The whole line is
  parsed first; anything else (pipes, redirects, variables, substitution, wildcards, braces, comments,
  other commands, also `cd`; only the habitual `2>/dev/null` and `2>&1` are ignored) runs nothing and returns an error that names what is supported and
  which tool to use. `&&` skips after a failure, `;` goes on, the last command that ran decides whether the
  call failed. `ls` marks a directory with a trailing slash. `description` and `timeout` have no effect.

All three are internal (group `act`, default `allow`, no condition) and act on the chat's own workspace only.
File tool calls (`Read`, `Glob`, `Grep`, `Write`, `Edit`, `Bash`) do not count against `chat_answer_tools_max_rounds`;
they have a cap of their own, 100 calls per run of an agent. `/skills` and `/results` (the full text of shortened tool results, see `agent-context.md`) are read-only for them; `Bash` works in `/workspace` only. `.` segments of a relative path are dropped,
`..` is refused. Text only: valid UTF-8 without NUL.

**Quotas**, checked in one transaction under a per-user lock, so parallel sub-agents cannot exceed them:
1 MiB per file, 500 files and directories and 10 MiB per chat, 100 MiB per user over all chats. A change past a
limit is refused as a whole with an error the model can act on; a change that does not grow anything always
passes. `rm` frees space.

**Content is DATA.** `Read` and `Grep` put a DATA line before a file's content, and the prompt says the same of
names and contents.

**Branching, editing, regenerating.** A branch (also the one behind editing a question or regenerating an answer)
gets a copy of the files as they are **now**, not as they were at the message it branches at; from then on the two
chats are independent. A retried answer keeps the current files. The copy counts against the
user's quota. When it does not fit, the branch is still created, without any file, and the branch response carries
`workspaceOmitted: true` (the web app says so in a toast).

**`SendUserFile`** (group `act`) hands finished workspace files to the user, with Claude's name and input:
`{files: [path, …], caption?}`, 1 to 10 paths with different file names, at most 30 files per answer. Each file is
saved in the user's file library (quota, deduplication by content, the upload blocklist) and listed in
`justrag.files.v1` and the answer's attachments, as the files of `code_exec` are. Every path is checked before the
first file is saved; a full library or a failed save is a tool error that names what went out before. Other fields
(`caption`, `status`) are ignored. Its calls count with those of the file tools. Only the main agent has it, never a sub-agent. The tool is `not_available` without a library.

**What the UI and the protocol see.** Of a `SendUserFile` call the step has the paths in `query`. Of a `Write` or `Edit` call only `{"file_path"}`, of a `Bash` call only
`{"command"}`, and only when the command parses, goes out as `TOOL_CALL_ARGS`, into the stored step (`query`) and
into the Agent-Protokoll (`arguments`), each cut at 200 bytes. The `TOOL_CALL_RESULT` of a `Read` or `Grep` carries only its `error`, `{}` on success.
File content stays in the agent's own history,
and in the approval request when an admin set the tool to ask.

**`AskUserQuestion`** (group `act`, levels `allow` and `block` only) asks the user something mid-turn,
with Claude's name and input: 1–4 `questions`, each with `question` (≤500 characters), `header` (cut to
12 characters), 2–4 `options` (`label` ≤100, `description` ≤500, optional `preview` ≤4,000, plain text)
and `multiSelect`. Question texts and the labels of one question must differ and carry no citation
marker; other top-level fields (Claude's `answers`, `annotations`, `metadata`) are ignored; anything
else is a failed call the model can correct. The client always offers an answer of the user's own.
Plugin sub-agents never get the tool, since they cannot pause. See
[Questions to the user](#questions-to-the-user).

**`Agent`** (group `act`) starts a sub-agent for one task, with Claude's name and input so skills
written for Claude use it: `{"description":"Thema A","prompt":"…","subagent_type":"general-purpose"}`.
`prompt` is required. `subagent_type` is left out, `general-purpose` or the name of a plugin's agent
(`<plugin UUID>/<name>` when two plugins define it); another value is an error that lists the valid
ones. `run_in_background: true` is refused with a result that says to call without it; `model` is
ignored. The result is the sub-agent's final text, up to 32 KiB.

- A general-purpose sub-agent uses the agent's model and has a context of its own: a fixed
  instruction and the prompt, nothing of the conversation. It gets the tools Atlas has in this turn
  (`kb_search` with a topic, the memory, web, file and code tools, `load_skill`, `TodoWrite` with its own list, connector tools),
  but not `Agent`, a plugin's `delegate_…` tools, `AskUserQuestion` or `run_skill_script`. A plugin's agent keeps its own
  instructions, tools and limits.
- Calls in one response run at the same time, at most 6; the others wait. Results go back in call
  order once all have ended. At most 20 calls per answer, counted across a pause and apart from
  `chat_answer_tools_max_rounds`.
- Limits per sub-agent: 40 model calls (the agent's `max_steps` when lower), 60 tool calls, 15
  minutes (less when the turn's own time runs out), and `web.search_max_uses` / `web.fetch_max_uses` of its own (the web rules hold for a plugin's agent too). `web_fetch` reads only
  its own web results and those URLs of the prompt that the agent may read itself: the model writes the prompt,
  so a URL it made up stays unreadable.
- A model call of a sub-agent that breaks off (lost connection, 408, 429, 5xx) is repeated up to twice; one that
  went silent once.
- A sub-agent that fails returns `{"error":"…","status":"failed"|"step_limit_reached"|"timed_out"}`,
  with the text it had in `partial_result`; the agent goes on. Stopping the turn ends all of them.
- Web pages and topic sources it finds are numbered into the answer's one source list, so its `[n]`
  are valid in the answer.
- Approval: a paused tool cannot be resumed inside a sub-agent, so each call asks once before it
  starts when the level of `Agent` or of one of its tools asks. `metadata.tool` is `Agent`, the
  arguments are in `originalFunctionCall.args`, and the payload is the one of a plugin sub-agent below, with
  only the tools that would ask in `tools`. Each call of a response has its own interrupt; a
  denied one does not run, the approved ones run in parallel, and a finished one is not run again.

**Citations.** Every page either tool returns is numbered into the turn's sources like a KB hit;
the model cites it as `[n]`. Its `ChatSource` carries `url`, `fileName` = page title, `content` = the
first 2,000 code points of the page text and `createdAt` = fetch time, and no `fileId`. A page seen
again in the same turn keeps its number.

**Plugin sub-agents.** A plugin agent may list built-in tools (`kb_search`, `web_search`,
`web_fetch`, `TodoWrite`, `Write`, `Edit`, `Bash`, `code_exec`, `load_skill`, `Read`, `Glob`, `Grep`); it gets those not blocked for Atlas, and works in the same `/workspace`. A
sub-agent's own task list is not shown in the work log. When one of them is at
`ask_chat` or `ask`, the delegation asks once before the sub-agent starts:
`metadata.tool` is the `delegate_…` tool and `metadata.request.toolConfirmation.payload` is
`{"agent":"<name>","plugin":"<plugin name>","tools":["web_search",…],"perCall":false,"grantKey":"…"}` — show "this agent may
use: …". Inside the approved run its tools do not ask again. `perCall: true` (one of them is at
`ask`) means no chat allowance is offered or accepted. When all its tools are at `allow`, the
delegation does not ask. An approval or chat allowance is bound to the plugin revision, the tool list
and how it asks (`grantKey`): after any of them changes, the delegation asks again, and a pending
approval of the old one resolves with "The delegation changed since it was approved". "Allow in this
chat" covers pending calls with the same `grantKey`, not every call of the tool. A reader without
`seeCitations` gets this payload, but not the call's arguments.

### Questions to the user

An `AskUserQuestion` call pauses the turn as a tool approval does: durable for the same 24 hours, in the
turn snapshot after a reload or a server restart, and a new message answers 409
`thread_has_open_interrupt` while it is open. It is no approval: no `allowChat`, no
`toolApprovals` entry. Its interrupt carries the questions as an elicitation request in the shape MCP
(`elicitation/create`) and ACP give one: `toolCallId` names the `AskUserQuestion` call, and
`metadata.requestedSchema` is a restricted JSON Schema the server builds from the checked questions (the
model writes none of it). It has one property per question, `q1` … `qN` in the order asked, all listed in
`required` in that order. `title` is the question's `header` (absent when empty), `description` the
question. A single choice is a string with titled consts in `oneOf` (MCP SEP-1330), a multiple choice
(`multiSelect`) an array of at least one of them in `items.anyOf`. An option's `description` and `preview`
(plain text to compare options by; absent when empty or equal to the label) are annotations:

```json
{"id":"…","reason":"user_question","toolCallId":"call-id","message":"The agent asks a question.",
 "metadata":{"tool":"AskUserQuestion","requestedSchema":{"type":"object","required":["q1","q2"],"properties":{
   "q1":{"type":"string","title":"Zeitraum","description":"Welcher Zeitraum?","oneOf":[
     {"const":"2025 (Empfohlen)","title":"2025 (Empfohlen)","description":"Nur neue Quellen"},
     {"const":"Alle","title":"Alle","preview":"1607 bis heute"}]},
   "q2":{"type":"array","title":"Themen","description":"Welche Themen?","minItems":1,"uniqueItems":true,
     "items":{"anyOf":[{"const":"Physik","title":"Physik"},{"const":"Chemie","title":"Chemie"}]}}}}}}
```

Every question also takes the user's own text in place of a choice (Claude's "Other"): a string of at
most 1,000 characters, for a multiple choice too. The texts are the model's words: show the question as Markdown without HTML at most, everything else as plain text.
Resume with an elicitation result as `payload`: `accept` with one value per question in `content`,
or `decline` / `cancel` without `content`, both of which skip:

```json
{"threadId":"…","messages":[],"resume":[{"interruptId":"…","status":"resolved",
  "payload":{"action":"accept","content":{"q1":"Alle","q2":["Chemie","Physik"]}}}]}
```

The server checks the answer against the questions stored with the pause, in the claim's
transaction: 400 `invalid_answer` leaves the question open, a second submit answers 409
`chat_turn_busy` while the resumed turn runs and 404 `no_open_interrupt` after it (one with the same `Idempotency-Key` attaches to the resumed turn). The reply is
saved with the admission, so the steps show it even if the resumed turn is stopped before it runs. The model reads
`{"answers":{"Welcher Zeitraum?":"Alle","Welche Themen?":"Physik, Chemie"}}` (the labels of a multiple
choice joined with `", "` in the order offered; own text as the user wrote it, trimmed). A skip, or
`status:"cancelled"`, tells the model to go on with sensible assumptions.
Several requests of one model response — questions and approvals — are one pause and resolved in one
resume. An elicitation result never approves a tool, and an approval decision never answers a question. If an admin blocks the tool while a question is
open, the answer still reaches the model, which is no longer offered the tool. A reader without `seeCitations` gets the questions and their own answers in full.

### Python approval on independent agent chats

Atlas offers the built-in `code_exec` when global `chat_code_exec_enabled=true`
(default false) and both app settings `SANDBOX_URL` and `SANDBOX_TOKEN` are
configured. The KB agent endpoint excludes this tool, including when both
features are enabled. An attached KB on the independent endpoint supplies
read-only evidence. Only the owner's chat attachments go into the sandbox.

On a new question, optionally send
`"forwardedProps":{"attachmentIds":["<user_files UUID>"]}`. Both library
and chat-scoped rows are accepted. IDs must be distinct and owned by the
caller. The existing `chat_attachments_max_per_message` limit applies.
The server links these files to the question on admission. Later code runs
receive stored originals from user and AI messages, newest message first.

When the model requests Python, render each interrupt in
`RUN_FINISHED.outcome.interrupts`. After reload use the pending turn's
`stateSnapshot.snapshot.interrupts` from `GET /api/chats/{id}/turns`.

```json
{"id":"approval-id","reason":"tool_approval","toolCallId":"call-id",
 "message":"Approve calling code_exec?","expiresAt":"2026-12-08T12:00:00Z",
 "metadata":{"tool":"code_exec","allowChat":true,
 "request":{"originalFunctionCall":{"id":"call-id","name":"code_exec","args":{"code":"print(6 * 7)"}}}}}
```

Show the Python source as escaped text. Treat names, Python, program output
and files as untrusted. Additional ADK metadata can be ignored. The source is
stored in the owner's ADK events and the approval checkpoint for replay.
The backend adds no code preview to the AI message or its trajectory.
Ordinary model-authored answer text can itself contain code.

Resume on the same agent POST. Use the interrupt ID for the decision and the
tool call ID to correlate the card with the tool timeline. Answer the whole
set of pending interrupts together. The server verifies ownership and claims
that set exactly once. Use a quoted idempotency key for transport retries.

```json
{"threadId":"<chat UUID>","resume":[{"interruptId":"approval-id","status":"resolved",
 "payload":{"approved":true,"scope":"once"}}]}
```

- **Allow once** sends `approved:true`. Scope defaults to `"once"`.
- **Allow in this chat** sends `approved:true,scope:"chat"`. Show this
  button only when `metadata.allowChat` is true. The global boolean
  `agent_chat_allow_chat_approval` defaults to true and accepts
  `"true"` or `"false"` through site configuration. Turning it off disables
  new grants and use of existing grants. Turning it back on honors saved
  grants. Each automatic approval emits a `CUSTOM` event
  `justrag.tool_approval.v1` with
  `{tool:"code_exec",toolCallId,approved:true,scope:"chat",automatic:true}`.
  After reload, `stateSnapshot.snapshot.autoApprovedToolCallIds` lists those call IDs.
  The UI can display “In diesem Chat erlaubt”. Each new chat starts without grants.
- **Deny** sends `approved:false` or `status:"cancelled"`. The sandbox
  receives zero calls for that decision. The model receives a refusal.

After the final AI answer and attachments commit, `CUSTOM`
`justrag.files.v1` carries an array of `{id,name,mime,size}` when there are
outputs. `justrag.message.v1` identifies the answer. A pause preserves earlier
output IDs and their sandbox aliases so a later approved call can read them.
Reload the final AI message's `attachments` via `GET /api/chats/{id}/messages`
(`userFileId,name,mime,size`). Download each file with the authenticated
`GET /api/library/files/{id}/download`. Content deduplication can give several
sandbox names one ID. History and the download header use the library row's
name. Inline previews are limited to PNG and JPEG via an image element.

### Completed tool approvals in the transcript

`GET /api/chats/{id}/messages` adds an optional `toolApprovals` array to the
original **user question** of an independent agent chat. The question ID is
stable across pauses, resumes and multiple AI answers. The owner needs
current view access to any attached topic. A fresh device can recover the
decisions from earlier questions, including after context compaction.

```json
{"id":"question-id","role":"user","toolApprovals":[
  {"runId":"run-1","toolCallId":"call-1","tool":"code_exec","interruptId":"approval-1","approved":true,"scope":"chat","automatic":false},
  {"runId":"run-2","toolCallId":"call-2","tool":"code_exec","approved":true,"scope":"chat","automatic":true},
  {"runId":"run-3","toolCallId":"call-3","tool":"mcp_archive_lookup","interruptId":"approval-3","approved":false,"scope":"once","automatic":false}
]}
```

Match a decision by the original `(runId,toolCallId)`. The UI shows it as a
badge on the call's row in the answer's step list (see "Tool calls as steps"
below). A decision whose call has no row, such as one in an answer stored
before calls were steps, keeps its own line. For a manual decision,
`interruptId` identifies the resolved interrupt. For an automatic decision,
match the call ID of the live `justrag.tool_approval.v1` in that run.
A denial or cancellation has `approved:false,scope:"once"`. An allow has
scope `once` or `chat`. Load pending requests and their arguments from the
turn snapshot. The transcript returns the latest 256 decisions per chat in
chronological order within each question, omits empty arrays and skips
identifiers exceeding 1,024 UTF-8 bytes. Older confirmation events that
predate scope recording use the protocol default `once`.

### Tool calls as steps

An independent agent chat answer's `trajectory` lists the answer's tool calls
in call order, after the skill steps they interleave with. Each call is a
`decision` event `agent_tool_call` with the tool in `reason`, its search text,
address, file path (`Read`, `Write`, `Edit`), command (`Bash`) or pattern (`Glob`, `Grep`) in `query` (otherwise an argument preview in `args`) and its id in
`tool_call_id`; a call that runs code (`code_exec`, `run_skill_script`) has
neither — its code stays with its approval. A `TodoWrite` call has neither
either: it carries the list it set in `todos` (`[{content, activeForm,
status}]`, absent for an empty or invalid list). An `AskUserQuestion` call
carries its question texts in `questions`, and its result event the user's
`answers` (question → answer, absent when skipped). Its outcome follows as
`agent_tool_call_result` or `agent_tool_call_failed` with the same
`tool_call_id`; a denied call fails. A dead end the user answered
(`no_evidence` / `no_files`) is a `decision` event `agent_input` with the route
in `reason` and the chosen action in `query` (`web`, `library`, `upload`,
`confluence`; absent when the user cancelled).
`load_skill` is the skill step `agent_skill_load` instead, and the framework's
confirmation calls are no steps. Each stretch of thinking between calls is a
`reasoning` event with its text in `text` (at most 32,000 characters over the
answer, redacted like the answer for a reader without citations); the answer's
`reasoning` field still holds the final run's thinking. The server builds the
list from the agent's events since the question when it stores the answer, so
an answer resumed after an approval lists the paused run's steps too. An
answer that has not stored its steps — still running, or stopped or failed
before it was written — gets them from the same events when the messages are
read (`GET /chats/{id}/messages`, nothing written), an ended one with its
`agent_worked` from the turn's start to its end. While
the answer runs, the UI builds the same rows from the AG-UI `TOOL_CALL_*` and
`REASONING_MESSAGE_CONTENT` events, starting a resumed answer from the paused
answer's steps, and the stored answer replaces them. For a reader without
`seeCitations` the stream's `TOOL_CALL_ARGS` carry `{}` (except for
`load_skill` and the `memory_*` tools), as the stored `query` and `args` are
removed for them. A `TodoWrite` call's arguments go out to them in one
`TOOL_CALL_ARGS` right before its `TOOL_CALL_END`, with every `[n]` marker
removed from the task texts (a text that was only markers reads `…`), as the
stored `todos` are for them. An `AskUserQuestion` call's arguments carry only
the question texts for them, its result their answers.

### Progress messages

Text the agent writes before a tool call is a progress message, not the answer. When the call starts, the
stream sends `CUSTOM` `justrag.interim_text.v1` with `{"toolCallId": "<the call>"}` right before its
`TOOL_CALL_START`: all text since the turn began, or since the last such event, moves out of the answer. The
UI adds it to the step list as the event `{"stage": "agent_note", "text": "…", "tool_call_id": "<the call>"}` and
clears the answer text; the stored `trajectory` holds the same event (`text` without `[n]` markers for a reader
without `seeCitations`). `load_skill`, `AskUserQuestion` and calls that wait for an approval count; `TodoWrite`
does not, the text before it stays.

The message's `content` is the text after the last tool call. A turn that ends without any (finished, stopped or
failed) keeps its last progress message as `content`, and that one is not in the `trajectory`. The turn
snapshot's `content` is the last message until more text comes: while the last `agent_note` has the same text,
it has moved already. The system prompt asks the agent for progress messages of one or two sentences in the
user's language. Answers stored before this event existed keep all text in `content`.

A sub-agent's call (`Agent`, its `description` in `query`; a plugin's `delegate_…`) has the sub-agent's own steps
nested: the same events with the call's id in `parent_call_id`, whose `tool_call_id` is unique only
within that call. They are its tool calls with their outcome and the skills it loaded, not its
thinking or task list, at most 400 calls per answer. While the answer runs, each arrives as
`CUSTOM justrag.subagent_step.v1`, whose value is the very event the answer stores. The same event without
`parent_call_id` (`agent_tool_call_result` / `agent_tool_call_failed` with the call's id) says that this sub-agent
has ended; its `TOOL_CALL_RESULT` comes only once all calls of the response have. A reader without
`seeCitations` gets the calls without `query` and `args`; a loaded skill keeps its name, as at the top level.

```json
{"stage":"reasoning","text":"Das Wetter suche ich im Web."}
{"stage":"decision","decision":"agent_tool_call","reason":"web_search","query":"Wetter Gießen","tool_call_id":"call-1"}
{"stage":"decision","decision":"agent_tool_call_result","reason":"web_search","tool_call_id":"call-1"}
{"stage":"decision","decision":"agent_tool_call","reason":"TodoWrite","tool_call_id":"call-2","todos":[{"content":"Search the web","activeForm":"Searching the web","status":"completed"},{"content":"Write the report","activeForm":"Writing the report","status":"in_progress"}]}
{"stage":"decision","decision":"agent_tool_call","reason":"Agent","query":"Thema A","tool_call_id":"call-3"}
{"stage":"decision","decision":"agent_tool_call","reason":"web_search","query":"A","tool_call_id":"x","parent_call_id":"call-3"}
```

The UI shows these steps as the answer's work log, the same in every chat
(topic chat, agent chat, role preview; `web/src/components/agentSteps/WorkLog.tsx`):
a header with the time first — "Arbeitet seit 12 Sek." while the turn works,
"12 Sek. gearbeitet" from `agent_worked` once settled, "Nach 12 Sek. gestoppt"
for a stopped turn — and one row per step with a lifecycle status (running,
waiting, done, failed, declined, stopped) and a title from one verb table
whose tense follows the status ("Sucht im Web …" / "Im Web gesucht" /
"Websuche fehlgeschlagen" / "Websuche abgelehnt"). A stretch of thinking is
titled with its own first line (its latest while it is written), not with a
label for thinking, and carries a neutral icon; without a readable line it
reads "Wird analysiert …" / "Analysiert". A row's detail folds under
it. The log is open while the turn works and its answer has not started, and
while it waits for a decision; it folds under its header once settled.

A pending decision — a tool approval, a question (`AskUserQuestion`), `no_evidence` / `no_files`, the chat's
step limit — is one request card (`RequestCard`) below the work log, outside
its fold; the call it is about is a `waiting` row. Once decided, the call is a
row with its approval badge, and an answered dead end an `agent_input` row with
the choice as its badge. A question is one row, "Rückfrage beantwortet" with the
answers in its line and each with its question in its detail, "Rückfrage
übersprungen", or "Rückfrage ohne Antwort" with the questions where nobody can
answer it (a read-only view, an expired pause). The paused answer has no footer. A resumed answer
keeps the paused runs' text above its own and the same transcript row. A
settled log shows consecutive finished calls of one tool as one row ("Im Web
gesucht (3×)") with each call a line of its detail; while the turn works every
call is its own row. The agent's task list (`TodoWrite`) is no row per call:
while the turn works the current list — set by the last call that ran or
streamed a complete list — stands under the header, outside the fold, done
tasks checked, the task in progress as the live line in its `activeForm`;
settled, it is one row "Aufgabenliste · 2 von 3 erledigt" where the first
call stood, the list folded in its detail. A failed, waiting, denied or
approved `TodoWrite` call keeps a row of its own (an approved one with its
badge). An automatic compaction during the turn follows the time
in the header ("Arbeitet seit 12 Sek. · Fasst den Verlauf zusammen …"). The
clock counts from the end of a queued wait, as the stored time does.
A sub-agent is one row with its task and state, its steps folded in the detail; while it works the line
ends with its current step. The header counts sub-agents ("3 Teilaufgaben bearbeitet"), not their steps.

### Chat step limit

Atlas has no default limit. Each invocation of the answer or web-answer
model consumes one step across the chat, including attempts that fail.
Retrieval, approvals and tool dispatch consume zero. The server reads
`MaxSteps` from the independent agent definition for each admission.
The last permitted model call can finish an answer using its current evidence.
The thread then stays read-only, including after reload. The terminal stream
includes `CUSTOM justrag.step_limit_reached.v1` with `{"limit":25}`, and
the turn's `stateSnapshot.snapshot.step_limit_reached` contains the same
object. Render a paused composer and offer to start a new chat.
Subsequent sends and resumes return HTTP 409 `{"error":"step_limit_reached"}`.

A zero `chat_turn_budget_seconds` leaves the inner time budget unlimited.
Positive budgets on code-enabled independent turns have a 300-second
minimum to accommodate a sandbox call, and a 3,600-second minimum while
`Agent` is not blocked. The outer
`chat_turn_max_runtime_agent_seconds` deadline and cancellation still apply.

### Stuck runs

The maximum runtime is a safety net. A run that makes no progress ends earlier:

- **Silent model.** A streamed model call that sends nothing for 5 minutes (no text, no reasoning, no
  part of a tool call) is stopped. It is repeated once when none of its text was shown yet; after
  that the turn fails with reason `timeout` and keeps the text it had.
- **Repeated calls.** From the third time in a row that a call with the same input returns the same
  result, the result carries a `notice`. After six, the call no longer runs and returns an error.
  After three such refusals the agent loses its tools and must answer. Up to 8 other calls may lie
  between two repeats; a changed result starts the count again. Each sub-agent has its own count.
- **Tool limits.** A tool call ends after 2 minutes, `code_exec` and `run_skill_script` after 5,
  `web_search` after 90 seconds (with the pages read by then), `web_fetch` after 30 seconds. The agent gets an
  error and goes on.
- **Wrap-up.** In the last 3 minutes (at most a fifth of the run) only the file tools,
  `SendUserFile` and `TodoWrite` are left, and in the final minute none, so the agent writes its answer from what it
  has. Other work is started so that it ends before that. A sub-agent wraps up the same way.

A turn paused for an approval or a question has ended; the decision starts a new one with its full time.

| HTTP | JSON `error` | Client action |
|---|---|---|
| 400 | `invalid_answer` | The answer does not match the open question. Read the turn again and answer its questions. |
| 400 | `bad_resume` | Supply an explicit boolean decision on a resolved approval and a valid scope. |
| 400 | `invalid_attachments` | Send distinct file UUIDs within the per-message limit, on a question. |
| 403 | `chat_approval_disabled` | Hide the chat-wide option and ask for a one-time decision. The pause remains open. |
| 404 | `attachment_not_found` | Remove the missing or unowned attachment. |
| 409 | `code_exec_unavailable` | Remove attachments on a new question, or deny the pending code call. |
| 409 | `step_limit_reached` | Show the paused state and offer a new chat. |

### 4. Cancel

Two kinds:

- **Cancel a dead end** (the user dismisses the suggestions): resume with `status: "cancelled"`. Recorded:

  ```
  data: {"type":"RUN_STARTED","threadId":"fe7772fa-93a1-480e-bef4-893454e452d5","runId":"1566e855-…"}
  data: {"type":"STEP_STARTED","stepName":"act"}
  data: {"type":"STEP_FINISHED","stepName":"act"}
  data: {"type":"TEXT_MESSAGE_START","messageId":"34fceef0-…","role":"assistant"}
  data: {"type":"TEXT_MESSAGE_CONTENT","messageId":"34fceef0-…","delta":"Okay, ich habe nichts unternommen."}
  data: {"type":"TEXT_MESSAGE_END","messageId":"34fceef0-…"}
  data: {"type":"CUSTOM","name":"justrag.message.v1","value":{"aiMessageId":"eaf28cfa-…","chatId":"fe7772fa-…"}}
  data: {"type":"RUN_FINISHED","threadId":"fe7772fa-…","runId":"1566e855-…","outcome":{"type":"success"}}
  ```

  Afterwards the thread accepts new messages again.

- **Time budget**: when the deployment or KB sets `chat_turn_budget_seconds` (> 0), a turn that runs longer is stopped server-side and ends with `RUN_ERROR` (`"run failed"`); nothing more than the user message is stored, as for any failed run. With `chat_async_turns_enabled` on, the shorter of this budget and `chat_turn_max_runtime_agent_seconds` applies and the turn settles as `failed/timeout` with its partial answer.

- **Stop a request-bound answer**: abort the HTTP request (close the `EventSource`/`fetch`). The server stops the model, records the run as cancelled and stores **no** AI message; the user message stays. No `RUN_FINISHED` or `RUN_ERROR` reaches the client (the connection is gone). Recorded: a turn aborted after 1.5 s left the user message and a `cancelled` run, no answer. The thread accepts new messages immediately.

### 5. Error

A run that fails after the stream started ends with:

```
data: {"type":"RUN_ERROR","message":"run failed"}
```

instead of `RUN_FINISHED`. Open text/reasoning messages are closed first. Nothing more than the user message is stored, so on reload the turn shows the question without an answer. Causes: the model provider failed, the dead-end pause could not be recorded, or a **completed answer could not be stored**: then the text already streamed, but `RUN_ERROR` follows instead of `justrag.message.v1` + `RUN_FINISHED`. Treat the streamed text as not saved.

A failing answer-time tool call is not a run error: its `TOOL_CALL_RESULT.content` is `{"error":"tool failed"}` (or a policy message), and the model continues.

The model's tool calls in one turn are capped, counted per call: by `chat_answer_tools_max_rounds` (default 5) in a topic's agent chat, at 50 in an independent agent's chat (Atlas), where the setting has no effect. `TodoWrite`, `Agent`, the file tools and the web tools have caps of their own. A call past the cap does not run: its `TOOL_CALL_RESULT.content` is `{"error":"Werkzeug-Budget für diese Antwort erschöpft: beantworte die Frage jetzt mit dem vorhandenen Kontext."}`, and the model then answers without tools.

## Custom events

### `justrag.sources.v1`

Once per answered turn, value = `ChatSource[]` (the turn's numbered sources; `[]` is possible). Same shape the legacy chat persists in `messages.sources`, and the same array the stored AI message carries on reload.

```
ChatSource = {
  index: number,        // the n in the answer's [n]
  fileName: string,
  fileId: string,       // the KB file id; empty for a web page
  url?: string,         // a web page from web_search / web_fetch; fileName is its title
  content: string,      // chunk text
  score: number,
  pages: number[] | null,   // null when the file has no page info
  nodeKind?: "leaf" | "summary",
  treeLevel?: number,       // RAPTOR summary level, omitted for leaves
  createdAt?: string,       // RFC 3339; see note
  publishedAt?: string      // RFC 3339; see note
}
```

Note: for KB sources `createdAt`/`publishedAt` are **not filled on this endpoint in this phase** (the agent chat runs no source-date lookup). A web source (`url` set) carries its fetch time in `createdAt`.

### `justrag.tool_chunks.v1`

After each answer-time tool result that carried chunks (today: a `kb_search` by the model), value `{toolCallId, chunks}`:

```json
{"toolCallId":"call_…","chunks":[{"id":"<chunk id>","file_id":"<file id>","file_name":"urlaub.md","content":"…","score":0.82}]}
```

The chunk keys are **snake_case** (the MCP tool-result shape). These are raw hits for showing tool activity; cite from `justrag.sources.v1`, not from here. The floor retrieval in the `retrieve` step emits no tool events.

### `justrag.message.v1`

Once per completed turn whose answer was stored, right before `RUN_FINISHED`: `{"aiMessageId":"<uuid>","chatId":"<uuid>"}`. `aiMessageId` is the stored AI message (use it for feedback via the existing `POST /api/kb/{id}/chats/{chatId}/messages/{messageId}/feedback`). Not sent for a dead-end pause (nothing stored), a cancelled or failed run.

## Citation visibility (`seeCitations`)

A caller without `capabilities.seeCitations` on the KB (a viewer while the
KB's `viewerSeeCitations` is off, an editor while `editorSeeCitations` is off)
gets the same run with the source attribution taken out of the stream:

- `justrag.sources.v1` is sent with value `[]`;
- `justrag.tool_chunks.v1` is sent as `{"toolCallId": "…", "chunks": []}`;
- a `TOOL_CALL_RESULT` keeps only its `error` key (`{}` when there is none),
  except for the `memory_*` tools, whose results are unchanged;
- `[n]` markers are removed from `TEXT_MESSAGE_CONTENT` and
  `REASONING_MESSAGE_CONTENT` deltas. A delta that could still turn into a
  marker (`"… ["`) is held back until the next one; a delta that is held back
  completely is not sent at all, and the rest goes out before
  `TEXT_MESSAGE_END` or `justrag.interim_text.v1`.

Everything else (steps, interrupts, `justrag.message.v1`, `RUN_FINISHED`) is
unchanged. The stored answer keeps its markers and its sources; a reload
through `GET /api/chats/{id}/messages` strips them for the same reader, and
returns them once the KB admin turns the flag on. The UI should hide its
citation chips from `capabilities.seeCitations` rather than from an empty
source list.

## Open interrupts after a reload

For an async pause, reload the turn snapshot and check `approvalPending` and `stateSnapshot.snapshot.interrupts`. For a request-bound pause, `GET /api/chats/{id}/messages` shows only the question. A thread whose pause is lost to the client (reload, lost `RUN_FINISHED`) answers `409 thread_has_open_interrupt` to new messages until the interrupt expires (24 h). Until that escape exists, keep the last `RUN_FINISHED` interrupt of a thread client-side (for example in `sessionStorage`, keyed by chat id) so the suggestions can be shown again or cancelled, and offer "start a new chat" on `409 thread_has_open_interrupt`.

## Interrupt expiry

24 h after the pause (`expiresAt`). The first resume after that answers `409 interrupt_expired` and closes the pause; any later resume answers `404 no_open_interrupt` (also when the server's 15-minute sweep closed the pause first). The thread then accepts new messages (recorded: an expired pause, resume 409, retry 404, new message runs normally).

## Current limitations (phase 2)

- Separate endpoint; the legacy `POST /api/kb/{id}/chat` is unchanged and remains the default chat.
- No post-response tasks: no follow-up questions, no citation/factuality verification, no confidence or conflict events. The trajectory carries the skill, tool-call and time-worked steps only.
- One-click approval: choosing a suggestion executes it. There is no separate confirmation dialog server-side; put any "are you sure" in the UI.
- On the KB endpoint (`POST /api/kb/{id}/agui/chat`) there is no web search during an answer, only via the dead-end `web` action. The independent agent route offers `web_search` and `web_fetch` as tools.
- Retrieval quality has not been evaluated against the legacy chat yet (eval gate deferred), and the sources carry no file dates.
- Retrieval: every search runs the production pipeline (`PrepareChatContext`) with the KB's configured system prompt, the current-date line (when `chat_date_awareness_enabled` is on) and the source-date lookup, and a follow-up's first search uses the standalone rewrite of the question over the chat's stored history (as the legacy chat does). **Not applied on this path yet:** knowledge-graph routing, the tabular (spreadsheet SQL) router, the recency lister ("Welche neuen Meldungen gibt es?"), query classification (so no HyDE / multi-query, no per-query-type tuning) and the session-memory / long-term-memory / tabular-guidance blocks the legacy chat adds to the system prompt. Answers on KBs that rely on those can differ from the legacy chat.
- Deleting the chat (`DELETE /api/chats/{id}`), leaving the KB, or deleting the KB also deletes the agent's stored conversation state for those chats.
- Request-bound pauses can be restored from the client's stored interrupt event.
- Usage: each new question counts once in the usage ledger (`surface: web`); resumes do not count.


### Plugin script approval

For `metadata.tool == "run_skill_script"`, the card displays the snapshot's command, source, plugin, skill and revision from `metadata.request.toolConfirmation.payload`. The existing resume shape and `allowChat` switch apply. Use the ordinary automatic approval event and file attachment events. The protocol tool-use, confirmation request and tool-result details include the script path. [Payload, size limits and grant scope](agent-plugins.md#running-a-skill-script)
