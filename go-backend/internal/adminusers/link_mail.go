package adminusers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbbehavior"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/mailer"
)

// Mailing setup and reset links. The mail goes out inside the admin's
// request, not as a job: the admin learns at once whether it arrived at the
// mail server and keeps the link to copy when it did not, and the token never
// sits in a job queue (only its hash is stored anywhere). The send is
// detached from the request with its own deadline, so an account created
// with "send invitation" still gets its mail when the admin's tab closes.

// LinkMail configures mailing setup and reset links (SetLinkMail).
type LinkMail struct {
	// Mailer sends the mail; nil means the server sends no mail.
	Mailer mailer.Mailer
	// PublicURL is the web app's base URL the link points at, without a
	// trailing slash.
	PublicURL string
	// Zone returns the time zone the expiry is written in, per mail; nil
	// (or a nil answer) is UTC.
	Zone func(ctx context.Context) *time.Location
}

// available reports whether a link can be mailed: a mailer and a base URL.
func (m LinkMail) available() bool { return m.Mailer != nil && m.PublicURL != "" }

// SetLinkMail configures mailing setup and reset links.
func (h *Handler) SetLinkMail(m LinkMail) {
	h.mail = m
}

// linkMailTimeout bounds one link mail, the audit row after it included. It
// is shorter than the mailer's own bound: the admin waits for it.
const linkMailTimeout = 20 * time.Second

// linkMailAction is the audit action of a mailed link, next to
// user.password_link (issued) and user.create.
const linkMailAction = "user.password_link_mail"

var (
	errMailUnavailable = refuse(http.StatusConflict, "email_unavailable", "the server sends no e-mail")
	errLinkStale       = refuse(http.StatusConflict, "password_link_stale",
		"this link is no longer open: it was used or replaced, or it expired")
	errMailFailed = refuse(http.StatusBadGateway, "email_send_failed", "the e-mail could not be sent")
)

// maxEmailBytes is the longest address a link is mailed to (the RFC 5321
// path limit, as for an account's own address change).
const maxEmailBytes = 254

// mailAddress returns the address a link goes to: one bare address, or a
// refusal with status (400 for a request body, 409 for a stored address).
func mailAddress(email *string, status int) (string, error) {
	if email == nil || strings.TrimSpace(*email) == "" {
		return "", refuse(status, "account_no_email", "the account has no e-mail address")
	}
	s := strings.TrimSpace(*email)
	if len(s) > maxEmailBytes {
		return "", refuse(status, "email_invalid", "the e-mail address is longer than 254 bytes")
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s {
		return "", refuse(status, "email_invalid", "the account's e-mail address is not one valid address")
	}
	return s, nil
}

// linkMailResult reports the mail a create asked for.
type linkMailResult struct {
	Sent bool `json:"sent"`
	// To is the address the mail went to, when it was sent.
	To string `json:"to,omitempty"`
	// Code is the error code when the mail was not sent (email_send_failed).
	Code string `json:"code,omitempty"`
}

// mailLinkResponse is the answer of POST …/password-link/email.
type mailLinkResponse struct {
	// To is the address the mail went to.
	To string `json:"to"`
}

// mailLink sends the link of token to addr and writes the audit row. Its
// work — the name and zone settings, the delivery, the audit row — runs on
// one context detached from the request and bounded by linkMailTimeout: the
// account and link exist already, and the admin asked for the mail. The
// error is the mailer's; only its stage and SMTP code are logged, never its
// text, since a relay may echo the message (the link) in its reply.
func (h *Handler) mailLink(ctx context.Context, operatorID string, u *UserListRow, addr, token string, link PasswordLinkState) error {
	mctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), linkMailTimeout)
	defer cancel()

	// The app name as the app shell shows it: the institution_name and
	// system_name settings, else APP_NAME_PREFIX / APP_NAME_PRODUCT.
	appName := kbbehavior.ReadNames(mctx, h.config).AppName()
	loc := time.UTC
	if h.mail.Zone != nil {
		if z := h.mail.Zone(mctx); z != nil {
			loc = z
		}
	}
	name := u.Username
	if u.FirstName != nil && strings.TrimSpace(*u.FirstName) != "" {
		name = *u.FirstName
	}
	subject, body := renderLinkMail(linkMailContent{
		AppName:   appName,
		Name:      name,
		Username:  u.Username,
		Purpose:   link.Purpose,
		URL:       h.mail.PublicURL + "/setup-password#token=" + url.QueryEscape(token),
		ExpiresAt: link.ExpiresAt.In(loc),
	})

	if err := h.mail.Mailer.Send(mctx, addr, subject, body); err != nil {
		stage, code := mailer.Diagnose(err)
		logctx.From(ctx).WarnContext(ctx, "adminusers: link mail failed",
			"user_id", u.ID, "purpose", link.Purpose, "smtp_stage", stage, "smtp_code", code)
		return err
	}
	if err := h.store.LogAuditAction(mctx, operatorID, linkMailAction, "user", u.ID,
		map[string]string{"purpose": link.Purpose, "to": addr}); err != nil {
		// The mail is out; a missing audit row must not report it as failed.
		logctx.From(ctx).WarnContext(ctx, "adminusers: audit of link mail failed", "user_id", u.ID, "error", err)
	}
	return nil
}

// linkMailContent is what a link mail says.
type linkMailContent struct {
	AppName   string
	Name      string // first name, else the username
	Username  string
	Purpose   string // localauth.PurposeSetup or PurposeReset
	URL       string
	ExpiresAt time.Time // in the zone the mail names
}

// renderLinkMail returns the subject and plain-text body of a link mail. A
// user's language choice lives only in their browser, so the mail is German
// first, then English. Values are inserted as plain text on one line each.
func renderLinkMail(c linkMailContent) (subject, body string) {
	name, username, app := oneLine(c.Name), oneLine(c.Username), oneLine(c.AppName)
	deDate := c.ExpiresAt.Format("02.01.2006, 15:04 Uhr (MST)")
	enDate := c.ExpiresAt.Format("2 January 2006, 15:04 (MST)")

	var b strings.Builder
	line := func(format string, args ...any) {
		fmt.Fprintf(&b, format, args...)
		b.WriteString("\n")
	}
	line("(English version below)")
	line("")
	line("Hallo %s,", name)
	line("")
	if c.Purpose == localauth.PurposeReset {
		subject = "Passwort zurücksetzen / Reset your password"
		line("für dein Konto %s bei %s wurde ein Link zum Zurücksetzen des Passworts erstellt.", username, app)
		line("Lege dein neues Passwort über diesen Link fest:")
	} else {
		subject = "Konto einrichten / Set up your account"
		line("für dich wurde ein Konto bei %s angelegt. Dein Benutzername ist %s.", app, username)
		line("Lege dein Passwort über diesen Link fest:")
	}
	line("")
	line("%s", c.URL)
	line("")
	line("Der Link gilt bis %s und lässt sich einmal verwenden.", deDate)
	if c.Purpose == localauth.PurposeReset {
		line("Dein bisheriges Passwort gilt weiter, bis du ein neues festlegst. Wenn du das nicht erwartet hast, wende dich an die Administration.")
	} else {
		line("Wenn du kein Konto erwartet hast, ignoriere diese E-Mail.")
	}
	line("")
	line("----")
	line("")
	line("Hello %s,", name)
	line("")
	if c.Purpose == localauth.PurposeReset {
		line("a link to reset the password of your account %s at %s was created.", username, app)
		line("Set your new password with this link:")
	} else {
		line("an account at %s was created for you. Your username is %s.", app, username)
		line("Set your password with this link:")
	}
	line("")
	line("%s", c.URL)
	line("")
	line("The link is valid until %s and works once.", enDate)
	if c.Purpose == localauth.PurposeReset {
		line("Your current password stays valid until you set a new one. If you did not expect this, contact the administrators.")
	} else {
		line("If you did not expect an account, ignore this e-mail.")
	}
	return "[" + app + "] " + subject, b.String()
}

// oneLine joins s onto one line with single spaces.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// linkMailStatusResponse is the answer of GET /api/admin/users/mail-status.
type linkMailStatusResponse struct {
	// Available: setup and reset links can be mailed.
	Available bool `json:"available"`
}

// LinkMailStatus handles GET /api/admin/users/mail-status: whether the
// server can mail setup and reset links (SMTP and a public URL are set up).
func (h *Handler) LinkMailStatus(w http.ResponseWriter, r *http.Request) {
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, linkMailStatusResponse{Available: h.mail.available()})
}

// MailPasswordLink handles POST /api/admin/users/{id}/password-link/email
// with {"token": "…"}: it mails the account's open link, the one token
// belongs to, to the account's address, and answers {"to": address}.
// Nothing new is issued, so a copy of
// the link the admin already has stays valid. The account must still be one
// the caller may issue a link for.
func (h *Handler) MailPasswordLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, id, ok := requestTarget(w, r)
	if !ok {
		return
	}
	if caller.ID == id {
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "change your own password in your settings")
		return
	}
	if !h.mail.available() {
		writeAccountError(ctx, w, errMailUnavailable)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	token := strings.TrimSpace(body.Token)
	if token == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "token is required")
		return
	}
	localOn, err := localauth.Enabled(ctx, h.config)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	u, err := h.store.GetUserByID(ctx, id)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if err := linkHolder(caller, localOn)(u); err != nil {
		writeAccountError(ctx, w, err)
		return
	}
	// The link first: a spent link is stale whatever the address, and the
	// view offers a new link then rather than an address fix.
	link, err := h.store.OpenPasswordLink(ctx, id, localauth.HashToken(token))
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if link == nil {
		writeAccountError(ctx, w, errLinkStale)
		return
	}
	addr, err := mailAddress(u.Email, http.StatusConflict)
	if err != nil {
		writeAccountError(ctx, w, err)
		return
	}
	if err := h.mailLink(ctx, caller.ID, u, addr, token, *link); err != nil {
		writeAccountError(ctx, w, errMailFailed)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, mailLinkResponse{To: addr})
}
