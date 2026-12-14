package main

import (
	"regexp"
	"strconv"
	"strings"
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
	Flagged bool // the answer carries the number-check note (either language)
}

var flagPrefixes = []string{"⚠ Nicht per Code berechnet: ", "⚠ Not computed by code: "}

var (
	numRun   = regexp.MustCompile(`[-−+]?\d(?:[\d.,]*\d)?`)
	dateRun  = regexp.MustCompile(`^\d{1,2}\.\d{1,2}\.\d{2,4}$`)
	deAmount = regexp.MustCompile(`^\d{1,3}(?:\.\d{3})*,\d{2}$|^\d+,\d{2}$`)
	enAmount = regexp.MustCompile(`^\d{1,3}(?:,\d{3})*\.\d{2}$|^\d+\.\d{2}$`)
	intGroup = regexp.MustCompile(`^\d{1,3}(?:[.,]\d{3})*$`)
)

// scoreAnswer checks every expected value against the answer text.
func scoreAnswer(answer string, expected []Expected) CaseScore {
	s := CaseScore{Total: len(expected)}
	for _, p := range flagPrefixes {
		if strings.Contains(answer, p) {
			s.Flagged = true
		}
	}
	amounts := map[int64]bool{}
	for _, a := range parseAmounts(answer) {
		amounts[a] = true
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

// parseAmounts extracts the amounts in text, in cents, sign kept. A number is
// an amount when it has exactly two decimals (German 1.234,56 or English
// 1,234.56) or sits directly before/after €/EUR. Dates, plain integers and
// long digit runs are not amounts.
//
// Temporary local copy of the parser Task 8 puts into the chat package.
func parseAmounts(text string) []int64 {
	var out []int64
	for _, loc := range numRun.FindAllStringIndex(text, -1) {
		raw := text[loc[0]:loc[1]]
		neg := false
		digits := raw
		switch {
		case strings.HasPrefix(digits, "-"):
			neg, digits = true, digits[1:]
		case strings.HasPrefix(digits, "−"):
			neg, digits = true, digits[len("−"):]
		case strings.HasPrefix(digits, "+"):
			digits = digits[1:]
		}
		if dateRun.MatchString(digits) {
			continue
		}
		var cents int64
		var ok bool
		switch {
		case deAmount.MatchString(digits):
			cents, ok = toCents(strings.ReplaceAll(digits, ".", ""), ",")
		case enAmount.MatchString(digits):
			cents, ok = toCents(strings.ReplaceAll(digits, ",", ""), ".")
		case nextToCurrency(text, loc[0], loc[1]) && intGroup.MatchString(digits):
			whole := strings.NewReplacer(".", "", ",", "").Replace(digits)
			var n int64
			n, err := strconv.ParseInt(whole, 10, 64)
			cents, ok = n*100, err == nil
		case nextToCurrency(text, loc[0], loc[1]) && !strings.ContainsAny(digits, ".,") && len(digits) < 7:
			n, err := strconv.ParseInt(digits, 10, 64)
			cents, ok = n*100, err == nil
		}
		if !ok {
			continue
		}
		if neg {
			cents = -cents
		}
		out = append(out, cents)
	}
	return out
}

func toCents(s, sep string) (int64, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(s[:i]+s[i+1:], 10, 64)
	return n, err == nil
}

// nextToCurrency reports a €/EUR sign directly (one space allowed) before or
// after text[start:end].
func nextToCurrency(text string, start, end int) bool {
	after := strings.TrimPrefix(text[end:], " ")
	before := strings.TrimSuffix(text[:start], " ")
	return strings.HasPrefix(after, "€") || hasFoldPrefix(after, "EUR") ||
		strings.HasSuffix(before, "€") || hasFoldSuffix(before, "EUR")
}

func hasFoldPrefix(s, p string) bool { return len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) }
func hasFoldSuffix(s, p string) bool {
	return len(s) >= len(p) && strings.EqualFold(s[len(s)-len(p):], p)
}
