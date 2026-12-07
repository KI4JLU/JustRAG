package confluence

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The source list shows the space's name and a subtree source its root page's
// title, not the bare space key (Atlas#289 follow-up). Every sync refreshes
// them; a name that cannot be read keeps the stored one and never fails the
// sync.
func TestRefreshSourceNames(t *testing.T) {
	root := "p1"
	str := func(s string) *string { return &s }

	for name, tc := range map[string]struct {
		spaceStatus         int
		stored              ConfluenceSourceRow
		pages               []ConfluencePage
		wantSpace, wantRoot string // "" = not written
		wantNoWrite         bool
	}{
		"new space name": {
			spaceStatus: http.StatusOK,
			stored:      ConfluenceSourceRow{SpaceKey: "VERW002"},
			wantSpace:   "Verwaltung",
		},
		"renamed space": {
			spaceStatus: http.StatusOK,
			stored:      ConfluenceSourceRow{SpaceKey: "VERW002", SpaceName: str("Alt")},
			wantSpace:   "Verwaltung",
		},
		"unchanged": {
			spaceStatus: http.StatusOK,
			stored:      ConfluenceSourceRow{SpaceKey: "VERW002", SpaceName: str("Verwaltung")},
			wantNoWrite: true,
		},
		"unreadable space keeps the stored name": {
			spaceStatus: http.StatusForbidden,
			stored:      ConfluenceSourceRow{SpaceKey: "VERW002", SpaceName: str("Alt")},
			wantNoWrite: true,
		},
		"root page title from the first page": {
			spaceStatus: http.StatusOK,
			stored:      ConfluenceSourceRow{SpaceKey: "VERW002", SpaceName: str("Verwaltung"), RootPageID: &root},
			pages:       []ConfluencePage{{ID: "p1", Title: " Handbuch "}, {ID: "p2", Title: "Kind"}},
			wantRoot:    "Handbuch",
		},
		"first page is not the root": {
			spaceStatus: http.StatusOK,
			stored:      ConfluenceSourceRow{SpaceKey: "VERW002", SpaceName: str("Verwaltung"), RootPageID: &root},
			pages:       []ConfluencePage{{ID: "p2", Title: "Kind"}},
			wantNoWrite: true,
		},
		"whole space ignores page titles": {
			spaceStatus: http.StatusOK,
			stored:      ConfluenceSourceRow{SpaceKey: "VERW002", SpaceName: str("Verwaltung")},
			pages:       []ConfluencePage{{ID: "p1", Title: "Seite"}},
			wantNoWrite: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/rest/api/space/VERW002" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.WriteHeader(tc.spaceStatus)
				_, _ = w.Write([]byte(`{"key":"VERW002","name":"Verwaltung"}`))
			}))
			defer srv.Close()

			store := newCredStore(t, srv, nil)
			src := tc.stored
			src.ID = credTestSourceID
			refreshSourceNames(t.Context(), syncDeps(store), NewConfluenceClient(srv.URL, "tok"), &src, tc.pages)

			if tc.wantNoWrite {
				if len(store.sourceEdits) != 0 {
					t.Fatalf("wrote %+v, want no write", store.sourceEdits)
				}
				return
			}
			if len(store.sourceEdits) != 1 {
				t.Fatalf("source edits = %+v, want one", store.sourceEdits)
			}
			got := store.sourceEdits[0]
			if tc.wantSpace != "" && (got.SpaceName == nil || *got.SpaceName != tc.wantSpace) {
				t.Errorf("SpaceName = %v, want %q", got.SpaceName, tc.wantSpace)
			}
			if tc.wantSpace == "" && got.SpaceName != nil {
				t.Errorf("SpaceName = %q, want untouched", *got.SpaceName)
			}
			if tc.wantRoot != "" && (got.RootPageTitle == nil || *got.RootPageTitle != tc.wantRoot) {
				t.Errorf("RootPageTitle = %v, want %q", got.RootPageTitle, tc.wantRoot)
			}
			if tc.wantRoot == "" && got.RootPageTitle != nil {
				t.Errorf("RootPageTitle = %q, want untouched", *got.RootPageTitle)
			}
		})
	}
}
