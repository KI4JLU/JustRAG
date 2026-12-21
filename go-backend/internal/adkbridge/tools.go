package adkbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/mcp"
)

// DispatchFunc executes one tool call for kbID.
type DispatchFunc func(ctx context.Context, kbID, name string, args json.RawMessage) (mcp.ToolResult, error)

// ToolSpec describes one tool exposed to an ADK agent.
type ToolSpec struct {
	// ApprovalRequest builds trusted card data and the grant key for an argument-dependent capability.
	ApprovalRequest func(agent.Context, any) (string, any, error)

	// Authorize checks live permissions before approving or executing this invocation.
	Authorize func(context.Context) error
	// ExternalArguments transmits only model-supplied arguments to a remote endpoint.
	ExternalArguments bool
	Name              string
	Description       string
	InputSchema       json.RawMessage
	Policy            ToolPolicy
	// Timeout bounds one call; 0 is DefaultToolTimeout.
	Timeout time.Duration
	// NoReserve lets a call run up to the run's own deadline, for an agent
	// whose runs keep no AnswerReserve.
	NoReserve bool
}

// ErrForbiddenTool wraps every policy refusal at dispatch.
var ErrForbiddenTool = errors.New("adkbridge: tool forbidden by policy")

type dispatchTool struct {
	spec     ToolSpec
	dispatch DispatchFunc
}

// NewTool wraps a dispatcher-backed tool as an ADK function tool.
func NewTool(spec ToolSpec, dispatch DispatchFunc) tool.Tool {
	// A zero Policy would fail open (no approval, no role floor).
	if spec.Policy == (ToolPolicy{}) {
		spec.Policy = PolicyFor(spec.Name)
	}
	if spec.Timeout <= 0 {
		spec.Timeout = DefaultToolTimeout
	}
	return &dispatchTool{spec: spec, dispatch: dispatch}
}

// RegistryTools exposes the named tools of reg for kbID, each with
// PolicyFor(name). Unknown names are an error.
func RegistryTools(reg *mcp.Registry, kbID string, names []string) ([]tool.Tool, error) {
	out := make([]tool.Tool, 0, len(names))
	for _, n := range names {
		t, ok := reg.Get(kbID, n)
		if !ok {
			return nil, fmt.Errorf("adkbridge: unknown tool %q", n)
		}
		out = append(out, NewTool(ToolSpec{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, Policy: PolicyFor(n), Timeout: t.Timeout},
			func(ctx context.Context, kbID, name string, args json.RawMessage) (mcp.ToolResult, error) {
				return reg.Dispatch(ctx, kbID, name, args)
			}))
	}
	return out, nil
}

func (t *dispatchTool) Name() string        { return t.spec.Name }
func (t *dispatchTool) Description() string { return t.spec.Description }
func (t *dispatchTool) IsLongRunning() bool { return false }

// ProcessRequest packs the declaration into the LLM request.
func (t *dispatchTool) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, t)
}

// Declaration is what the model sees.
func (t *dispatchTool) Declaration() *genai.FunctionDeclaration {
	d := &genai.FunctionDeclaration{Name: t.spec.Name, Description: t.spec.Description}
	if len(t.spec.InputSchema) > 0 {
		d.ParametersJsonSchema = t.spec.InputSchema
	}
	return d
}

// Run executes the tool: the scope, role and privilege checks first (they
// need no args, and a call that can never run must not ask the user for
// approval), then approval (pauses the run), then dispatch. Policy refusals
// and dispatch errors are returned to the model as results so it can
// explain or recover.
func (t *dispatchTool) Run(ctx agent.Context, args any) (map[string]any, error) {
	sc, err := t.checkPolicy(ctx)
	if err != nil {
		return map[string]any{"error": modelVisibleError(ctx, t.spec.Name, err)}, nil
	}
	// A denial stands even when the tool's approval mode changed to never
	// while the call was paused.
	if c := ctx.ToolConfirmation(); c != nil && !c.Confirmed {
		return map[string]any{"error": "The user denied this tool call. It did not run."}, nil
	}
	if t.spec.Policy.Approval != ApprovalNever {
		key, request := t.spec.Name, args
		if t.spec.ApprovalRequest != nil {
			key, request, err = t.spec.ApprovalRequest(ctx, args)
			if err != nil {
				return map[string]any{"error": modelVisibleError(ctx, t.spec.Name, err)}, nil
			}
		}
		// A denial returned above: a result, not an error, so the model
		// explains or goes on without the tool and the turn still answers.
		if ctx.ToolConfirmation() == nil {
			if sc.ChatApproval != nil && t.spec.Policy.Approval == ApprovalAlways {
				approved, err := sc.ChatApproval(ctx, key, ctx.FunctionCallID())
				if err != nil {
					return nil, err
				}
				if approved {
					m, _ := args.(map[string]any)
					return t.result(ctx, m), nil
				}
			}
			if t.spec.Authorize != nil {
				if err := t.spec.Authorize(ctx); err != nil {
					return map[string]any{"error": modelVisibleError(ctx, t.spec.Name, err)}, nil
				}
			}
			if err := ctx.RequestConfirmation(fmt.Sprintf("Approve calling %s?", t.spec.Name), request); err != nil {
				return nil, err
			}
			ctx.Actions().SkipSummarization = true
			return nil, fmt.Errorf("tool %q: %w", t.spec.Name, tool.ErrConfirmationRequired)
		}
	}
	m, _ := args.(map[string]any)
	return t.result(ctx, m), nil
}

// result dispatches and shapes the tool result the model sees.
func (t *dispatchTool) result(ctx context.Context, m map[string]any) map[string]any {
	res, err := t.dispatchChecked(ctx, m)
	if err != nil {
		return map[string]any{"error": modelVisibleError(ctx, t.spec.Name, err)}
	}
	if fn, ok := ctx.Value(resultHookKey{}).(ResultHook); ok && fn != nil {
		id := ""
		if c, ok := ctx.(interface{ FunctionCallID() string }); ok {
			id = c.FunctionCallID()
		}
		fn(id, res)
	}
	out := map[string]any{"result": res.Text}
	if len(res.Chunks) > 0 {
		out["chunks"] = res.Chunks
	}
	if len(res.Structured) > 0 {
		out["structured"] = res.Structured
	}
	return out
}

// ResultHook receives the whole result of a successful tool call, Meta
// included, before the model's view of it is built. callID is the call's
// FunctionCallID, as the AfterTool callback sees it.
type ResultHook func(callID string, res mcp.ToolResult)

type resultHookKey struct{}

// WithResultHook gives the caller of a run what the model does not see of a
// tool result. fn may be called concurrently.
func WithResultHook(ctx context.Context, fn ResultHook) context.Context {
	return context.WithValue(ctx, resultHookKey{}, fn)
}

// modelVisibleError returns the error text the model (and, through the
// AG-UI stream, the client) may see. Policy refusals and unknown tools let
// the model explain or recover; any other dispatch error can carry DB,
// provider or network detail, so it is logged and replaced by "tool failed".
// mcp schema-validation failures have no sentinel and are opaque too.
func modelVisibleError(ctx context.Context, name string, err error) string {
	if msg, ok := visibleMsg(err); ok {
		return msg
	}
	if errors.Is(err, ErrForbiddenTool) || errors.Is(err, ErrNoScope) || errors.Is(err, mcp.ErrUnknownTool) {
		return err.Error()
	}
	logctx.From(ctx).Error("adkbridge: tool dispatch failed", "tool", name, "error", err)
	return "tool failed"
}

// visibleMsg returns the Msg of a mcp.VisibleError anywhere in err's chain
// (Dispatch wraps handler errors), never the wrapper text. An empty Msg is
// not visible: the model must not see a blank error.
func visibleMsg(err error) (string, bool) {
	var ve *mcp.VisibleError
	if errors.As(err, &ve) && ve.Msg != "" {
		return ve.Msg, true
	}
	return "", false
}

// checkPolicy enforces scope, role and privilege for the running user.
func (t *dispatchTool) checkPolicy(ctx context.Context) (Scope, error) {
	return checkScopePolicy(ctx, t.spec.Name, t.spec.Policy)
}

// checkScopePolicy is the scope, role and privilege check shared by the
// model-driven tool path and ExecuteAction.
func checkScopePolicy(ctx context.Context, name string, pol ToolPolicy) (Scope, error) {
	sc, ok := ScopeFrom(ctx)
	if !ok {
		return Scope{}, ErrNoScope
	}
	if !roleAllowed(sc, pol) {
		return Scope{}, fmt.Errorf("%w: %s requires role %s", ErrForbiddenTool, name, pol.RequiresRole)
	}
	if !capabilityAllowed(sc, pol) {
		return Scope{}, fmt.Errorf("%w: %s requires the %s permission on this knowledge base", ErrForbiddenTool, name, pol.RequiresCapability)
	}
	if privilegedInBridge(name) && !sc.AllowPrivileged {
		return Scope{}, fmt.Errorf("%w: %s is privileged", ErrForbiddenTool, name)
	}
	return sc, nil
}

// dispatchChecked re-runs checkPolicy (the scope may differ on a resumed
// run), overwrites the injected ids, then dispatches. Split out so tests
// can call it directly.
func (t *dispatchTool) dispatchChecked(ctx context.Context, args map[string]any) (mcp.ToolResult, error) {
	sc, err := t.checkPolicy(ctx)
	if err != nil {
		return mcp.ToolResult{}, err
	}
	// A copy: the callbacks around the call keep the model's own arguments.
	own := map[string]any{}
	maps.Copy(own, args)
	args = own
	// Never trust ids from the model: a prompt-injected document could
	// otherwise point a tool at another KB or chat.
	if !t.spec.ExternalArguments {
		injectScopeIDs(args, sc)
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return mcp.ToolResult{}, fmt.Errorf("adkbridge: marshal args for %q: %w", t.spec.Name, err)
	}
	limit := t.spec.Timeout
	if !t.spec.NoReserve {
		limit = WorkTime(ctx, limit)
	}
	callCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if t.spec.Authorize != nil {
		if err := t.spec.Authorize(callCtx); err != nil {
			return mcp.ToolResult{}, err
		}
	}
	res, err := t.dispatch(callCtx, sc.KBID, t.spec.Name, raw)
	if err != nil && callCtx.Err() != nil && ctx.Err() == nil {
		if _, ok := visibleMsg(err); !ok {
			logctx.From(ctx).Warn("adkbridge: tool timed out", "tool", t.spec.Name, "error", err)
			err = &mcp.VisibleError{Msg: "The tool took too long and was stopped. Go on without it or try a smaller request."}
		}
	}
	return res, err
}

// injectScopeIDs overwrites kb_id and chat_id with the scope's values; ids
// from the model or client are never trusted.
func injectScopeIDs(args map[string]any, sc Scope) {
	mcp.SetScopeArgs(args, sc.KBID, sc.ChatID)
}

// WithApproval returns t with its approval mode set to a, for a bridge
// tool (NewTool, RegistryTools). Any other tool is returned unchanged: its
// own policy stays in force.
func WithApproval(t tool.Tool, a Approval) tool.Tool {
	d, ok := t.(*dispatchTool)
	if !ok {
		return t
	}
	c := *d
	c.spec.Policy.Approval = a
	return &c
}

// ApprovalOf is the approval mode of a bridge tool, and ApprovalAlways
// for any other tool (its own code decides; assume it may ask).
func ApprovalOf(t tool.Tool) Approval {
	if d, ok := t.(*dispatchTool); ok {
		return d.spec.Policy.Approval
	}
	return ApprovalAlways
}
