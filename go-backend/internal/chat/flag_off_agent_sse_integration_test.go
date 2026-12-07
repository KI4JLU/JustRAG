//go:build integration

package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/safego"
)

var (
	agentGoldenUUID   = regexp.MustCompile(`[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}`)
	agentGoldenMillis = regexp.MustCompile(`(_|"timestamp":)[0-9]{13}`)
	agentGoldenExpiry = regexp.MustCompile(`"expiresAt":"[0-9T:Z-]+"`)
)

func TestFlagOffAgentChatSSEGolden(t *testing.T) {
	// Oracle: origin/development aaa6bf2abd2ebedaf2885527af4826a574e109d3.
	// Mask dynamic IDs and clock values only, preserving frame bytes and order.
	for _, name := range []string{"answer", "restricted", "provider_error", "pause", "resume", "tool_exchange", "disconnect"} {
		t.Run(name, func(t *testing.T) {
			var opts []func(*AgentChatDeps)
			if name == "disconnect" {
				opts = append(opts, func(d *AgentChatDeps) {
					d.modelFor = func(context.Context, string) (*adkbridge.Model, error) {
						return adkbridge.NewModel(&flagOffBlockingProvider{}, "m"), nil
					}
				})
			}
			f := newFlagOffAgentChatFixture(t, opts...)
			var body map[string]any
			switch name {
			case "answer", "restricted", "provider_error":
				f.chunks = agentChunk
				f.client.turns = [][]ai.StreamChunk{{{ReasoningContent: "Thought"}, {Content: "Um 11 Uhr ["}, {Content: "1]."}, {FinishReason: "stop", Done: true}}}
				if name == "restricted" {
					f.role, f.flags = kbaccess.RoleView, kbaccess.SourcePermissions{ViewerSeeSources: true}
				}
				if name == "provider_error" {
					f.client.err = os.ErrDeadlineExceeded
				}
				body = agentUserMsg("", "Wann öffnet die Mensa?")
				body["forwardedProps"] = map[string]string{"reasoning": "low"}
			case "tool_exchange":
				f.chunks = agentChunk
				f.client.turns = [][]ai.StreamChunk{agentToolTurn("call-1", "Mensa"), agentTextTurn("Um 11 Uhr [1].")}
				body = agentUserMsg("", "Wann öffnet die Mensa?")
			case "disconnect":
				f.chunks = agentChunk
				body = agentUserMsg("", "Wann öffnet die Mensa?")
			case "pause":
				body = agentUserMsg("", "Wann öffnet die Mensa?")
			case "resume":
				status, evs := f.post(t, f.userA, agentUserMsg("", "Wann öffnet die Mensa?"))
				require.Equal(t, http.StatusOK, status)
				thread, _ := eventOf(evs, "RUN_STARTED")["threadId"].(string)
				finished := eventOf(evs, "RUN_FINISHED")
				interrupt := finished["outcome"].(map[string]any)["interrupts"].([]any)[0].(map[string]any)
				body = map[string]any{"threadId": thread, "resume": []any{map[string]any{
					"interruptId": interrupt["id"], "status": "resolved",
					"payload": map[string]any{"actionId": "library", "args": map[string]any{"userFileIds": []string{"f1"}}},
				}}}
			}
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.srv.URL, bytes.NewReader(raw))
			require.NoError(t, err)
			req.Header.Set("X-Test-User", f.userA)
			res, err := f.srv.Client().Do(req)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, res.StatusCode)
			require.Empty(t, res.Header.Get("X-Chat-Turn-Id"))
			require.Equal(t, "text/event-stream", res.Header.Get("Content-Type"))
			defer func() { _ = res.Body.Close() }()
			var wire string
			if name == "disconnect" {
				wire = readFlagOffCancellationPrefix(t, res.Body)
				cancel()
				require.Eventually(t, func() bool {
					var status string
					err := f.pool.QueryRow(t.Context(), "SELECT status FROM agent_runs WHERE user_id = $1", f.userA).Scan(&status)
					return err == nil && status == "cancelled"
				}, 5*time.Second, 20*time.Millisecond)
			} else {
				raw, err := io.ReadAll(res.Body)
				require.NoError(t, err)
				wire = string(raw)
			}
			wire = normalizeAgentGolden(wire)
			path := filepath.Join("testdata", "legacy_agent_sse", name+".sse")
			want, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, string(want), wire)
		})
	}
}

func normalizeAgentGolden(wire string) string {
	ids := map[string]string{}
	wire = agentGoldenUUID.ReplaceAllStringFunc(wire, func(s string) string {
		if id, ok := ids[s]; ok {
			return id
		}
		id := "00000000-0000-4000-8000-" + strconv.FormatInt(int64(len(ids)+100000000000), 10)
		ids[s] = id
		return id
	})
	wire = agentGoldenMillis.ReplaceAllString(wire, "${1}1000000000000")
	return agentGoldenExpiry.ReplaceAllString(wire, `"expiresAt":"2001-09-09T01:46:40Z"`)
}

// The provider cannot complete until the HTTP request is cancelled. The
// oracle is the byte-for-byte prefix including the first text frame.
type flagOffBlockingProvider struct{ agentFakeClient }

func (*flagOffBlockingProvider) StreamChatCompletion(ctx context.Context, _ ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	chunks := make(chan ai.StreamChunk, 1)
	chunks <- ai.StreamChunk{Content: "Erster Teil. "}
	safego.GoCtx(ctx, func() {
		<-ctx.Done()
		close(chunks)
	})
	return chunks, nil
}

func readFlagOffCancellationPrefix(t *testing.T, body io.Reader) string {
	t.Helper()
	r := bufio.NewReader(body)
	var prefix strings.Builder
	for {
		frame, err := r.ReadString('\n')
		require.NoError(t, err)
		prefix.WriteString(frame)
		if strings.Contains(frame, `"delta":"Erster Teil. "`) {
			trailing, err := r.ReadString('\n')
			require.NoError(t, err)
			require.Equal(t, "\n", trailing)
			prefix.WriteString(trailing)
			return prefix.String()
		}
	}
}
