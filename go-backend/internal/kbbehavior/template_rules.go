package kbbehavior

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// TemplateRules is a role template's rule set as „Vorlagen" writes it: a
// KB's RuleSet with its own rules in both prompt languages. Rules maps a
// catalog rule id to on/off; a catalog rule it does not name is off, as in a
// KB's set. A template without a set of its own (nil, NULL in role_templates)
// answers with the catalog's defaults (DefaultRules).
type TemplateRules struct {
	Rules       map[string]bool      `json:"rules"`
	CustomRules []TemplateCustomRule `json:"customRules"`
}

// TemplateCustomRule is one of a template's own rules, in both languages; an
// English text left empty falls back to the German one.
type TemplateCustomRule struct {
	ID   string `json:"id"`
	Text Texts  `json:"text"`
	On   bool   `json:"on"`
}

// In is the set in lang, as a KB's RuleSet: what Compile sends and the
// catalog serves.
func (t TemplateRules) In(lang string) RuleSet {
	out := RuleSet{Rules: make(map[string]bool, len(t.Rules)), CustomRules: make([]CustomRule, 0, len(t.CustomRules))}
	for k, v := range t.Rules {
		out.Rules[k] = v
	}
	for _, r := range t.CustomRules {
		text := localized{r.Text.DE, r.Text.EN}.in(lang)
		out.CustomRules = append(out.CustomRules, CustomRule{ID: r.ID, Text: text, On: r.On})
	}
	return out
}

// templateRulesFor is the set template r answers with in lang.
func templateRulesFor(r templateRole, lang string) RuleSet {
	if r.rules == nil {
		return DefaultRules()
	}
	return r.rules.In(lang)
}

// writtenText is a rule's text as written in lang: an untranslated rule
// (empty in lang, e.g. a German rule saved by an English-speaking admin who
// did not touch it) stands in with its other language's text.
func writtenText(t Texts, lang string) string {
	return orText(textIn(t, lang), textIn(t, otherLang(lang)))
}

// validateTemplateRules checks a template's set: as written (writtenText) as
// a KB's set (validateRuleSet), and the other language's texts within the
// limit (empty there is fine: it falls back until the translation lands).
func validateTemplateRules(t TemplateRules, lang string) error {
	set := RuleSet{Rules: t.Rules, CustomRules: make([]CustomRule, 0, len(t.CustomRules))}
	for _, r := range t.CustomRules {
		set.CustomRules = append(set.CustomRules, CustomRule{ID: r.ID, Text: writtenText(r.Text, lang), On: r.On})
		if utf8.RuneCountInString(strings.TrimSpace(textIn(r.Text, otherLang(lang)))) > MaxRuleRunes {
			return invalid("a custom rule must not exceed %d characters", MaxRuleRunes)
		}
	}
	return validateRuleSet(set)
}

// trimmedRules is t with its texts trimmed; written in English, the German
// texts left empty take the English one (the German is what KBs compile).
func trimmedRules(t *TemplateRules, lang string) *TemplateRules {
	if t == nil {
		return nil
	}
	out := &TemplateRules{Rules: make(map[string]bool, len(t.Rules)), CustomRules: make([]TemplateCustomRule, 0, len(t.CustomRules))}
	for k, v := range t.Rules {
		out.Rules[k] = v
	}
	for _, r := range t.CustomRules {
		r.Text = Texts{strings.TrimSpace(r.Text.DE), strings.TrimSpace(r.Text.EN)}
		if lang == "en" {
			r.Text.DE = orText(r.Text.DE, r.Text.EN)
		}
		out.CustomRules = append(out.CustomRules, r)
	}
	return out
}

// ruleTexts are the own rules' texts in lang, in order (the translation's input).
func ruleTexts(t *TemplateRules, lang string) []string {
	if t == nil {
		return nil
	}
	out := make([]string, 0, len(t.CustomRules))
	for _, r := range t.CustomRules {
		out = append(out, textIn(r.Text, lang))
	}
	return out
}

// withRuleTexts is t with its own rules' lang texts replaced by texts, one per
// rule in order; a rule without a text in texts keeps its own.
func withRuleTexts(t *TemplateRules, lang string, texts []string) *TemplateRules {
	if t == nil {
		return nil
	}
	out := &TemplateRules{Rules: t.Rules, CustomRules: make([]TemplateCustomRule, len(t.CustomRules))}
	copy(out.CustomRules, t.CustomRules)
	for i := range out.CustomRules {
		if i < len(texts) {
			setText(&out.CustomRules[i].Text, lang, clipText(texts[i], MaxRuleRunes))
		}
	}
	return out
}

// ruleIDs are the own rules' ids, in order.
func ruleIDs(t *TemplateRules) []string {
	if t == nil {
		return nil
	}
	out := make([]string, 0, len(t.CustomRules))
	for _, r := range t.CustomRules {
		out = append(out, r.ID)
	}
	return out
}

// sameRuleIDs reports whether a and b have the same own rules in the same order.
func sameRuleIDs(a, b *TemplateRules) bool { return slices.Equal(ruleIDs(a), ruleIDs(b)) }
