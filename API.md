# API Reference

This document reflects the current Go backend API surface in `go-backend/internal/app/routes.go`.
`TestAPIDocListsEveryRoute` (`go-backend/internal/app/api_doc_drift_test.go`) fails CI when a registered
route has no table row here, or a row names a route that no longer exists.

## API Surfaces

### Web/session API

- Base path: `/api`
- Authentication: JWT bearer token
- Used by the React frontend

### Public API

- Base path: `/api/v1`
- Authentication: API key bearer token

### OpenAI-compatible API

- Base path: `/openai/v1`
- Authentication: API key bearer token

### Open WebUI-compatible API (ILIAS)

- Base path: `/owui`
- Authentication: API key bearer token
- Gated by the global `owui_compat_enabled` flag (default off)

## Docs and Service Endpoints

| Method | Path | Notes |
|---|---|---|
| GET | `/health` | Liveness |
| GET | `/ready` | Readiness |
| GET | `/version` | Build metadata |
| GET | `/metrics` | Admin-only Prometheus endpoint |
| GET | `/api/v1/openapi.json` | Embedded OpenAPI spec |
| GET | `/api/v1/docs` | Scalar API reference |

## Web/Session API

All routes below are under `/api`.

Where a table has an **Access** column, its values mean:

- **public** — no authentication.
- **authenticated** — any signed-in user; ownership, if any, is checked in the handler.
- **KB view / edit / admin / owner** — the caller's effective KB role on `{id}` (`view < edit < admin < owner`, see "KB members and ownership").
- **KB advanced** — system role `admin` or `superadmin`, on a public KB, a shared one (a member besides the owner) or their own, whatever their KB role (none needed); somebody else's private KB nobody shares is 403 for everyone, a missing one 404. No KB role opens it, an `api-user`'s included (the KB settings panel's RAG settings, evals and workflow — „RAG-Settings" in the admin console's KB-Übersicht, whose rows carry `shared`).
- **system admin** / **superadmin** — the user's system role (`admin` or `superadmin` / `superadmin` only).

`docs/api-contracts/` holds the full request/response contracts for the larger features (agent chat, user file library, early-open SSE, Open WebUI).

### Error codes

An error body is `{"error": "<message>"}`. The message is English text for logs and API clients; a
UI shows its own localized message instead. The web client's messages — every error case with its
German and English text — are listed in [`docs/user-error-messages.md`](docs/user-error-messages.md). Where the user can act on the cause, the body (or the
SSE `{"error"}` frame) also carries a stable `code`. Clients map the code, never the message:

| `code` | Status | Meaning |
|---|---|---|
| `chat_turn_busy` | 409 | Async chat admission found a running turn in this chat. The body includes `runningTurnId`. |
| `chat_turn_limit` | 429 | Async chat admission found the user's turn queue full (10 waiting turns). |
| `chat_turn_config_unavailable` | 503 | The async admission flag could not be read. Retry the streaming send with the same `Idempotency-Key`. |
| `file_too_large` | `413` | The file exceeds an upload size limit; `limitBytes` names the limit |
| `quota_exceeded` | `413` | The user's file library quota is full (also in `error`, see "User file library") |
| `kb_full` | `400` | The KB has reached its file count or total size limit |
| `unsupported_file_type` | `415`, `400` on upload | No parser handles the file's format (or the extension is blocked) |
| `file_unreadable` | `422` | The format is supported but the file could not be read (corrupt file, missing OCR) |
| `no_text` | `422`, `400` in library chat | The file contains no text |
| `parse_timeout` | `422` | Reading the file took longer than the server allows |
| `too_large_for_context` | `422`, `400` in library chat | The documents do not fit the answer model's budget (also in `error`) |
| `duplicate_content` | `409` | Text matches a listed library file of the author. The response includes `file` for the duplicate decision. |
| `duplicate_file_unavailable` | `409` | The offered file is unavailable for reuse. Return to the draft so the author can add the text again. |
| `already_in_kb` | `409` | The KB already holds this file (also in `error`) |
| `empty_file` | `400` | The uploaded file has zero bytes |
| `page_unreachable` | `400`, `502` | `POST /kb/{id}/fetch-url` could not load the page: a bad or private address or one with credentials (`400`), no answer or an error status such as 404 (`502`) |
| `file_name_too_long` | `400` | The file name exceeds 255 bytes |
| `invalid_upload` | `400` | The request is not a well-formed file upload |
| `glossary_too_many_entries` | `400` | A glossary (create, update or CSV import) has more than 5,000 entries |
| `glossary_term_invalid` | `400` | A glossary term is longer than 500 characters or holds a control character or line break |
| `account_disabled` | `403`, `409` | Login with the right password to a disabled account; a link for a disabled account |
| `ldap_id_attribute_in_use` | `400` | `PATCH /admin/auth-providers/{id}` changes an LDAP provider's `uniqueIdAttribute` while accounts are bound under it |
| `local_auth_disabled` | `409` | Local login is switched off (`local_auth_enabled`), so a local account or link would be no use |
| `setup_link_invalid` | `404` | The setup/reset link is unknown, or its account is disabled or no longer local |
| `setup_link_used` / `setup_link_expired` | `410` | The link was used already / is older than 72 hours |
| `password_invalid` | `400` | The new password breaks the rule (8 characters to 72 bytes) |
| `username_invalid` / `username_taken` / `username_reserved` | `400` / `409` / `409` | A new local username breaks the rule / exists already in any letter case / is a seed account's (`admin`, `ilias-lfassistant`) or has pending KB invitations |
| `system_account` | `409` | A password (link or `PATCH /users/{id}`), disable, role change or delete for a system account (a local seed account); the deployment's `migrate` manages it |
| `not_local_account` | `409` | The admin route only changes local accounts (password link, username, names) |
| `email_unavailable` | `409` | The server sends no mail (no `SMTP_HOST`/`SMTP_FROM`, or no public URL for the link): an address change, or mailing a setup/reset link |
| `email_invalid` | `400`, `409` | Not one bare e-mail address: a new account address (`400`), or the stored address a setup/reset link was to go to (`409`) |
| `account_no_email` | `400`, `409` | A setup/reset link was to be mailed, but the account has no e-mail address (`400` in a create body, `409` for a stored account) |
| `password_link_stale` | `409` | The link to mail is no longer the account's open link: it was used or replaced, or it expired |
| `email_send_failed` | `502` | The mail server did not accept the mail (address confirmation, setup/reset link) |

The upload routes (`POST /kb/{id}/files`, `/library/files`, `/kb/{id}/chat/attachments`,
`/kb/{id}/chat/attachment`), the attachment checks of `POST /kb/{id}/chat` and library chat carry
these codes. An error without `code` is one the user cannot fix by changing the file (permissions,
rate limits, server errors); map it by status.

### Authentication

| Method | Path |
|---|---|
| POST | `/auth/login` |
| POST | `/auth/logout` |
| POST | `/auth/refresh` |
| GET | `/auth/providers` |
| POST | `/auth/password-setup/check` |
| POST | `/auth/password-setup` |
| GET | `/auth/oidc/login` |
| GET | `/auth/oidc/callback` |
| GET | `/auth/oidc/logout` |
| POST | `/auth/oidc/logout` |

- `GET /auth/providers` is public and lists the enabled login providers for the login page, without their secrets. `localAuthEnabled` says whether the username/password form is on (the global-only setting `local_auth_enabled`, default on; the deprecated env var `DISABLE_LOCAL_AUTH=true` overrides it, then `localAuthEnvOverride` is `true`). With it off only superadmins log in locally.
- `POST /auth/login` answers `{token, user: {id, username, role, authMethod, systemAccount?}}`; `systemAccount: true` marks a seed account (`admin`, `ilias-lfassistant`), whose password the deployment sets. It answers `403` with `code: "account_disabled"` when the password is right but an admin disabled the account; LDAP and OIDC logins of a disabled account are refused the same way (OIDC redirects with `oidc_error=account_disabled`). An LDAP login resolves the account by the directory entry's stable id (`uniqueIdAttribute`, see `/admin/auth-providers`), so every alias the provider's search filter accepts (uid, mail, …) reaches the same account, keeps its stored `username` and shares its disabled state. A login whose names reach an account of another directory entry, or an account from before stable ids an admin has to reconcile, gets the same `401` as wrong credentials (the log names the reason).
- `POST /auth/password-setup/check` and `POST /auth/password-setup` serve the public page `/setup-password#token=…` that a setup or reset link from the admin users panel opens. The token sits in the URL fragment, which the browser never sends (so no access log holds it); the page reads it, clears it from the address bar and sends `{"token"}` in the body. `check` answers `{username, firstName?, lastName?, email?, purpose: "setup"|"reset", expiresAt}` (the names and e-mail left out when the account has none); `password-setup` also takes `password`, sets it, spends the link (and every other open link of the account), logs the account out everywhere and answers `204` — the user then logs in. Refusals: `404 setup_link_invalid`, `410 setup_link_used` / `setup_link_expired`, `409 local_auth_disabled` (a superadmin's link still works), `400 password_invalid`. Both sit behind the login rate limit; an unknown link counts as a failed login.
- `GET /auth/oidc/login` → IdP → `GET /auth/oidc/callback` is the browser redirect flow for OIDC login.
- **Sessions.** Every token carries the session generation of the account it was issued for (claim `sv`, `users.session_version`). A password set or change, a role change, a rename, a disable, the OIDC back-channel logout and a `migrate` run that changes a seed account's password, role or enabled state raise it in the same transaction as the change, and a token is accepted only while its generation is the account's current one — a deleted or disabled account has none. So a token issued under the old generation stays refused however its login and the change interleave, a change that rolls back ends nothing, and a login right after a change works on its first request. The same holds for a password, role, username or disable written by a server version without generations or by hand: a database trigger raises the generation. A token is also refused when a revocation by such a server that changes no row (its OIDC back-channel logout) lies in a later second than the token's `iat`. Every authenticated route answers `401` for a revoked token and `503 {"error":"Authentication temporarily unavailable"}` when the generation cannot be read (database error; the session is not known to be over, so don't log the user out). `POST /auth/refresh` re-checks the generation against the account row, answers the same `503` when it cannot read it, and refuses (`401`) a token without a generation — one issued before this check existed; log in again.
- `GET /auth/oidc/logout` is the browser's RP-initiated logout: it revokes the JWT if one is sent and redirects to the IdP's end-session endpoint. The callback leaves the ID token in an HttpOnly, `SameSite=Strict` cookie scoped to this path, and the logout sends it as `id_token_hint` in the redirect URL, so the IdP ends the session without a confirmation page. The hint goes only to a logout the app started (`Sec-Fetch-Site: same-origin`, or a `Referer` on the origin of the provider's post-logout or success redirect). Otherwise the logout runs without it and the IdP may ask: a link on another page, a typed URL, a login from before this cookie existed, or an ID token over 3800 bytes. It ends the single sign-on session — call it for a logout the user asked for, not for an expired token.
- `POST /auth/oidc/logout` is the IdP's back-channel logout (called server-to-server with a `logout_token`, never by the frontend).

### Users, site config, API keys

| Method | Path |
|---|---|
| GET | `/users/{id}` |
| PATCH | `/users/{id}` | own profile or admin; a non-admin changing their own `email` gets `403 email_change_needs_confirmation` (use `POST /user/email`) |
| GET | `/public/configs` |
| GET | `/site-config` |
| POST | `/site-config` |
| PUT | `/admin/system-notice` |
| GET | `/v1/system-notice` |
| PUT | `/v1/system-notice` |
| POST | `/api-keys` |
| GET | `/api-keys` |
| DELETE | `/api-keys/{id}` |

- `PATCH /users/{id}` updates a profile: the user themselves or an admin; another admin's or a superadmin's profile only a superadmin (`403`). A `password` can only be set on a local account (not LDAP or OIDC; their accounts never log in with a local password), and never on a system account (`409 system_account`: `migrate` sets its password). Users changing their own also send `currentPassword`; an admin sets a user's or api-user's without it, and only a superadmin sets an admin's or superadmin's. A new password revokes all of that account's sessions, the caller's own included, in the same transaction as the password (see "Sessions" under Authentication); `409` when the account was deleted or its password, role or login method changed after it was read. A wrong `currentPassword` counts toward the login failure limit, and a caller over that limit is refused here as at login. Passwords are 8 characters to 72 bytes.

`GET /site-config` answers every caller, logged in or not, with the public keys (admins get every key, secrets masked). It always carries `app_name_prefix` and `app_name_product`, the env app name `APP_NAME_PREFIX` / `APP_NAME_PRODUCT` (default `JLU` / `RAG`): the defaults of the admin settings `institution_name` / `system_name`, which the web app renders as its logo and window title; `POST /site-config` ignores both env keys. `POST /site-config` is superadmin-only. `PUT /admin/system-notice` (admin and superadmin) takes `{"configs": {…}}` with only the `system_notice_*` keys (the eight notice keys plus `system_notice_templates`) (string, boolean or `null` to clear); any other key is a 400, and the values pass the same save-time validation as on `POST /site-config`. Returns the saved keys. `GET`/`PUT /v1/system-notice` are the same notice for automation, authenticated with an API key whose owner is an admin or superadmin: typed fields `{enabled, title, text, tone, placement, dismissible, linkUrl, linkLabel}` (`placement` is `banner`, `inline`, `toast` or `""` = by tone, read back as stored), `PUT` is a partial update (unknown fields refused, enabling needs a text) and answers with the stored notice. Documented in the OpenAPI spec (`/api/v1/docs`).

### Long-term memory ("Mein Gedächtnis")

The caller's own long-term memory entries. Available whether or not `chat_longmem_enabled` is on, so a user can always see, export and erase what was stored.

| Method | Path | Access |
|---|---|---|
| GET | `/user/memory` | authenticated |
| GET | `/user/memory/export` | authenticated |
| DELETE | `/user/memory/{id}` | authenticated |
| DELETE | `/user/memory` | authenticated (deletes all) |

### Usage-policy acceptance

The caller's acceptance of the usage policy (AI-use notice, terms, privacy). The version to accept is the global-only site_config key `policy_acceptance_version`; empty means nobody is asked. The web app shows the notice while `required` is true. No other route checks acceptance — API keys, `/owui` and MCP clients are not gated.

| Method | Path | Access |
|---|---|---|
| GET | `/user/policy-acceptance` | authenticated — `{version, required, acceptedAt?, previousVersion?, previousAcceptedAt?, changeNote?}`; `version` is `""` and `required` false while the notice is off; while `required`, `previousVersion`/`previousAcceptedAt` name the caller's newest acceptance of an earlier version and `changeNote` is the global-only `policy_acceptance_change_note` (each absent when there is none) |
| POST | `/user/policy-acceptance` | authenticated — body `{version}`; stores the acceptance (a repeat keeps the first time) and answers like GET; `409 policy_version_changed` when `version` is not the current one or the notice is off, `400` without a version |

### Notifications

The caller's own notification feed (bell, popover, `/notifications` page) and per-type delivery preferences. Every route reads or writes only the caller's rows; another user's id is a `404` like an unknown one. Entries older than 90 days are deleted by the worker. Full contract: `docs/api-contracts/notifications.md`.

| Method | Path | Access |
|---|---|---|
| GET | `/notifications` | authenticated — `?filter=all\|unread&category=topics\|shares\|processing\|announcements&limit=&before=`; `{items, nextCursor?, counts}`, newest first |
| GET | `/notifications/unread-count` | authenticated — `{count, announcements}`; `count` excludes announcements (the badge), `announcements` drives the dot |
| GET | `/notifications/stream` | authenticated — Server-Sent Events: `unread` on open and after every change, `notification` per new or coalesced entry; ends after 30 minutes |
| POST | `/notifications/read-all` | authenticated — optional body `{category}`; answers `{count, announcements}` |
| POST | `/notifications/{id}/read` | authenticated — answers `{count, announcements}` |
| POST | `/notifications/{id}/unread` | authenticated — answers `{count, announcements}`; `409 notification_superseded` when a newer unread entry for the same topic exists |
| DELETE | `/notifications/{id}` | authenticated — `204` |
| GET | `/notifications/preferences` | authenticated — `{emailAvailable, email?, preferences: [{type, delivery}]}`, every type, default `in_app`; `email` is the account's address, where mail goes |
| PUT | `/notifications/preferences` | authenticated — body `{preferences: [{type, delivery}]}` (any subset; `in_app`\|`email`\|`off`); answers like GET; `400` on an unknown type or delivery |
| GET | `/user/email` | authenticated — `{userId, available, email, pending?, changeable}`: the account's address, an unconfirmed change, whether it is a local account (LDAP and SSO addresses come from the login provider) |
| POST | `/user/email` | authenticated — body `{email}`; mails a confirmation link (`/notifications?settings=profile#verifyEmail=<token>`, valid 24 h) to the new address; `204`; `400 email_invalid` / `email_unchanged`, `403 email_not_changeable`, `409 email_unavailable` without SMTP, `429 verification_too_soon` within a minute, `502 email_send_failed` |
| POST | `/user/email/confirm` | authenticated — body `{token}`; the address the link went to becomes the account's (a new address spends the account's open setup/reset links); answers like GET; `400 verification_invalid` |

### Knowledge bases

| Method | Path |
|---|---|
| GET | `/kb` |
| GET | `/kb/global` |
| POST | `/kb` |
| GET | `/kb/{id}` |
| PATCH | `/kb/{id}` |
| DELETE | `/kb/{id}` |
| GET | `/kb/{id}/files` |

`GET /kb` is paged with `?limit=` (default 50, maximum 100 — larger values are
clamped to 100, non-positive or non-numeric ones fall back to 50) and
`?offset=` (default 0). It lists the caller's private KBs; global KBs come from
`GET /kb/global`.

Card fields on the KB rows of `GET /kb`, `GET /kb/global` and `GET /kb/{id}`:

- `oldestFileAt` — the earliest effective file date
  (`MIN(COALESCE(published_at, created_at))`); omitted for a KB without files.
- `lastIngestedAt` — when content was last successfully ingested: the latest
  ingest time of a `completed` or `partial` file. This is ingest time, not the
  document's own date, and failed, pending or still-processing files do not
  count. A retry or re-embed of an existing file moves it; omitted while no
  file has been ingested.
- `category` — the catalog category the topic's title card shows,
  `{id, name, sortOrder, colorSlot, color}` (the first of its categories by the
  taxonomy's order); omitted when it has none.
- `colors` — the start page's gradient `{from, to}` for the card's cover band:
  the default colours while the KB has no start page, omitted when it chose
  none.

`PATCH /kb/{id}` returns the KB in the same caller-aware shape as
`GET /kb/{id}` (card fields, `myRole`, `capabilities`, and the per-user filter
fields below), so a client can replace its copy with the response.

#### Source permissions

Per KB, its admins decide what viewers and editors may do with the KB's
sources (migration 0089). Seven boolean fields on every KB row, writable
through `PATCH /kb/{id}` (KB admin — the same gate as `systemPrompt`; a JSON
`null` leaves a field unchanged). The `viewer*` fields apply to the `view`
role, the `editor*` fields to the `edit` role; the other role's fields never
apply. There is no `viewerAddSources`: a viewer who could add (or delete)
sources would be an editor, so viewers never do either.

The rights form a pyramid. A right on a higher level is only granted together
with the level-1 right it rests on:

| Level | Right | Needs |
|---|---|---|
| 0 | Use the KB's sources in a chat answer; restrict a chat or research turn to chosen files (`selectedFileIds`, `fileIds`) | KB access only — not a permission |
| 1 | `seeSources` — the source lists | its flag |
| 1 | `seeCitations` — an answer's citations | its flag (independent of `seeSources`) |
| 2 | `previewSources` — open a source in the in-app preview, without download | its flag **or** the download flag, **and** `seeSources` |
| 2 | `downloadSources` — download a source (includes the preview) | its flag **and** `seeSources` |
| 2 | `addSources` — add sources ("Hinzufügen") | role `edit` **and** `editorAddSources` **and** `seeSources`; never `view` |
| 2 | `manageSources` — change, sync, poll, delete, retry sources ("Bearbeiten") | role `edit` (no flag) **and** `seeSources`; never `view` |

The nine fields:

| Fields | Defaults (viewer / editor) | Off means (for that role) |
|---|---|---|
| `viewerSeeSources`, `editorSeeSources` | `false` / `true` | 403 on the source lists: `GET /kb/{id}/files`, `GET /kb/{id}/rss`, `GET /kb/{id}/confluence-sources`, `GET /kb/{id}/git-repos`, `GET /kb/{id}/crawl/status/{jobId}`; no file hits from that KB in the header search (`GET /search`). By the pyramid also no `previewSources`, `downloadSources`, `addSources` or `manageSources`, whatever their flags say. |
| `editorAddSources` (editors only) | `true` | 403 on every route that creates a source: `POST /kb/{id}/files`, `/files/from-library`, `/text`, `/add-sources` (also where the web search's "add to KB" lands), `/fetch-url`, `/crawl`, `/rss`, `/confluence-sources` and `/git-repos`; the agent chat (`POST /kb/{id}/agui/chat`) does not offer or execute its KB-writing dead-end actions (`library`, `upload`, `confluence`). Refused before anything is fetched, stored or written. A viewer gets the same 403 whatever the flags say. |
| `viewerPreviewSources`, `editorPreviewSources` | `false` / `true` | with the download flag off too: 403 on the in-app preview — `GET /files/{id}/preview`, `GET /files/{id}/text` and the spreadsheet source preview, `GET /kb/{id}/files/{fileId}/tabular` and `GET /kb/{id}/files/{fileId}/tabular/rows`. **Not a protection:** the preview hands the file to the browser, where developer tools can save it; it only keeps the download out of the UI. |
| `viewerDownloadSources`, `editorDownloadSources` | `false` / `true` | 403 on `GET /files/{id}/download`. On, it also grants the preview, whatever the preview flag says. |
| `viewerSeeCitations`, `editorSeeCitations` | `false` / `true` | answers carry no source attribution on any chat surface — see [Citations](#citations) below; nothing is refused |

Editing sources (`manageSources`) has no flag: `PATCH`/`DELETE` and
`…/sync`/`…/poll` on RSS feeds, Confluence sources and git repositories,
`DELETE /files/{id}`, `POST /files/{id}/retry` and
`POST /kb/{id}/files/retry-failed`. The `edit` role and above have it (an
editor only while `editorSeeSources` is on), `view` never does. An editor
without `editorSeeSources` can do nothing with sources: no list, preview,
download, add or edit.

Selecting files for a chat or research turn is not gated by any of this: the
UI offers it where the user sees the source list, and the API accepts a
selection from every caller with KB view access.

The defaults apply to existing KBs too: after the upgrade, viewers of a
published global KB lose the source list, downloads and citations until a KB
admin turns them back on; editors keep everything.

Always granted, whatever the flags say: every capability for the KB owner, a
KB admin (`kb_members` role `admin`), a superadmin, and a system admin on a
global KB. The `api-user` system role only governs use of the outgoing API and
grants no KB rights of its own: on a published global KB it is an implicit
viewer like any other user, and an explicit `kb_members` role (admin
included) counts for it as for anyone else. Tables in chat answers (AI-written
markdown tables and their xlsx download) are answer content, not sources, and
are never gated.

`GET /kb`, `GET /kb/global`, `GET /kb/{id}`, `PATCH /kb/{id}` and `POST /kb`
return the caller's resolved permissions on each KB, with the pyramid already
applied, so a client never re-derives the role ladder (an implicit viewer's
`myRole` is `null`):

```json
"capabilities": {
  "seeSources": true,
  "addSources": false,
  "previewSources": true,
  "downloadSources": false,
  "seeCitations": true,
  "manageSources": false
}
```

The same responses carry the caller's role on the KB, for the UI's
"Deine Berechtigung" display — set wherever `capabilities` is set by the
session routes:

- `effectiveRole`: `view` | `edit` | `admin` | `owner`, as the role ladder
  resolves it — unlike `myRole` also for an implicit role.
- `roleOrigin`: where that role comes from — `member` (a `kb_members` row),
  `public` (a published public KB, no row), `systemAdmin` (a system admin on a
  public KB or a shared one — another member besides the owner —, also when
  they joined it or were invited: their `view` row does not lower their
  `admin` role; a KB admin or owner row of theirs is `member`), `superadmin`.
- `roleGrantedBy`: `{firstName, lastName, username, role}` of whoever added
  the caller's `kb_members` row (`role`: their own role on the KB now, `null`
  once they are no member); absent when nobody else did (the creator's own
  owner row, an invite link, rows from before invitations were tracked).
- `chatReadOnly`: `true` while the caller's chats on the KB are read-only —
  their role is a self-join (`POST /kb/{id}/join`) and the public KB is staged
  (`is_published = false`); the chat routes then answer
  `403 kb_not_published_readonly`. Absent otherwise and in a role preview.
- `republishedAt`: when the public topic was released again after it had been
  taken offline; absent if that never happened.

#### Previewing a KB as another role

A KB admin or owner (effective role `admin` or `owner`, which includes a
superadmin and a system admin on a public or shared KB) can see a KB the way a viewer
or editor sees it by sending the header **`X-KB-Preview-Role: view`** or
**`edit`** on any `/kb/{id}/…` request. The request is then served as that
role: role gates, `capabilities`, source lists and citation stripping are
the previewed role's, and `GET /kb/{id}` returns them with
`effectiveRole` = the previewed role and `previewRole` set. The preview
never grants more than the caller has.

- Another value is `400 {"error": "Invalid preview role"}`; a caller below
  KB admin gets `403`.
- A preview only reads. A `POST` / `PUT` / `PATCH` / `DELETE` is
  `403 {"error": "Not available in a preview"}`, except on the routes that
  use a KB without changing it: `POST /kb/{id}/chat`, `/chat/attachment(s)`,
  message feedback, `generate/*`, `export/*` and `websearch`. Starting a
  web research (`web-research`) adds a source, so a preview may not.
- A chat sent in a preview is a real chat of the caller, stored with
  `previewRole` (§ Chat). On a published public topic the routes that use
  it still need the caller's own membership: a system admin or superadmin
  who reaches the topic only through their system role gets
  `403 {"code":"kb_join_required"}` in a preview too (join first). `POST /kb/{id}/agui/chat` refuses a preview with
  `409 {"error": "not_available_in_preview"}`.
- The KB analytics routes refuse a preview with `403`.
- The source-file routes, which name no KB (`GET /files/{id}/download`,
  `/preview`, `/text`), honour the header too and read as the previewed
  role; `DELETE /files/{id}` and `POST /files/{id}/retry` with the header are
  `403 {"error": "Not available in a preview"}`.

#### Citations

A caller without `seeCitations` on a KB gets that KB's answers **without
source attribution**. Nothing is refused and the answer itself is generated
exactly as for everyone else (same retrieval, same prompt); only what leaves
the server changes. The capability is resolved per request for the current
reader — for an API key, the key owner's role on the KB.

**Stored in full, stripped on the way out.** `messages.sources`,
`messages.conflicts`, `messages.verification` and the answer text with its
`[n]` markers are always written complete, whoever asked. Reads strip them
for the current reader, so when a KB admin turns `viewerSeeCitations` on,
the existing history shows its citations again, and turning it off hides
them on the next read.

**The reader's own chat attachments stay.** A source with a `userFileId` and
no `fileId` is a file the reader attached to the chat themselves (§ Chat, chat
attachments), not a KB source: it stays in `sources`, its `[n]` markers stay (a marker citing
KB sources too keeps only the attachment numbers, `[1, 5]` → `[5]`), and its
`verification.citations` entries stay. Everything below applies to the KB
sources only.

**One citation shape (Atlas#245).** A KB source whose copy belongs to a library
file carries that file's `userFileId` next to its `fileId`, so a KB chat and a
library chat citing the same file and page name the same file id and page
(`pages`). Such a source is a KB source: `seeCitations` applies to it.

What is withheld, per surface:

| Surface | Without `seeCitations` |
|---|---|
| `POST /kb/{id}/chat`, SSE | the opening frame keeps `chatId`/`userMessageId`/`enhancedQuery` but has `"sources": []`; no `conflicts` frame; `verification` without `citations`, without `cited_n` on flagged claims and with `self_rag.isrel` empty; `agentTrajectory` frames without `chunks` (file names); the answer-tool trace frames without `args` and `preview`; a corpus table without its `_file_id`/`_file_name`/`_source_idx` row keys and file-name-derived columns; comparison findings without `citedFileIds`/`citedQuote`; `[n]` markers removed from `content`, `reasoning`, `refined_text` and follow-up questions (a marker split across two `content` frames is held back until it is complete) |
| `POST /kb/{id}/chat`, JSON | the same keys of the response body (`answer` without markers, `"sources": []`, no `conflicts`, `verification` as above) |
| `GET /chats/{id}/messages` | per AI message: `"sources": []` (a stored `null` stays `null`), no `conflicts`, `verification` and `structured_table` as above, `trajectory` steps without `chunks` and with markers removed from a refine `diff`, markers removed from `content` and `reasoning`; user messages unchanged. A library chat (no KB) is never stripped. |
| `POST /kb/{id}/agui/chat` | `justrag.sources.v1` with an empty list; `justrag.tool_chunks.v1` with `chunks: []`; `justrag.subagent_step.v1` without `query` and `args`; every `TOOL_CALL_RESULT` with content `{}`; markers removed from `TEXT_MESSAGE_CONTENT` / `REASONING_MESSAGE_CONTENT` deltas (see [`docs/api-contracts/agent-chat.md`](docs/api-contracts/agent-chat.md)) |
| `POST /api/v1/kb/{id}/chat`, `GET /api/v1/kb/{id}/chats/{chatId}/messages` | as the web chat and `GET /chats/{id}/messages` |
| `POST /api/v1/kb/{id}/mcp` (`ask_kb`) | `structuredContent.sources` is `[]`; markers removed from the answer text |
| `POST /openai/v1/chat/completions` | no `context.citations`, no `annotations`, markers removed from the content (streaming and not) |

Always visible: KB owner, KB admin, superadmin, system admin on a public or
shared KB (they always hold `seeCitations`). Not covered: `/api/v1/kb/{id}/research`,
whose report is returned to the caller as it is and stored nowhere (it is
not filtered), and the
generated-content (`generate/*`) routes, which still name their sources, and
the Open WebUI surface (`/owui`), whose collections belong to the key's own
service user. The model may still name a document in the prose of its
answer; only markers are removed, prose is not rewritten.

`GET /api/v1/kb` (API key) carries the same `capabilities` object, resolved
for the key's owner; the public API has no single-KB read route.
`capabilities` is absent on `GET /openai/v1/models`. The header search
(`GET /search`) returns file hits only from topics where the caller holds
`seeSources`. A refused request is `403 {"error": …}`.

### Catalog and categories

Discover public topics and filter them by the platform categories.

| Method | Path | Access |
|---|---|---|
| GET | `/kb/catalog` | authenticated |
| GET | `/kb-categories` | authenticated |
| GET | `/kb/{id}/categories` | KB view |
| PUT | `/kb/{id}/categories` | KB admin |

- `GET /kb/catalog` lists published public KBs plus staged public KBs the caller is a member of, ordered by name. Query: `q` (literal substring search in name, description and header text; `%` and `_` match themselves), `category` (repeatable category id), `joined=true` (only topics the caller is a member of), `limit` (default and maximum 200) and `offset`. All filters apply before `limit`/`offset`; the response header `X-Total-Count` gives the number of entries the filters match (absent on a page past the end). The body stays a bare array. Malformed `joined`, `limit`, `offset` or `category` (not a UUID) is 400. Each entry has `id`, `name`, `description`, `categoryIds`, `joined` (the caller has a membership), `myRole` (the membership role or `null`), `canOpen` (the topic opens without joining: the caller is a member — system admins and superadmins join a published topic like everyone else; `false` means the topic opens through `POST /kb/{id}/join`; a self-joined reader of a staged topic opens it read-only, see `chatReadOnly` on the KB), `isFavorite`, and `userCategoryIds`. The card also receives `colors` (the start page's `{from, to}`, the default ones while the KB has no start page, `null` when it chose none), `fileCount`, `lastIngestedAt` (omitted before the first successful ingest), `createdBy` (the creator's display name — first and last name, else the username — or `null`), and `admins` (display names of the members with role `admin` or `owner`, longest-serving first), and `memberCount` (every member, any role).
- `GET /kb/global` lists the caller’s public memberships, including staged topics. The former subscription endpoints have been removed.
- Category CRUD is under Admin (`/admin/kb-categories`). A category carries `colorSlot` (1–9, the palette slot `--color-category-N`): `POST`/`PATCH` take an optional `colorSlot` (`400` outside 1–9); without one, create picks the least-used slot and update keeps the colour. A category may also carry `color`, a freely picked `#rrggbb` (any case accepted, stored and returned lowercase; `400` otherwise): `POST`/`PATCH` take it optionally, update keeps it when absent and `""` clears it. Clients draw `color` when set, the slot otherwise.
- `PUT /kb/{id}/categories` takes at most **one** id (`400` otherwise; `[]` clears it), for private and public KBs alike. Older rows with several categories stay readable until the KB is saved again.

### Group feedback and publication

A private topic becomes public through a proposal (internal/kbpublication). Before it may be proposed, its group must have tested and rated it (internal/kbfeedback). Feedback counts only from people who are not the topic's owner or a KB admin, and never from a chat started in a role preview. An answer feedback can disclose the reporter’s display name or username with explicit consent. Rating identities are anonymous. Technical reports belong to the system-admin queue and are excluded from topic feedback and publication counts.

| Method | Path | Access |
|---|---|---|
| GET | `/kb/{id}/rating` | KB view |
| PUT | `/kb/{id}/rating` | KB view |
| DELETE | `/kb/{id}/rating` | KB view |
| POST | `/kb/{id}/rating/remind` | KB admin |
| GET | `/kb/{id}/feedback/summary` | KB admin |
| GET | `/kb/{id}/feedback/items` | KB admin |
| GET | `/kb/{id}/feedback/items/{itemId}` | KB admin |
| GET | `/kb/{id}/feedback/items/{itemId}/snapshot` | KB admin |
| GET | `/kb/{id}/update-interval` | KB admin |
| PUT | `/kb/{id}/update-interval` | KB admin |
| POST | `/kb/{id}/feedback/resolve` | KB admin |
| GET | `/kb/{id}/publication` | KB admin |
| POST | `/kb/{id}/publication/proposal` | KB admin |
| POST | `/kb/{id}/publication/proposal/withdraw` | KB admin |
| GET | `/kb/{id}/publication/review` | KB view |
| POST | `/kb/{id}/publication/review` | KB view |

- **Rating.** `PUT /kb/{id}/rating` `{stars: 1..5, comment?}` (comment ≤ 2000 characters) stores the caller's one rating of the whole topic, replacing an earlier one; only someone with an own chat in the topic (previews not counted) may rate it, everyone else gets `403 rating_requires_use`, and on a published public topic only a member (`403 kb_join_required` otherwise; `GET` reports it as `joinRequired: true`); a self-joined reader of a staged topic cannot rate it until it is published again (`403 kb_not_published_readonly`; `GET` reports it as `notPublishedReadOnly: true`); a changed rating is open again for the owners. `GET` returns `{stars?, comment?, updatedAt?, current, chatCount, counts}`: `current` is false when there is no rating or it is older than `publication_rating_max_age_days` (it no longer counts; the web app asks to renew it, prefilled with the old one), `chatCount` is the caller's own chats in the topic (previews not counted), `counts` is false for everyone whose effective role on the topic is admin or owner — KB admins and the owner, superadmins, system admins on a public or shared topic — whose rating does not count (the web app's rating prompt asks after the third chat and never asks them). The same rule decides which answer feedback counts, who is reminded and whose chats are counted in the checkup. A rating of three stars or less with a comment notifies the owner and KB admins (`feedback_received`, coalesced per topic).
- **Answer feedback** (`POST /kb/{id}/chats/{chatId}/messages/{messageId}/feedback`, § Chat) accepts a negative `reason` (`wrong`, `incomplete`, `outdated`, `wrong_source`, `off_topic`, `technical`) and booleans `copyChat` and `named` (both default false in the API). The web client defaults the copy checkbox to checked. `shared` keeps the legacy question-and-answer format for older clients. Topic feedback sends `feedback_received`. With `technical`, `technicalKind` is one of `truncated`, `formatting`, `language`, `source_link`, `other` (default). The submission always includes the copy and sends the reporter `tech_report_received`. The chat owner may also report technical issues via `POST /library/chats/{chatId}/messages/{messageId}/feedback`.
- **`POST /kb/{id}/rating/remind`** asks the members who chatted in the topic (on a published public topic: who joined it) and have no current rating of it — none, or one older than `publication_rating_max_age_days` (`rating_requested`). Once per seven days: `409 {"code": "rating_reminded_recently", "nextAt"}`; 200 `{notified, nextAt}`.
- **`GET /kb/{id}/feedback/summary`** — `{rating: {count, average, distribution[5]}, answers: {positive, negative, withComment}, usage: {chats, messages}, open, overdue, causes: [{fileId, fileName, negative, positive, outdated, importedAt?}], unsupported, thresholds}`. Ratings and answer feedback older than `publication_rating_max_age_days` do not count. `open`: negative answer feedback and ratings of three stars or less with a comment, not resolved yet; `overdue`: open and older than `publication_feedback_max_open_days`. `causes`: sources cited in two or more negatively rated answers of the last 90 days (at most five); `unsupported`: negatively rated answers of the last 90 days that cited no source. `usage`: the chats and messages (questions and answers) stored for the topic by all users, deleted ones included, from the KB usage counters as in the KB analytics; turns that store no chat (MCP) are not counted.
- **`GET /kb/{id}/feedback/items?state=open|resolved|positive|all&cursor=&limit=`** — `{items: [{id, kind, rating?, stars?, reason?, comment?, reporterName?, shared, question?, createdAt, resolvedAt?, resolution?, open, overdue}], nextCursor?}`, newest first and by `id` among equal timestamps (default `open`, `limit` 1–200, default 50). `nextCursor` (absent on the last page) is passed back as `cursor` for the next page; it continues by `(createdAt, id)`, so items sharing a timestamp are neither skipped nor repeated. A malformed cursor is 400. `id` is `a:<message id>` for answer feedback and `r:<rating id>` for a rating — never a user id. `question` (its first 300 characters) only when `shared`.
- **`GET /kb/{id}/feedback/items/{itemId}`** returns a `snapshot: {questions, answers, sources, createdAt, settingsVersion?}` summary when a frozen copy exists. A legacy shared answer still includes `answer`, `sources: [{index, fileId, fileName, pages?, negative, positive, importedAt?}]`, `roleId` and `settingsVersion` (the settings version the answer was given under); for every answer item `relatedOpen`, the other open items citing one of the same sources (newest first, at most 199, so the item and all of them fit one resolve call). 404 for an item of another topic or one that does not count.
- **`GET /kb/{id}/feedback/items/{itemId}/snapshot`** returns the copy summary plus `messages: [{role, content, createdAt, sources, structured_table?}]` on the rated branch, through the rated answer: the answer and its ancestors by parent pointer, as the conversation view shows it. An answer without a parent is copied alone, also in a chat written before branching. It survives chat deletion and leaving the topic. The copy keeps every source and `[n]` marker; `citationsHidden: true` says the rater saw the answers without citations (no `seeCitations`). Technical copies differ: see § Technical reports. A missing, out-of-scope or technical copy returns 404.
- **`GET|PUT /kb/{id}/update-interval`** reads or sets `{updateIntervalMonths}` (1–36, or `null` for no reminder; the field is required, a body without it is `400 invalid_update_interval`; a missing topic is `404`). The response is `{updateIntervalMonths, updateIntervalRequired, shared, userCount, publishedAt?, lastUpdatedAt?}`: the effective interval (`null` = none, only on a private topic nobody else is a member of; a shared or public topic without a chosen one counts as 6 months), whether one is required (shared or public: clearing it returns `409 update_interval_required`; an expert reviewer's temporary access does not make a topic shared here), whether the topic is shared (same rule), the people who use it (its active members without expert reviewers' temporary access; a public topic's readers are members once they joined it), the last publication (an accepted proposal or a system admin's direct publish) and the last completed source ingestion. The hourly worker sends `kb_update_due` once for a stale ingestion to topic owners and KB admins, plus system admins for a public topic; a topic without an interval gets none. A newer ingestion begins a new period. Topics without an ingestion date have no due period.
- **`POST /kb/{id}/feedback/resolve`** `{itemIds (1–200), action: source_updated|rule_added|start_page_changed|no_change|other, note?, notify}` closes the open items (other topics' ids and items already resolved are skipped; none left: 404) and, with `notify`, tells the people who gave them (`feedback_resolved` with the note). 200 `{resolved}`.
- **`GET /kb/{id}/publication`** — `{visibility, isPublished, checkup, proposal, canPropose}`. `checkup`: `{rules: [{id, group, met, value?, threshold?, detail?, items?, reason?}], met, total, ready, rating, answers, open, overdue, signals: {activeUsers, chats, members, unrated}, content: {name, description, headerText, categories, fileCount, lastIngestedAt?, failedFiles, failedCount}, thresholds}`. Rule ids: `name`, `description`, `category`, `documents`, `failed_files` (group `content`); `ratings`, `average`, `open_feedback` (group `testing`). An unmet `name` carries `reason`: `missing` (empty or the default name), `test` (the name is Test/Tests, starts with the word Test (Test KI, Test-Thema) or ends with it (Chemie Test, Rollen-Test), or holds Testthema, Testkurs, Testraum, Testumgebung, Testseite; Statistische Tests, Software-Tests, Test- und Fragebogenkonstruktion pass) or `person` (Prof., Dr., apl. with a dot, Prof, Professor(in), Herr(n) or Frau followed by a name, degree abbreviations such as Dr.-Ing. or rer. nat. in between; after a dotted title the name may be lowercase, after a word it must be capitalised, and a function word such as und, im, der is no name; Dr and PD without a dot do not count). `proposal` is the newest one (any state) or `null`; its reviewers are not named, only `reviewCount`, `reviewsSubmitted` and `reviewDueAt`.
- **`POST /kb/{id}/publication/proposal`** `{note?, newCategory?}` (note ≤ 2000, category ≤ 100 characters). Every rule must be met — a `newCategory` satisfies the category rule: `422 {"code": "publication_not_ready", "checkup"}` otherwise. The category is stored on the proposal and linked only when it is accepted (an existing one case-insensitively, a new one created then); a declined or withdrawn proposal leaves the topic's categories unchanged. The proposal carries it as `category`, and as `newCategory` too while no category of that name exists. `409 publication_not_private` for a public topic, `409 publication_open_proposal` while one is open. 201 with the proposal; every system admin gets `publication_proposed`. A preview is refused (403).
- **`POST /kb/{id}/publication/proposal/withdraw`** withdraws the open proposal (404 without one) and ends its reviews. 204.
- **`GET /kb/{id}/publication/review`** — the caller's open expert review `{id, proposalId, note?, dueAt, requestedBy?, createdAt, reviewer}`; 404 without one. **`POST`** `{recommendation: recommend|recommend_with_changes|not_recommend, comment}` (comment required for `not_recommend`: `400 publication_reason_required`; ≤ 2000) stores it, ends the review and removes the view access the request granted; `409 publication_review_closed` when it ended or its deadline passed. The system admins get `publication_recommendation`. 204.

### KB settings and workflow

| Method | Path | Access |
|---|---|---|
| GET | `/kb/{id}/settings` | KB advanced |
| PUT | `/kb/{id}/settings` | KB advanced |
| DELETE | `/kb/{id}/settings/{key}` | KB advanced |
| POST | `/kb/{id}/reembed` | KB advanced |
| GET | `/workflow/presets` | authenticated |
| GET | `/kb/{id}/workflow` | KB advanced |
| GET | `/kb/{id}/workflow/preset` | KB advanced |
| POST | `/kb/{id}/workflow/preset` | KB advanced |

- `/settings` are the per-KB overrides of the `site_config` registry; `DELETE /settings/{key}` falls back to the global value.
- `POST /reembed` queues a full re-ingest of the KB; the panel offers it after saving a key marked `requiresReingest`.
- `GET /workflow/preset` previews which settings a preset would overwrite; `POST` applies it. `GET /workflow/presets` is the deployment-wide preset catalogue.

### Behavior: roles and rules

| Method | Path | Access |
|---|---|---|
| GET | `/kb-behavior/catalog` | authenticated |
| GET | `/kb/{id}/behavior` | KB view |
| PUT | `/kb/{id}/behavior` | KB admin |
| DELETE | `/kb/{id}/behavior` | KB admin |
| POST | `/kb/{id}/behavior/role-writer/generate` | KB admin |
| POST | `/kb/{id}/behavior/role-writer/revise` | KB admin |
| POST | `/kb/{id}/behavior/role-writer/describe` | KB admin |

A KB answers in a **role** (a prompt) with a set of **rules** (one sentence each) appended under
"Regeln:"; the fixed RAG instructions (`GET /chat/rag-system-prompt`) follow after them, as they
followed the free system prompt. Every answer surface reads this one compiled prompt.

- `GET /kb-behavior/catalog?lang=de|en` (anything else reads `de`) is the central catalog, the
  same for every KB: `{language, roles: [{id, name, description, prompt, icon, isDefault, enabled,
  cover: {from, to}, start?, rules: {rules, customRules}}], ruleGroups: [{id, title, rules: [{id, label, description, text, offText?,
  defaultOn}]}], rulesHeading, limits: {promptMax, roleNameMax, ruleMax,
  customRolesMax, customRulesMax}, names: {assistant, system}}`. A rule's `text` is sent while it is
  on; one with an `offText` is a choice of two forms, its `offText` sent while a set switches it off
  (`false`) — not while the set does not name it. `formal` is that rule: off by default, so every
  role addresses the user with „du"; an own role switches it on for „Sie". The rules are versioned with the release; the roles are
  curated by system admins (`/admin/role-templates`) — `enabled: false` ones are listed for the KBs
  that still use them, not to be offered for new picks; `cover` is the gradient of the role's card
  on a start page, `rules` the rule set a KB answering in the role uses (set in „Vorlagen"; the
  catalog's defaults until an admin sets some), its own rules in the asked language. Both are read-only for a KB, which references them
  by `id`, so a corrected template reaches every KB that uses it. Read it in the KB's `language` (below) for a
  preview that matches the compiled prompt. Prompts are served as written: the placeholders
  `{{assistant_name}}`, `{{institution_name}}` and `{{system_name}}` in any role prompt (template or own)
  resolve to `names` (`assistant`, `institution`, `system`) when the prompt is compiled — the global-only
  site_config keys `assistant_name` (default `JLU RAG`), `institution_name` (default `APP_NAME_PREFIX`) and
  `system_name` (default `APP_NAME_PRODUCT`), each at most 40 characters on one line; blank means the
  default.
  Every system template opens with „Du bist {{assistant_name}}, …"; the fixed RAG instructions carry no
  identity of their own. The legacy role (a pre-roles `system_prompt`) is followed by the former
  identity line „Du bist {{assistant_name}}, ein fortschrittlicher, …"; an own role with neither prompt
  nor rules answers as the default role.
- `GET /kb/{id}/behavior` → `{behavior, customized, language}`. `behavior` is `{version: 1,
  activeRoleId, customRoles: [{id, name, description, prompt, icon}], roleRules: {roleId: {rules:
  {ruleId: bool}, customRules: [{id, text, on}]}}}`; `activeRoleId` names a template or one of
  `customRoles`. Every role has its own rules. A template's are the template's (catalog `rules`, set
  in „Vorlagen"; the catalog's default rules until an admin sets some) and fixed in a KB (changed only
  as an own copy). `roleRules` holds the set of each own role
  someone set rules for (a rule missing from its `rules` is off and sends nothing, not even an `offText`); an own role without a set answers
  with the catalog's default rules, the `legacy` role with none. Sets of roles the KB no longer has
  are left out. `language` (`de`|`en`, from the KB's `language`) is the language
  template texts are compiled in.
- A KB's pre-roles `systemPrompt` is its own role `id: "legacy"` ("Eigene Rolle" / "Custom role"
  unless its author names it, no rule on without a `roleRules` set). Since migration 0101 every KB
  has a behavior: one never customized got that role, active, when it had a `systemPrompt`, else the
  default template role. A behavior still `null` (`customized: false`, a row an older build wrote)
  reads the same way. That role's prompt is stored in `systemPrompt`, so `PATCH /kb/{id}` and
  `PATCH /admin/global-kbs/{id}` with `systemPrompt` keep editing it. On a customized KB, a
  `systemPrompt` that differs from the stored one also makes `legacy` the active role (adding the
  role if the KB has none), so the prompt written is the one the KB answers with; the same prompt
  sent again leaves the active role alone. Its icon is fixed; a `name` and `description` sent for it are kept
  as the author's own, empty means the default above (a default sent back unchanged — today's or the
  former "Bisheriger Prompt" — is not stored, so the role keeps following the KB's language). A new KB
  starts in the default template role (set in „Vorlagen"; `chat` on a fresh install) with that template's rules, or — created with a
  `systemPrompt` — in its own role "legacy" holding it.
- `PUT /kb/{id}/behavior` replaces the whole behavior with the body (the `behavior` shape) and
  answers like `GET`. `400` with the reason for: `version` ≠ 1, an unknown field, an
  `activeRoleId` that does not exist, a custom role id that is not `[A-Za-z0-9_-]{1,64}`, taken
  by a template or used twice, a role without a name (except `legacy`) or prompt, a name over 80,
  a description over 200 or a prompt over 8000 characters, an unknown `icon` or rule id, rules for a
  template or for a role that does not exist, more than 20 custom roles or 20 custom rules per role, an empty custom rule or one over 300 characters. Lengths count
  characters, not bytes.
- **Role writer** (the role edit screen's AI help, KB admins, `generate` rate limit, one LLM call
  on the fast-tier model, nothing stored): `POST /kb/{id}/behavior/role-writer/generate` with
  `{description, topic?, language}` → `{name, prompt}` writes a role from a description (`topic`:
  the KB's name, as context, at most 255 characters); `POST /kb/{id}/behavior/role-writer/revise` with `{prompt,
  instruction, language}` → `{prompt}` revises a role prompt by an instruction: the model returns
  edits to passages of the prompt, so text the instruction does not touch is kept verbatim. `400`
  for an empty or over-500-character description or instruction, or an empty or over-8000-character
  prompt; `502` when the model fails or an edit matches no passage. `POST
  /kb/{id}/behavior/role-writer/describe` with `{name?, prompt, language}` → `{description}` writes
  the role's one-sentence description (plain text, at most 200 characters) from its name and
  prompt; `400` for an empty prompt, `502` when the model fails. The same three run for system admins
  without a KB under `POST /admin/role-templates/role-writer/{generate|revise|describe}` (the role
  template editor in „Vorlagen"), same bodies, answers and limits.
- `DELETE /kb/{id}/behavior` is the settings' "Löschen": back to the default template role with its
  rules, without own roles (`systemPrompt` cleared). It writes a version in the
  assistant settings' history like a save, so the state before it can be restored; a version from
  before migration 0101 (`behavior` null) is restored in the form that migration gives it. Answers like `GET`.
- **A chat in a role.** `POST /kb/{id}/chat` with `roleId` (a template id or an id from
  `customRoles`) starts a NEW chat in that role instead of the active one; the role is stored on
  the chat and every later turn answers in it. It is refused with `400` before any chat or usage
  row when the body also names a `chatId` (`roleId is only accepted when a chat starts`) or the KB
  has no such role (`unknown roleId`). A role chat is never re-routed by `?route=auto`. The chat
  carries `roleId` in `GET /kb/{id}/chats`, and branches keep it. When the role is deleted later,
  the chat answers in the KB's active role. Only the web chat starts role chats; the public API,
  OpenAI-compat, `/owui`, MCP and the agent chat answer in the active role.

### Start page

| Method | Path | Access |
|---|---|---|
| GET | `/kb/{id}/start-page` | KB view |
| PUT | `/kb/{id}/start-page` | KB admin |

What a KB's start page shows with its name, description and category (those are `PATCH /kb/{id}`
`name`/`description` and `PUT /kb/{id}/categories`; the settings dialog saves all of them with
`PUT /kb/{id}/assistant-settings`, below).

- `GET` → `{startPage, configured}`. `startPage` is `{version: 2, colors, startMode, questionsOn,
  questionMode, dynamicCount, fixedQuestions, uploadLabel, uploadInstruction,
  roleStarts, roleEntries}`; `configured: false` is the default (colors `#0056B3` → `#3897E8`).
  How a chat starts is the roles' (since 05.11.2026): the page only says which further roles it
  offers.
  - `colors`: `{from, to}` as `#RRGGBB` (stored upper case) — the gradient of the start page's
    glow and of the „Entdecken" card's band; `null` shows no colour.
  - `startMode` is derived, never chosen: `roles` with further role cards, else the active role's
    start (its `roleStarts` entry, else its template's) — `input` (the input field with that
    start's `suggestions`), `task` (the active role's card with its start prompt; a click starts
    the chat as the start says) or `upload` (a file first, uploaded as an ordinary chat attachment
    via `POST /kb/{id}/chat/attachments`, its `instruction` — or the client's default text — sent
    with it). A value sent with `PUT` is ignored.
  - `questionsOn` … `fixedQuestions`, `uploadLabel`, `uploadInstruction`: a page saved before
    (`version: 1`) keeps what members saw — read and save move them, with its `startMode`, to the
    active role's start (the upload to a `file` start, the questions under the input field,
    switched off included, to an `input` start's `suggestions`) and answer them at their defaults
    (questions off, labels empty) as `version: 2`. A `version: 2` page's `startMode` and these
    fields are not read.
  - **Starter questions** (a start's `suggestions`): `questionMode: "dynamic"` is
    `GET /kb/{id}/starter-questions` (with the chat's `roleId`) cut to `dynamicCount` (3|4|6);
    `fixed` shows `fixedQuestions`.
  - **Role starts** (`roleStarts: {roleId: start}`): how a role starts its chat — set up per
    role in „Verhalten"; a role without one starts as its template does („Vorlagen"), else with the
    input field. A start is `{kind: "input"|"task"|"file", text, send, instruction, suggestions}`:
    `input` opens the input field; `task` sends `text` at once (`send: true`) or only fills the
    input field; `file` shows an upload with label `text` and sends `instruction` with the file.
    `suggestions` is `{questionsOn, questionMode, dynamicCount, fixedQuestions}` — the starter
    questions under an `input` start's input field. At most 40.
  - **Role cards** (`roleEntries: [{id, roleId}]`, up to 3 further cards): with at least one, the
    page shows the choice of roles — the KB's active role's card first, always, then each further
    card, starting a chat in `roleId` (`POST /kb/{id}/chat` with `roleId`, see "Behavior: roles
    and rules") as its start says. Every role shows once: no card of the active role, no second
    card of a role. Starts and cards whose role the KB no longer has, and repeated cards of a page
    stored before, are left out of the response.
- `PUT` replaces the start page and answers like `GET`. Texts are trimmed, empty fixed questions
  dropped. `400` with the reason for: `version` other than 2 (or 1, a page in the earlier form), an unknown field, a colour that is not `#RRGGBB`, mode, count, entry
  kind, more than 3 role cards or 6 fixed questions, a question or card text over 120, a label over
  80 or an instruction over 300 characters, a card id that is not `[A-Za-z0-9_-]{1,64}` or used
  twice, a role the KB does not have, a card of the active role or a second card of a role, or
  more than 40 role starts. Every start the page shows — the active role's own and every card's —
  must be complete (a `task` needs its text); any other role's start may stay a draft.

### Assistant settings and versions

| Method | Path | Access |
|---|---|---|
| GET | `/kb/{id}/assistant-settings` | KB admin |
| PUT | `/kb/{id}/assistant-settings` | KB admin |
| GET | `/kb/{id}/assistant-settings/versions` | KB admin |
| POST | `/kb/{id}/assistant-settings/versions/{n}/restore` | KB admin |

The settings dialog's „Startseite" and „Verhalten" in one save, with a version history
(`kb_settings_versions`, migration 0094; `internal/kbassistant`).

- `GET` → `{title, description, categoryId, behavior, startPage, startPageConfigured, version,
  canRename}`. `behavior` is the body of `GET /kb/{id}/behavior`, `startPage` that of
  `GET /kb/{id}/start-page`. `version` is the newest version number (0 before the first save);
  `canRename` says whether the caller may change `title` (the `PATCH /kb/{id}` rename rule).
- `PUT` takes `{title, description, categoryId, behavior, startPage, baseVersion}` — the whole
  settings — validates all parts as their own routes do, writes them in one transaction and answers
  like `GET`. The start page's role cards are checked against the `behavior` saved with them.
  `categoryId` is the KB's one catalog category (`null` = none). Every save that changes something
  writes one version; the first one also records the state before it as version 1
  (`kind: "baseline"`). A save that changes nothing writes no version. `409 {code:
  "settings_conflict"}` when `baseVersion` is not the newest version; `403` when `title` changes
  and `canRename` is false; `400` with the reason for an invalid part or unknown category.
- `GET …/versions` → `{versions: [{number, kind: "baseline"|"save"|"restore", createdAt, authorId,
  authorName, note, restoredFrom, changes}]}`, newest first; the newest 200 are kept.
  `changes: [{area: "start"|"behavior", field, ref?, from?, to?, added?, removed?}]` are the
  changes against the version before, with display values resolved at save time (role and rule
  names in the KB's language). `field` codes — start: `title`, `description`, `category`, `colors` (`"#FROM #TO"`, `""` = none),
  `startMode`, `questionsOn`, `questionMode`, `dynamicCount`, `fixedQuestion` (added/removed),
  `fixedQuestionsOrder`, `uploadLabel`, `uploadInstruction`,
  `roleEntry` (added/removed, the role name); behavior: `roleStart` (ref = role name; how it starts:
  `input`, `task: <text>`, `task (prefill): <text>` or `file: <label> <instruction>`, `""` = not set up),
  `roleSuggestions` (ref = role name; `off`, `dynamic <n>` or `fixed: <q> | <q>`), `activeRole`, `customRole` (added/removed),
  `customRoleEdited` (ref; name, prompt, description or icon), `rule` (ref = „rule label (role name)", `on`/`off`, or a localized „nicht gesetzt"/„not set" for a rule with an `offText` its role's set does not name — that sends neither form), `customRule` (ref = role name;
  added/removed), `customRuleText` (ref = role name), `customRuleToggled` (ref = „rule text (role name)").
- `POST …/versions/{n}/restore` with `{baseVersion}` writes version `n`'s state as a new version
  (`kind: "restore"`, `restoredFrom: n`) and answers like `GET`; nothing is overwritten. The title
  is restored only with `canRename`; a category deleted since is dropped, an active role that no longer
  exists (a template deleted since) becomes the default role. `404` for an unknown
  version, `409 {code: "settings_conflict"}` for a stale `baseVersion`, `409 {code:
  "version_not_restorable"}` when the version uses a role or rule the catalog no longer has.

### Per-user topic filters

The shell's chip row: a favorite (star) on any KB the caller can see, and the
caller's own categories with their KB assignments. Both are personal display
state and grant no access. The star pins a visible topic to the "Favoriten" chip.

| Method | Path | Gate | Success |
|---|---|---|---|
| PUT | `/kb/{id}/favorite` | KB role view | 204 |
| DELETE | `/kb/{id}/favorite` | KB role view | 204 |
| GET | `/kb-user-categories` | authenticated | 200, `[{id, name, sortOrder}]` (`[]` when none) |
| POST | `/kb-user-categories` | authenticated | 201, the created category |
| PATCH | `/kb-user-categories/{catId}` | authenticated | 200, the updated category |
| DELETE | `/kb-user-categories/{catId}` | authenticated | 204 |
| PUT | `/kb/{id}/user-categories/{catId}` | KB role view | 204 |
| DELETE | `/kb/{id}/user-categories/{catId}` | KB role view | 204 |
| GET | `/kb-user-order` | authenticated | 200, `{my, shared}` |
| PUT | `/kb-user-order/{view}` | authenticated | 204 |

- PUT and DELETE on the favorite and on an assignment are idempotent: they set
  a state, so repeating them, or deleting something absent, is still 204.
- The `{id}` routes answer like every other KB route: 404 when the KB does not
  exist, 403 when the caller may not view it.
- `POST`/`PATCH` body: `{"name": string, "sortOrder": integer}`. `name` is
  trimmed and must be 1–100 characters (counted in Unicode code points), must
  contain no control characters, and must contain at least one visible
  character (whitespace and invisible format characters alone are refused);
  `sortOrder` defaults to 0 and must fit a signed 32-bit integer. Violations
  are 400. `PATCH` replaces both fields.
- 409 when the caller already has a category with the same name
  (case-insensitive), or already owns 50 categories (create only).
- 404 for a `catId` that is not a UUID; and on `PATCH`/`DELETE` of a category
  and `PUT` of an assignment, also for one that does not exist or belongs to
  another user — indistinguishable on purpose. (`DELETE` of an assignment is
  idempotent and stays 204.)
- Deleting a category removes its assignments. Leaving a KB or being removed
  from it removes the user's favorite and assignments on that KB when they can
  no longer view it afterwards (a private or unpublished KB); on a published
  global KB, which they can still view, both stay. Their categories always
  stay.
- `/kb-user-order` is the caller's own drag order of the two topic views,
  `my` ("Mein Wissen") and `shared` ("Geteiltes Wissen"). `GET` returns both
  as arrays of KB ids, front to back; a view never saved is `null`, a saved
  empty one `[]`. `PUT` body: `{"ids": [string]}`, the whole order of that
  view, replacing the stored one (the last save wins). `ids` is required
  (`[]` is valid), holds at most 2000 UUIDs and no KB twice (two spellings of
  one UUID count as the same KB); otherwise 400, and nothing is stored. A
  body over 128 KiB is 413. An unknown `{view}` is 404. The ids are not checked against access and are
  kept when a KB is deleted or the caller loses access: the views only sort
  the KBs they list, so a stored id shows nothing.

The KB rows of `GET /kb`, `GET /kb/global`, `GET /kb/{id}`, `PATCH /kb/{id}`,
`POST /kb` and the entries of `GET /kb/catalog` carry the caller's own state:

- `isFavorite` (boolean) — the caller starred this KB.
- `userCategoryIds` (string array, `[]` when none) — ids of the caller's own
  categories assigned to this KB.

The KB rows of `GET /kb`, `GET /kb/global`, `GET /kb/{id}` and `PATCH /kb/{id}`
also carry
`myLastActivityAt` — the caller's own last turn in the KB on any surface
(omitted when they never used it), what the card's „Genutzt" line shows.
`lastActivityAt` stays everyone's last turn.

These fields are per caller and never appear on the API-key surfaces
(`GET /api/v1/kb`, `GET /openai/v1/models`).

### Search

| Method | Path | Auth |
|---|---|---|
| GET | `/search?q=<text>[&kb_id=<uuid>][&limit=<n>]` | authenticated (no KB role) |

The shell header's global search: one request, one object with four arrays —
`topics`, `sources`, `chats`, `messages` — always all present. `internal/globalsearch`.

- **Rate limit: 60 requests per minute per user** (fixed one-minute window,
  category `search`; see Rate Limiting below). Over the budget the answer is:

  ```
  HTTP/1.1 429 Too Many Requests
  Retry-After: <seconds until the window resets, 1-60>
  Content-Type: application/json

  {"error":"Too many requests, please try again later."}
  ```

  A client should treat this as "too many searches, wait a moment" and retry
  after `Retry-After` seconds, not as a failed search. The budget is counted
  **per authenticated user, not per IP**, so users behind one NAT or VPN
  egress each have their own. Only authenticated requests count: a request
  without a valid token is answered `401` before it reaches the limiter. If
  Redis is unavailable the limit is not enforced (fail open); search keeps
  working.

- Status codes: `200` with the body below; `400` for an invalid `q` or
  `limit`; `401` without a valid token; `404` for a `kb_id` that is not
  visible (see below); `429` over the rate limit; `500` on a server error.
  A request the client cancels before the answer is ready is logged with
  `499` (client closed request); the client never sees it.
- `q` is trimmed; fewer than 3 characters (counted in characters, not bytes,
  so `äöü` is enough) is `400` — never a full listing. More than 200
  characters is also `400`, and so is `q` that is not valid UTF-8 or
  contains a NUL character.
- `limit` applies **per group**: default 5, maximum 20. Any larger positive
  integer is clamped to 20 (even one too large for a 64-bit integer); a
  non-integer, `0` or a negative value is `400`.
- `kb_id` restricts every group to that topic. The caller needs at least
  `view` on it. If the topic does not exist, is not visible to the caller, or
  the id is not a UUID, the answer is `404` — never `403`, so the route cannot
  confirm that a hidden topic exists. (This differs on purpose from the
  KB-scoped routes `/kb/{id}/…`, which answer `404` for a missing KB and `403`
  for one the caller cannot access: here the topic is a filter, not the
  addressed resource.)
- Matching is **fuzzy**: a hit is either a case-insensitive literal substring
  (`ILIKE`, with `%`, `_` and `\` escaped) or trigram-similar to `q`
  (`pg_trgm` word similarity ≥ 0.4, migration 0084), so a typo such as
  `Statsitik` still finds `Statistik`. Topics match on name (substring or
  fuzzy) and on description and header text (substring only: fuzzy on long
  free text is noise). Sources match on the file name (substring or fuzzy).
- Each hit reports how it matched in `match`: `prefix` (the name starts with
  `q`), `substring` (the name, or for topics the description or header text,
  contains `q`) or `fuzzy` (only trigram-similar).
- Order within each group: `prefix`, then `substring` (for topics, name hits
  before description/header hits), then `fuzzy` by similarity, most similar
  first; ties by name, then id. A fuzzy hit never widens visibility: it is
  drawn from the same visible topics as every other hit.
- **Chats** match on the title exactly like file names (substring or fuzzy,
  same `match` tiers and order); ties go to the most recently updated chat.
- **Messages** match on content with Postgres full-text search
  (`to_tsvector('simple', …)`, migration 0085): the query is split into words
  by Postgres' own parser and every word must occur as a **word prefix**
  (`Statis` finds `Statistik`), case-insensitive, without stemming or
  typo tolerance. Words shorter than 3 characters are ignored (`abc de`
  searches only `abc`; `ab cd` finds no messages). Operator characters in `q`
  (`& | ! ( ) :`) are ignored, not evaluated. At most **one hit per chat** — its best-ranked message
  (`ts_rank`, ties to the newest) — ordered by rank. Only the first 100 000
  characters of a message are searchable.

**Visibility.** Every group contains only topics the caller could open, decided
per row by one SQL predicate that mirrors `kbaccess.EffectiveRole` rule for rule
(superadmin → owner; public + system admin → owner with an owner row, else
admin; a `kb_members` row → that role; public + published → view; otherwise
invisible). That is a superset of
`GET /kb/catalog`'s published topics: published public topics the caller has
not joined are included. Superadmins and system admins therefore see many results; that is
intended, not a leak.

**Sources follow the source permissions.** `sources` additionally contains only
files from topics where the caller holds `seeSources` (see Knowledge bases →
Source permissions): a viewer of a topic whose `viewerSeeSources` is off gets
no file hits from it, while the topic itself and the caller's own chats and
messages in it are still found. Owners, KB admins, editors, superadmins and
system admins on public topics always get file hits.

**Chats are private.** `chats` and `messages` contain **only the caller's own
chats**, and only in topics the caller can still open under the rule above — a
chat in a topic the caller has lost access to is not returned. No role widens
this, superadmin included: members cannot read each other's chats anywhere in
the app, and search is no exception.

```json
{
  "query": "prüfung",
  "kbId": null,
  "topics": [
    {
      "id": "uuid",
      "name": "Prüfungsordnungen",
      "description": "First 160 characters of the description …",
      "visibility": "public",
      "role": "view",
      "match": "prefix"
    }
  ],
  "sources": [
    {
      "id": "uuid", "name": "PO-2024.pdf", "type": "pdf", "kbId": "uuid",
      "kbName": "Prüfungsordnungen", "match": "fuzzy"
    }
  ],
  "chats": [
    {
      "id": "uuid", "title": "Prüfungsfragen", "type": "chat", "kbId": "uuid",
      "kbName": "Prüfungsordnungen", "updatedAt": "RFC 3339", "match": "prefix"
    }
  ],
  "messages": [
    {
      "id": "uuid", "chatId": "uuid", "chatTitle": "Prüfungsfragen", "chatType": "chat",
      "kbId": "uuid", "kbName": "Prüfungsordnungen", "role": "ai",
      "snippet": "Laut der \ue000Prüfungsordnung\ue001 von 2024 …",
      "createdAt": "RFC 3339"
    }
  ]
}
```

- `kbId` echoes the (canonicalised) scope, or `null` for a global search.
- `topics[].description` is the start page's description (the header text is
  matched but never shown), whitespace-collapsed and cut at 160 characters
  (ending in `…` when cut); `null` when empty. `role` is the caller's effective KB role.
- `match` on topics, sources and chats is one of `prefix`, `substring`,
  `fuzzy` (see above). Message hits carry no `match`: they are always
  full-text hits.
- `chats[].type` and `messages[].chatType` are `chats.type` as stored,
  `chat` in practice: web research reports are library files since
  migration 0133, which turned the old `research` and `academic-research`
  chats into library files. `messages[].role` is
  `messages.role` as stored: `user` or `ai` (not `assistant`).
- `messages[].snippet` is **plain text**, never HTML: one fragment of about
  8–20 words around the best match, whitespace-collapsed. Each matched word is
  wrapped in **U+E000** (start) and **U+E001** (end), two Unicode private-use
  characters that are stripped from the content before the snippet is cut, so
  every occurrence is a highlight marker. A client splits on them and renders
  every part as a text node (the marked parts highlighted). HTML/XML tags in
  the content are dropped by `ts_headline`; any other `<` or `&` stays
  literal, so the snippet must never be inserted as HTML.
- All four arrays are always present (`[]` when nothing matched).

### KB members and ownership

Four roles, strictly ordered `view < edit < admin < owner` (migration 0064,
`kb_members`). "Min. role" is the effective KB role the caller must resolve to
via `kbaccess.EffectiveRole`; `owner` and `self` are enforced inside the
handler rather than by the route gate. Replaces the removed `/kb/{id}/shares`
and `/kb/{id}/share[/{userId}]` endpoints.

| Method | Path | Min. role |
|---|---|---|
| GET | `/kb/{id}/members` | admin |
| PUT | `/kb/{id}/members/{userId}` | admin |
| DELETE | `/kb/{id}/members/{userId}` | admin |
| POST | `/kb/{id}/members/bulk` | admin |
| DELETE | `/kb/{id}/members/pending/{username}` | admin |
| GET | `/kb/{id}/invite-links` | admin |
| POST | `/kb/{id}/invite-links` | admin |
| DELETE | `/kb/{id}/invite-links/{linkId}` | admin |
| GET | `/invites/{token}` | authenticated (no KB role) |
| POST | `/invites/{token}/redeem` | authenticated (no KB role) |
| POST | `/kb/{id}/transfer-owner` | owner |
| POST | `/kb/{id}/join` | authenticated, published public KB |
| DELETE | `/kb/{id}/membership` | view (self) |
| POST | `/kb/{id}/leave` | view (self) |
| GET | `/kb/{id}/membership/impact` | view (self) |

`PUT /members/{userId}` and `POST /members/bulk` accept `view`, `edit` and
`admin` only — ownership moves solely through `/transfer-owner`, and the target
must already be a member. A role set there is an explicit, permanent grant. A
self-join (`POST /kb/{id}/join`) and an expert review's temporary view access
are no membership here: both routes give such a person the role as a new
grant (notified as shared), so neither unpublishing nor the end of the review
revokes it, and `POST /members/bulk` lists them under `shared`. Any other
existing member is listed under `alreadyHadAccess` and left unchanged.
`DELETE /members/{userId}` (an admin revoking someone) leaves that user’s chats
intact.

`POST /kb/{id}/join` is idempotent and takes no body. It grants `view` on a published public topic or preserves the caller’s existing membership role. It returns 200 with `{kbId, kbName, role, joined}`; `joined` is always true. System admins and superadmins join like everyone else and get the same `view` row; `role` is the effective role, which their system role keeps at `admin` / `owner`. A missing KB returns 404. A private or staged topic returns 403. The route rejects preview writes.

`POST /kb/{id}/leave` with the required JSON body `{"deleteChats": true|false}` leaves the topic; `true` also deletes the caller’s chats in it, their agent sessions and runs, `false` keeps them. A missing or non-boolean `deleteChats` is 400. `DELETE /kb/{id}/membership` leaves and always deletes those chats, as it did before `/leave` existed (a `deleteChats` query or body is ignored): a server that predates `/leave` refuses that route, so a client that keeps chats cannot have them deleted by one. Both answer 200 with `{deletedChats}`, zero when chats are kept. Keeping the chats takes a role on the topic after leaving — a published public topic (a superadmin keeps one everywhere): kept chats are listed only where the topic is visible, so on a private topic, or a staged one the caller joined themselves, `deleteChats: false` answers `409 {"code":"kb_leave_keep_unavailable"}` and changes nothing; leave with `deleteChats: true` instead. `GET /kb/{id}/membership/impact` returns `{chatCount, canKeepChats}` for the leave dialog: `canKeepChats` is whether `deleteChats: false` would be accepted now. An owner must transfer ownership before leaving (409). A caller with no membership gets 404.

An invite link is a permanent, revocable credential that grants the role it
was minted with. The two token routes are deliberately not KB-gated — the
caller has no role on the KB yet — and share a rate limit of 30 requests per
minute.

`GET /invites/{token}` changes nothing and says what opening the link means for
the caller: `{status, kbName, role, isFavorite, inOverview, canJoin, kbId, linkRole,
description?, category?, fileCount?, lastIngestedAt?, roleName?}`. `status` is
`invite` (the caller can join; the web app asks first), `member` (the caller
already has a membership or system-admin access at least as strong as `linkRole`;
the link changes nothing for them, revoked or not) or `revoked` (the link was
revoked and the caller is not a member). `role` is the caller's current
effective role, `""` for none. `inOverview` reports whether the caller has a membership. `canJoin` is true for a published public topic with no membership. `category`, `fileCount`,
`lastIngestedAt` and `roleName` are what the KB's start page shows in its title
block (`roleName` only while the start page offers no further roles). For a
revoked link the caller has no access to, the answer is `{status, kbName, role,
isFavorite: false, inOverview: false, canJoin: false}` and nothing else. Unknown token: 404.
A self-join and an expert review's temporary view access count for `role` while
they last (an expired review grant is no access) but are no membership: the link
still offers such a caller an `invite`, and redeeming it makes the grant permanent
with the link's role.

`POST /invites/{token}/redeem` grants the link’s role, including a view membership for a public viewer. A self-joined
viewer (`POST /kb/{id}/join`) or an expert reviewer with temporary access gets the link's role as an explicit
membership, reported as a join. A link never changes
any other existing membership, up or down: a member gets `alreadyMember: true` with
their unchanged role, and nothing is written. A revoked link is 410 with code
`invite_revoked` for everyone, members included. `DELETE /kb/{id}/invite-links/{linkId}` revokes rather than
deletes, so the token keeps resolving; revoked links leave the admin list. A
link's `redemptionCount` (in `GET /kb/{id}/invite-links`) is the number of
distinct people who joined through it; `lastUsedAt` is the last such join.

### Translator and glossaries

The translation extension: translate and revise text, detect a language, suggest wordings, and keep glossaries those calls can keep to. Texts only pass through the server and are never stored. The calls run on the Fast Tier model (`model_tier_fast`; the provider's default chat model while that is empty). Contract: [`docs/api-contracts/translator.md`](docs/api-contracts/translator.md); glossary roles: [`docs/glossary-access.md`](docs/glossary-access.md).

Every route needs the **translation permission** (system roles `user`, `admin`, `superadmin`, `api-user`, fixed in code) and, while the global-only site_config key `translator_enabled` is off (the default), answers `403 translator_disabled` — except `GET /translator/config`, which tells the UI that. `{id}` routes also need a **glossary role** (`viewer < editor < admin < owner`, held per glossary in `glossary_members`, independent of the system role): `404` for a missing glossary, `403` for one the caller may not open or whose role is too low. A glossary with `visibility` `global` reads as `viewer` for everyone; `private` is for its members only. There is no `organization` level.

| Method | Path | Access |
|---|---|---|
| GET | `/translator/config` | translation permission — `{enabled, defaultTargetLanguage, languages[{code,name}], glossaryLanguages[], model, modelSource, limits{…}}` |
| POST | `/translator/translate` | translation permission, 60 / min per user — body `{text[], source\|null, target, formality?, style?, tone?, glossaryIds?[]}` → `{text[], detectedSource}` |
| POST | `/translator/rephrase` | same — body `{text[], language\|null, formality?, style?, tone?, glossaryIds?[]}` → `{text[], detectedLanguage}` |
| POST | `/translator/detect` | same — body `{text}` (up to 500 characters) → `{language}` (`null` when not one the translator offers) |
| POST | `/translator/suggest` | same — body `{kind: alternatives\|synonyms\|correction, text, context?, language?, formality?, style?, tone?, exclusions?[]}` → `{suggestions[]}` |
| GET | `/glossaries` | translation permission — `{glossaries[], languages[]}`: every glossary the caller can open, by name, each with `role`, `isMember` and the flags `canEdit`, `canManage`, `canDelete` |
| POST | `/glossaries` | translation permission — body `{name, description?, category?, visibility?, entries[]}` (at most 5,000 entries, terms up to 500 characters without control characters or line breaks; body up to 1 MiB, `413` above); the creator becomes the `owner`; `201` with the detail. `visibility: global` publishes to every user: open to everyone with the translation permission by design (see `docs/glossary-access.md`) |
| POST | `/glossaries/import` | translation permission — multipart form: `file` (CSV, two columns, comma, semicolon or tab separated, an optional header row; up to 5 MiB, exempt from the server's global 1 MiB body cap), `name`, `description?`, `sourceLanguage`, `targetLanguage`; creates a private glossary owned by the caller; `413` for a larger file, `400 glossary_too_many_entries` over 5,000 pairs |
| GET | `/glossaries/{id}` | viewer — the detail with `entries[]` |
| PUT | `/glossaries/{id}` | editor — body `{name, description?, category?, entries[]}`, a full replacement: an empty or missing description or category clears it (only creating defaults the category to `general`); same limits as creating; bumps `updatedAt` |
| PATCH | `/glossaries/{id}` | admin — body `{visibility: private\|global}` (body up to 1 MiB, `413` above); `204`; does not bump `updatedAt` |
| DELETE | `/glossaries/{id}` | owner — `204` |
| GET | `/glossaries/{id}/members` | admin — `{members[{userId,username,firstName,lastName,role,createdAt}], pending[{username,role,createdAt}]}` |
| PUT | `/glossaries/{id}/members/{userId}` | admin — body `{role}` (`viewer`, `editor` or `admin`); `409` on the owner's row, `404` for a non-member |
| DELETE | `/glossaries/{id}/members/{userId}` | admin — `204`; `409` on the owner's row |
| POST | `/glossaries/{id}/members/bulk` | admin — body `{usernames[], role}` (up to 500): `{shared[], pending[], alreadyHadAccess[]}`. A known account becomes a member, an existing member is reported and left unchanged, an unknown username becomes a pending invite applied at their next LDAP or OIDC login (a local account of the same name does not claim it) |
| DELETE | `/glossaries/{id}/members/pending/{username}` | admin — withdraws a pending invite; `204` |
| GET | `/glossaries/{id}/invite-links` | admin — `{links[{id,glossaryId,token,role,label,createdByName,createdAt,redemptionCount,lastUsedAt}]}`; revoked links leave the list |
| POST | `/glossaries/{id}/invite-links` | admin — body `{role, label?}` (label up to 100 characters); `201` with the link |
| DELETE | `/glossaries/{id}/invite-links/{linkId}` | admin — revokes (`revoked_at`), the token keeps resolving; existing members stay; `204` |
| GET | `/glossary-invites/{token}` | authenticated (no glossary role), 30 / min per client address — changes nothing: `{status: invite\|member\|revoked, glossaryId?, glossaryName, description?, linkRole?, role}` |
| POST | `/glossary-invites/{token}/redeem` | same — joins with the link's role: `{linkId, glossaryId, glossaryName, role, alreadyMember}`; a link never changes an existing membership; a revoked link is `410 invite_revoked` |
| POST | `/glossaries/{id}/transfer-owner` | owner (an actual owner row) — body `{userId}`; the target must already be a member (`400` otherwise); the old owner becomes `admin`; `204`; `409` when a concurrent transfer already moved the ownership |
| DELETE | `/glossaries/{id}/membership` | any role (self) — the caller leaves; `409` for the owner (transfer or delete instead); `204` |

Errors: `400` for a refused request (limits, unknown language, unreadable glossary id), `413` for a JSON body over its cap (1 MiB on the glossary and member routes; the text routes allow a text of 50,000 characters even when every character is JSON-escaped), when the model could not answer `504 translator_model_timeout` (no answer in time: 30 seconds plus 10 ms per character sent, at most 110 s), `503 translator_model_unavailable` (no provider is active or it rejects the key) or `502 translator_model_failed` (anything else, including an answer without any text after one repeat), `499` without a body when the client left first, `429` over the budget. The member list sits behind `admin`, not `viewer`: on a global glossary every user is a viewer and the roster is not theirs to read.

### Files and source ingestion

| Method | Path |
|---|---|
| POST | `/kb/{id}/files` |
| POST | `/kb/{id}/text` |
| POST | `/kb/{id}/add-sources` |
| POST | `/kb/{id}/fetch-url` |
| POST | `/kb/{id}/crawl` |
| GET | `/kb/{id}/crawl/status/{jobId}` |
| POST | `/kb/{id}/websearch` |
| GET | `/files/{id}/download` |
| GET | `/files/{id}/preview` |
| GET | `/files/{id}/text` |
| GET | `/files/{id}/version` |
| DELETE | `/files/{id}` |
| POST | `/files/{id}/retry` |
| POST | `/kb/{id}/files/retry-failed` |
| POST | `/kb/{id}/files/from-library` |
| POST | `/kb/{id}/files/adopt` |
| GET | `/kb/{id}/files/{fileId}/tabular` |
| GET | `/kb/{id}/files/{fileId}/tabular/rows` |
| POST | `/kb/{id}/tabular/rematerialize` |

- Source permissions (see Knowledge bases): every adding route here — `POST /kb/{id}/files`, `/text`, `/add-sources`, `/fetch-url`, `/crawl`, `/files/from-library` — needs KB edit and `addSources` (`editorAddSources` plus `editorSeeSources`; never a viewer). Deleting and retrying — `DELETE /files/{id}`, `POST /files/{id}/retry`, `POST /kb/{id}/files/retry-failed` — needs `manageSources` (edit role and above with `seeSources`, never a viewer). `GET /kb/{id}/crawl/status/{jobId}` needs KB view and `seeSources`; `GET /files/{id}/download` needs KB view and `downloadSources`; `GET /files/{id}/preview`, `GET /files/{id}/text` and both `…/tabular` routes need KB view and `previewSources`. `POST /kb/{id}/websearch` only searches (KB view); adding a hit goes through `/add-sources`. The `/files/{id}` routes check this in the handler (their path has no KB), the others in the route's middleware.
- `POST /kb/{id}/files` refusals carry a `code` (see "Error codes"): the upload checks as on `/library/files`, `400 kb_full` when the KB holds its maximum number of files (500, 1 000 for a public KB) or would exceed 500 MB, and the library's `413 quota_exceeded` / `409 already_in_kb`.
- Web pages become library files too (Atlas#241): `POST /kb/{id}/fetch-url` (the fetched snapshot) and `POST /kb/{id}/add-sources` (crawled or searched pages) store each page as a library file of the **topic's owner** — the importer on a public topic, which has no owner — counted against that owner's quota, and add the topic's copy (`origin` `url` / `crawl`, `uploadedBy` = the importer, `userFileId` set). Each import is its own snapshot: fetching a page again with changed content makes a new library file, unchanged content is a dedup hit (`fetch-url`: `409 already_in_kb`; `add-sources` lists such pages under `skipped: [{title, reason: "already_in_kb"}]` and adds the rest). `413 quota_exceeded` stops the request — with the owner's usage numbers only for the owner, a bare `{"error","code":"quota_exceeded"}` for an editor; pages before the failing one stay added (re-read the list). A fetched URL keeps the heavy queue and the URL job's timeout. `add-sources` takes an optional `"crawl": {"startUrl"}` (http(s), ≤2048 bytes, else `400`): the topic records one crawl for the call and its page copies point at it (`files.web_crawl_id`, migration 0123), so the library lists the crawl as one entry. A `fetch-url` page is a web source of its own (kind `page`, migration 0125; see Web sources); an `add-sources` page without a crawl is none, since the client sends its text, which the user may have edited. Both have `origin` `url`. Every stored text page starts with `# <title>`, `Source: <url>` and a blank line (`fetch-url` too). `fetch-url` stores nothing and answers with a `code` when the address is refused (`400 page_unreachable`: a private or unresolvable host, or a user name or password in it), the page cannot be loaded or answers with an error status (`page_unreachable`), is a binary file such as a PDF (`415 unsupported_file_type`), or is an HTML page without extractable text (`422 no_text`). With `previewOnly` only the address check carries a code; a page that cannot be loaded answers `502` without one.
- `POST /kb/{id}/text` takes `title`, `content`, optional `onDuplicate` (omitted, `""`, `"use_existing"`, or `"create_new"`; other values return 400) and optional `duplicateOf` (the confirmed library file's id). With no choice, a listed match returns `409 {"error":"duplicate_content","code":"duplicate_content","file":{"id":"…","name":"Original.md","createdAt":"2026-10-08T09:12:44Z","kbs":[{"kbId":"…","fileId":"…","status":"completed"}]}}` before writing. An unused file has `kbs: []`. A copy already in the topic, including a hidden file, takes precedence over the choice and quota check (`409 already_in_kb`, with `fileId` when known). A concurrent first submission that loses the library insert also receives the duplicate offer and leaves no blob or source link. Repeat with the returned id as `duplicateOf`: `use_existing` links that exact file and preserves its name, date and quota. `create_new` stores a separately quota-charged text file with its own id, title-derived name, new creation time and blob. An invalid confirmation id with a listed match returns a fresh offer. A reuse request with no listed match, or whose confirmed file disappears during linking, returns `409 {"error":"duplicate_file_unavailable","code":"duplicate_file_unavailable"}` and charges nothing. A miss with no choice or with a stale `create_new` follows ordinary ingest and can return `413 quota_exceeded`. Success is 201 with the topic copy and its `userFileId`. See [the file library contract](docs/api-contracts/user-file-library.md#post-apikbidtext-changed).
- `GET /files/{id}/preview` (KB view + `previewSources`, checked in the handler) serves the same bytes as `/download` with `Content-Disposition: inline`, for the in-app preview (PDF viewer, image, audio and video players, text and Markdown sources). Same refusals as the download: `400` invalid id, `404` file / KB / blob missing, `403`.
- `GET /files/{id}/text` (KB view + `previewSources`, checked in the handler like the preview) serves the source preview of a document the browser cannot render: Word (`.docx`), PowerPoint (`.pptx`), ODT, EPUB and TeX, matched by MIME type or extension. Response `{"text": "…", "markdown": false}`, the text the built-in parsers extract on demand (not cached; a Docling ingest may have read more layout than this). Refusals carry a `code`: `400` invalid id, `404` file / KB / blob missing, `403`, `415 unsupported_file_type` for any other format (PDF, spreadsheets, images, audio and plain text are previewed from `/preview`), `413 file_too_large` past 100 MiB, `422 file_unreadable`, `422 parse_timeout` (30 s).
- Citations of a replaced source (Atlas#242, migration 0118): a replace removes the topic's old copy once the new one is indexed, but older answers keep citing the old copy's id. `GET /files/{id}/version` (KB view plus `seeSources` or `seeCitations`, checked in the handler; honours `X-KB-Preview-Role`) tells the source panel what such an id is: `{"state":"current"}` for a copy the topic holds, `{"state":"replaced","oldVersion":true|false,"replacedBy":"<id>","replacedByName":"…","replacedByMime":"…"}` for a copy a replace removed (swaps finished before migration 0118 were not recorded) — `oldVersion` (always present here) true while the older library file still exists (the replace did not delete it), `replacedBy` the copy that holds its place now, with its name and type (a replace may change the format; later replaces followed; all three omitted once that copy was removed from the topic), `404` for any other id. While `oldVersion` is true, `/download`, `/preview` and `/text` serve the old version under the old id with the gates of the topic it was in; once it is gone they answer `404 {"error","code":"source_replaced","replacedBy"}` (after those gates).
- `POST /files/{id}/retry` (`manageSources` on the file's KB, checked in the handler) re-queues one file in status `error`; `409` if it is not, or another retry won. `POST /kb/{id}/files/retry-failed` (`manageSources`) does it for every failed file: `{"retried": N}`.
- `POST /kb/{id}/files/from-library` (KB edit + `addSources`) adds files from the caller's user file library; `POST /kb/{id}/files/adopt` (KB admin; private KB: owner only, public KB: system admin) moves legacy uploads into the uploader's library. Contract: [`docs/api-contracts/user-file-library.md`](docs/api-contracts/user-file-library.md).
- `GET /kb/{id}/files/{fileId}/tabular` (KB view + `previewSources`) serves the file's "Tabellen" panel (parse report + materialised tables; `{"report":null,"tables":[]}` for a non-spreadsheet). A column the ingest linked to a lookup table of the same file carries `lookup: {table, key, label, via?, source, compare?}`: without `via` its values are codes whose name is `label` where `key` equals the code; with `via` it holds an already looked-up value keyed by that column. `source` is `formula`, `validation` or `heuristic` (inferred; may be wrong). A `validation` link has `key == label`: the column holds the listed value itself, so there is no name to show. `compare` is present when the two columns have different types: `numeric` means match the values as numbers (a code `5` against a key `"05"` or `"5.0"`), `text` as strings. `GET /kb/{id}/files/{fileId}/tabular/rows?table=<table_name>` (KB view + `previewSources`) returns one page of a materialised table for the source preview. Parameters: `offset` (default 0), `limit` 1–500 (default 100), `q` (search, ≤200 characters, case-insensitive substring over all columns; a decimal comma also matches), `sort` (a column of that table) with `dir=asc|desc` (NULL last), `show_empty=true` (include empty template rows, which are hidden by default: every cell after the first is NULL, empty, or 0). Response: `{"table_name","sheet_name","columns":[…],"rows":[{"id","empty","cells":[…]}],"row_count","matched","offset","limit"}`, columns by SQL name, cells as SQL text (`null` for NULL), `id` = `_rowid` (ingest order, not the Excel row). The first page (`offset=0`) also carries `empty_rows` and `empty_columns`. `table` must be one of the file's own tables (`404` otherwise). `POST /kb/{id}/tabular/rematerialize` (KB admin) re-ingests every spreadsheet of the KB after `tabular_*` setting changes.

### User file library

Every user's personal file library; a KB's indexed copy references a library file. Full contract: [`docs/api-contracts/user-file-library.md`](docs/api-contracts/user-file-library.md).

| Method | Path | Access |
|---|---|---|
| GET | `/library/files` | authenticated (own files) |
| POST | `/library/files` | authenticated |
| GET | `/library/files/{id}` | authenticated (owner) |
| PATCH | `/library/files/{id}` | authenticated (owner) |
| DELETE | `/library/files/{id}` | authenticated (owner) |
| GET | `/library/files/{id}/download` | authenticated (owner) |
| GET | `/library/files/{id}/text` | authenticated (owner) |
| GET | `/library/files/{id}/usage` | authenticated (owner) |
| GET | `/library/quota` | authenticated |
| POST | `/library/files/move` | authenticated (owner) |
| POST | `/library/files/{id}/replace` | authenticated (owner; per topic `addSources` + `manageSources`) |
| GET | `/library/folders` | authenticated (own folders) |
| POST | `/library/folders` | authenticated |
| PATCH | `/library/folders/{id}` | authenticated (owner) |
| DELETE | `/library/folders/{id}` | authenticated (owner) |
| GET | `/library/sources` | authenticated (sources of topics the caller owns, own crawled pages) |
| POST | `/library/sources/move` | authenticated (owner) |
| POST | `/library/chat` | authenticated (owner of the files) |
| GET | `/library/chats` | authenticated |
| GET | `/library/chats/{id}` | authenticated (owner) |

- `DELETE /library/files/{id}` removes the file from every KB that uses it. `GET …/usage` lists those KBs.
- Every library file carries `origin`: `upload` (an upload, a chat attachment, an Open WebUI file), `text` (`POST /kb/{id}/text`), `url` (`POST /kb/{id}/fetch-url`, `add-sources` without a crawl) or `crawl` (`add-sources` with a crawl). Set when the file is created; a dedup hit keeps the first origin. A fetched page is stored as Markdown, so `origin` — not the name or type — tells it from an uploaded `.md`.
- Versions: library files are immutable, and two versions are two files (hash dedup stays). `POST /library/files/{id}/replace` `{"withId", "deleteOld"?}` relinks every topic that uses `{id}` to `withId`: `withId` is added there (ingested, or its index copied where the fingerprint matches), and `{id}`'s copy stays searchable until the new copy is indexed, then the worker removes it (a failed ingest keeps it). The newer file records `replacesId` (cleared if the older file is deleted). A topic where the caller lacks `addSources` or `manageSources`, that is full, or whose copy of the new file already takes another file's place (`busy`) is skipped and keeps the old file; a topic that fails is reported as `error` and the others go ahead. `deleteOld` deletes the old file once no topic holds it any more (the last swap checks), so never while a skipped topic still holds it; the intent belongs to this replace's swaps and lapses with them. Not available in a role preview (`403`). `200 {"relinked": [{kbId, done}], "skipped": [{kbId, reason: forbidden|kb_full|not_found|busy|error}], "deleteOldScheduled"}` (`done`: the old copy is gone already); `400` for `withId` = `{id}`; `404` when either is not the caller's library file. Earlier answers keep their quoted passages; opening a citation that points at a removed copy finds nothing (the copy is gone). A new upload (`POST /library/files`, `POST /kb/{id}/files`) whose name looks like an existing file's — same extension, same name after removing case, separators, `v2`, `(1)`, `final`/`neu`/`Kopie`, dates and years — may carry `versionCandidates: [{id, name, createdAt}]` (best effort; newest first, at most 5); identical bytes are a dedup hit and get none.
- Folders organise the library only (KB copies, quota and dedup ignore them): a file carries `folderId` when it sits in one. `POST /library/folders` `{"name", "parentId"?}` creates one, `PATCH /library/folders/{id}` `{"name"?, "parentId"?}` renames or moves it (`parentId: null` = top level), `DELETE` removes it and moves its files and subfolders up to its parent. `POST /library/files/move` `{"ids": [1..500], "folderId": string|null}` moves files. A name is one line of 1–255 characters, unique per level (case-insensitive, `409 folder_name_taken`); a move into the folder itself or below it is `400`; another owner's folder is `404`.
- Synced sources (migration 0123): `GET /library/sources` lists, as one entry each, the RSS feeds, Confluence spaces and git repositories of the topics the caller owns (`kb_members` role `owner`, the rule a fetched web page's library file follows; topics subscribing to the same feed, space or repository share an entry) and the crawls of the caller's library files (every recorded crawl a topic copy came from, `add-sources` with `crawl.startUrl`; a page crawled before crawls were recorded is grouped under the topic of its first crawled copy, key `topic:<kbId>`; a page without crawled copies is listed as a file only). `{"items": [{kind: rss|confluence|git|crawl, key, title, url?, createdAt, updatedAt, entryCount, size, folderId?, kbs: [{kbId, sourceId?, status?}], fileIds?}]}` — items are not listed; a crawl's `fileIds` are its pages (the caller's library files). Feeds, spaces and repositories stay in their topics (no library row, no quota); crawled pages are library files of their owner and count against the quota. Only the folder is the library's: `POST /library/sources/move` `{"sources": [{kind, key}] (1..500), "folderId": string|null}` → `{"moved": n}` (distinct sources; a key is at most 2048 bytes; `400` invalid source, `404` another owner's folder). Deleting a folder moves its sources up like its files.
- `POST /library/chat[?stream=true]` answers from 1–20 of the caller's library files without a KB; it uses the `chat` rate limit. Messages and deletion reuse `GET /chats/{id}/messages` and `DELETE /chats/{id}`.

### Chat

Web chat and agent chat return `403 {"code":"kb_join_required","error":…}`
when the caller has no membership of a published public topic — system admins
and superadmins included, who can still read and manage it without one, and
also in a role preview (`X-KB-Preview-Role`): previewing is no membership. The
caller can join through `POST /kb/{id}/join` and retry.

While a public topic is staged (`is_published = false`), a caller who joined
it themselves keeps reading it and their chats on it, but every route on
`kbUseChain` — sending (also editing and regenerating), attachments, answer
feedback, generate, export, research, web search — and
`POST /chats/{id}/branch` answer
`403 {"code":"kb_not_published_readonly","error":…}` until it is published
again (`chatReadOnly` on the KB). Explicit members, KB admins and owners and
system admins are not affected. `POST /kb/{id}/chat?route=auto` never routes a
turn into a topic the caller may not use this way (or has not joined): the
router skips such topics, and a pick that fails the rule keeps the turn on
`{id}`.

| Method | Path |
|---|---|
| GET | `/kb/{id}/chats` |
| GET | `/kb/{id}/starter-questions` |
| POST | `/kb/{id}/description/generate` |
| GET | `/chat/rag-system-prompt` |
| GET | `/chats` |
| GET | `/chats/{id}` |
| GET | `/chats/{id}/messages` |
| GET | `/chats/{id}/context` | Owner-readable independent agent context shares and summaries, including unavailable agents |
| POST | `/chats/{id}/context/compact` | Compact an idle owned thread of an available agent (10 requests/minute per authenticated user, category `agent_generate`) |
| PUT | `/chats/{id}/topics/{kbId}` | Attach a topic to an owned agent chat, or use a stopped one again: `{"topics":[…]}`, the chat's topic set. `404 kb_not_found` / `403 topic_join_required` / `409 topic_unavailable` / `409 too_many_topics` (see [`docs/api-contracts/agent-chat.md`](docs/api-contracts/agent-chat.md)) |
| DELETE | `/chats/{id}/topics/{kbId}` | Stop using a topic of an owned agent chat; it stays listed (`stopped`). `404 topic_not_attached` |
| GET | `/chats/{id}/view-state` | How the owner left the chat on screen: `{"panel":{"open","maximized","tabs","active"},"detailsOpen"}`, each part absent until written (`{}` for a chat never arranged). `404` for another user's chat |
| PUT | `/chats/{id}/view-state` | Saves the parts of the view state given in the body (`panel`, `detailsOpen`); the other part is kept. At most 16 tabs, tab ids 1–64 characters, unknown fields `400`. Does not change `updated_at` |
| GET | `/chats/{id}/tool-calls/{callId}/code` | The code one code call of an agent chat ran, for its step: `{"tool":"code_exec","code"}` or `{"tool":"run_skill_script","args"}` (the script call's path and arguments), read from the agent's stored events. Readable like `GET /chats/{id}/messages`; `404` for another tool, an unknown call, or a reader without `seeCitations`. The step list itself carries no code |
| GET | `/chats/{id}/agent-events` |
| GET | `/chats/{id}/turns` |
| GET | `/chats/{id}/turns/{turnId}/stream` |
| POST | `/chats/{id}/turns/{turnId}/cancel` |
| POST | `/chats/{id}/read` |
| POST | `/chats/{id}/unread` |
| PATCH | `/chats/{id}` |
| GET | `/chat-sections` |
| POST | `/chat-sections` |
| PATCH | `/chat-sections/{id}` |
| DELETE | `/chat-sections/{id}` |
| PUT | `/chat-sections/order` |
| PUT | `/chats/pin-order` |
| PUT | `/chats/{id}/pin` |
| DELETE | `/chats/{id}/pin` |
| POST | `/chats/{id}/branch` |
| DELETE | `/chats/{id}` |
| POST | `/kb/{id}/chat` |
| POST | `/kb/{id}/chats/{chatId}/messages/{messageId}/feedback` |
| GET | `/agents` |
| GET | `/agents/{agentId}/chats` |
| GET | `/agents/{agentId}/plugins` |
| PUT | `/agents/{agentId}/plugins` |
| GET | `/agents/{agentId}/skills` |
| POST | `/agents/{agentId}/agui/chat` |
| POST | `/library/chats/{chatId}/messages/{messageId}/feedback` (technical feedback) |
| POST | `/kb/{id}/agui/chat` |
| POST | `/kb/{id}/chat/attachment` |
| POST | `/kb/{id}/chat/attachments` |

- With `chat_async_turns_enabled` on, `POST /kb/{id}/chat?stream=true` admits a
  send or regenerate and attaches to its SSE stream. An optional quoted
  `Idempotency-Key` lets the user retry the same turn. The POST returns
  `X-Chat-Id` and `X-Chat-Turn-Id` and sends an unnumbered `admitted` event
  before reading from the replay buffer. The initial status is `running`. A send over the
  user's concurrency limit is queued (`queued: true`) and starts when a slot frees. A busy
  chat returns 409 `chat_turn_busy` with `runningTurnId`. A full queue returns 429
  `chat_turn_limit`. Both refusals precede message and usage writes.
- `GET /chats/{id}/messages` includes `turnStatus` and optional `turnReason`
  on AI messages from async turns. Stopped and failed replies retain their
  saved partial content. The chat owner can still read KB chat history after
  losing KB view access, with topic citations removed.
- `GET /chats/{id}/turns` lists turn snapshots newest first. Optional `turnId` selects one snapshot.
- `GET /chats/{id}/turns/{turnId}/stream` replays SSE frames after `Last-Event-ID` or `after`, then tails the turn.
- `POST /chats/{id}/turns/{turnId}/cancel` records an idempotent request to stop a turn.

  These routes require chat ownership and current KB view access on KB chats.
  Attach also rechecks the authenticated session and KB access during streaming. Stored preview roles cap the
  view, including citation access. See the [async chat turn contract](docs/api-contracts/async-chat-turns.md).

- `GET /kb/{id}/chats` lists the caller's chats in the KB, newest first. A chat made by branching carries `branchedFromChatId` (the chat it was copied from, which may have been deleted since). A chat whose messages fork inside it — two messages under one parent, as edits, regenerations and forks made before branching opened a new chat left them; prompt-enhancement rows do not count — carries `hasBranches: true`. A chat started in a role (`roleId` on `POST /kb/{id}/chat`, see "Behavior: roles and rules") carries `roleId`. A chat started in a preview (`X-KB-Preview-Role`, § "Previewing a KB as another role") carries `previewRole` (`view` | `edit`): its later turns and every read of its messages (`GET /chats/{id}/messages`) are served as that role, with or without the header, capped at the caller's current role; a turn previewing another role, or a preview turn in an ordinary chat, is `409 {"error": "chat was not started in this preview"}`. Branches keep `previewRole`; the agent chat does not continue such a chat. These keys are omitted when they do not apply.
- `GET /chats` (authenticated) lists the caller's chats across every topic they can still open, newest activity first: every chat the caller keeps at hand (pinned or filed in a section; at most 500), and of the others the 200 most recently active. Each row is a row of `GET /kb/{id}/chats` plus the topic it belongs to: `kbName`, `kbVisibility` (`private` or `public`) and `kbRole`, the caller's effective role on the topic (`view`, `edit`, `admin`, `owner`), and `chatReadOnly: true` on a chat that lies on a staged topic the caller joined themselves (it can be read and deleted, not continued or renamed; omitted otherwise). A chat in a topic the caller can no longer open (membership removed, topic unpublished) is not listed, and neither are library chats (`GET /library/chats`). With the global agent gate on it also lists independent agent chats without a topic, with empty KB fields. The web UI's sidebar history reads it.
  - Pass `limit` (integer 1–200) to request a page. The response is `{"chats":[],"kept":[],"nextCursor":null}`. `chats` contains up to `limit` plain history rows. The first page includes up to 500 unfiltered kept rows, newest activity first. Later pages omit `kept`. All rows use the same fields as the bare array.
  - `sort=activity` (default) orders by `updatedAt`, and `sort=created` orders by `createdAt`. Both sort descending and break ties by descending chat ID. Send the opaque `nextCursor` as `cursor` with the same sort and filters to continue. A null cursor marks the last page. With `sort=activity` the key moves: a chat that gets activity after its page was read jumps above the cursor and no later page returns it, so refetch the first page when activity changes (or page by `sort=created`, whose key is fixed).
  - Combine `kbId` (topic UUID), `section` (`my-topics`, `shared-topics`, or `discover`), and `since` (inclusive RFC 3339 lower bound on `updatedAt` in either sort). Private topics are in `my-topics` for an owner and `shared-topics` otherwise. Public topics the caller is a member of (joined or granted a role) are in `shared-topics`, and other visible public topics are in `discover`.
  - Invalid paging parameters or a cursor issued for a different sort return `400`. Without `limit`, the endpoint returns the original bare array. Both response forms use `Cache-Control: no-cache`.
- Topic, shared and library chat history rows include `turn` (the latest turn's `id`, `status`, nullable `reason` and `revision`, or null), `manualUnread`, its `manualUnreadRevision`, `unread` (the manual flag is set or the latest completed revision is newer than the owner's read revision), and the per-chat `seq`.
- `POST /chats/{id}/unread` (authenticated, owner) takes no body and sets the manual unread flag. `POST /chats/{id}/read` advances the acknowledged completion revision across devices. Automatic receipts send `{"revision":2,"manual_unread_revision":0}` using the observed `manualUnreadRevision` to clear the manual flag only if it still matches. An explicit menu action omits `manual_unread_revision` to clear the flag unconditionally. Use `revision: 0` to clear the flag without acknowledging a completion. Both actions return 204 with the resulting `X-Chat-Manual-Unread-Revision` header and leave the chat's activity order intact. Committed changes use `chat.turn` on `GET /notifications/stream`, including for chats with `"turn":null`. See [Turn state in the history](docs/api-contracts/async-chat-turns.md#turn-state-in-the-history).
- `PUT /chats/{id}/pin` (authenticated, owner) keeps a chat at hand in the caller's history: in the built-in "Angepinnt", or with the optional body `{"sectionId"}` in one of the caller's own sections (`/chat-sections`); a chat kept already moves there. `DELETE /chats/{id}/pin` lets it go back to the plain history. Both answer `204` and are idempotent, and neither changes `updatedAt`. Keeping a kept chat leaves its first `pinnedAt`; it keeps its place in the order below only while it stays in the same section. The chat lists (`GET /chats`, `GET /kb/{id}/chats`) carry `pinnedAt` on a kept chat, and `sectionId` when it is in a section; both are omitted otherwise. `400` for a malformed `sectionId`; `404` when the chat or the section is not the caller's, does not exist, or the chat id is malformed.
- `PUT /chats/pin-order` (authenticated) with `{"chatIds": [...], "sectionId"}` saves the caller's own order of the chats of one section, front to back (the web UI sends it after a drag); without `sectionId` it is the order of "Angepinnt". The body is that section's whole order: a chat of it that is left out loses its place, and ids that are not the caller's chats in that section are ignored. The chat lists then carry `pinPosition` (1 = first) on those chats. A kept chat without `pinPosition` — added since the last save — sorts before the ordered ones, newest first. `204`; `400` for more than 500 ids or a malformed id.
- `GET /chat-sections` (authenticated) lists the caller's own sections of the chat history in their order: `id`, `name`, `createdAt`. `POST /chat-sections` with `{"name"}` creates one (`201` with the section; `409` at 50 sections), `PATCH /chat-sections/{id}` with `{"name"}` renames it and `DELETE /chat-sections/{id}` removes it (`204` each); the chats of a deleted section go back to the plain history. `PUT /chat-sections/order` with `{"sectionIds": [...]}` saves the caller's own order of their sections, front to back (`204`; `400` for more than 50 ids or a malformed one): a section left out loses its place, ids that are not the caller's sections are ignored, and a section without a place — added since the last save — is listed after the ordered ones, oldest first. A name is one line of 1 to 60 characters (`400` otherwise). `404` when the section is not the caller's, does not exist, or the id is malformed.
- `GET /chats/{id}` (authenticated, owner) returns one of the caller's chats as a row of the chat list, without `hasBranches`: `id`, `kbId` (`""` for a library chat), `title`, `type`, timestamps, `branchedFromChatId` when set. It lets a link name a chat by its id alone (the web UI's `/c/<chat>` URLs). `404` when the chat is not the caller's, does not exist, or the id is malformed.
- `POST /chats/{id}/branch` (authenticated, owner) with `{"messageId"}` copies the conversation from its first message down to that message — the path only, not sibling versions — into a new chat of the caller in the same KB, and answers `201` with the new chat (`branchedFromChatId` = `{id}`) plus `copiedMessageId`, the copy of `messageId`. Without `messageId` the branch is empty (no `copiedMessageId`). The web UI branches for every way of taking a conversation elsewhere: "Verzweigen" at an answer; "Antwort neu generieren" at its question, then answers the copied question with `regenerateOfMessageId`; (a failed answer is retried in its own chat instead, "Erneut versuchen": `regenerateOfMessageId` names the failed answer, which an async turn replaces once it is admitted; `409 message_anchor_changed` when it is no longer the last one); editing a question at the turn before it (empty for the first question), then sends the edit under `copiedMessageId`. Feedback is not copied; chat attachments are re-linked. A branch of an independent agent chat also gets a copy of the agent's workspace files; `workspaceOmitted: true` in the answer means they did not fit the user's workspace quota and the branch starts without them. `400` for a malformed `messageId`, `404` when the chat is not the caller's, is not an ordinary KB chat or an independent agent chat (library chats, research sessions and a topic's AG-UI agent chats cannot be branched: their state is more than the message chain), or the message is not in it. The branch is a new chat in the parent's KB, so the caller must still be allowed to chat there (the rule of `kbUseChain`): `403 {code: "kb_join_required"}` when the caller has no membership of a published public topic (after leaving it; system admins too), `403 {code: "kb_not_published_readonly"}` for a self-joined reader of a staged topic, `403` without a role on the KB; a chat started in a preview needs a role that may still preview. An independent agent chat only reads its topic, so it needs read access and no membership.
- `GET /agents` (authenticated) lists available agents as `[{id,name,description}]`, or `[]` when global `agent_chat_enabled` is off (default).
- `GET /agents/{agentId}/chats` (authenticated) lists the caller's threads for that agent, newest first. KB-bound threads require current KB view access, including for direct transcript, snapshot and replay reads. With the global gate on, an unavailable agent still returns readable owner history. Unknown agents and the global gate off return 404.
- With `agent_chat_enabled` on, independent agent rows in `GET /chats/{id}`, `GET /chats` (paged and unpaged), topic and agent history include `agentId`, `agentName`, `canSend` and, when false, `sendDisabledReason` (`agent_unavailable` or `step_limit_reached`). With the global gate off, ordinary chat detail and transcript keep their existing owner and topic access rules. [History wire contract](docs/api-contracts/agent-chat.md#historical-chats-and-current-send-access).
- `GET /admin/agents` (system admin) lists effective agent settings, code defaults, model, and per tool its level and whether it can run (`tool_status`). `PUT /admin/agents/{agentId}` replaces `{name, description, max_steps, availability}`, optionally the tool levels (`tools`: `allow` | `ask_chat` | `ask` | `block`) and web options (`web`), and returns the saved values. Public discovery and admission apply availability at request time. Contract: `docs/api-contracts/agent-chat.md#agent-tools-and-approval-levels`.
- `GET, POST /admin/agent-plugins`, `GET, PUT, DELETE /admin/agent-plugins/{id}`, `POST /admin/agent-plugins/{id}/sync` and `POST /admin/agent-plugins/{id}/activate` manage Git credentials, sync schedules, automatic activation, connector settings and immutable snapshots (system admins). The public push webhook enqueues a sync using its per-plugin secret. [Payloads and webhook setup](docs/api-contracts/agent-plugins.md#credentials-and-automatic-sync)
- `POST /admin/agent-plugins/upload` creates a plugin from an uploaded zip (one skill or a plugin tree, multipart field `file`, optional `name`, at most 8 MiB); `POST /admin/agent-plugins/{id}/upload` adds a draft revision to an uploaded plugin. No source allowlist; system admins, 10 uploads per minute per admin. [Uploaded plugins](docs/api-contracts/agent-plugins.md#uploaded-plugins)
- `GET, PUT /agents/{agentId}/plugins` list available plugins and set the signed-in user's switch. See the [plugin API and repository format](docs/api-contracts/agent-plugins.md).
- `GET /agents/{agentId}/skills` lists the skills a `/command` at the start of the caller's next message loads, for the composer's skill picker: `[{command,name,description,plugin_id,plugin_name,platform}]`. [Skill commands](docs/api-contracts/agent-plugins.md#skill-commands)
- `GET /chats/{id}/agent-events?limit=50&cursor=…` (system admin, owned readable agent chat) returns ordered protocol events, step counts by agent and an opaque next cursor. Both admin surfaces require global `agent_chat_enabled`. See the [admin agent contract](docs/api-contracts/agent-chat.md#admin-agenten-settings).
- `GET /chats/{id}/messages` includes completed `toolApprovals` on their original independent-agent question. Each entry has `runId`, `toolCallId`, `tool`, `approved`, `scope`, `automatic` and, for manual decisions, `interruptId`. The owner can recover the latest 256 decisions across devices. [Wire examples](docs/api-contracts/agent-chat.md#completed-tool-approvals-in-the-transcript).
- `POST /agents/{agentId}/agui/chat` (authenticated, 20 requests/minute per user, category `agent_chat`) sends or resumes an AG-UI turn. Generate-class agent actions have a separate `agent_generate` budget of 10 requests/minute per user. Exhausting either returns 429 with `Retry-After`. Use `atlas` for Atlas Agent. All turns use detached admission, replay and cancel. Optional `forwardedProps.kbId` binds one authorized read-only KB on first use. Later sends can omit it. Changing it returns 409. Send owned file UUIDs in `forwardedProps.attachmentIds`. Python calls pause for `tool_approval` and resume with `payload:{approved,scope:"once"|"chat"}`. A question of the agent pauses with `user_question` and carries its card as an A2UI surface in `metadata.a2ui_operations`, and resumes with that surface's action message as `payload` or with `status:"cancelled"`; an answer that does not match it is 400 `invalid_answer`. Outputs arrive in `justrag.files.v1`. A paused thread emits `justrag.step_limit_reached.v1` and refuses new sends with 409 `step_limit_reached`. See the [agent chat contract](docs/api-contracts/agent-chat.md).
- `POST /kb/{id}/agui/chat` (KB view, `chat` rate limit) is the agent chat
  (AG-UI `RunAgentInput`, SSE response). It returns 404 unless
  `chat_agent_chat_enabled` is on for the KB. With `chat_async_turns_enabled`
  on, it admits an agent turn and returns `X-Chat-Id` and `X-Chat-Turn-Id`.
  Use the shared turn routes to replay, recover a snapshot or cancel it.
  Approval resumes create a new turn under the same question with no
  additional usage charge. See the [agent chat contract](docs/api-contracts/agent-chat.md).
- `POST /kb/{id}/chat/attachment` (KB view, `chat` rate limit) uploads a document for in-chat comparison against the KB (parsed in memory, held 24 h, never ingested); `503` unless `chat_compare_enabled`. Refusals carry a `code`: `413 file_too_large` (`limitBytes` = `chat_compare_max_file_bytes`), `415 unsupported_file_type`, `422 file_unreadable` (the parser failed) or `no_text`, `400 invalid_upload`.

**Chat attachments as context.** `POST /kb/{id}/chat/attachments` (KB view, `chat_attachments`
rate limit) uploads one file (multipart field `file`) that the user attaches in the composer. The
file is stored as one of the user's own files — hidden from the library list, owner-only, counted
against the library quota, deduplicated by content — and never indexed. It is parsed and counted
now, so a file the chat cannot use is refused before the message is sent. The token
budget is the default chat model's; nothing about the KB is stored with the file.

| Status | When |
|---|---|
| `201` | `{"id", "name", "mime", "size", "tokens"}`; `id` goes into `attachmentIds` of the send |
| `400` / `413` | Invalid upload (`invalid_upload`, `empty_file`, `file_name_too_long`, `unsupported_file_type` for a blocked extension) / `file_too_large`: the file is over `chat_attachments_max_file_bytes` (default 50 MiB, global-only, 1 MiB–500 MiB), named in `limitBytes` |
| `413` | `{"error": "quota_exceeded", "usedBytes", "quotaBytes", "chatAttachmentBytes"}` — the library quota is full; `chatAttachmentBytes` is the part of `usedBytes` held by chat attachments, which the library list does not show |
| `415` | `unsupported_file_type`: no parser handles the format (audio is not transcribed here) |
| `422` | `file_unreadable`: the format is supported but parsing failed (corrupt file, image without OCR); `no_text`: no extractable text; `parse_timeout`: took too long to read; or `{"error": "too_large_for_context", "code": "too_large_for_context", "tokens", "limit"}`: it alone exceeds the attachment budget |
| `503` | Chat attachments are not wired on this server |

**Attach a file the user already has.** The same route with a JSON body `{"userFileId"}` instead
of the multipart upload attaches one of the caller's own files (a library file, or an earlier
attachment) by id — the web UI sends it when a file is dragged from Dateien into the composer.
No file record and no KB copy are created and nothing is indexed (a first read may fill the
file's parsed-text cache), so it needs no `addSources`; it is available
wherever chat attachments are. It runs the upload's text and budget checks and answers `200` with
the same body as the upload; `id` goes into `attachmentIds`. `400` for a malformed body, `404` when
the id is malformed or not the caller's file; `415` / `422` / `503` as above.

The budget is `chat_attachments_context_share` (default 0.5) of the default chat model's context
window: `ai_models.context_window` (set per model in the admin provider panel), else the window the
provider reports (vLLM `max_model_len` in `GET /models`, a LiteLLM proxy's `GET /model/info`
`max_input_tokens`; looked up once an hour per provider), else
`chat_attachments_fallback_context_window` (default 32 768 tokens). Tokens are counted
with the model's own tokenizer where the provider has vLLM's `/tokenize`, else with the cl100k
estimate.

`POST /kb/{id}/chat` takes `attachmentIds` (strings, at most `chat_attachments_max_per_message`,
default 10): files from the upload above (or any of the caller's own files). They are checked before
a chat is created or usage is recorded:

| Status | When |
|---|---|
| `400` | More ids than allowed; combined with a comparison run (`comparisonModes`); on a regenerate (it keeps its question's attachments) |
| `404` | An id is not a UUID, does not exist, or belongs to another user |
| `415` / `422` | A file cannot be read (same codes as on upload, plus `fileName`: the attachment it is about), or `too_large_for_context`: the new files together exceed the budget |

The files are linked to the user message and stay context for every later turn of the chat. Their
text goes into the conversation's first user turn as `<document>` blocks; the current turn's numbered
source list keeps the KB sources as `[1]…[N]` and adds one entry per document after them, so the
answer can cite a document like a KB source. Each such entry in `sources` carries `userFileId`
(no `fileId`) and its `content` is capped to 600 characters on the wire. The documents come before
the KB sources: when the window is tight, the lowest-ranked KB sources are left out first
(`{"agentTrajectory": {"stage": "attachments", "decision": "attachments_kb_trimmed", …}}`), and a
document is left out only when it does not fit even without them — older documents first, with
`"decision": "attachments_dropped"`. A turn with
documents skips factcheck, the factuality verifier / Self-RAG, the refine gate and RAGAS sampling
(they would judge the answer against KB sources that do not contain the documents); the citation
validator still runs. A reader without the citation right on the KB (`seeCitations`) still sees
their own attachments among the sources, with their `[n]` markers and citation results; only the KB
attribution is removed (§ Citations). `GET /chats/{id}/messages` returns `attachments: [{userFileId,
name, mime, size}]` on user messages that have any, plus `injectionFlag: true` and `injectionDetail`
when the prompt-injection screen flagged the file (once per library file, see the user file library contract). `DELETE /chats/{id}` also deletes the chat's own attachments
that nothing else references; attachments left by a KB or account deletion and uploads never sent
are removed by the worker's `userfiles_orphan_sweep` after 24 h. The file itself downloads through
`GET /library/files/{id}/download`.

**Agent steps on reload.** A streamed turn stores its steps with the AI message (`messages.trajectory`,
migration 0102), and `GET /chats/{id}/messages` returns them as `trajectory` on that message: the
`agentTrajectory` events the stream sent, in stream order, with each stretch of the model's
reasoning as a `{"stage": "reasoning", "text"}` entry where it happened (a run of `reasoning` frames
up to the next step; at most 32,000 characters over the answer — a later stretch is kept as `"…"`
— redacted like the answer; the whole
reasoning stays in `reasoning` too), and last `{"stage": "agent_worked", "duration_ms"}`: how long
the turn took from its start until the answer was stored. `agent_worked` is stored, not streamed;
the live UI counts on its own clock and adds the same step when the answer is saved. Answers stored
before stretches existed carry one `{"stage": "reasoning"}` entry without text where the reasoning
began. `refined_text` is not stored, the refined answer is the message's `content`. The key is
omitted when the turn had no steps: a non-streaming turn, and every answer from before the migration.

The standard path (no orchestrator) streams its search as a step too: `{"stage": "retrieval",
"step": 1, "query", "queries" (decomposed sub-questions), "findings" (hits), "chunks"}`, followed by
`{"stage": "retrieval", "step": 1, "decision": "context_reduced", "dropped"}` when compression or
multi-pass extraction dropped passages. `{"stage": "recency_listing", "findings", "reason"}` (files
listed, window start as an ISO date) marks the recency listing, `{"stage": "decision", "decision":
"insufficient_context"}` the sufficient-context gate's refusal. An answer-time tool call
(`chat_answer_tools_enabled`) is an `agentTrajectory` event before and after its dispatch:
`decision` `agent_tool_call` (`reason` the tool, `query`, `args` the argument preview), then
`agent_tool_call_result` (`findings`) or `agent_tool_call_failed`. It used to be a bare
`{"stage": …}` frame with a `preview` of the result; the result preview is no longer sent. `args`
and a tool call's `query` are removed for a reader without `seeCitations`, like `chunks`.

`POST /kb/{id}/chat` takes an optional boolean `webSearch` (per-turn web search):

- absent — unchanged behaviour (the answer LLM gets the tools `chat_answer_tools_enabled` gives it);
- `true` — the answer LLM gets the `web_search` tool for this turn; requires `?stream=true`;
- `false` — `web_search` is kept out of this turn, even when `chat_answer_tools_enabled` is on.

A request with `webSearch: true` is refused with **422 Unprocessable Entity** — before a chat is created
or usage is recorded — when web search is not available on the server (admin gate
`chat_web_search_enabled`, `web_search_enabled` or the Google credentials), or when the request is not
streaming. The error message is generic; the reason is in the server log. When the admin's per-route tool allowlist removes `web_search` for the
turn's route, the turn is answered without it and the stream carries the trajectory event
`{"agentTrajectory":{"stage":"web_search","decision":"skipped","reason":"web search is not available for this turn"}}`;
the specific cause is only in the server log.

**`PATCH /chats/{id}`** renames a chat. Authenticated; only the chat's owner
may rename it. Body `{"title": "…"}` (at most 4 KiB); every whitespace run in the title,
line breaks included, collapses to one space, other control characters are
refused, and the result must be 1–200 characters (counted as Unicode
characters, not bytes). Renaming does not change
`updatedAt`, so the chat keeps its place in the history list.

| Status | When |
|---|---|
| `204` | Renamed (no body) |
| `400` | Invalid or oversize JSON, empty title, a control character, or title over 200 characters |
| `401` | Not authenticated |
| `403` | `{"code":"kb_not_published_readonly"}`: the chat lies on a staged topic the caller joined themselves, so it is read-only, title included. Deleting it (`DELETE /chats/{id}`) stays allowed |
| `404` | `{id}` is not a UUID, the chat does not exist, or it belongs to another user |

**`GET /chat/rag-system-prompt?lang=de|en`** returns the fixed answer
instructions that the default answer path appends after a KB's own system
prompt, so the system-prompt panel can show what a KB prompt is combined with:
`{"language": "de", "prompt": "…"}`. Authenticated, read-only, no KB scope.
`lang` selects the language; a missing or unsupported value falls back to `de`,
as for `POST /kb/{id}/chat`. It is not the complete prompt of a turn: per turn
the default path adds the current-date line, low-confidence/abstain notices,
enumeration/recency/conflict addenda and the retrieved context; memory blocks
and tabular guidance are added to the KB prompt when those features are on;
and the corpus-table path and the document-comparison summary
use their own instructions instead. Answers `200`, or `401` when not
authenticated.

**`POST /kb/{id}/description/generate`** (`{"language": "de"|"en", "title": "…"}`)
writes a description draft for the topic's title block: `{"description": "…"}`.
One or two sentences (the prompt asks for at most 180 characters; the second begins
„Beantwortet Fragen zu …"), generated by the fast-tier model from the title —
`title` as the editor shows it, saved or not (whitespace folded, at most 200
characters, else `400`); empty or missing = the KB's saved name — and one
excerpt each of its 12 newest `completed`/`partial` documents
(injection-flagged files excluded); a single line without links; a
text over 260 characters is cut after its last whole sentence that fits. Nothing is stored:
the start page editor puts the text into the description field, and saving the
assistant settings keeps it as the KB's own description. Every call generates
anew. Requires `admin` on the KB and counts against the `generate` rate limit.
`409` when the KB has no eligible documents, `503` without a configured model,
`502` when the generation failed or produced nothing usable.

**`GET /kb/{id}/starter-questions?lang=de|en&roleId=`** suggests up to 6 questions to
open an empty chat with: `{"questions": ["…"]}`. Requires `view` on the KB and
counts against its own `starter_questions` rate limit (30 / min per client IP,
not shared with `generate`). The questions are generated afresh on every call
by the fast-tier model (`model_tier_fast`, else the default chat model) at a
sampling temperature, so every empty chat gets other ones. Input: the KB name,
the role the chat starts in (`roleId`; omitted, unknown or removed = the KB's
active role: its name, description and role prompt) and one excerpt per
document — the document's top-level RAPTOR summary where one exists, else its
first chunk — for 12 documents picked at random from the 40 newest with status
`completed` or `partial`; files flagged by the ingest-time injection screen are
never used. Each served question is a single line of at most 120 characters,
without links, and the list carries no duplicates. Nothing is cached but a
failed generation (per KB, language, model, role and document set, for a
minute, per server process). `lang` falls back to `de` like the other chat
routes.

| Status | When |
|---|---|
| `200` | Questions, or `[]` when the KB has no eligible documents, no model is configured, or generation failed or produced no valid question |
| `401` / `403` / `404` | Not authenticated / no `view` role / KB not found |
| `429` | `starter_questions` rate limit exceeded |
| `500` | The KB's documents could not be read |

### Generated content

| Method | Path | Status |
|---|---|---|
| GET | `/kb/{id}/generated-content` | available |
| POST | `/kb/{id}/generate/cards` | available |
| POST | `/kb/{id}/generate/presentation` | available |
| POST | `/kb/{id}/generate/podcast` | available |
| GET | `/kb/{id}/generate/podcast/status/{jobId}` | available |
| POST | `/kb/{id}/generate/chart` | available |
| POST | `/kb/{id}/generate/abstract` | available |
| POST | `/kb/{id}/generate/quiz` | available |
| POST | `/kb/{id}/generate/briefing_doc` | available |
| POST | `/kb/{id}/generate/faq` | available |
| POST | `/kb/{id}/generate/study_guide` | available |
| POST | `/kb/{id}/generate/timeline` | available |
| PATCH | `/generated-content/{id}` | available |
| DELETE | `/generated-content/{id}` | available |
| GET | `/generated-content/{id}/download` | available |
| GET | `/generated-content/{id}/stream` | available |
| POST | `/describe-image` | `503` unless `describe_image_enabled` and `describe_image_model` are set |

All `generate/*` routes need KB view and use the `generate` rate limit. `briefing_doc`, `faq`, `study_guide` and `timeline` are the Markdown study artifacts (one generic handler, `contentgen.TextArtifacts`).

### Research and export

| Method | Path |
|---|---|
| POST | `/enhance` |
| POST | `/kb/{id}/web-research` |
| GET | `/kb/{id}/research-runs` |
| GET | `/research/{runId}/status` |
| GET | `/research/{runId}/events` |
| POST | `/research/{runId}/abort` |
| GET | `/library/files/{id}/docx` |
| POST | `/kb/{id}/export/docx` |
| POST | `/kb/{id}/export/bibtex` |
| POST | `/research/{sessionId}/bibtex` |

Web research (migration 0133) is a job of its own whose report ends as a
**library source**: a library file of the runner with `origin: "research"`
and a copy in the topic it was started from, indexed and citable like a
text source (that library source is cited like any other source of the
topic). The run goes on without the browser; only the cancel button stops
it.

- `POST /kb/{id}/web-research` `{topic, maxSteps?, language?, replacesFileId?}`
  (gated like adding a source: KB edit with `addSources`; not in a role
  preview; `research` rate limit) answers `202` with the run
  `{id, kbId, goal, mode: "web", language, status: "running", createdAt, replacesFileId?}`
  and queues it. `403` while `web_search_enabled` is off, `400` for an
  empty topic or one over 2000 characters (counted in runes), `404` when
  `replacesFileId` is not a research report in the caller's library, `429
  {"code": "research_busy"}` while the caller has 3 runs working (in any
  topic), `413 {"code": "quota_exceeded"}` (the library upload's body) when
  the caller's library is full. The quota is checked only here: a run that
  started stores its report even if the library filled up meanwhile.
  `replacesFileId` runs a report again: the new report records the
  old one as its earlier version (`replacesId`) and, in this topic, its
  copy takes the old copy's place once indexed (the old library file stays).
- `GET /kb/{id}/research-runs` (KB view): `{runs: [Run]}`, the caller's
  runs still working in the topic, with `progress` (the latest progress
  event), so the Sources panel shows them again after a reload.
- `GET /research/{runId}/status` (the runner; a superadmin may read any):
  the run. `status` is `running`, `complete` (with `userFileId`),
  `cancelled` or `failed` (usually with `error`; do not require it). A run
  whose worker died counts as `failed`, without `error`, once its last start
  (`startedAt`, else `createdAt` while it waits in the queue) is longer ago
  than the job timeout (2 h) plus 30 minutes; it then also leaves the
  running list and the cap. Stop polling at any status but `running`.
- `GET /research/{runId}/events` (the runner; a superadmin may open any):
  an SSE stream that opens with
  `{"type":"snapshot","run":Run}` and then relays the worker's progress
  events (`started`, `planning`, `searching`, `synthesizing`, `finding`,
  `complete` with the report, `error`, `cancelled`), then
  `{"type":"saved","userFileId","fileId?"}` once the report is stored
  (`fileId` = the topic copy; absent when the runner may no longer add
  sources there or the topic is at its file limits, then the report is in
  the library only). An `error` frame alone does not end the run: the relay
  also sends one when the worker was silent for 10 minutes; the client asks
  `…/status` once the stream closed. The stream ends
  when the run does; for a run that ended already, after the snapshot; and
  at once when the run cannot be read after subscribing (ask `…/status`).
  Closing it does not stop the run.
- `POST /research/{runId}/abort` (the runner; a superadmin may cancel
  any): the cancel button; `200 {success, status: "cancelled"}`. The run
  ends `cancelled` at once, the worker stops at its next check, and nothing
  is stored, also a report the agent had begun. Once the worker began
  storing the report it is too late: `409 {"code": "research_storing"}`
  (the run completes). A run that ended already answers `200` with its
  status. A worker that shuts down under a run does not cancel it: the job
  is retried.
- `GET /library/files/{id}/docx` (owner): a research report of the caller's
  library as a Word document; `404` for any other file, `413` for a report
  over 4 MiB.
- The runner is told when the report is indexed (`research_completed`; at
  the end of the run when it is kept in the library only or the topic holds
  it already) or
  when the run failed (`research_failed`), see
  [`docs/api-contracts/notifications.md`](docs/api-contracts/notifications.md).

### RSS

| Method | Path |
|---|---|
| POST | `/kb/{id}/rss` |
| GET | `/kb/{id}/rss` |
| PATCH | `/kb/{id}/rss/{feedId}` |
| DELETE | `/kb/{id}/rss/{feedId}` |
| POST | `/kb/{id}/rss/{feedId}/poll` |

`GET` needs KB view and `seeSources`; `POST` (create a feed) needs KB edit and `addSources`; `PATCH`, `DELETE` and `…/poll` need `manageSources` (see Source permissions).

### Web sources

| Method | Path |
|---|---|
| GET | `/kb/{id}/web-sources` |
| PATCH | `/kb/{id}/web-sources/{sourceId}` |
| DELETE | `/kb/{id}/web-sources/{sourceId}` |
| POST | `/kb/{id}/web-sources/{sourceId}/sync` |

A page `add-sources` adds without a crawl (a web search result) is no web source: its text comes from the client and may be edited, so a sync must not replace it. A topic's crawls (`add-sources` with `crawl.startUrl`) and fetched pages (`fetch-url`) are web sources (`web_crawls`, migrations 0123, 0125), managed like an RSS feed. `GET` → `[{id, kbId, kind: crawl|page, url, syncSchedule: manual|daily|weekly, status: active|paused|syncing|error, lastSyncedAt, nextSyncAt, createdAt, pageCount}]`, newest first, only sources that still hold a page; a page's copy names its source in `GET /kb/{id}/files` (`webSourceId`). `PATCH` `{"syncSchedule"?, "status"?: active|paused}` → the source (`400` invalid value; `409 source_syncing` for a `status` while the source syncs, nothing changed; a new schedule or a resume clears `nextSyncAt`, the night window stamps it again). `POST …/sync` → `202` and queues the `web-source-sync` job (one per source at a time; `409 source_paused` while paused); a scheduled source syncs in the night window (`internal/syncsched`, kind `web`). A sync re-fetches each page from its address (a page's own; a crawl's pages from their `Source:` line — a crawl is not crawled again): an unchanged page stays, a changed one becomes a new library file of the page's owner that replaces the old one in this topic like `POST /library/files/{id}/replace` with `deleteOld` (the old copy stays searchable until the new one is indexed; other topics holding the old file keep it). A page whose type changed (Markdown ↔ HTML), that cannot be fetched, or whose address now serves a binary file such as a PDF keeps its copy; a sync where every page failed leaves the source in `error` (it stays on its schedule). `DELETE` → `204`: removes the source's page copies from the topic (their library files stay) and the source. `GET` needs KB view and `seeSources`; `PATCH`, `DELETE` and `…/sync` need `manageSources`.

### Confluence

| Method | Path |
|---|---|
| GET | `/confluence/connections` |
| POST | `/confluence/connections` |
| PUT | `/confluence/connections/{id}` |
| DELETE | `/confluence/connections/{id}` |
| POST | `/confluence/connections/{id}/verify` |
| GET | `/confluence/spaces` |
| GET | `/confluence/spaces/{spaceKey}/pages` |
| GET | `/confluence/spaces/{spaceKey}/pages/all` |
| GET | `/confluence/pages/{pageId}/children` |
| POST | `/kb/{id}/confluence-sources` |
| GET | `/kb/{id}/confluence-sources` |
| PATCH | `/kb/{id}/confluence-sources/{sourceId}` |
| DELETE | `/kb/{id}/confluence-sources/{sourceId}` |
| POST | `/kb/{id}/confluence-sources/{sourceId}/sync` |

`GET /confluence/spaces/{spaceKey}/pages/all` returns every page of a space with its ancestor titles, for the import dialog's client-side search.

A source outlives its connection. `DELETE /confluence/connections/{id}` (and deleting the user) only detaches the connection: the sources keep their pages and files, `connectionId` becomes `null`, and creating a new connection for the same user re-attaches them (clearing a connection error, keeping a paused state; no sync is queued, the next scheduled or manual sync imports only what changed). Every source in `GET /kb/{id}/confluence-sources` carries `issue`: `"connection_missing"` (no connection), `"connection_error"` (the connection is not `active`: token rejected, undecryptable, failed verification) or `null`. A source whose connection is unusable stays on its schedule with `status: "error"` and is never auto-paused for it; every sync checks the token of a flagged connection again and sets the connection back to `active` when it works. A flagged connection that becomes `active` (a sync, verify, a new token) clears the error of its sources, except `scope_inaccessible`. When the token still works but the source's root page or space answers 403/404 (the user lost the right to read it in Confluence), the next sync deletes the source's files and sets `status: "error"`, `errorMessage: "scope_inaccessible"`; if the token itself is rejected the files stay.

A source has a name to show: `title` is `displayName` (the name the user gave it, set with `PATCH` `displayName`; `""` clears it, at most 200 characters), else `rootPageTitle`, else `spaceName` (the space's name in Confluence, sent on create as `spaceName` and refreshed by every sync), else `spaceKey`. A sync also refreshes `rootPageTitle` of a subtree source.

`GET /kb/{id}/confluence-sources` needs KB view and `seeSources`; `POST /kb/{id}/confluence-sources` (create) needs KB edit and `addSources`; `PATCH`, `DELETE` and `…/sync` need `manageSources` (see Source permissions).

### Git repositories

Requires `git_repo_enabled`; HTTPS only, optional access token stored encrypted.

`POST /git-repos` normalises `repoUrl` before storing it: query and fragment are dropped, and a link to a forge web page (GitHub `/pulls`, `/tree/<branch>`, `/blob/…`; GitLab `/-/…`; Gitea `/src/…`) is cut back to the repository. A `/tree/<branch>` or `/src/branch/<branch>` link fills `branch` when the body leaves it empty. A URL without an owner and repository path, or with a user name or password, is a 400. The response carries the stored URL.

`POST /git-repos/lookup` (body `repoUrl`, optional `accessToken`) checks a repository before it is added: it normalises the URL the same way and lists the branches without cloning (`git ls-remote`, through the SSRF-safe transport, 15 s timeout). 200 `{repoUrl, urlBranch, defaultBranch, branches, truncated}` — `branches` has the default branch first, at most 500. A repository that cannot be listed is a 422 with `code` `not_found` (also a private repository without a token), `auth_failed`, `empty` or `unreachable`. Rate-limited to 30 requests per minute per user.

| Method | Path | Access |
|---|---|---|
| GET | `/kb/{id}/git-repos` | KB view + `seeSources` |
| POST | `/kb/{id}/git-repos` | KB edit + `addSources` |
| POST | `/kb/{id}/git-repos/lookup` | KB edit + `addSources` |
| PATCH | `/kb/{id}/git-repos/{sourceId}` | KB edit + `manageSources` |
| DELETE | `/kb/{id}/git-repos/{sourceId}` | KB edit + `manageSources` |
| POST | `/kb/{id}/git-repos/{sourceId}/sync` | KB edit + `manageSources` |

### Knowledge graph

| Method | Path | Access |
|---|---|---|
| GET | `/kb/{id}/graph` | KB view |
| GET | `/kb/{id}/graph/stream` | KB view |
| GET | `/kb/{id}/graph/entity/{entityId}` | KB view |
| POST | `/kb/{id}/canonicalize` | KB admin |
| POST | `/kb/{id}/communities/build` | KB admin |

- `GET /graph/stream` is an SSE stream of live mind-map updates while files are ingested.
- `GET /graph/entity/{entityId}` is one entity's card (type, aliases, degree, sources, neighbours).
- `POST /canonicalize` queues entity deduplication (needs `kg_canonicalization_enabled`); `POST /communities/build` queues community detection and summaries (needs `kg_communities_enabled`).

### Analytics and system health

| Method | Path |
|---|---|
| GET | `/kb/{id}/analytics` |
| GET | `/kb/{id}/analytics/files` |
| GET | `/kb/{id}/analytics/activity` |
| GET | `/kb/{id}/analytics/chats` |
| GET | `/kb/{id}/analytics/generated` |
| GET | `/kb/{id}/analytics/retrieval-quality` |
| GET | `/system-health/live` |
| GET | `/system-health/history` |
| GET | `/system-health/subsystems` |
| POST | `/system-health/ai-check` |

Chat and message totals and activity series use each record’s creation day.
Chat deletion leaves those figures intact. The chat and message series and totals
include the calendar days at both date-range endpoints. Feedback and retrieval
quality still use live rows.

### Admin

| Method | Path |
|---|---|
| GET | `/admin/configs` |
| POST | `/admin/configs` |
| PATCH | `/admin/configs/{id}` |
| DELETE | `/admin/configs/{id}` |
| POST | `/admin/configs/{id}/activate` |
| POST | `/admin/configs/{id}/test` |
| GET | `/admin/configs/{id}/model-info` |
| GET | `/admin/auth-providers` |
| POST | `/admin/auth-providers` |
| PATCH | `/admin/auth-providers/{id}` |
| DELETE | `/admin/auth-providers/{id}` |
| GET | `/admin/users` |
| POST | `/admin/users` |
| PATCH | `/admin/users/{id}` |
| POST | `/admin/users/{id}/password-link` |
| POST | `/admin/users/{id}/password-link/email` |
| GET | `/admin/users/mail-status` |
| POST | `/admin/users/{id}/disable` |
| POST | `/admin/users/{id}/enable` |
| GET | `/admin/announcements` | admin — past announcements (mirrored system notices) and release entries, newest first: `{items: [{id, type, createdAt, data, recipients, read, current}], nextCursor?}`; `?limit=` (default 20, clamped to 1–100), `?before=<cursor>`; `recipients` null for broadcasts from before mig 0110; `read` counts only entries younger than the 90-day retention, `current` = some still exist, `withdrawn` = out of the feeds |
| PATCH | `/admin/announcements/{id}` | admin — body `{title?, text, tone, linkUrl?, linkLabel?}` (the system notice's rules); corrects the announcement in every feed entry in place (no new notification, read state kept); `204`; `400 announcement_invalid`, `409 announcement_not_editable` (a release entry), `404` |
| POST | `/admin/announcements/{id}/withdraw` | admin — takes its entries out of every feed (kept for publishing again); `204`, `404` |
| POST | `/admin/announcements/{id}/publish` | admin — puts a withdrawn one's entries back, unchanged (same ids, read state); `204`, `404` |
| DELETE | `/admin/announcements/{id}` | admin — removes its entries everywhere and hides it from the history; the record stays so the key is not broadcast again; `204`, `404` |
| PATCH | `/admin/users/{id}/role` |
| DELETE | `/admin/users/{id}` |
| GET | `/admin/global-kbs` |
| POST | `/admin/global-kbs` |
| PATCH | `/admin/global-kbs/{id}` |
| DELETE | `/admin/global-kbs/{id}` |
| GET | `/admin/global-kbs/{id}/editors` |
| POST | `/admin/global-kbs/{id}/editors` |
| DELETE | `/admin/global-kbs/{id}/editors/{userId}` |
| GET | `/admin/global-kbs/checkup` |
| GET | `/admin/publication-proposals` |
| GET | `/admin/publication-proposals/count` |
| GET | `/admin/publication-proposals/{pid}` |
| POST | `/admin/publication-proposals/{pid}/claim` |
| POST | `/admin/publication-proposals/{pid}/accept` |
| POST | `/admin/publication-proposals/{pid}/decline` |
| POST | `/admin/publication-proposals/{pid}/reviews` |
| POST | `/admin/publication-proposals/{pid}/reviews/{rid}/remind` |
| GET | `/admin/audit-logs` |
| POST | `/admin/reembed-all` |
| POST | `/admin/agent/template` |
| POST | `/admin/reembed-user-memory` |
| GET | `/admin/kb-overview` |
| DELETE | `/admin/kbs/{id}` |
| PATCH | `/admin/kbs/{id}/owner` |
| POST | `/admin/kb/{id}/publish` |
| POST | `/admin/kb/{id}/unpublish` |
| GET | `/admin/kb/{id}/unpublish-impact` |
| GET | `/admin/kb-categories` |
| POST | `/admin/kb-categories` |
| PATCH | `/admin/kb-categories/{catId}` |
| DELETE | `/admin/kb-categories/{catId}` |
| GET | `/admin/role-templates` |
| POST | `/admin/role-templates` |
| PUT | `/admin/role-templates/order` |
| PUT | `/admin/role-templates/{roleId}` |
| DELETE | `/admin/role-templates/{roleId}` |
| GET | `/admin/agent-plugins` |
| POST | `/admin/agent-plugins` |
| GET | `/admin/agent-plugins/{id}` |
| PUT | `/admin/agent-plugins/{id}` |
| DELETE | `/admin/agent-plugins/{id}` |
| POST | `/webhooks/agent-plugins/{id}` | Authenticated GitLab or GitHub push. |
| POST | `/admin/agent-plugins/{id}/webhook-secret` | Generate or rotate the one-time secret. |
| DELETE | `/admin/agent-plugins/{id}/webhook-secret` | Disable push sync. |
| POST | `/admin/agent-plugins/{id}/sync` |
| POST | `/admin/agent-plugins/{id}/activate` |
| POST | `/admin/agent-plugins/upload` | Multipart zip; creates an uploaded plugin. |
| POST | `/admin/agent-plugins/{id}/upload` | Multipart zip; a new draft revision. |
| GET | `/admin/agents` |
| PUT | `/admin/agents/{agentId}` |
| POST | `/admin/role-templates/role-writer/generate` |
| POST | `/admin/role-templates/role-writer/revise` |
| POST | `/admin/role-templates/role-writer/describe` |
| GET | `/admin/agent-metrics` |
| GET | `/admin/tech-reports` |
| GET | `/admin/tech-reports/count` |
| GET | `/admin/tech-reports/{groupId}` |
| PATCH | `/admin/tech-reports/{groupId}` |
| PUT | `/admin/tech-reports/{groupId}/read` |
| GET | `/admin/tech-reports/{groupId}/reports/{reportId}/snapshot` |
| GET | `/admin/feedback/chunks` |
| GET | `/admin/mcp/status` |
| POST | `/admin/mcp/reload` |

All admin routes need a system role of `admin` or `superadmin`; these are **superadmin only**: `/admin/reembed-all`, `/admin/reembed-user-memory`, `/admin/agent/template`, `DELETE /admin/kbs/{id}` and `PATCH /admin/kbs/{id}/owner`.

- **Login providers** (superadmin). `POST /admin/auth-providers` takes `{type, name, config, isActive}`, `PATCH` the same fields, each optional; secrets come back masked. An LDAP `config` is `{url, bindDN, bindCredentials, searchBase, searchFilter, uniqueIdAttribute?}`: `uniqueIdAttribute` names the entry attribute that identifies a person across the aliases the search filter accepts (empty = the first of `entryUUID`, `objectGUID`, `nsUniqueId`, `ipaUniqueID` the entry carries; a custom one must be admin-controlled, immutable, single-valued and unique, and an entry without it cannot log in); `400` when it is not an attribute name (a descriptor — no numeric OID, no options), and `400 ldap_id_attribute_in_use` when a PATCH changes it while accounts hold ids scoped to the provider. A config is refused (`400`) with a key given twice in any letter case, a letter-case variant of `bindCredentials`, `clientSecret` or `uniqueIdAttribute`, or the other protocol's credential (`clientSecret` on LDAP, `bindCredentials` on OIDC). A PATCH without `type` is checked by the stored row's type. A save encrypts a new secret (`bindCredentials`, `clientSecret`); sending the masked `********` back keeps the stored one (encrypting it if it predates encryption). A PATCH that leaves or makes a provider an active OIDC one (`isActive: true`, or `type: "oidc"` on an active row) while another OIDC provider is active is a `400`; a `type` change needs a `config` for the new protocol, and a secret that is not a string is a `400`.
- **Users.** `GET /admin/users` lists every account as `{id, username, firstName, lastName, email, role, authMethod, createdAt, disabledAt, hasPassword, passwordLink, systemAccount}`; `hasPassword` is `false` for a local account still waiting for its setup link, and `passwordLink` (`{purpose, expiresAt}` or `null`) is its open link, never the token. `systemAccount` marks a local account holding exactly a seed name (`admin`, `ilias-lfassistant`, the row `migrate` upserts): `migrate` sets its password and role, so issuing a link, disabling it, changing its role and deleting it answer `409 system_account`; its names and e-mail stay editable, and `enable` still lifts a disable from before. A setup or reset link issued for it before reads as unknown (`setup_link_invalid`). Admins manage users and api-users; an admin or superadmin account — and creating an admin — is a superadmin's (`403` otherwise). `POST /admin/users` creates a local account `{username, firstName?, lastName?, email?, role}` without a password and answers `201 {user, passwordLink: {token, purpose: "setup", expiresAt}}`; the web app builds the link `/setup-password#token=…` from the token, which is shown only this once (the server keeps its SHA-256). Usernames are 3–50 of `A–Z a–z 0–9 . _ @ -`, starting with a letter or digit, unique in any letter case; the seed accounts' names and names with pending KB invitations (those wait for that directory user) are refused (`username_reserved`). `403` for a role the caller may not assign, `400` for an unknown one. `POST /admin/users/{id}/password-link` makes a new link for a local account (`setup` while it has no password, else `reset`) and spends the open ones; the password changes only when the link is used. Links last 72 hours. Nobody issues a link for their own account (`403`; change your own password through `PATCH /users/{id}` with `currentPassword`). A role change, a password set through `PATCH /users/{id}`, disabling the account, using a link and a new e-mail address each spend every open link of the account. The address counts as new when it differs in more than letter case, whichever way it changes: `PATCH /admin/users/{id}`, `PATCH /users/{id}` or the account's own confirmed change (`POST /user/email/confirm`). A link mailed to a mistyped address therefore dies with the correction. `PATCH /admin/users/{id}/role` runs on the locked account row and ends its sessions in the same transaction. `PATCH /admin/users/{id}` changes `username`, `firstName`, `lastName`, `email` of a local account (`""` clears a name or the email); a new username logs the account out; the seed accounts keep their username (`username_reserved`). `POST /admin/users/{id}/disable` blocks every login (local, LDAP, OIDC) and the account's API keys at once and ends its sessions; nothing it owns is removed, and its open link is spent; `enable` lifts it. Nobody disables their own account. With local login switched off, creating an account and issuing links answer `409 local_auth_disabled` (links for a superadmin still work). Creating, changing, issuing a link, disabling and enabling each write an audit log entry (`user.create`, `user.update`, `user.password_link`, `user.disable`, `user.enable`; using a link writes `user.password_set`; a mailed link writes `user.password_link_mail` with `{purpose, to}`).

  **Links by e-mail.** `GET /admin/users/mail-status` answers `{available}`: whether the server can mail links (SMTP set up through `SMTP_*`, and a public URL for the link, `APP_PUBLIC_URL` or the first `ALLOWED_ORIGINS`). `POST /admin/users` with `"sendEmail": true` also mails the setup link to the new account's `email`. A mail that cannot go out at all is refused before the account exists, and before the other profile checks: `409 email_unavailable`, `400 account_no_email` (no `email` in the body), `400 email_invalid` (not one bare address, or longer than 254 bytes). Once the account exists, a failed delivery never loses it: the answer is still `201` with `user` and `passwordLink`, plus `email: {sent: true, to}` (`to` is the address the mail went to) or `email: {sent: false, code: "email_send_failed"}`; `email` is absent without `sendEmail`. `POST /admin/users/{id}/password-link/email` with `{token}` mails the account's open link — the one the token from the create or `password-link` answer belongs to — to the account's address and answers `200 {to}`, the address it went to. It issues nothing new, so the copy the admin holds stays valid. The checks run in this order: the rules of issuing a link (`403`, `404`, `409 not_local_account` / `system_account` / `account_disabled` / `local_auth_disabled`), `409 email_unavailable`, then the link (`409 password_link_stale`: used, replaced or expired), then the address (`409 account_no_email`, `409 email_invalid`); a failed delivery is `502 email_send_failed` (the link stays open; hand it on by copy). The mail is plain text, German first, then English (users keep their language only in the browser), with the link `<public URL>/setup-password#token=…`, its expiry in the chat's time zone (`chat_date_timezone`, default Europe/Berlin) and the app name (`institution_name` + `system_name`, else `APP_NAME_*`). It goes out inside the request, bounded to 20 seconds, and still goes out when the client disconnects; the token is never logged nor queued. A failure is logged with the delivery stage and the numeric SMTP reply code only, never the reply text (a relay can echo the message, link included); the mailer's error text itself carries no more than that, so no log or job record can hold the reply.
- `GET /admin/configs/{id}/model-info` lists the provider's models (`GET /models`) as `{"models": [{"id", "contextWindow"}]}`, with the context window where the server reports one (vLLM: `max_model_len`); `502` when the provider cannot be reached. The admin saves a window per chat model as `contextWindow` in the `chat_models` entries of `POST`/`PATCH /admin/configs` (0 or absent = unknown, at most 10 000 000).
- **Default model per kind.** Every model entry in the `chat_models`, `reasoning_models`, `embedding_models`, `rerank_models`, `tts_models` and `stt_models` lists of `GET /admin/configs` carries `isDefault`: the provider's default of that kind, the model every KB uses. Each non-empty kind has exactly one (chat and reasoning models are one kind, so the flag shows on the same model in both lists). `POST`/`PATCH /admin/configs` take `isDefault: true` on one entry of a list to make it the default; if several entries are flagged, the first wins. A list sent without a flag keeps the current default when that model is still in the list, otherwise the first model in the list becomes the default — so an admin UI that does not know the flag yet changes nothing by saving. Changing the default embedding model affects every KB without its own embedding model and needs a re-embed (`POST /admin/reembed-all`).
- **Technical reports** (system admin). `GET /admin/tech-reports?status=open|resolved|all&kind=&model=&days=30&offset=0` returns `{groups, models, more}` (50 groups per page). Each group uses the latest report as its preview and includes a count. Reports with the same kind, model and error code join a group for 24 hours after its first report. A new occurrence in that window reopens a resolved group. `GET /admin/tech-reports/count` returns `{count}` for open groups. `GET /admin/tech-reports/{groupId}?cursor=` returns `{group, reports, nextCursor?}`: 50 reports per page, newest first, with topic, role, duration when recorded, and reporter name by consent; `nextCursor` (opaque) fetches the next page. `GET /admin/tech-reports/{groupId}/reports/{reportId}/snapshot` returns a frozen chat copy as the reporter saw it: system admins need no role on the topic, so when the reporter could not see citations the copy has no sources and no `[n]` markers and carries `citationsHidden: true` (a topic copy keeps them, see § Group feedback). `PATCH /admin/tech-reports/{groupId}` sets `{status: new|reviewing|resolved, note?, issueUrl?}` and returns 204. A transition to resolved sends `tech_report_resolved` once to each distinct reporter in the group. One technical report is recorded per answer. Each group carries `readAt` (set while it is read; one state for all system admins, unset by a new report in the group); `PUT …/{groupId}/read` `{read: true|false}` marks it. Setting a group „In Prüfung" (`reviewing`) or „Erledigt" (`resolved`) notifies its reporters (`tech_report_reviewing`, `tech_report_resolved`); back to `new` notifies nobody.
- **Publication proposals** (system admin; see § Group feedback and publication). `GET /admin/publication-proposals?state=open|decided&limit=&cursor=` — `{items: [proposal + checkup: {met, total, ready, rating, failed}], nextCursor?}`, newest first, one page (`limit` 1–100, default 50; `nextCursor` is opaque and fetches the next page). Open rows carry the checkup summary, computed for the page at once; decided rows an empty one. `…/count` — `{open}` for the badge. `GET …/{pid}` — `{proposal (with reviews: [{id, reviewer, requestedBy?, note?, dueAt, recommendation?, comment?, submittedAt?, endedAt?, createdAt}]), checkup}`. `POST …/claim` moves a submitted proposal to `in_review` with the caller as `assignedAdmin` (no-op otherwise). `POST …/accept` publishes the topic in one step — public **and live** (`is_published = true`), the owner becomes a KB admin, a new category is created and linked, open reviews end — then screens its library files and tells the proposer and KB admins (`publication_accepted`). `POST …/decline` `{reason}` (required, ≤ 2000) — `publication_declined` with the reason. `POST …/reviews` `{userIds (1–10), dueDays?, note?}` asks people for an expert review: each without a membership gets a temporary view role (`kb_members.review_id`, `expires_at` = the deadline) until they submit, the deadline (end of that day, Europe/Berlin; default `publication_review_days`) passes or the proposal is decided — it ends at the deadline itself, the hourly sweep only deletes the row; a role the owner grants them meanwhile is permanent and stays; they get `publication_review_requested`. 200 `{requested, alreadyAsked: [userId]}`: someone who already has a review on this proposal (open, submitted or ended) keeps it and is not asked again. `POST …/reviews/{rid}/remind` re-sends `publication_review_due`. Decided or withdrawn: `409 publication_not_open`. Proposal states: `submitted` → `in_review` → `review_requested` → `accepted` \| `declined` \| `withdrawn`. The worker ends overdue reviews hourly and reminds reviewers two days before the deadline.
- `GET /admin/global-kbs/checkup` — `{<kbId>: {met, total, ready, rating, failed}}`, the checkup summary of every public topic, computed for all of them at once (the full checkup with source stats is the detail's).
- `GET /admin/global-kbs` lists the public KBs, each with `fileCount` and `lastIngestedAt` (omitted before the first successful ingest) — the two „Entdecken" card fields the admin list checks for completeness.
- `/admin/role-templates` is „Vorlagen" › Rollen, the template roles of the catalog (`role_templates`; migration 0100 writes the default set — `chat` (the default), `summary` and `it` (Support), both starting with a sent instruction, and `filecheck` — and deletes the earlier `research`, `tutor`, `admin`, `editor`, moving the topics and chats that used them to `chat`; templates an admin created stay). `GET` lists them in display order as `[{id, icon, isDefault, enabled, name: {de, en}, description: {de, en}, prompt: {de, en}, cover: {from, to}, start, rules, usedBy}]` — `usedBy` counts the KBs that use the role as their active role or on a start page card. `POST` (create; the server picks the `id`, `t-` + 8 hex) and `PUT /{roleId}` take the same shape without `id`/`usedBy` and answer with the list. `lang` (`de`, the default, or `en`) names the language the admin wrote in; after the save the server translates that language's texts into the other one in the background (fast-tier model, no KB), and until then — or when the translation fails — the other language keeps its texts, an empty German text taking the English one. `start` is how a chat in the role starts where a KB sets up none of its own (`null` = the input field): `{kind: "input"|"task"|"file", text: {de, en}, send, instruction: {de, en}, suggestions: {questionsOn, questionMode, dynamicCount, fixedQuestions: {de: [], en: []}}}`, checked like a shown start page card in both languages; the catalog (`GET /kb-behavior/catalog`) serves it per role in the asked language, shaped like a start page `roleStarts` entry. `rules` is the rule set a KB answering in the role uses: `{rules: {<catalog rule id>: bool}, customRules: [{id, text: {de, en}, on}]}`, a catalog rule it does not name being off as in a KB's set; `null` = the catalog's default rules (every template until an admin saves its rules); a `PUT` that leaves the field out keeps the stored rules. It is checked like a KB role's set in `lang` (unknown rule ids, at most 20 own rules, each 1–300 characters, ids unique) and its own rules' texts are translated with the other texts. `400` for an unknown `icon` or `lang`, a missing name or prompt in `lang`, a name over 80, a description over 200 or a prompt over 8000 characters, a `cover` colour that is not `#RRGGBB`, a disabled default, or `isDefault: false` on the default (another role takes it instead — setting `isDefault` on one clears it on the previous). An empty English text falls back to the German one. `enabled: false` stops offering the role for new picks; KBs and chats that use it keep it, and the catalog still lists it with `enabled: false`. `DELETE /{roleId}`: `400` for the default, `409` while `usedBy > 0`. `PUT /order` takes `{ids}` naming every role once. A change reaches the other server and worker instances within 30 seconds.
- `GET /admin/kb-overview` is the KB-Übersicht (activity, freshness, sync status, RAGAS, injection flags per KB).
- `POST /admin/kb/{id}/publish` makes a KB public but staged (`is_published = false`); an open publication proposal of the topic is closed in the same transaction as `accepted` (no `decidedBy`) and its expert reviews end with their temporary access; `unpublish` needs a new owner, and removes self-joined memberships still at `view` (the only path that makes a topic private). Chats are kept. `unpublish-impact` returns `{subscribers, candidates}`, where `subscribers` counts those self-joined viewer memberships.
- `GET /admin/feedback/chunks?kb_id=&limit=` lists the most net-negatively rated chunks; `GET /admin/agent-metrics` the orchestrator outcome distributions.
- `POST /admin/mcp/reload` re-reads `mcp_servers` and returns the fresh per-server status.

### Admin evaluation runner

These routes drive the in-app evaluation runner. They are admin-only and are skipped at boot when `eval_ui_enabled` in `site_configs` is set to a falsy value (`false`, `0`, `off`, `no`).

| Method | Path |
|---|---|
| POST | `/admin/eval/runs` |
| GET | `/admin/eval/runs` |
| GET | `/admin/eval/runs/{id}` |
| GET | `/admin/eval/runs/{id}/export` |
| DELETE | `/admin/eval/runs/{id}` |
| POST | `/admin/eval/golden-sets` |
| GET | `/admin/eval/golden-sets` |
| DELETE | `/admin/eval/golden-sets/{id}` |
| GET | `/admin/eval/golden-sets/{id}` |
| PATCH | `/admin/eval/golden-sets/{id}` |
| POST | `/admin/eval/golden-sets/generate` |
| GET | `/admin/eval/golden-sets/jobs` |

`POST /admin/eval/golden-sets/generate` starts an asynchronous draft golden set generated from a KB's corpus; `GET /admin/eval/golden-sets/jobs` reports the jobs.

A run request (`POST /admin/eval/runs`, `POST /kb/{id}/eval/runs`) that carries a non-null `team_id` is refused with `400` (team eval runs were removed); `"team_id": null` counts as omitted. The run lists still carry `team_id` and `team_name` on runs made through a team before then.

### Per-KB evaluation

The KB settings panel's Evals tab. **KB advanced**; skipped at boot together with the routes above when `eval_ui_enabled` is falsy.

| Method | Path |
|---|---|
| GET | `/kb/{id}/eval/golden-sets` |
| POST | `/kb/{id}/eval/golden-sets` |
| POST | `/kb/{id}/eval/golden-sets/generate` |
| GET | `/kb/{id}/eval/golden-sets/jobs` |
| GET | `/kb/{id}/eval/golden-sets/{gsId}` |
| PATCH | `/kb/{id}/eval/golden-sets/{gsId}` |
| DELETE | `/kb/{id}/eval/golden-sets/{gsId}` |
| POST | `/kb/{id}/eval/runs` |
| GET | `/kb/{id}/eval/runs` |
| GET | `/kb/{id}/eval/runs/{runId}` |
| GET | `/kb/{id}/eval/runs/{runId}/export` |
| DELETE | `/kb/{id}/eval/runs/{runId}` |

### Data Explorer

These routes are registered in the Go server for compatibility but currently return `501 Not Implemented`.

| Method | Path |
|---|---|
| GET | `/kb/{id}/data-explorer/schema` |
| POST | `/kb/{id}/data-explorer/query` |
| POST | `/kb/{id}/data-explorer/export` |

## Public API

All routes below are under `/api/v1` and require `Authorization: Bearer <api-key>`.

| Method | Path |
|---|---|
| GET | `/kb` |
| GET | `/kb/{id}/chats` |
| GET | `/kb/{id}/chats/{chatId}/messages` |
| POST | `/kb/{id}/chat` |
| POST | `/kb/{id}/research` |
| POST | `/kb/{id}/mcp` |

Notes:

- `GET /api/v1/kb` lists the key owner’s memberships and all published public KBs, in one deduplicated list ordered by newest creation time, then descending ID. Apply `limit` (default 50, maximum 100) and `offset` to that list. Rows carry the `capabilities` object (`seeSources`, `addSources`, `previewSources`, `downloadSources`, `seeCitations`, `manageSources`) resolved for the API key's owner, the same shape as the web API's KB list. The `api-user` system role adds no KB rights of its own; only the owner's KB roles count.
- Chat, research, chat listing, message listing, and MCP accept implicit public view access: no membership of a published public topic is needed. A self-joined reader of a staged topic (`is_published = false`) keeps the listings but is refused chat, research and MCP with `403 {"code":"kb_not_published_readonly"}` until it is published again, as on the web chat. A file selection (`selectedFileIds` on `POST /kb/{id}/chat`, `fileIds` on `POST /api/v1/kb/{id}/research`) is not gated by the per-KB source permissions: any caller with KB view access may restrict a turn to chosen files.
- `POST /api/v1/kb/{id}/research` supports streaming and non-streaming behavior. It returns the report and stores nothing (no chat, no `sessionId`; before migration 0133 it saved a `research` chat).
- Streaming responses (`POST /kb/{id}/chat` with `stream`, `POST /kb/{id}/research`) may carry SSE comment lines (`: ping`) in silent phases (model reasoning, slow tool calls): a keep-alive per the WHATWG SSE spec, carrying no `data:` payload. Clients that only parse `data:` lines are unaffected.
- `POST /api/v1/kb/{id}/mcp` exposes the KB as an MCP server with the single tool `ask_kb` (KB view); `404` unless `mcp_server_enabled` is on.
- Citations follow the key owner's `seeCitations` on the KB: without it, `POST /kb/{id}/chat`, `GET /kb/{id}/chats/{chatId}/messages` and `ask_kb` return no sources and no `[n]` markers (see the web API's [Citations](#citations)).

## OpenAI-Compatible API

All routes below are under `/openai/v1` and require an API key.

| Method | Path |
|---|---|
| GET | `/models` |
| POST | `/chat/completions` |

Model IDs are exposed as `kb-{uuid}` and map directly to knowledge bases.
`GET /openai/v1/models` lists the KBs the key owner may chat with: their
memberships (not a staged topic they only joined themselves, which is
read-only until it is published again), and for system admins also every
staged public KB. Chat
completions on a published public topic require membership from every caller,
system admins included. Without one they return 403 with an instruction to
join in the web app
(`error.code = "kb_join_required"`); a self-joined reader of a staged topic
gets 403 too until it is published again (`error.code =
"kb_not_published_readonly"`). Other errors carry `error.code =
"invalid_request"`.

### Source attribution

`POST /chat/completions` returns the retrieved chunks that produced the answer,
in two complementary forms. Both are additive to the standard OpenAI envelope —
clients that ignore them are unaffected.

**`message.annotations[]`** — inline citations, following OpenAI's annotation
shape. One entry per `[n]` marker occurrence in the answer; a multi-cite marker
(`[1, 2]`) yields one entry per referenced source, all sharing the marker's
offset.

```json
{
  "type": "file_citation",
  "file_citation": { "file_id": "…", "filename": "handbuch.pdf", "index": 16 }
}
```

`index` is a **character** offset into `message.content` (not bytes), matching
OpenAI's definition — relevant because answers are frequently German.

**`message.context.citations[]`** — the retrieved chunk bodies, following the
Azure OpenAI "On Your Data" shape so OpenWebUI-family clients recognise them
without bespoke handling:

```json
{
  "content": "…chunk text…",
  "title": "handbuch.pdf",
  "filepath": "handbuch.pdf",
  "file_id": "…",
  "chunk_id": "…",
  "score": 0.91,
  "pages": [3]
}
```

Both keys are **omitted entirely** when retrieval returned nothing or the
answer cites nothing — they are never emitted as empty arrays, so clients can
branch on presence.

**Streaming.** Retrieval completes before the first token, so the sources ride
the opening chunk and the annotations ride the closing one:

| Chunk | Carries |
|---|---|
| first (`delta.role = "assistant"`) | `delta.context.citations[]` |
| last (`finish_reason = "stop"`) | `delta.annotations[]` |

This lets a client render source cards while the answer is still streaming;
annotation offsets only exist once the full text is assembled.

The stream may also carry SSE comment lines (`: ping`) in silent phases (the
model reasoning before the first token): a keep-alive per the WHATWG SSE spec,
carrying no `data:` payload. Clients that only parse `data:` lines — the
OpenAI SDKs included — are unaffected.

**Caveat.** This endpoint does not run the citation validator (that is a
post-response task on the in-app chat path), so annotations reflect what the
model claimed, not what was verified. Markers referencing a source that was
never retrieved are dropped rather than emitted as dangling annotations.

**Citation visibility.** When the key owner lacks `seeCitations` on the KB
(the per-KB source permissions, see [Citations](#citations)), both keys are
omitted and the `[n]` markers are removed from the content, in both modes.

## Open WebUI-Compatible API (ILIAS LfAssistant)

All routes below are under `/owui` and require an API key. They exist only for
the ILIAS LfAssistant plugin's "Open WebUI RAG" mode and mirror the subset of
Open WebUI's API that plugin calls. While `owui_compat_enabled` is off, every
route answers `404 {"detail"}` for an authenticated key (a missing or invalid
key still gets the API-key middleware's `401 {"error"}`).

| Method | Path | Notes |
|---|---|---|
| POST | `/api/chat/completions` | RAG answer over the collection(s) in `files`; streams Open WebUI's `sources` frame first; silent phases carry `: ping` comment lines (see the contract) |
| GET | `/api/models` | The one advertised model, `justrag`; the request's `model` is ignored |
| POST | `/api/v1/files/` | Stores the upload in the key's service-user file library — **no indexing** |
| GET | `/api/v1/files/` | Lists the key's uploads |
| GET | `/api/v1/files/{id}` | Status; `completed` once stored (unknown id → 200 `failed`) |
| DELETE | `/api/v1/files/{id}` | Drops the upload id and the KB copies only it reaches; the library file goes with the last upload id sharing its bytes |
| GET | `/api/v1/files/{id}/data/content` | Always `{"id", "content": ""}` (only the plugin's debug modal calls it) |
| POST | `/api/v1/knowledge/create` | Creates a collection = a private KB owned by the service user |
| POST | `/api/v1/knowledge/{id}/file/add` | Starts **indexing** the upload in that KB (parse, chunk, embed, KG — or an index copy), in the background |
| POST | `/api/v1/knowledge/{id}/file/remove` | Removes the file and its index from that KB |
| DELETE | `/api/v1/knowledge/{id}/delete` | Deletes the collection's KB |

Indexing happens only on `file/add`, per KB: an upload that is never added to a
collection costs storage but no model calls, and each collection's knowledge
graph contains only its own documents. A file added to a second collection
reuses the first collection's index through the library's copy mode.

Because the plugin throws on any status ≥ 400, several error cases answer 2xx
by design. Full request/response shapes, every deviation from Open WebUI and the
cut-over procedure: [`docs/api-contracts/owui-compat.md`](docs/api-contracts/owui-compat.md)
and the "ILIAS LfAssistant (Open WebUI RAG mode)" recipe in
[`docs/feature-recipes.md`](docs/feature-recipes.md).

## Rate Limiting

The Go server applies per-category Redis-backed rate limits:

| Category | Limit | Endpoints |
|---|---|---|
| login | 5 / 15 min, failures only | `POST /api/auth/login`, `PATCH /api/users/{id}` (wrong `currentPassword`), `POST /api/auth/password-setup*` (unknown link) |
| chat | 20 / min | `POST /api/kb/{id}/chat` |
| research | 5 / min | `POST /api/kb/{id}/web-research` |
| generate | 10 / min | `POST /api/kb/{id}/generate/*`, `POST /api/kb/{id}/behavior/role-writer/*`, `POST /api/kb/{id}/description/generate` |
| starter_questions | 30 / min | `GET /api/kb/{id}/starter-questions` |
| api | 100 / min | `/api/v1/*`, `/openai/v1/*` |
| search | 60 / min **per user** | `GET /api/search` |
| chat_attachments | 60 / min **per user** | `POST /api/kb/{id}/chat/attachments` |
| translator | 60 / min **per user** | `POST /api/translator/{translate,rephrase,detect,suggest}` |
| invite | 30 / min | `GET`/`POST /api/invites/{token}[/redeem]`, `GET`/`POST /api/glossary-invites/{token}[/redeem]` |
| owui_chat | 600 / min **per API key** | `POST /owui/api/chat/completions` |
| owui_data | 300 / min **per API key** | every other `/owui/*` route |

Limits are counted per client IP, except `search`, `chat_attachments` and `translator`, which run after
authentication and are counted per user, and the two `owui_*` categories, which
are counted per API key because one ILIAS server carries every student.
