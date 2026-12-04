//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestListAllChatsPages(t *testing.T) {
	pool := conflictTestPool(t)
	ctx := context.Background()
	h := NewHandler(NewStore(pool), nil, nil)
	kept := seedChat(t, pool, "history-page")
	own, caller := chatOwner(t, pool, kept)
	ensureOwner(t, pool, own, caller)
	otherChat := seedChat(t, pool, "other-history")
	hidden, other := chatOwner(t, pool, otherChat)
	ensureOwner(t, pool, hidden, other)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	topic := func(visibility string, published, auto bool) string {
		t.Helper()
		id := uuid.NewString()
		exec("INSERT INTO knowledge_bases (id,name,visibility,is_published,auto_subscribe) VALUES ($1,'history',$2,$3,$4)", id, visibility, published, auto)
		t.Cleanup(func() { exec("DELETE FROM knowledge_bases WHERE id = $1", id) })
		return id
	}
	shared := topic("private", false, false)
	public := topic("public", true, false)
	auto := topic("public", true, true)
	optOut := topic("public", true, true)
	staged := topic("public", false, false)
	exec("INSERT INTO kb_members (kb_id,user_id,role) VALUES ($1,$2,'edit'), ($3,$2,'admin'), ($4,$2,'edit')", shared, caller, staged, optOut)
	exec("INSERT INTO kb_subscriptions (kb_id,user_id,state) VALUES ($1,$2,'opted_out'), ($3,$2,'subscribed')", optOut, caller, public)
	discover := topic("public", true, false)

	epoch := time.Date(2026, 6, 1, 0, 0, 0, 123456000, time.UTC)
	exec("UPDATE chats SET updated_at=$2::timestamp, pinned_at=$2::timestamp WHERE id=$1", kept, epoch.Add(-time.Hour))
	var filed, sectionID string
	if err := pool.QueryRow(ctx, "INSERT INTO chat_sections (name,user_id) VALUES ('filed',$1) RETURNING id", caller).Scan(&sectionID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO chats (kb_id,user_id,title,updated_at,section_id,pinned_at)
		VALUES ($1,$2,'filed',$3::timestamp,$4,$3::timestamp) RETURNING id`, shared, caller, epoch, sectionID).Scan(&filed); err != nil {
		t.Fatal(err)
	}
	// Filed without pinned_at: the schema allows it, and the paged contract
	// keeps it (the legacy query counted it as plain).
	var sectionOnly string
	if err := pool.QueryRow(ctx, `INSERT INTO chats (kb_id,user_id,title,updated_at,section_id)
		VALUES ($1,$2,'section-only',$3::timestamp,$4) RETURNING id`, shared, caller, epoch.Add(-30*time.Minute), sectionID).Scan(&sectionOnly); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO chats (kb_id,user_id,title) VALUES ($1,$2,'revoked'), ($3,$4,'foreign')", hidden, caller, own, other)
	exec("INSERT INTO chats (user_id,title,type) VALUES ($1,'library','library')", caller)
	// IDs increase with the title. Four-way ties cross page boundaries in
	// both sorts, and the two timestamps put opposite groups first.
	prefix := uuid.NewString()[:24]
	for i, kbID := range []string{own, shared, public, discover, auto, optOut, staged, own} {
		exec(`INSERT INTO chats (id,kb_id,user_id,title,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6)`,
			fmt.Sprintf("%s%012d", prefix, i+1), kbID, caller, strconv.Itoa(i+1),
			epoch.Add(time.Duration(i/4)*time.Hour), epoch.Add(time.Duration(1-i/4)*time.Hour))
	}
	// Chat rows and the user's section must be gone before topic/user cleanup.
	t.Cleanup(func() {
		exec("DELETE FROM chats WHERE user_id = $1 OR (user_id=$2 AND kb_id=$3)", caller, other, own)
		exec("DELETE FROM chat_sections WHERE id=$1", sectionID)
	})

	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"default activity", "", []string{"4", "3", "2", "1", "8", "7", "6", "5"}},
		{"created", "sort=created", []string{"8", "7", "6", "5", "4", "3", "2", "1"}},
		{"kb", "kbId=urn:uuid:" + own, []string{"1", "8"}},
		{"owned", "section=my-topics", []string{"1", "8"}},
		{"shared and subscribed", "section=shared-topics", []string{"3", "2", "7", "5"}},
		{"discover and opted out", "section=discover", []string{"4", "6"}},
		{"since inclusive", "since=2026-06-01T03:00:00.123456%2B02:00&sort=created", []string{"4", "3", "2", "1"}},
		{"since submicrosecond", "since=2026-06-01T00:00:00.12345600001Z", []string{"4", "3", "2", "1"}},
		{"combined", "section=my-topics&kbId=" + own + "&since=2026-06-01T01:00:00Z", []string{"1"}},
		{"no matches", "kbId=" + hidden, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			query := "limit=2&" + tc.query
			for i := 0; ; i++ {
				w := historyRequest(h, caller, query)
				if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-cache" {
					t.Fatalf("page %d: status %d, body %s", i, w.Code, w.Body)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil {
					t.Fatal(err)
				}
				var page historyPage
				if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
					t.Fatal(err)
				}
				if page.Chats == nil || len(page.Chats) > 2 || fields["nextCursor"] == nil {
					t.Fatalf("invalid page: %s", w.Body)
				}
				if i == 0 {
					if page.Kept == nil || len(page.Kept) != 3 || page.Kept[0].ID != filed || page.Kept[1].ID != sectionOnly || page.Kept[2].ID != kept {
						t.Fatalf("unfiltered kept rows: %s", w.Body)
					}
				} else if _, present := fields["kept"]; present {
					t.Fatalf("continued page contains kept: %s", w.Body)
				}
				for _, c := range page.Chats {
					got = append(got, c.Title)
				}
				if page.NextCursor == nil {
					break
				}
				if len(page.Chats) != 2 || len(got) >= len(tc.want) {
					t.Fatalf("unexpected continuation after %q", got)
				}
				query = "limit=2&" + tc.query + "&cursor=" + url.QueryEscape(*page.NextCursor)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("collected titles %q, want %q", got, tc.want)
			}
		})
	}
}

func TestListAllChatsKeptCap(t *testing.T) {
	pool := conflictTestPool(t)
	store := NewStore(pool)
	ctx := t.Context()
	plain := seedChat(t, pool, "history-kept-cap")
	kb, caller := chatOwner(t, pool, plain)
	ensureOwner(t, pool, kb, caller)
	h := NewHandler(store, nil, nil)
	readPage := func() historyPage {
		t.Helper()
		w := historyRequest(h, caller, "limit=200")
		var p historyPage
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != http.StatusOK {
			t.Fatalf("status %d, body %s, error %v", w.Code, w.Body, err)
		}
		if len(p.Chats) != 1 || p.Chats[0].ID != plain || p.NextCursor != nil {
			t.Fatalf("one plain chat should need one page, got %v, %v", p.Chats, p.NextCursor)
		}
		return p
	}
	if got := readPage().Kept; got == nil || len(got) != 0 {
		t.Fatalf("want empty array on first page, got %#v", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO chats (kb_id,user_id,title,pinned_at,updated_at)
		SELECT $1::uuid,$2::uuid,i::text,now(),timestamp '2026-01-01' + i * interval '1 second'
		FROM generate_series(0,$3::int) i`, kb, caller, MaxPinnedOrder); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM chats WHERE user_id=$1 AND pinned_at IS NOT NULL", caller); err != nil {
			t.Error(err)
		}
	})
	got := readPage().Kept
	if len(got) != MaxPinnedOrder || got[0].Title != strconv.Itoa(MaxPinnedOrder) || got[len(got)-1].Title != "1" {
		t.Fatalf("want the %d newest kept chats, got %d", MaxPinnedOrder, len(got))
	}
}
