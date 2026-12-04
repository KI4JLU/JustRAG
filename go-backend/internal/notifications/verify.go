package notifications

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/mailer"
)

// Changing a local account's e-mail address. The account address is where
// notification mail goes; a user changes it only through a confirmation link
// sent to the new address, so a mistyped address never becomes the account's
// and never receives topic titles, file names or error details. The link
// points at the web app (/notifications?settings=profile#verifyEmail=<token>);
// the app posts the token back while the user is signed in, so a
// confirmation always belongs to the account that asked for it. Only local
// accounts change their address here: LDAP and SSO accounts get theirs from
// the login provider at every sign-in.

// tokenBytes is the entropy of a confirmation token.
const tokenBytes = 32

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// maxEmailLen is the longest address accepted (RFC 5321 path limit).
const maxEmailLen = 254

// parseEmail accepts one bare address ("a@b.c", no display name, no
// spaces) and returns it trimmed.
func parseEmail(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxEmailLen || strings.ContainsAny(s, " \t\r\n<>\"") {
		return "", false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || !strings.Contains(s[strings.LastIndexByte(s, '@')+1:], ".") {
		return "", false
	}
	return s, true
}

type emailStateResponse struct {
	// UserID: whose address this is, so a confirmation another tab announces
	// updates only that account's open profile.
	UserID string `json:"userId"`
	// Available: the server can send mail (and so confirmation links).
	Available bool `json:"available"`
	// Email is the account's address ("" when it has none).
	Email string `json:"email"`
	// Pending is the address a confirmation link went to that is not
	// confirmed yet and still valid; absent when there is none.
	Pending string `json:"pending,omitempty"`
	// Changeable: a local account, which changes its address here.
	Changeable bool `json:"changeable"`
}

func (h *Handler) writeEmailState(w http.ResponseWriter, r *http.Request, userID string) {
	ctx := r.Context()
	st, err := h.store.EmailState(ctx, userID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	resp := emailStateResponse{UserID: userID, Available: h.email.available(), Email: st.Email, Changeable: st.Changeable}
	if resp.Available {
		resp.Pending = st.Pending
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, resp)
}

// GetEmail handles GET /api/user/email: the caller's address, a pending
// change and whether they may change it.
func (h *Handler) GetEmail(w http.ResponseWriter, r *http.Request) {
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	h.writeEmailState(w, r, userID)
}

// RequestEmailChange handles POST /api/user/email with {"email": "…"}: it
// mails a confirmation link to that address, which replaces the account's
// once the link is opened. 400 email_invalid, 400 email_unchanged (the
// current address), 403 email_not_changeable (an LDAP or SSO account), 409
// email_unavailable without SMTP, 429 verification_too_soon within a minute
// of the last link, 502 email_send_failed.
func (h *Handler) RequestEmailChange(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, ok := callerID(w, r)
	if !ok {
		return
	}
	if !h.email.available() {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "email_unavailable", "e-mail is not configured")
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	to, ok := parseEmail(body.Email)
	if !ok {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "email_invalid", "not a valid e-mail address")
		return
	}
	st, err := h.store.EmailState(ctx, userID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if !st.Changeable {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusForbidden, "email_not_changeable",
			"the address of this account comes from its login provider")
		return
	}
	if strings.EqualFold(to, st.Email) {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "email_unchanged", "that is the current address")
		return
	}
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("verification token: %w", err))
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if err := h.store.StartVerification(ctx, userID, to, hashToken(token)); err != nil {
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
	link := h.email.PublicURL + "/notifications?settings=profile#verifyEmail=" + url.QueryEscape(token)
	subject := fmt.Sprintf("[%s] Neue E-Mail-Adresse bestätigen", h.email.AppName)
	var b strings.Builder
	b.WriteString("Bitte bestätige, dass dein Konto bei ")
	b.WriteString(h.email.AppName)
	b.WriteString(" diese E-Mail-Adresse verwenden soll:\n\n")
	b.WriteString(link)
	b.WriteString("\n\nDer Link ist 24 Stunden gültig. Öffne ihn im Browser, in dem du angemeldet bist.\n")
	b.WriteString("Wenn du das nicht angefordert hast, ignoriere diese E-Mail; die Adresse deines Kontos bleibt dann unverändert.\n")
	if err := h.email.Mailer.Send(ctx, to, subject, b.String()); err != nil {
		// Stage and SMTP code only: a relay may echo the message, and with
		// it the confirmation link, in its reply text.
		stage, code := mailer.Diagnose(err)
		logctx.From(ctx).Warn("notifications.verification_mail_failed", "smtp_stage", stage, "smtp_code", code)
		// No link reached the address: the profile must not say one did. On
		// its own deadline: the request may be what was cancelled.
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		derr := h.store.DropVerification(dctx, userID, hashToken(token))
		cancel()
		if derr != nil {
			logctx.From(ctx).Warn("notifications.verification_drop_failed", "error", derr)
		}
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadGateway, "email_send_failed", "the confirmation e-mail could not be sent")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ConfirmEmailChange handles POST /api/user/email/confirm with body
// {"token": "…"}: the address the link went to becomes the account's. 200
// with the GET /api/user/email body; 400 verification_invalid for an
// unknown, used, replaced or expired token (or an account that is no longer
// local).
func (h *Handler) ConfirmEmailChange(w http.ResponseWriter, r *http.Request) {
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
	confirmed, err := h.store.ConfirmEmailChange(ctx, userID, hashToken(token))
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if !confirmed {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "verification_invalid", "the confirmation link is invalid or expired")
		return
	}
	h.writeEmailState(w, r, userID)
}
