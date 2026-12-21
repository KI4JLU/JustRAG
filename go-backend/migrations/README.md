# Migrations

Two independent goose trees:

- `main/` — the application database (users, KBs, files, messages, chats, KG, agents, …)
- `vector/` — the dim-keyed chunk tables (`document_chunks_2560`, `document_chunks_4096`, …)

`cmd/migrate` applies both; on a single-DB deployment it deliberately skips the
vector tree. Runs are serialized across replicas by a `pg_advisory_lock`, and
migrations are **up-only by design** — see `docs/runbooks/migration-rollback.md`
for the goose-CLI escape hatch when a rollback is genuinely required.

## Conventions

- **Numbered sequentially**, never renumbered once merged.
- **Idempotent**: `CREATE TABLE IF NOT EXISTS`, `ADD COLUMN IF NOT EXISTS`,
  `CREATE INDEX IF NOT EXISTS`. A re-run of an applied migration must be a no-op.
- **Comment the intent**, not the syntax — say what the column is for and which
  code path reads it.

## Adding an index to an already-large table

Goose wraps each migration in a transaction, and a plain `CREATE INDEX` takes a
`SHARE` lock that **blocks every write to the table for the duration of the
build**. On a small or brand-new table that is invisible. On a table that is
already large in production it is a write stall in the middle of a deploy.

Treat these as large and always index them concurrently:

| Table | Why it grows |
|---|---|
| `document_chunks_*` (vector tree) | one row per chunk per ingested file |
| `files` | one row per ingested document; RSS/Confluence/git sources add continuously |
| `messages` | one row per chat turn |
| `kg_entities` / `kg_edges` | knowledge-graph extraction fans out per chunk |
| `message_chunks` | answer→chunk links, one row per cited chunk per answer |
| `agent_decisions` | one row per orchestrator decision |

`CREATE INDEX CONCURRENTLY` cannot run inside a transaction, so the migration
must opt out of goose's wrapper with the `NO TRANSACTION` directive on the very
first line (`vector/0009_mrl_backfill.sql` is an existing example of the
directive, used there for batched `COMMIT`s):

```sql
-- +goose NO TRANSACTION
-- +goose Up

-- Concurrent build: `files` is large in every production deployment, and a
-- plain CREATE INDEX would hold a SHARE lock — blocking ingest writes — for
-- the whole build. CONCURRENTLY trades a second table scan for no write lock.
CREATE INDEX CONCURRENTLY IF NOT EXISTS files_some_column_idx
    ON files (some_column);
```

Two consequences of `NO TRANSACTION` worth knowing before you use it:

1. **No automatic rollback.** If the migration contains several statements and
   one fails, the earlier ones stay applied. Keep such migrations to a single
   index build where possible.
2. **A failed concurrent build leaves an `INVALID` index behind.** It is not
   used by the planner but still costs write overhead. Detect and clean up:

   ```sql
   SELECT c.relname
   FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
   WHERE NOT i.indisvalid;

   DROP INDEX CONCURRENTLY <name>;   -- then re-run the migration
   ```

   The `IF NOT EXISTS` in the migration makes the re-run safe.

For a new table created in the same migration, keep the plain in-transaction
`CREATE INDEX` — the table is empty and nothing else can be writing to it yet.

## Migration index (main DB)

What each notable migration adds. Keep this table current when adding one.

| # | Adds |
|---|---|
| 0007 | `content_hash` (cross-file ingest dedup until user-file-library phase 0; now within-batch only) |
| 0008 | `contextual_prefix` column (Anthropic-style enrichment) |
| 0042 | `agent_decisions` (admin metrics panel) |
| 0043 | `agent_decisions.tool_calls JSONB` (tool-mix telemetry) |
| 0044 | `kg_entities` + `kg_edges` (knowledge-graph extraction) |
| 0045 | `user_memory` (long-term per-user memory) |
| 0046 | `node_kind`, `tree_level`, `raptor_parent_id` (RAPTOR hierarchical indexing) |
| 0047 | `users.external_id` + unique partial index (OIDC `sub` linkage; legacy LDAP rows stay NULL) |
| 0048 | tabular schema + `tabular_catalog` (structured spreadsheet Q&A) |
| 0049 | `eval_golden_set_jobs` (async corpus → golden-set generation status) |
| 0052 | `message_chunks` (answer→chunk links for the online feedback loop) |
| 0054 | `files.error_stage` + `error_message` (ingestion error visibility + per-file/per-KB retry) |
| 0059 | `kg_communities` (GraphRAG community detection) |
| 0060 | `git_repo_sources` + `files.git_repo_source_id`/`git_file_path`/`git_blob_sha` (git repository ingestion) |
| 0064 | `kb_members` (four KB roles) + owner-mirror trigger; also **renames** `pending_kb_invites.permission` → `role` and widens its CHECK to allow `admin` |
| 0065 | `knowledge_bases.visibility` + `auto_subscribe`, `is_global` becomes a generated column; `kb_subscriptions`, `kb_categories`, `kb_category_links` |
| 0066 | `usage_events` (per-turn usage ledger across web / api_v1 / openai_compat / mcp) + backfill of historical web turns |
| 0067 | `kb_invite_links` (permanent, revocable KB invite links carrying a role) |
| 0068 | `sync_schedule` + `next_sync_at` on `rss_feeds` / `confluence_sources` / `git_repo_sources` (night-window sync scheduling; `poll_interval` / `sync_interval` left unread for a later cleanup release) |
| 0069 | `tabular_catalog` v2 columns (`sheet_index`, `region_index`, `sheet_kind`, `hidden`, `header_row`, `profile`, `column_stats`, `coercion_stats`) + `tabular_column_values` + `tabular_query_log` + `files.parse_report`/`stage_detail` (2026-09-04 spreadsheet-ingest rework, Phase 2) |
| 0070 | `eval_golden_sets.schedule`/`next_run_at` + `eval_runs.scheduled` (scheduled in-app eval runs) |
| 0071 | `files.published_at` (RSS + Confluence pages + git, **no backfill**) + `last_success_at` on `rss_feeds` / `confluence_sources` / `git_repo_sources` (freshness surface; four `ADD COLUMN IF NOT EXISTS`, no index) |
| 0072 | `ragas_samples` (+ a `(kb_id, sampled_at DESC)` index) + `messages.conflicts jsonb` + `files.injection_flag`/`injection_detail` (Wave-5 trust surfaces; one file, **no backfill**, no index on a pre-existing table) |
| 0073 | `agent_decisions.policy_rule` smallint (Wave 6, W6-R6 — which `chat_orchestrator_policy` rule, if any, pinned the turn's orchestrator; nullable, idempotent `ADD COLUMN IF NOT EXISTS`, **no backfill**) |
| 0075 | `files.uploaded_by` (uuid → users, `ON DELETE SET NULL`, **no backfill**, no index) — who added the file; exposed as `uploadedBy` on `GET /api/kb/{id}/files` for KB role ≥ edit |
| 0076 | `user_files` (per-user library, `UNIQUE (owner_user_id, sha256)`) + `users.file_quota_bytes` + `files.user_file_id` (both FKs `ON DELETE RESTRICT`; user-file library phase 1) |
| 0077 | `files_user_file_kb_uidx` — unique partial index `files(user_file_id, kb_id)`, `NO TRANSACTION` + `CREATE INDEX CONCURRENTLY` |
| 0078 | `files_uploaded_by_idx` — partial index `files(uploaded_by)`, `NO TRANSACTION` + `CREATE INDEX CONCURRENTLY` |
| 0079 | `files.index_fingerprint text NULL` (user-file library phase 2; no index, no backfill) |
| 0080 | `kg_extraction_cache` (per-library-file raw KG extraction output; `user_file_id` FK `ON DELETE CASCADE`; no backfill) |
| 0081 | `chats.kb_id` DROP NOT NULL + `chat_file_refs` (library chat file selection; `ON DELETE CASCADE` both FKs); Down deletes all `kb_id IS NULL` chats (user file library phase 3) |
| 0082 | `adk_sessions` / `adk_events` / `adk_app_states` / `adk_user_states` (ADK bridge session store; used by the agent chat since Phase 2) |
| 0083 | `agent_runs` (ADK/AG-UI run lifecycle, one open interrupt per thread, 24 h interrupt expiry; used by the agent chat since Phase 2) |
| 0084 | `pg_trgm` extension + GIN trigram indexes on `knowledge_bases.name`/`description`/`header_text`, `files.name`, `chats.title` (global search, fuzzy matching; `NO TRANSACTION`, `CONCURRENTLY`). **Needs the CREATE privilege on the database** for `CREATE EXTENSION pg_trgm` (trusted extension, no superuser) — else an operator creates the extension once and re-runs. Run a **single** `cmd/migrate`: a second one waiting on the advisory lock deadlocks against the concurrent build and is aborted |
| 0085 | `messages_content_fts_idx`, a GIN expression index on `to_tsvector('simple', left(content, 100000))` (global search, message full text; `NO TRANSACTION`, `CONCURRENTLY`; `internal/globalsearch` repeats the expression exactly) |
| 0086 | `kb_favorites`, `kb_user_categories`, `kb_user_category_links` (per-user topic filters; no backfill, three new tables only) |
| 0087 | `kb_invite_link_redemptions` (one row per invite link and person; `redemption_count` now counts people, not visits; no backfill) |
| 0088 | `owui_knowledge`, `owui_files`, `owui_knowledge_files` + usage surface `owui_compat` (ILIAS Open WebUI surface; no backfill) |
| 0089 | `knowledge_bases.viewer_see_sources` / `viewer_download_sources` / `viewer_see_citations` (default **false**) + `editor_see_sources` / `editor_add_sources` / `editor_download_sources` / `editor_see_citations` (default **true**) — per-KB source permissions; the defaults apply to existing KBs too (viewers of published global KBs lose source list, downloads and citations until a KB admin re-enables them — release upgrade note); catalog-only `ADD COLUMN`, no backfill, no index |
| 0090 | `user_files.scope` (`library` \| `chat`, default `library`; catalog-only) + `message_attachments(message_id, user_file_id, position)` (both FKs `ON DELETE CASCADE`) + `ai_models.context_window` (nullable) — chat attachments as context; no backfill |
| 0091 | `chats.branched_from_chat_id` (nullable uuid, no FK, catalog-only) — the chat a branch was copied from (`POST /api/chats/{id}/branch`); no backfill |
| 0092 | `knowledge_bases.behavior` (jsonb, NULL = not customized: the KB answers from `system_prompt` byte for byte) + `chats.role_id` (text, no FK — the role a chat was started in) — roles and rules (`internal/kbbehavior`); `system_prompt` stays the storage of the legacy role's prompt; catalog-only `ADD COLUMN`s, no backfill |
| 0093 | `knowledge_bases.start_page` (jsonb, NULL = default start page; `internal/kbstartpage`) + `kb_categories.color_slot` (smallint, CHECK 1–9; existing categories backfilled in display order — a handful of rows) |
| 0094 | `kb_settings_versions` (new table): version history of the assistant settings — full snapshot + field changes per save/restore, `UNIQUE (kb_id, number)`, newest 200 kept per KB (`internal/kbassistant`) |
| 0095 | `role_templates` (new table): the catalog's template roles, curated in „Vorlagen" › Rollen — texts de/en, icon, cover gradient, `disabled`, one `is_default` (partial unique index); empty until the first server/worker seeds it from the code's roles (`internal/kbbehavior`) |
| 0096 | `kb_categories.color` (nullable `#rrggbb`, lowercase, CHECK): a category's freely picked colour; NULL keeps the 0093 palette slot (`internal/kbcategories`) |
| 0097 | `role_templates.start` (jsonb, NULL = input field): how a template's chat starts — input field, instruction or file upload, texts de/en; a KB without its own start for the role uses it. |
| 0098 | `ai_models.is_default` (boolean, default false) + five partial unique indexes `ai_models_one_default_{chat,embedding,rerank,tts,stt}` (one default per provider and kind): the model a KB without an override uses (`internal/ai` resolver, `internal/adminconfigs`). Backfill marks the row the old unordered query returned first (heap order), so the effective defaults do not change; idempotent. |
| 0099 | `user_policy_acceptances` (new table): one row per user and accepted usage-policy version, `PRIMARY KEY (user_id, policy_version)`, `ON DELETE CASCADE`; nobody is asked until an admin sets `policy_acceptance_version` (`internal/policyaccept`) |
| 0100 | Data: the default role templates `chat` (default), `summary`, `filecheck`, `it` — every prompt opens „Du bist {{assistant_name}}, …"; replaces the Go startup seed. Unedited shipped rows are updated (an edited one keeps its texts), `summary`/`filecheck`/`it` get their start while they have none; `research`/`tutor`/`admin`/`editor` are deleted, edited or not — topics and chats in one fall back to `chat` (start page cards go on read); `chat` becomes the default unless an admin chose a kept one; admin-created templates stay. Positions: the default first, then `chat`, the rest Pinned to `kbbehavior.BuiltinTemplates` by an integration test |
| 0101 | Data: every KB gets an explicit `behavior` — a pre-roles `system_prompt` becomes the own role `legacy` („Eigene Rolle", no rules; answers with that prompt byte for byte, followed by the former identity line „Du bist {{assistant_name}}, …"), none the default template role; an empty `legacy` role (no prompt, no name or description beyond a former default or the KB name, no rules, no start page card) is dropped. `kb_settings_versions` stay as written |
| 0102 | `messages.trajectory` (nullable jsonb, catalog-only `ADD COLUMN`): an AI answer's agent steps as streamed (`agentTrajectory` events + a `reasoning` position marker), returned by the messages endpoints so the steps survive a reload (`internal/chat/trajectory_record.go`); no backfill |
| 0103 | `kb_user_order` (new table): each user's drag order of the topic views `my` / `shared`, one `uuid[]` per `(user_id, view_name)` (`CHECK` on the two names), rewritten by every save; `user_id` `ON DELETE CASCADE`, the ids carry no FK — a deleted KB's id stays until the next save (`internal/kbfilters`) |
| 0104 | Deletes the `site_configs` rows of settings nothing reads any more: `logo_path` (the uploaded system logo is gone, the web app builds logo and title from `institution_name` / `system_name`, else `APP_NAME_PREFIX` / `APP_NAME_PRODUCT`), `chat_footer`, `kb_header`, `imprint`, `example_prompts` (removed from the admin settings) and `web_proxy` (never read), plus `system_name`, whose meaning changes from the whole app name to its second part. Uploaded files under `uploads/logo/` stay on disk; a global KB's own `header_text` / `example_prompts` columns stay; idempotent |
| 0105 | Chats kept at hand in the history. `chat_sections` (new table): a user's own sections, `user_id` `ON DELETE CASCADE`, `position` (`integer`, nullable) — the section's place in the owner's order (`PUT /api/chat-sections/order`). On `chats`: `pinned_at` (`timestamptz`, nullable) — when the owner pinned or filed the chat (`PUT` / `DELETE /api/chats/{id}/pin`); `section_id` (nullable FK to `chat_sections`, `ON DELETE SET NULL`) — the section it is filed in, `NULL` for the built-in "Angepinnt"; `pin_position` (`integer`, nullable) — its place in that section's drag order (`PUT /api/chats/pin-order`). Returned as `pinnedAt` / `sectionId` / `pinPosition` by the chat lists. Display state; one partial index `chats_section_id_idx` for the foreign key (deleting a section must not scan `chats`); no backfill (`internal/chat`) |
| 0106 | `kb_invite_links.revoked_at` (`timestamptz`, nullable, `NULL` = active): revoking a link sets it instead of deleting the row, so a link placed on a website keeps resolving to its KB (`GET /api/invites/{token}`); redeem refuses a revoked link, the admin list hides it. Links revoked before this migration were deleted and stay gone; no backfill (`internal/kbinvites`) |
| 0107 | `knowledge_bases.viewer_preview_sources` (default `false`) and `editor_preview_sources` (default `true`): the in-app source preview without download. `previewSources` = see AND (preview OR download), so the download flag keeps granting the preview and no backfill is needed. Not a protection: the preview still hands the file to the browser (`internal/kbaccess`, `GET /api/files/{id}/preview`) |
| 0108 | `chats.preview_role` (`varchar(10)`, nullable, `CHECK IN ('view','edit')`): the role a KB admin or owner previewed the KB as when they started the chat (`X-KB-Preview-Role`); later turns and message reads are served as that role, capped at the reader's current role; branches keep it. `NULL` for an ordinary chat; catalog-only `ADD COLUMN`, no backfill (`internal/chat`, `internal/kbaccess`) |
| 0109 | `notifications` (one row per recipient: `type`, `data` jsonb, optional `kb_id`/`file_id`/`chat_id`/`actor_id`, `read_at`, `coalesce_key` with a partial unique index on unread rows), `notification_broadcasts` (one row per broadcast key, so a fan-out happens once across replicas) and `notification_preferences` (per user and type: `in_app` \| `email` \| `off`). New tables only, no backfill; the worker deletes entries older than 90 days (`internal/notifications`) |
| 0110 | `notification_broadcasts.type`, `.data` (jsonb), `.recipients`, `.withdrawn_at`, `.deleted_at` and the table `notifications_withdrawn` (a withdrawn announcement's entries, kept for publishing again): what a broadcast said and how many users it reached, kept with the never-pruned record for the admin's announcement history (`GET /api/admin/announcements`); backfilled from one of each broadcast's rows, else from its key (`announcement:` / `release:<version>`), `recipients` left NULL for old broadcasts; indexes `notifications(broadcast_id)` (partial, CONCURRENTLY — the file is NO TRANSACTION) and `notification_broadcasts(created_at DESC, id DESC)` |
| 0111 | `users.disabled_at` (`timestamptz`, nullable): set while an admin has disabled the account — no login by any method, API keys refused. `user_password_tokens`: one-time setup/reset links from the admin users panel (`token_hash` = SHA-256 of the link token, `purpose` `setup`/`reset`, `expires_at`, `used_at`, `created_by` → users `ON DELETE SET NULL`), partial index on a user's open links. Catalog-only `ADD COLUMN`, new table, no backfill (`internal/adminusers`, `internal/authhandler`, `internal/localauth`) |
| 0112 | Partial indexes for sidebar history by user. Plain chats support both `(updated_at, id)` and `(created_at, id)` seeks. Kept chats support the first page’s capped activity order. Built concurrently (`internal/chat`). |
| 0113 | `users.session_version` (`bigint NOT NULL DEFAULT 0`): the generation of a user's sessions. Tokens carry it (JWT claim `sv`) and the auth middleware accepts one only while it equals the row's value; a password set or change, role change, rename, disable, OIDC back-channel logout and a seed run that changes the account raise it in the change's own statement or transaction. Plus the `BEFORE UPDATE` trigger `users_bump_session_version_trg` (function `users_bump_session_version()`): an UPDATE that changes `password_hash`, `role`, `username` or sets `disabled_at` (NULL → set) without changing `session_version` itself raises it by one, so writers that do not bump (a previous server version during a rolling upgrade, ad-hoc SQL) revoke too; the application's explicit bumps make it a no-op, profile fields, enable, `external_id`/`auth_method` leave it. Existing rows and tokens from before (no `sv`) count as 0. Catalog-only `ADD COLUMN` with a constant default, no index (read by primary key) (`internal/auth/session_version.go`) |
| 0114 | Translator glossaries and their sharing. `glossaries` (name, description, `category`, `visibility` `private`\|`global`, `entries` jsonb), `glossary_members` (the sole authority for the roles `viewer`/`editor`/`admin`/`owner`, primary key `(glossary_id, user_id)`, one owner per glossary through the partial unique index `glossary_members_owner_uniq`), `glossary_pending_invites` (invites for usernames without an account, applied at the person's next LDAP or OIDC login; a local account of the same name does not claim them), `glossary_invite_links` (permanent, revocable via `revoked_at`) and `glossary_invite_redemptions` (one row per link and person). All new tables carry user FKs and are listed in `internal/cascade`. No `organization` level: JLU RAG has no groups (`internal/glossaryaccess`, `internal/glossarymembers`, `internal/translator`) |
| 0115 | The JLU Dictionary as a global glossary (id `b7c1f5a2-3d4e-4f60-9a1b-2c3d4e5f6a70`, name „JLU Dictionary", `visibility` `global`): 410 German → English pairs of the university's terms, in `entries`. Data only, `ON CONFLICT (id) DO NOTHING`; down deletes the row. No owner yet: `migrate.Seed` makes the oldest superadmin its owner while it has none (`internal/migrate`, `internal/translator`) |
| 0116 | `user_file_folders` (owner, optional parent, name unique per level case-insensitively) and `user_files.folder_id` (nullable, `ON DELETE SET NULL`, partial index): folders of the user file library. Owner scoping, cycle check and "delete moves contents up" live in `internal/userfiles`; `cascade.DeleteUser` deletes the folders explicitly (`internal/userfiles`, `internal/cascade`). 0116 and 0117 are taken by the notifications and chat-history branches |
| 0117 | Replace a library file with a newer version (Atlas#242): `user_files.replaces_id` (nullable self-FK, `ON DELETE SET NULL`, "this file replaces that one"), `files.pending_replace_of` (nullable FK to `files`, `ON DELETE SET NULL`: the old copy a new topic copy takes the place of, removed by the worker once the new copy is indexed) and `files.replace_delete_old` (bool, default false: that swap's intent to delete the old library file once unused). All catalog-only `ADD COLUMN`s (`internal/userfiles`, `internal/files`, `internal/worker`) |
| 0118 | Citations of a replaced source (Atlas#242): `file_replacements` (`old_file_id` PK, `kb_id` FK `ON DELETE CASCADE`, `new_file_id`, `old_user_file_id` FK to `user_files` `ON DELETE SET NULL`, `old_name`, `old_mime`), one row per copy a replace removed, written in the transaction that deletes the copy. An old citation opens the old version while that library file exists, else the copy that took its place (records forwarded to the latest copy). Indexes on `kb_id`, `new_file_id` and the partial `old_user_file_id`; the FKs briefly take SHARE ROW EXCLUSIVE locks on `knowledge_bases` / `user_files` (`internal/files`, `internal/cascade`) |
| 0119 | Partial index `files_pending_replace_of_idx` on `files (pending_replace_of)`, `CONCURRENTLY` (`NO TRANSACTION`; run a single `cmd/migrate`): one pending successor per copy and the 0117 FK's `SET NULL` without a scan of `files` |
| 0120 | Prompt-injection verdict per library file (Atlas#246): `user_files.injection_flag` (`boolean NOT NULL DEFAULT false`) and `injection_detail` (`jsonb`, NULL = never screened, `{screened_at}` = clean, with `rule` = flagged), catalog-only. Written once when the file is first parsed; topic copies, chat attachments, library chat and the publish screen read it (`internal/libscreen`). 0113 is taken by the notifications branch |
| 0121 | Facts per library file (Atlas#244): `user_files.token_count`, `page_count`, `summary` (nullable, no default, catalog-only). Counts recorded when a topic ingest or a chat read parses the file, the summary by the fast tier in the background after a topic ingest (`internal/libfacts`); filled on the next parse, no backfill job |
| 0122 | `user_files.origin` (`varchar(10) NOT NULL DEFAULT 'upload'`, `CHECK IN ('upload','text','url','crawl')`): where a library file came from, set at creation, returned as `origin` (the library's „Web" filter). Backfilled from the oldest text/url/crawl topic copy; a file without one stays `upload`. The CHECK and the backfill read `user_files` once under the `ALTER`'s lock (`internal/userfiles`, `internal/cascade`) |
| 0123 | `web_crawls` (`kb_id` → KB, cascade; `start_url`, `created_by`, `created_at`): one row per crawl a topic ran (`POST /api/kb/{id}/add-sources` with `crawl.startUrl`); `files.web_crawl_id` (→ `web_crawls`, `ON DELETE SET NULL`) on each page copy. `user_source_folders` (`owner_user_id`, `kind` rss/confluence/git/crawl, `source_key`; PK of the three; `folder_id` → `user_file_folders`, cascade): the folder a user put a synced source in. The library lists each synced source as one entry (`GET /api/library/sources`); pages crawled before have no crawl (`internal/files`, `internal/userfiles`) |
| 0124 | `files_web_crawl_id_idx` on `files (web_crawl_id) WHERE web_crawl_id IS NOT NULL`, built `CONCURRENTLY` (`NO TRANSACTION`) |
| 0125 | Web sources: `web_crawls` gets `kind` (`crawl` \| `page`, a single fetched page), `sync_schedule`, `status` (`active`/`paused`/`syncing`/`error`), `last_synced_at`, `next_sync_at`, `sync_started_at` and the partial `web_crawls_due_idx`; synced by the `web-source-sync` job and the night sweeper (`internal/files/web_sync.go`) |
| 0126 | `chat_turns` persists per-user admission, answer placeholders, lease and cancel state, projected checkpoints, post-response replay and per-chat completion revisions. AI messages save turn status and failure reason for reads and branches. Adds global async chat settings and indexes for active turns, expired leases and chat history (`internal/chatturn`). |
| 0127 | Links detached ADK runs to their chat turns and approval predecessors. Adds checkpointed AG-UI replay state and settles the linked ADK run on cancellation, failure, or lease recovery. |
| 0128 | Stores the highest acknowledged completion revision and the manual unread flag for each user and chat. |
| 0129 | Links inline agent runs to their stored question via `agent_runs.question_message_id` (nullable FK, `ON DELETE SET NULL`, partial index). Existing runs retain a null link. |
| 0130 | Confluence sources outlive their connection: `confluence_sources.connection_id` nullable and `ON DELETE SET NULL` (was `NOT NULL … CASCADE`, which deleted every source and file when the connection or its user was removed), new `owner_user_id` (backfilled from the connection, `SET NULL` on user delete) so a new connection of that user re-attaches the orphans, partial `confluence_sources_orphans_idx`, an insert trigger that fills `owner_user_id` from the connection (rolling upgrades), and the library folder keys of Confluence sources rewritten from connection- to owner-based (`internal/confluence`, `internal/userfiles`) |
| 0131 | Confluence source names: `confluence_sources.space_name` (the space's name, refreshed by every sync) and `display_name` (a name the user gave the source); the source reads as display name, else root page title, else space name, else space key (`internal/confluence`, `internal/userfiles`) |
| 0132 | Deletes the stored per-KB overrides of `chat_corpus_table_model`, `tabular_profile_model` and `chat_tabular_router_model`; a KB has no model of its own (the `knowledge_bases` model columns stay until a later migration drops them). |
| 0133 | Web research reports become library sources (Atlas#314): `user_files_origin_check` adds `research` (dropped and re-added in one transaction; re-checks the small `user_files`), and `research_runs` holds one row per run — the run's identity while it works (status `running`/`complete`/`cancelled`/`failed`, latest `progress`) and then its report's metadata (`goal`, `mode`, `language`, `source_urls`, `user_file_id` → `user_files` cascade, `replaces_user_file_id` set null, `kb_id` set null with the topic, `legacy_chat_id` unique for the backfill of old research chats). `internal/research`, `internal/files/research_source.go`, `internal/cascade` |
| 0134 | `research_runs.started_at` (nullable): when a worker last began the run. A running run counts as gone once `COALESCE(started_at, created_at)` is older than the job timeout plus 30 minutes. `internal/research/runs.go` |
| 0135 | Independent pasted-text copies use their own id in `user_files.separate_copy_id`. The expanded owner/hash uniqueness constraint treats ordinary NULL slots as equal. A concurrent build and brief atomic swap retain the conflict target used by older binaries. The `ordinary_user_file_hashes` view resolves ordinary deduplication and lets a replay skip the index build. Deploy updated hash readers before enabling the new UI choice. Older readers can select either row once independent copies exist. |
| 0136 | Topic publication and group feedback (Atlas#162): `kb_ratings` (one 1..5 rating per person and topic, PK `(kb_id, user_id)`, surrogate `id` the owners see), `kb_feedback_resolutions` (how an owner closed feedback: `action`, `note`, `notified`), `kb_publication_proposals` (one open proposal per topic through a partial unique index; `status` `submitted`\|`in_review`\|`review_requested`\|`accepted`\|`declined`\|`withdrawn`; `new_category`, the chosen category, linked on accept) and `kb_publication_reviews` (expert reviews; `granted_access` = the request added a view membership that ends with the review). `kb_members` gets `review_id` (FK to the review, `ON DELETE CASCADE`, partial index) and `expires_at` (`CHECK` both or neither): the temporary view membership a review grants, ignored by kbaccess once `expires_at` has passed; small table, added in the transaction. `messages` gets `feedback_reason`, `feedback_shared` (catalog-only) and `feedback_resolution_id` (FK added `NOT VALID`: every existing row is NULL), `message_feedback_events` gets `reason`, `shared`, `knowledge_bases` gets `rating_reminded_at`. All new tables are in `internal/cascade` (`internal/kbfeedback`, `internal/kbpublication`) |
| 0137 | Partial indexes `messages_feedback_chat_idx` on `messages (chat_id, feedback_updated_at) WHERE feedback IS NOT NULL` (the owner feedback view) and `messages_feedback_resolution_idx` on `messages (feedback_resolution_id) WHERE … IS NOT NULL` (the FK's `SET NULL` on a topic delete), `CONCURRENTLY` (`NO TRANSACTION`; run a single `cmd/migrate`). |
| 0138 | Frozen chat copies and technical reports (Atlas#162). `NO TRANSACTION`: each statement commits on its own, so the `ACCESS EXCLUSIVE` lock of the catalog-only `messages` change ends with it; re-run `cmd/migrate` after an interruption (every statement is idempotent). Adds `messages.feedback_named` and `answer_diagnostics`, `message_feedback_events.named` and `technical_kind`, and `knowledge_bases.update_interval_months` (defaults to 6; its `CHECK` 1–36 is added `NOT VALID` and validated by a separate statement) and `update_reminded_at` (the ingestion time covered by the most recent reminder; backfilled for public topics already past their interval, so the first sweep does not send every system admin one reminder per stale public topic). `kb_feedback_snapshots` stores transcript JSONB by rated message and audience without a chat/message FK, `kb_answer_feedback` merges owner copies with live legacy and unshared feedback, and `tech_reports` links admin copies to `tech_report_groups`. New indexes are on empty tables. Snapshots cascade on topic deletion and keep their text when a reporter account is deleted. |
| 0139 | `role_templates.rules` (nullable jsonb): a role template's rule set — catalog rule switches and its own rules in both languages — edited in „Vorlagen"; NULL = the catalog's default rules, as before. `internal/kbbehavior` (`TemplateRules`, `RulesFor`) |
| 0140 | `knowledge_bases.update_interval_months` becomes nullable without a default (Atlas#162): NULL = no freshness reminder and no due date, allowed only on a private, unshared topic; a shared or public topic without one counts as 6 months (`notifications.UpdateIntervalSQL`). Clears 0138's unchosen default of 6. Also `tech_report_groups.read_at` (nullable): read for all system admins at once, unset by a new report in the group. Down restores 6 and `NOT NULL` and drops `read_at` |
| 0141 | Public topic membership and usage, schema half (Atlas#145). **Needs a maintenance window:** stop every server and worker of the previous image before `cmd/migrate`, start the new image only after it has finished (0142 included) — no compatibility triggers for a mixed rollout. One short transaction, no history scan: `kb_members.joined_public` (self-joined viewers; `CHECK` that a row is never also an expert review's access from 0136, added valid — `kb_members` is small), `knowledge_bases.created_by` (keeps the creator past publishing; backfilled from the owner, else the earliest admin — `knowledge_bases` is small), `kb_usage_daily` with insert triggers on `chats`/`messages` (a message dated before its chat is a branch copy and not counted), and 0142's progress row `kb_topic_join_backfill` with `counted_before`, the cutoff (taken after the triggers exist) between 0142's history count and the triggers'. Legacy `kb_subscriptions`, `knowledge_bases.auto_subscribe` and the progress table stay until a follow-up migration drops them. Down (also in a maintenance window): self-joined viewers become `subscribed` rows again and lose their view row, then the schema goes |
| 0142 | Public topic membership and usage, history half (`NO TRANSACTION`, same maintenance window): one `DO` block that `COMMIT`s every batch of at most 1000 rows, also inside one large topic. Subscriptions by `(kb_id, user_id)`: an explicit subscriber of a **published** public topic becomes a self-joined view member and the subscription row goes (staged topics keep theirs, get no membership; system admins join like everyone else). Chats by `id`: the author of a non-preview chat on a published public topic becomes one too, unless they had opted out of it (`opted_out` row); chats go into the day counters. Messages by `id` on their own cursor (bounded batches however long a chat): into the day counters. Chats and messages only before 0141's `counted_before`, so a run after the new image started counts nothing twice and re-joins no one who left. Never over an existing row except an expert review's access, which becomes the self-join. Resumable: each batch commits with its progress key, so a run cut short by `cmd/migrate`'s 5-minute deadline keeps what it did — run `/app/migrate` again before starting the new image. `done_at` is the completion marker: a repeated run is a no-op. Down is empty (0141's Down) |
| 0143 | `usage_events (user_id, kb_id, created_at DESC)` index (`CONCURRENTLY`, `NO TRANSACTION`) for the caller's own last use of each topic in the KB list (`myLastActivityAt`, the card's „Genutzt"). A failed build leaves an INVALID index — drop it before the re-run (recovery note in the file); run a single `cmd/migrate` instance |
| 0144 | `role_templates.requires_reasoning boolean NOT NULL DEFAULT false`: a template whose every answer thinks, whatever the turn's reasoning toggle says (`kbbehavior.RequiresReasoning`); a KB's own roles carry the same flag in `knowledge_bases.behavior` (`customRoles[].requiresReasoning`). Constant default, no rewrite |
| 0145 | Adds nullable `chats.harness_agent_id` (text, independent agent identifier). The existing `chats.agent_id` UUID FK belongs to the legacy editor. Seeds global `agent_chat_enabled=false`. |
| 0146 | Independent chats store tool allowances, model steps and the limit that paused them. Turns store private code continuation data and the reached limit. The orphan sweep checks output references from interrupted runs and running resumes. Seeds global `agent_chat_allow_chat_approval=true`. |
| 0147 | Creates `harness_agent_settings` keyed by the built-in agent ID. A saved row overrides name, description, optional step limit and availability. |
| 0148 | Atlas Git plugin registrations, immutable snapshots, endpoint-bound connector settings with a definition ID for approvals, caller switches, per-chat child steps and protocol events. Stores encrypted repository and webhook credentials, nightly schedule, activation policy, revision source/validation metadata and last sync outcome. Seeds the empty global source allowlist. |
| 0149 | Adds `tool_levels` (tool → `allow` / `ask_chat` / `ask` / `block`) and `web_options` (caps, domain lists, location of `web_search` / `web_fetch`) to `harness_agent_settings`; both default `{}` (code defaults). |
| 0150 | Uploaded Atlas plugins: `harness_plugins.repository_url` and `branch` become nullable (NULL = uploaded zip, no Git source); a check keeps the Git-only settings (credential, webhook, nightly sync, auto-activation) at their defaults for such a plugin. |
| 0151 | Creates `harness_workspace_files`: the text files and directories of each agent chat's `/workspace` (one row per entry, path relative and in collation `C`, generated `size` in bytes), deleted with the chat. The quotas are checked in `internal/chat/agentchat_workspace.go`. |
| 0152 | Adds `harness_plugins.platform_key`: the folder name of a skill that ships with Atlas (`internal/agentplugin/platform`), unique, NULL for every other plugin. The server writes these rows at startup. |
| 0153 | Data: raises `chat_turn_max_runtime_agent_seconds` from its old default 1200 to 3600; another value stays. |
| 0154 | Adds `chats.turn_revision_floor`: the highest completion revision of a turn a retry removed, so revisions never go back. Catalog-only, no backfill. |
| 0155 | Creates `harness_saved_results`: one small row per agent tool result whose full text is kept in the object storage (`agent-results/`). `chat_id` is `ON DELETE SET NULL` on purpose: such a row marks a file that is still to be deleted (`internal/agentresults`). |
| 0156 | Adds `knowledge_bases.unpublished_at` / `republished_at` and the trigger that sets them: when a public topic went offline and when it was released again (the notice in older chats). Dates topics that are offline now and were live before (a self-join or an accepted proposal); one without either shows no "updated" notice on its next release. |
| 0157 | Adds `agent_chat_topics`, an agent chat's topic set (who added each topic, and when the user stopped using it), and moves every agent chat tied to a topic (`chats.kb_id`) into it: the tie is cleared, so a topic's state no longer hides an agent chat. |
| 0158 | Adds `chats.view_state` (jsonb, nullable): how the owner left a chat on screen — its side panel and details card — written by `PUT /api/chats/{id}/view-state`. Metadata-only `ALTER`, no rewrite. |
