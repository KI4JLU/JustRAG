package siteconfig_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/siteconfig"
)

// memStore applies writes, so a PUT's answer can be checked against what a
// following read returns — the oracle is the stored state, not the request.
type memStore struct{ values map[string]*string }

func (m *memStore) GetAllSiteConfigs(context.Context) ([]siteconfig.SiteConfigRow, error) {
	rows := make([]siteconfig.SiteConfigRow, 0, len(m.values))
	for k, v := range m.values {
		rows = append(rows, siteconfig.SiteConfigRow{Key: k, Value: v})
	}
	return rows, nil
}

func (m *memStore) UpdateSiteConfigsBatch(_ context.Context, kvs []siteconfig.KeyValue) ([]siteconfig.SiteConfigRow, error) {
	for _, kv := range kvs {
		m.values[kv.Key] = kv.Value
	}
	return nil, nil
}

func (m *memStore) UpdateSiteConfig(_ context.Context, key, value string) error {
	m.values[key] = &value
	return nil
}

func noticeAPI(t *testing.T, store *memStore, method, body string) (*httptest.ResponseRecorder, siteconfig.SystemNoticeState) {
	t.Helper()
	h := siteconfig.NewHandler(store)
	req := httptest.NewRequest(method, "/api/v1/system-notice", strings.NewReader(body))
	rec := httptest.NewRecorder()
	if method == http.MethodGet {
		h.GetSystemNoticeAPI(rec, req)
	} else {
		h.UpdateSystemNoticeAPI(rec, req)
	}
	var state siteconfig.SystemNoticeState
	if rec.Code == http.StatusOK {
		if err := json.NewDecoder(rec.Body).Decode(&state); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return rec, state
}

func TestSystemNoticeAPI_SwitchOnAndOff(t *testing.T) {
	store := &memStore{values: map[string]*string{}}

	rec, state := noticeAPI(t, store, http.MethodPut, `{"enabled":true,"title":"Dienst nicht verfügbar","text":"Der Dienst ist gestört.","tone":"error"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	if !state.Enabled || state.Title != "Dienst nicht verfügbar" || state.Text != "Der Dienst ist gestört." || state.Tone != "error" {
		t.Fatalf("after enable: %+v", state)
	}

	// Partial: only the switch moves, the text stays for next time.
	_, state = noticeAPI(t, store, http.MethodPut, `{"enabled":false}`)
	if state.Enabled || state.Text != "Der Dienst ist gestört." {
		t.Fatalf("after disable: %+v", state)
	}
	if v := store.values["system_notice_enabled"]; v == nil || *v != "false" {
		t.Fatalf("stored enabled = %v", v)
	}

	_, got := noticeAPI(t, store, http.MethodGet, "")
	if got != state {
		t.Fatalf("GET %+v differs from PUT answer %+v", got, state)
	}
}

func TestSystemNoticeAPI_LegacyPatchPreservesEnglish(t *testing.T) {
	store := &memStore{values: map[string]*string{}}
	rec, _ := noticeAPI(t, store, http.MethodPut, `{"titleEn":"Maintenance","textEn":"Unavailable"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save translation: %d %s", rec.Code, rec.Body.String())
	}
	rec, state := noticeAPI(t, store, http.MethodPut, `{"enabled":true,"title":"Wartung","text":"Nicht erreichbar"}`)
	if rec.Code != http.StatusOK || state.TitleEn != "Maintenance" || state.TextEn != "Unavailable" || state.Text != "Nicht erreichbar" {
		t.Fatalf("legacy update: %d %+v", rec.Code, state)
	}
	_, got := noticeAPI(t, store, http.MethodGet, "")
	if got != state {
		t.Fatalf("GET %+v differs from PUT answer %+v", got, state)
	}
	rec, state = noticeAPI(t, store, http.MethodPut, `{"textEn":""}`)
	if rec.Code != http.StatusOK || state.TextEn != "" || state.Text != "Nicht erreichbar" {
		t.Fatalf("clear translation: %d %+v", rec.Code, state)
	}
}

func TestSystemNoticeAPI_PersistsBlankCopyAsEmpty(t *testing.T) {
	store := &memStore{values: map[string]*string{}}
	body, err := json.Marshal(map[string]string{
		"title": strings.Repeat(" ", 81), "titleEn": strings.Repeat(" ", 81),
		"text": strings.Repeat(" ", 1001), "textEn": strings.Repeat(" ", 1001),
		"linkLabel": strings.Repeat(" ", 81),
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := noticeAPI(t, store, http.MethodPut, string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body.String())
	}
	for _, key := range []string{"system_notice_title", "system_notice_title_en", "system_notice_text", "system_notice_text_en", "system_notice_link_label"} {
		if value := store.values[key]; value == nil || *value != "" {
			t.Errorf("%s was not persisted as an empty string", key)
		}
	}
}

func TestSystemNoticeAPI_Refusals(t *testing.T) {
	cases := []struct{ name, body string }{
		{"empty body", `{}`},
		{"unknown field", `{"enabled":true,"text":"x","colour":"red"}`},
		{"wrong type", `{"enabled":"yes"}`},
		{"bad tone", `{"tone":"success"}`},
		{"bad placement", `{"placement":"top"}`},
		{"placement wrong case", `{"placement":"Banner"}`},
		{"placement with spaces", `{"placement":" toast"}`},
		{"placement wrong type", `{"placement":true}`},
		{"unsafe link", `{"linkUrl":"javascript:alert(1)"}`},
		{"enable without any text", `{"enabled":true}`},
		{"not json", `nope`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &memStore{values: map[string]*string{}}
			rec, _ := noticeAPI(t, store, http.MethodPut, tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d", rec.Code)
			}
			if len(store.values) != 0 {
				t.Fatalf("store was written: %v", store.values)
			}
		})
	}
}

// Clearing the text of a notice that is on would leave an enabled notice
// that shows nothing: refused, and nothing is written.
func TestSystemNoticeAPI_RefusesClearingTextWhileEnabled(t *testing.T) {
	on, text := "true", "Wartung am Freitag"
	store := &memStore{values: map[string]*string{"system_notice_enabled": &on, "system_notice_text": &text}}
	rec, _ := noticeAPI(t, store, http.MethodPut, `{"text":"  "}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
	if got := *store.values["system_notice_text"]; got != text {
		t.Fatalf("text was overwritten: %q", got)
	}
	// Switching off and clearing in one go is fine.
	rec, state := noticeAPI(t, store, http.MethodPut, `{"enabled":false,"text":""}`)
	if rec.Code != http.StatusOK || state.Enabled || state.Text != "" {
		t.Fatalf("%d %+v", rec.Code, state)
	}
}

// An empty string clears the link (null would mean "leave it").
func TestSystemNoticeAPI_EmptyLinkClearsIt(t *testing.T) {
	link := "https://www.uni-giessen.de"
	store := &memStore{values: map[string]*string{"system_notice_link_url": &link}}
	rec, state := noticeAPI(t, store, http.MethodPut, `{"linkUrl":""}`)
	if rec.Code != http.StatusOK || state.LinkURL != "" {
		t.Fatalf("%d %+v", rec.Code, state)
	}
}

// Enabling with the text already stored (set earlier in the admin UI) works.
func TestSystemNoticeAPI_EnableUsesStoredText(t *testing.T) {
	text := "Wartung am Freitag"
	store := &memStore{values: map[string]*string{"system_notice_text": &text}}
	rec, state := noticeAPI(t, store, http.MethodPut, `{"enabled":true}`)
	if rec.Code != http.StatusOK || !state.Enabled || state.Text != text {
		t.Fatalf("%d %+v", rec.Code, state)
	}
}

// Placement round-trips as stored: each value a PUT writes is what the
// following GET reads, and "" stays "" instead of being resolved from the
// tone — the oracle is the stored site_config value.
func TestSystemNoticeAPI_PlacementRoundTrip(t *testing.T) {
	store := &memStore{values: map[string]*string{}}

	// Unset, even with the error tone that implies the banner: "" (by tone).
	_, state := noticeAPI(t, store, http.MethodPut, `{"tone":"error"}`)
	if state.Placement != "" {
		t.Fatalf("unset placement = %q, want \"\"", state.Placement)
	}

	for _, placement := range []string{"banner", "inline", "toast", ""} {
		t.Run("placement="+placement, func(t *testing.T) {
			rec, put := noticeAPI(t, store, http.MethodPut, `{"placement":"`+placement+`"}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT: %d %s", rec.Code, rec.Body.String())
			}
			if v := store.values["system_notice_placement"]; v == nil || *v != placement {
				t.Fatalf("stored placement = %v, want %q", v, placement)
			}
			if put.Placement != placement || put.Tone != "error" {
				t.Fatalf("PUT answer %+v, want placement %q and the tone kept", put, placement)
			}
			_, got := noticeAPI(t, store, http.MethodGet, "")
			if got != put {
				t.Fatalf("GET %+v differs from PUT answer %+v", got, put)
			}
		})
	}
}

// A blank stored placement is the one value that skips the save-time check;
// GET reads it as unset rather than handing out a value outside the enum.
func TestSystemNoticeAPI_BlankStoredPlacementReadsAsUnset(t *testing.T) {
	blank := "  "
	store := &memStore{values: map[string]*string{"system_notice_placement": &blank}}
	rec, state := noticeAPI(t, store, http.MethodGet, "")
	if rec.Code != http.StatusOK || state.Placement != "" {
		t.Fatalf("%d %+v", rec.Code, state)
	}
}

// Oracle: the hook sees the notice as stored after a successful save (on
// both notice routes), and nothing after a refused one.
func TestNoticeSavedHook(t *testing.T) {
	store := &memStore{values: map[string]*string{}}
	var seen []siteconfig.SystemNoticeState
	h := siteconfig.NewHandler(store, siteconfig.WithNoticeSaved(func(_ context.Context, n siteconfig.SystemNoticeState) {
		seen = append(seen, n)
	}))

	rec := httptest.NewRecorder()
	h.UpdateSystemNoticeAPI(rec, httptest.NewRequest(http.MethodPut, "/api/v1/system-notice",
		strings.NewReader(`{"enabled":true,"text":"Wartung am Montag","tone":"info"}`)))
	if rec.Code != http.StatusOK || len(seen) != 1 || !seen[0].Enabled || seen[0].Text != "Wartung am Montag" {
		t.Fatalf("api save: code %d, seen %+v", rec.Code, seen)
	}

	rec = httptest.NewRecorder()
	h.UpdateSystemNoticeAPI(rec, httptest.NewRequest(http.MethodPut, "/api/v1/system-notice",
		strings.NewReader(`{"enabled":true,"text":""}`)))
	if rec.Code != http.StatusBadRequest || len(seen) != 1 {
		t.Fatalf("refused save reached the hook: code %d, seen %d", rec.Code, len(seen))
	}

	rec = httptest.NewRecorder()
	h.UpdateSystemNotice(rec, httptest.NewRequest(http.MethodPut, "/api/admin/system-notice",
		strings.NewReader(`{"configs":{"system_notice_text_en":"On Monday","system_notice_title_en":"Maintenance"}}`)))
	if rec.Code != http.StatusOK || len(seen) != 2 || seen[1].TextEn != "On Monday" || seen[1].TitleEn != "Maintenance" || seen[1].Text != "Wartung am Montag" {
		t.Fatalf("admin save: code %d, seen %+v", rec.Code, seen)
	}

	// Placement or templates only: no new notice, no hook.
	rec = httptest.NewRecorder()
	h.UpdateSystemNotice(rec, httptest.NewRequest(http.MethodPut, "/api/admin/system-notice",
		strings.NewReader(`{"configs":{"system_notice_placement":"toast"}}`)))
	if rec.Code != http.StatusOK || len(seen) != 2 {
		t.Fatalf("placement-only save reached the hook: code %d, seen %d", rec.Code, len(seen))
	}
}

// Oracle: the superadmin save posts the whole settings map, so only a changed
// notice value may reach the hook; an unchanged notice in the map must not.
func TestNoticeSavedHookOnSiteConfigSave(t *testing.T) {
	text, on := "Wartung", "true"
	store := &memStore{values: map[string]*string{"system_notice_text": &text, "system_notice_enabled": &on}}
	var seen int
	h := siteconfig.NewHandler(store, siteconfig.WithNoticeSaved(func(context.Context, siteconfig.SystemNoticeState) { seen++ }))
	post := func(body string) int {
		rec := httptest.NewRecorder()
		h.UpdateSiteConfig(rec, httptest.NewRequest(http.MethodPost, "/api/site-config", strings.NewReader(body)))
		return rec.Code
	}
	if code := post(`{"configs":{"system_notice_text":"Wartung","system_notice_enabled":true,"assistant_name":"Atlas"}}`); code != http.StatusOK || seen != 0 {
		t.Fatalf("unchanged notice: code %d, hook calls %d", code, seen)
	}
	if code := post(`{"configs":{"system_notice_text":"Wartung heute","system_notice_enabled":true}}`); code != http.StatusOK || seen != 1 {
		t.Fatalf("changed notice: code %d, hook calls %d", code, seen)
	}
}
