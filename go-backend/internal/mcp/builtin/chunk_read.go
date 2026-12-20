package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/vector"
)

// ChunkReadArgs documents the chunk_read tool input. The agent uses
// this to expand context around a chunk-id it already knows about
// (typically from a kb_search result), without paying for another
// retrieval round.
type ChunkReadArgs struct {
	ChunkID   string `json:"chunk_id"`
	Direction string `json:"direction,omitempty"` // prev_sibling | next_sibling | both (default)
	Depth     int    `json:"depth,omitempty"`     // 1..10; default 1
	KbID      string `json:"kb_id,omitempty"`     // injected
}

const chunkReadInputSchema = `{
  "type": "object",
  "required": ["chunk_id"],
  "properties": {
    "chunk_id":  { "type": "string", "description": "UUID of an already-known chunk." },
    "direction": { "type": "string", "enum": ["prev_sibling", "next_sibling", "both"], "description": "Which neighbours to fetch." },
    "depth":     { "type": "integer", "description": "Chunks to fetch per direction. 1..10, default 1." }
  }
}`

// ChunkReader is the SearchService surface chunk_read needs.
type ChunkReader interface {
	LookupChunkNeighbors(ctx context.Context, kbID, chunkID, direction string, depth int) ([]vector.ChunkRow, error)
}

// NewChunkRead builds the chunk_read tool. Returns the target chunk
// + up to N neighbours on each side, in document order (the chunkIndex
// ingestion stores in the chunk metadata).
func NewChunkRead(svc ChunkReader) mcp.Tool {
	return mcp.Tool{
		Name:        "chunk_read",
		Description: "Expand context around a known chunk by fetching neighbouring chunks from the same file. Useful when a kb_search hit needs surrounding context to be informative.",
		InputSchema: json.RawMessage(chunkReadInputSchema),
		Handler:     mcp.ToolHandlerFunc(chunkReadHandler(svc)),
	}
}

func chunkReadHandler(svc ChunkReader) mcp.ToolHandlerFunc {
	return func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
		var args ChunkReadArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			return mcp.ToolResult{}, fmt.Errorf("chunk_read: parse args: %w", err)
		}
		if args.ChunkID == "" {
			return mcp.ToolResult{}, fmt.Errorf("chunk_read: chunk_id is required")
		}
		if args.KbID == "" {
			return mcp.ToolResult{}, fmt.Errorf("chunk_read: kb_id was not injected by the orchestrator")
		}
		rows, err := svc.LookupChunkNeighbors(ctx, args.KbID, args.ChunkID, args.Direction, args.Depth)
		if err != nil {
			return mcp.ToolResult{}, fmt.Errorf("chunk_read: %w", err)
		}
		total := len(rows)
		rows, note := capChunkRead(rows, args.ChunkID)
		out := mcp.ToolResult{
			Text:   note,
			Chunks: make([]mcp.ResultChunk, 0, len(rows)),
			Meta: map[string]any{
				"chunk_count":    len(rows),
				"chunks_found":   total,
				"direction":      args.Direction,
				"depth":          args.Depth,
				"target_chunk":   args.ChunkID,
				"navigation":     "sibling",
				"position_basis": "chunk_index",
				mcp.MetaFullText: true,
			},
		}
		for _, r := range rows {
			out.Chunks = append(out.Chunks, mcp.ResultChunk{
				ID:       r.ID,
				FileID:   r.FileID,
				FileName: r.FileName,
				Content:  r.Content,

				Pages:     vector.PagesFromMetadata(r.Metadata),
				NodeKind:  r.NodeKind,
				TreeLevel: r.TreeLevel,
			})
		}
		return out, nil
	}
}

// chunkReadMaxBytes caps the text one chunk_read call hands the model, on
// every surface.
const chunkReadMaxBytes = 12288

// chunkReadLabelBytes is about what a chunk's two ids and their labels add.
const chunkReadLabelBytes = 128

// capChunkRead cuts rows, which are in document order, to chunkReadMaxBytes.
// It keeps the target and the neighbours closest to it, without a gap, and
// returns a note for the model when something is missing.
func capChunkRead(rows []vector.ChunkRow, target string) ([]vector.ChunkRow, string) {
	if len(rows) == 0 {
		return rows, ""
	}
	// The lookup takes every spelling uuid.Parse does; rows carry the canonical one.
	if id, err := uuid.Parse(target); err == nil {
		target = id.String()
	}
	at := max(0, slices.IndexFunc(rows, func(r vector.ChunkRow) bool { return r.ID == target }))
	if self := rows[at]; len(self.Content) > chunkReadMaxBytes {
		self.Content = strings.ToValidUTF8(self.Content[:chunkReadMaxBytes], "")
		return []vector.ChunkRow{self}, "[truncated: the chunk is longer than one result]"
	}

	size := func(r vector.ChunkRow) int { return len(r.Content) + len(r.FileName) + chunkReadLabelBytes }
	used := size(rows[at])
	lo, hi := at, at+1 // rows[lo:hi] is kept
	fits := func(i int) bool {
		if i < 0 || i >= len(rows) || used+size(rows[i]) > chunkReadMaxBytes {
			return false
		}
		used += size(rows[i])
		return true
	}
	for before, after := true, true; before || after; {
		if before = before && fits(lo-1); before {
			lo--
		}
		if after = after && fits(hi); after {
			hi++
		}
	}
	if hi-lo == len(rows) {
		return rows, ""
	}
	return rows[lo:hi], fmt.Sprintf("[truncated: %d of %d chunks; call chunk_read with the first or last chunk_id to read on]", hi-lo, len(rows))
}
