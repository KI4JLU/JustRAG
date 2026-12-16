package doctables

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The .txt files are pdftotext output of the text-layout statements in
// eval/fixtures/docs-check, the .want.csv files gen.py's own rows.
func TestTextLinesFixtures(t *testing.T) {
	for _, n := range []string{"02", "04", "06", "08", "10"} {
		t.Run(n, func(t *testing.T) {
			text, err := os.ReadFile("testdata/stmt_" + n + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile("testdata/stmt_" + n + ".want.csv")
			if err != nil {
				t.Fatal(err)
			}
			tables, outside := ExtractTextLines(string(text), nil)
			if len(tables) != 1 || outside != 0 {
				t.Fatalf("%d tables, %d amount lines outside", len(tables), outside)
			}
			if got := string(tables[0].CSV()); got != string(want) {
				t.Errorf("rows differ:\n%s", got)
			}
			if tables[0].LeftOut != 0 || len(tables[0].CheckRows) != 0 || tables[0].Source != SourceTextLines {
				t.Errorf("left out %d, check %v, source %q", tables[0].LeftOut, tables[0].CheckRows, tables[0].Source)
			}
		})
	}
}

func render(tables []Table) string {
	var b strings.Builder
	for i, t := range tables {
		if i > 0 {
			b.WriteString("--\n")
		}
		b.WriteString(strings.Join(t.Header, "|") + "\n")
		for _, r := range t.Rows {
			b.WriteString(strings.Join(r, "|") + "\n")
		}
	}
	return b.String()
}

func TestTextLinesLayouts(t *testing.T) {
	for name, tc := range map[string]struct {
		text    string
		want    string // rendered tables; "" = none
		leftOut int
		check   []int
		outside int
	}{
		"no header": {text: `
01.01.2025  Miete Büro      1.000,00
02.01.2025  Strom             -50,10
03.01.2025  Porto und Papier   9,99
`, want: "column_1|column_2|column_3\n01.01.2025|Miete Büro|1.000,00\n02.01.2025|Strom|-50,10\n03.01.2025|Porto und Papier|9,99\n"},
		"debit and credit": {text: `
Datum       Text                Soll       Haben
01.01.2025  Miete           1.000,00
02.01.2025  Eingang Kunde                 500,00
03.01.2025  Strom              50,10
`, want: "Datum|Text|Soll|Haben\n01.01.2025|Miete|1.000,00|\n02.01.2025|Eingang Kunde||500,00\n03.01.2025|Strom|50,10|\n"},
		"credit column empty": {text: `
Datum       Text                Soll       Haben
01.01.2025  Miete           1.000,00
02.01.2025  Wasser            500,00
03.01.2025  Strom              50,10
`, want: "Datum|Text|Soll|Haben\n01.01.2025|Miete|1.000,00|\n02.01.2025|Wasser|500,00|\n03.01.2025|Strom|50,10|\n"},
		"amount and balance": {text: `
Datum       Text              Betrag EUR   Saldo EUR
            Anfangssaldo                    2.000,00
01.01.2025  Miete             -1.000,00     1.000,00
02.01.2025  Eingang              500,00     1.500,00
03.01.2025  Strom                -50,10     1.449,90
            Endsaldo                        1.449,90
`, want: "Datum|Text|Betrag EUR|Saldo EUR\n01.01.2025|Miete|-1.000,00|1.000,00\n02.01.2025|Eingang|500,00|1.500,00\n03.01.2025|Strom|-50,10|1.449,90\n",
			leftOut: 2, outside: 2},
		"long description touches the amount": {text: `
Datum       Text                    Betrag
01.01.2025  Miete                 1.000,00
02.01.2025  Sehr lange Beschreibung -50,10
03.01.2025  Ganz besonders lange Zeile 9,99
`, want: "Datum|Text|Betrag\n01.01.2025|Miete|1.000,00\n02.01.2025|Sehr lange Beschreibung|-50,10\n03.01.2025|Ganz besonders lange Zeile|9,99\n"},
		"wrapped description": {text: `
Datum       Text                Betrag
01.01.2025  Miete Büro        1.000,00
            Januar Haus 2
02.01.2025  Strom               -50,10
03.01.2025  Porto                 9,99
`, want: "Datum|Text|Betrag\n01.01.2025|Miete Büro|1.000,00\n02.01.2025|Strom|-50,10\n03.01.2025|Porto|9,99\n", leftOut: 1},
		"pages with title, number and carry-over": {text: `
Kontoauszug Muster
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom               -50,10
Übertrag                        949,90
Seite 1 von 2

Kontoauszug Muster
Datum       Text               Betrag
Übertrag                       949,90
03.01.2025  Porto                9,99
04.01.2025  Wasser              10,00
Summe                          969,89
Seite 2 von 2
`, want: "Datum|Text|Betrag\n01.01.2025|Miete|1.000,00\n02.01.2025|Strom|-50,10\n03.01.2025|Porto|9,99\n04.01.2025|Wasser|10,00\n",
			leftOut: 6, outside: 3},
		"total that fills every column is kept and reported": {text: `
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom               -50,10
03.01.2025  Porto                 9,99
31.01.2025  Saldo               959,89
`, want: "Datum|Text|Betrag\n01.01.2025|Miete|1.000,00\n02.01.2025|Strom|-50,10\n03.01.2025|Porto|9,99\n31.01.2025|Saldo|959,89\n", check: []int{4}},
		"accounts stay apart": {text: `
Konto 111
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom               -50,10
03.01.2025  Porto                 9,99
Konto 222
Datum       Text                Betrag
01.02.2025  Miete             1.000,00
02.02.2025  Strom               -50,10
03.02.2025  Porto                 9,99
`, want: "Datum|Text|Betrag\n01.01.2025|Miete|1.000,00\n02.01.2025|Strom|-50,10\n03.01.2025|Porto|9,99\n--\nDatum|Text|Betrag\n01.02.2025|Miete|1.000,00\n02.02.2025|Strom|-50,10\n03.02.2025|Porto|9,99\n"},
		"trailing minus": {text: `
Datum       Text                  Betrag
01.01.2025  Miete             1.000,00 €
02.01.2025  Strom                50,10 €
03.01.2025  Storno               50,10-
`, want: "Datum|Text|Betrag\n01.01.2025|Miete|1.000,00 €\n02.01.2025|Strom|50,10 €\n03.01.2025|Storno|50,10-\n"},
		"english format": {text: `
Date        Text                Amount
2025-01-01  Rent              1,000.00
2025-01-02  Power               -50.10
2025-01-03  Post                  9.99
`, want: "Date|Text|Amount\n2025-01-01|Rent|1,000.00\n2025-01-02|Power|-50.10\n2025-01-03|Post|9.99\n"},
		"narrow columns": {text: `
Nr  Konto  Text                Betrag
A-1 47110 Miete             1.000,00
A-2 47120 Strom               -50,10
A-3 47130 Porto                 9,99
`, want: "Nr|Konto|Text|Betrag\nA-1|47110|Miete|1.000,00\nA-2|47120|Strom|-50,10\nA-3|47130|Porto|9,99\n"},

		// No CSV: the layout is not certain.
		"amount inside a description": {text: `
Datum       Text                        Betrag
01.01.2025  Miete abzgl. 10,00 Rabatt  1.000,00
02.01.2025  Strom                        -50,10
03.01.2025  Porto und Papier              9,99
04.01.2025  Wasser                        9,99
`, outside: 4},
		"label right of its column": {text: `
Nr    Konto    Text                Betrag
A-1 4711 Miete                    1.000,00
A-2 4712 Strom                      -50,10
A-3 4713 Porto                        9,99
`, outside: 3},
		"names that line up": {text: `
Name         Ort         Betrag
Meier GmbH Bonn        1.000,00
Beyer GmbH Kiel          -50,10
Geier GmbH Hof             9,99
`, outside: 3},
		"spaced thousands": {text: `
Datum       Text                Betrag
01.01.2025  Miete            19 777,97
02.01.2025  Strom               -50,10
03.01.2025  Porto                 9,99
`, outside: 3},
		"sign apart from the amount": {text: `
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom              - 50,10
03.01.2025  Porto                 9,99
`, outside: 3},
		"unknown line without a date": {text: `
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom               -50,10
            Zwischenwert        949,90
03.01.2025  Porto                 9,99
`, outside: 4},
		"unknown label in the date column": {text: `
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom               -50,10
Rest        offen               949,90
03.01.2025  Porto                 9,99
`, outside: 4},
		"row without its first cell": {text: `
Nr     Text                Betrag
A-1    Miete             1.000,00
A-2    Strom               -50,10
       Zwischenwert        949,90
A-3    Porto                 9,99
`, outside: 4},
		"indented heading between bookings": {text: `
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom               -50,10
      Konto 222
03.01.2025  Porto                 9,99
`, outside: 3},
		"sign after a blank": {text: `
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom                50,10 -
03.01.2025  Porto                 9,99
`, outside: 3},
		"second page with another column": {text: `
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom               -50,10

Datum       Text                Betrag
03.01.2025  Porto                 9,99  S
04.01.2025  Wasser                9,99  H
`, outside: 4},
		"amount under no label": {text: `
Datum       Text
01.01.2025  Miete             1.000,00     5,00
02.01.2025  Strom               -50,10
03.01.2025  Porto                 9,99
`, want: "column_1|column_2|column_3|column_4\n01.01.2025|Miete|1.000,00|5,00\n02.01.2025|Strom|-50,10|\n03.01.2025|Porto|9,99|\n"},
		"ragged amounts": {text: `
Miete  1.000,00
Strom und Wasser  50,10
Porto Januar  9,99
`, outside: 3},
		"amounts that do not line up": {text: `
Miete            1.000,00
Strom und Wasser    50,10
Porto Januar      9,99
`, outside: 3},
		"list with single blanks": {text: `
Stufe 1: 500,00
Stufe 2: 800,00
Stufe 3: 900,00
`, outside: 3},
		"prose": {text: `
Im Januar wurden 1.000,00 Euro Miete gezahlt, dazu kamen
weitere 50,10 Euro für Strom sowie 9,99 Euro Porto. Die
Rückzahlung von 12,00 Euro steht aus, ebenso der Rest von
300,00 Euro. Bis zum 15.02. sind 20,00 Euro fällig, danach
kostet jede Mahnung 5,00
und der Verzug 7,50
`, outside: 6},
		"two rows": {text: `
Datum       Text                Betrag
01.01.2025  Miete             1.000,00
02.01.2025  Strom               -50,10
`, outside: 2},
	} {
		t.Run(name, func(t *testing.T) {
			tables, outside := ExtractTextLines(strings.TrimPrefix(tc.text, "\n"), nil)
			if got := render(tables); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
			left := 0
			var check []int
			for _, tb := range tables {
				left += tb.LeftOut
				check = append(check, tb.CheckRows...)
			}
			if tables != nil && (left != tc.leftOut || !slices.Equal(check, tc.check)) {
				t.Errorf("left out %d want %d, check %v want %v", left, tc.leftOut, check, tc.check)
			}
			if tc.want != "" || tc.outside != 0 {
				if outside != tc.outside {
					t.Errorf("outside %d want %d", outside, tc.outside)
				}
			}
		})
	}
}

// The completeness check stands on its own: whatever the column detection
// returns, a row that lost, changed or joined an amount is refused.
func TestRowCompleteness(t *testing.T) {
	line := "01.01.2025  Miete   19.777,97   -5,00"
	for _, tc := range []struct {
		cells []string
		ok    bool
	}{
		{[]string{"01.01.2025", "Miete", "19.777,97", "-5,00"}, true},
		{[]string{"01.01.2025", "Miete 1", "9.777,97", "-5,00"}, false},
		{[]string{"01.01.2025", "Miete", "19.777,97", ""}, false},
		{[]string{"01.01.2025", "Miete", "19.777,97   -5,00"}, false},
		{[]string{"01.01.2025", "Miete   19.777,97", "-5,00"}, false},
		{[]string{"01.01.2025", "Miete", "1", "9.777,97", "-5,00"}, false},
		{[]string{"01.01.2025", "Miete", "19.777,97", "5,00"}, false},
		{[]string{"01.01.2025", "Miete", "19.777,", "97", "-5,00"}, false},
		{[]string{"01.01.2025", "Miete", "19.777,97", "-5,", "00"}, false},
	} {
		if got := rowComplete(line, tc.cells); got != tc.ok {
			t.Errorf("%q = %v", tc.cells, got)
		}
	}
}

// The live failure: an amount found without its first digit. No run may
// return such a row, even if the detection did.
func TestRunRefusesIncompleteRow(t *testing.T) {
	for _, broken := range []bool{false, true} {
		b := &block{}
		for i, l := range []string{"01.01.2025  Miete   19.777,97", "02.01.2025  Strom   20.000,00", "03.01.2025  Porto   30.000,00"} {
			line := lexLine(l, true)
			if broken {
				line.amounts[0].start++
				line.amounts[0].digits.start++
			}
			b.records, b.index = append(b.records, &line), append(b.index, i)
		}
		cells := 0
		if _, _, _, ok := b.rows(&cells); ok == broken {
			t.Errorf("broken %v: ok = %v", broken, ok)
		}
	}
}

// One set of rows never becomes two CSVs.
func TestTextLinesSkipRowsOfMarkdownTables(t *testing.T) {
	text := "Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom               -50,10\n03.01.2025  Porto                 9,99\n"
	md := "| Datum | Text | Betrag |\n|---|---|---|\n| 01.01.2025 | Miete | 1.000,00 |\n| 02.01.2025 | Strom | -50,10 |\n"
	if tables, _ := ExtractTextLines(text, Extract(md)); len(tables) != 0 {
		t.Errorf("rows twice:\n%s", render(tables))
	}
	other := "| Stufe | Grenze |\n|---|---|\n| A | 500,00 |\n| B | 9,99 |\n"
	tables, _ := ExtractTextLines(text, Extract(other))
	if len(tables) != 1 || tables[0].N != 2 {
		t.Errorf("another table must not hide the rows: %+v", tables)
	}
}

func TestIndexReportsTextLines(t *testing.T) {
	tables := []Table{{N: 1, Header: []string{"A"}}, {N: 2, Header: []string{"B"}, Rows: [][]string{{"1,00"}}, Source: SourceTextLines, LeftOut: 0, CheckRows: []int{1}}}
	raw := IndexWithNotes("d", tables, IndexNotes{AmountLinesOutside: 4})
	var idx struct {
		Tables  []map[string]any `json:"tables"`
		Outside int              `json:"amount_lines_in_no_table"`
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	if _, ok := idx.Tables[0]["source"]; ok {
		t.Errorf("a markdown table's entry changed: %s", raw)
	}
	e := idx.Tables[1]
	if e["source"] != "text lines" || e["lines_left_out"] != 0.0 || fmt.Sprint(e["check_rows"]) != "[1]" || idx.Outside != 4 {
		t.Errorf("index = %s", raw)
	}
}

func TestTextLinesBounded(t *testing.T) {
	start := time.Now()
	var b strings.Builder
	for i := 0; i < 5_000; i++ {
		fmt.Fprintf(&b, "01.01.2025  Miete %06d Haus      %3d,00\n", i, i%1000)
	}
	tables, _ := ExtractTextLines(b.String(), nil)
	if len(tables) != 1 || len(tables[0].Rows) != 5_000 {
		t.Fatalf("%d tables", len(tables))
	}
	wide := strings.Repeat(strings.Repeat("1,00  ", 160)+"\n", 5)
	if tables, outside := ExtractTextLines(wide, nil); len(tables) != 1 || outside != 0 {
		t.Errorf("160 columns: %d tables", len(tables))
	}
	long := strings.Repeat(strings.Repeat("1,00  ", 300)+"\n", 500)
	if tables, outside := ExtractTextLines(long, nil); len(tables) != 0 || outside != 500 {
		t.Errorf("a line over the limit: %d tables, %d outside", len(tables), outside)
	}
	ExtractTextLines(strings.Repeat("Text\n", 20_000), nil)
	ExtractTextLines(strings.Repeat("A  B\n\n\n\n", 20_000), nil)
	ExtractTextLines(strings.Repeat("1,00 ", 50_000), nil)
	// Generous: CI under -race needs over 10 s for the linear run.
	if d := time.Since(start); d > 60*time.Second {
		t.Errorf("took %v", d)
	}
}

func FuzzTextLines(f *testing.F) {
	f.Add("Datum  Text  Betrag\n01.01.2025  Miete  1,00\n02.01.2025  Strom  2,00\n03.01.2025  Porto  3,00\n")
	f.Add("a  1,00  -\nb  2,00 €\nc  3,00-\n")
	f.Add("Nr  Konto  Text       Soll      Haben\nA-1 47110 Miete   1.000,00\nA-2 47120 Strom                50,10\nSaldo  9,99\nA-3 47130 Porto       9,99 €\n")
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) {
			return // ExtractTextLines gets valid text (parser.LayoutText)
		}
		tables, _ := ExtractTextLines(s, nil)
		lines := map[string]bool{}
		for _, l := range strings.Split(s, "\n") {
			lines[strings.Join(strings.Fields(l), "")] = true
		}
		for _, tb := range tables {
			if _, err := csv.NewReader(strings.NewReader(string(tb.CSV()))).ReadAll(); err != nil && !strings.Contains(s, "\r") {
				t.Fatal(err)
			}
			for _, r := range tb.Rows {
				if len(r) != len(tb.Header) || !lines[strings.Join(strings.Fields(strings.Join(r, " ")), "")] {
					t.Fatalf("row %q is no line of the text", r)
				}
			}
		}
	})
}

// refused are layouts whose run must give no CSV at all; outside is the number
// of lines to report.
var refused = map[string]struct {
	text    string
	outside int
}{
	"sign two blanks before":   {"Datum       Text                Betrag\n01.01.2025  Miete    -        1.000,00 €\n02.01.2025  Strom               50,10 €\n03.01.2025  Porto                9,99 €\n", 3},
	"sign two blanks after":    {"Datum       Text                Betrag\n01.01.2025  Miete             1.000,00  -\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n", 3},
	"sign before the currency": {"Datum       Text                  Betrag\n01.01.2025  Miete      -   EUR  1.000,00\n02.01.2025  Strom           EUR  50,10\n03.01.2025  Porto           EUR   9,99\n", 3},
	"non-breaking hyphen":      {"Datum       Text                Betrag\n01.01.2025  Miete           \u2011 1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n", 3},
	"em dash far away":         {"Datum       Text                Betrag\n01.01.2025  Miete       \u2014     1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n", 3},

	"whole number in the middle":       {"Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n04.01.2025  Server              20.000\n05.01.2025  Miete             1.000,00\n06.01.2025  Strom                50,10\n07.01.2025  Porto                 9,99\n", 7},
	"whole number with dash":           {"Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n04.01.2025  Server            20.000,-\n05.01.2025  Miete             1.000,00\n06.01.2025  Strom                50,10\n07.01.2025  Porto                 9,99\n", 7},
	"whole number with currency, last": {"Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n04.01.2025  Server            20.000 €\n", 4},
	"whole number first":               {"Datum       Text                Betrag\n01.01.2025  Server              20.000\n02.01.2025  Miete             1.000,00\n03.01.2025  Strom                50,10\n04.01.2025  Porto                 9,99\n", 4},
	"whole number first, no dates":     {"Text                Betrag\nServer              20.000\nMiete             1.000,00\nStrom                50,10\nPorto                 9,99\n", 4},
	"whole number without a date":      {"Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n            Server              20.000\n05.01.2025  Miete             1.000,00\n06.01.2025  Strom                50,10\n07.01.2025  Porto                 9,99\n", 7},
	"whole number, page break":         {"Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n04.01.2025  Server              20.000\nSeite 1 von 2\n\nDatum       Text                Betrag\n05.01.2025  Miete             1.000,00\n06.01.2025  Strom                50,10\n07.01.2025  Porto                 9,99\n", 7},
	"no amount, page break":            {section + "04.01.2025  Server               offen\nSeite 1 von 2\n\n" + section, 7},
	"whole number after a note":        {"Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\nNotiz\n04.01.2025  Server              20.000\n            Modell X\n05.01.2025  Miete             1.000,00\n06.01.2025  Strom                50,10\n07.01.2025  Porto                 9,99\n", 7},
	"no amount at all":                 {"Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n04.01.2025  Server               offen\n05.01.2025  Miete             1.000,00\n06.01.2025  Strom                50,10\n07.01.2025  Porto                 9,99\n", 7},
}

func TestTextLinesRefusedLayouts(t *testing.T) {
	for name, tc := range refused {
		tables, outside := ExtractTextLines(tc.text, nil)
		if len(tables) != 0 || outside != tc.outside {
			t.Errorf("%s: outside %d want %d, tables:\n%s", name, outside, tc.outside, render(tables))
		}
	}
}

const section = "Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom                50,10\n03.01.2025  Porto                 9,99\n"

// A heading that a contents list names, too, still parts two accounts.
func TestTextLinesHeadingIsNoFurniture(t *testing.T) {
	for name, text := range map[string]string{
		"contents":            "Inhalt\nGirokonto\nSparkonto\n\nGirokonto\n" + section + "\nSparkonto\n" + section,
		"contents, no header": "Inhalt\nGirokonto\nSparkonto\n\nGirokonto\n" + section + "\nSparkonto\n" + strings.SplitN(section, "\n", 2)[1],
	} {
		tables, outside := ExtractTextLines(text, nil)
		if len(tables) != 2 || outside != 0 || tables[0].Caption != "Girokonto" || tables[1].Caption != "Sparkonto" {
			t.Errorf("%s: outside %d\n%s", name, outside, render(tables))
		}
	}
	// Without a page break the same title starts a new table, too.
	again := "Girokonto\n" + section + "\nGirokonto\n" + strings.SplitN(section, "\n", 2)[1]
	if tables, _ := ExtractTextLines(again, nil); len(tables) != 2 {
		t.Errorf("no page break:\n%s", render(tables))
	}
	// A broken booking refuses its own section, not the next account's.
	broken := "Girokonto\n" + section + "04.01.2025  Server               offen\n\nSparkonto\n" + section
	if tables, outside := ExtractTextLines(broken, nil); len(tables) != 1 || tables[0].Caption != "Sparkonto" || outside != 4 {
		t.Errorf("broken section: outside %d\n%s", outside, render(tables))
	}
	// The same title over a repeated header is the same table; so is a page
	// break without one.
	for name, text := range map[string]string{
		"title":          "Bank\nGirokonto\n" + section + "\nGirokonto\n" + section,
		"page number":    "Girokonto\n" + section + "Seite 1\n\n" + strings.SplitN(section, "\n", 2)[1],
		"number in line": "Girokonto  Seite 1\n" + section + "\nGirokonto  Seite 2\n" + section,
	} {
		if tables, _ := ExtractTextLines(text, nil); len(tables) != 1 || len(tables[0].Rows) != 6 {
			t.Errorf("%s:\n%s", name, render(tables))
		}
	}
}

func TestTextLinesBalancesAreChecked(t *testing.T) {
	for word, hit := range map[string]bool{
		"Anfangsbestand": true, "Endbestand": true, "Zwischenergebnis": true, "Kontostand": true, "Stand": true, "Saldo": true,
		"Subtotal": true, "Opening": true, "Closing": true, "Balance": true, "Übertrag": true,
		"Instandhaltung": false, "Vorstand": false, "Standgebühr": false,
	} {
		text := strings.Replace(section, "Miete            ", "Miete Lagerhalle ", 1) + fmt.Sprintf("04.01.2025  %-17s    77,77\n", word)
		tables, _ := ExtractTextLines(text, nil)
		if len(tables) != 1 || len(tables[0].Rows) != 4 || slices.Contains(tables[0].CheckRows, 4) != hit {
			t.Errorf("%s: want check %v, got %+v", word, hit, tables)
		}
	}
}

func TestTextLinesKnownAmountsAreBare(t *testing.T) {
	md := "| Datum | Text | Betrag |\n|---|---|---|\n| 01.01.2025 | Miete | 1.000,00€ |\n"
	text := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(section, "1.000,00", "1.000,00 €"), "50,10", "50,10 €"), "9,99", "9,99 €")
	tables, outside := ExtractTextLines(text, Extract(md))
	if len(tables) != 0 || outside != 2 { // the two rows markdown does not have
		t.Errorf("%d tables, outside %d", len(tables), outside)
	}
}

// An amount that markdown has in another row does not make a line known.
func TestTextLinesOutsideNeedsWholeRow(t *testing.T) {
	md := "| Stufe | Grenze |\n|---|---|\n| A | 1.000,00 |\n| B | 50,10 |\n"
	text := "Datum       Text                Betrag\n01.01.2025  Miete             1.000,00\n02.01.2025  Strom                50,10\n"
	if _, outside := ExtractTextLines(text, Extract(md)); outside != 2 {
		t.Errorf("outside %d, want 2", outside)
	}
	if _, outside := ExtractTextLines("Miete             1.000,00\nStrom                50,10\n", Extract(md)); outside != 2 {
		t.Errorf("single numbers: outside %d, want 2", outside)
	}
}

// Whatever the layout: an emitted row has the signed amount of its line, and
// every booking is in a row or counted.
func TestTextLinesAccountForEveryBooking(t *testing.T) {
	forms := []struct {
		text  string
		cents string // signed, as digits; "" = no row may carry it
	}{
		{"1.000,00", "100000"}, {"-50,10", "-5010"}, {"50,10-", "-5010"}, {"9,99 €", "999"}, {"EUR 7,00", "700"},
		{"- 50,10", ""}, {"-    50,10", ""}, {"50,10   -", ""}, {"50,10 -", ""},
		{"- USD 50,10", ""}, {"- CHF 50,10", ""}, {"50,10 Euro -", ""}, {"50,10 CHF  -", ""}, {"( 50,10 )", ""}, {"500", ""}, {"500 €", ""}, {"20 000", ""}, {"\u2212 50,10", ""}, {"\u2212   50,10", ""},
		{"+  50,10", ""}, {"20.000", ""}, {"20.000,-", ""}, {"20.000 €", ""}, {"12 345,67", ""}, {"(50,10)", ""}, {"offen", ""},
	}
	signed := func(cell string) string {
		d := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, cell)
		if strings.Contains(cell, "-") {
			return "-" + d
		}
		return d
	}
	for _, header := range []string{"", "Datum       Text                          Betrag\n"} {
		for at := range 7 {
			for _, f := range forms {
				var b strings.Builder
				b.WriteString(header)
				want := map[string]string{}
				for i := range 7 {
					amount, cents := fmt.Sprintf("%d0,00", i+1), fmt.Sprintf("%d000", i+1)
					if i == at {
						amount, cents = f.text, f.cents
					}
					date := fmt.Sprintf("%02d.01.2025", i+1)
					want[date] = cents
					fmt.Fprintf(&b, "%s  Text %d   %*s\n", date, i, 20, amount)
				}
				tables, outside := ExtractTextLines(b.String(), nil)
				rows := 0
				for _, tb := range tables {
					for _, r := range tb.Rows {
						rows++
						got := ""
						for _, c := range r {
							if isAmountCell(c) {
								got += signed(c)
							}
						}
						if got != want[r[0]] || got == "" {
							t.Errorf("%q in line %d: row %q, want %s", f.text, at, r, want[r[0]])
						}
					}
				}
				if rows+outside != 7 {
					t.Errorf("%q in line %d (header %v): %d rows + %d outside, want 7", f.text, at, header != "", rows, outside)
				}
			}
		}
	}
}

// lay writes a line with the date at column 0, the text at 12 and the amount
// right-aligned at column 40.
func lay(date, text, amount string) string {
	return strings.TrimRight(fmt.Sprintf("%-12s%-13s%15s", date, text, amount), " ") + "\n"
}

var (
	labels  = lay("Datum", "Text", "Betrag")
	january = lay("01.01.2025", "Miete", "1.000,00") + lay("02.01.2025", "Strom", "50,10") + lay("03.01.2025", "Porto", "9,99")
	march   = lay("01.03.2025", "Miete", "2.000,00") + lay("02.03.2025", "Strom", "60,10") + lay("03.03.2025", "Porto", "8,88")
)

// A sign that a currency, whatever its name, parts from the amount.
func TestTextLinesSignBehindCurrency(t *testing.T) {
	with := func(first, cur string) string {
		amount := "%s " + cur
		if strings.HasPrefix(first, "<") {
			amount, first = cur+" %s", first[1:]
		}
		b := labels + lay("01.01.2025", "Miete", first)
		for _, a := range []string{"50,10", "9,99", "7,00"} {
			b += lay("02.01.2025", "Wasser", fmt.Sprintf(amount, a))
		}
		return b
	}
	for _, text := range []string{
		with("<- USD 1.000,00", "USD"), with("<- CHF 1.000,00", "CHF"), with("<-  CHF 1.000,00", "CHF"), with("<- kr 1.000,00", "kr"),
		with("<- US $ 1.000,00", "$"), with("<- £ 1.000,00", "£"), with("<-USD 1.000,00", "USD"), with("<\u2212 Fr. 1.000,00", "Fr."),
		with("<- Euro 1.000,00", "Euro"), with("<-  Euro  1.000,00", "Euro "),
		with("1.000,00 Euro -", "Euro"), with("1.000,00 CHF  -", "CHF"), with("1.000,00 $ -", "$"), with("1.000,00 CHF-", "CHF"),
		with("( 1.000,00 )", ""), with("( 1.000,00 CHF )", "CHF"), with("(CHF 1.000,00 )", "CHF"), with("1.000,00 )", ""), with("( 1.000,00", ""),
		// The dash may belong to the description or to the currency column.
		strings.ReplaceAll(with("<Euro  1.000,00", "Euro "), "Miete  ", "Miete -"),
	} {
		if tables, outside := ExtractTextLines(text, nil); len(tables) != 0 || outside != 4 {
			t.Errorf("outside %d\n%s%s", outside, text, render(tables))
		}
	}
	for _, text := range []string{
		// One row only, and a currency in every row.
		labels + lay("01.01.2025", "Miete - USD", "1.000,00") + january,
		labels + "01.01.2025  Miete Garage - kr 1.000,00\n" + january,
		labels + lay("01.01.2025", "Miete - kr", "1.000,00") + lay("02.01.2025", "Strom   kr", "50,10") + lay("03.01.2025", "Porto   kr", "9,99") + lay("03.01.2025", "Gas     kr", "9,98"),
	} {
		if tables, outside := ExtractTextLines(text, nil); len(tables) != 0 || outside != 4 {
			t.Errorf("outside %d\n%s%s", outside, text, render(tables))
		}
	}
	for _, desc := range []string{"Haus (alt Bau", "Miete - Büro", "Gas - an Haus", "Telekom - Mai", "Miete (Büro)", "Miete (ab Mai)"} {
		text := labels + lay("01.01.2025", desc, "1.000,00") + january
		if tables, _ := ExtractTextLines(text, nil); len(tables) != 1 || len(tables[0].Rows) != 4 || tables[0].Rows[0][1] != desc {
			t.Errorf("%s:\n%s", desc, render(tables))
		}
	}
}

func TestTextLinesSignColumn(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		want []string
	}{
		"signs before the text": {"Datum       VZ  Text                Betrag\n01.01.2025  -   Miete             1.000,00\n02.01.2025  +   Strom                50,10\n03.01.2025  -   Porto                 9,99\n", []string{"VZ"}},
		"only some rows":        {"Datum       VZ  Text                Betrag\n01.01.2025  -   Miete             1.000,00\n02.01.2025      Strom                50,10\n03.01.2025  -   Porto                 9,99\n", []string{"VZ"}},
		"debit and credit":      {"Datum       Text                Betrag  SH\n01.01.2025  Miete             1.000,00  S\n02.01.2025  Strom                50,10  H\n03.01.2025  Porto                 9,99  S\n", []string{"SH"}},
		"no header":             {"01.01.2025  Miete             1.000,00  S\n02.01.2025  Strom                50,10  H\n03.01.2025  Porto                 9,99  S\n", []string{"column_4"}},
		"another column":        {"Datum       Typ  Text                Betrag\n01.01.2025  -    Miete             1.000,00\n02.01.2025  A1   Strom                50,10\n03.01.2025  -    Porto                 9,99\n", nil},
		"none":                  {labels + january, nil},
	} {
		tables, _ := ExtractTextLines(tc.text, nil)
		if len(tables) != 1 || len(tables[0].Rows) != 3 || !slices.Equal(tables[0].SignColumns, tc.want) {
			t.Errorf("%s: %+v", name, tables)
			continue
		}
		raw := string(IndexWithNotes("d", tables, IndexNotes{}))
		if strings.Contains(raw, "columns_with_amount_signs") != (tc.want != nil) {
			t.Errorf("%s: %s", name, raw)
		}
	}
}

// A balance that starts another account ends the table.
func TestTextLinesBalanceHeadings(t *testing.T) {
	for _, heading := range []string{
		lay("Sparkonto", "Anfangsbestand", "500,00"), "Sparkonto   Anfangsbestand   500,00\n",
		lay("Endbestand", "Girokonto", "1.234,56"), "Endbestand Girokonto             1.234,56\n",
		lay("Saldo", "Konto 4711", "500,00"), "Saldo Konto 4711  500,00\n", lay("Saldo", "4711", "500,00"),
		lay("", "Saldo Sparkonto", "500,00"), lay("Sparkonto-Saldo", "", "500,00"),
		lay("", "Anfangsbestand", "500,00"), lay("", "Endbestand", "500,00"),
		lay("", "Endbestand", "500,00") + lay("", "Anfangsbestand", "500,00"),
	} {
		for _, around := range []string{"%s", "\n%s", "%s\n", "\n%s\n"} {
			h := fmt.Sprintf(around, heading)
			for name, text := range map[string]string{
				"plain":         january + h + march,
				"header":        labels + january + h + march,
				"repeated":      labels + january + h + labels + march,
				"header first":  labels + january + labels + h + march,
				"page":          labels + january + "Seite 1 von 2\n\n" + labels + h + march,
				"page and head": labels + january + h + "Seite 1 von 2\n\n" + labels + march,
			} {
				tables, outside := ExtractTextLines(text, nil)
				rows := 0
				for _, tb := range tables {
					rows += len(tb.Rows)
					if len(tb.Rows) != 3 {
						t.Errorf("%s %q:\n%s", name, h, render(tables))
					}
				}
				if want := 6 + strings.Count(heading, ",") - rows; outside != want {
					t.Errorf("%s %q: outside %d, want %d\n%s", name, h, outside, want, render(tables))
				}
				if strings.Contains(heading, "Endbestand") && len(tables) == 2 && strings.Contains(tables[1].Caption, "Endbestand") {
					t.Errorf("%s %q: caption %q", name, h, tables[1].Caption)
				}
			}
		}
	}
	// Only a balance and a repeated header.
	if tables, _ := ExtractTextLines(labels+january+lay("", "Summe", "5,00")+labels+march, nil); len(tables) != 2 {
		t.Errorf("sum, header:\n%s", render(tables))
	}
	// Totals within one account.
	for _, total := range []string{"Summe", "Übertrag", "Summe 01/2025", "Summe 2025", "Saldo am 31.01.", "Saldo EUR", "Zwischensumme", "Kontostand"} {
		for _, text := range []string{
			labels + january + lay("", total, "5,00") + march,
			labels + january + lay(total, "", "5,00") + march,
			labels + january + lay("", total, "5,00") + "Seite 1 von 2\n\n" + labels + lay("", total, "5,00") + march,
			labels + lay("", total, "5,00") + january + march,
		} {
			if tables, _ := ExtractTextLines(text, nil); len(tables) != 1 || len(tables[0].Rows) != 6 {
				t.Errorf("%q:\n%s\n%s", total, text, render(tables))
			}
		}
	}
	if tables, _ := ExtractTextLines(labels+january+lay("", "Übertrag", "5,00")+"\n"+labels+march, nil); len(tables) != 1 {
		t.Errorf("carry-over, header:\n%s", render(tables))
	}
}

var footers = map[string]string{
	"address":          "Musterbank AG, Musterstr. 12, 35390 Musterstadt\n",
	"address, columns": "Musterbank AG      Musterstr. 12    35390 Musterstadt\n",
	"address, page":    "Musterbank AG, Musterstr. 12, 35390 Musterstadt   Seite 1 von 2\n",
	"postcode aligned": fmt.Sprintf("%-20s%20s Musterstadt\n", "Musterbank AG", "35390"),
	"number":           lay("", "", "1"),
	"number of":        lay("", "", "1/3"),
	"page S.":          lay("", "", "S. 1"),
	"number, dashes":   lay("", "", "- 2 -"),
	"number, indented": "                      2\n",
	"page":             lay("", "", "Seite 1"),
	"page word apart":  lay("Seite", "", "1"),
	"created":          lay("Erstellt", "", "31.01.2025"),
	"iban":             "IBAN DE12 5001 0517 0648 4898 90 BIC ABCDEFGH\n",
	"iban, shifted":    "Konto  IBAN DE12 5001 0517 0648 4898 90\n",
	"count":            lay("Anzahl Buchungen", "", "3"),
	"place and date":   "31.01.2025, Musterstadt\n",
	"sum":              lay("", "Summe", "1.060,09"),
}

func TestTextLinesPlainStatements(t *testing.T) {
	texts := map[string]string{
		"pages":          "Bank\nGirokonto\n" + labels + january + "Seite 1 von 2\n\nBank\nGirokonto\n" + labels + march + "Seite 2 von 2\n",
		"pages, no head": labels + january + "Seite 1\n\n" + march + "Seite 2\n",
		"iban title":     "Kontoauszug 1/2025\nIBAN DE12 5001 0517 0648 4898 90\n" + labels + january + "Seite 1 von 2\n\nKontoauszug 1/2025\nIBAN DE12 5001 0517 0648 4898 90\n" + labels + march,
		"letter":         "Musterbank AG\nMusterstr. 12\n35390 Musterstadt\n\nMusterstadt, 31.01.2025\n\nSehr geehrte Damen und Herren,\n\n" + labels + january + march + "\nMit freundlichen Grüßen\nMusterbank AG\n",
		"year in label":  strings.Replace(labels, "     Betrag", "Betrag 2025", 1) + january + march,
	}
	for name, f := range footers {
		for at, around := range []string{"%s", "\n%s", "\n\n%sHotline 0641 99\n"} {
			texts[fmt.Sprintf("%s %d", name, at)] = labels + january + march + fmt.Sprintf(around, f)
			if name != "sum" {
				texts[fmt.Sprintf("%s %d, no header", name, at)] = january + march + fmt.Sprintf(around, f)
			}
		}
	}
	for name, text := range texts {
		tables, outside := ExtractTextLines(text, nil)
		if len(tables) != 1 || len(tables[0].Rows) != 6 || outside != strings.Count(text, "Summe") {
			t.Errorf("%s: outside %d\n%s%s", name, outside, text, render(tables))
		}
	}
	if tables, _ := ExtractTextLines(texts["year in label"], nil); len(tables) != 1 || tables[0].Header[2] != "Betrag 2025" {
		t.Errorf("year in label: %+v", tables)
	}
}

// What the footers are let through for must not let a booking through.
func TestTextLinesBookingBeforeFooter(t *testing.T) {
	undated := "Miete                             1.000,00\nStrom                                50,10\nPorto                                 9,99\n"
	for name, f := range footers {
		if name == "sum" {
			continue
		}
		for _, amount := range []string{"20.000", "20.000,-", "20.000 €", "500", "500,-", "500 €", "20 000", "2025", "20000", "offen", ""} {
			for _, b := range []string{lay("04.01.2025", "Server", amount), lay("", "Server", amount), strings.ReplaceAll(lay("04.01.2025", "Server", amount), "2025  ", "2025 ")} {
				if !strings.ContainsFunc(b[min(len(b), 13):], func(r rune) bool { return r >= '0' && r <= '9' }) && !strings.HasPrefix(b, "04") {
					continue // wrapped text
				}
				for _, text := range []string{
					labels + january + b + f, labels + january + b + "\n" + f, january + b + f + march, labels + january + f + b,
				} {
					if strings.HasSuffix(text, f+b) && (b[0] == ' ' || amount == "" || amount == "offen") {
						continue // below a footer only a date and a number together are a booking
					}
					tables, outside := ExtractTextLines(text, nil)
					if want := strings.Count(text, ",") - strings.Count(f, ",") - strings.Count(b, ",") + 1; len(tables) != 0 || outside != want {
						t.Errorf("%s, %q: outside %d want %d\n%s%s", name, b, outside, want, text, render(tables))
					}
				}
			}
		}
	}
	// A page with such a booking is refused; the next one only if no text but a
	// page number stands between them.
	for _, f := range []string{"1/2\n", "Seite 1 von 2\n", lay("", "", "S. 1")} {
		text := labels + january + lay("04.01.2025", "Server", "20.000") + f + "\n" + labels + march
		if tables, outside := ExtractTextLines(text, nil); len(tables) != 0 || outside != 7 {
			t.Errorf("%q: outside %d\n%s", f, outside, render(tables))
		}
	}
	for _, b := range []string{"20.000", "20.000,-", "20.000 €", "500", "Blatt 500"} {
		line := fmt.Sprintf("Server %35s\n", b)
		for _, text := range []string{undated + line, line + undated, undated + line + "\nSeite 1\n", undated + line + undated} {
			if tables, _ := ExtractTextLines(text, nil); len(tables) != 0 {
				t.Errorf("undated %q:\n%s", b, render(tables))
			}
		}
	}
	// A bare number under the amounts is a count, one with a currency is not.
	if tables, _ := ExtractTextLines(labels+january+lay("Gebühr", "", "EUR 500"), nil); len(tables) != 0 {
		t.Errorf("fee:\n%s", render(tables))
	}
	// The number in the footer does not make the line below it a note.
	address := labels + january + footers["address, columns"] + lay("", "Server", "20.000")
	if tables, outside := ExtractTextLines(address, nil); len(tables) != 0 || outside != 4 {
		t.Errorf("below an address: outside %d\n%s", outside, render(tables))
	}
	// "Server 2025" over an undated list may be a booking, not a label.
	year := fmt.Sprintf("%-15s%26s\n", "Posten", "Server 2025") + undated
	if tables, _ := ExtractTextLines(year, nil); len(tables) != 0 {
		t.Errorf("undated year:\n%s", render(tables))
	}
	if tables, outside := ExtractTextLines(labels+january+strings.Repeat("x", maxLineRunes+1)+"\n", nil); len(tables) != 0 || outside != 4 {
		t.Errorf("too long a line: %d tables, outside %d", len(tables), outside)
	}
	if tables, _ := ExtractTextLines(undated+"Blatt                                  500\n", nil); len(tables) != 0 {
		t.Errorf("sheets:\n%s", render(tables))
	}
}

// A row of the text is known only if one row of the markdown holds it.
func TestTextLinesMatchRowsWithRows(t *testing.T) {
	text := labels + lay("01.01.2025", "Miete", "10,00") + lay("02.01.2025", "Strom", "20,00") + lay("03.01.2025", "Porto", "30,00")
	md := func(rows ...string) []Table {
		return Extract(mdTable(append([]string{"Datum|Text|Betrag"}, rows...)...))
	}
	for name, tc := range map[string]struct {
		known           []Table
		tables, outside int
	}{
		"same numbers in other rows": {md("01.01.2025|Miete|20,00", "02.01.2025|Strom|30,00", "03.01.2025|Porto|10,00"), 1, 0},
		"the same rows":              {md("01.01.2025|Miete|10,00", "02.01.2025|Strom|20,00", "03.01.2025|Porto|30,00"), 0, 0},
		"two of the rows":            {md("01.01.2025|Miete|10,00", "03.01.2025|Porto|30,00"), 0, 1},
		"more text and a balance":    {md("01.01.2025|Miete Januar 4711|10,00 500,00", "02.01.2025|Strom|20,00", "03.01.2025|Porto|30,00"), 0, 0},
		"another booking":            {md("01.01.2025|Wasser|10,00"), 1, 0},
		"first row as the header":    {Extract(mdTable("01.01.2025|Miete|10,00", "02.01.2025|Strom|20,00", "03.01.2025|Porto|30,00")), 0, 0},
	} {
		tables, outside := ExtractTextLines(text, tc.known)
		if len(tables) != tc.tables || outside != tc.outside {
			t.Errorf("%s: %d tables, outside %d, want %d and %d", name, len(tables), outside, tc.tables, tc.outside)
		}
	}
	// A booking made twice needs two rows.
	twice := labels + strings.Repeat(lay("01.01.2025", "Miete", "10,00"), 3)
	if _, outside := ExtractTextLines(twice, md("01.01.2025|Miete|10,00", "01.01.2025|Miete|10,00")); outside != 1 {
		t.Errorf("twice: outside %d, want 1", outside)
	}
	// The line with fewer numbers leaves the longer row to its own line.
	short := "Text hier\n01.01.2025  Miete   10,00\n01.01.2025  Miete   10,00   500,00\n"
	if _, outside := ExtractTextLines(short, Extract(mdTable("Datum|Text|Betrag|Saldo", "01.01.2025|Miete|10,00|500,00", "01.01.2025|Miete|10,00|"))); outside != 0 {
		t.Errorf("longer row first: outside %d, want 0", outside)
	}
	// A line outside any run.
	line := "Text hier\n01.02.2025  Porto   30,00\n"
	if _, outside := ExtractTextLines(line, md("01.02.2025|Miete|10,00", "03.01.2025|Porto|30,00")); outside != 1 {
		t.Errorf("single line: outside %d, want 1", outside)
	}
}

// One decimal comma does not turn the amounts of another block into dates.
func TestTextLinesDecimalStylePerBlock(t *testing.T) {
	rent := lay("Rent", "", "15.02") + lay("Fuel", "", "16.03") + lay("Fees", "", "17.04")
	for name, tc := range map[string]struct {
		text            string
		tables, outside int
	}{
		"no comma at all":                   {rent, 1, 0},
		"unclear block is counted":          {"Rate 0,50 applies.\n\n" + rent, 0, 4},
		"unclear block below the sentence":  {"Rate 0,50 applies.\n" + rent, 0, 4},
		"unclear block, one blank":          {"Rate 0,50 applies.\n\nRent 15.02\nFuel 16.03\nFees 17.04\n", 0, 4},
		"one date at the end of a line":     {"Rate 0,50 applies.\n\nText vom 15.02\nnoch mehr Text\n", 0, 1},
		"block with a clear amount":         {"Rate 0,50 applies.\n\n" + rent + lay("Post", "", "99.80"), 1, 1},
		"clear amount, no blank line":       {"Rate 0,50 applies.\n" + rent + lay("Post", "", "99.80"), 1, 1},
		"dates in a german ledger":          {labels + lay("01.01.2025", "Re 15.02", "10,00") + lay("02.01.2025", "Re 16.03", "20,00") + lay("03.01.2025", "Re 17.04", "30,00"), 1, 0},
		"one dot amount in a german ledger": {labels + lay("01.01.2025", "Re 15.02", "10,00") + lay("02.01.2025", "Re 16.03", "20,00") + lay("03.01.2025", "Re 17.04", "30,00") + lay("04.01.2025", "Server", "99.80"), 1, 0},
		"dates in a german text":            {january + "\nZeitraum vom 15.02 bis 16.03\n", 1, 0},
		"booking in the other style":        {labels + january + lay("04.01.2025", "Server", "15.02"), 0, 4},
		"line of its own, other style":      {labels + january + "\nServer                        15.02\n", 1, 1},
	} {
		tables, outside := ExtractTextLines(tc.text, nil)
		if len(tables) != tc.tables || outside != tc.outside {
			t.Errorf("%s: %d tables, outside %d, want %d and %d\n%s", name, len(tables), outside, tc.tables, tc.outside, render(tables))
		}
	}
}

// Many rows with the same numbers do not make the matching quadratic.
func TestTextLinesMatchingIsBounded(t *testing.T) {
	const n = 3_000
	var text, md strings.Builder
	md.WriteString("| Datum | Text | Betrag |\n|---|---|---|\n")
	for i := range n {
		name := string([]rune{rune('a' + i%26), rune('a' + i/26%26), rune('a' + i/676)})
		fmt.Fprintf(&text, "01.01.2025  Kunde%s      1,00\n", name)
		fmt.Fprintf(&md, "| 01.01.2025 | Firma%s | 1,00 |\n", name)
	}
	s := scanner{lines: strings.Split(text.String(), "\n")}
	s.lex()
	s.coveredBy(Extract(md.String()), true)
	if s.rowChecks < maxRowChecks || s.rowChecks > maxRowChecks+2*n {
		t.Errorf("%d comparisons, want about %d", s.rowChecks, maxRowChecks)
	}
}

// A line is known only if its markdown row has the amount with the same sign;
// how the sign is written does not matter.
func TestTextLinesMatchSigns(t *testing.T) {
	for _, tc := range []struct {
		row, line string // the last cells
		known     bool
	}{
		{"10,00", "-10,00", false},
		{"-10,00", "10,00", false},
		{"10,00", "10,00-", false},
		{"10,00", "\u221210,00", false},
		{"10,00", "(10,00)", false},
		{"10,00", "10,00 S", false},
		{"10,00 H", "10,00 S", false},
		{"10,00", "-10,00 €", false},
		{"10,00-", "-10,00", true},
		{"\u221210,00", "-10,00", true},
		{"(10,00)", "-10,00", true},
		{"10,00 S", "-10,00", true},
		{"10,00 € S", "-10,00 €", true},
		{"10,00|S", "10,00 S", true},
		{"10,00 H", "10,00", true},
		{"+10,00", "10,00", true},
		{"- 10,00", "-10,00", true},
		{"-10,00 EUR", "EUR -10,00", true},
		{"-10,00€", "-10,00 €", true},
		{"-|10,00", "-   10,00", true}, // an empty cell or a sign: the same on both sides
		{"-|10,00", "-10,00", false},
		{"-|10,00", "10,00", false},
	} {
		head := "Datum|Text|Betrag" + strings.Repeat("|X", strings.Count(tc.row, "|"))
		// The other row has its amount in the same column.
		other := "02.01.2025|Strom|20,00" + strings.Repeat("|", strings.Count(tc.row, "|"))
		if strings.HasPrefix(tc.row, "-|") {
			other = "02.01.2025|Strom||20,00"
		}
		known := Extract(mdTable(head, "01.01.2025|Miete|"+tc.row, other))
		text := labels + lay("01.01.2025", "Miete", tc.line) + lay("02.01.2025", "Strom", "20,00") + lay("03.01.2025", "Porto", "30,00")
		tables, outside := ExtractTextLines(text, known)
		want := 1 // the third line is in no table
		if !tc.known {
			want = 2
		}
		// Other lines are known, so no second CSV with their rows.
		if len(tables) != 0 || outside != want {
			t.Errorf("row %q, line %q: %d tables, outside %d, want %d", tc.row, tc.line, len(tables), outside, want)
		}
	}
}

// Rows that differ in the sign alone get no second CSV, only a count.
func TestTextLinesOfOtherSignGiveNoSecondCSV(t *testing.T) {
	text := labels + lay("01.01.2025", "Miete", "-10,00") + lay("02.01.2025", "Strom", "-20,00") + lay("03.01.2025", "Porto", "-30,00")
	if tables, _ := ExtractTextLines(text, nil); len(tables) != 1 {
		t.Fatalf("setup: %d tables without markdown", len(tables))
	}
	known := Extract(mdTable("Datum|Text|Betrag", "01.01.2025|Miete|10,00", "02.01.2025|Strom|20,00", "03.01.2025|Porto|30,00"))
	if tables, outside := ExtractTextLines(text, known); len(tables) != 0 || outside != 3 {
		t.Errorf("%d tables, outside %d, want 0 and 3", len(tables), outside)
	}
}

// An amount under another column is another booking.
func TestTextLinesMatchAmountColumns(t *testing.T) {
	line := func(text, debit, credit string) string {
		return strings.TrimRight(fmt.Sprintf("01.02.2025  %-12s%12s%12s", text, debit, credit), " ") + "\n"
	}
	text := line("Miete", "1.000,00", "") + line("Strom", "", "20,00") + line("Porto", "30,00", "") + line("Saldo", "40,00", "50,00")
	head := "Datum|Text|Soll|Haben"
	for name, tc := range map[string]struct {
		md      string
		outside int
	}{
		"same columns":  {mdTable(head, "01.02.2025|Miete|1.000,00|", "01.02.2025|Strom||20,00", "01.02.2025|Porto|30,00|", "01.02.2025|Saldo|40,00|50,00"), 0},
		"one misplaced": {mdTable(head, "01.02.2025|Miete||1.000,00", "01.02.2025|Strom||20,00", "01.02.2025|Porto|30,00|", "01.02.2025|Saldo|40,00|50,00"), 1},
		"one column":    {mdTable("Datum|Text|Betrag", "01.02.2025|Miete|1.000,00", "01.02.2025|Strom|20,00", "01.02.2025|Porto|30,00", "01.02.2025|Saldo|40,00 50,00"), 3},
		// Pages of one table that do not all use both columns.
		"page with one column": {mdTable(head, "01.02.2025|Miete|1.000,00|", "01.02.2025|Porto|30,00|") + "\nSeite 2\n\n" +
			mdTable(head, "01.02.2025|Strom||20,00", "01.02.2025|Saldo|40,00|50,00"), 0},
	} {
		tables, outside := ExtractTextLines(text, Extract(tc.md))
		if len(tables) != 0 || outside != tc.outside {
			t.Errorf("%s: %d tables, outside %d, want 0 and %d", name, len(tables), outside, tc.outside)
		}
	}
}
