package httputil

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// Oracle: the route answers a refusal's own status, code and message, also
// when it is wrapped; the cause and any other error's secrets stay out.
func TestWriteServiceErrorCtx(t *testing.T) {
	cause := errors.New("pq: password leaked")
	for name, tc := range map[string]struct {
		err    error
		status int
		body   string
	}{
		"plain":   {&PublicError{Status: 409, Msg: "taken", Err: cause}, 409, `{"error":"taken"}`},
		"coded":   {&PublicError{Status: 403, Code: "no", Msg: "refused"}, 403, `{"error":"refused","code":"no"}`},
		"wrapped": {fmt.Errorf("outer: %w", &PublicError{Status: 404, Msg: "gone"}), 404, `{"error":"gone"}`},
		"500":     {&PublicError{Status: 500, Msg: "failed", Err: cause}, 500, `{"error":"failed"}`},
	} {
		rr := httptest.NewRecorder()
		WriteServiceErrorCtx(t.Context(), rr, tc.err)
		if got := strings.TrimSpace(rr.Body.String()); rr.Code != tc.status || got != tc.body {
			t.Errorf("%s: %d %s, want %d %s", name, rr.Code, got, tc.status, tc.body)
		}
	}
	rr := httptest.NewRecorder()
	WriteServiceErrorCtx(t.Context(), rr, cause)
	if rr.Code != 500 || strings.Contains(rr.Body.String(), "leaked") {
		t.Errorf("unknown error: %d %s", rr.Code, rr.Body.String())
	}
}
