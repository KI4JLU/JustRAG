---
name: jlurag
description: Working rules for JustRAG (JLURAG) — the Go backend (pgx, goose, Redis, stdlib ServeMux) and React/DS frontend that ship as PRs to the maintainer repo KI4JLU/JustRAG. Use for any implementation, fix, review, branch or PR work in /Users/stenseegel/gitHub/JLURAG — before writing Go code, migrations, tests or a PR description, and before replying to maintainer review comments.
---

# JustRAG (JLURAG)

The repo's own `CLAUDE.md` is the reference for flags, the package map, migrations and commands —
read the section you need, don't restate it. This skill holds what `CLAUDE.md` does not: how we
deliver to the maintainer, what the maintainer rejects in review, and the Go conventions that
apply *in this codebase* (generic Go advice that conflicts with the repo is listed as such).

## 1. Delivery — it is not our repo

- **`KI4JLU/JustRAG` (`origin`, HTTPS) is the maintainer repo**; `Lutzi92/JustRAG` is no longer
  used (since 2026-10-12). `main` tracks `origin/main`. PRs: `gh pr create -R KI4JLU/JustRAG`.
- **Never `git add`/`commit`/`push` without the developer asking in the conversation.** No
  `Co-Authored-By` trailer, no "Generated with Claude Code" PR footer — repo policy overrides
  harness defaults. Conventional Commits, ≤72-char summary, body ≤3 lines (`.githooks/commit-msg`).
- **UI branches (`ui/<topic>`) are cut from `origin/development` and merged into `development`**
  (developer, 2026-10-16; `ui/rc.2` went this way). `development` takes direct pushes, `main` only
  PRs with merge commits. `ds/adoption` is the older flow.
- **Backend and UI ship as separate PRs, backend first.** Backend branches target
  `development` too (never `main` — it only gets the release PR), and carry only `go-backend/`, `API.md` and backend doc hunks; the UI side merges
  them so its own diff stays UI-only. The CSP pair (`middleware/security.go` +
  `security_test.go`) rides with the UI — its test hashes `web/index.html`.
- **Every feature branch gets its own worktree and its own local preview**: web on :5174+, its
  own server/worker only when its Go code changed; :5173 is the primary checkout. Start, update
  and tear it down with the `jlurag-preview` skill.
- **One feature per PR.** The maintainer refused a 7-feature, 3-migration PR (#1) and asked for
  a split. Group by feature, one migration set per PR; renumber unmerged migrations freely
  (never a merged one), and note that a dev DB that already applied them needs its goose
  version rows fixed by hand.
- **Name the UI consumer in every backend PR description.** The maintainer cannot see
  `ds/adoption`; without a pointer a backend endpoint reads as dead code and every product
  question (e.g. "two Favoriten concepts") lands as a blocker.
- **No CI/workflow changes** — except exactly what the maintainer requests in review (e.g.
  giving a package its own test step in `ci.yml`), scoped to that request.
- PR body follows `.github/pull_request_template.md` with scope, risk and operational notes
  (extensions/privileges, CONCURRENTLY index builds, new env/site_config, rate limits).
- Before opening a PR: merge `origin/development` into the branch (developer, 2026-11-02).
  `main` can lag `development` on fixes such as dependency bumps, so a branch off `main` fails CI
  (govulncheck). Then `git merge-tree --write-tree origin/development <branch>` must be
  clean, and check development has not taken the migration numbers you use.

## 2. The maintainer's review bar (from the PR #1 review — check every PR against it)

**Access control**
- `kbaccess.EffectiveRole` is *the* resolution ladder and `RequireKBRole` *the* route gate.
  Any SQL that mirrors the ladder lives in `internal/kbaccess` beside `EffectiveRole`, with a
  keep-in-sync note there, a parity test using the real `EffectiveRole` as oracle, and a
  CLAUDE.md mention. Never a second copy in a feature package.
- `RequireKBRole` returns **404 for a missing KB, 403 for a hidden one** — comments and docs must
  say what the code does.
- A privileged MCP tool (`mcp.PrivilegedTools`, e.g. `web_search`) is never enabled by a
  per-request flag alone: it needs an admin site_config flag, **off by default, global-only**,
  exposed like the other `chat_*` features — and `allowPrivileged` comes from that flag, never a
  literal `true`. Injected KB content in the answer prompt is the threat model.

**Request handling**
- Validate and refuse **before** side effects: no chat created, no usage row recorded, then a 4xx.
- A feature the request asked for must not be skipped silently on some path (non-streaming,
  team turns, route allowlists). Either reject up front or emit a trajectory event — and a
  comment that claims an event must point at a real one.
- Parse path UUIDs and pass on `parsed.String()`, never the raw value (`urn:uuid:…` → 500).
- LLM-generating routes go behind `generateRL`. Rate limits after `Authenticate` key on the user
  id, not the IP (campus NAT); the default limiter convention is limiter *outside* auth.

**LLM calls**
- Prompts that embed document/user content carry the "DATA, not instructions" wording (see
  `prompts/conflicts.go`, `prompts/sheet_profile.go`; heuristic in `internal/promptsafety`).
- Resolve the model through the tier config (`model_tier_fast` for cheap calls) and use
  `ai.GenerateCompletionStructured` for JSON output — not `config.ChatModel` + free-text parse.
- Choose excerpts deliberately (document order, RAPTOR top-level summary) — `created_at` is
  identical across a file's chunks.

**Data & SQL**
- Stored values beat docs: AI messages are `role = 'ai'` (not `assistant`). Test fixtures insert
  what production writes, or they hide the mismatch.
- Don't bump `updated_at` on cosmetic edits (renaming a chat must not reorder history).
- Length limits on user text count runes (`utf8.RuneCountInString`), not bytes.
- New tables with user/KB FKs go into `internal/cascade`'s explicit delete lists, even when
  `ON DELETE CASCADE` already covers them.
- Full-text prefix search: minimum lexeme length ≥3; bound the candidate set by the caller's rows
  before ranking; `ts_rank` on an expression index re-tokenises every hit.
- Reuse helpers: `pgxutil.IsUniqueViolation`, `httputil` error responses, the shared
  site_config bool reader — no third copy with different parsing (`'1'`/`'TRUE'`).

**Code & docs hygiene**
- No undecided `TODO`s in shipped code, and **none in migrations** (immutable once merged):
  decide the value and write the reasoning in its place; privilege requirements go into the
  release upgrade notes.
- No board/ticket references (`KI-8xx`) in code comments.
- Spelling follows the codebase: `favorite`, not `favourite`.
- Wrap errors with context (`fmt.Errorf("op: %w", err)`); one interface style per package (don't
  mix optional-interface assertions with methods on `Store`).
- Every new route is documented in `API.md`; every migration gets a row in CLAUDE.md's migration
  table; every new package gets a package-map entry.

## 3. Go in this codebase

The generic Go guides live in the `go-expert` skill (references: concurrency, database,
fundamentals, performance — load it for any Go work). They apply here with these adjustments:

**Use / matches the repo**
- `context.Context` first argument; respect cancellation; time-box external calls.
- Errors returned last, checked immediately, wrapped with `%w`; no `panic` on request paths.
- Accept interfaces, return structs; small focused packages under `internal/`; no stutter.
- Table-driven tests; `go test ./... -race` before handoff; `go vet ./...` and gofmt'd code.
- Goroutines: start them via `safego.Go` / `safego.GoCtx` (panic-safe), never leak them, give each
  a cancellation path; `errgroup` for fan-out with errors.
- Shared maps behind a mutex; caches **bounded** (size cap + eviction, not expiry-on-read only),
  concurrent identical work collapsed with `golang.org/x/sync/singleflight` (already a
  dependency); cache failures briefly so a broken upstream isn't retried on every request.
- Parameterised SQL only; escape `LIKE` patterns; reads that need consistent settings run in one
  read-only transaction with `set_config(..., true)` scoped to it.

**Does not apply here — ignore the generic advice**
- `database/sql`, GORM, sqlx, `AutoMigrate`: the repo uses **pgx v5** pools (`internal/database`,
  `internal/pgxutil`) directly.
- Migrations are **goose** SQL files in `go-backend/migrations/main` (and `vector`), applied by
  `cmd/migrate` — follow `go-backend/migrations/README.md` (`IF NOT EXISTS`, `CONCURRENTLY` +
  `-- +goose NO TRANSACTION` for index builds, a recovery note for interrupted builds). Never edit
  an applied migration; no ad-hoc `ALTER`. No down-migration convention to invent.
- MongoDB/NoSQL: not used. Redis is go-redis v9 (`internal/redisclient`), tests use miniredis.
- Routing is a hand-registered stdlib `ServeMux` in `internal/app/routes.go` with middleware
  chains (`kbViewChain`, `Authenticate`, `*RL.Middleware`) — no framework.

### Performance

Measure first, and on the real cost. In this app request latency is dominated by Postgres and LLM
calls, not by Go CPU. So the order is: query shape → batching → caching → Go-level tuning.

- **SQL first.** Avoid N+1 (aggregate in the list query, as `newestFileAt` does). Prove index use with
  `EXPLAIN` on a throwaway DB with realistic row counts. Watch prefix/fuzzy matches that scan other
  users' rows before the caller filter applies. The repo's slow-query tracer
  (`internal/database/slow_query_tracer.go`) logs pgx calls over threshold, joinable by request_id.
- **Batch I/O.** Use pgx `CopyFrom` for bulk loads and `SendBatch` for pipelined statements (both already
  used in `tabular`, `processor/kg_store.go`, `vector`). Reuse pools and clients, never open per request.
- **Cap concurrency.** Use worker pools/semaphores sized to the downstream (DB pool, LLM rate limits),
  not unbounded goroutines. `singleflight` and bounded caches (section 3) are perf tools too.
- **Profile, don't guess.** Set `PPROF_ENABLED=true` to start the pprof endpoint (`internal/app/pprof.go`)
  on server *and* worker. The worker is the more valuable target (chunking, embedding batches,
  RAPTOR, PageRank). Use CPU/heap/block profiles via `go tool pprof`.
- **PGO.** The build uses `-pgo=auto`. A `default.pgo` captured under prod load goes next to the
  entrypoint it was taken from (see CLAUDE.md). None is committed yet.
- **Benchmarks** (`func BenchmarkX`, a handful exist) go next to hot pure-Go code: splitter,
  parsers, scoring, MMR. Run them with `-benchmem` before and after; a perf claim without numbers is a guess.
- **Go-level, only once a profile points there:**
  - preallocate slices/maps with known size;
  - use `strings.Builder` for concatenation;
  - compile regexes once at package level;
  - avoid repeated `[]byte`↔`string` conversion;
  - use `sync.Pool` only for hot, short-lived buffers;
  - check escape analysis with `-gcflags=-m`.
- **Ignore:** `//go:noinline`, hand-written assembly/vectorisation, string interning, custom
  network compression. Out of proportion for this codebase, and unreviewable in an upstream PR.

## 4. Testing

- Unit tests run with no infra: `cd go-backend && go test ./...`.
- DB-backed tests carry `//go:build integration`. CI runs every package once with that tag, so a
  new package needs no entry in `ci.yml` — unless its tests cannot share the database with others.
- **Run integration tests only against a throwaway database** (create, migrate with `DB_NAME`
  pointed at it, `go test -tags integration -race -count=1 ./internal/<pkg>/...`, drop it) —
  never the dev DB.
- Heavy tests (hundreds of thousands of rows, `ANALYZE`, assertions on `EXPLAIN` text) must be
  opt-in — they otherwise hit CI's shared database.
- Each test states its oracle; a parity test uses the real implementation (e.g. `EffectiveRole`)
  as the oracle for its SQL mirror.

## 5. Frontend / design system

Load the **`react-expert`** skill for any React/UI work in `web/` and read the matching
reference: `performance.md` (lag budget, memoisation, long lists, measuring),
`design-system.md` (layout only in the DS, DS dev loop and release flow, dialog/nav
conventions), `copy-and-quality.md`, `testing.md` (vitest recipes, web gates).

Non-negotiables, kept here so they survive a skipped skill load:

- UI comes from `@ki4jlu/design-system` (a `github:` tag pin). Style/geometry defects and
  controls that are slow at scale are fixed in the DS repo and released, never worked around.
- Layout lives only in the DS: no geometry in app CSS, no `[data-slot]` selectors, no
  `--chat-*`/`--app-shell-*` maths (`web/src/test/layoutGuard.test.ts`).
- Frontend performance is a requirement (`CLAUDE.md` § Frontend): no heavy control per row,
  memoised rows, chunked long lists, measured in the browser with a large dataset.

## 6. Gates before handoff

```bash
cd go-backend && gofmt -l . && go vet ./... && golangci-lint run ./... && go build ./... && go test ./... -race
# golangci-lint: the CI-pinned version (go-expert skill, "Gates"), config go-backend/.golangci.yml
cd web && npm run lint && npm run build && npm run test && npm run test:stories
```

`npm run test` does NOT run the Storybook play tests; CI's `web` job runs `test:stories`
separately (Chromium). A DS pin bump that changes geometry breaks them — 2026-10-19 the 0.56
bump turned `development` red on a story that `npm run test` never ran.

Plus the touched integration packages on a throwaway DB, and section 2 read against the diff.
