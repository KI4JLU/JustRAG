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
            Zwischenstand       949,90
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
       Zwischenstand       949,90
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
	if d := time.Since(start); d > 10*time.Second {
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
