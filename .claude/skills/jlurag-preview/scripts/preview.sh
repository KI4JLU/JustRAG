#!/bin/bash
# preview.sh — per-worktree local preview deployments for JustRAG.
#
# Every worktree gets a slot N. Slot 0 is the primary checkout; worktrees take
# the lowest free slot 1..15. Ports per slot:
#   web (Vite)  5173+N
#   server      3000 (slot 0) | 3100+N — only when the slot runs its own server
#   worker      health 8081 (slot 0) | 8180+N, REDIS_DB=N, maintenance off
# A slot without its own server talks to :3000. State, logs and binaries live
# in <primary>/.git/preview, shared by all worktrees. See ../SKILL.md.
#
# bash 3.2 compatible (macOS /bin/bash). No `set -e`: every step that can fail
# is checked explicitly.
set -uo pipefail

SCRIPT_DIR=$(cd "$(dirname "$0")" && pwd -P)
PRIMARY=$(cd "$SCRIPT_DIR/../../../.." && pwd -P)
COMMON="$PRIMARY/.git"
[ -d "$COMMON" ] || { echo "preview: $PRIMARY is not the primary JustRAG checkout" >&2; exit 1; }
STATE="$COMMON/preview"
mkdir -p "$STATE/slots" "$STATE/logs" "$STATE/bin"

SLOT_MAX=15
SHARED_API_PORT=3000
DS_SIBLING="$(dirname "$PRIMARY")/JLU-Design-System"
# go-backend paths whose code runs in the worker (ingest, jobs, sync, KG write
# path). A branch touching one of these gets its own worker by default.
WORKER_RE='^go-backend/(cmd/worker/|internal/app/worker|internal/(worker|jobs|processor|parser|splitter|pptx|sheetsource|tabular|promptsafety|kggraph|kgevents|canonicalize|community|syncsched|syncwindow|fetcher|crawler|rss|widcert|research|confluence|gitrepo|academic|gencontent|contentgen)/)'
SLOT_KEYS="WORKTREE BRANCH SERVER WORKER MAINTENANCE DS WEB_PID SERVER_PID WORKER_PID SERVER_REDIS_DB WEB_API WEB_DS"

note() { printf 'preview: %s\n' "$*" >&2; }
die() { note "$*"; exit 1; }

usage() {
  cat <<'EOF'
usage: preview.sh <command> [args]

  up [PATH] [flags]        make the slot of the worktree at PATH (default: cwd) reflect its
                           current code: start what is missing, rebuild + restart Go
                           components whose sources changed, restart Vite on config change
      --server/--no-server   own server (default: auto — on when go-backend/ changed vs
                             origin/development; slot 0 always)
      --worker/--no-worker   own worker (default: auto — on when worker code changed;
                             slot 0 always). Implies --server.
      --ds[=PATH] / --no-ds  link a local design system (default checkout: the sibling
                             JLU-Design-System; slot 0 links it by default)
      --maintenance          run worker maintenance loops in this slot (off for N >= 1)
      --takeover             stop processes NOT started by preview.sh that hold the
                             slot's ports (ask the developer first)
  restart [PATH] [server|worker|web|all]
                           force rebuild + restart (default: the slot's Go components)
  down [PATH|SLOT]         stop everything in the slot and free it
  status                   all slots, plus listeners on preview ports that preview.sh
                           does not manage
  gc                       free the slots of worktrees that no longer exist
  detect [PATH]            show what `up` would decide for the worktree, and why
  logs [PATH] [web|server|worker|npm]   tail a slot log
  migrate [PATH] [ARGS]    run cmd/migrate from the worktree (shared dev DB!)
  desktop [PATH|SLOT]      open the slot's web app in the desktop (Electron) host. One host
                           runs at a time: a host opened earlier is closed first.
      --stop                 only close the host
EOF
}

# ---------------------------------------------------------------- ports / pids

web_port() { echo $((5173 + $1)); }
api_port() { if [ "$1" -eq 0 ]; then echo 3000; else echo $((3100 + $1)); fi; }
health_port() { if [ "$1" -eq 0 ]; then echo 8081; else echo $((8180 + $1)); fi; }

origins() {
  local i list="http://localhost:3000"
  for i in $(seq 0 $SLOT_MAX); do
    list="$list,http://localhost:$((5173 + i)),http://127.0.0.1:$((5173 + i))"
  done
  echo "$list"
}

listener() { lsof -nP -iTCP:"$1" -sTCP:LISTEN -t 2>/dev/null | head -1; }

describe_pid() {
  local cwd comm
  cwd=$(lsof -a -p "$1" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p')
  comm=$(ps -o comm= -p "$1" 2>/dev/null)
  printf 'pid %s (%s) in %s' "$1" "$(basename "${comm:-?}")" "${cwd:-?}"
}

alive() { [ -n "${1:-}" ] && kill -0 "$1" 2>/dev/null; }

# pid_matches PID PATTERN — alive AND its command line contains PATTERN
# (guards against acting on a recycled PID).
pid_matches() { alive "${1:-}" && ps -o command= -p "$1" 2>/dev/null | grep -qF -- "$2"; }

wait_gone() {
  local i=0
  while alive "$1" && [ $i -lt 40 ]; do sleep 0.25; i=$((i + 1)); done
  alive "$1" && kill -9 "$1" 2>/dev/null
  i=0; while alive "$1" && [ $i -lt 20 ]; do sleep 0.25; i=$((i + 1)); done
  return 0
}

stop_pid() { # PID PATTERN LABEL [JOB] — JOB: the launchd job name to remove too
  if pid_matches "${1:-}" "$2"; then
    kill "$1" 2>/dev/null
    wait_gone "$1"
    note "stopped $3 (pid $1)"
  fi
  [ -n "${4:-}" ] && job_bootout "$4"
  return 0
}

# claim_port PORT OWN_PID LABEL — succeed if the port is free or held by
# OWN_PID; otherwise stop the holder only with --takeover.
claim_port() {
  local pid
  pid=$(listener "$1")
  [ -z "$pid" ] && return 0
  [ -n "$2" ] && [ "$pid" = "$2" ] && return 0
  if [ "${TAKEOVER:-0}" = 1 ]; then
    note "takeover: stopping $(describe_pid "$pid") on :$1"
    kill "$pid" 2>/dev/null
    wait_gone "$pid"
    return 0
  fi
  note "port $1 ($3) is held by $(describe_pid "$pid"), which preview.sh did not start."
  note "stop it yourself, or re-run with --takeover (ask the developer first)."
  return 1
}

wait_up() { # URL PID SECONDS LABEL LOG
  local i=0 max=$(($3 * 4))
  while [ $i -lt $max ]; do
    curl -sf -o /dev/null --max-time 2 "$1" && return 0
    if ! alive "$2"; then
      note "$4 exited during startup — last lines of $5:"
      tail -n 8 "$5" >&2
      return 1
    fi
    sleep 0.25; i=$((i + 1))
  done
  note "$4 did not answer $1 within $3 s — last lines of $5:"
  tail -n 8 "$5" >&2
  return 1
}

# ---------------------------------------------------------------- slot state

load_slot() {
  local k
  for k in $SLOT_KEYS; do eval "$k="; done
  [ -f "$STATE/slots/$1.env" ] && . "$STATE/slots/$1.env"
  return 0
}

save_slot() {
  local k tmp="$STATE/slots/.$1.tmp"
  for k in $SLOT_KEYS; do printf '%s=%q\n' "$k" "${!k-}"; done >"$tmp" && mv "$tmp" "$STATE/slots/$1.env"
}

slot_numbers() { ls "$STATE/slots" 2>/dev/null | sed -n 's/^\([0-9][0-9]*\)\.env$/\1/p' | sort -n; }

slot_of() { # WORKTREE → slot number, or nothing
  local n want
  want=$(printf '%q' "$1")
  for n in $(slot_numbers); do
    if [ "$(sed -n 's/^WORKTREE=//p' "$STATE/slots/$n.env")" = "$want" ]; then echo "$n"; return; fi
  done
}

lock() {
  local i=0
  until mkdir "$STATE/.lock" 2>/dev/null; do
    i=$((i + 1))
    [ $i -gt 300 ] && die "state is locked ($STATE/.lock) — remove it if no preview.sh is running"
    sleep 0.1
  done
  trap 'rmdir "$STATE/.lock" 2>/dev/null' EXIT
}
unlock() { rmdir "$STATE/.lock" 2>/dev/null; trap - EXIT; }

alloc_slot() { # WORKTREE → free slot number
  local n
  if [ "$1" = "$PRIMARY" ]; then echo 0; return 0; fi
  for n in $(seq 1 $SLOT_MAX); do
    [ -e "$STATE/slots/$n.env" ] && continue
    [ -z "$(listener "$(web_port "$n")")" ] || continue
    [ -z "$(listener "$(api_port "$n")")" ] || continue
    [ -z "$(listener "$(health_port "$n")")" ] || continue
    echo "$n"; return 0
  done
  return 1
}

# ---------------------------------------------------------------- worktree

resolve_wt() { # PATH → worktree toplevel (dies if it is not a JustRAG worktree)
  local p=${1:-$PWD} top common
  [ -d "$p" ] || die "no such directory: $p"
  top=$(git -C "$p" rev-parse --show-toplevel 2>/dev/null) || die "$p is not inside a git checkout"
  top=$(cd "$top" && pwd -P)
  common=$(git -C "$top" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)
  common=$(cd "$common" && pwd -P)
  [ "$common" = "$COMMON" ] || die "$top is not a JustRAG worktree (git dir $common)"
  [ -d "$top/go-backend" ] && [ -d "$top/web" ] || die "$top has no go-backend/ or web/"
  echo "$top"
}

env_file() { if [ -f "$1/.env" ]; then echo "$1/.env"; else echo "$PRIMARY/.env"; fi; }

# load_env ENV_FILE — export the repo .env, then the skill's local.env on top
# (machine-specific overrides, e.g. the ports of the local docker stack).
load_env() {
  set -a
  . "$1"
  [ -f "$SCRIPT_DIR/../local.env" ] && . "$SCRIPT_DIR/../local.env"
  set +a
}

branch_of() {
  local b
  b=$(git -C "$1" branch --show-current 2>/dev/null)
  [ -n "$b" ] || b="detached@$(git -C "$1" rev-parse --short HEAD 2>/dev/null)"
  echo "$b"
}

merge_base() {
  git -C "$1" merge-base HEAD origin/development 2>/dev/null ||
    git -C "$1" merge-base HEAD origin/main 2>/dev/null
}

# go-backend files the branch changed vs its merge-base (committed, staged,
# unstaged and untracked), minus tests and docs.
changed_go() {
  local base
  base=$(merge_base "$1")
  {
    [ -n "$base" ] && git -C "$1" diff --name-only "$base" -- go-backend
    git -C "$1" ls-files --others --exclude-standard -- go-backend
  } | sort -u | grep -Ev '(_test\.go|\.md)$|/testdata/'
  return 0
}

# go_stale WORKTREE BINARY — binary missing, or a build input is newer.
go_stale() {
  [ -x "$2" ] || return 0
  [ -n "$(find "$1/go-backend" -type f \( \( -name '*.go' ! -name '*_test.go' \) -o -name go.mod -o -name go.sum \
    -o -name '*.sql' -o -name '*.tiktoken' -o -name openapi.json \) -newer "$2" -print -quit 2>/dev/null)" ]
}

needs_npm() {
  [ -x "$1/node_modules/.bin/vite" ] || [ -x "$1/web/node_modules/.bin/vite" ] || return 0
  [ "$1/package-lock.json" -nt "$1/node_modules/.package-lock.json" ]
}

# ---------------------------------------------------------------- start / stop

build_go() { # COMPONENT → $STATE/bin/<component>-<N>.new
  local out="$STATE/bin/$1-$N.new"
  note "building $1 (slot $N)…"
  if ! (cd "$WT/go-backend" && go build -o "$out" "./cmd/$1"); then
    rm -f "$out"
    note "$1 build failed — the running $1 (if any) keeps the old code"
    return 1
  fi
}

# ---------------------------------------------------------------- launchd
#
# Long-lived processes run as transient launchd jobs, never as children of
# this script. T3 Code records every process in an agent CLI's process tree
# (polling ps every second, following it through reparenting) and SIGKILLs the
# lot when that CLI exits — an idle session is released ~2 min after its turn.
# nohup and setsid do not escape that; a process launchd spawns is never in the
# tree. The jobs are bootstrapped from $STATE/launchd, not ~/Library/LaunchAgents,
# so nothing comes back after a reboot or logout, and they are not restarted
# when they exit. The caller's environment (incl. T3CODE_THREAD_ID, which T3
# uses to show the ports in the thread details) is written into the launcher.

LAUNCHD_DIR="$STATE/launchd"
LAUNCHD_DOMAIN="gui/$(id -u)"
job_label() { echo "de.jlurag.preview.$1"; } # NAME (e.g. 3-server, desktop)

job_bootout() { # NAME — remove the job (sends SIGTERM to a process still running)
  launchctl bootout "$LAUNCHD_DOMAIN/$(job_label "$1")" >/dev/null 2>&1
  rm -f "$LAUNCHD_DIR/$1.plist" "$LAUNCHD_DIR/$1.sh" "$LAUNCHD_DIR/$1.pid"
  return 0
}

# spawn_job NAME DIR LOG CMD [ARGS…] — run CMD in DIR as a launchd job with the
# current environment; stdout+stderr to LOG. Echoes the pid ("" on failure).
spawn_job() {
  local name=$1 dir=$2 log=$3 label i=0 pid=""
  shift 3
  label=$(job_label "$name")
  mkdir -p "$LAUNCHD_DIR"
  job_bootout "$name"
  {
    echo '#!/bin/bash'
    export -p
    printf 'cd %q || exit 1\n' "$dir"
    printf 'echo $$ >%q\n' "$LAUNCHD_DIR/$name.pid"
    printf 'exec' ; printf ' %q' "$@"; printf ' >%q 2>&1 </dev/null\n' "$log"
  } >"$LAUNCHD_DIR/$name.sh"
  chmod 700 "$LAUNCHD_DIR/$name.sh"
  cat >"$LAUNCHD_DIR/$name.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key><array><string>/bin/bash</string><string>$LAUNCHD_DIR/$name.sh</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><false/>
  <key>ProcessType</key><string>Standard</string>
  <key>StandardErrorPath</key><string>$log</string>
</dict>
</plist>
PLIST
  if ! launchctl bootstrap "$LAUNCHD_DOMAIN" "$LAUNCHD_DIR/$name.plist" 2>>"$log"; then
    note "launchctl bootstrap failed for $label — see $log"
    return 0
  fi
  while [ $i -lt 40 ]; do
    pid=$(cat "$LAUNCHD_DIR/$name.pid" 2>/dev/null)
    [ -n "$pid" ] && break
    sleep 0.1; i=$((i + 1))
  done
  echo "$pid"
}

start_go() { # COMPONENT
  local comp=$1 bin="$STATE/bin/$1-$N" log="$STATE/logs/$N-$1.log" pid
  pid=$(
    load_env "$ENV_FILE"
    export ALLOWED_ORIGINS="$ORIGINS"
    # Links in e-mails point at this slot's web app.
    export APP_PUBLIC_URL="http://localhost:$WEB_PORT"
    if [ "$comp" = server ]; then
      export PORT="$API"
      [ "$N" -ne 0 ] && export PPROF_ADDR="127.0.0.1:$((6100 + N))"
    else
      export WORKER_HEALTH_PORT="$HEALTH"
      if [ "$N" -ne 0 ]; then
        export PPROF_ADDR="127.0.0.1:$((6120 + N))"
        [ "$MAINTENANCE" = 1 ] || export WORKER_MAINTENANCE=false
      fi
    fi
    [ -n "$REDIS_OVERRIDE" ] && export REDIS_DB="$REDIS_OVERRIDE"
    spawn_job "$N-$comp" "$WT/go-backend" "$log" "$bin"
  )
  eval "$(echo "$comp" | tr a-z A-Z)_PID=\$pid"
}

vite_bin() {
  if [ -x "$WT/node_modules/.bin/vite" ]; then echo "$WT/node_modules/.bin/vite"; else echo "$WT/web/node_modules/.bin/vite"; fi
}

start_web() {
  local log="$STATE/logs/$N-web.log" vite
  vite=$(vite_bin)
  WEB_PID=$(
    export VITE_API_URL="http://localhost:$WEB_API"
    if [ -n "$WEB_DS" ]; then export DS_LOCAL="$WEB_DS"; else unset DS_LOCAL; fi
    spawn_job "$N-web" "$WT/web" "$log" "$vite" --port "$WEB_PORT" --strictPort
  )
}

stop_slot() { # N — stops every managed process of a loaded slot
  stop_pid "$WORKER_PID" "$STATE/bin/worker-$1" "worker [$1]" "$1-worker"
  stop_pid "$SERVER_PID" "$STATE/bin/server-$1" "server [$1]" "$1-server"
  stop_pid "$WEB_PID" "vite --port $(web_port "$1")" "web [$1]" "$1-web"
}

# ---------------------------------------------------------------- reporting

proc_state() { if pid_matches "${1:-}" "$2"; then echo "up (pid $1)"; else echo "DOWN"; fi; }

print_slot() {
  local n=$1 rdb
  load_slot "$n"
  printf '[%s] %s  %s\n' "$n" "${BRANCH:-?}" "$WORKTREE"
  [ -d "$WORKTREE" ] || printf '    (worktree is gone — run: preview.sh gc)\n'
  printf '    web     http://localhost:%-5s  %-18s api :%s%s\n' "$(web_port "$n")" \
    "$(proc_state "$WEB_PID" "vite --port $(web_port "$n")")" "${WEB_API:-?}" "${WEB_DS:+  DS_LOCAL=$WEB_DS}"
  if [ "$SERVER" = 1 ]; then
    printf '    server  http://localhost:%-5s  %s\n' "$(api_port "$n")" "$(proc_state "$SERVER_PID" "$STATE/bin/server-$n")"
  else
    printf '    server  shared :%s\n' "$SHARED_API_PORT"
  fi
  if [ "$WORKER" = 1 ]; then
    if [ "$n" -eq 0 ]; then rdb="from .env"; else rdb=$n; fi
    printf '    worker  health :%-4s           %-18s REDIS_DB %s%s\n' "$(health_port "$n")" \
      "$(proc_state "$WORKER_PID" "$STATE/bin/worker-$n")" "$rdb" "$([ "$n" -ne 0 ] && [ "$MAINTENANCE" != 1 ] && echo ', maintenance off')"
  else
    printf '    worker  shared (default worker on REDIS_DB 0)\n'
  fi
}

in_preview_range() {
  { [ "$1" -ge 5173 ] && [ "$1" -le $((5173 + SLOT_MAX)) ]; } ||
    { [ "$1" -ge 3000 ] && [ "$1" -le 3020 ]; } ||
    { [ "$1" -ge 3100 ] && [ "$1" -le $((3100 + SLOT_MAX)) ]; } ||
    [ "$1" -eq 8081 ] ||
    { [ "$1" -ge 8180 ] && [ "$1" -le $((8180 + SLOT_MAX)) ]; }
}

print_unmanaged() {
  local managed=" " n pid port comm header=0
  for n in $(slot_numbers); do load_slot "$n"; managed="$managed$WEB_PID $SERVER_PID $WORKER_PID "; done
  lsof -nP -iTCP -sTCP:LISTEN 2>/dev/null | awk 'NR>1 { k = split($9, a, ":"); print $2, a[k], $1 }' | sort -u -k1,2 |
    while read -r pid port comm; do
      case "$port" in '' | *[!0-9]*) continue ;; esac
      in_preview_range "$port" || continue
      case "$comm" in com.docke*) continue ;; esac
      case "$managed" in *" $pid "*) continue ;; esac
      if [ $header = 0 ]; then echo; echo "not managed by preview.sh:"; header=1; fi
      printf '    :%-5s %s\n' "$port" "$(describe_pid "$pid")"
    done
}

check_shared_backend() { # warn when the shared :3000 is missing or rejects this origin
  local origin="http://localhost:$WEB_PORT" pid
  if ! curl -sf -o /dev/null --max-time 3 "http://localhost:$SHARED_API_PORT/version"; then
    note "WARNING: nothing answers on :$SHARED_API_PORT — start the default backend: preview.sh up $PRIMARY"
    return
  fi
  if ! curl -s -o /dev/null -D - --max-time 3 -X OPTIONS -H "Origin: $origin" \
    -H "Access-Control-Request-Method: GET" "http://localhost:$SHARED_API_PORT/version" |
    grep -qi "^access-control-allow-origin: $origin"; then
    pid=$(listener "$SHARED_API_PORT")
    note "WARNING: the backend on :$SHARED_API_PORT ($(describe_pid "$pid")) does not allow origin $origin (CORS)."
    note "  restart it through preview.sh (slot 0 allows every preview port): preview.sh up $PRIMARY --takeover"
  fi
}

# ---------------------------------------------------------------- commands

cmd_up() {
  local path="" SERVER_FLAG="" WORKER_FLAG="" DS_FLAG="" MAINT_FLAG="" fresh=""
  local FORCE_SERVER=${FORCE_SERVER:-0} FORCE_WORKER=${FORCE_WORKER:-0} FORCE_WEB=${FORCE_WEB:-0}
  TAKEOVER=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --server) SERVER_FLAG=on ;;
      --no-server) SERVER_FLAG=off ;;
      --worker) WORKER_FLAG=on ;;
      --no-worker) WORKER_FLAG=off ;;
      --ds) DS_FLAG=sibling ;;
      --ds=*) DS_FLAG=${1#--ds=} ;;
      --no-ds) DS_FLAG=off ;;
      --maintenance) MAINT_FLAG=on ;;
      --no-maintenance) MAINT_FLAG=off ;;
      --takeover) TAKEOVER=1 ;;
      -*) die "unknown flag: $1" ;;
      *) path=$1 ;;
    esac
    shift
  done

  WT=$(resolve_wt "$path") || exit 1
  lock
  N=$(slot_of "$WT")
  if [ -z "$N" ]; then
    N=$(alloc_slot "$WT") || die "all $SLOT_MAX preview slots are taken — run 'preview.sh gc' or 'preview.sh down <worktree>'"
    fresh=1
  fi
  load_slot "$N"
  WORKTREE=$WT
  BRANCH=$(branch_of "$WT")
  save_slot "$N"
  unlock

  WEB_PORT=$(web_port "$N"); API=$(api_port "$N"); HEALTH=$(health_port "$N")
  ENV_FILE=$(env_file "$WT"); ORIGINS=$(origins)
  [ -f "$ENV_FILE" ] || die "no .env found ($ENV_FILE)"

  # --- what this slot runs
  local changed auto_server=0 auto_worker=0
  changed=$(changed_go "$WT")
  if [ "$N" -eq 0 ]; then
    auto_server=1; auto_worker=1
  else
    [ -n "$changed" ] && auto_server=1
    printf '%s\n' "$changed" | grep -Eq "$WORKER_RE" && auto_worker=1
  fi
  # auto only ever adds a component; explicit flags decide both ways
  case "$SERVER_FLAG" in on) SERVER=1 ;; off) SERVER=0; WORKER=0 ;; *) [ $auto_server = 1 ] && SERVER=1 ;; esac
  case "$WORKER_FLAG" in on) WORKER=1 ;; off) WORKER=0 ;; *) [ "$SERVER_FLAG" != off ] && [ $auto_worker = 1 ] && WORKER=1 ;; esac
  # a slot with its own worker needs its own server on the same Redis DB,
  # or its jobs land in the default worker's queues
  [ "${WORKER:-0}" = 1 ] && SERVER=1
  SERVER=${SERVER:-0}; WORKER=${WORKER:-0}
  case "$MAINT_FLAG" in on) MAINTENANCE=1 ;; off) MAINTENANCE=0 ;; esac
  MAINTENANCE=${MAINTENANCE:-0}
  case "$DS_FLAG" in
    off) DS="" ;;
    sibling) DS=$DS_SIBLING ;;
    "") [ -n "$fresh" ] && [ "$N" -eq 0 ] && [ -f "$DS_SIBLING/src/index.ts" ] && DS=$DS_SIBLING ;;
    *) DS=$(cd "$DS_FLAG" 2>/dev/null && pwd -P) || die "--ds: no such directory: $DS_FLAG" ;;
  esac
  [ -z "$DS" ] || [ -f "$DS/src/index.ts" ] || die "--ds: $DS is not a JLU-Design-System checkout"
  REDIS_OVERRIDE=""
  [ "$N" -ne 0 ] && [ "$WORKER" = 1 ] && REDIS_OVERRIDE=$N
  save_slot "$N"

  local rc=0 comp up_comp want force running rebuilt restart_list=""
  # --- Go components: build first, so a broken build leaves the old process up
  for comp in server worker; do
    want=$SERVER; force=$FORCE_SERVER; [ $comp = worker ] && { want=$WORKER; force=$FORCE_WORKER; }
    up_comp=$(echo $comp | tr a-z A-Z)
    eval "running=\${${up_comp}_PID}"
    if [ "$want" != 1 ]; then
      stop_pid "$running" "$STATE/bin/$comp-$N" "$comp [$N]" "$N-$comp"
      continue
    fi
    rebuilt=0
    if [ "$force" = 1 ] || go_stale "$WT" "$STATE/bin/$comp-$N"; then
      if build_go "$comp"; then rebuilt=1; else rc=1; [ -x "$STATE/bin/$comp-$N" ] || continue; fi
    fi
    if [ $rebuilt = 1 ] || ! pid_matches "$running" "$STATE/bin/$comp-$N" ||
      { [ $comp = server ] && [ "$SERVER_REDIS_DB" != "$REDIS_OVERRIDE" ]; }; then
      restart_list="$restart_list $comp"
    fi
  done

  # stop all to-be-restarted Go processes before starting any (worker first)
  case "$restart_list" in *worker*) stop_pid "$WORKER_PID" "$STATE/bin/worker-$N" "worker [$N]" "$N-worker" ;; esac
  case "$restart_list" in *server*) stop_pid "$SERVER_PID" "$STATE/bin/server-$N" "server [$N]" "$N-server" ;; esac
  for comp in server worker; do
    case "$restart_list" in *$comp*) ;; *) continue ;; esac
    [ -f "$STATE/bin/$comp-$N.new" ] && mv -f "$STATE/bin/$comp-$N.new" "$STATE/bin/$comp-$N"
    if [ $comp = server ]; then
      claim_port "$API" "" "server" || { rc=1; continue; }
      start_go server
      SERVER_REDIS_DB=$REDIS_OVERRIDE
      save_slot "$N"
      if wait_up "http://localhost:$API/version" "$SERVER_PID" 90 "server [$N]" "$STATE/logs/$N-server.log"; then
        note "server [$N] (re)started — browser sessions on :$API must log in again"
      else
        rc=1
      fi
    else
      claim_port "$HEALTH" "" "worker health" || { rc=1; continue; }
      start_go worker
      save_slot "$N"
      wait_up "http://localhost:$HEALTH/healthz" "$WORKER_PID" 90 "worker [$N]" "$STATE/logs/$N-worker.log" || rc=1
    fi
  done

  # --- web
  local api_new=$SHARED_API_PORT restart_web=$FORCE_WEB
  [ "$SERVER" = 1 ] && api_new=$API
  if needs_npm "$WT"; then
    stop_pid "$WEB_PID" "vite --port $WEB_PORT" "web [$N]" "$N-web"
    note "installing node_modules (npm ci) in ${WT}…"
    (cd "$WT" && npm ci --no-audit --no-fund >"$STATE/logs/$N-npm.log" 2>&1) ||
      die "npm ci failed — see $STATE/logs/$N-npm.log"
  fi
  pid_matches "$WEB_PID" "vite --port $WEB_PORT" || restart_web=1
  [ "$WEB_API" = "$api_new" ] || restart_web=1
  [ "$WEB_DS" = "$DS" ] || restart_web=1
  if [ "$restart_web" = 1 ]; then
    stop_pid "$WEB_PID" "vite --port $WEB_PORT" "web [$N]" "$N-web"
    if claim_port "$WEB_PORT" "" "web"; then
      WEB_API=$api_new; WEB_DS=$DS
      start_web
      save_slot "$N"
      wait_up "http://localhost:$WEB_PORT/" "$WEB_PID" 60 "web [$N]" "$STATE/logs/$N-web.log" || rc=1
    else
      rc=1
    fi
  fi
  save_slot "$N"

  # --- advisories
  [ "$SERVER" = 1 ] || check_shared_backend
  if printf '%s\n' "$changed" | grep -q '^go-backend/migrations/'; then
    note "this branch adds/changes migrations — the shared dev DB needs them before the backend works:"
    printf '%s\n' "$changed" | grep '^go-backend/migrations/' | sed 's/^/    /' >&2
    note "  apply with: preview.sh migrate $WT   (affects every preview; tell the developer)"
  fi

  echo
  print_slot "$N"
  return $rc
}

cmd_restart() {
  local path="" comps=""
  while [ $# -gt 0 ]; do
    case "$1" in
      server | worker | web) comps="$comps $1" ;;
      all) comps=" server worker web" ;;
      *) path=$1 ;;
    esac
    shift
  done
  local wt n
  wt=$(resolve_wt "$path") || exit 1
  n=$(slot_of "$wt")
  [ -n "$n" ] || die "$wt has no preview slot yet — run: preview.sh up $wt"
  load_slot "$n"
  if [ -z "$comps" ]; then
    [ "$SERVER" = 1 ] && comps="$comps server"
    [ "$WORKER" = 1 ] && comps="$comps worker"
    [ -n "$comps" ] || comps=" web"
  fi
  local flags=""
  case "$comps" in *server*) FORCE_SERVER=1; flags="$flags --server" ;; esac
  case "$comps" in *worker*) FORCE_WORKER=1; flags="$flags --worker" ;; esac
  case "$comps" in *web*) FORCE_WEB=1 ;; esac
  # shellcheck disable=SC2086
  FORCE_SERVER=${FORCE_SERVER:-0} FORCE_WORKER=${FORCE_WORKER:-0} FORCE_WEB=${FORCE_WEB:-0} cmd_up "$wt" $flags
}

# slot_arg ARG → slot number for down/logs: a slot number, a worktree path,
# or the path of a worktree that no longer exists.
slot_arg() {
  local a=${1:-$PWD} n
  case "$a" in '' | *[!0-9]*) ;; *) [ -f "$STATE/slots/$a.env" ] && { echo "$a"; return; } ;; esac
  if [ -d "$a" ]; then a=$(resolve_wt "$a") || exit 1; fi
  n=$(slot_of "$a")
  [ -n "$n" ] || die "no preview slot for $a"
  echo "$n"
}

cmd_down() {
  local n
  n=$(slot_arg "${1:-}") || exit 1
  load_slot "$n"
  stop_slot "$n"
  rm -f "$STATE/slots/$n.env" "$STATE/bin/server-$n" "$STATE/bin/worker-$n" "$STATE/bin/"*"-$n.new" "$STATE/logs/$n-"*.log
  note "slot $n freed ($WORKTREE)"
}

cmd_status() {
  local n any=0
  for n in $(slot_numbers); do
    [ $any = 1 ] && echo
    print_slot "$n"; any=1
  done
  [ $any = 1 ] || echo "no preview slots"
  print_unmanaged
}

cmd_gc() {
  local n freed=0
  for n in $(slot_numbers); do
    load_slot "$n"
    # gone = directory removed (git worktree remove / prune) or no longer a checkout
    if [ ! -d "$WORKTREE" ] || ! git -C "$WORKTREE" rev-parse --git-dir >/dev/null 2>&1; then
      cmd_down "$n"; freed=1
    fi
  done
  [ $freed = 1 ] || note "nothing to collect"
}

cmd_detect() {
  local wt base changed
  wt=$(resolve_wt "${1:-}") || exit 1
  base=$(merge_base "$wt")
  changed=$(changed_go "$wt")
  echo "worktree  $wt ($(branch_of "$wt"))"
  echo "base      ${base:-none (no origin/development or origin/main)}"
  echo "slot      $(slot_of "$wt")"
  if [ "$wt" = "$PRIMARY" ]; then echo "decision  slot 0: own server + worker always"; return; fi
  if [ -z "$changed" ]; then
    echo "decision  web only → shared :$SHARED_API_PORT (no go-backend changes)"
    return
  fi
  echo "go-backend changes:"; printf '%s\n' "$changed" | sed 's/^/    /'
  if printf '%s\n' "$changed" | grep -Eq "$WORKER_RE"; then
    echo "decision  own server + own worker (worker code changed)"
  else
    echo "decision  own server, shared worker (pass --worker if the change runs in the worker)"
  fi
}

cmd_logs() {
  local path="" comp=server n
  while [ $# -gt 0 ]; do
    case "$1" in web | server | worker | npm) comp=$1 ;; *) path=$1 ;; esac
    shift
  done
  n=$(slot_arg "$path") || exit 1
  echo "==> $STATE/logs/$n-$comp.log"
  tail -n 60 "$STATE/logs/$n-$comp.log"
}

cmd_migrate() {
  local wt
  wt=$(resolve_wt "${1:-}") || exit 1
  [ $# -gt 0 ] && shift
  (
    cd "$wt/go-backend" || exit 1
    load_env "$(env_file "$wt")"
    go run ./cmd/migrate "$@"
  )
}

# The desktop host (desktop/ in the repo) is one app with a single-instance
# lock, so it is not part of a slot: it is pointed at one slot's web port.
desktop_dir() { # WORKTREE → the host's source: the worktree's own, else the primary's, else any worktree's
  local d
  for d in "$1" "$PRIMARY" $(git -C "$PRIMARY" worktree list --porcelain | sed -n 's/^worktree //p'); do
    [ -f "$d/desktop/package.json" ] && { echo "$d/desktop"; return 0; }
  done
  return 1
}

stop_desktop() {
  local dir
  [ -f "$STATE/desktop.dir" ] || return 0
  dir=$(cat "$STATE/desktop.dir")
  job_bootout desktop
  pkill -f "$dir/node_modules/electron/dist" 2>/dev/null
  pkill -f "$dir/node_modules/.bin/electron-vite" 2>/dev/null
  rm -f "$STATE/desktop.dir"
}

cmd_desktop() {
  local n dir port log="$STATE/logs/desktop.log"
  if [ "${1:-}" = "--stop" ]; then stop_desktop; note "desktop host closed"; return; fi
  n=$(slot_arg "${1:-}") || exit 1
  load_slot "$n"
  port=$(web_port "$n")
  [ -n "$(listener "$port")" ] || die "slot $n has no web server on :$port — run: preview.sh up $WORKTREE"
  dir=$(desktop_dir "$WORKTREE") || die "no checkout has a desktop/ folder yet"
  stop_desktop
  if [ ! -d "$dir/node_modules" ] || [ "$dir/package-lock.json" -nt "$dir/node_modules/.package-lock.json" ]; then
    note "installing the desktop host's dependencies ($dir)"
    (cd "$dir" && npm ci >"$STATE/logs/desktop-npm.log" 2>&1) || die "npm ci failed, see $STATE/logs/desktop-npm.log"
  fi
  echo "$dir" >"$STATE/desktop.dir"
  (
    load_env "$(env_file "$WORKTREE")"
    export APP_URL="http://localhost:$port"
    spawn_job desktop "$dir" "$log" "$dir/node_modules/.bin/electron-vite" dev >/dev/null
  )
  note "desktop host on http://localhost:$port (slot $n, $BRANCH) — host from $dir, log $log"
}

case "${1:-}" in
  desktop) shift; cmd_desktop "$@" ;;
  up) shift; cmd_up "$@" ;;
  restart) shift; cmd_restart "$@" ;;
  down) shift; cmd_down "$@" ;;
  status | ls) cmd_status ;;
  gc) cmd_gc ;;
  detect) shift; cmd_detect "$@" ;;
  logs) shift; cmd_logs "$@" ;;
  migrate) shift; cmd_migrate "$@" ;;
  -h | --help | help | "") usage ;;
  *) usage >&2; exit 2 ;;
esac
