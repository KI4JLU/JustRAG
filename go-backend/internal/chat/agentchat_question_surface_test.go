package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
)

const a2uiSpec = "https://a2ui.org/specification/v1_0/"

// a2uiSchema compiles one of the official A2UI schemas in testdata/a2ui.
func a2uiSchema(t *testing.T, location string) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	c.UseRegexpEngine(func(expr string) (jsonschema.Regexp, error) {
		// Go knows no XID classes; they only name extension keys, which the card has none of.
		return regexp.Compile(strings.NewReplacer(`\p{XID_Start}`, `\pL`, `\p{XID_Continue}`, `\pL\pN_`).Replace(expr))
	})
	for file, url := range map[string]string{
		"agent_to_renderer.json": a2uiSpec + "agent_to_renderer.json",
		"renderer_to_agent.json": a2uiSpec + "renderer_to_agent.json",
		"common_types.json":      a2uiSpec + "common_types.json",
		"catalog.json":           a2uiBasicCatalog,
	} {
		raw, err := os.Open(filepath.Join("testdata", "a2ui", file))
		require.NoError(t, err)
		doc, err := jsonschema.UnmarshalJSON(raw)
		require.NoError(t, raw.Close())
		require.NoError(t, err)
		require.NoError(t, c.AddResource(url, doc))
		if file == "common_types.json" { // the catalog refers to it relative to itself
			require.NoError(t, c.AddResource(a2uiSpec+"catalogs/basic/common_types.json", withoutID(doc)))
		}
	}
	s, err := c.Compile(location)
	require.NoError(t, err)
	return s
}

func withoutID(doc any) any {
	out := map[string]any{}
	for k, v := range doc.(map[string]any) {
		if k != "$id" {
			out[k] = v
		}
	}
	return out
}

// wireJSON is v as a client decodes it.
func wireJSON(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(string(raw)))
	require.NoError(t, err)
	return doc
}

// Oracle: the official A2UI v1.0 schemas. Every message, component and check
// of the smallest and the largest card is valid, and no id dangles.
func TestQuestionSurfaceMatchesSpec(t *testing.T) {
	full := make([]AgentQuestion, maxQuestions)
	for i := range full {
		full[i] = AgentQuestion{Question: strings.Repeat("?", i+1), Header: "Kopf", MultiSelect: i%2 == 0}
		for _, label := range []string{"a", "b", "c", "d"} {
			full[i].Options = append(full[i].Options, AgentQuestionOption{Label: label, Description: "Text", Preview: "# x\n{\"@path\":\"/\"}"})
		}
	}
	message, component, function := a2uiSchema(t, a2uiSpec+"agent_to_renderer.json"),
		a2uiSchema(t, a2uiBasicCatalog+"#/$defs/anyComponent"), a2uiSchema(t, a2uiBasicCatalog+"#/$defs/anyFunction")
	require.Error(t, component.Validate(wireJSON(t, a2uiObject{"id": "x", "component": "ChoicePicker"})), "the oracle refuses a wrong component")
	require.Error(t, function.Validate(wireJSON(t, a2uiCall("length", a2uiObject{}))), "the oracle refuses a wrong call")
	for _, lang := range []string{"de", "en"} {
		for _, questions := range [][]AgentQuestion{askedQuestions[:1], askedQuestions, full} {
			surface := questionSurface("q", questions, lang)
			for _, m := range surface {
				require.NoError(t, message.Validate(wireJSON(t, m)))
			}
			ids, used := map[string]bool{}, map[string]bool{"root": true}
			for _, c := range surface[2]["updateComponents"].(a2uiObject)["components"].([]a2uiObject) {
				require.NoError(t, component.Validate(wireJSON(t, c)), c["id"])
				id := c["id"].(string)
				require.False(t, ids[id], "duplicate id %s", id)
				ids[id] = true
				children, _ := c["children"].([]string)
				for _, child := range children {
					used[child] = true
				}
				if child, ok := c["child"].(string); ok {
					used[child] = true
				}
				tabs, _ := c["tabs"].([]a2uiObject)
				for _, tab := range tabs {
					used[tab["child"].(string)] = true
				}
				checks, _ := c["@checks"].([]a2uiObject)
				for _, check := range checks {
					call := check["condition"].(a2uiObject)
					require.NoError(t, function.Validate(wireJSON(t, call)))
					nested, _ := call["args"].(a2uiObject)["values"].([]a2uiObject)
					for _, n := range nested {
						require.NoError(t, function.Validate(wireJSON(t, n)))
					}
				}
			}
			require.Equal(t, ids, used, "every component has a place, every reference a component")
		}
	}
	require.NoError(t, a2uiSchema(t, a2uiSpec+"renderer_to_agent.json").Validate(wireJSON(t, cardAction("q", questionSendAction, map[string]any{}))),
		"the tests answer with a real A2UI message")
}

// The card's initial data model is no answer yet, and it has the shape the
// answer is read in.
func TestQuestionSurfaceDataModel(t *testing.T) {
	model := questionSurface("q", askedQuestions, "de")[1]["updateDataModel"].(a2uiObject)["value"].(a2uiObject)
	raw, err := json.Marshal(model)
	require.NoError(t, err)
	_, ok := checkAnswers(askedQuestions, raw)
	require.False(t, ok)
	for i, label := range []string{"2025", "Web"} {
		model["answers"].([]a2uiObject)[i]["selected"] = []string{label}
	}
	raw, err = json.Marshal(model)
	require.NoError(t, err)
	got, ok := checkAnswers(askedQuestions, raw)
	require.True(t, ok)
	require.Equal(t, map[string]string{"Welcher Zeitraum?": "2025", "Welche Quellen?": "Web"}, got)
}

// question_surface.json is this card as the server sends it. The web app's
// AgentQuestion.test.tsx renders it with the official renderer, which is
// stricter than the schemas (ids, function arguments). Rewrite it with
// UPDATE_GOLDEN=1 and run that test.
func TestQuestionSurfaceGolden(t *testing.T) {
	got, err := json.MarshalIndent(questionSurface("a", []AgentQuestion{
		{Question: "Welcher Zeitraum?", Header: "Zeitraum", Options: []AgentQuestionOption{
			{Label: "2025 (Empfohlen)", Description: "Nur neue Quellen", Preview: "2025 (Empfohlen)"}, {Label: "Alle", Description: "Auch ältere", Preview: "<b>1607</b> bis heute"}}},
		{Question: "Welche Themen?", Header: "Themen", MultiSelect: true, Options: []AgentQuestionOption{
			{Label: "Physik"}, {Label: "Chemie", Description: "Nur organische"}}},
	}, "de"), "", "  ")
	require.NoError(t, err)
	file := filepath.Join("testdata", "a2ui", "question_surface.json")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		require.NoError(t, os.WriteFile(file, append(got, '\n'), 0o600))
	}
	want, err := os.ReadFile(file)
	require.NoError(t, err)
	require.JSONEq(t, string(want), string(got))
}
