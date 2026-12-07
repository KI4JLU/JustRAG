package research

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/vector"
)

type runConfigStore struct{ baseURL string }

func (s runConfigStore) GetActiveAIProvider(context.Context) (*ai.AIProviderInfo, error) {
	return &ai.AIProviderInfo{ID: "p", BaseURL: s.baseURL, APIKey: "k"}, nil
}
func (s runConfigStore) GetAIProviderByID(ctx context.Context, _ string) (*ai.AIProviderInfo, error) {
	return s.GetActiveAIProvider(ctx)
}
func (runConfigStore) GetAIModelsByProvider(context.Context, string) ([]ai.AIModelInfo, error) {
	return []ai.AIModelInfo{{Name: "fake-model"}}, nil
}
func (runConfigStore) GetKBModelOverrides(context.Context, string) (*ai.KBModelOverrides, error) {
	return nil, nil
}

// scriptedSearcher finds a chunk in call n when hits[n] is set.
type scriptedSearcher struct {
	hits  []bool
	calls int
}

func (s *scriptedSearcher) Search(context.Context, string, string, int, vector.SearchOptions) (*vector.SearchResult, error) {
	n := s.calls
	s.calls++
	if n >= len(s.hits) || !s.hits[n] {
		return &vector.SearchResult{}, nil
	}
	return &vector.SearchResult{Chunks: []vector.SearchChunk{{ID: "c", FileName: "a.pdf", Content: "text"}}}, nil
}

func (s *scriptedSearcher) ExpandNeighbors(_ context.Context, chunks []vector.SearchChunk, _ int, _, _ string) []vector.SearchChunk {
	return chunks
}

// runModel always plans one more search and never calls the goal answered, so
// only the convergence guard or MaxSteps ends a run.
func runModel(t *testing.T) *ai.ConfigResolver {
	t.Helper()
	return runModelPlanning(t, `{"steps":[{"action":"search","query":"more"}]}`)
}

// runModelPlanning is runModel with another answer of the planner.
func runModelPlanning(t *testing.T, plan string) *ai.ConfigResolver {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var content string
		switch {
		case strings.Contains(string(body), "What should I search for next"):
			content = plan
		case strings.Contains(string(body), "Extract key facts"):
			content = fmt.Sprintf(`{"facts":["fact%d"]}`, n.Add(1))
		case strings.Contains(string(body), "Are these findings sufficient"):
			content = `{"isComplete":false}`
		default:
			content = "the report"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": content}}}})
	}))
	t.Cleanup(srv.Close)
	return ai.NewConfigResolver(runConfigStore{baseURL: srv.URL + "/v1/"})
}

// Two rounds in a row without a new finding end the run; a finding in between
// starts the count again.
func TestRunStopsAfterConsecutiveRoundsWithoutFindings(t *testing.T) {
	for _, tc := range []struct {
		name         string
		hits         []bool
		wantSearches int
		wantConverge bool
	}{
		{"nothing found", nil, 2, true},
		{"a finding resets the count", []bool{false, true, false, false, true}, 4, true},
		{"findings until MaxSteps", []bool{true, true, true, true, true, true}, 6, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &scriptedSearcher{hits: tc.hits}
			// A goal under four words is searched as is, without decomposition.
			agent := NewAgent("kb", "short goal", Options{MaxSteps: 6}, runModel(t), s, nil, nil)

			converged, report := false, ""
			for evt := range agent.Run(context.Background()) {
				converged = converged || evt.Type == "convergence"
				if evt.Report != "" {
					report = evt.Report
				}
			}
			if s.calls != tc.wantSearches || converged != tc.wantConverge {
				t.Errorf("searches = %d, converged = %v; want %d, %v", s.calls, converged, tc.wantSearches, tc.wantConverge)
			}
			if report != "the report" {
				t.Errorf("report = %q, want the model's report", report)
			}
		})
	}
}

// The planner's "complete" ends the run at once, without an empty round.
func TestRunStopsWhenThePlannerIsDone(t *testing.T) {
	s := &scriptedSearcher{hits: []bool{true}}
	agent := NewAgent("kb", "short goal", Options{MaxSteps: 6}, runModelPlanning(t, `{"isComplete":true}`), s, nil, nil)

	planned, converged, report := 0, false, ""
	for evt := range agent.Run(context.Background()) {
		switch evt.Type {
		case "planning":
			planned++
		case "convergence":
			converged = true
		}
		if evt.Report != "" {
			report = evt.Report
		}
	}
	if planned != 1 || converged || report != "the report" {
		t.Errorf("planned %d times, converged = %v, report = %q; want once, false, the model's report", planned, converged, report)
	}
}
