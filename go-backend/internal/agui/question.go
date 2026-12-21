package agui

import (
	"encoding/json"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"google.golang.org/genai"
)

// UserQuestionTool is the agent tool that asks the user something mid-turn
// (Claude's name). It pauses the run as a tool approval does, but its
// interrupt has the reason UserQuestionReason and is answered, not approved.
const UserQuestionTool = "AskUserQuestion"

// UserQuestionReason is the interrupt reason of a UserQuestionTool call.
const UserQuestionReason = "user_question"

// questionInterrupt is the interrupt of a UserQuestionTool call: the
// questions as the tool checked and normalized them (its confirmation
// payload), never the model's raw arguments.
func questionInterrupt(in types.Interrupt, fc *genai.FunctionCall) types.Interrupt {
	in.Reason = UserQuestionReason
	in.Message = "The agent asks a question."
	in.Metadata = types.Metadata{"tool": UserQuestionTool}
	var request struct {
		Confirmation struct {
			Payload struct {
				Questions any `json:"questions"`
			} `json:"payload"`
		} `json:"toolConfirmation"`
	}
	raw, err := json.Marshal(fc.Args)
	if err == nil && json.Unmarshal(raw, &request) == nil {
		in.Metadata["questions"] = request.Confirmation.Payload.Questions
	}
	return in
}
