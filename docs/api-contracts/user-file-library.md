# User file library API contract (phases 1–4)

Backend: `go-backend/internal/userfiles`, `internal/files/from_library.go`, `internal/cascade`.
The frontend builds against this document. Everything here matches the merged code.

## Conventions

- All endpoints require authentication (same as the rest of `/api`). Unauthenticated: `401 {"error":"Authentication required"}`.
- JSON keys are camelCase. Optional values are omitted, never `null`.
- Every error body is `{"error": "<string>"}`, with structured fields for `quota_exceeded`, `already_in_kb` and `duplicate_content` as described below.
- Library endpoints are **owner-only**: a user only ever sees their own files, a superadmin included. Another owner's id and a malformed id both return `404 {"error":"File not found"}` (never 403).
- 500 errors carry a sanitized message; show a generic failure text.

## Shapes

```
UserFile = {
  id: string,            // uuid
  name: string,          // display name, editable via PATCH (1..255 bytes)
  mime: string,
  size: number,          // bytes
  createdAt: string,     // RFC 3339
  origin: "upload" | "text" | "url" | "crawl" | "research",
                         // where it came from, set at creation (a dedup hit keeps the first, unless an upload or text hits a page the list hides, see "Synced sources"):
                         // upload (also chat attachments, Open WebUI files), a text source,
                         // a fetched (url) or crawled/searched (crawl) web page — stored as
                         // Markdown, so origin, not name or mime, marks it as a web page;
                         // research = a web research report (migration 0133)
  kbs: KBLink[],         // always present, [] when in no KB
  research?: ResearchMeta, // only on a research report: the run that wrote it
  folderId?: string,     // the library folder it sits in; omitted at the top level
  replacesId?: string    // the older library file this one replaces (POST …/replace)
}
KBLink  = { kbId: string, fileId: string, status: string }
ResearchMeta = { runId: string, goal: string, mode: "web" | "kb", language: string,
                 kbId?: string,     // the topic it ran in; omitted once that topic is gone
                 createdAt: string, // when the run started (RFC 3339)
                 urls: string[] }   // the web pages its report cites
Folder  = { id: string, name: string, parentId?: string, createdAt: string }
          // fileId = the KB's indexed copy (files row); status = that copy's ingest
          // status (pending | processing | completed | partial | error).
          // partial = ingested, but some optional stages failed; the file is searchable, treat like completed
KBUsage = { id: string, name: string, visibility: "private"|"public", memberCount: number }
```

Not exposed: owner id, sha256, storage path.

## Library endpoints

### GET /api/library/files

Query: `limit` (default 50, clamped 1..500), `offset` (default 0, negatives ignored). Newest first.

200:
```json
{
  "items": [
    {"id":"7b0c9f64-2b1e-4a39-9d51-0a6a1f0e2c11","name":"report.pdf","mime":"application/pdf","size":482113,
     "createdAt":"2026-10-08T09:12:44Z",
     "kbs":[{"kbId":"3f2a8c10-5d7e-4b1a-8f3c-6e9d2a4b7c01","fileId":"91d4e6a2-0c3b-4f58-a7d1-2b8e5c9f3a10","status":"completed"}]}
  ],
  "total": 1
}
```
`items` is `[]` when empty. `total` is the unpaged count.

Facts recorded when the file is parsed (migration 0121, Atlas#244), each omitted while unknown: `tokens` (cl100k estimate of the parsed text, as the chat budget counts it), `pages` (paginated formats such as PDF only: the highest page number the parser reports, so trailing blank pages may be missing), `summary` (two or three sentences from the start of the document, written by the fast tier — `model_tier_fast` — in the background after a topic ingest parsed the file; never without a fast tier or with a fast model the provider lacks, never on the chat path; a summary skipped while two are already running, or cut off by a worker restart, is written on the next parse). A chat attachment or library chat records `tokens` and `pages` too. A degraded parse records nothing; a file parsed before gets its facts on its next parse (no bulk backfill). Spreadsheets get none. The same fields are on `GET /api/library/files/{id}`.

A file the prompt-injection screen flagged also carries `"injectionFlag": true` and `"injectionDetail": {"rule","position","snippet","screened_at"}` (`snippet` is untrusted document text: show it as data). The screen runs **once per library file** (migration 0120), when the file is first parsed — for a topic, a chat attachment or a library chat, under the `ingest_screening_enabled` switch; spreadsheets are left out, as at topic ingest. A degraded parse, chunk text or a blank text never sets it, and a verdict from an older screen rule set (`rules_version`) counts as none, so the file is screened again on its next read. Every path reads that verdict: a topic copy gets it where the topic screen applies (an external origin, or a public topic) instead of being screened again, and the publish screen reuses it. A flag, never a filter. Both fields are omitted for a clean or not yet screened file; the same fields are on `GET /api/library/files/{id}` and on chat attachments.

### POST /api/library/files

`multipart/form-data`, field `file`. Transport cap 500 MiB. Uploads into the library only (no KB, no indexing).

| Status | Body |
|---|---|
| 201 | `UserFile` (new file) |
| 200 | `UserFile` plus `"deduplicated": true`: this user already holds an ordinary file with identical bytes; the existing file is returned, nothing is stored or charged to quota |
| 400 | `{"error":"Invalid multipart form","code":"invalid_upload"}`, `"File field is required"` (`invalid_upload`), `"File must not be empty"` (`empty_file`), `"File type not allowed"` / `"File type not supported (.ext)"` (`unsupported_file_type`), `"Filename must not exceed 255 bytes"` (`file_name_too_long`) |
| 413 | transport cap: `{"error":"File too large: the upload limit is 500 MiB","code":"file_too_large","limitBytes":524288000}`; spreadsheet gate: `{"error":"Spreadsheet too large (X): the limit is Y (tabular_max_file_bytes)","code":"file_too_large","limitBytes":Y}` |
| 413 | quota: `{"error":"quota_exceeded","code":"quota_exceeded","usedBytes":1048576000,"quotaBytes":1073741824,"chatAttachmentBytes":0}` |

Every refusal carries `code` (API.md § Error codes); a UI maps the code to its own message and never shows `error`.

201 example:
```json
{"id":"7b0c9f64-2b1e-4a39-9d51-0a6a1f0e2c11","name":"report.pdf","mime":"application/pdf","size":482113,"createdAt":"2026-10-08T09:12:44Z","kbs":[]}
```

Ordinary uploads deduplicate against the owner's ordinary file with the same hash. Explicit separate text copies each use their own quota, id and blob. Deleting the ordinary file leaves those copies independent. A later plain upload creates a fresh ordinary file. Different users uploading the same bytes each get their own file. The quota check happens before the hash is known (see "Quota semantics").

### GET /api/library/files/{id}

200 `UserFile`. 404 `{"error":"File not found"}`.

### PATCH /api/library/files/{id}

Body `{"name":"new name.pdf"}`. The name is trimmed. Renames the library entry only (KB copies keep their own names). The file extension cannot change (compared case-insensitively), and the new name must pass the upload filename rules (no dangerous or unsupported extension, at most 255 bytes): the extension decides which parser and size gate a KB copy gets.

200 `UserFile`. 400 `{"error":"invalid name"}` (empty/whitespace-only, longer than 255 bytes, changed or dangerous/unsupported extension, or unparseable body). 404.

### DELETE /api/library/files/{id}

**Removes the file from every KB it was added to** (each KB copy with its chunks, graph and tabular data), then the library entry and the blob. Irreversible.

204 no body. 404 `{"error":"File not found"}`. 500 on partial failure (the library entry is kept so the delete can be retried).

UI: before calling this, fetch `GET .../usage` and confirm with the user, listing the KBs. Deleting a user account deletes their whole library the same way: **KB uploads made after this release are library files of the uploader, so deleting that account removes them from every KB, public KBs included** (uploads from before this release are unaffected). An admin impact preview for this (`GET /api/admin/users/{id}/file-impact`, spec section 6) is **not** part of phase 1; the admin UI cannot show the consequence yet.

### GET /api/library/files/{id}/download

200 with the raw bytes, `Content-Disposition: attachment; filename="..."; filename*=UTF-8''...`, `Content-Type` = the file's mime. 404 `{"error":"File not found"}` (or `"File has no storage path"`). 500 `{"error":"Failed to read file"}`.

### GET /api/library/files/{id}/text

The text the preview shows for a Word, PowerPoint, ODT, EPUB or TeX file: the twin of `GET /api/files/{id}/text` for the owner's own file (the Dateien preview, a chat attachment). Owner-only. It also reads spreadsheets (CSV, XLSX, XLS, ODS), as the markdown the ingest renders (`markdown: true`): a library file outside every topic and a chat attachment have no tabular tables to preview from. A spreadsheet past 5 MiB is `413 file_too_large` (download it). The KB route keeps refusing spreadsheets and answers documents in full.

200 `{"text":"...","markdown":false}`; `"truncated":true` when the text was cut at 1 MiB (a large sheet). 400 for a malformed id, 404 `{"error":"File not found"}` for a missing or foreign id, 415 `{"code":"unsupported_file_type"}` for a format without a text preview, and the same 413 / 422 refusals as the KB route (`file_too_large`, `parse_timeout`, `file_unreadable`).

### GET /api/library/files/{id}/usage

KBs currently holding a copy (impact preview for the delete dialog), then KBs that hold none but whose answers cite a copy a replace removed and open this file as that old version (`citedOnly: true`; deleting the file makes those citations open the copy that took their place, while it is still in the topic). `memberCount` is the number of members of that KB.

200:
```json
{"kbs":[{"id":"3f2a8c10-5d7e-4b1a-8f3c-6e9d2a4b7c01","name":"Handbuch","visibility":"public","memberCount":14}]}
```
`kbs` is `[]` when unused. 404.

### GET /api/library/quota

200: `{"usedBytes":1048576,"quotaBytes":0,"chatAttachmentBytes":0}`. `quotaBytes: 0` means **unlimited**. `usedBytes` sums the user's files' sizes; a file added to N KBs counts once. Chat attachments count too, but the library list does not show them: `chatAttachmentBytes` is their part of `usedBytes`, and it is freed by deleting the chats they were sent in. The `413 quota_exceeded` body carries the same `chatAttachmentBytes`.

### Versions

Library files are immutable: two versions are two files, so a diff between them stays possible.

- `POST /api/library/files/{id}/replace` `{"withId": string, "deleteOld"?: boolean}` → 200 `{"relinked": [{"kbId", "done"}], "skipped": [{"kbId", "reason"}], "deleteOldScheduled": boolean}`. Every topic that holds `{id}` gets `withId` (`from-library` semantics: ingested, or the index copied where the fingerprint matches). `{id}`'s copy there stays searchable until the new copy is indexed; the worker then removes it (`done: true` when that happened already; a failed ingest keeps the old copy). `withId` records `replacesId = {id}` first, so the lineage holds whatever happens per topic; it is cleared if `{id}` is later deleted. `reason`: `forbidden` (the caller lacks `addSources` or `manageSources` there — the topic keeps the old file), `kb_full`, `not_found`, `busy` (a pending replace is in the way: the topic's copy of `withId` already takes another file's place, another replace of `{id}` there is still finishing, or `{id}`'s copy there is itself still taking an older copy's place; nothing is added to that topic — repeating the same replace finishes a swap of its own that did not complete), `error` (that topic failed; the others went ahead). `deleteOld` deletes `{id}` with the usual cascade once no topic holds it any more — the last swap checks, so never while a skipped topic still holds it; the intent is stored on this replace's swaps and lapses with them (`deleteOldScheduled` is false when a topic was skipped). `403` in a role preview; 400 `withId` = `{id}`; 404 either not the caller's library file.
- Citations: answers given before a replace keep their quoted passages and the old copy's `fileId`. The swap records which copy took its place (migration 0118; swaps finished before it were not recorded and their old ids read as deleted). `GET /api/files/{fileId}/version` says what such an id is. While `{id}` exists (the replace ran without `deleteOld`), `/api/files/{fileId}/preview`, `/download` and `/text` serve that old version under the old id; once it is deleted they answer `404 source_replaced` with `replacedBy`, and the client opens that copy itself. Full rules: API.md (Files and source ingestion). The replace dialog presents `deleteOld` as this choice.
- Upload suggestion (best effort): a 201 of `POST /api/library/files` or `POST /api/kb/{id}/files` may carry `versionCandidates: [{"id","name","createdAt"}]` — the caller's library files of the same extension whose name matches after normalising (case, separators, `v2`, `(1)`, `final`, `neu`, `Kopie`, `Entwurf`, dates, years); newest first, at most 5. Ask: "Ersetzt diese Datei" (→ replace) / "Als eigene Datei behalten" (default). A dedup hit never carries it.

### Folders

Folders only organise the library: KB copies, quota and dedup ignore them. A folder belongs to its user and may sit in another of theirs. Names: one line, 1..255 characters after trimming, unique per level case-insensitively. Another owner's folder and a malformed id are `404 {"error":"Folder not found"}`.

- `GET /api/library/folders` → 200 `{"items": Folder[]}` (all of the caller's folders, by name; build the tree from `parentId`).
- `POST /api/library/folders` `{"name", "parentId"?}` → 201 `Folder`. 400 `{"error":"invalid name"}`, 404 (parent), 409 `{"error":"…","code":"folder_name_taken"}`.
- `PATCH /api/library/folders/{id}` `{"name"?, "parentId"?}` → 200 `Folder`. A present `parentId` moves the folder (`null` = top level); absent leaves it. 400 for an empty patch, an invalid name, or a move into the folder itself or one of its subfolders; 404; 409 `folder_name_taken`.
- `DELETE /api/library/folders/{id}` → 204. Its files and subfolders move up to its parent; nothing is deleted. 409 `folder_name_taken` when a subfolder's name already exists one level up (nothing changes).
- `POST /api/library/files/move` `{"ids": string[1..500], "folderId": string|null}` → 200 `{"moved": n}`. Ids that are not the caller's library files are skipped; `folderId: null` moves to the top level. 400 for 0 or more than 500 ids or a missing `folderId` (send `null` for the top level), 404 for a folder that is not the caller's.

### Synced sources

`GET /api/library/sources` → 200 `{"items": Source[]}`, newest first: the RSS feeds, Confluence spaces and git repositories of the topics the caller owns (role `owner`; a public topic has none), and the crawls of the caller's library files in those topics: every recorded crawl of a topic the caller owns that a copy of a file came from (a file can be in several), whatever the file's first origin; a crawled file with no recorded copy goes under the topic of its first crawled copy in a topic the caller owns; a page whose crawled copies are all gone belongs to no crawl and is listed as a file. The library shows each as one entry, as the sources list does, and lists none of its items. Feeds, spaces and repositories stay in their topics (`rss_feeds`, `confluence_sources`, `git_repo_sources` and their files), outside quota and dedup; a crawl's pages are the caller's library files (quota-charged), shown only through their crawl. A page (`origin` `url` or `crawl`) imported into a topic the caller doesn't own (a public topic) and in none they own is that topic's source, managed there: it is neither a crawl nor a file in `GET /api/library/files`, nor a version candidate. It stays reachable by id (`DELETE /api/library/files/{id}` still removes it with its topic copies) and counts against quota. Uploading the same bytes lists it, with the upload's `origin`. A page in no topic, or one only added to others' topics from the library, is listed as a file. Deleting a source from the library removes it from each of its topics through that kind's route; once that succeeded, a crawl's pages go too, except a page another listed source still holds.

```jsonc
Source {
  "kind": "rss",              // rss | confluence | git | crawl
  "key": "https://…",         // rss: feed URL; confluence: "<connection>/<space>/<root page>";
                              // git: "<repository URL>@<branch>"; crawl: its id, or "topic:<kbId>"
                              // for pages a topic crawled before crawls were recorded (migration 0123)
  "title": "Aktuelles (HRZ)", // feed title or "<space> / <root page>"; empty for git and crawl
  "url": "https://…",         // feed, repository or crawl start URL; absent where none
  "createdAt": "…",           // the earliest subscription (crawl, page)
  "updatedAt": "…",           // the newest item (createdAt while there is none)
  "entryCount": 39, "size": 51234,  // one subscription's: most items, then most bytes (a crawl: its pages)
  "folderId": "uuid",         // absent at the top level
  "kbs": [{ "kbId": "uuid", "sourceId": "uuid", "status": "active" }],  // one per subscribing topic
  "fileIds": ["uuid"]         // crawl only: its pages (library files)
}
```

Topics that subscribe to the same feed, space or repository share one entry. Its preview reads a subscription through the topic's own routes (`GET /api/kb/{kbId}/rss`, `/confluence-sources`, `/git-repos`, `/files`).

`POST /api/library/sources/move` `{"sources": [{"kind","key"}] (1..500), "folderId": string|null}` → 200 `{"moved": n}` (distinct sources): the folder the caller keeps each source in (`user_source_folders`); `null` = the top level. A key need not name a current source. 400 for an unknown kind, an empty key, one over 2048 bytes or holding NUL, 0 or more than 500 sources or a missing `folderId`; 404 for another owner's folder. Deleting a folder moves its sources up, like its files.

## KB endpoints

### POST /api/kb/{id}/text (changed)

The body takes `title`, `content`, and an optional string `onDuplicate`. Omit the choice or send `""` to check first. The server hashes the exact UTF-8 content and looks for a listed file of the author with those bytes. A preflight match returns 409 before storing a blob, creating a row or queuing a job. If another request inserts the listed file after preflight, the losing request removes its temporary blob and returns the same choice without linking a source or queuing work.

```json
{"error":"duplicate_content","code":"duplicate_content","file":{"id":"7b0c9f64-2b1e-4a39-9d51-0a6a1f0e2c11","name":"Notes.md","createdAt":"2026-10-08T09:12:44Z","kbs":[{"kbId":"3f2a8c10-5d7e-4b1a-8f3c-6e9d2a4b7c01","fileId":"91d4e6a2-0c3b-4f58-a7d1-2b8e5c9f3a10","status":"completed"}]}}
```

`file.kbs` is the library's `KBLink[]`, empty when unused. The dialog offers the ordinary listed file first, otherwise the oldest listed copy (creation date, then id). The server first checks for a topic copy backed by any of the author's files with that hash, including a hidden page. A hit takes precedence over the choice and quota check (`409 already_in_kb` with its topic `fileId` when known). To cancel, send no further request.

Repeat the title and content with `duplicateOf` set to the offered `file.id` and one of these choices.

- `"use_existing"` links that exact listed file of the author with those bytes. It keeps its name, date and blob and needs no additional quota.
- `"create_new"` creates an independent library file with its own id, blob, current creation date, title-derived name and `origin: "text"`. The topic copy references the new id. The new file consumes its full size in quota and can be deleted independently.

An absent, stale, foreign, hidden or mismatched confirmation id returns a fresh `409 duplicate_content` offer if a listed match exists. With no listed match, `use_existing` returns `409 {"code":"duplicate_file_unavailable","error":"duplicate_file_unavailable"}` without creating or charging a file. The same code covers deletion of the confirmed file during linking. The client returns to the filled draft so the author can submit it again. Without a choice, or with a stale `create_new` and no listed match, ordinary ingest applies, including attachment promotion and page origin updates. Other choice values (including `null`) return 400. A new file's name comes from the trimmed title with `/` and `\` replaced by `-`, shortened to 255 bytes and given a `.txt` suffix unless it ends in `.txt`, `.md` or `.markdown`. Success is 201 with the topic copy (`origin: "text"`, `userFileId`, submitted title as `name`). A new ingest can return `413 quota_exceeded`.

### POST /api/kb/{id}/web-research (changed, migration 0133)

A web research run ends as a library source, not a chat (API.md "Research and export" has the
run endpoints). The finished report is a Markdown library file of the runner (`origin:
"research"`, named after the goal with `.md`, deduplicated by content, quota-charged — a full library refuses the start with `413
quota_exceeded`, and a run that started stores its report even past the quota; a dedup hit
on the caller's own upload or text becomes that report, `origin` included) — the
goal as its title, the report, then the cited pages as a numbered `Sources`/`Quellen` list —
and the KB row is its copy (`origin: "research"`, `uploadedBy` = the runner, `name` = the goal),
parsed, screened and indexed like a text source, so a chat in that topic can cite it. When the
runner may no longer add sources to the topic by the time the run ends, the report is in the
library only. Like any library file it can be moved into folders, adopted into other topics and
deleted (`cascade.DeleteUserFile`, which removes its run too). Running it again
(`replacesFileId`) makes a new library file that `replacesId` the old one; in the topic of the
run its copy takes the old copy's place once indexed, other topics keep the old version until
the library's replace moves them. `GET /api/library/files/{id}/docx` exports a report as Word.

The research chats from before (`chats.type` `research` / `academic-research`) are moved by the
worker's maintenance (`research.LegacyChatBackfill`, after start and hourly while any are left,
one worker at a time): each report becomes such a library file of the chat's owner, outside the
quota, with a run row as its metadata (`kb_id` = the chat's topic, so it can run again there).
It gets **no topic copy**: a research chat was private to its author, so its report is not made a
source other members see; the owner can add it from the library. Follow-up turns asked in the
chat are kept in the file after the report (`## Nachfragen`), and the academic import's paper
list becomes the source list (a DOI without address as `https://doi.org/…`). A chat idle for less
than 3 hours is left for a later pass (an old worker may still be writing it during a rolling
upgrade), and a chat that changed while it was moved stays. Then the chat goes. A chat without a
report is deleted. Search no longer offers these chats meanwhile.

### POST /api/kb/{id}/fetch-url, POST /api/kb/{id}/add-sources (changed)

Each fetched, crawled or searched page is a library file of the topic's owner (on a public topic, which has no owner, of the importer), quota-charged to that owner; the KB row is its copy (`origin` `url` / `crawl`, `uploadedBy` = importer, `userFileId`). Every import is a snapshot: changed content makes a new library file, unchanged content is a dedup hit — `fetch-url` answers `409 already_in_kb`, `add-sources` reports the page under `skipped: [{"title","reason":"already_in_kb"}]` and adds the others. `413 quota_exceeded` stops the request (usage numbers only when the caller is the owner; pages before it stay added — re-read the list). A library file created by a failed import is removed again. `add-sources` takes an optional `"crawl": {"startUrl"}`: the topic records the call as one crawl (`web_crawls`) and its page copies point at it, so the library lists the crawl as one entry (see Synced sources). A call that adds no page (all skipped, or the first one failed) leaves no crawl. Every `fetch-url` page with an http(s) address is a web source of its own (`kind: page`, migration 0125), with `origin: url`. A page `add-sources` adds without a crawl (a web search result, `origin: url`) is not: the client sends its text, which the user may have edited, and a sync would replace it with the fetched page; every stored text page starts with `# <title>` and `Source: <url>`. A topic's web sources are managed like its RSS feeds (`/api/kb/{id}/web-sources`: schedule, pause, sync now, remove; API.md "Web sources"): a sync re-fetches each page, and a changed page becomes a new library file of its owner that replaces the old one in that topic (as `POST /api/library/files/{id}/replace` with `deleteOld`). In the library a web source is one entry like a crawl (its `kbs[].sourceId` is the web source id). Pages added before crawls were recorded get theirs from the worker's maintenance (once per start, `files.LegacyCrawlBackfill`): the pages of one topic and importer added within two minutes of each other are one crawl, named by the common prefix of their addresses (the `Source:` line of each page: scheme, host and the path segments they share); a group of one page (a web search result), a group across several hosts (a web search) or a page without an address stays under its topic.

The pages follow the topic, not the person: a **transfer** (`POST /api/kb/{id}/transfer-owner`, `PATCH /api/admin/kbs/{id}/owner`) moves the topic's web pages from the previous owner's library to the new owner's — relinked to the new owner's file with the same bytes, or to a copy of it named after the topic's copy, without the quota check. A separately kept file gets a new independent row and blob at the destination, and the previous owner keeps their own file. A relink lands only while the new owner still owns the topic; after a later transfer it follows the current owner. The previous owner's file leaves their library once nothing references it (no other topic, replacement citation, newer library version, chat attachment, library chat or Open WebUI handle) and the copy is not still being ingested. A page whose bytes the topic already holds in the new owner's library stays where it is. **Deleting an account** first moves the account's web pages in topics that survive it the same way: to the topic's owner, on a public topic to its longest-standing admin, then editor, else the longest-standing superadmin. A page that cannot be moved, or one of them still being ingested, stops the deletion (`500`, retry). The KB copy keeps its `files.id` and its index.

### POST /api/kb/{id}/files (changed)

Auth: KB role `edit` or higher (unchanged). Multipart `file`. Validation, status codes, messages and the 201 `FileRecord` shape are unchanged, with these differences:

- The bytes now also land in the uploader's library (deduplicated, quota-charged). The 201 `FileRecord` gains `"userFileId": "<uuid>"`.
- New 413 `{"error":"quota_exceeded","usedBytes":N,"quotaBytes":M}` when the upload would exceed the uploader's library quota.
- New 409 when the KB already holds a copy of the same library file (same bytes, same uploader):
  `{"error":"already_in_kb","fileId":"<existing KB file id>"}`.
  `fileId` is present except in a rare concurrent-upload race, where the body is just `{"error":"already_in_kb"}`. Do not depend on `fileId`.

Quota gotcha: the quota is checked before the content hash is known. A user who is at their quota and re-uploads bytes they already own gets 413 (not 409, not a dedup). To add a file that is already in the library to a KB, call `POST /api/kb/{id}/files/from-library`, which never charges quota. Offer "add from library" in the UI rather than re-uploading.

### POST /api/kb/{id}/files/from-library

Auth: KB role `edit` or higher. Adds the caller's library files to the KB without re-uploading. Each added file becomes a new KB file that is ingested (chunked, embedded) as usual.

Request: `{"userFileIds":["7b0c9f64-2b1e-4a39-9d51-0a6a1f0e2c11","c1e2d3f4-1111-4a2b-9c3d-5e6f7a8b9c0d"]}` (1..100 ids).

200 (whenever the request itself is valid; per-id problems are reported in `skipped`):
```json
{
  "added":   [{"fileId":"91d4e6a2-0c3b-4f58-a7d1-2b8e5c9f3a10","userFileId":"7b0c9f64-2b1e-4a39-9d51-0a6a1f0e2c11"}],
  "skipped": [{"userFileId":"c1e2d3f4-1111-4a2b-9c3d-5e6f7a8b9c0d","reason":"already_in_kb"}]
}
```
Both arrays are always present (possibly empty). `reason`:

| reason | meaning |
|---|---|
| `not_found` | not in the caller's library (another owner's id and malformed ids land here too) |
| `already_in_kb` | the KB already holds this library file |
| `kb_full` | the KB's file-count cap (500; 1000 for public KBs) or 500 MB total-size cap would be exceeded |

Errors: 400 `{"error":"userFileIds must contain 1-100 ids"}`, 401, 403 (no `edit` role on the KB), 404 (unknown KB), 500 (`"failed to queue file for processing"`, `"Failed to create file record"`, `"Failed to check KB limits"`).

### POST /api/kb/{id}/chat/attachments with `{"userFileId"}` (attach by id)

Attaches one of the caller's library files to the composer without a re-upload (drag from Dateien into the prompt input). Body `{"userFileId": string}`, `Content-Type: application/json`. Owner-only like the library routes. No file record or KB copy is created and nothing is indexed (a first read may fill the file's parsed-text cache), so it is **not** gated by `addSources`; it works wherever chat attachments are on. The token budget is the default chat model's.

200: `{"id","name","mime","size","tokens"}` — the same body as the multipart upload; send `id` in `attachmentIds` of `POST /api/kb/{id}/chat`. Errors: `400 {"error":"invalid request body"}` (not exactly one JSON object, or over 4 KiB); `404 {"error":"file not found"}` for a malformed, missing or foreign id; `415 unsupported_file_type`, `422 file_unreadable` / `no_text` / `parse_timeout` / `too_large_for_context` (with `tokens`, `limit`), `503` when chat attachments are not wired — as for an upload (API.md, "Chat attachments as context").

### Deleting a KB copy

`DELETE /api/files/{fileId}` (existing) removes only the KB copy; the library file stays. The KB file's `userFileId` links back to it: `GET /api/kb/{id}/files` rows carry `"userFileId": "<uuid>"` for library-backed copies (key omitted otherwise), visible to every role that can list files.

The 200 response of a deduplicated `POST /api/library/files` (bytes already in the library) lists the KBs the existing file is already in under `kbs`.

### Adopting legacy uploads

`POST /api/kb/{id}/files/adopt` moves uploads, text sources and web pages made before the library existed (`origin` `upload`, `text`, `url` or `crawl`, no `userFileId`) into the library: uploads and texts into their uploader's, web pages into the topic owner's (the importer's on a public topic). A text source's library name follows the rule under `POST /api/kb/{id}/text`. The KB copy keeps its `files.id`, its chunks, graph and tabular data: the **index is untouched**; only the file's blob moves to `users/<uid>/<userFileId>` and the row gains `userFileId`.

Authorization (stricter than the route's KB-admin gate):

- Private KB: the KB `owner` (a superadmin resolves to owner).
- Public KB: a system `admin` or `superadmin`.
- Anyone else, including a plain KB `admin`: `403 {"error":"Insufficient permissions"}`. Unknown KB: 404, no token: 401.

Body: `{"fileIds": ["<files.id>", ...]}`, 1..100 ids, otherwise `400 {"error":"fileIds must contain 1-100 ids"}` (a malformed body is the same 400).

Response `200`:

```json
{
  "adopted": [{"fileId": "<files.id>", "userFileId": "<UserFile.id>"}],
  "skipped": [{"fileId": "<files.id>", "reason": "already_library"}]
}
```

Both arrays are always present (possibly empty). Per-file problems never fail the request; `reason` is one of:

| `reason` | Meaning |
|---|---|
| `not_found` | no such file in this KB (also: malformed id, file of another KB) |
| `not_upload` | `origin` is none of `upload`, `text`, `url`, `crawl` (RSS, Confluence, repository) |
| `already_library` | already library-backed, or a concurrent adoption / an existing copy of the same library file in this KB won |
| `quota_exceeded` | the target user would exceed their quota (nothing is written) |
| `blob_missing` | the stored object is gone, or the row has no storage path |
| `busy` | the file's `status` is `pending` or `processing` (an ingestion/re-embed task may still read the old path); retry once it is `completed`/`error` |
| `duplicate_in_kb` | the KB already holds another copy of the same library file (identical bytes uploaded twice); this row stays a legacy upload |

Target user per file: `uploadedBy` when that user still exists, otherwise the caller. The file then appears in that user's library (`GET /api/library/files`) with this KB under `kbs` (`GET /api/library/files/{id}/usage`). If the target already owns an ordinary file with the same bytes (same SHA-256), the KB copy is linked to that existing library file: no copy, no quota change. `uploadedBy` is set to the caller when it was empty. The old blob is deleted only when no other file row still references it. An unexpected infrastructure error answers `500 {"error":"Internal Server Error"}`; files handled before it stay adopted but are not reported, so retrying the same ids is safe (they come back as `already_library`).

Ownership: after adoption the target user (normally the uploader) owns the library file and can delete it everywhere, including this KB's copy and its index, even if they are no longer a member of the KB (the same semantics as phase-1 uploads).

## Quota semantics

- Effective quota = per-user override (`users.file_quota_bytes`) if set, else the global site_config key `user_file_quota_bytes`; `0` = unlimited. The default is unlimited, so nothing changes until an operator sets one.
- Usage counts each library file once, regardless of how many KBs hold it. An upload that brings usage exactly to the quota is allowed; one byte over is rejected with 413.
- Checked on both `POST /api/library/files` and `POST /api/kb/{id}/files`.
- Frontend handoff: there is no admin-UI field for the global key or the per-user override yet. The override lives in `users.file_quota_bytes` (DB only for now). Always read the current limit from `GET /api/library/quota`.

## Not in phase 1

Text, URL and crawl imports (and files of the removed academic import) remain KB-scoped files (no `userFileId`, not in the library). Files uploaded before phase 1 are not library files. `parseStatus` / `parseError` do not exist (the phase-2 parse cache is internal and not exposed). KB-less chat is phase 3 (see below).

## Phase 2 note: faster completion

Phase 2 adds no API change. However, `POST …/from-library` copies (and uploads rerouted through the library) may now be completed by a server-side index copy: the KB file's status can reach `completed` quickly without passing through the usual stage progression (`stage_detail` steps). The frontend must not assume intermediate stages are ever observed.

## Phase 3: Library chat (KB-less chat with your files)

Backend: `go-backend/internal/chat/library_{http,context,text}.go`, migration 0081. No KB, no retrieval index, no orchestrator: the selected files' parsed text is the context. Owner-only; the frontend builds against this section.

### Conventions

- All endpoints require authentication (`401`) and are owner-only. A malformed, missing, foreign or non-library chat id (any KB chat included) answers `404 {"error":"chat not found"}`; a malformed, missing or foreign file id answers `404 {"error":"file not found"}` (never 403/500, no file named). Error bodies are `{"error": "<string>"}`.
- If the library chat service is not wired: `503 {"error":"library chat is not available"}`.
- A library chat is an ordinary `chats` row with `type = "library"` and no KB. The KB chat list `GET /api/kb/{id}/chats` (and every other KB-scoped chat list) never contains it; use `GET /api/library/chats`.

### POST /api/library/chat[?stream=true]

Same rate limiter as the KB chat send route. Body (JSON):

| Field | Notes |
|---|---|
| `message` | required, at most 32,000 characters, same content validation as KB chat |
| `fileIds` | array of library file ids (`UserFile.id`), 1..20 for a new chat. Optional on an existing chat |
| `chatId` | omit to start a new chat |
| `parentMessageId` | message to branch from; ignored for a new chat. An id that is malformed, nonexistent or from another chat is ignored (stored as no parent) and the turn uses the chat's linear history |
| `language` | `de` or `en`, anything else falls back to the default |
| `reasoningEnabled`, `reasoningLevel` | as in KB chat |

File selection rules:

- New chat: `fileIds` required. It becomes the chat's stored selection.
- Existing chat with `fileIds`: the body list **replaces** the stored selection (the chat's files are then exactly those ids).
- Existing chat without `fileIds`: the stored selection is used. Files deleted from the library since drop out of it silently; if none are left the turn is `400 "no library files selected"`.
- Duplicate ids collapse (first occurrence wins).
- All rejections happen before a chat is created, a selection replaced or a usage event recorded. A new chat is also removed again if saving its selection fails.

Errors:

| Status | `error` |
|---|---|
| 400 | `invalid request body`, `message is required`, `message exceeds maximum length of 32,000 characters`, `message contains disallowed content` |
| 400 | any `regenerateOfMessageId` is rejected: `regenerateOfMessageId requires chatId` (no `chatId`), `regenerateOfMessageId must be a message id` (malformed id) — both from the shared KB body validation, checked first — else `regenerate is not supported for library chats` |
| 400 | `at most 20 library files can be selected` |
| 400 | `no library files selected` (new chat without `fileIds`, or all stored files deleted) |
| 415 | `the file "<name>" has an unsupported type`, code `unsupported_file_type` (no parser handles the format) |
| 422 | `the file "<name>" cannot be read as text`, code `file_unreadable` (a parser handles the format but failed on the file; the cause is never echoed) |
| 422 | `the file "<name>" took too long to read`, code `parse_timeout` (the server-side parse of that file ran past 120 s; a later retry may succeed) |
| 400 | `the selected files contain no text`, code `no_text` |
| 400 | `selected files are too large for one chat turn (<tokens> tokens, maximum <max>)`, or `(at least <tokens> tokens, maximum <max>)` when a cheap pre-check rejected the selection before counting exactly (`<tokens>` is then a lower bound); code `too_large_for_context` |
| 404 | `chat not found`, `file not found` (also when a file is deleted in the instant between validation and saving the selection) |
| 500 | `failed to fetch chat`, `failed to create chat`, `failed to save library files`, `failed to load library files`, `failed to read library file`, `failed to prepare context`, `failed to save user message` |

**Where errors appear in stream mode.** The checks that need no file parsing — body validation, chat ownership, file ownership/selection (`invalid request body` … `no library files selected`, `chat not found`, a `file not found` for a body id, `failed to fetch chat`, `failed to load library files`) — answer with the status code and JSON body above in both modes. After them, a streaming request is committed to SSE (`200`, `text/event-stream`) and its first frame is `{"stage":"library_prepare"}` (a trajectory-event-shaped frame sent before the files are parsed, so a slow parse cannot idle-time-out a proxy). Every error from then on (`cannot be read as text`, `took too long to read`, `contain no text`, `too large`, the refs-race `file not found`, `failed to read library file`, `failed to prepare context`, `failed to create chat`, `failed to save library files`, `failed to save user message`, and the KB-path stream errors like `failed to start AI stream`) arrives as an SSE frame `{"error": "<same message>"}` (plus the same `code` where the JSON body has one) followed by `[DONE]` — the KB chat's post-SSE error shape. Non-streaming requests return those as status code + JSON exactly as listed.

Audio files are **not supported**: library chat parses with the built-in parsers only (no Docling, no transcriber), so an audio file is `415 the file "<name>" has an unsupported type`.

Parsing happens on demand the first time a file is used in a chat and is cached afterwards. A parse that finishes after the client disconnected is still cached, so retrying a turn on a large scanned PDF gets faster.

**Parse progress frames (stream mode only).** After `{"stage":"library_prepare"}` and before each selected file's text is resolved (cache hit or server-side parse), the server sends and flushes `{"stage":"library_parse","file":"<file name>","index":<0-based position>,"total":<number of selected files>}`. They keep the connection alive during long parses and let the UI show "reading file i of n". They arrive in selection order, one per file, before the opening `chatId` frame; a request that fails at file k has already emitted frames 0..k. Non-streaming requests never emit them. Clients that do not know the stage should ignore it, like any other trajectory frame.

Response. Non-streaming: the KB chat JSON body (`answer`, `reasoning`, `sources`, `enhancedQuery`, `chatId`, `userMessageId`, `aiMessageId`, `followUpQuestions`, `verification`, ...). Streaming (`?stream=true`): first `{"stage":"library_prepare"}`, then one `{"stage":"library_parse",...}` per file, then the same SSE frames in the same order as KB chat (opening `sources` / ids frames, trajectory events, `content` / `reasoning` deltas, `aiMessageId`, `followUpQuestions`, `verification`, `[DONE]`), including the degenerate-run guard. Read `chatId` from the opening frame (the first frame carrying `chatId`; it follows the prepare and parse frames, so do not rely on its position) to continue the conversation.

### Sources: `userFileId`

Each `ChatSource` of a library turn carries `userFileId` (the library file's id). `fileId` is always present and always the empty string `""` (the key is not omitted) — it is not a KB file. Render citations and links from `userFileId` (for example `GET /api/library/files/{id}/download`); never from `fileId`. `pages` is set for paged formats. `createdAt` / `publishedAt` are absent. The same shape is persisted in the message and returned on reload. KB chats never carry `userFileId`.

A source is one page of a file, or a piece of at most 1,500 tokens of one: a large page, or a file without page structure (plain text, Markdown, …), is split, so one file can yield many sources, several with the same `pages`.

`content` on a library source is a **snippet**: at most the first 600 characters (Unicode code points) of that page/piece, both in the stream and in the persisted message / reload. The answer model and citation validation saw the full text; the snippet is for display only.

### Budget semantics

Total size of the selected files' text is measured in tokens:

1. At most `chat_library_fulltext_max_tokens` (default 60,000, range 4,000..200,000, global-only): the **full text** goes to the answer model, one source per page or ≤ 1,500-token piece (see above).
2. Above that, up to `chat_longcontext_max_tokens` (default 100,000): a map_reduce pass extracts findings per chunk group first and answers from them. This tier exists only when `chat_library_fulltext_max_tokens` is below `chat_longcontext_max_tokens`; with the full-text budget at or above it, a selection is either full text or tier 3. The source list is still the **whole page pool** (every page/piece of the selection, in selection order), not only the pages findings came from. Findings are capped to fit the model context: if there are too many, the tail findings are dropped (logged, trajectory event), so on very large selections some material can be missing from the answer.
3. Above the larger of the two budgets (normally `chat_longcontext_max_tokens`; `<max>` in the message is that value): `400 selected files are too large for one chat turn (...)`. Nothing is truncated silently; ask the user to select fewer files.

A selected file that yields no text (for example a scanned PDF without OCR text) is skipped and, **in stream mode only**, named in a trajectory event `{"stage":"library_files_skipped","files":["a.pdf"]}` (the non-streaming response has no equivalent field); those files are not used for the answer, so the UI should tell the user. All files empty is the `400 the selected files contain no text` above.

### GET /api/library/chats

200 `{"items": LibraryChat[]}`, only the caller's library chats, newest activity first. `items` is `[]` when empty. `Cache-Control: no-cache`. 500 `failed to fetch chats`.

```
LibraryChat = {
  id: string, title: string,       // title = first 50 characters of the first message
  createdAt: string, updatedAt: string,   // RFC 3339
  fileIds: string[]                // the stored selection, [] if none
}
```

`fileIds` is the stored selection and may still contain ids of files deleted since (the reference rows cascade away; re-fetch after a delete). Cross-check against `GET /api/library/files` if you display names.

### GET /api/library/chats/{id}

200 `LibraryChat`; 404 `chat not found`; 500 `failed to fetch chat`.

### Reused endpoints

- `GET /api/chats/{id}/messages` returns the chat's messages (owner-scoped, same shape as KB chats; assistant messages carry `sources` with `userFileId`).
- `DELETE /api/chats/{id}` deletes the chat (204); its stored selection is removed with it. Library files are untouched.

### What library mode does not do

Compared with a KB chat a library turn skips: long-term and session memory, answer-time tools, the tabular router/log, conflict surfacing, factuality verifier / refine / RAGAS, span-verified citations, source-date enrichment, `message_chunks` and `agent_decisions` rows. It keeps conversation history, the degenerate-run guard, citation validation and follow-up questions. It never reports low confidence (a full-text context legitimately has few sources). Usage is recorded in the ledger as a web turn with no KB.
