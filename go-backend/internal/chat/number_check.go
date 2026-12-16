package chat

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/observability"
)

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
	// codeRun is a whole run of digits, dots and commas in code output, with
	// its exponent (print(4.1267420000000004e4)). See codeNumbers.
	codeRun   = regexp.MustCompile(`\d(?:[\d.,]*\d)?(?:[eE][-+]?\d+)?`)
	codeExp   = regexp.MustCompile(`\d(?:[\d.,]*\d)?[eE][-+]?\d+`)
	codePlain = regexp.MustCompile(`^\d+(?:\.\d+)?(?:[eE][-+]?\d+)?$`)
	// codeGrouped is what f'{x:,}' prints: 1,234 or 1,234.5.
	codeGrouped = regexp.MustCompile(`^[1-9]\d{0,2}(?:,\d{3})+(?:\.\d+)?$`)
	// codeNoList are runs with a comma that may be one number rather than a
	// list: 77,5 and 1.234,5 and anything with a group of thousands in it.
	codeNoList = regexp.MustCompile(`^\d+,\d+$|(?:^|,)\d{1,3},\d{3}(?:[.,]|$)|(?:^|,)\d{1,3}(?:\.\d{3})+,`)
	// codeAfterDate is what stands before the last two digits of a year and
	// month, a date or a time, codeLeadZero a number no group of thousands
	// starts with: in both cases the next comma separates CSV fields
	// ("2025-01,234.50", from to_csv).
	codeAfterDate = regexp.MustCompile(`(?:^|\D)(?:\d{4}[-/](?:\d\d[-/])?|\d\d:)$`)
	codeDatePart  = regexp.MustCompile(`^\d\d,`)
	codeLeadZero  = regexp.MustCompile(`^0\d*,\d{3}\.`)
	// dottedThousands is "43.476.10", which Python's
	// f'{x:,.2f}'.replace(',', '.') prints for 43476.10. It must be a whole
	// run of digits, dots and commas (dottedRun), and the text around it must
	// not make it a part of a name, a path or a version.
	dottedRun       = regexp.MustCompile(`\d(?:[\d.,]*\d)?`)
	dottedThousands = regexp.MustCompile(`^\d{1,3}(?:\.\d{3})+\.\d{2}$`)
	dottedNotAfter  = regexp.MustCompile(`(?i)(?:[\pL\d_./@]|[\pL\d_.][-−]|==\s*|version[\s:=]*)$`)
	dottedNotBefore = regexp.MustCompile(`^(?:[\pL_]|[-/+]\w)`)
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

// dottedThousandsCents returns the cents of every dottedThousands number in
// code output s, without their sign. An IPv4 address is none.
func dottedThousandsCents(s string) []int64 {
	var out []int64
	for _, loc := range dottedRun.FindAllStringIndex(s, -1) {
		start, end := loc[0], loc[1]
		run := s[start:end]
		if !dottedThousands.MatchString(run) || net.ParseIP(run) != nil {
			continue
		}
		// A few bytes are enough to see what stands before the number.
		if dottedNotAfter.MatchString(s[max(0, start-16):start]) ||
			(dottedNotBefore.MatchString(s[end:]) && currencyAfter(s[end:]) == 0) {
			continue
		}
		if n, err := strconv.ParseInt(strings.ReplaceAll(run, ".", ""), 10, 64); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// splitDateFields blanks the last part of a date or time, or a number with a
// leading zero, together with the comma after it where that comma parts the
// fields of a CSV line: "2025-01,234.50" is no 1,234.50.
func splitDateFields(s string) string {
	out := []byte(s)
	for _, at := range codeRun.FindAllStringIndex(s, -1) {
		run := s[at[0]:at[1]]
		if codeLeadZero.MatchString(run) ||
			codeDatePart.MatchString(run) && codeAfterDate.MatchString(s[max(0, at[0]-9):at[0]]) {
			for i := at[0]; i <= at[0]+strings.Index(run, ","); i++ {
				out[i] = ' '
			}
		}
	}
	return string(out)
}

// codeNumbers returns the numbers in code output s, each read as a whole: an
// integer, a decimal, an exponent float or one with grouped thousands. A part
// of a longer number is none ("234.56" of "1,234.56", "31.01" of a date).
// Commas without a blank also separate the fields of a CSV line
// ("Miete,1500,50.10"); where they could as well be part of one number, the
// run gives nothing. Amounts in German format are ParseAmountCents's.
func codeNumbers(s string) []float64 {
	var out []float64
	add := func(tok string) {
		if f, err := strconv.ParseFloat(tok, 64); err == nil && !math.IsInf(f, 0) {
			out = append(out, f)
		}
	}
	for _, run := range codeRun.FindAllString(s, -1) {
		switch {
		case codePlain.MatchString(run):
			add(run)
		case codeGrouped.MatchString(run):
			add(strings.ReplaceAll(run, ",", ""))
		case codeNoList.MatchString(run):
		default:
			for _, field := range strings.Split(run, ",") {
				if codePlain.MatchString(field) {
					add(field)
				}
			}
		}
	}
	return out
}

// evidenceCents is the set of absolute cent values the evidence contains.
// The sign is dropped: "Ausgaben 1.200,00 €" is supported by a stdout of
// -1200.00. Code output also counts every whole number (codeNumbers, rounded
// to cents), since a script prints print(12) or 41267.420000000004, and
// 43.476.10 as 43476.10; the other
// texts (attachments, rules, sources) count only as amounts, so a year or a
// count there supports nothing.
func evidenceCents(codeOutputs, texts []string) map[int64]bool {
	set := map[int64]bool{}
	amounts := func(s string) {
		for _, a := range ParseAmountCents(s) {
			set[abs64(a.Cents)] = true
		}
	}
	for _, e := range texts {
		amounts(e)
	}
	for _, e := range codeOutputs {
		e = splitDateFields(e)
		amounts(codeExp.ReplaceAllString(e, " ")) // 1.85e3 is not 1.85
		for _, c := range dottedThousandsCents(e) {
			set[c] = true
		}
		for _, f := range codeNumbers(e) {
			if f < 1e13 {
				set[int64(math.Round(f*100))] = true
			}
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

const (
	// cutOffMinCents: below 100,00 a shared ending is too likely a coincidence
	// (10,00 and 110,00).
	cutOffMinCents = 100_00
	// cutOffMaxListed bounds the cut-off note.
	cutOffMaxListed = 5
)

// cutOffAmount is an amount of the answer that looks like the end of a longer
// one in an attached document.
type cutOffAmount struct {
	Amount
	inDocument string // as written there
}

// cutOffAmounts returns the answer's amounts whose digits are the tail of a
// longer amount in docs (9.777,97 of 19.777,97) and which neither docs nor
// sources contain as an amount, in answer order, without duplicates. An answer
// that also shows such a longer amount read it correctly ("19.777,97 € is
// 9.777,97 € over the limit"): then there is no warning. Code output does not
// clear an amount: a program that parsed the document wrongly prints the wrong
// one, and one that prints the raw lines prints both. The sign is ignored.
func cutOffAmounts(answer string, sources, docs []string) []cutOffAmount {
	digits := func(a Amount) string { return strconv.FormatInt(abs64(a.Cents), 10) }
	shown := map[string]bool{} // every amount of the answer
	asked := map[string]bool{}
	var order []Amount
	for _, a := range ParseAmountCents(answer) {
		d := digits(a)
		shown[d] = true
		if abs64(a.Cents) >= cutOffMinCents && !asked[d] {
			asked[d] = true
			order = append(order, a)
		}
	}
	if len(order) == 0 {
		return nil
	}
	whole := map[string]bool{}
	longer := map[string]string{}  // digits of the answer's amount → first match
	readWhole := map[string]bool{} // the answer shows one of the matches
	for _, s := range sources {
		for _, a := range ParseAmountCents(s) {
			whole[digits(a)] = true
		}
	}
	for _, s := range docs {
		for _, a := range ParseAmountCents(s) {
			d := digits(a)
			whole[d] = true
			for i := 1; i < len(d); i++ {
				tail := d[i:]
				if !asked[tail] {
					continue
				}
				if longer[tail] == "" {
					longer[tail] = a.Text
				}
				readWhole[tail] = readWhole[tail] || shown[d]
			}
		}
	}
	var out []cutOffAmount
	for _, a := range order {
		d := digits(a)
		if longer[d] == "" || whole[d] || readWhole[d] {
			continue
		}
		in := longer[d]
		if hasCurrency(a.Text) && !hasCurrency(in) {
			in += " €" // a ledger names the currency once, in the header
		}
		out = append(out, cutOffAmount{Amount: a, inDocument: in})
	}
	return out
}

func hasCurrency(amount string) bool {
	return strings.ContainsFunc(amount, func(r rune) bool { return r == '€' || unicode.IsLetter(r) })
}

// cutOffNote is the line that names amounts which may be cut off; "" when cut
// is empty.
func cutOffNote(lang string, cut []cutOffAmount) string {
	if len(cut) == 0 {
		return ""
	}
	prefix, in := "\n\n⚠ Please check, the amount may be cut off: ", "in the document"
	if strings.HasPrefix(strings.ToLower(lang), "de") {
		prefix, in = "\n\n⚠ Bitte prüfen, der Betrag könnte abgeschnitten sein: ", "im Dokument"
	}
	parts := make([]string, len(cut))
	for i, c := range cut {
		parts[i] = c.Text + " (" + in + ": " + c.inDocument + ")"
	}
	return prefix + strings.Join(parts, "; ")
}

// earlierCodeOutputs returns what the code_exec runs and the calculator of
// earlier answers returned, as their steps store it (capped copies; a failed
// run stores none). rows is the history the turn answers from, so only answers
// on its branch count: not the one being regenerated, not its siblings.
func earlierCodeOutputs(rows []MessageRow) []string {
	var out []string
	for _, r := range rows {
		for _, e := range r.Trajectory {
			if e.Output != "" && (e.Reason == "code_exec" || e.Reason == "calculator") {
				// A cut output may end in a part of a number.
				if cut, ok := strings.CutSuffix(e.Output, "…"); ok {
					e.Output = codeexec.WholeWords(cut)
				}
				out = append(out, e.Output)
			}
		}
	}
	return out
}

// earlierSourceTexts returns the stored texts of the sources of the answers in
// rows, the history the turn answers from (see earlierCodeOutputs). The answers
// themselves are no evidence, and neither are the findings a research run
// stores as sources: a model wrote them, and they name no file.
func earlierSourceTexts(rows []MessageRow) []string {
	var out []string
	for _, r := range rows {
		var sources []ChatSource
		if r.Role != "ai" || len(r.Sources) == 0 || json.Unmarshal(r.Sources, &sources) != nil {
			continue
		}
		for _, s := range sources {
			if s.FileName == "" || s.Content == "" {
				continue
			}
			// wireSources cuts some texts to this length without a mark; the
			// end may be a part of a number.
			if utf8.RuneCountInString(s.Content) == librarySourceSnippetRunes {
				s.Content = codeexec.WholeWords(s.Content)
			}
			out = append(out, s.Content)
		}
	}
	return out
}

// earlierQuestionTexts returns the user's messages in rows, the history the
// turn answers from (see earlierCodeOutputs).
func earlierQuestionTexts(rows []MessageRow) []string {
	var out []string
	for _, r := range rows {
		if r.Role == "user" {
			out = append(out, r.Content)
		}
	}
	return out
}

// citationMark is a citation in an answer, "[1]" or "[2, 3]".
var citationMark = regexp.MustCompile(`\[\d+(?:\s*,\s*\d+)*\]`)

// hasFigure reports a digit in the answer, citations aside.
func hasFigure(answer string) bool {
	return strings.ContainsFunc(citationMark.ReplaceAllString(answer, ""), unicode.IsDigit)
}

// documentUnreadNote is the line appended to an answer for which no program
// evaluated the attached document.
func documentUnreadNote(lang string) string {
	if strings.HasPrefix(strings.ToLower(lang), "de") {
		return "\n\n⚠ Das angehängte Dokument wurde nicht per Code ausgewertet. Bitte die Angaben prüfen."
	}
	return "\n\n⚠ The attached document was not evaluated by code. Please check the details."
}

// topicAgentNumberNote runs the number check of a topic-agent answer and
// records its outcome. See numberNote for the arguments and results.
func topicAgentNumberNote(ctx context.Context, lang, answer string, codeOutputs, sources, docs []string) (note, outcome string) {
	note, outcome = numberNote(ctx, lang, answer, codeOutputs, sources, docs)
	observability.RecordTopicAgentNumberCheck(outcome)
	return note, outcome
}

// numberNote checks the amounts of answer. It returns the note to append
// ("" = nothing) and the outcome: pass, flagged, cut_off (wins over flagged)
// or no_amounts. codeOutputs are what this turn and the earlier answers of its
// branch computed, sources the rule and source contents (on a question turn
// also what amountEvidence adds), docs the attached documents' texts. Earlier
// answer text is never evidence.
func numberNote(ctx context.Context, lang, answer string, codeOutputs, sources, docs []string) (note, outcome string) {
	if len(ParseAmountCents(answer)) == 0 {
		return "", "no_amounts"
	}
	cut := cutOffAmounts(answer, sources, docs)
	cut = cut[:min(len(cut), cutOffMaxListed)]
	// An amount the cut-off note names is not listed twice.
	bad := slices.DeleteFunc(unsupportedNumbers(answer, codeOutputs, slices.Concat(sources, docs)), func(a Amount) bool {
		return slices.ContainsFunc(cut, func(c cutOffAmount) bool { return abs64(c.Cents) == abs64(a.Cents) })
	})
	if len(bad) == 0 && len(cut) == 0 {
		return "", "pass"
	}
	logctx.From(ctx).Info("chat.topic_agent.unsupported_numbers", "count", len(bad), "cut_off", len(cut))
	outcome = "flagged"
	if len(cut) > 0 {
		outcome = "cut_off"
	}
	return numberCheckNote(lang, bad) + cutOffNote(lang, cut), outcome
}
