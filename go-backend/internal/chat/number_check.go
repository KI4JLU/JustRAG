package chat

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/observability"
)

// CodeOutputLoader reads the code_exec stdout an earlier turn of a chat
// stored in its trajectory. *PGStore implements it.
type CodeOutputLoader interface {
	LoadChatCodeOutputs(ctx context.Context, chatID string) ([]string, error)
}

// WithCodeOutputLoader wires the loader the number check reads earlier code
// outputs of the chat from. Optional: without it only this turn's outputs
// count as evidence.
func WithCodeOutputLoader(l CodeOutputLoader) HandlerOption {
	return func(h *Handler) { h.codeOutputs = l }
}

// Amount is a money amount found in a text.
type Amount struct {
	Text  string // as written, with an adjacent €/EUR
	Cents int64  // sign kept
}

var (
	amountRun   = regexp.MustCompile(`[-−+]?\d(?:[\d.,]*\d)?`)
	amountDate  = regexp.MustCompile(`^\d{1,2}\.\d{1,2}\.\d{2,4}$`)
	amountDayMo = regexp.MustCompile(`^(?:0?[1-9]|[12]\d|3[01])\.(?:0[1-9]|1[0-2])$`)
	amountDE    = regexp.MustCompile(`^\d{1,3}(?:\.\d{3})*,\d{2}$|^\d+,\d{2}$`)
	amountEN    = regexp.MustCompile(`^\d{1,3}(?:,\d{3})*\.\d{2}$|^\d+\.\d{2}$`)
	amountInt   = regexp.MustCompile(`^\d{1,3}(?:[.,]\d{3})*$`)
	// codeNumber is a number token in code output: an integer, a decimal or
	// a float in exponent form (print(4.1267420000000004e4)).
	codeNumber = regexp.MustCompile(`\d+(?:\.\d+)?(?:[eE][-+]?\d+)?`)
)

// ParseAmountCents finds money amounts in s: numbers with exactly two decimals
// in German (1.234,56 / 1234,56) or English (1,234.56 / 1234.56) format, or
// any number directly before/after €, EUR. Dates (dd.mm.yyyy, dd.mm.), integers
// without a currency sign and digit runs ≥ 7 without separators are not
// amounts. Returns each match's text as written and its value in cents (sign
// kept). A sign counts only at the start of the text or after whitespace or
// "(": in "100-200 €" the 200 is positive.
func ParseAmountCents(s string) []Amount {
	var out []Amount
	for _, loc := range amountRun.FindAllStringIndex(s, -1) {
		start, end := loc[0], loc[1]
		digits := s[start:end]
		neg := false
		switch {
		case strings.HasPrefix(digits, "-"), strings.HasPrefix(digits, "−"), strings.HasPrefix(digits, "+"):
			signLen := 1
			if strings.HasPrefix(digits, "−") {
				signLen = len("−")
			}
			if signAllowedBefore(s, start) {
				neg = digits[0] != '+'
			} else {
				start += signLen
			}
			digits = digits[signLen:]
		}
		if amountDate.MatchString(digits) {
			continue
		}
		// "15.02." is a date without a year, not 15,02 €.
		if amountDayMo.MatchString(digits) && strings.HasPrefix(s[end:], ".") && !hasCurrencyNear(s, start, end) {
			continue
		}
		var cents int64
		var ok bool
		cur := hasCurrencyNear(s, start, end)
		if !cur && isPercent(s[end:]) {
			continue
		}
		switch {
		case amountDE.MatchString(digits):
			cents, ok = decimalToCents(strings.ReplaceAll(digits, ".", ""), ",")
		case amountEN.MatchString(digits):
			cents, ok = decimalToCents(strings.ReplaceAll(digits, ",", ""), ".")
		case cur && amountInt.MatchString(digits):
			n, err := strconv.ParseInt(strings.NewReplacer(".", "", ",", "").Replace(digits), 10, 64)
			cents, ok = n*100, err == nil
		case cur && !strings.ContainsAny(digits, ".,") && len(digits) < 7:
			n, err := strconv.ParseInt(digits, 10, 64)
			cents, ok = n*100, err == nil
		}
		if !ok {
			continue
		}
		if neg {
			cents = -cents
		}
		a, b := currencySpan(s, start, end)
		out = append(out, Amount{Text: s[a:b], Cents: cents})
	}
	return out
}

func signAllowedBefore(s string, i int) bool {
	if i == 0 {
		return true
	}
	switch s[i-1] {
	case ' ', '\t', '\n', '\r', '(':
		return true
	}
	return false
}

func decimalToCents(s, sep string) (int64, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(s[:i]+s[i+1:], 10, 64)
	return n, err == nil
}

func hasCurrencyNear(s string, start, end int) bool {
	a, b := currencySpan(s, start, end)
	return a != start || b != end
}

// isPercent reports a "%" directly (spaces allowed) after the number.
func isPercent(after string) bool {
	return strings.HasPrefix(strings.TrimLeft(after, " "), "%")
}

// currencyAfter returns the byte length of a currency token at the start of
// s (€, EUR, Euro; no letter may follow a word), 0 when there is none.
func currencyAfter(s string) int {
	if strings.HasPrefix(s, "€") {
		return len("€")
	}
	for _, w := range []string{"euro", "eur"} {
		if len(s) >= len(w) && strings.EqualFold(s[:len(w)], w) && !startsWithLetter(s[len(w):]) {
			return len(w)
		}
	}
	return 0
}

// currencyBefore is currencyAfter for the end of s (no letter may precede
// a word).
func currencyBefore(s string) int {
	if strings.HasSuffix(s, "€") {
		return len("€")
	}
	for _, w := range []string{"euro", "eur"} {
		if len(s) >= len(w) && strings.EqualFold(s[len(s)-len(w):], w) && !endsWithLetter(s[:len(s)-len(w)]) {
			return len(w)
		}
	}
	return 0
}

func startsWithLetter(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return s != "" && unicode.IsLetter(r)
}

func endsWithLetter(s string) bool {
	r, _ := utf8.DecodeLastRuneInString(s)
	return s != "" && unicode.IsLetter(r)
}

// currencySpan widens [start,end) over a currency token directly (one space
// allowed) before or after it.
func currencySpan(s string, start, end int) (int, int) {
	after := s[end:]
	trimmed := strings.TrimPrefix(after, " ")
	if n := currencyAfter(trimmed); n > 0 {
		end += len(after) - len(trimmed) + n
	}
	before := s[:start]
	tb := strings.TrimSuffix(before, " ")
	if n := currencyBefore(tb); n > 0 {
		start -= len(before) - len(tb) + n
	}
	return start, end
}

// evidenceCents is the set of absolute cent values the evidence contains.
// The sign is dropped: "Ausgaben 1.200,00 €" is supported by a stdout of
// -1200.00. Code output also counts every plain number token (integer,
// decimal, exponent float, rounded to cents), since a script prints
// print(12) or 41267.420000000004; the other texts (attachments, rules,
// sources) count only as amounts, so a year or a count there supports
// nothing.
func evidenceCents(codeOutputs, texts []string) map[int64]bool {
	set := map[int64]bool{}
	for _, e := range append(append([]string(nil), codeOutputs...), texts...) {
		for _, a := range ParseAmountCents(e) {
			set[abs64(a.Cents)] = true
		}
	}
	for _, e := range codeOutputs {
		for _, tok := range codeNumber.FindAllString(e, -1) {
			f, err := strconv.ParseFloat(tok, 64)
			if err != nil || math.IsInf(f, 0) || f >= 1e13 {
				continue
			}
			set[int64(math.Round(f*100))] = true
		}
	}
	return set
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// unsupportedNumbers returns the answer's amounts whose cents value appears in
// neither the code outputs nor the other evidence texts, in answer order,
// without duplicates.
func unsupportedNumbers(answer string, codeOutputs, texts []string) []Amount {
	have := evidenceCents(codeOutputs, texts)
	var bad []Amount
	seen := map[int64]bool{}
	for _, a := range ParseAmountCents(answer) {
		c := abs64(a.Cents)
		if have[c] || seen[c] {
			continue
		}
		seen[c] = true
		bad = append(bad, a)
	}
	return bad
}

// numberCheckNote is the line appended to an answer whose amounts no code
// run produced; "" when bad is empty.
func numberCheckNote(lang string, bad []Amount) string {
	if len(bad) == 0 {
		return ""
	}
	names := make([]string, len(bad))
	for i, a := range bad {
		names[i] = a.Text
	}
	prefix := "\n\n⚠ Not computed by code: "
	if strings.HasPrefix(strings.ToLower(lang), "de") {
		prefix = "\n\n⚠ Nicht per Code berechnet: "
	}
	return prefix + strings.Join(names, ", ")
}

// topicAgentNumberNote runs the number check of a topic-agent answer and
// returns the note to append ("" = nothing). codeOutputs are this turn's
// code stdout, texts the attachment and rule/source contents; earlier code
// outputs of the chat are added here. Earlier answer text is never evidence.
func (h *Handler) topicAgentNumberNote(ctx context.Context, chatID, lang, answer string, codeOutputs, texts []string) string {
	if len(ParseAmountCents(answer)) == 0 {
		observability.RecordTopicAgentNumberCheck("no_amounts")
		return ""
	}
	if h.codeOutputs != nil && chatID != "" {
		earlier, err := h.codeOutputs.LoadChatCodeOutputs(ctx, chatID)
		if err != nil {
			logctx.From(ctx).Warn("chat.topic_agent.earlier_outputs", "error", err)
		}
		codeOutputs = append(append([]string(nil), codeOutputs...), earlier...)
	}
	bad := unsupportedNumbers(answer, codeOutputs, texts)
	if len(bad) == 0 {
		observability.RecordTopicAgentNumberCheck("pass")
		return ""
	}
	observability.RecordTopicAgentNumberCheck("flagged")
	logctx.From(ctx).Info("chat.topic_agent.unsupported_numbers", "count", len(bad))
	return numberCheckNote(lang, bad)
}
