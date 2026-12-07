package manager

import (
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type apiServer struct {
	status int
	answer string
	// The last request.
	method, uri, auth, body string
}

func (a *apiServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	a.method, a.uri, a.auth, a.body = r.Method, r.RequestURI, r.Header.Get("Authorization"), string(b)
	w.WriteHeader(a.status)
	_, _ = io.WriteString(w, a.answer)
}

func testKube(t *testing.T, api *apiServer, change func(*KubeConfig)) (k Kube, dir string) {
	t.Helper()
	srv := httptest.NewTLSServer(api)
	t.Cleanup(srv.Close)
	dir = t.TempDir()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	for name, data := range map[string]string{"token": "tok-1\n", "namespace": "box", "ca.crt": string(ca)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := KubeConfig{
		Image: "runner@sha256:abc", RuntimeClass: "gvisor", MaxSeconds: 60,
		APIServer: srv.URL, AccountDir: dir,
	}
	if change != nil {
		change(&cfg)
	}
	k, err := NewKube(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return k, dir
}

const createdPod = `{"metadata":{"name":"sandbox-runner-x","creationTimestamp":"2026-12-07T10:00:00Z"},"status":{"phase":"Pending"}}`

func TestPodSpec(t *testing.T) {
	api := &apiServer{status: http.StatusCreated, answer: createdPod}
	k, _ := testKube(t, api, nil)
	pod, err := k.Create(t.Context(), "the-hash")
	if err != nil {
		t.Fatal(err)
	}
	want := Pod{Name: "sandbox-runner-x", Phase: "Pending", Created: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	if pod != want {
		t.Errorf("pod = %+v, want %+v", pod, want)
	}
	if api.method != http.MethodPost || !strings.HasPrefix(api.uri, "/api/v1/namespaces/box/pods?") {
		t.Errorf("request = %s %s", api.method, api.uri)
	}
	if api.auth != "Bearer tok-1" {
		t.Errorf("Authorization = %q", api.auth)
	}
	// Compared as a whole: a field added by accident (command,
	// shareProcessNamespace, another env value) can weaken the sandbox.
	const spec = `{
	  "apiVersion": "v1", "kind": "Pod",
	  "metadata": {"generateName": "sandbox-runner-", "labels": {"app": "sandbox-runner"}},
	  "spec": {
	    "runtimeClassName": "gvisor",
	    "automountServiceAccountToken": false,
	    "enableServiceLinks": false,
	    "restartPolicy": "Never",
	    "activeDeadlineSeconds": 3600,
	    "securityContext": {"runAsNonRoot": true, "seccompProfile": {"type": "RuntimeDefault"}},
	    "containers": [{
	      "name": "runner",
	      "image": "runner@sha256:abc",
	      "imagePullPolicy": "IfNotPresent",
	      "ports": [{"containerPort": 8080}],
	      "env": [
	        {"name": "SANDBOX_MAX_SECONDS", "value": "60"},
	        {"name": "SANDBOX_TOKEN_SHA256", "value": "the-hash"}
	      ],
	      "readinessProbe": {"httpGet": {"path": "/healthz", "port": 8080}, "periodSeconds": 1},
	      "resources": {"requests": {"memory": "1Gi"}, "limits": {"memory": "1Gi", "cpu": "1"}},
	      "securityContext": {
	        "readOnlyRootFilesystem": true,
	        "allowPrivilegeEscalation": false,
	        "capabilities": {"drop": ["ALL"]}
	      },
	      "volumeMounts": [{"name": "work", "mountPath": "/work"}, {"name": "tmp", "mountPath": "/tmp"}]
	    }],
	    "volumes": [
	      {"name": "work", "emptyDir": {"sizeLimit": "512Mi"}},
	      {"name": "tmp", "emptyDir": {"sizeLimit": "128Mi"}}
	    ]
	  }
	}`
	var gotJSON, wantJSON any
	if err := json.Unmarshal([]byte(api.body), &gotJSON); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(spec), &wantJSON); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Errorf("pod spec = %s\nwant %s", api.body, spec)
	}
}

func TestPullSecret(t *testing.T) {
	api := &apiServer{status: http.StatusCreated, answer: createdPod}
	k, _ := testKube(t, api, func(c *KubeConfig) { c.PullSecret = "ghcr" })
	if _, err := k.Create(t.Context(), "the-hash"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(api.body, `"imagePullSecrets":[{"name":"ghcr"}]`) {
		t.Errorf("no pull secret in %s", api.body)
	}
}

func TestList(t *testing.T) {
	api := &apiServer{status: http.StatusOK, answer: `{"kind":"PodList","items":[
	  {"metadata":{"name":"ready"},"status":{"phase":"Running","podIP":"10.1.1.1","conditions":[{"type":"Ready","status":"True"}]}},
	  {"metadata":{"name":"starting"},"status":{"phase":"Running","podIP":"10.1.1.2","conditions":[{"type":"Ready","status":"False"}]}},
	  {"metadata":{"name":"failed"},"status":{"phase":"Failed","podIP":"10.1.1.3","containerStatuses":[
	   {"state":{"terminated":{"exitCode":127,"reason":"Error","message":"written by the code"}}}]}},
	  {"metadata":{"name":"evicted"},"status":{"phase":"Failed","reason":"Evicted"}},
	  {"metadata":{"name":"done"},"status":{"phase":"Succeeded"}},
	  {"metadata":{"name":"going","deletionTimestamp":"2026-12-07T10:00:00Z"},
	   "status":{"phase":"Running","podIP":"10.1.1.4","conditions":[{"type":"Ready","status":"True"}]}}]}`}
	k, dir := testKube(t, api, nil)
	// Kubernetes rotates the token while the manager runs.
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("tok-2"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := k.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []Pod{
		{Name: "ready", IP: "10.1.1.1", Ready: true, Phase: "Running"},
		{Name: "starting", IP: "10.1.1.2", Phase: "Running"},
		{Name: "failed", IP: "10.1.1.3", Failed: true, Phase: "Failed", Reason: "Error (exit code 127)"},
		{Name: "evicted", Failed: true, Phase: "Failed", Reason: "Evicted"},
		{Name: "done", Failed: true, Phase: "Succeeded"},
		{Name: "going", IP: "10.1.1.4", Failed: true, Phase: "Running", Reason: "Deleted"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pods = %+v\nwant %+v", got, want)
	}
	if !strings.Contains(api.uri, "labelSelector=app%3Dsandbox-runner") {
		t.Errorf("no label selector in %s", api.uri)
	}
	if api.auth != "Bearer tok-2" {
		t.Errorf("Authorization = %q, want the rotated token", api.auth)
	}
}

// An answer that is not a pod list must not look like an empty cluster.
func TestListErrors(t *testing.T) {
	for name, api := range map[string]*apiServer{
		"forbidden":   {status: http.StatusForbidden, answer: `{"kind":"Status","message":"no access"}`},
		"unavailable": {status: http.StatusServiceUnavailable},
		"not json":    {status: http.StatusOK, answer: `<html>`},
		"not a list":  {status: http.StatusOK, answer: `{}`},
		"cut":         {status: http.StatusOK, answer: `{"kind":"PodList","items":[`},
	} {
		t.Run(name, func(t *testing.T) {
			k, _ := testKube(t, api, nil)
			if pods, err := k.List(t.Context()); err == nil {
				t.Fatalf("List = %v, want an error", pods)
			}
		})
	}
}

func TestDelete(t *testing.T) {
	for status, ok := range map[int]bool{
		http.StatusOK: true, http.StatusAccepted: true, http.StatusNotFound: true,
		http.StatusForbidden: false, http.StatusInternalServerError: false,
	} {
		api := &apiServer{status: status, answer: `{}`}
		k, _ := testKube(t, api, nil)
		if err := k.Delete(t.Context(), "pod-1"); (err == nil) != ok {
			t.Errorf("status %d: err = %v", status, err)
		}
		if api.method != http.MethodDelete || !strings.HasPrefix(api.uri, "/api/v1/namespaces/box/pods/pod-1?") ||
			!strings.Contains(api.uri, "gracePeriodSeconds=0") {
			t.Errorf("request = %s %s", api.method, api.uri)
		}
	}
}
