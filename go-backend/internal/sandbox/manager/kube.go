// Package manager runs the code execution sandbox in Kubernetes: it keeps a
// warm pool of gVisor runner pods, proxies one request to one pod and deletes
// that pod afterwards. A pod never serves two users.
//
// Only one manager may run per namespace (one replica, strategy Recreate): it
// deletes every runner pod it did not create itself. Its role may only create,
// get, list and delete pods there, so it polls instead of watching.
package manager

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	runnerLabel = "sandbox-runner"
	runnerPort  = 8080
	// podLifetime is Kubernetes' own limit for a pod, in case the manager is
	// gone. It must exceed the pool's MaxIdleAge plus one request.
	podLifetime = time.Hour
	// maxAPIAnswer bounds an API answer; a longer one fails to parse.
	maxAPIAnswer = 16 << 20
)

// Pod is a runner pod.
type Pod struct {
	Name, IP string
	Ready    bool
	Failed   bool      // ended or being deleted: never usable again
	Created  time.Time // by the cluster's clock
	// Token opens the runner. Only a pod returned by Acquire has it.
	Token string
	// Phase and Reason are for the log.
	Phase, Reason string
}

// Kube manages the runner pods of one namespace.
type Kube interface {
	List(ctx context.Context) ([]Pod, error)
	// Create starts a runner that accepts only the token with this hash.
	Create(ctx context.Context, tokenSHA256 string) (Pod, error)
	// Delete asks for the deletion; a pod that does not exist is no error.
	Delete(ctx context.Context, name string) error
}

// KubeConfig describes the runner pods and how to reach the API server.
type KubeConfig struct {
	Image        string
	RuntimeClass string
	PullSecret   string // optional
	MaxSeconds   int    // the runner's time limit for a run

	APIServer  string // default: the cluster the manager runs in
	AccountDir string // default: the mounted service account
}

type kubeClient struct {
	http      *http.Client
	podsURL   string
	tokenFile string
	cfg       KubeConfig
}

// NewKube returns a client that uses the pod's service account.
func NewKube(cfg KubeConfig) (Kube, error) {
	dir := cmp.Or(cfg.AccountDir, "/var/run/secrets/kubernetes.io/serviceaccount")
	server := cfg.APIServer
	if server == "" {
		host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
		if host == "" || port == "" {
			return nil, errors.New("not running in a Kubernetes cluster")
		}
		server = "https://" + net.JoinHostPort(host, port)
	}
	namespace, err := os.ReadFile(filepath.Join(dir, "namespace"))
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("no certificate in the service account's ca.crt")
	}
	return &kubeClient{
		http: &http.Client{
			Timeout:   10 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}, // no proxy
		},
		podsURL:   server + "/api/v1/namespaces/" + url.PathEscape(strings.TrimSpace(string(namespace))) + "/pods",
		tokenFile: filepath.Join(dir, "token"),
		cfg:       cfg,
	}, nil
}

// podManifest describes a runner pod. It sets no command and no
// shareProcessNamespace: the runner must be PID 1 to kill what a run leaves
// behind. The pod must hold no secrets, so it only gets the hash of its token.
func podManifest(cfg KubeConfig, tokenSHA256 string) any {
	type obj = map[string]any
	type list = []any
	spec := obj{
		"runtimeClassName":             cfg.RuntimeClass,
		"automountServiceAccountToken": false,
		"enableServiceLinks":           false,
		"restartPolicy":                "Never",
		"activeDeadlineSeconds":        int(podLifetime / time.Second),
		"securityContext": obj{
			"runAsNonRoot":   true,
			"seccompProfile": obj{"type": "RuntimeDefault"},
		},
		"containers": list{obj{
			"name":            "runner",
			"image":           cfg.Image,
			"imagePullPolicy": "IfNotPresent",
			"ports":           list{obj{"containerPort": runnerPort}},
			"env": list{
				obj{"name": "SANDBOX_MAX_SECONDS", "value": strconv.Itoa(cfg.MaxSeconds)},
				obj{"name": "SANDBOX_TOKEN_SHA256", "value": tokenSHA256},
			},
			"readinessProbe": obj{
				"httpGet":       obj{"path": "/healthz", "port": runnerPort},
				"periodSeconds": 1,
			},
			"resources": obj{
				"requests": obj{"memory": "1Gi"},
				"limits":   obj{"memory": "1Gi", "cpu": "1"},
			},
			"securityContext": obj{
				"readOnlyRootFilesystem":   true,
				"allowPrivilegeEscalation": false,
				"capabilities":             obj{"drop": list{"ALL"}},
			},
			"volumeMounts": list{
				obj{"name": "work", "mountPath": "/work"},
				obj{"name": "tmp", "mountPath": "/tmp"},
			},
		}},
		"volumes": list{
			obj{"name": "work", "emptyDir": obj{"sizeLimit": "512Mi"}},
			obj{"name": "tmp", "emptyDir": obj{"sizeLimit": "128Mi"}},
		},
	}
	if cfg.PullSecret != "" {
		spec["imagePullSecrets"] = list{obj{"name": cfg.PullSecret}}
	}
	return obj{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata": obj{
			"generateName": runnerLabel + "-",
			"labels":       obj{"app": runnerLabel},
		},
		"spec": spec,
	}
}

// apiPod is the part of a Kubernetes pod the manager reads.
type apiPod struct {
	Metadata struct {
		Name              string     `json:"name"`
		CreationTimestamp time.Time  `json:"creationTimestamp"`
		DeletionTimestamp *time.Time `json:"deletionTimestamp"`
	} `json:"metadata"`
	Status struct {
		Phase      string `json:"phase"`
		Reason     string `json:"reason"`
		PodIP      string `json:"podIP"`
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
		// Not the termination message: the code in the pod can write it.
		ContainerStatuses []struct {
			State struct {
				Terminated *struct {
					Reason   string `json:"reason"`
					ExitCode int    `json:"exitCode"`
				} `json:"terminated"`
			} `json:"state"`
		} `json:"containerStatuses"`
	} `json:"status"`
}

func (a apiPod) pod() Pod {
	p := Pod{
		Name:    a.Metadata.Name,
		IP:      a.Status.PodIP,
		Created: a.Metadata.CreationTimestamp,
		Phase:   a.Status.Phase,
		Reason:  a.Status.Reason,
		Failed:  a.Status.Phase == "Failed" || a.Status.Phase == "Succeeded" || a.Metadata.DeletionTimestamp != nil,
	}
	for _, c := range a.Status.ContainerStatuses {
		if t := c.State.Terminated; t != nil && p.Reason == "" {
			p.Reason = fmt.Sprintf("%s (exit code %d)", t.Reason, t.ExitCode)
		}
	}
	if a.Metadata.DeletionTimestamp != nil {
		p.Reason = cmp.Or(p.Reason, "Deleted")
	}
	for _, c := range a.Status.Conditions {
		if c.Type == "Ready" && c.Status == "True" {
			p.Ready = !p.Failed && p.IP != ""
		}
	}
	return p
}

func (k *kubeClient) List(ctx context.Context) ([]Pod, error) {
	var answer struct {
		Kind  string   `json:"kind"`
		Items []apiPod `json:"items"`
	}
	// No resourceVersion: the list must not come from a stale cache.
	if _, err := k.call(ctx, http.MethodGet, "", url.Values{"labelSelector": {"app=" + runnerLabel}}, nil, &answer); err != nil {
		return nil, err
	}
	if answer.Kind != "PodList" {
		return nil, errors.New("list pods: the answer is not a pod list")
	}
	pods := make([]Pod, len(answer.Items))
	for i, item := range answer.Items {
		pods[i] = item.pod()
	}
	return pods, nil
}

func (k *kubeClient) Create(ctx context.Context, tokenSHA256 string) (Pod, error) {
	manifest, err := json.Marshal(podManifest(k.cfg, tokenSHA256))
	if err != nil {
		return Pod{}, err
	}
	var answer apiPod
	// The server gives up before the client does, so a failed call does not
	// create a pod later on.
	if _, err := k.call(ctx, http.MethodPost, "", url.Values{"timeout": {"8s"}}, manifest, &answer); err != nil {
		return Pod{}, err
	}
	if answer.Metadata.Name == "" {
		return Pod{}, errors.New("create pod: the answer has no name")
	}
	return answer.pod(), nil
}

func (k *kubeClient) Delete(ctx context.Context, name string) error {
	// Grace period 0: there is nothing to save in a used pod.
	status, err := k.call(ctx, http.MethodDelete, "/"+url.PathEscape(name), url.Values{"gracePeriodSeconds": {"0"}}, nil, nil)
	if status == http.StatusNotFound {
		return nil
	}
	return err
}

// call sends one request and decodes a successful answer into out, if set.
func (k *kubeClient) call(ctx context.Context, method, path string, query url.Values, body []byte, out any) (status int, err error) {
	// Kubernetes rotates the token.
	token, err := os.ReadFile(k.tokenFile)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, method, k.podsURL+path+"?"+query.Encode(), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := k.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIAnswer))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var reason struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &reason) // the status says enough
		return resp.StatusCode, fmt.Errorf("%s pods: status %d: %.300s", method, resp.StatusCode, reason.Message)
	}
	if out == nil {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, json.Unmarshal(data, out)
}
