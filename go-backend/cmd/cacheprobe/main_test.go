package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Each pair has identical prefill and different endings. The gateway controls
// the usage evidence, and a scripted clock keeps timing verdicts reproducible.
func TestProbeClassification(t *testing.T) {
	for _, tc := range []struct {
		verdict string
		cached  int
		warm    time.Duration
	}{
		{"caches and reports", 256, 500 * time.Millisecond},
		{"caches but does not report (timing estimate)", 0, 200 * time.Millisecond},
		{"does not cache (timing estimate)", 0, 480 * time.Millisecond},
	} {
		t.Run(tc.verdict, func(t *testing.T) {
			var prompts []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Model     string
					MaxTokens int `json:"max_tokens"`
					Stream    bool
					Messages  []struct{ Content string }
					Options   struct {
						IncludeUsage bool `json:"include_usage"`
					} `json:"stream_options"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				i := len(prompts)
				if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-secret" || req.Stream != (i >= 4) || req.Options.IncludeUsage != req.Stream || req.Model != "test-model" || req.MaxTokens != 1 || len(req.Messages) != 1 {
					t.Error("unexpected probe request")
					return
				}
				prompts = append(prompts, req.Messages[0].Content)
				cached := 0
				if i%4 == 2 {
					cached = tc.cached
				}
				usage := fmt.Sprintf(`{"prompt_tokens":6144,"prompt_tokens_details":{"cached_tokens":%d}}`, cached)
				if req.Stream {
					fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"A\"}}]}\n\ndata: {\"choices\":[],\"usage\":%s}\n\ndata: [DONE]\n\n", usage)
				} else {
					fmt.Fprintf(w, `{"choices":[{"message":{"content":"A"}}],"usage":%s}`, usage)
				}
			}))
			defer srv.Close()
			var ticks int
			now := func() time.Time {
				offsets := [4]time.Duration{0, 500 * time.Millisecond, time.Second, time.Second + tc.warm}
				d := time.Duration(ticks/4)*2*time.Second + offsets[ticks%4]
				ticks++
				return time.Unix(0, 0).Add(d)
			}
			env := map[string]string{"CACHEPROBE_BASE_URL": srv.URL + "/v1", "CACHEPROBE_API_KEY": "test-secret", "CACHEPROBE_MODEL": "test-model"}
			var buf bytes.Buffer
			if err := run(t.Context(), func(k string) string { return env[k] }, &buf, now); err != nil {
				t.Fatal(err)
			}
			srv.Close()
			if len(prompts) != 8 {
				t.Fatalf("got %d requests", len(prompts))
			}
			for _, i := range []int{0, 2, 4, 6} {
				a, b := prompts[i], prompts[i+1]
				if a == b || len(strings.Fields(a)) < 4000 || strings.TrimSuffix(a, "Reply with A.") != strings.TrimSuffix(b, "Reply with B.") {
					t.Fatal("expected long shared prefix and distinct endings")
				}
			}
			if strings.Fields(prompts[0])[0] == strings.Fields(prompts[4])[0] {
				t.Fatal("one mode warmed the other's prefix")
			}
			for _, start := range []int{0, 4} {
				if prompts[start] != prompts[start+2] || prompts[start+1] != prompts[start+3] {
					t.Fatal("expected a repeated pair in each mode")
				}
			}
			output := buf.String()
			if strings.Count(output, " request=") != 8 {
				t.Fatalf("missing request measurements: %s", output)
			}
			for _, want := range []string{"completion: " + tc.verdict, "stream: " + tc.verdict, "prompt_tokens=6144", fmt.Sprintf("cached_tokens=%d", tc.cached), "ttft=unavailable", fmt.Sprintf("ttft=%s", tc.warm)} {
				if !strings.Contains(output, want) {
					t.Errorf("missing %q in %s", want, output)
				}
			}
			if strings.Contains(output, "test-secret") {
				t.Fatal("probe printed its key")
			}
		})
	}
}

func TestProbeRequiresExplicitConfiguration(t *testing.T) {
	for _, missing := range []string{"CACHEPROBE_BASE_URL", "CACHEPROBE_API_KEY", "CACHEPROBE_MODEL"} {
		err := run(t.Context(), func(k string) string {
			if k == missing {
				return " "
			}
			return "value"
		}, io.Discard, time.Now)
		if err == nil || !strings.Contains(err.Error(), missing) {
			t.Fatalf("missing %s: %v", missing, err)
		}
	}
}

func TestProbeRedactsGatewayErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, r.Header.Get("Authorization"), http.StatusUnauthorized)
	}))
	defer srv.Close()
	env := map[string]string{"CACHEPROBE_BASE_URL": srv.URL, "CACHEPROBE_API_KEY": "echoed-secret", "CACHEPROBE_MODEL": "test"}
	var buf bytes.Buffer
	err := run(t.Context(), func(k string) string { return env[k] }, &buf, time.Now)
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error()+buf.String(), "echoed-secret") {
		t.Fatal("expected sanitized HTTP 401 error")
	}
}
