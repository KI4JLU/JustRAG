# Notifications API contract

Backend: `go-backend/internal/notifications` (store, service, SSE hub, e-mail job), producers in
`processor`, `kbmembers`, `siteconfig` (system notice) and the server start (release entry).
The frontend builds against this document.

## Conventions

- All endpoints require authentication (same as the rest of `/api`). Unauthenticated: `401`.
- Every route reads or writes only the caller's own notifications and preferences; another
  user's id and a malformed id both return `404 {"error":"Notification not found"}`.
- JSON keys are camelCase. Optional values are omitted, never `null`.
- The server stores structured data, not display text: the client renders the copy from
  `type` + `data` (German and English live in the web app's translations).
- Notifications older than **90 days** are deleted by the worker's maintenance loop.
- Read state is stored on the server, so it is the same on every device and tab; a change
  on one device reaches the others through the stream below.
- A disabled account (`users.disabled_at`, set in the admin users panel) gets no new entries —
  neither targeted ones nor broadcasts — and no e-mail, also not for an entry written before it
  was disabled. Its existing entries stay. Once re-enabled it gets entries for later events again;
  broadcasts made while it was disabled are not delivered after the fact.

## Shapes

```
Notification = {
  id: string,                 // uuid
  type: NotificationType,
  category: Category,         // derived from type, see table
  createdAt: string,          // RFC 3339; a coalesced entry moves to the time of its last update
  readAt?: string,            // RFC 3339; absent = unread
  kbId?: string,              // topic the entry is about (open "Thema öffnen")
  fileId?: string,            // file the entry is about (ingest_failed: "Datei ersetzen")
  chatId?: string,            // chat_shared: "Chat öffnen"
  actor?: { id: string, name: string },   // who shared; absent for system events
  data: object                // per type, see table; unknown keys must be ignored
}

Category = "topics" | "shares" | "processing" | "announcements"

Delivery = "in_app" | "email" | "off"   // "email" = in-app AND an e-mail
```

| type | category | data | coalesced |
|---|---|---|---|
| `kb_updated` | topics | `kbTitle`, `count` (new or changed documents). Recipients are members of the public topic with effective role `view` or higher who received no uploader or source notification for that file. | yes, one unread entry per topic |
| `source_updated` | topics | `kbTitle`, `sourceName?` (feed title or host, Confluence page, repository host/path), `sourceType` (`rss` \| `crawl` \| `confluence` \| `git`), `count` | yes, one unread entry per topic |
| `kb_shared` | shares | `kbTitle`, `role` (`view` \| `edit` \| `admin`) | no |
| `kb_role_changed` | shares | `kbTitle`, `role` (new: `view` \| `edit` \| `admin` \| `owner`), `previousRole?` | no |
| `kb_removed` | shares | `kbTitle`; no `kbId` (the user can no longer open the topic; no action) | no |
| `chat_shared` | shares | `chatTitle` | no (no producer yet: chat sharing ships later) |
| `ingest_completed` | processing | `kbTitle`, `count`, `fileName?` (only while `count` = 1) | yes, one unread entry per topic |
| `ingest_failed` | processing | `kbTitle`, `fileName?`, `reason?` (server error text) | no |
| `research_completed` | processing | `kbTitle`, `goal`, `fileName?`; `fileId` = the report's copy in the topic | no |
| `research_failed` | processing | `kbTitle?`, `goal` | no |
| `announcement` | announcements | `title?`, `text`, `titleEn?`, `textEn?`, `tone` (`neutral` \| `info` \| `warning` \| `error`), `linkUrl?`, `linkLabel?` | no |
| `release` | announcements | `version` (e.g. `v26.12.1`) | no |
| `feedback_received` | topics | `kbTitle`, `count` (new feedback items: negative topic answer feedback, ratings with a comment); to the topic's owner and KB admins | yes, one unread entry per topic |
| `feedback_resolved` | topics | `kbTitle`, `note?` (what the owner wrote), `action` (`source_updated` \| `rule_added` \| `start_page_changed` \| `no_change` \| `other`); to the person who gave the feedback | no |
| `kb_update_due` | topics | `kbTitle`, `months` (months without a source update). Owners and KB admins receive it, plus system admins for public topics | no |
| `tech_report_received` | processing | `{}`; in-app receipt to the reporter | no |
| `tech_report_reviewing` | processing | `{}`; to each reporter in the group when a system admin sets it „In Prüfung" | no |
| `tech_report_resolved` | processing | `{}`; to each reporter in the group when it is resolved | no |
| `rating_requested` | topics | `kbTitle`; to members who used the topic and have not rated it | no |
| `publication_proposed` | topics | `kbTitle`, `proposalId`; actor = proposer; to every system admin | no |
| `publication_review_requested` | topics | `kbTitle`, `proposalId`, `dueAt` (RFC 3339), `note?`; to the reviewer | no |
| `publication_recommendation` | topics | `kbTitle`, `proposalId`, `recommendation` (`recommend` \| `recommend_with_changes` \| `not_recommend`); actor = reviewer; to every system admin | no |
| `publication_review_due` | topics | `kbTitle`, `proposalId`, `dueAt`; to a reviewer two days before the deadline | no |
| `publication_accepted` | topics | `kbTitle`; to the proposer and the topic's KB admins | no |
| `publication_declined` | topics | `kbTitle`, `reason`; to the proposer and the topic's KB admins | no |

`fileName`, `reason` and `fileId` are left out when the uploader's current role may not see the
topic's sources; render a generic text then ("Eine Datei …"). An uploader who lost access to the
topic gets no entry at all.

`research_completed` goes to the user who ran a web research once its report (a library source,
see [`user-file-library.md`](user-file-library.md)) is indexed in the topic; it replaces the
`ingest_completed` that file would get — only for the first indexing, within a day of the run's
end; a later re-ingest, or a file of origin `research` no run wrote, is an ordinary
`ingest_completed`. A report that is not indexed again — kept in the library
only (no `kbId`, no `kbTitle`), or already in the topic from an earlier run — is reported when the
run ends. `research_failed` goes to them when the run ended without
a report or the report could not be stored. When only the topic copy's indexing fails, the report
is in the library: that is an ordinary `ingest_failed` (with `reason`). A cancelled run reports nothing,
and neither do the reports migration 0133 moved out of old research chats.

`kb_role_changed` is written when someone else raised or lowered the user's role, including an
ownership transfer to them (`role` = `owner`) and a removal from a public topic, which leaves
them viewing (`role` = `view`). `kb_removed` is written when someone else removed the membership
and the user can no longer open the topic; the user's unread entries about that topic are deleted
at the same time. Your own changes (leaving, transferring away) report nothing.

**Coalesced** means: while an entry of that type for that topic is unread, a new event updates
it (`count` grows, `createdAt` moves to now, it stays unread) instead of adding a row. Once it is
read, the next event starts a new entry.

**Announcements** (`announcement`, `release`) never count towards the badge number. They are
counted separately so the client can show the dot when nothing else is unread.

## Endpoints

### GET /api/notifications

Query: `filter` = `all` (default) | `unread`; `category` = one of Category (optional);
`limit` (default 30, clamped 1..100); `before` = the `nextCursor` of the previous page.
Newest first.

200:
```
{
  items: Notification[],
  nextCursor?: string,                // absent on the last page
  counts: {                           // over `filter`, ignoring `category` and paging
    all: number,
    topics: number, shares: number, processing: number, announcements: number
  }
}
```
400 on an unknown `filter` or `category` or a malformed cursor.

### GET /api/notifications/unread-count

200: `{ count: number, announcements: number }`
`count` = unread entries outside the announcements category (the badge number);
`announcements` = unread announcements and release entries (the dot).

### POST /api/notifications/{id}/read · POST /api/notifications/{id}/unread

Marks one entry read or unread. 200: `{ count, announcements }` (the new unread state).
Idempotent. 404 for an unknown or foreign id.
`409 {"code":"notification_superseded"}` on `unread` for a coalesced entry when a newer unread
entry of the same topic already exists (it carries the updates); the entry stays read — show a
short hint and leave it.

### POST /api/notifications/read-all

Body (optional): `{ category?: Category }`. Marks every unread entry (of that category) read.
200: `{ count, announcements }`. A body with an unknown field or more than one JSON value is a
400 (nothing is marked).

### DELETE /api/notifications/{id}

Removes one entry. 204. 404 for an unknown or foreign id.

### GET /api/notifications/stream

Server-Sent Events. Auth with the usual `Authorization: Bearer` header, so the client reads it
with `fetch` (not `EventSource`). Events:

- `event: unread` · `data: { count, announcements }` — sent right after the stream opens and
  after every change to the caller's notifications (a new entry, a coalesced update, read,
  unread, read-all, delete), from any device.
- `event: notification` · `data: Notification` — a new entry or a coalesced update; precedes the
  `unread` event it causes. Used to prepend the entry and announce it politely.
- `event: chat.turn` · `data: { chatId, kbId, seq, turn, unread, manualUnread, manualUnreadRevision }` — the caller's latest
  committed chat history state, including manual read and unread changes. `turn` is
  `null` on chats without turns. `seq` strictly increases as the chat's state advances.
  Ignore events whose `seq` is less than or equal to the last applied sequence for that chat.
  These events leave the notification list, count and email untouched.
  See [Turn state in the history](async-chat-turns.md#turn-state-in-the-history).
- `event: evicted` · `data: {}` — the last event of a stream a newer one replaced (see below).
- `: ping` comments keep the connection alive (about every 15 s).

One user may hold **8 streams per server process**. The 9th ends the user's oldest stream with
`evicted`; that client waits the longest backoff (60 s) before it reconnects, so two clients over
the cap do not keep replacing each other. The web app opens **one stream per browser**: one tab
holds it (Web Locks) and passes its events to the user's other tabs (BroadcastChannel); when
that tab closes, another takes over.

The server ends a stream after **30 minutes** or when the caller's token expires, when the server
shuts down, and when the stream fell behind (too many changes at once); the client reconnects
(with a fresh token) whenever the stream ends, and after any error, with backoff. After every (re)connect and when the tab becomes visible
again, the client refetches the list it shows: the stream carries no replay, the database is the
only record.

### GET /api/notifications/preferences

200:
```
{
  emailAvailable: boolean,    // false when the server has no SMTP configured; the client then hides
                              // the "E-Mail" option and shows a stored "email" as "in_app"
  email?: string,             // the account's address, where mail goes (only when emailAvailable;
                              // absent when the account has none). Changed in the profile.
  preferences: { type: NotificationType, delivery: Delivery }[]   // every type with a setting
                              // (not tech_report_received), defaults filled in
}
```
Default delivery is `in_app` for every type: mail goes to the account address without a
confirmation, so it goes out only for a type the user switched to `email` (and only when the
account has an address). The settings show where mail goes and point to the profile to
change it; they have no address input.

### PUT /api/notifications/preferences

Body: `{ preferences: { type, delivery }[] }` — any subset of types; the others keep their
value. 200: the same body as GET. 400 on an unknown type or delivery, a type listed twice, or
`tech_report_received` (the receipt is always in-app and has no setting).

`off` stops new entries of that type for the user (in-app and e-mail). Existing entries stay.

### The account address: GET / POST /api/user/email, POST /api/user/email/confirm

Notification mail goes to the account's address (`users.email`). One set by the login provider
(LDAP, SSO; synced at every sign-in) or by an admin is trusted as it is. A local account changes
its own address in the profile, and the change takes effect only through a confirmation link sent
to the new address, so a mistyped address never becomes the account's.

- `GET /api/user/email` → `{ userId, available, email, pending?, changeable }`: `userId` = whose address; `available` = the server
  can send mail; `email` = the account's address (`""` when none); `pending` = the address of an
  unused link younger than 24 hours; `changeable` = a local account.
- `POST /api/user/email` with `{ email }` mails the link `<app>/notifications?settings=profile#verifyEmail=<token>`
  (valid 24 hours). 204. `400 email_invalid` (not one bare address), `400 email_unchanged`,
  `403 email_not_changeable` (LDAP/SSO), `409 email_unavailable` (no SMTP),
  `429 verification_too_soon` (within a minute of the last link), `502 email_send_failed`.
  A new link replaces the previous one.
- `POST /api/user/email/confirm` with `{ token }`: the web app calls it when a page opens with
  `#verifyEmail=`, then removes the parameter from the URL. 200: the GET body.
  `400 verification_invalid` for an unknown, used, replaced or expired token. A new address
  (more than a letter-case change) spends the account's open setup and reset links in the same
  statement: one mailed to the old address must not set the password afterwards.
- `PATCH /api/users/{id}` no longer lets a non-admin change their own `email`
  (`403 email_change_needs_confirmation`); an admin's change is trusted, and a new address
  spends the account's open setup and reset links.

The links live in `notification_email_verifications` (migration 0109): `email` is the pending
address, `token_hash` the SHA-256 of the token, cleared once the link is used (or its mail could
not be sent); `sent_at` keeps the one-minute resend cooldown, also after a confirmation;
`verified_at` records the confirmation.

### GET /api/admin/announcements (admin)

The admin's history of what went to everyone: mirrored system notices (`announcement`) and release
entries (`release`), newest first. 200:
```
{
  items: {
    id: string, type: "announcement" | "release", createdAt: string,
    data: object,              // as in the feed: announcement {title?, text, titleEn?, textEn?, tone, linkUrl?, linkLabel?},
                               // release {version}; {} for an old broadcast whose rows were all pruned
    recipients: number | null, // users the fan-out reached (delivery "off" and disabled accounts get no entry);
                               // null for a broadcast from before migration 0110 (not known)
    read: number,              // of those entries, how many are read — only entries younger than 90 days count
    current: boolean,          // some entries still exist (false once retention removed them all)
    withdrawn: boolean         // the admin took it out of the feeds
  }[],
  nextCursor?: string
}
```
`?limit=` (default 20; clamped to 1–100), `?before=<nextCursor>`. 400 on a non-numeric limit or a
malformed cursor. Deleted broadcasts are not listed. The feed and history display the English title and body in the English UI when `textEn` contains non-whitespace text. Otherwise they display the German title and body.

Admin actions on one item (all `204`, `404` for an unknown or deleted id; every open stream then
gets an `unread` event and the clients refetch their lists):
- `PATCH /api/admin/announcements/{id}` with `{ title?, text, titleEn?, textEn?, tone, linkUrl?, linkLabel? }` — corrects
  an announcement in place in every entry (and in the history): no new notification, no e-mail, read
  state kept. Omitting either English field preserves its stored value. Sending `""` clears that field.
  Validated like the system notice (`400 announcement_invalid`); a release entry has no
  text of its own (`409 announcement_not_editable`).
- `POST …/{id}/withdraw` — its entries leave every feed; they are kept as they are
  (`notifications_withdrawn`, same 90-day retention).
- `POST …/{id}/publish` — a withdrawn one's entries return unchanged (same ids, read state).
- `DELETE …/{id}` — its entries are deleted everywhere and the history hides it. The record stays
  (`deleted_at`), so the same key — a release's version — is not broadcast again. The content is kept on the
broadcast record (migration 0110), which retention never deletes.

## E-mail

With `delivery = "email"`, SMTP configured and an account address, a new (not coalesced) entry
also sends one plain text (German) e-mail with a link to `/notifications`. Coalesced updates send
no further mail, and an entry already read in the app before the mail job runs sends none, nor
does one whose recipient was disabled by then (the job checks the account when it runs). Mail is
best effort (sent after the entry is stored; a crash in between loses the mail, not the entry).
Server env: `SMTP_HOST`, `SMTP_PORT` (default 587), `SMTP_USERNAME`, `SMTP_PASSWORD`,
`SMTP_FROM`, `SMTP_TLS` (`starttls` default | `tls` | `none`), `APP_PUBLIC_URL` (base of the link;
falls back to the first `ALLOWED_ORIGINS` entry). No `SMTP_HOST` = e-mail off. The SMTP sender lives
in `internal/mailer`; the admin users panel mails setup and reset links through it too.

A technical report's receipt is in-app only, with no delivery preference; its later updates (`tech_report_reviewing`, `tech_report_resolved`) follow the reporter's per-type delivery, e-mail included. A freshness reminder uses the regular per-type delivery preference.
