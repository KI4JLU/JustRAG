# Async chat turns

Turns belong to the authenticated user and chat. Turn routes for chats attached
to a topic also require current topic view access. A chat created in preview
uses the lower of the user's current topic role and the saved preview role.

The stream rechecks the authenticated session and these permissions every
three seconds. It closes if the session ends or view access is lost, and sends
a gap if citation visibility changes. The runner uses the same three-second
poll during generation, even with no stream attached. If access is refused, it
cancels the turn and saves the partial answer as `stopped`. If the check cannot
be made (Redis or PostgreSQL unavailable), the turn keeps running and settles
as `failed/interrupted` after 15 seconds without a successful check. Queued and
agent turns start only after a successful check. Write actions are refused
whenever their own check fails.

A turn belongs to the token that started it: logout, `POST /api/auth/refresh`
and the token's expiry end that token, so they stop its running turns.

Message history is authorized by chat ownership. Topic chat history remains
readable after view access is lost, with topic citations removed according to
the reader's current permissions and the saved preview role.

## Start a KB chat turn

With `chat_async_turns_enabled` on, `POST /api/kb/{id}/chat?stream=true` admits a
send or regenerate and attaches to its stream. The response includes
`X-Chat-Id` and `X-Chat-Turn-Id`. After `: open`, an unnumbered `admitted`
event carries `chatId`, `turnId`, `questionMessageId`, `answerMessageId`,
`status` and, for a queued turn, `queued: true` from the committed turn row. These identifiers are available even
when the first Redis batch is missing or the server starts draining after
admission. During drain the attachment can end after `admitted`. This control
does not set the replay cursor. The first numbered work frames carry
`{"chatId":"…","userMessageId":"…"}` and
`{"turn":{"id":"…","chatId":"…","status":"running"}}`. On replay, the
`running` frame describes the original admission. The opening sources frame
still carries the chat and question IDs, and `aiMessageId` comes after the
answer commits.

Send an optional `Idempotency-Key` as a quoted structured-field string of
1–128 characters (for example `Idempotency-Key: "a0b72f57-4ed1-4ce7-b0b7-dc4bef8acf18"`).
The server generates a key for a request without one. A retry with the same
key attaches to the existing turn for that user, subject to current chat and
topic permissions. If a chat ID is supplied, it must match the admitted turn.
Reuse a key only to retry the same send or regenerate. Retries and requests
refused because the queue is full skip paid topic routing. Admission repeats
these checks inside the transaction. [IETF Idempotency-Key draft](https://datatracker.ietf.org/doc/html/draft-ietf-httpapi-idempotency-key-header)

Validation and authorization precede admission. Admission saves the chat
when needed, the question or its regenerate reference, the answer placeholder,
the turn and one usage event in a transaction. Disconnecting stops the
attachment. Use the cancel route to stop generation. A KB turn starts with
the RAG deadline. The executor updates the kind and replaces the deadline
before dispatching the multi-step path, including comparison and any fallback
from that dispatch. Both deadlines are measured from admission, or from the
start of a queued turn.

## Queued turns

A send over the user's concurrency limit is admitted as a queued turn instead
of being refused. Admission writes the same rows, so the question, placeholder
and usage event exist at once. The turn has `status: "running"` and
`queued: true` on its snapshot, and the first attachment carries the header
`X-Chat-Turn-Queued: true`. It starts in admission order once one of the
user's turns settles and no older turn of the user still waits. `startedAt`
stays the admission time; the start replaces `deadlineAt`, and the runtime
limits count from the start. The owner's access is checked again before the
work runs. On the chat wire a stream attached to a queued turn sends this
event, and the same event with `false` before the first work frame:

```
event: queued
data: {"queued":true}
```

A queued turn that settles without starting gets no `false` event. AG-UI
streams send neither, because AG-UI clients reject any event before
`RUN_STARTED`; agent clients read the header or the snapshot. Cancel works as for a running turn and settles a
queued turn as `stopped` with empty content. Its server keeps the queued
work in memory and renews the lease while it waits. If that server stops, the
turn fails as `interrupted`. At most 10 turns per user can wait; the next
send returns 429 `chat_turn_limit` before any write. While the limit setting
cannot be read, a send is queued and a queued turn keeps waiting; nothing
starts against the default.

Disabling the flag restores the request-bound stream. A failed flag read returns
503 with `code: "chat_turn_config_unavailable"`. Retry with the same
`Idempotency-Key`. JSON responses and
the public API, OpenAI-compatible and Open WebUI endpoints are request-bound.
## Start an AG-UI agent turn

The independent `POST /api/agents/{agentId}/agui/chat` always uses this runner when its own global `agent_chat_enabled` gate is on.

With both KB chat flags on, `POST /api/kb/{id}/agui/chat` admits a turn with
`kind: "agent"` and the agent runtime deadline measured from admission.
The idempotency key and capacity limits apply to initial questions and
approval resumes. A resume is a new turn under the original question and
does not increment usage. The first attachment identifies the turn using
`X-Chat-Id` and `X-Chat-Turn-Id`. It streams AG-UI work and terminal
events, with the same numbered replay and gap recovery described below.
See the [AG-UI contract](agent-chat.md).

The agent route uses its request-bound stream when async admission is
disabled. Inline runs record their question when it is stored. To resume an
older inline pause with async admission enabled, the server matches the stored
approval invocation to one question. If it cannot identify exactly one, it
returns 409 with `error: "paused_question_unresolved"` before execution. The
pause stays open. A multi-step KB chat can also have `kind: "agent"`. A snapshot
with `stateSnapshot` identifies an AG-UI turn.

## Snapshot and resume

1. Call `GET /api/chats/{id}/turns`. It returns an array of turn snapshots, newest
   first, or an empty array. To reload just one snapshot use
   `GET /api/chats/{id}/turns?turnId={turnId}`. An unknown turn returns 404.
2. Render the snapshot's `content` in the message identified by
   `answerMessageId`. Apply its `status` and optional `reason`.
3. Connect to `GET /api/chats/{id}/turns/{turnId}/stream` to replay the frames
   strictly after that snapshot. Use `?after=<cursor>` on a fresh connection.
   When reconnecting to a stream with intact local state, use `Last-Event-ID`
   with the most recently applied event ID. The header takes precedence.

Each snapshot includes `id`, `chatId`, `questionMessageId`, `answerMessageId`,
`clientRequestId`, `kind` (`rag` or `agent`), `status`, optional `reason`,
`startedAt`, `deadlineAt`, optional `cancelRequestedAt`, optional `finishedAt`,
`completionRevision`, `cursor` and `content`. `postResponsePending` is present
and true while a finished answer still has an open post-response replay window.
Dates are RFC 3339. A cursor is
an inclusive, nonnegative, decimal sequence number scoped to one turn. Cursor
0 is the empty starting point. The text and cursor are committed together about
once a second while the turn runs. AG-UI snapshots also carry a
`stateSnapshot` event and expose `approvalPending: true` while a pause
can be resumed. The AG-UI snapshot includes the active protocol state at
that cursor. See the [AG-UI contract](agent-chat.md).

## Stream events

Unnamed work frames carry JSON `data:` payloads. Their `id:` gives the
frame's sequence. Some frames may be omitted under the reader's permissions,
so clients can see jumps without a transport gap.
Comments such as `: ping` are keep-alives.

On the KB chat wire, numbered frames with `{"content":"…"}` append text. If the degenerate answer
guard removes a run that began in an earlier chunk, the numbered
`{"replaceText":"…"}` frame contains the entire visible answer at that
sequence. Replace the accumulated text, then advance the cursor as usual.
The replacement follows the reader's citation permissions.

A named `gap` event has data `{"reloadSnapshot":true}`. The server sends it when
it cannot replay a continuous suffix or when the client has seen live text
that was lost before a crash checkpoint. Close the stream, reload the snapshot,
**replace** any accumulated text and reattach after the returned cursor if
the turn is running or has `postResponsePending: true`. If the checkpoint
still predates the retained Redis window, retry with backoff and a fresh
snapshot. A snapshot with a terminal status and a closed replay window is
authoritative after a gap. The Redis buffer holds up to
8,192 entries and a 2 MiB replay budget per turn, with a ten-minute idle
expiry after settlement. Ephemeral frames can disappear from that buffer.

A finished answer can still emit follow-up questions, verification and
refinement within the detached two-minute post-response budget. Readers can
attach during this window using the committed answer's cursor. A refined
answer, its citation projection and cursor, verification, and late trajectory
are committed together. An owner that exits before closing the window leaves
the previous committed revision available. The window expires automatically.

For the KB chat wire, after the final durable cursor has been replayed, a named `terminal` event
carries `status`, optional `reason` and `completionRevision`. It is followed
by the unnamed `data: [DONE]` frame and the stream closes. Close the client
stream on `[DONE]` to prevent automatic reconnect. Both are unnumbered controls
and never advance the replay cursor, as an interrupted turn can settle at an
earlier durable cursor than its last live frame. Duplicate terminal controls
are safe if a reconnect occurs at the final cursor. The AG-UI wire ends
with its numbered `RUN_FINISHED` or `RUN_ERROR` instead. Its terminal IDs
are allocated from a reserved range so they cannot collide with live work
IDs discarded after lease recovery.

## Stop, status and errors

`POST /api/chats/{id}/turns/{turnId}/cancel` takes no body and returns the
current `status` and, when set, `cancelRequestedAt`. It is safe to repeat.
A response of `running` with that timestamp means the stop has been recorded
and settlement is pending. A recorded cancellation wins if it is committed
before settlement.

| Status | Meaning |
|---|---|
| `running` | Work is admitted and may be streaming. The completion revision is zero. |
| `finished` | The answer is complete or the AG-UI run paused for input. |
| `stopped` | The user requested cancellation or the owner's access was refused. Keep the saved partial answer and include it as incomplete when building the next prompt. |
| `failed` | Reason is `error`, `timeout` or `interrupted`. Show the saved partial answer and exclude it from prompt history. The question stays in history. |

`GET /api/chats/{id}/messages` exposes `turnStatus` and optional `turnReason`
on AI messages from async turns. At settlement, reconcile the open transcript
with the saved message identified by `answerMessageId`. Keep any follow-up,
verification or refinement frames that arrived after the answer was saved.
Render a stopped or failed partial where its answer would normally appear. Prompt history skips running, failed and empty answers.
It prefixes a non-empty stopped answer with
`[Previous answer was stopped and is incomplete.]`. The question remains eligible for prompt history in every case.
Detached agent chat applies the `chat_answer_history_*` settings to prior
committed messages and keeps the current invocation and the events needed
for a claimed approval.

A terminal turn receives a positive completion revision ordered within its chat.
Shutdown, an expired owner lease or access that cannot be checked can settle a turn as `failed/interrupted`.
During shutdown, the server also waits within its bounded settlement window
for local executors to finish unwinding. The backend state-change hook receives
user, chat, turn, status and completion revision after admission and each
committed transition to a terminal status, including lease sweeps.

Before the SSE stream opens, errors use the regular JSON envelope. The routes
return 401 for missing authentication, 404 for an invalid or inaccessible
chat/turn ID, 403 for loss of topic view access, 400 for an invalid cursor,
and 503 for a stream attach during server shutdown. Once SSE is open, close or
reconnect on transport loss and use a snapshot to recover from `gap`.

The chat limit returns
409 with `code: "chat_turn_busy"` and `runningTurnId`. A full queue returns
429 with `code: "chat_turn_limit"`. Disabling async admission leaves snapshot,
attach and cancel available for existing turns.

## Turn state in the history

`GET /api/chats` (legacy and paged), `GET /api/kb/{id}/chats` and
`GET /api/library/chats` include these fields on each history row. The individual
chat lookups also include them.

```json
{
  "turn": {
    "id": "36e6acd2-2b47-462d-bea7-18787964d3e2",
    "status": "failed",
    "reason": "interrupted",
    "revision": 2
  },
  "unread": true,
  "manualUnread": false,
  "manualUnreadRevision": 0,
  "seq": 5
}
```

`turn` summarizes the latest admission. Its status is `running`, `finished`,
`stopped` or `failed`. Its reason is `error`, `timeout` or `interrupted` for a
failure and `null` otherwise. A terminal turn's `revision` is its completion
revision. A running turn carries the previous completed revision, or zero
before the first completion. This lets a client acknowledge an older answer
it displayed while a newer turn is running. A finished agent turn that paused
for the owner's answer (an approval or a question) carries
`"approvalPending": true` while that question is open and unexpired; the field
is omitted otherwise. Reading the chat does not clear it: answering the
question admits a new turn while async turns are enabled. A question never
reopens on the same turn. Closing a question does not advance `seq`: an
expiry sends no event (a client sees it on the next history load), and an
answer through the legacy stream (async turns switched off after the pause)
sends a `chat.turn` event with the same `seq`. A client therefore accepts a
same-`seq` state of the same turn that drops `approvalPending`, and never one
that raises it again. Chats without turns return `"turn": null`. Shared history omits agent threads without a topic and the owner lists them through `GET /api/agents/{agentId}/chats`. Library chats have their own history list.

A chat is unread when the owner marked it unread or its latest terminal
revision exceeds the owner's saved read revision. Finishing, failing and
stopping a turn all advance the completion revision. The separate
`manualUnreadRevision` starts at zero and advances whenever the manual flag
changes.

- `POST /api/chats/{id}/unread` takes no body and sets `manualUnread` to true.
- `POST /api/chats/{id}/read` accepts a non-negative integer `revision` and
  advances the highest acknowledged completion across devices, capped at the
  latest committed completion. An automatic receipt includes the observed
  `manualUnreadRevision` as the non-negative integer `manual_unread_revision`,
  for example `{"revision": 2, "manual_unread_revision": 0}`. It clears the
  manual flag only if that value still matches. An explicit menu action omits
  the field to always clear the flag. Use `revision: 0` to acknowledge the
  manual flag alone, including for chats without turns. A malformed body
  returns 400.

Both actions are idempotent and return 204 for an owned chat or 404 for a
missing or foreign chat. Successful responses include the resulting
`X-Chat-Manual-Unread-Revision` header. Both actions leave the chat's activity
order alone. After a chat is marked unread while open, the web client keeps
the mark until the chat is selected again or a new saved answer is displayed,
including a legacy answer without a completion revision.

On the authenticated [notification stream](notifications.md), admission,
settlement (including sweeps) and changes to either read field use
`event: chat.turn` with this `data` object.

```json
{
  "chatId": "9be48b34-6eb8-4005-b7c1-c506be20b22d",
  "kbId": null,
  "seq": 6,
  "turn": {
    "id": "36e6acd2-2b47-462d-bea7-18787964d3e2",
    "status": "failed",
    "reason": "interrupted",
    "revision": 2
  },
  "unread": false,
  "manualUnread": false,
  "manualUnreadRevision": 0
}
```

`kbId` is a UUID for a topic chat and `null` for a chat without a topic.
Each event reports the latest committed state when the stream reads it.
The per-chat `seq` strictly increases on admission, completion, an advanced
read revision or either change to the manual flag. History rows carry the
same sequence as events. Ignore rows and events whose `seq` is less than
or equal to the latest applied sequence for that chat.

A read acknowledgement carries the current turn (which can be `null`) and
clears `unread` once the latest completion is acknowledged and the manual
flag is clear. If a newer completion or manual mark raced the acknowledgement,
its unread state stays set. Events go only to the owner's streams. These
ephemeral events are independent of the
notification list, bell count and email. Refetch the history after
(re)connecting to recover missed events.
