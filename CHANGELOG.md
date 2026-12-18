# Changelog

All notable changes to JustRAG are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); the project uses
CalVer `vYY.M.N` (year, month, a counter that restarts every month) since
the release after `v0.11.2`; earlier releases used SemVer `0.x`. A version
number carries no compatibility promise.

Releases may carry a hand-written **⚠ Upgrade notes** block recording
migrations, changed `site_config` defaults, and re-ingest requirements.
Those are not generated — a release whose notes list a migration has **no
one-step rollback** (`cmd/migrate` is up-only).

## Unreleased

### ⚠ Upgrade notes

- **Migration 0143** (#336): an index on `usage_events`, built `CONCURRENTLY` outside a transaction; it takes a while on a large table. Run a single `/app/migrate` before the new image starts. If it is interrupted, drop the invalid index first (`DROP INDEX CONCURRENTLY usage_events_user_kb_created_idx;`), then run it again.
- **Migration 0144** (#346): `role_templates.requires_reasoning`, a new column with a constant default; no table rewrite. Run it before the new image starts: the new code reads the column. It is off for every role, and until the role editor has a switch it is set through the API (`docs/api-contracts/role-requires-reasoning.md`).
- **Non-streaming answers with reasoning on** (#346; web chat API, `/api/v1`, `/owui`) now really ask the model to think, within the ~4096-token budget. With a model that only thinks when told to, such requests take longer than before.
- **System admins reach shared private topics** (#350): the system role `admin` now gives the admin role on every private topic that has a member besides its owner, without joining it. System admins can open and change such topics, see and download their sources, manage their members and chat in them, and the header search finds them; their own topic lists stay as they were. Inviting a system admin as a viewer therefore makes them an admin of the topic, and their ratings and feedback no longer count there. Private topics nobody shares stay closed to them. Once a topic is no longer shared, a system admin without a membership no longer sees their chats in it; the chats stay stored. Check who holds the system role `admin` before the deploy, and tell topic owners if your privacy rules ask for it.
- **Git sources: files disappear and others are indexed again at the next sync** (#341, #342), also when the repository has no new commit. Nightly sources do this in the first sync window after the deploy, `manual` ones when someone syncs them. No migration, no flag.
  - **Removed from the topic:** dotfiles and dot-folders (`.github/`, `.gitlab-ci.yml`, …) and `README`, `CHANGELOG`, `LICENSE` and `CONTRIBUTING` files in any folder and letter case, including variants like `README_en.md`. Folders such as `docs/contributing/` stay. To keep such a file, add a `.atlasignore` (gitignore syntax) with e.g. `!README.md` to the repository root **before the deploy**; the same file excludes further paths. A `.atlasignore` over 64 KiB fails the sync.
  - **Indexed again, once:** Markdown files with HTML comments (now stripped) or YAML front matter (now a readable list: `- Kategorie: …`, `- Stichwörter: …`). They go through embedding and, where enabled, contextual enrichment and KG extraction again, so plan for the model load with large repositories. They get new file ids: eval golden sets that name files of a Git source by id need an update.
  - Tell the owners of topics with a Git source before the deploy. To see which are affected: `SELECT kb_id, repo_url, sync_schedule FROM git_repo_sources;`
- **Usage-policy notice** (#347, #348): users who accepted an earlier version are now told that the documents changed. When you raise `policy_acceptance_version`, also set the new optional `policy_acceptance_change_note` (Admin → Einstellungen, at most 1000 characters), and replace or clear it with every further version.
- **Translator start language** (#357): `translator_default_target_lang` no longer has an effect in the web app, and the admin setting is gone. Each user starts with the language opposite their interface language (German → English, English → German) or with a target they starred, remembered in their browser.
- **Agent mode for document checks** (#364, `chat_topic_agent_enabled`, default off): in a topic chat with an attached document an agent reads the document, computes with code and marks amounts no code produced. It needs `chat_code_exec_enabled`, `SANDBOX_URL` and `SANDBOX_TOKEN`. The chat turn budget does not apply to it: a turn stops after 1200 s (`chat_turn_max_runtime_agent_seconds`).
  - Do not set `OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT`, or `ADK_TELEMETRY_SCHEMA_VERSION_OPT_IN` to `1` or `otel_semconv_1_36`: they can export document content.
  - The AG-UI agent chat (`chat_agent_chat_enabled`) now sends `enable_thinking=false` to models flagged as reasoning when the reasoning toggle is off.
- **Agent mode for questions** (`chat_topic_agent_questions_enabled`, default off, global or per topic): after the normal topic search an agent may search again, read on and calculate before it answers. No migration. It takes the place of Supervisor, Plan-and-Execute and Agentic on these turns and makes more model calls per question, so answers take longer; try it on single topics first.
- **Search helpers and the fact-check rewrite without thinking**: with a chat model flagged `is_reasoning`, HyDE, multi-query, step-back and the rewrite after a flagged fact check (`chat_factuality_gate_enabled`) now send `enable_thinking=false`, in every chat, not only in agent mode. Answers come sooner (the rewrite took about 30 s, now about 7 s); a rewrite that loses most of the text nobody flagged is dropped and the answer stays. No migration, no flag.
- **Websites instead of crawls** (#380, #381): the source action "Crawl" is now "Website". Every link becomes its own source and only that page is loaded; the web app can no longer crawl several pages of a site. Existing crawls stay and keep syncing, and the crawl API routes still work. No migration, no flag.
  - **API clients of `POST /api/kb/{id}/fetch-url`** now get an error with a `code` where an unusable page used to be stored: `400`/`502 page_unreachable` (refused address, also one with a user name or password; no answer or an error status), `415 unsupported_file_type` (a PDF or another binary file, which has to be uploaded instead), `422 no_text`.
  - **Web sources can change to `error` at their next sync:** pages rendered in Chromium now report their real HTTP status, and an address that serves a binary file is refused. The stored copy stays as it is, so an error page, bot check or PDF stored as text earlier has to be removed by hand.

## v26.12.1 — 2026-12-11

### ⚠ Upgrade notes

- **Maintenance window required. Migrations 0109 – 0142; the highest is 0142.** Production is on v26.12.0, which ended at 0108. 0141/0142 (public topic membership) have no compatibility layer for a mixed rollout, so: drain the `research-execution` queue (see below), **stop every server and worker of the old image**, run `/app/migrate` once out of the RC image (compose: the `migrate` one-shot service), and start the new image only after it finished. Several files are `NO TRANSACTION` (0110, 0112, 0119, 0122, 0124, 0135, 0137, 0138, 0142) and six build indexes `CONCURRENTLY` (0110, 0112, 0119, 0124, 0135, 0137): run a single `cmd/migrate`; if it is interrupted, follow the recovery note at the top of the file it stopped in and run it again. 0142 backfills memberships and usage counters from the chat history in committed batches of 1000 rows, bounded by a cutoff 0141 records; on a large `messages` table it takes a while and is resumable. `cmd/migrate` is up-only: there is **no one-step rollback**, and an old binary cannot run on the new schema (0130: a Confluence source without a connection breaks the source list; 0135: an old binary picks either of two same-hash library rows; 0141/0142: subscriptions are gone).
  - 0109/0110 notifications, broadcasts and preferences · 0111 `users.disabled_at`, one-time password setup links · 0112 sidebar history indexes · 0113 `users.session_version` · 0114/0115 translator glossaries and the JLU Dictionary seed · 0116–0125 user file library (folders, versions, citations of replaced copies, injection verdict and facts per file, `origin`, crawls and web sources) · 0126–0129 async chat turns · 0130/0131 Confluence sources outlive their connection, source names · 0132 deletes per-KB model overrides (see below) · 0133/0134 web research runs and reports as library sources · 0135 separate copies of pasted texts (needs PostgreSQL ≥ 15) · 0136–0138 topic ratings, feedback, publication proposals, chat copies and technical reports · 0139 role template rules · 0140 optional topic update interval, tech report read marker · 0141/0142 public topics are joined as members, subscriptions are dropped, `kb_usage_daily` counters.
- **Before the new server starts: per-KB models are gone (0132, #283).** A KB that had `ai_config_id`, `embedding_model` or a model override now uses the active provider. A KB pinned through `ai_config_id` (e.g. to an on-premise provider) then sends its chunks and questions to the active provider — review those rows first. Re-embed every KB whose effective embedding model changes, also at the same dimension. Check query on prod before the deploy:
  `SELECT id, name, ai_config_id, chat_model, embedding_model FROM knowledge_bases WHERE ai_config_id IS NOT NULL OR chat_model IS NOT NULL OR embedding_model IS NOT NULL OR rerank_model IS NOT NULL OR tts_model IS NOT NULL OR stt_model IS NOT NULL;`
- **Web research has a new job type.** Workers run `research-run`; queued chat-based `research-execution` tasks are dropped. Let the `research-execution` queue drain before stopping the old workers. The public API's research response no longer carries `sessionId`; Abort can answer `409 research_storing`.
- **Public topics are joined, not subscribed** (0141/0142). Explicit subscribers of a published public topic and everyone who chatted in one become members; users who were only auto-subscribed and never chatted lose the topic from their sidebar and find it under „Entdecken". Web and OpenAI-compatible chat in a public topic require a membership (`403 kb_join_required`), system admins included; `/api/v1` and MCP keep the public view. A topic set to „not published" is read-only for its self-joined readers on every surface (`kb_not_published_readonly`). The subscription endpoints and the admin option „In allen Übersichten anzeigen" (`auto_subscribe`) are removed. Topic admins now see self-joined readers by name in the member list.
- **Sign-in and accounts.** Local password login (`local_auth_enabled`, default on) now has admin-created accounts with one-time setup links (72 h) and can disable accounts, which blocks every login and their API keys. Sessions carry a generation (0113): a password, role or name change, disabling and OIDC back-channel logout end a user's open sessions; a failed database read answers 503 instead of 401. OIDC and LDAP copy first name, last name and e-mail from the provider on every login (non-empty values overwrite local edits). LDAP logins resolve the account by a stable directory id, written onto the account at its next login; where two rows already exist for aliases of one person (`jdoe`, `jdoe@…`), logins through the alias row are refused until an admin renames or deletes it. An OIDC first login whose e-mail local part matches an existing account in a different letter case is refused (`user_resolution_failed`) instead of creating a duplicate. Saving the OIDC form no longer deletes the stored client secret. `TESTER_PASSWORD` is no longer read.
- **New optional environment.** `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM`, `SMTP_TLS`, `APP_PUBLIC_URL`: notification e-mail and mailed setup/reset links; without `SMTP_HOST` notifications are in-app only. `SANDBOX_URL`, `SANDBOX_TOKEN`: `code_exec` (`chat_code_exec_enabled`, still off) no longer uses docker but the new gVisor sandbox service (image `ghcr.io/ki4jlu/justrag-sandbox`, `k8s/sandbox.yml`, runbook `docs/runbooks/code-exec-sandbox.md`); planners and topic chats can no longer call it.
- **New features, default off:** translator (`translator_enabled`), async chat turns (`chat_async_turns_enabled`; check that the ingress speaks HTTP/2 before switching it on). Even with that flag off, streaming KB chat and agent chat answer `503 chat_turn_config_unavailable` when the flag cannot be read. Notifications, the user file library, topic ratings/feedback/publication and role template rules have no gate.
- **Answer thinking (#320).** With the reasoning toggle off, a model flagged `is_reasoning` gets `enable_thinking=false`; with it on, thinking stops at ~4096 tokens and the answer continues via vLLM `continue_final_message`. Before the deploy: flag the prod chat model as reasoning in the admin model list, and check on staging that LiteLLM passes `continue_final_message` / `add_generation_prompt` (else the log shows `ai.thinking.budget_prefill_failed`, the answer still comes). Fast-tier tasks of a reasoning-flagged model run with thinking off; for contextual enrichment, KG extraction and RAPTOR with such a model the index fingerprint gains a `*_thinking=off` input. Eval scores with reasoning off move against old baselines.
- **Retrieval (#309).** The fused pool sent to the reranker is capped at the rerank depth; `rerank_candidate_depth = 50` is recommended (already set on prod). Docling settings are read at server start: after enabling Docling restart the server pods too, and let them reach the sidecar; library texts and chat attachments now go through Docling. `rag_reranker_degenerate_total` counts fewer searches (threshold 0.05 → 0.03), labels unchanged.
- **Ingest and API behaviour.** Binary files (a NUL byte in the first 8000 bytes) are marked `unsupported_type` instead of indexed as text; UTF-16 text without a dedicated parser too. `POST /api/kb/{id}/text` answers `409 duplicate_content` for a text already in the author's library until the client sends a choice. `GET /api/chats?limit=…` pages (without parameters unchanged). Confluence: a 403/404 on a source's space or root page with a working token deletes that source's files. The full-page topic editor `/kb/<id>/admin` is gone (the admin console opens the topic settings).
- **Privacy policy** updated to the DSB draft of 27.11.2026.
- **Build and dependencies:** Go 1.26.12 (GO-2026-7037, 7039, 7049, 7051, 7052), `golang.org/x/net` v0.64.0, design system v0.99.1 → v0.122.0.

### Documentation
- Privacy policy to the dsb draft of 2026-11-27 (8904b44)
- Document topic join review fixes (0636813)
- Align copy citations and update interval with the code (3eaa5c1)
- Update interval, freshness fields and name reasons (b4a9ab3)
- Explain the 0135 index name reuse and rehome guard (361435f)
- Say default chat model where a per-kb model was described (02c309f)
- Make frontend performance a requirement in CLAUDE.md (a2a29c7)
- Rewrap prepareLDAPConfig comment (508a27c)
- Pending invites apply at directory logins only (f63d0c3)
- Resolve the error-code table after the development merge (044213c)


### Features
- Ask to join a public topic before rating it (858bb03)
- Discover, join and leave public topics (a5d8df8)
- Join public topics as members, drop subscriptions (a4c65b5)
- Confirm sent feedback, rate from the reminder in a dialog (69311bd)
- Read state for tech reports, in-review notification (7d53532)
- Open chat copies as a read-only chat (6042c56)
- Topic freshness, sharing state and name checks (dabe7ae)
- Tech reports, chat copy and update interval for topics (b070775)
- Topic feedback, rating card and publication review UI (4237f88)
- Shared read state for tech reports, notify when in review (21c6dc7)
- Keep test and person names out of publication (3033215)
- Optional update interval, publication date and usage (936ff7f)
- Keep sources in chat copies, note hidden citations (2d6c322)
- Edit template rules with the topic role editor (6cde6b2)
- Feedback snapshots, tech reports and freshness notices (166c771)
- Group feedback, topic rating and publication proposals (9eea2f6)
- Give role templates their own rule set (be79905)
- Let the user decide on a duplicate pasted text (529ddb4)
- Parse attachments and library files with docling (9403eb7)
- Per-chat composer drafts that survive session expiry (7b2900e)
- Web research saves to the library and survives a reload (7c07056)
- Store web research reports as library sources (dd1e948)
- Ask before reusing a library file for a pasted text (7aaf6e6)
- Show Confluence source names, add rename (4e4d1e9)
- Show Confluence sources that lost their connection (d75f4c0)
- Name sources by space or page, allow renaming (b444e09)
- Hand confluence_base_url to every user (84f194d)
- Queued answers, status dots, no continue on stopped answers (a8230b4)
- Background answers, history markers, re-attach and stop (1ff564f)
- Queue chat turns over the per-user limit instead of 429 (6245f8b)
- Run chat turns on the server, detached from the client (ffc998d)
- Add k8s manifests, image build and docs (a07fd85)
- Run code_exec in the sandbox service (5d7973c)
- Run code with the files of a chat turn (44981e7)
- Authenticate the manager to each runner pod (e2902e7)
- Add per-tool timeouts and model-visible errors (c651fca)
- Add the warm-pool manager (f78ebee)
- Add the one-shot python runner (6a30c59)
- Add the run wire format (167e130)
- Edit public topic settings from the admin console (7331d13)
- Delete sources like files, file library QA fixes (a917fc2)
- Restore and ship the file artifact library (304b6b8)
- One access decision for the agent library tools (1b6e424)
- Web sources as RSS-style rows, one Themen chip, back links (fab001f)
- Web sources sync like feeds, legacy crawls backfilled (e2d06e5)
- File list as a tree grid with folders and synced sources (ad9db25)
- Web origin and synced sources as library entries (13e67fc)
- One citation shape and a page read path for library files (4d2bd71)
- Token count, page count and summary per file on parse (1fc61cf)
- Screen each library file once, read the verdict anywhere (41115d8)
- Show the injection flag on library files and attachments (f6b5dcc)
- Spreadsheet text preview for library files (d1904d1)
- Spreadsheet text preview for library files (89137c1)
- Preview document and sheet attachments, open cited ones (a97eebb)
- Open the sentence menu from the keyboard (225cacb)
- Ldap id attribute in the login provider form (d4ac562)
- Send setup and reset links by e-mail from the users panel (aa03f03)
- Resolve ldap logins by a stable directory id (ee028c8)
- Mail setup and reset links for local accounts (c7b7385)
- Seed the JLU dictionary glossary (80383e0)
- Add translation extension with shared glossaries (105e0d2)
- Session generation in postgres decides token revocation (5b3891d)
- Page the sidebar history in GET /api/chats (353ca0b)
- Mark system accounts and block what the server refuses (a15414f)
- Protect seed accounts as system accounts (3e41f22)
- Show the provider's name and e-mail in the profile (1b9d7b8)
- Sync name and e-mail from the login provider on every login (08fa387)
- Profile e-mail change, announcement admin, page toolbar (0179dd9)
- One notification stream per browser, shared across tabs (22befae)
- Show the unread dot on the notification icon (6d3ae5f)
- Mark read or unread from the notification row menu (133c0e8)
- Move the notification action into the row menu (5570b6a)
- Drop the topic name from notification rows (b6c2590)
- Two-line notification rows with the time before the menu (26d6593)
- Make the unread dot the read toggle, first in the row (9f82a80)
- Link the notifications page from the user menu (80c2ea7)
- Enter and confirm the notification e-mail address (2c68142)
- Show the topic role change notification (25dbc7f)
- Show the removed-from-topic notification (96b560b)
- Show only unread notifications in the bell popover (ef7a291)
- Generic notification copy when file or source is hidden (1d3b695)
- E-mail confirmation and superseded unread for notifications (4bf6952)
- Notification bell, popover, page and preferences (111c585)
- Account e-mail change by link, announcement admin (52d1ce2)
- Cap streams per user, the oldest makes way (54e0f4a)
- Notification feed, stream, preferences and e-mail (be73811)
- Send new-version notices by e-mail by default (011ee9c)
- Let users choose their notification e-mail address (e4ec9ca)
- Tell a member when someone changes their topic role (4227098)
- Tell a member when they are removed from a topic (f6c4fa4)
- Notify on ingest, shares, notice and releases (db7696d)
- Local accounts in the users panel and password setup page (584a627)
- Name the account on the password setup page (664ec6f)
- Local accounts managed in the admin users panel (a49ee50)
- Translator layout, glossary search and dialog polish (3b28517)
- Formatted translator text, settings sheet on a phone (608c573)
- Add translator, glossary sharing and extensions settings (f66ea8d)
- Alt+arrow down opens the first chat from any view (089c06e)
- Alt+arrow up/down switches between chats (0263ae5)


### Fixes
- Address review of the topic join ui (665fa88)
- No topic rating while the joined topic is not published (092ed17)
- Join bar after a staged topic is published, no attach (78770b4)
- Name the owner on the badge, same height for every card (8cf072b)
- Keep chats of a left topic readable, rejoin in their place (b3038cd)
- Join cards per role, before linked topics, for admins too (335122f)
- End catalog paging on loaded cards, retry a failed page (3e5dbac)
- Offer no rename for read-only chats in the history (51358d6)
- Show staged topics read-only to self-joined readers (dad1cf9)
- Page the catalog by server offset, stop at an empty page (03d5c5f)
- Keep chats via POST /leave, page and memoise the catalog (bf0b049)
- Escape search, reject bad category ids, expose total (4bf6c08)
- Refuse staged readers' ratings, count members only (8378489)
- Bound topic backfill by a cutoff, skip opted-out authors (941b4cf)
- Keep chats on leave only with access afterwards (ee91856)
- Refuse staged readers on agent routes, join in previews (c30b162)
- Rate a published public topic only after joining it (875d69c)
- Renumber topic join migrations after development (2876695)
- Let system admins join public topics like everyone else (b6d36c6)
- Mark read-only chats in the chat history (a4aa0ed)
- Backfill message counters on their own cursor (a57a6ed)
- Keep read-only chats' titles, still allow deleting them (d145bc5)
- Pass join and read-only codes through openai errors (faa8a3c)
- Route chats only into topics the caller may use (bd37638)
- Exempt system admins from the staged read-only rule (772730c)
- Keep self-joined chats read-only while a topic is staged (6f44cba)
- Page catalog topics before joining card metadata (a1e9c2d)
- Drop rollout shims, batch the topic join backfill (f3fe880)
- Treat self-joins and review grants alike when adding people (376a86a)
- Ignore expired review grants in topic joins and the catalog (616c086)
- Split topic join backfill, hold join rules across rollouts (4173fbd)
- Address review findings on topic publication ui (09a5faf)
- Close every rating prompt once rated, clear it on sign-out (7862de2)
- Ask before leaving unsaved reports, staged and due-date states (10724ab)
- Pin the view rule that frozen chat copies mirror (de28805)
- Reset approvals load-more when a filter load starts (3943426)
- Page feedback by cursor, one request per page, fresh reloads (cfb199b)
- Page the approvals queue and technical report details (e42d28f)
- Bound feedback resolves and drop stale feedback loads (470c7f8)
- Offer to renew a rating that no longer counts (2d91731)
- Open feedback settings after the topic navigation (8cd7f6f)
- Do not read a lowercase surname as a degree (2d3e6fc)
- Review grants do not require an update interval (ae68ddf)
- Strip hidden citations from technical report copies (159ee66)
- Flag only test markers and named persons in topic names (d6d87e8)
- Check rating eligibility in the write itself (4bbb2c6)
- Rate only after using a topic, no setting for the receipt (782ab33)
- Require the interval field, count subscribers, narrow names (f1532b3)
- Hold the template save while the ai writes the description (94b5af4)
- Record the model resolved when the answer starts (35b43fa)
- No freshness reminder flood for stale public topics (4536818)
- Skip resolved feedback, load raters before the weekly slot (26486c7)
- Link a proposal's category on accept, report re-asked reviewers (b7e6df6)
- Keep expert reviewers out of the member list and count (c20e3d9)
- Store model and duration on detached agent answers (bd108af)
- Renumber topic publication migrations after development (4cf0931)
- Page feedback items by created_at and item id (7c1723c)
- Reopen a proposal when its last reviewer's account goes (4ff071d)
- Tell review access from membership in invites and bulk add (ec0ef15)
- Lock the topic before its publication proposal everywhere (0e4b325)
- Copy only the rated branch into a frozen chat copy (4e3b2d0)
- Expired review grant no longer marks a topic shared (cc62cc7)
- Run the feedback and publication integration tests in CI (80d9c5b)
- Commit the messages change of 0129 on its own (2073350)
- Expire review access and count feedback by effective role (7132b14)
- Copy only the rated branch into a frozen chat copy (bcb9248)
- Keep topic ids out of the duplicate-text dialog (ef7ba22)
- Public legal pages with logo link home, wrapping login links (750cae1)
- Keep fallback reasoning and the cancel error in budget stream (67510eb)
- Turn answer thinking off when off, cap it at 4k tokens (efda185)
- Drop each poll's abort listener in waitForRunEnd (9db18cb)
- Cancel ends the run, too-late notice, rerun refresh (53d4811)
- No failure notice after a won cancel, honest reuse notify (5004ff1)
- Revert an unqueued reset copy, 404 on a vanished run (be75bd7)
- Race-free cancel, age from start, new job type (f5776a5)
- Toolbar on the DS PageToolbar, no controls off-screen (251c1c2)
- Count only org prs and keep status on long atlas timelines (22a8cc0)
- Gate fork prs, find rebase-merged stacks in atlas sync (62956d8)
- Bound the parse-slot wait, evict old fallback parses (b56f911)
- Keep bm25 floor chunks in the pool, sink unscored (6669c50)
- Tell missing scores from zero, recalibrate the alarm (d78978c)
- Keep negative reranker scores (4719902)
- Cap the rerank pool at the candidate depth (dd94bd0)
- Keep a lost research run checkable, re-run in its own language (5028b0a)
- Check the quota at start, never fail a stored report (a0e9ba3)
- Tie a late chat id to the draft of its own first send (e7b3f92)
- Return refused and late-named drafts to the right chat (e2e90ea)
- Keep composer drafts through edits, failed deletes and reloads (97ae90f)
- Design system v0.120.0, dark placeholders, no masked ones (350b188)
- Show the space in the confluence source details (2fb3f8d)
- Say what to do when a source cannot be reconnected (8d2219f)
- Scope-loss text names space or page (5e3fa93)
- Show source issue in global topic settings (1fe7f9b)
- Stable library title, drop old space name (65aa47d)
- Recheck flagged connections, count only real failures (1900562)
- Stale rejection writes nothing, retry cleanup lookups (d94b6be)
- Prove the token before deleting on a listing (e32b342)
- Harden scope-loss deletion after review (ec29f07)
- Keep sources when the connection goes away (dabf8e9)
- Keep a remote tool's chat_id and never send ours (f2fe91f)
- Match tool results to search hits by chunk id (b31ce21)
- Cap chunk_read on every surface, hide id tools from planner (d09f38b)
- Keep dag plans alive on bad ids, full text in chunk_read (f31057c)
- Set the kb and chat id of tool calls in one place (3562be7)
- Make chunk_read and document_outline work (a4c431c)
- Save findings once and stop when the planner is done (c7c77d6)
- Entry spinners are decorative, the text says the state (e1e28b3)
- Confluence base must be http(s), origin still wins (e111c97)
- Match Confluence links by the base URL, not by wording (460914e)
- Confluence_base_url only for signed-in users (065f708)
- Regenerate, history paging and streams of left chats (d54bd10)
- Show the queue notice instead of the loading dots (f6b463b)
- Keep turns running through short access-check outages (8ff0cf1)
- Tell infrastructure failures from crashed runs (f40e056)
- Fail acceptance probes that cannot run (9141558)
- Trim the token settings (620be8b)
- Keep timeout output and refuse unsafe file types (6e98af8)
- Guard the runner's deadlines, access and work dir (3c54339)
- Bound every read of a run stream (ee11b6a)
- Lock edit during category re-read, drop stale catalog replies (a1ca31e)
- Admin topic editor keeps server flags and refreshes discover (f8b675f)
- Admin topic editor keeps drafts and refreshes the app (d628a8a)
- Sync attachment changes on pages without text (738c1f9)
- Decode utf-16 text files instead of rejecting them (b5ffd86)
- Stop re-importing pages without text on every sync (b563a6a)
- Reject binary files instead of indexing them as text (5bff72f)
- Keep shared and re-uploaded pages in the file list (6392548)
- List sources and pages only through owned topics (d2d881a)
- Spin only the source entries still being worked on (1e82731)
- RSS hover card shows the poll state like the dialog (2c164bd)
- Harden source sync polling after review (0cab5f4)
- Show source sync progress and refresh entries after a sync (e12cfe6)
- Settle replace, sync and transfer races from review (c91914d)
- A library copy's citation is a topic source, not an attachment (46d3641)
- Web snapshots follow their topic on transfer and delete (a957ec9)
- Re-read the sources after a failed add-sources batch (33206e0)
- Chat switch keeps the sidebar order and pages in more history (82a3f0c)
- Name a taken username without claiming a race (6637520)
- Provision oidc users under the per-name lock (df9a182)
- Seal oidc client secrets on every provider save (220ff98)
- Put the caret back after the sentence menu closes (cf0c0e1)
- Retry a fan-out that raced an account delete (413cac8)
- Skip disabled superadmins as owner, cap invite names (6b8f89a)
- Hand a global glossary on when its owner is deleted (0a4a0d3)
- Bound the segment retry by one deadline (3c8793e)
- Keep index fingerprints of unflagged models unchanged (5d74e68)
- Keep the thinking-field probe from using up an attempt (72e367b)
- Glossary field limits and the join dialog's description (d95f0ea)
- Drop a glossary still loading when the dialog view changes (540344e)
- Keep live results and sentence alignment in the translator (daca72c)
- Skip disabled accounts in fan-outs and e-mail (d53d2af)
- Split utility selectors outside brackets in the cascade guard (32c8beb)
- Drop superseded glossary loads, flag half-filled pairs (4dcbfd4)
- Renumber history index migration, align kept predicate (33e5d45)
- Page the history, open chats directly, keep typing cheap (a5e7218)
- Address review findings on pr 221 (24de677)
- Decide the password-change limit inside the handler (05bd4c5)
- Address review findings on pr 197 (249fefb)
- Address review findings on pr 198 (04b6cba)
- Decode the sso hand-off as utf-8, drop stale profile answers (c8228b8)
- Keep names and e-mail out of the sso redirect (62cb310)
- Keep loaded notification pages on refetch, spread reconnects (0350a29)
- A linked announcement in the bell opens the page, not its link (1ab253d)
- Ordered pref saves, link retry, load-more error, row names (e3f307b)
- Popover empties on mark all read, failed file opens topic (db2011b)
- Popover rows in two lines, smaller title (2be2d22)
- Keep the popover footer flush when pressed (985e9b6)
- Check-check icon for mark all read, smaller header icons (1713329)
- Unread dot in the accent colour at the popover row's end (d695810)
- Compact popover rows and a flush footer, as in the mockup (cb72651)
- Give the unread dot the bell badge's colour (679db1c)
- No hover tooltips on notification rows (c13d6b9)
- Center the read dot between the row edge and the icon (69efb1c)
- Align the read dot with the row padding (a72c053)
- Slim the notification rows, topic and time in one line (4eee5b6)
- Center the read toggle vertically in the row (6061587)
- Read the e-mail confirmation token from the url fragment (2364dfb)
- Notification stream per session, list and count races (2c0b6d5)
- Default the release entry to in-app, not e-mail (afbb525)
- Keep the pre-removal title, tell the old owner (5b6a48e)
- Name the view role as the web app does (27843a1)
- Mirror the notice only when its content changed (7ee8535)
- Check uploader access, route crawls, release tags (a1f5332)
- Guard password changes on the profile route (2c58c50)
- Chat switch waits for the url's chat, a click ends its wait (dcd6553)
- Chat switch waits for its topic, rail follows the list order (9b1e2ba)


### Refactoring
- Drop per-topic model settings (e1a4a2a)
- Drop per-kb model overrides (b100f90)
- Remove the unused translator request hooks (a50ca25)
- Sharing panel on the ds Sharing components, ds 0.111.0 (da5a22e)
- Re-render only the changed notification row (4229b4a)
- Notifications on DS 0.108.0 page, list and loading rows (af97430)
- Build the notification inbox on DS 0.105.0 parts (d2d4181)
- Send e-mail with net/smtp instead of go-mail (52c5b72)

## v26.12.0 — 2026-12-01

### ⚠ Upgrade notes

- **Migrations 0105 – 0108; the highest is 0108.** Production is on v26.11.0, which ended at 0104. Compose applies them through the `migrate` one-shot service; on Kubernetes run `/app/migrate` out of the RC image first (`docs/runbooks/release.md`). 0105 adds `chat_sections` (new table) and `chats.pinned_at`; 0106 adds `kb_invite_links.revoked_at`; 0107 adds the per-KB preview-source flags; 0108 adds `chats.preview_role`. All are catalog-only `ADD COLUMN`s or a new table: no data rewrite, no `CONCURRENTLY` builds, no new extensions or privileges. `cmd/migrate` is up-only, so there is **no one-step rollback**. No re-ingest, no `site_config` default changes, no new env variables.
- **User-created agents and teams are removed.** `/api/agents*`, `/api/agent-teams*`, `/api/kb/{id}/agents*` and `/api/kb/{id}/teams*` no longer exist; a client outside this repository that called them breaks. Existing rows stay in their tables. The profile page, upload modal, branch compare view and the KB view switch / tools view are gone from the web app too.
- **The academic import is removed.** `POST /api/kb/{id}/academic-search`, `/api/kb/{id}/academic-research`, `/api/academic-research/{id}/papers/add`, `/api/kb/{id}/export/academic-bibtex` and `/api/academic-research/{id}/bibtex` no longer exist, nor does the JustFind fetch tier. `JUSTFIND_USER_DATA_DIR` is no longer read; the `justfind-profile` volume left `docker-compose.yml` and the `k8s/worker-*.yml` manifests (an old mount that stays is harmless; re-apply the worker manifests to drop it). Old academic-research chats still open.
- **Workspace prompt presets and analysis generation are removed.** `GET /api/kb/{id}/workspace/presets` and `POST /api/kb/{id}/generate/analysis` no longer exist; the `site_config` keys `workspace_analysis_presets` and `workspace_comparison_presets` are no longer read (stored rows are ignored).
- **Revoked KB invite links still resolve.** Revoking sets `revoked_at` instead of deleting: an existing member sees they are already in, an outsider that the invitation has ended; redeeming is refused. Links revoked before this release were deleted and stay gone. An invite link now opens a join dialog instead of joining at once, and invite tokens are redacted in the nginx access log.
- **New per-KB source right "preview".** KB admins can let viewers and editors open a source in the in-app preview without the download; the download right includes the preview, so nobody loses access on deploy. The web app hides downloads without it; the file itself still reaches the browser.
- **KB admins and owners can preview a topic as viewer or editor** (header `X-KB-Preview-Role`); such chats are marked and served as that role (0108).
- **Build and dependencies:** Go 1.26.11 (GO-2026-6859), OpenTelemetry v1.47.0 (GO-2026-6974/6975), design system v0.79.0 → v0.99.1, ADK v2.5.0 → v2.9.0, Node 24.23.0 in the image build. The Electron desktop host is added under `desktop/`; it is not part of the server image.

### Documentation
- Name the exact web references in two comments (53cdedb)
- Keep web path comments valid across the restructure (21f5d9c)
- Name the topic admin page in the pages map (dfe0fb4)
- Add app, pages and routing to the frontend map (42f58ab)
- Point the bare page paths at pages/ (1b8f521)
- List only the real users of HomeView.css (769c00a)
- Say the topic search story tests the slot, not the palette (43df830)
- Correct three access and search statements (3b39bf5)
- Add ui-views, the current view reference (cc7e4a8)
- Restructure kb-access as facts (e370fbe)


### Features
- Show the topic role as a card meta line, drop access filter (db41b76)
- Toasts on the design system's sonner pile, cards timed (685a089)
- Show the kb role and preview a topic as another role (5377e2d)
- Preview a kb as viewer or editor (00298ef)
- Localize agent chat fixed texts by request language (e4f1238)
- Say Thema/Quelle everywhere and localize remaining texts (aaa7671)
- Open a citation's full view on its page, passage marked (6ccbef2)
- Add preview source right and hide downloads without it (a5a7603)
- Add preview-only source right (c245875)
- Invite link opens a join dialog instead of joining (8bea9d9)
- Resolvable revoked links, preview, no role changes (156612e)
- Unified app shell with cross-topic sidebar history (44584cd)
- Cross-topic chat list, pins and history sections (96c6916)
- File previews open on rest, one card per list (6733ff0)
- Citations in a tabbed side panel, drawers on mobile (c283471)
- Sign in in its own window with the system title bar (ddfb81b)
- Add the electron desktop host in desktop/ (683362a)
- Chat width setting, floating sources card, locked toggle (0d1f517)
- Desktop shell, search palette, topic settings indicator (79652a4)


### Fixes
- Honour ExcludeEvents in pg session Get (ef489c4)
- Redact invite tokens in the access log (fb5b50f)
- End a stream cut off by its context with the context error (fdd24f0)
- Retry a failed chat from every way in, guard late branches (d941d5a)
- Drop stale chat loads, lock sends into a chat that failed (986c948)
- Topic card meta lines copy as one line, ds 0.99.1 (c30710f)
- Show the access chip to a superadmin on a personal topic (fa91324)
- Name a superadmin without a topic role superadmin (226f1cc)
- Label a superadmin's topics by the role they hold (3880312)
- Chat width and frame rules from design system 0.94.0 (f0f3526)
- Keep chat header and scroll button on the column axis (8020993)
- Bump opentelemetry to v1.47.0 for GO-2026-6974/6975 (f06d76f)
- Rename source download right to open and download (347b35e)
- Take the history's open topic from the url (e4abc56)
- Apply the open-topic history filter outside a topic (88dd1e1)
- Open a chat with in-chat forks on its newest leaf (1352776)
- Project the standard chat path for the web canvas (4afe6f5)
- Login page copy, language button and larger logo (a80880d)
- Start page holds a skeleton until its start is known (39fe6bb)
- One-line topic titles, assistant-name placeholder (0829caa)
- Start page stands still while it loads (c411681)
- One title block on a topic's start page (901d016)
- Apply app updates on page load (c9eb884)
- Name legacy agent and team chats in the role badge (ab65560)
- Role badge for the default role and single-role start page (53ad839)
- Subscribed public topic leads back to shared topics (535cc96)
- Return myRole and memberCount for a created kb (879b3a5)
- Delete buttons and delete confirmations render destructive (47fbc6c)
- Keep chat content clear of the nav beside the sources card (8febcf2)
- Leave the app only for sign-in; one-letter icon (507e9ca)
- Re-login on session expiry instead of logging out (18ae4fe)
- Send id_token_hint on oidc logout (6f2406a)
- Render citation chips for markers with page text (c41dae2)
- Read citation markers that carry page text (26aac48)
- Say when the topic list failed to load, with a retry (84c6a38)
- Empty state on topic pages, topic wording in dialogs (5363a67)
- Bump go to 1.26.11 for GO-2026-6859 (50c7b8f)


### Refactoring
- Topic card meta lines on ds card meta items, ds 0.99.0 (7445b7c)
- Chat layout from the ds ChatStage, layout guard (417949f)
- Remove branch compare view and version switcher (26fd5ed)
- Move the shared types into types/ (4a73ff8)
- Move the translations into i18n/ (b6f7781)
- Share the chart renderer from components/ui (f831c5e)
- Move the chat view and messages into components/chat/ (dcf6f90)
- Move the title bar history controls into shell/ (2e30952)
- Move KbListRow next to its admin tab (e980066)
- Move the topic cards and dialogs into components/topics/ (82dfd44)
- Move the web results and upload notice into sources/ (73f996a)
- Move the user settings into components/settings/ (6c49412)
- Move the app chrome into components/shell/ (f97bb1e)
- Move the search fields into components/search/ (00a4540)
- Move the preview dialogs into components/preview/ (2f4f9df)
- Move the generic ui pieces into components/ui/ (a50da9e)
- Keep the admin dialog and topic grid out of pages/ (852b893)
- Keep the admin dashboards in components/admin (9cf506c)
- Move the app shell into app/ (734ea90)
- Move the pages into pages/ (8958054)
- Merge kb-settings into kbSettings and camelCase folders (114634e)
- Drop the binding=none workflow projection (d2950af)
- Rename the topic workspace and web results editor (c069837)
- Drop unused workspace translation keys (b5a0076)
- Stop loading generated artifacts on topic open (92d90bc)
- Remove the comparison client and test-only code (dd25691)
- Remove the agents and teams ui (b8e8ef6)
- Remove the profile page and the upload modal (ba0fbed)
- Remove the kb view switch and the tools view (1c9f510)
- Remove unreachable views and their leftovers (cadc575)
- Remove user-created agents and teams (6a6699f)
- Remove the academic import and justfind tier (5562ac2)
- Remove the workspace presets and analysis route (455289b)
- Leave unchanged rows alone when saving an order (18bbf38)
- Leave unchanged rows alone when saving an order (b4ccc65)
- Parse a stripped marker's body without a second match (0e98db2)

## v26.11.0 — 2026-11-06

### ⚠ Upgrade notes

- **Migrations 0092 – 0104; the highest is 0104.** Production is on v26.10.0, which ended at 0091. v26.10.1 was prepared but never cut, so its notes are part of this release (at the end of this list). Compose applies the migrations through the `migrate` one-shot service; on Kubernetes run `/app/migrate` out of the RC image first (`docs/runbooks/release.md`). All are catalog-only `ADD COLUMN`s, new tables or small data updates: no `CONCURRENTLY` builds, no new extensions or privileges. 0100, 0101 and 0104 rewrite data, so there is **no one-step rollback**.
- **Roles, start page and versioned assistant settings — answers change on deploy** (migrations 0092 – 0097, 0100, 0101). A KB's answer prompt is now compiled from its role and rules (`knowledge_bases.behavior`). Migration 0101 gives every KB an explicit behavior: a KB with its own system prompt keeps it as its own role „Eigene Rolle" (no rule on; the prompt is followed by the former identity line), a KB without one starts on the default role `chat`. Answers no longer introduce themselves as JustRAG: the fixed RAG instructions carry no identity, the role does („Du bist {{assistant_name}} …", `assistant_name` default „JLU RAG"). The `formal` rule defaults to off („du"). Migration 0100 writes the four standard role templates (`chat` = default, `summary`, `filecheck`, `it`) and deletes `research`, `tutor`, `admin` and `editor`; KBs and chats that used one of them answer in `chat`. Saving a role template starts one background fast-tier call that translates its texts into the other language. The RAG settings in the KB overview are reachable by system admins only for shared, global or their own KBs. 0093 gives existing catalog categories a fixed colour slot; 0094 adds the settings version history (`kb_settings_versions`). No re-ingest.
- **Migration 0099 — usage-policy acceptance** (`user_policy_acceptances`, new table). Nobody is asked until an admin sets `policy_acceptance_version`; only the web app gates on it (API keys, `/owui` and MCP are not gated).
- **Migration 0102 — agent steps are stored on the message** (`messages.trajectory`, metadata-only). The web chat's answer-tool trace frame changed shape: the bare `{"stage", "args", "preview"}` frame is now an `agentTrajectory` event without the preview, and the standard path also streams `retrieval`, `recency_listing` and `insufficient_context` steps. A client outside this repository that parsed the old frame needs updating. Answers from before the release have no stored steps.
- **Migration 0103 — each user's topic order** (`kb_user_order`, new table), synced with the account instead of the browser.
- **System notice** (off): new public, global-only keys `system_notice_*` (enabled, title, text, tone, placement, dismissible, link, templates). Admins set them in the admin panel or via `PUT /api/admin/system-notice`; automation uses `GET`/`PUT /api/v1/system-notice` with an admin's API key. Nothing is shown until an admin switches it on.
- **Chat attachments up to 50 MiB** (`chat_attachments_max_file_bytes`, new global-only key, unset = 50 MiB). Attachment uploads are exempt from the 1 MiB body cap and are parsed synchronously in the upload request (120 s parse timeout, 3 parse slots per process). A reverse proxy with a smaller body limit still cuts earlier.
- **Users acknowledge a storage notice before their first upload** (per user and browser, nothing stored on the server).
- **New optional env variables.** `WORKER_METRICS=true` serves the worker's own `/metrics` on the health port 8081, unauthenticated — keep the port internal; off by default. `OWUI_SERVICE_PASSWORD` lets `/app/migrate` seed the Open WebUI service user. `RUSTPARSER_MODE` (the Rust parser in shadow/primary mode) stays unset in production; only the opt-in overlays `docker-compose.rustparser.yml` and `k8s/rustparser.yml` set it.
- **Git sources' branch lookup runs on the API server** (only with `git_repo_enabled`), through the same SSRF-safe transport as the worker: where egress goes through a proxy, the server pods need `HTTP(S)_PROXY` like the workers.
- **All SSE streams now carry `: ping` keep-alive comment lines in silent phases** (web chat incl. early open, library chat, research and academic-relay streams, agent chat, `/owui`, OpenAI-compat and the public API; the agent chat endpoint additionally opts out of the server-wide `WriteTimeout`). SSE comments carry no `data:` payload and are ignored by WHATWG-conformant clients; clients that only parse `data:` lines are unaffected. Contracts: `API.md`, `docs/api-contracts/{chat-sse-early-open,agent-chat,owui-compat}.md`.
- **Verify the ILIAS LfAssistant plugin's stream reader skips non-`data:` lines before enabling `owui_compat_enabled`** — the plugin is not in this repository and its parser has not been checked here.
- **Migration 0098 — explicit default model per provider and kind (`ai_models.is_default`).** Run `/app/migrate` before the new server and worker start: model resolution reads the column, so every chat and ingest fails on an unmigrated database. The backfill marks the model the old code picked (the first row of an unordered query), so no KB's effective model changes on deploy. Until the admin form shows the flag, a provider save keeps the current default; before, a save could move it silently. No re-ingest, no `site_config` change.
- **Deployments without a rerank model get retrieval context again.** `min_similarity_threshold` (default 0.3) now judges a chunk's cosine similarity instead of its RRF score, which is at most about 0.016, so the filter used to remove every chunk and every answer said no context was provided. Chunks the keyword arm or the knowledge graph found are no longer filtered by it. Deployments with a reranker (production) skip this filter and are unaffected. A local workaround of `min_similarity_threshold = 0` can be removed.
- **Split markdown tables keep their header row in every chunk** (KI-853). A table longer than one chunk used to keep its header only in the first piece; later pieces were bare cells. Now every piece starts with the header and `|---|` rows, also when a table runs on onto the next page. Text without markdown tables chunks exactly as before. Takes effect for files ingested after the deploy; existing files need a re-ingest (per KB "re-ingest", or `POST /admin/reembed-all`). `fingerprintVersion` is now 2, so copy mode no longer reuses indexes built before.
- **Audio uploads over the transcription limit are refused at upload** (`413 file_too_large` with `limitBytes`, default 25 MB = `STT_MAX_FILE_MB`; set that variable on the server too, not only the worker). They used to be accepted, fail in the worker three times and show "the file may be damaged". Audio that reaches the worker another way fails with the new file error stage `too_large` and is not retried; the frontend shows the generic error for it until it adds the `fileErrorTooLarge` key (`docs/user-error-messages.md` S16i).
- **Uploaded system logos are no longer shown; the app name is two settings, institution and system** (`JLU` + `RAG`, logo „JLU [RAG]"). Admins set them as **Institutionsname** / **Systemname** in the settings (`institution_name`, `system_name`); unset, they are the new env variables `APP_NAME_PREFIX` / `APP_NAME_PRODUCT` (default `JLU` / `RAG`). ⚠ `system_name` changes meaning: it was the whole name („JLU RAG") and is now only the second part; migration 0104 deletes a stored value, so a deployment that set one enters the two parts again; `{{system_name}}` in a role prompt resolves to that part, the new `{{institution_name}}` to the first. The logo, window title, installed-app manifest and legal pages follow the settings (the server writes them into the app shell per request); the API docs (`/api/v1/docs`, `/api/v1/openapi.json`), the research BibTeX note („Accessed via …") and the Open WebUI model list use the env name: `GET /owui/api/models` now names the model after the app instead of `JustRAG` (its `id` stays `justrag`). `POST /api/site-config/logo` and `GET /uploads/logo/` are removed. The settings **Text für Chat-Fußzeile**, **Text für Knowledge Base Header**, **Impressum / Fußzeile**, **Beispiel-Prompts** and **Web Proxy** (never read) are gone from the admin settings; `chat_footer`, `kb_header`, `imprint`, `example_prompts` are no longer public, and **migration 0104** deletes those rows with `logo_path`, `web_proxy` and `system_name` (`/app/migrate` first; a re-run is a no-op). ⚠ The deleted texts are gone for good (`cmd/migrate` is up-only): to keep them, run `SELECT key, value FROM site_configs WHERE key IN ('chat_footer','kb_header','imprint','example_prompts','system_name')` before migrating. `example_prompts` was also the starter-question fallback for every KB without a start page and without its own example prompts; those KBs now show the built-in starter questions. A global KB's own header text and example prompts stay. Names (`assistant_name`, `institution_name`, `system_name`) are refused at save time if they contain a Unicode line break (NEL, U+2028/2029, vertical tab, form feed), not only CR/LF; a stored one reads as the default. The uploaded files under `uploads/logo/` are left in place and can be deleted. No re-ingest.
- **The stuck-file sweep now uses the database clock.** It marked every processing file `timeout` ("Processing timed out") when a worker host's clock ran ahead of the database; the file then completed anyway. Files that really ended in `timeout` before this release can be retried per KB ("retry failed").
- **Files stay `processing` while a failed attempt waits for its retry**, and only the final attempt marks them `error`. Unsupported file types fail at once and are no longer retried three times.

### Features
- System notice admin rework and free placement (576e206)
- Free placement for the system notice (397ced0)
- Institution and system name fields, drop unused settings (72c48a4)
- Build the wordmark and title from the configured app name (43bcf45)
- Institution and system name settings, drop unused settings (d48dc05)
- Default system_name to the app name (ffbbbe9)
- Name the app from env and drop the logo upload (49a0c88)
- Follow-up questions above the composer (8d60ea5)
- Drag-sort topic rows in list view (ccc2587)
- Agent step timeline above the answer, kept on reload (6bf51d6)
- Keep agent steps on the message, stream standard-path steps (5b02932)
- Keep the topic order with the account (f207767)
- Store each user's topic order per view (0b135f1)
- Serve /metrics on the worker health server (8d51fea)
- Emit structured headings, lists, tables (a797dfd)
- Add CLI that dumps parser-chain output as JSON (f614ff7)
- Role prompts, role-owned starts, rag settings in kb overview (3278e2f)
- Card header glow via ds 0.76.0, lock and people icons (d1d6090)
- Edit the chat attachment size cap in the agent panel (04cd4c5)
- Ai-use notice until the policy version is accepted (3e76f6a)
- Seed the owui service user from OWUI_SERVICE_PASSWORD (f5dec9a)
- Store per-user usage-policy acceptance (259f76b)
- Ask for the storage notice before a first upload (c761e95)
- One stream-level keep-alive heartbeat for every SSE surface (3b72a6e)
- Docling-compatible rust parser in shadow/primary mode (d12163b)
- Admin system notice as banner or floating pill (1ca2cea)
- Admin system notice with automation api (58d6af0)
- Subscribe to global topics from discover (48f294e)
- Drag-sortable topic cards with a favorites row (99b19b0)
- Role-owned identity, names and chat starts (e9e0725)
- Role template start, colour grid, reduced colours, ds 0.73.0 (319c06b)
- Role template start and background translation (63acf90)
- Shorten pasted repo links, check repo and pick branch (dfe1bf1)
- Normalize pasted repo links, add branch lookup (b06d1e0)
- Hairline cards, platform category filters, ds 0.72.0 (5428e25)
- Free category colour, migration 0096 (558eed8)
- Kb settings search finds agent roles and versions, ds 0.71.1 (6dd4f0b)
- Settings search for admin, user and KB settings, ds v0.71.0 (60c8675)
- Settings modal sizes, admin opens maximized, ds v0.70.0 (01c2832)
- Topic assistant settings, home cards and card menu (a830417)
- Roles, start page and versioned assistant settings (15375c5)


### Fixes
- Start a remounted view from the loaded topic order (6637b8d)
- Hand only the saved names to the app shell (b13c60a)
- Start a precached page from the last-seen app name (cfdf28b)
- Weak shell etag, names refuse unicode line breaks (d05506f)
- Refuse an app name part no prompt name may be (6d58712)
- Keep an escaped quote at the end of the app name (adae6fd)
- Answer an oversized topic order with 413 (9649521)
- Bump brotli and klauspost/compress for GO-2026-6888/6865 (9c0fe2f)
- Name the orchestrator's answer step research complete (666cced)
- Touch taps past the grip, header above rows, reduced motion (f41c86c)
- Drop the browser order when a drag beats the load (ba82662)
- Structure on demand, list slots, opt-in worker metrics (723e014)
- Map section headers to the rendered heading level (8285c2f)
- Accept start page version 2 (90f012e)
- Keep start questions, kb language and legacy identity (a358715)
- Migrate only pre-role start pages, keep drafts (22c19fc)
- Accept a fractional MB attachment cap (d16d99f)
- Hold the attachment cap to the file, not the multipart body (bfd4ce7)
- Exempt attachment uploads from the 1 MiB body cap (f07447b)
- Attachment notice without the source rule (c232bc2)
- Storage notice per upload kind, worded as files are kept (b234ba6)
- Keep the app blocked while the policy state is unknown (ea52912)
- Time out the policy state request so the app fails open (5daef21)
- Block until the policy state loads, re-check on focus (ed97c12)
- Repeat a markdown table's header in every chunk (d71d74a)
- Make the documented local dev setup work as written (212568f)
- Refuse audio over the stt limit with a clear error (d6cc7e3)
- Read the blob through storage on local disk too (6b97092)
- Judge min_similarity_threshold on cosine, not rrf score (136fa3b)
- Stop ingest jobs whose file was deleted (316a561)
- Explicit default model per provider and kind (ce851f4)
- Storage notice per upload kind, worded as files are kept (4e7d670)
- Check the version and store the acceptance in one tx (577785d)
- A card released outside the grids is not moved (9e441a0)
- Keyboard drag reaches an empty group's drop zone (68ebb16)
- Empty-rest drop zone when all shown topics are favorites (c72b646)
- Serialize empty pages as [] not null in shadow dumps (d6eede4)
- Save only the system notice fields edited in the dialog (d7f279c)
- Check git targets and redirects behind the egress proxy (c889cca)
- Never prune image manifests younger than an hour (5679644)
- Guard role edits on close, keep drafts across a reset (ffe3d1e)
- Version the behavior reset, honour a patched system prompt (4801a6a)
- Judge stuck files by the database clock (28bac65)
- Keep file processing until the final retry fails (bbfe5cc)

## v26.10.0 — 2026-10-27

### ⚠ Upgrade notes

- **Migrations 0075 – 0091; the highest is 0091.** Production is on v0.11.2, which ended at 0074. v0.12.0 was cut as `v0.12.0-rc.1` but never promoted, so its notes are part of this release (below the notes new since then). Compose applies the migrations through the `migrate` one-shot service; on Kubernetes run `/app/migrate` out of the RC image first (`docs/runbooks/release.md`). No one-step rollback.
- **Migration 0089 — per-KB source permissions; viewers lose source access on deploy.** Seven new `knowledge_bases` columns, catalog-only `ADD COLUMN` (no rewrite, no re-ingest). The viewer flags `viewer_see_sources`, `viewer_download_sources` and `viewer_see_citations` default to **false on every KB, existing ones included**; the four editor flags `editor_see_sources`, `editor_add_sources`, `editor_download_sources` and `editor_see_citations` default to **true**, so editors keep what they had. Download, add and edit (change/sync/delete/retry — the edit role, no flag) all require seeing the sources, so a KB admin who switches `editor_see_sources` off also takes those away from editors. Adding sources stays with the edit role and is now also switchable per KB (`editor_add_sources`): the add routes (upload, text, URL, crawl, from-library, add-sources, creating RSS/Confluence/git sources, academic `papers/add`) and the agent chat's KB-writing actions need the `addSources` capability on top of KB edit. Viewers can never add or delete sources. Selecting files for a chat or research turn is not gated. So after the deploy, viewers of published global KBs (and `view` members of any KB) get 403 on the source lists, on source downloads and the spreadsheet preview, and lose citations (see the next note) — until a KB admin turns the flags back on per KB (`PATCH /api/kb/{id}`, see `API.md` § Source permissions). Deploy the backend together with the UI that reads the new `capabilities` object: the current chat UI only sends a turn when the source list is non-empty, so without that UI change a viewer without `seeSources` cannot chat. KB owners, KB admins, superadmins and system admins on global KBs are unaffected.
- **Viewers without `seeCitations` now get answers without source attribution — on every chat surface, effective on deploy.** No migration, no re-ingest. With `viewer_see_citations` at its default (false), a `view` member or implicit viewer of a published global KB receives `"sources": []`, no conflict findings, no per-citation verification, no retrieved-chunk previews and no `[n]` markers — in the web chat (SSE and JSON), the agent chat, `GET /api/chats/{id}/messages`, `/api/v1` chat and messages, KB-as-MCP `ask_kb` and OpenAI-compat (no `context.citations`, no `annotations`). API keys follow the **key owner's** role on the KB, so an integration whose owner is only a viewer loses its source cards and citation annotations until a KB admin turns the flag on. Nothing is refused, and nothing stored changes: sources and markers are written in full and stripped per response, so turning the flag on later restores the citations of the existing history. Not covered yet: research reports, generated content and `/owui` (see `API.md` § Citations).
- **Migration 0088** (three new tables `owui_knowledge`, `owui_files`, `owui_knowledge_files`; widened `usage_events_surface_check`). No re-ingest. The Open WebUI surface for the ILIAS LfAssistant plugin stays off until `owui_compat_enabled = true`; setup in `docs/feature-recipes.md`. Alert on `rag_owui_kb_files_error > 0` (needs `WORKER_MAINTENANCE`).
- **Check `model_tier_fast` before deploying: five chat-path helper calls now carry an output cap and resolve through the fast-tier chain.** Condense (256 `max_tokens`), complexity classifier (64), follow-up questions (300) and chat factcheck (1024) are capped; enumeration extraction is re-routed only. Model chain per call: `chat_condense_model`, `chat_classify_model`, `chat_followups_model`, `factcheck_model`, `chat_enumeration_model` → `model_tier_fast` → the KB's main model. The caps assume a model that does not think by default. A reasoning-by-default fast model (e.g. Qwen3 behind a vLLM reasoning parser) spends the cap on reasoning: the 64-token classifier then silently reads as "simple" and complex turns stop reaching the orchestrators. After deploying, watch the `ai.helper.truncated` log line (fields `task`, `model`, `max_tokens`). A cut-off or empty condense falls back to the raw follow-up message (`chat.condense.fallback_raw`).
- **Scope of the new helper-call routing.** The caps apply on every surface (web chat, public API, OpenAI-compat, the ILIAS `/owui` surface, eval). The fast-tier model applies only where a site-config reader is available: condense on web chat and agent chat; classifier, follow-ups and factcheck on web chat; enumeration extraction on web chat, agent chat, KB-as-MCP `ask_kb` and `cmd/eval --production-context`. Public API and OpenAI-compat (condense, follow-ups, enumeration), `/owui` (condense) and the eval condense/classifier adapters stay on the main model. **If `model_tier_fast` is set, those calls move to it on deploy.** The five keys have no admin-UI field; to pin one back to the main model, set the `site_config` key to the main model name via SQL or the generic site-config editor (same as the `chat_compare_*` keys).
- **Security: the `sql_query` answer/planner tool is now off unless `chat_sql_query_enabled = true`** (new global-only key, default off, no admin-UI field yet; set it through the generic site-config editor or SQL). Its allowlisted tables (`messages`, `chats`, `files`, `agent_decisions`) are not scoped to the asking user or KB, so a plain `SELECT content FROM messages` returns every user's chat messages; and its validator never limited which functions a query may call, so `query_to_xml(...)` reaches anything else the `JUSTRAG_DB_URL_READONLY` role can read, every KB's spreadsheet tables included. A prompt-injected document could trigger either. While the flag is off the tool is also left out of the planner and answer-tool catalogs. Deployments that relied on `sql_query` lose it on upgrade; turn it back on only where every user may see everything that role can read. `table_query` and the spreadsheet router are unaffected.
- **Security: login providers are superadmin-only, and OIDC no longer takes over existing accounts by username.** `/api/admin/auth-providers` (list, create, edit, delete) moved from admin to superadmin, and the admin panel hides the Authentication tab from admins. An admin could previously register an OIDC issuer or LDAP server of their own and sign in as any account, superadmins included. On OIDC login, a `preferred_username` match now links only an unlinked LDAP/OIDC account with role user or api-user; a local account, an admin/superadmin, or an account already linked to another subject is refused (the login fails, logged as `oidc_link_refused`) instead of being taken over.
- **Switching the OIDC provider now needs an operator step.** Accounts already linked to the old provider are no longer re-linked automatically when the new provider issues different subjects. Before switching, run `UPDATE users SET external_id = NULL WHERE auth_method = 'oidc' AND role IN ('user', 'api-user');` so those accounts re-link on their next login, and link admins/superadmins by hand (`UPDATE users SET external_id = '<sub>' WHERE id = '<user id>';`). The same manual link is now the only way to move an LDAP admin or superadmin to OIDC.
- **Migration 0090 — chat attachments, live on deploy (no feature gate).** `user_files.scope` (constant default, catalog-only) and the new `message_attachments` table; `ai_models.context_window`. Users can attach files in the web chat composer as answer context right after the deploy; attachments share the user file quota and are never indexed. Three new global-only keys `chat_attachments_context_share` (0.5), `chat_attachments_fallback_context_window` (32768), `chat_attachments_max_per_message` (10). The context budget comes from `ai_models.context_window`, else the provider's reported window (vLLM `max_model_len` / LiteLLM `/model/info`), else the fallback; set the window per model in the admin provider panel if the provider reports none. Unsent and orphaned attachments are deleted by `userfiles_orphan_sweep` (needs `WORKER_MAINTENANCE`), metric `rag_user_file_orphans_deleted_total{kind="chat_attachment"}`.
- **Migration 0091 — branched chats.** One nullable column `chats.branched_from_chat_id` (catalog-only, no backfill). "Verzweigen" on an answer, regenerate and edit now copy the conversation into a new chat.
- Invite links: migration **0087** adds `kb_invite_link_redemptions` (one row per link and person). A link's `redemptionCount` now counts the **people** who joined through it, not the visits: a person opening the same link again no longer adds to it. No backfill — counts from before this release are kept as they were and grow by the new rule from now on. `last_used_at` still moves on every redemption.
- **Web UI on `@ki4jlu/design-system` 0.46.0** (#6): app shell, topic overview, chat workspace, global search, settings window and sources panel are rebuilt on the design system. No operator action; the CSP hash in `middleware/security.go` follows `web/index.html`'s theme script.
- **The onboarding tour no longer opens on first login** (temporary). It still opens from its help button.
- **Release process:** every release now goes through a release candidate (`vX.Y.Z-rc.N`) tested on staging and is then *promoted* without a rebuild (Actions → Promote Release Candidate); a plain `vX.Y.Z` tag no longer builds an image. The k8s worker manifests now pull `:stable` with `imagePullPolicy: Always` instead of a literal version pin, so promoting IS the prod deploy: run the migrations with the RC image first, then promote, then `kubectl rollout restart`. The out-of-repo `go-server` Deployment must also use `:stable` with an explicit `imagePullPolicy: Always`. Going back is Actions → Roll Back Stable. `GET /version` in prod reports the promoted RC (e.g. `v0.12.0-rc.2`). Procedure: `docs/runbooks/release.md`.
- Migration **0075** adds `files.uploaded_by` (no backfill — existing files show no uploader).
- Ingest no longer drops a chunk because another file in the KB already holds the same text. Re-ingested and new files may store duplicate chunks across files; no re-ingest is required, and existing KBs are unaffected until files are re-ingested. **However**, the old cross-file drop was already active on 4096-dim prod since v0.11.0: files ingested under v0.11.x may be missing chunks that another file of the same KB already held, and lost them permanently if that other file was later deleted. Re-ingest affected KBs (at minimum those with file deletions since upgrading to v0.11.0) to restore them.
- User uploads / text / URL sources / academic imports added to a **public** KB are now prompt-injection screened (flag only, nothing filtered). Publishing a KB screens its existing user files in a background `kb-screening` task.
- User file library, phase 1: migrations **0076** (`user_files`, `users.file_quota_bytes`, `files.user_file_id`), **0077** and **0078** (indexes on `files`, built `CONCURRENTLY`: on a large `files` table they take time but do not block writes). Run `cmd/migrate` before rolling out the new image (k8s: the manual migrate step). No backfill — uploads from before this release are not library files.
- `POST /api/kb/{id}/files` now stores the bytes in the uploader's library first. Its success shape is unchanged (the 201 body gains `userFileId`), but two new error responses exist: `413 {"error":"quota_exceeded","usedBytes":…,"quotaBytes":…}` and `409 {"error":"already_in_kb","fileId":…}`. Re-uploading bytes into a KB that already holds them (same uploader) now answers 409 instead of silently creating a duplicate.
- New global-only site_config key `user_file_quota_bytes` (default `0` = unlimited, so behaviour is unchanged until an operator sets one) and a per-user override `users.file_quota_bytes` (DB only, no admin-UI field yet).
- New API `/api/library/...` and `POST /api/kb/{id}/files/from-library`; deleting a library file removes it from every KB, and deleting a user deletes their library. **KB uploads made after this release are library files of the uploader; deleting that user account deletes them from every KB, public KBs included** (uploads from before this release are unaffected). Contract: `docs/api-contracts/user-file-library.md`.
- User file library, phase 2: migrations **0079** (`files.index_fingerprint`) and **0080** (`kg_extraction_cache`), both idempotent, no backfill. Apply before deploying the new server/worker.
- Adding a library file to another KB whose settings match (same embedding model/dims/provider, chunking, language, enrichment, HyPE, RAPTOR, KG and parse options) now **copies the finished index** server-side instead of re-ingesting: no embedding or LLM cost, and the KB copy can reach `completed` without the usual stage progression. Spreadsheets, images and audio are never copied (their transcription/caption provider is not part of the match). A failed copy cleans up and falls back to a normal ingest. KG data is replayed from the new extraction cache (no LLM calls for chunks whose extraction is already cached); on parent-child or late-chunking KBs, which build no KG on ingest, a copy builds none either. An ingest whose Docling parse fell back to the built-in parser is never used as a copy source.
- Operator-visible behaviour changes: `UpdateFileStatus('processing')` now clears `files.index_fingerprint` on every ingest; the re-embed handler flips a file to `processing` BEFORE deleting its old index. Re-embeds (incl. `re-embed-all`) and the per-file retry endpoint always run a full ingest (never a copy), but the worker now reads a file's library link from its `files` row, so a re-embedded/retried library copy is re-stamped (it stays a copy donor) and uses the parse and KG caches. Asynq retries of the original add task may still copy.
- New metrics: `rag_user_file_add_total{mode=copy|ingest|ingest_cached_parse}` and `rag_kg_extraction_cache_total{outcome=hit|miss}`.
- Parse-cache objects now live in object storage (or local disk) under `users/<uid>/parses/<user_file_id>/<hash>.json`, one JSON per (library file, parse config). Plan S3 capacity accordingly; they are deleted with the library file. Degraded (Docling-fallback) parses, spreadsheets, images and audio are never cached.
- User file library, phase 3 (KB-less library chat): migration **0081** (`chats.kb_id` becomes nullable; new `chat_file_refs`). Apply before deploying the new server. **Rolling back 0081 deletes every library chat** (the Down removes all `chats` rows with `kb_id IS NULL` before restoring NOT NULL).
- New endpoints `POST /api/library/chat[?stream=true]`, `GET /api/library/chats`, `GET /api/library/chats/{id}`; chat sources of library turns carry `userFileId` instead of `fileId`. New global-only site_config key `chat_library_fulltext_max_tokens` (default `60000`, range 4000–200000): below it the selected files' full text is the context, above it up to `chat_longcontext_max_tokens` a map_reduce pass runs, beyond that the request is a 400. Library chat needs no flag; audio files cannot be used (built-in parsers only). Contract: `docs/api-contracts/user-file-library.md`.
- Library chat parses uncached files on the **web pods** (pdftotext / OCR fallback), at most 3 at a time per process and up to 120 s per file. Size web pods' CPU for occasional OCR, or expect library turns on large scanned PDFs to queue.
- **⚠ Operator warning — `sql_query` exposes library chat content cross-user (pre-existing tool, sharper impact).** With answer tools enabled and `JUSTRAG_DB_URL_READONLY` set, the `sql_query` tool can `SELECT` from `messages`/`chats` unscoped, so any user's model can read other users' `messages.sources` — which now include snippets (≤ 600 runes per source) of library chats' private files. On a multi-user deployment using library chat, keep `sql_query` unavailable (no read-only DSN, or leave it out via `chat_answer_tools_by_route`) or revoke the read-only role's SELECT on `messages` and `chats`.
- Behaviour change on KB chat: message history is now scoped to the chat (`GetMessageAncestors`), and a `parentMessageId` that belongs to another chat or does not exist is stored as no parent (the turn uses the chat's linear history). Previously a nonexistent id returned 500 and a foreign one could pull in another chat's messages.
- User file library, phase 4 (**no migration**): new `POST /api/kb/{id}/files/adopt` moves pre-library KB uploads into their uploader's library without touching the index (owner of a private KB, or system admin on a public KB; 1–100 ids per call; per-file skip reasons in the response). Nothing runs automatically; the KB owner or an operator calls it. Contract: `docs/api-contracts/user-file-library.md`. Files that are `pending`/`processing` are skipped as `busy`; identical duplicates in one KB are skipped as `duplicate_in_kb`. After adoption the uploader owns the library file and can delete it everywhere, including the KB copy and its index, even if no longer a KB member.
- New worker maintenance loop `userfiles_orphan_sweep` (first run 10 min after start, then every 6 h; **requires `WORKER_MAINTENANCE`**, runs on every worker with it enabled). It deletes library blobs and parse-cache objects that no database row references, **only under the `users/` prefix**, only objects older than 24 h, at most 500 per run; a storage or database error aborts the run. Storage backends gained a `List` operation (local disk and S3; S3 credentials need `s3:ListBucket`).
- New metrics: `rag_user_file_adopt_total{outcome}`, `rag_user_file_orphans_deleted_total{kind=blob|cache}`, `rag_user_files_total`, `rag_user_files_bytes` (gauges on the worker metrics tick, needs `WORKER_MAINTENANCE`; every maintenance worker reports them, so use `max()` across workers, not `sum()`) and `rag_library_chat_turn_total{mode=fulltext|map_reduce|too_large}`.
- Library chat in stream mode now emits `{"stage":"library_parse","file","index","total"}` frames before each file is read; the chat-text cache write has its own 10 s timeout.
- Developer note: bump `parseCacheVersion` (`internal/processor/parsecache.go`) when parser or page-rebuild output changes, `fingerprintVersion` (`internal/processor/fingerprint.go`) on any index-shaping code change, and `prompts.KGPromptVersion` on KG prompt changes.
- Global search (`GET /api/search`): migrations **0084** (`CREATE EXTENSION pg_trgm` + five GIN trigram indexes on `knowledge_bases`, `files`, `chats`) and **0085** (a GIN full-text expression index over all of `messages.content`). Both build `CONCURRENTLY` (no write lock), but on a large `messages` table 0085 can run for a long time, and each build waits for every older open transaction. **The migrating role needs the CREATE privilege on the database** for `pg_trgm` (a trusted extension, no superuser) — otherwise create the extension once as an operator and re-run. Run a **single** `cmd/migrate` instance (on k8s, the one `kubectl run … /app/migrate` step, with no short timeout): two concurrent migrators deadlock on the concurrent builds (40P01) and leave an invalid index that the migration file explains how to drop.
- Per-user topic filters (favorites, own categories): migration **0086** adds `kb_favorites`, `kb_user_categories` and `kb_user_category_links` (three new tables, no backfill). KB rows gain `isFavorite`, `userCategoryIds` and `lastIngestedAt`; `PATCH /api/kb/{id}` now returns the KB in the `GET /api/kb/{id}` shape. Unpublishing a KB drops the favorites and category assignments of users who lose access.
### Documentation
- Keep the messages route's doc comment on its handler (eaea4d9)
- Slim claude.md into an index, move detail to docs (01ce751)
- Catalog of user-facing error messages (0927135)
- Chat attachments in API.md and CLAUDE.md (d17489b)
- Document lookup links (6d4813f)
- Document branches, staging and calver versioning (42e2348)
- List every route in API.md and guard it in CI (a515a60)
- Add /owui to openapi, readmes and surface lists (64f3e38)
- Document cascade 500s, 401 before gate, title usage (3c2984f)
- Drop deleted items at plugin cut-over (7e17cac)
- Inline the plugin cut-over reset (beae9cc)
- Add contract, recipe and upgrade note (b2bae63)
- Correct helper-call upgrade notes and sse contract (45f06fc)
- Changelog and version for v0.12.0 (0f8e7f4)
- Contract and mechanism notes for the final-review fixes (f70b251)
- User file library phase 4 — adoption, orphan sweep, metrics (b565a37)
- Library chat contract fixes, request-path bounds and sql_query privacy warning (b66e7d1)
- User file library phase 3 — library chat (2406e77)
- AG-UI API contract for the frontend; Phase 2 status (7f7a426)
- Thread-KB binding, R13, session memory, Phase-2 obligations (65085ba)
- Correct run lifecycle, Finish semantics, status codes; order migration rows (cf1ea60)
- Phase 1 bridge docs, migrations 0082/0083, CI integration packages (a96a837)
- Correct library copy-mode retry, KG and exclusion notes (e4bb42e)
- User file library phase 2 — parse cache, index copy, KG cache (204eea7)
- User file library contract — document partial file status (545cb4f)
- User file library phase 1 — API contract, upgrade notes (74be359)
- Finish screening and changelog updates for user file library phase 0 (8390a0b)
- User file library phase 0 (uploaded_by, dedup, public-KB screening) (5e7c9b6)
- Per-user topic filters, migration 0075 and newestFileAt (0a2686a)
- Fix catalogue numbers, add a migration recipe (4a40861)


### Features
- A url for every view, chat and settings dialog (1507f0a)
- Get one chat by id, for chat links without the topic (b673eeb)
- Admin console as a settings dialog, ds v0.68.0 (8f66bcf)
- Preview back link in the subheader, ds v0.66.0 (5424f1d)
- One preview for every source type, ds v0.65.0 (bbb4235)
- List dropped sources while they upload (b81a37c)
- Text preview endpoint for office documents (371f313)
- Design-system tooltips for native titles (ds v0.64.0) (257aaf7)
- Injection badge tooltip names the flagged files (e1511e5)
- Field focus follows contrast, design system 0.63.0 (aa18f3c)
- Status messages and toasts on the ds alert, ds 0.62.0 (a6041aa)
- Source rows and web search polish on design system 0.61.2 (970cc03)
- Redesign polish on design system 0.61.1 (50895d5)
- Chatgpt-style sidebar redesign on design system 0.60.0 (e24fff4)
- Branch on regenerate and edit, keep older branches marked (b5f4529)
- Branch an answer into a new chat (1bc77a6)
- Flag branched chats in the chat list (321e79b)
- Answer footer, source preview and panel on DS 0.59.1 (cf8bfce)
- Source filter and remove modes, red chat delete selection (091702f)
- Footer with download and maximize on answer tables (cbcfd3e)
- Error codes on upload and file-read refusals (c36066f)
- Localized error messages for uploads and chat (25feb4e)
- Topic settings as a modal window with a members section (defcaf6)
- Confirm dialog names destructive actions, no icon (6fcc65b)
- Adopt design system 0.56 search panel and TokenInput (95a212e)
- Read-only roles and rights overview in the admin panel (e4be02d)
- Context windows and attachment settings in admin (c39c52d)
- Attach files in the chat composer as context (e698d96)
- Keep a reader's own attachment citations visible (7e39f66)
- Attached files as context in the answer prompt (6df9340)
- Per-model context windows, provider window and token lookup (df6f32f)
- Chat-scoped user files, message links, pending sweep (5d730c8)
- Rights tab follows the add-sources pyramid (6441bb0)
- Rebuild the roles and rights tab after the new mockup (5e13766)
- Roles and rights tab in the topic settings (2e0e801)
- Hide citations from readers without the citation right (d16d943)
- Add-sources right and pyramid, drop selection permission (03c6847)
- Editor source flags, manage sources by edit role only (d27e0d1)
- Per-kb source permissions for viewers and editors (1a66e06)
- Spreadsheet preview with sheet tabs, search and lookups (db23603)
- Icon-only hover download in the chat table corner (46b4c35)
- Spreadsheet sources open in the shared preview frame (3f21cc4)
- Short card menu labels, rag configuration for admins only (47a8231)
- Breadcrumb back navigation, link uses counted as people (902fa72)
- Usernames as chips, each checked by exact lookup (3bc8706)
- Segmented add tabs, field-sized create button (b925c4b)
- Member list and separate add view, per the new mockups (187be5e)
- Lists only on invite tabs, focus the username field (6c35b93)
- Rebuild the members modal on the design system (6ee2d6c)
- Link lookup tables to the columns that use them (f9ac0a3)
- Search, sort and empty-row filter for preview rows (bdcc331)
- Add chat completions with sources frame (dcd0741)
- Render the open webui sources frame (2a121eb)
- Add knowledge api mapped to private kbs (b744ca9)
- Add files api over the user library (297613d)
- Add gated handler, models route, wiring (8d869ca)
- Flag files rejected for their own content (2aa604c)
- Add handle and knowledge store (7bf9bec)
- Add schema for the open webui surface (ee44e93)
- Open the sse stream before retrieval behind a flag (24f73f4)
- Add an sse turn writer with a heartbeat (91f0969)
- Add time-to-first-token metrics for streaming chat (7e79b36)
- No automatic tour on first login, temporarily (6fefecb)
- Follow the split backend PRs on favorites and web search (0deeef5)
- GET /api/search over topics, sources and own chats (047a778)
- Chat rename, RAG prompt view and starter questions (ce795e1)
- Per-turn web search opt-in, admin-gated (d558ae5)
- Library chat progress frames, independent cache write timeout, turn metric (d41336d)
- Orphan blob sweep and library metrics (db72321)
- Adopt legacy KB uploads into a user's library (ce95261)
- List with modtime for local and S3 backends (f8facc4)
- KB-less library chat endpoint (01d1817)
- Library chat context assembly (fulltext or map_reduce) (c16e56a)
- Library chat text source with on-demand parse cache (28e98fa)
- KB-less library chats schema and store (mig 0081) (9b81fd2)
- Expire stale agent runs; delete ADK sessions with the user (e5c3524)
- Mount agentic chat at POST /api/kb/{id}/agui/chat (per-KB flag, default off) (9a7352e)
- Agent-chat dead-end recovery — suggestions, server-side action execution (aec67a2)
- Agent-chat flow — production retrieval floor, ADK answer agent, sources event; flag chat_agent_chat_enabled (39311b0)
- Turn hooks for thread ownership and persistence; generic custom events (0c26c24)
- ExecuteAction resolves chosen suggestions server-side and enforces policy (8133760)
- Web_search allowed without the privileged flag in the bridge (approval still required) (a70b4ee)
- Report interrupt expiry on RUN_FINISHED (ba3dd12)
- Retrieve and suggest workflow nodes with role-filtered actions (388c81d)
- AG-UI run handler with exclusive resume, expiry and cancel bookkeeping (unmounted) (434cf3e)
- Step names, sources custom event, cancelled resume semantics (14e1996)
- Agent_runs bookkeeping with exclusive, expiring resume claims (mig 0083) (91081e1)
- Migration 0082 for the ADK Postgres session store (7a650e7)
- Run scope, tool policy table and dispatch-time enforcement (6cd75c4)
- Per-KB model factory and inline think-tag handling (7c6416c)
- Bring ADK bridge and AG-UI translator from spike; quiet intentional stream cancel (33c4c5c)
- Reuse a matching KB copy's index instead of re-ingesting (44581bc)
- KG extraction cache for library files (mig 0080) (cafd625)
- Server-side index copy with id remapping (50742ce)
- Index fingerprint for library-backed KB copies (ffdfe49)
- Parse cache for library files (76433e8)
- Index_fingerprint column, payload userFileId, add-mode metric (mig 0079) (8bb8cc8)
- Deleting a library file removes it from every KB; user delete cascades (5a36cad)
- Add library files to a KB; KB upload goes through the library (f6cd839)
- Library API — upload, list, get, rename, download, usage, quota (50757c5)
- One shared per-file cleanup; never delete shared library blobs (39b3574)
- User_files store (a40c146)
- User_files schema, files.user_file_id (mig 0076-0078) (5f7c95c)
- Screen a KB's unscreened user files when it is published (dca6c7e)
- Screen user-added files when the target KB is public (0b93217)
- Expose uploadedBy on the KB file list for editors (b4c7986)
- Stamp uploaded_by on upload, text, url, crawl and academic import (e23e3f8)
- Record uploader on files rows (mig 0075) (4e77943)
- Per-user topic favorites, categories and lastIngestedAt (e6fbf2e)
- Text sources in a markdown editor, own insert tile (53c4c0c)
- Cmd+k shortcut, default list on focus, wider results (38b00ba)
- Autoscroll as a user setting in a new chat settings section (4d714ae)
- Ds MessageScroller and Shimmer replace virtuoso and dots (82ad534)
- NewestFileAt on the KB list endpoints (6c39a73)
- Own chats by title and messages by full-text (58ec84a)
- Rate-limit GET /api/search at 60 per minute (4c92901)
- Fuzzy name matching via pg_trgm (e99fbf2)
- GET /api/search for topics and sources (82a88ba)
- Starter questions generated from the KB's documents (79a40df)
- GET /api/chat/rag-system-prompt returns the fixed RAG prompt (174542b)
- PATCH /api/chats/{id} renames a chat for its owner (852fc8f)
- Per-turn web search opt-in for the answer LLM (57d2ecf)
- Per-user topic favourites and user categories (0c28edd)
- KB card shows used and updated lines, clean footer (9a1d6ca)
- Topic-scoped search in the workspace header (55631d7)
- Grouped global search dropdown in the shell header (8637079)
- Text documents tool with results list on Werkzeuge (145d618)
- Colour-coded category chips, no hover tint on the brand (e50bb82)
- Card actions in an ActionMenu, badge in the footer (f96e43c)
- Dropzone on file drag and for empty topics (b2913d8)
- Centred empty chat, prompt suggestions, settings toggles (0be0d84)
- New-chat button as DS SidebarAction on the icon axis (7cc4aa0)
- Starter questions generated from the KB's documents (ab5d0f4)
- User menu in every sidebar, settings window (381c785)
- History and sources columns on DS SidebarPanel (7fd50bf)
- App-wide Style toggle via DS UiShapeProvider (dcbef49)
- DS SidebarCard, collapsed rail with previews, type labels (de0529a)
- DS SidebarCard, selection mode, emoji icons, tooltips (328041b)
- System prompt panel fills the content area, shows RAG prompt (1fe0dec)
- GET /api/chat/rag-system-prompt returns the fixed RAG prompt (de17cd6)
- PDF preview in the themed DS viewer with fullscreen (b01e4f5)
- Day groups, actions menu with rename, one-line titles (fe3a0a3)
- Flat cards, actions menu, hover preview, scroll fix (88ae5c6)
- Pre-rendered hover previews and card click helper (3e95162)
- PATCH /api/chats/{id} renames a chat for its owner (d8c8f38)
- Web search as a compact icon toggle with hover-to-remove (e885477)
- Design-system composer with attachments and web search (9214574)
- New-chat button in the collapsed rail (4bdf88d)
- Card and list view toggle for topic pages (d6d2e53)
- Topic filter chips with favourites and categories (77f02b7)
- Per-user topic favourites and user categories (3cdcbaa)
- Four named views in the shell, flat topic grids (d7043bd)
- Move the catalog search into the shell header (6ad4eb3)
- Design-system 0.28.0, the sidebar minimises (64a5855)
- Design-system 0.26.0, theme toggle in the sidebar footer (8d2f98e)
- The nav rows read Mein Wissen and Geteiltes Wissen (9018aa4)
- Shared knowledge bases get their own view (6fd5403)
- Onto AppShellLayout and SectionedGridLayout (c9b7626)
- Adopt the design system's tri-state theme provider (8c96c6a)
- FieldRow gains error, narrow width and select placeholder (01d952c)
- FieldRow, the design-system form composition written once (28fd5b7)
- Enforce the design system, catalogue the 690 existing violations (96f4ad3)


### Fixes
- Stop the enrichment document cut from looping forever (0cb434f)
- Replace failed chat links, run the sso callback once (adb8099)
- Second review pass on url dialogs and chat links (36342b5)
- Review fixes for url dialogs and chat links (3e0ded9)
- Keep confluence enabled after the first token save (3e4aae9)
- Source and chat polish, ds v0.67.0 (fe3eccd)
- Keep the preview back link while a viewer loads (032aa93)
- File list returns gitRepoSourceId (894438e)
- Count enhanced questions when flagging in-chat branches (de290cc)
- Kb settings delete renders destructive (8f6a481)
- Bump go to 1.26.10 for GO-2026-6809 (cfdbb66)
- Bump excelize past GO-2026-6684/6685/6688/6689 (5d34ca7)
- Restrict login-provider admin and oidc username linking (d691fa6)
- Hide disabled sql_query from planner and answer catalogs (cd479d2)
- Gate sql_query behind chat_sql_query_enabled (8ba7aa2)
- Split login providers out of the admin rights matrix (acf737e)
- Replace a refused question on retry (ee64d52)
- Address attachment review findings (4aca57c)
- Guard chat attachment deletes against races (a943eb4)
- Clear composer attachments when the turn is accepted (a6218cf)
- No focus ring around answer bubbles (9df0bf3)
- Mobile swipe skips the hidden files tab (9c5ccab)
- Keep latex math when hiding citations (e47a31f)
- Source controls follow the kb capabilities (8b853d5)
- Chat follows the kb source rights (6e9bf53)
- Editor source flags in the kb type (99fcf15)
- Send no source selection without the select right (354515a)
- Hide source edit controls from kb viewers (0de34ed)
- Drop oversized markers, redact refine diffs across markers (6bc703d)
- Guard sheet pages per run, keep big ints, dark pill contrast (fc013e7)
- Let wide chat tables scroll instead of squeezing columns (5cbc2ee)
- Allow blob: in connect-src for the pdf preview (c8411e0)
- Pdf.js worker from the app build, design-system 0.51.0 (fc75d13)
- Confirm on the DS Dialog, clickable inside other dialogs (8b50d34)
- One chip per person, accounts only on an exact username (4c1c878)
- Add button in the dialog footer, not the header (c9c4c41)
- A general placeholder for the invite link title (b5bb839)
- No skeleton cards while the members dialog loads (cc77567)
- Escape closing a select or menu no longer closes the modal (1f92422)
- Source tiles stay in their panel, right sidebar 360px (ad911fd)
- Harden lookup links after review (2e980b0)
- Link only exact, unambiguous lookups within a budget (a6723cc)
- Stop bm25 floor returning a pooled slice (a3da33f)
- Sort preview rows by the typed column, keep empty_columns (8d94b55)
- Count degenerate-guard trips on /owui (afdc880)
- Keep handle and link until the cascade succeeds (9b91b78)
- Spool unseekable bodies before s3 put (ed312b3)
- Bump go modules flagged by govulncheck (eb01ded)
- Count the people who used a link, not the visits (15e36c3)
- Label truncated helper calls and log condense errors (7e01084)
- Fall back to the raw follow-up when condense is cut off (52f41bd)
- Stop retrying completion errors that cannot succeed (cf2eec4)
- Mask mcp server credentials and redact secrets in errors (49a61c8)
- Send the google api key in a header, not the url (2634ee8)
- Text source dialog warns about a missing title (f7061cb)
- Keep renamed chat titles on one line and cap the rename body (99d057a)
- Pin builder to golang:1.26.9-alpine (6c55f0d)
- Bump Go to 1.26.9 and golang.org/x/net to v0.60.0 (06b161e)
- Cap agent-chat tool calls per turn and bound the run's time (d1a6126)
- Delete agent-chat ADK sessions and runs with their chats (3634f97)
- Offer dead-end web/confluence actions only when they can run (78ff149)
- Agent chat floor carries KB prompt, date line, file dates and condensed follow-ups; web answer sees only its turn (3f4ddff)
- Re-read current storage path and preflight the blob before re-embed deletes the index (3bfd468)
- Adoption skips busy files, cleans up on a detached context, reports duplicate_in_kb; sweep fails closed on zero mtime (ac458af)
- Empty legacy storage path is a per-file blob_missing skip (75ab603)
- Index-backed orphan blob check, canonical-uuid keys, tolerate gone objects (aafe090)
- Measure library over-budget against the larger of the two budgets (004b3de)
- Batch library chat refs lookup and serialize ref replacement (9bbee4f)
- Cap streamed and persisted library source content to a snippet (4a3ea1d)
- Open the library stream before parsing and bound server-side parses (02e5042)
- Keep message history and parent links inside one chat (14b6e4c)
- Carry library file owner on the chunk, add no-text sentinel (f2b28c8)
- Restrict ErrUnparseable to parser failures and hide causes (9b10fea)
- Agent chat answer tools are approval-free (tool confirmation cannot resume inside a workflow node) (03159ab)
- Agent chat validates new messages, counts only new turns; pin route chain (6e9e2dd)
- Agent-chat dead end offers only executable actions; delimited web results; truthful partial outcomes (ef3357a)
- Answer reaches the client once; tool chunks get their own event; abstaining kb_search returns no markers (4ce4ca1)
- Fail a completed run whose turn could not be persisted; hooks survive a panic after interrupt (60bae37)
- Report unqueued first sync and reject empty user id in agent entry points (5b92eaa)
- Bind resumes and threads to the KB they ran in (114fafd)
- RetrieveNode enforces kb_search's view-role floor (40b1724)
- Refuse by scope, role and privilege before asking for approval (6ef7e55)
- Unique minted tool-call ids; stream the think-filter tail (5ac6ec6)
- Keep the WARN for a deadline-truncated stream (a72b798)
- Start the resumed run before claiming, canonical run ids, opaque tool and provider errors (c21c776)
- Guard run state transitions, scope open-interrupt uniqueness per user, abandon expired pauses (e958adc)
- Fail closed on zero-value tool policy; correct memory tool names; pin policy table (6d0f690)
- Cancel stream on early consumer stop; restore go directive rationale (a2803a4)
- Retire copy donors before deleting their index (122c6e6)
- Detect a donor re-ingested during a copy via a generation token (f979992)
- Close final-review gaps in library copy mode (ee833b5)
- KG stage extracts leaf chunks only; RebuildKGForFile tests; cache hit/miss metric (6f9f1ea)
- Copy falls back to simple config, serialises per target, tighter tests (b07534c)
- Treat a swallowed RAPTOR cluster failure as a degraded ingest (53f39e9)
- Publish index fingerprint only after a complete, non-degraded ingest (0080da8)
- Parse cache skips degraded parses and keys on startup parser identity (2dd2e6c)
- Final review fixes — rename keeps extension, userFileId in KB file list, dedup KBs, CSV sheet name, quota validator, docs (9f6086b)
- Screen academic imports in public KBs; single origin source for publish screening (79acc81)
- Stop dropping chunks another file already holds (f082b2d)
- Prompt suggestions align with the composer text column (8feda10)
- Drop stale setIsAtBottom call that broke sending (9f9ac95)
- Centred workspace search on design-system 0.44.1 (907c7b1)
- KB cards keep footer chips inside and share one height (2ae02df)
- Drop duplicate manifest link, add mobile-web-app-capable (79f0346)
- Heading and focus defaults move into the base layer (f7fa704)
- Drop jetbrains mono, monospace only inside code boxes (10d85a9)
- Heading and new chat stay sticky while chats scroll (d86e15f)
- Branch rail only when the tree has a fork (8721a61)
- Centred chat column, full-width scroller, unclipped history (5643678)
- Mount the shell's providers on the tools route (95d3f3a)
- Fill the topic grid to the container, not to breakpoints (abcb30d)
- Drop the footer from the authenticated chrome (0fb2d6d)
- Drop the workspace header's own theme button (edfd360)
- Tour trigger gets an id, toasts move out of its corner (9fb60fb)
- Escape the NUL delimiter so the file is not binary (b42312a)
- Wrap app utilities in @layer so variants can win (9e1dab0)
- Allow a PascalCase component name after the colon (e80a91d)
- Resolve theme before first paint, no dark-mode flash (05731d8)
- The legal pages onto Container + PageHeader, one h1 (d2d83df)
- Consume design-system v0.24.0, single h1 on admin pages (37e6aa2)
- Mount ToastProvider above the auth split, not inside it (869b42a)
- Drop the sparkles icon from the login submit button (d39370f)
- The login default logo is the DS wordmark, SSO button is primary (349fda8)
- Align numeric step attrs, drop the unfocusable select constraint (272a27d)


### Performance
- Stream follow-up suggestions before the factcheck ends (da77784)
- Condense from the history the turn already loaded (972bbe1)
- Cap helper llm calls and route them via the fast tier (57a1284)
- Fetch neighbor chunks for different files in parallel (db5ea6c)
- Reject over-budget library selections before tokenizing (b3a4207)


### Refactoring
- Export message helpers (fa5957b)
- Extract import and add-from-library logic for reuse by agent chat (de82c63)
- Share scope-id injection; tighten DecodeChoice and precedence test (1e3e98f)
- Extract parse step and RAPTOR tail from processFile (e52e5a9)
- Extract upload validation into internal/uploadcheck (3a9dbf3)
- Hand-rolled badges move to the ds Badge (18d58a3)
- Agents section and picker on DS controls (a098dc5)
- Chat is the only KB view, old workspace routes removed (c57ec18)
- Drop own frame and brand, move the retry row (88e6a90)
- Mount the KB screen on AppShellLayout (b7ba291)
- Gate the agents row, Admin moves to the user menu (12f4842)
- Drilled props onto context, 38 down to 18 (990b0ad)
- The three dashboards onto the DashboardLayout template (5311bdd)
- Login and LegalPage onto the AuthLayout template (1c75a93)
- AdminEvalTab and AdminConfigsTab onto DS primitives (a82b453)
- AdminAgentTab onto design-system primitives (c73a972)

## v0.11.2 — 2026-10-08

### ⚠ Upgrade notes

No migration (still 0074), no changed `site_config` default, no re-ingest.
The repository moved to `github.com/KI4JLU/JustRAG`, and images are now
published as **`ghcr.io/ki4jlu/justrag`** (`:vX.Y.Z`, `:vX.Y`, `:stable`).
The old `ghcr.io/lutzi92/justrag` receives no new builds and has no
redirect: a deployment still pulling `ghcr.io/lutzi92/justrag:stable` keeps
running v0.11.1 without any error. Point every compose host (update its
checkout or set the image explicitly), the k8s worker manifests and the
separately managed `go-server` Deployment at the new path; if the package is
private, the cluster's `imagePullSecret` needs read access to the KI4JLU
package. Images up to v0.11.1 exist only at the old path. The compose files
also pull minio from the `pgsty/minio` community fork now, because
`minio/minio` was removed from Docker Hub.

### Fixes
- Pull minio from the pgsty community fork (cad0e58)

## v0.11.1 — 2026-10-06

### ⚠ Upgrade notes

No upgrade actions required. Security patch on top of v0.11.0: no migration
(still 0074), no changed `site_config` default, no re-ingest. It fixes a
worker crash / memory exhaustion from a crafted spreadsheet upload (excelize
GO-2026-6452, GO-2026-6453) and an endpoint-URL leak into info logs when OTel
tracing is on (GO-2026-6505). Recommended for every v0.11.0 deployment.

### deps
- Bump excelize to v2.11.0 and OpenTelemetry to v1.45.0 (GO-2026-6452/6453/6505) (ed99553)

## v0.11.0 — 2026-10-06

### ⚠ Upgrade notes

- **Seven migrations, 0068 – 0074; the highest is 0074.** v0.10.0 ended at
  0067. Compose applies them through the `migrate` one-shot service;
  **Kubernetes does not** — run `/app/migrate` out of the `v0.11.0` image before
  `kubectl apply` (`docs/runbooks/release.md`, "Deploying a release"). A release
  carrying a migration has **no one-step rollback**. Per-migration notes follow.
- **Migration 0069 required** (spreadsheet ingest rework). Adds the
  `tabular_catalog` v2 columns, `tabular_column_values`, `tabular_query_log`
  and `files.parse_report` / `stage_detail`. Spreadsheets ingested before it
  keep their old materialisation until **Rematerialise** is run per KB
  (`POST /api/kb/{id}/tabular/rematerialize`, KB admin) or the files are
  re-ingested. The read-only role behind `JUSTRAG_DB_URL_READONLY` needs one
  more grant — `GRANT SELECT ON tabular_column_values TO <readonly_role>;` —
  see the "Structured spreadsheet Q&A" recipe for the full list. The tabular
  router (`chat_tabular_router_enabled`) ships **ON** but acts only on a KB
  that has spreadsheet tables **and** `chat_tabular_query_enabled` on, so it
  changes nothing elsewhere. The three `tabular_semantic_*` /
  `chat_tabular_semantic_columns_enabled` keys are **removed**. Spreadsheet
  uploads over `tabular_max_file_bytes` (500 MiB) now answer 413, and
  `k8s/worker-heavy.yml` raises the heavy worker's memory to 2 Gi to match the
  ingest defaults (`docs/runbooks/spreadsheet-ingest-ops.md`).
- **Migration 0070 required** (scheduled in-app eval). Adds
  `eval_golden_sets.schedule` / `next_run_at` and `eval_runs.scheduled`.
  Additive: every golden set starts `manual`, so nothing runs until an admin
  schedules one. Scheduled runs publish `rag_eval_scheduled_metric` and
  `rag_eval_scheduled_regression`; alert on the latter.
- **Docling sidecar: apply the updated manifests** (`docker-compose.docling.yml`,
  `k8s/docling.yml`) if you run it. `DOCLING_SERVE_ENABLE_REMOTE_SERVICES=true`
  is **required** for image captioning — without it docling refused the
  captioning pipeline and *every* PDF/DOCX/PPTX silently fell back to the
  built-in parsers; the worker now probes for this at startup and logs an
  error. The image is pinned to `docling-serve:v1.32.0`, and the worker
  converts through the async task endpoints (a sidecar that answers 404 there
  falls back to the sync endpoint). Request defaults changed —
  `table_mode=accurate`, OCR languages `de,en`, heading hierarchy, a 600 s
  document timeout — and the page rebuild now keeps figure captions, the text
  inside figures, table captions and footnotes, and heading levels. All of it
  is baked into chunk text at ingest: **re-ingest** Docling-parsed KBs to get it.
- **Formulas in Docling-parsed PDFs were being dropped — re-ingest affected
  KBs.** Without formula enrichment docling returns every formula with an
  empty text, and the page rebuild skipped it, so equations never reached the
  corpus. They are now kept as their raw PDF text. New opt-in
  `docling_formula_enrichment_enabled` (default **off**) transcribes them to
  LaTeX instead, but needs the `docling-project/CodeFormulaV2` model (~611 MB),
  which the docling image does not ship: the compose overlay gains a one-shot
  `docling-models` service, `k8s/docling.yml` a `formula-model` init container
  (behind the egress proxy, uncomment its `HTTP(S)_PROXY` env; with the default
  emptyDir it re-downloads on every pod start). Switched on without the model,
  each conversion is retried without enrichment (a warn line per file) and the
  startup probe logs an error — Docling is never lost to it.
- **Chat answers render math (KaTeX).** `$…$` and `$$…$$` — and the
  `\(…\)` / `\[…\]` forms — now render as formulas. One visible side
  effect: an answer with two dollar amounts on one line (`$5 and $10`) can
  render the text between them as math. No configuration.
- **Migration 0068 required.** Adds `sync_schedule` + `next_sync_at` to
  `rss_feeds`, `confluence_sources` and `git_repo_sources`.
- **Automatic syncs move to a night window.** Every RSS feed that polled on an
  interval (15 min – 24 h) becomes `daily` and now runs once per night;
  Confluence sources with any interval — including weekly ones — likewise
  become `daily`. CERT-Bund advisory feeds therefore surface up to ~24 h later
  than before. Feeds that were already paused (not `status = 'active'`) stay
  `manual` rather than being flipped onto a nightly schedule; sources that were
  already manual stay manual. Git repositories stay manual until an admin opts
  them in — they had no scheduler before this release.
- The window defaults to 01:00–05:00 `Europe/Berlin` and is configurable in
  the admin Agent panel (`sync_window_start_hour`, `sync_window_end_hour`,
  `sync_window_timezone`).
- This release contains a migration, so it cannot be rolled back by
  re-pointing the image tag alone.

- **Migration 0071 required** (RAG Wave 3, freshness surface). Adds
  `files.published_at` and `last_success_at` on `rss_feeds`,
  `confluence_sources` and `git_repo_sources`. Compose applies it via the
  `migrate` one-shot service; **Kubernetes does not** — run `/app/migrate` out
  of the release image before `kubectl apply`, per `docs/runbooks/release.md`.
  As with 0068, a release carrying a migration has **no one-step rollback**.
  **Symptom of skipping it** (new image, old schema — the k8s case): *every*
  file creation fails, because both `CreateFile` INSERTs name `published_at` —
  uploads, RSS polls, Confluence and git syncs and the crawler all error out —
  and, since `chat_recency_listing_enabled` defaults ON, a recency-listing chat
  turn ("Welche neuen Meldungen gibt es?") returns a 500 as the window-scoped
  search selects the missing column.
- **No `published_at` backfill.** Every file ingested before 0071 keeps
  `published_at = NULL` and therefore keeps being aged by `created_at` (ingest
  time); RSS files pick the real publication date up on their next poll or
  re-ingest. Likewise, every source shows its last *attempt* with
  `syncSucceeded = false` until its next successful sync stamps
  `last_success_at`. Both are surfaced in the UI rather than hidden, and both
  heal on their own — do not hand-write either column.
- **`rag_longcontext_route_total` changed shape.** It gained a `mode` label,
  and `outcome` gained `considered` (gate on, turn eligible, classifier did not
  fire) and `map_empty`. Dashboards and alerts keyed on the previous label set
  break and must be updated. An orchestrator error that falls back to
  `PrepareChatContext` can count the same turn twice.
- **Long-context routing is now an orchestrator** (`chat_longcontext_enabled`,
  still default off). It previously lived only inside `PrepareChatContext`,
  which streaming `complex_reasoning` turns never reach, so the route was
  unreachable for the query class it targets. Deployments with the flag **on**
  will now actually see it fire — and it sits above the Supervisor in the
  ladder, below DRIFT. New key `chat_longcontext_mode` (`flat` | `map_reduce`)
  defaults to `flat`, whose prompt is byte-identical to the previous
  behaviour; `map_reduce` is opt-in and costs ~25 extra fast-tier calls per
  turn (set `AI_MAX_CONCURRENT_REQUESTS` first).
- **New optional `site_config` keys, all default-off or default-unchanged:**
  `chat_citation_spans_enabled` (+ `_max_sources`, `_timeout_ms`, `_model`),
  `chat_longcontext_mode` (+ `_map_group_size`, `_map_concurrency`,
  `_map_model`), and the global-only integer `kb_stale_days` (default 180).
- **RAG Wave 4 adds no migration.** Nothing in it changes the schema; 0071
  (Wave 3, above) is still the highest migration so far in this release.
- **`published_at` now also comes from Confluence and git.** Confluence
  **pages** are stamped with the page's current version timestamp
  (attachments stay NULL — the REST shape carries no attachment date), and
  every file of a git sync is stamped with the HEAD commit's *committer* time
  (the clone is shallow, so there is no per-file history to read). All three
  origins clamp a future date to `now`. As with the RSS case there is **no
  backfill**, and Confluence/git dates are written on file *creation*: a
  Confluence page changes by delete-and-recreate, and a git sync whose HEAD
  has not moved creates nothing — so an existing KB keeps `published_at =
  NULL` on those files until its next real sync. Nothing to run; do not
  hand-write the column.
- **Source dates on two more surfaces (additive).** OpenAI-compat's Azure-
  shaped `message.context.citations[]` entries gain `created_at` /
  `published_at`, and the KB-as-MCP `ask_kb` tool's `Source` gains `createdAt`
  / `publishedAt` — RFC 3339 in UTC, omitted when unset, so a client that does
  not read them is unaffected. The OpenAI `file_citation` **annotation** shape
  deliberately stays dateless (the spec has no slot for it).
- **`GET /api/admin/kb-overview` rows gain `syncByKind`, and the row-level
  `syncSucceeded` changed meaning.** Each row now carries one
  `{kind, lastSyncAt, syncSucceeded, syncFailing, sourceCount}` entry per
  source kind, and the aggregate `syncSucceeded` means "**every** kind with
  sources has a verified success" instead of "at least one has". A dashboard
  or alert reading the old field will see rows flip from `true` to `false`
  where one healthy source kind had been masking a dead one — that is the
  point of the change, not a regression.
- **`cmd/eval` gains a pairwise mode and a coverage judge.**
  `--pairwise-a A.json --pairwise-b B.json [--pairwise-out out.json]` compares
  two finished `--judge` reports offline: each question pair is judged in both
  orders and counts only when both agree, printing wins/ties/losses, a win
  rate with a 95 % Wilson interval, and per-route/per-question tables. It
  always exits 0 on a completed comparison (a measurement, not a gate). The
  optional golden field `expected_points` (2–6 short statements, loader caps
  ≤ 12 points / ≤ 300 runes) adds a fourth judge, `coverage`, reported as
  `mean_coverage` + `coverage_n`; rows without it skip the judge entirely.
- **Judge parsing is tolerant, and the aggregate reports per-metric counts.**
  A score emitted as a numeric string is accepted and clamped to 1–5; a
  boolean list of the wrong length is truncated or padded with a
  `judge_warnings` entry; only unparseable JSON still drops a sample. New
  aggregate fields `faithfulness_n` / `answer_relevance_n` /
  `context_precision_n` / `coverage_n`, printed as `(n=…)`. Old judge numbers
  stay comparable for well-formed responses, but `n` may be higher than before
  because fewer samples are dropped. The extractor also survives two shapes it
  used to reject outright: a reply containing **two** JSON objects (the first
  parseable one wins) and one wrapped in a ```json fence around an object that
  is complete. A reply cut off before its object closes is still an error, now
  reported as a distinct `truncated JSON` (a completion-token limit on the
  judge model is the usual cause) instead of a generic "not valid JSON". A
  `"score": null` — the judge declining to rate — is now an error too, so the
  sample is dropped: it used to unmarshal to 0 and clamp **up** to 1, silently
  recording a real "barely relevant" rating. **This is not eval-only.** The
  same `internal/eval.Judge` runs at runtime in the RAGAS background sampler
  (`ragas_sampling_enabled`, `internal/worker/ragas_sample.go`) and in the
  in-app / scheduled eval runner, so those surfaces get the same tolerance:
  expect fewer `error`-outcome samples and the `rag_ragas_*` distributions to
  shift accordingly (more samples, and no more `null` scores landing on the
  Likert floor).
- **The eval ladder now mirrors DRIFT.** `cmd/eval --production-context
  --orchestrator-dispatch=true` dispatches global-synthesis questions through
  the real DRIFT orchestrator at production's ladder position (above
  long-context) and reports `agent.orchestrator = "drift"`. A deployment with
  `chat_drift_enabled` on was previously evaluating those questions through
  long-context instead.
- **Wave 4 flipped no `site_config` default**, required no re-ingest and left
  `queryCacheSchemaVersion` unchanged (Wave 5 does flip one — see below). Both
  Wave-4 measurement tasks concluded "keep the default": `chat_longcontext_mode` stays `flat`
  (map_reduce raised coverage in both cross pairs and won 16 of 20 pooled
  decisive pairs, but the pre-registered per-pair rule missed on one pair at
  n=12) and `bm25_scoring_mode` stays `ts_rank` (on the plan-execute path with
  dispatch on, `complex_reasoning` MRR is −4.7 pp against a 2.6 pp band over 3
  repeats).

- **Migration 0072 required** (RAG Wave 5, trust surfaces) — now the highest
  migration so far in this release. One file, idempotent, **no backfill**:
  adds the `ragas_samples` table (plus a `(kb_id, sampled_at DESC)` index on
  the table it creates empty, so the README's `CONCURRENTLY` rule for
  already-large tables does not apply), `messages.conflicts jsonb`,
  `files.injection_flag boolean NOT NULL DEFAULT FALSE` (metadata-only on
  PG 11+, so no rewrite of a large `files` table) and `files.injection_detail
  jsonb`. Compose applies it via the `migrate` one-shot service; **Kubernetes
  does not** — run `/app/migrate` out of the release image before
  `kubectl apply`, per `docs/runbooks/release.md`. A release carrying a
  migration has **no one-step rollback**.
- **DEFAULT CHANGED: `chat_longcontext_mode` flips from `flat` to
  `map_reduce`.** This is the one default this wave moves. The rule was
  pre-registered as **W5-R1 on 2026-09-06**, before the measurement set was
  extended and before any of the runs existed, and all four of its criteria
  passed on 24 questions: pooled `map_reduce` win rate **0.9444** (34 of 36
  decisive judge pairs) with a pooled Wilson lower bound of **0.8186**
  (> 0.50), pooled coverage **+5.03 pp** (0.5837 vs 0.5333) against a 1.39 pp
  same-mode band, and a flat-vs-flat control at **0.3636**, inside the
  required [0.35, 0.65] window. Cost, reported and never a veto: **1.28× wall
  time**, i.e. the ~25 extra fast-tier calls per turn are unchanged. Record:
  `eval/golden/global-synthesis-de.acceptance.md` §4.
  - **Who is affected:** only deployments with `chat_longcontext_enabled` on
    (still default off) *and* a `chat_longcontext_mode` row that was never
    written. The route is otherwise unreachable, so most deployments see no
    behaviour change at all.
  - **The fallback rule is deliberately asymmetric.** An **unset** key now
    reads `map_reduce`; an **unrecognised** value (a typo) still normalises to
    `flat` and logs a warning — the safe fallback must never be the mode that
    fans out a fast-tier call per chunk group.
  - **To keep the previous behaviour, set the key explicitly:**
    `chat_longcontext_mode = flat` (globally, or as a per-KB override).
  - Before leaving the new default in place on a busy deployment, set
    `AI_MAX_CONCURRENT_REQUESTS` to the backend's safe ceiling: the per-turn
    map fan-out is bounded, the deployment-wide product of fan-outs is not.
  - Two diagnostics, neither a decision input: faithfulness came out
    marginally *lower* for `map_reduce` (0.461 / 0.533 vs 0.464 / 0.569 — a
    findings block is a lossy intermediate), and answer relevance is saturated
    at 1.000 on this route and unusable as a signal.
- **New `site_config` keys (Wave 5).** `ragas_samples_retention_days` (90,
  range 1–3650, global-only); `chat_conflict_surfacing_enabled` (**false**,
  per-KB) + `chat_conflict_model` (fast-tier chain) + `chat_conflict_max_chunks`
  (12, 2–30) + `chat_conflict_timeout_ms` (6000, 1000–30000);
  `ingest_screening_enabled` (**true** — it is a flag, not a filter, and the
  key is its kill switch) + `ingest_screening_window_runes` (600, 100–5000);
  `chat_answer_degenerate_run_limit` (400 runes, `0` disables, otherwise
  clamped to 50–100000, global-only). Only `ingest_screening_enabled` is
  on by default, and it changes nothing about the corpus.
- **The RAGAS sampler now persists what it scores.** With
  `ragas_sampling_enabled` on, each sample writes one `ragas_samples` row
  (nullable scores, `judge_model`, judge errors) so a bad score can be
  attributed to a turn instead of only alerted on. A nightly `ragas_daily`
  maintenance pass (24 h, `WORKER_MAINTENANCE`) publishes the new gauges
  `rag_ragas_daily_mean{kb,metric}` and `rag_ragas_daily_n{kb}` over the
  trailing 24 h and prunes past the retention. **Both gauges share one 500-KB
  cardinality budget with an `overflow` series whose value is meaningless**
  (last-write-wins across every KB past the cap) — alert on its *presence*,
  never on its number. Nothing to run; the table starts empty and fills at the
  existing sampling rate.
- **Ingest prompt-injection screening ships ON.** Every newly ingested file
  from an external source (`rss`, `confluence`, `git`, `crawl`) is screened
  once before chunking and the verdict recorded on the `files` row. Uploads and
  spreadsheets are never screened. **It is a flag, not a filter**: chunking,
  embedding, retrieval and answer-time behaviour are byte-for-byte unchanged,
  and there is no quarantine. Expect **badges on documents that legitimately
  quote instructions** (prompt-engineering docs, incident reports) — a badge is
  all that happens. New metric `rag_ingest_injection_flag_total{origin}`; kill
  switch `ingest_screening_enabled=false` (checked before any store call, so
  off is genuinely free). No backfill: files ingested before 0072 read as
  "never screened" (`injection_detail IS NULL`) until their next re-ingest,
  which is a third state distinct from "screened and clean".
- **Degenerate-answer guard ships ON, on every answer surface.** When a
  streaming answer collapses into a repeated character or a repeated ≤ 4-rune
  pattern longer than `chat_answer_degenerate_run_limit` (400 runes), the
  completion is aborted, the run is stripped, and a one-line notice is
  appended in the answer language; non-streaming surfaces strip post hoc. New
  metric `rag_answer_degenerate_total{surface}` (`web|api_v1|openai_compat|mcp`)
  — **alert on any non-zero rate**: the guard contains the symptom, it does not
  fix the model. 400 sits well above any realistic Markdown table rule (~300),
  so normal answers cannot trip it; `0` disables it everywhere.
- **Additive API fields (no client breaks; every one is omitted when unset).**
  `GET /api/admin/kb-overview` rows gain `ragas: {n24h, faithfulness,
  answerRelevance, contextPrecision}` (24 h window, key absent when the KB has
  no sample) and `injectionFlagged` (an int, always present).
  `GET /api/kb/{id}/files` rows gain `injectionFlag` (bool, always present) and
  `injectionDetail` (object, omitted when NULL). Chat gains `conflicts` — a
  **bare array** of `{claim, sourceA, sourceB, kind, newer, fileA, fileB}` on
  the SSE frame right after `sources`, on the non-streaming body, in
  `messages.conflicts` and on reload; the key is omitted entirely when there is
  nothing to report, so a turn without conflicts streams exactly the frames it
  streamed before. `conflicts` only ever appears with
  `chat_conflict_surfacing_enabled` on, which is off by default.
- **Conflict / supersession surfacing ships OFF and the measurement says leave
  it off.** Both pre-stated gates failed on the Wave-5 fixture run: 0 of 8 CERT
  NEU/UPDATE pairs flagged (a fixture property — MMR never assembles both
  halves of the queried pair; on pairs the detector did see, 12 of 37
  opportunities hit with direction correct 12/12 and zero invented pairs), and
  a 0.124 false-positive flag rate on the PPM set against a ≤ 0.10 bar. **That
  0.124 was measured BEFORE the detector fix in this release and is an upper
  bound** — two of the thirteen entries paired a file with itself (duplicate
  chunks of one document), and a third reported the same pair twice with
  opposite `newer` directions; both defects are fixed in this release (Wave-5
  final fix wave: a conflict whose two sources resolve to the same file id is
  dropped, and mirrored duplicates collapse into one entry whose direction is
  re-decided from the file dates). Re-measuring the fixed detector is a
  roadmap item; until that happens the rate must not be used in either
  direction. Cost when on: one extra fast-tier call and
  +631 / +268 ms per turn; retrieval is untouched (identical to three decimals
  on/off). Record: `eval/golden/cert-recency-de.acceptance.md`.
- **Reminder: `internal/eval.Judge` is shared with the RAGAS sampler.** Any
  judge-parsing change in this block (see the Wave-4 tolerance entry above)
  affects the runtime RAGAS sampler and the in-app / scheduled eval runner as
  well as `cmd/eval`, and now shows up in `ragas_samples` rows too — a judge
  that fails to parse is persisted as a row with nil scores and its
  `judge_errors`, not dropped.
- **`cmd/eval` gains two flags.** `--conflict-surfacing on|off` overlays
  `chat_conflict_surfacing_enabled` for one run (no `site_configs` mutation)
  and records each question's `conflicts` array in the JSON report.
  `[--pairwise-out pooled.json] --pairwise-pool a.json b.json` pools two
  finished pairwise results over their decisive pairs, recomputing (never
  averaging) the win rate and printing Wilson bounds from both perspectives.
  **Flag ordering is load-bearing:** Go's flag parser stops at the first
  positional argument, so other flags must precede the two paths; a trailing
  flag is rejected with an explanation. Both inputs must put the same
  configuration on side A — the command warns but cannot verify it.

- **Migration 0073 required** (RAG Wave 6). One column, idempotent, **no
  backfill**: adds `agent_decisions.policy_rule smallint` (nullable — which
  `chat_orchestrator_policy` rule, if any, pinned a turn's orchestrator).
  Compose applies it via the `migrate` one-shot service; **Kubernetes does
  not** — run `/app/migrate` out of the release image before
  `kubectl apply`, per `docs/runbooks/release.md`. A release carrying a
  migration has **no one-step rollback**.
- **New `site_config` keys (Wave 6), both GLOBAL-ONLY and both default to
  the empty/no-op value, so no deployment's behaviour changes until an
  operator writes one:**
  - `chat_orchestrator_policy` (default `[]`) — an ordered table of routing
    rules `{when: {...}, orchestrator: drift|longcontext|supervisor|
    plan_execute|plan_execute_dag|agentic|standard, mode: force|prefer}`,
    evaluated after the comparison/team/corpus-table arms and before the
    flag ladder, so a rule can route ANY query type (not only
    `complex_reasoning`, which is all the ladder itself ever dispatches).
    `force` ignores the named orchestrator's feature flag; `prefer` only
    applies when that flag is already on. An empty policy leaves the ladder
    byte-for-byte unchanged (pinned by a frozen-ladder test). Validated at
    save time (`internal/siteconfig.ValidateGlobalValues`); the admin Agent
    panel gained a JSON editor with a rule-preview table. Trajectory event
    `orchestrator_policy`; recorded per turn in the new
    `agent_decisions.policy_rule` column when a rule actually applied.
    `cmd/eval --policy '<json>'` measures a candidate policy against a
    golden set without touching `site_configs`.
  - `chat_answer_tools_by_route` (default `{}`) — maps a route (`lookup` /
    `enumeration` / `complex_reasoning` / `global_synthesis`) to the
    answer-time tool names (14 built-ins only) the catalog is filtered to
    on that route, enforced at both the catalog projection and the
    dispatch boundary (a prompt-injected model can still emit a call for a
    tool hidden from its catalog). Wraps the `ToolDispatcher` interface, so
    it composes structurally — not on any production path today — with a
    per-agent allowlist into the intersection of the two, most-restrictive-
    wins. **A turn with no classified query type (today: a
    transform/reformat follow-up) gets NO answer tools once ANY route is
    configured** — it cannot match a route key by name, so it is treated
    as fully restricted rather than unrestricted. Trajectory event
    `answer_tools_route` (`Decision: "unknown"` for that case).
    **`rag.completion`'s `answer_tools_path` log field changes meaning**:
    it now means "the tool loop actually ran," not merely "tools were
    configured/enabled" — a route restriction or the unclassified-turn
    case can leave `chat_answer_tools_enabled` true while this field reads
    false. Update any dashboard that reads it as a simple flag mirror.
- **`cmd/eval` gains two more flags.** `--policy '<json>'` (above) and
  `--chat-overlay key=value` (repeatable) — a generic per-run overlay for
  any OTHER chat-layer `site_config` key the same reader serves (used to
  re-test `chat_conflict_max_chunks` without a dedicated flag);
  `--chat-overlay chat_orchestrator_policy=…` is rejected in favour of
  `--policy`, which validates.
- **Judge decoder failures now get one bounded retry, not a dropped
  sample.** A JSON decoder failure (a brace-balanced-but-invalid object —
  a raw newline, an unescaped quote, or a trailing comma inside a string;
  not truncation, not fences) re-asks the judge exactly once with the
  decoder's own error appended, localized to the question's language. The
  parser itself is unchanged — this is a retry, not a new tolerance. Every
  attempted retry, success or failure, is recorded in `judge_warnings` as
  `retry:<metric>` and increments the new metric
  `rag_judge_retry_total{judge}`. **Not eval-only:** the same
  `internal/eval.Judge` backs the runtime RAGAS sampler and the in-app /
  scheduled eval runner, so both inherit the retry and the metric too.
  Measured on the 24-question global-synthesis set: 0 retries, 0 remaining
  failures (the baseline being replaced is 2 decoder failures in 384 judge
  calls across the Wave 4/5 measurement runs).
- **`internal/eval.ParseGoldenSetContent` (the admin UI / DB-backed golden
  set path) now accepts JSONL, not only a JSON array.** The shape is
  auto-detected from the first non-whitespace byte (`[` = array, else
  JSONL with `#`/blank-line comments skipped, sharing the same line parser
  `cmd/eval`'s file loader uses), so a set authored as JSONL can be pasted
  or uploaded through the admin UI directly. A row carrying `turns`
  (multi-turn conversations) is still rejected on both shapes — only
  `cmd/eval` can replay one.
- **`FileDates` now threads through `publicapi` and `openaicompat`, not
  only `mcpserver`.** Both surfaces' `ChatContextParams` carry a real
  `FileDateLookup`, but neither is load-bearing yet for conflict
  surfacing: both surfaces deliberately run `PrepareChatContext` with a
  **nil site-config reader** (they read `site_config` for exactly one
  other thing, the degenerate-run-guard limit), so
  `chat_conflict_surfacing_enabled` always evaluates false there and the
  gate can never fire on those two surfaces regardless of the per-KB
  setting. `mcpserver` passes a real reader, so its `FileDates` is
  load-bearing: with the flag on for a KB, `ask_kb`'s supersession
  direction now resolves from real dates instead of always `unknown`.
- **Conflict surfacing re-measured on the fixed detector — still no
  recommendation to enable it, at any cap.** The 8 CERT NEU/UPDATE pair
  questions were rewritten to name the advisory and ask for the delta
  since the first version, with both halves in `must_cite_file_names`. At
  the default cap (`chat_conflict_max_chunks = 12`) both halves ARE in the
  assembled retrieval pool, but the non-cited half sits at score rank ≈15
  — outside the detector's 12-source window — so 0 of 8 pairs flag (a
  **detector-window** finding, not a retrieval finding: the earlier
  hypothesis that MMR discards a half does not hold once measured
  directly). Forcing the cap to its clamp maximum (30) makes all 8 of 8
  flag with the correct direction, but the PPM false-positive rate roughly
  triples (0.281 / 0.303 vs 0.112 / 0.101 at cap 12, two runs each).
  Neither cap passes both pre-registered criteria at once.
  `chat_conflict_surfacing_enabled` stays default OFF and
  `chat_conflict_max_chunks` stays default 12 — **no default change**.
  Record: `eval/golden/cert-recency-de.acceptance.md`.
- **Admin eval-run table gains sortable Team and Score columns, no
  migration.** Both are read out of each run's existing `report` JSONB
  (`eval_runs`, migration 0038) rather than a new column; the team
  selector also shows the last completed run's score next to each team
  name.
- **CI's integration-test package list gained `internal/adminagentmetrics`.**
  The step enumerates packages explicitly rather than globbing, and the
  new `policy_rule` integration test needed adding.
- **Migration 0074 required** (RAG Wave 7) — now the highest migration in
  this release; **`bm25_tiered_boost_enabled` is removed.** The
  key, its per-KB registry row, the keyword-arm CASE it rendered, the
  `--bm25-tiered-boost` eval override and the admin checkbox are all gone.
  0074 deletes any stored row from `site_configs` and `kb_site_configs`; its
  Down is deliberately a no-op. Compose applies it via the `migrate`
  one-shot service; **Kubernetes does not** — run `/app/migrate` out of the
  release image before `kubectl apply`, per `docs/runbooks/release.md`.
  The key shipped default **off** and was deprecated in 2026-09 after the
  Wave-2 A/B measured it net negative on every route under `ts_rank` and
  neutral under `bm25` (the grid in `docs/retrieval.md` §"Keyword arm
  scoring: ts_rank vs BM25 (2026-09)", cells B and D — the Wave-3 retune
  record ran with the boost off throughout and is not the retiring
  measurement), so a deployment that left it unset sees no ranking change
  at all — a deployment that had it **on** loses that boost and its ranking
  changes on upgrade. As with every migration-carrying release there is no
  one-step rollback.
- **`cmd/eval --print-keyword-sql`'s JSON lost its `tiered_boost` field.**
  A documented diagnostic output shape change; the rendered statements also
  no longer carry the `* <boost>` factor (it was the constant `1` with the
  boost off, so scores are unchanged). `eval/fixtures/bm25-scale/time-keyword-sql.sh`
  reads only `executable_sql` and is unaffected.

### Removed

- **`bm25_tiered_boost_enabled` (deprecated 2026-09, Wave 3).** Removed end
  to end: `siteconfig.kbConfigRegistry`, `vector.KBVectorConfig.BM25TieredBoost`
  and its site-config parser, `buildBoostExpr` plus the CASE in both keyword
  scoring modes, the `keyword_arm`/`keywordSQLInput` plumbing,
  `keyword_sql_print.go`'s `tiered_boost` JSON field,
  `cmd/eval --bm25-tiered-boost`, `admineval.snapshotConfigKeys`,
  `pipeline/nodes.go`, the AdminAgentTab checkbox and its two translation
  keys. Migration 0074 deletes the stored rows. The measurement that retired
  it stays in `docs/retrieval.md` §"Keyword arm scoring: ts_rank vs BM25
  (2026-09)" (the Wave-2 grid, cells B and D).

### Documentation
- Drop the last tiered-boost mentions; 0074 is the highest Unreleased migration (47f7dc3)
- Point the tiered-boost history note at the Wave-2 A/B that retired it; comment grammar (c2803c5)
- Per-wave conflict-surfacing wording; plan_execute-2 routed count (435ccca)
- Final-review corrections — tool-set SQL, policy record citations and numbers, comparability caveat, CHANGELOG (ba6b9b0)
- Wave 6 follow-up — fallthrough event wording; unclassified turns and answer_tools_path for per-route tool sets (7153b55)
- Wave 6 — orchestrator policy, per-route tool sets, team score column, judge retry, JSONL golden sets, conflict re-measurement (7d9872e)
- Wave 5 — RAGAS persistence, conflict surfacing, ingest screening, degenerate guard, Confluence parse unification, extended synthesis set; chat_longcontext_mode default decision with numbers (e6dcf21)
- Chat_longcontext_mode re-measured on the extended set under the pooled rule (W5-R1); decision (ede3c5c)
- Conflict surfacing measured on the CERT supersession pairs + PPM false-positive check; --conflict-surfacing override (b30c561)
- Wave 4 — honest judges, pairwise + coverage instruments, DRIFT in the eval ladder, freshness carry-overs; default decisions with numbers (ef0e369)
- Wave-4 flat vs map_reduce re-measurement with coverage + pairwise judges; chat_longcontext_mode decision (46c8992)
- BM25 ts_rank vs bm25 with orchestrator dispatch on, 3 repeats per cell; bm25_scoring_mode decision (f3a9549)
- Expected_points corrected (G01/G08/G12) and broadened for the "alle" questions (7ebf72f)
- Expected_points authored for the global-synthesis set (coverage judge curation record) (24bd17d)
- Wave 3 — span-verified citations, long-context orchestrator + map-reduce, freshness surface, BM25 follow-ups; default decisions with numbers (1f29a29)
- State the Wave-2 comparison honestly (dispatch on vs off), recall not universal, parallel-plan caveat; fixture script minors (d663a58)
- BM25 retune grid under bm25, 100k-chunk cost check, tiered-boost deprecation note (895f7d7)
- Global-synthesis golden set (gitignored) + long-context flat vs map_reduce judge A/B acceptance record (93d9b21)
- Cite the overall-MRR noise band for the tiered-boost side finding (dfd0468)
- Wave 2 — BM25 mode + stats, multi-turn fixture, CERT fixture; default decisions with numbers (279b8e1)
- CERT fixture — scratch output paths, kb-id validation, dispatch-off acceptance table (715b1bd)
- BM25 vs ts_rank A/B on production-ppm-2026-08 (grid, noise band, decision) (6e1e274)
- Multi-turn README provenance wording; recompute acceptance deltas from raw floats (f008e21)
- Multi-turn-de golden set (gitignored) — README schema, acceptance record with keep-raw on/off/noise (07106ae)
- Scheduled eval + regression gate, --baseline, rerank depth knob, raw-query lane, dedup dimension note (831b208)
- Acceptance Run 3 — fire rate 1.000, SQL error rate 0.000, correctness 0.960: PASS (b7b5cf7)
- Acceptance Run 2 — router fix confirmed (SQL error rate 0.040), fire rate 0.767 pending Supervisor eval-adapter wiring (a25cee8)
- Phase 4 — spreadsheet ingest ops runbook, recipe rewrite, knob reference, CLAUDE.md index (474e6ca)
- Night-window sync scheduling (b8c065d)


### Features
- Render math in chat answers with KaTeX (5f0cc74)
- Opt-in formula transcription to LaTeX (docling_formula_enrichment_enabled) (9538403)
- Chat_longcontext_mode default → map_reduce (W5-R1 passed on the 24-question set); safe fallback for unknown values (598d7ff)
- --pairwise-pool; global-synthesis set extended to ≥ 24 questions (curation record) (15c383a)
- Degenerate-run guard on the answer path (chat_answer_degenerate_run_limit, default 400): abort, strip, notice, trajectory + metric (a9552ba)
- Prompt-injection screening flag on external-source files (files.injection_flag/detail), admin badges, ingest_screening_enabled kill switch (7324e68)
- --conflict-surfacing override and per-question conflicts in the report (32ccf54)
- Conflicting-sources badge + popover on messages (d5d2918)
- Conflict/supersession surfacing — one fast-tier call over the assembled set, addendum + persisted conflicts + SSE frame (chat_conflict_surfacing_enabled, default off) (10b4c27)
- RAGAS 24h sample stats per KB in the overview (d31e7a9)
- Persist sampler results (migration 0072 ragas_samples), nightly per-KB gauges, retention (dd8bb78)
- Published_at for Confluence (page version) and git (HEAD commit); source dates on the OpenAI-compat and MCP projections (2072a74)
- Per-kind sync status in the KB overview (syncByKind; aggregate success requires every kind) (90c661e)
- Coverage judge over optional expected_points golden field (mean_coverage + coverage_n) (7c61d58)
- --pairwise A.json B.json — position-debiased pairwise preference judge over two judged reports (win rate + Wilson interval, per route) (32fb362)
- Mirror the DRIFT orchestrator arm in the eval ladder (position above long-context), cache its ChatContext (4f8ff88)
- --print-keyword-sql renders both keyword-arm builders; bm25 scale fixture; tiered-boost deprecation help (e81e763)
- Source dates on citations and source cards; admin KB overview staleness/last-sync columns; shared date utils (bd95a14)
- Source dates on ChatSource, COALESCE effective date, admin overview staleness + last sync, rag_source_sync_age_seconds (55d700a)
- Migration 0071 — files.published_at (RSS) + last_success_at per source table (ed77540)
- --longcontext on|off and --golden-query-type run overrides for cmd/eval (5b1b59a)
- Long-context orchestrator (OrchLongContext) with flat | map_reduce consumer (chat_longcontext_mode), findings extraction, trajectory events, eval ladder mirror (99917f3)
- Highlight span-verified citation quotes in the source popover; admin keys for chat_citation_spans_* (d90a51e)
- Span-verified citations — verbatim quote extraction, exact rune-offset match, CitationStatus.span (chat_citation_spans_enabled, default off) (f9a0941)
- Synthetic dated CERT fixture (40 advisories, seed + backdate script, 25 questions), recency lister wired into eval adapters, acceptance record (f549213)
- Bm25_scoring_mode (ts_rank | bm25) - pure keyword SQL builder, BM25 scoring from per-KB ts_stat tables, per-query fallback, keys + admin UI (f8c7c65)
- BM25 statistics tables (kb + term, per dim), ts_stat refresher, stale-KB maintenance sweep, eval --refresh-bm25-stats (1c7e641)
- Multi-turn replay adapter (condense from fixture history, answer_ref via prior sources), per-turn-kind aggregates, --keep-raw (1cd19c8)
- Multi-turn golden format (turns[], history, turn kinds) and per-turn expansion (d721d34)
- Rerank_candidate_depth (+ per-route) knob and a real chat_longcontext_top_k key (850702d)
- Search the raw last-turn utterance alongside the condensed rewrite (chat_condense_keep_raw_enabled, default off) (debb163)
- Schedule dropdown per golden set + regression-threshold keys in the admin panel (5750d2c)
- Scheduled runs diff against the previous scheduled run and publish rag_eval_scheduled_* gauges (74018db)
- Night-window scheduled eval runs via the sync sweeper (TypeEvalScheduled -> TypeEvalRun) (5edb43d)
- Golden-set schedule + next_run_at, eval_runs.scheduled, sweeper store contract (mig 0070) (5df9283)
- --baseline compare with per-route delta table and regression exit code 3 (9148bbd)
- Tabular_expected golden field scopes the router fire-rate denominator (R75) (cbb6292)
- Thread the tabular router into trajectory runs under --production-context (d354a90)
- Chat_tabular_guidance_max_tokens; tabular_router_sql on every SQL-producing outcome; router in trajectory runs (beb63fe)
- Tabellen detail modal per spreadsheet + live stage_detail line under the ingest indicator (2b7fb7b)
- Large-spreadsheet semaphore — bounded concurrent reads per worker; waiting files report the slot wait (9f7e33c)
- GET /api/kb/{id}/files/{fileId}/tabular — per-file parse report + table DTO (c233baa)
- Size/concurrency keys; oversize uploads answer 413 with the limit (0dc5062)
- Spreadsheet ingest rows/duration/outcome metrics; router outcome normalisation test (f46fc76)
- Periodic sweep of orphaned tabular tables (R65) (90b2c92)
- Convert through the task endpoints; chart values as a table; live-verified captioning (b17067f)
- Use the sidecar's full capability set and make captioning actually work (06b6d4b)
- Per-KB tabular guidance with catalog summary replaces the chart-only snippet; profiler grid as JSON (45380c8)
- SQL log written post-response with the AI message id; router metrics; eval tabular trace and rates (1e40f84)
- Table_query validates on the SQL AST, runs time-boxed read-only, describes shadows and id columns, attributes sources (5111513)
- Chat_tabular_router_* keys — registry, snapshot, pipeline projection, admin tab (bb867a3)
- Run the tabular router on the standard and Supervisor paths; quoted id phrases + forced simple BM25 arm; six router readers; dispatch + CLI wiring (af6a1c4)
- Deterministic tabular router — cues, value lookup, validated SQL, repair loop, KV injection (ac68a75)
- SQL-generation prompts, structured router call, answer-prompt guidance and addendum; promptsafety leaf package (R37) (8c8c052)
- Pure-Go SQL AST validator (cockroachdb-parser) and read-only time-boxed executor (6a9a216)
- Tabular cue classifier and identifier-literal phrase promotion (7675bea)
- Value lookup, token-budgeted schema summary, query log writer (7468992)
- Per-KB rematerialize endpoint re-ingests spreadsheet files (156bd15)
- Max-rows/embed/values config keys; numeric-aware charts and describe; drop dead semantic-column keys (b5270ea)
- Route spreadsheets through the tabular ingester (skip enrich/KG/HyPE/RAPTOR), persist parse report + live stage detail; wire worker; drop Phase-1 compat stubs (7e1a591)
- SpreadsheetParser over the tabular ingester replaces the csv/xlsx/xls/ods parsers; render owns its Page type; drop extrame/xls (2519568)
- Ingest orchestrator — profile, LLM assist, materialise, hybrid render, parse report; AIProfiler adapter (534c45c)
- Streaming materialiser — staged COPY, server-side typing, value index; drop the buffered reader (ceda361)
- Column statistics accumulator with role-based final typing and filtered value sets (29e11b1)
- Catalog v2 schema (migration 0069), transliterating identifiers, column values store (a9c7b96)
- Key:value renderer with profile cards, forms, prose and embed cap (04ed4b6)
- LLM column descriptions with gated overrides; tabular_profile_* config keys (2da51a8)
- Derived-row detection, sheet kind classification, ProfileSheet (d81f749)
- Number/date/ID parsing, decimal-comma vote, column roles (6fa8463)
- Title rows, header scoring and block, index row, spacer columns (cfa5c03)
- Region detection with continuation merge (35b10fc)
- Hardened CSV reader (BOM, charset, delimiter) and Open dispatch (2717035)
- Streaming ODS reader with typed values, covered cells, spans (159686e)
- Fork extrame/xls with formula cached results, number formats, merges (c0f78da)
- Resolve list validations (inline, range, defined name, cross-sheet) (58a9dfe)
- Streaming xlsx sheet reader with typed cells, merges, validations (1ebf0c1)
- Xlsx workbook parts, shared strings, style classification (2d44950)
- Core cell/sheet types, A1 helpers, sample collector (90a166b)
- Night sync window configuration (a8daab7)
- Sync schedule selection for RSS, Confluence and git sources (0e41418)
- Add SyncScheduleSelect and schedule types (5db550a)
- Add the night-window sync sweeper (cbfdb50)
- Add sync_schedule and the sweeper contract (b8368b4)
- Replace sync_interval with sync_schedule + sweeper contract (82f341c)
- Replace poll_interval with sync_schedule + sweeper contract (541f983)
- Migration 0068 — sync_schedule + next_sync_at columns (f6cd70a)
- Read night window from site config, embed tzdata (3ab7bd4)
- Add syncwindow slot math for night-window scheduling (7c03bdb)

### Fixes

- **Confluence `isPageUpdated` routes through `VersionWhen()`; dead fallback
  layout removed.** No behaviour change for well-formed timestamps (the
  second literal-layout parse was unreachable — `time.RFC3339` already
  accepts the fractional-second component it was trying to catch); a page
  whose `version.when` is unparseable is now logged once per sync and treated
  as unchanged (previously silent, same "unchanged" outcome).
- **Non-streaming chat turns now record an `agent_decisions` row.** The
  non-streaming JSON response path (`writeJSONResponse`) previously recorded
  nothing, leaving every `stream=false` standard-path turn invisible to the
  admin agent-metrics panel. It now shares `recordStandardPathDecision` with
  the streaming standard path, so the mode/outcome/latency computation cannot
  drift between the two. No migration.
- **Admin eval-run table's Score sort moved server-side.** Both list
  endpoints (`GET /api/admin/eval/runs`, `GET /api/kb/{id}/eval/runs`) now
  accept `sort` (`created_at` default | `recall` | `mrr`) and `order`
  (`desc` default | `asc`) query params — validated against a fixed set,
  400 on an unknown value — and order by the run's `report` aggregate
  metrics with `NULLS LAST` (a run with no report, e.g. still queued or
  failed, always sorts last) plus `created_at DESC` as the tiebreak. The
  Score column header now refetches with these params (desc → asc → none,
  resetting to the first page each time) instead of reordering only the
  currently loaded page, which is what the previous client-side sort and
  its "sort applies to the current page only" tooltip were mitigating. No
  migration; the tooltip translation key is removed as unused.
- --policy usage guard, code_exec rejected for answer routes, stale comments (final review) (c395d34)
- Cmd/eval main split for gocyclo; RAGAS handler answer-relevance parse regression (23c4da5)
- Final review wave — conflict detector rejects same-file pairs and mirrored duplicates; forced guard on tripped API streams; pre-run prefix forwarded; trajectory labels; minors (9f3c885)
- IsPageUpdated parses Version.When through VersionWhen() (dead fallback removed) (00c9950)
- Screened-clean state written as screened_at (conditional update); rune-offset test; header count excludes uploads; indentation (25d712d)
- Open the conflicts panel from the main chat view (conflictsOpen wired in ChatView); ChatView-level test (e66e6ea)
- Conflicts persisted as the bare array (one wire shape); OFF-path short-circuit; skip on abstain; gate + frame-order tests (69ee7d0)
- Integration cleanup by id (no float-equality predicate); overflow mean help text (9278d01)
- Final review wave — judge parsers survive fenced and duplicate objects, report truncation and reject null scores, pairwise schema documents 1/2, coverage guard, clamp alias, per-file date copy, README nit (72d8d26)
- Last-sync column sorts by the worst sync kind, then its timestamp (d7fd3f6)
- Tolerant judge score/boolean parsing with warnings; per-metric judged counts in the aggregate and printer (b39bbba)
- Final review wave — verifier gate uses pre-span statuses, bounded map-reduce findings, published_at clamp, rollout symptom notes, FE minors (6e17996)
- Substitute keyword-SQL placeholders in one pass so an argument containing $N survives (b018db0)
- Index-friendly uuid lookups on the chat hot path, sync-age gauge resets stale series, help text, pointer copy (1538a29)
- Long-context route — consistent considered metric, graph/HyPE options threaded, whole-map-stage deadline, prompt fence, SOURCES rendering (f46ea9c)
- Reject malformed citation spans, fall back to plain snippet (fcfae69)
- NFC-aware quote matching that survives rune-count changes (4331b7b)
- Final-review fixes — gated + timeout-relaxed BM25 stats sweep, attempt-counted budget, cmd/eval-only multi-turn sets, doc corrections (8c46c9d)
- Slim the BM25 candidate CTE, gate both stats arms atomically, ensure stats tables in --refresh-bm25-stats (9056bf4)
- Final-review fixes — uncapped legacy rerank depth, eval integration tests in CI, detached regression ctx, empty-baseline guard, lint (c5f564d)
- Cross-file dedup looks up the KB's real embedding dimension, not the 1536 default table (6d34b39)
- Upload 413 gate and processor share one spreadsheet predicate; test-only upload cap mutator moved to export_test; n/a fire-rate line; docs wording; seed script keeps the password off argv (8538746)
- Production-context Supervisor runs get the tabular router + per-KB config; trace error propagated; column labels rendered as documentation, not identifiers (f70ad3c)
- Cap validator rejection text before it reaches the repair prompt and the router event (addc23c)
- Router writes and accepts "tabular"."sheet_…" — schema/prompt render the exact form, proposals are normalised before validation, rejection names the fix; German compound aggregation cue; capitalised-noun value lookups (c6ebc3a)
- Supervisor trajectory runs honour the per-KB tabular router config like production (98a1630)
- Walk picture items so figure captions and vision descriptions reach the page (de8fdbf)
- Hedge the capped-result sentence (row cap is an over-approximation) (f1906be)
- Final review wave — capped flag when rows hit the cap; newline-safe KV addendum; lint; read-only-pool docs; metric doc drift; fail-closed reg* depth guard; no disabled-skip noise; filtered column labels (165175e)
- Reg* arrays rejected through the cast target; U&'…' scanned without backslash escapes; digit-leading dollar tags are not openers (e5f00bc)
- Stale xlsx dimension guarded (R58); source-delete routes drop materialised tables (R60); real nil-dropper guard test (aa03b9c)
- Tabular query log skips disabled/no-table turns (R59) (fc6729d)
- Drop materialised tables on Confluence/git/RSS file deletes; open-ended regions size from the xlsx dimension (efdef55)
- Top-level literal tokenizer for the read-only gate (R54); qualified/unknown cast targets rejected (R55); locking clauses rejected (R56) (51ede71)
- Table_query regex gate exempts CTE aliases (R53); empty catalog answers 'no tables' on the execution path (3eadf60)
- Per-KB router config through the overlaid reader (R49); no phrase promotion under Enhance (R50); CLI router on the dispatch adapter only (R51); table_query wired on sqlexec (R52) (0c96a0e)
- Tabular router kill switch renders as default-on; registry help states the default (155e1bf)
- USING/NATURAL join cases; dollar-quoted strings rejected (R46); reg* casts, catalog names, AS OF and index flags rejected; qualified column names checked (R48); numeric always canonical string (R47) (0951d63)
- Tabular router reports cancelled, not fired, when the context is done before the SQL call (617f7aa)
- Tabular router — guarded phrase promotion, filtered file/sheet labels (R42), cancelled outcome (R43), Fired after schema (R44), exact-match rule for number hits (R45), outcome tests (c86600e)
- Fail-closed AST walker with eleven more descent paths (R38); top-level LIMIT only; canonical table names; quote-aware read-only gate (R39); sqlexec normalises numeric/interval/uuid and clamps the timeout (a081198)
- Double backslashes before escaping pipes in markdown cells (c921ea2)
- Fence-safe data blocks (R40), markdown-table cell escaping, sql:'' normalised to nil (cba7abf)
- CompactSchema keeps at least one table over budget (R36); isolate the value-hit ranking term; assert a substring match (1d5aa5b)
- Tabular_embed_max_rows minimum is 1 — 0 silently meant the 50k default, not cards-only (16ded3b)
- Final review wave — drop tables on single-file delete; cap value-index entries; one row classifier for markers and _rowid; range-marker tool description; §6.6 filter on list values and value index; per-block headings; embed cap 100k; heartbeats; stale help texts; lint (2070653)
- Single source of truth for spreadsheet stage skips (+ table test); ingest always drops stale tables (R17); drop dead ingest.Options fields; retry reset clears parse report (1f66ccd)
- Let the renderer supply row counts for unmaterialised regions; fail-soft per-sheet errors (R13); WithLLM + nil-resolver tests (f7118da)
- Round-1 review fixes — R9 shadow gate, per-column coercion counts, MaxRows-before-Add ordering, R12 early stop, cascade test off Materialize (9bf3b17)
- Cap only re-streaming validations; sharpen the streaming memory guard (a95b892)
- Bound xls range registration; cap validation re-reads; streaming memory guard (a40cede)
- Snapshot the tabular_profile_* keys for eval overrides (49ed860)
- Register tabular_profile_* keys with the coverage test (639ce3d)
- Make the aggregate-formula derived-row rule reachable (e9708a9)
- Harden every reader against a malformed spreadsheet (4d476a8)
- One number-format classifier; fix the trailing-'[' panic (855ee3f)
- Gutter-column merge, relative continuation, form-gate and fill rulings, fold above-table regions (0aa74d5)
- Record kind disagreements ungated; validate header-row overrides; test BuildLLMRequest (5646da7)
- Category threshold max(3,20%), text-only ID-pattern gating, fixed-width n>=3 (a2cae18)
- Record only the index row adjacent to the header block (cbe4f03)
- Track previous-row-block regions explicitly for continuation merges (4b0f2f6)
- Snapshot the previous row block before merging continuations (b172a5a)
- Trim region tops; merge continuations against the overlapping previous-block region (0de6bed)
- Keep empty TSV fields; deliver CSV blank lines as gap rows (9ec4cd4)
- Count the stopping row in ODS RowCount on ErrStop (7c946a6)
- Sign-extend and scale integer RK values; test formula result decoding (1f9c8cb)
- Resolve defined-name list validations; bound A1 column refs (a1ffba4)
- Surface corrupt xlsx parts instead of treating them as absent (9416143)
- Default new RSS feeds to daily; make sync schedule editable after creation (e308b43)
- Keep errored sources scheduled; clear stale next_sync_at on resume; gate the sweeper on git_repo_enabled (9d777d8)
- Join the sweeper goroutine before runAsLeader returns (de738a8)
- RSS backfill respects paused feeds; test the real backfill SQL (d39963c)

### Refactoring
- Export CondenseFromHistory and RawQueryForRetrieval for the eval replay (d2deb6d)
- Drop unused GetFileParseReport (kb store owns the query) (a2d1ae3)
- Replace per-source ticker schedulers with the sweeper (be4c540)


### admin
- Save hint, null handling, prefer-with-flag-off preview, sort test/tooltip (final review) (8a274af)
- Type-check every when.* field in the policy editor validator (Task 8 fix 1) (d0a2973)
- JSON editors with validation and a rule preview for chat_orchestrator_policy and chat_answer_tools_by_route (5e4d3e2)


### chat
- Deterministic non-streaming decision-row test (Task 2 fix 2) (7dd1242)
- Handler-level test for the non-streaming agent_decisions row (Task 2 fix 1) (4c120d5)
- Record an agent_decisions row for non-streaming turns (shared with the streaming standard path) (b7f2651)
- Extract finishDeepChatAnswer from tryDeepChat (funlen) (f9b7044)
- Reformat follow-ups get no tools when any route is restricted (Task 7 fix 2) (a403ae7)
- Mutation-sensitive intersection test at the dispatch boundary (Task 7 fix 1) (0668b6f)
- Per-route answer-tool allowlists (chat_answer_tools_by_route) enforced at the catalog and the dispatch boundary (W6-R8) (6e4fe6d)
- Policy hook ahead of the complex gate; forced-standard records its rule; mirror DAG parity; frozen-ladder identity test; fallthrough event (Task 6 fix 1) (910d9ad)
- Per-query orchestrator policy hook in the ladder and the eval mirror; trajectory event; agent_decisions.policy_rule (mig 0073); cmd/eval --policy (W6-R6/R10/R16) (aca3f28)
- Thread FileDates into ChatContextParams on the public API, OpenAI-compat and KB-as-MCP surfaces (W6-R2) (02cb59d)


### chatpolicy
- Orchestrator policy + answer-tools-by-route documents (parse/validate/match); global save-time validation; readers (W6-R13/R14/R15) (99102a6)


### deps
- Bump golang.org/x/crypto to v0.56.0 (GO-2026-6354/6355, ssh DoS via go-git clone) (c61d90a)


### docling
- Keep undecoded formulas instead of dropping them (70baf07)


### eval
- Server-side sort (recall / mrr / created_at) for the eval-run lists; FE uses it instead of sorting one page (696442a)
- Orchestrator policy measurement on the PPM fixture (query_type × orchestrator → recall/MRR/cost); recommendation is documentation only (8cc5a18)
- LLM-call counter on the provider client, llm_calls per question, mean latency / calls per aggregate (W6-R7) (6cdacae)
- Wave-6 retry record — matching denominators for the baseline comparison (f5950a9)
- Retry measured on the 24-question synthesis set (900c880)
- Conflict surfacing re-measured at max_chunks=30; record corrections (Wave 6 fix round 2) (1f5a369)
- Retry warning on every retry, success or not (N7) (08adb5d)
- Team and score columns on the run table, last team score next to the selector (W6-R9, no migration) (2d45072)
- Invocation-counting fake, metric asserted from the judge path, localised retry prompt (Task 4 fix 1) (7e88cd0)
- JSON-hygiene prompt line, one bounded retry on a decoder failure, rag_judge_retry_total (W6-R4) (afb3581)
- Keep array-path error precedence per row; JSONL dup-id test (Task 3 fix 1) (778f532)
- Repeatable --chat-overlay key=value chat-layer override (W6-R18) (253e1dc)
- ParseGoldenSetContent accepts JSONL (comments skipped) as well as a JSON array (W6-R3) (3190a22)
- Fix round 1 — correct MMR mis-attribution to the BM25-floor tie block, fix Q071/README contradictions, add the omitted detector supersession result (434878a)
- Pair questions name the advisory and ask for the NEU→UPDATE delta; conflict surfacing re-measured (W6-R1) (2518713)

## v0.10.0 — 2026-08-19

### ⚠ Upgrade notes

- **Migration required: `0067_kb_invite_links.sql`** (highest migration in this
  release). Compose applies it automatically via the `migrate` one-shot
  service. **Kubernetes does not** — run `/app/migrate` out of the release
  image as a one-shot pod *before* `kubectl apply`, per
  `docs/runbooks/release.md`. As always, a release carrying a migration has no
  one-step rollback: re-pointing the image tag alone does not undo it.

- **Per-KB workspace toggles are gone.** The `studio_config` mechanism — which
  let an operator switch individual workspace functions off for a single
  public KB — has been removed. Every tile is now available on every KB and is
  gated only by real feature flags (`chat_compare_enabled` for the document
  comparison, and so on). If you had switched tiles off for a KB through that
  mechanism, they reappear after this upgrade. There is no replacement and no
  action to take; the flags are the only gate now.

- **The `knowledge_bases.studio_config` column survives this release unread.**
  No Go code selects or writes it as of v0.10.0. Its `DROP COLUMN` is
  deliberately held back for the *next* release, so that a rollback from
  v0.10.0 to v0.9.0 — whose code still selects the column — keeps working. Do
  not drop it by hand.

- **Two new optional `site_config` keys**, both in the new **Workspace** group
  and both empty by default: `workspace_analysis_presets` and
  `workspace_comparison_presets`. They carry a JSON list of
  `{"label": …, "prompt": …}` entries that pre-fill the prompt field in the
  "Neue Analyse" and "Dokumentenvergleich" dialogs. Empty means the built-in
  presets apply, so no action is required.

- **No `site_config` default was flipped, no re-ingest is required, and no new
  environment variable or database grant is needed.**


### Documentation
- Note the invite-link redemption shadowing gotcha for public KBs (a96ca94)
- Describe KB invite links in the permission-model section (f5526aa)
- Clarify that the owner conjunct is redundant under the current rank order (bfefd22)
- Clarify invite-link cascade test's actual coverage (0e19d87)
- Update the privacy policy to the HRZ version of 2026-07-13 (77475a1)
- Rename is owner-only within the KB permission model (3c5569a)
- Re-point the golden set at the rebuilt KB, record the qwen3-8b baseline (78c1a2c)


### Features
- Offer your own agents' persona prompts as templates (d0b39c1)
- Dokumentenvergleich als Workspace-Kachel, Composer aufgeräumt (0a97867)
- Neue Analyse mit Preset- und Agent-Auswahl (80d953b)
- Gemeinsamer Prompt-Dialog mit Presets und Agent-Auswahl (d6af6c0)
- Comparison summary via selected team/agent, attribution updated (6b7cb25)
- Analyse über gewählten Agent/Team, fail-soft mit sichtbarem Grund (1485959)
- Prompt-Presets mit KB-Override und Preset-Endpoint (0d00a00)
- Mobile Tab-Leiste auf Verlauf/Chat/Workspace/Quellen (27259d6)
- Vereinter Verlauf links, Studio-Hälfte der Seitenleiste entfällt (a269a43)
- Workspace-Reiter statt Studio-View, Quellenleiste berechnet ausblenden (bb4547e)
- Show lastUsedAt on each invite-link row (ffbbb13)
- Include the invite-link id in create/redeem audit entries (1a0fac2)
- Redeem invite links after sign-in and open the KB (0ea56e9)
- Capture /join/<token> links across the login round trip (d7e9da5)
- Invite-link tab in the members modal (d51c44c)
- Wire invite-link routes with a dedicated rate limiter (ba3fd0d)
- HTTP handlers for invite-link create/list/revoke/redeem (8e016f5)
- Redeem invite links, raising membership without ever downgrading (c195baa)
- Invite-link store with token minting, create/list/revoke (a3b2e4e)
- Add kb_invite_links table and cascade wiring (1fc1303)
- Add terms of use to the footer legal pages (d689b3c)
- Rename KBs from the Home card and the workspace header (9a12c50)
- Owner-only rename gate on PATCH /api/kb/{id} (f368bed)


### Fixes
- Bueroklammer statt Waage fuer den Dokumentenvergleich (51e4dab)
- Zurueckknopf von den Quellen in die KB-Kopfleiste (d68111e)
- Regenerate an answer as a sibling, not a second question (904c25e)
- Date awareness, empty output, and the unguarded arms (13854e9)
- Give the dialog buttons the house shape (49869e8)
- Open generated content once it is ready (bc18416)
- Refresh the history when a research stream ends (45fdc84)
- Stop truncating research findings in the messages API (acd268b)
- Wire onStartComparison's return value through ChatView (0770a42)
- Keep the comparison attachment alive for follow-up turns (822b804)
- Final review fix wave for the UI workspace rework (b71659a)
- Carry comparison agent/team selection through send opts (133a8d9)
- Revert plain comparison prompt, exclude team-authored answer tools, cover call-site wiring (4febdfa)
- Analysis agent path uses the analysis prompt, cover run_failed + answer provenance (669ae5e)
- Cover KB-override wiring, log load failures, fix log noise (7b4a698)
- Gofmt struct-tag alignment and drop stale studioConfig from OpenAPI schema (81e5126)
- Derive mobile active tab from kbView; add swipe + mobile-branch tests (197fb06)
- Stale-chat reselect, sidebar-wiring/delete-branch/order test gaps, history label keys, mobile border (f94a8cb)
- Sichtbarkeits-Test und CSS-Spezifizität für SidebarShell (fa08bb6)
- Bound invite-link retries and keep the token out of the console (b5f81f4)
- Redact the invite token from OTel span attributes (5ffb549)
- Redact invite-link token at every remaining log sink (6ab8f9c)
- Distinguish invalid invite links from retryable redemption failures (8a7e5f2)
- Redact invite-link tokens from logs, metrics, and traces (3c3c454)
- Merge only the name after a KB rename, add title + 255-char guard (7ac5ca1)
- Propagate FileName in the retrieval-only search adapter (084a116)


### Refactoring
- Make the team tool policy opt-in; drop studio_config column (4535581)
- TeamParams-Aufbau als BuildTeamParams extrahieren (e38f170)
- Studio_config als Mechanismus entfernen (Spalte bleibt bis Cleanup-Release) (42b19e0)
- Workspace ohne eigene Artefaktliste, Auswahl kommt aus dem Verlauf (12f95c8)
- Quellen als SourcesPanel in die rechte Spalte (dbfc8f6)
- Seitenleisten-Rahmen als SidebarShell extrahieren (1e429b7)


### revert
- Pull the studio_config drop out of this branch (4b52063)

## v0.9.0 — 2026-08-18

### ⚠ Upgrade notes

- **Migration 0066** adds `usage_events` and backfills it from message history.
  The backfill scans `messages` in one statement; on a large corpus expect the
  migrate step to take proportionally longer than usual.
- **Message counts drop by roughly half** on the home KB cards and in the admin
  KB overview. They previously counted `COUNT(messages)` — user *and* AI rows —
  so a 4-turn chat read as 8. They now count turns. No data was lost.
- **Historical `/api/v1` traffic is attributed to `web`.** `messages` carries
  nothing that separates the two surfaces, so the backfill cannot distinguish
  them. Attribution is exact from this release onward. Historical OpenAI-compat
  and MCP traffic cannot be recovered at all — it was never persisted.
- `GET /api/admin/kb-overview` no longer returns `messageCount`; it returns
  `webTurns`, `apiTurns` and `lastTurnAt`.
- The KB list endpoints — including **`GET /api/v1/kb`**, the key-authenticated
  external surface external scripts pin — return `turnCount` / `lastActivityAt`
  instead of `messageCount` / `lastMessageAt`.
- **Research sessions (`chats.type='research'`) are not counted**, in either
  the migration 0066 backfill or the live recording path. An operator
  reconciling spend against the LLM gateway's own usage view should expect
  LLM-heavy research runs to be absent from this ledger.

### Documentation
- Usage ledger, migration 0066, and upgrade notes (6251e93)


### Features
- Home KB cards count turns from the usage ledger (bd1e464)
- KB overview Aktivität column and API-aware Letzte Aktivität (b948186)
- Read Aktivität from usage_events, not messages (016cca6)
- Total and 24h turn counts with the API share (0b262b6)
- Record one usage event per ask_kb call (4720d24)
- Record one usage event per accepted turn (f8c6f77)
- Record one usage event per accepted /api/v1 turn (5738eed)
- Record one usage event per accepted web turn (4c10eb7)
- Expose the authenticating API key id on the request context (de6a6f8)
- Usage.Recorder writing one usage_events row per accepted turn (c7d8513)
- Usage_events ledger + backfill of historical web turns (a378f30)


### Fixes
- Record turns strictly after acceptance on all four surfaces (357406e)
- Scope TestBackfill_IsIdempotent's count to the fixture KB (2d3edf6)

## v0.8.0 — 2026-08-17

### ⚠ Upgrade notes

- **A KB admin can now bind an agent or team they did not create — provided
  it is already attached to that KB.** `PUT /api/kb/{id}/agents/{agentId}` and
  `PUT /api/kb/{id}/teams/{teamId}` have always been on `kbAdminChain`, but the
  handlers additionally required the caller to *own* the agent and answered 404
  otherwise. A KB admin who had not created it therefore could not bind it —
  and, because clearing a default goes through the same endpoint with
  `isDefault:false`, could not remove one someone else had bound either. The
  new rule is: **the caller owns the agent/team, OR it is already attached to
  this KB.** Three answers, in order — 404 if it does not exist, 403 if it
  exists but is neither yours nor attached here, otherwise the write.
  **What this deliberately does not allow:** binding an arbitrary agent by id.
  The link row *is* the use-time authorization (chat-time resolution checks
  attachment, never ownership), so a bind makes that agent's persona, model
  override and config overrides run for every viewer of the KB, with its owner
  given no notice and no veto. Tool escalation is separately impossible — the
  per-agent allowlist is re-enforced at dispatch time and privileged tools are
  stripped unless `agents_allow_privileged_tools` is on. The listing endpoints
  (`GET /api/agents`, `GET /api/agent-teams`) stay owner-scoped. **Detach is
  unchanged** and was never owner-scoped: it can only remove a link on the KB
  you already administer.
- **A default agent/team that is switched off is now visible in the KB's
  workflow view.** `agent_kb_links.is_default` survives the agent being
  disabled, and the workflow canvas was reading the chat picker's
  `is_enabled`-filtered list — so such a KB showed „keine Vorgabe", the row
  could not be cleared, and it took effect again as soon as anyone re-enabled
  the agent. The canvas now reads a separate query that includes disabled
  entries and marks them. **No behaviour change in chat:** a disabled agent
  remains unselectable there, and a KB with a disabled default still answers
  with the standard path — which is what the canvas now says it does.
- **A default team with no active member is no longer drawn as if it answered.**
  A team can be attached, flagged default and switched *on*, and still take no
  turn at all: chat-time resolution counts only its **enabled** members, and
  zero members means the selection is dropped and the normal pipeline runs. (A
  team reaches that state by having its members switched off, or by being
  created with no members — the API accepts that.) The workflow canvas read
  only the team's own on/off flag, so it drew such a KB as fully bound: the
  binding node „aktiv", the agent/team orchestrator projected, and CRAG,
  context compression and the sufficient-context gate demoted to „bedingt" on
  every lane — for a binding that could never fire. The canvas now reports it
  as inactive with its own reason („keine aktiven Mitglieder", distinct from
  „abgeschaltet", because the remedy differs) and nothing below it is demoted.
  No behaviour change in chat.
- **The KB settings „Agenten & Teams" tab lists everything attached to the KB,
  not only your own.** It rendered the caller's agents and teams alone, so on a
  KB whose default is a co-admin's agent there was no row for it: no default
  shown, no way to detach — while the Workflow tab, one click away in the same
  panel, named it. Entries you did not create are listed, attachable,
  detachable and bindable, and marked as not editable here.
- **A KB's default agent/team applies in the web UI only — and binding one
  turns off the standard retrieval path for that KB.** Two separate facts,
  both worth knowing before you set a default:

  *Reach.* The default is applied client-side: the web UI seeds a new chat's
  selection from it and then sends that selection with every message. The
  server never consults the binding on its own, so the public API
  (`/api/v1/*`), the OpenAI-compatible layer, the KB-as-MCP endpoint and any
  non-streaming `POST /api/kb/{id}/chat` ignore it entirely and answer as if
  no default were set. This asymmetry **predates the workflow editor** — it is
  how `is_default` has behaved since it shipped — and is documented here
  because the workflow canvas now makes the binding visible for the first
  time. The canvas says so on the node.

  *Consequence.* The selection rides on every message of a chat that started
  with it — not just the complex ones — so a bound KB routes those turns,
  simple lookups included, through the agent/team orchestrator. That path does
  not run the standard retrieval pipeline, so CRAG, context compression and the
  sufficient-context gate do not execute on such a turn regardless of their
  flags. Nothing silently degrades — the specialists still retrieve — but if
  you rely on those three, do not bind a KB-wide default. Three kinds of turn
  are **not** affected and still run the normal pipeline: chats that already
  existed before the default was set (they carry their own stored selection,
  which is empty), „Verbessern"-turns, and any non-streaming request. The
  workflow canvas draws exactly this: on a bound KB those stages render
  *bedingt* — conditional, not off — rather than *aktiv*, on every lane.
- **The KB settings surface now requires an operator system role.** Reaching
  `KbSettingsPanel` — RAG Settings, Agenten & Teams, Evals, Workflow — used to
  need only KB role `admin`, which every KB owner has. Since every ordinary
  user who creates a KB owns it, that made all of them operators of the 52-key
  per-KB `site_config` registry (three of whose keys force a full re-ingest),
  of eval runs, and of the workflow presets that rewrite how a KB answers. The
  new `kbAdvancedChain` requires a system role in **`api-user`, `admin` or
  `superadmin`** *in addition to* KB role `admin`, on 22 routes: settings
  read/write/delete, workflow projection, preset preview and apply, the eval
  routes, agent/team attach/detach, and `POST /api/kb/{id}/reembed`.
  **Who loses access:** any user with system role `user`, including on KBs
  they own — they keep the KB, its files, its chats, sharing and member
  management, and lose only the tuning surface. If someone in your deployment
  legitimately tunes their own KB, promote them to `api-user`, which exists for
  exactly this and grants no admin UI. `kbaccess.EffectiveRole` and the KB-role
  ladder are unchanged; this is layered on top. `GET /api/kb/{id}/agents` stays
  on the view chain so the chat agent picker keeps working for everyone.
- **`package.json` and the k8s worker image pins were stale and are corrected
  here.** Both sat at `0.6.1` through the v0.7.0 tag — runbook steps 4 and 5
  were missed when that release was cut, so `git checkout v0.7.0 && kubectl
  apply -f k8s/` deploys **v0.6.1** workers. The tag is immutable, so v0.7.0
  cannot be repaired; deploy the workers from `v0.8.0` (or pass the image
  explicitly) if you are on that path.
- No migration (schema level stays at `0065`), no `site_config` default
  change, no re-ingest, no new env vars.


### Documentation
- Clarify that Editable says nothing about a node's other keys (940686a)
- Explain why agent configs are not conflict-checked at save time (8a59352)


### Features
- Bind a KB's default agent/team from the canvas, and confirm presets honestly (3afc517)
- Project the KB's default agent/team, and stop overstating a preset apply (b647f11)
- Add the preset picker with an honest overwrite confirmation (add623b)
- Apply presets atomically, preview overwrites, report deviations (e44ed6c)
- Price presets by projecting their own bundles (db75f68)
- Register workflow_preset and ship its reader alongside it (95447cf)
- Add curated workflow presets with a validity guard (cb7d602)
- Save, reset and refetch from the workflow canvas (dfde2f9)
- Make the workflow node inspector editable (cec36c7)
- Add the workflow node field control (afd2e1c)
- Add a safe field lookup helper for the mostly-unregistered key space (ea6b6e5)
- Add workflow field metadata types and re-export the settings writers (74da7c3)
- Ship registry field metadata with the workflow projection (ea4e89e)
- Register the drifted retrieval and orchestrator keys (f40e634)
- Make the verification and correction stages per-KB configurable (2f974e1)
- Add the Workflow tab to KB settings (ef6b141)
- Add the read-only workflow canvas with keyboard-accessible node activation (907b50f)
- Add the workflow node inspector panel (4466f50)
- Add the workflow canvas node component (c1e34f9)
- Add dagre layout for the workflow canvas (6976d56)
- Add workflow graph types and API client (8691bf0)
- Expose GET /api/kb/{id}/workflow (ea36218)
- Report per-key value origin (kb vs global vs default) (258c7c7)
- Project the node vocabulary against a KB's resolved config (e98cfcc)
- Add node vocabulary and static topology (3a984f6)


### Fixes
- Require an operator system role for the KB advanced-settings surface (a1303ee)
- Seed the tester user from TESTER_PASSWORD (5fa3edf)
- Hedge the cache claim and pin the tool-aware planner off (8ce5743)
- Honest error paths, reachable draft on load failure, single field-type mirror (0068e47)
- Derive the inspector from the live graph so a save no longer appears to revert (35395ea)
- Withhold Reset where the server would reject the DELETE (4cf350d)
- Narrow the citation-validation exclusivity claim to Self-RAG (d3311a9)
- Drop the structurally-global router key and correct three cost/gating claims (e3cb503)
- Enforce mutual-exclusion conflicts on the per-KB save path (1c03f03)
- Disclose the tool-aware DAG dependency and register the answer-tool round cap (6ea41d7)
- Correct the refine cost and regroup the context gate (0929aa4)
- Make the workflow canvas usable, accurate and reachable (b0d3093)
- Anchor node lookup to the RF wrapper, refit on lane switch, split reasonLabel (87a719b)
- Explain disabled stages, fail visibly on unknown origin, wrap long values (360ddb0)
- Use the shadow token and retarget the node focus ring to React Flow's wrapper (8b5eec7)
- Model orchestrator bypass, split factuality verifier, guard defaultOn (9472573)


### Refactoring
- Make the workflow endpoint's JSON camelCase throughout (3220f16)
- Dispatch through SelectOrchestrator instead of the inline ladder (5081b35)
- Extract orchestrator precedence into SelectOrchestrator (19e34ec)

## v0.7.0 — 2026-08-14

### ⚠ Upgrade notes

No migration (schema level stays at `0065`), no `site_config` change, no
re-ingest, no new env vars. Rollback by re-pointing the image tag works.

- **Citation page labels get narrower, and that is the fix, not a regression.**
  A citation now names the page of the chunk the retriever actually matched.
  Previously neighbour expansion merged the page numbers of the surrounding
  `context_window_size` chunks into the matched chunk's metadata, so at the
  default window of 3 a hit on page 8 was labelled with all seven chunks'
  pages — users saw `S. 8-16` for a passage living on one page. The stitched
  neighbour text still reaches the answer model unchanged; only the page
  attribution narrows. The source card's "open in document" jump now lands on
  the matched page rather than the neighbourhood's first.
- **No re-ingest.** The correct per-chunk page was always stored; only the read
  path discarded it. This holds for Docling-parsed PDFs too, whose pages come
  from item provenance through the same per-page split. The one exception is
  data ingested by **pre-v0.1.0 builds**, which baked wrong page numbers into
  chunk metadata before the Docling provenance fix — those PDFs still need a
  re-ingest, and this release makes their labels narrower but no less wrong.
- **The OpenAI-compat citation fields are purely additive.** `annotations[]`
  and `context.citations[]` are omitted rather than emitted empty, and unknown
  fields are ignored by OpenAI SDKs, so the ILIAS and OpenWebUI integrations
  need no change. That endpoint runs no citation validator, so its annotations
  reflect what the model claimed rather than what was verified — see `API.md`.

### Features
- Return retrieved sources as citations (b56e9d2)


### Fixes
- Cite the matched chunk's page, not the neighbourhood span (81c7cf6)

## v0.6.1 — 2026-08-14

### ⚠ Upgrade notes

Security-only release. No migration (schema level stays at `0065`), no
`site_config` change, no re-ingest, no new env vars, no behaviour change —
the only difference is the Go standard library the binaries are built against.
Rollback by re-pointing the image tag works.

- **Deploy this instead of v0.6.0.** `:v0.6.0` *was* published (unlike v0.4.0
  — `docker-image.yml` carries no `needs:` on the CI workflow, and `ci.yml`
  does not even trigger on tags, so a red CI run does not block the image),
  but it was built with Go 1.26.5, whose standard library carries seven
  advisories that `govulncheck` reports as reachable from called code:
  `GO-2026-6218` (net/url), `GO-2026-6091` (html/template), `GO-2026-6090`
  (crypto/tls), `GO-2026-6089` (net/http), `GO-2026-6088` (encoding/xml),
  `GO-2026-5972` (encoding/asn1), `GO-2026-5026` (x/net/idna, vendored into
  net/http). The `toolchain` floor in `go-backend/go.mod` moves to
  `go1.26.6`; the `go` directive stays at the 1.26 language baseline.
- **No dependency versions changed.** `govulncheck` still counts six uncalled
  findings — excelize, go-ntlmssp, x/net, x/crypto, klauspost/compress,
  quic-go — none of which our code reaches, so they do not gate CI. They are
  left for a deliberate dependency round rather than folded into a security
  patch.
- **`golangci-lint` stays pinned at v2.12.2.** The go.mod comment's warning to
  bump it alongside the toolchain is about the Go *minor*; a patch bump within
  1.26 does not change how its staticcheck analyses the stdlib (verified
  locally: 0 issues).

### Fixes
- Bump the Go toolchain floor to 1.26.6 for seven stdlib advisories (7c8bcfe)

## v0.6.0 — 2026-08-14

### ⚠ Upgrade notes

- **No migration.** Schema level stays at `0065`. No `site_config` defaults
  change, no re-ingest, no new env vars. Rollback by re-pointing the image
  tag works.
- **Behaviour change in the public-KB overview:** an explicit
  `kb_subscriptions.state = 'opted_out'` row now hides a public KB from the
  overview for **everyone**, including a caller who holds a `kb_members` row
  on it. Previously membership bypassed the opt-out unconditionally. This is
  what makes the star on a Favoriten card work for curators and for the
  demoted ex-owner of a published KB. No data migration is involved — the
  rows already existed, only the query changed. Operator-visible effect: a
  KB admin who un-favorites their own KB no longer sees it in the overview
  until they re-add it from "KBs entdecken"; their membership, permissions
  and chats are untouched.
- **`GET /api/kb/catalog` now also returns *staged* public KBs (`visibility =
  'public' AND is_published = false`) to callers holding a `kb_members` row on
  them.** It previously returned published KBs only. Nothing new is exposed:
  staged KBs were already reachable by their members through
  `GET /api/kb/global` and every `view`-gated route, and non-members still do
  not see them in the catalog. This arm is what keeps un-favoriting a staged
  KB reversible.
- **`PUT` / `DELETE /api/kb/{id}/subscription` no longer answer `409` for a
  staged public KB.** They still answer `409` for a private KB. Only a member
  reaches the view-gated route for a staged KB, and their subscription row is
  what the favorites toggle writes.
- **New endpoint `GET /api/kb-categories`**, authentication-only, serving the
  same flat taxonomy as the existing system-admin `GET
  /api/admin/kb-categories` (same handler, read-only). The category list is
  not sensitive — every catalog row already carries its `categoryIds` — and
  behind the admin route the discovery filter was invisible to ordinary
  users. The admin CRUD routes are unchanged and stay system-admin-only.
- **Removing a public KB from Favoriten no longer deletes chats.** If you
  relied on the star as a "leave this KB" action, that action now lives only
  in the members dialog; the star is a favorites toggle and touches neither
  membership nor chat history.

### Features
- Category tabs and a folded grid in KB discovery (7d86d49)


### Fixes
- Make removing a KB from Favoriten harmless and reversible (5b45d7c)
- Label the chat source counter passively (3b78c8f)

## v0.5.0 — 2026-08-13

### ⚠ Upgrade notes

- **No migration.** Schema level stays at `0065`. No `site_config` defaults
  change, no re-ingest, no new env vars. Rollback by re-pointing the image
  tag works.
- **New endpoint `GET /api/kb/{id}`**, view-gated through `kbViewChain`. It
  returns one KB in the shape the list endpoints already produce and grants
  nothing new: `RequireKBRole(view)` is the whole access decision, so a
  caller can read exactly the KBs they could read before. A KB the caller
  may not see answers 403 (from the chain); a KB that does not exist answers
  404.
- **The product name in the UI is now "JLU RAG"** — browser title, meta
  description, PWA manifest `name`/`short_name` and the onboarding welcome
  text. The manifest change means installed PWAs will show the new name after
  the service worker updates. The privacy policies under
  `web/public/legal/` and the `langfuse_base_url` admin tooltip still say
  "JustRAG"; renaming a published privacy policy is a legal decision and was
  left out on purpose. Repository, module path, image name and this
  changelog's preamble are unchanged.

### Features
- Render discovery results as KB cards with a favorites toggle (630a1f2) —
  "KBs entdecken" now uses the same tile as the other three overview
  sections, with a star toggle for adding to Favoriten. The cards carry no
  chips or "last active": `GET /api/kb/catalog` is a thin projection, and
  enriching it was weighed and declined in favour of keeping the list light,
  so the detail row is fetched on click instead.
- Add a view-gated single-KB read endpoint (e5a015d)

### Chores
- Rebrand the product name to "JLU RAG" (84a4b00)

## v0.4.1 — 2026-08-13

### ⚠ Upgrade notes

Test-only release. No migration, no `site_config` change, no re-ingest, no
runtime behaviour change — the application code is byte-identical to v0.4.0.

- **Deploy this instead of v0.4.0.** The web test job failed on the v0.4.0
  tag, so its CI run did not complete and no `:v0.4.0` image was published.
  `:v0.4.1`, `:v0.4` and `:stable` come from this tag.

### Tests
- Isolate the overview tests from persisted accordion state (3c1c8d7) —
  `KbAccordion` persists each section's open state, so a test that expanded a
  section decided the starting state of the ones after it. The local run hid
  it: this machine's jsdom exposes `localStorage` as a bare object with no
  `getItem`/`setItem`, so the accordion's `try`/`catch` fell back to its
  default on every render. The file now installs its own in-memory `Storage`
  per test and pins that a remembered section survives a remount, so an inert
  stub fails loudly instead of quietly weakening the file.

## v0.4.0 — 2026-08-13

### ⚠ Upgrade notes

Follow-up round on the Phase-2 visibility model: the overview becomes
"Favoriten" and gains discovery, shared and own sections as accordions.

- **No migration.** Schema level stays at `0065` (unchanged since v0.3.0). No
  `site_config` defaults change, no re-ingest, no new env vars. This release
  *is* rollback-able by re-pointing the image tag — v0.3.0 is not.
- **System admins are now subscription-filtered in the overview.** `GET
  /api/kb/global` previously returned every public KB to a system admin,
  regardless of subscription; it now applies the same rule as for everyone
  else (a `kb_members` row, an explicit subscription, or `auto_subscribe`
  without an opt-out). An admin who saw *every* public KB in their overview
  will now see fewer. Nothing became unreachable: the full list is in
  Admin → Globale KBs and in the "KBs entdecken" section, and subscribing
  there puts a tile back. Migration 0065 backfilled `auto_subscribe=true` for
  everything that was global *and* published before v0.3.0, so on a
  deployment upgraded through that path most tiles stay. Staged (public but
  not yet published) KBs are the exception — they are reachable only by their
  members, which is what staging means.
- **The OpenAI-compat / ILIAS surface is unaffected** — `internal/openaicompat`
  still lists every public KB for an admin caller.
- **Creating a global KB now enrols the creating admin as a KB admin**
  (`kb_members` `role='admin'`). Required by the filter above, or a
  freshly created public KB would be invisible to its creator. Pre-existing
  public KBs are untouched; add curators through Admin → Globale KBs →
  Editors as before.
- **Bookkeeping fix from v0.3.0.** That release was tagged without running
  steps 2, 4 and 5 of `docs/runbooks/release.md`: its changelog section was
  left headed `## Unreleased`, `package.json` stayed at `0.2.0` and
  `k8s/worker-*.yml` stayed pinned to `:v0.2.0`. All three are corrected here
  (`package.json` jumps `0.2.0` → `0.4.0`). The **tag `v0.3.0` is immutable
  and still carries the stale pins** — `git checkout v0.3.0 && kubectl apply
  -f k8s/` deploys v0.2.0 workers. Deploy v0.4.0 rather than v0.3.0 from the
  manifests, or override the image on the command line.

### Documentation
- Record the favorites overview and the admin subscription filter (f06d48f)


### Features
- Allow granting KB admin when sharing, and label every role picker (555dfc9)
- Rebuild the overview as favorites, discovery, shared and own (678dfa5)
- Subscription-filter the public KB overview for admins too (6cdbc95)


### Fixes
- Make category assignment removable and widen the admin KB overview (cade01f)


### Uncategorized
- JLU design guide upgrade (f5038d4) — not in conventional-commit form, so
  git-cliff skipped it; recorded by hand.

## v0.3.0 — 2026-08-13

### ⚠ Upgrade notes

- **Migration 0065** is required and **cannot be rolled back by re-pointing the
  image tag** (`cmd/migrate` is up-only). Under k8s, run the migrate step
  before `kubectl apply` — see `docs/runbooks/release.md`.
- `knowledge_bases.is_global` becomes a **generated column**. Any external tool
  that writes it will fail with SQLSTATE 428C9; write `visibility` instead
  (`'public'` / `'private'`). Reads are unaffected.
- Existing global KBs are backfilled to `visibility='public'`, and those that
  were also published get `auto_subscribe=true` — every user keeps seeing
  exactly what they saw before.
- **Newly** published public KBs default to `auto_subscribe=false`: they are
  discoverable in the catalog but appear in nobody's overview until a user
  subscribes, or an admin enables the flag.
- Making a KB public is **staged**: `POST /api/admin/kb/{id}/publish` (now
  reachable from the admin KB-Übersicht) sets `visibility='public'` *and*
  `is_published=false`, so the KB is visible only to its KB admins and to
  system admins until an operator publishes it in the global-KB tab. Existing
  rows are untouched; this only affects KBs published from this release on.

## v0.2.0 — 2026-08-12

### ⚠ Upgrade notes

Phase 1 of the four-role KB permission model. `kb_members` becomes the single
authority for KB access; `knowledge_bases.user_id` survives only as a
trigger-maintained mirror.

- **Schema level:** migrations through `0064` (`go-backend/migrations/main/`).
- **This release has no one-step rollback.** `0064` creates `kb_members`,
  backfills it from `knowledge_bases.user_id`, `knowledge_base_shares` and
  `global_kb_editors`, and renames `pending_kb_invites.permission` → `role`.
  Its `Down` section deliberately does not reverse the rename, and
  `cmd/migrate` is up-only — re-pointing the image tag is **not** sufficient.
  See [`docs/runbooks/migration-rollback.md`](docs/runbooks/migration-rollback.md).
- **Do not split this release across a partial deploy.** The `/api/kb/{id}/share*`
  endpoints and the frontend that called them are removed in the same tag. An
  older image served against a `0064` database would ship a UI calling five
  endpoints that no longer exist.
- **Two intentional behaviour changes an operator will notice:**
  - Plain users can now reach the settings of KBs they own or administer. The
    former `kbTuningChain` additionally required the *system* role
    `api-user`/`admin`/`superadmin`, which locked users out of their own KBs.
    The new `kbAdminChain` gates on the KB role `admin` alone.
  - Unpublished global KBs are no longer readable by every authenticated user.
    The old middleware granted `view` on any `is_global` KB regardless of
    `is_published`, across the whole view chain — chat, files, graph, studio,
    generated content, the public API and MCP included. They are now reachable
    only by their members and by system admins.
- **Backfilled curators become visible, not new.** Every pre-existing
  `global_kb_editors` row was backfilled as `kb_members.role='admin'` and now
  appears in the global-KB editor panel, which previously read a table the
  access check no longer consults. Nothing was granted; prior state became
  visible. To review what exists:

  ```sql
  SELECT kb_id, user_id FROM kb_members m WHERE role = 'admin'
    AND EXISTS (SELECT 1 FROM knowledge_bases kb WHERE kb.id = m.kb_id AND kb.is_global);
  ```

- No `site_config` defaults change. No re-ingest required. No new env vars.
- Phase 2 (visibility enum, system user, subscriptions, category catalogue) is
  **not** in this release.

### Documentation
- Correct the Phase 1 KB-role claims and document the /members surface (fb25e3d)
- Document the four-role KB permission model (675b971)


### Features
- Replace share modal with four-role members dialog (fa923be)
- Contextual remove/delete action driven by the caller's KB role (8496591)
- Promote pending invites into kb_members, unify owner transfer (b7a6cfa)
- Add member management endpoints and owner transfer (2066fe0)
- Add member store with owner invariants and self-leave (a3bfb0d)
- Resolve effective KB role from kb_members (7acd140)
- Add ordered KB role constants (53312d7)
- Add kb_members table with role backfill and owner mirror trigger (cf93ded)


### Fixes
- Repoint the global-KB editor surface at kb_members (82eee0f)
- Restore pending-invite revocation on the /members surface (e9a5ecc)
- Guard KB removal against re-entry, fix vacuous test assertion (3b94bc8)
- Guard membership-impact and owner-transfer against non-members (fc863d8)
- Enforce LeaveKB owner-immutability in SQL, not a racy Go pre-check (622dcc5)
- Write the owner kb_members row on KB creation (81e928b)


### Refactoring
- Gate settings surface on KB admin role, drop kbTuningChain (9a4f83a)

## v0.1.0 — 2026-08-12

### ⚠ Upgrade notes

First tagged release — the baseline for every later entry.

- **Schema level:** migrations through `0063` (`go-backend/migrations/main/`).
  A fresh install applies all of them via `cmd/migrate`.
- Pre-versioning builds (`:latest` images published before this tag) are not
  a supported upgrade source. Deploy `v0.1.0` and run `cmd/migrate`.
- No `site_config` defaults change with this release.

### Documentation
- Add technical documentation, feature configuration recipes, and runbooks (a58ba35)
- Migrate detailed feature enablement recipes from CLAUDE.md to separate document file (dd6af0a)
- Update CLAUDE.md to reflect qwen3-embedding-8b as the default production model (7900dbc)


### Features
- Make the agent surface reachable and consistent (9a12b6d)
- Superadmin KB actions, pending invites at login, stable chat scroll (b9169ba)
- Increase system prompt character limit from 4000 to 8000 (6ad61f8)
- Increase maximum system prompt length to 8000 characters (e94df26)
- Enable agent team attribution and evaluation by updating storage schemas and telemetry pathways (30e0410)
- Implement agent/team management framework with sticky session selection and per-KB assignment logic (856bc9b)
- Support MRL embedding truncation via configurable dimensions with cache isolation and validation (45a737b)
- Add recency listing capability to query recently ingested documents deterministically (4a1d102)
- Include precomputed date anchors in system prompt to improve relative time resolution accuracy (9804e63)
- Truncate rerank documents to context window to prevent 400 errors (3813bb8)
- Implement date-aware system prompts and introduce recent_documents MCP tool to improve query context and temporal filtering. (e6ac2e8)
- Implement mind map graph export functionality with support for JSON, CSV, and GraphML formats, including security updates to CSP and tests. (1779d16)
- Exempt configured egress proxies from private IP SSRF restrictions (365a873)
- Add WID advisory enrichment support to RSS poller with structured parsing and formatting (2708c88)
- Add git_repo_enabled to the list of allowed site configuration keys (6b82d85)
- Add polling for KB processing status and fix message container overflow layout issues (3c9a6a5)
- Enable Git repository indexing with site configuration gating and implement comprehensive UI design system updates (be83fbf)
- Implement Git repository indexing support and add customizable answer temperature settings (40cecfb)
- Pass reasoning effort to AI stream and tool-answering pipelines to enable thinking mode via template kwargs (faab4c1)
- Add answer export menu for downloading as Markdown, PDF, or DOCX with citations (b6e71ed)
- Implement full iterative DRIFT orchestrator for global-synthesis queries (6d8b2d9)
- Implement KG community detection and summarization (720e077)
- Implement triple filtering logic for knowledge graph refinement (63a15b0)
- Implement query-scoped mindmap functionality - Added support for displaying a mindmap scoped to specific AI answers. - Introduced a View graph button in MessageContent that triggers the mindmap view for the corresponding message. - Enhanced MindMapView to fetch and display a subgraph based on the provided message ID. - Implemented NodeSourcesPanel to show deduplicated sources for nodes in the mindmap. - Updated translations to include new terms related to the mindmap feature. - Added integration tests for the scoped graph functionality in the backend. - Refactored existing components and styles to accommodate the new features. (1458757)
- Implement centralized file extension allowlist for frontend uploads and backend ingestion validation (81b144c)
- Add support for bulk user invitation to knowledge bases and implement MCP server handler infrastructure (7a124cf)
- Inject Docling image captioning credentials dynamically from backend AI provider configuration (9bd53f0)
- Add docling image captioning and table configuration support with new Kubernetes deployment. (0016274)
- Add support for fetching and storing full RSS feed content via configurable per-feed setting (a55d718)
- Implement granular ingestion stage tracking and UI indicators for active file processing (fb71d44)
- Embed cl100k_base vocabulary to enable offline tokenizer initialization (50fefed)
- Add configurable StuckFileTimeout to worker maintenance to identify stalled processing tasks (337a617)
- Implement real-time mindmap updates via SSE and per-file KG linkage tracking (23bb864)
- Implement in-chat document comparison with Redis-backed attachment storage and structured analysis modes (ffccf3f)
- Implement in-chat document comparison with attachment management and LLM-powered findings generation (e9ea8ae)
- Implement chart generation with hybrid SQL-tabular and LLM-context fallback paths (cdef678)
- Implement interactive quiz component and mind map visualization with expanded knowledge base artifact support (1659a52)
- Add styled .xlsx export capability to generic Markdown tables and StructuredTable views using ExcelJS (d8a9cb2)
- Add chat answer history and transform follow-up capabilities with admin configuration (a3d6058)
- Add error reporting fields to file model with persistent tracking and clearing logic (b7816b1)
- Introduce 90s timeout middleware for synchronous LLM routes and add processor integration testing infrastructure (2bbcae4)
- Introduce JSONAPIErrors middleware to standardize 404/405 API error responses, sanitize error messages in handlers, and clean up redundant type conversions. (966031f)
- Enforce read-only transactions on read-only pool and increase Trivy scan timeout (0eac9ea)
- Add idle timeout to SSE parser, implement task error handling in worker, instrument dimension mismatches, and add site configuration conflict validation. (927d32b)
- Add configurable embedding batch size, optimize text file parsing, and enable concurrent KG extraction. (1701274)
- Add advisory locks for migrations and implement robust database pool configuration validation (b6d7f0e)
- Implement automated structured data extraction and comparison for corpus queries with UI visualization (e3e7719)
- Add routing accuracy evaluation, implement reranker score-drop thresholds, and integrate Self-RAG verification types with UI support. (efbb8f9)
- Add govulncheck to CI, pin toolchain, update security dependencies, and add proactive auth/database hardening validations (1d6aea9)
- Optimize database vector operations by implementing binary pgvector codec in pgx pool connections (8b3f977)
- Populate FinalChunks in Agentic, PlanExecute, and Supervisor chat responses to ensure retrieval metric consistency (b326f2f)
- Add migration phase logging and validate vector table names for SQL safety (7908e24)
- Implement image description endpoint with configurable model settings (e7d0248)
- Implement multimodal support for AI chat and harden S3 bucket startup preflight logic (0a11cd1)
- Implement online retrieval feedback loop and admin endpoint for negative chunk identification (55785cc)
- Implement per-KB site configuration overrides and KB-scoped evaluation golden sets (c71b5d8)
- Implement automated golden-set generation with multi-hop reasoning capabilities and database job management (066ce00)
- Implement HyPESearch flag across chat orchestrators and retriever modules for query-time search control (1008f08)
- Implement HyPE (Hypothetical Prompt Embeddings) for improved retrieval by matching query embeddings against generated hypothetical question indices. (cbf5367)


### Fixes
- Bound confluence + git-repo file-processing tasks with asynq.Timeout (1d729a3)
- Stale assets, self-hosted fonts, KG alias matching, CI/toolchain bumps (48aa314)
- Rebuild Docling pages from item provenance, unclash design-system tokens (f3dcdec)
- Derive real Docling page numbers, make citation pills click-to-preview (f28314e)
- Vendor JLU design-system tokens so CI and Docker can build (81257a0)
- Scope SSRF proxy exemption to exact host:port to prevent unintended access to other ports (8c54fca)
- Update progress_updated_at in UpdateFileStage to prevent false stuck-file timeouts (3e59ae6)
- Improve system stability by addressing goroutine leaks, data races, process panic points, and connection timeouts across backend modules (1d09bd2)


### Performance
- Optimize graph performance by replacing inline component styles with injected CSS for hover-dimming and node filtering (34510ad)
- Optimize performance in KG storage, text splitting, and embedding caching through batching and UTF-8 safe boundary alignment. (204d647)
- Migrate sort implementations to slices package, optimize logging allocations, and enable binary pgvector parameter binding. (b7f0988)
- Optimize database connection pooling and knowledge base pagination queries, and refactor SQL update builder to use pgxutil (cb1be30)
- Increase HTTP connection pool sizes and introduce memory pooling for search-related maps to reduce allocation overhead (bda0b20)
- Add benchmarks, optimize SSE buffer allocation, and refactor vector search helpers (6ae5180)
- Optimize SSE framing and filename sanitization, update documentation, and add benchmark smoke tests to CI (c752c9d)


### Refactoring
- Keep both agent controls in the composer, drop the KB-settings trigger (820fdd0)
- Introduce GraphInteractions hook and update MindMap UI with EntityCard, GraphToolbar, and improved interactivity (37087a0)
- Switch to proxy-aware HTTP client and move SSRF protection to redirect layer (8bb99aa)
- Remove failed knowledge base file status from HomeView chips (c9d6221)
- Standardize formatting and simplify recursive function declaration in canonicalization algorithm (c70cfa0)
- Update OpenAPI paths with explicit base prefixes and fix null alias handling in KG store insertion (633b898)
- Remove StructuredTableView component in favor of rendering Markdown tables directly via prompt update (e7fa358)
- Implement global AI request concurrency limiting, make ingest parallelism configurable, and improve health server shutdown gracefulness (28687b2)
- Optimize concurrent specialist execution, improve stream cleanup logging, and modernize string suffix detection (497c473)
- Update all benchmarks to use b.Loop() and remove redundant rune conversion in trimTokenPunct (6999a26)
- Implement structured output contracts for AI classification and add recency-based vector search boosting (9d08d10)
- Update MaxBytesExcept middleware to use path-agnostic predicates and enforce gofmt in CI (386bb4c)
- Add context-awareness, job timeouts, concurrency limits, and lazy initialization across internal services (fb206c6)
- Remove legacy drizzle migrations and add new chat processing modules and CI configuration (572c399)
- Initialize agent channel early, fix multi-query result deadlocks, and explicitly use bare goroutines for correct panic recovery ordering (1d21385)
- Centralize SSE header logic, improve internal error logging, and add mustInt64 config helper (0101647)
- Migrate registry probes to GoCtx and document concurrency invariants across chat modules (2aed7b9)
- Improve SQL error handling, add configurable DB connection retries, and instrument rate-limit and proxy configuration metrics. (4bd906f)
- Improve documentation, add interface compile-time assertions, and enhance transaction error reporting (f9604c3)
- Update concurrency patterns and improve shutdown logging for background operations (9d0a01b)
- Introduce ClauseBuilder in pgxutil to simplify SQL clause construction and prevent parameter indexing errors (3df8aeb)
- Add graceful shutdown for query cache sweeper, clarify concurrency in DAG/search logic, and update documentation. (6a944e8)
- Remove legacy golden set validation tests from loader_test.go (00ea177)

