package chat

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"

	"github.com/justrag/go-backend/internal/agui"
)

// Caps apply to the complete serialized function response, including chunks
// and structured data. On overflow prefer the tool's human-readable result.
func outputCap(name string) int {
	switch name {
	case "code_exec":
		return 8 << 10
	case "kb_search":
		return 16 << 10
	case readToolName, globToolName, grepToolName, bashToolName:
		// The file tools fit their text into fileToolBudget themselves.
		return fileToolOutputCap
	case agentToolName:
		return subagentOutputCap
	case "web_search", webFetchToolName:
		// The web tools fit their pages into this themselves (fitWebPages,
		// fitPage), so whole pages reach the model.
		return webToolOutputCap
	case agui.UserQuestionTool:
		// Never cut: the answers are bounded where they are accepted.
		return questionOutputCap
	default:
		return 8 << 10
	}
}

func boundedToolOutput(name string, result map[string]any) map[string]any {
	return boundedResponse(name, result, outputCap(name))
}
func boundedResponse(name string, result map[string]any, limit int) map[string]any {
	raw, err := json.Marshal(result)
	if err != nil {
		return map[string]any{"error": "tool returned an invalid result"}
	}
	if len(raw) <= limit {
		return result
	}
	key := "result"
	preview, ok := result[key].(string)
	if !ok || preview == "" {
		if msg, ok := result["error"].(string); ok {
			key, preview = "error", msg
		} else {
			preview = string(raw)
		}
	}
	notice := fmt.Sprintf("\n[Truncated: complete tool response was %d JSON bytes.]", len(raw))
	// JSON string escaping can expand a prefix. Search by bytes and keep the
	// last complete UTF-8 character, including the notice inside the cap.
	lo, hi := 0, min(len(preview), limit)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		part, _ := json.Marshal(map[string]string{key: preview[:mid] + notice})
		if len(part) <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	for lo > 0 && lo < len(preview) && !utf8.RuneStart(preview[lo]) {
		lo--
	}
	return map[string]any{key: preview[:lo] + notice}
}

// capAgentToolResult runs after dispatch, before ADK persists or displays the
// result. This also covers plugin tools that do not use the MCP bridge.
func capAgentToolResult(_ agent.Context, t tool.Tool, args, result map[string]any, err error) (map[string]any, error) {
	if err != nil || result == nil {
		return nil, err
	}
	if t.Name() == skillScriptTool {
		// Retain a bounded path even when stdout consumes the entire result budget.
		path, _ := args["path"].(string)
		path = truncateRunes(path, 240)
		encoded, _ := json.Marshal(map[string]string{"path": path})
		out := boundedResponse(t.Name(), result, outputCap(t.Name())-len(encoded))
		out["path"] = path
		return out, nil
	}
	return boundedToolOutput(t.Name(), result), nil
}

func boundedToolText(name, text string) string {
	limit := outputCap(name)
	if len(text) <= limit {
		return text
	}
	notice := fmt.Sprintf("\n[Truncated: complete %s text was %d bytes.]", name, len(text))
	cut := limit - len(notice)
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + notice
}
