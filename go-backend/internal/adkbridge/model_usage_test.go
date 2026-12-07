package adkbridge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// Exercise the bridge through the real client. The metric delta must be one
// call's usage even when a gateway streams several cumulative snapshots.
func TestModelPromptUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream        bool
			StreamOptions *struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Stream {
			if req.StreamOptions == nil || !req.StreamOptions.IncludeUsage {
				t.Error("stream did not request usage")
			}
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}],\"usage\":{\"prompt_tokens\":100}}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":1,\"total_tokens\":101,\"prompt_cache_hit_tokens\":64}}\n\ndata: [DONE]\n\n")
			return
		}
		if req.StreamOptions != nil {
			t.Error("unary request sent stream_options")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":100,"completion_tokens":1,"total_tokens":101,"prompt_tokens_details":{"cached_tokens":64}}}`)
	}))
	defer srv.Close()
	const modelName = "bridge-usage-test"
	for _, path := range []string{"completion", "stream"} {
		t.Run(path, func(t *testing.T) {
			before := usageCounters(t, modelName, path)
			m := NewModel(ai.NewClient(srv.URL, ""), modelName)
			req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("test", genai.RoleUser)}}
			var final *model.LLMResponse
			for resp, err := range m.GenerateContent(t.Context(), req, path == "stream") {
				if err != nil {
					t.Fatal(err)
				}
				if !resp.Partial {
					final = resp
				} else if resp.UsageMetadata != nil {
					t.Fatal("usage on partial response")
				}
			}
			if final == nil || final.UsageMetadata == nil {
				t.Fatal("missing final usage")
			}
			u := final.UsageMetadata
			if u.PromptTokenCount != 100 || u.CachedContentTokenCount != 64 || u.CandidatesTokenCount != 1 || u.TotalTokenCount != 101 {
				t.Fatalf("usage = %+v", u)
			}
			after := usageCounters(t, modelName, path)
			for name, want := range map[string]float64{"rag_llm_prompt_tokens_total": 100, "rag_llm_cached_prompt_tokens_total": 64} {
				if got := after[name] - before[name]; got != want {
					t.Errorf("%s delta = %g, want %g", name, got, want)
				}
			}
		})
	}
}

func usageCounters(t *testing.T, modelName, path string) map[string]float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, f := range families {
		if f.GetName() != "rag_llm_prompt_tokens_total" && f.GetName() != "rag_llm_cached_prompt_tokens_total" {
			continue
		}
		for _, m := range f.Metric {
			labels := map[string]string{}
			for _, label := range m.Label {
				labels[label.GetName()] = label.GetValue()
			}
			if labels["model"] == modelName && labels["path"] == path {
				out[f.GetName()] = m.GetCounter().GetValue()
			}
		}
	}
	return out
}
