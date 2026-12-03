package processor

import (
	"testing"

	"github.com/justrag/go-backend/internal/ai"
)

// The KG extraction cache keys a reasoning-flagged model apart from the same
// name unflagged (the extractor runs without thinking on it); a plain model
// keeps its bare name so its cached extractions stay valid.
func TestKGCacheModelKey(t *testing.T) {
	rc := &ai.ResolvedConfig{ReasoningModels: []string{"thinker"}}
	if got := kgCacheModelKey(rc, "plain"); got != "plain" {
		t.Errorf("plain model key = %q, want %q", got, "plain")
	}
	if got := kgCacheModelKey(rc, "thinker"); got != "thinker#thinking=off" {
		t.Errorf("reasoning model key = %q, want %q", got, "thinker#thinking=off")
	}
}
