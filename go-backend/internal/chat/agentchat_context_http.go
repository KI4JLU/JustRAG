package chat

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/pgxutil"
)

func (h *AgentChatHandler) contextOwner(w http.ResponseWriter, r *http.Request) (adkbridge.Scope, *AgentDefinition, bool) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeAgentChatError(w, 401, "unauthenticated")
		return adkbridge.Scope{}, nil, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || !readBool(r.Context(), h.d.SiteConfig, "agent_chat_enabled", false) {
		writeAgentChatError(w, 404, "thread_not_found")
		return adkbridge.Scope{}, nil, false
	}
	sc := adkbridge.Scope{UserID: user.ID, ChatID: id.String()}
	err = h.d.Store.pool.QueryRow(r.Context(), `SELECT harness_agent_id,COALESCE(kb_id::text,'') FROM chats WHERE id=$1 AND user_id=$2 AND harness_agent_id IS NOT NULL`, sc.ChatID, sc.UserID).Scan(&sc.AgentID, &sc.KBID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = agui.ErrThreadNotFound
	}
	if err != nil {
		writeAsyncAgentError(r.Context(), w, err)
		return sc, nil, false
	}
	def, known, err := h.effectiveAgent(r.Context(), sc.AgentID)
	if err != nil {
		writeAsyncAgentError(r.Context(), w, err)
		return sc, nil, false
	}
	if r.Method == http.MethodPost && (!known || !agentVisible(def, user)) {
		writeAgentChatError(w, 404, "thread_not_found")
		return sc, nil, false
	}
	show := true
	if sc.KBID != "" {
		access, err := kbaccess.ResolveChatAccess(r.Context(), h.d.kbAccess, sc.KBID, user.ID, user.Role, r.Header.Get(kbaccess.PreviewRoleHeader))
		if err != nil {
			writeAsyncAgentError(r.Context(), w, err)
			return sc, nil, false
		}
		if access == nil || !kbaccess.AtLeast(access.Role, kbaccess.RoleView) {
			writeAgentChatError(w, 403, "forbidden")
			return sc, nil, false
		}
		show = access.Capabilities().SeeCitations
	}
	if show {
		// Answers citing a topic that hides its citations hide the context's
		// sources too (Atlas#357).
		topics, err := h.d.Store.chatSourceTopics(r.Context(), sc.ChatID)
		if err != nil {
			writeAsyncAgentError(r.Context(), w, err)
			return sc, nil, false
		}
		for _, kbID := range topics {
			if kbID != sc.KBID && !h.topicCitationsVisible(r.Context(), user.ID, kbID) {
				show = false
				break
			}
		}
	}
	return sc, &def, show
}

// GetAgentContext serves the owner's context ring and summary cards.
func (h *AgentChatHandler) GetAgentContext(w http.ResponseWriter, r *http.Request) {
	sc, def, show := h.contextOwner(w, r)
	if def == nil {
		return
	}
	snap, err := h.d.Store.contextSnapshot(r.Context(), sc)
	if err != nil {
		writeAsyncAgentError(r.Context(), w, err)
		return
	}
	// The initial authorization can race the thread's one allowed attachment
	// (no topic -> one topic). Never return topic-derived prose authorized
	// against the earlier, topic-less binding.
	if sc.KBID == "" {
		bound, err := agentThreadKB(r.Context(), h.d.Store.pool, sc.UserID, sc.AgentID, sc.ChatID)
		if err != nil {
			writeAsyncAgentError(r.Context(), w, err)
			return
		}
		if bound != "" {
			writeAgentChatError(w, http.StatusConflict, "context_busy")
			return
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httputil.WriteJSONCtx(r.Context(), w, 200, buildContextView(snap, h.contextViewSettings(r.Context()), agentInstruction(def), show))
}

var errManualModelBoundary = errors.New("manual compaction reached the answer model")

// Run the same pre-model ADK processor as a live turn, with a threshold of
// one. Stop at the answer model boundary. The session service accepts only
// the summary, so no synthetic question, answer or workflow state is saved.
func (c *agentCompactor) compactNow(ctx context.Context, sc adkbridge.Scope, m *adkbridge.Model) error {
	root, err := llmagent.New(llmagent.Config{Name: "answer", Model: m, BeforeModelCallbacks: []llmagent.BeforeModelCallback{
		func(agent.Context, *model.LLMRequest) (*model.LLMResponse, error) { return nil, errManualModelBoundary },
	}})
	if err != nil {
		return err
	}
	r, err := runner.New(runner.Config{AppName: agentChatApp, Agent: root, SessionService: c, Compaction: c.config()})
	if err != nil {
		return err
	}
	for _, err := range r.Run(adkbridge.WithScope(ctx, sc), sc.UserID, sc.ChatID, nil, agent.RunConfig{}) {
		if err != nil && !errors.Is(err, errManualModelBoundary) {
			return err
		}
	}
	return c.attemptErr
}

// CompactAgentContext serializes maintenance with the row lock used by turn
// admission. The transaction holds one connection for at most one model call.
func (h *AgentChatHandler) CompactAgentContext(w http.ResponseWriter, r *http.Request) {
	sc, def, _ := h.contextOwner(w, r)
	if def == nil {
		return
	}
	if r.Header.Get(kbaccess.PreviewRoleHeader) != "" {
		writeAgentChatError(w, 409, "not_available_in_preview")
		return
	}
	ctx := r.Context()
	m, err := h.model(ctx, "", "")
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	c, err := h.compactor(ctx, m.Name(), nil)
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	c.results = h.newSavedResults(def)
	if !c.settings.enabled {
		writeAgentChatError(w, 409, "context_compaction_disabled")
		return
	}
	err = pgxutil.WithTx(ctx, h.d.Store.pool, func(tx pgx.Tx) error {
		// If another request attached a KB after authorization, retry from a
		// freshly authorized request before reading its session.
		var locked string
		err := tx.QueryRow(ctx, `SELECT id::text FROM chats WHERE id=$1 AND user_id=$2 AND harness_agent_id=$3 AND kb_id IS NOT DISTINCT FROM NULLIF($4,'')::uuid FOR NO KEY UPDATE NOWAIT`, sc.ChatID, sc.UserID, sc.AgentID, sc.KBID).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return agui.ErrThreadNotFound
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
			return &agui.InputError{Status: 409, Code: "context_busy"}
		}
		if err != nil {
			return err
		}
		var busy bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM chat_turns WHERE chat_id=$1 AND status='running')`, sc.ChatID).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return &agui.InputError{Status: 409, Code: "context_busy"}
		}
		c.manual = true
		c.Service = h.d.Sessions.WithFullHistory(agentSessionHistory{tx}, tx)
		if err := c.compactNow(ctx, sc, m); err != nil && !errors.Is(err, session.ErrNotFound) {
			return err
		}
		if !c.stored {
			return &agui.InputError{Status: 409, Code: "context_nothing_to_compact"}
		}
		return nil
	})
	if errors.Is(err, errAgentSummaryFailed) {
		logctx.From(ctx).Error("agent context summary failed", "chat_id", sc.ChatID, "error", err)
		writeAgentChatError(w, http.StatusBadGateway, "context_summary_failed")
		return
	}
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	// Reload after commit through the same authorization path as GET.
	h.GetAgentContext(w, r)
}
