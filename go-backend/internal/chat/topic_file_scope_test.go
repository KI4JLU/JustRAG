package chat

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/mcp/builtin"
	"github.com/justrag/go-backend/internal/vector"
)

const scopeA, scopeB = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"

// scopeSearch is the search and outline service behind the real tools.
type scopeSearch struct {
	called  bool
	limit   int
	query   string
	opts    vector.SearchOptions
	outline string
	found   []vector.SearchChunk
}

func (s *scopeSearch) Search(_ context.Context, _, query string, limit int, opts vector.SearchOptions) (*vector.SearchResult, error) {
	s.called, s.query, s.limit, s.opts = true, query, limit, opts
	return &vector.SearchResult{Chunks: s.found}, nil
}

func (s *scopeSearch) DocumentOutline(_ context.Context, _, fileID string) (string, []string, error) {
	s.called, s.outline = true, fileID
	return "", nil, nil
}

func (s *scopeSearch) run(scope *topicFileScope, tool, args string) (mcp.ToolResult, error) {
	tools := map[string]mcp.Tool{"kb_search": builtin.NewKbSearch(s), "document_outline": builtin.NewDocumentOutline(s)}
	next := func(ctx context.Context, _, name string, raw json.RawMessage) (mcp.ToolResult, error) {
		if name == "chunk_read" {
			s.called = true
			return mcp.ToolResult{}, nil
		}
		return tools[name].Handler.Invoke(ctx, raw)
	}
	return scope.limit(next)(context.Background(), "kb1", tool, json.RawMessage(args))
}

// encoding/json matches field names by Unicode case folding and lets the last
// of several win: what is checked must be what the tool reads.
func TestTopicFileScopeLookalikeKeys(t *testing.T) {
	scope := &topicFileScope{ids: []string{scopeA}}
	for _, keys := range [][2]string{
		{"file_ids", "FILE_IDS"}, {"file_ids", "file_idſ"}, {"FILE_IDS", "file_ids"}, {"file_ids", "file_ids"}, {"x", "file_idſ"}, {"x", "FILE_IDS"},
	} {
		s := &scopeSearch{}
		args := `{"kb_id":"kb1","query":"q","` + keys[0] + `":["` + scopeA + `"],"` + keys[1] + `":["` + scopeB + `"]}`
		_, err := s.run(scope, "kb_search", args)
		if s.called && !slices.Equal(s.opts.FileIDs, []string{scopeA}) || !s.called && !errors.Is(err, errOutsideSelection) {
			t.Errorf("%q: searched %v, err %v", keys, s.opts.FileIDs, err)
		}
	}
	for _, keys := range [][2]string{{"file_id", "FILE_ID"}, {"file_id", "File_Id"}, {"file_id", "file_id"}, {"x", "FILE_ID"}} {
		for _, ids := range [][2]string{{scopeA, scopeB}, {scopeB, scopeA}} {
			s := &scopeSearch{}
			args := `{"kb_id":"kb1","` + keys[0] + `":"` + ids[0] + `","` + keys[1] + `":"` + ids[1] + `"}`
			if _, _ = s.run(scope, "document_outline", args); s.called && s.outline != scopeA {
				t.Errorf("%q %q: outlined %q", keys, ids, s.outline)
			}
		}
	}
}

// The limit changes nothing but the files.
func TestTopicFileScopeKeepsArguments(t *testing.T) {
	s := &scopeSearch{}
	if _, err := s.run(&topicFileScope{ids: []string{scopeA}}, "kb_search", `{"kb_id":"kb1","query":"q","top_k":7,"date_from":"2025-01-02","date_to":"2025-02-03"}`); err != nil {
		t.Fatal(err)
	}
	if s.query != "q" || s.limit != 7 || s.opts.CreatedAfter == nil || s.opts.CreatedAfter.Format(time.DateOnly) != "2025-01-02" ||
		s.opts.CreatedBefore == nil || s.opts.CreatedBefore.Format(time.DateOnly) != "2025-02-03" {
		t.Errorf("query %q, limit %d, opts %+v", s.query, s.limit, s.opts)
	}
}

// Whatever the search does with the ids, the model sees no other file.
func TestTopicFileScopeDropsOtherFilesChunks(t *testing.T) {
	s := &scopeSearch{found: []vector.SearchChunk{{ID: "1", FileID: scopeA}, {ID: "2", FileID: scopeB}, {ID: "3"}}}
	res, err := s.run(&topicFileScope{ids: []string{scopeA}}, "kb_search", `{"kb_id":"kb1","query":"q"}`)
	if err != nil || len(res.Chunks) != 1 || res.Chunks[0].ID != "1" {
		t.Errorf("err %v, chunks %+v", err, res.Chunks)
	}
}

// With no selected file ready, the model must not be told that it asked for
// the wrong one.
func TestTopicFileScopeNoFileReady(t *testing.T) {
	for tool, args := range map[string]string{"kb_search": `{"kb_id":"kb1","query":"q"}`, "document_outline": `{"kb_id":"kb1","file_id":"` + scopeA + `"}`, "chunk_read": `{"chunk_id":"c"}`} {
		s := &scopeSearch{}
		_, err := s.run(&topicFileScope{}, tool, args)
		var ve *mcp.VisibleError
		if s.called || !errors.As(err, &ve) || !strings.Contains(ve.Msg, "ready") {
			t.Errorf("%s: called %v, err %v", tool, s.called, err)
		}
	}
}
