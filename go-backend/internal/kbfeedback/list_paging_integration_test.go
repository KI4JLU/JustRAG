//go:build integration

package kbfeedback_test

import (
	"context"
	"testing"

	"github.com/justrag/go-backend/internal/kbfeedback"
)

// Oracle: ListItems' doc — the list is ordered by (created_at, item id) and
// continued by the same pair, so paging to the end yields every item exactly
// once even when items share a timestamp across a page boundary, in the
// order one unpaged call returns them.
func TestListItemsPagesThroughTimestampTies(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)
	for range 5 {
		answer(t, pool, f.kb, f.alice, "negative", "wrong", "falsch", false, false, "")
	}
	exec(t, pool, `INSERT INTO kb_ratings (kb_id, user_id, stars, comment) VALUES ($1::uuid, $2::uuid, 2, 'schwach')`, f.kb, f.bob)
	// Every item at one instant: the timestamp alone cannot order them.
	exec(t, pool, `UPDATE messages m SET feedback_updated_at = '2026-06-01T10:00:00Z'
		FROM chats c WHERE c.id = m.chat_id AND c.kb_id = $1::uuid AND m.feedback IS NOT NULL`, f.kb)
	exec(t, pool, `UPDATE kb_ratings SET updated_at = '2026-06-01T10:00:00Z' WHERE kb_id = $1::uuid`, f.kb)

	all, next, err := store.ListItems(ctx, f.kb, kbfeedback.ListQuery{State: kbfeedback.StateAll, Limit: 200})
	if err != nil || next != nil || len(all) != 6 {
		t.Fatalf("unpaged: %d items, next %v, %v; want 6 and no next page", len(all), next, err)
	}

	var paged []string
	q := kbfeedback.ListQuery{State: kbfeedback.StateAll, Limit: 2}
	for page := 0; ; page++ {
		if page > 5 {
			t.Fatal("paging does not end")
		}
		items, next, err := store.ListItems(ctx, f.kb, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			paged = append(paged, it.ID)
		}
		if next == nil {
			break
		}
		// Round-trip the cursor as a client does.
		c, err := kbfeedback.DecodeItemCursor(next.Encode())
		if err != nil {
			t.Fatal(err)
		}
		q.After = c
	}
	if len(paged) != len(all) {
		t.Fatalf("paged %d items %v, want %d", len(paged), paged, len(all))
	}
	for i := range all {
		if paged[i] != all[i].ID {
			t.Fatalf("item %d: paged %s, unpaged %s (paged %v)", i, paged[i], all[i].ID, paged)
		}
	}
}
