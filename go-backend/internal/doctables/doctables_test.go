package doctables

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestExtractSimpleTable(t *testing.T) {
	md := "Umsätze\n\n| Datum | Text | Betrag |\n|---|:---|---:|\n| 01.01. | Miete | 2.815,43 |\n|02.01.|  Strom |12,00|\n| 03.01. | Gehalt | 100,00 |\n\nEnde"
	tabs := Extract(md)
	if len(tabs) != 1 {
		t.Fatalf("tables = %d", len(tabs))
	}
	tb := tabs[0]
	if !reflect.DeepEqual(tb.Header, []string{"Datum", "Text", "Betrag"}) {
		t.Fatalf("header %q", tb.Header)
	}
	want := [][]string{{"01.01.", "Miete", "2.815,43"}, {"02.01.", "Strom", "12,00"}, {"03.01.", "Gehalt", "100,00"}}
	if !reflect.DeepEqual(tb.Rows, want) {
		t.Fatalf("rows %q", tb.Rows)
	}
	if tb.N != 1 || tb.Caption != "Umsätze" {
		t.Fatalf("n=%d caption=%q", tb.N, tb.Caption)
	}
}

// Docling joins pages with a blank line and no marker; a \f line is tolerated.
func TestExtractMergesPageSplitTable(t *testing.T) {
	for _, sep := range []string{"\n\n", "\n\n\n", "\n\f\n"} {
		md := "| A | B |\n|---|---|\n| 1 | 2 |" + sep + "| A | B |\n|---|---|\n| 3 | 4 |"
		tabs := Extract(md)
		if len(tabs) != 1 || len(tabs[0].Rows) != 2 {
			t.Fatalf("sep %q: %+v", sep, tabs)
		}
	}
	// text between the halves keeps them apart
	md := "| A | B |\n|---|---|\n| 1 | 2 |\n\nZwischentext\n\n| A | B |\n|---|---|\n| 3 | 4 |"
	if got := Extract(md); len(got) != 2 {
		t.Fatalf("tables = %d", len(got))
	}
}

func TestExtractKeepsDifferentTablesApart(t *testing.T) {
	md := "| A | B |\n|---|---|\n| 1 | 2 |\n\n| C | D | E |\n|---|---|---|\n| 3 | 4 | 5 |"
	tabs := Extract(md)
	if len(tabs) != 2 || tabs[0].N != 1 || tabs[1].N != 2 {
		t.Fatalf("%+v", tabs)
	}
}

func TestExtractEscapedPipe(t *testing.T) {
	tabs := Extract("| A |\n|---|\n| a \\| b |")
	if len(tabs) != 1 || tabs[0].Rows[0][0] != "a | b" {
		t.Fatalf("%+v", tabs)
	}
}

func TestExtractNoTables(t *testing.T) {
	if got := Extract("just text\n\nwith | a pipe"); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	var v struct {
		Tables []any `json:"tables"`
	}
	b := Index("x.pdf", nil)
	if err := json.Unmarshal(b, &v); err != nil || v.Tables == nil || len(v.Tables) != 0 {
		t.Fatalf("%s %v", b, err)
	}
	if !strings.Contains(string(b), `"tables":[]`) {
		t.Fatalf("%s", b)
	}
}

func TestCSVQuoting(t *testing.T) {
	tb := Table{Header: []string{"a;b", "c"}, Rows: [][]string{{`say "hi"`, "line1\nline2"}}}
	recs, err := csv.NewReader(strings.NewReader(string(tb.CSV()))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"a;b", "c"}, {`say "hi"`, "line1\nline2"}}
	if !reflect.DeepEqual(recs, want) {
		t.Fatalf("%q", recs)
	}
}

func TestFileNames(t *testing.T) {
	if got := FileName("Kontoauszug.pdf", 3); got != "Kontoauszug.pdf__table_03.csv" {
		t.Fatal(got)
	}
	if got := IndexName("Kontoauszug.pdf"); got != "Kontoauszug.pdf__tables.json" {
		t.Fatal(got)
	}
}

func TestIndexShape(t *testing.T) {
	b := Index("d.pdf", Extract("Cap\n| A |\n|---|\n| 1 |"))
	var v struct {
		File   string `json:"file"`
		Tables []struct {
			N       int        `json:"n"`
			File    string     `json:"file"`
			Caption string     `json:"caption"`
			Header  []string   `json:"header"`
			Rows    [][]string `json:"rows"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(b, &v); err != nil || v.File != "d.pdf" || len(v.Tables) != 1 ||
		v.Tables[0].File != "d.pdf__table_01.csv" || v.Tables[0].Caption != "Cap" || v.Tables[0].Rows[0][0] != "1" {
		t.Fatalf("%s %v", b, err)
	}
}

func TestCaptionNotInheritedAcrossTables(t *testing.T) {
	md := "Titel\n| A | B |\n|---|---|\n| 1 | 2 |\n\n\n| C | D | E |\n|---|---|---|\n| 3 | 4 | 5 |"
	tabs := Extract(md)
	if len(tabs) != 2 || tabs[0].Caption != "Titel" || tabs[1].Caption != "" {
		t.Fatalf("%+v", tabs)
	}
}

func TestExtractManyTablesIsFast(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 2000; i++ {
		if i%2 == 0 {
			sb.WriteString("| A | B |\n|---|---|\n| 1 | 2 |\n\n")
		} else {
			sb.WriteString("| A | B | C |\n|---|---|---|\n| 1 | 2 | 3 |\n\n")
		}
	}
	start := time.Now()
	tabs := Extract(sb.String())
	if len(tabs) != 2000 {
		t.Fatalf("tables = %d", len(tabs))
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestSkipsTooWideTable(t *testing.T) {
	hdr := strings.Repeat("| h ", 300) + "|"
	sep := strings.Repeat("|---", 300) + "|"
	tabs, skipped := ExtractWithSkipped(hdr + "\n" + sep + "\n" + hdr)
	if len(tabs) != 0 || skipped != 1 {
		t.Fatalf("%d tables, skipped %d", len(tabs), skipped)
	}
}

func TestSkipsOverCellBudget(t *testing.T) {
	// 200 columns x 5,000 rows = 1,000,000 cells per table: two fit, the third does not.
	hdr := strings.Repeat("| h ", 200) + "|"
	sep := strings.Repeat("|---", 200) + "|"
	row := strings.Repeat("| x ", 200) + "|"
	var sb strings.Builder
	for k := 0; k < 3; k++ {
		fmt.Fprintf(&sb, "T%d\n\n%s\n%s\n", k, hdr, sep)
		for r := 0; r < 4999; r++ {
			sb.WriteString(row + "\n")
		}
		sb.WriteString("\nText\n\n")
	}
	tabs, skipped := ExtractWithSkipped(sb.String())
	if len(tabs) != 2 || skipped != 1 {
		t.Fatalf("%d tables, skipped %d", len(tabs), skipped)
	}
}

func TestIndexWithSkipped(t *testing.T) {
	if b := IndexWithSkipped("x.pdf", nil, 1); !strings.Contains(string(b), `"skipped":1`) {
		t.Fatalf("%s", b)
	}
	if b := Index("x.pdf", nil); strings.Contains(string(b), "skipped") {
		t.Fatalf("%s", b)
	}
}

func TestExtractMergesHeaderlessContinuation(t *testing.T) {
	md := "| A | B |\n|---|---|\n| 1 | 2 |\n| 3 | 4 |\n\n| 5 | 6 |\n|---|---|\n| 7 | 8 |"
	tabs := Extract(md)
	if len(tabs) != 1 || len(tabs[0].Rows) != 4 || !reflect.DeepEqual(tabs[0].Rows[2], []string{"5", "6"}) ||
		!reflect.DeepEqual(tabs[0].Rows[3], []string{"7", "8"}) {
		t.Fatalf("%+v", tabs)
	}
}

func TestExtractDifferentWidthStaysSeparate(t *testing.T) {
	md := "| A | B |\n|---|---|\n| 1 | 2 |\n\n| 5 | 6 | 7 |\n|---|---|---|\n| 7 | 8 | 9 |"
	if got := Extract(md); len(got) != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestRowsFitHeaderWidth(t *testing.T) {
	tabs := Extract("| A | B |\n|---|---|\n| 1 |\n| 1 | 2 | 3 |")
	want := [][]string{{"1", ""}, {"1", "2"}}
	if len(tabs) != 1 || !reflect.DeepEqual(tabs[0].Rows, want) {
		t.Fatalf("%+v", tabs)
	}
}

func TestLongDataRowIsBounded(t *testing.T) {
	md := "| a | b |\n|---|---|\n|" + strings.Repeat("|", 1_000_000)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	tabs := Extract(md)
	runtime.ReadMemStats(&after)
	if len(tabs) != 1 || len(tabs[0].Rows) != 1 || len(tabs[0].Rows[0]) != 2 {
		t.Fatalf("%+v", tabs)
	}
	// the line itself is 1 MB; 1,000,000 cells would cost 16 MB+ of headers alone
	if d := after.TotalAlloc - before.TotalAlloc; d > 8<<20 {
		t.Fatalf("allocated %d bytes", d)
	}
}

func TestCountCellsAgreesWithSplitRow(t *testing.T) {
	for _, l := range []string{
		"| a | b |", "a | b", "| a \\| b | c |", "| a | b \\|", "|  |  |", "||", "| a |", "|", "",
	} {
		if got, want := countCells(l), len(splitRow(l, math.MaxInt)); got != want {
			t.Errorf("%q: countCells %d, splitRow %d", l, got, want)
		}
	}
}

func mdTable(rows ...string) string {
	var b strings.Builder
	for i, r := range rows {
		b.WriteString("| " + strings.ReplaceAll(r, "|", " | ") + " |\n")
		if i == 0 {
			b.WriteString("|" + strings.Repeat("---|", strings.Count(r, "|")+1) + "\n")
		}
	}
	return b.String()
}

// Two tables of one width with nothing but a blank line between them are one
// only if the second has no header of its own.
func TestExtractMergesOnlyContinuations(t *testing.T) {
	first := []string{"Datum|Text|Betrag", "01.01.2025|Miete|700,00", "02.01.2025|Strom|80,50"}
	for name, tc := range map[string]struct {
		first, second []string
		rows          int // of the merged table; 0 = two tables
	}{
		"own header":                 {[]string{"Datum|Soll", "01.01.2025|700,00"}, []string{"Konto|Haben", "02.01.2025|80,50"}, 0},
		"own header, one row":        {first, []string{"Konto|Inhaber|Haben", "4711|Muster|90,00"}, 0},
		"repeated header":            {first, []string{first[0], "03.01.2025|Porto|9,00"}, 3},
		"bookings":                   {first, []string{"03.01.2025|Porto|9,00", "04.01.2025|Wasser|10,00"}, 4},
		"no date in the booking":     {first, []string{"|Porto|-9,00 €", "04.01.2025|Wasser|10,00"}, 4},
		"blank header":               {first, []string{"||", "03.01.2025|Porto|9,00"}, 3},
		"first page without rows":    {first[:1], []string{"03.01.2025|Porto|9,00"}, 1},
		"header without rows":        {first[:1], []string{"Konto|Inhaber|Haben", "4711|Muster|90,00"}, 0},
		"header with a year":         {[]string{"Posten|Anzahl", "A|3", "B|4"}, []string{"Posten|2025", "C|5"}, 0},
		"header with a closing date": {[]string{"Aktiva|31.12.2024", "Kasse|700,00"}, []string{"Passiva|31.12.2024", "Kredit|80,50"}, 0},
		"header with a date":         {first, []string{"31.01.2025|Konto|Saldo", "4711|Muster|90,00"}, 0},
		"years":                      {[]string{"Jahr|Anzahl", "2023|3", "2024|4"}, []string{"2025|5", "2026|6"}, 4},
		"amount like a year":         {[]string{"Datum|Anzahl", "01.01.2025|3"}, []string{"02.01.2025|2025"}, 2},
		"headers with numbers":       {[]string{"Monat|1|2", "Miete|10|20"}, []string{"Quartal|1|2", "Strom|30|40"}, 0},
		"header with a unit":         {[]string{"Item|Due|Amount", "Rent|01.02.2025|10,00"}, []string{"Aktiva|31.12.2024|EUR", "Cash|note|700,00"}, 0},
		"header of date and unit":    {[]string{"Date|Amount", "01.02.2025|10,00"}, []string{"31.12.2024|EUR", "01.03.2025|700,00"}, 0},
		"dash with a unit":           {[]string{"Date|Amount|Fee", "01.02.2025|10,00|1,00"}, []string{"02.02.2025|20,00|- €", "03.02.2025|30,00|2,00"}, 3},
		"currency column":            {[]string{"Date|Amount|Cur", "01.02.2025|10,00|EUR"}, []string{"02.02.2025|20,00|EUR", "03.02.2025|30,00|EUR"}, 3},
		"text only":                  {[]string{"Stufe|Regel", "A|frei"}, []string{"Rolle|Person", "B|Muster"}, 0},
	} {
		got := Extract(mdTable(tc.first...) + "\n" + mdTable(tc.second...))
		switch {
		case tc.rows == 0 && len(got) != 2:
			t.Errorf("%s: merged: %+v", name, got)
		case tc.rows > 0 && (len(got) != 1 || len(got[0].Rows) != tc.rows):
			t.Errorf("%s: want one table of %d rows: %+v", name, tc.rows, got)
		}
	}
}

// Every booking is a row, or its header is marked, or its line is counted.
func TestNoBookingIsLostInAHeader(t *testing.T) {
	for name, tc := range map[string]struct {
		first, second []string
		tables        int
		rows          int // in all tables
		marked        int // headers that may be a row
		outside       int
	}{
		"dash in a number column": {
			[]string{"Datum|Text|Soll|Haben", "01.02.2025|Rent|10,00|2,00", "02.02.2025|Power|20,00|3,00"},
			[]string{"03.02.2025|Fee|-|5,00", "04.02.2025|Post|40,00|6,00"}, 1, 4, 0, 0},
		"dash, no date": {
			[]string{"Text|Soll|Haben", "Rent|10,00|2,00", "Power|20,00|3,00"},
			[]string{"Fee|-|5,00", "Post|40,00|6,00"}, 1, 4, 0, 1}, // a row, but a line with one number is always counted
		"date in a text, no amount": {
			[]string{"Text|Betrag", "Rent 01.02.2025|10,00"},
			[]string{"Fee 03.02.2025|offen", "Post 04.02.2025|40,00"}, 2, 2, 1, 0},
		"no plain date or number": {
			[]string{"Datum|Text|Betrag", "1 Feb|Rent|10,00 S", "2 Feb|Power|20,00 S"},
			[]string{"3 Feb|Fee|30,00 S", "4 Feb|Post|40,00 S"}, 1, 4, 0, 0},
		"no header at all": {
			[]string{"01.02.2025|Rent|10,00", "02.02.2025|Power|20,00"},
			[]string{"03.02.2025|Fee|30,00", "04.02.2025|Post|40,00"}, 1, 4, 0, 0},
		"letters in a reference": {
			[]string{"Datum|Beleg|Betrag", "01.02.2025|1001|10,00", "02.02.2025|1002|20,00"},
			[]string{"03.02.2025|A1003|30,00", "04.02.2025|A1004|40,00"}, 1, 4, 0, 0},
		// Unclear: marked and, with the printed lines, counted.
		"unknown unit": {
			[]string{"Datum|Text|Betrag", "1 Feb|Rent|10,00 xy", "2 Feb|Power|20,00 xy"},
			[]string{"3 Feb|Fee|30,00 xy", "4 Feb|Post|40,00 xy"}, 2, 3, 1, 1},
		"another table without a header": {
			[]string{"Konto|Inhaber|Bank", "Giro|Muster|Muster AG"},
			[]string{"03.02.2025|Fee|30,00", "04.02.2025|Post|40,00"}, 2, 3, 0, 0},
		"a second table": {
			[]string{"Datum|Text|Betrag", "01.02.2025|Rent|10,00"},
			[]string{"Konto|Inhaber|Saldo", "4711|Muster|40,00"}, 2, 2, 0, 0},
	} {
		tabs := Extract(mdTable(tc.first...) + "\n" + mdTable(tc.second...))
		var text strings.Builder
		rows := 0
		for _, r := range append(tc.first[:len(tc.first):len(tc.first)], tc.second...) {
			for _, c := range strings.Split(r, "|") {
				fmt.Fprintf(&text, "%-18s", c)
			}
			text.WriteString("\n")
		}
		for _, tb := range tabs {
			rows += len(tb.Rows)
		}
		_, outside := ExtractTextLines(text.String(), tabs)
		marked := strings.Count(string(Index("d", tabs)), `"header_may_be_row":true`)
		if len(tabs) != tc.tables || rows != tc.rows || marked != tc.marked || outside != tc.outside {
			t.Errorf("%s: %d tables, %d rows, %d marked, %d outside, want %d, %d, %d, %d: %+v", name, len(tabs), rows, marked, outside, tc.tables, tc.rows, tc.marked, tc.outside, tabs)
		}
	}
}

func TestHeaderlessTableGetsColumnNames(t *testing.T) {
	tabs := Extract(mdTable("01.02.2025|Rent|10,00", "02.02.2025|Power|20,00"))
	if len(tabs) != 1 || !reflect.DeepEqual(tabs[0].Header, []string{"column_1", "column_2", "column_3"}) || len(tabs[0].Rows) != 2 || tabs[0].Rows[0][1] != "Rent" {
		t.Errorf("%+v", tabs)
	}
}
