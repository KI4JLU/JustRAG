//go:build integration

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kb"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbmembers"
	"github.com/justrag/go-backend/internal/openaicompat"
	"github.com/justrag/go-backend/internal/publicapi"
)

func TestTopicMembershipSurfaces(t *testing.T) {
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("topic membership tests require DB_* env")
	}
	ctx := context.Background()
	dsn := (&url.URL{Scheme: "postgres", Host: host + ":" + port, Path: name,
		User: url.UserPassword(os.Getenv("DB_USER"), os.Getenv("DB_PASSWORD"))}).String()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	userID := uuid.NewString()
	exec(`INSERT INTO users (id, username, password_hash, role) VALUES ($1, $2, 'x', 'user')`, userID, userID)
	t.Cleanup(func() { exec(`DELETE FROM users WHERE id = $1`, userID) })

	topic := func(suffix, visibility string, published bool, role string) string {
		t.Helper()
		id := "ffffffff-ffff-4fff-8fff-" + uuid.NewString()[25:] + suffix
		exec(`INSERT INTO knowledge_bases (id, name, visibility, is_published, created_at)
			VALUES ($1, 'membership test', $2, $3, '2999-01-01')`, id, visibility, published)
		t.Cleanup(func() { exec(`DELETE FROM knowledge_bases WHERE id = $1`, id) })
		if role != "" {
			exec(`INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, $3)`, id, userID, role)
		}
		return id
	}
	private := topic("1", "private", false, "owner")
	joined := topic("2", "public", true, "edit")
	staged := topic("3", "public", false, "admin")
	unjoined := topic("4", "public", true, "")
	hidden := topic("5", "public", false, "")
	// A staged topic the user joined themselves: read-only for a user, so no
	// router candidate; a system admin uses it (kbaccess.StagedReadOnly).
	selfStaged := topic("6", "public", false, "")
	exec(`INSERT INTO kb_members (kb_id, user_id, role, joined_public) VALUES ($1, $2, 'view', true)`, selfStaged, userID)

	kbs := kb.NewStore(pool)
	access := kbaccess.NewStore(pool)
	user := &auth.Claims{ID: userID, Role: auth.RoleUser}
	request := func(h http.HandlerFunc, method, path, topicID, preview string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.SetPathValue("id", topicID)
		r.Header.Set(kbaccess.PreviewRoleHeader, preview)
		w := httptest.NewRecorder()
		h(w, r.WithContext(auth.WithUser(r.Context(), user)))
		return w
	}

	discover := publicapi.NewHandler(&publicAPIDeps{kbStore: kbs}, nil, nil)
	var ids []string
	for offset := 0; offset < 6; offset += 2 {
		w := request(discover.ListKBs, http.MethodGet, fmt.Sprintf("/api/v1/kb?limit=2&offset=%d", offset), "", "")
		var rows []kb.KBRow
		if err := json.Unmarshal(w.Body.Bytes(), &rows); w.Code != http.StatusOK || err != nil || len(rows) != min(2, 5-offset) {
			t.Fatalf("page %d: status %d, body %s, parse error %v", offset, w.Code, w.Body, err)
		}
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
	}
	want := []string{private, joined, staged, unjoined, selfStaged}
	slices.Sort(want)
	slices.Reverse(want)
	if !slices.Equal(ids, want) {
		t.Errorf("public API: got %v, want %v", ids, want)
	}

	// Oracle: the router offers exactly the topics the use gate admits —
	// joined ones, without the staged self-join for a user, with it for a
	// system admin.
	router := &kbRouterCandidateAdapter{store: kbs}
	want = slices.DeleteFunc(want, func(id string) bool { return id == unjoined })
	for _, role := range []string{auth.RoleUser, auth.RoleAdmin} {
		user.Role = role
		candidates, err := router.ListKBRouterCandidates(auth.WithUser(ctx, user), userID)
		if err != nil {
			t.Fatal(err)
		}
		var candidateIDs []string
		for _, c := range candidates {
			candidateIDs = append(candidateIDs, c.ID)
		}
		wantRole := want
		if role == auth.RoleUser {
			wantRole = slices.DeleteFunc(slices.Clone(want), func(id string) bool { return id == selfStaged })
		}
		if !slices.Equal(candidateIDs, wantRole) {
			t.Errorf("router for %s: got %v, want %v", role, candidateIDs, wantRole)
		}
	}
	user.Role = auth.RoleUser

	models := openaicompat.NewHandler(&openaiDeps{PGStore: kbs, kbAccessStore: access}, nil, nil)
	for _, role := range []string{auth.RoleUser, auth.RoleAdmin} {
		user.Role = role
		w := request(models.ListModels, http.MethodGet, "/openai/v1/models", "", "")
		var out struct {
			Data []struct{ ID string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); w.Code != http.StatusOK || err != nil {
			t.Fatalf("models: status %d, body %s, parse error %v", w.Code, w.Body, err)
		}
		for _, id := range []string{private, joined, staged, unjoined, hidden, selfStaged} {
			present := slices.ContainsFunc(out.Data, func(row struct{ ID string }) bool { return row.ID == "kb-"+id })
			// A system admin chats with a staged topic through their rung; a
			// published one takes a membership from them too. A user's
			// self-join of a staged topic is read-only: no model.
			expected := id != unjoined && (id != hidden || role == auth.RoleAdmin) &&
				(id != selfStaged || role == auth.RoleAdmin)
			if present != expected {
				t.Errorf("models for %s: %s present = %v, want %v", role, id, present, expected)
			}
		}
	}

	user.Role = auth.RoleUser
	members := kbmembers.NewHandler(kbmembers.NewStore(pool), nil)
	join := kbaccess.NewMiddleware(access).RequireKBRole(kbaccess.RoleView)(http.HandlerFunc(members.JoinPublicKB))
	for _, tc := range []struct {
		id, preview string
		want        int
	}{
		{staged, "view", http.StatusForbidden},
		{staged, "", http.StatusForbidden},
		{private, "", http.StatusForbidden},
		{hidden, "", http.StatusForbidden},
		{uuid.NewString(), "", http.StatusNotFound},
		{unjoined, "", http.StatusOK},
	} {
		w := request(join.ServeHTTP, http.MethodPost, "/api/kb/"+tc.id+"/join", tc.id, tc.preview)
		if w.Code != tc.want {
			t.Errorf("join %s preview %q: status %d, want %d, body %s", tc.id, tc.preview, w.Code, tc.want, w.Body)
		}
	}
}

// Oracle: kbaccess.StagedReadOnly over the real stores — while a public
// topic is staged, its self-joined reader still reads it (GET on the view
// chain, the KB payload with chatReadOnly) but is refused the use chain and
// the agent routes' gate with kb_not_published_readonly; an explicit viewer is not; publishing again
// lifts the refusal.
func TestStagedSelfJoinReadOnly(t *testing.T) {
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("topic membership tests require DB_* env")
	}
	ctx := context.Background()
	dsn := (&url.URL{Scheme: "postgres", Host: host + ":" + port, Path: name,
		User: url.UserPassword(os.Getenv("DB_USER"), os.Getenv("DB_PASSWORD"))}).String()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	reader, viewer := uuid.NewString(), uuid.NewString()
	for _, id := range []string{reader, viewer} {
		exec(`INSERT INTO users (id, username, password_hash, role) VALUES ($1, $2, 'x', 'user')`, id, id)
		t.Cleanup(func() { exec(`DELETE FROM users WHERE id = $1`, id) })
	}
	topicID := uuid.NewString()
	exec(`INSERT INTO knowledge_bases (id, name, visibility, is_published) VALUES ($1, 'read-only test', 'public', true)`, topicID)
	t.Cleanup(func() { exec(`DELETE FROM knowledge_bases WHERE id = $1`, topicID) })
	if _, err := kbmembers.NewStore(pool).JoinPublicKB(ctx, topicID, reader, auth.RoleUser); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, 'view')`, topicID, viewer)

	mw := kbaccess.NewMiddleware(kbaccess.NewStore(pool))
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	use, read, agent := mw.RequireKBUse()(ok), mw.RequireKBRole(kbaccess.RoleView)(ok), mw.RequireKBAgentUse()(ok)
	kbs := kb.NewStore(pool)
	check := func(stage string, userID string, wantUse int, wantReadOnly bool) {
		t.Helper()
		serve := func(h http.Handler, method string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, "/api/kb/"+topicID+"/chat", nil)
			r.SetPathValue("id", topicID)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: userID, Role: auth.RoleUser})))
			return w
		}
		if w := serve(use, http.MethodPost); w.Code != wantUse ||
			(wantUse == http.StatusForbidden) != strings.Contains(w.Body.String(), kbaccess.NotPublishedReadOnlyCode) {
			t.Errorf("%s: use by %s = %d %s, want %d", stage, userID, w.Code, w.Body, wantUse)
		}
		// The agent surfaces (/api/v1, MCP) refuse the staged reader alike.
		if w := serve(agent, http.MethodPost); w.Code != wantUse ||
			(wantUse == http.StatusForbidden) != strings.Contains(w.Body.String(), kbaccess.NotPublishedReadOnlyCode) {
			t.Errorf("%s: agent use by %s = %d %s, want %d", stage, userID, w.Code, w.Body, wantUse)
		}
		if w := serve(read, http.MethodGet); w.Code != http.StatusOK {
			t.Errorf("%s: read by %s = %d, want 200", stage, userID, w.Code)
		}
		row, err := kbs.GetKnowledgeBase(ctx, topicID, userID)
		if err != nil || row == nil {
			t.Fatalf("%s: GetKnowledgeBase = %v, %v", stage, row, err)
		}
		row.ResolveCapabilities(auth.RoleUser)
		if row.ChatReadOnly != wantReadOnly {
			t.Errorf("%s: chatReadOnly for %s = %v, want %v", stage, userID, row.ChatReadOnly, wantReadOnly)
		}
	}

	check("published", reader, http.StatusOK, false)
	exec(`UPDATE knowledge_bases SET is_published = false WHERE id = $1`, topicID)
	check("staged", reader, http.StatusForbidden, true)
	check("staged", viewer, http.StatusOK, false)
	exec(`UPDATE knowledge_bases SET is_published = true WHERE id = $1`, topicID)
	check("published again", reader, http.StatusOK, false)
}
