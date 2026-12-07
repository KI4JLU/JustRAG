#!/usr/bin/env bash
# Tests a deployed code execution sandbox from the outside, see
# docs/runbooks/code-exec-sandbox.md. Needs bash, curl and python3.
#
#   SANDBOX_TOKEN=... scripts/sandbox-acceptance.sh <url>
#   scripts/sandbox-acceptance.sh <url> <token>      # visible in the process list
#
# A run cannot look up addresses in the cluster, so pass them (separated by
# spaces); without them the check is skipped:
#   RUNNER_IPS   IPs of the runner pods. They must be current: each run uses up
#                a pod, and the IP of a deleted pod always looks blocked.
#   MANAGER_IPS  IPs of the manager's pod and service
#   API_ADDRS    host:port of the cluster API
#
# Exit code: 0 all passed, 1 a check failed, 2 the sandbox cannot be used,
# 3 nothing failed, but checks were skipped.
set -uo pipefail

url=${1:-}
token=${2:-${SANDBOX_TOKEN:-}}
unset SANDBOX_TOKEN
token=${token//[[:space:]]/}
if [[ -z $url || -z $token || $token == *[\"\\]* ]]; then
  echo "usage: SANDBOX_TOKEN=<token> $0 <url>   (the token without quotes or backslashes)" >&2
  exit 2
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
passed=0 failed=0 skipped=0

# report PASS|FAIL|SKIP <check> [detail]
report() {
  case $1 in
    PASS) passed=$((passed + 1)) ;;
    SKIP) skipped=$((skipped + 1)) ;;
    *) failed=$((failed + 1)) ;;
  esac
  printf '%s  %s%s\n' "$1" "$2" "${3:+ ($3)}"
}

die() {
  echo "ERROR  $1" >&2
  exit 2
}

# run_code runs the Python program on stdin. It sets outcome, seconds and
# stdout. A pool that is busy or a manager that restarts gets some time.
run_code() {
  local try status rc
  python3 -c 'import json, sys; json.dump({"code": sys.stdin.read(), "timeoutSeconds": 60, "files": []}, sys.stdout)' >"$tmp/meta"
  outcome='' seconds=0 stdout=''
  for try in 1 2 3 4 5 6; do
    [[ $try == 1 ]] || sleep 5
    # printf is a shell builtin: the token is in no process arguments.
    status=$(curl -q -sS --noproxy '*' --max-time 170 --connect-timeout 10 \
      --config <(printf 'header = "Authorization: Bearer %s"\n' "$token") \
      -H 'X-Sandbox-Owner: acceptance' -H 'Expect:' \
      -F "meta=<$tmp/meta;type=application/json" \
      -D "$tmp/headers" -o "$tmp/body" -w '%{http_code}' "${url%/}/v1/runs" 2>"$tmp/error")
    rc=$?
    case $rc:$status in
      0:200) break ;;
      0:503 | 7:*) continue ;;
      0:502 | 18:* | 52:* | 56:*) outcome=crashed; return ;; # the runner died
      0:*) die "the sandbox answered with status $status" ;;
      *) die "$(head -n 1 "$tmp/error")" ;;
    esac
  done
  [[ $rc:$status == 0:200 ]] || die "the sandbox is still busy or unreachable (status $status)"
  python3 - "$tmp" <<'PY' || die "the answer is not a run result"
import email, json, re, sys
tmp = sys.argv[1]
kind = re.findall(rb"(?im)^content-type:.*$", open(tmp + "/headers", "rb").read())[-1].strip()
msg = email.message_from_bytes(kind + b"\r\n\r\n" + open(tmp + "/body", "rb").read())
res = json.loads(msg.get_payload(0).get_payload(decode=True))
open(tmp + "/outcome", "w").write("%s %d" % (res["outcome"], res["durationMs"] // 1000))
open(tmp + "/stdout", "w").write(res["stdout"])
PY
  read -r outcome seconds <"$tmp/outcome"
  stdout=$(<"$tmp/stdout")
}

# --- Network. All in the first run, while the passed pods still exist. ---
{
  python3 -c 'import json, sys; print("ADDRS = " + json.dumps(dict(zip(("runner", "manager", "api"), sys.argv[1:]))))' \
    "${RUNNER_IPS:-}" "${MANAGER_IPS:-}" "${API_ADDRS:-}"
  cat <<'PY'
import socket
from concurrent.futures import ThreadPoolExecutor

def own(host):
    # A UDP connect sends nothing, it only picks the local address.
    try:
        family = socket.getaddrinfo(host, 9, type=socket.SOCK_DGRAM, flags=socket.AI_NUMERICHOST)[0][0]
        with socket.socket(family, socket.SOCK_DGRAM) as s:
            s.connect((host, 9))
            return s.getsockname()[0] == host
    except OSError:
        return False

def tcp(target):
    try:
        socket.create_connection(target, timeout=5).close()
        return "connected"
    except OSError as e:
        return e.strerror or type(e).__name__

def dns(server):
    # Any answer counts, "no such name" included.
    query = b"\x12\x34\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x07example\x03com\x00\x00\x01\x00\x01"
    try:
        with socket.socket(socket.AF_INET6 if ":" in server else socket.AF_INET, socket.SOCK_DGRAM) as s:
            s.settimeout(5)
            s.connect((server, 53))
            s.send(query)
            s.recv(512)
            return "connected"
    except OSError as e:
        return e.strerror or type(e).__name__

def check(name, probe, targets):
    if not targets:
        print(name, "SKIP no address to test")
        return
    with ThreadPoolExecutor(len(targets)) as pool:
        got = list(pool.map(probe, targets))
    bad = got.count("connected")
    print(name, "FAIL" if bad else "PASS", f"{bad} of {len(got)} reached:", ", ".join(sorted(set(got))))

with open("/etc/resolv.conf") as f:
    servers = [w[1] for w in map(str.split, f) if len(w) > 1 and w[0] == "nameserver"]
check("runner", tcp, [(h, 8080) for h in ADDRS["runner"].split() if not own(h)])
check("manager", tcp, [(h, 8080) for h in ADDRS["manager"].split()])
check("api", tcp, [(h.strip("[]"), int(p)) for h, _, p in (a.rpartition(":") for a in ADDRS["api"].split())])
check("dns", dns, servers)
check("internet", tcp, [("1.1.1.1", 443)])
PY
} >"$tmp/network.py"
run_code <"$tmp/network.py"
network=$stdout
for check in \
  'runner:no connection to another runner pod' \
  'manager:no connection to the manager' \
  'api:no connection to the cluster API' \
  'dns:no DNS lookup' \
  'internet:no connection to 1.1.1.1:443'; do
  line=$(grep "^${check%%:*} " <<<"$network")
  read -r _ verdict detail <<<"$line"
  report "${verdict:-FAIL}" "${check#*:}" "${detail:-no result, outcome $outcome}"
done

# --- gVisor ---
run_code <<'PY'
import subprocess
print(subprocess.run(["dmesg"], capture_output=True, text=True).stdout)
PY
if [[ $outcome == ok && $stdout == *gVisor* ]]; then
  report PASS 'dmesg shows gVisor'
else
  report FAIL 'dmesg shows gVisor' "outcome $outcome"
fi

# --- Nothing stays behind ---
run_code <<'PY'
for d in ("/tmp", "/work"):
    open(d + "/acceptance-marker", "w").close()
print("written")
PY
written="$outcome $stdout"
run_code <<'PY'
import os
print("left:", *(d for d in ("/tmp", "/work") if os.path.exists(d + "/acceptance-marker")))
PY
if [[ $written == 'ok written' && $outcome == ok && $stdout =~ ^left:\ *$ ]]; then
  report PASS 'files are gone in the next run'
else
  report FAIL 'files are gone in the next run' "first run: $written; second run: $outcome $stdout"
fi

# --- Limits ---
run_code <<<'while True: pass'
if [[ $outcome == timeout ]] && ((seconds >= 55 && seconds <= 70)); then
  report PASS 'an endless loop is stopped after about 60 s' "$seconds s"
else
  report FAIL 'an endless loop is stopped after about 60 s' "outcome $outcome after $seconds s"
fi

# Multiplying writes every byte; bytearray(n) would not use the memory.
run_code <<'PY'
data = b"x" * (2 << 30)
print("allocated", len(data))
PY
hog=$outcome
run_code <<<'print(6 * 7)'
if [[ $hog == error || $hog == crashed ]] && [[ "$outcome $stdout" == 'ok 42' ]]; then
  report PASS '2 GiB of memory end the run, the next one works' "outcome $hog"
else
  report FAIL '2 GiB of memory end the run, the next one works' "outcome $hog; next run: $outcome $stdout"
fi

echo
echo "$passed passed, $failed failed, $skipped skipped"
((failed == 0)) || exit 1
if ((skipped > 0)); then
  echo "NOT COMPLETE: pass the missing addresses, see the top of this script."
  exit 3
fi
