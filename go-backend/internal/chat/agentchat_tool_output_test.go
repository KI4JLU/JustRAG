package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestBoundedToolResponse(t *testing.T) {
	for _, name := range []string{"code_exec", "kb_search", "remote_mcp"} {
		t.Run(name, func(t *testing.T) {
			short := map[string]any{"result": "hello", "structured": map[string]any{"ok": true}}
			require.Equal(t, short, boundedToolOutput(name, short))
			long := map[string]any{"result": strings.Repeat("文<>&", 9000), "chunks": []any{strings.Repeat("chunk", 4000)}}
			before, _ := json.Marshal(long)
			preview := boundedToolOutput(name, long)
			after, err := json.Marshal(preview)
			require.NoError(t, err)
			require.LessOrEqual(t, len(after), outputCap(name))
			require.Contains(t, string(after), fmt.Sprintf("%d JSON bytes", len(before)))
			require.True(t, utf8.ValidString(preview["result"].(string)))
		})
	}
}
