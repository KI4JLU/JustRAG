package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/vector"
)

// reasoningRoleStore is parityStore with a role that does or does not
// require reasoning.
type reasoningRoleStore struct {
	parityStore
	required bool
}

func (s *reasoningRoleStore) ChatRoleRequiresReasoning(context.Context, string, string) (bool, error) {
	return s.required, nil
}

// Oracle: developer ruling 14.12.2026 — with reasoning off, a turn in a role
// that requires reasoning asks the model for reasoning ("medium"); in a role
// that does not, it asks for none. Both the answer of a normal turn and of a
// reformat follow-up (transform_followup) are checked, as each path resolves
// its own reasoning level, and the JSON answer of a non-streaming turn.
func TestSendMessage_RoleRequiresReasoning(t *testing.T) {
	for _, turn := range []string{"answer", "answer_json", "transform_followup"} {
		for _, required := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s required=%v", turn, required), func(t *testing.T) {
				store := &reasoningRoleStore{required: required}
				body := sendMessageRequest{ChatID: "chat1", Message: "hello", Language: "en"} // reasoning off
				if turn == "transform_followup" {
					store.history = []MessageRow{{ID: parityParent, ChatID: body.ChatID, Role: "ai", Content: "A previous answer about dates."}}
					body.Message = "Can you make that a table?"
					body.ParentMessageID = parityParent
				}
				var (
					mu      sync.Mutex
					efforts []string
				)
				model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
					var req struct {
						Stream          bool   `json:"stream"`
						ReasoningEffort string `json:"reasoning_effort"`
						Messages        []struct{ Role, Content string }
					}
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if req.Stream {
						mu.Lock()
						efforts = append(efforts, req.ReasoningEffort)
						mu.Unlock()
						w.Header().Set("Content-Type", "text/event-stream")
						parityToken(w, "Answer.", "")
						_, _ = io.WriteString(w, "data: [DONE]\n\n")
						return
					}
					if req.Messages[0].Content == prompts.QueryClassifierPrompt("en") {
						parityReply(w, `{"isComplex":false}`)
						return
					}
					parityReply(w, "[]")
				})
				source := vector.SearchChunk{ID: "chunk1", FileID: "file1", FileName: "s.md", Content: "Test context", Grade: ai.GradeRelevant}
				search := &paritySearcher{wiringSearcher: wiringSearcher{byQuery: map[string][]vector.SearchChunk{body.Message: {source}}}}
				reader := &fakeSiteConfigReader{values: map[string]*string{
					"chat_async_turns_enabled":    strPtr("false"),
					"chat_date_awareness_enabled": strPtr("false"),
					"citation_validation_enabled": strPtr("false"),
					"factcheck_in_chat":           strPtr("false"),
				}}
				h := NewHandler(store, model, search, WithSiteConfigReader(reader), WithAsyncTurns(chatturn.NewRunner(t.Context(), nil, nil, reader), nil, nil))
				url := fmt.Sprintf("/api/kb/kb1/chat?stream=%t", turn != "answer_json")
				payload, err := json.Marshal(body)
				require.NoError(t, err)
				req := withKBAccess(injectUser(httptest.NewRequest(http.MethodPost, url, strings.NewReader(string(payload))), "user1"),
					"kb1", kbaccess.RoleView, kbaccess.SourcePermissions{ViewerSeeCitations: true})
				req.SetPathValue("id", "kb1")
				w := httptest.NewRecorder()
				h.SendMessage(w, req)
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				if turn == "transform_followup" {
					require.Contains(t, w.Body.String(), `"decision":"transform_followup"`)
				}

				if turn == "answer_json" && !required {
					mu.Lock()
					defer mu.Unlock()
					require.Empty(t, efforts, "a JSON answer without reasoning is the unary request")
					return
				}
				want := ""
				if required {
					want = "medium"
				}
				mu.Lock()
				defer mu.Unlock()
				require.Len(t, efforts, 1, "one streamed answer")
				require.Equal(t, want, efforts[0], "reasoning_effort of the answer (required=%v)", required)
			})
		}
	}
}
