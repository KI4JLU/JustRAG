// Command sandbox-runner executes one Python run inside a sandbox pod.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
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
	exitAfterRun := false
	if v := os.Getenv("SANDBOX_EXIT_AFTER_RUN"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil || b && cfg.Reuse {
			slog.Error("SANDBOX_EXIT_AFTER_RUN must be true or false, and not true together with SANDBOX_REUSE")
			os.Exit(1)
		}
		exitAfterRun = b
	}
	if err := readTokens(&cfg); err != nil {
		slog.Error("invalid SANDBOX_TOKEN or SANDBOX_TOKEN_SHA256", "error", err)
		os.Exit(1)
	}
	if cfg.Token == "" && cfg.TokenSHA256 == "" {
		slog.Warn("no token is set: anybody who reaches this runner can use it")
	}

	done := make(chan struct{})
	if exitAfterRun {
		// The code has the runner's uid. It must not stop the runner from
		// ending, nor read the token that opens the other runners.
		if err := protectProcess(); err != nil {
			slog.Error("cannot protect the runner process", "error", err)
			os.Exit(1)
		}
		cfg.Done = func() { close(done) }
	}

	srv := runner.NewServer(cfg)
	slog.Info("sandbox runner listening", "addr", srv.Addr, "max_run", cfg.MaxRun.String(), "reuse", cfg.Reuse,
		"exit_after_run", exitAfterRun)
	if err := serve(srv, done); err != nil {
		slog.Error("sandbox runner stopped", "error", err)
		os.Exit(1)
	}
}

// serve runs srv until it fails or done is closed. The answer in progress is
// still sent then, but no slow client can keep the runner alive for long.
func serve(srv *http.Server, done <-chan struct{}) error {
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	select {
	case err := <-failed:
		return err
	case <-done:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx) // past the deadline the process ends all the same
	return nil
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
