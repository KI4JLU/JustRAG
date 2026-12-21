package chat

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/language"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/websearch"
)

// ToolLevel is an admin's permission for one tool of a built-in agent.
type ToolLevel string

const (
	// ToolAllow runs the tool without asking.
	ToolAllow ToolLevel = "allow"
	// ToolAskChat asks before each call; the card may allow it for the chat.
	ToolAskChat ToolLevel = "ask_chat"
	// ToolAsk asks before every call; the card offers no chat allowance.
	ToolAsk ToolLevel = "ask"
	// ToolBlock never offers the tool to the model.
	ToolBlock ToolLevel = "block"
)

func (l ToolLevel) valid() bool {
	return l == ToolAllow || l == ToolAskChat || l == ToolAsk || l == ToolBlock
}

// approval maps a level to the bridge's approval mode.
func (l ToolLevel) approval() adkbridge.Approval {
	switch l {
	case ToolAllow:
		return adkbridge.ApprovalNever
	case ToolAsk:
		return adkbridge.ApprovalEach
	default:
		return adkbridge.ApprovalAlways
	}
}

// Tool groups on the admin page.
const (
	toolGroupRead = "read"
	toolGroupAct  = "act"
)

// agentTool is one built-in tool an agent may offer the model.
type agentTool struct {
	Name  string
	Group string
	// Default applies while the admin has saved no level for the tool:
	// internal reads run without asking, everything that leaves the house
	// or acts asks per chat (decision on Atlas#331, 2026-12-14).
	Default ToolLevel
	// AllowOrBlock: asking before the call makes no sense, so only allow
	// and block can be saved.
	AllowOrBlock bool
}

// levels are the levels an admin may save for the tool.
func (t agentTool) levels() []ToolLevel {
	if t.AllowOrBlock {
		return []ToolLevel{ToolAllow, ToolBlock}
	}
	return []ToolLevel{ToolAllow, ToolAskChat, ToolAsk, ToolBlock}
}

// agentToolCatalog is every built-in tool of the agent chat, in display order.
var agentToolCatalog = []agentTool{
	{Name: "kb_search", Group: toolGroupRead, Default: ToolAllow},
	{Name: "load_skill", Group: toolGroupRead, Default: ToolAllow},
	{Name: readToolName, Group: toolGroupRead, Default: ToolAllow},
	{Name: globToolName, Group: toolGroupRead, Default: ToolAllow},
	{Name: grepToolName, Group: toolGroupRead, Default: ToolAllow},
	{Name: "memory_read", Group: toolGroupRead, Default: ToolAllow},
	{Name: "web_search", Group: toolGroupRead, Default: ToolAskChat},
	{Name: webFetchToolName, Group: toolGroupRead, Default: ToolAskChat},
	{Name: "memory_write", Group: toolGroupAct, Default: ToolAllow},
	{Name: todoWriteToolName, Group: toolGroupAct, Default: ToolAllow},
	{Name: writeToolName, Group: toolGroupAct, Default: ToolAllow},
	{Name: editToolName, Group: toolGroupAct, Default: ToolAllow},
	{Name: bashToolName, Group: toolGroupAct, Default: ToolAllow},
	{Name: sendFileToolName, Group: toolGroupAct, Default: ToolAllow},
	{Name: agentToolName, Group: toolGroupAct, Default: ToolAllow},
	{Name: "code_exec", Group: toolGroupAct, Default: ToolAskChat},
	{Name: agui.UserQuestionTool, Group: toolGroupAct, Default: ToolAllow, AllowOrBlock: true},
}

func catalogTool(name string) (agentTool, bool) {
	i := slices.IndexFunc(agentToolCatalog, func(t agentTool) bool { return t.Name == name })
	if i < 0 {
		return agentTool{}, false
	}
	return agentToolCatalog[i], true
}

// ToolLevel returns the effective level of a built-in tool for d. A tool
// the agent does not list is blocked; a listed tool without a saved level
// keeps its catalog default. Read, Glob and Grep read what load_skill reads
// (besides the chat's own workspace), so until the admin saves a level of their own they follow a saved load_skill
// level: a restriction set before they existed still holds.
func (d AgentDefinition) ToolLevel(name string) ToolLevel {
	if topicTool(name) {
		// Finding and recommending topics is part of searching them.
		name = "kb_search"
	}
	t, ok := catalogTool(name)
	if !ok || !slices.Contains(d.Tools, name) {
		return ToolBlock
	}
	if l, ok := d.ToolLevels[name]; ok {
		if !slices.Contains(t.levels(), l) {
			return ToolAllow // a stored ask level of an AllowOrBlock tool
		}
		return l
	}
	if l, ok := d.ToolLevels["load_skill"]; ok && skillFileTool(name) {
		return l
	}
	return t.Default
}

func skillFileTool(name string) bool {
	return name == readToolName || name == globToolName || name == grepToolName
}

// Web tool options. Caps count calls per turn.
const (
	defaultWebSearchMaxUses = 10
	defaultWebFetchMaxUses  = 10
	maxWebToolUses          = 20
	maxWebDomains           = 50
)

// WebOptions are an agent's settings for web_search and web_fetch.
type WebOptions struct {
	SearchMaxUses  int      `json:"search_max_uses"`
	FetchMaxUses   int      `json:"fetch_max_uses"`
	AllowedDomains []string `json:"allowed_domains"`
	BlockedDomains []string `json:"blocked_domains"`
	// Location is an optional approximate user location: the country
	// (ISO 3166-1 alpha-2) narrows web_search, city and region are told to
	// the model so it can phrase local queries.
	Location WebLocation `json:"location"`
}

// WebLocation is the optional user location of WebOptions.
type WebLocation struct {
	City    string `json:"city"`
	Region  string `json:"region"`
	Country string `json:"country"`
}

func defaultWebOptions() WebOptions {
	return WebOptions{SearchMaxUses: defaultWebSearchMaxUses, FetchMaxUses: defaultWebFetchMaxUses,
		AllowedDomains: []string{}, BlockedDomains: []string{}}
}

// withDefaults fills zero caps and nil lists from the defaults (a stored
// row may predate a key).
func (o WebOptions) withDefaults() WebOptions {
	d := defaultWebOptions()
	if o.SearchMaxUses == 0 {
		o.SearchMaxUses = d.SearchMaxUses
	}
	if o.FetchMaxUses == 0 {
		o.FetchMaxUses = d.FetchMaxUses
	}
	if o.AllowedDomains == nil {
		o.AllowedDomains = []string{}
	}
	if o.BlockedDomains == nil {
		o.BlockedDomains = []string{}
	}
	return o
}

var errInvalidWebOptions = errors.New("invalid web options")

// normalize validates o and returns it with lower-cased, de-duplicated
// domains. A domain is a bare host name ("uni-giessen.de"); it matches
// the host and its subdomains.
func (o WebOptions) normalize() (WebOptions, error) {
	o = o.withDefaults()
	if o.SearchMaxUses < 1 || o.SearchMaxUses > maxWebToolUses || o.FetchMaxUses < 1 || o.FetchMaxUses > maxWebToolUses {
		return o, errInvalidWebOptions
	}
	var err error
	if o.AllowedDomains, err = normalizeDomains(o.AllowedDomains); err != nil {
		return o, err
	}
	if o.BlockedDomains, err = normalizeDomains(o.BlockedDomains); err != nil {
		return o, err
	}
	if len(o.AllowedDomains) > 0 && len(o.BlockedDomains) > 0 {
		// As on the provider APIs: one list or the other, never both.
		return o, errInvalidWebOptions
	}
	loc := &o.Location
	loc.City, loc.Region = strings.TrimSpace(loc.City), strings.TrimSpace(loc.Region)
	loc.Country = strings.ToUpper(strings.TrimSpace(loc.Country))
	if utf8.RuneCountInString(loc.City) > 100 || utf8.RuneCountInString(loc.Region) > 100 ||
		strings.ContainsRune(loc.City+loc.Region, 0) || loc.Country != "" && !isCountryCode(loc.Country) {
		return o, errInvalidWebOptions
	}
	return o, nil
}

// isCountryCode reports whether s is an ISO 3166-1 alpha-2 country code.
func isCountryCode(s string) bool {
	if len(s) != 2 {
		return false
	}
	r, err := language.ParseRegion(s)
	return err == nil && r.IsCountry() && r.String() == s
}

// domainPattern is a lower-case DNS host name of at least two labels.
var domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func normalizeDomains(in []string) ([]string, error) {
	if len(in) > maxWebDomains {
		return nil, errInvalidWebOptions
	}
	out := make([]string, 0, len(in))
	for _, d := range in {
		d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
		if len(d) > 253 || !domainPattern.MatchString(d) {
			return nil, errInvalidWebOptions
		}
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out, nil
}

// restricted reports whether o narrows web access beyond the defaults.
func (o WebOptions) restricted() bool {
	return len(o.AllowedDomains) > 0 || len(o.BlockedDomains) > 0 || o.Location != (WebLocation{})
}

// allowsURL reports whether rawURL's host passes the domain lists.
func (o WebOptions) allowsURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	match := func(list []string) bool {
		return slices.ContainsFunc(list, func(d string) bool { return host == d || strings.HasSuffix(host, "."+d) })
	}
	if len(o.AllowedDomains) > 0 && !match(o.AllowedDomains) {
		return false
	}
	return !match(o.BlockedDomains)
}

// Reasons a catalog tool cannot run, as the admin page shows them. A tool
// with a condition (needs_topic, needs_session_memory, needs_skills) runs
// in a chat that meets it.
const (
	toolReasonBlocked          = "blocked"
	toolReasonWebDisabled      = "web_search_disabled"
	toolReasonWebUnconfigured  = "web_search_not_configured"
	toolReasonSandbox          = "sandbox_unavailable"
	toolReasonNotWired         = "not_available"
	toolReasonWebInvalid       = "web_options_invalid"
	toolConditionTopic         = "needs_topic"
	toolConditionSessionMemory = "needs_session_memory"
	toolConditionSkills        = "needs_skills"
)

// AgentToolStatus is one row of the admin tool list.
type AgentToolStatus struct {
	Name    string    `json:"name"`
	Group   string    `json:"group"`
	Level   ToolLevel `json:"level"`
	Default ToolLevel `json:"default"`
	// Levels are the levels the tool can be set to, absent for all four.
	Levels []ToolLevel `json:"levels,omitempty"`
	// Available is false when the tool can never reach the model now:
	// blocked, switched off or not configured (Reason says which).
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	// Condition, when set, names what a chat needs for an available tool:
	// an attached topic, session memory on that topic, or activated skills.
	Condition string `json:"condition,omitempty"`
}

// toolStatus reports whether a catalog tool can reach the model on this
// deployment: the same gates runner applies per turn.
func (h *AgentChatHandler) toolStatus(ctx context.Context, d AgentDefinition, t agentTool) AgentToolStatus {
	s := AgentToolStatus{Name: t.Name, Group: t.Group, Level: d.ToolLevel(t.Name), Default: t.Default, Available: true}
	if t.AllowOrBlock {
		s.Levels = t.levels()
	}
	if s.Level == ToolBlock {
		s.Available, s.Reason = false, toolReasonBlocked
		return s
	}
	switch t.Name {
	case "kb_search":
		s.Condition = toolConditionTopic
	case "load_skill":
		s.Condition = toolConditionSkills
	case "memory_read", "memory_write":
		s.Condition = toolConditionSessionMemory
		if h.d.SessionMemory == nil || !registryHasName(h.d.Registry, t.Name) {
			s.Available, s.Reason, s.Condition = false, toolReasonNotWired, ""
		}
	case "web_search", webFetchToolName:
		if d.WebInvalid {
			s.Available, s.Reason = false, toolReasonWebInvalid
		} else if reason := h.webUnavailable(ctx, t.Name); reason != "" {
			s.Available, s.Reason = false, reason
		}
	case sendFileToolName:
		if h.d.LibraryFiles == nil {
			s.Available, s.Reason = false, toolReasonNotWired
		}
	case "code_exec":
		if !ChatCodeExecAvailable(ctx, h.d.SiteConfig, h.d.CodeExecutor) {
			s.Available, s.Reason = false, toolReasonSandbox
		}
	}
	return s
}

// webUnavailable is "" when the web tool can run, else the reason. Reads
// the GLOBAL reader: a KB override must not switch web access on.
// web_fetch needs web search switched on but no Google credentials.
func (h *AgentChatHandler) webUnavailable(ctx context.Context, name string) string {
	if name == "web_search" && h.d.WebSearch == nil || name == webFetchToolName && h.d.WebFetcher == nil {
		return toolReasonNotWired
	}
	_, err := websearch.Resolve(ctx, h.d.SiteConfig)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, websearch.ErrDisabled):
		return toolReasonWebDisabled
	case websearch.IsUnavailable(err):
		if name == webFetchToolName {
			return ""
		}
		return toolReasonWebUnconfigured
	default:
		// A failed read never switches a tool on.
		return toolReasonWebDisabled
	}
}

func registryHasName(reg *mcp.Registry, name string) bool {
	_, ok := registryHas(reg, name)
	return ok
}
