package chat

import "github.com/justrag/go-backend/internal/agui"

// AgentDefinition describes a harness agent independently of any attached KB.
// Only the public catalog fields are serialized by discovery.
type AgentDefinition struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Instruction  string   `json:"-"`
	Tools        []string `json:"-"`
	Availability string   `json:"-"`
	MaxSteps     *int     `json:"-"`
	// ToolLevels holds the admin's saved levels; a listed tool without an
	// entry keeps its catalog default (see ToolLevel).
	ToolLevels map[string]ToolLevel `json:"-"`
	Web        WebOptions           `json:"-"`
	// WebInvalid is set when the stored web options fail validation: the
	// web tools are then off (fail closed), never run without their lists.
	WebInvalid bool `json:"-"`
}

// AgentDefinitions returns fresh definitions so callers may apply overrides.
func AgentDefinitions() []AgentDefinition {
	return []AgentDefinition{{
		ID: "atlas", Availability: "all", Name: "Atlas Agent", Description: "Ein Assistent für Gespräche und Fragen zu einem angehängten Thema.",
		Instruction: "You are Atlas Agent. Answer the user's question conversationally in their language. Ground answers about an attached knowledge base in the provided sources and say when the evidence is insufficient.",
		Tools:       []string{"kb_search", "load_skill", readToolName, globToolName, grepToolName, "memory_read", "memory_write", "web_search", webFetchToolName, todoWriteToolName, writeToolName, editToolName, bashToolName, sendFileToolName, agentToolName, "code_exec", agui.UserQuestionTool},
		ToolLevels:  map[string]ToolLevel{},
		Web:         defaultWebOptions(),
	}}
}

// LookupAgent selects a harness definition by its stable public identifier.
func LookupAgent(id string) (AgentDefinition, bool) {
	for _, d := range AgentDefinitions() {
		if d.ID == id {
			return d, true
		}
	}
	return AgentDefinition{}, false
}
