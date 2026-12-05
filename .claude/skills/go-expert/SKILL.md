---
name: go-expert
description: Generic Go expertise for writing, reviewing and optimizing Go code — concurrency (goroutines, channels, context, sync, errgroup, races), database access, fundamentals (idioms, error handling, naming, packages, testing, linting) and performance (pprof, allocations, benchmarks, PGO). Use for any Go implementation or review, and before running the Go gates. In JustRAG (/Users/stenseegel/gitHub/JLURAG) the jlurag skill's "Go in this codebase" section overrides this skill where they differ (pgx not database/sql, goose migrations, stdlib ServeMux).
---

# Go expert

Four reference guides, one per area. Read the one that matches the task before
writing or reviewing code in that area; read all four for a full review.

| Area | Read | Covers |
|---|---|---|
| Concurrency | `references/concurrency.md` | goroutine lifecycle and leaks, channels, select, sync (Mutex, RWMutex, Once), atomics, context cancellation and timeouts, worker pool / pipeline / fan-out / semaphore, errgroup, panics in goroutines, `-race` |
| Database | `references/database.md` | pooling, prepared statements, transactions, injection, migrations, NULL handling, batching, indexes, slow-query logging, repository interfaces |
| Fundamentals | `references/fundamentals.md` | Effective Go idioms, package layout, naming (no stutter), error handling (`%w`, return last, no panics), interfaces in / structs out, table-driven tests, modules, gofmt / go vet / golangci-lint, documented exports |
| Performance | `references/performance.md` | measure first, pprof (CPU, heap, block), allocations and GC pressure, sync.Pool, preallocation, escape analysis, bufio / batching / connection reuse, strings.Builder, regex, PGO, benchmarks |

## Precedence

A repo's own rules win over these generic guides. In JustRAG that is the
`jlurag` skill, section 3 ("Go in this codebase"): pgx v5 pools instead of
database/sql/GORM/sqlx, goose SQL migrations (up-only, `IF NOT EXISTS`,
`CONCURRENTLY` for large tables), no MongoDB, go-redis v9, a hand-registered
stdlib `ServeMux`, goroutines via `safego`, and its list of advice to ignore
(`//go:noinline`, hand-written assembly, string interning, custom network
compression).

## Review checklist

Check every changed Go file against these; each line points at the guide that
explains it.

- **Context:** `ctx` is the first argument; cancellation is honoured; every
  `WithTimeout`/`WithCancel` is cancelled; external calls are time-boxed;
  work that must survive a client disconnect is detached on purpose
  (`context.WithoutCancel`) and still bounded. (concurrency)
- **Goroutines:** each has an owner, an end and a cancellation path; panics
  are recovered; fan-out is bounded (semaphore, errgroup with a limit);
  concurrent identical work is collapsed (singleflight). (concurrency)
- **Shared state:** maps and caches behind a mutex; caches bounded (size cap
  plus eviction) and failures cached briefly; no data race under `-race`.
  (concurrency, performance)
- **Errors:** checked immediately, wrapped with context (`fmt.Errorf("op:
  %w", err)`), returned last, including `rows.Err()`; sentinel or typed
  errors where callers branch; no panic on request paths. (fundamentals)
- **SQL:** parameterised only; one statement or one transaction per logical
  write; batched reads (no N+1); NULL columns mapped explicitly; every new
  lookup has an index; migrations idempotent. (database)
- **API shape:** accept interfaces, return structs; small focused interfaces
  next to their consumer; no global mutable state; exported names documented;
  no stutter. (fundamentals)
- **Performance:** measured before changed (benchmark with `-benchmem`, or a
  profile); no repeated expensive work per request (count, parse, compile
  once); preallocated slices for known sizes; `strings.Builder` for
  concatenation; regexes compiled at package level. (performance)
- **Tests:** table-driven where several cases exist; each test states its
  oracle; `go test -race` passes. (fundamentals, concurrency)

## Gates

```bash
gofmt -l .                 # must print nothing
go vet ./...
golangci-lint run ./...    # config: .golangci.yml next to go.mod
go build ./...
go test -race ./...
```

In JustRAG run them from `go-backend/`. Use the golangci-lint version CI pins
(`.github/workflows/ci.yml`, step "golangci-lint", currently v2.12.2), built
with the module's toolchain the way CI does it:

```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2
ln -sf ~/go/bin/golangci-lint ~/.local/bin/golangci-lint   # ~/go/bin is not on PATH
```

A newer golangci-lint (e.g. Homebrew's) ships a newer staticcheck and reports
findings CI does not; don't "fix" those in an unrelated PR. The repo's
`go-backend/.golangci.yml` is the config — never replace it.
