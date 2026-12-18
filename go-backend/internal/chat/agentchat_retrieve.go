package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/vector"
)

// AgentRetriever runs the production retrieval (PrepareChatContext) as the
// bridge's kb_search and records the turn's sources for persistence. One
// per turn: the floor retrieval and every answer-time kb_search share its
// source numbering.
type AgentRetriever struct {
	AI     *ai.ConfigResolver
	Search vector.Searcher  // per-KB overlay clone
	Config SiteConfigReader // per-KB overlay
	Lang   string

	// The turn's prompt inputs, as the legacy standard path passes them to
	// PrepareChatContext (Ruling P2-R16): the KB's configured prompt, the
	// date line ("" when chat_date_awareness_enabled is off) and the
	// source-date lookup. Every retrieval of the turn carries them.
	KbSystemPrompt  string
	CurrentDateLine string
	FileDates       FileDateLookup // may be nil
	// Condense rewrites the floor question into a standalone query from the
	// thread's history (legacy CondenseFollowUp). Applied to the floor
	// retrieval only — the answer model's own kb_search queries are
	// already standalone. nil searches the question verbatim.
	Condense func(ctx context.Context, question string) string

	// checkView revalidates the detached turn's KB access before
	// each search. All callers, including delegated tools, share this retriever.
	checkView func(context.Context, string) error

	// prepare is PrepareChatContext; a seam for tests.
	prepare func(ctx context.Context, p ChatContextParams) (*ChatContext, error)

	// refused gives the turn's instruction once a search finds the topic
	// unavailable (NewAgentFlow sets it); nil keeps the prompt.
	refused func(error) string

	mu       sync.Mutex
	sources  []ChatSource // numbered across the whole turn
	prompt   string       // SystemPrompt of the FIRST (floor) retrieval
	capFloor bool
	called   bool
	// dropped: the topic cannot be searched now, and what its searches found
	// is no evidence any more (dropTopicEvidence).
	dropped bool
}

// Dispatch implements adkbridge.DispatchFunc for kb_search. Sources of a
// later call continue the turn's numbering, and the returned context text
// carries those numbers, so the model's [n] markers address Sources(). A
// chunk seen in an earlier call keeps its first number. A withdrawn topic is
// told to the model instead of searched.
func (r *AgentRetriever) Dispatch(ctx context.Context, kbID, name string, args json.RawMessage) (mcp.ToolResult, error) {
	res, err := r.search(ctx, kbID, name, args)
	if topicUnavailable(err) {
		// What earlier searches of the turn found goes too: the floor's
		// context, the numbered sources and their tool results
		// (redactDroppedResults).
		if r.refused != nil {
			r.dropTopicEvidence(r.refused(err))
		}
		text, _ := topicRefusal(err)
		return mcp.ToolResult{Text: text}, nil
	}
	return res, err
}

// mayView is checkView, nil without one.
func (r *AgentRetriever) mayView(ctx context.Context, kbID string) error {
	if r.checkView == nil {
		return nil
	}
	return r.checkView(ctx, kbID)
}

// search is Dispatch with a topic refusal (topicUnavailable) as an error.
func (r *AgentRetriever) search(ctx context.Context, kbID, name string, args json.RawMessage) (mcp.ToolResult, error) {
	if name != "kb_search" {
		return mcp.ToolResult{}, fmt.Errorf("%w: %s", mcp.ErrUnknownTool, name)
	}
	var a struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return mcp.ToolResult{}, fmt.Errorf("kb_search: invalid arguments: %w", err)
	}
	if strings.TrimSpace(a.Query) == "" {
		return mcp.ToolResult{}, errors.New("kb_search: query is required")
	}
	if err := r.mayView(ctx, kbID); err != nil {
		return mcp.ToolResult{}, err
	}
	prepare := r.prepare
	if prepare == nil {
		prepare = func(ctx context.Context, p ChatContextParams) (*ChatContext, error) {
			return PrepareChatContext(ctx, r.AI, r.Search, r.Config, p)
		}
	}
	cc, err := prepare(ctx, ChatContextParams{
		KbID:            kbID,
		SearchQuery:     a.Query,
		Language:        r.Lang,
		KbSystemPrompt:  r.KbSystemPrompt,
		CurrentDateLine: r.CurrentDateLine,
		FileDates:       r.FileDates,
	})
	if err != nil {
		return mcp.ToolResult{}, err
	}
	// The topic can be withdrawn or left while the search runs: nothing it
	// found then reaches the prompt, the sources or the result.
	if err := r.mayView(ctx, kbID); err != nil {
		return mcp.ToolResult{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.called {
		r.called = true
		r.prompt = cc.SystemPrompt
		if r.capFloor && cc.Context != "" {
			r.prompt = strings.Replace(r.prompt, "\n\nCONTEXT:\n"+cc.Context, "\n\nCONTEXT:\n"+boundedToolText("kb_search", cc.Context), 1)
		}
	}
	if cc.Abstain || len(cc.FinalChunks) == 0 {
		// No evidence: no chunks (the flow routes no_evidence), nothing to
		// cite, and no rendered context — its [n] markers would address
		// the turn's existing sources.
		return mcp.ToolResult{Text: agentNoEvidenceText}, nil
	}
	return mcp.ToolResult{Text: r.number(cc), Chunks: resultChunks(cc.FinalChunks)}, nil
}

// number appends cc's sources to the turn and returns the context text
// with the turn's numbers. Caller holds r.mu.
func (r *AgentRetriever) number(cc *ChatContext) string {
	if len(cc.Sources) != len(cc.FinalChunks) {
		// Not the 1:1 projection buildChatSourcesAndContext produces;
		// renumbering would misattribute, so keep the text as rendered
		// and only extend the list. Unreachable on the flat path today.
		for _, s := range cc.Sources {
			s.Index = len(r.sources) + 1
			r.sources = append(r.sources, s)
		}
		return cc.Context
	}
	parts := make([]string, len(cc.FinalChunks))
	for i, c := range cc.FinalChunks {
		idx := r.indexOf(cc.Sources[i].ChunkID)
		if idx == 0 {
			s := cc.Sources[i]
			s.Index = len(r.sources) + 1
			r.sources = append(r.sources, s)
			idx = s.Index
		}
		annotation, _ := renderChunkAnnotation(idx, c)
		parts[i] = annotation + "\n" + c.Content
	}
	return strings.Join(parts, chunkBlockSeparator)
}

// indexOf returns the turn number of chunkID, 0 if unseen. Caller holds r.mu.
func (r *AgentRetriever) indexOf(chunkID string) int {
	if chunkID == "" {
		return 0
	}
	if i := slices.IndexFunc(r.sources, func(s ChatSource) bool { return s.ChunkID == chunkID }); i >= 0 {
		return r.sources[i].Index
	}
	return 0
}

// floorQuery is the query the floor retrieval searches: the condensed
// question when a condenser is set and returns text, else the question.
func (r *AgentRetriever) floorQuery(ctx context.Context, q string) string {
	if r.Condense == nil {
		return q
	}
	if c := strings.TrimSpace(r.Condense(ctx, q)); c != "" {
		return c
	}
	return q
}

// Sources returns the turn's numbered sources so far.
func (r *AgentRetriever) Sources() []ChatSource {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sources)
}

// SystemPrompt returns the floor retrieval's system prompt (with its
// numbered CONTEXT block), "" before the first retrieval.
func (r *AgentRetriever) SystemPrompt() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.prompt
}

// answerWith replaces the system prompt of a floor retrieval that found nothing,
// which would tell the model to decline.
func (r *AgentRetriever) answerWith(prompt string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.called, r.prompt = true, prompt
}

// dropTopicEvidence takes the topic's chunks out of a restored answer: the
// prompt becomes instruction, and each topic source keeps only its number and
// file name, so the answer's markers still address the same entries. Web pages
// and the user's own files stay.
func (r *AgentRetriever) dropTopicEvidence(instruction string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.called, r.prompt, r.dropped = true, instruction, true
	for i, s := range r.sources {
		if s.FileID != "" {
			r.sources[i] = ChatSource{Index: s.Index, FileName: s.FileName}
		}
	}
}

// redactDroppedResults is a BeforeModelCallback: once the topic's evidence is
// dropped, every kb_search result the request carries — of this turn, of a
// paused answer and of earlier turns — reaches the model as a note that it was
// removed.
// Call ids stay, so each call keeps its answer.
func (r *AgentRetriever) redactDroppedResults(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	if r == nil || req == nil {
		return nil, nil
	}
	r.mu.Lock()
	dropped := r.dropped
	r.mu.Unlock()
	if !dropped {
		return nil, nil
	}
	for i, c := range req.Contents {
		if c == nil || !slices.ContainsFunc(c.Parts, isKBSearchResponse) {
			continue
		}
		parts := make([]*genai.Part, len(c.Parts))
		for j, p := range c.Parts {
			parts[j] = p
			if isKBSearchResponse(p) {
				fr := *p.FunctionResponse
				fr.Response = map[string]any{"result": agentTopicDroppedText}
				parts[j] = &genai.Part{FunctionResponse: &fr}
			}
		}
		cc := *c
		cc.Parts = parts
		req.Contents[i] = &cc
	}
	return nil, nil
}

// isKBSearchResponse: p is a kb_search result that can hold topic content. A
// refusal or an empty search holds none and stays as it was.
func isKBSearchResponse(p *genai.Part) bool {
	if p == nil || p.FunctionResponse == nil || p.FunctionResponse.Name != "kb_search" {
		return false
	}
	text, _ := p.FunctionResponse.Response["result"].(string)
	switch text {
	case agentTopicWithdrawnText, agentTopicNotJoinedText, agentNoEvidenceText, agentTopicDroppedText:
		return false
	}
	return true
}

// filesGone corrects a prompt of answerWith for files that cannot be opened now.
func (r *AgentRetriever) filesGone() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prompt = strings.Replace(r.prompt, filesOnlyInstruction, filesGoneInstruction, 1)
}

func resultChunks(chunks []vector.SearchChunk) []mcp.ResultChunk {
	out := make([]mcp.ResultChunk, len(chunks))
	for i, c := range chunks {
		out[i] = mcp.ResultChunk{ID: c.ID, FileID: c.FileID, FileName: c.FileName, Content: c.Content, Score: c.Score}
	}
	return out
}
