// Command sandbox-runner executes one Python run inside a sandbox pod.
package main

import (
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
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
	if err := readTokens(&cfg); err != nil {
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

// readTokens reads the token settings without surrounding whitespace: secrets
// often end in a newline. A blank value is an error, because without a token
// the runner lets everybody in.
func readTokens(cfg *runner.Config) error {
	token := os.Getenv("SANDBOX_TOKEN")
	cfg.Token = strings.TrimSpace(token)
	if token != "" && cfg.Token == "" {
		return errors.New("SANDBOX_TOKEN must not be blank")
	}
	hash, set := os.LookupEnv("SANDBOX_TOKEN_SHA256")
	cfg.TokenSHA256 = strings.TrimSpace(hash)
	if set && cfg.TokenSHA256 == "" {
		return errors.New("SANDBOX_TOKEN_SHA256 must not be blank")
	}
	return cfg.Validate()
}
