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
	"google.golang.org/genai"
)

type contextCounts struct {
	Messages int `json:"messages"`
	Files    int `json:"files"`
	Sources  int `json:"sources"`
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
	Compactions []contextCard `json:"compactions"`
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
	for _, e := range prior {
		if e.Actions.Compaction != nil || !covers(r, e) {
			continue
		}
		if isConversationMessage(e) {
			card.Counts.Messages++
		}
		for _, src := range contextSources(e) {
			files[contextFileKey(src)] = true
			sources[e.InvocationID+"\x00"+strconv.Itoa(src.Index)+"\x00"+contextFileKey(src)] = true
		}
	}
	card.Counts.Files, card.Counts.Sources = len(files), len(sources)
	return card
}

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

func buildContextView(s session.Session, settings contextSettings, instruction string, showSources bool) contextView {
	view := contextView{Threshold: settings.percent, Enabled: settings.enabled, Compactions: []contextCard{}}
	var weights [4]int
	weights[0] = utf8.RuneCountInString(instruction)
	if s != nil {
		if v, err := s.State().Get(contextPrefixKey); err == nil {
			b, _ := json.Marshal(v)
			var sizes [2]int
			if json.Unmarshal(b, &sizes) == nil {
				weights[0], weights[2] = sizes[0], sizes[1]
			}
		}
		// In reverse append order a rolling summary is encountered before
		// anything it replaces. Retain one per branch and isolation scope.
		latest := map[[2]string]*session.EventCompaction{}
		for _, e := range slices.Backward(slices.Collect(s.Events().All())) {
			k := [2]string{e.Branch, e.IsolationScope}
			if r := e.Actions.Compaction; r != nil && r.CompactedContent != nil {
				card := contextCard{ID: e.ID, At: e.Timestamp, Through: r.EndTimestamp, Summary: contentTextOf(r.CompactedContent)}
				b, _ := json.Marshal(e.CustomMetadata["justrag.contextCounts"])
				_ = json.Unmarshal(b, &card.Counts)
				if latest[k] == nil {
					weights[1] += utf8.RuneCountInString(card.Summary)
					latest[k] = r
				}
				if !showSources {
					card.Summary = ""
					card.Counts.Files = 0
					card.Counts.Sources = 0
				}
				view.Compactions = append(view.Compactions, card)
				continue
			}
			if e.Content == nil || (latest[k] != nil && covers(latest[k], e)) {
				continue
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
		slices.Reverse(view.Compactions)
	}
	// Round cumulative shares so all five segments always add up to 100.
	total := weights[0] + weights[1] + weights[2] + weights[3]
	denom := float64(max(total, settings.window*4))
	var shares [4]int
	cum, prev := 0, 0
	for i, n := range weights {
		cum += n
		next := int(math.Round(100 * float64(cum) / denom))
		shares[i] = next - prev
		prev = next
	}
	view.Used = prev
	view.Shares = contextShares{shares[0], shares[1], shares[2], shares[3], 100 - prev}
	return view
}
