//go:build integration

package codeexec

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

func openMainPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("codeexec integration tests require DB_* env (main Postgres)")
	}
	pool, err := pgxpool.New(context.Background(), fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(os.Getenv("DB_USER")), url.QueryEscape(os.Getenv("DB_PASSWORD")), host, port, name))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func seedUser(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash, role)
		VALUES ($1, 'x', 'user') RETURNING id::text`, fmt.Sprintf("codeexec-%d", time.Now().UnixNano())).Scan(&id); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM user_files WHERE owner_user_id = $1::uuid`, id) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, id)                 //nolint:errcheck
	})
	return id
}

func TestStoredFileRoundTrip(t *testing.T) {
	pool := openMainPool(t)
	ctx := context.Background()
	userA, userB := seedUser(t, pool), seedUser(t, pool)
	store := userfiles.NewStore(pool)
	blobs, err := storage.New(storage.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ing := userfiles.NewIngester(store, blobs, nil)

	path := filepath.Join(t.TempDir(), "upload")
	if err := os.WriteFile(path, []byte("a;b"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	input, _, err := ing.Ingest(ctx, userA, &uploadcheck.Upload{
		File: f, Header: &multipart.FileHeader{Filename: "data.csv", Size: 3}, MimeType: "text/csv",
	})
	if err != nil {
		t.Fatal(err)
	}

	e := NewExecutor(NewClient(startRunner(t, nil).URL, testToken), store, blobs, ing)
	turn := NewTurn(userA, []userfiles.UserFile{*input})
	mustRun(t, e, turn, `open("out/Übersicht.csv", "w").write(open("in/data.csv").read().upper())`)
	outs := turn.Outputs()
	if len(outs) != 1 || outs[0].Name != "Übersicht.csv" {
		t.Fatalf("outputs = %+v", outs)
	}
	row, err := store.Get(ctx, userA, outs[0].ID)
	if err != nil || row.Scope != userfiles.ScopeChat || row.Name != "Übersicht.csv" || row.Size != 3 {
		t.Fatalf("output row = %+v, %v", row, err)
	}
	if b, err := blobs.ReadFile(ctx, row.StoragePath); err != nil || string(b) != "A;B" {
		t.Errorf("blob = %q, %v", b, err)
	}
	if _, err := store.Get(ctx, userB, row.ID); !errors.Is(err, userfiles.ErrNotFound) {
		t.Errorf("user B: %v, want ErrNotFound", err)
	}

	// A turn of B that is handed A's files must not read them.
	text := mustRun(t, e, NewTurn(userB, []userfiles.UserFile{*input, *row}), listInputs)
	if strings.Contains(text, "a;b") || strings.Contains(text, "A;B") {
		t.Errorf("user B read user A's file:\n%s", text)
	}
	wantText(t, text, "unavailable")
}
