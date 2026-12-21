// Package agentresults keeps the full text of agent tool results that were
// shortened for the model: a small row per result in Postgres, the text in the
// object storage. Results go with their chat, after Retention without activity
// in it, or, oldest first, when a limit is reached.
package agentresults

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/safego"
)

const (
	// MaxResult is the most text of one result that is kept.
	MaxResult    = 1 << 20
	MaxChatBytes = 5 << 20
	MaxUserBytes = 50 << 20
	// Retention is how long results stay after the chat's last activity.
	Retention = 30 * 24 * time.Hour

	// maxLineBytes wraps longer lines: a page or a JSON answer can be one
	// line, of which the file tools show only the start.
	maxLineBytes = 1500
	keyPrefix    = "agent-results/"
	// writeGrace is how long a row may wait for its file before the sweep
	// takes it for the rest of a crash.
	writeGrace = time.Hour
	purgeBatch = 100
	// purgeTimeout bounds the purge right after a deletion.
	purgeTimeout = 20 * time.Second
	uploads      = 4
)

// Files is the part of storage.Storage the store uses.
type Files interface {
	StoreFile(ctx context.Context, storagePath string, content []byte, contentType string) error
	ReadFile(ctx context.Context, storagePath string) ([]byte, error)
	DeleteFile(ctx context.Context, storagePath string) error
}

// Store saves and reads the results of agent chats.
type Store struct {
	pool    *pgxpool.Pool
	files   Files
	purging atomic.Bool
}

// New returns a store over pool and files.
func New(pool *pgxpool.Pool, files Files) *Store { return &Store{pool: pool, files: files} }

// Item is one result to save.
type Item struct {
	// Label becomes part of the file name, such as a page's host.
	Label string
	// Actor is the agent that called the tool, Revision the plugin commit of a
	// plugin's sub-agent.
	Actor, Revision, Tool string
	// KBID is the topic the result can hold content of, "" for none.
	KBID string
	// URL and Title name a web page.
	URL, Title string
	Text       string
	// Max lowers MaxResult for this item when positive.
	Max int
}

// Result is a saved result without its text.
type Result struct {
	Name, Actor, Revision, Tool, KBID, URL, Title string
	Size                                          int64
	CreatedAt                                     time.Time
}

const chatOwned = `SELECT 1 FROM chats c WHERE c.id=$1 AND c.user_id=$2 AND c.type='agent'`

// Save keeps items for the user's chat and returns the file name of each, ""
// for one that could not be stored. Over a limit, the oldest results go, once
// the new ones are safe.
func (s *Store) Save(ctx context.Context, chatID, userID string, items []Item) ([]string, error) {
	names, ids, keys, texts := make([]string, len(items)), make([]string, len(items)), make([]string, len(items)), make([]string, len(items))
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		// The chat row first, as every delete of a chat takes it.
		var owned int
		if err := tx.QueryRow(ctx, chatOwned+` FOR KEY SHARE`, chatID, userID).Scan(&owned); err != nil {
			return fmt.Errorf("lock chat: %w", err)
		}
		for i, it := range items {
			limit := MaxResult
			if it.Max > 0 {
				limit = min(limit, it.Max)
			}
			texts[i] = fit(it.Text, limit)
			ids[i] = uuid.NewString()
			keys[i] = keyPrefix + ids[i] + ".txt"
			names[i] = fileName(ids[i], it.Label)
			if _, err := tx.Exec(ctx, `INSERT INTO harness_saved_results(id,chat_id,name,storage_key,actor,revision,tool,kb_id,url,title,size,original_size)
				VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,$9,$10,$11,$12)`, ids[i], chatID, names[i], keys[i], it.Actor, it.Revision, it.Tool, it.KBID,
				pgxutil.Text(it.URL), pgxutil.Text(it.Title), len(texts[i]), len(it.Text)); err != nil {
				return fmt.Errorf("insert result: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("agentresults: save: %w", err)
	}
	written := make([]bool, len(items))
	var g errgroup.Group
	g.SetLimit(uploads)
	for i := range items {
		g.Go(func() (err error) {
			defer func() {
				if err != nil {
					logctx.From(ctx).Error("agentresults: store file panicked", "tool", items[i].Tool, "error", err)
				}
			}()
			defer safego.RecoverError(&err)
			if ctx.Err() != nil {
				return nil // out of time while it waited for a slot
			}
			if err := s.files.StoreFile(ctx, keys[i], []byte(texts[i]), "text/plain; charset=utf-8"); err != nil {
				logctx.From(ctx).Warn("agentresults: store file", "tool", items[i].Tool, "error", err)
				return nil
			}
			written[i] = true
			return nil
		})
	}
	_ = g.Wait()
	var done []string
	for i, ok := range written {
		if ok {
			done = append(done, ids[i])
		}
	}
	shown, err := s.publish(ctx, userID, done)
	if err != nil {
		// The rows stay unfinished, which the sweep cleans up.
		return nil, fmt.Errorf("agentresults: save: %w", err)
	}
	for i, it := range items {
		if slices.Contains(shown, ids[i]) {
			logctx.From(ctx).Info("agentresults: saved", "tool", it.Tool, "bytes", len(it.Text), "saved_bytes", len(texts[i]))
			continue
		}
		names[i] = ""
	}
	return names, nil
}

// publish shows the written results whose chat is still there and applies the
// limits. The other rows stay unfinished for the sweep, which deletes their
// files after writeGrace: only then can no upload be under way.
func (s *Store) publish(ctx context.Context, userID string, ids []string) (shown []string, err error) {
	if len(ids) == 0 {
		return nil, nil
	}
	err = pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE harness_saved_results SET stored=true WHERE id=ANY($1::uuid[]) AND chat_id IS NOT NULL`, ids); err != nil {
			return fmt.Errorf("publish results: %w", err)
		}
		if err := applyLimits(ctx, tx, userID); err != nil {
			return err
		}
		// After a slow upload, newer results can have taken the room already.
		rows, err := tx.Query(ctx, `SELECT id::text FROM harness_saved_results WHERE id=ANY($1::uuid[]) AND chat_id IS NOT NULL`, ids)
		if err != nil {
			return fmt.Errorf("publish results: %w", err)
		}
		if shown, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return fmt.Errorf("publish results: %w", err)
		}
		return nil
	})
	return shown, err
}

// lockUser serializes what adds results of one user until tx ends: their limit
// spans chats, and agents of one chat save at once.
func lockUser(ctx context.Context, tx pgx.Tx, userID string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('justrag.agent_results:' || $1::text, 0))`, userID); err != nil {
		return fmt.Errorf("lock results: %w", err)
	}
	return nil
}

// applyLimits lets the oldest results over a limit go: first in each chat, then
// among what is left of the user's. A branch counts the results it shares.
func applyLimits(ctx context.Context, tx pgx.Tx, userID string) error {
	if _, err := tx.Exec(ctx, `WITH kept AS (
			SELECT r.id, r.size, r.created_at, sum(r.size) OVER (PARTITION BY r.chat_id ORDER BY r.created_at DESC, r.id) AS in_chat
			FROM harness_saved_results r JOIN chats c ON c.id=r.chat_id WHERE c.user_id=$1 AND r.stored
		), over AS (
			SELECT id FROM kept WHERE in_chat>$3
			UNION ALL
			SELECT id FROM (SELECT id, sum(size) OVER (ORDER BY created_at DESC, id) AS in_all FROM kept WHERE in_chat<=$3) t WHERE in_all>$2
		) UPDATE harness_saved_results r SET chat_id=NULL FROM over WHERE r.id=over.id`, userID, MaxUserBytes, MaxChatBytes); err != nil {
		return fmt.Errorf("drop oldest results: %w", err)
	}
	return nil
}

const visible = ` FROM harness_saved_results r WHERE r.chat_id=$1 AND r.stored AND EXISTS (` + chatOwned + `)`

// List returns the results of the user's chat, by name.
func (s *Store) List(ctx context.Context, chatID, userID string) ([]Result, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.name,r.actor,r.revision,r.tool,COALESCE(r.kb_id::text,''),r.url,r.title,r.size,r.created_at`+visible+` ORDER BY r.name COLLATE "C"`, chatID, userID)
	if err != nil {
		return nil, fmt.Errorf("agentresults: list: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Result, error) {
		var r Result
		err := row.Scan(&r.Name, &r.Actor, &r.Revision, &r.Tool, &r.KBID, &r.URL, &r.Title, &r.Size, &r.CreatedAt)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("agentresults: list: %w", err)
	}
	return out, nil
}

// Texts reads the named results of the user's chat. One that is gone is
// missing from the result.
func (s *Store) Texts(ctx context.Context, chatID, userID string, names []string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.name,r.storage_key`+visible+` AND r.name=ANY($3)`, chatID, userID, names)
	if err != nil {
		return nil, fmt.Errorf("agentresults: read: %w", err)
	}
	keys := map[string]string{}
	var name, key string
	if _, err := pgx.ForEachRow(rows, []any{&name, &key}, func() error { keys[name] = key; return nil }); err != nil {
		return nil, fmt.Errorf("agentresults: read: %w", err)
	}
	out := make(map[string]string, len(keys))
	for name, key := range keys {
		text, err := s.files.ReadFile(ctx, key)
		if err != nil {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("agentresults: read: %w", err)
			}
			logctx.From(ctx).Warn("agentresults: read file", "error", err)
			continue
		}
		out[name] = string(text)
	}
	return out, nil
}

// CopyTx gives the branch dest the results of source. Both share the files;
// the source's rows are locked until tx ends, so that nothing lets a file go
// while the branch does not show yet.
func CopyTx(ctx context.Context, tx pgx.Tx, userID, source, dest string) error {
	if err := lockUser(ctx, tx, userID); err != nil {
		return fmt.Errorf("agentresults: copy to branch: %w", err)
	}
	tag, err := tx.Exec(ctx, `WITH src AS (SELECT * FROM harness_saved_results WHERE chat_id=$1 AND stored FOR UPDATE)
		INSERT INTO harness_saved_results(chat_id,name,storage_key,actor,revision,tool,kb_id,url,title,size,original_size,stored,created_at)
		SELECT $2,name,storage_key,actor,revision,tool,kb_id,url,title,size,original_size,true,created_at FROM src`, source, dest)
	if err != nil {
		return fmt.Errorf("agentresults: copy to branch: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if err := applyLimits(ctx, tx, userID); err != nil {
		return fmt.Errorf("agentresults: copy to branch: %w", err)
	}
	return nil
}

// Sweep lets expired results and the rests of failed writes go, and deletes
// everything that belongs to no chat any more.
func (s *Store) Sweep(ctx context.Context) (int, error) {
	// The lock reads a chat's activity again after a turn that started meanwhile;
	// one that is starting now is skipped.
	if _, err := s.pool.Exec(ctx, `WITH idle AS MATERIALIZED (SELECT c.id FROM chats c WHERE c.updated_at < now()-$1::interval
			AND EXISTS (SELECT 1 FROM harness_saved_results r WHERE r.chat_id=c.id AND r.created_at < now()-$1::interval)
			FOR NO KEY UPDATE OF c SKIP LOCKED)
		UPDATE harness_saved_results r SET chat_id=NULL WHERE r.chat_id IS NOT NULL AND (
			r.created_at < now()-$1::interval AND r.chat_id IN (SELECT id FROM idle)
			OR NOT r.stored AND r.created_at < now()-$2::interval)`, Retention, writeGrace); err != nil {
		return 0, fmt.Errorf("agentresults: expire: %w", err)
	}
	deleted, after := 0, uuid.Nil.String()
	var failed error
	for {
		n, last, err := s.purge(ctx, after)
		deleted += n
		if err != nil {
			failed = err
		}
		if last == "" || ctx.Err() != nil {
			return deleted, failed
		}
		after = last
	}
}

// Purge deletes one batch of results without a chat, for right after a
// deletion. The rest is left to Sweep, and so is everything while another
// Purge runs: many deletions at once must not hold a connection each.
func (s *Store) Purge(ctx context.Context) (int, error) {
	if !s.purging.CompareAndSwap(false, true) {
		return 0, nil
	}
	defer s.purging.Store(false)
	ctx, cancel := context.WithTimeout(ctx, purgeTimeout)
	defer cancel()
	n, _, err := s.purge(ctx, uuid.Nil.String())
	return n, err
}

// purge deletes the files and rows of a batch after the id after and returns
// its last id, "" at the end. A file that cannot be deleted keeps its row for
// the next time. Purges at the same time take different rows.
func (s *Store) purge(ctx context.Context, after string) (deleted int, last string, err error) {
	var failed error
	err = pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT r.id::text, r.storage_key, EXISTS (SELECT 1 FROM harness_saved_results o WHERE o.storage_key=r.storage_key AND o.chat_id IS NOT NULL)
			FROM harness_saved_results r WHERE r.chat_id IS NULL AND r.id>$1 AND (r.stored OR r.created_at < now()-$3::interval)
			ORDER BY r.id LIMIT $2 FOR UPDATE OF r SKIP LOCKED`, after, purgeBatch, writeGrace)
		if err != nil {
			return fmt.Errorf("agentresults: purge: %w", err)
		}
		type dead struct {
			ID, Key string
			Shared  bool
		}
		batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dead])
		if err != nil {
			return fmt.Errorf("agentresults: purge: %w", err)
		}
		if len(batch) == 0 {
			return nil
		}
		last = batch[len(batch)-1].ID
		var gone []string
		for _, d := range batch {
			if !d.Shared {
				if err := s.files.DeleteFile(ctx, d.Key); err != nil && !errors.Is(err, fs.ErrNotExist) {
					failed = fmt.Errorf("agentresults: delete file: %w", err)
					if ctx.Err() != nil {
						break
					}
					continue
				}
			}
			gone = append(gone, d.ID)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM harness_saved_results WHERE id=ANY($1::uuid[])`, gone); err != nil {
			return fmt.Errorf("agentresults: purge rows: %w", err)
		}
		deleted = len(gone)
		return nil
	})
	if err != nil {
		return 0, "", err
	}
	return deleted, last, failed
}

// fileName is unique in a chat and says what the file holds.
func fileName(id, label string) string {
	label = strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return '-'
	}, label), "-.")
	if len(label) > 60 {
		label = strings.TrimRight(label[:60], "-.")
	}
	id = strings.ReplaceAll(id, "-", "")[:12]
	if label == "" {
		return id + ".txt"
	}
	return id + "-" + label + ".txt"
}

// fit makes text storable: valid UTF-8, at most limit bytes with a note about
// a cut, and no line too long to be shown. The line breaks added for that come
// on top of limit: a text that fits is kept whole.
func fit(text string, limit int) string {
	total := len(text)
	text = pgxutil.Text(text)
	if len(text) <= limit {
		return wrap(text)
	}
	note := fmt.Sprintf("\n[The saved copy ends here. The complete result had %d bytes.]", total)
	if len(note) >= limit {
		note = ""
	}
	limit -= len(note)
	return cut(wrap(cut(text, limit)), limit) + note
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// wrap breaks lines over maxLineBytes, at a space where there is one.
func wrap(text string) string {
	var b strings.Builder
	b.Grow(len(text) + len(text)/maxLineBytes + 1)
	for line := range strings.Lines(text) {
		for len(line) > maxLineBytes {
			head := cut(line, maxLineBytes)
			if i := strings.LastIndexByte(head, ' '); i > maxLineBytes/2 {
				head = head[:i+1]
			}
			b.WriteString(head)
			b.WriteByte('\n')
			line = line[len(head):]
		}
		b.WriteString(line)
	}
	return b.String()
}
