package chat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProtocolCompactionDetails(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		details    map[string]any
	}{
		{"missing metadata", `{"compaction":{}}`, map[string]any{}},
		{"known zero counts", `{"modelVersion":"fast","usageMetadata":{},"compaction":{"messages":0}}`,
			map[string]any{"model": "fast", "prompt_tokens": int32(0), "cached_tokens": int32(0), "completion_tokens": int32(0), "summarized_messages": 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := (protocolRow{Body: json.RawMessage(tc.body)}).project()
			require.NoError(t, err)
			require.Equal(t, []protocolEvent{eventDetail("session.context_compaction", tc.details)}, got)
		})
	}
}
