package main

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/justrag/go-backend/internal/chat"
)

// Expected is one value a correct answer must contain: an amount in cents or
// an integer count.
type Expected struct {
	Label       string `json:"label"`
	AmountCents *int64 `json:"amount_cents,omitempty"`
	Count       *int   `json:"count,omitempty"`
}

// CaseScore is the outcome of checking one answer.
type CaseScore struct {
	Hits    int
	Total   int
	Missing []Expected
	Flagged bool // the answer carries a number-check or unread-document note (either language)
}

var flagPrefixes = []string{
	"⚠ Nicht per Code berechnet: ", "⚠ Not computed by code: ",
	"⚠ Das angehängte Dokument wurde nicht per Code ausgewertet.", "⚠ The attached document was not evaluated by code.",
}

// cutOffPrefixes start the note that names amounts which may be cut off. It
// quotes the document's amount, which is not the answer's.
var cutOffPrefixes = []string{"⚠ Bitte prüfen, der Betrag könnte abgeschnitten sein: ", "⚠ Please check, the amount may be cut off: "}

// numRun finds whole number tokens; a count matches only a token that is
// exactly an integer (not a part of 1.300,00).
var numRun = regexp.MustCompile(`[-−+]?\d(?:[\d.,]*\d)?`)

// scoreAnswer checks every expected value against the answer text.
func scoreAnswer(answer string, expected []Expected) CaseScore {
	s := CaseScore{Total: len(expected)}
	for _, p := range flagPrefixes {
		if strings.Contains(answer, p) {
			s.Flagged = true
		}
	}
	for _, p := range cutOffPrefixes {
		if i := strings.LastIndex(answer, p); i >= 0 {
			s.Flagged = true
			answer = answer[:i]
		}
	}
	amounts := map[int64]bool{}
	for _, a := range chat.ParseAmountCents(answer) {
		amounts[a.Cents] = true
	}
	ints := map[int]bool{}
	for _, m := range numRun.FindAllString(answer, -1) {
		if n, err := strconv.Atoi(m); err == nil {
			ints[n] = true
		}
	}
	for _, e := range expected {
		hit := false
		switch {
		case e.AmountCents != nil:
			hit = amounts[*e.AmountCents]
		case e.Count != nil:
			hit = ints[*e.Count]
		}
		if hit {
			s.Hits++
		} else {
			s.Missing = append(s.Missing, e)
		}
	}
	return s
}
