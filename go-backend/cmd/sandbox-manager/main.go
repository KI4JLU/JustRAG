// Command sandbox-manager keeps a warm pool of sandbox runner pods and proxies
// each run request to a fresh one.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/justrag/go-backend/internal/sandbox/manager"
)

// overhead is what a request may take besides the run itself, once it has a
// pod: 30 s upload, 4 s cleanup, 30 s response and some margin.
const overhead = 75 * time.Second

var pinnedRunnerImage = regexp.MustCompile(`^[^@[:space:]]+@sha256:[0-9a-f]{64}$`)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("sandbox manager stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	// As the app does; secrets often end in a newline.
	token := strings.TrimSpace(os.Getenv("SANDBOX_TOKEN"))
	if len(token) < 32 {
		return errors.New("SANDBOX_TOKEN must have at least 32 characters")
	}
	image := os.Getenv("SANDBOX_RUNNER_IMAGE")
	if !pinnedRunnerImage.MatchString(image) {
		return errors.New("SANDBOX_RUNNER_IMAGE must be pinned by SHA-256 digest")
	}
	runtimeClass, set := os.LookupEnv("SANDBOX_RUNTIME_CLASS")
	if !set {
		runtimeClass = "gvisor"
	}
	if runtimeClass == "" {
		// Kubernetes would run the pods without gVisor.
		return errors.New("SANDBOX_RUNTIME_CLASS must not be empty")
	}
	maxPods, err := envInt("SANDBOX_MAX", 6, 1, 100)
	if err != nil {
		return err
	}
	idle, err := envInt("SANDBOX_IDLE", min(3, maxPods), 1, maxPods)
	if err != nil {
		return err
	}
	// Above 600 a run could outlive its pod, which Kubernetes ends after 1 h.
	maxSeconds, err := envInt("SANDBOX_MAX_SECONDS", 60, 1, 600)
	if err != nil {
		return err
	}
	kube, err := manager.NewKube(manager.KubeConfig{
		Image:        image,
		RuntimeClass: runtimeClass,
		PullSecret:   os.Getenv("SANDBOX_PULL_SECRET"),
		MaxSeconds:   maxSeconds,
	})
	if err != nil {
		return err
	}

	stop, cancelStop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancelStop()
	// The pool outlives the signal: the last requests still need it.
	poolCtx, stopPool := context.WithCancel(context.Background())
	pool := manager.NewPool(kube, manager.PoolConfig{Idle: idle, Max: maxPods})
	poolDone := make(chan struct{})
	go func() {
		defer close(poolDone)
		_ = pool.Run(poolCtx) // ends only with poolCtx
	}()
	defer func() {
		stopPool()
		<-poolDone
	}()

	maxRequest := time.Duration(maxSeconds)*time.Second + overhead
	srv := manager.NewServer(manager.NewHandler(pool, token, maxRequest))
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("sandbox manager listening", "addr", srv.Addr, "image", image, "runtime_class", runtimeClass,
		"idle", idle, "max", maxPods, "max_request", maxRequest.String())

	select {
	case err := <-failed:
		return err
	case <-stop.Done():
	}
	// Runs in progress may finish, as far as the pod's grace period allows.
	// Unused runner pods are left to the next manager, which deletes them.
	slog.Info("sandbox manager shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), maxRequest+30*time.Second)
	defer cancel()
	err = srv.Shutdown(ctx)
	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool.WaitDeleted(ctx)
	return err
}

func envInt(name string, def, low, high int) (int, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < low || n > high {
		return 0, fmt.Errorf("%s must be between %d and %d", name, low, high)
	}
	return n, nil
}
