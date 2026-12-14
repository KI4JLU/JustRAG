package kbbehavior

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
)

// withTemplateRules installs the built-in templates with "summary" given
// rules, for the length of the test.
func withTemplateRules(t *testing.T, rules *TemplateRules) {
	t.Helper()
	prev := registry.Load()
	t.Cleanup(func() { registry.Store(prev) })
	roles := make([]templateRole, len(builtinRoles))
	copy(roles, builtinRoles)
	for i := range roles {
		if roles[i].id == "summary" {
			roles[i].rules = rules
		}
	}
	setTemplates(roles)
}

func ownTemplateRules() *TemplateRules {
	return &TemplateRules{
		Rules: map[string]bool{"pages": true, "mirror": false},
		CustomRules: []TemplateCustomRule{
			{ID: "r-1", Text: Texts{"Nenne Fristen fett.", "Put deadlines in bold."}, On: true},
			{ID: "r-2", Text: Texts{"Nur Deutsch.", ""}, On: true},
			{ID: "r-3", Text: Texts{"Aus.", "Off."}, On: false},
		},
	}
}

// Oracle: a template without rules of its own answers with the catalog's
// defaults — what every template did before rules could be set.
func TestRulesFor_TemplateWithoutRulesIsDefaults(t *testing.T) {
	withTemplateRules(t, nil)
	got := RulesFor(Default(), "summary", "de")
	want := DefaultRules()
	if len(got.Rules) != len(want.Rules) || len(got.CustomRules) != 0 {
		t.Fatalf("RulesFor = %+v, want the defaults %+v", got, want)
	}
	for id, on := range want.Rules {
		if got.Rules[id] != on {
			t.Fatalf("rule %s = %v, want %v", id, got.Rules[id], on)
		}
	}
}

// Oracle: a template's own set is what RulesFor returns, its own rules'
// texts in the asked language, an empty English one falling back to German.
func TestRulesFor_TemplateOwnSetInLang(t *testing.T) {
	withTemplateRules(t, ownTemplateRules())
	de := RulesFor(Default(), "summary", "de")
	if !de.Rules["pages"] || de.Rules["mirror"] || de.CustomRules[0].Text != "Nenne Fristen fett." {
		t.Fatalf("de = %+v", de)
	}
	en := RulesFor(Default(), "summary", "en")
	if en.CustomRules[0].Text != "Put deadlines in bold." || en.CustomRules[1].Text != "Nur Deutsch." {
		t.Fatalf("en = %+v", en)
	}
	// The set is a copy: changing it does not change the template.
	de.Rules["pages"] = false
	if !RulesFor(Default(), "summary", "de").Rules["pages"] {
		t.Fatal("RulesFor must not hand out the template's own map")
	}
}

// Oracle: Compile sends a template's switched-on catalog rules, then its
// switched-on own rules, under the rules heading.
func TestCompile_TemplateOwnRules(t *testing.T) {
	withTemplateRules(t, ownTemplateRules())
	got, _ := Compile(Default(), "summary", "de")
	summary, _ := findTemplateRole("summary")
	want := summary.prompt.de + "\n\nRegeln:\n"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("Compile = %q", got)
	}
	if !strings.HasSuffix(got, "\n- Nenne Fristen fett.\n- Nur Deutsch.") {
		t.Fatalf("own rules missing or out of order: %q", got)
	}
	if strings.Contains(got, "Antworte in der Sprache") || strings.Contains(got, "Aus.") {
		t.Fatalf("switched-off rules were sent: %q", got)
	}
}

// Oracle: the catalog serves each template's set in the asked language.
func TestCatalog_ServesTemplateRules(t *testing.T) {
	withTemplateRules(t, ownTemplateRules())
	for _, r := range CatalogFor("en").Roles {
		switch r.ID {
		case "summary":
			if len(r.Rules.CustomRules) != 3 || r.Rules.CustomRules[0].Text != "Put deadlines in bold." {
				t.Fatalf("summary rules = %+v", r.Rules)
			}
		case "chat":
			if len(r.Rules.CustomRules) != 0 || !r.Rules.Rules["mirror"] {
				t.Fatalf("chat rules = %+v, want the defaults", r.Rules)
			}
		}
	}
}

// Oracle: a KB still cannot set rules for a template; only „Vorlagen" can.
func TestValidate_KBCannotSetTemplateRules(t *testing.T) {
	b := Default()
	b.RoleRules = map[string]RuleSet{"summary": DefaultRules()}
	if err := Validate(b); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Validate = %v, want ErrInvalid", err)
	}
}

func TestValidateTemplate_Rules(t *testing.T) {
	long := strings.Repeat("x", MaxRuleRunes+1)
	many := make([]TemplateCustomRule, MaxCustomRules+1)
	for i := range many {
		many[i] = TemplateCustomRule{ID: "r-" + strings.Repeat("a", i+1), Text: Texts{"Regel", ""}, On: true}
	}
	cases := []struct {
		name  string
		lang  string
		rules *TemplateRules
		ok    bool
	}{
		{"none", "de", nil, true},
		{"own set", "de", ownTemplateRules(), true},
		{"unknown catalog rule", "de", &TemplateRules{Rules: map[string]bool{"nope": true}}, false},
		{"empty in both languages", "en", &TemplateRules{CustomRules: []TemplateCustomRule{{ID: "r-1", Text: Texts{" ", ""}}}}, false},
		{"untranslated in written language", "en", &TemplateRules{CustomRules: []TemplateCustomRule{{ID: "r-1", Text: Texts{"Regel", ""}}}}, true},
		{"empty in the other language", "de", &TemplateRules{CustomRules: []TemplateCustomRule{{ID: "r-1", Text: Texts{"Regel", ""}}}}, true},
		{"too long", "de", &TemplateRules{CustomRules: []TemplateCustomRule{{ID: "r-1", Text: Texts{long, ""}}}}, false},
		{"too long in the other language", "de", &TemplateRules{CustomRules: []TemplateCustomRule{{ID: "r-1", Text: Texts{"Regel", long}}}}, false},
		{"id used twice", "de", &TemplateRules{CustomRules: []TemplateCustomRule{{ID: "r-1", Text: Texts{"A", ""}}, {ID: "r-1", Text: Texts{"B", ""}}}}, false},
		{"bad id", "de", &TemplateRules{CustomRules: []TemplateCustomRule{{ID: "r 1", Text: Texts{"A", ""}}}}, false},
		{"too many", "de", &TemplateRules{CustomRules: many}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := templateWithStart()
			in.Start = nil
			in.Lang = c.lang
			in.Name, in.Prompt = Texts{"Tutor", "Tutor"}, Texts{"Du bist Tutor.", "You are a tutor."}
			in.Rules = c.rules
			err := ValidateTemplate(in)
			if c.ok != (err == nil) {
				t.Fatalf("ValidateTemplate = %v, want ok=%v", err, c.ok)
			}
		})
	}
}

// Oracle: written in English, a rule's German text left empty takes the
// English one (KBs compile German until the translation lands); texts trim.
func TestTrimmed_Rules(t *testing.T) {
	in := templateWithStart()
	in.Lang = "en"
	in.Rules = &TemplateRules{CustomRules: []TemplateCustomRule{{ID: "r-1", Text: Texts{"", " Be brief. "}, On: true}}}
	got := trimmed(in).Rules.CustomRules[0].Text
	if got != (Texts{"Be brief.", "Be brief."}) {
		t.Fatalf("text = %+v", got)
	}
	if in.Rules.CustomRules[0].Text.EN != " Be brief. " {
		t.Fatal("trimmed must not write through to the input's rules")
	}
}

// Oracle: the own rules' texts travel through the translation one per rule,
// in order; a rule the translation leaves out keeps its text.
func TestTranslation_CarriesRules(t *testing.T) {
	in := templateWithStart()
	in.Rules = ownTemplateRules()
	src := sourceTexts(in, "de")
	if len(src.Rules) != 3 || src.Rules[1] != "Nur Deutsch." {
		t.Fatalf("source rules = %v", src.Rules)
	}
	out := withTexts(in, "en", ai.RoleTexts{Name: "Tutor", Prompt: "You are", Rules: []string{"Bold deadlines.", "German only."}})
	got := out.Rules.CustomRules
	if got[0].Text.EN != "Bold deadlines." || got[1].Text.EN != "German only." || got[2].Text.EN != "Off." || got[0].Text.DE != "Nenne Fristen fett." {
		t.Fatalf("rules = %+v", got)
	}
	if in.Rules.CustomRules[1].Text.EN != "" {
		t.Fatal("withTexts must not write through to the input's rules")
	}
	// A changed rule text is a text change: the save translates again.
	next := templateWithStart()
	next.Rules = ownTemplateRules()
	next.Rules.CustomRules[0].Text.DE = "Fristen fett."
	if _, changed := keepTranslation(in, next); !changed {
		t.Fatal("a changed rule text must count as a text change")
	}
	// Only a switch flipped: the other language's rule texts stay.
	flip := templateWithStart()
	flip.Rules = ownTemplateRules()
	flip.Rules.CustomRules[2].On = true
	kept, changed := keepTranslation(out, flip)
	if changed || kept.Rules.CustomRules[0].Text.EN != "Bold deadlines." || !kept.Rules.CustomRules[2].On {
		t.Fatalf("keepTranslation = %+v changed=%v", kept.Rules, changed)
	}
}

// Oracle: review of Atlas#341 — a client from before template rules sends no
// "rules"; its save must keep the stored set, while an explicit null resets it.
func TestDecodeTemplate_RulesOmittedOrNull(t *testing.T) {
	h := NewTemplatesHandler(nil, func(TemplateStart) error { return nil })
	base := `{"icon":"sparkles","enabled":true,"name":{"de":"Tutor","en":""},"description":{"de":"","en":""},` +
		`"prompt":{"de":"Du bist","en":""},"cover":{"from":"#0056B3","to":"#0056B3"},"start":null`
	decode := func(body string) TemplateInput {
		t.Helper()
		w := httptest.NewRecorder()
		in, ok := h.decodeTemplate(w, httptest.NewRequest(http.MethodPut, "/api/admin/role-templates/x", strings.NewReader(body)))
		if !ok {
			t.Fatalf("decodeTemplate refused %s: %d %s", body, w.Code, w.Body)
		}
		return in
	}
	if in := decode(base + `}`); !in.rulesOmitted {
		t.Fatal("a body without rules must keep the stored ones")
	}
	if in := decode(base + `,"rules":null}`); in.rulesOmitted || in.Rules != nil {
		t.Fatalf("an explicit null resets the rules: %+v", in)
	}
	if in := decode(base + `,"rules":{"rules":{"pages":true},"customRules":[]}}`); in.rulesOmitted || !in.Rules.Rules["pages"] {
		t.Fatalf("rules sent = %+v", in.Rules)
	}
}

// Oracle: review of Atlas#341 — rule translations travel by position, so
// reordered (or swapped) rules are a text change and keep no stored
// translation that would land on another rule.
func TestKeepTranslation_ReorderedRulesRetranslate(t *testing.T) {
	prev := templateWithStart()
	prev.Rules = &TemplateRules{CustomRules: []TemplateCustomRule{
		{ID: "a", Text: Texts{"Gleich.", "Same A."}, On: true},
		{ID: "b", Text: Texts{"Gleich.", "Same B."}, On: false},
	}}
	in := templateWithStart()
	in.Rules = &TemplateRules{CustomRules: []TemplateCustomRule{
		{ID: "b", Text: Texts{"Gleich.", "Same B."}, On: false},
		{ID: "a", Text: Texts{"Gleich.", "Same A."}, On: true},
	}}
	out, changed := keepTranslation(prev, in)
	if !changed || out.Rules.CustomRules[0].Text.EN != "Same B." {
		t.Fatalf("keepTranslation = %+v changed=%v", out.Rules, changed)
	}
}

// Oracle: review of Atlas#341 — a German rule not yet translated is valid in
// an English save (it stands in with its German text), and the translation
// takes that text, never an empty one that would wipe the German rule.
func TestTemplateRules_UntranslatedRuleInEnglishSave(t *testing.T) {
	in := templateWithStart()
	in.Start = nil
	in.Lang = "en"
	in.Name, in.Prompt = Texts{"Tutor", "Tutor"}, Texts{"Du bist Tutor.", "You are a tutor."}
	in.Rules = &TemplateRules{CustomRules: []TemplateCustomRule{{ID: "r-1", Text: Texts{"Nur Deutsch.", ""}, On: true}}}
	if err := ValidateTemplate(in); err != nil {
		t.Fatalf("ValidateTemplate = %v, want ok", err)
	}
	if got := translationSource(in, "en").Rules; len(got) != 1 || got[0] != "Nur Deutsch." {
		t.Fatalf("translation source rules = %v", got)
	}
	// What is kept and compared stays the stored text.
	if got := sourceTexts(in, "en").Rules; got[0] != "" {
		t.Fatalf("sourceTexts rules = %v", got)
	}
}
