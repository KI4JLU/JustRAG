//go:build integration

package analytics_test

import (
	"context"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/adminkboverview"
	"github.com/justrag/go-backend/internal/analytics"
)

func TestTopicUsageSurvivesChatDeletion(t *testing.T) {
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("usage tests require DB_* env")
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
	user, kbID, chatID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO users (id, username, password_hash, role) VALUES ($1, $2, 'x', 'user')`, user, user)
	t.Cleanup(func() { exec(`DELETE FROM users WHERE id = $1`, user) })
	exec(`INSERT INTO knowledge_bases (id, name) VALUES ($1, 'usage test')`, kbID)
	t.Cleanup(func() { exec(`DELETE FROM knowledge_bases WHERE id = $1`, kbID) })
	t.Cleanup(func() { exec(`DELETE FROM chats WHERE kb_id = $1`, kbID) })

	// Inserted after the migrations: migration 0141's triggers count them
	// (0142 counted the history that existed when it ran).
	exec(`INSERT INTO chats (id, kb_id, user_id, created_at) VALUES ($1, $2, $3, '2999-10-01 09:00')`, chatID, kbID, user)
	exec(`INSERT INTO messages (chat_id, role, content, created_at) VALUES
		($1, 'user', 'q', '2999-10-01 09:00'), ($1, 'ai', 'a', '2999-10-02 09:00')`, chatID)
	store := analytics.NewStore(pool)
	from := time.Date(2999, 10, 1, 12, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	filters := analytics.Filters{DateRange: analytics.DateRange{From: &from, To: &to}}

	check := func() {
		t.Helper()
		totals, err := store.GetChatStats(ctx, kbID, analytics.Filters{})
		if err != nil {
			t.Fatal(err)
		}
		wantRoles := []analytics.RoleCount{{Role: "user", Count: 1}, {Role: "ai", Count: 1}}
		if totals.TotalChats != 1 || totals.TotalMessages != 2 || !slices.Equal(totals.MessagesByRole, wantRoles) {
			t.Errorf("totals = %+v, want one chat and one message per role", totals)
		}
		activity, err := store.GetActivityStats(ctx, kbID, filters)
		if err != nil {
			t.Fatal(err)
		}
		dayOne := analytics.DateCount{Date: "2999-10-01", Count: 1}
		dayTwo := analytics.DateCount{Date: "2999-10-02", Count: 1}
		if !slices.Equal(activity.ChatsOverTime, []analytics.DateCount{dayOne}) ||
			!slices.Equal(activity.MessagesOverTime, []analytics.DateCount{dayOne, dayTwo}) {
			t.Errorf("activity = %+v, want one chat and a message on each day", activity)
		}
		secondDay := analytics.Filters{DateRange: analytics.DateRange{From: &to, To: &to}}
		dayTotals, err := store.GetChatStats(ctx, kbID, secondDay)
		if err != nil {
			t.Fatal(err)
		}
		if dayTotals.TotalChats != 0 || dayTotals.TotalMessages != 1 || !slices.Equal(dayTotals.MessagesByRole, wantRoles[1:]) {
			t.Errorf("second day = %+v, want just the AI message", dayTotals)
		}
		overview, err := adminkboverview.NewStore(pool).ChatStatsByKB(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if overview[kbID].ChatCount != 1 {
			t.Errorf("admin overview = %+v, want one chat", overview[kbID])
		}
	}
	check()
	exec(`DELETE FROM chats WHERE id = $1`, chatID)
	check()
	exec(`DELETE FROM knowledge_bases WHERE id = $1`, kbID)
	var dailyRows int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM kb_usage_daily WHERE kb_id = $1`, kbID).Scan(&dailyRows); err != nil || dailyRows != 0 {
		t.Fatalf("after deleting the KB: %d usage rows, err %v", dailyRows, err)
	}
}
