package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/prompts"
)

// routerKBAccess is a kbaccess.KBStore over a few KBs and the caller's row
// on each; err fails every lookup.
type routerKBAccess struct {
	kbs        map[string]*kbaccess.KnowledgeBase
	roles      map[string]string
	selfJoined map[string]bool
	err        error
}

func (s routerKBAccess) GetKBByID(_ context.Context, id string) (*kbaccess.KnowledgeBase, error) {
	return s.kbs[id], s.err
}

func (s routerKBAccess) GetKBRole(_ context.Context, kbID, _ string) (string, error) {
	return s.roles[kbID], s.err
}

func (s routerKBAccess) IsSelfJoined(_ context.Context, kbID, _ string) (bool, error) {
	return s.selfJoined[kbID], s.err
}

// routerModel answers every completion with the router picking pick.
func routerModel(t *testing.T, pick string) *ai.ConfigResolver {
	t.Helper()
	content, _ := json.Marshal(map[string]any{"matches": []any{map[string]any{"kb_id": pick, "confidence": 0.95, "reason": "fits"}}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return ai.NewConfigResolver(&chatTestConfigStore{baseURL: srv.URL + "/v1/", model: "fake-model"})
}

// TestMaybeRouteKBAppliesUseGate: the router's pick replaces the requested
// KB — and so names the KB the chat row and the usage record are written
// for — only when the caller may use it. Oracle: kbaccess.RequireKBUse's
// rule (a membership, not a self-joined reader of a staged topic, system
// admins exempt), applied by hand per case; a refused or unknown pick and a
// failed lookup keep the requested KB.
func TestMaybeRouteKBAppliesUseGate(t *testing.T) {
	const requested = "kb-requested"
	store := routerKBAccess{
		kbs: map[string]*kbaccess.KnowledgeBase{
			"kb-joined":   {ID: "kb-joined", IsGlobal: true, IsPublished: true},
			"kb-staged":   {ID: "kb-staged", IsGlobal: true, IsPublished: false},
			"kb-unjoined": {ID: "kb-unjoined", IsGlobal: true, IsPublished: true},
			"kb-private":  {ID: "kb-private"},
		},
		roles:      map[string]string{"kb-joined": "view", "kb-staged": "view"},
		selfJoined: map[string]bool{"kb-joined": true, "kb-staged": true},
	}
	cases := []struct {
		name, pick, sysRole string
		store               routerKBAccess
		want                string
	}{
		{"joined published topic", "kb-joined", auth.RoleUser, store, "kb-joined"},
		{"staged self-joined topic", "kb-staged", auth.RoleUser, store, requested},
		{"staged self-joined topic, system admin", "kb-staged", auth.RoleAdmin, store, "kb-staged"},
		{"unjoined public topic", "kb-unjoined", auth.RoleUser, store, requested},
		{"private topic without a row", "kb-private", auth.RoleUser, store, requested},
		{"unknown id", "kb-made-up", auth.RoleUser, store, requested},
		{"lookup error", "kb-joined", auth.RoleUser, routerKBAccess{err: errors.New("db down")}, requested},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lister := &fakeLister{candidates: []prompts.KBRouterCandidate{{ID: c.pick, Name: "pick"}}}
			h := NewHandler(newMockStore(), routerModel(t, c.pick), nil,
				WithKBAccess(c.store), WithKBRouterCandidates(lister),
				WithSiteConfigReader(&fakeSiteConfigReader{values: map[string]*string{"chat_kb_router_enabled": strPtr("true")}}))
			r := httptest.NewRequest(http.MethodPost, "/api/kb/"+requested+"/chat?route=auto", nil)
			user := &auth.Claims{ID: "user-1", Role: c.sysRole}
			if _, got := h.maybeRouteKB(context.Background(), r, user, requested, "question"); got != c.want {
				t.Errorf("routed to %q, want %q", got, c.want)
			}
		})
	}
}
