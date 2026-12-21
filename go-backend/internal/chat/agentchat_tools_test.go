package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/mcp"
)

func noopDispatch(context.Context, string, string, json.RawMessage) (mcp.ToolResult, error) {
	return mcp.ToolResult{}, nil
}

// The oracle is the decision on Atlas#331: internal reads default to allow,
// the rest asks per chat; a saved level wins; an unlisted tool is blocked.
func TestToolLevelDefaultsAndOverrides(t *testing.T) {
	def := AgentDefinitions()[0]
	for name, want := range map[string]ToolLevel{
		"kb_search": ToolAllow, "load_skill": ToolAllow, "memory_read": ToolAllow, "memory_write": ToolAllow,
		"web_search": ToolAskChat, "web_fetch": ToolAskChat, "code_exec": ToolAskChat, "sql_query": ToolBlock,
	} {
		require.Equal(t, want, def.ToolLevel(name), name)
	}
	def.ToolLevels = map[string]ToolLevel{"web_search": ToolAllow, "code_exec": ToolBlock}
	require.Equal(t, ToolAllow, def.ToolLevel("web_search"))
	require.Equal(t, ToolBlock, def.ToolLevel("code_exec"))
	def.Tools = []string{"kb_search"}
	require.Equal(t, ToolBlock, def.ToolLevel("web_search"), "an unlisted tool is blocked whatever its saved level")
}

// The file tools read what load_skill reads: a load_skill restriction saved
// before they existed holds for them until they get levels of their own.
func TestFileToolsFollowSavedSkillLevel(t *testing.T) {
	def := AgentDefinitions()[0]
	for _, name := range []string{readToolName, globToolName, grepToolName} {
		require.Equal(t, ToolAllow, def.ToolLevel(name), name)
	}
	def.ToolLevels = map[string]ToolLevel{"load_skill": ToolBlock, globToolName: ToolAsk}
	require.Equal(t, ToolBlock, def.ToolLevel(readToolName))
	require.Equal(t, ToolBlock, def.ToolLevel(grepToolName))
	require.Equal(t, ToolAsk, def.ToolLevel(globToolName), "a saved file tool level wins")
	require.Equal(t, ToolAllow, def.ToolLevel("kb_search"))
}

func TestEveryListedToolIsInTheCatalog(t *testing.T) {
	for _, d := range AgentDefinitions() {
		for _, name := range d.Tools {
			_, ok := catalogTool(name)
			require.True(t, ok, name)
		}
	}
}

func TestAgentToolsAtLevels(t *testing.T) {
	def := AgentDefinitions()[0]
	def.ToolLevels = map[string]ToolLevel{"kb_search": ToolAsk, "code_exec": ToolBlock, "web_search": ToolAllow}
	in := []tool.Tool{
		adkbridge.NewTool(adkbridge.ToolSpec{Name: "kb_search"}, noopDispatch),
		adkbridge.NewTool(adkbridge.ToolSpec{Name: "code_exec"}, noopDispatch),
		adkbridge.NewTool(adkbridge.ToolSpec{Name: "web_search"}, noopDispatch),
		adkbridge.NewTool(adkbridge.ToolSpec{Name: "sql_query"}, noopDispatch),
	}
	out := agentToolsAtLevels(&def, in)
	got := map[string]adkbridge.Approval{}
	for _, tl := range out {
		got[tl.Name()] = adkbridge.ApprovalOf(tl)
	}
	require.Equal(t, map[string]adkbridge.Approval{"kb_search": adkbridge.ApprovalEach, "web_search": adkbridge.ApprovalNever}, got)
}

func TestWebOptionsNormalize(t *testing.T) {
	o, err := WebOptions{AllowedDomains: []string{" Uni-Giessen.DE. ", "uni-giessen.de"}, Location: WebLocation{City: " Gießen ", Country: "de"}}.normalize()
	require.NoError(t, err)
	require.Equal(t, defaultWebSearchMaxUses, o.SearchMaxUses)
	require.Equal(t, []string{"uni-giessen.de"}, o.AllowedDomains)
	require.Equal(t, WebLocation{City: "Gießen", Country: "DE"}, o.Location)
	for _, bad := range []WebOptions{
		{SearchMaxUses: maxWebToolUses + 1},
		{FetchMaxUses: -1},
		{AllowedDomains: []string{"a.de"}, BlockedDomains: []string{"b.de"}},
		{BlockedDomains: []string{"https://x.de/path"}},
		{BlockedDomains: []string{"localhost"}},
		{Location: WebLocation{Country: "DEU"}},
		{Location: WebLocation{Country: "XX"}},
		{BlockedDomains: []string{"a..de"}},
		{BlockedDomains: []string{"x\x00.de"}},
		{BlockedDomains: []string{"-x.de"}},
		{Location: WebLocation{City: strings.Repeat("x", 101)}},
	} {
		_, err := bad.normalize()
		require.Error(t, err, "%+v", bad)
	}
}

func TestWebOptionsAllowsURL(t *testing.T) {
	allow := WebOptions{AllowedDomains: []string{"uni-giessen.de"}}
	require.True(t, allow.allowsURL("https://www.uni-giessen.de/x"))
	require.True(t, allow.allowsURL("https://uni-giessen.de"))
	require.False(t, allow.allowsURL("https://evil-uni-giessen.de"))
	require.False(t, allow.allowsURL("not a url"))
	block := WebOptions{BlockedDomains: []string{"example.com"}}
	require.False(t, block.allowsURL("https://a.example.com/"))
	require.True(t, block.allowsURL("https://example.org/"))
}

func TestChatGrantFollowsToolLevel(t *testing.T) {
	def := AgentDefinitions()[0]
	def.ToolLevels = map[string]ToolLevel{"web_fetch": ToolAsk}
	require.True(t, chatGrantTool(&def, "web_search"))
	require.False(t, chatGrantTool(&def, "web_fetch"), "ask always never stores a chat allowance")
	require.False(t, chatGrantTool(nil, "code_exec"))
	require.True(t, chatGrantTool(&def, "mcp_x_1"))
	require.True(t, chatGrantTool(&def, "delegate_x_1"))
	require.False(t, chatAllowanceOffered(&def, "web_fetch", nil))
	require.True(t, chatAllowanceOffered(&def, "web_search", nil))
	card := func(key string, perCall bool) map[string]any {
		return map[string]any{"toolConfirmation": map[string]any{"payload": map[string]any{"grantKey": key, "perCall": perCall}}}
	}
	require.False(t, chatAllowanceOffered(&def, "delegate_x_1", card("delegate_x_1:ab:each", true)))
	require.True(t, chatAllowanceOffered(&def, "delegate_x_1", card("delegate_x_1:ab:chat", false)))
	require.False(t, chatAllowanceOffered(&def, "delegate_x_1", map[string]any{"perCall": false}), "the server's card, not a top-level flag")
}

func TestDelegationApprovalIsStrictest(t *testing.T) {
	mk := func(a adkbridge.Approval) tool.Tool {
		return adkbridge.WithApproval(adkbridge.NewTool(adkbridge.ToolSpec{Name: "x"}, noopDispatch), a)
	}
	require.Equal(t, adkbridge.ApprovalNever, delegationApproval([]tool.Tool{mk(adkbridge.ApprovalNever)}))
	require.Equal(t, adkbridge.ApprovalAlways, delegationApproval([]tool.Tool{mk(adkbridge.ApprovalNever), mk(adkbridge.ApprovalAlways)}))
	require.Equal(t, adkbridge.ApprovalEach, delegationApproval([]tool.Tool{mk(adkbridge.ApprovalAlways), mk(adkbridge.ApprovalEach)}))
	child, names := childTools([]tool.Tool{mk(adkbridge.ApprovalAlways)}, []string{"x"})
	require.Empty(t, child, "a tool outside the catalog never reaches a sub-agent")
	require.Empty(t, names)
}

func TestDecodeAgentSettingsTools(t *testing.T) {
	def := AgentDefinitions()[0]
	base := `"name":"Atlas","description":"","max_steps":null,"availability":"all"`
	s, err := decodeAgentSettings(strings.NewReader(`{`+base+`}`), def)
	require.NoError(t, err)
	require.Nil(t, s.tools)
	require.Nil(t, s.web)
	s, err = decodeAgentSettings(strings.NewReader(`{`+base+`,"tools":{"web_search":"allow"},"web":{"search_max_uses":3,"blocked_domains":["x.de"]}}`), def)
	require.NoError(t, err)
	require.Equal(t, map[string]ToolLevel{"web_search": ToolAllow}, s.tools)
	require.Equal(t, 3, s.web.SearchMaxUses)
	require.Equal(t, defaultWebFetchMaxUses, s.web.FetchMaxUses)
	for _, body := range []string{
		`{` + base + `,"tools":{"web_search":"sometimes"}}`,
		`{` + base + `,"tools":{"sql_query":"allow"}}`,
		`{` + base + `,"web":{"search_max_uses":99}}`,
	} {
		_, err := decodeAgentSettings(strings.NewReader(body), def)
		require.Error(t, err, body)
	}
}

// fakeApprovalContext records the confirmation request of a delegation.
type fakeApprovalContext struct {
	agent.StrictContextMock
	confirmation *toolconfirmation.ToolConfirmation
	requested    any
	actions      session.EventActions
}

func (c *fakeApprovalContext) ToolConfirmation() *toolconfirmation.ToolConfirmation {
	return c.confirmation
}
func (c *fakeApprovalContext) RequestConfirmation(_ string, payload any) error {
	c.requested = payload
	return nil
}
func (c *fakeApprovalContext) FunctionCallID() string         { return "call-1" }
func (c *fakeApprovalContext) Actions() *session.EventActions { return &c.actions }

// One approval covers a delegation: the card names the sub-agent's tools,
// a chat allowance skips it unless a tool asks per call, and a denial is a
// result. The oracle is item 4 of Atlas#331.
func TestDelegationAsksOnce(t *testing.T) {
	newCtx := func(allowance bool) *fakeApprovalContext {
		sc := adkbridge.Scope{UserID: "u", ChatApproval: func(context.Context, string, string) (bool, error) { return allowance, nil }}
		return &fakeApprovalContext{StrictContextMock: agent.NewStrictContextMock(adkbridge.WithScope(context.Background(), sc))}
	}
	tools := []string{"web_search", "load_skill"}
	key := delegateGrantKey("delegate_study_1", "c1", tools, adkbridge.ApprovalAlways)
	d := &delegateTool{nestedTool: fakeNested{}, name: "study", approval: adkbridge.ApprovalAlways, tools: tools, grantKey: key}
	require.NotEqual(t, key, delegateGrantKey("delegate_study_1", "c2", tools, adkbridge.ApprovalAlways), "a new revision needs a new approval")
	require.NotEqual(t, key, delegateGrantKey("delegate_study_1", "c1", append(tools, "code_exec"), adkbridge.ApprovalAlways), "a new tool needs a new approval")

	ctx := newCtx(false)
	out, err := d.approve(ctx)
	require.Nil(t, out)
	require.ErrorIs(t, err, tool.ErrConfirmationRequired)
	require.Equal(t, map[string]any{"agent": "study", "tools": tools, "perCall": false, "grantKey": key}, ctx.requested)

	ctx = newCtx(true)
	out, err = d.approve(ctx)
	require.NoError(t, err)
	require.Nil(t, out, "a chat allowance runs the delegation")

	d.approval, d.grantKey = adkbridge.ApprovalEach, delegateGrantKey("delegate_study_1", "c1", tools, adkbridge.ApprovalEach)
	ctx = newCtx(true)
	_, err = d.approve(ctx)
	require.ErrorIs(t, err, tool.ErrConfirmationRequired, "per call ignores the allowance")
	require.Equal(t, true, ctx.requested.(map[string]any)["perCall"])

	ctx = newCtx(false)
	ctx.confirmation = &toolconfirmation.ToolConfirmation{Confirmed: true, Payload: d.grantKey}
	out, err = d.approve(ctx)
	require.NoError(t, err)
	require.Nil(t, out)
	ctx.confirmation = &toolconfirmation.ToolConfirmation{Confirmed: true, Payload: key}
	out, err = d.approve(ctx)
	require.NoError(t, err)
	require.Contains(t, out["error"], "changed", "an approval of another delegation does not run this one")
	ctx.confirmation = &toolconfirmation.ToolConfirmation{Confirmed: false}
	out, err = d.approve(ctx)
	require.NoError(t, err)
	require.Contains(t, out["error"], "denied")

	d.approval = adkbridge.ApprovalNever
	out, err = d.approve(newCtx(false))
	require.NoError(t, err)
	require.Nil(t, out)
	ctx = newCtx(false)
	ctx.confirmation = &toolconfirmation.ToolConfirmation{Confirmed: false}
	out, err = d.approve(ctx)
	require.NoError(t, err)
	require.Contains(t, out["error"], "denied", "a denial stands after the delegation stopped asking")
}

type fakeNested struct{ tool.Tool }

func (fakeNested) Name() string                                   { return "delegate_study_1" }
func (fakeNested) Declaration() *genai.FunctionDeclaration        { return nil }
func (fakeNested) Run(agent.Context, any) (map[string]any, error) { return nil, nil }
