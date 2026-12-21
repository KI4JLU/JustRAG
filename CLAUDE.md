# JustRAG

Go-first RAG application with a React frontend, PostgreSQL + pgvector, Redis, and Asynq workers.

This file is the always-loaded index. Long-form detail lives in the docs below — **read the relevant
one before changing a feature**:

| Doc | Holds |
|---|---|
| `docs/feature-reference.md` | Full entry per `site_config` namespace (defaults, ranges, eval history, metrics, gotchas), runtime-only knobs, env security detail, always-on behaviour (OpenAI-compat citations, usage ledger), document parsing / Docling / describe-image |
| `docs/kb-access.md` | KB roles + resolution ladder, per-KB source capabilities, visibility/publish/membership, invite links, per-user topic filters, overview UI |
| `docs/glossary-access.md` | Translator glossary roles + resolution ladder, visibility (private / global), adding people (bulk, pending invites, invite links), ownership transfer |
| `docs/ui-views.md` | Every view of the web app: URL, component, shell, URL dialogs and their sections, gates |
| `docs/eval-cli.md` | Every `cmd/eval` / `cmd/eval-gen` flag and mode (judge, pairwise, production-context overlays, trajectory, multi-turn, policy) |
| `go-backend/migrations/README.md` | Migration conventions + index of what each migration adds (latest: **0158**) |
| `docs/feature-recipes.md` | Enablement toggle blocks per gated feature (flag order, SQL grants, ops sequences) |
| `docs/retrieval.md` / `docs/agent-orchestration.md` | Mechanism + rationale for the retrieval pipeline / orchestrators and chat features |
| `docs/api-contracts/` | Frontend contracts (agent chat, SSE early open, user file library, owui compat, translator, …) |
| `docs/user-error-messages.md` | Backend error `code` → translation key; mapper `web/src/utils/userErrors.ts` |
| `docs/presentation/tuning-knobs.md` | Admin-UI knob reference (ops-oriented) |
| `docs/observability/docling.md` | Docling sidecar (layout-aware PDF parsing, captioning) |
| `docs/runbooks/` | `release.md`, `migration-rollback.md`, `hnsw-reindex.md`, `spreadsheet-ingest-ops.md`, `stuck-quick-jobs.md`, `code-exec-sandbox.md` |

## Feature index (`site_config` namespaces)

Set in the admin Agent panel; most chat features default **off**. One line each — details in
`docs/feature-reference.md`.

**Chat**
- `agent_plugin_allowed_sources` (global-only, default `[]`) — HTTPS prefixes for Atlas plugins with optional encrypted Git credentials, nightly/push sync, reviewed or automatic activation, and approval-bound sandbox scripts; admins can also upload a skill or plugin as a zip (no allowlist, same review and activation, mig 0150). Skills that ship with Atlas are folders under `internal/agentplugin/platform/` (first: `deep-research`), written into the plugin tables at startup (`source:"platform"`, mig 0152), switchable but not editable. Migration 0148. Contract: `docs/api-contracts/agent-plugins.md`.
- `agent_compaction_*` (global-only, on for independent agent chat) — ADK tail retention, owner context API and bounded tool results. The full text of a shortened result is kept as a read-only file `/results/…` of the chat that `Read`/`Grep` open (text in the object storage, row in `harness_saved_results`, mig 0155; 1 MiB per result, 5 MiB per chat, 50 MiB per user, oldest first; gone 30 days after the chat's last activity; `internal/agentresults`, `agentchat_results.go`), and parallel results share one budget. Existing ADK event storage. `internal/chat/agentchat_{compaction,context,tool_output}.go`, `docs/api-contracts/agent-context.md`.
- `agent_chat_enabled` (global-only, off) — Atlas Agent discovery, per-user agent threads and detached AG-UI turns with an optional read-only KB. Admin settings and the owner-scoped Agent-Protokoll use the same gate. Per tool an admin level `allow` / `ask_chat` / `ask` / `block` (internal reads default `allow`, the rest `ask_chat`), `web_search` + `web_fetch` as agent tools (caps, domain lists, location in the agent's web options; `web_fetch` reads only URLs already in the chat), web pages cited as sources with `url`, a Claude-compatible `TodoWrite` task list (internal, `allow`) shown in the work log, a Claude-compatible `AskUserQuestion` that pauses the turn until the user answers or skips (interrupt reason `user_question`, levels `allow`/`block` only; its questions are an MCP/ACP-style elicitation form (`requestedSchema`) the server builds, answered one at a time in a drawer on the composer; `agentchat_question.go`), one approval per plugin sub-agent delegation, a Claude-compatible `Agent` tool (general-purpose sub-agents, up to 6 at once, one approval per call, own caps, nested steps in the work log; `agentchat_subagent{,_run}.go`), Claude-compatible `Read`/`Glob`/`Grep` over the available skills' files mounted read-only at `/skills/<name>/` (`agentchat_files.go`, `agentplugin_files.go`), and a per-chat text workspace `/workspace` (the working directory, mig 0151, quotas 1 MiB per file, 500 entries and 10 MiB per chat, 100 MiB per user) with Claude-compatible `Write`, `Edit` and a `Bash` that runs no shell, only `mkdir`/`ls`/`mv`/`cp`/`rm`/`pwd` (`agentchat_workspace.go`, `agentchat_workspace_tools.go`, `agentchat_bash.go`), and a Claude-compatible `SendUserFile` that saves workspace files in the user's library and shows them as downloads of the answer (`agentchat_sendfile.go`). Text written before a tool call is a progress message: it moves into the work log (`justrag.interim_text.v1`, stage `agent_note`), the answer is the text after the last call. A stuck run ends early: 5 min of model silence (one retry), repeated identical calls, per-tool and 15-min sub-agent limits; the last 3 min before the deadline only finish the answer (`adkbridge/deadline.go`, `agentchat_progress.go`). A retry of a failed answer continues its run in the same chat (`retryOfMessageId`, `agentchat_retry.go`), an interrupted sub-agent from its saved steps (`agentchat_subagent_work.go`). Migs 0145/0147/0149/0151, `internal/chat/agentchat_{definition,surface,settings,tools,web,todo,read,protocol,protocol_store}.go`, `docs/api-contracts/agent-chat.md`.
- `chat_async_turns_enabled` (global-only, off) — resumable chat turns with durable checkpoints, explicit cancel and per-user limits. Mig 0126, `internal/chatturn`, contract `docs/api-contracts/async-chat-turns.md`.
- `chat_agent_chat_enabled` (off, per-KB) — AG-UI agent chat `POST /api/kb/{id}/agui/chat` on ADK (`internal/chat/agentchat_*.go`, `internal/adkbridge`, `internal/agui`; the last two must not import `chat`). Contract `docs/api-contracts/agent-chat.md`. Mig 0082/0083. The Atlas Agent searches the user's topics (`topic_search`, `kb_search` with `topicIds`, `recommend_topic` for unjoined public topics), each checked per search; a source keeps its topic (`kbId`) and that topic's citation rights. An Atlas chat has a topic set instead of a tie to one topic (`agent_chat_topics`, mig 0157; `PUT`/`DELETE /api/chats/{id}/topics/{kbId}`), and no automatic first search.
- `chat_sse_early_open_enabled` (off, per-KB) — opens SSE before retrieval, pings, late errors become an error frame. `internal/chat/sse_turn.go`.
- `chat_answer_history_*`, `chat_transform_followup_enabled` (both **on**, kill switches) — answer-time history; retrieval-free reformat follow-ups.
- `chat_date_awareness_enabled` (**on**), `chat_date_tools_enabled`, `chat_recency_listing_enabled` (**on**) — date injection, `recent_documents` tool, recency listing. Effective date = `COALESCE(published_at, created_at)`, defined once in `internal/vector/recency_boost.go` and mirrored byte-identically in `internal/mcp/builtin/recent_documents.go` (drift tests pin both).
- `chat_longmem_*` — per-user long-term memory.
- `chat_longcontext_*` (off) — `OrchLongContext` for global-synthesis; `_mode` default `map_reduce` (unknown value → `flat`).
- `chat_context_compression_*` (ECoRAG), `chat_sufficient_context_*` (abstention gate), `chat_citation_spans_*` (off; span-verified citations, needs `citation_validation_enabled`).
- `chat_conflict_*` (off, per-KB) — conflict/supersession surfacing; `conflicts` bare array, omitted when empty. Mig 0072.
- `chat_orchestrator_policy` (global-only, `[]`) — ordered routing rules evaluated before the flag ladder; validated at save time (`internal/chatpolicy`). Mig 0073.
- `chat_answer_tools_by_route` (global-only, `{}`) — per-route answer-tool allowlists, enforced at catalog AND dispatch; an unclassified turn gets no tools once any route is configured.
- `chat_web_search_enabled` (global-only, off) — per-turn `webSearch` opt-in.
- `chat_sql_query_enabled` (global-only, off) — `sql_query` tool; **not a security boundary** (see Local dev setup).
- `agent_chat_allow_chat_approval` (global-only, on) — chat-scoped approval for Atlas Python. Mig 0146 persists tool grants, the agent step count, paused limit and private continuation state. `internal/chat/agentchat_{execution,steps,approvals}.go`.
- `chat_code_exec_enabled` (global-only, off) — `code_exec` tool: Python in a one-run gVisor pod without network; needs `SANDBOX_URL` + `SANDBOX_TOKEN` and a chat that attaches a `codeexec.Turn` (the Atlas agent chat, and topic chats in agent mode, `chat_topic_agent_enabled` with an attached document and `chat_topic_agent_questions_enabled` without; other topic chats and planners do not). Contract `docs/api-contracts/code-exec.md`, runbook `docs/runbooks/code-exec-sandbox.md`. `internal/codeexec`, `internal/sandbox`.
- `chat_answer_degenerate_run_limit` (global-only, 400 runes, `0` = off) — guard against degenerate repeated output on every answer surface. `internal/chat/degenerate_guard.go`.
- `chat_topic_agent_enabled` (off, global with per-KB override) + `chat_topic_agent_inline_kb_tokens` (global-only, 24000, `0` = never inline) — document-check agent mode: streaming topic turns of a conversation with an attached document (no document = exactly the standard path) are answered by an ADK agent that computes numbers in the sandbox (falls back to the standard path only when the agent cannot be built; steps stream live from a start step); small topics are inlined whole as rules; amounts no code printed get a note. `internal/chat/topic_agent*.go`, `topic_rules.go`, `number_check.go`; mechanism `docs/agent-orchestration.md` § Topic agent mode.
- `chat_topic_agent_questions_enabled` (off, global with per-KB override, independent of `chat_topic_agent_enabled`) — agent mode for questions without an attached document: the topic is always searched first, then an ADK agent may search again, read on and compute; replaces Supervisor, Plan-and-Execute and Agentic. Comparison, reformat follow-ups, policy-fixed routes, `webSearch: true` and non-streaming turns stay on the normal chat, DRIFT, long-context and the overview table keep the turns they take today; the normal chat's answer tools are not available to it. `internal/chat/topic_agent_questions.go`; mechanism `docs/agent-orchestration.md` § Topic agent mode.
- `chat_compare_*` (off) — in-chat single-file comparison (`internal/chatattach`).
- `chat_condense_keep_raw_enabled` (off — stays off, measured no gain).
- `chat_tabular_*`, `tabular_*` — spreadsheet Q&A: typed SQL tables + hybrid text, tabular router (`chat_tabular_router_enabled` **on**), AST SQL validator. Needs `JUSTRAG_DB_URL_READONLY` grants. Runbook `docs/runbooks/spreadsheet-ingest-ops.md`.
- Roles and rules (no gate) — a KB's answer prompt is compiled from `knowledge_bases.behavior`: role prompt, then "Regeln:" with the active rules, then the fixed RAG instructions. `roleId` on `POST /api/kb/{id}/chat` starts a chat in another role (`chats.role_id`). Every surface reads the prompt through `kbbehavior.SystemPrompt`, which resolves `{{assistant_name}}` / `{{institution_name}}` / `{{system_name}}` (global-only `assistant_name`, default `JLU RAG`, and `institution_name` / `system_name`, the app name's two parts, default `APP_NAME_*`). The fixed RAG instructions carry no identity — the role does. The template roles live in `role_templates` (mig 0100 writes the four standard ones — `chat`, `summary`, `filecheck`, `it` — and deletes the earlier shipped ones; `kbbehavior.BuiltinTemplates` is the fresh-install set); a template's rules are set in „Vorlagen" (`role_templates.rules`, NULL = the catalog's defaults, mig 0139), and its editor is the KB role editor (`RoleEditorBody`). Every KB has an explicit behavior (mig 0101); a pre-roles `system_prompt` is the own role `legacy` („Eigene Rolle"). A role can require reasoning (`requiresReasoning` on an own role in `behavior`, `role_templates.requires_reasoning`, mig 0144): every answer in it thinks at `medium` even with the turn's reasoning toggle off — web chat, agent chat, public API, OpenAI-compat, `/owui`, MCP `ask_kb` (`kbbehavior.ReasoningLevelFor`; a surface that does not stream answers through `ai.GenerateAnswer`); contract `docs/api-contracts/role-requires-reasoning.md`. Mig 0092, 0095, 0100, 0101. `internal/kbbehavior`.
- Start page (no gate) — `GET`/`PUT /api/kb/{id}/start-page`: role entries (start a chat in a role), fixed or dynamic starter questions, input or upload-only start. One catalog category per KB with a fixed `color_slot`. Mig 0093. `internal/kbstartpage`.
- Assistant settings (no gate) — `PUT /api/kb/{id}/assistant-settings` saves title, description, category, behavior and start page in one transaction and writes a version (`kb_settings_versions`, baseline + save + restore, nothing overwritten); restore via `…/versions/{n}/restore`. Mig 0094. `internal/kbassistant`.
- `chat_attachments_*` (no gate, global-only) — composer attachments as context (`user_files.scope='chat'`); upload cap `chat_attachments_max_file_bytes` (50 MiB). Mig 0090. `internal/chat/attachments*.go`.
- `owui_compat_enabled` (global-only, off) — Open WebUI surface `/owui` for the ILIAS plugin. Mig 0088. Contract `docs/api-contracts/owui-compat.md`.
- `mcp_server_enabled` (off) — KB as MCP server (`ask_kb`). `internal/mcpserver`.
- `policy_acceptance_version` (global-only, empty = off) — usage-policy / AI-use notice the web app shows until the user accepted this version; bumping it asks everyone again; a returning user is told the documents changed since their last acceptance, with the optional `policy_acceptance_change_note` (global-only, ≤1000 runes). Stored per user and version (`user_policy_acceptances`), `GET`/`POST /api/user/policy-acceptance`. Only the web app gates on it — API keys, `/owui`, MCP are not gated. Mig 0099. `internal/policyaccept`.
- Notifications (no gate) — bell, popover and `/notifications` page over `/api/notifications/*`: per-recipient rows with server-side read state, coalescing per topic, SSE stream `GET /api/notifications/stream` (one Redis channel `notifications`, one `Hub` per server process), per-type delivery `in_app`/`email`/`off`, e-mail via the `notification-email` job when `SMTP_*` is set, 90-day retention in the worker's maintenance loop. Announcements and release entries only show the dot; admins list past ones (`GET /api/admin/announcements`, Systemmeldung tab). Mig 0109, 0110. Contract `docs/api-contracts/notifications.md`. `internal/notifications`.
- Topic publication and group feedback (no gate) — members rate a whole topic 1..5 (`PUT /api/kb/{id}/rating`) and give answer feedback with a reason and opt-ins to share a frozen chat copy and their name; owners and KB admins work it off in the KB settings section Feedback (`/api/kb/{id}/feedback/*`; names appear by consent; feedback from anyone whose effective role is admin or owner — superadmins and, on public topics, system admins included — and preview chats never count, `kbaccess.ManagesKBSQL`; a rating older than `publication_rating_max_age_days` is renewed like a missing one). A private topic is proposed for publication (`/api/kb/{id}/publication*`) once the shared checkup (content + group test: `publication_min_ratings` 15, `publication_min_rating_avg` 4.0, `publication_feedback_max_open_days` 14, `publication_rating_max_age_days` 365; global-only, validated) is met; system admins accept (public and live in one step), decline or request expert reviews (temporary view membership: `kb_members.review_id`/`expires_at`, ignored by kbaccess from the deadline on, `publication_review_days` 14; the worker deletes it hourly); an admin's direct publish closes an open proposal as accepted under `/api/admin/publication-proposals*`. Mig 0136, 0137, 0138. `internal/kbfeedback`, `internal/kbpublication`. Technical reports have their own system-admin queue under `/api/admin/tech-reports`. Topic owners and KB admins configure the freshness interval under Veröffentlichung: none by default on a private, unshared topic, required (6 months unless chosen) once the topic is shared or public (mig 0140).
- Public topic membership (no gate) — join published public topics with `POST /api/kb/{id}/join`. Web and OpenAI-compatible chat require a membership of a published public topic from every caller — system admins and superadmins join too; their rung (`kbaccess.ResolveRole`: the higher of `admin` and their row) keeps the admin settings open without one. Agents using `/api/v1` or MCP can use that view directly. Leaving (`POST /api/kb/{id}/leave`) keeps or deletes chats as asked; `DELETE …/membership` always deletes them. Unpublishing (`kbvisibility.Unpublish`) revokes self-joins; while a topic is staged a self-joined reader's chats are read-only (`403 kb_not_published_readonly`, `kbaccess.StagedReadOnly`, KB field `chatReadOnly`; Atlas chats go on without the topic), and after the release older chats show a notice (`republished_at`, mig 0156). Every explicit role assignment clears `kb_members.joined_public` (and an expert review's `review_id`/`expires_at`); adding someone (bulk add, `PUT /members`, invite links) treats a self-join or a review's access as no membership (`kbaccess.TemporaryMemberSQL`). KB usage counters retain deleted activity. Mig 0141 (schema, usage triggers), 0142 (batched, resumable backfill) — the release needs a maintenance window (no old pods during migrate). `internal/kbmembers`, `internal/kbcatalog`.

**Extensions**
- `translator_enabled` (global-only, **off**) — the translation extension (`translator_default_target_lang` is only still reported in `/config`; the web app starts from the user's starred preferred target, default the language opposite the UI language): `POST /api/translator/{translate,rephrase,detect,suggest}` and glossaries `/api/glossaries…`. Runs on the Fast Tier model (`model_tier_fast`; the provider's default chat model while that is empty or not offered by the active provider; `config.model` reports the model that will actually serve), stores no texts, 60 requests/min per user. System permission "use translation" is fixed in code (`user`, `admin`, `superadmin`, `api-user`). Every glossary has its own roles `viewer < editor < admin < owner` in `glossary_members` (see "Glossary access" below, `docs/glossary-access.md`); visibility is `private` or `global`, there is no `organization` level. Contract `docs/api-contracts/translator.md`. Mig 0114, 0115. `internal/translator`, `internal/glossaryaccess`, `internal/glossarymembers`, `internal/translatorlang`.

**Retrieval**
- `crag_*`, `adaptive_routing_*`, `query_decompose_*`, `step_back_*`, `mmr_*`, `rerank_blend_alpha*`, `top_n_*`, `rerank_candidate_depth*`, `query_cache_*`, `hybrid_dynamic_alpha_*`, `recency_*`.
- `bm25_simple_arm_enabled`, `bm25_scoring_mode` (`ts_rank` default | `bm25`, per-KB) + `bm25_k1`/`bm25_b`. Flipping the mode in prod needs a `queryCacheSchemaVersion` bump or query-cache clear.
- `kg_*`, `chat_graph_routing_*`, `kg_canonicalization_*`, `kg_communities_*`, `chat_community_search_*`, `chat_drift_*` — knowledge graph, communities, DRIFT.

**Ingestion & sources**
- `contextual_enrichment*`, `parent_child_*`, `late_chunking_*`, `raptor_*`, `hype_*`, `docling_*`, `embedding_batch_size`, `ingest_enrich_concurrency`, `kg_extraction_concurrency`.
- `ingest_screening_*` (**on**) — prompt-injection screening; a flag, never a filter. Rule names are a persisted contract. A library file is screened once and keeps the verdict (`user_files.injection_*`, mig 0120, `internal/libscreen`); topic copies, attachments and library chat read it.
- `sync_window_*` + per-source `sync_schedule` — nightly sync sweeper (`internal/syncsched`); also fires scheduled evals.
- `rss_wid_enrichment_enabled` (**on**), `git_repo_enabled` (off).
- **User file library** (no gate) — `user_files`, `/api/library/...`, index copy reuse, library chat, adoption, orphan sweep, folders (mig 0116), versions/replace (mig 0117), citations of replaced copies (mig 0118, 0119), per-file token/page counts and summary at parse time (mig 0121, `internal/libfacts`), the file's `origin` upload/text/url/crawl (mig 0122), synced sources — feeds, spaces, repositories, crawls — as one library entry each with a folder (`/api/library/sources`, mig 0123, 0124), crawls and fetched pages as web sources synced like RSS (`/api/kb/{id}/web-sources`, job `web-source-sync`, sweeper kind `web`, mig 0125), web research reports as library sources (origin `research`, `research_runs`, job `research-run`, old research chats moved by `research.LegacyChatBackfill`, mig 0133, 0134), explicit separate text copies with their own blob and date (mig 0135). **Only `cascade.DeleteUserFile` may delete a blob of a row with `user_file_id`.** Bump `parseCacheVersion` on parser output changes, `fingerprintVersion` on index-shaping changes, `prompts.KGPromptVersion` on KG prompt changes. Contract `docs/api-contracts/user-file-library.md`.

**Agents, validation, ops**
- `agents_allow_privileged_tools` (global-only, off) — lets the agent chat (`chat_agent_chat_enabled`) offer `sql_query`/`web_search`. The user-created agents and teams are removed from the code; their tables stay until a follow-up migration drops them.
- `ragas_*`, `factcheck_*`, `citation_validation_*`, `langfuse_*` — validation + observability (RAGAS samples persisted, mig 0072).
- `kb_stale_days` (global-only, 180) — freshness surface on the admin KB overview.
- `system_notice_*` (global-only, off) — admin-set system message for every user; `system_notice_placement` (`banner` above the app | `inline` pill over the main area | `toast` top right, in the toast pile) or empty = by tone (`error` = banner, other tones = inline); public keys, validated at save time, admins edit them via `PUT /api/admin/system-notice`, automation via `GET`/`PUT /api/v1/system-notice` with an admin's API key (`internal/siteconfig/system_notice*.go`).
- `model_tier_fast` — see Model tier resolution.
- `local_auth_enabled` (global-only, **on**) — local password login for non-superadmins (superadmins keep it: break-glass); env `DISABLE_LOCAL_AUTH=true` still forces it off (deprecated). Local accounts are created in the admin users panel with a one-time setup link (72 h, SHA-256 stored); disabling an account (`users.disabled_at`) blocks every login and its API keys. Mig 0111. `internal/localauth`, `internal/adminusers`, `internal/authhandler/password_setup.go`.

**Runtime-only knobs:** `hnsw.iterative_scan = relaxed_order` (set per pool connection), env `AI_MAX_CONCURRENT_REQUESTS` (caps unary model-provider requests per endpoint).

**When adding a global-only `site_config` key:** add a save-time validator if it has a range, and check `ignoredKeys` in `internal/pipeline/coverage_test.go`.

**When adding a setting to a settings window (admin, user, KB):** put its label key in `web/src/components/admin/adminSearchKeywords.ts` (Agent rows: `agentSections.ts`) so the admin dialog search finds it; `src/components/settings/settingsSearchKeywords.test.ts` fails otherwise. Same for the user settings (`settings/userSettingsSearchKeywords.ts`) and KB settings (`kbSettings/kbSettingsSearchKeywords.ts`); a new section file goes into that test's `DIALOGS`.

## KB access (summary — full model in `docs/kb-access.md`)

- Four roles `view < edit < admin < owner`. `kb_members` is the **sole authority**; `knowledge_bases.user_id` is a trigger-maintained mirror — never write it.
- Resolution: `kbaccess.EffectiveRole` (only ladder; a system admin holds `admin` on every public or shared KB — `kbaccess.SharedSQL` —, a superadmin `owner` everywhere; the rungs open gates but never lists, which select by membership), `kbaccess.RequireKBRole(min)` (only route gate; `RequireOperableKB` admits system admins to shared, global or their own KBs on `kbAdvancedChain` only). SQL mirrors `kbaccess.VisibleKBsCTE`, `kbaccess.SeeSourcesSQL` and `kbaccess.ManagesKBSQL` must change in the same commit as the Go logic (parity tests `TestVisibilityAgreesWithEffectiveRole`, `TestManagesKBSQLAgreesWithEffectiveRole`). A `kb_members` row with a past `expires_at` is no membership (`kbaccess.ActiveMemberSQL`, in every query feeding `EffectiveRole`).
- Per-KB source permissions: `kbaccess.CapabilitiesFor` → `seeSources`, `addSources`, `previewSources`, `downloadSources`, `seeCitations`, `manageSources` (mig 0089, 0107). `seeCitations` is enforced on output only. `previewSources` (download includes it) only keeps the download out of the UI — the file still reaches the browser.
- Preview as another role: header `X-KB-Preview-Role: view|edit` from a KB admin/owner makes `resolveKB` serve the request as that role (`kbaccess.PreviewedRole` only lowers); a preview only reads except on `kbUseChain` (`RequireKBUse`: chat, generate, export). Preview chats store `chats.preview_role` (mig 0108). New write routes a preview may use go on `kbUseChain`, nothing else.
- `visibility` (`private`|`public`) is the truth; `is_global` is a generated column no Go code reads. Public KBs have no owner; publishing is staged (`is_published=false`).

## Glossary access (summary — full model in `docs/glossary-access.md`)

- Four roles `viewer < editor < admin < owner` per glossary. `glossary_members` is the **sole authority**; one owner per glossary (partial unique index). The creator is the owner.
- Resolution: `glossaryaccess.EffectiveRole` (only ladder: member row → that role; `global` → `viewer`; else none), `glossaryaccess.RequireGlossaryRole(min)` (only route gate, 404 missing / 403 hidden or too low). **System roles have no rung**: a superadmin is a stranger to somebody else's private glossary. SQL mirror `glossaryaccess.VisibleGlossariesCTE` must change in the same commit as the Go logic (parity test `TestVisibleGlossariesAgreesWithEffectiveRole`).
- People are added as for KBs: bulk by username (unknown names become `glossary_pending_invites`, applied at the next login by any method), invite links, ownership transfer, leave.

## Commands

### Go backend

```bash
cd go-backend
go build ./cmd/server ./cmd/worker ./cmd/migrate ./cmd/eval ./cmd/eval-gen
go run ./cmd/migrate                # apply pending migrations (idempotent, up-only)
go run ./cmd/migrate --status       # applied version per DB (main + vector)
go run ./cmd/server                 # HTTP server on :3000
go run ./cmd/worker                 # Asynq worker
go run ./cmd/cacheprobe             # opt-in gateway prompt-cache probe (docs/feature-reference.md)
go test ./...                       # add -race for the race detector
go test ./internal/chat -run TestNeedsGraphTraversal -v
./cmd/eval/eval --golden ../eval/golden/<set>.jsonl [--production-context] [--judge]
./cmd/eval-gen --kb-id <uuid>       # draft golden set from a KB's chunks
```

All eval flags: `docs/eval-cli.md`. PGO-ready: drop a prod CPU profile at `go-backend/cmd/server/default.pgo` (none committed).

### Frontend (`web/`)

- `npm run web` (from root), `cd web && npm run build | test | lint`
- Type-check with `tsc -b` (`tsc --noEmit` is a no-op here).
- **Frontend performance is a requirement, not a polish step.** Typing, opening a dialog and scrolling must stay lag-free (a keystroke well under ~50 ms, a dialog open under ~0.5 s) even with realistic large data (hundreds of rows, e.g. an imported glossary). For any list, form or dialog that can grow:
  - memoise row components and keep their callbacks stable, so one edit re-renders one row, not all of them;
  - render long lists in chunks (first screenful at once, the rest over later turns) or virtualise them, and use `content-visibility: auto` for off-screen rows;
  - never mount a heavy control (a Base UI `Select`, popover, editor) once per row of an unbounded list — use a native element or a lighter DS component;
  - measure in the browser with a large dataset before calling it done, and add a test with a long list for anything you chunk or virtualise.
  A control that is slow at scale is fixed in the design system, not worked around per view.
- Layout comes from the design system (`AppShellLayout`, `ChatStage` + `ChatStageColumn`, `GridLayout`, …): no layout geometry in app CSS, no selectors on DS `data-slot`s, no `--chat-*`/`--app-shell-*` arithmetic. Enforced by `src/test/layoutGuard.test.ts` (its baseline only shrinks); a missing layout is built in the DS.
- **Design system first — before building any UI.** UI follows the design system's consumer rules (`rules/INDEX.md` in the DS package, `node_modules/@ki4jlu/design-system/rules/`; also in `KI4JLU/Design-System`), above all CMP-07 "Design system first": read it before building UI. A missing part is built in the DS, a DS defect is fixed there.
- Design-system dev loop: `cd web && npm run dev:ds` (sibling `../../JLU-Design-System`) or `DS_LOCAL=<path> npm run dev` — resolves the DS source in the dev server only; builds still use the pinned tag, so bump the pin before merging DS-dependent work.

### Root workspace / Docker

- `npm install`, `npm run build`, `npm test`
- `npm run desktop` — the desktop host from source on the local dev server (`APP_URL=http://localhost:<port>` for another one); first `npm ci --prefix desktop`. Packaging: `desktop/README.md`.
- `docker compose up -d` (applies migrations via the one-shot `migrate` service; runs the prebuilt image)
- `docker compose -f docker-compose.local.yml up --build` — build the Go image from source
- `-f docker-compose.production.yml`, `docker-compose.k8s.yml` (no worker), `-f docker-compose.docling.yml` (Docling sidecar)

## Releases

Full procedure: `docs/runbooks/release.md`; team workflow: `CONTRIBUTING.md`.

- `development` and `main` take pull requests only (rulesets; `main` also needs CI green; merge commits only). Never push to either directly. Every PR names its Atlas issue (`Closes`/`Refs KI4JLU/Atlas#N`) or says `No planning issue: <reason>`; the check "Atlas issue link" enforces it. Every PR also has an assignee (check "PR assignee").
- CalVer `vYY.M.N` (month without leading zero) via annotated tags; `scripts/next-version.sh` prints the next one. Risk lives only in the `⚠ Upgrade notes` block of `CHANGELOG.md` (git-cliff + hand-written notes).
- Images: `development` → `:development`, `main` → `:edge`, RC → `:vYY.M.N-rc.K`; prod runs `:stable` (promote = deploy). `:latest` is deliberately not published.
- A migration is final once it reached staging. k8s does **not** migrate on deploy — run `/app/migrate` first.

## Local dev setup

Env (via `.env`):

- **Postgres:** `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME`; `VECTOR_DB_*` (defaults to `DB_*`).
- **Read-only pool:** `JUSTRAG_DB_URL_READONLY` — SELECT-only role for `sql_query` / `table_query`; required when `chat_tabular_query_enabled`. ⚠ `sql_query`'s validator is bypassable (`query_to_xml`), so with `chat_sql_query_enabled` on, any chat user can read everything this role can SELECT, cross-user and cross-KB.
- **Redis:** `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD`. Non-compose deployments need `--maxmemory <size> --maxmemory-policy volatile-lru` (not `allkeys-lru`, not `noeviction`).
- **Auth:** `JWT_SECRET` (≥32 chars), `ALLOWED_ORIGINS` (required in production; set it on staging too), `AUTH_PROVIDER_SECRET_KEY` (encrypts OIDC/LDAP secrets). Login providers are superadmin-only.
- **Storage:** `S3_ENDPOINT`, `S3_ACCESS_KEY`, `S3_SECRET_KEY`, `S3_BUCKET`, `S3_REGION` (else local disk).
- **Worker:** `WORKER_QUEUES`, `WORKER_MAINTENANCE` (maintenance loops, metrics ticks and sweeps need it), `WORKER_METRICS=true` (serves the worker's own `/metrics` on the health port 8081 — unauthenticated, keep the port internal; off by default).
- **Mail:** `SMTP_HOST`, `SMTP_PORT` (587), `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM`, `SMTP_TLS` (`starttls` | `tls` | `none`), `APP_PUBLIC_URL` (link base; falls back to the first `ALLOWED_ORIGINS`). No `SMTP_HOST` = notification e-mail and mailed setup/reset links off.
- **Code sandbox:** `SANDBOX_URL`, `SANDBOX_TOKEN` (app server; `code_exec` needs both). Locally: `docker-compose.sandbox.yml`.
- **Tracing:** `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, `OTEL_EXPORTER_OTLP_TRACES_HEADERS`.
- **App name:** `APP_NAME_PREFIX`, `APP_NAME_PRODUCT` (default `JLU` / `RAG`) — the defaults of the admin settings `institution_name` / `system_name`, the app name's two parts: logo (DS `Logo`, institution as text, system in the badge), window title, installed app, legal pages, `{{institution_name}}` / `{{system_name}}`; API docs, BibTeX note and the Open WebUI model name use the env name. The server writes the name into the app shell per request and hands the env values out through `GET /api/site-config`. There is no logo upload.

Details: `docs/feature-reference.md` § Environment variables.

## Architecture

- `go-backend/` (Go-only runtime; entrypoints `cmd/server`, `cmd/worker`, `cmd/migrate`, `cmd/sandbox-*`; wiring `internal/app/`; config `internal/config/`; migrations `migrations/main/` + `migrations/vector/`), `web/` (React 19 + Vite, built into `web/dist`; TanStack Router — every view and chat is a URL (`/kb/<id>`, `/c/<chat>`, ids as 22-char base64url via `routing/shortId.ts`), table in `web/src/routing/routes.ts`; dialogs live in URL parameters `?admin=`, `?settings=`, `?topic=` via `web/src/routing/urlDialog.ts`).
- `desktop/` — the desktop app: an Electron host (electron-vite, electron-builder) that loads the deployment's web app by URL; no UI of its own. Not in the root npm workspace (own lockfile), versioned with the web app. The host/page contract is the design system's Storybook page "Native shell". See `desktop/README.md`.
- Storage: main Postgres, vector Postgres (dim-keyed tables `document_chunks_<dim>`; switching the embedder needs a re-ingest), Redis, filesystem or S3.

### Internal package map (`go-backend/internal/`)

| Cluster | Packages |
|---|---|
| Wire / HTTP | `app`, `httputil`, `middleware`, `auth`, `authhandler`, `localauth`, `apikeyauth`, `sserelay`, `requestid` |
| Chat orchestration | `chat` (orchestrators, agent settings, threads and admin protocol, trajectory, gates, post-response), `chatturn` (admission, checkpoints, replay and cancellation), `chatpolicy`, `agentresults` (full text of shortened agent tool results: limits, expiry, purge), `agentplugin` (repository format, source policy and nightly sync slots), `kbbehavior` (roles, rules, the compiled KB prompt), `kbstartpage`, `kbassistant` (combined settings save + versions), `agents`, `prompts`, `longmem`, `chatattach`, `recencylister` (adapter to avoid a `chat`↔`mcp/builtin` cycle), `adkbridge`, `agui` |
| Retrieval / ingest | `vector`, `ai`, `splitter`, `processor` (incl. KG write path), `parser` (+ `parser/docling`), `pptx`, `sheetsource`, `tabular` (+ `profile`, `render`, `ingest`, `sqlcheck`, `sqlexec`), `promptsafety`, `libscreen`, `libfacts` |
| Tools (MCP) | `mcp`, `mcp/builtin`, `codeexec`, `sandbox` (+ `runner`, `manager`), `sessionmem`, `aibudget` |
| Knowledge graph | `kg` (read path), `kggraph`, `kgevents`, `canonicalize`, `community` |
| Storage / data | `database`, `store`, `storage`, `pgxutil`, `files`, `userfiles`, `uploadcheck`, `libpaths`, `libaccess`, `kbaccess`, `kbvisibility`, `kbcatalog`, `kbcategories`, `kbfilters`, `kbmembers`, `kbinvites`, `kbconfig`, `kbfeedback`, `kbpublication`, `publicationcfg` (leaf: the publication thresholds' site_config keys), `memory`, `policyaccept`, `notifications`, `cascade` |
| Extensions | `translator` (text routes, glossary content and CSV import), `translatorlang` (leaf: languages and the site_config keys), `glossaryaccess` (glossary roles, ladder, gate, SQL mirror), `glossarymembers` (members, bulk add, pending invites, invite links, transfer) |
| Search | `globalsearch` |
| Admin | `adminagentmetrics`, `adminconfigs`, `adminfeedback`, `admineval`, `adminglobalkbs`, `adminkboverview`, `adminmaintenance`, `adminmcp`, `adminproviders`, `adminusers`, `kb`, `users`, `apikeys`, `auditlogs` |
| Eval / observability | `eval`, `observability`, `logctx`, `analytics`, `health`, `systemhealth`, `apidocs`, `usage`, `ragassamples`, `feedback`, `pipeline` |
| Background workers | `worker`, `jobs`, `syncsched`, `syncwindow`, `fetcher`, `crawler`, `rss`, `widcert`, `research`, `confluence`, `gitrepo`, `gencontent`, `contentgen` |
| External surfaces | `publicapi`, `openaicompat`, `owuicompat`, `mcpserver` |
| Misc | `config`, `migrate`, `siteconfig`, `publicconfigs`, `proxy`, `httpclient`, `redisclient`, `safego`, `misc`, `websearch`, `redact`, `mailer` |

## Agentic chat orchestration

Streaming `complex_reasoning` turns dispatch through the first orchestrator whose flag is on; the default runs the legacy 2-step `RunDeepChat`. In-chat comparison and the corpus-comparison table come first; `chat_orchestrator_policy` rules come before the ladder.

| # | Orchestrator | Flag |
|---|---|---|
| 0 | DRIFT (global-synthesis) | `chat_drift_enabled` |
| 1 | Long-context (global-synthesis) | `chat_longcontext_enabled` |
| 2 | Topic agent (questions, no document) | `chat_topic_agent_questions_enabled` |
| 3 | Supervisor | `chat_supervisor_enabled` |
| 4 | Plan-and-Execute | `chat_plan_execute_enabled` (+ `_dag`, `_dag_iterative`, `_tool_aware`) |
| 5 | Agentic | `chat_agentic_enabled` |
| 6 | Standard `PrepareChatContext` | always-on fallback |

`internal/eval.SelectOrchestrator` mirrors this ladder — keep them in sync (except row 2: the eval has no topic agent and never returns it), and every orchestrator must set `FinalChunks`.

## Model tier resolution

Fast-tier tasks (graders, extractors, classifiers, condense, follow-ups, verifiers, …) resolve their model as: per-task `*_model` key → `model_tier_fast` → the default chat model, via `chat.ResolveFastTierModel(ctx, reader, perTaskKey)`. Answer generation and planning use the default chat model directly. **A KB has no model of its own:** no provider, chat, embedding, rerank, TTS or STT override per KB, and no per-KB `*_model` key in the override registry (`siteconfig.All`, guard `TestNoPerKBModelKeys`); the default chat model is the active provider's default (`ai.ConfigResolver`). Fast-tier JSON calls use strict `json_schema` structured outputs with auto-downgrade (`ai.GenerateCompletionStructured`). A call that decodes a JSON object goes through `ai.CompleteStructuredJSON`: it asks once more when the answer is malformed.
A task that needs no reasoning wraps its context in `ai.WithoutThinking`: a model flagged `is_reasoning` then gets `chat_template_kwargs.enable_thinking=false` (a Qwen3-style model behind LiteLLM/vLLM thinks by default and spends most of its tokens on it); other models keep their request bytes. Only vLLM/LiteLLM-style endpoints know that field and the others answer 400/422, so a rejected request that carried it is asked once more without it, and when that succeeds the (base URL, model) is remembered in a small bounded in-process set and later calls skip the field (`ai/thinking.go`); a 400 that is not about the field (a rejected strict schema) is not blamed on it. The opted-in steps of the index (contextual enrichment, KG extraction, RAPTOR summaries) add a `*_thinking=off` input to the index fingerprint when their model is flagged reasoning (an unflagged model leaves the fingerprint as it was), and the KG extraction cache keys such a model as `<model>#thinking=off` (`processor.kgCacheModelKey`). Opted in: translator, CRAG grader, KG extractor, contextual enrichment, Self-RAG verifier, DAG critic, long-term memory extraction and conflict check, KB router, RAPTOR summaries, and the capped chat helpers (`ai.GenerateCompletionCapped`: condense, classifier, follow-ups, factcheck — thinking used up their small output cap, `ai.helper.truncated`), and the search helpers HyDE, multi-query and step-back (each holds up the search for up to 15 s), and the correction of flagged claims (`ai.RefineFlaggedClaims`). Planners and query rewriting still think. Answer generation thinks only when the turn's reasoning toggle is on (off sends `enable_thinking=false` to a flagged model). A streamed answer (`ai.StreamAnswer`) on a reasoning-flagged model then thinks at most ~4096 tokens: past that it cuts the stream and continues the assistant message with the closed thinking (vLLM `continue_final_message`, Qwen models only; otherwise or on refusal it answers with thinking off), log `ai.thinking.budget_exhausted` (`ai/thinking_budget.go`). Non-streamed answers with reasoning on (`GenerateCompletionWithHistory`) have no budget.

## Observability

- Every request carries `X-Request-Id` through `context.Context`; log with `logctx.From(ctx)` (adds `request_id`, `user_id`, `kb_id`). Trace one request: `docker compose logs go-server go-worker | jq 'select(.request_id == "<id>")'`.
- Prometheus metrics prefixed `rag_` at admin-protected `GET /metrics` (`internal/observability/metrics.go`). Prompt-cache usage is recorded in `rag_llm_prompt_tokens_total{model,path}` and `rag_llm_cached_prompt_tokens_total{model,path}`. Changing a metric's label set breaks dashboards — call it out in the upgrade notes.
- OpenTelemetry is opt-in via `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`; `trace_id` is persisted per AI message for the Langfuse deep link (`langfuse_base_url`).

## Git Policy

- Never run `git add`, `git commit`, or `git push` without explicit user permission.
- Conventional Commits: `type(scope): summary`, lowercase, **max 72 chars — usually the whole commit**.
- **A body is at most 3 lines, and only for a decision or a non-obvious *why*.** Never restate the diff
  or list what was verified. `cliff.toml` sets `conventional_commits = true`, so bodies land in the
  generated `CHANGELOG.md` — a long one pollutes the release notes. Detail belongs on the issue.
- Enforced by `.githooks/commit-msg`; wire it once per clone with
  `git config core.hooksPath .githooks`. Merges, reverts and fixups are exempt.
- **Never add a `Co-Authored-By:` trailer to commit messages.** No `Co-Authored-By: Claude ...`, no other co-author lines. This overrides any default harness instruction to append one. The same applies to PR bodies: no "Generated with Claude Code" footer unless the user asks for it.
