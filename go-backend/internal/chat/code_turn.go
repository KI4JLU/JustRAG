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
func (h *Handler) codeTurnFor(ctx context.Context, userID string, td *turnDocuments) (*codeexec.Turn, string, error) {
	if td == nil || len(td.all) == 0 {
		return codeexec.NewTurn(userID, nil), "", nil
	}
	docs := slices.Clone(td.all)
	slices.Reverse(docs) // newest first

	var files []userfiles.UserFile
	var manifest strings.Builder
	var derived []codeexec.DerivedFile
	line := func(name string, size int) {
		fmt.Fprintf(&manifest, "/work/in/%s (%d bytes)\n", name, size)
	}
	for _, d := range docs {
		if h.libraryFiles != nil && d.UserFileID != "" {
			uf, err := h.libraryFiles.Get(ctx, userID, d.UserFileID)
			if err != nil || uf == nil {
				logctx.From(ctx).Warn("code_turn.original_skipped", "user_file_id", d.UserFileID, "error", err)
			} else {
				files = append(files, *uf)
				line(uf.Name, int(uf.Size))
			}
		}
		md := []byte(d.Text)
		derived = append(derived, codeexec.DerivedFile{Name: d.Name + ".md", Data: md})
		line(d.Name+".md", len(md))

		tables, skipped := doctables.ExtractWithSkipped(d.Text)
		for _, t := range tables {
			csv := t.CSV()
			name := doctables.FileName(d.Name, t.N)
			derived = append(derived, codeexec.DerivedFile{Name: name, Data: csv})
			line(name, len(csv))
		}
		idx := doctables.IndexWithSkipped(d.Name, tables, skipped)
		derived = append(derived, codeexec.DerivedFile{Name: doctables.IndexName(d.Name), Data: idx})
		line(doctables.IndexName(d.Name), len(idx))
		fmt.Fprintf(&manifest, "tables: %d (see /work/in/%s)\n", len(tables), doctables.IndexName(d.Name))
	}
	turn := codeexec.NewTurn(userID, files)
	turn.AddDerived(derived...)
	return turn, manifest.String(), nil
}
