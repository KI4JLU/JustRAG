package adminusers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/logctx"
)

// ErrUsernameTaken is returned when a username already exists in any letter
// case.
var ErrUsernameTaken = errors.New("username taken")

// ErrUsernameReserved is returned for a username a local account must not
// take: a seed account's (the next migrate would overwrite it) or one with
// pending KB invitations (those wait for that directory user's first login).
var ErrUsernameReserved = errors.New("username reserved")

// NewLocalUser is a local account an admin creates.
type NewLocalUser struct {
	Username  string
	FirstName *string
	LastName  *string
	Email     *string
	Role      string
}

// NewPasswordLink is a setup or reset link to store; only its hash is kept.
type NewPasswordLink struct {
	TokenHash string
	Purpose   string
	ExpiresAt time.Time
}

// AccountUpdate carries the account fields to change; nil leaves a field as
// it is, "" clears a name or the email.
type AccountUpdate struct {
	Username  *string `json:"username"`
	FirstName *string `json:"firstName"`
	LastName  *string `json:"lastName"`
	Email     *string `json:"email"`
}

// diff is the audit record of upd applied to before.
func (upd AccountUpdate) diff(before *UserListRow) map[string]any {
	d := map[string]any{}
	add := func(field string, old *string, next *string) {
		if next == nil {
			return
		}
		var from string
		if old != nil {
			from = *old
		}
		if from != *next {
			d[field] = map[string]string{"from": from, "to": *next}
		}
	}
	add("username", &before.Username, upd.Username)
	add("firstName", before.FirstName, upd.FirstName)
	add("lastName", before.LastName, upd.LastName)
	add("email", before.Email, upd.Email)
	return d
}

// usernamePattern is what a new local username may look like: the login
// accepts 3 to 50 bytes, and plain ASCII keeps names unambiguous.
var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{2,49}$`)

// maxNameRunes matches the varchar(255) name and email columns.
const maxNameRunes = 255

// refusal is a request an account route turns down.
type refusal struct {
	status int
	code   string
	msg    string
}

func (e *refusal) Error() string { return e.msg }

func refuse(status int, code, msg string) *refusal { return &refusal{status, code, msg} }

var (
	errUserNotFound  = refuse(http.StatusNotFound, "", "user not found")
	errNotLocal      = refuse(http.StatusConflict, "not_local_account", "only a local account has a password, username and name managed here")
	errLocalOff      = refuse(http.StatusConflict, "local_auth_disabled", "local login is switched off")
	errNotManager    = refuse(http.StatusForbidden, "", "only a superadmin can manage an admin or superadmin account")
	errSelf          = refuse(http.StatusForbidden, "", "cannot disable own account")
	errSystemAccount = refuse(http.StatusConflict, "system_account",
		"a system account is managed by the deployment (cmd/migrate), not here")
)

// writeAccountError answers err from an account route.
func writeAccountError(ctx context.Context, w http.ResponseWriter, err error) {
	var ref *refusal
	switch {
	case errors.As(err, &ref):
		if ref.code != "" {
			httputil.WriteCodedErrorCtx(ctx, w, ref.status, ref.code, ref.msg)
			return
		}
		httputil.WriteErrorCtx(ctx, w, ref.status, ref.msg)
	case errors.Is(err, ErrUsernameTaken):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "username_taken", "username is taken")
	case errors.Is(err, ErrUsernameReserved):
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "username_reserved", "username is reserved")
	case errors.Is(err, errRevokeSessions):
		logctx.From(ctx).ErrorContext(ctx, "adminusers: revoke sessions failed", "error", err)
		httputil.WriteErrorCtx(ctx, w, http.StatusServiceUnavailable, "could not end the account's sessions, nothing changed")
	default:
		httputil.WriteInternalErrorCtx(ctx, w, err)
	}
}

// errRevokeSessions marks a change rolled back because the account's
// sessions could not be revoked.
var errRevokeSessions = errors.New("revoke sessions")

// revokeSessions ends every session of u; the error rolls the change back.
func (h *Handler) revokeSessions(ctx context.Context, u *UserListRow) error {
	if h.blacklist == nil {
		return nil
	}
	if err := h.blacklist.RevokeUserTokens(ctx, u.ID); err != nil {
		return fmt.Errorf("%w: %w", errRevokeSessions, err)
	}
	return nil
}

// revokeAgain repeats the revocation after the commit, for a login that read
// the row just before it. Best effort: the change is committed either way.
func (h *Handler) revokeAgain(ctx context.Context, id string) {
	if h.blacklist == nil {
		return
	}
	if err := h.blacklist.RevokeUserTokens(ctx, id); err != nil {
		logctx.From(ctx).WarnContext(ctx, "adminusers: post-commit revoke failed", "error", err, "user_id", id)
	}
}

// managedTarget is the check every account route runs on the locked row.
func managedTarget(caller *auth.Claims, localOnly bool) func(*UserListRow) error {
	return func(u *UserListRow) error {
		if u == nil {
			return errUserNotFound
		}
		if !auth.CanManageAccount(caller.Role, u.Role) {
			return errNotManager
		}
		if localOnly && u.AuthMethod != "local" {
			return errNotLocal
		}
		return nil
	}
}

// notSystem adds to check that the account is not a system account
// (localauth.IsSystemAccount), for the routes a system account refuses.
func notSystem(check func(*UserListRow) error) func(*UserListRow) error {
	return func(u *UserListRow) error {
		if err := check(u); err != nil {
			return err
		}
		if localauth.IsSystemAccount(u.Username, u.AuthMethod) {
			return errSystemAccount
		}
		return nil
	}
}

// linkHolder is the check for an account that gets a setup or reset link
// (issued or mailed): a local, non-system account the caller manages, not
// disabled, while local login is on — a superadmin's account keeps local
// login when it is switched off.
func linkHolder(caller *auth.Claims, localOn bool) func(*UserListRow) error {
	base := notSystem(managedTarget(caller, true))
	return func(u *UserListRow) error {
		if err := base(u); err != nil {
			return err
		}
		if u.DisabledAt != nil {
			return refuse(http.StatusConflict, "account_disabled", "enable the account first")
		}
		if !localOn && u.Role != auth.RoleSuperAdmin {
			return errLocalOff
		}
		return nil
	}
}

// requestTarget returns the caller and the parsed path id, or answers the
// request itself and returns ok=false.
func requestTarget(w http.ResponseWriter, r *http.Request) (caller *auth.Claims, id string, ok bool) {
	ctx := r.Context()
	caller = auth.UserFromContext(ctx)
	if caller == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return nil, "", false
	}
	parsed, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid id")
		return nil, "", false
	}
	return caller, parsed.String(), true
}

// newLink makes a fresh link of purpose; token is the secret for the URL.
func newLink(purpose string) (token string, link NewPasswordLink, err error) {
	token, hash, err := localauth.NewToken()
	if err != nil {
		return "", NewPasswordLink{}, err
	}
	return token, NewPasswordLink{
		TokenHash: hash,
		Purpose:   purpose,
		ExpiresAt: time.Now().Add(localauth.TokenTTL).UTC().Truncate(time.Second),
	}, nil
}

// passwordLinkResponse hands the admin a link's token once. The web app
// builds the page URL /setup-password#token=… from it: in the fragment, so no
// server or proxy log holds the token.
type passwordLinkResponse struct {
	Token     string    `json:"token"`
	Purpose   string    `json:"purpose"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// trimOptional trims a name field; nil stays nil.
func trimOptional(v *string) *string {
	if v == nil {
		return nil
	}
	t := strings.TrimSpace(*v)
	return &t
}

// validateProfile checks the name and email fields of a create or update.
func validateProfile(firstName, lastName, email *string) string {
	for _, f := range []struct {
		name string
		v    *string
	}{{"firstName", firstName}, {"lastName", lastName}, {"email", email}} {
		if f.v != nil && utf8.RuneCountInString(*f.v) > maxNameRunes {
			return fmt.Sprintf("%s must be at most %d characters", f.name, maxNameRunes)
		}
	}
	if email != nil && *email != "" && !strings.Contains(*email, "@") {
		return "email is not an email address"
	}
	return ""
}

type createUserBody struct {
	Username  string  `json:"username"`
	FirstName *string `json:"firstName"`
	LastName  *string `json:"lastName"`
	Email     *string `json:"email"`
	Role      string  `json:"role"`
	// SendEmail mails the setup link to email once the account exists.
	SendEmail bool `json:"sendEmail"`
}

type createUserResponse struct {
	User         *UserListRow         `json:"user"`
	PasswordLink passwordLinkResponse `json:"passwordLink"`
	// Email is the outcome of the mail sendEmail asked for; absent without.
	Email *linkMailResult `json:"email,omitempty"`
}

// CreateUser handles POST /api/admin/users: a local account without a
// password, and its setup link. Admins create users and api-users, a
// superadmin admins too. With sendEmail the link also goes to the account's
// address; a failed delivery keeps the account and the link (the answer
// carries both and reports the mail error), while a mail that cannot be
// sent at all — no mail server, no or no valid address — is refused before
// anything is created.
func (h *Handler) CreateUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller := auth.UserFromContext(ctx)
	if caller == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}
	var body createUserBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if !usernamePattern.MatchString(body.Username) {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "username_invalid",
			"username must be 3 to 50 letters, digits or . _ @ -, starting with a letter or digit")
		return
	}
	if localauth.IsReservedUsername(body.Username) {
		writeAccountError(ctx, w, ErrUsernameReserved)
		return
	}
	if status, msg := checkAssignableRole(caller.Role, body.Role); status != 0 {
		httputil.WriteErrorCtx(ctx, w, status, msg)
		return
	}
	first, last, email := trimOptional(body.FirstName), trimOptional(body.LastName), trimOptional(body.Email)
	// The mail's own checks first: they answer with a code the form can show
	// at the address, where the profile check below only has a message.
	var mailTo string
	if body.SendEmail {
		if !h.mail.available() {
			writeAccountError(ctx, w, errMailUnavailable)
			return
		}
		addr, err := mailAddress(email, http.StatusBadRequest)
		if err != nil {
			writeAccountError(ctx, w, err)
			return
		}
		mailTo = addr
	}
	if msg := validateProfile(first, last, email); msg != "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, msg)
		return
	}
	// The new account could never log in.
	localOn, err := localauth.Enabled(ctx, h.config)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if !localOn {
		writeAccountError(ctx, w, errLocalOff)
		return
	}
	token, link, err := newLink(localauth.PurposeSetup)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	created, err := h.store.CreateLocalUser(ctx, NewLocalUser{
		Username:  body.Username,
		FirstName: nullIfEmpty(first),
		LastName:  nullIfEmpty(last),
		Email:     nullIfEmpty(email),
		Role:      body.Role,
	}, link, caller.ID)
	if err != nil {
		writeAccountError(ctx, w, err)
		return
	}
	resp := createUserResponse{
		User:         created,
		PasswordLink: passwordLinkResponse{Token: token, Purpose: link.Purpose, ExpiresAt: link.ExpiresAt},
	}
	if mailTo != "" {
		resp.Email = &linkMailResult{Sent: true, To: mailTo}
		state := PasswordLinkState{Purpose: link.Purpose, ExpiresAt: link.ExpiresAt}
		if err := h.mailLink(ctx, caller.ID, created, mailTo, token, state); err != nil {
			resp.Email = &linkMailResult{Code: errMailFailed.code}
		}
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusCreated, resp)
}

// IssuePasswordLink handles POST /api/admin/users/{id}/password-link: a new
// setup link (no password yet) or reset link for a local account. Earlier
// open links stop working. The password changes only when the link is used.
func (h *Handler) IssuePasswordLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, id, ok := requestTarget(w, r)
	if !ok {
		return
	}
	// A link for one's own account would skip the current password the
	// profile route asks for: a stolen session could take over the account.
	if caller.ID == id {
		httputil.WriteErrorCtx(ctx, w, http.StatusForbidden, "change your own password in your settings")
		return
	}
	localOn, err := localauth.Enabled(ctx, h.config)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	holder := linkHolder(caller, localOn)
	// The purpose depends on the locked row, the token does not: make the
	// token first and fix the purpose inside the transaction.
	token, link, err := newLink(localauth.PurposeReset)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	err = h.store.IssuePasswordLink(ctx, id, caller.ID, func(u *UserListRow) (NewPasswordLink, error) {
		if err := holder(u); err != nil {
			return NewPasswordLink{}, err
		}
		link.Purpose = localauth.PurposeReset
		if !u.HasPassword {
			link.Purpose = localauth.PurposeSetup
		}
		return link, nil
	})
	if err != nil {
		writeAccountError(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusCreated, passwordLinkResponse{
		Token: token, Purpose: link.Purpose, ExpiresAt: link.ExpiresAt,
	})
}

// UpdateUser handles PATCH /api/admin/users/{id}: username, names and email
// of a local account. A new username logs the account out everywhere, since
// tokens carry it.
func (h *Handler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, id, ok := requestTarget(w, r)
	if !ok {
		return
	}
	var upd AccountUpdate
	if err := json.NewDecoder(r.Body).Decode(&upd); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if upd.Username != nil {
		*upd.Username = strings.TrimSpace(*upd.Username)
		if !usernamePattern.MatchString(*upd.Username) {
			httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "username_invalid",
				"username must be 3 to 50 letters, digits or . _ @ -, starting with a letter or digit")
			return
		}
	}
	upd.FirstName, upd.LastName, upd.Email = trimOptional(upd.FirstName), trimOptional(upd.LastName), trimOptional(upd.Email)
	if msg := validateProfile(upd.FirstName, upd.LastName, upd.Email); msg != "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, msg)
		return
	}
	if upd.Username == nil && upd.FirstName == nil && upd.LastName == nil && upd.Email == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "nothing to update")
		return
	}
	renamed := false
	// A seed name is refused only as a new name: resending an account's own
	// name (a system account's included) with a name or e-mail edit is fine.
	manage := managedTarget(caller, true)
	check := func(u *UserListRow) error {
		if err := manage(u); err != nil {
			return err
		}
		if upd.Username != nil && *upd.Username != u.Username && localauth.IsReservedUsername(*upd.Username) {
			return ErrUsernameReserved
		}
		return nil
	}
	updated, err := h.store.UpdateAccount(ctx, id, upd, caller.ID, check,
		func(ctx context.Context, u *UserListRow) error {
			if upd.Username == nil || *upd.Username == u.Username {
				return nil
			}
			renamed = true
			return h.revokeSessions(ctx, u)
		})
	if err != nil {
		writeAccountError(ctx, w, err)
		return
	}
	if renamed {
		h.revokeAgain(ctx, id)
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, updated)
}

// DisableUser handles POST /api/admin/users/{id}/disable: the account can no
// longer log in (any method), its sessions end and its API keys stop working.
// Nothing it owns is removed.
func (h *Handler) DisableUser(w http.ResponseWriter, r *http.Request) {
	h.setDisabled(w, r, true)
}

// EnableUser handles POST /api/admin/users/{id}/enable.
func (h *Handler) EnableUser(w http.ResponseWriter, r *http.Request) {
	h.setDisabled(w, r, false)
}

func (h *Handler) setDisabled(w http.ResponseWriter, r *http.Request, disabled bool) {
	ctx := r.Context()
	caller, id, ok := requestTarget(w, r)
	if !ok {
		return
	}
	if disabled && caller.ID == id {
		writeAccountError(ctx, w, errSelf)
		return
	}
	// Disabling a system account is refused; enabling one stays possible, so
	// an account disabled before this rule can be recovered.
	check := managedTarget(caller, false)
	if disabled {
		check = notSystem(check)
	}
	updated, err := h.store.SetDisabled(ctx, id, disabled, caller.ID, check,
		func(ctx context.Context, u *UserListRow) error {
			if !disabled {
				return nil
			}
			return h.revokeSessions(ctx, u)
		})
	if err != nil {
		writeAccountError(ctx, w, err)
		return
	}
	if disabled {
		h.revokeAgain(ctx, id)
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, updated)
}
