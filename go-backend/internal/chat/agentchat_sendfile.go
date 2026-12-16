package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"path"
	"slices"
	"strings"
	"sync"

	"google.golang.org/adk/v2/tool"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// sendFileToolName hands workspace files to the user, with Claude's name and
// input: the files are saved in the user's library and shown as downloads
// under the answer, as the files of code_exec are.
const sendFileToolName = "SendUserFile"

const (
	maxSendFiles = 10
	// maxAnswerFiles bounds one answer's downloads over all calls.
	maxAnswerFiles = 30
)

// LibraryFileSaver stores a file in the user's library: userfiles.Ingester,
// with its quota and its deduplication by content.
type LibraryFileSaver interface {
	Ingest(ctx context.Context, ownerID string, up *uploadcheck.Upload) (*userfiles.UserFile, bool, error)
}

const sendFileDescription = "Send finished files from " + workspaceDir + " to the user. They are saved in the user's file library and appear as downloads under your answer. " +
	"Use it for a result the user should keep, such as a report; not for notes and drafts. Send a file once, when it is final: a later change needs another call. " +
	"Say in your answer what you sent, without repeating its content."

var sendFileSchema = json.RawMessage(`{"type":"object","required":["files"],"properties":{` +
	`"files":{"type":"array","minItems":1,"maxItems":10,"items":{"type":"string"},"description":"Paths of the files, relative to /workspace or absolute below it, e.g. reports/plan.md"},` +
	`"caption":{"type":"string","description":"Optional, one line about the files"}}}`)

// sendFilePaths are the paths a call names, valid or not; the step list
// shows them joined (toolSteps.ts reads them the same way).
func sendFilePaths(args map[string]any) []string {
	list, _ := args["files"].([]any)
	var out []string
	for _, v := range list {
		if s, _ := v.(string); strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

type sendFileTool struct {
	workspace *agentWorkspace
	save      LibraryFileSaver
	// turn collects the answer's files, also those of code_exec.
	turn *codeexec.Turn
	// mu runs parallel calls one by one, so they share maxAnswerFiles and the quota.
	mu sync.Mutex
}

// run checks every file before it saves the first, so a wrong path or a
// refused type sends nothing.
func (s *sendFileTool) run(ctx context.Context, raw json.RawMessage) (string, error) {
	// Fields Atlas does not use (caption, Claude's status) are ignored.
	var in struct {
		Files []string `json:"files"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", visibleErrf("%s needs files: a list of paths.", sendFileToolName)
	}
	_, user, err := workspaceScope(ctx)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var paths []string
	names := map[string]bool{}
	for _, p := range in.Files {
		rel, err := workspacePath(p)
		if err != nil {
			return "", err
		}
		abs := absWorkspacePath(rel)
		if slices.Contains(paths, abs) {
			continue
		}
		name := path.Base(abs)
		if rel == "" || names[name] {
			return "", visibleErrf("Name files, each with its own file name.")
		}
		if uploadcheck.DangerousName(name) {
			return "", visibleErrf("Files of this type cannot be sent to the user.")
		}
		names[name] = true
		paths = append(paths, abs)
	}
	if len(paths) == 0 || len(paths) > maxSendFiles {
		return "", visibleErrf("%s takes 1 to %d files.", sendFileToolName, maxSendFiles)
	}
	if len(s.turn.Outputs())+len(paths) > maxAnswerFiles {
		return "", visibleErrf("One answer can send at most %d files.", maxAnswerFiles)
	}
	contents, err := s.workspace.contents(ctx, paths)
	if err != nil {
		return "", err
	}
	for _, p := range paths {
		body, ok := contents[p]
		if !ok {
			return "", errFileNotFound(p)
		}
		if body == "" {
			return "", visibleErrf("An empty file cannot be sent.")
		}
	}
	sent := make([]string, 0, len(paths))
	for _, p := range paths {
		out, err := s.store(ctx, user, path.Base(p), contents[p])
		if err != nil {
			return "", sendFileError(ctx, err, len(sent))
		}
		s.turn.AddOutput(out)
		sent = append(sent, p)
	}
	return fmt.Sprintf("Sent to the user: %s. The user sees the download under your answer and the file in their library.", quotedPaths(sent)), nil
}

func (s *sendFileTool) store(ctx context.Context, user, name, content string) (codeexec.OutputFile, error) {
	mimeType := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	switch {
	case strings.EqualFold(path.Ext(name), ".md"):
		mimeType = "text/markdown" // not known to every system's table
	case mimeType == "":
		mimeType = "text/plain"
	}
	row, _, err := s.save.Ingest(ctx, user, &uploadcheck.Upload{
		File:     textFile{bytes.NewReader([]byte(content))},
		Header:   &multipart.FileHeader{Filename: name, Size: int64(len(content))},
		MimeType: mimeType,
	})
	if err != nil {
		return codeexec.OutputFile{}, err
	}
	// Not the row's name: for content the user already had it is the old one.
	return codeexec.OutputFile{ID: row.ID, Name: name, Mime: mimeType, Size: int64(len(content))}, nil
}

// sendFileError tells the model what failed and how much was sent before it.
// It names no file: a reader without citations sees errors as they are.
func sendFileError(ctx context.Context, err error, sent int) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	msg := "The file could not be saved. Tell the user that the download is missing."
	var quota *userfiles.QuotaError
	if errors.As(err, &quota) {
		msg = "The user's file library is full. Tell the user to delete files there; the file stays in the workspace."
	} else {
		logctx.From(ctx).Warn("agentchat: send user file", "error", err)
	}
	if sent > 0 {
		msg += fmt.Sprintf(" The first %d of your files were sent before that; do not send them again.", sent)
	}
	return &mcp.VisibleError{Msg: msg, Err: err}
}

func quotedPaths(paths []string) string {
	raw, _ := json.Marshal(paths)
	return strings.Trim(string(raw), "[]")
}

// textFile is a multipart.File over content in memory.
type textFile struct{ *bytes.Reader }

func (textFile) Close() error { return nil }

// sendsFiles reports whether the main agent def may hand files to the user.
func (h *AgentChatHandler) sendsFiles(def *AgentDefinition) bool {
	return def != nil && h.d.Store != nil && h.d.LibraryFiles != nil && def.ToolLevel(sendFileToolName) != ToolBlock
}

func (h *AgentChatHandler) sendFileToolFor(turn *codeexec.Turn) tool.Tool {
	s := &sendFileTool{workspace: &agentWorkspace{pool: h.d.Store.pool}, save: h.d.LibraryFiles, turn: turn}
	return adkbridge.NewTool(adkbridge.ToolSpec{
		Name: sendFileToolName, Description: sendFileDescription, InputSchema: sendFileSchema,
		// Only the user's own library changes; the level is set by agentToolsAtLevels.
		Policy: adkbridge.ToolPolicy{Approval: adkbridge.ApprovalNever, RequiresRole: adkbridge.RoleNone, SideEffect: adkbridge.SideEffectNone},
	}, func(ctx context.Context, _, _ string, raw json.RawMessage) (mcp.ToolResult, error) {
		text, err := s.run(ctx, raw)
		return mcp.ToolResult{Text: text}, err
	})
}
