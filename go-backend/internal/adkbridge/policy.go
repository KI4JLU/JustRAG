package adkbridge

import (
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/mcp"
)

// SideEffect classifies what a tool does outside the conversation.
type SideEffect string

const (
	SideEffectNone          SideEffect = "none"
	SideEffectExternalRead  SideEffect = "external_read"  // query leaves the house (web_search)
	SideEffectKBWrite       SideEffect = "kb_write"       // changes a KB's corpus
	SideEffectExternalWrite SideEffect = "external_write" // changes a system outside JustRAG
)

// Approval says whether a call pauses for the user before it runs.
type Approval string

const (
	ApprovalNever Approval = "never"
	// ApprovalAlways asks before a call unless the user allowed the tool
	// for the chat (Scope.ChatApproval).
	ApprovalAlways Approval = "always"
	// ApprovalEach asks before every call; a chat allowance is ignored.
	ApprovalEach Approval = "each"
)

// RoleNone is the explicit RequiresRole of a tool that needs no topic (KB)
// role, such as code_exec in a chat without a topic. Only this value lifts
// the role requirement; an empty RequiresRole stays refused.
const RoleNone = "none"

// ToolPolicy is enforced at dispatch time by every bridge tool.
type ToolPolicy struct {
	SideEffect   SideEffect
	RequiresRole string // minimum KB role of the RUNNING user
	// RequiresCapability, when set, is a kbaccess source capability the
	// RUNNING user needs on the KB on top of RequiresRole
	// (Scope.Capabilities). The KB-write tools need addSources, so the
	// KB's editor_add_sources flag decides who may add through an agent
	// action exactly as it does on the add routes.
	RequiresCapability kbaccess.Capability
	Approval           Approval
}

var readOnly = ToolPolicy{SideEffect: SideEffectNone, RequiresRole: kbaccess.RoleView, Approval: ApprovalNever}

// kbWrite is the policy of a tool that adds sources to the run's KB: the
// edit role (a viewer never adds) plus the addSources capability, which the
// KB's editor_add_sources / editor_see_sources flags decide for editors.
var kbWrite = ToolPolicy{
	SideEffect:         SideEffectKBWrite,
	RequiresRole:       kbaccess.RoleEdit,
	RequiresCapability: kbaccess.CapAddSources,
	Approval:           ApprovalAlways,
}

// builtinPolicies covers every built-in tool (pinned by TestBuiltinPoliciesCoverKnownTools)
// plus the planned KB-write tools that are not yet registered. Decisions (plan §0, §6b):
// web_search is approval-always (the query leaves the house) and, unlike in
// the legacy paths, needs no AllowPrivileged in the bridge; every KB write
// is approval-always and needs the edit role plus the addSources
// capability (the KB's editor_add_sources and editor_see_sources flags).
var builtinPolicies = map[string]ToolPolicy{
	"kb_search":        readOnly,
	"keyword_search":   readOnly,
	"graph_search":     readOnly,
	"chunk_read":       readOnly,
	"document_outline": readOnly,
	"table_query":      readOnly,
	"calculator":       readOnly,
	"count_mentions":   readOnly,
	"recent_documents": readOnly,
	"memory_read":      readOnly,
	// memory_write only touches the session memory (sessionmem, keyed by the
	// scope-injected chat_id) of the running chat, not long-term user memory.
	"memory_write": readOnly,
	"sql_query":    readOnly, // privileged; gated separately
	// code_exec touches no KB; the sandbox is isolated, so it needs no topic
	// role and no AllowPrivileged (see privilegedInBridge).
	"code_exec": {SideEffect: SideEffectNone, RequiresRole: RoleNone, Approval: ApprovalAlways},
	// The web tools touch no KB, so they need no topic role: an agent chat
	// without a topic offers them too.
	"web_search": {SideEffect: SideEffectExternalRead, RequiresRole: RoleNone, Approval: ApprovalAlways},
	"web_fetch":  {SideEffect: SideEffectExternalRead, RequiresRole: RoleNone, Approval: ApprovalAlways},
	// The topic tools read the user's topic list and check each topic
	// themselves (Atlas#357): an agent chat without a topic offers them too.
	"topic_search":      {SideEffect: SideEffectNone, RequiresRole: RoleNone, Approval: ApprovalNever},
	"recommend_topic":   {SideEffect: SideEffectNone, RequiresRole: RoleNone, Approval: ApprovalNever},
	"confluence_import": kbWrite,
	"library_add_to_kb": kbWrite,
}

// PolicyFor returns the policy for a tool name. Unknown tools (remote MCP
// servers) get the most restrictive policy: we cannot know what they do.
func PolicyFor(name string) ToolPolicy {
	if p, ok := builtinPolicies[name]; ok {
		return p
	}
	return ToolPolicy{SideEffect: SideEffectExternalWrite, RequiresRole: kbaccess.RoleEdit, Approval: ApprovalAlways}
}

var roleRank = map[string]int{kbaccess.RoleView: 1, kbaccess.RoleEdit: 2, kbaccess.RoleAdmin: 3, kbaccess.RoleOwner: 4}

// RoleAtLeast reports whether have meets need. Fails closed: an unknown have
// meets nothing, and an unknown or empty need is never met.
func RoleAtLeast(have, need string) bool {
	h, ok := roleRank[have]
	n, nok := roleRank[need]
	return ok && nok && h >= n
}

// roleAllowed reports whether sc meets pol's RequiresRole. Only the explicit
// RoleNone lifts the requirement; an empty or unknown one fails closed.
func roleAllowed(sc Scope, pol ToolPolicy) bool {
	return pol.RequiresRole == RoleNone || RoleAtLeast(sc.Role, pol.RequiresRole)
}

// capabilityAllowed reports whether sc holds pol's RequiresCapability. A
// policy without one is unaffected; a scope built without capabilities
// holds none, so it fails closed on every policy that names one.
func capabilityAllowed(sc Scope, pol ToolPolicy) bool {
	return pol.RequiresCapability == "" || sc.Capabilities.Has(pol.RequiresCapability)
}

// privilegedInBridge reports whether a tool needs Scope.AllowPrivileged in
// the ADK bridge. web_search is exempt (user decision 2026-10-08): it is
// approval-always instead; code_exec is exempt because it runs in the
// isolated sandbox without access to any KB or secret. mcp.PrivilegedTools — and the legacy paths that
// consult it — are unchanged.
func privilegedInBridge(name string) bool {
	return mcp.PrivilegedTools[name] && name != "web_search" && name != "code_exec"
}
