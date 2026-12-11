package chat

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/userfiles"
)

// slowTextProvider stands in for a Docling parse that takes a while.
type slowTextProvider struct{ delay time.Duration }

func (p slowTextProvider) Text(context.Context, *userfiles.UserFile) (*parser.ParseResult, error) {
	time.Sleep(p.delay)
	return nil, ErrUnparseable
}

// The upload parses the file before it answers; with Docling that can take
// longer than the server's global WriteTimeout. The answer must still reach
// the client instead of the connection being dropped.
func TestUploadChatAttachment_OutlivesServerWriteTimeout(t *testing.T) {
	const own = "11111111-1111-1111-1111-111111111111"
	h := &Handler{
		attachmentFiles: &PGStore{}, attachIngester: fakeIngester{}, attachDeleter: fakeDeleter{},
		attachLimits: fakeAttachLimits{}, libraryFiles: ownFileGetter{id: own},
		libraryText: slowTextProvider{delay: 300 * time.Millisecond},
		aiResolver:  &ai.ConfigResolver{}, attachTokens: newAttachmentTokenCounter(),
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", "33333333-3333-3333-3333-333333333333")
		h.UploadChatAttachment(w, r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: "u"})))
	}))
	srv.Config.WriteTimeout = 100 * time.Millisecond
	srv.Start()
	defer srv.Close()

	resp, err := http.Post(srv.URL, "application/json", strings.NewReader(`{"userFileId":"`+own+`"}`))
	if err != nil {
		t.Fatalf("connection dropped: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d %s, want 422", resp.StatusCode, body)
	}
}
