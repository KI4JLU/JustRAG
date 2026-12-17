package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/chatattach"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/vector"
)

const parityParent = "fdf0afb2-ef1a-4697-8cb7-f5782dffaba9"

type parityStore struct {
	wiringStore
	history    []MessageRow
	failAnswer bool
}

func (s *parityStore) GetChatByID(context.Context, string) (*ChatRow, error) {
	return &ChatRow{ID: "chat1", KbID: "kb1", UserID: "user1"}, nil
}

func (s *parityStore) CreateChat(ctx context.Context, _, _, _ string) (*ChatRow, error) {
	return s.GetChatByID(ctx, "chat1")
}

func (s *parityStore) GetChatMessages(context.Context, string) ([]MessageRow, error) {
	return s.history, nil
}

func (s *parityStore) GetMessageAncestors(context.Context, string, string) ([]MessageRow, error) {
	return s.history, nil
}

func (s *parityStore) AddMessage(ctx context.Context, p AddMessageParams) (*MessageRow, error) {
	if s.failAnswer && p.Role == "ai" {
		return nil, errors.New("scripted answer persistence failure")
	}
	return s.wiringStore.AddMessage(ctx, p)
}

type parityCorpusChunks struct{}

func (parityCorpusChunks) GetChunksByFileID(context.Context, string, string, int) ([]vector.FileChunkRow, error) {
	return []vector.FileChunkRow{{ID: "chunk1", Content: "Test context"}}, nil
}

func (parityCorpusChunks) GetLeafChunksByFileID(ctx context.Context, kbID, fileID string, dims int) ([]vector.FileChunkRow, error) {
	return parityCorpusChunks{}.GetChunksByFileID(ctx, kbID, fileID, dims)
}

type paritySearcher struct {
	wiringSearcher
	failFirst bool
}

func (s *paritySearcher) Search(ctx context.Context, kb, query string, k int, opts vector.SearchOptions) (*vector.SearchResult, error) {
	if s.failFirst {
		s.failFirst = false
		return nil, errors.New("scripted first search failure")
	}
	return s.wiringSearcher.Search(ctx, kb, query, k, opts)
}

type parityModelRequest struct {
	Stream   bool
	Messages []struct{ Role, Content string }
}

func parityToken(w http.ResponseWriter, content, reasoning string) {
	payload, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
		"index": 0, "delta": map[string]string{"content": content, "reasoning_content": reasoning},
	}}})
	_, _ = io.WriteString(w, "data: "+string(payload)+"\n\n")
}

func parityReply(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{"message": map[string]string{"content": content}}},
	})
}

func TestFlagOffLegacySSEGolden(t *testing.T) {
	// Oracle: deterministic requests against origin/development's SendMessage
	// (aaa6bf2abd2ebedaf2885527af4826a574e109d3) generated these exact
	// fixtures, including comments, ordering and [DONE].
	for _, tc := range []struct {
		name, marker string
	}{
		{"single_step", "\"reasoning\":\"Thought\""},
		{"transform_followup", "\"decision\":\"transform_followup\""},
		{"complex_reasoning", "\"deepSearch\":true"},
		{"complex_fallback", "\"stage\":\"retrieval\""},
		{"comparison", "\"comparisonFindings\""},
		{"abstention", "\"decision\":\"insufficient_context\""},
		{"degenerate_guard", "\"stage\":\"answer_degenerate_guard\""},
		{"citation_filtering", "\"content\":\"Cited answer\""},
		{"early_open", ": open\n\n"},
		{"post_response", "\"verification\""},
		{"provider_error", `"error":"AI stream interrupted"`},
		{"answer_persistence_error", `"error":"failed to save AI message"`},
		{"structured_table", `"_source_idx":1,"name":"Scripted result"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := map[string]*string{
				"chat_async_turns_enabled":    strPtr("false"),
				"chat_date_awareness_enabled": strPtr("false"),
				"citation_validation_enabled": strPtr("false"),
				"factcheck_in_chat":           strPtr("false"),
			}
			store := &parityStore{}
			body := sendMessageRequest{ChatID: "chat1", Message: "hello", Language: "en", ReasoningEnabled: true}
			comparison := chatattach.NewInMemoryStore(time.Hour)
			var corpusChunks CorpusChunkReader
			switch tc.name {
			case "transform_followup":
				store.history = []MessageRow{{ID: parityParent, ChatID: body.ChatID, Role: "ai", Content: "A previous answer about dates."}}
				body.Message = "Can you make that a table?"
				body.ParentMessageID = parityParent
			case "complex_reasoning", "complex_fallback":
				body.Message = "Compare the economic impacts of AI adoption across different industries and regions"
			case "comparison":
				settings["chat_compare_enabled"] = strPtr("true")
				id, err := comparison.Put(t.Context(), chatattach.Attachment{UserID: "user1", KbID: "kb1", Sections: []string{"Section A"}})
				require.NoError(t, err)
				body.AttachmentID, body.ComparisonModes = id, []string{"contradiction"}
			case "abstention":
				settings["chat_sufficient_context_enabled"] = strPtr("true")
			case "degenerate_guard":
				settings["chat_answer_degenerate_run_limit"] = strPtr("50")
			case "early_open":
				body.ChatID = ""
				settings["chat_sse_early_open_enabled"] = strPtr("true")
			case "post_response":
				settings["factcheck_in_chat"] = strPtr("true")
			case "answer_persistence_error":
				store.failAnswer = true
			case "structured_table":
				body.Message = "Give me a table comparing every document"
				settings["chat_corpus_table_enabled"] = strPtr("true")
				settings["chat_corpus_table_router_llm_enabled"] = strPtr("false")
				corpusChunks = parityCorpusChunks{}
			}
			source := vector.SearchChunk{ID: "chunk1", FileID: "file1", FileName: "scripted.md", Content: "Test context", Grade: ai.GradeRelevant}
			search := &paritySearcher{
				wiringSearcher: wiringSearcher{byQuery: map[string][]vector.SearchChunk{body.Message: {source}, "Section A": {source}}},
				failFirst:      tc.name == "complex_fallback",
			}
			model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				var req parityModelRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Errorf("decode model request: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if req.Stream {
					w.Header().Set("Content-Type", "text/event-stream")
					if tc.name == "provider_error" {
						// A truncated body makes the provider fail after delivering a token.
						w.Header().Set("Content-Length", "4096")
						parityToken(w, "Partial answer. ", "")
						return
					}
					if tc.name == "abstention" && strings.Contains(req.Messages[0].Content, prompts.ChatAbstainNotice("en")) {
						parityToken(w, "Insufficient information.", "Thought")
					} else if tc.name == "citation_filtering" {
						parityToken(w, "Cited answer [", "Thought")
						parityToken(w, "1].", "")
					} else {
						parityToken(w, "Cited answer [1]. ", "Thought")
					}
					if tc.name == "degenerate_guard" {
						parityToken(w, strings.Repeat("_", 27), "")
						parityToken(w, strings.Repeat("_", 31), "")
					}
					_, _ = io.WriteString(w, "data: [DONE]\n\n")
					return
				}
				switch req.Messages[0].Content {
				case prompts.QueryClassifierPrompt("en"):
					if strings.HasPrefix(tc.name, "complex_") || tc.name == "structured_table" {
						parityReply(w, "{\"isComplex\":true}")
					} else {
						parityReply(w, "{\"isComplex\":false}")
					}
				case prompts.FollowUpQuestionsSystem("en"):
					if tc.name == "post_response" {
						parityReply(w, "[\"What should I read next?\"]")
					} else {
						parityReply(w, "[]")
					}
				case prompts.CorpusTableColumnsSystem("en"):
					parityReply(w, `{"columns":[{"key":"name","label":"Name","type":"string"}]}`)
				case prompts.CorpusTableExtractSystem("en"):
					parityReply(w, `{"name":"Scripted result"}`)
				case prompts.SufficientContextSystem("en"):
					parityReply(w, "{\"sufficient\":false}")
				default:
					switch tc.name {
					case "post_response":
						parityReply(w, "{\"verified\":true,\"score\":1,\"issues\":[]}")
					case "complex_reasoning":
						parityReply(w, "Rewritten query")
					default:
						parityReply(w, "{\"findings\":[]}")
					}
				}
			})
			reader := &fakeSiteConfigReader{values: settings}
			runner := chatturn.NewRunner(t.Context(), nil, nil, reader)
			h := NewHandler(store, model, search, WithSiteConfigReader(reader), WithAttachmentStore(comparison), WithCorpusChunks(corpusChunks), WithAsyncTurns(runner, nil, nil))
			payload, err := json.Marshal(body)
			require.NoError(t, err)
			request := withKBAccess(injectUser(httptest.NewRequest(http.MethodPost, "/api/kb/kb1/chat?stream=true", strings.NewReader(string(payload))), "user1"),
				"kb1", kbaccess.RoleView, kbaccess.SourcePermissions{ViewerSeeCitations: tc.name != "citation_filtering"})
			request.SetPathValue("id", "kb1")
			w := httptest.NewRecorder()
			h.SendMessage(w, request)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Empty(t, w.Header().Get("X-Chat-Turn-Id"))
			require.Contains(t, w.Body.String(), tc.marker)
			require.True(t, strings.HasSuffix(w.Body.String(), "data: [DONE]\n\n"))
			if tc.name == "provider_error" || tc.name == "answer_persistence_error" {
				require.NotContains(t, w.Body.String(), `"aiMessageId"`)
			}
			if tc.name == "complex_fallback" {
				require.NotContains(t, w.Body.String(), "\"deepSearch\":true")
			}
			fixture := filepath.Join("testdata", "legacy_sse", tc.name+".sse")
			want, err := os.ReadFile(fixture)
			require.NoError(t, err)
			require.Equal(t, string(want), w.Body.String())
		})
	}
}
