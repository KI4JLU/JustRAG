package chat

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func TestContextViewTotal(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	event := func(second, promptTokens int, text string) *session.Event {
		ev := transcriptEvent("", "answer", genai.RoleModel, text, base.Add(time.Duration(second)*time.Second))
		if promptTokens > 0 {
			ev.UsageMetadata = &genai.GenerateContentResponseUsageMetadata{PromptTokenCount: int32(promptTokens)}
		}
		return ev
	}
	card := func(second int) []contextCard {
		return []contextCard{{At: base.Add(time.Duration(second) * time.Second)}}
	}
	approval := event(2, 0, "")
	approval.Content.Parts = []*genai.Part{{FunctionCall: &genai.FunctionCall{Name: "adk_request_confirmation", Args: map[string]any{"code": strings.Repeat("x", 4000)}}}}
	web := event(2, 100, "")
	web.Author = webAnswerAgent
	const window = 229_376
	for name, tc := range map[string]struct {
		events []*session.Event
		cards  []contextCard
		prefix *[2]int
		window int
		used   int
	}{
		"reported count":              {events: []*session.Event{event(1, 84_014, "answer")}, window: window, used: 37},
		"latest count wins":           {events: []*session.Event{event(1, 200_000, "first"), event(2, 84_014, "second")}, window: window, used: 37},
		"later events are estimated":  {events: []*session.Event{event(1, 1000, "answer"), event(2, 0, strings.Repeat("x", 4000))}, window: 4000, used: 50},
		"the reply itself is not":     {events: []*session.Event{event(1, 1000, strings.Repeat("x", 4000))}, window: 4000, used: 25},
		"approvals stay out":          {events: []*session.Event{event(1, 1000, "answer"), approval}, window: 4000, used: 25},
		"web answers do not report":   {events: []*session.Event{event(1, 1000, "answer"), web}, window: 4000, used: 25},
		"no count yet":                {events: []*session.Event{event(1, 0, strings.Repeat("x", 4000))}, window: 4000, used: 25},
		"count before the compaction": {events: []*session.Event{event(1, 3900, strings.Repeat("x", 4000))}, cards: card(2), window: 4000, used: 25},
		"count after the compaction":  {events: []*session.Event{event(1, 3900, "old"), event(3, 2000, "new")}, cards: card(2), window: 4000, used: 50},
		"more than the window":        {events: []*session.Event{event(1, 9000, "answer")}, prefix: &[2]int{30, 10}, window: 4000, used: 100},
		"count without visible text":  {events: []*session.Event{event(1, 1000, "")}, window: 4000, used: 25},
		"empty thread":                {window: 4000, used: 0},
	} {
		t.Run(name, func(t *testing.T) {
			v := buildContextView(contextSnapshot{events: tc.events, cards: tc.cards, prefix: tc.prefix}, contextSettings{window: tc.window}, "", true)
			require.Equal(t, tc.used, v.Used)
			require.Equal(t, 100-tc.used, v.Shares.Free)
			require.Equal(t, 100, v.Shares.Instructions+v.Shares.History+v.Shares.KB+v.Shares.Tools+v.Shares.Free)
		})
	}
}

// The character weights only split the reported total.
func TestContextViewSplitsReportedTotal(t *testing.T) {
	ev := transcriptEvent("", "answer", genai.RoleModel, strings.Repeat("x", 200), time.Unix(1, 0))
	ev.UsageMetadata = &genai.GenerateContentResponseUsageMetadata{PromptTokenCount: 2000}
	v := buildContextView(contextSnapshot{prefix: &[2]int{100, 100}, events: []*session.Event{ev}}, contextSettings{window: 4000}, "", true)
	require.Equal(t, contextShares{Instructions: 13, History: 25, KB: 12, Free: 50}, v.Shares)
}

// ADK's trigger reads the events Get returns.
func TestCompactorGetDropsMisleadingCounts(t *testing.T) {
	ctx := t.Context()
	store := session.InMemoryService()
	created, err := store.Create(ctx, &session.CreateRequest{AppName: agentChatApp, UserID: "u", SessionID: "s"})
	require.NoError(t, err)
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	for i, author := range []string{"answer", "", "answer", webAnswerAgent} {
		ev := transcriptEvent(strconv.Itoa(i), author, genai.RoleModel, "text", base.Add(time.Duration(i)*time.Second))
		ev.Content.Parts = append(ev.Content.Parts, &genai.Part{Text: "thinking", Thought: true})
		ev.UsageMetadata = &genai.GenerateContentResponseUsageMetadata{PromptTokenCount: 1000}
		if author == "" {
			ev.Author, ev.Actions.Compaction = "user", &session.EventCompaction{CompactedContent: genai.NewContentFromText("summary", genai.RoleModel)}
		}
		require.NoError(t, store.AppendEvent(ctx, created.Session, ev))
	}
	resp, err := (&agentCompactor{Service: store}).Get(ctx, &session.GetRequest{AppName: agentChatApp, UserID: "u", SessionID: "s"})
	require.NoError(t, err)
	var counts, thoughts []bool
	for ev := range resp.Session.Events().All() {
		counts = append(counts, ev.UsageMetadata != nil)
		thoughts = append(thoughts, ev.Content.Parts[1].Text != "")
		require.Equal(t, "text", ev.Content.Parts[0].Text)
	}
	require.Equal(t, []bool{false, true, true, false}, counts)
	require.Equal(t, []bool{false, true, true, true}, thoughts)
}
