package adkbridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/mcp"
)

// Oracle: over a real connection, a server that never answers, stops after its
// first words or only sends keepalives is silent; one that keeps sending,
// longer than the limit in all, is not.
func TestModelSilence(t *testing.T) {
	const limit = 150 * time.Millisecond
	word := func(w http.ResponseWriter, s string) {
		_, _ = w.Write([]byte(s + "\n\n"))
		w.(http.Flusher).Flush()
	}
	const text = `data: {"choices":[{"delta":{"content":"a"}}]}`
	for name, tc := range map[string]struct {
		serve  func(w http.ResponseWriter, r *http.Request)
		silent bool
	}{
		"no answer": {func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, true},
		"stops":     {func(w http.ResponseWriter, r *http.Request) { word(w, text); <-r.Context().Done() }, true},
		"keeps alive": {func(w http.ResponseWriter, r *http.Request) {
			for r.Context().Err() == nil {
				word(w, ": ping")
				time.Sleep(limit / 10)
			}
		}, true},
		"slow": {func(w http.ResponseWriter, _ *http.Request) {
			for range 6 {
				word(w, text)
				time.Sleep(limit / 3)
			}
			word(w, "data: [DONE]")
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Read the body, so that the server notices the client leaving.
				_ = json.NewDecoder(r.Body).Decode(&struct{}{})
				tc.serve(w, r)
			}))
			defer srv.Close()
			req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}
			var got error
			start := time.Now()
			for _, err := range NewModel(ai.NewClient(srv.URL, ""), "m", WithSilence(limit)).GenerateContent(t.Context(), req, true) {
				got = errors.Join(got, err)
			}
			if errors.Is(got, ErrModelSilent) != tc.silent || !tc.silent && got != nil {
				t.Fatalf("err = %v, want silent %v", got, tc.silent)
			}
			if tc.silent && time.Since(start) > 20*limit {
				t.Fatalf("ended after %s", time.Since(start))
			}
		})
	}
}

// Oracle: the consumer's own time is not the model's silence.
func TestModelSilenceIgnoresTheConsumer(t *testing.T) {
	fc := &fakeClient{turns: [][]ai.StreamChunk{textTurn("hello")}}
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("q", genai.RoleUser)}}
	for _, err := range NewModel(fc, "m", WithSilence(20*time.Millisecond)).GenerateContent(t.Context(), req, true) {
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(60 * time.Millisecond)
	}
}

// Oracle: a hung tool ends at its own limit with a result the model can act
// on; a stopped turn is not reported as the tool's fault.
func TestToolTimeout(t *testing.T) {
	hang := func(ctx context.Context, _, _ string, _ json.RawMessage) (mcp.ToolResult, error) {
		<-ctx.Done()
		return mcp.ToolResult{}, ctx.Err()
	}
	tl := NewTool(ToolSpec{Name: "x", Timeout: 20 * time.Millisecond, Policy: ToolPolicy{RequiresRole: RoleNone, Approval: ApprovalNever, SideEffect: SideEffectNone}}, hang).(*dispatchTool)
	_, err := tl.dispatchChecked(WithScope(t.Context(), Scope{UserID: "u"}), nil)
	if _, ok := visibleMsg(err); !ok {
		t.Fatalf("err = %v, want a visible one", err)
	}
	ctx, cancel := context.WithCancel(WithScope(t.Context(), Scope{UserID: "u"}))
	cancel()
	if _, err := tl.dispatchChecked(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped turn: %v", err)
	}
	if d := NewTool(ToolSpec{Name: "x"}, hang).(*dispatchTool).spec.Timeout; d != DefaultToolTimeout {
		t.Fatalf("default = %s", d)
	}
}

func TestWorkTime(t *testing.T) {
	if d := WorkTime(t.Context(), time.Hour); d != time.Hour {
		t.Fatalf("no deadline: %s", d)
	}
	for left, want := range map[time.Duration]time.Duration{
		time.Hour:        15 * time.Minute, // the limit
		10 * time.Minute: 7 * time.Minute,  // up to the reserve
		time.Minute:      30 * time.Second, // short work only
		20 * time.Second: 10 * time.Second, // half of what is left
	} {
		ctx, cancel := context.WithTimeout(t.Context(), left)
		if d := WorkTime(ctx, 15*time.Minute); d > want || d < want-time.Second {
			t.Errorf("left %s: %s, want %s", left, d, want)
		}
		cancel()
	}
}

// Oracle: ToolSpec.NoReserve — near the run's deadline a call keeps its own
// Timeout instead of WorkTime's half of what is left.
func TestNoReserveKeepsTheToolTimeout(t *testing.T) {
	for _, noReserve := range []bool{false, true} {
		var left time.Duration
		tl := NewTool(ToolSpec{Name: "calculator", Timeout: time.Minute, NoReserve: noReserve},
			func(ctx context.Context, _, _ string, _ json.RawMessage) (mcp.ToolResult, error) {
				end, _ := ctx.Deadline()
				left = time.Until(end)
				return mcp.ToolResult{Text: "ok"}, nil
			})
		ctx, cancel := context.WithTimeout(WithScope(t.Context(), Scope{UserID: "u", KBID: "kb", Role: "view"}), 3*time.Minute)
		if _, err := tl.(*dispatchTool).dispatchChecked(ctx, nil); err != nil {
			t.Fatal(err)
		}
		cancel()
		if full := left > 50*time.Second; full != noReserve {
			t.Errorf("NoReserve=%v: the call had %s", noReserve, left)
		}
	}
}
