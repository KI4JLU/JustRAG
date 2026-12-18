package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agentresults"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/confluence"
	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/gitrepo"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbbehavior"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/sessionmem"
	"github.com/justrag/go-backend/internal/siteconfig"
	"github.com/justrag/go-backend/internal/usage"
	"github.com/justrag/go-backend/internal/vector"
)

// agentChatApp is the ADK app name of the agent chat: the runner's, the
// agui handler's and the session/run rows'.
const agentChatApp = "agentchat"

// agentChatMaxBody matches agui's own body cap.
const agentChatMaxBody = 1 << 20

// agentKBSearchSchema is the answer-time kb_search input. AgentRetriever
// reads only the query: the production pipeline decides everything else.
const agentKBSearchSchema = `{"type":"object","properties":{"query":{"type":"string","description":"What to search the knowledge base for."}},"required":["query"]}`

// AgentChatDeps are the shared dependencies of the agent chat endpoint.
type AgentChatDeps struct {
	CodeExecutor *codeexec.Executor
	Store        *PGStore
	SiteConfig   SiteConfigReader       // global reader
	KBConfig     KBConfigOverrideLister // per-KB overrides (as Handler.forKB)
	AI           *ai.ConfigResolver
	Search       *vector.SearchService
	Registry     *mcp.Registry // memory_* tools, dead-end web action; may be nil
	// WebSearch and WebFetcher back the agent's web_search and web_fetch
	// tools; nil leaves the tool out.
	WebSearch  WebSearcher
	WebFetcher WebPageFetcher
	Sessions   *adkbridge.PGSessionService
	Auth       *auth.Middleware
	Runs       *adkbridge.RunStore
	Usage      usage.Recorder // may be nil
	TurnRunner *chatturn.Runner
	TurnReader *chatturn.Handler
	// SessionMemory, when set, enables the memory_* tools on KBs with
	// chat session memory on.
	SessionMemory sessionmem.Store
	Importer      *confluence.Importer // may be nil
	// ConfluenceConns looks up the user's Confluence connection: the
	// confluence action is offered only to a user who has one. nil never
	// offers it.
	ConfluenceConns ConfluenceConnections
	Library         LibraryAdder // may be nil
	// LibraryFiles backs SendUserFile; nil leaves the tool out.
	LibraryFiles LibraryFileSaver
	// Results keeps the full text of shortened tool results; nil keeps none.
	Results *agentresults.Store
	// Files counts a KB's files (empty KB → no_files); nil skips the check.
	Files *files.PGStore
	// FileDates resolves source files' dates for the retrieval (as the
	// legacy chat's WithFileDates); may be nil.
	FileDates FileDateLookup

	// Test seams: live KB access, the answer model and retrieval (PrepareChatContext).
	pluginHTTP  *http.Client
	PluginQueue notifications.Enqueuer
	pluginFetch func(context.Context, string, string, *gitrepo.PluginCredential) (string, map[string]string, error)
	lookupAgent func(string) (AgentDefinition, bool)
	summaryFor  summaryCompletion
	kbAccess    kbaccess.KBStore
	modelFor    func(ctx context.Context, kbID string) (*adkbridge.Model, error)
	prepare     func(ctx context.Context, p ChatContextParams) (*ChatContext, error)
	// kbPrompt is Store.GetKBSystemPrompt; condense is CondenseFollowUp
	// over Store.
	kbPrompt func(ctx context.Context, kbID string) (*string, error)
	// roleRequiresReasoning is Store.ChatRoleRequiresReasoning.
	roleRequiresReasoning func(ctx context.Context, kbID, chatID string) (bool, error)
	condense              func(ctx context.Context, chatID string, parent *string, q, kbID, lang string) (string, error)
}

// ConfluenceConnections is the connection lookup of confluence.PGStore.
type ConfluenceConnections interface {
	GetConfluenceConnectionByUserID(ctx context.Context, userID string) (*confluence.ConfluenceConnectionRow, error)
}

// AgentChatHandler serves POST /api/kb/{id}/agui/chat: the agentic chat as
// an AG-UI endpoint, behind the per-KB flag chat_agent_chat_enabled.
type AgentChatHandler struct{ d AgentChatDeps }

// NewAgentChatHandler returns the handler.
func NewAgentChatHandler(d AgentChatDeps) *AgentChatHandler {
	if d.lookupAgent == nil {
		d.lookupAgent = LookupAgent
	}
	if d.kbAccess == nil && d.Store != nil {
		d.kbAccess = kbaccess.NewStore(d.Store.pool)
	}
	if d.TurnRunner != nil && d.Sessions != nil && d.Store != nil {
		d.Sessions = d.Sessions.WithHistory(agentChatHistory{store: d.Store})
	}
	return &AgentChatHandler{d: d}
}

// ServeHTTP answers 403 without KB access and 404 {"error":"not_found"}
// while the flag is off for the KB — both before anything is read, written
// or sent to a model. Otherwise it builds the turn's flow and runner and
// hands the request to agui (see agui.NewHandler for its status codes).
func (h *AgentChatHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	access := kbaccess.AccessFromContext(ctx)
	if access == nil || access.KB == nil {
		writeAgentChatError(w, http.StatusForbidden, "forbidden")
		return
	}
	// A preview (kbaccess.PreviewRoleHeader) is refused rather than served:
	// the agent chat neither stores the preview role on its chats nor keeps
	// the run's KB-writing actions out of it. The web app chats through
	// POST /api/kb/{id}/chat while it previews.
	if access.PreviewRole != "" {
		writeAgentChatError(w, http.StatusConflict, "not_available_in_preview")
		return
	}
	kbID := access.KB.ID
	ctx = logctx.Attach(logctx.WithKB(ctx, kbID))
	reader, searcher := h.forKB(ctx, kbID)
	if !ChatAgentChatEnabled(ctx, reader) {
		writeAgentChatError(w, http.StatusNotFound, "not_found")
		return
	}

	raw, in, ok := readAgentInput(w, r)
	if !ok {
		return
	}
	props := agentChatPropsOf(&in)

	if h.d.TurnRunner != nil {
		enabled, err := h.d.TurnRunner.Enabled(ctx)
		if err != nil {
			writeAsyncAdmissionError(ctx, w, err)
			return
		}
		if enabled {
			h.sendAsyncAgentChat(w, r.WithContext(ctx), access, reader, searcher, in, props)
			return
		}
	}

	if ChatSessionMemoryEnabled(ctx, reader) {
		ctx = sessionmem.WithWriteCounter(ctx, sessionmem.NewWriteCounter())
	}
	hooks := &agentChatHooks{store: h.d.Store, usage: h.d.Usage, started: time.Now()}
	if h.d.TurnRunner != nil {
		hooks.historyChanged = h.d.TurnRunner.HistoryChanged
	}
	retriever := h.newRetriever(ctx, kbID, reader, searcher, props, hooks)
	hooks.retriever = retriever
	run, err := h.runner(ctx, kbID, reader, retriever, props, hooks, false)
	if err != nil {
		logctx.From(ctx).Error("agentchat: build turn", "error", err)
		writeAgentChatError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	_, runTimeout := agentTurnLimits(ctx, reader)
	// A reader without seeCitations gets the run's events through the
	// citation filter; the stored answer and sources stay complete.
	var eventFilter func() agui.EventFilter
	if !access.Capabilities().SeeCitations {
		eventFilter = newAgentChatCitationFilter
	}
	r = r.WithContext(ctx)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	agui.NewHandler(agui.Config{
		AppName:        agentChatApp,
		Runner:         run,
		Sessions:       h.d.Sessions,
		Runs:           h.d.Runs,
		Scope:          h.scope(access),
		Hooks:          hooks,
		RunTimeout:     runTimeout,
		NewEventFilter: eventFilter,
	}).ServeHTTP(w, r)
}

func readAgentInput(w http.ResponseWriter, r *http.Request) ([]byte, types.RunAgentInput, bool) {
	ctx := r.Context()
	// agui decodes the body itself; read it once here for forwardedProps
	// and hand agui an identical copy.
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agentChatMaxBody))
	if err != nil {
		writeAgentChatError(w, http.StatusBadRequest, "bad_request")
		return nil, types.RunAgentInput{}, false
	}
	var in types.RunAgentInput
	if json.Unmarshal(raw, &in) != nil {
		writeAgentChatError(w, http.StatusBadRequest, "bad_request")
		return nil, in, false
	}
	if len(in.Resume) == 0 {
		// A new question gets the legacy chat's checks (Ruling P2-R13),
		// before anything is written or sent to a model. A body agui
		// cannot use is left for agui to refuse.
		if m, err := agui.Input(ctx, &in, nil); err == nil {
			userID := ""
			if u := auth.UserFromContext(ctx); u != nil {
				userID = u.ID
			}
			if msg := messageTextError(userID, contentTextOf(m)); msg != "" {
				httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, msg)
				return nil, types.RunAgentInput{}, false
			}
		}
	}
	return raw, in, true
}

// newRetriever builds the turn's retriever with the legacy standard path's
// prompt inputs (Ruling P2-R16): the KB's configured system prompt, the
// overlay's current-date line, the file-date lookup, and a condenser that
// rewrites a follow-up into a standalone query over the thread's persisted
// history (the history before this turn's question, read when the floor
// retrieval runs — after TurnStarted stored the question).
func (h *AgentChatHandler) newRetriever(ctx context.Context, kbID string, reader SiteConfigReader, searcher vector.Searcher, props agentChatProps, hooks *agentChatHooks) *AgentRetriever {
	if kbID == "" && props.agent == nil {
		return nil
	}
	lang := props.language
	var instruction string
	if props.agent != nil {
		instruction = agentInstruction(props.agent)
	} else {
		instruction = h.kbSystemPrompt(ctx, kbID)
	}
	r := &AgentRetriever{
		AI:              h.d.AI,
		Search:          searcher,
		Config:          reader,
		Lang:            lang,
		KbSystemPrompt:  instruction,
		capFloor:        props.agent != nil,
		CurrentDateLine: SystemPromptDateLine(ctx, reader, lang),
		FileDates:       h.d.FileDates,
		prepare:         h.d.prepare,
		Bound:           kbID,
	}
	if props.agent != nil && h.d.Store != nil {
		// An agent searches the user's topics (Atlas#357), each with its own
		// settings and citation rights.
		r.Topics = true
		r.forKB = h.forKB
		r.topicName = h.d.Store.topicName
		r.seeCitations = func(ctx context.Context, kbID string) bool {
			sc, ok := adkbridge.ScopeFrom(ctx)
			return ok && h.topicCitationsVisible(ctx, sc.UserID, kbID)
		}
	}
	r.Condense = func(ctx context.Context, q string) string {
		if hooks.parentMsgID == nil || hooks.threadID == "" {
			return q // a new thread: no history to resolve against
		}
		out, err := h.condenseFollowUp(ctx, hooks.threadID, hooks.parentMsgID, q, kbID, lang)
		if err != nil {
			logctx.From(ctx).Warn("agentchat: condense follow-up failed", "chat_id", hooks.threadID, "error", err)
			return q
		}
		return out
	}
	return r
}

// agentInstruction is def's instruction, with what its topic tools are for
// unless kb_search is blocked.
func agentInstruction(def *AgentDefinition) string {
	if def.ToolLevel("kb_search") == ToolBlock {
		return def.Instruction
	}
	return def.Instruction + topicsInstruction
}

// kbSystemPrompt is the KB's configured prompt, "" when unset or on error
// (as the legacy assembleSystemPrompt).
func (h *AgentChatHandler) kbSystemPrompt(ctx context.Context, kbID string) string {
	get := h.d.kbPrompt
	if get == nil {
		if h.d.Store == nil {
			return ""
		}
		get = h.d.Store.GetKBSystemPrompt
	}
	sp, err := get(ctx, kbID)
	if err != nil {
		logctx.From(ctx).Warn("agentchat: kb system prompt", "kb_id", kbID, "error", err)
		return ""
	}
	if sp == nil {
		return ""
	}
	return *sp
}

func (h *AgentChatHandler) condenseFollowUp(ctx context.Context, chatID string, parent *string, q, kbID, lang string) (string, error) {
	if h.d.condense != nil {
		return h.d.condense(ctx, chatID, parent, q, kbID, lang)
	}
	if h.d.Store == nil {
		return q, nil
	}
	return CondenseFollowUp(ctx, h.d.AI, h.d.Store, chatID, parent, q, kbID, lang, ChatCondenseModel(ctx, h.d.SiteConfig))
}

// agentTurnLimits are the turn's limits, from the legacy readers on the KB
// overlay: the answer agent's tool-call cap (chat_answer_tools_max_rounds,
// counted per call) and the run's time budget (chat_turn_budget_seconds,
// 0 = none).
func agentTurnLimits(ctx context.Context, reader SiteConfigReader) (maxToolCalls int, runTimeout time.Duration) {
	return ChatAnswerToolsMaxRounds(ctx, reader), time.Duration(ChatTurnBudgetSeconds(ctx, reader)) * time.Second
}

// forKB overlays the KB's per-KB overrides on the global reader and the
// search service, as Handler.forKB does. searcher is nil without a
// search service.
func (h *AgentChatHandler) forKB(ctx context.Context, kbID string) (SiteConfigReader, vector.Searcher) {
	var reader SiteConfigReader = h.d.SiteConfig
	var searcher vector.Searcher
	if h.d.Search != nil {
		searcher = h.d.Search
	}
	if h.d.KBConfig == nil || kbID == "" {
		return reader, searcher
	}
	overrides, err := h.d.KBConfig.ListKBOverrides(ctx, kbID)
	if err != nil {
		logctx.From(ctx).Warn("chat.kb_config.load_failed", "kb_id", kbID, "error", err)
		return reader, searcher
	}
	if len(overrides) == 0 {
		return reader, searcher
	}
	overlay := siteconfig.NewKBOverlay(h.d.SiteConfig, overrides)
	if h.d.Search != nil {
		searcher = h.d.Search.CloneWithSiteConfigReader(overlay)
	}
	return overlay, searcher
}

// scope builds the run scope from the authenticated request: the user from
// auth, the KB, role and source capabilities from kbaccess (the KB-writing
// actions need addSources), the privilege flag from the GLOBAL
// reader (a KB override must not unlock privileged tools).
func (h *AgentChatHandler) scope(access *kbaccess.KBAccessResult) agui.ScopeFunc {
	return func(r *http.Request) (adkbridge.Scope, error) {
		user := auth.UserFromContext(r.Context())
		if user == nil || user.ID == "" {
			return adkbridge.Scope{}, agui.ErrUnauthorized
		}
		if access == nil {
			return adkbridge.Scope{UserID: user.ID}, nil
		}
		return adkbridge.Scope{
			UserID:       user.ID,
			KBID:         access.KB.ID,
			Role:         access.Role,
			IsGlobal:     access.KB.IsGlobal,
			Capabilities: access.Capabilities(),
			RefreshKBAccess: func(ctx context.Context) (*kbaccess.KBAccessResult, error) {
				if h.d.Auth == nil {
					return nil, errors.New("agent chat session validation unavailable")
				}
				if err := h.d.Auth.RevalidateSessionForWrite(ctx, user); err != nil {
					return nil, err
				}
				if h.d.kbAccess == nil {
					return nil, nil
				}
				return kbaccess.ResolveChatAccess(ctx, h.d.kbAccess, access.KB.ID, user.ID, user.Role, "")
			},
			AllowPrivileged: AgentsAllowPrivilegedTools(r.Context(), h.d.SiteConfig),
		}, nil
	}
}

// runner builds the turn's flow (model, tools, dead-end actions) and its
// runner. Everything is per request: the retriever holds the turn's sources.
func (h *AgentChatHandler) runner(ctx context.Context, kbID string, reader SiteConfigReader, retriever *AgentRetriever, props agentChatProps, hooks *agentChatHooks, includeHistory bool) (*runner.Runner, error) {
	modelKB := kbID
	if props.agent != nil {
		// An attached topic supplies evidence. Its model override belongs to KB chat.
		modelKB = ""
	}
	baseModel, err := h.model(ctx, modelKB, props.reasoning)
	if err != nil {
		return nil, err
	}
	if err := reserveSavedCallIDs(ctx, props.progress, baseModel); err != nil {
		return nil, err
	}
	hooks.model = baseModel.Name()
	act := ActDispatchers(h.d.Registry, h.d.Importer, h.d.Library, props.language)
	// Offer exactly what can execute.
	allowed := make([]string, 0, len(act))
	for name := range act {
		allowed = append(allowed, name)
	}
	slices.Sort(allowed)
	maxToolCalls, _ := agentTurnLimits(ctx, reader)
	if props.agent != nil {
		maxToolCalls = maxAgentToolCalls
	}
	tools := h.answerTools(ctx, kbID, reader, retriever)
	var todos *todoAllowance
	var agents *subagentAllowance
	var instruction string
	if def := props.agent; def != nil {
		instruction = agentInstruction(def)
		if props.codeEnabled {
			codeTools, err := adkbridge.RegistryTools(h.d.Registry, "", []string{"code_exec"})
			if err != nil {
				return nil, err
			}
			tools = append(tools, codeTools...)
		}
		props.results = h.newSavedResults(def)
		if props.results != nil && retriever != nil {
			props.results.topicsOf = retriever.chunkTopics
		}
		web := h.newWebTurn(def, props)
		if props.results != nil {
			props.results.cite = func(url, title, content string, fetched time.Time) int {
				return web.cite(url, "", title, content, fetched).Index
			}
		}
		tools = append(tools, h.webTools(ctx, def, web)...)
		todos = &todoAllowance{mu: &web.mu, uses: web.uses}
		tools = append(tools, todoWriteTool(todos), &questionTool{})
		if props.outputs != nil && h.sendsFiles(def) {
			tools = append(tools, h.sendFileToolFor(props.outputs))
		}
		if _, ok := act["web_search"]; ok {
			switch {
			case def.WebInvalid:
				delete(act, "web_search")
				allowed = slices.DeleteFunc(allowed, func(n string) bool { return n == "web_search" })
			case web.search != nil:
				act["web_search"] = web.dispatchAction
			case web.opts.restricted():
				// The registry's search knows no domain lists or location.
				delete(act, "web_search")
				allowed = slices.DeleteFunc(allowed, func(n string) bool { return n == "web_search" })
			}
		}
		tools = agentToolsAtLevels(def, tools)
		allowed = slices.DeleteFunc(allowed, func(name string) bool { return def.ToolLevel(name) == ToolBlock })
		props.todos = todos
		props.subagents = newSubagentTurn(h.d.Store, props.chatID, props.contextEmit, web)
		props.subagents.progress = props.progress
		tools, err = h.addPluginTools(ctx, &props, baseModel, tools)
		if err != nil {
			return nil, err
		}
		if t := h.agentToolFor(&props, baseModel, web, tools); t != nil {
			tools = append(tools, t)
			agents = t.allowance
		}
		if props.resumeAnswer && !props.codeEnabled {
			tools = append(tools, disabledCodeResume{})
		}
		// A paused call whose tool is gone now (blocked, switched off,
		// definition changed) still needs a tool to resolve it.
		for _, name := range props.resumeTools {
			if !slices.ContainsFunc(tools, func(t tool.Tool) bool { return t.Name() == name }) {
				if name == agui.UserQuestionTool {
					tools = append(tools, &questionTool{resumeOnly: true})
					continue
				}
				tools = append(tools, disabledConnectorResume{name: name})
			}
		}
	}
	var counter FileCounter
	if h.d.Files != nil {
		counter = FileCounterFromLimits(h.d.Files)
	}
	var answerModel model.LLM = baseModel
	if props.steps != nil {
		answerModel = &stepModel{LLM: answerModel, steps: props.steps}
	}
	answerModel = &silenceModel{LLM: answerModel}
	topic, err := h.topicInstruction(ctx, kbID, props)
	if err != nil {
		return nil, err
	}
	gone, goneInstruction, err := h.goneTopics(ctx, kbID, props)
	if err != nil {
		return nil, err
	}
	flow, err := NewAgentFlow(AgentFlowDeps{
		Model:                answerModel,
		ResumeAnswer:         props.resumeAnswer,
		FileInstruction:      props.fileInstruction,
		TopicInstruction:     topic,
		GoneTopics:           gone,
		GoneInstruction:      goneInstruction,
		HasFiles:             props.hasFiles,
		Retriever:            retriever,
		Tools:                tools,
		Instruction:          instruction,
		FileCounter:          counter,
		Allowed:              allowed,
		ActDispatch:          act,
		Available:            h.actionAvailable,
		MaxToolCalls:         maxToolCalls,
		Todos:                todos,
		Agents:               agents,
		Progress:             props.progress,
		Results:              props.results,
		IncludeAnswerHistory: includeHistory,
		Language:             props.language,
	})
	if err != nil {
		return nil, err
	}
	return h.agentRunner(ctx, runner.Config{AppName: agentChatApp, Agent: flow, SessionService: h.d.Sessions, AutoCreateSession: true}, props, baseModel.Name())
}

// topicInstruction tells an agent that its chat's topic is withdrawn, not
// joined or no longer visible, or was released again after some of the chat's
// answers. Without it the turn still runs. A failed access lookup fails the
// turn: a resumed answer would otherwise keep evidence it may not hold any
// more. Only the release date is optional.
func (h *AgentChatHandler) topicInstruction(ctx context.Context, kbID string, props agentChatProps) (string, error) {
	if props.agent == nil || kbID == "" || props.chatID == "" || h.d.Store == nil {
		return "", nil
	}
	visible, state, err := h.d.Store.agentKBAccess(ctx, props.userID, kbID)
	if err != nil {
		return "", fmt.Errorf("agentchat: topic access: %w", err)
	}
	if !visible {
		// Gone since the turn was admitted: nothing of it is evidence now.
		state = topicWithdrawn
	}
	if state != topicAvailable {
		_, instruction := topicRefusal(state.err())
		return instruction, nil
	}
	updated, err := h.d.Store.topicUpdatedSince(ctx, props.chatID, kbID)
	if err != nil {
		logctx.From(ctx).Warn("agentchat: topic release check failed", "chat_id", props.chatID, "error", err)
	}
	if !updated {
		return "", nil
	}
	return topicUpdatedInstruction, nil
}

// actionAvailable reports whether a dead-end tool can run for the user
// now, from the same settings its executor reads, so the client is never
// offered a button that can only fail. Reads the GLOBAL reader: web search
// (research.WebClient) and Confluence read global settings, not KB
// overrides. Any lookup error fails closed.
func (h *AgentChatHandler) actionAvailable(ctx context.Context, sc adkbridge.Scope, tool string) bool {
	switch tool {
	case "web_search":
		// research.WebClient.Search refuses without all three.
		return siteConfigEquals(ctx, h.d.SiteConfig, "web_search_enabled", "true") &&
			siteConfigSet(ctx, h.d.SiteConfig, "google_search_api_key") &&
			siteConfigSet(ctx, h.d.SiteConfig, "google_search_cx")
	case "confluence_import":
		if h.d.ConfluenceConns == nil || !siteConfigEquals(ctx, h.d.SiteConfig, "confluence_enabled", "true") {
			return false
		}
		conn, err := h.d.ConfluenceConns.GetConfluenceConnectionByUserID(ctx, sc.UserID)
		if err != nil {
			logctx.From(ctx).Warn("agentchat: confluence connection lookup", "error", err)
			return false
		}
		return conn != nil
	default:
		return true
	}
}

func siteConfigValue(ctx context.Context, r SiteConfigReader, key string) string {
	if r == nil {
		return ""
	}
	v, err := r.GetSiteConfigValue(ctx, key)
	if err != nil {
		logctx.From(ctx).Warn("agentchat: read site config", "key", key, "error", err)
		return ""
	}
	if v == nil {
		return ""
	}
	return *v
}

func siteConfigEquals(ctx context.Context, r SiteConfigReader, key, want string) bool {
	return siteConfigValue(ctx, r, key) == want
}

func siteConfigSet(ctx context.Context, r SiteConfigReader, key string) bool {
	return siteConfigValue(ctx, r, key) != ""
}

func (h *AgentChatHandler) model(ctx context.Context, kbID, effort string) (*adkbridge.Model, error) {
	if h.d.modelFor != nil {
		return h.d.modelFor(ctx, kbID)
	}
	return adkbridge.NewModelFactory(h.d.AI).For(ctx, kbID, "", h.reasoningLevel(ctx, kbID, effort))
}

// reasoningLevel is the turn's reasoning level: the requested one, raised to
// "medium" when the KB's active role, whose prompt the agent chat answers
// with (kbSystemPrompt), requires reasoning. Without a KB (an independent
// agent) or after a failed read the requested level stays.
func (h *AgentChatHandler) reasoningLevel(ctx context.Context, kbID, effort string) string {
	if effort != "" || kbID == "" {
		return effort
	}
	get := h.d.roleRequiresReasoning
	if get == nil {
		if h.d.Store == nil {
			return effort
		}
		get = h.d.Store.ChatRoleRequiresReasoning
	}
	required, err := get(ctx, kbID, "")
	if err != nil {
		logctx.From(ctx).Warn("agentchat: reading whether the role requires reasoning failed; using the requested level",
			"kb_id", kbID, "error", err)
		return effort
	}
	return kbbehavior.ReasoningLevelFor(effort, required)
}

// answerTools are the answer agent's topic tools: kb_search over the
// turn's retriever (production pipeline, numbered into the turn's sources)
// and memory_read/memory_write when session memory is on for the KB. They
// keep their default policy here; an agent's levels apply in runner.
//
// A tool that asks for approval pauses and resumes inside the workflow
// AgentNode (adk-go v2.9.0 resumes a RequestConfirmation there), so the
// answer agent may hold such tools.
func (h *AgentChatHandler) answerTools(ctx context.Context, kbID string, reader SiteConfigReader, retriever *AgentRetriever) []tool.Tool {
	if retriever == nil {
		return nil
	}
	spec := adkbridge.ToolSpec{
		Name:        "kb_search",
		Description: "Search this knowledge base again, e.g. for a follow-up aspect of the question. Results are numbered like the context; cite them as [n]." + citeThisAnswer,
		InputSchema: json.RawMessage(agentKBSearchSchema),
		Policy:      adkbridge.PolicyFor("kb_search"),
	}
	if retriever.Topics {
		spec.Description, spec.InputSchema = agentTopicKBSearchDescription, json.RawMessage(agentTopicKBSearchSchema)
		if kbID == "" {
			// No attached topic to hold a role on: each topic is checked as
			// it is searched (AgentRetriever.checkView).
			spec.Policy = adkbridge.PolicyFor(topicSearchToolName)
		}
	}
	out := []tool.Tool{adkbridge.NewTool(spec, retriever.Dispatch)}
	if retriever.Topics {
		out = append(out,
			adkbridge.NewTool(adkbridge.ToolSpec{Name: topicSearchToolName, Description: topicSearchDescription,
				InputSchema: json.RawMessage(topicSearchSchema), Policy: adkbridge.PolicyFor(topicSearchToolName)}, h.topicSearchDispatch),
			adkbridge.NewTool(adkbridge.ToolSpec{Name: recommendTopicToolName, Description: recommendTopicDescription,
				InputSchema: json.RawMessage(recommendTopicSchema), Policy: adkbridge.PolicyFor(recommendTopicToolName)}, h.recommendTopicDispatch))
	}
	if kbID == "" {
		return out
	}
	var names []string
	if h.d.SessionMemory != nil && ChatSessionMemoryEnabled(ctx, reader) {
		for _, n := range []string{"memory_read", "memory_write"} {
			if _, ok := registryHas(h.d.Registry, n); ok {
				names = append(names, n)
			}
		}
	}
	if len(names) > 0 {
		more, err := adkbridge.RegistryTools(h.d.Registry, kbID, names)
		if err != nil {
			logctx.From(ctx).Warn("agentchat: registry tools", "tools", names, "error", err)
		} else {
			out = append(out, more...)
		}
	}
	return out
}

// agentToolsAtLevels applies def's levels to its built-in tools: a blocked
// or unlisted tool is dropped, every other one gets its level's approval
// mode. The single gate between the built-in tools and the model.
func agentToolsAtLevels(def *AgentDefinition, tools []tool.Tool) []tool.Tool {
	out := make([]tool.Tool, 0, len(tools))
	for _, t := range tools {
		l := def.ToolLevel(t.Name())
		if l == ToolBlock {
			continue
		}
		out = append(out, adkbridge.WithApproval(t, l.approval()))
	}
	return out
}

// agentChatProps holds validated request options and server-selected turn configuration.
type agentChatProps struct {
	parentID, regenerateID string
	// retryID is the failed answer this turn retries; retry is its run, once
	// admission claimed it.
	retryID string
	retry   *agentRetry
	// progress saves the turn's sources and files while it works.
	progress                  *turnProgress
	plugins                   *pluginTurn
	resumeTools               []string
	contextEmit               agui.Emit
	codeEnabled, resumeAnswer bool
	// outputs collects the files the answer hands to the user.
	outputs         *codeexec.Turn
	steps           *agentSteps
	fileInstruction string
	// skillNote answers a /command while no plugin is live (unavailableSkillNote).
	skillNote     string
	attachmentIDs []string
	agent         *AgentDefinition // server-selected on the independent route
	// book numbers the turn's sources: the retriever, or a bare one in a
	// chat without a topic. The web tools cite into it.
	book           *AgentRetriever
	chatID, userID string
	// results keeps the full text of shortened tool results.
	results *savedResults
	// webUses counts the turn's web tool calls; restored across a pause.
	webUses   map[string]int
	reasoning string // low | medium | high; "" = none
	// todos is the turn's TodoWrite allowance, shared with plugin sub-agents.
	todos *todoAllowance
	// subagents is what the turn's sub-agents share.
	subagents *subagentTurn
	language  string // a supported language, default otherwise
	hasFiles  bool   // attached files the agent can open
}

// agentChatPropsOf reads forwardedProps. Anything malformed or unknown
// falls back to the defaults.
func agentChatPropsOf(in *types.RunAgentInput) agentChatProps {
	out := agentChatProps{language: defaultLanguage}
	fp, _ := in.ForwardedProps.(map[string]any)
	switch v, _ := fp["reasoning"].(string); v {
	case "low", "medium", "high":
		out.reasoning = v
	}
	if v, _ := fp["language"].(string); supportedLanguages[v] {
		out.language = v
	}
	return out
}

// contentTextOf joins the text parts of a message (as agui does for the
// user text it hands TurnStarted).
func contentTextOf(c *genai.Content) string {
	var b strings.Builder
	for _, p := range c.Parts {
		if p != nil {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func writeAgentChatError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
