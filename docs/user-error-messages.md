# User-facing error messages

This is the single reference for every error message the web client shows: which
event leads to which message, in German and English. Errors reach users as clear,
localized status messages, never as generic or technical errors. Status:
**draft, pending sign-off by Sten and Steffen.**

## 1. How an error becomes a message

The backend answers an error with `{"error": "<English text>"}` and, where the
user can act on the cause, a stable machine-readable `code` (section 3). The web
client never shows the `error` text. One function does the mapping:
`userErrorMessage(err, t, { name, fallbackKey })` in `web/src/utils/userErrors.ts`.
A `fetch()` caller throws `await httpErrorFrom(response)` (an `HttpError` that
carries only the status and code), so the same function maps it. It maps the
`code`, else the HTTP status, to a translation key:

- a known `code` → its key (section 3)
- 403 → `errorForbidden` (S12)
- 429 → `errorRateLimited` (S13)
- no response (network), 502, 503, 504 → `errorServiceUnavailable` (S14)
- any other 5xx → `errorUnexpected` (S15)
- 413 / 415 without a code → `errorFileTooLarge` / `errorUnsupportedType`
- anything else (400, 404, 409 or 422 without a code, an error in the client) →
  the caller's `fallbackKey`, the feature's own message

German messages use the informal "du" and say "Thema" (EN "topic") for a
knowledge base. `{name}` is the file name, `{limit}` the size limit formatted for
the UI language.

Rules that apply to every message:

- **A refusal the shared list does not cover** (a 400 or 404 without a code, an
  error in the client) shows the calling feature's own message, e.g.
  `errorUploadFailed` („{name}“ konnte nicht hochgeladen werden.) or
  `chatSendError`. In the catalog this is written "*key* + S12–S15": the
  feature's key, with the shared cases on top.
- **A message that names a file is only used where the file name is known.** A
  chat send refers to its attachments by id, so a file refusal there shows
  `chatAttachmentsUnusable` („Ein angehängtes Dokument kann nicht verwendet
  werden. Entferne es und sende erneut.“). Without a name, `userErrorMessage`
  falls back to `fallbackKey`.
- **A batch upload shows one toast**: the first failed file's message, plus
  `uploadFailedMore` („{count} weitere Dateien konnten ebenfalls nicht
  hochgeladen werden.“) — `uploadFailureMessage` in the same file.
- **An SSE error frame keeps what already streamed** and appends the S11 message
  under it.
- **Identical toasts are shown once.** While a toast is on screen, the same
  message replaces it instead of stacking (`contexts/ToastContext.tsx`), so an
  unreachable server — every start-up load failing at once — shows S14 a single
  time.
- **A status that means something else on one endpoint is handled before the
  mapping.** The URL fetch's 502 means "the remote page is unreachable" (B09),
  not an outage; it carries `page_unreachable`.

## 2. Shared messages

The messages every feature shares. The catalog in section 4 refers to them by ID.

| ID | Case | Trigger | Key | DE | EN |
|---|---|---|---|---|---|
| S1 | File too large | 413 `file_too_large` (+ `limitBytes`) | `errorFileTooLargeLimit` / `errorFileTooLarge` | „{name}“ ist zu groß (höchstens {limit}). / „{name}“ ist zu groß zum Hochladen. | “{name}” is too large (maximum {limit}). / “{name}” is too large to upload. |
| S2 | Storage quota full | 413 `quota_exceeded` | `errorQuotaExceeded` | Dein Speicherplatz ist voll – „{name}“ wurde nicht hochgeladen. | Your storage is full – “{name}” was not uploaded. |
| S3 | Topic full | 400 `kb_full` (500 files, 1 000 in a public topic, or 500 MB) | `errorKbFull` | Dieses Thema hat die maximale Anzahl oder Größe an Quellen erreicht – „{name}“ wurde nicht hinzugefügt. | This topic has reached its maximum number or size of sources – “{name}” was not added. |
| S4 | Format not supported | 415, or 400 on upload, `unsupported_file_type` | `errorUnsupportedType` | Das Dateiformat von „{name}“ wird nicht unterstützt. | The file format of “{name}” is not supported. |
| S5 | File could not be read | 422 `file_unreadable` | `errorFileUnreadable` | „{name}“ konnte nicht gelesen werden. Die Datei ist möglicherweise beschädigt. | “{name}” could not be read. The file may be damaged. |
| S6 | No text | 422 `no_text` | `errorNoText` | In „{name}“ wurde kein Text gefunden. | No text was found in “{name}”. |
| S6a | Empty file | 400 `empty_file` | `errorEmptyFile` | „{name}“ ist leer. | “{name}” is empty. |
| S6b | File name too long | 400 `file_name_too_long` | `errorFileNameTooLong` | Der Dateiname ist zu lang. Benenne die Datei um und lade sie erneut hoch. | The file name is too long. Rename the file and upload it again. |
| S7 | Too long to read as chat context | 422 `too_large_for_context` on upload | `errorTooLongForContext` | „{name}“ ist zu lang, um im Chat als Kontext mitgelesen zu werden. Füge die Datei stattdessen als Quelle zum Thema hinzu. | “{name}” is too long to be read as context in the chat. Add the file to the topic as a source instead. |
| S7a | Attachments together too long | 422 `too_large_for_context` on send | `chatAttachmentsTooLongTogether` | Die angehängten Dateien sind zusammen zu lang, um im Chat als Kontext mitgelesen zu werden. Entferne eine Datei und sende erneut. | Together, the attached files are too long to be read as context in the chat. Remove a file and send again. |
| S8 | Reading took too long | 422 `parse_timeout` | `errorParseTimeout` | Das Lesen von „{name}“ hat zu lange gedauert. Bitte versuche es erneut. | Reading “{name}” took too long. Please try again. |
| S9 | Already in topic | 409 `already_in_kb` | `errorAlreadyInKb` | „{name}“ ist bereits in diesem Thema. | “{name}” is already in this topic. |
| S10 | Answer timeout | 120 s SSE idle watchdog (client, `SseIdleTimeoutError`) | `errorAnswerTimeout` | Die Antwort hat zu lange gedauert. Bitte versuche es erneut. | The answer took too long. Please try again. |
| S11 | Answer failed or interrupted | SSE `{"error"}` frame | `errorAnswerFailed` | Die Antwort konnte nicht vollständig erstellt werden. Bitte versuche es erneut. | The answer could not be completed. Please try again. |
| S12 | No permission | 403 | `errorForbidden` | Dafür fehlt dir die Berechtigung. | You don’t have permission to do this. |
| S13 | Too many requests | 429 | `errorRateLimited` | Zu viele Anfragen – bitte warte einen Moment. | Too many requests – please wait a moment. |
| S14 | Service not reachable | no response (network), 502/503/504 | `errorServiceUnavailable` | Der Dienst ist gerade nicht erreichbar. Bitte versuche es später erneut. | The service is currently unavailable. Please try again later. |
| S15 | Unexpected error | other 5xx | `errorUnexpected` | Ein unerwarteter Fehler ist aufgetreten. Bitte versuche es erneut. | An unexpected error occurred. Please try again. |
| S16a | Processing failed: format | file status `error`, stage `unsupported_type` | `fileErrorUnsupportedType` | Dieses Dateiformat wird nicht unterstützt. | This file format is not supported. |
| S16b | Processing failed: unreadable | stage `parse` | `fileErrorParse` | Die Datei konnte nicht gelesen werden. Sie ist möglicherweise beschädigt. | The file could not be read. It may be damaged. |
| S16c | Processing failed: indexing service down | stage `embedding` | `fileErrorEmbedding` | Die Datei konnte nicht durchsuchbar gemacht werden, weil ein Dienst nicht erreichbar war. Versuche es später erneut. | The file could not be made searchable because a service was unavailable. Please try again later. |
| S16d | Processing failed: interrupted | stage `canceled` | `fileErrorCanceled` | Die Verarbeitung wurde unterbrochen. Versuche es erneut. | Processing was interrupted. Please try again. |
| S16e | Processing failed: other | stage `processing` | `fileErrorProcessing` | Die Verarbeitung ist fehlgeschlagen. Versuche es erneut. | Processing failed. Please try again. |
| S16f | Processing failed: timeout | stage `timeout` | `fileErrorTimeout` | Die Verarbeitung hat zu lange gedauert. Versuche es erneut. | Processing took too long. Please try again. |
| S16g | Processing failed: not queued | stage `queue` | `fileErrorQueue` | Die Datei konnte nicht zur Verarbeitung eingeplant werden. Versuche es erneut. | The file could not be scheduled for processing. Please try again. |
| S16h | Processing failed: unknown stage | any other or no stage | `fileErrorUnknown` | Bei der Verarbeitung ist etwas schiefgelaufen. Versuche es erneut. | Something went wrong while processing. Please try again. |
| S16i | Processing failed: audio too large to transcribe | stage `too_large` | `fileErrorTooLarge` *(frontend key still to add; until then S16h shows)* | Die Audiodatei ist zu groß für die Transkription. Kürze oder komprimiere die Aufnahme und lade sie erneut hoch. | The audio file is too large to transcribe. Shorten or compress the recording and upload it again. |

The S16 messages appear under the failed file in the sources list, next to its
retry button, which is why each one ends with "Versuche es erneut". S16i is the
exception: the same file fails again, so it asks for a smaller file instead.

**Audio size limit.** Transcription sends the whole recording in one request,
so audio is limited to `STT_MAX_FILE_MB` (default 25 MB; set it to the same
value on server and worker). An upload over it is refused right away with
`413 file_too_large` and `limitBytes` ([S1](#2-shared-messages)); a file that
reaches the worker by another route (library, connector) fails with stage
`too_large` and is not retried.

**What S7 means.** The answer model reads attached documents in full, as
context for the question. It can only read a limited amount of text at once (its
context window), and attachments may use at most half of it
(`chat_attachments_context_share`). A document over that limit cannot be used
as an attachment. Added to the topic as a source, it is split into passages and
searched instead, so there is no such limit.

### Answer notices

The answer and its history preview use the same translated notice. The answer
keeps its saved partial text and offers **Continue** after a stop or **Retry**
after a failure.

| Outcome | Translation key | German | English |
|---|---|---|---|
| Stopped | `chatTurnStopped` | Die Antwort wurde gestoppt. | The answer was stopped. |
| Interrupted | `chatTurnInterrupted` | Die Antwort wurde unterbrochen, weil die Verbindung zum Server unterbrochen wurde. | The answer was interrupted because the connection to the server was lost. |
| Timed out | `chatTurnTimeout` | Die Antwort wurde abgebrochen, weil das Zeitlimit erreicht wurde. | The answer was cut short because it reached the time limit. |
| Error | `chatTurnError` | Die Antwort konnte wegen eines Fehlers nicht vollständig erstellt werden. | An error prevented the answer from being completed. |

## 3. Error codes

`API.md` § "Error codes" holds the API contract (which route sends which code);
this table maps codes to client messages. Async KB chat checks the running-chat
and per-user limits before writing a chat, a message or a usage event. The
three chat turn translations below are implemented in the web app.

| `code` | Status | Meaning | Message |
|---|---|---|---|
| `chat_turn_busy` | 409 | The chat has a running turn. `runningTurnId` identifies it. | `chatTurnBusy` — In diesem Chat läuft bereits eine Antwort. / An answer is already running in this chat. |
| `chat_turn_limit` | 429 | All of the user's turn slots are in use. | `chatTurnLimit` — Du hast zu viele laufende Antworten. Warte, bis eine fertig ist. / You have too many answers running. Wait for one to finish. |
| `chat_turn_config_unavailable` | 503 | The async turn setting could not be read. Retry with the same `Idempotency-Key`. | `chatTurnConfigUnavailable` — Der Chat ist vorübergehend nicht verfügbar. Versuche es erneut. / Chat is temporarily unavailable. Try again. |
| `file_too_large` | 413 | The file exceeds an upload size limit; `limitBytes` names the limit | `errorFileTooLargeLimit`, without a limit `errorFileTooLarge` ([S1](#2-shared-messages)) |
| `quota_exceeded` | 413 | The user's file library quota is full | `errorQuotaExceeded` ([S2](#2-shared-messages)) |
| `kb_full` | 400 | The topic has reached its file count or total size limit | `errorKbFull` ([S3](#2-shared-messages)) |
| `kb_join_required` | 403 | A chat route on a published public topic the caller has not joined | `errorKbJoinRequired`: Tritt dem Thema bei und sende deine Frage erneut. / Join the topic, then send your question again. |
| `kb_not_published_readonly` | 403 | A chat route (send, edit, regenerate, branch, answer feedback, rename, …) on a public topic the caller joined themselves while it is not published; the chats stay readable | `errorKbNotPublishedReadOnly`: Dieses Thema ist gerade nicht veröffentlicht. Neue Nachrichten sind erst wieder möglich, wenn es veröffentlicht ist. / This topic isn’t published right now. You can send new messages once it’s published again. |
| `unsupported_file_type` | 415, 400 on upload | No parser handles the format, or the extension is blocked | `errorUnsupportedType` ([S4](#2-shared-messages)) |
| `file_unreadable` | 422 | The format is supported but the file could not be read | `errorFileUnreadable` ([S5](#2-shared-messages)) |
| `no_text` | 422, 400 in library chat | The file contains no text | `errorNoText` ([S6](#2-shared-messages)) |
| `empty_file` | 400 | The file has zero bytes | `errorEmptyFile` ([S6a](#2-shared-messages)) |
| `file_name_too_long` | 400 | The file name exceeds 255 bytes | `errorFileNameTooLong` ([S6b](#2-shared-messages)) |
| `too_large_for_context` | 422, 400 in library chat | The documents do not fit the answer model's budget | upload: `errorTooLongForContext`; send: `chatAttachmentsTooLongTogether` ([S7](#2-shared-messages)) |
| `parse_timeout` | 422 | Reading the file took longer than the server allows | `errorParseTimeout` ([S8](#2-shared-messages)) |
| `duplicate_content` | 409 | The add-text dialog shows the existing library file and offers reuse or a separate new file | `textDuplicateTitle` |
| `duplicate_file_unavailable` | 409 | The confirmed file is no longer available. Return to the filled draft so the user can add the text again. | `textDuplicateUnavailable` |
| `already_in_kb` | 409 | The topic already holds this file | `errorAlreadyInKb` ([S9](#2-shared-messages)) |
| `invalid_update_interval` | 400 | The topic interval must be 1–36 months, or null for none | `updateIntervalInvalid` |
| `update_interval_required` | 409 | A shared or public topic cannot turn its interval off | `updateIntervalRequiredError` |
| `rating_requires_use` | 403 | Rating a topic without an own chat in it | `rateRequiresUse` |
| `publication_not_ready` | 422 | Proposing a topic that does not meet every checkup rule; the body carries the `checkup` | `pubNotReadyError` (the section reloads the checkup) |
| `publication_open_proposal` | 409 | Proposing a topic that already has an open proposal | `pubOpenProposalError` |
| `publication_not_private` | 409 | Proposing a topic that is already public | `pubNotPrivateError` |
| `publication_review_closed` | 409 | Submitting an expert review that ended (deadline passed or proposal decided) | `revClosedError`; the review banner goes away |
| `invalid_technical_kind` | 400 | Unknown or misplaced technical-report kind | `techInvalidKind` |
| `invalid_tech_report_filter` | 400 | Invalid queue filter | `techInvalidFilter` |
| `invalid_tech_report_update` | 400 | Invalid status, note or issue URL | `techInvalidUpdate` |
| `invalid_upload` | 400 | The request is not a well-formed file upload | `errorUploadFailed` (the upload fallback, section 1) |
| `translator_model_failed` | 502 | The translation model could not answer, or answered with no usable result | `errorTranslatorModelFailed`: Das Sprachmodell konnte nicht antworten. Bitte versuche es erneut. / The language model could not answer. Please try again. |
| `translator_model_timeout` | 504 | The model did not answer in time (30 seconds plus 10 ms per character sent, at most 110 s) | `errorTranslatorModelTimeout`: Das Sprachmodell hat zu lange gebraucht. Bitte versuche es gleich noch einmal. / The language model took too long. Please try again in a moment. |
| `translator_model_unavailable` | 503 | No model provider is active, or it rejects the credentials; only an administrator can fix that | `errorTranslatorModelUnavailable`: Die Übersetzung ist gerade nicht verfügbar. Bitte wende dich an die Administration. / Translation is not available right now. Please contact the administration. |
| `glossary_too_many_entries` | 400 | A translator glossary (create, update or CSV import) has more than 5,000 entries; the limit is `config.limits.glossaryEntriesMax` | *(frontend key to add; until then the glossary form's own fallback shows)* |
| `glossary_term_invalid` | 400 | A glossary term is longer than 500 characters (`config.limits.glossaryTermMaxRunes`) or holds a control character or line break | *(frontend key to add; until then the glossary form's own fallback shows)* |
| `translator_disabled` | 403 | The translation extension is switched off (`translator_enabled`) | `errorTranslatorDisabled`: Die Übersetzung ist nicht aktiviert. / Translation is not switched on. |
| `account_disabled` | 403 at login, 409 | An admin disabled the account | `errorAccountDisabled` |
| `local_auth_disabled` | 409 | Local login is switched off (`local_auth_enabled`) | `errorLocalAuthDisabled` |
| `setup_link_invalid` | 404 | Unknown setup/reset link, or its account is disabled or no longer local | `errorSetupLinkInvalid` |
| `setup_link_used` | 410 | The link was used already | `errorSetupLinkUsed` |
| `setup_link_expired` | 410 | The link is older than 72 hours | `errorSetupLinkExpired` |
| `password_invalid` | 400 | The new password breaks the rule (8 characters to 72 bytes) | `errorPasswordInvalid` |
| `username_invalid` | 400 | A new local username breaks the rule | `errorUsernameInvalid` |
| `username_taken` | 409 | The username exists already, in any letter case | `errorUsernameTaken` |
| `username_reserved` | 409 | A seed account's name, or one with pending topic invitations | `errorUsernameReserved` |
| `not_local_account` | 409 | The admin route changes only local accounts | `errorNotLocalAccount` |
| `system_account` | 409 | A link, disable, role change or delete for a system account (a local seed account) | `errorSystemAccount` |
| `notification_superseded` | 409 | Marking a notification unread: a newer unread entry of the same topic exists | `notifSupersededHint`, shown as a hint (info toast); the entry stays read |
| `email_unavailable` | 409 | Address change requested, or a setup/reset link to be mailed, but the server sends no mail | `notifEmailUnavailableError` |
| `email_invalid` | 400, 409 | The new account address, or the address a setup/reset link was to go to, is not one valid address | `notifEmailInvalid` |
| `account_no_email` | 400, 409 | A setup/reset link was to be mailed to an account without an e-mail address | `errorAccountNoEmail` |
| `password_link_stale` | 409 | The link to mail is no longer the account's open link (used, replaced or expired) | `errorPasswordLinkStale` |
| `email_unchanged` | 400 | The new account address is the current one | `accountEmailUnchanged` |
| `email_not_changeable` | 403 | An LDAP or SSO account asked to change its address | `accountEmailNotChangeable` |
| `email_change_needs_confirmation` | 403 | `PATCH /api/users/{id}` changed the caller's own address (non-admin) | `accountEmailNeedsConfirmation` |
| `ldap_id_attribute_in_use` | 400 | An LDAP provider's `uniqueIdAttribute` changed while accounts are bound under it (admin login-providers form) | `errorLdapIdAttributeInUse` |
| `announcement_invalid` | 400 | An edited announcement breaks the system notice's rules (empty text, too long, bad tone or link) | `announcementInvalid` |
| `announcement_not_editable` | 409 | A release entry was to be edited | `announcementNotEditable` |
| `verification_too_soon` | 429 | A confirmation link was requested within a minute of the last one | `notifVerificationTooSoon` |
| `email_send_failed` | 502; `email.code` in the `POST /api/admin/users` answer | The confirmation mail, or a setup/reset link mail, could not be sent | `notifEmailSendFailed` |
| `verification_invalid` | 400 | The confirmation link is unknown, used, replaced or expired | `notifVerificationInvalid` |
| `source_paused` | 409 | `POST /kb/{id}/web-sources/{sourceId}/sync` on a paused web source | `webSourcePaused` (the row offers „Fortsetzen" instead) |
| `source_syncing` | 409 | `PATCH /kb/{id}/web-sources/{sourceId}` with a `status` while the source syncs | `webSourceSyncing` |
| `research_busy` | 429 | `POST /kb/{id}/web-research` while the caller has 3 web research runs working | `researchBusy` |
| `research_storing` | 409 | `POST /research/{runId}/abort` after the worker began storing the report | `researchCancelTooLate` |
| `folder_name_taken` | 409 | A library folder of this name already exists at that level | `filesFolderNameTaken` (the folder-name prompt checks it as typed; this is the fallback) |
| `kb_leave_keep_unavailable` | 409 | `POST /kb/{id}/leave` with `deleteChats: false` on a topic the caller cannot see after leaving (private, or staged and only self-joined); nothing changed. `GET /kb/{id}/membership/impact` → `canKeepChats` lets the leave dialog avoid it | `kbLeaveKeepUnavailable` (proposed; DE „Deine Chats können hier nicht behalten werden, weil du das Thema nach dem Verlassen nicht mehr siehst. Verlasse es mit dem Löschen der Chats.", EN "Your chats can't be kept here, because you won't see this topic after leaving. Leave it and delete the chats.") |

On a chat send, every file code other than `too_large_for_context` shows
`chatAttachmentsUnusable`, because the send knows no file name.

**"Could not be read" vs "not supported".** The two are told apart by whether a
parser exists for the file. A supported format whose parser fails, such as a
corrupt PDF or an image while the OCR binary is missing, is 422
`file_unreadable` (S5). Only a file no parser handles, such as an `.exe`, is
`unsupported_file_type` (S4).

**`error` read as a code.** The backend keeps `quota_exceeded`, `already_in_kb`
and `too_large_for_context` in `error` as well. `errorInfoFromBody`
(`utils/userErrors.ts`) uses `error` as the code when a body carries no `code`,
so a backend without codes still maps correctly. It is the only client code that
reads `error`, and the fallback can go once every deployed backend sends `code`.

## 4. Message catalog

Every place in `web/src` (tests and stories excluded) where an error message
reaches the user. **Where** is `path:line` relative to `web/src` in the current
working tree. **Shown today** is what the user sees in this working tree. A key
marked *(proposed)* does not exist yet; its text is a proposal. "+ S12–S15" after
a key means the shared cases apply on top of it (section 1). Language ternaries
that are not error surfaces are left out (`ChatView.tsx` citation labels,
`MessageContent.tsx` tooltips, `BranchTreeNav.tsx`, `pages/Login.tsx:236–237`).

### A. Every user

Chat, composer, upload, sources sidebar, login, profile pages.

| ID | Where | When | Shown today | Message key | DE | EN | Status |
|---|---|---|---|---|---|---|---|
| A01 | `hooks/useFileManagement.ts:118` | Topic upload refused with a code or status of section 2 | The case's message for the first failed file | S1–S4, S6a, S6b, S9, S12–S15 | (section 2) | (section 2) | done |
| A02 | `hooks/useFileManagement.ts:118` | Topic upload refused without a code (400, 404, 409, `invalid_upload`) or a client error | „a.pdf“ konnte nicht hochgeladen werden. | `errorUploadFailed` | „{name}“ konnte nicht hochgeladen werden. | Could not upload “{name}”. | done |
| A03 | `utils/userErrors.ts:154` (via `hooks/useFileManagement.ts:118`) | More than one file of a batch failed | Appended to the first file's message | `uploadFailedMore` | {count} weitere Dateien konnten ebenfalls nicht hochgeladen werden. | {count} more files could not be uploaded either. | done |
| A04 | `utils/chatAttachments.ts:41` (chip text via `hooks/useComposerUploads.ts:66`) | Composer attachment refused with a code or status; 503 "attachments not available" is S14 | The case's message for that file | S1–S9, S12–S15 | (section 2) | (section 2) | done |
| A05 | `utils/chatAttachments.ts:41` | Composer attachment refused without a code (400, 404) | „a.pdf“ konnte nicht hochgeladen werden. | `errorUploadFailed` | „{name}“ konnte nicht hochgeladen werden. | Could not upload “{name}”. | done |
| A06 | `hooks/useComposerUploads.ts:68` | Upload failed outside the request | „a.pdf“ konnte nicht hochgeladen werden. | `errorUploadFailed` | „{name}“ konnte nicht hochgeladen werden. | Could not upload “{name}”. | done |
| A11 | `hooks/useChatStream.ts:210` | Send refused, 422 `too_large_for_context` | The S7 send message | `chatAttachmentsTooLongTogether` (S7) | Die angehängten Dateien sind zusammen zu lang für den Chat. Entferne eine Datei und sende erneut. | The attached files are too long for the chat together. Remove a file and send again. | done |
| A12 | `hooks/useChatStream.ts:215` | Send refused with another file code (415/422 `unsupported_file_type`, `file_unreadable`, `no_text`, `parse_timeout`); the body names the attachment in `fileName` | „a.pdf“ konnte nicht gelesen werden. Die Datei ist möglicherweise beschädigt. Entferne die Datei und sende erneut. | the case's key (S4, S5, S6, S8) + `chatAttachmentRemoveHint` | (case text) + Entferne die Datei und sende erneut. | (case text) + Remove the file and send again. | done |
| A12a | `hooks/useChatStream.ts:217` | Same, from a backend that does not send `fileName` yet | Ein angehängtes Dokument kann nicht verwendet werden. … | `chatAttachmentsUnusable` | Ein angehängtes Dokument kann nicht verwendet werden. Entferne es und sende erneut. | An attached document cannot be used. Remove it and send again. | done |
| A13 | `hooks/useChatStream.ts:214`, `:424` | Send refused 403, 429, 5xx, or no response | The case's message as the answer bubble | S12–S15 | (section 2) | (section 2) | done |
| A14 | `hooks/useChatStream.ts:214` | Send refused 400 or 404 without a code | Fehler beim Senden der Nachricht | `chatSendError` | Fehler beim Senden der Nachricht | Error sending message | done |
| A15 | `hooks/useChatStream.ts:423` | No SSE event for 120 s | The S10 message as the answer bubble | `errorAnswerTimeout` (S10) | Die Antwort hat zu lange gedauert. Bitte versuche es erneut. | The answer took too long. Please try again. | done |
| A16 | `hooks/useChatStream.ts:359` | SSE `{"error"}` frame | Partial answer, then the S11 message | `errorAnswerFailed` (S11) | Die Antwort konnte nicht vollständig erstellt werden. Bitte versuche es erneut. | The answer could not be completed. Please try again. | done |
| A17 | `hooks/useChatStream.ts:422` | Stream fails after the send was accepted, for another reason (no reader, read error, client error) | Entschuldigung, es ist ein Fehler aufgetreten. … | `aiGenericError` | Entschuldigung, es ist ein Fehler aufgetreten. Bitte versuche es erneut. | Sorry, an error occurred. Please try again. | done |
| A18 | `components/sidebar/SourcesSection.tsx:95` | File status `error` with a known `errorStage` | The stage's label | `fileError*` (S16) | (unchanged) | (unchanged) | done |
| A19 | `components/sidebar/SourcesSection.tsx:96`, `:116` | File status `error`; the message per stage (S16a–S16h), the raw-text tooltip is gone | Bei der Verarbeitung ist etwas schiefgelaufen. Versuche es erneut. (unknown stage) | `fileError*` (S16) | (section 2) | (section 2) | done |
| A20 | `components/sidebar/SourcesSection.tsx:149`; `components/sources/SourceDetailsModal.tsx:134` (key from `sources/sourceDetails.ts`) | RSS feed in status `error`; the stored `errorMessage` is never shown | Der RSS-Feed konnte nicht abgerufen werden. … | `rssFeedSyncError` | Der RSS-Feed konnte nicht abgerufen werden. Prüfe die Adresse oder versuche es später erneut. | The RSS feed could not be fetched. Check the address or try again later. | done |
| A21 | `components/sidebar/SourcesSection.tsx:149`; `components/sources/SourceDetailsModal.tsx:134` (key from `syncedSourceErrorKey`) | Confluence source in status `error`; the stored `errorMessage` is never shown. Coded exceptions: `issue` `connection_missing` → `confluenceSourceConnectionMissing`, `connection_error` → `confluenceSourceConnectionError` (both also on an idle source), `errorMessage` `scope_inaccessible` → `confluenceSourceScopeInaccessible` | Die Confluence-Quelle konnte nicht synchronisiert werden. … | `confluenceSourceSyncError` | Die Confluence-Quelle konnte nicht synchronisiert werden. Prüfe deine Confluence-Verbindung. | The Confluence source could not be synced. Check your Confluence connection. | done |
| A22 | `components/sidebar/SourcesSection.tsx:149`; `components/sources/SourceDetailsModal.tsx:134` | Git repository in status `error`; the stored `errorMessage` is never shown | Das Repository konnte nicht synchronisiert werden. … | `gitRepoSyncError` | Das Repository konnte nicht synchronisiert werden. Prüfe die Adresse und das Zugriffstoken. | The repository could not be synced. Check the address and the access token. | done |
| A23 | `pages/Login.tsx:158` (`utils/loginErrors.ts` `loginErrorKey`) | 401 wrong user name or password; 400 malformed name or password; any other uncoded 4xx | Ungültiger Benutzername oder Passwort | `invalidCredentials` | Ungültiger Benutzername oder Passwort | Invalid username or password | done |
| A24 | `pages/Login.tsx:158` | 403 or 429 | The case's message | S12, S13 | (section 2) | (section 2) | done |
| A25 | `pages/Login.tsx:158` | No response or 5xx: login unavailable | Die Anmeldung ist gerade nicht möglich. … | `loginUnavailable` | Die Anmeldung ist gerade nicht möglich. Bitte versuche es später erneut. | Signing in is not possible right now. Please try again later. | done |
| A26 | `pages/Login.tsx:117` (`utils/loginErrors.ts` `oidcErrorKey`) | OIDC `state_missing`, `state_mismatch`, `verifier_missing`, `code_missing` | Die Anmeldung ist abgelaufen. … | `oidcLoginExpired` | Die Anmeldung ist abgelaufen. Bitte melde dich erneut an. | The sign-in has expired. Please sign in again. | done |
| A27 | `pages/Login.tsx:117` | OIDC `provider_unavailable`, `provider_init_failed` | Single Sign-On ist gerade nicht erreichbar. … | `oidcLoginUnavailable` | Single Sign-On ist gerade nicht erreichbar. Bitte versuche es später erneut. | Single Sign-On is currently unavailable. Please try again later. | done |
| A28 | `pages/Login.tsx:117` | OIDC `email_missing`, `email_unverified` | Für dein Konto ist keine bestätigte E-Mail-Adresse hinterlegt. … | `oidcLoginNoEmail` | Für dein Konto ist keine bestätigte E-Mail-Adresse hinterlegt. Wende dich an den Support. | Your account has no verified e-mail address. Please contact support. | done |
| A29 | `pages/Login.tsx:117`, `:135` | Any other OIDC code; unreadable OIDC fragment | Anmeldung über Single Sign-On fehlgeschlagen (without the code) | `oidcLoginFailed` | Anmeldung über Single Sign-On fehlgeschlagen | Single Sign-On login failed | done |
| A30 | `components/ui/ErrorBoundary.tsx:46`, `:48` (buttons `:69`, `:79`) | Render error caught by the boundary | Something went wrong / An unexpected error occurred. Try reloading the page. (English only) | `errorBoundaryTitle`, `errorBoundaryText` *(proposed)* | Etwas ist schiefgelaufen. Ein unerwarteter Fehler ist aufgetreten. Lade die Seite neu. | Something went wrong. An unexpected error occurred. Reload the page. | open |
| A31 | `components/ui/ErrorBoundary.tsx:57` | Render error caught by the boundary | Raw `error.message`, e.g. `Cannot read properties of undefined …` | none: log only | — | — | open |
| A32 | `components/ui/ChartRenderer.tsx:35` | A chart cannot be rendered (heading) | Fehler beim Anzeigen des Diagramms (German only) | `chartRenderError` *(proposed)* | Das Diagramm kann nicht angezeigt werden. | The chart cannot be displayed. | open |
| A33 | `components/ui/ChartRenderer.tsx:60`, `:88` | Chart JSON unparseable or missing fields (detail line) | `Unexpected token } in JSON`, `Invalid chart data: missing required fields` | `chartDataInvalid` *(proposed)* | Die Diagrammdaten sind unvollständig oder fehlerhaft. | The chart data is incomplete or invalid. | open |
| A34 | `components/ui/ChartRenderer.tsx:94` | Chart has no data | Keine Daten zum Anzeigen verfügbar. (German only) | `noDataAvailable` *(proposed)* | Keine Daten verfügbar | No data available | open |
| A35 | `components/dataExplorer/DataExplorer.tsx:60` | Data Explorer query refused (the routes answer 501) | Die Daten konnten nicht abgefragt werden., or the case's message | `dataExplorerQueryFailed` + S12–S15 | Die Daten konnten nicht abgefragt werden. | The data could not be queried. | done |
| A36 | `components/dataExplorer/DataExplorer.tsx:82` (`dataExplorer/ExportButtons.tsx:28`) | Data Explorer CSV export refused | Export fehlgeschlagen, or the case's message | `exportFailed` + S12–S15 | Export fehlgeschlagen | Export failed | done |
| A37 | `components/agentSteps/buildSteps.ts` (refine_complete) | Verifier failed after a refine step | Faktencheck nach Korrektur nicht prüfbar | `stepRefineVerifierError` | Faktencheck nach Korrektur nicht prüfbar | Fact check could not verify the correction | done |
| A38 | `components/settings/ConfluenceTokenManager.tsx:69` | Saving the Confluence token refused | Die Confluence-Verbindung konnte nicht gespeichert werden., or the case's message | `confluenceProfileSaveError` + S12–S15 | Die Confluence-Verbindung konnte nicht gespeichert werden. | Could not save the Confluence connection. | done |
| A39 | `components/settings/ConfluenceTokenManager.tsx:89`, `:92` | Verify answers `ok: false` (its `error` is not shown), or the verify request is refused | Confluence-Verbindung konnte nicht verifiziert werden., or the case's message | `confluenceProfileVerifyFailed` + S12–S15 | Confluence-Verbindung konnte nicht verifiziert werden. | Confluence connection verification failed. | done |
| A40 | `components/settings/ConfluenceTokenManager.tsx:111` | Removing the Confluence connection refused | Die Confluence-Verbindung konnte nicht entfernt werden., or the case's message | `confluenceProfileDeleteError` + S12–S15 | Die Confluence-Verbindung konnte nicht entfernt werden. | Could not remove the Confluence connection. | done |
| A41 | `components/settings/ConfluenceTokenManager.tsx:165` | Stored connection error: token cannot be decrypted (detected by D12) | Dein gespeichertes Token kann nicht mehr gelesen werden. … | `confluenceProfileTokenUnreadable` | Dein gespeichertes Token kann nicht mehr gelesen werden. Gib es erneut ein. | Your saved token can no longer be read. Enter it again. | done |
| A42 | `components/settings/ConfluenceTokenManager.tsx:165` | Stored connection error, any other; the stored `errorMessage` is never shown | Die Verbindung zu Confluence funktioniert nicht. … | `confluenceProfileConnectionFailed` | Die Verbindung zu Confluence funktioniert nicht. Prüfe dein Token. | The connection to Confluence is not working. Check your token. | done |
| A43 | `components/apiKeys/ApiKeyManager.tsx:74` | Creating an API key refused | API-Schlüssel konnte nicht erstellt werden., or the case's message | `apiKeyCreateError` + S12–S15 | API-Schlüssel konnte nicht erstellt werden. | Failed to create API key. | done |
| A44 | `hooks/useKnowledgeBases.ts:83`, `:128` | Loading the topic list or opening a topic fails | Fehler beim Laden der Knowledge Bases, or the case's message | `kbFetchError` + S12–S15 | Fehler beim Laden der Knowledge Bases | Error loading knowledge bases | done |
| A45 | `hooks/useKbSettings.ts:39` | Loading the model configurations fails | Fehler beim Laden der Konfigurationen, or the case's message | `configsFetchError` + S12–S15 | Fehler beim Laden der Konfigurationen | Error loading configurations | done |
| A46 | `components/notifications/notificationFailure.ts` (rows, popover, page) | Marking read/unread, read-all or removing a notification refused | Das hat nicht geklappt. …, or the case's message; `notification_superseded` as a hint | `notifActionFailed` + S12–S15 | Das hat nicht geklappt. Bitte versuche es erneut. | That did not work. Please try again. | done |
| A47 | `components/settings/NotificationPreferencesSection.tsx` | Sending the e-mail confirmation link refused | the code's message, else Der Bestätigungslink konnte nicht gesendet werden. | `notifEmailVerifySendFailed` + codes above + S12–S15 | Der Bestätigungslink konnte nicht gesendet werden. | The confirmation link could not be sent. | done |
| A48 | `components/notifications/EmailVerificationConfirm.tsx` | Confirming the address from the mail's link refused | Der Bestätigungslink ist ungültig oder abgelaufen. … | `notifVerificationInvalid` + S12–S15 | Der Bestätigungslink ist ungültig oder abgelaufen. Fordere in den Einstellungen einen neuen an. | The confirmation link is invalid or has expired. Request a new one in the settings. | done |
| A49 | `components/settings/NotificationPreferencesSection.tsx` | Loading or saving the notification preferences fails | Die Einstellungen konnten nicht geladen werden. / Die Einstellung konnte nicht gespeichert werden. | `notifPrefsLoadFailed`, `notifPrefsSaveFailed` | (as shown) | The settings could not be loaded. / The setting could not be saved. | done |
| A50 | `pages/Login.tsx:156`, `:115` (`utils/loginErrors.ts`) | Password, LDAP or OIDC login of a disabled account (403 / `oidc_error=account_disabled`) | Dieses Konto ist deaktiviert. … | `errorAccountDisabled` | Dieses Konto ist deaktiviert. Wende dich an die Administration. | This account is disabled. Please contact the administrators. | done |
| A51 | `pages/SetupPassword.tsx:54`, `:73`, `:95` | Setup/reset link missing, unknown, used, expired, or local login off | The code's message in an error alert, no form | `errorSetupLink*`, `errorLocalAuthDisabled` (section 3) | (section 3) | (section 3) | done |
| A52 | `pages/SetupPassword.tsx:94`; `components/settings/OwnPasswordForm.tsx:55–57` | New password refused (`password_invalid`, an uncoded 400); own password: wrong current password (403) | At the field | `errorPasswordInvalid`, `pwWrongCurrent`; else `pwChangeError` + S12–S15 | Das aktuelle Passwort stimmt nicht. | The current password is wrong. | done |

### B. Topic editors and topic admins

Ordinary users in their role on one topic (topic role `edit`, `admin` or
`owner`): source management, topic settings, studio. Topic admins are users, not system administrators.

Exception: the rows on `kbSettings/` (RAG settings, workflow: B32–B45) reach system admins only — that surface requires the system role `admin` (`kbAdvancedChain`).

| ID | Where | When | Shown today | Message key | DE | EN | Status |
|---|---|---|---|---|---|---|---|
| B03 | `utils/userErrors.ts:154` | More than one file of a batch failed | Appended to the first file's message | `uploadFailedMore` | {count} weitere Dateien konnten ebenfalls nicht hochgeladen werden. | {count} more files could not be uploaded either. | done |
| B06 | `hooks/useFileManagement.ts:158` | "Erneut versuchen" on one failed file refused | Die fehlgeschlagene Datei konnte nicht neu verarbeitet werden. …, or the case's message | `retryRequestFailed` + S12–S15 | Die fehlgeschlagene Datei konnte nicht neu verarbeitet werden. Bitte versuche es später erneut. | The failed file could not be processed again. Please try again later. | done |
| B06a | `hooks/useFileManagement.ts:169` | "Alle erneut versuchen" (all failed files) refused | Die fehlgeschlagenen Dateien konnten nicht neu verarbeitet werden. …, or the case's message | `retryAllRequestFailed` + S12–S15 | Die fehlgeschlagenen Dateien konnten nicht neu verarbeitet werden. Bitte versuche es später erneut. | The failed files could not be processed again. Please try again later. | done |
| B07 | `hooks/useFileManagement.ts:272` | Adding a text source refused | Text hinzufügen fehlgeschlagen, or the case's message | `addTextFailed` + S12–S15 | Text hinzufügen fehlgeschlagen | Failed to add text | done |
| B08 | `components/sidebar/WebsiteModal.tsx` | An entry in the website dialog is no web address (checked in the client, nothing is sent) | In the dialog, one line per entry | `websiteLinkInvalid` | „{name}“ ist keine gültige Webadresse. | “{name}” is not a valid web address. | done |
| B09 | `utils/websiteLinks.ts` | Adding a website refused: not loadable or an error page (`page_unreachable`), a file instead of a page (S4), no text (S6), or another case | In the dialog, one line per link; the other links are added | `errorPageUnreachable` / `websiteAddFailed` + S2–S6, S12–S15 | „{name}“ konnte nicht geladen werden. Prüfe die Adresse oder versuche es später erneut. / „{name}“ konnte nicht hinzugefügt werden. | Could not load “{name}”. Check the address or try again later. / Could not add “{name}”. | done |
| B11 | `hooks/useRssFeeds.ts:91` (RSS); `hooks/useGitRepoSources.ts:95` (Git); `hooks/useConfluenceSources.ts:143` (Confluence) | Adding an RSS feed, Git repository or Confluence source refused | The kind's message, or the case's message | `rssFeedAddFailed` / `gitRepoAddFailed` / `confluenceSourceAddFailed` + S12–S15 | Der RSS-Feed konnte nicht hinzugefügt werden. / Das Git-Repository konnte nicht hinzugefügt werden. / Die Confluence-Quelle konnte nicht hinzugefügt werden. | Could not add the RSS feed. / Could not add the Git repository. / Could not add the Confluence source. | done |
| B12 | `hooks/useRssFeeds.ts:106`; `hooks/useGitRepoSources.ts:110`; `hooks/useConfluenceSources.ts:158` | Changing a source's schedule or status refused | The kind's message, or the case's message | `rssFeedUpdateFailed` / `gitRepoUpdateFailed` / `confluenceSourceUpdateFailed` + S12–S15 | Der RSS-Feed konnte nicht geändert werden. / Die Git-Quelle konnte nicht geändert werden. / Die Confluence-Quelle konnte nicht geändert werden. | Could not update the RSS feed. / Could not update the Git source. / Could not update the Confluence source. | done |
| B13 | `hooks/useRssFeeds.ts:121`; `hooks/useGitRepoSources.ts:124`; `hooks/useConfluenceSources.ts:173` | Removing a source refused | The kind's message, or the case's message | `rssFeedDeleteFailed` / `gitRepoDeleteFailed` / `confluenceSourceDeleteFailed` + S12–S15 | Der RSS-Feed konnte nicht entfernt werden. / Die Git-Quelle konnte nicht entfernt werden. / Die Confluence-Quelle konnte nicht entfernt werden. | Could not remove the RSS feed. / Could not remove the Git source. / Could not remove the Confluence source. | done |
| B14 | `hooks/useRssFeeds.ts:136`; `hooks/useGitRepoSources.ts:138`; `hooks/useConfluenceSources.ts:189` | Poll or sync now refused | The kind's message, or the case's message | `rssPollFailed` / `gitRepoSyncFailed` / `confluenceSyncFailed` + S12–S15 | Die Abfrage des RSS-Feeds konnte nicht gestartet werden. / Die Synchronisierung des Git-Repositorys konnte nicht gestartet werden. / Die Synchronisierung der Confluence-Quelle konnte nicht gestartet werden. | Could not start polling the RSS feed. / Could not start syncing the Git repository. / Could not start syncing the Confluence source. | done |
| B15 | `hooks/useConfluenceSources.ts:55` | Saving the Confluence connection refused | Die Confluence-Verbindung konnte nicht gespeichert werden., or the case's message | `confluenceProfileSaveError` (A38) + S12–S15 | Die Confluence-Verbindung konnte nicht gespeichert werden. | Could not save the Confluence connection. | done |
| B16 | `hooks/useConfluenceSources.ts:213`, `:223`; `components/sidebar/ConfluenceModal.tsx:121` | Loading Confluence pages fails | Die Confluence-Seiten konnten nicht geladen werden., or the case's message | `confluencePagesLoadError` + S12–S15 | Die Confluence-Seiten konnten nicht geladen werden. | Could not load the Confluence pages. | done |
| B17 | `components/sidebar/ConfluenceModal.tsx:110` | Loading Confluence spaces fails; the modal shows its reconnect form, the message itself is kept for that state only | The reconnect form (`confluenceTokenInvalidTitle`) | `confluenceSpacesLoadError` + S12–S15 | Die Confluence-Bereiche konnten nicht geladen werden. | Could not load the Confluence spaces. | done |
| B21 | `hooks/useWebTools.ts` | Web search request refused | Aufgabe fehlgeschlagen, or the case's message | `taskFailed` + S12–S15 | Aufgabe fehlgeschlagen | Task failed | done |
| B22 | `hooks/useWebTools.ts:282` | Adding selected web pages refused | Hinzufügen fehlgeschlagen, or the case's message | `addSourcesFailed` + S12–S15 | Hinzufügen fehlgeschlagen | Failed to add sources | done |
| B23 | `hooks/useWebResearch.ts` | Deep web research refused (`research_busy`: `researchBusy`), its run failed or ended without a report, SSE `error` event (its `message` is not shown), or network failure (S14); a refused cancel shows `webResearchCancelFailed` | Die Webrecherche konnte nicht abgeschlossen werden. … (status line and toast), or the case's message | `webResearchFailed` + S12–S15 | Die Webrecherche konnte nicht abgeschlossen werden. Bitte versuche es erneut. | The web research could not be completed. Please try again. | done |
| B32 | `components/kbSettings/KbSettingsPanel.tsx:92` (`kbSettings/api.ts:31`) | Loading topic settings fails (a 403 hides the panel instead) | `Error: fetch settings: 500` | `siteConfigFetchError` + S13–S15 | Fehler beim Laden der Einstellungen | Error loading settings | open |
| B33 | `components/kbSettings/KbSettingsPanel.tsx:143` (`kbSettings/api.ts:43`); `kbSettings/workflow/WorkflowCanvas.tsx:309` | Saving settings refused | `Error: save settings: 500` or raw backend text | `settingsSaveError` + S12–S15 | Fehler beim Speichern der Einstellungen | Error saving settings | open |
| B34 | `components/kbSettings/KbSettingsPanel.tsx:143`, `:167`; `kbSettings/workflow/WorkflowCanvas.tsx:309`, `:338` | Save or reset refused, 400: two settings exclude each other (needs a backend code that names the keys) | Raw backend text naming both keys | `kbSettingsConflict` *(proposed)* | Diese Einstellungen schließen sich gegenseitig aus: {keys}. Ändere eine davon und speichere erneut. | These settings exclude each other: {keys}. Change one of them and save again. | open |
| B35 | `components/kbSettings/KbSettingsPanel.tsx:167` (`kbSettings/api.ts:56`); `kbSettings/workflow/WorkflowCanvas.tsx:338` | Resetting a setting refused (other than B34) | `Error: reset setting: 500` or raw backend text | `settingsResetError` *(proposed)* + S12–S15 | Die Einstellung konnte nicht zurückgesetzt werden. | Could not reset the setting. | open |
| B36 | `components/kbSettings/KbSettingsPanel.tsx:143` (`kbSettings/api.ts:62`) | Starting the re-ingest refused | `Error: reembed: 403` | `reembedError` + S12–S15 | Fehler beim Starten der Neueinbettung | Failed to trigger re-embedding | open |
| B37 | `components/kbSettings/workflow/WorkflowCanvas.tsx:192`, `:633` (`workflow/api.ts:15`) | Loading the workflow fails | Der Workflow konnte nicht geladen werden (fetch workflow: 500). (German only) | `workflowLoadError` *(proposed)* + S12–S15 | Der Workflow konnte nicht geladen werden. | Could not load the workflow. | open |
| B39 | `components/kbSettings/workflow/WorkflowCanvas.tsx:260` | Template applied, refreshing the view failed | Vorlage angewendet — die Ansicht konnte nicht aktualisiert werden. … (German only) | `workflowPresetAppliedStale` *(proposed)* | Vorlage angewendet – die Ansicht konnte nicht aktualisiert werden. Bitte lade die Ansicht neu. | Template applied – the view could not be refreshed. Please reload the view. | open |
| B40 | `components/kbSettings/workflow/WorkflowCanvas.tsx:323` | Saved, refreshing the view failed | Gespeichert — die Ansicht konnte nicht aktualisiert werden. … (German only) | `workflowSavedStale` *(proposed)* | Gespeichert – die Ansicht konnte nicht aktualisiert werden. Bitte lade die Ansicht neu. | Saved – the view could not be refreshed. Please reload the view. | open |
| B41 | `components/kbSettings/workflow/WorkflowCanvas.tsx:356` | Reset, refreshing the view failed | Zurückgesetzt — die Ansicht konnte nicht aktualisiert werden. … (German only) | `workflowResetStale` *(proposed)* | Zurückgesetzt – die Ansicht konnte nicht aktualisiert werden. Bitte lade die Ansicht neu. | Reset – the view could not be refreshed. Please reload the view. | open |
| B43 | `components/kbSettings/workflow/PresetPicker.tsx:136`, `:275` (`workflow/api.ts:24`) | Loading the templates fails | Vorlagen konnten nicht geladen werden (fetch presets: 500). (German only) | `workflowPresetsLoadError` *(proposed)* + S12–S15 | Die Vorlagen konnten nicht geladen werden. | Could not load the templates. | open |
| B44 | `components/kbSettings/workflow/PresetPicker.tsx:205` (`workflow/api.ts:39`) | Template preview refused | Raw backend text or `preview preset: 500` | `workflowPresetPreviewError` *(proposed)* + S12–S15 | Die Vorschau der Vorlage konnte nicht geladen werden. | Could not load the template preview. | open |
| B45 | `components/kbSettings/workflow/PresetPicker.tsx:226` (`workflow/api.ts:58`) | Applying a template refused | Raw backend text or `apply preset: 500` | `workflowPresetApplyError` *(proposed)* + S12–S15 | Die Vorlage konnte nicht angewendet werden. | Could not apply the template. | open |

### C. System administrators only

Users with the system role `admin` or `superadmin`, in the admin area: AI
providers, dashboards, evaluation, MCP servers, configurations. A topic admin
(group B) never sees these messages.

| ID | Where | When | Shown today | Message key | DE | EN | Status |
|---|---|---|---|---|---|---|---|
| C01 | `components/admin/AdminUI.tsx:447`, `:477` | Saving an AI provider or auth provider refused | Speichern fehlgeschlagen, or the case's message | `saveFailed` + S12–S15 | Speichern fehlgeschlagen | Save failed | done |
| C01a | `components/admin/AdminUI.tsx:303`, `:317` | Saving the admin settings refused | Fehler beim Speichern der Einstellungen, or the case's message | `settingsSaveError` + S12–S15 | Fehler beim Speichern der Einstellungen | Error saving settings | done |
| C02 | `components/admin/AdminUI.tsx:322` → `components/admin/AdminConfigsTab.tsx:214` | Provider connection test reports unhealthy | Provider error text | `connectionFailed` | Verbindung fehlgeschlagen | Connection failed | open |
| C03 | `components/admin/AdminConfigsTab.tsx:164` | Context-window detection refused | Kontextfenster konnten nicht ermittelt werden., or the case's message | `contextWindowDetectFailed` + S12–S15 | Kontextfenster konnten nicht ermittelt werden. | Could not detect the context windows. | done |
| C04 | `components/admin/AdminEvalTab.tsx:153`, `:206` | Loading golden sets fails | Laden der Golden-Sets fehlgeschlagen., or the case's message | `evalGoldenSetsFetchFailed` + S12–S15 | Laden der Golden-Sets fehlgeschlagen. | Failed to load golden sets. | done |
| C05 | `components/admin/AdminEvalTab.tsx:192` | Starting golden-set generation refused | Generierung fehlgeschlagen, or the case's message | `evalGenFailed` + S12–S15 | Generierung fehlgeschlagen | Generation failed | done |
| C06 | `components/admin/AdminEvalTab.tsx:232` | Loading eval runs fails | Laden der Durchläufe fehlgeschlagen., or the case's message | `evalFetchFailed` + S12–S15 | Laden der Durchläufe fehlgeschlagen. | Failed to load runs. | done |
| C07 | `components/admin/AdminEvalTab.tsx:300` | Golden-set upload refused | Hochladen fehlgeschlagen., or the case's message | `evalGoldenSetUploadFailed` + S12–S15 | Hochladen fehlgeschlagen. | Upload failed. | done |
| C08 | `components/admin/AdminEvalTab.tsx:311` | Saving an eval schedule refused | Zeitplan konnte nicht gespeichert werden, or the case's message | `evalScheduleUpdateFailed` + S12–S15 | Zeitplan konnte nicht gespeichert werden | Failed to save schedule | done |
| C09 | `components/admin/AdminEvalTab.tsx:323` | Deleting a golden set refused | Löschen fehlgeschlagen., or the case's message | `evalGoldenSetDeleteFailed` + S12–S15 | Löschen fehlgeschlagen. | Delete failed. | done |
| C10 | `components/admin/AdminEvalTab.tsx:348` | Starting an eval run refused | Starten der Evaluation fehlgeschlagen., or the case's message | `evalKickOffFailed` + S12–S15 | Starten der Evaluation fehlgeschlagen. | Failed to start eval run. | done |
| C11 | `components/admin/AdminEvalTab.tsx:365` | Deleting an eval run refused | Löschen fehlgeschlagen., or the case's message | `evalDeleteFailed` + S12–S15 | Löschen fehlgeschlagen. | Failed to delete run. | done |
| C12 | `components/admin/AdminEvalTab.tsx:393` | Eval export refused | Export fehlgeschlagen., or the case's message | `evalExportFailed` + S12–S15 | Export fehlgeschlagen. | Export failed. | done |
| C13 | `components/admin/AdminEvalTab.tsx:410` | Eval comparison refused | Vergleich fehlgeschlagen., or the case's message | `evalCompareFailed` + S12–S15 | Vergleich fehlgeschlagen. | Comparison failed. | done |
| C14 | `components/admin/AdminEvalTab.tsx:605` | Golden-set generation job ends in `failed` | `failed — context deadline exceeded` | `evalGenFailed` | Generierung fehlgeschlagen | Generation failed | open |
| C15 | `components/admin/AdminGlobalKbsTab.tsx:191` | Making a public topic private refused | Fehler beim Zurücknehmen der Wissensdatenbank, or the case's message | `unpublishError` + S12–S15 | Fehler beim Zurücknehmen der Wissensdatenbank | Error making the knowledge base private | done |
| C16 | `components/admin/AdminUnpublishDialog.tsx:72` | Loading the unpublish impact fails | Fehler beim Laden der Auswirkungen, or the case's message | `unpublishImpactLoadError` + S12–S15 | Fehler beim Laden der Auswirkungen | Error loading the impact | done |
| C17 | `components/admin/KbTransferOwnerDialog.tsx:62` | Loading the user list fails | Fehler beim Laden der Nutzenden, or the case's message | `kbTransferUsersLoadError` + S12–S15 | Fehler beim Laden der Nutzenden | Error loading users | done |
| C18 | `components/admin/KBOverviewDashboard.tsx:336` | Loading the topic overview fails | Fehler beim Laden der KB-Übersicht, or the case's message | `kbOverviewLoadError` + S12–S15 | Fehler beim Laden der KB-Übersicht | Error loading KB overview | done |
| C19 | `components/admin/KBOverviewDashboard.tsx:352` | Deleting a topic refused | Löschen fehlgeschlagen, or the case's message | `kbDeleteFailed` + S12–S15 | Löschen fehlgeschlagen | Delete failed | done |
| C20 | `components/admin/KBOverviewDashboard.tsx:379` | Publishing a topic refused | Veröffentlichen fehlgeschlagen, or the case's message | `kbPublishFailed` + S12–S15 | Veröffentlichen fehlgeschlagen | Publishing failed | done |
| C21 | `components/admin/KBOverviewDashboard.tsx:394` | Transferring ownership refused | Übertragung fehlgeschlagen, or the case's message | `kbTransferFailed` + S12–S15 | Übertragung fehlgeschlagen | Transfer failed | done |
| C22 | `components/admin/SystemHealthDashboard.tsx:402`, `:437` | Loading metrics fails | Fehler beim Laden der Metriken (now a key), or the case's message | `metricsFetchError` + S12–S15 | Fehler beim Laden der Metriken | Error loading metrics | done |
| C23 | `components/admin/SystemHealthDashboard.tsx:411`, `:447` | Loading historical data fails | Fehler beim Laden der historischen Daten, or the case's message | `historicalDataError` + S12–S15 | Fehler beim Laden der historischen Daten | Error loading historical data | done |
| C24 | `components/admin/SystemHealthDashboard.tsx:246` | A service health check reports an error | `dial tcp 10.0.0.5:5432: connect: connection refused` | `healthServiceUnreachable` *(proposed)* | Nicht erreichbar | Not reachable | open |
| C25 | `components/admin/SystemHealthDashboard.tsx:352` (shown at `:691`) | The AI check reports unhealthy | Provider error text | `healthServiceUnreachable` *(proposed)* | Nicht erreichbar | Not reachable | open |
| C26 | `components/admin/SystemHealthDashboard.tsx:355` | The AI check request fails | Prüfung fehlgeschlagen (German only) | `connectionTestFailed` | Verbindungstest fehlgeschlagen | Connection test failed | open |
| C27 | `components/admin/AdminMCPSection.tsx:142–146`, `:272` | Loading the MCP status fails | `Error: Error: HTTP 500` | `mcpStatusLoadError` *(proposed)* + S12–S15 | Der MCP-Status konnte nicht geladen werden. | Could not load the MCP status. | open |
| C28 | `components/admin/AdminMCPSection.tsx:161–168`, `:272` | Reloading the MCP registry refused | `Error: Error: HTTP 500: <body>` | `mcpReloadError` *(proposed)* + S12–S15 | Die MCP-Server konnten nicht neu geladen werden. | Could not reload the MCP servers. | open |
| C29 | `components/admin/AdminMCPSection.tsx:118` | One MCP server reports an error | Raw server error text | `mcpServerUnreachable` *(proposed)* | Server nicht erreichbar | Server not reachable | open |
| C30 | `components/admin/AdminMCPSection.tsx:50–58`, `:229` | The server list is not valid JSON or misses `name`/`url` | `Invalid JSON: each entry needs a non-empty "url"` (English only) | `mcpServersInvalid` *(proposed)* | Die Serverliste muss ein JSON-Array von Objekten mit „name“ und „url“ sein. | The server list must be a JSON array of objects with “name” and “url”. | open |
| C31 | `components/admin/AdminAgentMetricsCard.tsx:154–158`, `:205` | Loading agent metrics fails | `Error: Error: HTTP 403` | `agentMetricsLoadError` *(proposed)* + S12–S15 | Die Agent-Metriken konnten nicht geladen werden. | Could not load the agent metrics. | open |
| C32 | `components/admin/policyPreview.ts:80–270` → `AdminAgentTab.tsx:1044`, `:1080` | Orchestrator policy or tools-by-route JSON is invalid (one row for every validator message) | `rule 0: unknown field "foo"` (English only) | `policyError*` *(proposed)*, one key per message, e.g. `policyErrorUnknownField` | Regel {n}: unbekanntes Feld „{field}“. | Rule {n}: unknown field “{field}”. | open |
| C33 | `components/admin/AdminUsersTab.tsx:171–172`, `:246`, `:261` | Creating, editing, issuing a link, disabling or enabling an account refused; a refused username shows at its field | The code's message, else the action's | `errorUsername*`, `errorLocalAuthDisabled`, `errorNotLocalAccount`, `errorSystemAccount`; else `luCreateError`, `luSaveError`, `luLinkError`, `luDisableError`, `luEnableError` + S12–S15 | Das Konto konnte nicht angelegt werden. | The account could not be created. | done |
| C34 | `components/admin/LocalLoginSetting.tsx:48`, `:61` | Loading or saving the local-login switch fails | Die Einstellung zur lokalen Anmeldung konnte nicht geladen werden. | `luLocalLoginLoadError`; saving `settingsSaveError` + S12–S15 | (as shown) | The local sign-in setting could not be loaded. | done |
| C35 | `components/admin/AdminUsersTab.tsx` (link view) | Mailing a setup/reset link failed: refused, or the create answer reports `email.sent: false` | The code's message in an error alert above the link; `email_send_failed` adds „Der Link gilt trotzdem …“; no response says the outcome is unknown (`luMailUnknown`); other refusals show their message alone, and `account_no_email` / `email_invalid` / `email_unavailable` remove the send action; `password_link_stale` hides link, copy and send | `luMailFailed` around `notifEmailSendFailed`; `luMailUnknown`; alone: `notifEmailUnavailableError`, `notifEmailInvalid`, `errorAccountNoEmail`, `errorPasswordLinkStale`, S12, S15; else `luMailError` | {reason} Der Link gilt trotzdem: Kopiere ihn und gib ihn selbst weiter. | {reason} The link still works: copy it and pass it on yourself. | done |

### D. Not user-visible

Text that is only logged or replaced before the user sees it, and failures that
show nothing.

| ID | Where | When | Shown today | Message key | DE | EN | Status |
|---|---|---|---|---|---|---|---|
| D01 | `hooks/useChatStream.ts:216` | Send refused | Nothing; logs `chat send refused: <status>` (no server text) | none; the user sees A11–A14 | — | — | done |
| D02 | `hooks/useChatStream.ts:222` | No stream reader; `noReaderError` is thrown | The A17 bubble | none; the user sees `aiGenericError` (A17) | — | — | done |
| D03 | `utils/sseParser.ts:32` | Idle timeout; the English `SseIdleTimeoutError` text is logged | The A15 bubble | none; the user sees `errorAnswerTimeout` (A15) | — | — | done |
| D05 | `hooks/useWebTools.ts:213` | Crawl job ends in `failed`; the reason is thrown, then lost | Aufgabe fehlgeschlagen / Hinzufügen fehlgeschlagen | `crawlFailed` *(proposed)* | Die Website konnte nicht durchsucht werden. Prüfe die Adresse und versuche es erneut. | The website could not be crawled. Check the address and try again. | open |
| D06 | `hooks/useWebTools.ts:219` | Crawl has no result after 5 minutes | Aufgabe fehlgeschlagen / Hinzufügen fehlgeschlagen | `crawlTimedOut` *(proposed)* | Das Durchsuchen der Website hat zu lange gedauert. Versuche es mit weniger Seiten erneut. | Crawling the website took too long. Try again with fewer pages. | open |
| D07 | `hooks/useWebTools.ts:186` | Crawl start answers without a job id | Aufgabe fehlgeschlagen / Hinzufügen fehlgeschlagen | `errorUnexpected` (S15) | Ein unerwarteter Fehler ist aufgetreten. Bitte versuche es erneut. | An unexpected error occurred. Please try again. | open |
| D09 | `components/chat/ChatView.tsx:124` | Draft enhancement refused | Nothing (logged only) | `enhanceFailed` *(proposed)* + S12–S15 | Der Entwurf konnte nicht verbessert werden. Bitte versuche es erneut. | Could not improve the draft. Please try again. | open |
| D12 | `components/settings/ConfluenceTokenManager.tsx:121` | The decrypt failure is detected by matching the backend's English text | Drives A41 | needs a machine-readable connection error code; message A41 | — | — | open |

## 5. Backend sources of free text

Where the `error` texts behind the messages above come from. Paths are relative to
`go-backend/internal`; line numbers are as of the backend change that adds the
codes. A code in parentheses is the `code` the response now carries.

- `uploadcheck/uploadcheck.go:145`, `:150`, `:154` – name checks, all **400**: `File type not allowed`, `File type not supported (.ext)` (`unsupported_file_type`), `Filename must not exceed 255 bytes` (`file_name_too_long`)
- `uploadcheck/uploadcheck.go:204`, `:207` – 413 `File too large: the upload limit is …` (`file_too_large`, `limitBytes`), 400 `Invalid multipart form` (`invalid_upload`); `:112` `FileTooLarge` builds the same 413 for a caller's own cap
- `uploadcheck/uploadcheck.go:213`, `:224` – 400 `File field is required` (`invalid_upload`), `File must not be empty` (`empty_file`)
- `uploadcheck/uploadcheck.go:254` – 413 spreadsheet limit (`file_too_large`, `limitBytes`); the text still names the config key `tabular_max_file_bytes`
- `files/http.go:575` – writes the `uploadcheck` error with its code
- `files/http.go:609`, `:613` – 400 topic limits: `Knowledge base has reached the maximum of %d files`, `… the 500 MB storage limit` (`kb_full`)
- `files/from_library.go:111` (body from `userfiles/http.go:84–92`) – 413 `quota_exceeded` (in `error` and `code`)
- `files/from_library.go:126`, `:143` – 409 `already_in_kb` (in `error` and `code`)
- `files/http_ingest.go` (`FetchURL`, `pageRefusal`) – URL fetch: 400 validation error, 502 `Failed to fetch URL` or `The page answered with status …` (`page_unreachable`), 415 `The address is not a web page` (`unsupported_file_type`), 422 `The page contains no text` (`no_text`); the preview's 502 has no code
- `chat/attachments_http.go:80`, `:95`, `:103`, `:111` – 503 `chat attachments are not available` (no code); the upload cap `chat_attachments_max_file_bytes` on the file (the body may exceed it by the multipart framing) and the `uploadcheck` error with its code (413 `file_too_large` with `limitBytes` = the file cap)
- `chat/attachments_http.go:167–180` (used at `:137` and `:288`) – 415 `unsupported file type` (`unsupported_file_type`), 422 `the file %q could not be read` (`file_unreadable`), 422 `the file %q took too long to read` (`parse_timeout`), 422 `the file contained no extractable text` (`no_text`), 500 `failed to read the file` (no code)
- `chat/attachments_http.go:184–191` – 422 `too_large_for_context` (in `error` and `code`) with `tokens`, `limit`
- `chat/attachments_http.go:240–302` – send-time attachment refusals without a code: 503 not available, 400 `at most %d attachments per message`, 400 comparison combination, 400 regenerate, 404 `attachment not found`, 500 read failure; file refusals carry the codes above
- `chat/library_text.go:21`, `:28`, `:32` – sentinels `ErrUnsupportedType`, `ErrUnparseable`, `ErrLibraryParseTimeout`; mapped in `chat/attachments_http.go:167–180` and `chat/library_http.go:354–360`
- `chat/http_attachment.go:97–104`, `:126`, `:154`, `:165`, `:177`, `:185`, `:189`, `:192`, `:196` – comparison upload: 413 `file is too large` (`file_too_large`, `limitBytes`), 503 `document comparison is disabled` (no code), 400 multipart and field errors (`invalid_upload`), 415 `unsupported file type` (`unsupported_file_type`), 422 `the file could not be read` (`file_unreadable`), 422 `the file contained no extractable text` (`no_text`), 500 `failed to parse file` (no code)
- `chat/http_send_helpers.go:69–92` – 400 validation (`message is required`, length limit, regenerate checks)
- `chat/http_send_helpers.go:152–164`, `:625` – 403 `access denied`, 500 chat-row errors
- `chat/http_send.go:261` – web-search refusal
- `chat/http_send.go:566`, `:592` – SSE frames `failed to prepare context`, `failed to save user message` (early-open), with JSON twins at `:570`, `:596`
- `chat/http_send.go:1449`, `:1458`, `:1482`, `:1590`; `chat/http_send_helpers.go:853`, `:863`, `:887`, `:954` – SSE frames `failed to run AI stream`, `failed to start AI stream`, `AI stream interrupted`, `failed to save AI message`
- `chat/library_http.go:317–330` – library-chat error, as JSON or SSE frame, with `code` where one applies; `:378` 400 (`too_large_for_context`), `:380` 400 (`no_text`); no web UI calls library chat yet
- `processor/processor.go:898`, `:935`, `:1104`, `:1398`, `:1481`, `:1505`; `worker/handlers.go:44`; `files/http_retry.go:116` – English `files.error_message` texts; the web client no longer shows them (A19)
- RSS, Confluence and Git sources' `error_message` (Confluence's `issue` and the `scope_inaccessible` code are coded and shown, A21) and the Confluence connection's `errorMessage` – free text from the remote system; the web client no longer shows them (A20–A22, A41, A42). A code would let the client say *why* a sync failed; the decrypt failure is still detected by its English text (D12)

## 6. Summary

| Group | Messages | Done | Open |
|---|---|---|---|
| A. Every user | 49 | 43 | 6 |
| B. Topic editors and topic admins | 49 | 21 | 28 |
| C. System administrators only | 36 | 25 | 11 |
| D. Not user-visible | 12 | 4 | 8 |
| **Total** | **146** | **93** | **53** |

C32 stands for every message of the two policy validators (about 27), counted as
one row.

## Independent agent chat

AG-UI refusals use the protocol’s `error` field. For `invalid_kb_id` (400) ask the user to select one topic. For `kb_not_found` (404) refresh the topic picker. For `thread_kb_mismatch` (409) offer to start a new chat for the other topic. See the [agent chat contract](api-contracts/agent-chat.md).

For manual context compaction, `context_busy` (409) means “Warte, bis der laufende Vorgang abgeschlossen ist.” / “Wait for the current operation to finish.” For `context_nothing_to_compact` (409) show “Es gibt noch keine älteren Nachrichten zum Zusammenfassen.” / “There are no older messages to summarize yet.” For `context_compaction_disabled` (409) show “Das Zusammenfassen ist deaktiviert.” / “Summarization is disabled.” For `context_summary_failed` (502) show “Die Zusammenfassung ist gerade nicht verfügbar. Versuche es später erneut.” / “Summarization is unavailable right now. Try again later.” The agent endpoints return these identifiers in `error`. [Context contract](api-contracts/agent-context.md).

For a question of the agent, `invalid_answer` (400) means “Die Antwort passt nicht zur Frage. Lade den Chat neu und antworte noch einmal.” / “The answer does not match the question. Reload the chat and answer again.” The question stays open.

For Python approvals, `bad_resume` (400) asks for a valid decision and scope. On `chat_approval_disabled` (403), hide “In diesem Chat erlauben” and let the user answer once. For `invalid_attachments` (400) or `attachment_not_found` (404), ask them to reselect their files. For `code_exec_unavailable` (409), explain that Python execution is unavailable. For `step_limit_reached` (409), show “Schrittlimit erreicht”, keep the transcript readable, and offer “Neuen Chat starten”.

### Admin Agenten and Agent-Protokoll

Both routes use the agent chat JSON `error` field for pre-stream refusals.

| HTTP | Identifier | German | English |
| --- | --- | --- | --- |
| 400 | `invalid_agent_settings` | Prüfe Name, Beschreibung, Schrittlimit und Verfügbarkeit. | Check the name, description, step limit and availability. |
| 400 | `invalid_agent_pagination` | Lade das Agent-Protokoll erneut. | Reload the agent log. |


### Atlas Git plugins

| HTTP | Identifier | German | English |
| --- | --- | --- | --- |
| 400 | `invalid_agent_plugin` | Prüfe die Plugin-Einstellungen. | Check the plugin settings. |
| 403 | `agent_plugin_source_denied` | Diese Repository-Quelle ist nicht freigegeben. | This repository source is not allowed. |
| 404 | `agent_plugin_not_found` | Plugin oder Commit nicht verfügbar. | Plugin or commit unavailable. |
| 409 | `agent_plugin_exists` | Dieser Repository-Zweig ist bereits eingetragen. | This repository branch is already registered. |
| 422 | `agent_plugin_auth_failed` | Git hat die Zugangsdaten abgelehnt. | Git rejected the repository credential. |
| 422 | `agent_plugin_repository_not_found` | Repository oder Zweig nicht gefunden. | Repository or branch could not be found. |
| Last sync | `agent_plugin_queue_unavailable` | Die Synchronisierung konnte nicht eingeplant werden. | The sync could not be queued. |
| 422 | `agent_plugin_fetch_failed` | Der Zweig konnte nicht geladen werden. | The branch could not be fetched. |
| 422 | `agent_plugin_invalid_snapshot` | Prüfe die Plugin-Dateien (Repository oder ZIP). | Check the plugin files (repository or zip). |
| 413 | `agent_plugin_upload_too_large` | Die ZIP-Datei ist größer als 8 MB. | The zip file is larger than 8 MB. |
| 503 | `agent_plugin_secret_unavailable` | Der Zugangsschlüssel konnte nicht verschlüsselt werden. | The credential could not be encrypted. |
