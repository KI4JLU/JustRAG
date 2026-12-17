package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
)

// Oracle: Claude's AskUserQuestion input, with its extra optional fields
// ignored and a long header cut instead of refused.
func TestParseAgentQuestions(t *testing.T) {
	got, err := parseAgentQuestions(json.RawMessage(`{"answers":{},"annotations":{"x":1},"metadata":{"source":"remember"},
		"questions":[{"question":" Welcher Zeitraum? ","header":"Veröffentlichung","multiSelect":false,"note":1,
		"options":[{"label":" 2025 (Empfohlen)","description":"neu"},{"label":"2024","description":"","preview":"  a[1]\n b"}]}]}`))
	require.NoError(t, err)
	require.Equal(t, []AgentQuestion{{Question: "Welcher Zeitraum?", Header: "Veröffentli…", Options: []AgentQuestionOption{
		{Label: "2025 (Empfohlen)", Description: "neu"}, {Label: "2024", Preview: "  a[1]\n b"}}}}, got)
	require.Len(t, []rune(got[0].Header), maxQuestionHeaderRunes)

	q := func(question string, labels ...string) string {
		opts := make([]map[string]string, len(labels))
		for i, l := range labels {
			opts[i] = map[string]string{"label": l, "description": "d"}
		}
		b, _ := json.Marshal(map[string]any{"question": question, "header": "h", "options": opts})
		return string(b)
	}
	list := func(qs ...string) string { return `{"questions":[` + strings.Join(qs, ",") + `]}` }
	for name, raw := range map[string]string{
		"no list":            `{}`,
		"other key case":     `{"questions":[{"Question":"secret","options":[{"label":"a"},{"label":"b"}]}]}`,
		"not a list":         `{"questions":"secret"}`,
		"none":               list(),
		"five":               list(q("1", "a", "b"), q("2", "a", "b"), q("3", "a", "b"), q("4", "a", "b"), q("5", "a", "b")),
		"same question":      list(q("secret", "a", "b"), q("secret ", "a", "b")),
		"one option":         list(q("secret", "a")),
		"five options":       list(q("secret", "a", "b", "c", "d", "e")),
		"same label":         list(q("x", "secret", " secret")),
		"blank label":        list(q("secret", "a", " ")),
		"blank question":     list(q(" ", "secret", "b")),
		"long question":      list(q(strings.Repeat("ä", maxQuestionRunes+1), "a", "b")),
		"long label":         list(q("x", strings.Repeat("ä", maxOptionLabelRunes+1), "b")),
		"citation in label":  list(q("x", "secret [1]", "b")),
		"citation in prompt": list(q("secret [1, 2]?", "a", "b")),
		"NUL":                list(q("secret\x00", "a", "b")),
	} {
		_, err := parseAgentQuestions(json.RawMessage(raw))
		require.Error(t, err, name)
		require.NotContains(t, err.Error(), "secret", name+": the error text names no content")
	}
	_, err = parseAgentQuestions(json.RawMessage(list(q(strings.Repeat("ä", maxQuestionRunes), strings.Repeat("ä", maxOptionLabelRunes), "b"))))
	require.NoError(t, err, "bounds count characters, not bytes")
}

var askedQuestions = []AgentQuestion{
	{Question: "Welcher Zeitraum?", Options: []AgentQuestionOption{{Label: "2024"}, {Label: "2025"}}},
	{Question: "Welche Quellen?", MultiSelect: true, Options: []AgentQuestionOption{{Label: "Web"}, {Label: "Thema"}, {Label: "Skills"}}},
}

// Oracle: the answers the card's data model can hold: one per question, in
// order, only offered labels, at most one option for a single choice.
func TestCheckAnswers(t *testing.T) {
	check := func(raw string) (map[string]string, bool) {
		return checkAnswers(askedQuestions, json.RawMessage(raw))
	}
	got, ok := check(`{"answers":[{"selected":["2025"],"other":""},{"selected":["Thema","Web"],"other":" Bibliothek "}]}`)
	require.True(t, ok)
	require.Equal(t, map[string]string{"Welcher Zeitraum?": "2025", "Welche Quellen?": "Web, Thema, Bibliothek"}, got)
	got, ok = check(`{"answers":[{"selected":[],"other":"seit 1607"},{"selected":["Web"]}]}`)
	require.True(t, ok)
	require.Equal(t, "seit 1607", got["Welcher Zeitraum?"])
	got, ok = check(`{"answers":[{"selected":["2024"],"other":"nur das zweite Halbjahr"},{"selected":["Web"]}]}`)
	require.True(t, ok)
	require.Equal(t, "2024, nur das zweite Halbjahr", got["Welcher Zeitraum?"], "the own text adds to the choice")

	const sources = `{"selected":["Web"]}`
	for name, raw := range map[string]string{
		"nothing":           ``,
		"null":              `null`,
		"one missing":       `{"answers":[{"selected":["2025"]}]}`,
		"one too many":      `{"answers":[{"selected":["2025"]},` + sources + `,` + sources + `]}`,
		"wrong order":       `{"answers":[` + sources + `,{"selected":["2025"]}]}`,
		"unknown label":     `{"answers":[{"selected":["2023"]},` + sources + `]}`,
		"two for one":       `{"answers":[{"selected":["2024","2025"]},` + sources + `]}`,
		"empty":             `{"answers":[{"selected":[],"other":"  "},` + sources + `]}`,
		"label twice":       `{"answers":[{"selected":["2025"]},{"selected":["Web","Web"]}]}`,
		"too long":          `{"answers":[{"other":"` + strings.Repeat("ä", maxOtherAnswerRunes+1) + `"},` + sources + `]}`,
		"client questions":  `{"questions":[],"answers":[{"selected":["2025"]},` + sources + `]}`,
		"approval mixed in": `{"approved":true,"answers":[{"selected":["2025"]},` + sources + `]}`,
	} {
		_, ok := check(raw)
		require.False(t, ok, name)
	}
}

// cardAction is the A2UI message the renderer sends for a click on the card.
func cardAction(surface, name string, context any) map[string]any {
	return map[string]any{"version": "1.0", "action": map[string]any{"name": name, "surfaceId": surface,
		"sourceComponentId": name, "timestamp": "2026-12-16T09:00:00Z", "context": context}}
}

// Oracle: the stored pause decides what an entry is. An answer never
// approves a tool, and an approval never answers a question.
func TestBindQuestionAnswers(t *testing.T) {
	stored, err := json.Marshal(askedQuestions[:1])
	require.NoError(t, err)
	parent := adkbridge.Run{Interrupts: []adkbridge.OpenInterrupt{
		{ID: "a", Reason: "tool_approval", Tool: "code_exec"},
		{ID: "q", Reason: agui.UserQuestionReason, Tool: agui.UserQuestionTool, ToolCallID: "c1", Questions: stored},
	}}
	context := map[string]any{"answers": []any{map[string]any{"selected": []any{"2025"}, "other": ""}}}
	answer := cardAction("q", "answer", context)
	bind := func(status types.ResumeStatus, toTool, toQuestion any) (map[string]any, error) {
		part := func(id string) *genai.Part {
			return &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: id, Name: toolconfirmation.FunctionCallName, Response: map[string]any{"confirmed": true}}}
		}
		msg := &genai.Content{Parts: []*genai.Part{part("q"), part("a")}}
		err := bindQuestionAnswers(parent, []types.ResumeEntry{
			{InterruptID: "q", Status: status, Payload: toQuestion},
			{InterruptID: "a", Status: types.ResumeStatusResolved, Payload: toTool}}, msg)
		return msg.Parts[0].FunctionResponse.Response, err
	}
	approve := map[string]any{"approved": true}
	resp, err := bind(types.ResumeStatusResolved, approve, answer)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"confirmed": true, "tool": agui.UserQuestionTool, "call_id": "c1",
		"payload": map[string]any{"answers": map[string]string{"Welcher Zeitraum?": "2025"}}}, resp)
	for status, payload := range map[types.ResumeStatus]any{
		types.ResumeStatusCancelled: nil,
		types.ResumeStatusResolved:  cardAction("q", "skip", map[string]any{}),
	} {
		resp, err = bind(status, approve, payload)
		require.NoError(t, err)
		require.Equal(t, false, resp["confirmed"])
		require.NotContains(t, resp, "payload")
	}
	_, err = bind(types.ResumeStatusResolved, answer, answer)
	require.Error(t, err, "an answer is no approval")
	old := cardAction("q", "answer", context)
	old["version"] = "0.9"
	for name, payload := range map[string]any{
		"approval": approve, "nothing": nil, "no message": context, "other version": old,
		"empty": cardAction("q", "answer", map[string]any{}), "other surface": cardAction("a", "answer", context), "other action": cardAction("q", "approve", context),
	} {
		_, err = bind(types.ResumeStatusResolved, approve, payload)
		require.ErrorIs(t, err, errInvalidAnswer, name)
	}
	_, err = bind("later", approve, answer)
	require.ErrorIs(t, err, errInvalidAnswer)
}

func TestQuestionToolRun(t *testing.T) {
	newCtx := func(c *toolconfirmation.ToolConfirmation) *fakeApprovalContext {
		return &fakeApprovalContext{StrictContextMock: agent.NewStrictContextMock(context.Background()), confirmation: c}
	}
	args := map[string]any{"questions": []any{map[string]any{"question": "Wer?", "header": "Wer", "multiSelect": false,
		"options": []any{map[string]any{"label": "a", "description": ""}, map[string]any{"label": "b", "description": ""}}}}}
	ctx := newCtx(nil)
	_, err := (&questionTool{}).Run(ctx, args)
	require.ErrorIs(t, err, tool.ErrConfirmationRequired)
	require.Len(t, ctx.requested.(map[string]any)["questions"], 1)

	answered := &toolconfirmation.ToolConfirmation{Confirmed: true, Payload: map[string]any{"answers": map[string]any{"Wer?": "a"}}}
	want := map[string]any{"answers": map[string]string{"Wer?": "a"}}
	for _, q := range []*questionTool{{}, {resumeOnly: true}} {
		out, err := q.Run(newCtx(answered), args)
		require.NoError(t, err)
		require.Equal(t, want, out, "blocked since: the answer still counts")
	}
	out, err := (&questionTool{}).Run(newCtx(&toolconfirmation.ToolConfirmation{}), args)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"result": questionSkippedText}, out)

	ctx = newCtx(nil)
	out, err = (&questionTool{resumeOnly: true}).Run(ctx, args)
	require.NoError(t, err)
	require.Contains(t, out, "error", "a blocked tool asks nothing")
	require.Nil(t, ctx.requested)
	require.Nil(t, (&questionTool{resumeOnly: true}).Declaration())
	out, err = (&questionTool{}).Run(newCtx(nil), map[string]any{})
	require.NoError(t, err)
	require.Contains(t, out, "error")
}

// The longest answer is never cut: a cut result would lose its shape.
func TestQuestionAnswerFitsOutputCap(t *testing.T) {
	answers := map[string]string{}
	for i := range maxQuestions {
		answers[strings.Repeat("<", maxQuestionRunes-1)+string(rune('0'+i))] = strings.Repeat("<", maxQuestionOptions*(maxOptionLabelRunes+2)+maxOtherAnswerRunes)
	}
	result := map[string]any{"answers": answers}
	require.Equal(t, result, boundedToolOutput(agui.UserQuestionTool, result))
}

// A sub-agent never gets the tool, also not one whose definition lists it.
func TestSubagentGetsNoQuestionTool(t *testing.T) {
	send := (&AgentChatHandler{d: AgentChatDeps{Store: &PGStore{}}}).sendFileToolFor(nil)
	tools, names := childTools([]tool.Tool{&questionTool{}, send, todoWriteTool(&todoAllowance{})}, []string{agui.UserQuestionTool, sendFileToolName, todoWriteToolName})
	require.Len(t, tools, 1)
	require.Equal(t, []string{todoWriteToolName}, names)
}

// Only allow and block can be saved; a stored ask level reads as allow.
func TestQuestionToolLevels(t *testing.T) {
	def, ok := LookupAgent("atlas")
	require.True(t, ok)
	require.Equal(t, ToolAllow, def.ToolLevel(agui.UserQuestionTool))
	body := func(l ToolLevel) string {
		return `{"name":"a","description":"","max_steps":null,"availability":"all","tools":{"AskUserQuestion":"` + string(l) + `"}}`
	}
	for level, want := range map[ToolLevel]ToolLevel{ToolAllow: ToolAllow, ToolBlock: ToolBlock, ToolAsk: ToolAllow, ToolAskChat: ToolAllow} {
		_, err := decodeAgentSettings(strings.NewReader(body(level)), def)
		require.Equal(t, level != want, err != nil, level)
		def.ToolLevels[agui.UserQuestionTool] = level
		require.Equal(t, want, def.ToolLevel(agui.UserQuestionTool))
	}
}

// Oracle: a reader without citations sees the questions and the own answers
// on the wire, also when the call was made by the paused run, and the same
// as the stored steps give them.
func TestQuestionCitationFilter(t *testing.T) {
	args := `{"questions":[{"question":"Wer? [1]","options":[{"label":"geheim"}]}]}`
	filter := newAgentChatCitationFilter()
	filter(events.NewToolCallStartEvent("c", agui.UserQuestionTool))
	out := filter(events.NewToolCallArgsEvent("c", args))
	require.JSONEq(t, `{"questions":[{"question":"Wer?"}]}`, out[0].(*events.ToolCallArgsEvent).Delta)

	var b answerStepBuilder
	b.add("part", json.RawMessage(`{"functionCall":{"id":"c","name":"AskUserQuestion","args":`+args+`}}`))
	require.Equal(t, []string{"Wer?"}, redactTrajectory(b.steps[0], nil).Questions)

	msg := &genai.Content{Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{Name: toolconfirmation.FunctionCallName,
		Response: map[string]any{"tool": agui.UserQuestionTool, "call_id": "c"}}}}}
	filter = newAgentChatCitationFilter()
	for _, ev := range answeredQuestions(msg) {
		filter(ev)
	}
	result := func(id, content string) string {
		return filter(events.NewToolCallResultEvent("m", id, content))[0].(*events.ToolCallResultEvent).Content
	}
	require.JSONEq(t, `{"answers":{"Wer?":"ich [2]"}}`, result("c", `{"answers":{"Wer?":"ich [2]"}}`))
	require.Equal(t, "{}", result("other", `{"answers":{"Wer?":"geheim"}}`), "an unknown call stays hidden")
	b.add("part", json.RawMessage(`{"functionResponse":{"id":"c","name":"AskUserQuestion","response":{"answers":{"Wer?":"ich [2]"}}}}`))
	require.Equal(t, map[string]string{"Wer?": "ich [2]"}, redactTrajectory(b.steps[1], nil).Answers)
}

// An answered question passes a spent tool budget; a new one does not.
func TestQuestionAnswerPassesToolBudget(t *testing.T) {
	ctx := &fakeApprovalContext{StrictContextMock: agent.NewStrictContextMock(context.Background())}
	b := &toolCallBudget{max: 1, used: 1}
	out, err := b.beforeTool(ctx, &questionTool{}, nil)
	require.NoError(t, err)
	require.Contains(t, out, "error")
	ctx.confirmation = &toolconfirmation.ToolConfirmation{}
	out, err = b.beforeTool(ctx, &questionTool{}, nil)
	require.NoError(t, err)
	require.Nil(t, out)
}

// A confirmation the model forged never becomes a card.
func TestForgedQuestionPause(t *testing.T) {
	for _, questions := range []any{nil, "x", map[string]any{"a": 1}, []any{map[string]any{"question": "Wer?"}}} {
		entry := adkbridge.OpenInterrupt{Reason: agui.UserQuestionReason}
		require.Error(t, bindQuestionInterrupt(&entry, types.Metadata{"questions": questions}, "de"))
	}
	metadata := types.Metadata{"questions": []any{map[string]any{"question": "Wer?", "Options": []any{map[string]any{"label": "a"}, map[string]any{"label": "b"}}}}}
	entry := adkbridge.OpenInterrupt{ID: "q", Reason: agui.UserQuestionReason}
	require.NoError(t, bindQuestionInterrupt(&entry, metadata, "de"))
	var stored []AgentQuestion
	require.NoError(t, json.Unmarshal(entry.Questions, &stored))
	require.Len(t, stored[0].Options, 2)
	require.Equal(t, types.Metadata{a2uiOperationsKey: questionSurface("q", stored, "de")}, metadata, "the client gets what was checked, nothing else")
}
