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
	"github.com/justrag/go-backend/internal/logctx"
)

type agentSettings struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	MaxSteps     *int   `json:"max_steps"`
	Availability string `json:"availability"`
	// Tools is the effective level of every tool the agent lists.
	Tools map[string]ToolLevel `json:"tools"`
	Web   WebOptions           `json:"web"`
}

func settingsOf(d AgentDefinition) agentSettings {
	tools := make(map[string]ToolLevel, len(d.Tools))
	for _, name := range d.Tools {
		tools[name] = d.ToolLevel(name)
	}
	return agentSettings{Name: d.Name, Description: d.Description, MaxSteps: d.MaxSteps, Availability: d.Availability,
		Tools: tools, Web: d.Web.withDefaults()}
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
	// Raw JSON: a stored value of the wrong shape must not fail the read
	// (discovery and admission depend on it); it fails closed below.
	var levelsRaw, webRaw []byte
	err := store.pool.QueryRow(ctx, `SELECT display_name,description,max_steps,availability,tool_levels,web_options
        FROM harness_agent_settings WHERE agent_id=$1`, d.ID).Scan(&s.Name, &s.Description, &s.MaxSteps, &s.Availability, &levelsRaw, &webRaw)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return d, true, nil
	case err != nil:
		return AgentDefinition{}, false, fmt.Errorf("read agent settings: %w", err)
	default:
		d.Name, d.Description, d.MaxSteps, d.Availability = s.Name, s.Description, s.MaxSteps, s.Availability
		d.ToolLevels = map[string]ToolLevel{}
		var levels map[string]ToolLevel
		if err := json.Unmarshal(levelsRaw, &levels); err != nil {
			// Unreadable levels block every tool until an admin saves
			// them again: never fall back to the more open defaults.
			logctx.From(ctx).Error("agentchat: stored tool levels unreadable", "agent_id", d.ID, "error", err)
			for _, name := range d.Tools {
				d.ToolLevels[name] = ToolBlock
			}
		}
		for name, l := range levels {
			// A stored level the code no longer knows is ignored; the
			// tool keeps its default.
			if l.valid() && slices.Contains(d.Tools, name) {
				d.ToolLevels[name] = l
			}
		}
		var web WebOptions
		if err := json.Unmarshal(webRaw, &web); err != nil {
			d.WebInvalid = true
		} else if web, err := web.normalize(); err == nil {
			d.Web = web
		} else {
			d.WebInvalid = true
		}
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
	ID       string        `json:"id"`
	Settings agentSettings `json:"settings"`
	Defaults agentSettings `json:"defaults"`
	Model    string        `json:"model"`
	Tools    []string      `json:"tools"`
	// ToolStatus is one row per listed tool, in catalog order, with
	// whether it can reach the model and why not.
	ToolStatus []AgentToolStatus `json:"tool_status"`
	// WebInvalid: the stored web options fail validation, so the web tools
	// are off; settings.web shows the defaults until an admin saves.
	WebInvalid        bool `json:"web_invalid,omitempty"`
	CodeExecAvailable bool `json:"code_exec_available"`
	KBToolsAvailable  bool `json:"kb_tools_available"`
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
		status := make([]AgentToolStatus, 0, len(d.Tools))
		for _, t := range agentToolCatalog {
			if slices.Contains(d.Tools, t.Name) {
				status = append(status, h.toolStatus(ctx, d, t))
			}
		}
		agents = append(agents, adminAgent{ID: d.ID, Settings: settingsOf(d), Defaults: settingsOf(defaults), Model: modelName, Tools: d.Tools,
			ToolStatus:        status,
			WebInvalid:        d.WebInvalid,
			CodeExecAvailable: d.ToolLevel("code_exec") != ToolBlock && ChatCodeExecAvailable(ctx, h.d.SiteConfig, h.d.CodeExecutor),
			KBToolsAvailable:  d.ToolLevel("kb_search") != ToolBlock,
		})
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, agents)
}

var errInvalidAgentSettings = errors.New("invalid agent settings")

// savedAgentSettings is a decoded PUT body. Tools and Web are nil when the
// body leaves them out: the stored values are kept.
type savedAgentSettings struct {
	agentSettings
	tools map[string]ToolLevel
	web   *WebOptions
}

// decodeAgentSettings reads a PUT body for def. Name, description and
// max_steps are a full replacement; tools and web are optional, and a body
// without them keeps the stored ones. tools may name only tools def lists.
func decodeAgentSettings(r io.Reader, def AgentDefinition) (savedAgentSettings, error) {
	// Full replacement: missing max_steps is distinct from explicitly clearing it.
	var input struct {
		Name         *string              `json:"name"`
		Description  *string              `json:"description"`
		MaxSteps     json.RawMessage      `json:"max_steps"`
		Availability string               `json:"availability"`
		Tools        map[string]ToolLevel `json:"tools"`
		Web          *WebOptions          `json:"web"`
	}
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return savedAgentSettings{}, err
	}
	if dec.Decode(new(any)) != io.EOF || input.Name == nil || input.Description == nil || input.MaxSteps == nil {
		return savedAgentSettings{}, errInvalidAgentSettings
	}
	s := agentSettings{Name: strings.TrimSpace(*input.Name), Description: strings.TrimSpace(*input.Description), Availability: input.Availability}
	if err := json.Unmarshal(input.MaxSteps, &s.MaxSteps); err != nil {
		return savedAgentSettings{}, err
	}
	if s.Name == "" || utf8.RuneCountInString(s.Name) > 100 || utf8.RuneCountInString(s.Description) > 1000 ||
		strings.ContainsRune(s.Name, 0) || strings.ContainsRune(s.Description, 0) ||
		s.MaxSteps != nil && (*s.MaxSteps < 1 || *s.MaxSteps > 1000) ||
		!slices.Contains([]string{"all", "admins", "off"}, s.Availability) {
		return savedAgentSettings{}, errInvalidAgentSettings
	}
	out := savedAgentSettings{agentSettings: s}
	if input.Tools != nil {
		for name, l := range input.Tools {
			if t, ok := catalogTool(name); !ok || !slices.Contains(t.levels(), l) || !slices.Contains(def.Tools, name) {
				return savedAgentSettings{}, errInvalidAgentSettings
			}
		}
		out.tools = withInheritedFileLevels(input.Tools)
	}
	if input.Web != nil {
		web, err := input.Web.normalize()
		if err != nil {
			return savedAgentSettings{}, errInvalidAgentSettings
		}
		out.web = &web
	}
	return out, nil
}

// withInheritedFileLevels leaves out a file tool (Read, Glob, Grep) whose
// level equals the one it would inherit: load_skill's level in the same body,
// else its catalog default. The admin page sends every level on each save, so
// without this an unrelated edit would pin the inherited levels and a later
// load_skill restriction would no longer reach the file tools.
func withInheritedFileLevels(levels map[string]ToolLevel) map[string]ToolLevel {
	out := make(map[string]ToolLevel, len(levels))
	for name, l := range levels {
		if skillFileTool(name) {
			inherited, ok := levels["load_skill"]
			if !ok {
				t, _ := catalogTool(name)
				inherited = t.Default
			}
			if l == inherited {
				continue
			}
		}
		out[name] = l
	}
	return out
}

// UpdateAgent replaces the editable settings and audits the save in the same transaction.
func (h *AgentChatHandler) UpdateAgent(w http.ResponseWriter, r *http.Request) {
	if !h.agentSurfaceEnabled(w, r) {
		return
	}
	id := r.PathValue("agentId")
	def, ok := LookupAgent(id)
	if !ok {
		writeAgentChatError(w, http.StatusNotFound, "not_found")
		return
	}
	in, err := decodeAgentSettings(http.MaxBytesReader(w, r.Body, 32<<10), def)
	if err != nil {
		writeAgentChatError(w, http.StatusBadRequest, "invalid_agent_settings")
		return
	}
	ctx := r.Context()
	// NULL keeps the stored column (COALESCE), so a client that does not
	// send tools or web leaves them as they were.
	var tools, web any
	if in.tools != nil {
		tools = in.tools
	}
	if in.web != nil {
		web = *in.web
	}
	err = pgx.BeginFunc(ctx, h.d.Store.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO harness_agent_settings (agent_id,display_name,description,max_steps,availability,tool_levels,web_options)
          VALUES ($1,$2,$3,$4,$5,COALESCE($6::jsonb,'{}'),COALESCE($7::jsonb,'{}')) ON CONFLICT (agent_id) DO UPDATE SET display_name=EXCLUDED.display_name,
          description=EXCLUDED.description,max_steps=EXCLUDED.max_steps,availability=EXCLUDED.availability,
          tool_levels=COALESCE($6::jsonb,harness_agent_settings.tool_levels),web_options=COALESCE($7::jsonb,harness_agent_settings.web_options)`,
			id, in.Name, in.Description, in.MaxSteps, in.Availability, tools, web)
		if err != nil {
			return fmt.Errorf("save agent settings: %w", err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO admin_audit_logs (operator_id,action,target_type,target_id,diff)
           VALUES ($1,'agent_settings.update','harness_agent',$2,$3)`, auth.UserFromContext(ctx).ID, id, map[string]any{
			"name": in.Name, "description": in.Description, "max_steps": in.MaxSteps, "availability": in.Availability, "tools": tools, "web": web})
		if err != nil {
			return fmt.Errorf("audit agent settings: %w", err)
		}
		return nil
	})
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	saved, _, err := h.effectiveAgent(ctx, id)
	if err != nil {
		writeAsyncAgentError(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, settingsOf(saved))
}
