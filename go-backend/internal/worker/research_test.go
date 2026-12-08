package worker

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/research"
	"github.com/justrag/go-backend/internal/vector"
)

type researchConfigStore struct{ baseURL string }

func (s researchConfigStore) GetActiveAIProvider(context.Context) (*ai.AIProviderInfo, error) {
	return &ai.AIProviderInfo{ID: "p", BaseURL: s.baseURL, APIKey: "k"}, nil
}
func (s researchConfigStore) GetAIProviderByID(ctx context.Context, _ string) (*ai.AIProviderInfo, error) {
	return s.GetActiveAIProvider(ctx)
}
func (researchConfigStore) GetAIModelsByProvider(context.Context, string) ([]ai.AIModelInfo, error) {
	return []ai.AIModelInfo{{Name: "fake-model"}}, nil
}
func (researchConfigStore) GetKBModelOverrides(context.Context, string) (*ai.KBModelOverrides, error) {
	return nil, nil
}

type oneChunkSearcher struct{}

func (oneChunkSearcher) Search(context.Context, string, string, int, vector.SearchOptions) (*vector.SearchResult, error) {
	return &vector.SearchResult{Chunks: []vector.SearchChunk{{ID: "c", FileName: "a.pdf", Content: "text"}}}, nil
}
func (oneChunkSearcher) ExpandNeighbors(_ context.Context, chunks []vector.SearchChunk, _ int, _, _ string) []vector.SearchChunk {
	return chunks
}

type savedResearch struct {
	report   string
	findings []research.Finding
}

func (s *savedResearch) SaveResearchResults(_ context.Context, _, _, report string, findings any) error {
	s.report = report
	s.findings, _ = findings.([]research.Finding)
	return nil
}
func (*savedResearch) GetSiteConfigValue(context.Context, string) (*string, error) { return nil, nil }

// Each finding is saved once, with the model's report and with the fallback
// report written when the model fails.
func TestResearchExecutionSavesEachFindingOnce(t *testing.T) {
	for name, reportStatus := range map[string]int{"model report": http.StatusOK, "fallback report": http.StatusBadRequest} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				content := "the report"
				switch {
				case strings.Contains(string(body), "Extract key facts"):
					content = `{"facts":["a fact"]}`
				case strings.Contains(string(body), "What should I search for next"):
					content = `{"isComplete":true}`
				default:
					w.WriteHeader(reportStatus)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": content}}}})
			}))
			defer srv.Close()
			rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			defer rdb.Close()

			saved := &savedResearch{}
			handle := NewResearchExecutionHandler(ai.NewConfigResolver(researchConfigStore{srv.URL + "/v1/"}), oneChunkSearcher{}, rdb, saved, nil)
			payload, err := json.Marshal(ResearchExecutionPayload{ResearchID: "r", KbID: "kb", Goal: "short goal", SessionID: "s"})
			if err != nil {
				t.Fatal(err)
			}
			if err := handle(context.Background(), asynq.NewTask(jobs.TypeResearchExecution, payload)); err != nil {
				t.Fatal(err)
			}
			if saved.report == "" || len(saved.findings) != 1 || saved.findings[0].Content != "a fact" {
				t.Errorf("saved report %q with findings %+v, want the one finding", saved.report, saved.findings)
			}
		})
	}
}
