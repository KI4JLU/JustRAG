package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
)

type agentSettings struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	MaxSteps     *int   `json:"max_steps"`
	Availability string `json:"availability"`
}

func settingsOf(d AgentDefinition) agentSettings {
	return agentSettings{Name: d.Name, Description: d.Description, MaxSteps: d.MaxSteps, Availability: d.Availability}
}

// effectiveAgent starts with the same code definition as the runner. A missing
// override row leaves the defaults in force. A failed read refuses admission.
func (h *AgentChatHandler) effectiveAgent(ctx context.Context, id string) (AgentDefinition, bool, error) {
	return h.d.Store.effectiveAgent(ctx, h.d.lookupAgent, id)
}

func (store *PGStore) effectiveAgent(ctx context.Context, lookup func(string) (AgentDefinition, bool), id string) (AgentDefinition, bool, error) {
	d, ok := lookup(id)
	if !ok || store == nil {
		return d, ok, nil
	}
	var s agentSettings
	err := store.pool.QueryRow(ctx, `SELECT display_name,description,max_steps,availability
        FROM harness_agent_settings WHERE agent_id=$1`, d.ID).Scan(&s.Name, &s.Description, &s.MaxSteps, &s.Availability)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return d, true, nil
	case err != nil:
		return AgentDefinition{}, false, fmt.Errorf("read agent settings: %w", err)
	default:
		d.Name, d.Description, d.MaxSteps, d.Availability = s.Name, s.Description, s.MaxSteps, s.Availability
		return d, true, nil
	}
}

func agentVisible(def AgentDefinition, user *auth.Claims) bool {
	if user == nil {
		return false
	}
	return def.Availability == "all" || def.Availability == "admins" && (user.Role == auth.RoleAdmin || user.Role == auth.RoleSuperAdmin)
}

func (h *AgentChatHandler) agentSurfaceEnabled(w http.ResponseWriter, r *http.Request) bool {
	if !readBool(r.Context(), h.d.SiteConfig, "agent_chat_enabled", false) {
		writeAgentChatError(w, http.StatusNotFound, "not_found")
		return false
	}
	return true
}

type adminAgent struct {
	ID                string        `json:"id"`
	Settings          agentSettings `json:"settings"`
	Defaults          agentSettings `json:"defaults"`
	Model             string        `json:"model"`
	Tools             []string      `json:"tools"`
	CodeExecAvailable bool          `json:"code_exec_available"`
	KBToolsAvailable  bool          `json:"kb_tools_available"`
}

// AdminAgents lists the effective definitions, code defaults and runtime capabilities.
func (h *AgentChatHandler) AdminAgents(w http.ResponseWriter, r *http.Request) {
	if !h.agentSurfaceEnabled(w, r) {
		return
	}
	ctx := r.Context()
	model, err := h.model(ctx, "", "")
	if err != nil && !errors.Is(err, ai.ErrNoActiveProvider) {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	modelName := ""
	if model != nil {
		modelName = model.Name()
	}
	defaultsList := AgentDefinitions()
	agents := make([]adminAgent, 0, len(defaultsList))
	for _, defaults := range defaultsList {
		d, ok, err := h.effectiveAgent(ctx, defaults.ID)
		if err != nil {
			writeAsyncAgentError(ctx, w, err)
			return
		}
		if !ok {
			continue
		}
		agents = append(agents, adminAgent{ID: d.ID, Settings: settingsOf(d), Defaults: settingsOf(defaults), Model: modelName, Tools: d.Tools,
			CodeExecAvailable: slices.Contains(d.Tools, "code_exec") && ChatCodeExecAvailable(ctx, h.d.SiteConfig, h.d.CodeExecutor),
			KBToolsAvailable:  slices.Contains(d.Tools, "kb_search"),
		})
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, agents)
}

var errInvalidAgentSettings = errors.New("invalid agent settings")

func decodeAgentSettings(r io.Reader) (agentSettings, error) {
	// Full replacement: missing max_steps is distinct from explicitly clearing it.
	var input struct {
		Name         *string         `json:"name"`
		Description  *string         `json:"description"`
		MaxSteps     json.RawMessage `json:"max_steps"`
		Availability string          `json:"availability"`
	}
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return agentSettings{}, err
	}
	if dec.Decode(new(any)) != io.EOF || input.Name == nil || input.Description == nil || input.MaxSteps == nil {
		return agentSettings{}, errInvalidAgentSettings
	}
	s := agentSettings{Name: strings.TrimSpace(*input.Name), Description: strings.TrimSpace(*input.Description), Availability: input.Availability}
	if err := json.Unmarshal(input.MaxSteps, &s.MaxSteps); err != nil {
		return agentSettings{}, err
	}
	if s.Name == "" || utf8.RuneCountInString(s.Name) > 100 || utf8.RuneCountInString(s.Description) > 1000 ||
		strings.ContainsRune(s.Name, 0) || strings.ContainsRune(s.Description, 0) ||
		s.MaxSteps != nil && (*s.MaxSteps < 1 || *s.MaxSteps > 1000) ||
		!slices.Contains([]string{"all", "admins", "off"}, s.Availability) {
		return agentSettings{}, errInvalidAgentSettings
	}
	return s, nil
}

// UpdateAgent replaces the editable settings and audits the save in the same transaction.
func (h *AgentChatHandler) UpdateAgent(w http.ResponseWriter, r *http.Request) {
	if !h.agentSurfaceEnabled(w, r) {
		return
	}
	id := r.PathValue("agentId")
	if _, ok := LookupAgent(id); !ok {
		writeAgentChatError(w, http.StatusNotFound, "not_found")
		return
	}
	s, err := decodeAgentSettings(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		writeAgentChatError(w, http.StatusBadRequest, "invalid_agent_settings")
		return
	}
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, h.d.Store.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO harness_agent_settings (agent_id,display_name,description,max_steps,availability)
          VALUES ($1,$2,$3,$4,$5) ON CONFLICT (agent_id) DO UPDATE SET display_name=EXCLUDED.display_name,
          description=EXCLUDED.description,max_steps=EXCLUDED.max_steps,availability=EXCLUDED.availability`, id, s.Name, s.Description, s.MaxSteps, s.Availability)
		if err != nil {
			return fmt.Errorf("save agent settings: %w", err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO admin_audit_logs (operator_id,action,target_type,target_id,diff)
           VALUES ($1,'agent_settings.update','harness_agent',$2,$3)`, auth.UserFromContext(ctx).ID, id, s)
		return err
	})
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, s)
}
