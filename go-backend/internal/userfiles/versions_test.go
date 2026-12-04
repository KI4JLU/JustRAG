package userfiles

import "testing"

// Oracle: the #242 decision — names that differ only by case, separators,
// _v2 / (1) / -final markers or dates are versions; unrelated names are not.
func TestNormalizedVersionName(t *testing.T) {
	same := [][2]string{
		{"Haushaltsplan_2026.xlsx", "haushaltsplan 2026 (1).xlsx"},
		{"Bericht-final.pdf", "Bericht_v2.pdf"},
		{"Ordnung 2026-11-28.docx", "ordnung_20261201.docx"},
		{"Protokoll 28.11.2026.pdf", "Protokoll-neu.pdf"},
		{"Satzung Kopie.pdf", "SATZUNG.pdf"},
		{"Haushalt_2025.xlsx", "haushalt (1).xlsx"},
	}
	for _, p := range same {
		if a, b := NormalizedVersionName(p[0]), NormalizedVersionName(p[1]); a != b || a == "" {
			t.Errorf("%q vs %q: %q != %q", p[0], p[1], a, b)
		}
	}
	if NormalizedVersionName("123456789.pdf") == NormalizedVersionName("876543219.pdf") {
		t.Error("digit runs are not dates")
	}
	if NormalizedVersionName("Plan 2026_11_28.pdf") != "plan" {
		t.Errorf("underscore date: %q", NormalizedVersionName("Plan 2026_11_28.pdf"))
	}
	if NormalizedVersionName("Bericht.pdf") == NormalizedVersionName("Berichtsheft.pdf") {
		t.Error("different names must differ")
	}
	if NormalizedVersionName("2026-11-28.pdf") != "" {
		t.Error("a name that is only a date normalises to empty")
	}
}
