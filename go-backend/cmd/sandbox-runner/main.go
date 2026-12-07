// Command sandbox-runner executes one Python run inside a sandbox pod.
package main

import (
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/justrag/go-backend/internal/sandbox/runner"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	cfg := runner.DefaultConfig()
	if v := os.Getenv("SANDBOX_MAX_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 3600 {
			slog.Error("SANDBOX_MAX_SECONDS must be between 1 and 3600")
			os.Exit(1)
		}
		cfg.MaxRun = time.Duration(n) * time.Second
	}
	if v := os.Getenv("SANDBOX_REUSE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			slog.Error("SANDBOX_REUSE must be true or false")
			os.Exit(1)
		}
		cfg.Reuse = b
	}

	// Both deadlines cover the whole request, including the run: net/http
	// cancels a running handler when ReadTimeout passes, so it cannot be short.
	whole := cfg.MaxRun + 30*time.Second
	srv := &http.Server{
		Addr:              ":8080",
		Handler:           runner.NewHandler(cfg),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       whole,
		WriteTimeout:      whole,
	}
	slog.Info("sandbox runner listening", "addr", srv.Addr, "max_run", cfg.MaxRun.String(), "reuse", cfg.Reuse)
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("sandbox runner stopped", "error", err)
		os.Exit(1)
	}
}
