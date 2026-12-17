package chat

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"
)

type contextCounts struct {
	Messages int `json:"messages"`
	Files    int `json:"files"`
	Sources  int `json:"sources"`
	// Estimated size of the summarised events and of their summary, at four
	// characters per token. Zero on older cards.
	TokensBefore int `json:"tokensBefore,omitempty"`
	TokensAfter  int `json:"tokensAfter,omitempty"`
}

type contextCard struct {
	ID      string        `json:"id"`
	At      time.Time     `json:"at"`
	Through time.Time     `json:"through"`
	Summary string        `json:"summary,omitempty"`
	Counts  contextCounts `json:"counts"`
}

type contextShares struct {
	Instructions int `json:"instructions"`
	History      int `json:"history"`
	KB           int `json:"kb"`
	Tools        int `json:"tools"`
	Free         int `json:"free"`
}

type contextView struct {
	Used        int           `json:"usedPercent"`
	Threshold   int           `json:"thresholdPercent"`
	Enabled     bool          `json:"enabled"`
	Shares      contextShares `json:"shares"`
	Messages    int           `json:"messageCount"`
	Calls       int           `json:"toolCallCount"`
	ToolUse     []contextTool `json:"toolUse"`
	Compactions []contextCard `json:"compactions"`
}

// contextTool is one tool the agent called in the thread, and how often.
type contextTool struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func covers(r *session.EventCompaction, ev *session.Event) bool {
	if ev.Timestamp.Before(r.StartTimestamp) || ev.Timestamp.After(r.EndTimestamp) {
		return false
	}
	return !slices.ContainsFunc(r.ExcludedEvents, func(ref session.EventRef) bool {
		return ref.InvocationID == ev.InvocationID && ref.Timestamp.Equal(ev.Timestamp)
	})
}

func isConversationMessage(ev *session.Event) bool {
	if ev.Content == nil {
		return false
	}
	return (ev.Author == "user" || ev.Content.Role == genai.RoleModel) && slices.ContainsFunc(ev.Content.Parts, func(p *genai.Part) bool { return p != nil && !p.Thought && strings.TrimSpace(p.Text) != "" })
}

func compactionCard(ev *session.Event, prior []*session.Event) contextCard {
	r := ev.Actions.Compaction
	card := contextCard{ID: ev.ID, At: ev.Timestamp, Through: r.EndTimestamp, Summary: contentTextOf(r.CompactedContent)}
	files, sources := map[string]bool{}, map[string]bool{}
	before := 0
	for _, e := range prior {
		if e.Actions.Compaction != nil || !covers(r, e) {
			continue
		}
		before += eventRunes(e)
		if isConversationMessage(e) {
			card.Counts.Messages++
		}
		invocation, _ := e.CustomMetadata[contextSourceInvocation].(string)
		if invocation == "" {
			invocation = e.InvocationID
		}
		for _, src := range contextSources(e) {
			files[contextFileKey(src)] = true
			sources[invocation+"\x00"+strconv.Itoa(src.Index)+"\x00"+contextFileKey(src)] = true
		}
	}
	card.Counts.Files, card.Counts.Sources = len(files), len(sources)
	card.Counts.TokensBefore, card.Counts.TokensAfter = runeTokens(before), runeTokens(utf8.RuneCountInString(card.Summary))
	return card
}

// eventRunes is the history weight of one event: text, calls and tool results, without thoughts.
func eventRunes(e *session.Event) int {
	if e.Content == nil {
		return 0
	}
	n := 0
	for _, p := range e.Content.Parts {
		switch {
		case p == nil:
		case p.FunctionResponse != nil:
			part, _ := json.Marshal(p.FunctionResponse.Response)
			n += utf8.RuneCount(part)
		case p.FunctionCall != nil:
			part, _ := json.Marshal(p.FunctionCall)
			n += utf8.RuneCount(part)
		case !p.Thought:
			n += utf8.RuneCountInString(p.Text)
		}
	}
	return n
}

// isApprovalEvent reports ADK's own approval requests and replies. They repeat
// the arguments of the pending call, and ADK leaves them out of the prompt.
func isApprovalEvent(e *session.Event) bool {
	return slices.ContainsFunc(e.Content.Parts, func(p *genai.Part) bool {
		return p != nil && (p.FunctionCall != nil && p.FunctionCall.Name == toolconfirmation.FunctionCallName ||
			p.FunctionResponse != nil && p.FunctionResponse.Name == toolconfirmation.FunctionCallName)
	})
}

// reportsPrompt tells whether the event's prompt count measures the
// conversation. A web answer's prompt leaves the earlier messages out.
func reportsPrompt(e *session.Event) bool {
	return e.UsageMetadata != nil && e.UsageMetadata.PromptTokenCount > 0 && e.Author != webAnswerAgent
}

func runeTokens(runes int) int { return (runes + 3) / 4 }

func contextFileKey(s ChatSource) string {
	if s.FileID != "" {
		return s.FileID
	}
	return s.FileName
}

const contextPrefixKey = "agentchat.contextPrefix"

// Remember only sizes for the latest answer prompt. The retrieval floor is
// injected as a CONTEXT block inside the instruction, outside event history.
func (r *AgentRetriever) measureContextPrefix(ctx agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	if req.Config == nil {
		return nil, nil
	}
	system := ""
	if req.Config.SystemInstruction != nil {
		system = contentTextOf(req.Config.SystemInstruction)
	}
	// Only the retrieval floor contributes KB text. Plugin instructions and
	// the file manifest are appended to that prompt by the answer agent.
	kbRunes := 0
	if r != nil {
		_, kb, _ := strings.Cut(r.SystemPrompt(), "\n\nCONTEXT:\n")
		kbRunes = utf8.RuneCountInString(kb)
	}
	catalog, _ := json.Marshal(req.Config.Tools)
	sizes := [2]int{utf8.RuneCountInString(system) - kbRunes + utf8.RuneCount(catalog), kbRunes}
	return nil, ctx.State().Set(contextPrefixKey, sizes)
}

type contextSnapshot struct {
	prefix *[2]int
	cards  []contextCard
	latest map[[2]string]*session.EventCompaction
	events []*session.Event
	tools  []contextTool
}

func buildContextView(s contextSnapshot, settings contextSettings, instruction string, showSources bool) contextView {
	view := contextView{Threshold: settings.percent, Enabled: settings.enabled, ToolUse: s.tools, Compactions: []contextCard{}}
	if view.ToolUse == nil {
		view.ToolUse = []contextTool{}
	}
	var weights [4]int
	weights[0] = utf8.RuneCountInString(instruction)
	if s.prefix != nil {
		weights[0], weights[2] = s.prefix[0], s.prefix[1]
	}
	for _, r := range s.latest {
		weights[1] += utf8.RuneCountInString(contentTextOf(r.CompactedContent))
	}
	var compacted time.Time
	for _, card := range s.cards {
		if card.At.After(compacted) {
			compacted = card.At
		}
		if !showSources {
			card.Summary = ""
			card.Counts.Files, card.Counts.Sources = 0, 0
		}
		view.Compactions = append(view.Compactions, card)
	}
	// Like ADK's trigger: the prompt size the model last reported, plus an
	// estimate of the events after it. A count from before the latest
	// compaction describes the larger prompt it replaced.
	reported, later := 0, 0
	for _, e := range s.events {
		if e.Content == nil {
			continue
		}
		if r := s.latest[[2]string{e.Branch, e.IsolationScope}]; r != nil && covers(r, e) || isApprovalEvent(e) {
			continue
		}
		if reportsPrompt(e) && e.IsolationScope == "" && e.Timestamp.After(compacted) {
			reported, later = int(e.UsageMetadata.PromptTokenCount), 0
		} else {
			later += eventRunes(e)
		}
		if isConversationMessage(e) {
			view.Messages++
		}
		for _, p := range e.Content.Parts {
			if p == nil {
				continue
			}
			switch {
			case p.FunctionResponse != nil:
				part, _ := json.Marshal(p.FunctionResponse.Response)
				if p.FunctionResponse.Name == "kb_search" {
					weights[2] += utf8.RuneCount(part)
				} else {
					weights[3] += utf8.RuneCount(part)
				}
				view.Calls++
			case p.FunctionCall != nil:
				part, _ := json.Marshal(p.FunctionCall)
				weights[1] += utf8.RuneCount(part)
			case !p.Thought:
				weights[1] += utf8.RuneCountInString(p.Text)
			}
		}
	}
	// The weights split the total. They are the total only without a count.
	total := weights[0] + weights[1] + weights[2] + weights[3]
	if total == 0 {
		weights[0], total = 1, 1
	}
	tokens := float64(total) / 4
	if reported > 0 {
		tokens = float64(reported + runeTokens(later))
	}
	// Round cumulative shares so all five segments always add up to 100.
	denom := float64(total) * max(tokens, float64(settings.window))
	var shares [4]int
	cum, prev := 0, 0
	for i, n := range weights {
		cum += n
		next := int(math.Round(100 * float64(cum) * tokens / denom))
		shares[i] = next - prev
		prev = next
	}
	view.Used = prev
	view.Shares = contextShares{shares[0], shares[1], shares[2], shares[3], 100 - prev}
	return view
}
