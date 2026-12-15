package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/sandbox"
)

const skillScriptTool = "run_skill_script"
const skillGrantPrefix = skillScriptTool + ":"

type scriptApproval struct {
	sandbox.SkillScript
	PluginID  string `json:"plugin_id"`
	Plugin    string `json:"plugin"`
	Commit    string `json:"commit"`
	Command   string `json:"command"`
	Script    string `json:"script"`
	Size      int    `json:"script_size_bytes"`
	Truncated bool   `json:"script_truncated"`
}

func (a scriptApproval) grantKey() string {
	raw, _ := json.Marshal([]any{a.PluginID, a.Commit, a.Skill, a.Path, a.Args, a.Stdin})
	hash := sha256.Sum256(raw)
	return skillGrantPrefix + hex.EncodeToString(hash[:])
}

// request comes from ADK's server-authored confirmation event, including when
// the ADK value is still a struct and has not round-tripped through JSON.
func bindScriptInterrupt(entry *adkbridge.OpenInterrupt, request any) {
	if strings.HasPrefix(entry.Tool, delegateToolPrefix) {
		// The server's grant key, never one from the client.
		if key, _ := delegateCard(request); strings.HasPrefix(key, entry.Tool+":") {
			entry.GrantKey = key
		}
		return
	}
	if entry.Tool != skillScriptTool {
		return
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return
	}
	var card struct {
		Confirmation struct {
			Payload scriptApproval `json:"payload"`
		} `json:"toolConfirmation"`
	}
	if json.Unmarshal(raw, &card) != nil {
		return
	}
	a := card.Confirmation.Payload
	if a.PluginID == "" || !pluginCommit.MatchString(a.Commit) || !a.Valid() {
		return
	}
	entry.GrantKey = a.grantKey()
	entry.ScriptPath = a.Path
}

// Only the claimed server-side interrupt can bind a confirmation to code.
// PrepareInput discarded any grant identity supplied by the client.
func bindScriptAnswers(parent adkbridge.Run, entries []types.ResumeEntry, msg *genai.Content) {
	for _, p := range parent.Interrupts {
		if strings.HasPrefix(p.Tool, delegateToolPrefix) {
			bindDelegateAnswer(p, entries, msg)
			continue
		}
		if p.Tool != skillScriptTool {
			continue
		}
		for i, e := range entries {
			if p.ID != e.InterruptID {
				continue
			}
			resp := msg.Parts[i].FunctionResponse.Response
			resp["payload"] = p.GrantKey
			resp["path"] = p.ScriptPath
			resp["tool"] = skillScriptTool
			if input, ok := e.Payload.(map[string]any); ok && input["scope"] == "chat" {
				resp["scope"] = "chat"
			}
		}
	}
}

// bindDelegateAnswer gives a delegation's confirmation the grant key the
// server stored with the interrupt.
func bindDelegateAnswer(p adkbridge.OpenInterrupt, entries []types.ResumeEntry, msg *genai.Content) {
	for i, e := range entries {
		if p.ID == e.InterruptID {
			msg.Parts[i].FunctionResponse.Response["payload"] = p.GrantKey
		}
	}
}

func hasSkillScript(skills map[string]installedSkill) bool {
	for _, s := range skills {
		for path := range s.Files {
			if sandbox.SafeSkillPath(path) && strings.HasSuffix(path, ".py") {
				return true
			}
		}
	}
	return false
}

var plainArg = regexp.MustCompile(`^[a-zA-Z0-9_./:=,+@%-]+$`)

func displayCommand(path string, args []string) string {
	argv := append([]string{"python3", "--", path}, args...)
	for i, v := range argv {
		if !plainArg.MatchString(v) {
			argv[i] = "'" + strings.ReplaceAll(v, "'", "'\\''") + "'"
		}
	}
	return strings.Join(argv, " ")
}

func (h *AgentChatHandler) scriptTool(props *agentChatProps, skills map[string]installedSkill) tool.Tool {
	p := props.plugins
	resolve := func(ctx context.Context, raw json.RawMessage) (scriptApproval, installedSkill, error) {
		var in sandbox.SkillScript
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil {
			return scriptApproval{}, installedSkill{}, errScriptArgs
		}
		s, ok := skills[in.Skill]
		if !ok {
			return scriptApproval{}, s, errScriptArgs
		}
		in.Skill = s.Name // the catalog alias may include a plugin UUID
		if in.Args == nil {
			in.Args = []string{}
		}
		body, ok := s.Files[in.Path]
		if !in.Valid() || !ok {
			return scriptApproval{}, s, errScriptArgs
		}
		if !h.codeAvailable(ctx, props.agent) {
			return scriptApproval{}, s, errPluginRevoked
		}
		if err := p.authorize(ctx, s.plugin, s.commit, nil); err != nil {
			return scriptApproval{}, s, err
		}
		var name string
		for _, plugin := range p.plugins {
			if plugin.ID == s.plugin {
				name = plugin.Name
				break
			}
		}
		preview := body
		if len(preview) > 8192 {
			preview = preview[:8192]
			for !utf8.ValidString(preview) {
				preview = preview[:len(preview)-1]
			}
		}
		return scriptApproval{SkillScript: in, PluginID: s.plugin, Plugin: name, Commit: s.commit, Command: displayCommand(in.Path, in.Args), Script: preview, Size: len(body), Truncated: len(body) > len(preview)}, s, nil
	}
	spec := adkbridge.ToolSpec{Name: skillScriptTool, Description: "Run a live skill’s Python script with positional arguments and optional standard input. Write outputs in /work/out.",
		InputSchema:       json.RawMessage(`{"type":"object","additionalProperties":false,"required":["skill","path"],"properties":{"skill":{"type":"string"},"path":{"type":"string"},"args":{"type":"array","items":{"type":"string"}},"stdin":{"type":"string"}}}`),
		ExternalArguments: true, Policy: adkbridge.ToolPolicy{Approval: adkbridge.ApprovalAlways, RequiresRole: adkbridge.RoleNone, SideEffect: adkbridge.SideEffectNone},
		ApprovalRequest: func(ctx agent.Context, args any) (string, any, error) {
			raw, err := json.Marshal(args)
			if err != nil {
				return "", nil, errScriptArgs
			}
			card, _, err := resolve(ctx, raw)
			if err != nil {
				return "", nil, err
			}
			key := card.grantKey()
			if c := ctx.ToolConfirmation(); c != nil && c.Payload != key {
				return "", nil, errPluginRevoked
			}
			return key, card, nil
		},
	}
	return adkbridge.NewTool(spec, func(ctx context.Context, _, _ string, raw json.RawMessage) (mcp.ToolResult, error) {
		card, s, err := resolve(ctx, raw)
		if err != nil {
			return mcp.ToolResult{}, err
		}
		files := maps.Clone(s.Files)
		definition := s.Definition
		if definition == "" {
			definition = fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n%s", s.Name, quoteYAML(s.Description), s.Body)
		}
		files["SKILL.md"] = definition
		output, err := h.d.CodeExecutor.RunSkill(ctx, card.SkillScript, files)
		return mcp.ToolResult{Text: output}, err
	})
}
func quoteYAML(value string) string { b, _ := json.Marshal(value); return string(b) }

var errScriptArgs = &mcp.VisibleError{Msg: "Choose a listed skill and its exact relative Python script path, with valid arguments and stdin."}
