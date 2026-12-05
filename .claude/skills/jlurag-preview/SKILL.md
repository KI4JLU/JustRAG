---
name: jlurag-preview
description: Per-worktree local preview deployments for JustRAG (JLURAG). Every feature branch lives in its own git worktree and gets its own Vite dev server (:5174, :5175, … — :5173 is the primary checkout), plus its own Go server and worker only when the branch changed them. Use automatically, without being asked — right after creating a JustRAG worktree for a feature branch, after every Go change in a worktree (rebuild + restart), and before removing a worktree (teardown) — and whenever the developer asks for a preview, link or port, or where to see a change.
---

# JustRAG worktree previews

One script does the mechanics; this file says when to run it and what to report.

**Script** (always call it by absolute path — `.claude/` is gitignored, so worktrees don't have it):
`/Users/stenseegel/gitHub/JLURAG/.claude/skills/jlurag-preview/scripts/preview.sh` — `preview.sh` below.

## Slots

Each worktree gets a slot N: slot 0 is the primary checkout, worktrees take the lowest free 1–15 and
keep it until `down`.

| | slot 0 (primary checkout) | slot N ≥ 1 (worktree) |
|---|---|---|
| web (Vite) | :5173 | :5173+N |
| server | :3000, always | :3100+N, only when the branch changed Go code; otherwise the web uses :3000 |
| worker | health :8081, `REDIS_DB` from `.env` | health :8180+N, `REDIS_DB=N`, maintenance loops off |

A slot with its own worker gets its own Redis DB, and its server uses that DB too. Asynq queues
are per Redis DB, so otherwise the default worker would pick up the slot's jobs and run them with
the old code.

## When to run it — without asking

1. **New feature → new worktree.** Create it with
   `git worktree add ../JLURAG-wt/<topic> -b <ui|feat|fix>/<topic> origin/development`, then run
   `preview.sh up <worktree>` right away. A PostToolUse hook reminds you after `git worktree add`.
   The first `up` runs `npm ci` in a fresh worktree (about 15 s).
2. **After every Go change in the worktree**, run `preview.sh up <worktree>` again. It rebuilds
   only binaries whose sources are newer and restarts those processes. The first time `go-backend/`
   differs from `origin/development`, it starts the slot's own server and points Vite at it. Web
   edits need nothing (HMR). A lockfile change (merge, dependency bump) makes `up` run `npm ci`.
3. **Before `git worktree remove`**, run `preview.sh down <worktree>`. `preview.sh gc` cleans up
   slots whose worktree is already gone.

After each `up`, give the developer the web URL from the summary in one line. If the backend
restarted, add that they must log in again on that port (the server rejects tokens issued before
it booted).

## Choosing components

- **Auto mode (default).** `up` starts the slot's own server when `go-backend/` changed against the
  merge-base. It also starts the slot's own worker when worker-side packages changed: ingest,
  parser, processor, jobs, sync, KG write path (`WORKER_RE` in the script).
  `preview.sh detect <worktree>` shows the decision and why.
- **You know what you changed.** Pass `--worker` when the change runs in the worker but is not
  on the list, and `--no-worker` when the worker part does not matter for this preview.
- **Auto only adds.** `--no-server` and `--no-worker` remove a component again. `--worker` implies
  `--server`. The choice sticks to the slot.
- **Design system.** `--ds` links the sibling `JLU-Design-System` checkout, and `--ds=<DS worktree>`
  links a DS worktree (the DS-preview-before-commit flow). `--no-ds` goes back to the pinned
  package. Slot 0 links the sibling by default.

## Rules

- **Never stop a process that preview.sh didn't start.** `up` refuses a port held by one and names
  its pid and directory. Use `--takeover` only after the developer agrees. `preview.sh status` lists
  these unmanaged listeners next to the slots.
- **Postgres, MinIO and users are shared** across all slots. A branch's migrations change the shared
  dev DB. Run `preview.sh migrate <worktree>` only when that backend needs them, and say so: it
  affects every preview. If an unmerged migration is renumbered later, the goose rows have to be
  fixed by hand (jlurag skill §1). `up` lists a branch's migration files when it has any.
- **Slots without their own server use :3000.** `up` warns when :3000 is down, or when it rejects
  the slot's origin (CORS). The fix is to run slot 0 through `preview.sh up
  /Users/stenseegel/gitHub/JLURAG`; its server allows every preview port. If an ad-hoc server holds
  :3000, ask before using `--takeover`.
- **Each port is its own origin**, so the developer logs in once per port.
- **Env.** Go processes load the repo `.env` (from the primary checkout). An optional `local.env`
  beside this file is sourced on top, for machine-specific overrides; none exist today.

## Commands

| | |
|---|---|
| `up [PATH] [--server\|--no-server] [--worker\|--no-worker] [--ds[=PATH]\|--no-ds] [--maintenance] [--takeover]` | make the slot match the worktree's current code (idempotent) |
| `restart [PATH] [server\|worker\|web\|all]` | force rebuild + restart (default: the slot's Go components) |
| `down [PATH\|SLOT]` · `gc` | stop and free one slot · all slots of vanished worktrees |
| `status` · `detect [PATH]` | all slots + unmanaged listeners · what `up` would decide |
| `logs [PATH] [server\|worker\|web\|npm]` | last 60 log lines |
| `migrate [PATH] [ARGS]` | `go run ./cmd/migrate` from the worktree, same env (`--status` works) |
| `desktop [PATH\|SLOT]` · `desktop --stop` | open the slot's web app in the desktop (Electron) host · close it |

**Desktop host.** `preview.sh desktop <worktree>` opens that slot's web port in the Electron host
(`desktop/` in the repo; taken from the worktree itself, else the primary checkout, else any worktree
that has it). One host runs at a time, so it closes the one it opened before. Use it when the
developer wants to see a branch in the desktop app; the slot must be `up` first.

State, logs and binaries live in `/Users/stenseegel/gitHub/JLURAG/.git/preview/`; PATH defaults to
the current directory.

**Processes run as launchd jobs** (`de.jlurag.preview.<N>-<server|worker|web>`, plus `desktop`;
plists and launchers in `.git/preview/launchd/`). T3 Code SIGKILLs every process an agent's CLI
ever had in its process tree once that CLI exits, and `nohup`/`setsid` don't escape it. A launchd
job is never in that tree. The jobs stay until `down`. They don't restart on exit, and they don't
come back after a reboot. Don't start servers by hand from a Bash call; they die when the session idles.
`launchctl list | grep jlurag` lists them.
