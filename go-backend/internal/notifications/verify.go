package notifications

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
)

// Double opt-in for notification e-mail. Mail goes to an address only after
// its owner opened a confirmation link sent to it, so a mistyped address
// never receives topic titles, file names or error details. The link points
// at the web app (/notifications#verifyEmail=<token>); the app posts the
// token back while the user is signed in, so a confirmation always belongs
// to the account that asked for it.

// tokenBytes is the entropy of a confirmation token.
const tokenBytes = 32

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// SendVerification handles POST /api/notifications/email-verification: it
// mails a confirmation link to the caller's current address. 409
// email_unavailable without SMTP or an address, 429
// verification_too_soon within a minute of the last mail.
func (h *Handler) SendVerification(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	if h.email.Mailer == nil || h.email.PublicURL == "" {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "email_unavailable", "notification e-mail is not configured")
		return
	}
	st, err := h.store.EmailState(ctx, userID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if st.Email == "" {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "email_unavailable", "your account has no e-mail address")
		return
	}
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("verification token: %w", err))
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if err := h.store.StartVerification(ctx, userID, st.Email, hashToken(token)); err != nil {
		if errors.Is(err, ErrTooSoon) {
			httputil.WriteCodedErrorCtx(ctx, w, http.StatusTooManyRequests, "verification_too_soon",
				"a confirmation e-mail was sent less than a minute ago")
			return
		}
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	// In the fragment, not the query: a fragment never reaches the server or a
	// proxy access log; the web app reads it and posts it back.
	link := h.email.PublicURL + "/notifications#verifyEmail=" + url.QueryEscape(token)
	subject := fmt.Sprintf("[%s] E-Mail-Adresse für Benachrichtigungen bestätigen", h.email.AppName)
	var b strings.Builder
	b.WriteString("Bitte bestätige, dass Benachrichtigungen von ")
	b.WriteString(h.email.AppName)
	b.WriteString(" an diese Adresse gesendet werden dürfen:\n\n")
	b.WriteString(link)
	b.WriteString("\n\nDer Link ist 24 Stunden gültig. Öffne ihn im Browser, in dem du angemeldet bist.\n")
	b.WriteString("Wenn du das nicht angefordert hast, ignoriere diese E-Mail; es werden dann keine Benachrichtigungen an diese Adresse gesendet.\n")
	if err := h.email.Mailer.Send(ctx, st.Email, subject, b.String()); err != nil {
		logctx.From(ctx).Warn("notifications.verification_mail_failed", "error", err)
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadGateway, "email_send_failed", "the confirmation e-mail could not be sent")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ConfirmVerification handles POST /api/notifications/email-verification/confirm
// with body {"token": "…"}. 200 with the preferences body on success; 400
// verification_invalid for an unknown, used or expired token, or one sent to
// an address the account no longer has.
func (h *Handler) ConfirmVerification(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	token := strings.TrimSpace(body.Token)
	if token == "" {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "verification_invalid", "the confirmation link is invalid or expired")
		return
	}
	confirmed, err := h.store.ConfirmVerification(ctx, userID, hashToken(token))
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if !confirmed {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "verification_invalid", "the confirmation link is invalid or expired")
		return
	}
	h.writePreferences(w, r, userID)
}
