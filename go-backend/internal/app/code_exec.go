package app

import (
	"log/slog"

	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/config"
	"github.com/justrag/go-backend/internal/storage"
)

// newCodeExecutor returns nil unless both sandbox settings are there.
func newCodeExecutor(cfg *config.Config, files codeexec.FileStore, blobs storage.Storage, ing codeexec.Ingester) *codeexec.Executor {
	if cfg.SandboxURL == "" || cfg.SandboxToken == "" {
		if cfg.SandboxURL+cfg.SandboxToken != "" { // just one is set
			slog.Warn("code_exec is not configured: SANDBOX_URL and SANDBOX_TOKEN must both be set",
				"url_set", cfg.SandboxURL != "", "token_set", cfg.SandboxToken != "")
		}
		return nil
	}
	return codeexec.NewExecutor(codeexec.NewClient(cfg.SandboxURL, cfg.SandboxToken), files, blobs, ing)
}
