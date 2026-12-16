package chat

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/mcp/builtin"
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

var (
	// errOutsideSelection answers a tool call about a file the user left out.
	errOutsideSelection = &mcp.VisibleError{Msg: "This file is not among the files the user selected for this question."}
	errNoSelectedReady  = &mcp.VisibleError{Msg: "None of the files the user selected for this question is ready to be read."}
)

// limit wraps the dispatch of the topic's file tools: file ids come from the
// model, so they are checked here. The arguments are read into the tool's own
// struct and only that is passed on: encoding/json ignores the case of a name,
// Unicode folding included, so a "FILE_IDS" left in them would win.
func (s *topicFileScope) limit(next adkbridge.DispatchFunc) adkbridge.DispatchFunc {
	if s == nil {
		return next
	}
	return func(ctx context.Context, kbID, name string, raw json.RawMessage) (mcp.ToolResult, error) {
		pass := func(args any) (mcp.ToolResult, error) {
			checked, err := json.Marshal(args)
			if err != nil {
				return mcp.ToolResult{}, err
			}
			return next(ctx, kbID, name, checked)
		}
		outside := func(c mcp.ResultChunk) bool { return !s.has(c.FileID) }
		switch name {
		case "kb_search", "document_outline", "chunk_read":
			if len(s.ids) == 0 {
				return mcp.ToolResult{}, errNoSelectedReady
			}
		}
		switch name {
		case "kb_search":
			var args builtin.KbSearchArgs
			if err := json.Unmarshal(raw, &args); err != nil {
				return mcp.ToolResult{}, err
			}
			if len(args.FileIDs) == 0 {
				args.FileIDs = slices.Clone(s.ids)
			} else {
				args.FileIDs = slices.DeleteFunc(args.FileIDs, func(id string) bool { return !s.has(id) })
			}
			if len(args.FileIDs) == 0 {
				return mcp.ToolResult{}, errOutsideSelection // no ids would search everything
			}
			for i, id := range args.FileIDs {
				args.FileIDs[i] = strings.TrimSpace(id)
			}
			res, err := pass(args)
			// The search has the ids; this holds even if one of its arms ignores them.
			res.Chunks = slices.DeleteFunc(res.Chunks, outside)
			return res, err
		case "document_outline":
			var args builtin.DocumentOutlineArgs
			if err := json.Unmarshal(raw, &args); err != nil {
				return mcp.ToolResult{}, err
			}
			if !s.has(args.FileID) {
				return mcp.ToolResult{}, errOutsideSelection
			}
			return pass(args)
		case "chunk_read":
			res, err := next(ctx, kbID, name, raw)
			if err == nil && slices.ContainsFunc(res.Chunks, outside) {
				return mcp.ToolResult{}, errOutsideSelection
			}
			return res, err
		}
		return next(ctx, kbID, name, raw)
	}
}
