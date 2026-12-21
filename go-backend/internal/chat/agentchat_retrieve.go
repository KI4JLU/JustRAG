package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"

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

	// Bound is the topic the chat is attached to, "" for none. Its first
	// search is the turn's floor (SystemPrompt), and a search without topic
	// ids searches it.
	Bound string
	// Topics lets kb_search take topic ids (an agent chat): any topic the user
	// may search, up to maxTopicsPerSearch per call. Without it only Bound is
	// searched.
	Topics bool
	// forKB is the reader and searcher of a topic other than Bound (its
	// overrides); nil uses Config and Search.
	forKB func(ctx context.Context, kbID string) (SiteConfigReader, vector.Searcher)
	// Preferred are the chat's active topics (Atlas#357): kb_search without
	// topic ids searches up to maxTopicsPerSearch of them.
	Preferred []string
	// onSearched notes a topic the agent searched in its chat's set; may be
	// nil. A topic it cannot note (the set is full) gives no evidence: every
	// later read checks citation rights by the set.
	onSearched func(ctx context.Context, kbID string) error
	// topicName names a topic in a result of several; nil names it by id.
	topicName func(ctx context.Context, kbID string) string
	// seeCitations reports whether the user may see the topic's citations; a
	// search in one that hides them hides the turn's (CitationsHidden). nil
	// leaves them to the chat's own rule.
	seeCitations func(ctx context.Context, kbID string) bool
	hidden       atomic.Bool

	// checkView revalidates the detached turn's KB access before
	// each search. All callers, including delegated tools, share this retriever.
	// A topic the user cannot open is errTopicNotFound, unless it is Bound.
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
	// dropped are the topics that cannot be searched now: what their searches
	// found is no evidence any more (dropTopicEvidence). attachedTopic stands
	// for the attached topic, which a call without topic ids searched.
	dropped map[string]bool
}

// attachedTopic is dropped's key for the topic a kb_search call without
// topic ids searched: the chat's own.
const attachedTopic = "\x00attached"

// maxTopicsPerSearch caps the topics of one kb_search call.
const maxTopicsPerSearch = 3

// errTopicNotFound refuses a search in a topic the user cannot open (or an id
// that names none). The turn goes on; the result says nothing about it.
var errTopicNotFound = errors.New("topic not found")

// kbSearchArgs is kb_search's input.
type kbSearchArgs struct {
	Query    string   `json:"query"`
	TopicIDs []string `json:"topicIds"`
}

// CitationsHidden reports whether a searched topic hides its citations from
// the user: the turn's citations are then hidden (agentEventSink, and on
// reading, citationsHiddenBySources).
func (r *AgentRetriever) CitationsHidden() bool {
	return r != nil && r.hidden.Load()
}

// Dispatch implements adkbridge.DispatchFunc for kb_search. Sources of a
// later call continue the turn's numbering, and the returned context text
// carries those numbers, so the model's [n] markers address Sources(). A
// chunk seen in an earlier call keeps its first number. A topic the agent may
// not search is told to the model instead of searched. With topic ids (an
// agent chat, Topics) each topic is searched on its own and named in the
// result; without, the attached topic is.
func (r *AgentRetriever) Dispatch(ctx context.Context, kbID, name string, args json.RawMessage) (mcp.ToolResult, error) {
	if name != "kb_search" {
		return mcp.ToolResult{}, fmt.Errorf("%w: %s", mcp.ErrUnknownTool, name)
	}
	var a kbSearchArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return mcp.ToolResult{}, fmt.Errorf("kb_search: invalid arguments: %w", err)
	}
	if strings.TrimSpace(a.Query) == "" {
		return mcp.ToolResult{}, errors.New("kb_search: query is required")
	}
	if r.Topics && len(a.TopicIDs) > 0 {
		ids, text := searchTopicIDs(a.TopicIDs)
		if text != "" {
			return mcp.ToolResult{Text: text}, nil
		}
		if len(ids) > 1 || ids[0] != r.Bound {
			return r.searchTopics(ctx, a.Query, ids)
		}
	}
	if kbID == "" {
		if r.Topics && len(r.Preferred) > 0 {
			return r.searchTopics(ctx, a.Query, r.Preferred[:min(len(r.Preferred), maxTopicsPerSearch)])
		}
		return mcp.ToolResult{Text: agentNoTopicText}, nil
	}
	res, err := r.search(ctx, kbID, name, args)
	if topicUnavailable(err) {
		// What earlier searches of the turn found goes too: the floor's
		// context, the numbered sources and their tool results
		// (redactDroppedResults).
		instruction := ""
		if r.refused != nil {
			instruction = r.refused(err)
		}
		r.dropTopicEvidence(kbID, true, instruction)
		text, _ := topicRefusal(err)
		return mcp.ToolResult{Text: text}, nil
	}
	return res, err
}

// searchTopicIDs checks kb_search's topic ids: at most maxTopicsPerSearch,
// each a UUID, in their canonical form without repeats. text explains a
// refusal.
func searchTopicIDs(raw []string) (ids []string, text string) {
	for _, s := range raw {
		id, err := uuid.Parse(strings.TrimSpace(s))
		if err != nil {
			return nil, agentBadTopicIDText
		}
		if !slices.Contains(ids, id.String()) {
			ids = append(ids, id.String())
		}
	}
	if len(ids) > maxTopicsPerSearch {
		return nil, agentTooManyTopicsText
	}
	return ids, ""
}

// searchTopics searches each topic on its own and joins the results, each
// under the topic's name and id. A topic the agent may not search says so in
// its place; what the turn found in it before is dropped.
func (r *AgentRetriever) searchTopics(ctx context.Context, query string, ids []string) (mcp.ToolResult, error) {
	parts := make([]string, 0, len(ids))
	var chunks []mcp.ResultChunk
	for _, id := range ids {
		cc, err := r.searchTopic(ctx, id, query)
		switch {
		case topicUnavailable(err):
			instruction := ""
			if id == r.Bound && r.refused != nil {
				instruction = r.refused(err)
			}
			r.dropTopicEvidence(id, id == r.Bound, instruction)
			text, _ := topicRefusal(err)
			parts = append(parts, r.topicHeading(ctx, id)+text)
			continue
		case errors.Is(err, errTopicNotFound):
			// Deleted or hidden from the user since: what the turn found in it
			// before goes too.
			r.dropTopicEvidence(id, id == r.Bound, "")
			parts = append(parts, fmt.Sprintf("Topic %s:\n%s", id, agentTopicNotFoundText))
			continue
		case err != nil:
			return mcp.ToolResult{}, err
		}
		heading := r.topicHeading(ctx, id)
		if cc.Abstain || len(cc.FinalChunks) == 0 {
			parts = append(parts, heading+agentNoEvidenceText)
			continue
		}
		if r.onSearched != nil {
			if err := r.onSearched(ctx, id); err != nil {
				parts = append(parts, heading+agentChatTopicsFullText)
				continue
			}
		}
		r.mu.Lock()
		text := r.number(cc, id)
		r.mu.Unlock()
		parts = append(parts, heading+text)
		chunks = append(chunks, resultChunks(cc.FinalChunks)...)
	}
	return mcp.ToolResult{Text: strings.Join(parts, "\n\n"), Chunks: chunks}, nil
}

// topicHeading introduces a topic's part of a result of several.
func (r *AgentRetriever) topicHeading(ctx context.Context, kbID string) string {
	name := kbID
	if r.topicName != nil {
		if n := r.topicName(ctx, kbID); n != "" {
			name = fmt.Sprintf("%q (%s)", n, kbID)
		}
	}
	return "Topic " + name + ":\n"
}

// searchTopic runs the production retrieval in one topic, with that topic's
// settings, after and again before using what it found (the topic can be
// withdrawn or left while the search runs). Without checkView an agent chat
// searches no topic but the attached one.
func (r *AgentRetriever) searchTopic(ctx context.Context, kbID, query string) (*ChatContext, error) {
	if r.Topics && kbID != r.Bound && r.checkView == nil {
		return nil, errTopicNotFound
	}
	if err := r.mayView(ctx, kbID); err != nil {
		return nil, err
	}
	reader, searcher := r.Config, r.Search
	if kbID != r.Bound && r.forKB != nil {
		reader, searcher = r.forKB(ctx, kbID)
	}
	prepare := r.prepare
	if prepare == nil {
		prepare = func(ctx context.Context, p ChatContextParams) (*ChatContext, error) {
			return PrepareChatContext(ctx, r.AI, searcher, reader, p)
		}
	}
	cc, err := prepare(ctx, ChatContextParams{
		KbID:            kbID,
		SearchQuery:     query,
		Language:        r.Lang,
		KbSystemPrompt:  r.KbSystemPrompt,
		CurrentDateLine: r.CurrentDateLine,
		FileDates:       r.FileDates,
	})
	if err != nil {
		return nil, err
	}
	if err := r.mayView(ctx, kbID); err != nil {
		return nil, err
	}
	if r.seeCitations != nil && !r.seeCitations(ctx, kbID) {
		r.hidden.Store(true)
	}
	return cc, nil
}

// mayView is checkView, nil without one.
func (r *AgentRetriever) mayView(ctx context.Context, kbID string) error {
	if r.checkView == nil {
		return nil
	}
	return r.checkView(ctx, kbID)
}

// search is Dispatch for the attached topic kbID, with a topic refusal
// (topicUnavailable) as an error. Its first call sets the turn's prompt.
func (r *AgentRetriever) search(ctx context.Context, kbID, name string, args json.RawMessage) (mcp.ToolResult, error) {
	if name != "kb_search" {
		return mcp.ToolResult{}, fmt.Errorf("%w: %s", mcp.ErrUnknownTool, name)
	}
	var a kbSearchArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return mcp.ToolResult{}, fmt.Errorf("kb_search: invalid arguments: %w", err)
	}
	if strings.TrimSpace(a.Query) == "" {
		return mcp.ToolResult{}, errors.New("kb_search: query is required")
	}
	cc, err := r.searchTopic(ctx, kbID, a.Query)
	if err != nil {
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
	return mcp.ToolResult{Text: r.number(cc, kbID), Chunks: resultChunks(cc.FinalChunks)}, nil
}

// number appends cc's sources, found in topic kbID, to the turn and returns
// the context text with the turn's numbers. An agent chat's sources name
// their topic (Topics); a topic chat's wire stays as it was. Caller holds r.mu.
func (r *AgentRetriever) number(cc *ChatContext, kbID string) string {
	if !r.Topics {
		kbID = ""
	}
	if len(cc.Sources) != len(cc.FinalChunks) {
		// Not the 1:1 projection buildChatSourcesAndContext produces;
		// renumbering would misattribute, so keep the text as rendered
		// and only extend the list. Unreachable on the flat path today.
		for _, s := range cc.Sources {
			s.Index, s.KBID = len(r.sources)+1, kbID
			r.sources = append(r.sources, s)
		}
		return cc.Context
	}
	parts := make([]string, len(cc.FinalChunks))
	for i, c := range cc.FinalChunks {
		idx := r.indexOf(cc.Sources[i].ChunkID)
		if idx == 0 {
			s := cc.Sources[i]
			s.Index, s.KBID = len(r.sources)+1, kbID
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

// dropTopicEvidence takes topic kbID's chunks out of the turn: each of its
// sources keeps only its number and file name, so the answer's markers still
// address the same entries, and every kb_search result the model sees again
// reads as removed (redactDroppedResults). For the attached topic the prompt
// becomes instruction: its floor context goes too. Web pages, the user's own
// files and other topics' sources stay.
func (r *AgentRetriever) dropTopicEvidence(kbID string, attached bool, instruction string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dropped == nil {
		r.dropped = map[string]bool{}
	}
	if kbID != "" {
		r.dropped[kbID] = true
	}
	if attached {
		r.dropped[attachedTopic] = true
		r.called, r.prompt = true, instruction
	}
	for i, s := range r.sources {
		// A source from before topic ids were recorded is the attached topic's.
		if s.KBID == kbID && kbID != "" || attached && s.KBID == "" && s.FileID != "" {
			r.sources[i] = ChatSource{Index: s.Index, FileName: s.FileName, KBID: s.KBID}
		}
	}
}

// chunkTopics are the topics of a kb_search result's chunks, by the turn's
// sources. known is false when a chunk's topic is not known.
func (r *AgentRetriever) chunkTopics(result map[string]any) (topics []string, known bool) {
	chunks, _ := result["chunks"].([]mcp.ResultChunk)
	if r == nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range chunks {
		i := slices.IndexFunc(r.sources, func(s ChatSource) bool { return s.ChunkID == c.ID })
		kb := r.Bound
		if i >= 0 && r.sources[i].KBID != "" {
			kb = r.sources[i].KBID
		}
		if kb == "" {
			return nil, false
		}
		if !slices.Contains(topics, kb) {
			topics = append(topics, kb)
		}
	}
	return topics, true
}

// hideCitationsOf hides the turn's citations when a topic of sources hides
// its citations from the user (seeCitations).
func (r *AgentRetriever) hideCitationsOf(ctx context.Context, sources []ChatSource) {
	if r == nil || r.seeCitations == nil {
		return
	}
	seen := map[string]bool{}
	for _, s := range sources {
		if s.KBID == "" || seen[s.KBID] {
			continue
		}
		seen[s.KBID] = true
		if !r.seeCitations(ctx, s.KBID) {
			r.hidden.Store(true)
			return
		}
	}
}

// unattached: an agent chat without a topic. It has no floor retrieval; its
// kb_search searches the topics the model names.
func (r *AgentRetriever) unattached() bool {
	return r != nil && r.Topics && r.Bound == ""
}

// redactDroppedResults is a BeforeModelCallback: once a topic's evidence is
// dropped, what kb_search results the request carries found in it — of this
// turn, of a paused answer and of earlier turns — reaches the model as a note
// that it was removed. A result is matched to its call's topic ids by the
// call's id (a call without them searched the attached topic); in a result of
// several topics only the dropped topics' parts and chunks go. Call ids stay,
// so each call keeps its answer.
func (r *AgentRetriever) redactDroppedResults(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	if r == nil || req == nil {
		return nil, nil
	}
	r.mu.Lock()
	dropped := maps.Clone(r.dropped)
	chunkTopic := make(map[string]string, len(r.sources))
	for _, s := range r.sources {
		if s.ChunkID != "" && s.KBID != "" {
			chunkTopic[s.ChunkID] = s.KBID
		}
	}
	r.mu.Unlock()
	if len(dropped) == 0 {
		return nil, nil
	}
	unattached := r.unattached()
	searched := map[string][]string{} // call id → the topics it searched
	for _, c := range req.Contents {
		if c == nil {
			continue
		}
		for _, p := range c.Parts {
			if p == nil || p.FunctionCall == nil || p.FunctionCall.Name != "kb_search" {
				continue
			}
			searched[p.FunctionCall.ID] = callTopics(p.FunctionCall.Args)
		}
	}
	redacted := func(p *genai.Part) (map[string]any, bool) {
		if !isKBSearchResponse(p) {
			return nil, false
		}
		topics, ok := searched[p.FunctionResponse.ID]
		if !ok {
			// Its call is not in the request: fail closed.
			return map[string]any{"result": agentTopicDroppedText}, true
		}
		// In a chat without a topic, a call without topic ids searched the
		// chat's topic set as it was then: any dropped topic may be in it.
		if !slices.ContainsFunc(topics, func(id string) bool { return dropped[id] }) &&
			!(unattached && slices.Contains(topics, attachedTopic)) {
			return nil, false
		}
		return redactTopicResult(p.FunctionResponse.Response, dropped, chunkTopic)
	}
	for i, c := range req.Contents {
		if c == nil {
			continue
		}
		var parts []*genai.Part
		for j, p := range c.Parts {
			resp, ok := redacted(p)
			if !ok {
				continue
			}
			if parts == nil {
				parts = slices.Clone(c.Parts)
			}
			fr := *p.FunctionResponse
			fr.Response = resp
			parts[j] = &genai.Part{FunctionResponse: &fr}
		}
		if parts != nil {
			cc := *c
			cc.Parts = parts
			req.Contents[i] = &cc
		}
	}
	return nil, nil
}

// topicHeadingRe matches the heading of one topic's part of a kb_search result
// of several topics (topicHeading); group 1 is the topic's id.
var topicHeadingRe = regexp.MustCompile(`(?m)^Topic (?:"(?:[^"\\\n]|\\.)*" \()?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\)?:\n`)

// redactTopicResult is a kb_search result without what it found in the
// dropped topics. Without topic headings it is one topic's, and goes whole.
// ok is false when nothing needed to go.
func redactTopicResult(resp map[string]any, dropped map[string]bool, chunkTopic map[string]string) (map[string]any, bool) {
	text, _ := resp["result"].(string)
	heads := topicHeadingRe.FindAllStringSubmatchIndex(text, -1)
	if len(heads) == 0 {
		return map[string]any{"result": agentTopicDroppedText}, true
	}
	var b strings.Builder
	b.WriteString(text[:heads[0][0]])
	changed := false
	for i, h := range heads {
		end := len(text)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		body := text[h[1]:end]
		b.WriteString(text[h[0]:h[1]])
		if dropped[text[h[2]:h[3]]] && !refusalText(strings.TrimSpace(body)) {
			b.WriteString(agentTopicGoneText)
			if i+1 < len(heads) {
				b.WriteString("\n\n")
			}
			changed = true
			continue
		}
		b.WriteString(body)
	}
	if !changed {
		return nil, false
	}
	out := map[string]any{"result": b.String()}
	if kept := keptChunks(resp["chunks"], dropped, chunkTopic); kept != nil {
		out["chunks"] = kept
	}
	return out, true
}

// keptChunks are a result's chunks of topics that are not dropped; a chunk of
// unknown topic goes. nil when none stays.
func keptChunks(v any, dropped map[string]bool, chunkTopic map[string]string) []mcp.ResultChunk {
	var chunks []mcp.ResultChunk
	switch c := v.(type) {
	case []mcp.ResultChunk:
		chunks = c
	case []any:
		// Read back from a stored session.
		raw, err := json.Marshal(c)
		if err != nil || json.Unmarshal(raw, &chunks) != nil {
			return nil
		}
	default:
		return nil
	}
	var out []mcp.ResultChunk
	for _, ch := range chunks {
		if kb, ok := chunkTopic[ch.ID]; ok && !dropped[kb] {
			out = append(out, ch)
		}
	}
	return out
}

// refusalText reports whether a kb_search result (or a topic's part of one)
// holds no topic content: a refusal or an empty search.
func refusalText(text string) bool {
	switch text {
	case agentTopicWithdrawnText, agentTopicNotJoinedText, agentNoEvidenceText, agentTopicDroppedText, agentTopicGoneText,
		agentNoTopicText, agentBadTopicIDText, agentTooManyTopicsText, agentTopicNotFoundText, agentChatTopicsFullText:
		return true
	}
	return false
}

// callTopics are the topics a kb_search call's arguments name, attachedTopic
// without topic ids.
func callTopics(args map[string]any) []string {
	raw, _ := args["topicIds"].([]any)
	if len(raw) == 0 {
		return []string{attachedTopic}
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			if id, err := uuid.Parse(strings.TrimSpace(s)); err == nil {
				out = append(out, id.String())
			}
		}
	}
	return out
}

// isKBSearchResponse: p is a kb_search result that can hold topic content. A
// refusal or an empty search holds none and stays as it was.
func isKBSearchResponse(p *genai.Part) bool {
	if p == nil || p.FunctionResponse == nil || p.FunctionResponse.Name != "kb_search" {
		return false
	}
	text, _ := p.FunctionResponse.Response["result"].(string)
	return !refusalText(text)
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
