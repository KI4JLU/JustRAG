# Independent agent chat context

Applies to threads created via `POST /api/agents/{agentId}/agui/chat`. Both context endpoints require authentication, ownership, the global `agent_chat_enabled` gate and current view access to any attached topic.

## Composer and summary cards

`GET /api/chats/{id}/context` returns 200 with the following shape. Owners can read stored context when the agent is unavailable to them. Values below illustrate a thread after one compaction.

```json
{
  "enabled": true,
  "usedPercent": 31,
  "thresholdPercent": 80,
  "shares": {"instructions": 6, "history": 14, "kb": 7, "tools": 4, "free": 69},
  "messageCount": 4,
  "toolCallCount": 1,
  "toolUse": [{"name": "kb_search", "count": 3}, {"name": "code_exec", "count": 1}],
  "compactions": [{
    "id": "521d24cb-ca95-4c79-8a8b-066888375c85",
    "at": "2026-12-07T13:32:02Z",
    "through": "2026-12-07T13:30:01Z",
    "summary": "Use the submission date in [7] handbook.pdf.",
    "counts": {"messages": 38, "files": 1, "sources": 1, "tokensBefore": 12400, "tokensAfter": 610}
  }]
}
```

- Draw the ring from `usedPercent`, with the marker at `thresholdPercent` when `enabled`. Each integer share is a percentage of the whole window. The five shares sum to 100. The total is the prompt token count the model last reported, plus an estimate of later events at four characters per token. Automatic compaction starts from the same count; its estimate of later events can differ slightly. ADK’s approval requests and replies are not part of the prompt and are not counted. An answer written from web results alone does not count as a report, because its prompt leaves out the earlier messages. Before the first report, and after a compaction until the next one, the whole total is estimated at four characters per token, including the latest answer's instruction, tool declarations and retrieval floor. The split into categories is always such an estimate, scaled to the total.
- The popover labels are instructions and plugins, chat history (including the rolling summary), attached topic excerpts (including `kb_search` results), other tool results, and free space. Plugin instructions, the skill catalog and slash-loaded skill bodies count as instructions. Responses from `load_skill`, connectors and delegated agents count as tools. `messageCount` counts raw conversation messages still in context. `toolCallCount` counts raw tool responses across both tool-related categories. `toolUse` lists every tool the agent called in the whole thread, summarized history included, with its call count, in the order of first use. A call that waited for approval counts once; ADK's own calls (`adk_…`) are left out. It carries names only: a delegated agent is `delegate_<name>_<hash>`, a connector tool `mcp_<name>_<hash>`. An unused thread has an empty list.
- Cards are ordered oldest first. Use the event `id` for deduplication, `through` for positioning a divider after covered history, and localize `at` for its time label. Display `summary` as untrusted text. It is the prose stored for the model. Raw messages remain available through the messages endpoint. An empty list means no compaction has been stored.
- Counts describe the inclusive covered range, excluding events kept raw. A later rolling summary can include messages from an earlier card. File and source counts refer to distinct files and numbered references from stored source lists. Source numbering is per invocation. When topic citation access is restricted, omit the text card (`summary` is absent) and source/file chips (both counts are zero). There is no open-task count. `tokensBefore` and `tokensAfter` estimate the size of the covered events and of their summary at four characters per token; they are not provider usage, and cards written before the fields existed omit them.
- An empty or short thread can have little enough context to display 0% after rounding. Refresh on thread open, on a compaction finish, and after turn settlement.

## Manual compaction and progress

`POST /api/chats/{id}/context/compact` takes no body and shares the `agent_generate` budget of 10 requests/minute per authenticated user. Exhausting it returns 429 with `Retry-After`. Current agent availability is required. An unavailable agent returns 404 `thread_not_found` before model access. Reaching the answer-step limit alone still allows compaction. On success it returns the same 200 snapshot as GET. It takes the chat row lock also used by turn admission. A running or queued turn blocks this action. An idle thread with an unresolved approval can compact a self-contained prefix before the pending call. The approval is still resumable.

During an agent turn, replayable AG-UI `CUSTOM` frames carry:

| Name | Value | UI |
| --- | --- | --- |
| `justrag.context_compaction_started.v1` | `{}` | Show “Fasse ältere Nachrichten zusammen …”. |
| `justrag.context_compaction_finished.v1` | `{"compacted":true,"id":"<event UUID>"}` | Clear the note and fetch context for the persisted card. |
| `justrag.context_compaction_finished.v1` | `{"compacted":false}` | Clear the note. The attempt produced no stored card. |

A recovered running `STATE_SNAPSHOT` includes `contextCompacting: true` while the note is active. Clear the note at terminal turn status as well, including disconnect/cancel recovery. The manual POST runs outside a turn and its pending HTTP state drives the note. A seeded “Neuer Chat mit Zusammenfassung” action is unavailable.

| Status | Error field | Meaning |
| --- | --- | --- |
| 401 | `unauthenticated` | Sign in. |
| 403 | `forbidden` | Access to the attached topic is unavailable. |
| 404 | `thread_not_found` | The ID is invalid, missing, owned by someone else, outside the agent surface, or the surface is disabled. POST also returns this when the agent is unavailable to the caller. |
| 409 | `context_busy` | A turn or another maintenance request has the thread. Retry after it settles. |
| 409 | `context_nothing_to_compact` | There is no eligible older prefix beyond the retained tail. |
| 409 | `context_compaction_disabled` | The global compaction switch is off. |
| 502 | `context_summary_failed` | The summarizer call failed or returned an incomplete summary (for example a summary model the provider key cannot use). Nothing was stored. |
| 409 | `not_available_in_preview` | Manual compaction requires the normal owner view. |
| 429 | Rate limiter response | Wait before requesting another generation. |

## Storage and administration

The runner uses ADK tail retention only. Four recent events stay raw. ADK preserves the live question, tool-call pairing, and branch/isolation boundaries. Independent runners use committed session history across turns, including the original events for a resume. Stopped replies use the committed partial text. Disabling the trigger still applies existing summaries. Summary events share the session's deletion lifecycle. No separate summary table is required.

Global-only site configuration:

| Key | Default | Saved values |
| --- | --- | --- |
| `agent_compaction_enabled` | true | Boolean |
| `agent_compaction_threshold_percent` | 80 | Integer 1–99 |
| `agent_compaction_model` | `model_tier_fast`, then provider default | Up to 256 characters. An unavailable model resolves to the provider default. |

The context ring and automatic compaction both use the effective answer model’s stored `ai_models.context_window`. Without one they use the global `chat_attachments_fallback_context_window` (default 32,768, allowed 4,096–10,000,000). The ring never calls the provider and also uses the fallback when no provider is active or its configuration cannot be read, so stored cards stay readable. A compaction outdates the last reported count for the trigger as well, so the turn after a manual compaction does not summarize again because of the replaced prompt. The backend restores any missing numbered source labels to the stored prose from the covered events, including references in a previous rolling summary. The summarizer uses the fast-tier completion path with thinking disabled when supported, a 60-second deadline, and a prompt that treats embedded conversation as data. Summarization uses zero Atlas or subagent steps. For unfinished skill work the summarizer is asked to retain the skill name and resource paths. Atlas can call `load_skill` again from the currently available plugin catalog.

For the admin Agent-Protokoll, read the ADK event with `actions.compaction`. It carries `customMetadata.eventType="session.context_compaction"`, `modelVersion` for the effective summarizer, and provider-reported `usageMetadata` (prompt, candidate, total and cached token counts when supplied). Missing usage means unknown. Customer responses omit these fields.

## Tool output

Before a result enters independent agent history, the complete JSON response is limited to 16 KiB for `kb_search` and the file tools (`Read`, `Glob`, `Grep`, `Bash`, which cut their own output first), 24 KiB for `web_search` and `web_fetch`, 32 KiB for `Agent` reports, and 8 KiB for `code_exec` and all other tools, including connector, skill and delegation results. The same caps apply to tools called inside a subagent. This includes structured fields and chunks. Oversized responses become a UTF-8-safe text preview with the original serialized byte size and a truncation notice inside the limit. The floor retrieval's rendered KB excerpt has a 16 KiB text limit. A tool call never archives a full stdout/stderr transcript here. Sizes describe the result received by the agent, after the sandbox's own stream limits. Files explicitly written by a tool follow its normal file contract.

**Full text.** What a cap takes away is not lost: the complete result is saved and the shortened one ends with `[Shortened: the first N of M bytes. Full text: /results/<file>]`. `Read`, `Glob` and `Grep` open these files; nothing can write there.

- Saved: results over their cap, the pages `web_search` (up to 256 KiB each) and `web_fetch` shorten, and results the batch budget below shortens. Not saved: results of the file tools, which can read on, and results the model saw in full.
- A saved web page is cited again when it is read: `Read` names its number in the current answer.
- A compaction summary names the 20 newest files, so the agent still finds them once the results themselves are summarized.
- Limits: 1 MiB per result, 5 MiB per chat, 50 MiB per user. Over a limit the oldest results go. They also go 30 days after the chat's last activity, and with the chat. A path that is gone says so; the cited sources and the shortened result in the history stay.
- Access: only the chat's owner, only in that chat. A result from a turn with a topic is readable only while the user may read the topic. A plugin's sub-agent sees the results of its own calls only, in the plugin revision it runs in. A branch starts with the results its source has; they count for both chats.
- Without object storage access, or with `Read` blocked for the agent, results are only shortened, as before.

**Parallel results.** The results of one response share a budget of a quarter of the model's window (32 KiB to 200,000 bytes). Over it, the largest are shortened first, to the same size, and end with a note that names the files with their full text (one per web page). Answers to `AskUserQuestion` are never cut.

### Scripted size check

A four-search, five-answer-call turn returned a 48,000-byte repeated-text chunk in the first search. With uncapped tool responses and compaction disabled, the serialized answer messages and tool declarations totaled an estimated 66,009 input tokens across five requests. The default caps and threshold reduced that estimate to 12,717 across the same five requests, without a summarizer call. At a forced 1% threshold on a 4,096-token window, the turn completed with five answer requests (12,705 estimated input tokens) and one summary request (153 estimated input tokens). These are local input-size estimates from the repository token counter with a scripted provider. Production token billing and prefix-cache hit rates require provider usage telemetry.
