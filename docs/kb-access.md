# KB access, visibility and topic filters

Code: `internal/kbaccess`, `internal/kbvisibility`, `internal/kbcatalog`, `internal/kbcategories`,
`internal/kbfilters`, `internal/kbmembers`, `internal/kbinvites`.

## Roles

Four roles, strictly ordered: `view < edit < admin < owner`.

| Role | May |
|---|---|
| `view` | Read the KB and use it in the agent API. Web chat requires membership when access comes from public visibility alone. |
| `edit` | Fill the corpus: upload and delete files, RSS / Confluence / git sources, crawl. Adding also needs the `editor_add_sources` flag. |
| `admin` | Everything that can force a re-ingest or change answer quality: description, prompt, models, canonicalize, knowledge-graph communities, member management. Tuning knobs, evals, workflow and agents and teams are the advanced surface, open to system admins only (see Role resolution). |
| `owner` | Everything, plus rename. At most one per KB (partial unique index); a public KB has none. Moves only through the transfer endpoint, never through `/members`. |

**Rename** (`name`) is the one field of `PATCH /api/kb/{id}` that is stricter than the route's
`admin` gate (`kbaccess.CanRename`). UI mirror `canRenameKb`: the pencil on the topic card.
System admins edit a public or shared KB's settings from the admin console („Globale Themen" /
„Themen-Übersicht" → Bearbeiten), which opens the topic's own settings window without a
membership. Renaming a shared private KB stays its owner's.

- Private KB: `owner` only (superadmin resolves to owner).
- Public KB: system `admin` / `superadmin` only.
- A `kb_members` `admin` row alone gets 403.

**Storage**

- `kb_members(kb_id, user_id, role, joined_public, review_id, expires_at)` stores explicit grants,
  self-joins and expert reviews' temporary access. `joined_public` marks a self-join
  (`POST /api/kb/{id}/join`); `review_id`/`expires_at` a review's access (see "Topic publication"
  below). A row is never both (`CHECK`, migration 0141). Every explicit role assignment clears all
  three: `PUT /members/{userId}`, a bulk invite over a self-join or a review's access, an applied
  pending invite, an invite link redeemed over either, an ownership transfer, the owner promotion
  of an unpublish.
- **Temporary membership** (`kbaccess.TemporaryMemberSQL`): a self-joined `view` row or a review's
  access (active or expired) gives access but is no granted membership. Adding someone treats it
  as no membership: bulk add writes through `kbmembers.AddMember` (one upsert that converts only
  a missing or temporary row, listed and notified as `shared`), `PUT /members` reads
  `kbmembers.PermanentRole` (so the notification is "shared", not "role changed"), and an invite
  link's preview still offers `invite` (`kbinvites.LinkTarget.Temporary`) while redeem converts
  the row with the link's role. Each clears both markers.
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
2. `IsGlobal` or `Shared`, + system role `admin` → the higher of `admin` and their
   `kb_members` role (`owner` with an owner row, `admin` otherwise). `Shared` is
   `kbaccess.SharedSQL`: an active `kb_members` row besides the owner's (an expired review
   grant shares nothing). Somebody else's private KB nobody shares stays closed to a system
   admin.
3. A `kb_members` row → that role (a row whose `expires_at` has passed does not count:
   `kbaccess.ActiveMemberSQL`)
4. `IsGlobal` + `IsPublished` → `view`
5. Otherwise → 403

Consequences:

- An explicit `kb_members` row beats the implicit public view (rule 3 before 4). A system
  admin's rung is not demoted by a lower row (rule 2 before 3): the `view` row a join or an
  invite writes leaves them `admin` on the topic, so the admin settings keep working after they
  joined.
- **The rungs open the route gates; they make nobody a participant.** The caller's own lists —
  `GET /api/kb`, `GET /api/kb/global`, the model list, the chat router's candidates,
  `GET /api/v1/kb`, the catalog — select KBs by membership (`internal/kb` `memberKBPredicate`),
  not through the ladder. A superadmin (owner everywhere) and a system admin (admin on every
  public or shared KB) therefore see in them only the topics they are members of (the
  OpenAI-compatible model list also offers system admins the staged public topics, as before). Notifications go to members, never to a rung
  (except the system-admin reminders of public topics). Pinned by
  `TestSystemAdminReachesSharedKBWithoutListingIt` (`internal/kb`).
- The header search (`internal/globalsearch`) is built on `VisibleKBsCTE`, the ladder's SQL
  mirror, so it does find shared topics for a system admin, as it finds every topic for a
  superadmin.
- Leaving or losing a shared KB is the same for a system admin as for anyone else
  (`kbaccess.ReachableWithoutMembership` leaves the shared rung out — it lasts only while
  somebody else stays a member): their chats there cannot be kept, their stars and categories
  on it go, and an invite link still invites them.
- An unpublished public KB is readable through rules 1 to 3 (superadmin, system admin, or a
  member of any role). Catalog discovery is available to members while the topic is staged.
- Using a **published** public KB takes a membership, whatever the system role
  (`kbaccess.RequiresJoin`: published public KB and no active `kb_members` row). System admins
  and superadmins join like everyone else; without a row their rung lets them read and manage
  the topic (admin settings, `RequireKBRole(admin)`, `kbAdvancedChain`), not use it.
  `kbUseChain` (web chat, generate, export, research) returns `403 kb_join_required` then, and
  so do `POST /api/chats/{id}/branch` and OpenAI-compatible chat completions. A staged topic
  cannot be joined, so it requires no join: system admins use it through their rung.
- While a public topic is staged, a self-joined reader (`joined_public`, role `view`) keeps
  reading it and their chats but may not use it: `kbUseChain`, `POST /api/chats/{id}/branch`
  and OpenAI-compatible chat completions answer `403 kb_not_published_readonly`
  (`kbaccess.StagedReadOnly`, checked where `kb_join_required` is), and so does renaming
  such a chat (`PATCH /api/chats/{id}`); deleting it stays allowed, since it removes only
  the caller's own chat. Explicit members, KB
  admins and owners and system admins are unaffected — a system admin also when their row
  is a self-join (promoted after joining); the KB payload carries
  `chatReadOnly` so the web app shows the chat read-only. The `/api/v1` and MCP routes that
  use the KB (`POST …/chat`, `…/research`, `…/mcp`) refuse such a reader the same way
  (`kbaccess.RequireKBAgentUse`); their read-only listings (chats, messages) keep serving them.
  Atlas Agent chats are not read-only: they go on without the topic. It is not searched
  (`errTopicWithdrawn`), the agent is told that it is being revised (`topicWithdrawnInstruction`),
  and the web app says so above the composer. A published public topic the user has not joined
  (`kbaccess.RequiresJoin`, e.g. left with chats kept) is not searched or cited either
  (`errTopicNotJoined`): the agent recommends it and asks the user to join (`topicNotJoinedInstruction`).
  The Atlas Agent also searches the user's other topics (Atlas#357): `topic_search` lists the topics
  `kbaccess.UserVisibleKBsCTE` lets the user open, with `RequiresJoin` / `StagedReadOnly` decided in
  Go per row (withdrawn ones left out, unjoined ones only recommended), and every `kb_search` checks
  each topic as the attached one is checked. A source keeps its topic (`kbId`), and its citation
  rights are that topic's `seeCitations` for the reader.
- `knowledge_bases.republished_at` (migration 0156, set by a trigger, `republishedAt` on the KB
  payload) is when a topic that had been live was released again. Chats last used before that
  show a notice until the next message, and the Atlas Agent is told that its earlier answers there
  may be outdated (`topicUpdatedInstruction`). A first publication does not set it.
- The API-key surfaces under `/api/v1` and MCP accept implicit public view: they do not apply
  the join rule (`RequireKBAgentUse` = view role + the staged read-only refusal).
  `GET /api/v1/kb` combines all published public topics with the caller’s
  memberships and paginates the combined list.
- The web chat router (`?route=auto`) considers memberships because it moves the conversation
  into the selected topic before creating the chat; staged topics the caller only reads
  (`chatReadOnly`) are no candidates. Its pick must pass `kbaccess.MayUse` — the
  `kbUseChain` rule — before the chat row and the usage record; otherwise the turn stays on
  the requested KB. The Atlas#228 agent tools, `/api/v1` and MCP can reach unjoined public
  topics.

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
  so it changes neither the KB nor the caller's membership or filters.
- A preview is no membership: `RequireKBUse` and the branch route apply `RequiresJoin` in a
  preview too, so a system admin or superadmin without a row on a published public topic joins
  before chatting there, previewing or not. KB admins and owners hold a row and preview as before.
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

- `admin` and `owner` get everything (incl. superadmin, and a system admin on a public or shared
  KB).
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
- A link preserves an existing membership role. System admins with sufficient
  effective access keep their existing access — except on a published public topic, where
  using it takes a membership (`RequiresJoin`): there a system admin without a row is invited
  like everyone else. Their rung on a shared private topic counts for nothing here
  (`kbinvites.decide` does not load `Shared`): the link invites them too. A caller whose only role is implicit public view can redeem a view link
  and gain an explicit membership.
  Invite grants have `joined_public=false`; a self-joined reader is still offered the invite, and
  redeeming the link turns the self-join into the link's grant (role included).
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

`internal/kbvisibility`, `internal/kbcatalog`, `internal/kbcategories`.

- `knowledge_bases.visibility` (`private` | `public`) is the truth.
- `is_global` is a stored generated column (`visibility = 'public'`). No Go code reads it.
- A public KB has no owner. `knowledge_bases.created_by` keeps who created it (set on create, never by the owner trigger); the „Entdecken" join dialog names it and the KB admins.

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
  `VisibleKBsCTE`, `ManagesKBSQL`, `SharedSQL`, the KB list, the catalog (`joined`, `canOpen`,
  member count), `kbmembers.GetRole` (so leaving answers 404 and a grant over it is a new share),
  an invite link's resolve, the chat history's section and the notification candidates all apply
  `kbaccess.ActiveMemberSQL` — so access ends at the deadline itself; the hourly sweep only deletes
  the row. Ending the review (submitted, deadline, decision, withdrawal, direct publication) deletes
  only the row with its `review_id` (`kbvisibility.RevokeReviewGrantTx`). Every permanent grant —
  `/members`, an invite link, a pending invite, ownership transfer, unpublish — clears `review_id`
  and `expires_at`, so a role the owner gave the reviewer meanwhile stays. Those routes treat the
  review's access as a temporary membership (see "Storage"), so a reviewer is invited and added
  like a newcomer; the invite preview reads only an active row, so an expired reviewer sees a
  revoked link like an outsider. Removing the row also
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
  superadmins, system admins on a public or shared topic. `kbaccess.ManagesKBSQL` is the SQL mirror of that
  question (parity test `TestManagesKBSQLAgreesWithEffectiveRole` in `internal/globalsearch`).

**Feedback copies and freshness**

- The KB admin chain gates the owner feedback list and each frozen chat copy. A copy follows the rated conversation through the answer and keeps every source and `[n]` marker; `citationsHidden` says the reporter saw the answers without citations (no `seeCitations`). A technical report's copy is read by system admins, who need no role on the topic: when the reporter could not see citations it drops sources and markers as the reporter saw them, and also carries `citationsHidden`. Copies survive chat deletion and membership changes. Topic deletion removes the copies.
- The reporter’s name is visible only with consent. The owner endpoints carry no reporter user IDs. Technical feedback goes to the system-admin queue and never counts toward a topic’s publication checkup.
- Owners and KB admins set an update interval of 1–36 months. It is optional (`null` = no reminder) only on a private topic nobody else is a member of; a shared or public topic without a chosen value counts as 6 months and cannot clear it. An expert reviewer's temporary access does not make a topic shared for this rule. The latest completed or partial source ingestion is the freshness date. An overdue topic sends one reminder per ingestion period. System admins also receive public-topic reminders.

**Unpublish**

- Requires an explicit new owner.
- Revokes self-joined memberships still at `view`. Explicit viewer grants
  and higher roles persist. Chats are kept.
- `kbvisibility.Unpublish` is the only path that makes a public topic private, and it
  revokes them in the same transaction. Staging a public topic (the catalog toggle,
  `is_published = false`) does not revoke them: joined readers keep reading it and their
  chats, read-only, while it is staged (see the role ladder's consequences).
- The impact endpoint counts the memberships subject to revocation.

**Joining and leaving**

- `POST /api/kb/{id}/join` grants `view` on a published public topic and
  sets `joined_public=true`, for system admins and superadmins too (the reply's `role` is the
  effective role, `admin` / `owner` for them). An existing membership keeps its role and origin, except an expert
  review's temporary access (expired or not): it becomes the self-join, so it no longer ends with
  the review but, like any self-join, when the topic leaves `public`. Reviews belong to private
  topics and a direct publication ends them, so a join only meets such a row as a leftover; the
  backfill (0142) treats it the same way.
- `GET /api/kb/global` lists public memberships of every role, including staged topics.
  The route applies that filter to all system roles.
- `GET /api/kb/{id}/membership/impact` returns the caller’s chat count and `canKeepChats`.
  `POST /api/kb/{id}/leave` `{"deleteChats": bool}` removes the membership and keeps or deletes
  the caller's chats, ADK sessions and agent runs. `DELETE /api/kb/{id}/membership` always
  deletes them (the route's meaning before `/leave`).
- Keeping the chats takes a role after leaving (`EffectiveRole` without the member row, in the
  leave's transaction — `kbmembers.reachableWithoutMembership`): the chat history lists a chat
  only where its KB is visible (`VisibleKBsCTE`), so a chat kept on a private topic, or on a
  staged one the caller joined themselves, would vanish from every list and never be cleaned
  up. There `deleteChats: false` is `409 kb_leave_keep_unavailable` and nothing changes;
  `canKeepChats` on the impact endpoint gives the same answer up front (true on a published
  public topic, and for a superadmin everywhere; not for a system admin on a shared one).
- Retained chats can be read but not continued or branched without access: the branch route
  (`POST /api/chats/{id}/branch`) applies the `kbUseChain` rule to the parent's KB, the
  staged read-only rule included.
- Migrations 0141/0142 convert explicit public subscriptions and past non-preview
  chats on **published** public topics into viewer memberships where no membership exists
  (system admins too), except for a chat author who had opted out of the topic. Staged topics
  get none; automatic subscriptions alone grant none: someone who was only auto-subscribed and
  never chatted there loses the topic from their sidebar overview and finds it again in the
  catalog (joining brings it back).
  The converted subscription rows are removed; 0141's Down rebuilds them from the self-joins.
  The release needs a maintenance window: no previous image runs beside the new one.

**Catalog** (`GET /api/kb/catalog`)

- Lists published public KBs plus staged ones the caller is a member of.
  `joined` and `myRole` describe membership. `canOpen` is the join half of the `kbUseChain`
  rule (`kbaccess.EffectiveRole` + `RequiresJoin`, no ladder of its own): true for members, false
  for everyone else on a published topic — system admins and superadmins included, who join like
  everyone else. A self-joined reader of a staged topic has `canOpen` true: they open it
  read-only (`chatReadOnly` on the KB payload, not this flag). `isFavorite` describes the star.
- `q` is a literal substring (`pgxutil.EscapeLike`); a `category` that is no UUID is a 400.
- `joined=true`, `limit` and `offset` filter and page in SQL; `X-Total-Count` is the filtered size.
- Filter tabs: `kb_categories` / `kb_category_links`, single-select with a leftmost "Alle", read
  through the authentication-only `GET /api/kb-categories` (the `/api/admin/` twin is
  admin-only).
- System admins curate the category list; any KB admin assigns their own KB.
- Search spans `name`, `description` and `header_text`; the card shows `description` (the
  start page's) only — the legacy `header_text` is never shown.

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

- The star pins a visible topic to "Favoriten".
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
  list queries that skip the per-user subqueries and leave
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
- The catalog shows 8 cards, then "show more" adds 24 at a time, fetching the next server page
  (`limit`/`offset`) when the loaded ones run out. The „Beigetreten" chip asks the server for
  `joined=true`.
- `GET /api/kb/{id}` (`kbViewChain`) serves the catalog: a public KB that is not in the user's
  overview is absent from `GET /api/kb/global`, so opening one fetches the full row. Access is
  decided by `RequireKBRole(view)` alone.

## Agent library tools (Atlas#247)

The agent library tools of the agents release (`list_library`, `read_file`, `search_files`) decide access through `internal/libaccess` only: a library file through its owner (`userfiles.Store.Get`, owner-scoped), a topic copy through `kbaccess.ResolvePreviewCapabilities` — `seeSources` to list it, `previewSources` to read it, lowered by a preview chat's role. It holds no ladder of its own; `TestTopicCopyAgreesWithEffectiveRole` uses `EffectiveRole` + `CapabilitiesFor` as its oracle. Anything the caller may not reach is not found. `search_files` searches only topic copies the caller may list (`SearchableKBs`); there is no user-level index.
