package chat

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/mcp"
)

// topicFileScope limits a topic-agent turn with an explicit file selection to
// the selected files that were ready when the turn was admitted. Another file
// may become ready while the agent works; the user did not choose it. A nil
// scope is the whole topic.
type topicFileScope struct{ ids []string }

func (s *topicFileScope) has(fileID string) bool {
	return s == nil || slices.ContainsFunc(s.ids, func(id string) bool { return strings.EqualFold(id, strings.TrimSpace(fileID)) })
}

// only returns the files of the scope.
func (s *topicFileScope) only(files []TopicFile) []TopicFile {
	if s == nil {
		return files
	}
	out := make([]TopicFile, 0, len(files))
	for _, f := range files {
		if s.has(f.ID) {
			out = append(out, f)
		}
	}
	return out
}

// errOutsideSelection answers a tool call about a file the user left out.
var errOutsideSelection = &mcp.VisibleError{Msg: "This file is not among the files the user selected for this question."}

// limit wraps the dispatch of the topic's file tools: file ids come from the
// model, so they are checked here.
func (s *topicFileScope) limit(next adkbridge.DispatchFunc) adkbridge.DispatchFunc {
	if s == nil {
		return next
	}
	return func(ctx context.Context, kbID, name string, raw json.RawMessage) (mcp.ToolResult, error) {
		switch name {
		case "kb_search":
			args := map[string]any{}
			if err := json.Unmarshal(raw, &args); err != nil {
				return mcp.ToolResult{}, err
			}
			ids := s.ids
			if asked, _ := args["file_ids"].([]any); len(asked) > 0 {
				ids = nil
				for _, a := range asked {
					if id, ok := a.(string); ok && s.has(id) {
						ids = append(ids, strings.TrimSpace(id))
					}
				}
			}
			if len(ids) == 0 {
				return mcp.ToolResult{}, errOutsideSelection // no ids would search everything
			}
			args["file_ids"] = ids
			limited, err := json.Marshal(args)
			if err != nil {
				return mcp.ToolResult{}, err
			}
			return next(ctx, kbID, name, limited)
		case "document_outline":
			var args struct {
				FileID string `json:"file_id"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return mcp.ToolResult{}, err
			}
			if !s.has(args.FileID) {
				return mcp.ToolResult{}, errOutsideSelection
			}
		case "chunk_read":
			res, err := next(ctx, kbID, name, raw)
			if err == nil && slices.ContainsFunc(res.Chunks, func(c mcp.ResultChunk) bool { return !s.has(c.FileID) }) {
				return mcp.ToolResult{}, errOutsideSelection
			}
			return res, err
		}
		return next(ctx, kbID, name, raw)
	}
}
