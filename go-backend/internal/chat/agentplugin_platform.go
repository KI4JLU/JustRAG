package chat

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// InstallPlatformPlugins writes the plugins that ship with this server into
// the plugin tables, so that they are listed, switched and loaded like every
// other one. A new one starts switched on; an admin's switch and audience
// and the users' own switches survive an update. Their content has one
// revision, live at once: it was reviewed with the release. A plugin that no
// longer ships has no live revision: it is neither listed nor loaded.
func (s *PGStore) InstallPlatformPlugins(ctx context.Context, plugins []agentplugin.PlatformPlugin) error {
	return pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		// Several servers start at once.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('justrag.platform_plugins', 0))`); err != nil {
			return fmt.Errorf("lock platform plugins: %w", err)
		}
		keys := make([]string, len(plugins))
		for i, p := range plugins {
			keys[i] = p.Key
			var id string
			err := tx.QueryRow(ctx, `INSERT INTO harness_plugins(name,platform_key,enabled) VALUES($1,$2,true)
				ON CONFLICT (platform_key) DO UPDATE SET name=EXCLUDED.name RETURNING id::text`, p.Snapshot.Manifest.Name, p.Key).Scan(&id)
			if err != nil {
				return fmt.Errorf("install platform plugin %s: %w", p.Key, err)
			}
			// The content too: another release can parse the same files differently.
			if _, err := tx.Exec(ctx, `INSERT INTO harness_plugin_snapshots(plugin_id,commit,content) VALUES($1,$2,$3)
				ON CONFLICT (plugin_id,commit) DO UPDATE SET content=EXCLUDED.content`, id, p.Commit, p.Snapshot); err != nil {
				return fmt.Errorf("install platform plugin %s: %w", p.Key, err)
			}
			if _, err := tx.Exec(ctx, `UPDATE harness_plugins SET live_commit=$2,newest_commit=$2 WHERE id=$1`, id, p.Commit); err != nil {
				return fmt.Errorf("activate platform plugin %s: %w", p.Key, err)
			}
			if _, err := tx.Exec(ctx, `DELETE FROM harness_plugin_snapshots WHERE plugin_id=$1 AND commit<>$2`, id, p.Commit); err != nil {
				return fmt.Errorf("clean platform plugin %s: %w", p.Key, err)
			}
		}
		// The row keeps the switches for a server of another release, which brings it back.
		if _, err := tx.Exec(ctx, `UPDATE harness_plugins SET live_commit=NULL,newest_commit=NULL WHERE platform_key IS NOT NULL AND platform_key<>ALL($1)`, keys); err != nil {
			return fmt.Errorf("retire old platform plugins: %w", err)
		}
		return nil
	})
}
