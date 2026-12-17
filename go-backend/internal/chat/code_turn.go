package chat

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/doctables"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/userfiles"
)

// WithCodeExecutor wires the sandbox executor. codeTurnFor does not need it;
// it is kept for the paths that check whether code_exec is offered.
func WithCodeExecutor(e *codeexec.Executor) HandlerOption {
	return func(h *Handler) { h.codeExec = e }
}

// layoutTextProvider gives an attached PDF's text with its printed lines
// (*LibraryTextSource). Optional: h.libraryText is asked for it, and without
// it no .txt is mounted.
type layoutTextProvider interface {
	LayoutText(ctx context.Context, uf *userfiles.UserFile) (string, error)
}

// layoutTextTimeout bounds the layout texts of one turn, all documents
// together: the answer waits for them.
const layoutTextTimeout = 30 * time.Second

// maxTextTables bounds the CSVs read from text lines in one turn: a document
// with many small ledgers must not use up the files a run can have.
const maxTextTables = 20

// layoutText returns uf's line-true text, "" when there is none. uf is a row
// the caller loaded for the turn's user.
func (h *Handler) layoutText(ctx context.Context, uf *userfiles.UserFile) string {
	p, ok := h.libraryText.(layoutTextProvider)
	if !ok {
		return ""
	}
	text, err := p.LayoutText(ctx, uf)
	if err != nil {
		logctx.From(ctx).Debug("code_turn.layout_text_skipped", "user_file_id", uf.ID, "error", err)
		return ""
	}
	return text
}

// codeTurnFor builds the sandbox turn of a chat turn: every attached document of
// the conversation (newest first) plus, per document, <name>.md, for a PDF with
// a text layer <name>.txt (its printed lines), its table CSVs and
// <name>__tables.json as derived inputs. Returns the turn, the manifest text for
// the instruction and the .txt texts, which the number check reads, too. The
// .md and its tables come from the text the chat already parsed; only the .txt
// is made here, from the original, once per turn. Nothing is stored.
//
// Derived names start with the document's id ("A1_<name>"), so two documents of
// one name never collide; the manifest and the indexes list only files a run gets within its limits.
func (h *Handler) codeTurnFor(ctx context.Context, userID string, td *turnDocuments) (turn *codeexec.Turn, manifest string, layouts []string, err error) {
	if td == nil || len(td.all) == 0 {
		return codeexec.NewTurn(userID, nil), "", nil, nil
	}
	docs := slices.Clone(td.all)
	slices.Reverse(docs) // newest first

	var files []userfiles.UserFile
	type docPlan struct {
		origID   string // "" if the original could not be loaded
		origSize int64
		base     string
		layout   string
		tables   []doctables.Table
		skipped  int // tables of the .md without a CSV
		outside  int // see doctables.ExtractTextLines
		// derived indexes; txt is -1 without a layout text, csvs are as tables
		md, txt, index int
		csvs           []int
	}
	plans := make([]docPlan, len(docs))
	textTables := 0
	layoutCtx, cancel := context.WithTimeout(ctx, layoutTextTimeout)
	defer cancel()
	for i, d := range docs {
		p := &plans[i]
		if h.libraryFiles != nil && d.UserFileID != "" {
			uf, err := h.libraryFiles.Get(ctx, userID, d.UserFileID)
			if err != nil || uf == nil {
				logctx.From(ctx).Debug("code_turn.original_skipped", "user_file_id", d.UserFileID, "error", err)
			} else {
				files = append(files, *uf)
				p.origID, p.origSize = uf.ID, uf.Size
				p.layout = h.layoutText(layoutCtx, uf)
			}
		}
		p.base = d.DocID + "_" + codeexec.SafeName(d.Name)
		p.tables, p.skipped = doctables.ExtractWithSkipped(d.Text)
		if p.layout == "" {
			continue
		}
		layouts = append(layouts, p.layout)
		var lines []doctables.Table
		lines, p.outside = doctables.ExtractTextLines(p.layout, p.tables)
		for _, t := range lines {
			if textTables == maxTextTables {
				p.outside += len(t.Rows) // a row is a line
				continue
			}
			textTables++
			p.tables = append(p.tables, t)
		}
	}

	// The texts and the index of every document come before any CSV: what does
	// not fit into a run is left out from the end.
	var derived []codeexec.DerivedFile
	build := func() *codeexec.Turn {
		derived = nil
		add := func(name string, data []byte) int {
			derived = append(derived, codeexec.DerivedFile{Name: name, Data: data})
			return len(derived) - 1
		}
		for i, d := range docs {
			p := &plans[i]
			p.md, p.txt = add(p.base+".md", []byte(d.Text)), -1
			if p.layout != "" {
				p.txt = add(p.base+".txt", []byte(p.layout))
			}
			p.index = add(doctables.IndexName(p.base), doctables.IndexWithNotes(p.base, p.tables,
				doctables.IndexNotes{Skipped: p.skipped, AmountLinesOutside: p.outside}))
		}
		for i := range plans {
			p := &plans[i]
			p.csvs = nil
			for _, t := range p.tables {
				p.csvs = append(p.csvs, add(doctables.FileName(p.base, t.N), t.CSV()))
			}
		}
		t := codeexec.NewTurn(userID, files)
		t.AddDerived(derived...)
		return t
	}
	mounted := map[int]bool{}
	// The index lists the CSVs that fit, under the names they are mounted with.
	// Both depend on the other files, the index included, so it is made again
	// until nothing changes; a table that is out stays out.
	for changed := true; changed; {
		changed = false
		turn = build()
		clear(mounted)
		names := map[int]string{}
		for _, m := range turn.Mounts() {
			if m.DerivedIndex >= 0 {
				names[m.DerivedIndex] = m.Name
				mounted[m.DerivedIndex] = m.Fits
			}
		}
		for i := range plans {
			p := &plans[i]
			var kept []doctables.Table
			for k, t := range p.tables {
				name := names[p.csvs[k]]
				switch {
				case mounted[p.csvs[k]]:
					changed = changed || name != cmp.Or(t.File, doctables.FileName(p.base, t.N))
					t.File = name
					kept = append(kept, t)
					continue
				case t.Source == "":
					p.skipped++
				default:
					p.outside += len(t.Rows)
				}
				changed = true
			}
			p.tables = kept
		}
	}

	origName := map[string]string{}
	derivedName := map[int]string{}
	for _, m := range turn.Mounts() {
		switch {
		case !m.Fits:
		case m.DerivedIndex >= 0:
			derivedName[m.DerivedIndex] = m.Name
		default:
			origName[m.UserFileID] = m.Name
		}
	}
	var out strings.Builder
	line := func(name string, size int64) {
		fmt.Fprintf(&out, "/work/in/%s (%d bytes)\n", name, size)
	}
	dline := func(i int) {
		if mounted[i] {
			line(derivedName[i], int64(len(derived[i].Data)))
		}
	}
	for _, p := range plans {
		if n, ok := origName[p.origID]; ok && p.origID != "" {
			line(n, p.origSize)
		}
		dline(p.md)
		if p.txt >= 0 {
			dline(p.txt)
		}
		for _, i := range p.csvs {
			dline(i)
		}
		if mounted[p.index] {
			dline(p.index)
			fmt.Fprintf(&out, "tables: %d (see /work/in/%s)\n", len(p.tables), derivedName[p.index])
		}
		for k, t := range p.tables {
			if t.HeaderMayBeRow {
				fmt.Fprintf(&out, "%s: the header may be a row of data (header_may_be_row in the index)\n", derivedName[p.csvs[k]])
			}
			if t.Source == "" {
				continue
			}
			fmt.Fprintf(&out, "%s: %d rows read from text lines, %d lines left out", derivedName[p.csvs[k]], len(t.Rows), t.LeftOut)
			if n := len(t.CheckRows); n > 0 {
				fmt.Fprintf(&out, ", %d rows may be totals (check_rows in the index)", n)
			}
			if len(t.SignColumns) > 0 {
				out.WriteString(", signs of the amounts in a column of their own (columns_with_amount_signs in the index)")
			}
			out.WriteString("\n")
		}
		if p.outside > 0 && mounted[p.txt] {
			fmt.Fprintf(&out, "%s: %d lines with an amount are in no CSV\n", derivedName[p.txt], p.outside)
		}
	}
	return turn, out.String(), layouts, nil
}
