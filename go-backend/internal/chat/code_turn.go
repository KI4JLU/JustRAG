package chat

import (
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
// one name never collide; the manifest lists the names the turn really mounts.
func (h *Handler) codeTurnFor(ctx context.Context, userID string, td *turnDocuments) (turn *codeexec.Turn, manifest string, layouts []string, err error) {
	if td == nil || len(td.all) == 0 {
		return codeexec.NewTurn(userID, nil), "", nil, nil
	}
	docs := slices.Clone(td.all)
	slices.Reverse(docs) // newest first

	var files []userfiles.UserFile
	var derived []codeexec.DerivedFile
	type docPlan struct {
		origID    string // "" if the original could not be loaded
		origSize  int64
		md, index int // derived indexes
		txt       int // derived index, -1 without a layout text
		tables    []doctables.Table
		csvs      []int // derived indexes, as tables
		outside   int   // see doctables.ExtractTextLines
	}
	plans := make([]docPlan, len(docs))
	addDerived := func(name string, data []byte) int {
		derived = append(derived, codeexec.DerivedFile{Name: name, Data: data})
		return len(derived) - 1
	}
	layoutCtx, cancel := context.WithTimeout(ctx, layoutTextTimeout)
	defer cancel()
	for i, d := range docs {
		p := &plans[i]
		layout := ""
		if h.libraryFiles != nil && d.UserFileID != "" {
			uf, err := h.libraryFiles.Get(ctx, userID, d.UserFileID)
			if err != nil || uf == nil {
				logctx.From(ctx).Debug("code_turn.original_skipped", "user_file_id", d.UserFileID, "error", err)
			} else {
				files = append(files, *uf)
				p.origID, p.origSize = uf.ID, uf.Size
				layout = h.layoutText(layoutCtx, uf)
			}
		}
		base := d.DocID + "_" + codeexec.SafeName(d.Name)
		p.md = addDerived(base+".md", []byte(d.Text))
		tables, skipped := doctables.ExtractWithSkipped(d.Text)
		p.txt = -1
		if layout != "" {
			p.txt = addDerived(base+".txt", []byte(layout))
			layouts = append(layouts, layout)
			var lines []doctables.Table
			lines, p.outside = doctables.ExtractTextLines(layout, tables)
			tables = append(tables, lines...)
		}
		for _, t := range tables {
			p.csvs = append(p.csvs, addDerived(doctables.FileName(base, t.N), t.CSV()))
		}
		p.tables = tables
		p.index = addDerived(doctables.IndexName(base), doctables.IndexWithNotes(base, tables,
			doctables.IndexNotes{Skipped: skipped, AmountLinesOutside: p.outside}))
	}

	turn = codeexec.NewTurn(userID, files)
	turn.AddDerived(derived...)

	origName := map[string]string{}
	derivedName := map[int]string{}
	for _, m := range turn.Mounts() {
		if m.DerivedIndex >= 0 {
			derivedName[m.DerivedIndex] = m.Name
		} else {
			origName[m.UserFileID] = m.Name
		}
	}
	var out strings.Builder
	line := func(name string, size int64) {
		fmt.Fprintf(&out, "/work/in/%s (%d bytes)\n", name, size)
	}
	dline := func(i int) { line(derivedName[i], int64(len(derived[i].Data))) }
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
		dline(p.index)
		fmt.Fprintf(&out, "tables: %d (see /work/in/%s)\n", len(p.tables), derivedName[p.index])
		for k, t := range p.tables {
			if t.Source == "" {
				continue
			}
			fmt.Fprintf(&out, "%s: %d rows read from text lines, %d lines left out", derivedName[p.csvs[k]], len(t.Rows), t.LeftOut)
			if n := len(t.CheckRows); n > 0 {
				fmt.Fprintf(&out, ", %d rows may be totals (check_rows in the index)", n)
			}
			out.WriteString("\n")
		}
		if p.outside > 0 {
			fmt.Fprintf(&out, "%s: %d lines with an amount are in no CSV\n", derivedName[p.txt], p.outside)
		}
	}
	return turn, out.String(), layouts, nil
}
