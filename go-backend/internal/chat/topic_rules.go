package chat

import (
	"context"
	"strconv"
	"strings"

	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/vector"
)

// TopicFile is one ready (searchable) file of a topic.
type TopicFile struct {
	ID, Name string
	// Partial marks a file that finished with gaps (missing embedding
	// batches): its text is incomplete, so it can never be inlined as rules.
	Partial bool
}

// TopicFileLister lists a topic's ready files, in the order they are numbered
// as sources. Production: an adapter over kb.PGStore.ListFiles (internal/app).
type TopicFileLister interface {
	ListReadyFiles(ctx context.Context, kbID string) ([]TopicFile, error)
}

// topicRulesMaxBytesPerToken bounds the pre-check on the inlined text size.
const topicRulesMaxBytesPerToken = 8

// WithTopicFileLister attaches the topic's file lister the document-check
// agent uses to inline small rule sets. Optional: without it nothing is
// inlined.
func WithTopicFileLister(l TopicFileLister) HandlerOption {
	return func(h *Handler) { h.topicFiles = l }
}

// topicRulesContext returns a ChatContext whose Sources are the topic's ready
// files in full (those of scope; one source per file, numbered 1..N in lister order, text =
// leaf chunks in order without contextual prefixes) and whose Context renders
// them like the standard path does. ok is false when the limit is 0, the
// topic has no ready file with text, a file cannot be read or has no rows in
// the chunk table (a partial rule set would mislead the agent), or the total
// exceeds limit tokens; then nothing is inlined. tokens is the total of the inlined text.
func (h *Handler) topicRulesContext(ctx context.Context, kbID string, limit int, scope *topicFileScope) (cc *ChatContext, tokens int, ok bool) {
	if limit <= 0 || h.topicFiles == nil || h.corpusChunks == nil || h.aiResolver == nil {
		return nil, 0, false
	}
	log := logctx.From(ctx)
	files, err := h.topicFiles.ListReadyFiles(ctx, kbID)
	if err != nil {
		log.Warn("chat.topic_rules: list files failed", "kb_id", kbID, "error", err)
		return nil, 0, false
	}
	files = scope.only(files)
	if len(files) == 0 {
		return nil, 0, false
	}
	for _, f := range files {
		if f.Partial {
			return nil, 0, false // a rule set with gaps would mislead the agent
		}
	}
	dims, reason := h.topicChunkDims(ctx, kbID, files)
	if dims <= 0 {
		log.Warn("chat.topic_rules: chunk table unknown", "kb_id", kbID, "reason", reason)
		return nil, 0, false
	}
	// Limits only feed the token counter (model and endpoint); a failed
	// resolve leaves the cl100k estimate.
	lim, _ := h.resolveAttachmentLimits(ctx, kbID)

	// Cheap bound before any tokenizing: text longer than limit*8 bytes
	// cannot fit (a token is rarely under 1 byte per 8).
	maxBytes := limit * topicRulesMaxBytesPerToken
	totalBytes := 0
	chunks := make([]vector.SearchChunk, 0, len(files))
	for _, f := range files {
		rows, err := h.corpusChunks.GetLeafChunksByFileID(ctx, kbID, f.ID, dims)
		if err != nil {
			log.Warn("chat.topic_rules: read chunks failed", "kb_id", kbID, "file_id", f.ID, "error", err)
			return nil, 0, false
		}
		if len(rows) == 0 {
			// Its rows may be in another chunk table (an embedder switch):
			// the rules without this file are not the rules.
			log.Warn("chat.topic_rules: not inlined", "kb_id", kbID, "file_id", f.ID, "dims", dims,
				"reason", "a ready file has no rows in the chunk table")
			return nil, 0, false
		}
		parts := make([]string, 0, len(rows))
		for _, r := range rows {
			parts = append(parts, r.Content)
		}
		text := strings.Join(parts, "\n")
		if totalBytes += len(text); totalBytes > maxBytes {
			return nil, 0, false
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		// Keyed by the text length too: the counter caches per key, and a
		// re-ingested file keeps its id.
		tokens += h.attachTokens.count(ctx, lim, f.ID+"#topic#"+strconv.Itoa(len(text)), text)
		if tokens > limit {
			return nil, 0, false
		}
		chunks = append(chunks, vector.SearchChunk{FileID: f.ID, FileName: f.Name, Content: text})
	}
	if len(chunks) == 0 {
		return nil, 0, false
	}
	sources, rendered := buildChatSourcesAndContext(chunks)
	return &ChatContext{Sources: sources, Context: rendered, FinalChunks: chunks}, tokens, true
}

// chunkTableDimLister lists the dimensions of the existing chunk tables
// (*vector.ChunkService). Optional on the corpus reader: without it only an
// admin-set embedding size can name the table.
type chunkTableDimLister interface {
	ListChunkTableDimensions(ctx context.Context) ([]int, error)
}

// topicChunkDims returns the dimensions of the chunk table that holds the
// topic's files. An admin-set embedding size (ai_models.dimensions) names it
// directly. The usual setting is 0 ("auto", the model's native size), which
// the search path learns from the query vector's length; here no query is
// embedded, so the known tables are probed for a leaf row of the files, as
// the KG stage does. reason says why nothing was found.
func (h *Handler) topicChunkDims(ctx context.Context, kbID string, files []TopicFile) (int, string) {
	cfg, err := h.aiResolver.Resolve(ctx, kbID)
	if err != nil {
		return 0, "resolve ai config: " + err.Error()
	}
	if cfg != nil && cfg.EmbeddingDimensions > 0 {
		return cfg.EmbeddingDimensions, ""
	}
	lister, ok := h.corpusChunks.(chunkTableDimLister)
	if !ok {
		return 0, "embedding size is auto and the chunk reader cannot list tables"
	}
	dims, err := lister.ListChunkTableDimensions(ctx)
	if err != nil {
		return 0, "list chunk tables: " + err.Error()
	}
	for _, d := range dims {
		for _, f := range files {
			rows, err := h.corpusChunks.GetLeafChunksByFileID(ctx, kbID, f.ID, d)
			if err == nil && len(rows) > 0 {
				return d, ""
			}
		}
	}
	return 0, "no chunk table holds the topic's files (tables " + strconv.Itoa(len(dims)) + ")"
}
