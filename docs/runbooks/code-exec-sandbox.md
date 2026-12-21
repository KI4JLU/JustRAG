# Runbook: code execution sandbox

The `code_exec` tool runs Python in a sandbox service in Kubernetes. A manager keeps a few gVisor pods ready, gives each run a fresh one and deletes it afterwards.

```
app server ──HTTP(S) + token──> sandbox-manager ──HTTP──> runner pod (gVisor, no network)
```

Manifests: `k8s/sandbox.yml`, namespace `justrag-sandbox`. Contract for the chat: `docs/api-contracts/code-exec.md`. Local development: `docker-compose.sandbox.yml`, which is **not** for production.

You need: cluster admin rights, root on the nodes, a CNI that enforces NetworkPolicies (Calico and Cilium do, plain Flannel does not; see the note on Cilium), and room for 3 to 6 pods with 1 GiB and 1 CPU each.

**Cilium with `policy-audit-mode: true` enforces nothing:** policies exist and look right, but violations are only logged. This must print `false` or nothing:

```bash
kubectl -n kube-system get cm cilium-config -o yaml | grep policy-audit-mode
```

**Swap must be off on the nodes for sandbox pods.** gVisor runs the sandbox in a cgroup for which the kubelet does not switch swap off, so a run could use more than its 1 GiB. `swapon --show` must print nothing; otherwise run `swapoff -a` and remove the swap line from `/etc/fstab`.

If only some nodes enforce policies (`CiliumNodeConfig`), sandbox pods may run only on those: use `scheduling` in the RuntimeClass.

## Set up

### 1. Install gVisor on the nodes

On every node that should run sandbox pods:

```bash
(
  set -e
  VERSION=20261207.4    # https://github.com/google/gvisor/releases
  FILE=gvisor-$(uname -m).tar.zstd
  URL=https://github.com/google/gvisor/releases/download/release-$VERSION
  cd "$(mktemp -d)"
  wget "$URL/$FILE" "$URL/SHA512SUMS"
  grep -F "$FILE" SHA512SUMS | sha512sum -c -
  sudo tar --zstd -xf "$FILE" -C /usr/local/bin
)
```

The directory `gvisor-bin/` from the archive must stay next to `runsc`. Continue only if the checksum is `OK`. Add the handler to `/etc/containerd/config.toml`:

```toml
# containerd 1.x (config version 2)
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"

# containerd 2.x (config version 3)
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"
```

Then `sudo systemctl restart containerd`; running containers continue. k3s and RKE2 generate this file, so do not edit it: put the block into a file of its own. Recent k3s imports `/var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d/*.toml`; check the `imports` line of the generated `config.toml`. Without such a line use `config.toml.tmpl` (or `config-v3.toml.tmpl`). Then restart k3s or RKE2 instead of containerd.

If the kubelet uses the systemd cgroup driver (k3s with cgroup v2 does), tell runsc as well. Add `[...runtimes.runsc.options]` with `TypeUrl = "io.containerd.runsc.v1.options"` and `ConfigPath = "/etc/containerd/runsc.toml"` to the handler, and write that file:

```toml
[runsc_config]
  systemd-cgroup = "true"
```

If only some nodes have runsc, label them (`kubectl label node <node> sandbox.gvisor.dev/runtime=runsc`) and uncomment `scheduling` in the RuntimeClass.

### 2. Create the namespace and the token

```bash
kubectl create namespace justrag-sandbox
openssl rand -hex 32 | kubectl -n justrag-sandbox create secret generic sandbox-token --from-file=token=/dev/stdin
```

The token needs at least 32 characters. Private registry: also create `ghcr-secret` in this namespace (see `k8s/secrets.yml`) and uncomment the two places in `k8s/sandbox.yml`.

### 3. Pin the images

Manager (app image) and runner must come from the same release candidate. Get both digests and put them into `k8s/sandbox.yml` in place of `sha256:REPLACE_ME`:

```bash
for image in justrag justrag-sandbox; do
  docker buildx imagetools inspect ghcr.io/ki4jlu/$image:vYY.M.N-rc.K --format '{{.Name}} {{.Manifest.Digest}}'
done
```

Use an RC tag: images of plain branch builds are deleted from the registry after 20 newer ones. The sandbox image has no `:stable` or `:vYY.M.N` tag.

The Kubernetes manager validates the runner image reference at startup and requires a SHA-256 digest with 64 lowercase hex characters.

### 4. Apply

```bash
kubectl apply -f k8s/sandbox.yml
kubectl -n justrag-sandbox get pods -w    # the manager and 3 sandbox-runner pods become ready
```

kubectl warns once that the namespace was not created by `apply`; that is harmless.

### 5. Limit the manager's network (optional, recommended)

`k8s/sandbox.yml` contains a commented policy that lets the manager reach only the runner pods and the API server. Most CNIs compare the API server's real address, not its service address:

```bash
kubectl -n default get endpointslices -l kubernetes.io/service-name=kubernetes \
  -o jsonpath='{range .items[*]}{.endpoints[*].addresses[*]}{" port "}{.ports[*].port}{"\n"}{end}'
```

Put every address into an `ipBlock` and check the port. On Cilium an `ipBlock` does not match the API server; use a `CiliumNetworkPolicy` with `toEntities: [kube-apiserver]` there. If `KUBERNETES_SERVICE_HOST` in the manager pod is a name instead of an IP (some managed clusters), also allow DNS. Then restart the manager and check that new runner pods appear; `sandbox.pool.kube_failed` in its log means the address is wrong.

Nothing limits who may connect to the manager: every pod in the cluster can read its `/metrics`. An ingress policy that admits only your gateway or the app server closes that.

### 6. Make it reachable for the app server

**Server inside the cluster:** `SANDBOX_URL=http://sandbox-manager.justrag-sandbox.svc:8080`

**Server outside the cluster:** add a TLS ingress that only the server's address may use and that exposes only `/v1/runs`, because `/metrics` has no login. Example for ingress-nginx; other controllers need the same limits:

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: sandbox-manager
  namespace: justrag-sandbox
  annotations:
    nginx.ingress.kubernetes.io/whitelist-source-range: "<server ip>/32"
    nginx.ingress.kubernetes.io/proxy-body-size: "60m"
    nginx.ingress.kubernetes.io/proxy-read-timeout: "160"
spec:
  ingressClassName: nginx
  tls:
    - hosts: ["sandbox.example.org"]
      secretName: sandbox-tls
  rules:
    - host: sandbox.example.org
      http:
        paths:
          - path: /v1/runs
            pathType: Exact
            backend:
              service:
                name: sandbox-manager
                port:
                  number: 8080
```

The address filter only works if the controller sees the real client address (`externalTrafficPolicy: Local`, or a trusted proxy header). Test it from another machine: the answer must be 403. Then `SANDBOX_URL=https://sandbox.example.org`. The server connects directly and ignores `HTTP(S)_PROXY`.

A gateway with a path prefix works too: route `POST /sandbox/v1/runs` to `/v1/runs` with a timeout of 160 s and set `SANDBOX_URL=https://<host>/sandbox`. Check it with a POST without a token: the answer must be 401.

### 7. Run the acceptance script

From a machine with kubectl that reaches the manager, for example through a port-forward in a second terminal (`kubectl -n justrag-sandbox port-forward svc/sandbox-manager 8080`):

```bash
ns() { kubectl -n justrag-sandbox "$@"; }
export SANDBOX_TOKEN=$(ns get secret sandbox-token -o jsonpath='{.data.token}' | base64 -d)
RUNNER_IPS=$(ns get pods -l app=sandbox-runner -o wide --no-headers | awk '$2 == "1/1" && $3 == "Running" {print $6}') \
MANAGER_IPS="$(ns get pods -l app=sandbox-manager -o jsonpath='{.items[*].status.podIP}') $(ns get svc sandbox-manager -o jsonpath='{.spec.clusterIP}')" \
API_ADDRS="$(kubectl -n default get svc kubernetes -o jsonpath='{.spec.clusterIP}'):443" \
  scripts/sandbox-acceptance.sh http://127.0.0.1:8080
unset SANDBOX_TOKEN
```

It takes about two minutes. **Continue only if every line says PASS** (exit code 0). `SKIP` means not tested. For a second try, wait until 3 runner pods are ready (`ns get pods`), then run the whole block again: the runner addresses change with every run, and a pod that is not ready refuses connections, which looks blocked.

A blocked connection looks the same as a wrong address. To prove that the network checks can fail in your cluster, run `ns delete networkpolicy sandbox-runner`, wait for 3 ready runner pods, run the block again (the checks for the runner pod, the manager, the cluster API and DNS must FAIL), then `kubectl apply -f k8s/sandbox.yml`. If the manager has policies of its own, delete those for this test too, or its check stays on `PASS`. With Flux or Argo, pause the sync first. Do this before step 8.

On the first run in a cluster, also note how long a pod takes to start and how long the first `import matplotlib` takes; the import counts towards the 60 s of a run:

```bash
POD=$(ns get pods -l app=sandbox-runner -o jsonpath='{.items[0].metadata.name}')
ns get pod "$POD" -o jsonpath='{.metadata.creationTimestamp}{" ready "}{.status.conditions[?(@.type=="Ready")].lastTransitionTime}{"\n"}'
ns exec "$POD" -- env MPLCONFIGDIR=/tmp MPLBACKEND=Agg python3 -c 'import time; t = time.time(); import matplotlib.pyplot; print(time.time() - t)'
ns delete pod "$POD"    # no longer fresh
```

Finally check that the used pods are gone: `ns get pods` shows the manager and 3 fresh runner pods.

### 8. Switch it on

Set `SANDBOX_URL` and `SANDBOX_TOKEN` in the app server's environment (compose: the `env_file` of `go-server`) and recreate the server. Workers do not need them. Then switch on "Code execution (code_exec)" in the admin Agent panel (`chat_code_exec_enabled`). Only a chat that supports the tool uses it: today a topic chat in agent mode with an attached document (`chat_topic_agent_enabled`, global or per topic) or without one (`chat_topic_agent_questions_enabled`); other topic chats do not.

**Never set these on the app server:** `OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT`, and `ADK_TELEMETRY_SCHEMA_VERSION_OPT_IN` with `1` or `otel_semconv_1_36` (ADK's legacy telemetry schema). The agent runs on ADK, and they can export prompts, tool arguments and results, that is the content of the attached statements, to the telemetry backend. Both are unset by default.

## Operate

### Update

Replace **both** digests in one `kubectl apply`. An older runner ignores the per-pod token without an error, and then only the NetworkPolicy keeps other pods out. The old manager first finishes its runs (up to 3 minutes); until the new one is ready, calls fail with "not available". Run the acceptance script again after updates of the sandbox, the CNI or gVisor.

### Rotate the token

```bash
kubectl -n justrag-sandbox delete secret sandbox-token
openssl rand -hex 32 | kubectl -n justrag-sandbox create secret generic sandbox-token --from-file=token=/dev/stdin
kubectl -n justrag-sandbox rollout restart deployment/sandbox-manager
```

Then set the new `SANDBOX_TOKEN` on the app server and recreate it. In between, calls fail with "not available". The tokens between manager and runner pods need no rotation: each pod has its own.

### `busy`

A run waits up to 15 s for a pod, then the model is told that the sandbox is busy. Possible reasons:

- **All pods are in use.** See sizing.
- **The same user already has a run.** One per user at a time; more pods do not help.
- **Pods do not start.** `kubectl -n justrag-sandbox get pods` and `get events`: runsc missing on the node, image not pullable, no free CPU or memory, quota reached. After failed starts the manager waits up to 2 minutes before the next try.
- **The manager just started.** It first deletes all old runner pods.

A 502 or 503 from an ingress itself reads as "not available", not as busy.

### When something fails

- **A node with runner pods:** calls that get one of its pods fail with "not available" (`sandbox.request.runner_failed` with class `dial` or `timeout`, result `unreachable`). A run in progress on that node reads as crashed after about 20 s (class `lost`). Once Kubernetes marks the pods as not ready, they are no longer used; the manager replaces them 2 minutes later. Until then calls may be `busy`.
- **The API server:** pods that are ready still serve one run each. Then calls are `busy`, because no new pods can be created. The log shows `sandbox.pool.kube_failed`. It recovers by itself.
- **The manager:** calls fail with "not available"; a run in progress is lost and may read as crashed. If its node died, Kubernetes starts a new manager after about 5 minutes.
- **A second manager in the namespace:** the two delete each other's unused and used pods, so runs crash or are `busy`. The log shows `sandbox.pool.unknown_pod`, at most once a minute. Check that the deployment has one replica, that no other deployment runs the manager here, and that no old manager is still running on a node that lost contact. A pod somebody created by hand with the label `app=sandbox-runner` gives the same warning.

### Out of memory

Each process of the code may use 900 MiB of address space (`MaxMemory` in `internal/sandbox/runner`). Past that Python raises `MemoryError`, and the run ends as a normal `error`. Address space is more than used memory: importing pandas, scipy and matplotlib takes about 400 MiB of it.

Several processes together can still exceed the pod's 1 GiB. Then the kernel kills the whole gVisor sandbox without closing its connections. The manager notices through TCP keep-alive after about 20 s: class `lost`, result `crashed`.

### Size the pool

| Setting on the manager | Default | Meaning |
|---|---|---|
| `SANDBOX_IDLE` | 3 | unused pods kept ready: how many runs can start at the same moment |
| `SANDBOX_MAX` | 6 | pods in total, including those being deleted: how many runs at once |

Each pod reserves 1 GiB and 1 CPU, also while idle. When raising `SANDBOX_MAX`, set the ResourceQuota to `SANDBOX_MAX` + 2. Leave `SANDBOX_MAX_SECONDS` at 60: the app never asks for more.

Metrics: the manager's `/metrics` has `sandbox_wait_seconds`, `sandbox_runs_total{result}` (`crashed` = the runner died during a run, `unreachable` = the pod could not be reached, did not answer in time or refused its token) and `sandbox_pods{state}`; the app has `rag_code_exec_runs_total{outcome}` and `rag_code_exec_seconds`. Raise `SANDBOX_IDLE` if runs often wait, `SANDBOX_MAX` if `busy` grows while all pods are busy.

### Switch off

Set `chat_code_exec_enabled` to false in the admin Agent panel. It takes effect with the next call, without a restart; runs in progress finish.

To remove the sandbox as well, unset `SANDBOX_URL` and `SANDBOX_TOKEN` on the app server, then delete the manager before its pods (it would replace them):

```bash
kubectl -n justrag-sandbox delete deployment sandbox-manager --cascade=foreground
kubectl -n justrag-sandbox delete pods -l app=sandbox-runner
kubectl delete namespace justrag-sandbox
kubectl delete runtimeclass gvisor    # only if nothing else uses it
```

Scaling the manager to 0 is not enough: its runner pods stay for up to an hour.

## Security notes

- The gVisor pod and the NetworkPolicy are the boundary, not the Python process. Runner pods hold no secrets and no service account token.
- The manager signs in to each runner pod with a token of its own; the pod only knows its SHA-256. So code in one pod cannot claim another, even without a working NetworkPolicy.
- Manager to runner is plain HTTP inside the cluster: code and files are readable for whoever can capture pod traffic. Use the CNI's encryption if that matters.
- The manager may create pods in its namespace. The `restricted` pod security level there rules out privileged ones.
- Code, file contents and file names are never logged.
