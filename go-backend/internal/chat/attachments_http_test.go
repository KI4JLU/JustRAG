package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// TestAttachmentTextError pins the upload / send refusal per text-read
// verdict. Oracle: the error-case list in docs/user-error-messages.md — a
// format no parser handles is "not supported" (415), a supported file that
// cannot be read is "could not be read" (422), never the other way round.
func TestAttachmentTextError(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"no parser", ErrUnsupportedType, http.StatusUnsupportedMediaType, uploadcheck.CodeUnsupportedFileType},
		{"parser failed", ErrUnparseable, http.StatusUnprocessableEntity, uploadcheck.CodeFileUnreadable},
		{"parse timeout", ErrLibraryParseTimeout, http.StatusUnprocessableEntity, uploadcheck.CodeParseTimeout},
		{"no text", errAttachmentText, http.StatusUnprocessableEntity, uploadcheck.CodeNoText},
		{"other", fmt.Errorf("s3: %w", errors.New("down")), http.StatusInternalServerError, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, code, _ := attachmentTextError(tc.err, "a.pdf")
			if status != tc.status || code != tc.code {
				t.Fatalf("got %d %q, want %d %q", status, code, tc.status, tc.code)
			}
		})
	}
}

// TestTurnAttachmentErrorWrite: a file refusal at send time names the file
// (the client only sent ids), so the UI can say which attachment to remove.
func TestTurnAttachmentErrorWrite(t *testing.T) {
	cases := []struct {
		name string
		err  *turnAttachmentError
		want string
	}{
		{"file refusal", &turnAttachmentError{status: 422, code: uploadcheck.CodeFileUnreadable, msg: "m", fileName: "a.pdf"},
			`{"code":"file_unreadable","error":"m","fileName":"a.pdf"}`},
		{"coded, no file", &turnAttachmentError{status: 415, code: uploadcheck.CodeUnsupportedFileType, msg: "m"},
			`{"error":"m","code":"unsupported_file_type"}`},
		{"uncoded", &turnAttachmentError{status: 400, msg: "m"}, `{"error":"m"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			tc.err.write(context.Background(), w)
			if w.Code != tc.err.status || strings.TrimSpace(w.Body.String()) != tc.want {
				t.Fatalf("got %d %s, want %d %s", w.Code, w.Body.String(), tc.err.status, tc.want)
			}
		})
	}
}

// ownFileGetter owns exactly one file id for user "u".
type ownFileGetter struct{ id string }

func (g ownFileGetter) Get(_ context.Context, owner, id string) (*userfiles.UserFile, error) {
	if owner == "u" && id == g.id {
		return &userfiles.UserFile{ID: id, OwnerUserID: owner, Name: "a.pdf"}, nil
	}
	return nil, userfiles.ErrNotFound
}

// Oracle: the attach-by-id contract in API.md — malformed body 400, a
// malformed, missing or foreign id 404 (never 403), an owned but unreadable
// file the upload's 422 file_unreadable; no upload path is taken.
func TestUploadChatAttachment_ByID(t *testing.T) {
	const own = "11111111-1111-1111-1111-111111111111"
	h := &Handler{
		attachmentFiles: &PGStore{}, attachIngester: fakeIngester{}, attachDeleter: fakeDeleter{},
		attachLimits: fakeAttachLimits{}, libraryFiles: ownFileGetter{id: own}, libraryText: fakeTextProvider{},
		aiResolver: &ai.ConfigResolver{}, attachTokens: newAttachmentTokenCounter(),
	}
	cases := []struct {
		name, body string
		status     int
		code       string
	}{
		{"malformed body", `{`, 400, ""},
		{"trailing value", `{"userFileId":"` + own + `"} {}`, 400, ""},
		{"over the cap", `{"userFileId":"` + own + `"}` + strings.Repeat(" ", 5<<10), 400, ""},
		{"malformed id", `{"userFileId":"x"}`, 404, ""},
		{"foreign id", `{"userFileId":"22222222-2222-2222-2222-222222222222"}`, 404, ""},
		{"own unreadable file", `{"userFileId":"` + own + `"}`, 422, uploadcheck.CodeFileUnreadable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/kb/kb/chat/attachments", strings.NewReader(tc.body))
			r.SetPathValue("id", "33333333-3333-3333-3333-333333333333")
			r.Header.Set("Content-Type", "application/json; charset=utf-8")
			r = r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: "u"}))
			w := httptest.NewRecorder()
			h.UploadChatAttachment(w, r)
			if w.Code != tc.status || (tc.code != "" && !strings.Contains(w.Body.String(), `"code":"`+tc.code+`"`)) {
				t.Fatalf("got %d %s, want %d %s", w.Code, w.Body.String(), tc.status, tc.code)
			}
		})
	}
}

// linkedFiles returns one file per requested message, named after it.
type linkedFiles struct{ AttachmentStore }

func (linkedFiles) MessageAttachments(_ context.Context, ids []string) ([]attachedFile, error) {
	var out []attachedFile
	for _, id := range ids {
		out = append(out, attachedFile{MessageID: id, File: &userfiles.UserFile{ID: "file-" + id, Name: id + ".csv"}})
	}
	return out, nil
}

// The history shows the files code_exec wrote for an answer, but later turns
// read only the user's attachments as text.
func TestFillMessageAttachmentsIncludesAI(t *testing.T) {
	h := &Handler{attachmentFiles: linkedFiles{}}
	rows := []MessageRow{{ID: "q", Role: "user"}, {ID: "a", Role: "ai"}}

	h.fillMessageAttachments(context.Background(), rows)
	for _, r := range rows {
		if len(r.Attachments) != 1 || r.Attachments[0].UserFileID != "file-"+r.ID {
			t.Errorf("%s message: attachments = %+v", r.Role, r.Attachments)
		}
	}

	earlier, err := h.conversationAttachments(context.Background(), rows, nil)
	if err != nil || len(earlier) != 1 || earlier[0].MessageID != "q" {
		t.Errorf("conversationAttachments = %+v, %v; want only the user's file", earlier, err)
	}
}
