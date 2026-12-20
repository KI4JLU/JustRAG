# Python execution in the independent agent chat

How a chat offers the `code_exec` tool: the model writes Python, the sandbox runs it with the files of the conversation, and files the code writes come back as downloads.
Backend: `go-backend/internal/codeexec` (turn, files, sandbox client), `internal/mcp/builtin/code_exec.go` (the tool), `internal/app/code_exec.go` (wiring). Setting up the sandbox: `docs/runbooks/code-exec-sandbox.md`.

The independent Atlas route offers the tool, with or without an attached KB. The approval, attachment and replay payloads are in [the agent chat contract](agent-chat.md#python-approval-on-independent-agent-chats). Topic chats in agent mode with an attached document (`chat_topic_agent_enabled`) and topic chats answered by the agent without one (`chat_topic_agent_questions_enabled`) use the tool too, see `docs/agent-orchestration.md` § Topic agent mode. Without a `codeexec.Turn` in the context it refuses every call; that keeps it out of the other topic chats and the planners.

## Overview

```go
// deps: codeExecutor from registerChatRoutes (internal/app/routes.go), nil = no sandbox configured
names := []string{ /* the chat's other tools */ }
if chat.ChatCodeExecAvailable(ctx, siteConfig, codeExecutor) {
	names = append(names, "code_exec")
}
tools, err := adkbridge.RegistryTools(reg, "", names) // "" = no topic

ctx = adkbridge.WithScope(ctx, adkbridge.Scope{UserID: userID, ChatID: chatID})
turn := codeexec.NewTurn(userID, files) // []userfiles.UserFile, newest first
ctx = codeexec.WithTurn(ctx, turn)
// ... run the agent ...
outputs := turn.Outputs() // []codeexec.OutputFile{ID, Name, Mime, Size}, oldest first, never nil
```

- Offer the tool only when `ChatCodeExecAvailable` says so: `chat_code_exec_enabled` (global, default off) is on and `SANDBOX_URL` and `SANDBOX_TOKEN` are set. The tool checks both again on every call.
- `code_exec` requires approval on every call and works without a topic role or `agents_allow_privileged_tools`. It does need an `adkbridge.Scope`, like every tool of the bridge.
- The tool arguments contain the code. `internal/agui` streams them in full to the client (`TOOL_CALL_ARGS`). The step trajectory of the existing answer-tools loop keeps their first 200 bytes (`previewArgs`) and stores them with the message. Atlas stores full arguments in the ADK event and interrupt checkpoint. It adds no argument preview to the AI message. Code can quote file contents.
- One `Turn` per chat turn. Its `code_exec` calls run one after another, even if the model asks for several at once.

## Files going in

- Pass the files of the whole conversation, newest first: what the user attached, and what earlier answers created (the attachments of the AI messages).
- Get them from `AttachmentStore.MessageAttachments` with the ids of **all** messages of the conversation, user and AI. It returns the files in the order of the ids, so pass the newest message first. Do not use `conversationAttachments`: it reads only user messages.
- Every file must be a `user_files` row of the user. **The file browser must therefore store its files as `user_files` rows**; any upload path and both scopes work.
- The sandbox gets the stored original, not the parsed text. The parser converts a Latin-1 CSV and detects its separator, so its preview looks clean, but `pd.read_csv` needs `encoding=` and often `sep=`. UTF-16 files need `encoding=` too; the preview of a UTF-16 text file is clean, that of a UTF-16 CSV is garbled.
- Only `ID` and `Name` of the rows are used. The tool loads each row again for `userID`; a file of somebody else is reported to the model as unavailable.
- The code finds the files in `/work/in`. If two have the same name, the newest keeps it and older ones become `name (2).csv`.
- A run gets at most 100 files and 50 MiB together. Files that do not fit are left out, and the model is told which.
- Files created earlier in the same turn are added automatically.
- `Turn.AddDerived` adds files made from the attachments, in memory only; they count against the same limits. A topic in agent mode uses it for each document's text (`.md`), printed lines (`.txt`, PDF with a text layer) and tables (`.csv`, index `__tables.json`): `docs/agent-orchestration.md` § Topic agent mode, "Files the agent reads".

Tell the model which files exist: name, size and, for tables, the columns and a few rows. For CSV and text files, also say that the file is the original and may need `encoding=` (`cp1252`, `utf-16`) or `sep=`. Do not put large files into the prompt as text. File names and contents are untrusted data, not instructions.

## Files coming out

- What the code writes to `/work/out` is stored in `user_files` with scope `chat`. The user's quota applies. At most 10 files and 25 MiB per run.
- Generated files follow the upload blocklist (`uploadcheck.DangerousName`): `.html`, `.svg`, `.xml`, `.js`, `.py`, `.exe` and others are not saved. Types the parser does not know, such as `.parquet` or `.zip`, are.
- A file that cannot be saved does not fail the run; the model is told.
- Outputs count against the user's quota until the chat is deleted. Files with scope `chat` do not show in the library, so the user cannot delete them there.
- After a timeout, saved files may be incomplete. The model is told; the chat should tell the user.
- Binary outputs have no text to put into a prompt. `LibraryTextSource.Text` returns `ErrUnsupportedType` for `.parquet` and `.zip` (since PR #264). A `.png` goes through OCR instead: expect a few labels, an empty text or `ErrUnparseable`. Do not treat any of this as a failed turn.

### Store

Link the outputs to the AI message when storing it: `AddMessageParams.AttachmentIDs` = the output ids, without duplicates. This writes `message_attachments`. Deleting and branching chats already handle these rows, and later turns do not read them as attachment text.

Outputs that no message links to are deleted after 24 hours. That covers turns that fail or are cancelled.

`user_files` holds one row per user and content. If the code writes bytes the user already has, `Outputs()` returns the existing id with the new name, so one id can appear under two names. The row, and with it the message history and the name in the download header, keeps the old name.

The owner's transcript also carries completed Python decisions on the original user question in `toolApprovals`, including denials and later automatic uses of a chat grant. [Approval fields and replay keys](agent-chat.md#completed-tool-approvals-in-the-transcript).

### Pause and resume

If a turn pauses and continues in a new request, keep the **id and name** of each output with the paused turn. On resume, load the rows, set each row's `Name` to the stored name, and hand them over in the same order:

```go
turn := codeexec.NewTurn(userID, files)
turn.Restore(rows) // []userfiles.UserFile with Name = the output's name
```

Without the stored name, the code would not find a deduplicated file under the name it wrote. A pause longer than 24 hours can lose the files.

### Client

Event sent once the AI message is stored and only if there are outputs:

```json
{"type": "CUSTOM", "name": "justrag.files.v1",
 "value": [{"id": "5e57aaa6-…", "name": "chart.png", "mime": "image/png", "size": 48211}]}
```

`value` is the JSON form of `turn.Outputs()`. After a reload, `GET /api/chats/{id}/messages` returns the same files in `attachments` of the AI message, as `{userFileId, name, mime, size}`. Render these attachments on the AI answer.

Download: `GET /api/library/files/{id}/download`, owner only, always sent as an attachment.

**Show only PNG and JPEG inline, through an `<img>`. Offer everything else only as a download, and never render HTML or SVG.** The content comes from code that a prompt injection may have steered.

## Results and errors

A finished run is a normal tool result (`result`). Its text says how the run ended, which files were saved or left out, and what the program printed (stdout and stderr, 64 KB each). `turn.LimitText(n)` caps that text for the model; the full stdout stays available to the server (`mcp.MetaStdout`, `adkbridge.WithResultHook`).

| What happened | Tool answer |
|---|---|
| The code ran | `result`: "The code ran without an error." |
| Python error | `result`: "The code ended with an error (exit code 1)." plus stderr |
| One process needs more than 900 MiB | usually `result`: as for a Python error, with `MemoryError` in stderr |
| Stopped after 60 s | `result`: "The code was stopped at the time limit of 60 seconds. …" plus partial output and the files written so far |
| No free pod within 15 s, or the user has another run | `error`: "The code sandbox is busy. The code did not run. Try again in a moment." |
| The runner died during the run or its answer was broken, usually because several processes together used more than 1 GiB | `error`: "The run crashed, probably because it used too much memory …" |
| Manager or runner pod unreachable, no answer in time, or an error from an ingress | `error`: "The code sandbox is not available at the moment. …" |
| Code or files larger than the sandbox accepts | `error`: "The code did not run: the input files or the code are too large for the sandbox." |
| The turn was cancelled | `error`: "The code run was cancelled." |
| The turn's or the tool call's time ran out before the run finished | `error`: "There was no time left to finish the code run. There is no result." |
| Switched off / not set up / no `Turn` | `error`: "Running code is switched off on this server." / "Running code is not set up on this server." / "Running code is not possible in this chat." |

In Go these errors are `*mcp.VisibleError`; the bridge passes their text to the model. The texts are written for the model, so do not parse them. `rag_code_exec_runs_total{outcome}` counts `ok`, `error`, `timeout`, `crashed`, `busy` and `unavailable`. `timeout` covers both a run stopped after 60 s (a normal result) and a sandbox request cut off because no time was left (an error). `crashed` and `busy` need the sandbox's own error code (502 `crashed`, 503 `busy`) or, for `crashed`, a broken answer. Every other 502 or 503, such as the manager's 502 `unreachable` or one from an ingress, counts as `unavailable`. "Too large" counts as `unavailable` too. Cancelled calls, and calls whose time ran out while waiting for an earlier one, are not counted.

## Time

One sandbox request takes up to 150 s: 15 s queue, 60 s run, the rest file transfer. A tool call may take 5 minutes, including the wait for earlier calls of the turn. So:

- If the chat applies `chat_turn_budget_seconds`, it must be 0 (no limit) or leave room for this; the maximum is 600. Atlas raises positive inner budgets below 300 seconds to 300 for code-enabled turns. The detached agent runtime deadline still applies.
- Keep the client's stream alive while a run takes place. `internal/agui` sends pings already.


## Activated plugin scripts

Atlas also exposes `run_skill_script` to eligible turns with an available Python skill. The approval binds the activated revision, script, arguments and stdin. A fresh pod receives read-only skill content under `/work/in/skills/<skill>` and the usual conversation inputs. Python runs there and outputs in `/work/out` attach to the answer through the existing file pipeline. Upgrade the runner alongside the backend. [Wire contract and deployment details](agent-plugins.md#running-a-skill-script)
