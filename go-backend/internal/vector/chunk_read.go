package vector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ChunkRow is the minimal shape the AP-B1 chunk_read and
// document_outline tools surface to the LLM. Includes the JSONB
// metadata blob so document_outline can read the per-chunk
// `sections` breadcrumb the processor populates during ingestion.
type ChunkRow struct {
	ID               string
	FileID           string
	Content          string
	ContextualPrefix string
	Metadata         map[string]any
}

// chunkDocumentOrderSQL sorts a file's leaf chunks in document order.
// created_at is NOT an order: one ingest batch writes its chunks in one
// transaction, so they share one now(). Rows without a numeric chunkIndex
// sort last.
const chunkDocumentOrderSQL = `CASE WHEN (metadata->>'chunkIndex') ~ '^[0-9]{1,9}$'
	THEN (metadata->>'chunkIndex')::int END ASC NULLS LAST, created_at, id`

// LookupChunkNeighbors returns the chunk identified by chunkID plus
// up to `depth` chunks before and after it in the same file, in
// document order (chunkDocumentOrderSQL). Only leaf chunks are
// siblings; a RAPTOR or community summary has no position in the
// document and comes back alone.
//
// direction is "prev_sibling" | "next_sibling" | "both" (case-
// insensitive). depth is clamped to [1, 10].
//
// Returns an empty slice + nil error when chunkID is not found — the
// caller surfaces "no chunk".
func (s *SearchService) LookupChunkNeighbors(ctx context.Context, kbID, chunkID, direction string, depth int) ([]ChunkRow, error) {
	if kbID == "" || chunkID == "" {
		return nil, fmt.Errorf("chunk_read: kb_id and chunk_id required")
	}
	if depth < 1 {
		depth = 1
	}
	if depth > 10 {
		depth = 10
	}
	dir := strings.ToLower(strings.TrimSpace(direction))
	switch dir {
	case "prev_sibling", "next_sibling", "both", "":
		if dir == "" {
			dir = "both"
		}
	default:
		return nil, fmt.Errorf("chunk_read: invalid direction %q (want prev_sibling|next_sibling|both)", direction)
	}

	tableName, err := s.resolveKBChunkTable(ctx, kbID)
	if err != nil {
		return nil, err
	}

	self, err := s.fetchByID(ctx, tableName, kbID, chunkID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("chunk_read: fetch chunk: %w", err)
	}

	before, after := depth, depth
	switch dir {
	case "prev_sibling":
		after = 0
	case "next_sibling":
		before = 0
	}
	out, err := s.fetchSiblings(ctx, tableName, kbID, self.FileID, chunkID, before, after)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 { // not a leaf
		return []ChunkRow{self}, nil
	}
	return out, nil
}

// fetchSiblings returns the leaf chunk chunkID with up to `before` leaves
// ahead of it and `after` behind it, in document order. Empty when chunkID is
// not a leaf of the file.
func (s *SearchService) fetchSiblings(ctx context.Context, tableName, kbID, fileID, chunkID string, before, after int) ([]ChunkRow, error) {
	rows, err := s.vectorDB.Query(ctx, fmt.Sprintf(
		`WITH ordered AS (
			SELECT id, row_number() OVER (ORDER BY %[2]s) AS pos
			  FROM "%[1]s"
			 WHERE kb_id = $1::uuid AND file_id = $2::uuid AND node_kind = 'leaf'
		)
		SELECT c.id::text, c.file_id::text, c.content, COALESCE(c.contextual_prefix, ''), COALESCE(c.metadata::text, '{}')
		  FROM ordered t
		  JOIN ordered o ON o.pos BETWEEN t.pos - $4::int AND t.pos + $5::int
		  JOIN "%[1]s" c ON c.id = o.id
		 WHERE t.id = $3::uuid
		 ORDER BY o.pos`, tableName, chunkDocumentOrderSQL),
		kbID, fileID, chunkID, before, after)
	if err != nil {
		return nil, fmt.Errorf("chunk_read: fetch siblings: %w", err)
	}
	defer rows.Close()

	out := make([]ChunkRow, 0, before+after+1)
	for rows.Next() {
		var r ChunkRow
		var metaRaw string
		if err := rows.Scan(&r.ID, &r.FileID, &r.Content, &r.ContextualPrefix, &metaRaw); err != nil {
			return nil, fmt.Errorf("chunk_read: scan: %w", err)
		}
		r.Metadata = parseMetadataString(metaRaw)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("chunk_read: rows: %w", err)
	}
	return out, nil
}

func (s *SearchService) fetchByID(ctx context.Context, tableName, kbID, chunkID string) (ChunkRow, error) {
	var r ChunkRow
	var metaRaw string
	err := s.vectorDB.QueryRow(ctx, fmt.Sprintf(
		`SELECT id::text, file_id::text, content, COALESCE(contextual_prefix, ''), COALESCE(metadata::text, '{}')
		 FROM "%s" WHERE id = $1::uuid AND kb_id = $2::uuid`, tableName),
		chunkID, kbID,
	).Scan(&r.ID, &r.FileID, &r.Content, &r.ContextualPrefix, &metaRaw)
	if err != nil {
		return ChunkRow{}, err
	}
	r.Metadata = parseMetadataString(metaRaw)
	return r, nil
}

// DocumentOutline returns a synthetic outline of the file built from
// the per-chunk `sections` breadcrumbs the processor populates
// during ingestion (see internal/processor/sections.go). Each entry
// is one heading line as the LLM would read it ("# Chapter 1 / ##
// Section 1.2"); duplicates from successive chunks under the same
// section are collapsed.
//
// This is NOT the original markdown outline — that's not persisted.
// It's an outline reconstructed from breadcrumbs, accurate enough to
// let the agent navigate "go to the section about X" in long
// documents without re-parsing the source file.
func (s *SearchService) DocumentOutline(ctx context.Context, kbID, fileID string) ([]string, error) {
	if kbID == "" || fileID == "" {
		return nil, fmt.Errorf("document_outline: kb_id and file_id required")
	}
	tableName, err := s.resolveKBChunkTable(ctx, kbID)
	if err != nil {
		return nil, err
	}
	rows, err := s.vectorDB.Query(ctx, fmt.Sprintf(
		`SELECT COALESCE(metadata::text, '{}')
		 FROM "%s"
		 WHERE kb_id = $1::uuid AND file_id = $2::uuid AND node_kind = 'leaf'
		 ORDER BY %s`, tableName, chunkDocumentOrderSQL),
		kbID, fileID)
	if err != nil {
		return nil, fmt.Errorf("document_outline: query: %w", err)
	}
	defer rows.Close()

	var seen []string
	var lastBreadcrumb string
	for rows.Next() {
		var metaRaw string
		if err := rows.Scan(&metaRaw); err != nil {
			return nil, fmt.Errorf("document_outline: scan: %w", err)
		}
		meta := parseMetadataString(metaRaw)
		sections, ok := meta["sections"].([]any)
		if !ok || len(sections) == 0 {
			continue
		}
		parts := make([]string, 0, len(sections))
		for _, s := range sections {
			if str, ok := s.(string); ok {
				parts = append(parts, str)
			}
		}
		breadcrumb := strings.Join(parts, " / ")
		if breadcrumb == "" || breadcrumb == lastBreadcrumb {
			continue
		}
		seen = append(seen, breadcrumb)
		lastBreadcrumb = breadcrumb
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("document_outline: rows: %w", err)
	}
	return seen, nil
}

// parseMetadataString tolerates both empty / null payloads and
// genuinely malformed JSON. A bad blob just yields an empty map.
// Distinct from neighbors.go's parseMetadataJSON which takes
// json.RawMessage; this one starts from the SQL-driver's text-mode
// scan target.
func parseMetadataString(raw string) map[string]any {
	out := make(map[string]any)
	if raw == "" || raw == "null" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}
