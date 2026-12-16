package chat

import (
	"encoding/json"
	"fmt"
	"strings"
)

// A2UI (https://a2ui.org/specification/v1.0-a2ui/) describes an interface as
// data that the client renders with its own components. The question card is
// one surface of the spec's basic catalog, written here and never by the model.
const (
	a2uiVersion        = "1.0"
	a2uiBasicCatalog   = "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"
	a2uiOperationsKey  = "a2ui_operations" // AG-UI's name for a list of A2UI messages
	questionSendAction = "answer"
	questionSkipAction = "skip"
)

// questionCardTexts are the texts of the card itself; the questions are in the model's words.
type questionCardTexts struct {
	multi, preview, other, otherHint, incomplete, tooLong, send, skip string
}

func questionCardTextsFor(lang string) questionCardTexts {
	if lang == "en" {
		return questionCardTexts{multi: "You can choose several", preview: "Preview", other: "Your own answer", otherHint: "Optional",
			incomplete: "Answer every question first.", tooLong: "At most 1,000 characters.", send: "Answer", skip: "Skip"}
	}
	return questionCardTexts{multi: "Mehrere Antworten möglich", preview: "Vorschau", other: "Eigene Antwort", otherHint: "Optional",
		incomplete: "Beantworte zuerst jede Frage.", tooLong: "Höchstens 1.000 Zeichen.", send: "Antworten", skip: "Überspringen"}
}

type a2uiObject = map[string]any

func a2uiPath(path string) a2uiObject { return a2uiObject{"@path": path} }

func a2uiCall(name string, args a2uiObject) a2uiObject {
	return a2uiObject{"@call": name, "args": args}
}

func a2uiCheck(condition a2uiObject, message string) a2uiObject {
	return a2uiObject{"condition": condition, "message": message}
}

// questionSurface returns the A2UI messages that show questions as the
// surface id. Its data model holds one {selected, other} per question under
// /answers, in order; "answer" sends that list back, "skip" sends nothing.
func questionSurface(id string, questions []AgentQuestion, lang string) []a2uiObject {
	t := questionCardTextsFor(lang)
	var components []a2uiObject
	add := func(id, component string, props a2uiObject) string {
		c := a2uiObject{"id": id, "component": component}
		for k, v := range props {
			c[k] = v
		}
		components = append(components, c)
		return id
	}
	sections := make([]string, 0, len(questions)+1)
	answers := make([]a2uiObject, len(questions))
	var checks []a2uiObject
	for i, q := range questions {
		key, path := fmt.Sprintf("q%d", i), fmt.Sprintf("/answers/%d", i)
		selected, other := a2uiPath(path+"/selected"), a2uiPath(path+"/other")
		answers[i] = a2uiObject{"selected": []string{}, "other": ""}
		// As checkAnswers: \s lacks U+0085, which Go trims too. The pattern
		// counts characters, as Go does; "length" counts UTF-16 units.
		fits := a2uiCheck(a2uiCall("regex", a2uiObject{"value": other, "pattern": fmt.Sprintf(`^[^\x00]{0,%d}$`, maxOtherAnswerRunes)}), t.tooLong)
		checks = append(checks, fits, a2uiCheck(a2uiCall("or", a2uiObject{"values": []a2uiObject{
			a2uiCall("required", a2uiObject{"value": selected}),
			a2uiCall("regex", a2uiObject{"value": other, "pattern": `[^\s\x85]`}),
		}}), t.incomplete))

		var parts []string
		caption, variant := []string{}, "mutuallyExclusive"
		if q.Header != "" {
			caption = append(caption, q.Header)
		}
		if q.MultiSelect {
			caption, variant = append(caption, t.multi), "multipleSelection"
		}
		if len(caption) > 0 {
			parts = append(parts, add(key+"_caption", "Text", a2uiObject{"text": strings.Join(caption, " · "), "variant": "caption"}))
		}
		options := make([]a2uiObject, len(q.Options))
		var previews []a2uiObject
		for j, o := range q.Options {
			label := o.Label
			if o.Description != "" {
				label += " – " + o.Description
			}
			options[j] = a2uiObject{"label": label, "value": o.Label}
			if p := strings.TrimSpace(o.Preview); p != "" && p != o.Label { // models repeat the label here
				previews = append(previews, a2uiObject{"title": o.Label, "child": add(fmt.Sprintf("%s_preview%d", key, j), "Text", a2uiObject{"text": o.Preview})})
			}
		}
		parts = append(parts, add(key+"_options", "ChoicePicker", a2uiObject{
			"label": q.Question, "variant": variant, "options": options, "value": selected}))
		if len(previews) > 0 {
			parts = append(parts, add(key+"_previews", "Tabs", a2uiObject{"tabs": previews,
				"@accessibility": a2uiObject{"label": t.preview + ": " + q.Question}}))
		}
		parts = append(parts, add(key+"_other", "TextField", a2uiObject{
			"label": t.other, "placeholder": t.otherHint, "value": other,
			"@accessibility": a2uiObject{"label": t.other + ": " + q.Question},
			"@checks":        []a2uiObject{fits},
		}))
		sections = append(sections, add(key, "Column", a2uiObject{"children": parts}))
	}
	button := func(id, label, variant, action string, context a2uiObject, checks []a2uiObject) string {
		props := a2uiObject{"child": add(id+"_label", "Text", a2uiObject{"text": label}), "variant": variant,
			"action": a2uiObject{"event": a2uiObject{"name": action, "context": context}}}
		if checks != nil {
			props["@checks"] = checks
		}
		return add(id, "Button", props)
	}
	sections = append(sections, add("actions", "Row", a2uiObject{"children": []string{
		button("send", t.send, "primary", questionSendAction, a2uiObject{"answers": a2uiPath("/answers")}, checks),
		button("skip", t.skip, "borderless", questionSkipAction, a2uiObject{}, nil),
	}}))
	add("root", "Column", a2uiObject{"children": sections})

	return []a2uiObject{
		{"version": a2uiVersion, "createSurface": a2uiObject{"surfaceId": id, "catalogId": a2uiBasicCatalog}},
		{"version": a2uiVersion, "updateDataModel": a2uiObject{"surfaceId": id, "path": "/", "value": a2uiObject{"answers": answers}}},
		{"version": a2uiVersion, "updateComponents": a2uiObject{"surfaceId": id, "components": components}},
	}
}

// surfaceAction is the part of A2UI's renderer-to-agent "action" message a
// resume is decided by. The rest (timestamp, source component) is not read.
type surfaceAction struct {
	Version string `json:"version"`
	Action  *struct {
		Name      string          `json:"name"`
		SurfaceID string          `json:"surfaceId"`
		Context   json.RawMessage `json:"context"`
	} `json:"action"`
}

// readSurfaceAction reads a resume payload as the action of surface id.
func readSurfaceAction(payload any, id string) (name string, context json.RawMessage, ok bool) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", nil, false
	}
	var in surfaceAction
	if json.Unmarshal(raw, &in) != nil || in.Version != a2uiVersion || in.Action == nil || in.Action.SurfaceID != id {
		return "", nil, false
	}
	return in.Action.Name, in.Action.Context, true
}
