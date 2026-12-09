package chat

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
}

// AgentDefinitions returns fresh definitions so callers may apply overrides.
func AgentDefinitions() []AgentDefinition {
	return []AgentDefinition{{
		ID: "atlas", Availability: "all", Name: "Atlas Agent", Description: "Ein Assistent für Gespräche und Fragen zu einem angehängten Thema.",
		Instruction: "You are Atlas Agent. Answer the user's question conversationally in their language. Ground answers about an attached knowledge base in the provided sources and say when the evidence is insufficient.",
		Tools:       []string{"kb_search", "memory_read", "memory_write", "web_search", "code_exec"},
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
