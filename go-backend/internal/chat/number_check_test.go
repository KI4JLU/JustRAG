package chat

import (
	"context"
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
	bad := unsupportedNumbers("Summe 38.614,90 €", []string{"total 41267.42"})
	if len(bad) != 1 || bad[0].Text != "38.614,90 €" {
		t.Fatalf("got %+v", bad)
	}
}

func TestSupportedAcrossFormats(t *testing.T) {
	if bad := unsupportedNumbers("41.267,42 €", []string{"41267.42"}); len(bad) != 0 {
		t.Fatalf("got %+v", bad)
	}
	if bad := unsupportedNumbers("12,00 € und 38.614,90 €", []string{"12\n", "38614.9"}); len(bad) != 0 {
		t.Fatalf("integer / one-decimal stdout: %+v", bad)
	}
}

func TestAttachmentAmountIsEvidence(t *testing.T) {
	att := "15.01.2026 Miete Büro  -1.234,50 EUR\n20.01.2026 Gutschrift 99,00 EUR"
	if bad := unsupportedNumbers("Die Miete war 1.234,50 €.", []string{att}); len(bad) != 0 {
		t.Fatalf("got %+v", bad)
	}
}

func TestEarlierAnswerIsNotEvidence(t *testing.T) {
	// The prior AI message is simply not part of the evidence list.
	if bad := unsupportedNumbers("Es waren 7.777,77 €", []string{"unrelated 1.00"}); len(bad) != 1 {
		t.Fatalf("got %+v", bad)
	}
}

type fakeOutputs struct {
	out []string
	err error
}

func (f fakeOutputs) LoadChatCodeOutputs(context.Context, string) ([]string, error) {
	return f.out, f.err
}

func TestEarlierCodeOutputIsEvidence(t *testing.T) {
	h := &Handler{codeOutputs: fakeOutputs{out: []string{"sum=7777.77"}}}
	if note := h.topicAgentNumberNote(context.Background(), "c1", "de", "Es waren 7.777,77 €", nil); note != "" {
		t.Fatalf("note %q", note)
	}
	h = &Handler{}
	if note := h.topicAgentNumberNote(context.Background(), "c1", "de", "Es waren 7.777,77 €", nil); note == "" {
		t.Fatal("no loader: want flagged")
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
	bad := unsupportedNumbers("Summe 1.000,00 € und 2.000,00 €", rules)
	if len(bad) != 2 {
		t.Fatalf("got %+v", bad)
	}
}
