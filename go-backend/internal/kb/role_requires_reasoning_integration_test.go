//go:build integration

// Integration tests for roles that require reasoning (migration 0144,
// kbbehavior.RequiresReasoning): the template column through „Vorlagen"'s
// HTTP handler, and the per-turn read of the answering role's setting.
// Skipped when DB_* env is unset.

package kb_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/kb"
	"github.com/justrag/go-backend/internal/kbbehavior"
)

func TestRoleTemplates_RequiresReasoning(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st := kbbehavior.NewTemplateStore(pool)
	id, err := st.Create(ctx, kbbehavior.TemplateInput{
		Icon: "file-check", Enabled: true, RequiresReasoning: true,
		Name: kbbehavior.Texts{DE: "VWN-Prüfung"}, Prompt: kbbehavior.Texts{DE: "Du prüfst Nachweise."},
		Cover: kbbehavior.Cover{From: "#112233", To: "#112233"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		pool.Exec(ctx, `DELETE FROM role_templates WHERE id = $1`, id) //nolint:errcheck
		_ = st.Refresh(ctx)
	})
	state := func() (listed, catalog bool) {
		t.Helper()
		list, err := st.List(ctx)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		i := slices.IndexFunc(list, func(r kbbehavior.AdminTemplate) bool { return r.ID == id })
		roles := kbbehavior.CatalogFor("de").Roles
		j := slices.IndexFunc(roles, func(r kbbehavior.CatalogRole) bool { return r.ID == id })
		if i < 0 || j < 0 {
			t.Fatal("created template not listed")
		}
		return list[i].RequiresReasoning, roles[j].RequiresReasoning
	}
	if l, c := state(); !l || !c {
		t.Fatalf("after create: listed %v, catalog %v; want both true", l, c)
	}

	h := kbbehavior.NewTemplatesHandler(st, func(kbbehavior.TemplateStart) error { return nil })
	put := func(body string) {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/api/admin/role-templates/"+id, strings.NewReader(body))
		req.SetPathValue("roleId", id)
		rec := httptest.NewRecorder()
		h.Update(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
		}
	}
	base := `"icon":"file-check","isDefault":false,"enabled":true,"name":{"de":"VWN-Prüfung","en":""},
		"description":{"de":"","en":""},"prompt":{"de":"Du prüfst Nachweise.","en":""},
		"cover":{"from":"#112233","to":"#112233"},"start":null`

	// A client from before the setting sends no requiresReasoning: kept.
	put(`{` + base + `}`)
	if l, _ := state(); !l {
		t.Fatal("a save without requiresReasoning must keep the stored value")
	}
	put(`{` + base + `,"RequiresReasoning":false}`) // any casing, as the decoder
	if l, _ := state(); l {
		t.Fatal("a field in another casing must not count as omitted")
	}
	put(`{` + base + `,"requiresReasoning":true}`)
	put(`{` + base + `,"requiresReasoning":false}`)
	if l, c := state(); l || c {
		t.Fatalf("after switching off: listed %v, catalog %v; want both false", l, c)
	}
}

func TestKBRoleRequiresReasoning(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	owner := insertUser(t, pool, "rr-owner")
	kbID := insertKBForPending(t, pool, owner)
	s := kb.NewStore(pool)

	// No behavior stored (NULL): the legacy role, which never required it.
	if _, err := pool.Exec(ctx, `UPDATE knowledge_bases SET behavior = NULL WHERE id = $1::uuid`, kbID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.KBRoleRequiresReasoning(ctx, kbID); err != nil || got {
		t.Fatalf("NULL behavior = %v, %v; want false", got, err)
	}

	setBehavior := func(active string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE knowledge_bases SET behavior = jsonb_build_object(
			'version', 1, 'activeRoleId', $2::text, 'roleRules', '{}'::jsonb,
			'customRoles', '[{"id":"vwn","name":"VWN","prompt":"P","requiresReasoning":true},
			                 {"id":"chatty","name":"Chat","prompt":"P"}]'::jsonb)
			WHERE id = $1::uuid`, kbID, active); err != nil {
			t.Fatal(err)
		}
	}
	setBehavior("vwn")
	if got, err := s.KBRoleRequiresReasoning(ctx, kbID); err != nil || !got {
		t.Fatalf("active role requires it = %v, %v; want true", got, err)
	}

	// A chat started in another role answers in that role.
	var chatID string
	if err := pool.QueryRow(ctx, `INSERT INTO chats (kb_id, user_id, title, role_id)
		VALUES ($1::uuid, $2::uuid, 'rr', 'chatty') RETURNING id::text`, kbID, owner).Scan(&chatID); err != nil {
		t.Fatalf("insert chat: %v", err)
	}
	t.Cleanup(func() { pool.Exec(context.Background(), `DELETE FROM chats WHERE id = $1::uuid`, chatID) }) //nolint:errcheck
	if got, err := kbbehavior.RoleRequiresReasoning(ctx, pool, kbID, chatID); err != nil || got {
		t.Fatalf("chat in a role without it = %v, %v; want false", got, err)
	}

	setBehavior("chatty")
	if got, err := s.KBRoleRequiresReasoning(ctx, kbID); err != nil || got {
		t.Fatalf("active role without it = %v, %v; want false", got, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE chats SET role_id = 'vwn' WHERE id = $1::uuid`, chatID); err != nil {
		t.Fatal(err)
	}
	if got, err := kbbehavior.RoleRequiresReasoning(ctx, pool, kbID, chatID); err != nil || !got {
		t.Fatalf("chat in a role that requires it = %v, %v; want true", got, err)
	}
	// A KB that does not exist reads as false, not as an error.
	if got, err := s.KBRoleRequiresReasoning(ctx, "00000000-0000-0000-0000-000000000000"); err != nil || got {
		t.Fatalf("missing KB = %v, %v", got, err)
	}
}
