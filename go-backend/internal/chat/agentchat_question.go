package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/mcp"
)

// Bounds of one AskUserQuestion call and its answer, in runes. questionOutputCap
// holds the longest answer they allow, with every character JSON-escaped.
const (
	maxQuestions              = 4
	minQuestionOptions        = 2
	maxQuestionOptions        = 4
	maxQuestionRunes          = 500
	maxQuestionHeaderRunes    = 12
	maxOptionLabelRunes       = 100
	maxOptionDescriptionRunes = 500
	maxOptionPreviewRunes     = 4000
	maxOtherAnswerRunes       = 1000
	questionOutputCap         = 64 << 10
)

// AgentQuestion is one question the agent asks, in Claude's
// AskUserQuestion shape.
type AgentQuestion struct {
	Question    string                `json:"question"`
	Header      string                `json:"header"`
	Options     []AgentQuestionOption `json:"options"`
	MultiSelect bool                  `json:"multiSelect"`
}

// AgentQuestionOption is one offered answer. Preview is plain text.
type AgentQuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Preview     string `json:"preview,omitempty"`
}

const askUserQuestionDescription = "Ask the user one to four questions and wait for the answers. The turn pauses until the user answers. " +
	"Ask only when the answer changes what you do and you cannot find it out or decide it sensibly yourself; never ask for permission to go on. " +
	"Ask at most once, before you start the work, with every question in one call. " +
	"Offer two to four distinct options per question. Put the option you recommend first and end its label with \"(Empfohlen)\" in German or \"(Recommended)\" in English. " +
	"The user can always type an answer of their own (\"Other\"), so never add such an option. Use multiSelect when several options can apply together. " +
	"Use preview only for something the user must see to compare, such as a short draft; it is shown as plain text. " +
	"Write in the user's language, without citation markers."

const askUserQuestionSchema = `{"type":"object","properties":{"questions":{"type":"array","minItems":1,"maxItems":4,"description":"The questions to ask, each text only once.","items":{"type":"object","properties":{` +
	`"question":{"type":"string","description":"The complete question, ending with a question mark."},` +
	`"header":{"type":"string","description":"A very short label for the question, at most 12 characters, e.g. \"Zeitraum\"."},` +
	`"options":{"type":"array","minItems":2,"maxItems":4,"items":{"type":"object","properties":{` +
	`"label":{"type":"string","description":"The answer in one to five words, different from the other options."},` +
	`"description":{"type":"string","description":"What choosing this option means."},` +
	`"preview":{"type":"string","description":"Optional plain text to compare the option by."}},"required":["label","description"]}},` +
	`"multiSelect":{"type":"boolean","description":"Whether the user may choose several options."}},"required":["question","header","options","multiSelect"]}}},"required":["questions"]}`

const (
	questionSkippedText = "The user skipped the questions and gave no answer. Do not ask again. Go on with sensible assumptions and name them in your answer."
	questionBlockedText = "Asking the user is not available in this chat. Go on with sensible assumptions and name them in your answer."
)

// parseAgentQuestions reads a call's arguments: unknown fields (Claude's
// answers, annotations, metadata) are ignored, texts trimmed, a long
// header cut. Errors name no content (they reach readers without citations).
func parseAgentQuestions(raw json.RawMessage) ([]AgentQuestion, error) {
	var args struct {
		Questions []AgentQuestion `json:"questions"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return nil, &mcp.VisibleError{Msg: "AskUserQuestion needs a questions list with question, header, options and multiSelect."}
	}
	// encoding/json matches keys in any case; the step lists read them exactly.
	var exact map[string]any
	if json.Unmarshal(raw, &exact) != nil || len(args.Questions) <= maxQuestions && len(questionTexts(exact)) != len(args.Questions) {
		return nil, &mcp.VisibleError{Msg: "AskUserQuestion needs a question text in each entry of questions."}
	}
	if len(args.Questions) < 1 || len(args.Questions) > maxQuestions {
		return nil, &mcp.VisibleError{Msg: fmt.Sprintf("AskUserQuestion takes 1 to %d questions.", maxQuestions)}
	}
	seen := make(map[string]bool, len(args.Questions))
	for i := range args.Questions {
		q := &args.Questions[i]
		if msg := q.normalize(); msg != "" {
			return nil, &mcp.VisibleError{Msg: fmt.Sprintf("AskUserQuestion question %d: %s", i+1, msg)}
		}
		if seen[q.Question] {
			return nil, &mcp.VisibleError{Msg: "AskUserQuestion needs a different text for each question."}
		}
		seen[q.Question] = true
	}
	return args.Questions, nil
}

// normalize trims q and returns what is wrong with it, "" if nothing is.
func (q *AgentQuestion) normalize() string {
	q.Question = strings.TrimSpace(q.Question)
	q.Header = strings.TrimSpace(q.Header)
	if utf8.RuneCountInString(q.Header) > maxQuestionHeaderRunes {
		q.Header = strings.TrimSpace(string([]rune(q.Header)[:maxQuestionHeaderRunes-1])) + "…"
	}
	if msg := checkQuestionText("question", q.Question, maxQuestionRunes); msg != "" {
		return msg
	}
	if len(q.Options) < minQuestionOptions || len(q.Options) > maxQuestionOptions {
		return fmt.Sprintf("give %d to %d options.", minQuestionOptions, maxQuestionOptions)
	}
	labels := make(map[string]bool, len(q.Options))
	for i := range q.Options {
		o := &q.Options[i]
		o.Label, o.Description = strings.TrimSpace(o.Label), strings.TrimSpace(o.Description)
		if msg := checkQuestionText("each option label", o.Label, maxOptionLabelRunes); msg != "" {
			return msg
		}
		if utf8.RuneCountInString(o.Description) > maxOptionDescriptionRunes || utf8.RuneCountInString(o.Preview) > maxOptionPreviewRunes {
			return fmt.Sprintf("an option description takes at most %d characters, a preview %d.", maxOptionDescriptionRunes, maxOptionPreviewRunes)
		}
		if strings.ContainsRune(q.Header+o.Description+o.Preview, 0) {
			return "texts must not contain a NUL character."
		}
		if labels[o.Label] {
			return "option labels must differ."
		}
		labels[o.Label] = true
	}
	return ""
}

// checkQuestionText checks a text that identifies a question or an answer.
// It may carry no citation marker: those are stripped for a reader without
// citations, whose answer would then name another text.
func checkQuestionText(what, s string, limit int) string {
	switch {
	case s == "":
		return what + " must not be empty."
	case utf8.RuneCountInString(s) > limit:
		return fmt.Sprintf("%s takes at most %d characters.", what, limit)
	case strings.ContainsRune(s, 0):
		return "texts must not contain a NUL character."
	case StripCitationMarkers(s) != s:
		return what + " must not contain citation markers."
	}
	return ""
}

// questionTool is the agent's AskUserQuestion tool. Its call pauses the
// turn through ADK's tool confirmation, like an approval; the confirmation's
// payload is the user's answer as bindQuestionAnswers checked it.
type questionTool struct {
	// resumeOnly resolves a question asked before an admin blocked the tool:
	// the answer still reaches the model, which is not offered the tool.
	resumeOnly bool
}

func (*questionTool) Name() string        { return agui.UserQuestionTool }
func (*questionTool) Description() string { return askUserQuestionDescription }
func (*questionTool) IsLongRunning() bool { return false }

func (t *questionTool) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	if t.resumeOnly {
		return nil
	}
	return toolutils.PackTool(req, t)
}

// Declaration is what the model sees, nil for a tool that only resumes.
func (t *questionTool) Declaration() *genai.FunctionDeclaration {
	if t.resumeOnly {
		return nil
	}
	return &genai.FunctionDeclaration{Name: t.Name(), Description: t.Description(), ParametersJsonSchema: json.RawMessage(askUserQuestionSchema)}
}

// Run asks (pauses the run), or returns the answer of a resumed call.
func (t *questionTool) Run(ctx agent.Context, args any) (map[string]any, error) {
	if c := ctx.ToolConfirmation(); c != nil {
		payload, _ := c.Payload.(map[string]any)
		if answers := questionAnswers(payload); c.Confirmed && len(answers) > 0 {
			return map[string]any{"answers": answers}, nil
		}
		return map[string]any{"result": questionSkippedText}, nil
	}
	if t.resumeOnly {
		return map[string]any{"error": questionBlockedText}, nil
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("encode questions: %w", err)
	}
	questions, err := parseAgentQuestions(raw)
	if err != nil {
		return map[string]any{"error": err.Error()}, nil
	}
	if err := ctx.RequestConfirmation("The agent asks a question.", map[string]any{"questions": questions}); err != nil {
		return nil, err
	}
	ctx.Actions().SkipSummarization = true
	return nil, fmt.Errorf("tool %q: %w", t.Name(), tool.ErrConfirmationRequired)
}

// pausedInAnswer reports whether the answer agent paused on a tool call (an
// approval or a question), not a dead end: the resume continues that answer.
func pausedInAnswer(interrupts []types.Interrupt) bool {
	return slices.ContainsFunc(interrupts, func(in types.Interrupt) bool {
		return in.Reason == "tool_approval" || in.Reason == agui.UserQuestionReason
	})
}

// bindQuestionInterrupt stores what was asked with the pause. The questions
// are checked again: a model can emit the framework's confirmation call
// itself, with any content. The client gets them as an elicitation form
// (questionSchema), the shape MCP and ACP give a request for user input.
func bindQuestionInterrupt(entry *adkbridge.OpenInterrupt, metadata types.Metadata) error {
	if entry.Reason != agui.UserQuestionReason {
		return nil
	}
	raw, err := json.Marshal(map[string]any{"questions": metadata["questions"]})
	if err != nil {
		return fmt.Errorf("encode asked questions: %w", err)
	}
	questions, err := parseAgentQuestions(raw)
	if err != nil {
		return fmt.Errorf("invalid question pause: %w", err)
	}
	delete(metadata, "questions")
	metadata[requestedSchemaKey] = questionSchema(questions)
	if raw, err = json.Marshal(questions); err != nil {
		return fmt.Errorf("encode asked questions: %w", err)
	}
	entry.Questions = raw
	return nil
}

// requestedSchemaKey names the form in a question interrupt's metadata, as
// MCP's elicitation/create and ACP's elicitation request name it.
const requestedSchemaKey = "requestedSchema"

// questionKey is the form property of the question at index i.
func questionKey(i int) string { return "q" + strconv.Itoa(i+1) }

type schemaObject = map[string]any

// questionSchema is the restricted JSON Schema of MCP elicitation for
// questions: one property per question, q1 to qN in the order asked and all
// required. A single choice is a string with titled consts (oneOf, SEP-1330),
// a multiple choice an array of them (items.anyOf). Header and question are
// title and description; an option's description and preview are its
// annotations. Every question also takes the user's own text instead: a
// string of at most maxOtherAnswerRunes characters (Claude's "Other").
func questionSchema(questions []AgentQuestion) schemaObject {
	properties := make(schemaObject, len(questions))
	required := make([]string, len(questions))
	for i, q := range questions {
		options := make([]schemaObject, len(q.Options))
		for j, o := range q.Options {
			option := schemaObject{"const": o.Label, "title": o.Label}
			if o.Description != "" {
				option["description"] = o.Description
			}
			// Models often repeat the label here; that previews nothing.
			if p := strings.TrimSpace(o.Preview); p != "" && p != o.Label {
				option["preview"] = o.Preview
			}
			options[j] = option
		}
		property := schemaObject{"description": q.Question}
		if q.Header != "" {
			property["title"] = q.Header
		}
		if q.MultiSelect {
			property["type"], property["minItems"], property["uniqueItems"] = "array", 1, true
			property["items"] = schemaObject{"anyOf": options}
		} else {
			property["type"], property["oneOf"] = "string", options
		}
		properties[questionKey(i)], required[i] = property, questionKey(i)
	}
	return schemaObject{"type": "object", "properties": properties, "required": required}
}

var errInvalidAnswer = &agui.InputError{Status: http.StatusBadRequest, Code: "invalid_answer"}

// elicitationResult is the reply to a question interrupt, MCP's
// ElicitResult: "accept" with the form's content, "decline" or "cancel".
type elicitationResult struct {
	Action  string
	Content map[string]json.RawMessage
}

// readElicitationResult reads a resume payload as an elicitation result. Keys
// match exactly (encoding/json would take "Content"); a skip has no content.
func readElicitationResult(payload any) (elicitationResult, bool) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return elicitationResult{}, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return elicitationResult{}, false
	}
	var out elicitationResult
	if json.Unmarshal(fields["action"], &out.Action) != nil {
		return elicitationResult{}, false
	}
	content, hasContent := fields["content"]
	switch {
	case out.Action == "accept" && len(fields) == 2 && hasContent:
		if json.Unmarshal(content, &out.Content) != nil || out.Content == nil {
			return elicitationResult{}, false
		}
		return out, true
	case (out.Action == "decline" || out.Action == "cancel") && len(fields) == 1:
		return out, true
	}
	return elicitationResult{}, false
}

// bindQuestionAnswers checks each answer against the questions stored with
// the claimed pause and puts the result into the confirmation ADK resumes
// with. Runs in the claim's transaction: a refusal leaves the question open.
func bindQuestionAnswers(parent adkbridge.Run, entries []types.ResumeEntry, msg *genai.Content) error {
	for _, p := range parent.Interrupts {
		i := slices.IndexFunc(entries, func(e types.ResumeEntry) bool { return e.InterruptID == p.ID })
		if i < 0 {
			continue
		}
		entry, resp := entries[i], msg.Parts[i].FunctionResponse.Response
		if p.Reason != agui.UserQuestionReason {
			// An approval needs an explicit decision, never an answer.
			payload, _ := entry.Payload.(map[string]any)
			if _, ok := payload["action"]; ok && p.Reason == "tool_approval" {
				return &agui.InputError{Status: http.StatusBadRequest, Code: "bad_resume"}
			}
			continue
		}
		resp["tool"], resp["call_id"] = agui.UserQuestionTool, p.ToolCallID
		switch entry.Status {
		case types.ResumeStatusCancelled:
			resp["confirmed"] = false
		case types.ResumeStatusResolved:
			result, ok := readElicitationResult(entry.Payload)
			if !ok {
				return errInvalidAnswer
			}
			if result.Action != "accept" {
				resp["confirmed"] = false
				continue
			}
			var questions []AgentQuestion
			if err := json.Unmarshal(p.Questions, &questions); err != nil {
				return fmt.Errorf("read stored questions: %w", err)
			}
			answers, ok := checkAnswers(questions, result.Content)
			if !ok {
				return errInvalidAnswer
			}
			resp["confirmed"], resp["payload"] = true, map[string]any{"answers": answers}
		default:
			return errInvalidAnswer
		}
	}
	return nil
}

// checkAnswers returns the answer text per question. ok is false unless
// content has exactly one valid answer per question of questionSchema.
func checkAnswers(questions []AgentQuestion, content map[string]json.RawMessage) (map[string]string, bool) {
	if len(content) != len(questions) {
		return nil, false
	}
	out := make(map[string]string, len(questions))
	for i, q := range questions {
		raw, ok := content[questionKey(i)]
		if !ok {
			return nil, false
		}
		text, ok := q.answer(raw)
		if !ok {
			return nil, false
		}
		out[q.Question] = text
	}
	return out, true
}

// answer is the text of a question's form value: an offered label, for a
// multiple choice a list of them (joined in the order offered), or the
// user's own text in their place.
func (q AgentQuestion) answer(raw json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if slices.ContainsFunc(q.Options, func(o AgentQuestionOption) bool { return o.Label == text }) {
			return text, true
		}
		other := strings.TrimSpace(text)
		if other == "" || utf8.RuneCountInString(other) > maxOtherAnswerRunes || strings.ContainsRune(other, 0) {
			return "", false
		}
		return other, true
	}
	var labels []string
	if !q.MultiSelect || json.Unmarshal(raw, &labels) != nil || len(labels) == 0 {
		return "", false
	}
	var parts []string
	for _, o := range q.Options {
		if slices.Contains(labels, o.Label) {
			parts = append(parts, o.Label)
		}
	}
	if len(parts) != len(labels) {
		return "", false // an unknown label, or one sent twice
	}
	return strings.Join(parts, ", "), true
}

// answeredQuestions are call starts for the questions msg answers: their
// results arrive in this run, their calls were in the paused one.
func answeredQuestions(msg *genai.Content) []events.Event {
	var out []events.Event
	for _, p := range msg.Parts {
		if p == nil || p.FunctionResponse == nil || p.FunctionResponse.Name != toolconfirmation.FunctionCallName {
			continue
		}
		if id, _ := p.FunctionResponse.Response["call_id"].(string); id != "" && p.FunctionResponse.Response["tool"] == agui.UserQuestionTool {
			out = append(out, events.NewToolCallStartEvent(id, agui.UserQuestionTool))
		}
	}
	return out
}

// questionReplies are the replies msg gives to open questions by call id, nil
// answers for a skipped one. They are saved at admission, so a resume that is
// stopped while it is queued, or lost with its server, keeps what the user said.
func questionReplies(msg *genai.Content) map[string]map[string]string {
	var out map[string]map[string]string
	for _, ev := range answeredQuestions(msg) {
		id := ev.(*events.ToolCallStartEvent).ToolCallID
		for _, p := range msg.Parts {
			if p.FunctionResponse == nil || p.FunctionResponse.Response["call_id"] != id {
				continue
			}
			payload, _ := p.FunctionResponse.Response["payload"].(map[string]any)
			if out == nil {
				out = map[string]map[string]string{}
			}
			out[id] = questionAnswers(payload)
		}
	}
	return out
}

// savedReplies adds the result steps of questions whose reply was admitted
// but whose call has no result in the agent's events (yet).
func savedReplies(ctx context.Context, db rowQuerier, answerID string, steps []TrajectoryEvent) ([]TrajectoryEvent, error) {
	var open []string
	for _, e := range steps {
		if e.Reason != agui.UserQuestionTool {
			continue
		}
		if e.Decision == "agent_tool_call" {
			open = append(open, e.ToolCallID)
		} else {
			open = slices.DeleteFunc(open, func(id string) bool { return id == e.ToolCallID })
		}
	}
	if len(open) == 0 {
		return steps, nil
	}
	var replies map[string]map[string]string
	err := db.QueryRow(ctx, `SELECT COALESCE((SELECT agent_state->'questionReplies' FROM chat_turns
		WHERE answer_message_id=$1::uuid ORDER BY started_at DESC LIMIT 1), '{}'::jsonb)`, answerID).Scan(&replies)
	if err != nil {
		return nil, fmt.Errorf("agentchat: saved question replies: %w", err)
	}
	for _, id := range open {
		if answers, ok := replies[id]; ok {
			steps = append(steps, TrajectoryEvent{Stage: "decision", Decision: "agent_tool_call_result", Reason: agui.UserQuestionTool, ToolCallID: id, Answers: answers})
		}
	}
	return steps, nil
}

// questionTexts are the question texts of a call's arguments, valid or not
// (the live step list reads them the same way, web questions.ts).
func questionTexts(args map[string]any) []string {
	list, _ := args["questions"].([]any)
	var out []string
	for _, item := range list[:min(len(list), maxQuestions)] {
		q, _ := item.(map[string]any)
		if s, _ := q["question"].(string); strings.TrimSpace(s) != "" {
			out = append(out, truncateRunes(strings.TrimSpace(s), maxQuestionRunes))
		}
	}
	return out
}

// questionAnswers are the answers in a tool response or a confirmation's
// payload, nil when the user skipped.
func questionAnswers(response map[string]any) map[string]string {
	if answers, ok := response["answers"].(map[string]string); ok {
		return answers
	}
	m, _ := response["answers"].(map[string]any)
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for q, a := range m {
		if s, ok := a.(string); ok {
			out[q] = s
		}
	}
	return out
}

// redactQuestionTexts strips citation markers; only a refused call has any
// (checkQuestionText).
func redactQuestionTexts(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = redactTodoText(s)
	}
	return out
}

// redactQuestionArgs is a call's arguments for a reader without citations:
// the question texts the step list shows. The options stand in the pause.
func redactQuestionArgs(raw string) string {
	var args map[string]any
	if json.Unmarshal([]byte(raw), &args) != nil {
		return "{}"
	}
	questions := []map[string]string{}
	for _, s := range redactQuestionTexts(questionTexts(args)) {
		questions = append(questions, map[string]string{"question": s})
	}
	b, err := json.Marshal(map[string]any{"questions": questions})
	if err != nil {
		return "{}"
	}
	return string(b)
}

// questionResultAnswers is a call's result for a reader without citations:
// the user's own answers, or the error.
func questionResultAnswers(content string) string {
	var m map[string]any
	if json.Unmarshal([]byte(content), &m) == nil {
		if answers := questionAnswers(m); answers != nil {
			if b, err := json.Marshal(map[string]any{"answers": answers}); err == nil {
				return string(b)
			}
		}
	}
	return toolResultErrorOnly(content)
}

// questionAsked and questionAnswered are the question's two rows in the
// agent protocol, as an approval has its request and its decision.
func questionAsked(fc, orig *genai.FunctionCall) protocolEvent {
	details := map[string]any{
		"tool": agui.UserQuestionTool, "interrupt_id": truncateRunes(fc.ID, 256), "call_id": truncateRunes(orig.ID, 256),
	}
	raw, err := json.Marshal(orig.Args)
	if err != nil {
		return eventDetail("agent.question", details)
	}
	if questions, err := parseAgentQuestions(raw); err == nil {
		asked := make([]map[string]any, len(questions))
		for i, q := range questions {
			labels := make([]string, len(q.Options))
			for j, o := range q.Options {
				labels[j] = o.Label
			}
			asked[i] = map[string]any{"question": q.Question, "options": labels, "multiSelect": q.MultiSelect}
		}
		details["questions"] = asked
	}
	return eventDetail("agent.question", details)
}

func questionAnswered(fr *genai.FunctionResponse, answered bool) protocolEvent {
	details := map[string]any{
		"tool": agui.UserQuestionTool, "interrupt_id": truncateRunes(fr.ID, 256), "call_id": fr.Response["call_id"], "answered": answered,
	}
	payload, _ := fr.Response["payload"].(map[string]any)
	if answers := questionAnswers(payload); answered && len(answers) > 0 {
		shown := make(map[string]string, len(answers))
		for q, a := range answers {
			shown[q] = truncateRunes(a, protocolPreviewRunes)
		}
		details["answers"] = shown
	}
	return eventDetail("user.question_answer", details)
}
