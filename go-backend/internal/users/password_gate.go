package users

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
)

// maxPatchBody caps the profile body PasswordChangeGate reads to decide.
const maxPatchBody = 1 << 20

// PasswordChangeGate sends a PATCH /api/users/{id} that changes the caller's
// own password to limited (the handler behind the login failure limiters:
// a wrong current password counts as a failed login, so a caller over that
// budget must be stopped here too) and every other request to plain. A name
// or e-mail edit, or an admin setting someone else's password, is not a
// credential check and must not be refused because other people behind the
// same IP mistyped their logins. It runs after Authenticate.
func PasswordChangeGate(limited, plain http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		viewer := auth.UserFromContext(r.Context())
		if viewer == nil || viewer.ID != r.PathValue("id") {
			plain.ServeHTTP(w, r)
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPatchBody))
		if err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var probe struct {
			Password *string `json:"password"`
		}
		// A body that does not decode goes to plain, whose decoder answers 400.
		if json.Unmarshal(raw, &probe) == nil && probe.Password != nil {
			limited.ServeHTTP(w, r)
			return
		}
		plain.ServeHTTP(w, r)
	})
}
