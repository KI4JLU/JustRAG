package chat

import (
	"strings"
	"testing"
)

func TestParseAmountCents(t *testing.T) {
	cases := []struct {
		in   string
		want []int64
	}{
		{"38.614,90 €", []int64{3861490}},
		{"45,283.16 EUR", []int64{4528316}},
		{"-1.200,00", []int64{-120000}},
		{"15.02.2026", nil},
		{"51830200", nil},
		{"9310000027", nil},
		{"14 Buchungen", nil},
		{"2815,43", []int64{281543}},
		{"bis zum 15.02. fällig", nil},
		{"Zahlung am 15.02. über 20,00 €", []int64{2000}},
		{"zwischen 100-200 €", []int64{20000}},
		{"(-5,00)", []int64{-500}},
		{"rund 1.234 € und EUR 17", []int64{123400, 1700}},
		{"Summe 41.267,42.", []int64{4126742}},
		{"Monteur 3 und Ingenieur 2", nil},
		{"5 europäische Länder, 2 Eurozone", nil},
		{"50 Euro", []int64{5000}},
		{"MwSt 19,00 % und 7,00%", nil},
		{"19,00 % = 5 €", []int64{500}},
	}
	for _, c := range cases {
		got := ParseAmountCents(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%q: got %+v want %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i].Cents != c.want[i] {
				t.Errorf("%q[%d]: got %d want %d", c.in, i, got[i].Cents, c.want[i])
			}
		}
	}
}

func TestParseAmountTextKeepsCurrency(t *testing.T) {
	got := ParseAmountCents("Summe 38.614,90 € ok")
	if len(got) != 1 || got[0].Text != "38.614,90 €" {
		t.Fatalf("got %+v", got)
	}
}

func TestUnsupportedFlagsWrongSum(t *testing.T) {
	bad := unsupportedNumbers("Summe 38.614,90 €", []string{"total 41267.42"}, nil)
	if len(bad) != 1 || bad[0].Text != "38.614,90 €" {
		t.Fatalf("got %+v", bad)
	}
}

func TestSupportedAcrossFormats(t *testing.T) {
	if bad := unsupportedNumbers("41.267,42 €", []string{"41267.42"}, nil); len(bad) != 0 {
		t.Fatalf("got %+v", bad)
	}
	if bad := unsupportedNumbers("12,00 € und 38.614,90 €", []string{"12\n", "38614.9"}, nil); len(bad) != 0 {
		t.Fatalf("integer / one-decimal stdout: %+v", bad)
	}
}

func TestAttachmentAmountIsEvidence(t *testing.T) {
	att := "15.01.2026 Miete Büro  -1.234,50 EUR\n20.01.2026 Gutschrift 99,00 EUR"
	if bad := unsupportedNumbers("Die Miete war 1.234,50 €.", nil, []string{att}); len(bad) != 0 {
		t.Fatalf("got %+v", bad)
	}
}

func TestNoteCopy(t *testing.T) {
	bad := []Amount{{Text: "38.614,90 €"}}
	if got := numberCheckNote("de", bad); got != "\n\n⚠ Nicht per Code berechnet: 38.614,90 €" {
		t.Fatalf("de: %q", got)
	}
	if got := numberCheckNote("en", append(bad, Amount{Text: "1.00"})); got != "\n\n⚠ Not computed by code: 38.614,90 €, 1.00" {
		t.Fatalf("en: %q", got)
	}
	if numberCheckNote("de", nil) != "" {
		t.Fatal("empty must give no note")
	}
}

func TestNoSandboxFlagsEveryAmount(t *testing.T) {
	rules := []string{"Regel: Belege ab 15.02.2026 prüfen, 14 Buchungen."}
	bad := unsupportedNumbers("Summe 1.000,00 € und 2.000,00 €", nil, rules)
	if len(bad) != 2 {
		t.Fatalf("got %+v", bad)
	}
}

func TestParseAmountEuroText(t *testing.T) {
	got := ParseAmountCents("zahle 50 Euro heute")
	if len(got) != 1 || got[0].Text != "50 Euro" {
		t.Fatalf("got %+v", got)
	}
}

func TestCodeOutputEveryNumberCounts(t *testing.T) {
	for _, out := range []string{"10\n20\n30\n", "12 13 14"} {
		for _, n := range []string{"10", "20", "30", "12", "13", "14"} {
			if !strings.Contains(out, n) {
				continue
			}
			if bad := unsupportedNumbers(n+",00 €", []string{out}, nil); len(bad) != 0 {
				t.Errorf("%q in %q flagged: %+v", n, out, bad)
			}
		}
	}
}

func TestCodeOutputFloats(t *testing.T) {
	for _, out := range []string{"41267.420000000004", "4.1267420000000004e4", "-41267.42"} {
		if bad := unsupportedNumbers("41.267,42 €", []string{out}, nil); len(bad) != 0 {
			t.Errorf("%q: %+v", out, bad)
		}
	}
	if bad := unsupportedNumbers("38.614,90 €", []string{"38614.9"}, nil); len(bad) != 0 {
		t.Errorf("one decimal: %+v", bad)
	}
	if bad := unsupportedNumbers("41.267,43 €", []string{"41267.42"}, nil); len(bad) != 1 {
		t.Errorf("one cent off must flag: %+v", bad)
	}
}

func TestPlainNumbersInTextsAreNotEvidence(t *testing.T) {
	if bad := unsupportedNumbers("2.026,00 €", nil, []string{"Stand 2026, 14 Buchungen"}); len(bad) != 1 {
		t.Fatalf("got %+v", bad)
	}
}

// Python's f'{x:,.2f}'.replace(',', '.') prints 43476.10 as "43.476.10".
func TestCodeOutputDottedThousands(t *testing.T) {
	const amount = "Summe 43.476,10 €"
	for _, out := range []string{
		"43.476.10", "Summe: 43.476.10 €\n", "Summe=43.476.10EUR", "(-43.476.10)", "total=-43.476.10", "| 43.476.10 | 3 |", "Das sind 43.476.10.",
	} {
		if bad := unsupportedNumbers(amount, []string{out}, nil); len(bad) != 0 {
			t.Errorf("%q: flagged %+v", out, bad)
		}
	}
	if bad := unsupportedNumbers("1.234.567,89 €", []string{"1.234.567.89"}, nil); len(bad) != 0 {
		t.Errorf("millions flagged: %+v", bad)
	}
	for _, out := range []string{
		"143.476.10", "43.476.100", "43.476.1", "43.476.10.5", "7.43.476.10", "43.476.10,5", "0,43.476.10",
		"v43.476.10", "tool-43.476.10", "version 43.476.10", "tool==43.476.10", "43.476.10rc1", "43.476.10-2", "a/43.476.10", "43.476.10/24",
	} {
		if bad := unsupportedNumbers(amount, []string{out}, nil); len(bad) != 1 {
			t.Errorf("%q counts as 43.476,10", out)
		}
	}
	for out, answer := range map[string]string{
		"01.02.2025":     "10.220,25 €",
		"192.168.100.10": "192.168.100,10 €",
		"10.100.200.25":  "10.100.200,25 €",
	} {
		if bad := unsupportedNumbers(answer, []string{out}, nil); len(bad) != 1 {
			t.Errorf("%q counts as %s", out, answer)
		}
	}
	// Only code output is read this way.
	if bad := unsupportedNumbers(amount, nil, []string{"43.476.10"}); len(bad) != 1 {
		t.Error("a document's 43.476.10 counts as an amount")
	}
	if got := ParseAmountCents("43.476.10 und 43.476.10 €"); len(got) != 0 {
		t.Errorf("an answer's 43.476.10 is read as an amount: %+v", got)
	}
}

// A number is evidence as a whole: parts of "1,234.56" are no numbers the
// program printed.
func TestCodeOutputNumbersAreWhole(t *testing.T) {
	for _, tc := range []struct {
		out     string
		yes, no []string
	}{
		{"total 1,234.56", []string{"1.234,56 €"}, []string{"234,56 €", "1,00 €"}},
		{"total 1.234,56 EUR", []string{"1.234,56 €"}, []string{"234,56 €", "1,23 €", "56,00 €"}},
		{"total 1,234", []string{"1.234,00 €"}, []string{"1,00 €", "234,00 €"}},
		{"total 2,345,678.9", []string{"2.345.678,90 €"}, []string{"2,00 €", "345,00 €", "678,90 €"}},
		{"total 43.476.10", []string{"43.476,10 €"}, []string{"43,48 €", "10,00 €"}},
		{"1,234,56", nil, []string{"234,00 €", "56,00 €", "1,00 €", "234,56 €"}},
		{"7,1,234.56", nil, []string{"234,56 €", "1,00 €"}},
		{"31.01.2025", nil, []string{"31,01 €", "2.025,00 €"}},
		{"77,5", nil, []string{"77,00 €", "5,00 €"}},
		// Lines of a CSV file.
		{"Miete,1500,50.10", []string{"1.500,00 €", "50,10 €"}, []string{"1.500,50 €"}},
		{"100.00,200.25,3", []string{"100,00 €", "200,25 €", "3,00 €"}, nil},
		// print(monthly.to_csv()) and the like: the comma after a date, a time
		// or a number with a leading zero is no thousands separator.
		{"2025-01,234.50", []string{"234,50 €"}, []string{"1.234,50 €"}},
		{"2025-01-31,100.00", []string{"100,00 €"}, []string{"31.100,00 €"}},
		{"1,234.50", []string{"1.234,50 €"}, []string{"234,50 €"}},
		{"2025-12,1,234.50", nil, []string{"12.123,45 €", "234,50 €"}},
		{"2025-01,234.50,100.75", []string{"234,50 €", "100,75 €"}, nil},
		{"2025-01,234", []string{"234,00 €"}, nil},
		{"2025-01,1,234.50", nil, []string{"234,50 €"}},
		{"2025-01-31 10:30,100.00", []string{"100,00 €"}, nil},
		{"0,234.50", []string{"234,50 €"}, nil},
		{"0,234.5", []string{"234,50 €"}, nil},
		{"2025-1234,50", nil, []string{"50,00 €"}},
		{"0,234", nil, []string{"234,00 €"}},
		{"10-20,50", nil, []string{"50,00 €"}},
		{"5-1,234.56", nil, []string{"234,56 €"}},
		{"31.01.2025,812.40", []string{"812,40 €"}, []string{"31,01 €"}},
		{"(12, 13.5) [14,15,16] 17. 1.85e3", []string{"12,00 €", "13,50 €", "14,00 €", "15,00 €", "16,00 €", "17,00 €", "1.850,00 €"}, []string{"1,85 €"}},
	} {
		for _, a := range tc.yes {
			if bad := unsupportedNumbers(a, []string{tc.out}, nil); len(bad) != 0 {
				t.Errorf("%q does not support %s", tc.out, a)
			}
		}
		for _, a := range tc.no {
			if bad := unsupportedNumbers(a, []string{tc.out}, nil); len(bad) != 1 {
				t.Errorf("%q supports %s", tc.out, a)
			}
		}
	}
}

// A stored output that was cut may end in the middle of a number.
func TestEarlierCodeOutputsDropCutNumber(t *testing.T) {
	long := strings.Repeat("x", topicAgentOutputCap-len("\n123…")) + "\n12345.67"
	rows := []MessageRow{{Role: "ai", Trajectory: []TrajectoryEvent{
		{Reason: "code_exec", Output: capTopicAgentOutput("800.25 " + long)},
		{Reason: "code_exec", Output: capTopicAgentOutput("700.25\n500.75")},
	}}}
	got := earlierCodeOutputs(rows)
	if bad := unsupportedNumbers("800,25 € 700,25 € 500,75 €", got, nil); len(bad) != 0 {
		t.Errorf("whole numbers lost: %v", bad)
	}
	stored := capTopicAgentOutput(long)
	if !strings.HasSuffix(stored, "\n123…") {
		t.Fatalf("setup: %q", stored[len(stored)-12:])
	}
	got = earlierCodeOutputs([]MessageRow{{Role: "ai", Trajectory: []TrajectoryEvent{{Reason: "code_exec", Output: stored}}}})
	if bad := unsupportedNumbers("123,00 €", got, nil); len(bad) != 1 {
		t.Error("the rest of a cut number is evidence")
	}
}
