package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/sandbox"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/userfiles"
)

const ledgerLayout = "Datum       Text                Betrag\n" +
	"01.01.2025  Messgerät        19.777,97\n" +
	"02.01.2025  Server           16.584,14\n" +
	"03.01.2025  Porto                 9,99\n"

// ledgerText is ledgerLayout as a layout parser joins it: one line.
const ledgerText = "01.01.2025 Messgerät 19.777,97 02.01.2025 Server 16.584,14 03.01.2025 Porto 9,99"

// layoutLibText is a library text source that also has layout texts.
type layoutLibText struct {
	fakeLibText
	layout string
	err    error
	asked  []string
}

func (f *layoutLibText) LayoutText(_ context.Context, uf *userfiles.UserFile) (string, error) {
	f.asked = append(f.asked, uf.OwnerUserID+"/"+uf.ID)
	return f.layout, f.err
}

func TestCodeTurnMountsLineTrueText(t *testing.T) {
	h := codeTurnHandler()
	h.libraryText = &layoutLibText{layout: ledgerLayout + "Summe                        36.372,10\n"}
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "inv.pdf", Text: ledgerText}}}
	turn, manifest, layouts, err := h.codeTurnFor(context.Background(), "u1", td)
	if err != nil {
		t.Fatal(err)
	}
	assertManifestIsMounts(t, turn.Mounts(), manifest)
	for _, want := range []string{
		"/work/in/A1_inv.pdf.txt (",
		"/work/in/A1_inv.pdf__table_01.csv (",
		"tables: 1 (see /work/in/A1_inv.pdf__tables.json)\n",
		"A1_inv.pdf__table_01.csv: 3 rows read from text lines, 1 lines left out\n",
		"A1_inv.pdf.txt: 1 lines with an amount are in no CSV\n",
	} {
		if !strings.Contains(manifest, want) {
			t.Errorf("manifest lacks %q:\n%s", want, manifest)
		}
	}
	if len(layouts) != 1 || !strings.HasPrefix(layouts[0], ledgerLayout) {
		t.Errorf("layouts = %q", layouts)
	}
	if td.all[0].Text != ledgerText {
		t.Error("the chat's own text changed")
	}
}

// Markdown tables come first; their rows are not written a second time.
// The manifest says where the signs are when the amounts do not have them.
func TestCodeTurnNamesSignColumn(t *testing.T) {
	files := codeTurnFiles{"f1": {ID: "f1", OwnerUserID: "u1", Name: "a.pdf", Size: 1}}
	for _, signs := range []bool{false, true} {
		layout := "01.01.2025  Miete     1.000,00  S\n02.01.2025  Strom        50,10  H\n03.01.2025  Porto         9,99  S\n"
		if !signs {
			layout = strings.NewReplacer("  S\n", "\n", "  H\n", "\n").Replace(layout)
		}
		h := &Handler{libraryFiles: files, libraryText: &layoutsByFile{layouts: map[string]string{"f1": layout}}}
		_, manifest, _, err := h.codeTurnFor(context.Background(), "u1", &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "a.pdf", Text: "x"}}})
		if err != nil || !strings.Contains(manifest, "3 rows read from text lines") || strings.Contains(manifest, "columns_with_amount_signs") != signs {
			t.Errorf("signs %v: %v\n%s", signs, err, manifest)
		}
	}
}

func TestCodeTurnNoSecondCSVOfSameRows(t *testing.T) {
	h := codeTurnHandler()
	h.libraryText = &layoutLibText{layout: ledgerLayout}
	md := "| Datum | Text | Betrag |\n|---|---|---|\n| 01.01.2025 | Messgerät | 19.777,97 |\n| 02.01.2025 | Server | 16.584,14 |\n| 03.01.2025 | Porto | 9,99 |\n"
	_, manifest, _, _ := h.codeTurnFor(context.Background(), "u1",
		&turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "inv.pdf", Text: md}}})
	if !strings.Contains(manifest, "tables: 1 (") || strings.Contains(manifest, "text lines") || strings.Contains(manifest, "in no CSV") {
		t.Errorf("manifest:\n%s", manifest)
	}
}

// Without a layout text everything is as it was, whatever the reason.
func TestCodeTurnWithoutLineTrueText(t *testing.T) {
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "inv.pdf", Text: twoTables}}}
	_, want, _, _ := codeTurnHandler().codeTurnFor(context.Background(), "u1", td)
	for name, src := range map[string]LibraryTextProvider{
		"scan":          &layoutLibText{},
		"failure":       &layoutLibText{layout: "half", err: errors.New("pdftotext not found")},
		"not supported": &fakeLibText{},
	} {
		h := codeTurnHandler()
		h.libraryText = src
		_, got, layouts, err := h.codeTurnFor(context.Background(), "u1", td)
		if err != nil || got != want || len(layouts) != 0 {
			t.Errorf("%s: err %v, layouts %q, manifest:\n%s", name, err, layouts, got)
		}
	}
}

// The original is read only for its owner.
func TestCodeTurnLineTrueTextNeedsOwner(t *testing.T) {
	src := &layoutLibText{layout: ledgerLayout}
	h := codeTurnHandler()
	h.libraryText = src
	td := &turnDocuments{all: []turnDocument{{DocID: "A1", UserFileID: "f1", Name: "inv.pdf", Text: "x"}}}
	_, manifest, layouts, err := h.codeTurnFor(context.Background(), "u2", td)
	if err != nil || len(src.asked) != 0 || len(layouts) != 0 || strings.Contains(manifest, ".txt") {
		t.Errorf("another user's file was read: asked %q, err %v\n%s", src.asked, err, manifest)
	}
	if _, _, _, err := h.codeTurnFor(context.Background(), "u1", td); err != nil || !slices.Equal(src.asked, []string{"u1/f1"}) {
		t.Errorf("asked %q, err %v", src.asked, err)
	}
}

func TestCutOffAmounts(t *testing.T) {
	for name, tc := range map[string]struct {
		answer        string
		sources, docs []string
		want          []string // "amount in the answer<amount in the document"
	}{
		"live failure":          {"9.777,97 € und 6.584,14 €", nil, []string{ledgerText}, []string{"9.777,97 €<19.777,97 €", "6.584,14 €<16.584,14 €"}},
		"whole amount":          {"19.777,97 €", nil, []string{ledgerText}, nil},
		"also a whole amount":   {"9.777,97 €", nil, []string{ledgerText, "9.777,97"}, nil},
		"in a rule":             {"Grenze 5.000,00 €", []string{"über 5.000,00 €"}, []string{"15.000,00"}, nil},
		"rules are no document": {"5.000,00 €", []string{"über 15.000,00 €"}, []string{"1,00"}, nil},
		"sign":                  {"-9.777,97 €", nil, []string{"19.777,97"}, []string{"-9.777,97 €<19.777,97 €"}},
		"sign in the document":  {"9.777,97", nil, []string{"-19.777,97"}, []string{"9.777,97<-19.777,97"}},
		"small":                 {"99,99 €", nil, []string{"199,99"}, nil},
		"at the limit":          {"100,00 €", nil, []string{"2.100,00"}, []string{"100,00 €<2.100,00 €"}},
		"no tail":               {"1.977,79 €", nil, []string{"19.777,97"}, nil},
		"first match, once":     {"777,97 und 777,97 €", nil, []string{"19.777,97 EUR", "2.777,97"}, []string{"777,97<19.777,97 EUR"}},
		"other format":          {"9.777,97 €", nil, []string{"19,777.97"}, []string{"9.777,97 €<19,777.97 €"}},
		// R24: the answer shows the full amount, too: it was read correctly.
		"full amount shown":    {"19.777,97 € liegt 9.777,97 € über 10.000 €", nil, []string{ledgerText}, nil},
		"one of several shown": {"2.777,97 €, also 777,97 €", nil, []string{"19.777,97", "2.777,97"}, nil},
		"another amount shown": {"16.584,14 € und 9.777,97 €", nil, []string{ledgerText}, []string{"9.777,97 €<19.777,97 €"}},
	} {
		var got []string
		for _, c := range cutOffAmounts(tc.answer, tc.sources, tc.docs) {
			got = append(got, c.Text+"<"+c.inDocument)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestCutOffNoteCopy(t *testing.T) {
	h := &Handler{}
	docs := []string{ledgerText}
	code := []string{"9777.97\n6584.14\n"}
	for _, tc := range []struct{ lang, answer, note, outcome string }{
		{"de", "9.777,97 €", "\n\n⚠ Bitte prüfen, der Betrag könnte abgeschnitten sein: 9.777,97 € (im Dokument: 19.777,97 €)", "cut_off"},
		{"en", "9.777,97 €", "\n\n⚠ Please check, the amount may be cut off: 9.777,97 € (in the document: 19.777,97 €)", "cut_off"},
		{"de", "9.777,97 € und 6.584,14 €", "\n\n⚠ Bitte prüfen, der Betrag könnte abgeschnitten sein: 9.777,97 € (im Dokument: 19.777,97 €); 6.584,14 € (im Dokument: 16.584,14 €)", "cut_off"},
		{"de", "777,97 € und 1.234,56 €", "\n\n⚠ Nicht per Code berechnet: 1.234,56 €\n\n⚠ Bitte prüfen, der Betrag könnte abgeschnitten sein: 777,97 € (im Dokument: 19.777,97 €)", "cut_off"},
		{"de", "1.234,56 €", "\n\n⚠ Nicht per Code berechnet: 1.234,56 €", "flagged"},
		{"de", "19.777,97 €", "", "pass"},
		{"de", "nichts", "", "no_amounts"},
	} {
		counter := observability.TopicAgentNumberCheckTotalForTest().WithLabelValues(tc.outcome)
		before := testutil.ToFloat64(counter)
		note, outcome := h.topicAgentNumberNote(context.Background(), "c1", tc.lang, tc.answer, code, nil, docs)
		if note != tc.note || outcome != tc.outcome {
			t.Errorf("%s %q: %q, %s", tc.lang, tc.answer, note, outcome)
		}
		if d := testutil.ToFloat64(counter) - before; d != 1 {
			t.Errorf("%q: metric %s went up by %v", tc.answer, tc.outcome, d)
		}
	}

	// A rule's amount is whole; it is no document whose amounts get cut.
	rules := []string{"Grenze 9.777,97 €, sonst 15.000,00 €"}
	if note, _ := h.topicAgentNumberNote(context.Background(), "c1", "de", "9.777,97 € und 5.000,00 €", []string{"5000"}, rules, docs); note != "" {
		t.Errorf("rules: note = %q", note)
	}

	// Code that prints the raw lines does not switch the check off; an answer
	// that shows the full amount does, and then needs code for the difference.
	raw := []string{ledgerText + "\n9777.97"}
	if note, _ := h.topicAgentNumberNote(context.Background(), "c1", "de", "9.777,97 €", raw, nil, docs); !strings.Contains(note, "abgeschnitten") {
		t.Errorf("raw lines printed: note = %q", note)
	}
	over := "19.777,97 € liegt 9.777,97 € darüber"
	if note, outcome := h.topicAgentNumberNote(context.Background(), "c1", "de", over, code, nil, docs); note != "" || outcome != "pass" {
		t.Errorf("both shown: %q, %s", note, outcome)
	}
	if note, _ := h.topicAgentNumberNote(context.Background(), "c1", "de", over, nil, nil, docs); note != "\n\n⚠ Nicht per Code berechnet: 9.777,97 €" {
		t.Errorf("both shown, not computed: %q", note)
	}

	// Five at most; what is not named there keeps its place in the other note.
	var answer, doc strings.Builder
	for _, d := range []string{"1", "2", "3", "4", "5", "6"} {
		answer.WriteString(d + "00,00 €, ")
		doc.WriteString("7." + d + "00,00 ")
	}
	note, _ := h.topicAgentNumberNote(context.Background(), "c1", "de", answer.String(), nil, nil, []string{doc.String()})
	if strings.Count(note, "im Dokument") != 5 || !strings.HasPrefix(note, "\n\n⚠ Nicht per Code berechnet: 600,00 €\n\n") {
		t.Errorf("note = %q", note)
	}
}

// The live failure through the whole turn: code printed the cut amounts. The
// full one stands only in the line-true text.
func TestTopicAgentWarnsAboutCutOffAmount(t *testing.T) {
	files, chunks := smallTopic()
	answer := "Über der Grenze: 9.777,97 €."
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{topicToolTurn("call-1", "code_exec", `{"code":"print(1)"}`), agentTextTurn(answer)}}
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true,
		reg: codeReportRegistry("ok", "9777.97\n"), executor: codeexec.NewExecutor(nil, nil, nil, nil),
		settings: map[string]*string{"chat_code_exec_enabled": strPtr("true")}})
	src := &layoutLibText{layout: ledgerLayout}
	tw.h.libraryFiles = codeTurnFiles{"uf-A1": {ID: "uf-A1", OwnerUserID: "user1", Name: "auszug.pdf"}}
	tw.h.libraryText = src
	tw.sendWithDocs(t, testTurnDocs(100_000, 200_000, doc("A1", "auszug.pdf", "Auszug", 10)), "Welche Beträge?")

	want := answer + "\n\n⚠ Bitte prüfen, der Betrag könnte abgeschnitten sein: 9.777,97 € (im Dokument: 19.777,97 €)"
	if got := storedAnswer(t, tw.h.store).Content; got != want {
		t.Errorf("stored answer = %q", got)
	}
	if len(src.asked) != 1 {
		t.Errorf("layout text made %d times in one turn", len(src.asked))
	}
	// The model does not get the line-true text itself, only the file.
	first := requestJSON(firstAgentRequest(t, fc))
	if strings.Contains(first, "19.777,97") || !strings.Contains(first, "/work/in/A1_auszug.pdf.txt") {
		t.Errorf("first request:\n%s", first)
	}
}

// Without code_exec nothing can read the .txt, so it is not made.
func TestTopicAgentNoLineTrueTextWithoutSandbox(t *testing.T) {
	files, chunks := smallTopic()
	tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, seeCitation: true})
	src := &layoutLibText{layout: ledgerLayout}
	tw.h.libraryFiles = codeTurnFiles{"uf-A1": {ID: "uf-A1", OwnerUserID: "user1", Name: "auszug.pdf"}}
	tw.h.libraryText = src
	tw.sendWithDocs(t, testTurnDocs(100_000, 200_000, doc("A1", "auszug.pdf", "Auszug", 10)), "Welche Beträge?")
	if len(src.asked) != 0 {
		t.Errorf("asked %q", src.asked)
	}
}

func calculatorRegistry(result string) *mcp.Registry {
	reg := mcp.NewRegistry()
	reg.RegisterBuiltin(mcp.Tool{Name: "calculator", Description: "calc", InputSchema: json.RawMessage(`{"type":"object","properties":{"expression":{"type":"string"}}}`), Origin: "builtin",
		Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) {
			if result == "" {
				return mcp.ToolResult{}, errors.New("no number")
			}
			return mcp.ToolResult{Text: result, Meta: map[string]any{"expression": "74469.57/8", "result": result}}, nil
		})})
	return reg
}

// Live: "Teile diese Summe durch 8" gave 9.308,70 € from the calculator's
// 9308.69625 and was flagged. The result counts, the expression does not.
func TestTopicAgentCalculatorResultIsEvidence(t *testing.T) {
	for name, tc := range map[string]struct{ result, answer, flagged string }{
		"result":     {"9308.69625", "Ein Achtel sind 9.308,70 €.", ""},
		"expression": {"9308.69625", "Die Summe war 74.469,57 €.", "74.469,57 €"},
		"failed":     {"", "Ein Achtel sind 9.308,70 €.", "9.308,70 €"},
	} {
		t.Run(name, func(t *testing.T) {
			files, chunks := smallTopic()
			fc := &agentFakeClient{turns: [][]ai.StreamChunk{topicToolTurn("call-1", "calculator", `{"expression":"74469.57/8"}`), agentTextTurn(tc.answer)}}
			tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, agent: fc, seeCitation: true, reg: calculatorRegistry(tc.result)})
			tw.send(t, sendMessageRequest{Message: "Teile diese Summe durch 8"})
			ans := storedAnswer(t, tw.h.store)
			want := tc.answer
			if tc.flagged != "" {
				want += "\n\n⚠ Nicht per Code berechnet: " + tc.flagged
			}
			if ans.Content != want {
				t.Errorf("stored answer = %q, want %q", ans.Content, want)
			}
			// Stored for the follow-ups (LoadChatCodeOutputs).
			var outputs []string
			for _, e := range ans.Trajectory {
				if e.Output != "" {
					outputs = append(outputs, e.Reason+"="+e.Output)
					if redactTrajectory(e, nil).Output != "" {
						t.Error("output not redacted for a reader without citations")
					}
				}
			}
			if tc.result == "" && outputs != nil || tc.result != "" && !slices.Equal(outputs, []string{"calculator=" + tc.result}) {
				t.Errorf("stored outputs = %q", outputs)
			}
		})
	}
}

// sandboxFiles runs the turn through the real executor and returns the files
// the sandbox got, by name.
func sandboxFiles(t *testing.T, turn *codeexec.Turn, files codeTurnFiles) map[string]string {
	t.Helper()
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mr, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			return
		}
		meta, err := mr.NextPart()
		if err != nil {
			t.Error(err)
			return
		}
		var m sandbox.RunMeta
		if err := json.NewDecoder(meta).Decode(&m); err != nil {
			t.Error(err)
			return
		}
		for _, f := range m.Files {
			p, err := mr.NextPart()
			if err != nil {
				t.Error(err)
				return
			}
			raw, _ := io.ReadAll(p)
			got[f.Name] = string(raw)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	stor, err := storage.New(storage.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := stor.StoreFile(context.Background(), f.StoragePath, []byte("x"), "application/pdf"); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = codeexec.NewExecutor(codeexec.NewClient(srv.URL, "token"), files, stor, nil).Run(codeexec.WithTurn(context.Background(), turn), "print(1)")
	return got
}

// layoutsByFile has a layout text per file id.
type layoutsByFile struct {
	fakeLibText
	layouts map[string]string
}

func (f *layoutsByFile) LayoutText(_ context.Context, uf *userfiles.UserFile) (string, error) {
	return f.layouts[uf.ID], nil
}

// The manifest and the index name only files the sandbox gets, and no
// document loses its text or its index to another one's tables.
func TestCodeTurnManifestWithinSandboxLimits(t *testing.T) {
	var sections, tables strings.Builder
	for i := range 120 {
		fmt.Fprintf(&sections, "Abschnitt %c%c\n%s\n", 'A'+i/26, 'A'+i%26, ledgerLayout)
		fmt.Fprintf(&tables, "Tabelle %d\n\n| Pos | Betrag |\n|---|---|\n| A | %d,00 |\n\n", i, i)
	}
	huge := strings.Repeat("Zeile ohne Zahl\n", 2_000_000) // 32 MB
	files := codeTurnFiles{
		"f1": {ID: "f1", OwnerUserID: "u1", Name: "alt.pdf", StoragePath: "p/alt"},
		"f2": {ID: "f2", OwnerUserID: "u1", Name: "neu.pdf", Size: 1, StoragePath: "p/neu"},
	}
	for name, tc := range map[string]struct {
		oldText, newText string
		layouts          map[string]string
		textTables       int // CSVs from text lines
		outside          int // amount lines of both documents in no CSV
		lost             []string
		oldSize          int64
	}{
		"many ledgers":         {"alt", "neu", map[string]string{"f1": ledgerLayout, "f2": sections.String()}, 20, 100*3 + 3, nil, 1},
		"many ledgers, old":    {"alt", "neu", map[string]string{"f1": sections.String(), "f2": ledgerLayout}, 20, 101 * 3, nil, 1},
		"many markdown tables": {"alt", tables.String(), map[string]string{"f1": ledgerLayout}, 0, 3, nil, 1},
		"over 50 MiB":          {huge, huge, map[string]string{"f1": ledgerLayout}, 1, 0, []string{"A1_alt.pdf.md"}, 1},
		"original over 50 MiB": {"alt", "neu", map[string]string{"f1": ledgerLayout}, 1, 0, []string{"alt.pdf"}, 60 << 20},
	} {
		t.Run(name, func(t *testing.T) {
			old := files["f1"]
			old.Size = tc.oldSize
			files["f1"] = old
			h := &Handler{libraryFiles: files, libraryText: &layoutsByFile{layouts: tc.layouts}}
			turn, manifest, _, err := h.codeTurnFor(context.Background(), "u1", &turnDocuments{all: []turnDocument{
				{DocID: "A1", UserFileID: "f1", Name: "alt.pdf", Text: tc.oldText},
				{DocID: "A2", UserFileID: "f2", Name: "neu.pdf", Text: tc.newText},
			}})
			if err != nil {
				t.Fatal(err)
			}
			got := sandboxFiles(t, turn, files)
			named := map[string]bool{}
			for _, l := range strings.Split(manifest, "\n") {
				for _, m := range regexp.MustCompile(`/work/in/(\S*)|^(A\d_\S+):`).FindAllStringSubmatch(l, -1) {
					n := strings.TrimRight(m[1]+m[2], ")")
					named[n] = true
					if _, ok := got[n]; !ok {
						t.Errorf("the manifest names %q, which the sandbox does not get", n)
					}
				}
			}
			for n := range got {
				if !named[n] {
					t.Errorf("%q is in the sandbox but not in the manifest", n)
				}
			}
			for _, n := range []string{"A1_alt.pdf.md", "A1_alt.pdf__tables.json", "A2_neu.pdf.md", "A2_neu.pdf__tables.json", "A1_alt.pdf.txt", "alt.pdf", "neu.pdf"} {
				if _, ok := got[n]; ok == slices.Contains(tc.lost, n) {
					t.Errorf("%q in the sandbox: %v", n, ok)
				}
			}
			text, outside := 0, 0
			for _, n := range []string{"A1_alt.pdf", "A2_neu.pdf"} {
				var idx struct {
					Tables  []struct{ File, Source string }
					Outside int `json:"amount_lines_in_no_table"`
				}
				if err := json.Unmarshal([]byte(got[n+"__tables.json"]), &idx); err != nil {
					t.Fatal(err)
				}
				outside += idx.Outside
				for _, e := range idx.Tables {
					if _, ok := got[e.File]; !ok {
						t.Errorf("the index names %q, which the sandbox does not get", e.File)
					}
					if e.Source != "" {
						text++
					}
				}
			}
			if text != tc.textTables || outside != tc.outside {
				t.Errorf("%d text tables want %d, outside %d want %d", text, tc.textTables, outside, tc.outside)
			}
		})
	}
}
