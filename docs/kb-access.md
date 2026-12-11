# KB access, visibility and topic filters

Code: `internal/kbaccess`, `internal/kbvisibility`, `internal/kbsubs`, `internal/kbcategories`,
`internal/kbfilters`, `internal/kbmembers`, `internal/kbinvites`.

## Roles

Four roles, strictly ordered: `view < edit < admin < owner`.

| Role | May |
|---|---|
| `view` | Chat with the KB. Never adds sources. |
| `edit` | Fill the corpus: upload and delete files, RSS / Confluence / git sources, crawl. Adding also needs the `editor_add_sources` flag. |
| `admin` | Everything that can force a re-ingest or change answer quality: description, prompt, models, canonicalize, knowledge-graph communities, member management. Tuning knobs, evals, workflow and agents and teams are the advanced surface, open to system admins only (see Role resolution). |
| `owner` | Everything, plus rename. At most one per KB (partial unique index); a public KB has none. Moves only through the transfer endpoint, never through `/members`. |

**Rename** (`name`) is the one field of `PATCH /api/kb/{id}` that is stricter than the route's
`admin` gate (`kbaccess.CanRename`). UI mirror `canRenameKb`: the pencil on the topic card.
System admins edit a public KB's settings from the admin console („Globale Themen" → Bearbeiten),
which opens the topic's own settings window without a membership.

- Private KB: `owner` only (superadmin resolves to owner).
- Public KB: system `admin` / `superadmin` only.
- A `kb_members` `admin` row alone gets 403.

**Storage**

- `kb_members(kb_id, user_id, role)` is the sole authority.
- `knowledge_bases.user_id` is a mirror maintained by the trigger `kb_members_sync_owner_trg`
  (fires on `INSERT OR UPDATE ... WHERE role='owner'`). Owner-display queries still join through
  it. Never write it directly.
- `knowledge_base_shares` and `global_kb_editors` are legacy tables (backfilled into `kb_members`
  by migration 0064). No access decision reads them; `internal/cascade` still deletes from them.
  There are no `/share*` routes.
- The admin global-KB editor endpoints (`/api/admin/global-kbs/{id}/editors*`) read and write
  `kb_members` with `role='admin'`.

## Role resolution

`kbaccess.EffectiveRole(kb, sysRole, memberRole)` is the only ladder
(`internal/kbaccess/middleware.go`). First match wins; the order is load-bearing:

1. System role `superadmin` → `owner`
2. A `kb_members` row → that role (a row whose `expires_at` has passed does not count:
   `kbaccess.ActiveMemberSQL`)
3. `IsGlobal` + system role `admin` → `admin`
4. `IsGlobal` + `IsPublished` → `view`
5. Otherwise → 403

Consequences:

- An explicit `kb_members` row beats the implicit public-KB roles (rule 2 before 3 and 4).
- An unpublished public KB is readable only through rules 1 to 3 (superadmin, a `kb_members` row
  of any role, system admin), not through rule 4. That holds on every `view`-gated route: the whole
  `kbViewChain` (chat, graph, generated content, files, research, export), plus `/api/v1/*` and
  the KB-as-MCP endpoint, which wrap `RequireKBRole(kbaccess.RoleView)` directly.

**Route gates**

- `kbaccess.RequireKBRole(min)` is the only route gate. It answers 404 for a missing KB and 403
  for a hidden one.
- `RequireOperableKB` admits system admins on `kbAdvancedChain` only.
- `internal/files` and `internal/openaicompat` call `EffectiveRole` directly
  for their handler-internal second check.

**Role origin**

- `kbaccess.ResolveRole` is `EffectiveRole` plus the rung that decided it (`superadmin`, `member`,
  `systemAdmin`, `public`); `EffectiveRole` is its first result, so the ladder exists once.
- The KB rows carry it as `effectiveRole` / `roleOrigin`, plus `roleGrantedBy` from
  `kb_members.created_by` (`internal/kb`), for the "Deine Berechtigung" chip.

**Preview as another role** (`kbaccess.PreviewRoleHeader`, `internal/kbaccess/preview.go`)

- A request with `X-KB-Preview-Role: view|edit` from a caller whose effective role is admin or
  owner is resolved by `resolveKB` as the previewed role: `allow` sees it as both the member and
  the effective role and no system role, so the operable pass (`RequireOperableKB`) does not apply
  either. `KBAccessResult.Role` is the previewed role and `PreviewRole` names it; everything
  downstream (`CapabilitiesFor`, the citation filters, the source gates) needs no preview logic.
- `kbaccess.PreviewedRole` only ever lowers a role; an invalid value is a 400, a caller below
  admin a 403.
- A preview may only read, except through `RequireKBUse` (`kbUseChain`: chat, generate, export),
  so it changes neither the KB nor the caller's membership, subscription or filters.
- Chats started in a preview store the role (`chats.preview_role`, mig 0108); their later turns
  (`WithPreview`) and message reads (`kbaccess.ResolvePreviewCapabilities`) apply it again,
  capped by `StoredPreviewRole` (the lower of the stored role and the caller's current one, so a
  demoted admin keeps the cap). The agent chat refuses a preview.
- The file-id routes (`/api/files/{id}/…`, no KB in the path) read the header themselves: reads
  are served as `PreviewedRole`, delete and retry in a preview are a 403.

**SQL mirror**

- `kbaccess.VisibleKBsCTE` (`internal/kbaccess/visible_sql.go`) is the only SQL copy of the
  ladder, used where a query filters many KBs per row (`internal/globalsearch`).
- `kbaccess.ManagesKBSQL` (same file) answers one question of the ladder in SQL — is the effective
  role `admin` or `owner`? — for queries over other people's rows (the group feedback of
  `internal/kbfeedback`); it reads the system role from `users.role`.
- `kbaccess.ActiveMemberSQL` is the expiry condition on a `kb_members` row (a temporary review
  grant); every query that feeds `EffectiveRole` a member role applies it.
- Change them in the same commit as `EffectiveRole`.
- Parity tests: `TestVisibilityAgreesWithEffectiveRole`, `TestManagesKBSQLAgreesWithEffectiveRole`
  (`internal/globalsearch`, integration).
- No feature package writes its own SQL copy.

**Advanced surface** (`kbAdvancedChain`: RAG settings, agents and teams (deprecated, API only), evals,
workflow, per-KB re-embed)

- The system role `admin` / `superadmin` is the whole permission; no KB role is needed and no KB
  role opens it to anyone else (an api-user included).
- Applies to global KBs, shared KBs and the admin's own KBs (`kbaccess.SystemAdminMayOperate`).
  - Shared = an active `kb_members` row besides the owner's (`kbaccess.SharedSQL`, the one
    expression both the access lookup and the admin KB overview select; an expired review grant
    shares nothing).
  - Own = the raw `kb_members` row is `owner`, not the effective role.
- Somebody else's private, unshared KB stays closed to everyone, superadmin included.
- Entry point: „RAG-Settings" in the admin console's KB-Übersicht.
- Basic settings of one's own KB sit on `kbAdminChain` and are open to a plain user.

## Source permissions

Migrations 0089 and 0107. On top of the ladder, never inside it.

`kbaccess.CapabilitiesFor(kb, role)` turns the resolved role and the KB's nine flags into
`Capabilities{seeSources, addSources, previewSources, downloadSources, seeCitations, manageSources}`.

**Flags:** `viewer_` and `editor_` × `see_sources`, `preview_sources`, `download_sources`, `see_citations`, plus
`editor_add_sources` (default true). There is no viewer add flag. Written via `PATCH /api/kb/{id}`
(`kbAdminChain`).

**Rules**

| Capability | Granted when |
|---|---|
| Chat with the sources, restrict a turn to chosen files (`selectedFileIds` / `fileIds`) | KB access; not a permission |
| `seeSources` | The role's `see_sources` flag |
| `seeCitations` | The role's `see_citations` flag; independent of `seeSources` |
| `previewSources` (in-app preview, no download) | (The role's `preview_sources` flag OR its `download_sources` flag) AND `seeSources` |
| `downloadSources` | The role's `download_sources` flag AND `seeSources`; includes `previewSources` |
| `addSources` | `edit` AND `editor_add_sources` AND `seeSources`; never `view` |
| `manageSources` (change, sync, poll, delete, retry) | `edit` AND `seeSources`; no flag; never `view` |

- `admin` and `owner` get everything (incl. superadmin, and a system admin on a public KB).
- An editor without `editor_see_sources` can do nothing with sources.
- `previewSources` without `downloadSources` is a UI decision, not a protection: the preview hands
  the file to the browser (`GET /api/files/{id}/preview`), where developer tools can save it. The
  roles & rights matrix warns the KB admin whenever a role has it. Defaults: viewer `false`, editor
  `true`; the download flag includes it, so mig 0107 needed no backfill.
- The `api-user` system role has no rung of its own: it governs only use of the outgoing API
  (API-key management). An explicit `kb_members` row counts as for anyone.

**Where it is applied** (`CapabilitiesFor` is the only reader of the flags)

- `kbaccess.RequireKBCapability` on the route chains `kbSourceListChain`,
  `kbSourcePreviewChain`, `kbAddSourcesChain`, `kbManageSourcesChain` (the last two gated at
  `edit`) in `routes.go`.
- Handler-internal checks in `internal/files` (download, preview, text, delete, retry by file id).
- The agent chat's KB-writing actions: `adkbridge.Scope.Capabilities`, policy
  `RequiresCapability: addSources` on `library_add_to_kb` / `confluence_import`.
- The `capabilities` object on the KB list and detail rows (`internal/kb`) and on
  `GET /api/v1/kb` (`internal/publicapi`, resolved for the key's owner).
- The header search's file hits.

**SQL mirror:** `kbaccess.SeeSourcesSQL` (`visible_sql.go`, over a `VisibleKBsCTE` row) is the
only SQL copy of the `seeSources` rule; the CTE passes `viewer_see_sources` and
`editor_see_sources` through. Change it in the same commit as `CapabilitiesFor`.
`TestVisibilityAgreesWithEffectiveRole` checks it against `CapabilitiesFor` + `EffectiveRole` over
a matrix in which the two columns always disagree, so reading the wrong role's column fails.

**`seeCitations`** is enforced on output only (`internal/chat/citation_visibility.go`). Sources,
conflicts, verification and `[n]` markers are always stored in full and stripped per response:

| Surface | Mechanism |
|---|---|
| Web SSE / JSON | `CitationFilter` on the request context, applied by `writeSSE` to every frame |
| `GET /api/chats/{id}/messages` | `RedactMessagesForReader` (capability via `kbaccess.ResolveCapabilities`; the route is not KB-scoped) |
| Agent chat | `agui.Config.NewEventFilter` |
| `internal/publicapi`, `internal/mcpserver`, `internal/openaicompat` | Resolved for the API key's owner |
| Research, generated content, `/owui` | Not covered (API.md § Citations) |

## Invite links

`kb_invite_links` (migration 0067), `internal/kbinvites`.

- A KB admin mints permanent, revocable links that grant `view`, `edit` or `admin`.
- Resolve: `GET /api/invites/{token}` (no writes) → `status` `invite` | `member` | `revoked`.
  `kbinvites.decide` is the one place that derives it, through `kbaccess.EffectiveRole`.
- Redeem: `POST /api/invites/{token}/redeem`. Both token routes are authentication-only and
  rate-limited (the caller has no KB role yet). The web app redeems only after the person
  accepts in the join modal.
- A link never changes an existing membership, up or down; role changes go through the members
  panel. Someone with a `kb_members` row, or with implicit access at least as strong as the
  link's role (a system admin on a public KB), is `member`: redeeming writes nothing.
- It deletes an `opted_out` `kb_subscriptions` row in the same transaction, so the KB shows in
  the joiner's overview.
- Revoking sets `revoked_at` (migration 0106) and stops future joins; existing members stay.
  The row is kept so a link placed on a website keeps resolving to its KB; revoked links leave
  the admin list. Links revoked before 0106 were deleted.
- Tracking: `redemption_count` = distinct people who joined through the link (one
  `kb_invite_link_redemptions` row per link and person, since migration 0087; earlier counts
  were kept). `last_used_at` is the last join.
- Frontend: the invite-links tab of the Mitglieder section in Thema-Einstellungen
  (`KbMembersPanel`); entry route `/join/<token>`, parked in `sessionStorage` across the SSO round
  trip (`web/src/hooks/useJoinLink.ts`), then the join modal reads the resolve endpoint.

## Visibility and publishing

`internal/kbvisibility`, `internal/kbsubs`, `internal/kbcategories`.

- `knowledge_bases.visibility` (`private` | `public`) is the truth.
- `is_global` is a stored generated column (`visibility = 'public'`). No Go code reads it.
- A public KB has no owner.

**Publish** (`POST /api/admin/kb/{id}/publish`, system admin; offered per row in the admin
KB-Übersicht)

- Demotes the owner's `kb_members` row to `admin` and NULLs `knowledge_bases.user_id` by hand
  (the owner trigger does not fire on a demotion).
- Forces `is_published = false`: the KB is public but staged.
- A staged KB is visible to its `kb_members` and to system admins only, until an operator flips
  the catalog toggle in the global-KB admin tab.
- `is_published` defaults to true (migration 0012), hence the explicit write.

**Publication proposal** (`internal/kbpublication`, API.md § Group feedback and publication)

- The owner or a KB admin proposes a private topic once the shared checkup is met (content rules plus
  the group test from `internal/kbfeedback`). One open proposal per topic.
- Accepting (system admin) runs the publish transaction above inside the proposal's transaction, but
  **live**: `kbvisibility.PublishTx(…, live=true)` sets `is_published = true`. The reviewed proposal
  replaces the staged proof-reading step, so there is no staged state on this path. The admin
  publish endpoint stays staged.
- An expert review gives the reviewer a temporary `kb_members` `view` row when they had none
  (`kb_publication_reviews.granted_access`): it carries the review's id (`review_id`) and its
  deadline (`expires_at`). A row whose `expires_at` has passed is no membership — `GetKBRole`,
  `VisibleKBsCTE`, `ManagesKBSQL`, `SharedSQL`, the KB list and the notification candidates all apply
  `kbaccess.ActiveMemberSQL` — so access ends at the deadline itself; the hourly sweep only deletes
  the row. Ending the review (submitted, deadline, decision, withdrawal, direct publication) deletes
  only the row with its `review_id` (`kbvisibility.RevokeReviewGrantTx`). Every permanent grant —
  `/members`, an invite link, a pending invite, ownership transfer, unpublish — clears `review_id`
  and `expires_at`, so a role the owner gave the reviewer meanwhile stays. Those routes tell
  access and membership apart: bulk add and `PUT /members` ask `kbmembers.PermanentRole`, and the
  invite preview/redeem read only an active row (`kbinvites.LinkTarget.Temporary` marks a review
  grant), so a reviewer is invited and added like a newcomer, and an expired one sees a revoked
  link like an outsider. Removing the row also
  drops the reviewer's topic filters (`kbfilters.ForgetKB`). Deleting a reviewer's account removes
  their review like an ended one: the proposal goes back to "in review" when it was the last open
  review (`cascade` locks topic, then proposal, first). A recommendation after the deadline is
  refused (`409 publication_review_closed`).
- A direct publish (`POST /api/admin/kb/{id}/publish`) closes an open proposal of the topic in the
  same transaction (status `accepted`, no `decided_by`) and ends its reviews, so an old proposal can
  never publish the topic again after an unpublish. `PublishTx` locks the topic row before the
  proposal, the order `Propose` and `Accept` use.
- Who counts in the group feedback (ratings, answer feedback, rating reminders, checkup signals):
  everyone except the people whose effective role is `admin` or `owner` — KB admins and the owner,
  superadmins, system admins on a public topic. `kbaccess.ManagesKBSQL` is the SQL mirror of that
  question (parity test `TestManagesKBSQLAgreesWithEffectiveRole` in `internal/globalsearch`).

**Feedback copies and freshness**

- The KB admin chain gates the owner feedback list and each frozen chat copy. A copy follows the rated conversation through the answer and keeps every source and `[n]` marker; `citationsHidden` says the reporter saw the answers without citations (no `seeCitations`). A technical report's copy is read by system admins, who need no role on the topic: when the reporter could not see citations it drops sources and markers as the reporter saw them, and also carries `citationsHidden`. Copies survive chat deletion and membership changes. Topic deletion removes the copies.
- The reporter’s name is visible only with consent. The owner endpoints carry no reporter user IDs. Technical feedback goes to the system-admin queue and never counts toward a topic’s publication checkup.
- Owners and KB admins set an update interval of 1–36 months. It is optional (`null` = no reminder) only on a private topic nobody else is a member of; a shared or public topic without a chosen value counts as 6 months and cannot clear it. An expert reviewer's temporary access does not make a topic shared for this rule. The latest completed or partial source ingestion is the freshness date. An overdue topic sends one reminder per ingestion period. System admins also receive public-topic reminders.

**Unpublish**

- Requires an explicit new owner.
- Deletes every `kb_subscriptions` row for the KB. Chats are kept.

**Overview visibility of a public KB**

Visible when there is no `opted_out` row AND one of:

- a `kb_members` row (regardless of `is_published`), or
- `is_published = true` AND (`kb_subscriptions.state = 'subscribed'` OR `auto_subscribe`).

Details:

- This is a list rule, not a route-access rule (`ListGlobalKnowledgeBases`).
- The opt-out beats every arm, membership included.
- `auto_subscribe` defaults to false. The 0065 backfill set it only for KBs that were global and
  published before.
- The overview is subscription-filtered for system admins too:
  `kb.Handler.ListGlobalKnowledgeBases` always passes `isAdmin=false`. The store's `isAdmin` arm
  (every public KB, staged or not, regardless of subscription) stays in use by
  `internal/openaicompat` for system admins.
- `adminglobalkbs.CreateGlobalKB` enrols the creating admin as a `kb_members` `admin` row in the
  same transaction (`GlobalKBCreate.CreatedBy`).

**Removing a public KB from the overview**

- The star on a card is a favorites toggle (`/favorite`). Removing is a separate action:
  `useKbRemoval` routes every public KB to `DELETE /api/kb/{id}/subscription`, which drops no
  membership and no chats.
- `PUT` / `DELETE …/subscription` sit on `kbViewChain` and accept a staged public KB; a member
  or a system admin reaches the route for one.
- `kbmembers.LeaveKB` (a member removes the KB) drops the membership and the caller's chats and
  writes an `opted_out` subscription row, in one transaction. Without the `opted_out` row,
  `auto_subscribe` would bring the tile back.

**Catalog** (`GET /api/kb/catalog`)

- Lists published public KBs plus staged ones the caller is a member of.
- Filter tabs: `kb_categories` / `kb_category_links`, single-select with a leftmost "Alle", read
  through the authentication-only `GET /api/kb-categories` (the `/api/admin/` twin is
  admin-only).
- System admins curate the category list; any KB admin assigns their own KB.
- Search spans `name`, `description` and `header_text`; the card shows `description`, or
  `header_text` when the description is NULL or empty.

## Per-user topic filters

Migration 0086, `internal/kbfilters`: favorites and per-user categories. Personal state, never an
access grant. The web app's chip row filters by favorite and by the topic's platform category
(`web/src/hooks/useTopicFilters.ts`).

**Tables**

| Table | Holds |
|---|---|
| `kb_favorites` | A row is the star. There is no `is_favorite = false`. |
| `kb_user_categories` | Unique on `(user_id, LOWER(name))`. At most `kbfilters.MaxCategoriesPerUser` = 50 per user, checked in the INSERT → 409. |
| `kb_user_category_links` | Composite FK `(category_id, user_id) REFERENCES kb_user_categories (id, user_id)`; a violation (23503) maps to 404. |
| `kb_user_order` (migration 0103) | Drag order of the views `my` and `shared`, one `uuid[]` per user and view, rewritten whole on every save. |

- A favorite is not a subscription: subscribing decides whether a public topic is in the overview
  at all; the star pins any visible topic to "Favoriten".
- Separate from `kb_categories` / `kb_category_links`, which are the admin-curated taxonomy over
  public KBs.

**Routes**

| Route | Gate |
|---|---|
| `PUT` / `DELETE /api/kb/{id}/favorite` | `kbViewChain` |
| `PUT` / `DELETE /api/kb/{id}/user-categories/{catId}` | `kbViewChain` |
| CRUD `/api/kb-user-categories[/{catId}]` | Authentication only |
| `GET /api/kb-user-order`, `PUT /api/kb-user-order/{view}` | Authentication only |

**Payload**

- `isFavorite` and `userCategoryIds` (`kb.KBRow.UserFilters`, both keys absent when nil) ride
  along on the session-facing reads: `GET /api/kb`, `/api/kb/global`, `/api/kb/{id}`,
  `PATCH /api/kb/{id}` (re-read through `GetKnowledgeBase`), `/api/kb/catalog`. The chip row
  filters that one payload client-side.
- The API-key listings (`GET /api/v1/kb`, `/openai/v1/models`, the KB router) call the plain
  `ListKnowledgeBases` / `ListGlobalKnowledgeBases`, which skip the per-user subqueries and leave
  both keys out.

**Cleanup**

- Leaving a KB or being removed (`kbmembers.LeaveKB` / `RemoveMember`) drops that user's star and
  category links in the same transaction (`kbfilters.ForgetKB`), but only if they can no longer
  see the KB (`kbaccess.EffectiveRole(kb, sysRole, "")` after the membership row is gone). A
  published public KB keeps its star. The user's categories stay.
- `kb_user_order` ids carry no FK and are not checked against access; the views only sort the
  topics they list. `ForgetKB` and a KB delete
  leave them; the user's next save drops them. A user delete removes the rows
  (`internal/cascade`).

## Overview UI

| View | URL | Shows |
|---|---|---|
| `MyTopicsView` | `/` | Topics the user owns |
| `SharedTopicsView` | `/shared` | Private shares plus the public topics `GET /api/kb/global` returns for the user |
| `DiscoverView` | `/discover` | The catalog (`KbCatalogPanel`) of public topics |

- `AuthenticatedApp` refetches the topic lists whenever one of the three views opens.
- The catalog folds after 8 cards with a "show more" button (client-side).
- `GET /api/kb/{id}` (`kbViewChain`) serves the catalog: a public KB that is not in the user's
  overview is absent from `GET /api/kb/global`, so opening one fetches the full row. Access is
  decided by `RequireKBRole(view)` alone.

## Agent library tools (Atlas#247)

The agent library tools of the agents release (`list_library`, `read_file`, `search_files`) decide access through `internal/libaccess` only: a library file through its owner (`userfiles.Store.Get`, owner-scoped), a topic copy through `kbaccess.ResolvePreviewCapabilities` — `seeSources` to list it, `previewSources` to read it, lowered by a preview chat's role. It holds no ladder of its own; `TestTopicCopyAgreesWithEffectiveRole` uses `EffectiveRole` + `CapabilitiesFor` as its oracle. Anything the caller may not reach is not found. `search_files` searches only topic copies the caller may list (`SearchableKBs`); there is no user-level index.
