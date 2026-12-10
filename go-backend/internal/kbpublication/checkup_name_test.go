package kbpublication

import "testing"

// Oracle: a published name tells everyone what the topic is about. It is not
// a default, not marked as a test, and names no person (Atlas#145 review).
func TestNameProblem(t *testing.T) {
	for name, want := range map[string]string{
		"":                                   NameMissing,
		"Neues Thema":                        NameMissing,
		"Rollen-Test":                        NameTest,
		"Test":                               NameTest,
		"Testthema Bibliothek":               NameTest,
		"test topic":                         NameTest,
		"Vorlesung Prof. Mustermann":         NamePersonTitle,
		"Sprechstunde Frau Dr. Muster":       NamePersonTitle,
		"Fragen an Herrn Schmidt":            NamePersonTitle,
		"Seminar Professorin Weber":          NamePersonTitle,
		"Prüfungsamt":                        "",
		"Professur für Informatik":           "",
		"Testate im Grundstudium":            "",
		"Altes Testament":                    "",
		"Protest und soziale Bewegungen":     "",
		"Drucken und Scannen":                "",
		"Frauenbeauftragte":                  "",
		"Studienordnung Psychologie (M.Sc.)": "",
	} {
		if got := nameProblem(name); got != want {
			t.Errorf("nameProblem(%q) = %q, want %q", name, got, want)
		}
	}
}
