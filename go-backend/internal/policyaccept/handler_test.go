// Unit tests for the policyaccept HTTP surface.
//
// Oracle: the contract in API.md — GET reports {version, required,
// acceptedAt?} with version "" and required false while the key is unset,
// and while required the newest earlier acceptance and the change note;
// POST answers 409 policy_version_changed when the store refuses the version
// as not current (including while the notice is off), 400 for a missing
// version or bad JSON, 200 with the acceptance time otherwise. The store and
// the site_config reader are fakes whose answers the test picks; the store's
// own version check is covered by the integration test.

package policyaccept_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/policyaccept"
)

const testUserID = "11111111-1111-1111-1111-111111111111"

// fakeCfg is the stored site_config state fakeStore.Snapshot reports.
type fakeCfg struct {
	value *string
	note  *string
	err   error
}

type fakeStore struct {
	cfg      fakeCfg
	accepted map[string]time.Time // version → time, for testUserID
	current  string               // the version Accept takes; others are ErrVersionChanged
	gotUser  string
	err      error
}

func (f *fakeStore) Snapshot(_ context.Context, userID string) (policyaccept.Snapshot, error) {
	f.gotUser = userID
	if f.cfg.err != nil {
		return policyaccept.Snapshot{}, f.cfg.err
	}
	snap := policyaccept.Snapshot{Version: f.cfg.value, Note: f.cfg.note}
	for v, at := range f.accepted {
		snap.Acceptances = append(snap.Acceptances, policyaccept.Acceptance{Version: v, AcceptedAt: at})
	}
	sort.Slice(snap.Acceptances, func(i, j int) bool {
		return snap.Acceptances[i].AcceptedAt.After(snap.Acceptances[j].AcceptedAt)
	})
	return snap, nil
}

func (f *fakeStore) Accept(_ context.Context, userID, version string) (time.Time, error) {
	f.gotUser = userID
	if f.err != nil {
		return time.Time{}, f.err
	}
	if version != f.current {
		return time.Time{}, policyaccept.ErrVersionChanged
	}
	if at, ok := f.accepted[version]; ok {
		return at, nil
	}
	at := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	f.accepted[version] = at
	return at, nil
}

func strp(s string) *string { return &s }

func authed(method, body string) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, "/api/user/policy-acceptance", nil)
	} else {
		req = httptest.NewRequest(method, "/api/user/policy-acceptance", strings.NewReader(body))
	}
	return req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: testUserID, Role: auth.RoleUser}))
}

type state struct {
	Version            string  `json:"version"`
	Required           bool    `json:"required"`
	AcceptedAt         *string `json:"acceptedAt"`
	PreviousVersion    string  `json:"previousVersion"`
	PreviousAcceptedAt *string `json:"previousAcceptedAt"`
	ChangeNote         string  `json:"changeNote"`
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) state {
	t.Helper()
	var s state
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return s
}

func TestGet(t *testing.T) {
	earlier := time.Date(2026, 7, 14, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		name         string
		cfg          fakeCfg
		accepted     map[string]time.Time
		wantStatus   int
		wantVersion  string
		wantRequired bool
		wantAccepted bool
	}{
		{name: "unset is off", cfg: fakeCfg{}, wantStatus: 200},
		{name: "blank is off", cfg: fakeCfg{value: strp("  ")}, wantStatus: 200},
		{name: "invalid stored value is off", cfg: fakeCfg{value: strp("v 2 <b>")}, wantStatus: 200},
		{name: "not yet accepted", cfg: fakeCfg{value: strp("2026-07-13")}, wantStatus: 200,
			wantVersion: "2026-07-13", wantRequired: true},
		{name: "current version accepted", cfg: fakeCfg{value: strp(" 2026-07-13 ")},
			accepted: map[string]time.Time{"2026-07-13": earlier}, wantStatus: 200,
			wantVersion: "2026-07-13", wantAccepted: true},
		{name: "config read fails", cfg: fakeCfg{err: errors.New("db down")}, wantStatus: 500},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{cfg: tc.cfg, accepted: tc.accepted}
			h := policyaccept.NewHandler(store)
			rec := httptest.NewRecorder()
			h.Get(rec, authed(http.MethodGet, ""))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus != 200 {
				return
			}
			s := decode(t, rec)
			if s.Version != tc.wantVersion || s.Required != tc.wantRequired || (s.AcceptedAt != nil) != tc.wantAccepted {
				t.Fatalf("got %+v, want version=%q required=%v accepted=%v", s, tc.wantVersion, tc.wantRequired, tc.wantAccepted)
			}
			if s.PreviousVersion != "" || s.PreviousAcceptedAt != nil || s.ChangeNote != "" {
				t.Fatalf("got previous/note %+v without a note set or an earlier acceptance", s)
			}
			if tc.wantVersion != "" && store.gotUser != testUserID {
				t.Fatalf("store asked for user %q, want the caller", store.gotUser)
			}
		})
	}
}

// A returning user — one who accepted earlier versions — is told which one
// they accepted last and when, and gets the admin's note; someone who already
// accepted the current version gets neither.
func TestGetReturningUser(t *testing.T) {
	first := time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
	last := time.Date(2026, 7, 14, 8, 0, 0, 0, time.UTC)
	accepted := map[string]time.Time{"2026-03-01": first, "2026-07-13": last}
	tests := []struct {
		name     string
		cfg      fakeCfg
		wantPrev string
		wantNote string
	}{
		{name: "with note", cfg: fakeCfg{value: strp("2026-11-27"), note: strp("  Neuer Hinweis zur Websuche.\n")},
			wantPrev: "2026-07-13", wantNote: "Neuer Hinweis zur Websuche."},
		{name: "blank note", cfg: fakeCfg{value: strp("2026-11-27"), note: strp("   ")}, wantPrev: "2026-07-13"},
		{name: "oversized note is none", cfg: fakeCfg{value: strp("2026-11-27"),
			note: strp(strings.Repeat("ä", policyaccept.ChangeNoteMaxRunes+1))}, wantPrev: "2026-07-13"},
		{name: "current version accepted", cfg: fakeCfg{value: strp("2026-07-13"), note: strp("note")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := policyaccept.NewHandler(&fakeStore{cfg: tc.cfg, accepted: accepted})
			rec := httptest.NewRecorder()
			h.Get(rec, authed(http.MethodGet, ""))
			if rec.Code != 200 {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
			}
			s := decode(t, rec)
			if s.PreviousVersion != tc.wantPrev || s.ChangeNote != tc.wantNote {
				t.Fatalf("got previous=%q note=%q, want %q / %q", s.PreviousVersion, s.ChangeNote, tc.wantPrev, tc.wantNote)
			}
			if wantAt := tc.wantPrev != ""; (s.PreviousAcceptedAt != nil) != wantAt {
				t.Fatalf("previousAcceptedAt = %v, want set=%v", s.PreviousAcceptedAt, wantAt)
			}
			if tc.wantPrev != "" {
				if got, err := time.Parse(time.RFC3339, *s.PreviousAcceptedAt); err != nil || !got.Equal(last) {
					t.Fatalf("previousAcceptedAt = %q, want %v", *s.PreviousAcceptedAt, last)
				}
			}
		})
	}
}

func TestAccept(t *testing.T) {
	tests := []struct {
		name       string
		current    string
		body       string
		wantStatus int
		wantCode   string
		wantStored bool
	}{
		{name: "current version", current: "2026-07-13", body: `{"version":"2026-07-13"}`,
			wantStatus: 200, wantStored: true},
		{name: "stale version", current: "2026-11-01", body: `{"version":"2026-07-13"}`,
			wantStatus: 409, wantCode: "policy_version_changed"},
		{name: "notice off", current: "", body: `{"version":"2026-07-13"}`,
			wantStatus: 409, wantCode: "policy_version_changed"},
		{name: "missing version", current: "2026-07-13", body: `{}`, wantStatus: 400},
		{name: "bad json", current: "2026-07-13", body: `{`, wantStatus: 400},
		{name: "oversized body", current: "2026-07-13",
			body: `{"version":"` + strings.Repeat("x", 2000) + `"}`, wantStatus: 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{accepted: map[string]time.Time{}, current: tc.current}
			h := policyaccept.NewHandler(store)
			rec := httptest.NewRecorder()
			h.Accept(rec, authed(http.MethodPost, tc.body))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantCode != "" {
				var e struct {
					Code string `json:"code"`
				}
				_ = json.Unmarshal(rec.Body.Bytes(), &e)
				if e.Code != tc.wantCode {
					t.Fatalf("code = %q, want %q", e.Code, tc.wantCode)
				}
			}
			if stored := len(store.accepted) > 0; stored != tc.wantStored {
				t.Fatalf("stored = %v, want %v", stored, tc.wantStored)
			}
			if tc.wantStored {
				s := decode(t, rec)
				if s.Required || s.AcceptedAt == nil || store.gotUser != testUserID {
					t.Fatalf("got %+v for user %q", s, store.gotUser)
				}
			}
		})
	}
}

func TestUnauthenticated(t *testing.T) {
	h := policyaccept.NewHandler(&fakeStore{cfg: fakeCfg{value: strp("v1")}})
	for _, m := range []string{http.MethodGet, http.MethodPost} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(m, "/api/user/policy-acceptance", strings.NewReader(`{"version":"v1"}`))
		if m == http.MethodGet {
			h.Get(rec, req)
		} else {
			h.Accept(rec, req)
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d, want 401", m, rec.Code)
		}
	}
}

func TestValidateVersion(t *testing.T) {
	for _, v := range []string{"", "  ", "2026-07-13", "v2", "terms_1.4", strings.Repeat("a", 64)} {
		if err := policyaccept.ValidateVersion(v); err != nil {
			t.Errorf("ValidateVersion(%q) = %v, want nil", v, err)
		}
	}
	for _, v := range []string{"v 2", "<b>", "ä", strings.Repeat("a", 65), "v1\nv2"} {
		if err := policyaccept.ValidateVersion(v); err == nil {
			t.Errorf("ValidateVersion(%q) = nil, want an error", v)
		}
	}
}

func TestValidateChangeNote(t *testing.T) {
	for _, v := range []string{"", "  ", "Neuer Hinweis zur Websuche.", strings.Repeat("ä", policyaccept.ChangeNoteMaxRunes)} {
		if err := policyaccept.ValidateChangeNote(v); err != nil {
			t.Errorf("ValidateChangeNote(%d runes) = %v, want nil", len([]rune(v)), err)
		}
	}
	// Whitespace counts: the value is stored as sent.
	if err := policyaccept.ValidateChangeNote(strings.Repeat("a", policyaccept.ChangeNoteMaxRunes) + "  "); err == nil {
		t.Fatal("padded note over the limit accepted")
	}
	if err := policyaccept.ValidateChangeNote(strings.Repeat("ä", policyaccept.ChangeNoteMaxRunes+1)); err == nil {
		t.Error("ValidateChangeNote(limit+1 runes) = nil, want an error")
	}
}
