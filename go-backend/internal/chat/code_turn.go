package chat

import (
	"context"
	"fmt"
	"slices"
	"strings"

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

// codeTurnFor builds the sandbox turn of a chat turn: every attached document of
// the conversation (newest first) plus, per document, <name>.md, its table CSVs
// and <name>__tables.json as derived inputs. Returns the turn and the manifest
// text for the instruction. The derived files come from the text the chat
// already parsed; nothing is parsed again and nothing is stored.
//
// Derived names start with the document's id ("A1_<name>"), so two documents of
// one name never collide; the manifest lists the names the turn really mounts.
func (h *Handler) codeTurnFor(ctx context.Context, userID string, td *turnDocuments) (*codeexec.Turn, string, error) {
	if td == nil || len(td.all) == 0 {
		return codeexec.NewTurn(userID, nil), "", nil
	}
	docs := slices.Clone(td.all)
	slices.Reverse(docs) // newest first

	var files []userfiles.UserFile
	var derived []codeexec.DerivedFile
	type docPlan struct {
		origID    string // "" if the original could not be loaded
		origSize  int64
		md, index int // derived indexes
		tables    []int
		nTables   int
	}
	plans := make([]docPlan, len(docs))
	addDerived := func(name string, data []byte) int {
		derived = append(derived, codeexec.DerivedFile{Name: name, Data: data})
		return len(derived) - 1
	}
	for i, d := range docs {
		p := &plans[i]
		if h.libraryFiles != nil && d.UserFileID != "" {
			uf, err := h.libraryFiles.Get(ctx, userID, d.UserFileID)
			if err != nil || uf == nil {
				logctx.From(ctx).Debug("code_turn.original_skipped", "user_file_id", d.UserFileID, "error", err)
			} else {
				files = append(files, *uf)
				p.origID, p.origSize = uf.ID, uf.Size
			}
		}
		base := d.DocID + "_" + codeexec.SafeName(d.Name)
		p.md = addDerived(base+".md", []byte(d.Text))
		tables, skipped := doctables.ExtractWithSkipped(d.Text)
		for _, t := range tables {
			p.tables = append(p.tables, addDerived(doctables.FileName(base, t.N), t.CSV()))
		}
		p.nTables = len(tables)
		p.index = addDerived(doctables.IndexName(base), doctables.IndexWithSkipped(base, tables, skipped))
	}

	turn := codeexec.NewTurn(userID, files)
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
	var manifest strings.Builder
	line := func(name string, size int64) {
		fmt.Fprintf(&manifest, "/work/in/%s (%d bytes)\n", name, size)
	}
	dline := func(i int) { line(derivedName[i], int64(len(derived[i].Data))) }
	for _, p := range plans {
		if n, ok := origName[p.origID]; ok && p.origID != "" {
			line(n, p.origSize)
		}
		dline(p.md)
		for _, i := range p.tables {
			dline(i)
		}
		dline(p.index)
		fmt.Fprintf(&manifest, "tables: %d (see /work/in/%s)\n", p.nTables, derivedName[p.index])
	}
	return turn, manifest.String(), nil
}
