package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/chat"
)

// installPlatformPlugins publishes the skills that ship with this release.
// A failure (a database that is not migrated yet) costs only them, not the
// start of the server.
func installPlatformPlugins(ctx context.Context, store *chat.PGStore) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	plugins, err := agentplugin.Platform()
	if err == nil {
		err = store.InstallPlatformPlugins(ctx, plugins)
	}
	if err != nil {
		slog.ErrorContext(ctx, "install platform plugins", "error", err)
	}
}
