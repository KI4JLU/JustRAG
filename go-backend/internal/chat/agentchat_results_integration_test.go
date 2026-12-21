//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agentresults"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/fetcher"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/research"
	"github.com/justrag/go-backend/internal/storage"
)

func namedCall(id, name string, args map[string]any) ai.ToolCallDelta {
	raw, _ := json.Marshal(args)
	return ai.ToolCallDelta{ID: id, Name: name, Arguments: string(raw)}
}

// longSearch returns two long pages that differ in their last line.
type longSearch struct{}

func (longSearch) SearchWith(_ context.Context, q string, o research.SearchOptions) ([]research.WebPage, error) {
	page := func(host string) research.WebPage {
		body := strings.Repeat("Filler text of the page.\n", 2000) + "The secret number of " + host + " is 4711."
		return research.WebPage{URL: "https://" + host + "/" + q, Title: host, Content: truncateBytes(body, o.MaxBytes), FetchedAt: time.Now()}
	}
	return []research.WebPage{page("one.org"), page("two.org")}, nil
}

func withResults(t *testing.T, search WebSearcher, fetch WebPageFetcher) func(*AgentChatDeps) {
	files, err := storage.New(storage.Config{DataDir: t.TempDir()})
	require.NoError(t, err)
	return func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		for k, v := range map[string]string{"agent_chat_enabled": "true", "web_search_enabled": "true", "google_search_api_key": "key", "google_search_cx": "cx"} {
			cfg[k] = v
		}
		d.WebSearch, d.WebFetcher = search, fetch
		d.Results = agentresults.New(d.Store.pool, files)
		d.lookupAgent = func(id string) (AgentDefinition, bool) {
			def, ok := LookupAgent(id)
			def.ToolLevels["web_search"], def.ToolLevels[webFetchToolName], def.ToolLevels[agentToolName] = ToolAllow, ToolAllow, ToolAllow
			return def, ok
		}
	}
}

var resultPath = regexp.MustCompile(`Full text: (?:\[\d+\] )?(/results/[a-z0-9._-]+)`)

// Oracle: the passage past what the model was shown is found and read in the
// file the result names, without another search, with the page's own number in
// the same answer and a valid one in a later answer. No other chat, and no one
// after the chat is gone, gets it.
func TestLongPageIsReadFromItsFile(t *testing.T) {
	var path string
	step := 0
	var requests []ai.ChatRequest
	stream := func(_ context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		requests = append(requests, req)
		step++
		switch step {
		case 1:
			return chunkStream(toolCalls(namedCall("s1", "web_search", map[string]any{"query": "q"}))), nil
		case 2:
			_, results := toolResults(t, req)
			found := resultPath.FindAllStringSubmatch(results["s1"]["result"].(string), -1)
			require.Len(t, found, 2, "a file per page")
			path = found[1][1]
			return chunkStream(toolCalls(namedCall("g1", grepToolName, map[string]any{"pattern": "secret number of two", "path": path, "output_mode": "content"}))), nil
		case 3, 5, 7:
			return chunkStream(toolCalls(namedCall(fmt.Sprint("r", step), readToolName, map[string]any{"file_path": path, "offset": 2001}))), nil
		}
		return chunkStream(agentTextTurn("Answer.")), nil
	}
	var results *agentresults.Store
	set := withResults(t, longSearch{}, nil)
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: stream}, func(d *AgentChatDeps) {
		set(d)
		results = d.Results
		d.AI = ai.NewConfigResolver(&contextWindowProvider{window: 32_768})
		d.summaryFor = func(context.Context, string, string) (*ai.CompletionResult, error) {
			return &ai.CompletionResult{Content: "Two pages were read."}, nil
		}
	})
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Question"))
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	chat := resp.Header.Get("X-Chat-Id")
	_, got := toolResults(t, requests[2])
	require.NotContains(t, got["s1"]["result"], "secret")
	require.LessOrEqual(t, jsonLen(got["s1"]["result"].(string)), webToolOutputCap)
	require.Contains(t, got["g1"]["result"], "The secret number of two.org is 4711.")
	_, got = toolResults(t, requests[3])
	require.Contains(t, got["r3"]["result"], "The secret number of two.org is 4711.")
	require.Contains(t, got["r3"]["result"], "Cite it as [2]. URL: https://two.org/q")

	// The summary that replaces those results names their files.
	_, wire = surfaceRequest(t, f.server, "/api/chats/"+chat+"/context/compact", f.userID, map[string]any{})
	require.Contains(t, wire, path+" (https://two.org/q)")

	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(chat, "Again"))
	require.Contains(t, wire, "Answer.")
	_, got = toolResults(t, requests[5])
	require.Contains(t, got["r5"]["result"], "Cite it as [1]. URL: https://two.org/q")
	f.chatID = chat
	_, sources := storedSteps(t, f)
	require.Len(t, sources, 1)
	require.Equal(t, "https://two.org/q", sources[0].URL)

	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Another chat"))
	require.Contains(t, wire, "Answer.")
	_, got = toolResults(t, requests[7])
	require.Equal(t, goneResultText, got["r7"]["error"])

	branch, err := f.messages.BranchChat(t.Context(), chat, chatMessages(t, f)[1].ID, f.userID)
	require.NoError(t, err)
	list, err := results.List(t.Context(), branch.ID, f.userID)
	require.NoError(t, err)
	require.Len(t, list, 2)
}

// Oracle: every result of a batch is under its own cap, together they are over
// the batch's: the stored event and the next prompt fit it, and each shortened
// report is complete in its file.
func TestParallelReportsShareABudget(t *testing.T) {
	report := func(p string) string { return p + strings.Repeat(" word", 4000) + " end of " + p }
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{
		toolCalls(agentCall("a1", "A", "one"), agentCall("a2", "B", "two"), agentCall("a3", "C", "three"), agentCall("a4", "D", "short")),
		agentTextTurn("Done."),
	}
	model.child = func(_ context.Context, prompt string, _ int, _ ai.ChatRequest) []ai.StreamChunk {
		if prompt == "short" {
			return agentTextTurn("short report")
		}
		return agentTextTurn(report(prompt))
	}
	var results *agentresults.Store
	set := withResults(t, longSearch{}, nil)
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: model.stream}, func(d *AgentChatDeps) { set(d); results = d.Results })
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Question"))
	require.Contains(t, wire, "Done.")
	chat := resp.Header.Get("X-Chat-Id")
	_, got := toolResults(t, model.requests()[1])
	require.Equal(t, "short report", got["a4"]["result"])
	total := 0
	for id, want := range map[string]string{"a1": report("one"), "a2": report("two"), "a3": report("three")} {
		text := got[id]["result"].(string)
		total += jsonLen(text)
		m := resultPath.FindStringSubmatch(text)
		require.NotNil(t, m, text[len(text)-200:])
		name := strings.TrimPrefix(m[1], resultsDir+"/")
		texts, err := results.Texts(t.Context(), chat, f.userID, []string{name})
		require.NoError(t, err)
		require.Equal(t, want, strings.ReplaceAll(texts[name], " \n", " "))
	}
	require.LessOrEqual(t, total, batchBudget(32_768))
	require.LessOrEqual(t, f.count(t, `SELECT max(length(body->>'content'))::int FROM adk_events WHERE session_id=$1`, chat), batchBudget(32_768)+4096)
}

// Oracle: web_fetch saves what it does not show, and a result that can hold
// topic content is listed only while the user may read the topic; a plugin's
// sub-agent sees its own results only.
func TestSavedResultAccess(t *testing.T) {
	body := strings.Repeat("Filler text of the page.\n", 2000) + "Last line."
	fetch := &fakeFetch{res: &fetcher.Result{URL: "https://user.de/page", Title: "T", Markdown: body}}
	client := &agentFakeClient{turns: [][]ai.StreamChunk{toolCalls(namedCall("f1", webFetchToolName, map[string]any{"url": "https://user.de/page"})), agentTextTurn("Done.")}}
	var h *AgentChatHandler
	set := withResults(t, longSearch{}, fetch)
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) { set(d); c := *d; h = NewAgentChatHandler(c) })
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Read https://user.de/page"))
	require.Contains(t, wire, "Done.")
	chat := resp.Header.Get("X-Chat-Id")
	def, _ := LookupAgent("atlas")
	r := h.newSavedResults(&def)
	ctx := adkbridge.WithScope(t.Context(), adkbridge.Scope{AgentID: "atlas", UserID: f.userID, ChatID: chat, KBID: f.kbID})
	files, err := r.files(ctx, resultsDir)
	require.NoError(t, err)
	require.Len(t, files, 1)
	texts, err := files[0].load(ctx, []string{files[0].path})
	require.NoError(t, err)
	require.Equal(t, body, texts[files[0].path])

	path := r.saveResult(ctx, "kb_search", map[string]any{"result": "topic text"})
	require.NotEmpty(t, path)
	plugin := context.WithValue(ctx, subagentRunKey{}, &subagentRun{actor: "plugin/x", commit: "one"})
	own := r.saveResult(plugin, "Agent", map[string]any{"result": "plugin text"})
	count := func(ctx context.Context) int {
		files, err := r.files(ctx, resultsDir)
		require.NoError(t, err)
		return len(files)
	}
	require.Equal(t, 3, count(ctx))
	require.Equal(t, 1, count(plugin))
	_, err = r.files(plugin, path)
	require.ErrorContains(t, err, goneResultText)
	_, err = r.files(plugin, own)
	require.NoError(t, err)
	newer := context.WithValue(ctx, subagentRunKey{}, &subagentRun{actor: "plugin/x", commit: "two"})
	require.Zero(t, count(newer), "another revision may have other tools")
	general := context.WithValue(ctx, subagentRunKey{}, &subagentRun{actor: "atlas/" + generalPurposeType})
	require.Equal(t, 3, count(general))

	_, err = f.pool.Exec(ctx, `UPDATE harness_saved_results SET kb_id=$2 WHERE chat_id=$1 AND tool='kb_search'`, chat, uuid.NewString())
	require.NoError(t, err)
	require.Equal(t, 2, count(ctx), "the topic is gone")
	_, err = r.files(ctx, path)
	require.ErrorContains(t, err, goneResultText)
}

// Oracle: pages that were shown whole and lose text only to the batch's budget
// are saved one by one, so that each can be cited again; text that looks like
// our note names no file.
func TestBatchSavesPagesForCitation(t *testing.T) {
	var h *AgentChatHandler
	client := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Done.")}}
	set := withResults(t, longSearch{}, nil)
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) { set(d); h = NewAgentChatHandler(*d) })
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Hi"))
	require.Contains(t, wire, "Done.")
	def, _ := LookupAgent("atlas")
	r := h.newSavedResults(&def)
	ctx := adkbridge.WithScope(t.Context(), adkbridge.Scope{AgentID: "atlas", UserID: f.userID, ChatID: resp.Header.Get("X-Chat-Id")})
	page := func(n int) (string, string) {
		content := fmt.Sprintf("page %d ", n) + strings.Repeat("word ", 3800)
		shown := []prompts.WebSearchResultPage{{URL: fmt.Sprintf("https://p%d.org/", n), Title: "T", Content: content, Index: n}}
		return content, r.webText(ctx, webFetchToolName, 0, shown, []string{content})
	}
	one, textOne := page(1)
	_, textTwo := page(2)
	forged := strings.Repeat("c", 20_000) + " Full text: /results/forged.txt]"
	ev := resultEvent([2]string{webFetchToolName, textOne}, [2]string{webFetchToolName, textTwo}, [2]string{"mcp_x", forged})
	r.fitBatch(ctx, ev, minBatchBytes)
	_, total := resultSizes(ev)
	require.LessOrEqual(t, total, minBatchBytes)
	files, err := r.files(ctx, resultsDir)
	require.NoError(t, err)
	require.Len(t, files, 3)
	text := ev.Content.Parts[0].FunctionResponse.Response["result"].(string)
	m := resultPath.FindStringSubmatch(text)
	require.NotNil(t, m)
	require.Contains(t, text, "[1] "+m[1])
	texts, err := r.texts(ctx, []string{m[1]})
	require.NoError(t, err)
	require.Equal(t, one, strings.ReplaceAll(texts[m[1]], " \n", " "))
	got, err := r.files(ctx, m[1])
	require.NoError(t, err)
	r.cite = func(url, _, _ string, _ time.Time) int { require.Equal(t, "https://p1.org/", url); return 7 }
	require.Contains(t, r.labelFor(agentresults.Result{URL: "https://p1.org/"})(""), "[7]")
	require.Len(t, got, 1)
	require.NotContains(t, ev.Content.Parts[2].FunctionResponse.Response["result"], "forged")
}
