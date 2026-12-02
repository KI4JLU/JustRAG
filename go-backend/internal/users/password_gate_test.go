package users_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/users"
)

// Oracle: only a self password change goes through the login limiters; the
// handler behind either branch still gets the whole body.
func TestPasswordChangeGate(t *testing.T) {
	cases := []struct {
		name, viewer, body, want string
	}{
		{"self password change", "u1", `{"password":"new","currentPassword":"old"}`, "limited"},
		{"self name edit", "u1", `{"firstName":"Ann"}`, "plain"},
		{"admin sets another user's password", "admin", `{"password":"new"}`, "plain"},
		{"malformed body", "u1", `{"password":`, "plain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got, gotBody string
			mark := func(name string) http.Handler {
				return http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					got = name
					b, _ := io.ReadAll(r.Body)
					gotBody = string(b)
				})
			}
			mux := http.NewServeMux()
			mux.Handle("PATCH /api/users/{id}", users.PasswordChangeGate(mark("limited"), mark("plain")))
			req := httptest.NewRequest(http.MethodPatch, "/api/users/u1", strings.NewReader(tc.body))
			req = req.WithContext(auth.WithUser(context.Background(), &auth.Claims{ID: tc.viewer, Role: "admin"}))
			mux.ServeHTTP(httptest.NewRecorder(), req)
			if got != tc.want {
				t.Errorf("routed to %q, want %q", got, tc.want)
			}
			if gotBody != tc.body {
				t.Errorf("handler body = %q, want %q", gotBody, tc.body)
			}
		})
	}
}
