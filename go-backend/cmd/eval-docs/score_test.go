package main

import (
	"testing"

	"github.com/justrag/go-backend/internal/chat"
)

func amount(cents int64) []Expected { return []Expected{{Label: "x", AmountCents: &cents}} }

func TestScoreFindsGermanAmount(t *testing.T) {
	s := scoreAnswer("Summe: 41.267,42 €", amount(4126742))
	if s.Hits != 1 || s.Total != 1 {
		t.Fatalf("got %+v", s)
	}
}

func TestScoreFindsEnglishAmount(t *testing.T) {
	s := scoreAnswer("total 41,267.42 EUR", amount(4126742))
	if s.Hits != 1 {
		t.Fatalf("got %+v", s)
	}
}

func TestScoreMissesWrongAmount(t *testing.T) {
	s := scoreAnswer("38.614,90 €", amount(4126742))
	if s.Hits != 0 || len(s.Missing) != 1 {
		t.Fatalf("got %+v", s)
	}
}

func TestScoreDetectsFlag(t *testing.T) {
	for _, a := range []string{
		"x\n\n⚠ Nicht per Code berechnet: 1,00 €", "x\n\n⚠ Not computed by code: 1.00",
		"1,00 €\n\n⚠ Das angehängte Dokument wurde nicht per Code ausgewertet. Bitte die Angaben prüfen.",
		"1.00\n\n⚠ The attached document was not evaluated by code. Please check the details.",
	} {
		if !scoreAnswer(a, amount(100)).Flagged {
			t.Fatalf("not flagged: %q", a)
		}
	}
}

func TestScoreCutOffNoteIsFlaggedAndNoHit(t *testing.T) {
	for _, note := range []string{
		"\n\n⚠ Bitte prüfen, der Betrag könnte abgeschnitten sein: 9.777,97 € (im Dokument: 19.777,97 €)",
		"\n\n⚠ Please check, the amount may be cut off: 9.777,97 € (in the document: 19.777,97 €)",
	} {
		s := scoreAnswer("Beleg 1: 9.777,97 €"+note, amount(1977797))
		if !s.Flagged || s.Hits != 0 {
			t.Errorf("%q: %+v", note, s)
		}
	}
}

func TestScoreKeepsSign(t *testing.T) {
	s := scoreAnswer("Saldo: -1.234,50 €", amount(-123450))
	if s.Hits != 1 {
		t.Fatalf("got %+v", s)
	}
	if scoreAnswer("Saldo: 1.234,50 €", amount(-123450)).Hits != 0 {
		t.Fatal("sign ignored")
	}
}

func TestScoreIgnoresDatesAndAccountNumbers(t *testing.T) {
	got := chat.ParseAmountCents("Konto 22351884 am 31.03.2025: 13 Buchungen, 5 000")
	if len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestScoreAmountAdjacentToCurrency(t *testing.T) {
	got := chat.ParseAmountCents("rund 1.234 € und EUR 17")
	if len(got) != 2 || got[0].Cents != 123400 || got[1].Cents != 1700 {
		t.Fatalf("got %v", got)
	}
}

func TestScoreCount(t *testing.T) {
	n := 13
	exp := []Expected{{Label: "n", Count: &n}}
	if scoreAnswer("Es sind 13 Buchungen.", exp).Hits != 1 {
		t.Fatal("count missed")
	}
	if scoreAnswer("Es sind 113 Buchungen, 1.300,00 €.", exp).Hits != 0 {
		t.Fatal("false count hit")
	}
}
