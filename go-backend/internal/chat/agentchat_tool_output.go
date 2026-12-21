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

// boundedToolOutput keeps a result within the tool's cap.
func boundedToolOutput(name string, result map[string]any) map[string]any {
	return boundedResponse(name, result, outputCap(name))
}

func boundedResponse(_ string, result map[string]any, limit int) map[string]any {
	return cutResponse(result, limit, func(_, total int) string {
		return fmt.Sprintf("\n[Truncated: complete tool response was %d JSON bytes.]", total)
	})
}

// shortenedResponse is a result cut to limit that names the file with its full
// text, "" for none.
func shortenedResponse(name string, result map[string]any, limit int, path string) map[string]any {
	if path == "" {
		return boundedResponse(name, result, limit)
	}
	return cutResponse(result, limit, func(shown, total int) string { return "\n" + fullTextNote(shown, total, path) })
}

// shortenedWith is a result cut to limit, with the first of notes that fits or,
// without one, how to get the rest.
func shortenedWith(name string, result map[string]any, limit int, notes []string) map[string]any {
	if len(notes) == 0 {
		notes = []string{"[Shortened: these parallel results were too long together. Call the tool again on its own for the rest.]", "[Shortened. Call it on its own.]"}
		if keepsFullText(name) {
			notes = []string{"[Truncated: these parallel results were too long together.]", "[Truncated]"}
		}
	}
	end := ""
	for _, note := range notes {
		end = "\n" + note
		if webTool(name) {
			end = "\n>>>" + end // a page block can be open here
		}
		if jsonLen(end)+len(`{"result":}`) <= limit {
			break
		}
	}
	return cutResponse(result, limit, func(int, int) string { return end })
}

func cutResponse(result map[string]any, limit int, noticeFor func(shown, total int) string) map[string]any {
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
	notice := func(shown int) string { return noticeFor(shown, len(raw)) }
	// JSON string escaping can expand a prefix. Search by bytes and keep the
	// last complete UTF-8 character, including the notice inside the cap.
	lo, hi := 0, min(len(preview), limit)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		part, _ := json.Marshal(map[string]string{key: preview[:mid] + notice(mid)})
		if len(part) <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	for lo > 0 && lo < len(preview) && !utf8.RuneStart(preview[lo]) {
		lo--
	}
	return map[string]any{key: preview[:lo] + notice(lo)}
}

// capAgentToolResult runs after dispatch, before ADK persists or displays the
// result. This also covers plugin tools that do not use the MCP bridge.
// A result that does not fit is saved in full first.
func capAgentToolResult(ctx agent.Context, t tool.Tool, args, result map[string]any, err error, results *savedResults) (map[string]any, error) {
	if err != nil || result == nil {
		return nil, err
	}
	if t.Name() == skillScriptTool {
		// Retain a bounded path even when stdout consumes the entire result budget.
		path, _ := args["path"].(string)
		path = truncateRunes(path, 240)
		encoded, _ := json.Marshal(map[string]string{"path": path})
		out := results.fit(ctx, t.Name(), result, outputCap(t.Name())-len(encoded))
		out["path"] = path
		return out, nil
	}
	return results.fit(ctx, t.Name(), result, outputCap(t.Name())), nil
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
