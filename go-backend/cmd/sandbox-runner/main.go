// Command sandbox-runner executes one Python run inside a sandbox pod.
package main

import (
	"log/slog"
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
	cfg.Token = os.Getenv("SANDBOX_TOKEN")
	hash, set := os.LookupEnv("SANDBOX_TOKEN_SHA256")
	if set && hash == "" {
		// Not the same as unset: that would let everybody in.
		slog.Error("SANDBOX_TOKEN_SHA256 must not be empty")
		os.Exit(1)
	}
	cfg.TokenSHA256 = hash
	if err := cfg.Validate(); err != nil {
		slog.Error("invalid SANDBOX_TOKEN or SANDBOX_TOKEN_SHA256", "error", err)
		os.Exit(1)
	}
	if cfg.Token == "" && cfg.TokenSHA256 == "" {
		slog.Warn("no token is set: anybody who reaches this runner can use it")
	}

	srv := runner.NewServer(cfg)
	slog.Info("sandbox runner listening", "addr", srv.Addr, "max_run", cfg.MaxRun.String(), "reuse", cfg.Reuse)
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("sandbox runner stopped", "error", err)
		os.Exit(1)
	}
}
