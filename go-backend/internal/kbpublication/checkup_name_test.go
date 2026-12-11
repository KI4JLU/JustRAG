package kbpublication

import "testing"

// Oracle: a published name tells everyone what the topic is about. It is not
// a default, not marked as a test, and names no person (Atlas#145 review).
// Course names that merely contain „Test(s)", „Dr"/„PD" or Frau/Herr in a
// phrase stay allowed (PR #327 review).
func TestNameProblem(t *testing.T) {
	for name, want := range map[string]string{
		"":            NameMissing,
		"Neues Thema": NameMissing,

		"Rollen-Test":          NameTest,
		"Test":                 NameTest,
		"Tests":                NameTest,
		" Testthema ":          NameTest,
		"Testthema Bibliothek": NameTest,
		"Testthema Chemie":     NameTest,
		"Chemie-Testthema":     NameTest,
		"Testkurs Mathe":       NameTest,
		"Mein Testraum":        NameTest,
		"test topic":           NameTest,
		"Test KI":              NameTest,
		"Test-Thema":           NameTest,
		"Chemie Test":          NameTest,
		"Chemie Test":          NameTest,

		"Statistische Tests":                  "",
		"Psychologische Tests und Diagnostik": "",
		"Test- und Fragebogenkonstruktion":    "",
		"A/B-Tests im Marketing":              "",
		"Software-Tests":                      "",
		"Testtheorie":                         "",
		"Testate im Grundstudium":             "",
		"Altes Testament":                     "",
		"Protest und soziale Bewegungen":      "",

		"Vorlesung Prof. Mustermann":   NamePersonTitle,
		"Sprechstunde Frau Dr. Muster": NamePersonTitle,
		"Fragen an Herrn Schmidt":      NamePersonTitle,
		"Seminar Professorin Weber":    NamePersonTitle,
		"Projekt Dr.-Ing. Schmidt":     NamePersonTitle,
		"Labor Dr. rer. nat. Müller":   NamePersonTitle,
		"Klinik Prof. Dr. med. Xaver":  NamePersonTitle,
		"Sprechstunde Prof.Müller":     NamePersonTitle,
		"Sprechstunde Prof. Weber":     NamePersonTitle,
		"Kurs Prof Weber":              NamePersonTitle,
		"vorlesung prof. müller":       NamePersonTitle,
		"vorlesung prof. müller.":      NamePersonTitle,
		"Prof. Dr. med. dent. Weber.":  NamePersonTitle,
		"Dr. h.c. Schmidt":             NamePersonTitle,
		"Seminar PD Dr. Weber":         NamePersonTitle,
		"Sprechstunde Prof. Weber.":    NamePersonTitle,
		"Märchen Frau Holle":           NamePersonTitle, // Frau + capitalised word: ambiguous, flagged

		"DR Kongo":                           "",
		"PD Forschung":                       "",
		"Frau Und Gesellschaft":              "",
		"Die Frau im Mittelalter":            "",
		"Herr der Ringe":                     "",
		"Prof. für Informatik":               "",
		"Prüfungsamt":                        "",
		"Professur für Informatik":           "",
		"Drucken und Scannen":                "",
		"Frauenbeauftragte":                  "",
		"Studienordnung Psychologie (M.Sc.)": "",
	} {
		if got := nameProblem(name); got != want {
			t.Errorf("nameProblem(%q) = %q, want %q", name, got, want)
		}
	}
}
