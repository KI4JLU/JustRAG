package kbfeedback

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTechQuery(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		query string
		valid bool
	}{
		{"", true},
		{"?status=resolved&kind=truncated&model=foo&days=7&offset=2", true},
		{"?status=done", false},
		{"?kind=other_kind", false},
		{"?days=366", false},
		{"?offset=-1", false},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			got, valid := parseTechQuery(httptest.NewRequest(http.MethodGet, "/api/admin/tech-reports"+tc.query, nil), now)
			if valid != tc.valid {
				t.Fatalf("valid = %v, want %v", valid, tc.valid)
			}
			if tc.query == "" && (got.Status != "open" || got.Since != now.AddDate(0, 0, -30)) {
				t.Fatalf("defaults: %+v", got)
			}
		})
	}
}

func TestTechPatchRejectsInvalidIssueURL(t *testing.T) {
	h := &AdditionalHandler{}
	r := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"status":"resolved","issueUrl":"javascript:alert(1)"}`))
	r.SetPathValue("groupId", "a6000000-0000-4000-8000-000000000001")
	w := httptest.NewRecorder()
	h.TechPatch(w, r)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_tech_report_update") {
		t.Fatalf("patch response = %d %s", w.Code, w.Body)
	}
}

func TestUpdateIntervalRejectsOutOfRange(t *testing.T) {
	h := &AdditionalHandler{}
	for _, body := range []string{`{"updateIntervalMonths":0}`, `{"updateIntervalMonths":37}`, `{"updateIntervalMonths":1.5}`} {
		r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
		w := httptest.NewRecorder()
		h.UpdateInterval(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_update_interval") {
			t.Fatalf("update %s: %d %s", body, w.Code, w.Body)
		}
	}
}
