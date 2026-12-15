package policyaccept

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
)

// VersionKey is the global-only site_config key holding the policy version
// users must accept. Empty or absent: nobody is asked.
const VersionKey = "policy_acceptance_version"

// versionPattern bounds what an admin may store as a version: a short label
// such as a date ("2026-07-13") or "v2". The client echoes it back on accept,
// so it stays free of whitespace and markup.
var versionPattern = regexp.MustCompile(`^[0-9A-Za-z._-]{1,64}$`)

// ValidateVersion is the save-time validator for VersionKey. Empty is valid
// and turns the notice off.
func ValidateVersion(v string) error {
	v = strings.TrimSpace(v)
	if v == "" || versionPattern.MatchString(v) {
		return nil
	}
	return fmt.Errorf("must be at most 64 characters of letters, digits, '.', '_' or '-'")
}

// ChangeNoteKey is the global-only site_config key holding an optional
// admin-written note on what changed in the current version. Users who
// accepted an earlier version see it in the notice, so they know why they
// are asked again.
const ChangeNoteKey = "policy_acceptance_change_note"

// ChangeNoteMaxRunes bounds ChangeNoteKey: a few sentences, not the policy.
const ChangeNoteMaxRunes = 1000

// ValidateChangeNote is the save-time validator for ChangeNoteKey. Empty is
// valid: the notice then only says that the documents were updated.
func ValidateChangeNote(v string) error {
	// The untrimmed value is counted: it is what gets stored.
	if n := utf8.RuneCountInString(v); n > ChangeNoteMaxRunes {
		return fmt.Errorf("must be at most %d characters, got %d", ChangeNoteMaxRunes, n)
	}
	return nil
}

// Handler serves the caller's own acceptance state. The authenticate
// middleware is the whole gate: every route reads or writes only the
// caller's rows.
type Handler struct {
	store Store
}

// NewHandler creates a Handler.
func NewHandler(store Store) *Handler {
	return &Handler{store: store}
}

// stateResponse is the body of both routes. Version is the version to
// accept ("" when the notice is off); Required is true while the caller has
// not accepted it; AcceptedAt is when they did.
//
// While Required, PreviousVersion and PreviousAcceptedAt name the caller's
// newest acceptance of an earlier version (absent for someone asked for the
// first time), and ChangeNote is the admin's note on what changed (absent
// when none is set): together they tell a returning user why they are asked
// again.
type stateResponse struct {
	Version            string     `json:"version"`
	Required           bool       `json:"required"`
	AcceptedAt         *time.Time `json:"acceptedAt,omitempty"`
	PreviousVersion    string     `json:"previousVersion,omitempty"`
	PreviousAcceptedAt *time.Time `json:"previousAcceptedAt,omitempty"`
	ChangeNote         string     `json:"changeNote,omitempty"`
}

// normalizeVersion turns a stored VersionKey value into the version to
// accept. A value that fails ValidateVersion (one written past the
// validator) reads as off ("") rather than as a version the client could
// never echo back.
func normalizeVersion(raw *string) string {
	if raw == nil {
		return ""
	}
	v := strings.TrimSpace(*raw)
	if !versionPattern.MatchString(v) {
		return ""
	}
	return v
}

// normalizeNote turns a stored ChangeNoteKey value into the note to show. A
// value past the limit (written around the validator) reads as no note
// rather than as an unbounded text in the notice.
func normalizeNote(raw *string) string {
	if raw == nil || ValidateChangeNote(*raw) != nil {
		return ""
	}
	return strings.TrimSpace(*raw)
}

// Get handles GET /api/user/policy-acceptance.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}
	snap, err := h.store.Snapshot(ctx, user.ID)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	version := normalizeVersion(snap.Version)
	if version == "" {
		httputil.WriteJSONCtx(ctx, w, http.StatusOK, stateResponse{})
		return
	}
	for _, a := range snap.Acceptances {
		if a.Version == version {
			httputil.WriteJSONCtx(ctx, w, http.StatusOK, stateResponse{Version: version, AcceptedAt: &a.AcceptedAt})
			return
		}
	}
	resp := stateResponse{Version: version, Required: true, ChangeNote: normalizeNote(snap.Note)}
	// The current version is not accepted, so the newest acceptance on
	// record is one of an earlier version.
	if len(snap.Acceptances) > 0 {
		prev := snap.Acceptances[0]
		resp.PreviousVersion, resp.PreviousAcceptedAt = prev.Version, &prev.AcceptedAt
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, resp)
}

// Accept handles POST /api/user/policy-acceptance with body {"version": "…"}.
// The version must be the current one: a client that showed an older notice
// gets 409 policy_version_changed and has to show the current one first.
// The store checks the version and records the acceptance in one
// transaction, so a version changed mid-request is a 409 too.
func (h *Handler) Accept(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "authentication required")
		return
	}
	var body struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if strings.TrimSpace(body.Version) == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "version is required")
		return
	}
	version := body.Version
	at, err := h.store.Accept(ctx, user.ID, version)
	if errors.Is(err, ErrVersionChanged) {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "policy_version_changed",
			"the policy version has changed; reload and accept the current version")
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, stateResponse{Version: version, AcceptedAt: &at})
}
