package adminusers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/adminusers"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/mailer"
)

// fakeMailer records what it is asked to send; fail, when set, makes every
// send fail with the error it builds from the body.
type fakeMailer struct {
	mu   sync.Mutex
	sent []sentMail
	fail func(body string) error
	// ctxErr and deadline record the context of the last send.
	ctxErr   error
	deadline time.Duration
}

type sentMail struct{ to, subject, body string }

func (f *fakeMailer) Send(ctx context.Context, to, subject, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ctxErr = ctx.Err()
	if d, ok := ctx.Deadline(); ok {
		f.deadline = time.Until(d)
	}
	if f.fail != nil {
		return f.fail(body)
	}
	f.sent = append(f.sent, sentMail{to, subject, body})
	return nil
}

// echoingRelay fails the way a relay can that quotes the message in its
// refusal: the reply text holds the whole body, link included.
func echoingRelay(body string) error {
	return &mailer.Error{Stage: "rcpt to", Err: &textproto.Error{Code: 550, Msg: "rejected: " + body}}
}

// assertSafeLog checks that the failure was logged with its stage and code
// and without the token or the link.
func assertSafeLog(t *testing.T, logs, token string) {
	t.Helper()
	if !strings.Contains(logs, "link mail failed") || !strings.Contains(logs, `smtp_stage="rcpt to"`) || !strings.Contains(logs, "smtp_code=550") {
		t.Errorf("want the failure logged with stage and code: %q", logs)
	}
	if strings.Contains(logs, token) || strings.Contains(logs, "setup-password") || strings.Contains(logs, "rejected") {
		t.Errorf("the log holds the relay's reply, the token or the link: %q", logs)
	}
}

const testPublicURL = "https://rag.example"

// testZone is the zone the mail writes the expiry in: fixed, so the test
// needs no tz database.
var testZone = time.FixedZone("TST", 3*3600)

// newMailEnv is an account env whose handler mails through m (nil: no
// mailer) and reads the app name from cfg.
func newMailEnv(cfg fakeConfig, m *fakeMailer) *accountEnv {
	e := newAccountEnv(cfg)
	lm := adminusers.LinkMail{PublicURL: testPublicURL, Zone: func(context.Context) *time.Location { return testZone }}
	if m != nil {
		lm.Mailer = m
	}
	e.h.SetLinkMail(lm)
	return e
}

// setEmail gives the fixture account id an address.
func (e *accountEnv) setEmail(id, email string) {
	for i := range e.store.users {
		if e.store.users[i].ID == id {
			e.store.users[i].Email = &email
		}
	}
}

// captureLogs sends logctx's output to the returned buffer for the test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })
	return &buf
}

func (e *accountEnv) mailAudits() int {
	n := 0
	for _, c := range e.store.auditCalls {
		if c.action == "user.password_link_mail" {
			n++
		}
	}
	return n
}

// Oracle: GET /api/admin/users/mail-status reports mail as available only
// with a mailer and a public URL for the link (as notification mail does).
func TestLinkMailStatus(t *testing.T) {
	cases := []struct {
		name   string
		mail   adminusers.LinkMail
		expect bool
	}{
		{"mailer and url", adminusers.LinkMail{Mailer: &fakeMailer{}, PublicURL: testPublicURL}, true},
		{"no mailer", adminusers.LinkMail{PublicURL: testPublicURL}, false},
		{"no public url", adminusers.LinkMail{Mailer: &fakeMailer{}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newAccountEnv(nil)
			e.h.SetLinkMail(tc.mail)
			rr := do(e.h.LinkMailStatus, http.MethodGet, "/api/admin/users/mail-status", "", callerAdminID, auth.RoleAdmin, "")
			var resp struct {
				Available bool `json:"available"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || rr.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s, err %v", rr.Code, rr.Body, err)
			}
			if resp.Available != tc.expect {
				t.Errorf("available = %v, want %v", resp.Available, tc.expect)
			}
		})
	}
}

type createResp struct {
	User         adminusers.UserListRow `json:"user"`
	PasswordLink struct {
		Token     string    `json:"token"`
		Purpose   string    `json:"purpose"`
		ExpiresAt time.Time `json:"expiresAt"`
	} `json:"passwordLink"`
	Email *struct {
		Sent bool   `json:"sent"`
		To   string `json:"to"`
		Code string `json:"code"`
	} `json:"email"`
}

// Oracle: the issue — with sendEmail the setup link goes to the new
// account's address, in one mail German first, then English, with the link,
// its expiry and the app name; a mail that cannot be sent at all is refused
// before the account exists; a failed delivery keeps account and link and
// reports email_send_failed.
func TestCreateUserSendEmail(t *testing.T) {
	names := fakeConfig{"institution_name": "Uni", "system_name": "Chat"}

	t.Run("sends the setup link", func(t *testing.T) {
		m := &fakeMailer{}
		e := newMailEnv(names, m)
		rr := do(e.h.CreateUser, http.MethodPost, "/api/admin/users", "", callerAdminID, auth.RoleAdmin,
			`{"username":"jdoe","firstName":"Jane","email":" jane@example.org ","role":"user","sendEmail":true}`)
		if rr.Code != http.StatusCreated {
			t.Fatalf("status = %d: %s", rr.Code, rr.Body)
		}
		var resp createResp
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Email == nil || !resp.Email.Sent || resp.Email.Code != "" || resp.Email.To != "jane@example.org" {
			t.Fatalf("email = %+v, want sent to jane@example.org", resp.Email)
		}
		if resp.PasswordLink.Token == "" {
			t.Fatal("the answer must still carry the link")
		}
		if len(m.sent) != 1 {
			t.Fatalf("sent %d mails, want 1", len(m.sent))
		}
		got := m.sent[0]
		if got.to != "jane@example.org" {
			t.Errorf("to = %q", got.to)
		}
		if got.subject != "[Uni Chat] Konto einrichten / Set up your account" {
			t.Errorf("subject = %q", got.subject)
		}
		link := testPublicURL + "/setup-password#token=" + resp.PasswordLink.Token
		de, en := strings.Index(got.body, "Hallo Jane,"), strings.Index(got.body, "Hello Jane,")
		if de < 0 || en < 0 || de > en {
			t.Errorf("want German first, then English:\n%s", got.body)
		}
		expiry := resp.PasswordLink.ExpiresAt.In(testZone)
		for _, want := range []string{
			link, "Uni Chat", "jdoe",
			expiry.Format("02.01.2006, 15:04 Uhr") + " (TST)",
			expiry.Format("2 January 2006, 15:04") + " (TST)",
		} {
			if !strings.Contains(got.body, want) {
				t.Errorf("body lacks %q:\n%s", want, got.body)
			}
		}
		if strings.Count(got.body, link) != 2 {
			t.Errorf("want the link once per language:\n%s", got.body)
		}
		if e.mailAudits() != 1 {
			t.Errorf("audit calls = %+v, want one user.password_link_mail", e.store.auditCalls)
		}
	})

	refused := []struct {
		name       string
		mailer     *fakeMailer
		body       string
		wantStatus int
		wantCode   string
	}{
		{"no mail server", nil, `{"username":"jdoe","email":"jane@example.org","role":"user","sendEmail":true}`, 409, "email_unavailable"},
		{"no address", &fakeMailer{}, `{"username":"jdoe","role":"user","sendEmail":true}`, 400, "account_no_email"},
		{"blank address", &fakeMailer{}, `{"username":"jdoe","email":"  ","role":"user","sendEmail":true}`, 400, "account_no_email"},
		{"two addresses", &fakeMailer{}, `{"username":"jdoe","email":"jane@example.org, joe@example.org","role":"user","sendEmail":true}`, 400, "email_invalid"},
		// The mail's coded check runs before the profile check, which would answer without a code.
		{"address without at", &fakeMailer{}, `{"username":"jdoe","email":"nope","role":"user","sendEmail":true}`, 400, "email_invalid"},
		{"address over 254 bytes", &fakeMailer{}, `{"username":"jdoe","email":"` + strings.Repeat("a", 243) + `@example.org","role":"user","sendEmail":true}`, 400, "email_invalid"},
	}
	for _, tc := range refused {
		t.Run(tc.name+" is refused before the account exists", func(t *testing.T) {
			e := newMailEnv(nil, tc.mailer)
			rr := do(e.h.CreateUser, http.MethodPost, "/api/admin/users", "", callerAdminID, auth.RoleAdmin, tc.body)
			if rr.Code != tc.wantStatus || errorCode(t, rr) != tc.wantCode {
				t.Fatalf("got %d %q, want %d %q: %s", rr.Code, errorCode(t, rr), tc.wantStatus, tc.wantCode, rr.Body)
			}
			if e.store.created != nil {
				t.Error("a refused create reached the store")
			}
		})
	}

	t.Run("a failed delivery keeps account and link, and logs no token", func(t *testing.T) {
		logs := captureLogs(t)
		m := &fakeMailer{fail: echoingRelay}
		e := newMailEnv(nil, m)
		rr := do(e.h.CreateUser, http.MethodPost, "/api/admin/users", "", callerAdminID, auth.RoleAdmin,
			`{"username":"jdoe","email":"jane@example.org","role":"user","sendEmail":true}`)
		if rr.Code != http.StatusCreated {
			t.Fatalf("status = %d: %s", rr.Code, rr.Body)
		}
		var resp createResp
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if e.store.created == nil || resp.PasswordLink.Token == "" {
			t.Fatal("the account and its link must survive a failed mail")
		}
		if resp.Email == nil || resp.Email.Sent || resp.Email.Code != "email_send_failed" {
			t.Errorf("email = %+v, want sent=false code=email_send_failed", resp.Email)
		}
		if e.mailAudits() != 0 {
			t.Error("an unsent mail must not be audited as mailed")
		}
		assertSafeLog(t, logs.String(), resp.PasswordLink.Token)
	})

	t.Run("the mail outlives a cancelled request, within its own deadline", func(t *testing.T) {
		m := &fakeMailer{}
		e := newMailEnv(nil, m)
		req := httptest.NewRequest(http.MethodPost, "/api/admin/users",
			strings.NewReader(`{"username":"jdoe","email":"jane@example.org","role":"user","sendEmail":true}`))
		req = injectUser(req, callerAdminID, auth.RoleAdmin)
		ctx, cancel := context.WithCancel(req.Context())
		cancel()
		rr := httptest.NewRecorder()
		e.h.CreateUser(rr, req.WithContext(ctx))
		if rr.Code != http.StatusCreated || len(m.sent) != 1 {
			t.Fatalf("status = %d, sent %d: %s", rr.Code, len(m.sent), rr.Body)
		}
		if m.ctxErr != nil || m.deadline <= 0 || m.deadline > 20*time.Second {
			t.Errorf("send ctx err %v, deadline in %v; want live, at most 20s", m.ctxErr, m.deadline)
		}
	})

	t.Run("without sendEmail nothing is mailed", func(t *testing.T) {
		m := &fakeMailer{}
		e := newMailEnv(nil, m)
		rr := do(e.h.CreateUser, http.MethodPost, "/api/admin/users", "", callerAdminID, auth.RoleAdmin,
			`{"username":"jdoe","email":"jane@example.org","role":"user"}`)
		if rr.Code != http.StatusCreated {
			t.Fatalf("status = %d: %s", rr.Code, rr.Body)
		}
		if len(m.sent) != 0 || strings.Contains(rr.Body.String(), `"email":{`) {
			t.Errorf("sent %d mails, body %s; want none and no email field", len(m.sent), rr.Body)
		}
	})
}

// Oracle: the issue and API.md — POST …/password-link/email mails the
// account's open link the token belongs to, to the account's address, under
// the rules of issuing a link; it issues nothing new, so the admin's copy
// stays valid; a failed delivery is 502 email_send_failed and leaves the link
// open.
func TestMailPasswordLink(t *testing.T) {
	const token = "tok-secret-123"
	open := adminusers.PasswordLinkState{Purpose: localauth.PurposeReset, ExpiresAt: time.Now().Add(time.Hour).UTC()}
	setup := func(m *fakeMailer, withMailer bool) *accountEnv {
		var e *accountEnv
		if withMailer {
			e = newMailEnv(nil, m)
		} else {
			e = newMailEnv(nil, nil)
		}
		e.setEmail(userID, "alice@example.org")
		e.setEmail(adminID, "root2@example.org")
		e.setEmail(disabledID, "gone@example.org")
		e.store.openLinks = map[string]adminusers.PasswordLinkState{
			userID + ":" + localauth.HashToken(token):     open,
			adminID + ":" + localauth.HashToken(token):    open,
			disabledID + ":" + localauth.HashToken(token): open,
			newID + ":" + localauth.HashToken(token):      open,
		}
		return e
	}
	body := `{"token":"` + token + `"}`

	t.Run("mails the open link and issues nothing", func(t *testing.T) {
		m := &fakeMailer{}
		e := setup(m, true)
		rr := do(e.h.MailPasswordLink, http.MethodPost, "/", userID, callerAdminID, auth.RoleAdmin, body)
		if rr.Code != http.StatusOK || strings.TrimSpace(rr.Body.String()) != `{"to":"alice@example.org"}` {
			t.Fatalf("got %d %s, want 200 with the recipient", rr.Code, rr.Body)
		}
		if len(m.sent) != 1 || m.sent[0].to != "alice@example.org" {
			t.Fatalf("sent = %+v, want one mail to alice@example.org", m.sent)
		}
		if !strings.Contains(m.sent[0].body, testPublicURL+"/setup-password#token="+token) ||
			!strings.Contains(m.sent[0].subject, "Passwort zurücksetzen / Reset your password") {
			t.Errorf("mail = %+v, want the reset link", m.sent[0])
		}
		if len(e.store.links) != 0 {
			t.Error("mailing must not issue a new link")
		}
		if e.mailAudits() != 1 {
			t.Errorf("audit calls = %+v, want one user.password_link_mail", e.store.auditCalls)
		}
	})

	cases := []struct {
		name       string
		withMailer bool
		target     string
		callerID   string
		callerRole string
		body       string
		wantStatus int
		wantCode   string
	}{
		{"no mail server", false, userID, callerAdminID, auth.RoleAdmin, body, 409, "email_unavailable"},
		{"no address", true, newID, callerAdminID, auth.RoleAdmin, body, 409, "account_no_email"},
		{"stale token", true, userID, callerAdminID, auth.RoleAdmin, `{"token":"other"}`, 409, "password_link_stale"},
		// The link is checked before the address: a spent link is stale even without an address.
		{"stale token, no address", true, newID, callerAdminID, auth.RoleAdmin, `{"token":"other"}`, 409, "password_link_stale"},
		{"missing token", true, userID, callerAdminID, auth.RoleAdmin, `{}`, 400, ""},
		{"admin on an admin account", true, adminID, callerAdminID, auth.RoleAdmin, body, 403, ""},
		{"disabled account", true, disabledID, callerAdminID, auth.RoleAdmin, body, 409, "account_disabled"},
		{"ldap account", true, ldapID, callerAdminID, auth.RoleAdmin, body, 409, "not_local_account"},
		{"missing account", true, missingID, callerAdminID, auth.RoleAdmin, body, 404, ""},
		{"own account", true, userID, userID, auth.RoleAdmin, body, 403, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &fakeMailer{}
			e := setup(m, tc.withMailer)
			rr := do(e.h.MailPasswordLink, http.MethodPost, "/", tc.target, tc.callerID, tc.callerRole, tc.body)
			if rr.Code != tc.wantStatus || errorCode(t, rr) != tc.wantCode {
				t.Fatalf("got %d %q, want %d %q: %s", rr.Code, errorCode(t, rr), tc.wantStatus, tc.wantCode, rr.Body)
			}
			if len(m.sent) != 0 {
				t.Error("a refused request sent mail")
			}
		})
	}

	t.Run("local login off: only a superadmin's account", func(t *testing.T) {
		m := &fakeMailer{}
		e := newMailEnv(fakeConfig{localauth.EnabledKey: "false"}, m)
		e.setEmail(userID, "alice@example.org")
		rr := do(e.h.MailPasswordLink, http.MethodPost, "/", userID, callerSuperID, auth.RoleSuperAdmin, body)
		if rr.Code != http.StatusConflict || errorCode(t, rr) != "local_auth_disabled" {
			t.Fatalf("got %d %q: %s", rr.Code, errorCode(t, rr), rr.Body)
		}
	})

	t.Run("a failed delivery is 502 and logs no token", func(t *testing.T) {
		logs := captureLogs(t)
		m := &fakeMailer{fail: echoingRelay}
		e := setup(m, true)
		rr := do(e.h.MailPasswordLink, http.MethodPost, "/", userID, callerAdminID, auth.RoleAdmin, body)
		if rr.Code != http.StatusBadGateway || errorCode(t, rr) != "email_send_failed" {
			t.Fatalf("got %d %q: %s", rr.Code, errorCode(t, rr), rr.Body)
		}
		if e.mailAudits() != 0 {
			t.Error("an unsent mail must not be audited as mailed")
		}
		assertSafeLog(t, logs.String(), token)
	})
}
