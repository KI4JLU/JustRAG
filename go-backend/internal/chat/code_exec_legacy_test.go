package chat_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/mcp/builtin"
)

type scriptedModelStore struct{ url string }

func (s scriptedModelStore) provider() (*ai.AIProviderInfo, error) {
	return &ai.AIProviderInfo{ID: "p", BaseURL: s.url, APIKey: "key"}, nil
}
func (s scriptedModelStore) GetActiveAIProvider(context.Context) (*ai.AIProviderInfo, error) {
	return s.provider()
}
func (s scriptedModelStore) GetAIProviderByID(context.Context, string) (*ai.AIProviderInfo, error) {
	return s.provider()
}
func (scriptedModelStore) GetAIModelsByProvider(context.Context, string) ([]ai.AIModelInfo, error) {
	return []ai.AIModelInfo{{Name: "fake-model"}}, nil
}
func (scriptedModelStore) GetKBModelOverrides(context.Context, string) (*ai.KBModelOverrides, error) {
	return nil, nil
}

// A model can call a tool that no catalog offered it. code_exec then refuses,
// although it is switched on and configured, because the legacy paths attach
// no codeexec.Turn. (External test package: mcp/builtin imports chat.)
func TestLegacyLoopCannotRunCode(t *testing.T) {
	var sandboxRequests atomic.Int32
	sandbox := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sandboxRequests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer sandbox.Close()
	exec := codeexec.NewExecutor(codeexec.NewClient(sandbox.URL, "token"), nil, nil, nil)

	reg := mcp.NewRegistry()
	reg.RegisterBuiltin(builtin.NewCalculator())
	reg.RegisterBuiltin(builtin.NewCodeExec(exec.Run, func(context.Context) bool { return true }))
	disp := chat.NewMCPDispatcher(reg)

	// The first answer calls code_exec, the second one ends the turn.
	var rounds atomic.Int32
	toolMessage := make(chan string, 1)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if rounds.Add(1) == 1 {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"code_exec","arguments":"{\"code\":\"print(1)\"}"}}]}}]}`+"\n\n"+
				`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		var req struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode the model request: %v", err)
		}
		for _, m := range req.Messages {
			if m.Role == "tool" {
				var s string
				_ = json.Unmarshal(m.Content, &s)
				select {
				case toolMessage <- s:
				default:
				}
			}
		}
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer model.Close()

	err := chat.RunAnswerWithTools(context.Background(), chat.AnswerToolsParams{
		AIResolver: ai.NewConfigResolver(scriptedModelStore{url: model.URL}),
		KbID:       "kb-1",
		UserPrompt: "q",
		Tools:      disp.AnswerToolCatalog("kb-1"),
		Dispatcher: disp,
		MaxRounds:  3,
	}, func(ai.StreamEvent) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-toolMessage:
		if !strings.Contains(got, `"error"`) || !strings.Contains(got, "not possible in this chat") {
			t.Errorf("tool message = %q, want the refusal", got)
		}
	default:
		t.Error("the model got no tool message")
	}

	// The same for a planner that names the tool in its plan.
	if _, err := disp.RunTool(context.Background(), "kb-1", "code_exec", map[string]any{"code": "print(1)"}, ""); err == nil {
		t.Error("the planner path ran code_exec")
	}
	if n := sandboxRequests.Load(); n != 0 {
		t.Errorf("the sandbox got %d requests, want 0", n)
	}

	// Proof that only the missing turn stopped the calls above.
	ctx := codeexec.WithTurn(context.Background(), codeexec.NewTurn("user-1", nil))
	if _, err := disp.Dispatch(ctx, "", "code_exec", json.RawMessage(`{"code":"print(1)"}`)); err == nil {
		t.Error("a busy sandbox must be an error")
	}
	if n := sandboxRequests.Load(); n != 1 {
		t.Errorf("with a turn the sandbox got %d requests, want 1", n)
	}
}

type codeExecSwitch string

func (s codeExecSwitch) GetSiteConfigValue(_ context.Context, key string) (*string, error) {
	if key != "chat_code_exec_enabled" {
		return nil, nil
	}
	v := string(s)
	return &v, nil
}

func TestChatCodeExecAvailable(t *testing.T) {
	exec := codeexec.NewExecutor(codeexec.NewClient("http://sandbox", "token"), nil, nil, nil)
	for _, tc := range []struct {
		name   string
		reader chat.SiteConfigReader
		exec   *codeexec.Executor
		want   bool
	}{
		{"on and configured", codeExecSwitch("true"), exec, true},
		{"on, not configured", codeExecSwitch("true"), nil, false},
		{"off", codeExecSwitch("false"), exec, false},
		{"no reader", nil, exec, false},
	} {
		if got := chat.ChatCodeExecAvailable(context.Background(), tc.reader, tc.exec); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
}
