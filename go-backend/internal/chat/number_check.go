package chat

import (
	"context"
	"regexp"
	"strconv"
	"strings"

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
	// evidenceToken is a number in code output that is no two-decimal
	// amount: a plain integer or one with a single decimal (print(38614.9)).
	evidenceToken = regexp.MustCompile(`(?:^|[^\d.,])(\d{1,9})(?:\.(\d))?(?:$|[^\d.,]|[.,]\D|[.,]$)`)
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

// currencySpan widens [start,end) over a €/EUR directly (one space allowed)
// before or after it.
func currencySpan(s string, start, end int) (int, int) {
	after := s[end:]
	trimmed := strings.TrimPrefix(after, " ")
	skip := len(after) - len(trimmed)
	switch {
	case strings.HasPrefix(trimmed, "€"):
		end += skip + len("€")
	case hasFoldPrefix(trimmed, "EUR"):
		end += skip + 3
	}
	before := s[:start]
	tb := strings.TrimSuffix(before, " ")
	skipB := len(before) - len(tb)
	switch {
	case strings.HasSuffix(tb, "€"):
		start -= skipB + len("€")
	case hasFoldSuffix(tb, "EUR"):
		start -= skipB + 3
	}
	return start, end
}

func hasFoldPrefix(s, p string) bool { return len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) }
func hasFoldSuffix(s, p string) bool {
	return len(s) >= len(p) && strings.EqualFold(s[len(s)-len(p):], p)
}

// evidenceCents is the set of absolute cent values the evidence texts
// contain. The sign is dropped: "Ausgaben 1.200,00 €" is supported by a
// stdout of -1200.00.
func evidenceCents(evidence []string) map[int64]bool {
	set := map[int64]bool{}
	for _, e := range evidence {
		for _, a := range ParseAmountCents(e) {
			set[abs64(a.Cents)] = true
		}
		for _, m := range evidenceToken.FindAllStringSubmatch(e, -1) {
			n, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil {
				continue
			}
			c := n * 100
			if m[2] != "" {
				d, _ := strconv.ParseInt(m[2], 10, 64)
				c += d * 10
			}
			set[c] = true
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
// none of the evidence texts, in answer order, without duplicates.
func unsupportedNumbers(answer string, evidence []string) []Amount {
	have := evidenceCents(evidence)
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
// returns the note to append ("" = nothing). evidence is this turn's code
// outputs plus the attachment and rule/source texts; earlier code outputs of
// the chat are added here. Earlier answer text is never evidence.
func (h *Handler) topicAgentNumberNote(ctx context.Context, chatID, lang, answer string, evidence []string) string {
	if len(ParseAmountCents(answer)) == 0 {
		observability.RecordTopicAgentNumberCheck("no_amounts")
		return ""
	}
	if h.codeOutputs != nil && chatID != "" {
		earlier, err := h.codeOutputs.LoadChatCodeOutputs(ctx, chatID)
		if err != nil {
			logctx.From(ctx).Warn("chat.topic_agent.earlier_outputs", "error", err)
		}
		evidence = append(append([]string(nil), evidence...), earlier...)
	}
	bad := unsupportedNumbers(answer, evidence)
	if len(bad) == 0 {
		observability.RecordTopicAgentNumberCheck("pass")
		return ""
	}
	observability.RecordTopicAgentNumberCheck("flagged")
	logctx.From(ctx).Info("chat.topic_agent.unsupported_numbers", "count", len(bad))
	return numberCheckNote(lang, bad)
}
