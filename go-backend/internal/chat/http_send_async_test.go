package chat

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/chatturn"
)

func TestIdempotencyKey(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		values     []string
		invalid    bool
	}{
		{name: "absent"},
		{name: "opaque", values: []string{`"turn-123"`}, want: "turn-123"},
		{name: "escape", values: []string{`"a\"b\\c"`}, want: `a"b\c`},
		{name: "bare", values: []string{"abc"}, invalid: true},
		{name: "multiple fields", values: []string{`"a"`, `"b"`}, invalid: true},
		{name: "list", values: []string{`"a", "b"`}, invalid: true},
		{name: "too long", values: []string{`"` + strings.Repeat("x", 129) + `"`}, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := idempotencyKey(http.Header{"Idempotency-Key": tc.values})
			if tc.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tc.want == "" {
				require.NoError(t, uuid.Validate(got))
			} else {
				require.Equal(t, tc.want, got)
			}
		})
	}
}

func TestTurnStatusesInPromptHistory(t *testing.T) {
	// The prompt keeps questions independently of their answer statuses.
	rows := []MessageRow{
		{Role: "user", Content: "first question"},
		{Role: "ai", Content: "stopped text", TurnStatus: strPtr("stopped")},
		{Role: "user", Content: "second question"},
		{Role: "ai", Content: "failed text", TurnStatus: strPtr("failed")},
		{Role: "user", Content: "third question"},
		{Role: "ai", Content: "running text", TurnStatus: strPtr("running")},
	}
	history := condenseHistoryFromRows(rows)
	require.Len(t, history, 4)
	require.Equal(t, "first question", history[0].Content)
	require.Equal(t, stoppedHistoryMarker+"stopped text", history[1].Content)
	require.Equal(t, "second question", history[2].Content)
	require.Equal(t, "third question", history[3].Content)
	require.Equal(t, history, answerHistoryFromMessages(rows, 4, 500))
	require.Equal(t, "stopped text", lastAIMessage(rows).Content)

	// An answer stopped before its first token leaves the one before it as
	// the answer to transform, and takes no place in the history window.
	rows = append(rows, MessageRow{Role: "user", Content: "fourth question"}, MessageRow{Role: "ai", TurnStatus: strPtr("stopped")})
	require.Equal(t, "stopped text", lastAIMessage(rows).Content)
	require.Len(t, answerHistoryFromMessages(rows, 5, 500), 5)
}

type asyncFlagFailure struct{}

func (asyncFlagFailure) GetSiteConfigValue(context.Context, string) (*string, error) {
	return nil, errors.New("site configuration unavailable")
}

func TestSendMessageRejectsUnavailableAsyncFlag(t *testing.T) {
	// Oracle: a keyed stream gets the retryable error and never enters the
	// request-bound path when the async setting cannot be read.
	store := &parityStore{}
	runner := chatturn.NewRunner(t.Context(), nil, nil, asyncFlagFailure{})
	h := NewHandler(store, nil, nil, WithAsyncTurns(runner, nil, nil))
	r := injectUser(httptest.NewRequest(http.MethodPost, "/api/kb/kb1/chat?stream=true", strings.NewReader(`{"chatId":"chat1","message":"hello"}`)), "user1")
	r.Header.Set("Idempotency-Key", `"previously-admitted"`)
	// The legacy request would reach chat resolution. Use a different KB
	// so it fails at the legacy ownership check before any model calls.
	r.SetPathValue("id", "another-kb")
	w := httptest.NewRecorder()
	h.SendMessage(w, r)
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"code":"chat_turn_config_unavailable"`)
	require.Empty(t, store.added)
}
