package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/mcp"
)

// todoWriteToolName is the agent's task list tool. The name and input are
// Claude's (TodoWrite), so skills written for Claude find it.
const todoWriteToolName = agui.TodoWriteTool

// Bounds of one task list. A call past them fails with a message the model
// can act on; the stored step and the live list read the same bounds.
const (
	maxAgentTodos     = 50
	maxAgentTodoRunes = 300
	// maxTodoWrites caps TodoWrite calls per turn, apart from the turn's
	// tool call cap: a model that keeps rewriting its list cannot loop.
	maxTodoWrites = 20
	// maxTodoArgBytes bounds a call's arguments. The live list reads up to
	// twice as much (web toolSteps.ts), so a list the server accepts always
	// shows live.
	maxTodoArgBytes = 256 << 10
)

// Task states, as Claude's TodoWrite names them.
const (
	todoPending    = "pending"
	todoInProgress = "in_progress"
	todoCompleted  = "completed"
)

// AgentTodo is one item of the agent's task list: what to do, its
// present-continuous form shown while it is in progress, and its state.
type AgentTodo struct {
	Content    string `json:"content"`
	ActiveForm string `json:"activeForm"`
	Status     string `json:"status"`
}

const agentTodoWriteSchema = `{"type":"object","properties":{"todos":{"type":"array","description":"The updated task list: every item, each call.","items":{"type":"object","properties":{` +
	`"content":{"type":"string","description":"The task in imperative form, e.g. \"Search the web for sources\"."},` +
	`"activeForm":{"type":"string","description":"The task in present continuous form, shown while it runs, e.g. \"Searching the web for sources\"."},` +
	`"status":{"type":"string","enum":["pending","in_progress","completed"]}},"required":["content","activeForm","status"]}}},"required":["todos"]}`

const agentTodoWriteDescription = "Create and update your task list for this answer; the user sees it while you work. " + todoWriteRules

// subagentTodoWriteDescription is the same tool for a plugin sub-agent,
// whose list the user does not see (only Atlas's list is in the work log).
const subagentTodoWriteDescription = "Create and update your task list for this delegated task, to keep track of your own steps; it is not shown to the user. " + todoWriteRules

// todoWriteRules mirror Claude's TodoWrite guidance: one update per finished
// task, so the user sees the list tick off one item at a time.
const todoWriteRules = "Use it for work with three or more distinct steps, or when the user asks for a plan or a task list; skip it for a simple question. " +
	"When the user asks for a task list, keep it in this tool, not as a list or table in your answer. " +
	"Send the whole list each call. Keep exactly one task in_progress while you work. " +
	"Mark each task completed immediately after finishing it, in its own call, before you start the next one; never batch several completions into one call. " +
	"Add tasks you discover on the way. Write tasks in the user's language."

const agentTodoWriteResult = "The task list is updated. Keep it current and go on with the task in progress."

// parseAgentTodos reads a TodoWrite call's arguments. The list is the
// model's own words: it is stored and shown as given, within the bounds.
//
// Keys match exactly, as in the live list's reader (web todos.ts), not
// case-insensitively as encoding/json would.
func parseAgentTodos(raw json.RawMessage) ([]AgentTodo, error) {
	if len(raw) > maxTodoArgBytes {
		return nil, &mcp.VisibleError{Msg: "TodoWrite's arguments are too long. Send only the tasks, shorter."}
	}
	var args map[string]json.RawMessage
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil || json.Unmarshal(args["todos"], &items) != nil || items == nil {
		return nil, &mcp.VisibleError{Msg: "TodoWrite needs a todos list."}
	}
	if len(items) > maxAgentTodos {
		return nil, &mcp.VisibleError{Msg: fmt.Sprintf("TodoWrite takes at most %d tasks.", maxAgentTodos)}
	}
	todos := make([]AgentTodo, len(items))
	for i, item := range items {
		t := &todos[i]
		_ = json.Unmarshal(item["content"], &t.Content)
		_ = json.Unmarshal(item["activeForm"], &t.ActiveForm)
		_ = json.Unmarshal(item["status"], &t.Status)
		if err := t.validate(); err != "" {
			return nil, &mcp.VisibleError{Msg: fmt.Sprintf("TodoWrite task %d: %s", i+1, err)}
		}
	}
	return todos, nil
}

func (t AgentTodo) validate() string {
	switch {
	case strings.TrimSpace(t.Content) == "" || strings.TrimSpace(t.ActiveForm) == "":
		return "content and activeForm must not be empty."
	case utf8.RuneCountInString(t.Content) > maxAgentTodoRunes || utf8.RuneCountInString(t.ActiveForm) > maxAgentTodoRunes:
		return fmt.Sprintf("content and activeForm take at most %d characters.", maxAgentTodoRunes)
	case t.Status != todoPending && t.Status != todoInProgress && t.Status != todoCompleted:
		return "status must be pending, in_progress or completed."
	}
	return ""
}

// todoArgs is a stored TodoWrite call's list, nil when its arguments are
// not a valid list (the call then failed and shows no list).
func todoArgs(args map[string]any) []AgentTodo {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil
	}
	todos, err := parseAgentTodos(raw)
	if err != nil {
		return nil
	}
	if todos == nil {
		todos = []AgentTodo{}
	}
	return todos
}

// todoWriteTool is the agent's TodoWrite tool, counting its calls against
// the turn's allowance; its level's approval is set
// with the other built-in tools (agentToolsAtLevels). It touches
// nothing outside the conversation: the list lives in the call's
// arguments, which the work log reads (answerSteps, live: the tool call
// events), so the tool itself only checks it.
func todoWriteTool(allowance *todoAllowance) tool.Tool {
	return todoWriteToolWith(allowance, agentTodoWriteDescription)
}

// subagentTodoWriteTool is TodoWrite for a plugin sub-agent: the same
// allowance, a description that does not promise the user a list.
func subagentTodoWriteTool(allowance *todoAllowance) tool.Tool {
	return todoWriteToolWith(allowance, subagentTodoWriteDescription)
}

func todoWriteToolWith(allowance *todoAllowance, description string) tool.Tool {
	return adkbridge.NewTool(adkbridge.ToolSpec{
		Name:        todoWriteToolName,
		Description: description,
		InputSchema: json.RawMessage(agentTodoWriteSchema),
		Policy:      adkbridge.ToolPolicy{SideEffect: adkbridge.SideEffectNone, RequiresRole: adkbridge.RoleNone, Approval: adkbridge.ApprovalNever},
	}, allowance.dispatch)
}

// dispatch runs one TodoWrite call: counted, then checked.
func (a *todoAllowance) dispatch(_ context.Context, _, _ string, raw json.RawMessage) (mcp.ToolResult, error) {
	if !a.use() {
		return mcp.ToolResult{}, &mcp.VisibleError{Msg: todoWritesExhaustedText}
	}
	if _, err := parseAgentTodos(raw); err != nil {
		return mcp.ToolResult{}, err
	}
	return mcp.ToolResult{Text: agentTodoWriteResult}, nil
}

// redactTodos strips citation markers from a task list for a reader
// without seeCitations, the same on the wire (newAgentChatCitationFilter)
// and in the stored steps (redactTrajectory), so both show one list.
func redactTodos(in []AgentTodo) []AgentTodo {
	if in == nil {
		return nil
	}
	out := make([]AgentTodo, len(in))
	for i, t := range in {
		out[i] = AgentTodo{Content: redactTodoText(t.Content), ActiveForm: redactTodoText(t.ActiveForm), Status: t.Status}
	}
	return out
}

// redactTodoText strips the markers; a text that was only markers reads
// "…", so the redacted list stays a valid one (the live list checks it).
func redactTodoText(s string) string {
	if out := stripCitationMarkersExcept(s, nil); strings.TrimSpace(out) != "" {
		return out
	}
	return "…"
}

// redactTodoArgs is a TodoWrite call's arguments with redactTodos applied,
// "{}" when they are not a valid list.
func redactTodoArgs(raw string) string {
	todos, err := parseAgentTodos(json.RawMessage(raw))
	if err != nil {
		return "{}"
	}
	if todos == nil {
		todos = []AgentTodo{}
	}
	b, err := json.Marshal(map[string]any{"todos": redactTodos(todos)})
	if err != nil {
		return "{}"
	}
	return string(b)
}

const todoWritesExhaustedText = "The task list was updated too often in this answer. Finish the answer without updating it again."

// todoAllowance counts one turn's TodoWrite calls, the main agent's and
// its plugin sub-agents' alike (they share the tool), up to maxTodoWrites.
// In an agent turn the count lives in the web turn's call counts (mu, uses),
// which an approval pause checkpoints, so a resumed answer does not start
// a new allowance. The zero value counts on its own.
type todoAllowance struct {
	own  sync.Mutex
	mu   *sync.Mutex
	uses map[string]int
}

func (a *todoAllowance) lock() func() {
	mu := a.mu
	if mu == nil {
		mu = &a.own
	}
	mu.Lock()
	if a.uses == nil {
		a.uses = map[string]int{}
	}
	return mu.Unlock
}

// use counts one call; false past the allowance.
func (a *todoAllowance) use() bool {
	defer a.lock()()
	if a.uses[todoWriteToolName] >= maxTodoWrites {
		return false
	}
	a.uses[todoWriteToolName]++
	return true
}

func (a *todoAllowance) left() bool {
	if a == nil {
		return false
	}
	defer a.lock()()
	return a.uses[todoWriteToolName] < maxTodoWrites
}

// declarations are the tools the model is offered: without TodoWrite once
// its allowance is spent, and only TodoWrite once the other tools' cap is
// (othersSpent). keepAgent and keepFiles say the same of Agent and the file
// tools, which have caps of their own too.
func (a *todoAllowance) declarations(tools []*genai.Tool, othersSpent, keepAgent, keepFiles bool) []*genai.Tool {
	keepTodo := a.left()
	var out []*genai.Tool
	for _, t := range tools {
		if t == nil {
			continue
		}
		keep := slices.DeleteFunc(slices.Clone(t.FunctionDeclarations), func(d *genai.FunctionDeclaration) bool {
			switch {
			case d != nil && d.Name == todoWriteToolName:
				return !keepTodo
			case d != nil && d.Name == agentToolName:
				return !keepAgent
			case d != nil && fileTool(d.Name):
				return !keepFiles
			}
			return othersSpent
		})
		switch {
		case othersSpent:
			// Only function declarations survive a spent cap, as before.
			if len(keep) > 0 {
				out = append(out, &genai.Tool{FunctionDeclarations: keep})
			}
		case len(keep) == len(t.FunctionDeclarations):
			out = append(out, t)
		case len(keep) > 0:
			c := *t
			c.FunctionDeclarations = keep
			out = append(out, &c)
		}
	}
	return out
}
