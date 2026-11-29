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
| `kb_updated` | topics | `kbTitle`, `count` (new or changed documents) | yes, one unread entry per topic |
| `source_updated` | topics | `kbTitle`, `sourceName`, `sourceType` (`rss` \| `crawl` \| `confluence` \| `git`), `count` | yes, one unread entry per topic |
| `kb_shared` | shares | `kbTitle`, `role` (`view` \| `edit` \| `admin`) | no |
| `chat_shared` | shares | `chatTitle` | no (no producer yet: chat sharing ships later) |
| `ingest_completed` | processing | `kbTitle`, `count`, `fileName` (only while `count` = 1) | yes, one unread entry per topic |
| `ingest_failed` | processing | `kbTitle`, `fileName`, `reason` (server error text, may be absent) | no |
| `announcement` | announcements | `title?`, `text`, `tone` (`neutral` \| `info` \| `warning` \| `error`), `linkUrl?`, `linkLabel?` | no |
| `release` | announcements | `version` (e.g. `v26.12.1`) | no |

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

### POST /api/notifications/read-all

Body (optional): `{ category?: Category }`. Marks every unread entry (of that category) read.
200: `{ count, announcements }`.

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
- `: ping` comments keep the connection alive (about every 15 s).

The server ends a stream after **30 minutes**; the client reconnects (with a fresh token) and
also after any error, with backoff. After every (re)connect and when the tab becomes visible
again, the client refetches the list it shows: the stream carries no replay, the database is the
only record.

### GET /api/notifications/preferences

200:
```
{
  emailAvailable: boolean,    // false when the server has no SMTP configured or the user has no
                              // e-mail address; the client then hides the "E-Mail" option and
                              // shows a stored "email" as "in_app"
  preferences: { type: NotificationType, delivery: Delivery }[]   // every type, defaults filled in
}
```
Default delivery is `in_app` for every type.

### PUT /api/notifications/preferences

Body: `{ preferences: { type, delivery }[] }` — any subset of types; the others keep their
value. 200: the same body as GET. 400 on an unknown type or delivery.

`off` stops new entries of that type for the user (in-app and e-mail). Existing entries stay.

## E-mail

With `delivery = "email"` and SMTP configured, a new (not coalesced) entry also sends one plain
text e-mail with a link to `/notifications`. Coalesced updates send no further mail.
Server env: `SMTP_HOST`, `SMTP_PORT` (default 587), `SMTP_USERNAME`, `SMTP_PASSWORD`,
`SMTP_FROM`, `SMTP_TLS` (`starttls` default | `tls` | `none`), `APP_PUBLIC_URL` (base of the link;
falls back to the first `ALLOWED_ORIGINS` entry). No `SMTP_HOST` = e-mail off.
