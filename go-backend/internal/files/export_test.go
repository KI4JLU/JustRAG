package files

import (
	"context"
	"io"
	"strings"

	"github.com/justrag/go-backend/internal/fetcher"
	"github.com/justrag/go-backend/internal/uploadcheck"
)

// SetMaxUploadSizeForTest overrides the transport cap for the duration of a
// test and returns a function that restores the previous value. Test-only —
// kept out of http.go (and thus out of the shipped API surface) via Go's
// export_test.go convention: this file is compiled only for `go test`, so
// files.SetMaxUploadSizeForTest is reachable from the external files_test
// package in tests but does not exist in a production build.
func SetMaxUploadSizeForTest(n int64) (restore func()) {
	old := uploadcheck.MaxUploadSize
	uploadcheck.MaxUploadSize = n
	return func() { uploadcheck.MaxUploadSize = old }
}

// StubFetchForTest replaces the SSRF check and the SSRF-safe fetch with a
// canned response so FetchURL's success path is reachable without network.
// Test-only; returns a restore func.
func StubFetchForTest(body, contentType string) (restore func()) {
	oldV, oldF := validateURL, fetchURL
	validateURL = func(context.Context, string) error { return nil }
	fetchURL = func(context.Context, string) (*fetchURLResponse, error) {
		return &fetchURLResponse{Body: io.NopCloser(strings.NewReader(body)), ContentType: contentType}, nil
	}
	return func() { validateURL, fetchURL = oldV, oldF }
}

// SetTextPreviewMaxExpanded lowers the expanded-archive limit for a test and
// returns the restore function.
func SetTextPreviewMaxExpanded(n uint64) func() {
	prev := textPreviewMaxExpanded
	textPreviewMaxExpanded = n
	return func() { textPreviewMaxExpanded = prev }
}

// SetTextPreviewMaxSheetBytes lowers the spreadsheet size limit of the
// library text preview for a test and returns the restore func.
func SetTextPreviewMaxSheetBytes(n int64) func() {
	old := textPreviewMaxSheetBytes
	textPreviewMaxSheetBytes = n
	return func() { textPreviewMaxSheetBytes = old }
}

// SetTextPreviewMaxText lowers the library preview's text cap for a test and
// returns the restore func.
func SetTextPreviewMaxText(n int) func() {
	old := textPreviewMaxText
	textPreviewMaxText = n
	return func() { textPreviewMaxText = old }
}

// StubPageForTest makes FetchURL receive one extracted page with the given
// status and served media type; text "" is a page nothing was extracted from.
func StubPageForTest(status int, served, text string) (restore func()) {
	oldV, oldP := validateURL, fetchPage
	validateURL = func(context.Context, string) error { return nil }
	fetchPage = func(context.Context, *fetcher.Fetcher, fetchURLRequest) (*fetchedContent, error) {
		if text == "" {
			return &fetchedContent{Title: "Page", Body: []byte("<html></html>"), MimeType: "text/html", Ext: ".html", Status: status, Served: served, NoText: true}, nil
		}
		return &fetchedContent{Title: "Page", Body: []byte(text), MimeType: "text/markdown", Ext: ".md", Status: status, Served: served}, nil
	}
	return func() { validateURL, fetchPage = oldV, oldP }
}

// FetchSyncPageForTest is the web source sync's page fetch.
func FetchSyncPageForTest(ctx context.Context, addr string) (*WebPage, error) {
	return fetchSyncPage(ctx, nil, addr)
}
