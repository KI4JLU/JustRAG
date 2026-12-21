package agentplugin

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed all:platform
var platformFiles embed.FS

// PlatformPlugin is a plugin that ships with Atlas.
type PlatformPlugin struct {
	// Key is its folder under platform/; it identifies the plugin across releases.
	Key string
	// Commit is the hash of its files, as for an uploaded plugin.
	Commit   string
	Snapshot Snapshot
}

// Platform returns the plugins that ship with Atlas, one per folder under
// platform/, each a plugin tree as in a repository.
func Platform() ([]PlatformPlugin, error) {
	dirs, err := fs.ReadDir(platformFiles, "platform")
	if err != nil {
		return nil, fmt.Errorf("platform plugins: %w", err)
	}
	out := make([]PlatformPlugin, 0, len(dirs))
	for _, d := range dirs {
		files, root := map[string]string{}, "platform/"+d.Name()
		err := fs.WalkDir(platformFiles, root, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			body, err := platformFiles.ReadFile(p)
			files[strings.TrimPrefix(p, root+"/")] = string(body)
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("platform plugin %s: %w", d.Name(), err)
		}
		snap, err := Parse(files)
		if err != nil {
			return nil, fmt.Errorf("platform plugin %s: %w", d.Name(), err)
		}
		out = append(out, PlatformPlugin{Key: d.Name(), Commit: ContentHash(files), Snapshot: snap})
	}
	return out, nil
}
