package doctables

import (
	"encoding/csv"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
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
	md := "| A | B |\n|---|---|\n| 1 | 2 |\n\n| C | D |\n|---|---|\n| 3 | 4 |"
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
