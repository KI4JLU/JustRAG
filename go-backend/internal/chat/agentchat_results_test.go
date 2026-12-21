package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/agui"
)

func resultEvent(results ...[2]string) *session.Event {
	ev := &session.Event{}
	ev.Content = &genai.Content{Role: genai.RoleUser}
	for _, r := range results {
		ev.Content.Parts = append(ev.Content.Parts, &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: r[0], Name: r[0], Response: map[string]any{"result": r[1]}}})
	}
	return ev
}

func resultSizes(ev *session.Event) (sizes []int, total int) {
	for _, p := range ev.Content.Parts {
		raw, _ := json.Marshal(p.FunctionResponse.Response)
		sizes = append(sizes, len(raw))
		total += len(raw)
	}
	return sizes, total
}

// Oracle: the batch fits its budget, only the largest results lost text, the
// event's own maps stay as they were, and a batch that fits is not touched.
func TestFitBatchShortensTheLargest(t *testing.T) {
	var r *savedResults
	small, big := strings.Repeat("s", 5000), strings.Repeat("b", 30_000)
	ev := resultEvent([2]string{"kb_search", small}, [2]string{"Agent", big}, [2]string{"code_exec", big}, [2]string{readToolName, big}, [2]string{"web_search", "<<<\n" + big + "\n>>>"})
	before := ev.Content.Parts[1].FunctionResponse.Response
	r.fitBatch(t.Context(), ev, 60_000)
	sizes, total := resultSizes(ev)
	require.LessOrEqual(t, total, 60_000)
	require.Greater(t, total, 58_000, "the budget is used")
	require.Equal(t, small, ev.Content.Parts[0].FunctionResponse.Response["result"])
	for _, n := range sizes[1:] {
		require.InDelta(t, sizes[1], n, 50)
	}
	require.Equal(t, big, before["result"])
	require.Equal(t, "Agent", ev.Content.Parts[1].FunctionResponse.ID)
	require.Contains(t, ev.Content.Parts[3].FunctionResponse.Response["result"], "Call the tool again on its own")

	fits := resultEvent([2]string{"Agent", big}, [2]string{"Agent", big})
	want := fits.Content
	r.fitBatch(t.Context(), fits, 60_100)
	require.Same(t, want, fits.Content)
}

// Oracle: an answer of the user is never cut, and an approval request is no
// result.
func TestFitBatchLeavesAnswersAndApprovals(t *testing.T) {
	var r *savedResults
	big := strings.Repeat("b", 30_000)
	ev := resultEvent([2]string{agui.UserQuestionTool, big}, [2]string{"Agent", big}, [2]string{"code_exec", big}, [2]string{toolconfirmation.FunctionCallName, big})
	r.fitBatch(t.Context(), ev, 50_000)
	require.Equal(t, big, ev.Content.Parts[0].FunctionResponse.Response["result"])
	require.Equal(t, big, ev.Content.Parts[3].FunctionResponse.Response["result"])
	sizes, _ := resultSizes(ev)
	require.LessOrEqual(t, sizes[0]+sizes[1]+sizes[2], 50_000)
}

func TestBatchBudget(t *testing.T) {
	require.Equal(t, 32<<10, batchBudget(4096))
	require.Equal(t, 131_072, batchBudget(131_072))
	require.Equal(t, 200_000, batchBudget(1_000_000))
}

// Oracle: many results fit as well, and one result next to a long answer of
// the user.
func TestFitBatchFitsManyAndOne(t *testing.T) {
	var r *savedResults
	big := strings.Repeat("b", 8000)
	var many [][2]string
	for range 20 {
		many = append(many, [2]string{"mcp_x", big})
	}
	ev := resultEvent(many...)
	r.fitBatch(t.Context(), ev, minBatchBytes)
	_, total := resultSizes(ev)
	require.LessOrEqual(t, total, minBatchBytes)

	many = many[:0]
	for range 100 {
		many = append(many, [2]string{readToolName, big}, [2]string{"web_search", big})
	}
	ev = resultEvent(many...)
	r.fitBatch(t.Context(), ev, minBatchBytes)
	_, total = resultSizes(ev)
	require.LessOrEqual(t, total, minBatchBytes)

	ev = resultEvent([2]string{agui.UserQuestionTool, strings.Repeat("a", 20_000)}, [2]string{"Agent", strings.Repeat("b", 30_000)})
	r.fitBatch(t.Context(), ev, minBatchBytes)
	_, total = resultSizes(ev)
	require.LessOrEqual(t, total, minBatchBytes)
}

// Oracle: a shortened web result closes its page block before our note.
func TestShortenedWebResultClosesItsPage(t *testing.T) {
	out := shortenedWith("web_search", map[string]any{"result": "[1]\n<<<\n" + strings.Repeat("p", 9000) + "\n>>>\n"}, 4000, []string{"[Full text: /results/a.txt]"})
	text := out["result"].(string)
	require.Equal(t, strings.Count(text, "<<<"), strings.Count(text, ">>>"))
	require.True(t, strings.HasSuffix(text, "\n>>>\n[Full text: /results/a.txt]"))
	require.LessOrEqual(t, jsonLen(text), 4000)
}

// Oracle: the same long result counts as a repetition, though each copy of it
// has a file of its own; another address is another result.
func TestSavedCopiesCountAsRepetition(t *testing.T) {
	r := &savedResults{issued: map[string]bool{"/results/aaa.txt": true, "/results/bbb.txt": true}}
	out := func(p string) map[string]any { return r.withoutPaths(map[string]any{"result": "see " + p}) }
	require.Equal(t, out("/results/aaa.txt"), out("/results/bbb.txt"))
	require.NotEqual(t, out("https://example.org/results/1"), out("https://example.org/results/2"))
}

// Oracle: files of two directories are each read by their own loader.
func TestFileContentsKeepsLoadersApart(t *testing.T) {
	loader := func(root string) func(context.Context, []string) (map[string]string, error) {
		return func(_ context.Context, paths []string) (map[string]string, error) {
			out := map[string]string{}
			for _, p := range paths {
				require.True(t, strings.HasPrefix(p, root), p)
				out[p] = "text of " + p
			}
			return out, nil
		}
	}
	c := &fileContents{files: []agentFile{{path: "/results/a", load: loader("/results/")}, {path: "/workspace/b", load: loader("/workspace/")}, {path: "/workspace/c", load: loader("/workspace/")}}}
	for i, f := range c.files {
		text, ok, err := c.at(t.Context(), i)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "text of "+f.path, text)
	}
}

func TestResultText(t *testing.T) {
	require.Equal(t, "plain", resultText(map[string]any{"result": "plain"}))
	require.Equal(t, "out\n\n[Other fields of the result]\n{\n  \"exit\": 1\n}\n", resultText(map[string]any{"result": "out", "exit": 1}))
	require.Equal(t, "{\n  \"rows\": [\n    \"<a>\"\n  ]\n}\n", resultText(map[string]any{"rows": []string{"<a>"}}))
}

// Oracle: a note that does not fit gives way to a shorter one, never to a
// result over its limit.
func TestShortenedWithPicksAFittingNote(t *testing.T) {
	big := map[string]any{"result": strings.Repeat("x", 5000)}
	notes := []string{"[" + strings.Repeat("long ", 100) + "]", "[short]"}
	for limit, want := range map[int]string{1000: notes[0], 300: notes[1]} {
		out := shortenedWith("web_search", big, limit, notes)
		raw, err := json.Marshal(out)
		require.NoError(t, err)
		require.LessOrEqual(t, len(raw), limit)
		require.True(t, strings.HasSuffix(out["result"].(string), want))
	}
}
