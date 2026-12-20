package notifications

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/pgxutil"
)

// ErrNotFound is returned for an unknown id or one of another user.
var ErrNotFound = errors.New("notifications: not found")

// ErrSuperseded is returned when an entry cannot be marked unread because a
// newer unread entry for the same topic already carries its updates.
var ErrSuperseded = errors.New("notifications: superseded by a newer unread entry")

// ListQuery selects a page of a user's entries.
type ListQuery struct {
	UnreadOnly bool
	Category   Category // "" = all
	Limit      int
	Before     *Cursor
}

// Cursor is a keyset position: entries strictly older than it.
type Cursor struct {
	CreatedAt time.Time
	ID        string
}

// Encode returns the opaque cursor string.
func (c Cursor) Encode() string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID))
}

// DecodeCursor parses a cursor string.
func DecodeCursor(s string) (*Cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("decode cursor: %w", err)
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok {
		return nil, errors.New("decode cursor: malformed")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, fmt.Errorf("decode cursor: %w", err)
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("decode cursor: %w", err)
	}
	return &Cursor{CreatedAt: t, ID: u.String()}, nil
}

// Counts is the per-category count over a list's read filter.
type Counts struct {
	All           int `json:"all"`
	Topics        int `json:"topics"`
	Shares        int `json:"shares"`
	Processing    int `json:"processing"`
	Announcements int `json:"announcements"`
}

// Created is one recipient's row written by Create.
type Created struct {
	Notification
	UserID string
	// Inserted is false when the event was merged into an unread entry.
	Inserted bool
	Delivery Delivery
}

// PGStore is the Postgres-backed notification store.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a PGStore over the main pool.
func NewStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// selectCols reads a notification row joined with its actor (alias a).
const selectCols = `
	n.id::text, n.type, n.created_at, n.read_at,
	COALESCE(n.kb_id::text, ''), COALESCE(n.file_id::text, ''), COALESCE(n.chat_id::text, ''),
	COALESCE(n.actor_id::text, ''),
	COALESCE(NULLIF(btrim(concat_ws(' ', a.first_name, a.last_name)), ''), a.username, ''),
	n.data`

func scanNotification(row pgx.Row) (Notification, error) {
	var (
		n         Notification
		typ       string
		actorID   string
		actorName string
		data      []byte
	)
	if err := row.Scan(&n.ID, &typ, &n.CreatedAt, &n.ReadAt, &n.KBID, &n.FileID, &n.ChatID,
		&actorID, &actorName, &data); err != nil {
		return Notification{}, err
	}
	n.Type = Type(typ)
	n.Category = n.Type.Category()
	if actorID != "" {
		n.Actor = &Actor{ID: actorID, Name: actorName}
	}
	n.Data = map[string]any{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &n.Data); err != nil {
			return Notification{}, fmt.Errorf("decode data: %w", err)
		}
	}
	return n, nil
}

// List returns one page of userID's entries, newest first, and the next
// cursor ("" on the last page). Entries of unknown types (written by a newer
// version during a rolling deploy) are skipped by the type filter.
func (s *PGStore) List(ctx context.Context, userID string, q ListQuery) ([]Notification, string, error) {
	types := make([]string, 0, len(AllTypes))
	if q.Category != "" {
		types = typesOf(q.Category)
	} else {
		for _, t := range AllTypes {
			types = append(types, string(t))
		}
	}
	args := []any{userID, types, q.UnreadOnly, q.Limit + 1}
	cursorClause := ""
	if q.Before != nil {
		args = append(args, q.Before.CreatedAt, q.Before.ID)
		cursorClause = `AND (n.created_at, n.id) < ($5, $6::uuid)`
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+selectCols+`
		FROM notifications n
		LEFT JOIN users a ON a.id = n.actor_id
		WHERE n.user_id = $1::uuid AND n.type = ANY($2::text[])
		  AND (NOT $3 OR n.read_at IS NULL) `+cursorClause+`
		ORDER BY n.created_at DESC, n.id DESC
		LIMIT $4`, args...)
	if err != nil {
		return nil, "", fmt.Errorf("notifications list: %w", err)
	}
	defer rows.Close()
	out := make([]Notification, 0, q.Limit+1)
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, "", fmt.Errorf("notifications list: scan: %w", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("notifications list: %w", err)
	}
	next := ""
	if len(out) > q.Limit {
		out = out[:q.Limit]
		last := out[len(out)-1]
		next = Cursor{CreatedAt: last.CreatedAt, ID: last.ID}.Encode()
	}
	return out, next, nil
}

// Get returns one of userID's entries.
func (s *PGStore) Get(ctx context.Context, userID, id string) (Notification, error) {
	n, err := scanNotification(s.pool.QueryRow(ctx, `
		SELECT `+selectCols+`
		FROM notifications n
		LEFT JOIN users a ON a.id = n.actor_id
		WHERE n.user_id = $1::uuid AND n.id = $2::uuid`, userID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Notification{}, ErrNotFound
	}
	if err != nil {
		return Notification{}, fmt.Errorf("notifications get: %w", err)
	}
	return n, nil
}

// GetByBroadcast returns userID's entry of a broadcast.
func (s *PGStore) GetByBroadcast(ctx context.Context, userID, broadcastID string) (Notification, error) {
	n, err := scanNotification(s.pool.QueryRow(ctx, `
		SELECT `+selectCols+`
		FROM notifications n
		LEFT JOIN users a ON a.id = n.actor_id
		WHERE n.user_id = $1::uuid AND n.broadcast_id = $2::uuid`, userID, broadcastID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Notification{}, ErrNotFound
	}
	if err != nil {
		return Notification{}, fmt.Errorf("notifications get by broadcast: %w", err)
	}
	return n, nil
}

// Counts returns the per-category counts of userID's entries (unread only
// when unreadOnly).
func (s *PGStore) Counts(ctx context.Context, userID string, unreadOnly bool) (Counts, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT type, count(*) FROM notifications
		WHERE user_id = $1::uuid AND (NOT $2 OR read_at IS NULL)
		GROUP BY type`, userID, unreadOnly)
	if err != nil {
		return Counts{}, fmt.Errorf("notifications counts: %w", err)
	}
	defer rows.Close()
	var c Counts
	for rows.Next() {
		var (
			typ string
			n   int
		)
		if err := rows.Scan(&typ, &n); err != nil {
			return Counts{}, fmt.Errorf("notifications counts: scan: %w", err)
		}
		switch Type(typ).Category() {
		case CategoryTopics:
			c.Topics += n
		case CategoryShares:
			c.Shares += n
		case CategoryProcessing:
			c.Processing += n
		case CategoryAnnouncements:
			c.Announcements += n
		default:
			continue // unknown type: not listed, not counted
		}
		c.All += n
	}
	if err := rows.Err(); err != nil {
		return Counts{}, fmt.Errorf("notifications counts: %w", err)
	}
	return c, nil
}

// Unread returns userID's unread state.
func (s *PGStore) Unread(ctx context.Context, userID string) (Unread, error) {
	known := make([]string, 0, len(AllTypes))
	for _, t := range AllTypes {
		known = append(known, string(t))
	}
	var u Unread
	err := s.pool.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE NOT (type = ANY($2::text[]))),
			count(*) FILTER (WHERE type = ANY($2::text[]))
		FROM notifications
		WHERE user_id = $1::uuid AND read_at IS NULL AND type = ANY($3::text[])`,
		userID, announcementTypes, known).Scan(&u.Count, &u.Announcements)
	if err != nil {
		return Unread{}, fmt.Errorf("notifications unread: %w", err)
	}
	return u, nil
}

// SetRead marks one entry read (read=true) or unread. A coalesced entry
// cannot be marked unread while a newer unread entry holds its key (at most
// one unread entry per key): that returns ErrSuperseded.
func (s *PGStore) SetRead(ctx context.Context, userID, id string, read bool) error {
	var (
		tag pgconn.CommandTag
		err error
	)
	if read {
		tag, err = s.pool.Exec(ctx, `
			UPDATE notifications SET read_at = COALESCE(read_at, now())
			WHERE user_id = $1::uuid AND id = $2::uuid`, userID, id)
	} else {
		tag, err = s.pool.Exec(ctx, `
			UPDATE notifications n SET read_at = NULL
			WHERE n.user_id = $1::uuid AND n.id = $2::uuid
			  AND (n.coalesce_key IS NULL OR n.read_at IS NULL OR NOT EXISTS (
			    SELECT 1 FROM notifications o
			    WHERE o.user_id = n.user_id AND o.coalesce_key = n.coalesce_key AND o.read_at IS NULL))`,
			userID, id)
	}
	if err != nil && !read && pgxutil.IsUniqueViolation(err) {
		// A concurrent request made another entry with this key unread first.
		return ErrSuperseded
	}
	if err != nil {
		return fmt.Errorf("notifications set read: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Either not found, or the unread guard above held: tell them apart.
		var exists bool
		if err := s.pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM notifications WHERE user_id = $1::uuid AND id = $2::uuid)`,
			userID, id).Scan(&exists); err != nil {
			return fmt.Errorf("notifications set read: %w", err)
		}
		if !exists {
			return ErrNotFound
		}
		return ErrSuperseded
	}
	return nil
}

// ReadAll marks every unread entry of userID read (of one category when
// set) and returns how many changed.
func (s *PGStore) ReadAll(ctx context.Context, userID string, c Category) (int64, error) {
	var types []string
	if c != "" {
		types = typesOf(c)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE notifications SET read_at = now()
		WHERE user_id = $1::uuid AND read_at IS NULL
		  AND ($2::text[] IS NULL OR type = ANY($2::text[]))`, userID, types)
	if err != nil {
		return 0, fmt.Errorf("notifications read all: %w", err)
	}
	return tag.RowsAffected(), nil
}

// Delete removes one entry.
func (s *PGStore) Delete(ctx context.Context, userID, id string) error {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM notifications WHERE user_id = $1::uuid AND id = $2::uuid`, userID, id)
	if err != nil {
		return fmt.Errorf("notifications delete: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteUnreadForKB removes userID's unread entries about topic kbID and
// returns how many. Used when the user lost access: those entries would
// only lead to a topic they can no longer open.
func (s *PGStore) DeleteUnreadForKB(ctx context.Context, userID, kbID string) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM notifications
		WHERE user_id = $1::uuid AND kb_id = $2::uuid AND read_at IS NULL`, userID, kbID)
	if err != nil {
		return 0, fmt.Errorf("notifications delete unread for kb: %w", err)
	}
	return tag.RowsAffected(), nil
}

// Create writes ev for every recipient whose delivery for ev.Type is not
// off, in one statement. Unknown, deleted and disabled users are skipped:
// every targeted fan-out goes through here, so this is where a disabled
// account stops getting entries. With a
// coalescing key, a recipient's unread entry with that key absorbs the event:
// its count grows by the event's count (default 1), the other data keys take
// the event's values (source fields are replaced, never carried over from an
// earlier source), "fileName" is dropped (it names one file only), and
// created_at moves to now so the entry rises to the top.
func (s *PGStore) Create(ctx context.Context, ev Event, recipients []string) ([]Created, error) {
	var out []Created
	err := retryConflicts(ctx, func() error {
		var err error
		out, err = create(ctx, s.pool, ev, recipients)
		return err
	})
	return out, err
}

// CreateInTx writes notifications atomically with the action that produced them.
func CreateInTx(ctx context.Context, tx pgx.Tx, ev Event, recipients []string) ([]Created, error) {
	return create(ctx, tx, ev, recipients)
}

func create(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, ev Event, recipients []string) ([]Created, error) {
	if len(recipients) == 0 {
		return nil, nil
	}
	// A copy: the caller's map is never written (it may be shared).
	data := make(map[string]any, len(ev.Data)+1)
	for k, v := range ev.Data {
		data[k] = v
	}
	if ev.CoalesceKey != "" {
		if _, ok := data["count"]; !ok {
			data["count"] = 1
		}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("notifications create: encode data: %w", err)
	}
	rows, err := db.Query(ctx, `
		WITH r AS (
			SELECT u.id AS user_id, COALESCE(p.delivery, $9) AS delivery
			FROM users u
			LEFT JOIN notification_preferences p ON p.user_id = u.id AND p.type = $2 AND NOT $10
			WHERE u.id = ANY($1::uuid[]) AND u.disabled_at IS NULL AND COALESCE(p.delivery, $9) <> 'off'
		), ins AS (
			INSERT INTO notifications AS n (user_id, type, kb_id, file_id, chat_id, actor_id, data, coalesce_key)
			SELECT r.user_id, $2, NULLIF($3, '')::uuid, NULLIF($4, '')::uuid, NULLIF($5, '')::uuid,
			       NULLIF($6, '')::uuid, $7::jsonb, NULLIF($8, '')
			FROM r
			ON CONFLICT (user_id, coalesce_key) WHERE coalesce_key IS NOT NULL AND read_at IS NULL
			DO UPDATE SET
				data = (((n.data - 'sourceName' - 'sourceType') || EXCLUDED.data) - 'fileName') || jsonb_build_object('count',
					COALESCE((n.data->>'count')::int, 1) + COALESCE((EXCLUDED.data->>'count')::int, 1)),
				file_id = NULL,
				actor_id = EXCLUDED.actor_id,
				created_at = now()
			RETURNING n.*, (xmax = 0) AS inserted
		)
		SELECT ins.id::text, ins.type, ins.created_at, ins.read_at,
		       COALESCE(ins.kb_id::text, ''), COALESCE(ins.file_id::text, ''), COALESCE(ins.chat_id::text, ''),
		       COALESCE(ins.actor_id::text, ''),
		       COALESCE(NULLIF(btrim(concat_ws(' ', a.first_name, a.last_name)), ''), a.username, ''),
		       ins.data, ins.user_id::text, ins.inserted, r.delivery
		FROM ins
		JOIN r ON r.user_id = ins.user_id
		LEFT JOIN users a ON a.id = ins.actor_id`,
		recipients, string(ev.Type), ev.KBID, ev.FileID, ev.ChatID, ev.ActorID, raw, ev.CoalesceKey,
		string(ev.Type.DefaultDelivery()), ev.Type.InAppOnly())
	if err != nil {
		return nil, fmt.Errorf("notifications create: %w", err)
	}
	defer rows.Close()
	out := make([]Created, 0, len(recipients))
	for rows.Next() {
		var (
			c         Created
			typ       string
			actorID   string
			actorName string
			data      []byte
			delivery  string
		)
		if err := rows.Scan(&c.ID, &typ, &c.CreatedAt, &c.ReadAt, &c.KBID, &c.FileID, &c.ChatID,
			&actorID, &actorName, &data, &c.UserID, &c.Inserted, &delivery); err != nil {
			return nil, fmt.Errorf("notifications create: scan: %w", err)
		}
		c.Type = Type(typ)
		c.Category = c.Type.Category()
		c.Delivery = Delivery(delivery)
		if actorID != "" {
			c.Actor = &Actor{ID: actorID, Name: actorName}
		}
		c.Data = map[string]any{}
		if err := json.Unmarshal(data, &c.Data); err != nil {
			return nil, fmt.Errorf("notifications create: decode data: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("notifications create: %w", err)
	}
	return out, nil
}

// BroadcastResult is what Broadcast wrote.
type BroadcastResult struct {
	// BroadcastID is "" when the key was already broadcast (nothing written).
	BroadcastID string
	Recipients  int64
	// EmailRecipients are the notification ids of users whose delivery for
	// the type is "email".
	EmailNotificationIDs []string
}

// Broadcast writes one entry per user (all users, minus disabled ones and
// those with delivery off) — once per key: a key seen before writes nothing,
// so two replicas that see the same event fan it out only once.
func (s *PGStore) Broadcast(ctx context.Context, key string, t Type, data map[string]any) (BroadcastResult, error) {
	var out BroadcastResult
	err := retryConflicts(ctx, func() error {
		var err error
		out, err = s.broadcast(ctx, key, t, data)
		return err
	})
	return out, err
}

func (s *PGStore) broadcast(ctx context.Context, key string, t Type, data map[string]any) (BroadcastResult, error) {
	if data == nil {
		data = map[string]any{}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return BroadcastResult{}, fmt.Errorf("notifications broadcast: encode data: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return BroadcastResult{}, fmt.Errorf("notifications broadcast: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit

	var res BroadcastResult
	err = tx.QueryRow(ctx, `
		INSERT INTO notification_broadcasts (key, type, data) VALUES ($1, $2, $3::jsonb)
		ON CONFLICT (key) DO NOTHING RETURNING id::text`, key, string(t), raw).Scan(&res.BroadcastID)
	if errors.Is(err, pgx.ErrNoRows) {
		return BroadcastResult{}, nil
	}
	if err != nil {
		return BroadcastResult{}, fmt.Errorf("notifications broadcast: record: %w", err)
	}
	rows, err := tx.Query(ctx, `
		WITH ins AS (
			INSERT INTO notifications (user_id, type, data, broadcast_id)
			SELECT u.id, $2, $3::jsonb, $1::uuid
			FROM users u
			LEFT JOIN notification_preferences p ON p.user_id = u.id AND p.type = $2
			WHERE u.disabled_at IS NULL AND COALESCE(p.delivery, $4) <> 'off'
			RETURNING id, user_id
		)
		SELECT ins.id::text, COALESCE(p.delivery, $4) = 'email'
		FROM ins
		LEFT JOIN notification_preferences p ON p.user_id = ins.user_id AND p.type = $2`,
		res.BroadcastID, string(t), raw, string(t.DefaultDelivery()))
	if err != nil {
		return BroadcastResult{}, fmt.Errorf("notifications broadcast: fan out: %w", err)
	}
	for rows.Next() {
		var (
			id    string
			email bool
		)
		if err := rows.Scan(&id, &email); err != nil {
			rows.Close()
			return BroadcastResult{}, fmt.Errorf("notifications broadcast: scan: %w", err)
		}
		res.Recipients++
		if email {
			res.EmailNotificationIDs = append(res.EmailNotificationIDs, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return BroadcastResult{}, fmt.Errorf("notifications broadcast: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE notification_broadcasts SET recipients = $2 WHERE id = $1::uuid`,
		res.BroadcastID, res.Recipients); err != nil {
		return BroadcastResult{}, fmt.Errorf("notifications broadcast: count: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return BroadcastResult{}, fmt.Errorf("notifications broadcast: commit: %w", err)
	}
	return res, nil
}

// PastBroadcast is one broadcast as the admin's history lists it.
type PastBroadcast struct {
	ID        string         `json:"id"`
	Type      Type           `json:"type"`
	CreatedAt time.Time      `json:"createdAt"`
	Data      map[string]any `json:"data"`
	// Recipients is how many users got an entry (nil for a broadcast written
	// before migration 0110: the rows left may understate it).
	Recipients *int64 `json:"recipients"`
	// Read is how many of those entries are read, counting only entries
	// younger than Retention. Current says whether any such entry is left
	// (in the feeds, or set aside while withdrawn).
	Read    int64 `json:"read"`
	Current bool  `json:"current"`
	// Withdrawn: out of every feed until published again.
	Withdrawn bool `json:"withdrawn"`
}

// ListBroadcasts returns broadcasts of the given types, newest first, at most
// limit, older than the cursor (created_at, id) when before is non-nil.
func (s *PGStore) ListBroadcasts(ctx context.Context, types []Type, limit int, before *Cursor) ([]PastBroadcast, error) {
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = string(t)
	}
	var (
		bAt any
		bID any
	)
	if before != nil {
		bAt, bID = before.CreatedAt, before.ID
	}
	rows, err := s.pool.Query(ctx, `
		SELECT b.id::text, COALESCE(b.type, split_part(b.key, ':', 1)), b.created_at, COALESCE(b.data, '{}'::jsonb), b.recipients::bigint,
		       COALESCE(r.read, 0), COALESCE(r.alive, 0) > 0, b.withdrawn_at IS NOT NULL
		FROM notification_broadcasts b
		LEFT JOIN LATERAL (
			SELECT count(*) FILTER (WHERE e.read_at IS NOT NULL) AS read, count(*) AS alive
			FROM (
				SELECT read_at FROM notifications n
				WHERE n.broadcast_id = b.id AND n.created_at > $5
				UNION ALL
				SELECT read_at FROM notifications_withdrawn w
				WHERE w.broadcast_id = b.id AND w.created_at > $5
			) e
		) r ON true
		-- A record without type: written by a replica that predates 0110; its
		-- key still says the type.
		WHERE COALESCE(b.type, split_part(b.key, ':', 1)) = ANY($1::text[]) AND b.deleted_at IS NULL
		  AND ($2::timestamptz IS NULL OR (b.created_at, b.id) < ($2::timestamptz, $3::uuid))
		ORDER BY b.created_at DESC, b.id DESC
		LIMIT $4`, names, bAt, bID, limit, time.Now().Add(-Retention))
	if err != nil {
		return nil, fmt.Errorf("notifications list broadcasts: %w", err)
	}
	defer rows.Close()
	out := make([]PastBroadcast, 0, limit)
	for rows.Next() {
		var (
			p    PastBroadcast
			typ  string
			data []byte
		)
		if err := rows.Scan(&p.ID, &typ, &p.CreatedAt, &data, &p.Recipients, &p.Read, &p.Current, &p.Withdrawn); err != nil {
			return nil, fmt.Errorf("notifications list broadcasts: scan: %w", err)
		}
		p.Type = Type(typ)
		p.Data = map[string]any{}
		if err := json.Unmarshal(data, &p.Data); err != nil {
			return nil, fmt.Errorf("notifications list broadcasts: decode data: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("notifications list broadcasts: %w", err)
	}
	return out, nil
}

// Preference is one type's delivery for a user.
type Preference struct {
	Type     Type     `json:"type"`
	Delivery Delivery `json:"delivery"`
}

// Preferences returns userID's delivery for every type, defaults filled in.
func (s *PGStore) Preferences(ctx context.Context, userID string) ([]Preference, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT type, delivery FROM notification_preferences WHERE user_id = $1::uuid`, userID)
	if err != nil {
		return nil, fmt.Errorf("notifications preferences: %w", err)
	}
	defer rows.Close()
	set := map[Type]Delivery{}
	for rows.Next() {
		var t, d string
		if err := rows.Scan(&t, &d); err != nil {
			return nil, fmt.Errorf("notifications preferences: scan: %w", err)
		}
		set[Type(t)] = Delivery(d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("notifications preferences: %w", err)
	}
	out := make([]Preference, 0, len(AllTypes))
	for _, t := range AllTypes {
		if t.InAppOnly() {
			continue
		}
		d, ok := set[t]
		if !ok || !d.Valid() {
			d = t.DefaultDelivery()
		}
		out = append(out, Preference{Type: t, Delivery: d})
	}
	return out, nil
}

// SetPreferences upserts the given types' delivery for userID in one
// statement; the caller validated them.
func (s *PGStore) SetPreferences(ctx context.Context, userID string, prefs []Preference) error {
	if len(prefs) == 0 {
		return nil
	}
	types := make([]string, len(prefs))
	deliveries := make([]string, len(prefs))
	for i, p := range prefs {
		types[i] = string(p.Type)
		deliveries[i] = string(p.Delivery)
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO notification_preferences (user_id, type, delivery)
		SELECT $1::uuid, t, d FROM unnest($2::text[], $3::text[]) AS x(t, d)
		ON CONFLICT (user_id, type) DO UPDATE SET delivery = EXCLUDED.delivery, updated_at = now()`,
		userID, types, deliveries); err != nil {
		return fmt.Errorf("notifications set preferences: %w", err)
	}
	return nil
}

// EmailJob is what the e-mail job needs about one entry.
type EmailJob struct {
	Notification
	Email    string
	Delivery Delivery
	// Disabled: the recipient's account is disabled now (users.disabled_at),
	// though it may not have been when the entry was written.
	Disabled bool
}

// LoadEmailJob returns the entry with its recipient's account address
// (users.email, "" when none), current delivery for the type and whether
// the account is disabled. An address
// the user set themselves is confirmed before it gets there (see
// ConfirmEmailChange); one from the login provider or an admin is trusted.
func (s *PGStore) LoadEmailJob(ctx context.Context, id string) (EmailJob, error) {
	var (
		j        EmailJob
		email    string
		delivery string
	)
	row := s.pool.QueryRow(ctx, `
		SELECT `+selectCols+`,
		       COALESCE(u.email, ''),
		       COALESCE(p.delivery, ''),
		       u.disabled_at IS NOT NULL
		FROM notifications n
		JOIN users u ON u.id = n.user_id
		LEFT JOIN users a ON a.id = n.actor_id
		LEFT JOIN notification_preferences p ON p.user_id = n.user_id AND p.type = n.type
		WHERE n.id = $1::uuid`, id)
	var (
		typ       string
		actorID   string
		actorName string
		data      []byte
	)
	err := row.Scan(&j.ID, &typ, &j.CreatedAt, &j.ReadAt, &j.KBID, &j.FileID, &j.ChatID,
		&actorID, &actorName, &data, &email, &delivery, &j.Disabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return EmailJob{}, ErrNotFound
	}
	if err != nil {
		return EmailJob{}, fmt.Errorf("notifications load email job: %w", err)
	}
	j.Type = Type(typ)
	j.Category = j.Type.Category()
	if actorID != "" {
		j.Actor = &Actor{ID: actorID, Name: actorName}
	}
	j.Data = map[string]any{}
	if err := json.Unmarshal(data, &j.Data); err != nil {
		return EmailJob{}, fmt.Errorf("notifications load email job: decode data: %w", err)
	}
	j.Email = strings.TrimSpace(email)
	j.Delivery = Delivery(delivery)
	if !j.Delivery.Valid() {
		j.Delivery = j.Type.DefaultDelivery()
	}
	return j, nil
}

// EmailState is a user's e-mail address state. Email: the account's
// users.email (trimmed, "" when none), where notification mail goes.
// Pending: the address of an unused, unexpired confirmation link ("" when
// none). Changeable: a local account; LDAP and SSO accounts get their
// address from the login provider.
type EmailState struct {
	Email      string
	Pending    string
	Changeable bool
}

// EmailState returns userID's e-mail address state.
func (s *PGStore) EmailState(ctx context.Context, userID string) (EmailState, error) {
	var st EmailState
	err := s.pool.QueryRow(ctx, `
		SELECT btrim(COALESCE(u.email, '')),
		       CASE WHEN v.token_hash IS NOT NULL AND v.sent_at > now() - $2::interval
		            THEN v.email ELSE '' END,
		       u.auth_method = 'local'
		FROM users u
		LEFT JOIN notification_email_verifications v ON v.user_id = u.id
		WHERE u.id = $1::uuid`, userID, ttlInterval()).Scan(&st.Email, &st.Pending, &st.Changeable)
	if errors.Is(err, pgx.ErrNoRows) {
		return EmailState{}, nil
	}
	if err != nil {
		return EmailState{}, fmt.Errorf("notifications email state: %w", err)
	}
	return st, nil
}

// ErrTooSoon is returned by StartVerification within the resend cooldown.
var ErrTooSoon = errors.New("notifications: verification mail sent too recently")

// verificationCooldown is the minimum gap between two confirmation mails.
const verificationCooldown = time.Minute

// verificationTTL is how long a confirmation link is valid.
const verificationTTL = 24 * time.Hour

// StartVerification records a new confirmation token (its hash) for the
// address it is sent to, replacing any earlier link.
// Within the cooldown it returns ErrTooSoon and changes nothing.
func (s *PGStore) StartVerification(ctx context.Context, userID, email, tokenHash string) error {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO notification_email_verifications (user_id, email, token_hash, sent_at, verified_at)
		VALUES ($1::uuid, $2, $3, now(), NULL)
		ON CONFLICT (user_id) DO UPDATE
		SET email = EXCLUDED.email, token_hash = EXCLUDED.token_hash, sent_at = now(), verified_at = NULL
		WHERE notification_email_verifications.sent_at < now() - $4::interval`,
		userID, email, tokenHash, fmt.Sprintf("%d seconds", int(verificationCooldown.Seconds())))
	if err != nil {
		return fmt.Errorf("notifications start verification: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrTooSoon
	}
	return nil
}

// ttlInterval is verificationTTL as a Postgres interval literal.
func ttlInterval() string {
	return fmt.Sprintf("%d seconds", int(verificationTTL.Seconds()))
}

// ConfirmEmailChange makes the address the latest link went to the account's
// users.email when tokenHash matches that link's token, the link is younger
// than its TTL and the account is local. The link is used up either way once
// the token matched; the row stays (sent_at keeps the resend cooldown). It
// reports whether the address changed.
//
// A new address also spends the account's open setup and reset links: one
// mailed to the old address must not set the password afterwards. One
// transaction: the user row is locked first (the order every writer of the
// links keeps), and the links are spent by their own statement, whose fresh
// snapshot sees a link a concurrent issuer committed while it held that lock.
// Letter case does not count, as on the admin routes.
func (s *PGStore) ConfirmEmailChange(ctx context.Context, userID, tokenHash string) (bool, error) {
	var changed bool
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var oldEmail, authMethod string
		err := tx.QueryRow(ctx, `SELECT COALESCE(email, ''), auth_method FROM users WHERE id = $1::uuid FOR UPDATE`,
			userID).Scan(&oldEmail, &authMethod)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		var newEmail string
		err = tx.QueryRow(ctx, `
			UPDATE notification_email_verifications
			SET token_hash = NULL, verified_at = now()
			WHERE user_id = $1::uuid
			  AND token_hash = $2
			  AND sent_at > now() - $3::interval
			RETURNING email`, userID, tokenHash, ttlInterval()).Scan(&newEmail)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && authMethod != "local") {
			// No such link, or not a local account: the link (if any) is used
			// up and the address stays.
			return nil
		}
		if err != nil {
			return fmt.Errorf("spend verification: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET email = $2 WHERE id = $1::uuid`, userID, newEmail); err != nil {
			return fmt.Errorf("set email: %w", err)
		}
		if !strings.EqualFold(strings.TrimSpace(oldEmail), strings.TrimSpace(newEmail)) {
			if _, err := tx.Exec(ctx, `
				UPDATE user_password_tokens SET used_at = now()
				 WHERE user_id = $1::uuid AND used_at IS NULL`, userID); err != nil {
				return fmt.Errorf("spend open links: %w", err)
			}
		}
		changed = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("notifications confirm email change: %w", err)
	}
	return changed, nil
}

// DropVerification voids the link with tokenHash (its mail could not be
// sent), keeping sent_at so the resend cooldown still holds.
func (s *PGStore) DropVerification(ctx context.Context, userID, tokenHash string) error {
	if _, err := s.pool.Exec(ctx, `
		UPDATE notification_email_verifications SET token_hash = NULL
		WHERE user_id = $1::uuid AND token_hash = $2`, userID, tokenHash); err != nil {
		return fmt.Errorf("notifications drop verification: %w", err)
	}
	return nil
}

// pruneBatch bounds one retention delete so it never holds locks on a large
// set of rows at once.
const pruneBatch = 5000

// Prune deletes entries older than olderThan in batches and returns how
// many went. The outer created_at test is rechecked on the current row
// version, so an entry a concurrent coalescing update just moved to "now"
// survives even when the subquery picked it. Broadcast records stay: they are tiny, and deleting one would let
// the same key (a release still deployed after 90 days) broadcast again.
func (s *PGStore) Prune(ctx context.Context, olderThan time.Time) (int64, error) {
	var total int64
	for {
		tag, err := s.pool.Exec(ctx, `
			DELETE FROM notifications WHERE created_at < $1 AND id IN (
				SELECT id FROM notifications WHERE created_at < $1 LIMIT $2)`, olderThan, pruneBatch)
		if err != nil {
			return total, fmt.Errorf("notifications prune: %w", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < pruneBatch || ctx.Err() != nil {
			break
		}
	}
	// A withdrawn announcement's entries age like the others.
	for ctx.Err() == nil {
		tag, err := s.pool.Exec(ctx, `
			DELETE FROM notifications_withdrawn WHERE created_at < $1 AND id IN (
				SELECT id FROM notifications_withdrawn WHERE created_at < $1 LIMIT $2)`, olderThan, pruneBatch)
		if err != nil {
			return total, fmt.Errorf("notifications prune withdrawn: %w", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < pruneBatch {
			break
		}
	}
	return total, nil
}

// ErrBroadcastNotEditable is returned by EditBroadcast for a broadcast that
// is not an announcement (a release entry has no text of its own).
var ErrBroadcastNotEditable = errors.New("notifications: only announcements can be edited")

// broadcastTx runs fn in a transaction on the broadcast id, which must exist
// and not be deleted (else ErrNotFound); it locks the record so two admins'
// actions on it run one after the other.
func (s *PGStore) broadcastTx(ctx context.Context, rawID string, fn func(tx pgx.Tx, id, typ string, withdrawn bool) error) error {
	return retryConflicts(ctx, func() error { return s.broadcastTxOnce(ctx, rawID, fn) })
}

func (s *PGStore) broadcastTxOnce(ctx context.Context, rawID string, fn func(tx pgx.Tx, id, typ string, withdrawn bool) error) error {
	parsed, err := uuid.Parse(rawID)
	if err != nil {
		return ErrNotFound
	}
	// The canonical form: uuid.Parse also takes "urn:uuid:…", Postgres not.
	id := parsed.String()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("notifications broadcast tx: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	var (
		typ       string
		withdrawn bool
	)
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(type, split_part(key, ':', 1)), withdrawn_at IS NOT NULL FROM notification_broadcasts
		WHERE id = $1::uuid AND deleted_at IS NULL FOR UPDATE`, id).Scan(&typ, &withdrawn)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("notifications broadcast tx: lock: %w", err)
	}
	if err := fn(tx, id, typ, withdrawn); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("notifications broadcast tx: commit: %w", err)
	}
	return nil
}

// WithdrawBroadcast takes a broadcast out of every feed: its entries move to
// notifications_withdrawn as they are. Withdrawing a withdrawn one is a no-op.
// The move is one statement (DELETE … RETURNING feeds the INSERT), so a
// recipient's concurrent delete or read wins row by row, and each row is
// locked before its user is (no lock-order deadlock with account deletion).
func (s *PGStore) WithdrawBroadcast(ctx context.Context, id string) error {
	return s.broadcastTx(ctx, id, func(tx pgx.Tx, id, _ string, withdrawn bool) error {
		if withdrawn {
			return nil
		}
		for _, q := range []string{
			`WITH moved AS (
				DELETE FROM notifications WHERE broadcast_id = $1::uuid
				RETURNING id, user_id, broadcast_id, type, data, created_at, read_at
			)
			INSERT INTO notifications_withdrawn (id, user_id, broadcast_id, type, data, created_at, read_at)
			SELECT id, user_id, broadcast_id, type, data, created_at, read_at FROM moved
			ON CONFLICT (id) DO NOTHING`,
			`UPDATE notification_broadcasts SET withdrawn_at = now() WHERE id = $1::uuid`,
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return fmt.Errorf("notifications withdraw: %w", err)
			}
		}
		return nil
	})
}

// PublishBroadcast puts a withdrawn broadcast's entries back into the feeds,
// unchanged (same ids, read state). Entries past the retention do not return
// (the sweep may already have passed the live table); they are dropped.
// Publishing a published one is a no-op.
func (s *PGStore) PublishBroadcast(ctx context.Context, id string) error {
	return s.broadcastTx(ctx, id, func(tx pgx.Tx, id, _ string, withdrawn bool) error {
		if !withdrawn {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			WITH moved AS (
				DELETE FROM notifications_withdrawn WHERE broadcast_id = $1::uuid
				RETURNING id, user_id, type, broadcast_id, data, created_at, read_at
			)
			INSERT INTO notifications (id, user_id, type, broadcast_id, data, created_at, read_at)
			SELECT id, user_id, type, broadcast_id, data, created_at, read_at FROM moved
			WHERE created_at > $2
			ON CONFLICT (id) DO NOTHING`, id, time.Now().Add(-Retention)); err != nil {
			return fmt.Errorf("notifications publish: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE notification_broadcasts SET withdrawn_at = NULL WHERE id = $1::uuid`, id); err != nil {
			return fmt.Errorf("notifications publish: %w", err)
		}
		return nil
	})
}

// EditBroadcast replaces an announcement's content in its record and in
// every entry (in the feeds and set aside), without a new notification:
// read state stays. The merged content's broadcast key is reserved so saving
// the corrected system notice does not send it again.
func (s *PGStore) EditBroadcast(ctx context.Context, id string, edit AnnouncementEdit) error {
	return s.broadcastTx(ctx, id, func(tx pgx.Tx, id, typ string, _ bool) error {
		if typ != string(TypeAnnouncement) {
			return ErrBroadcastNotEditable
		}
		// broadcastTx holds the row lock. Read the translation from the latest
		// edit before deriving the payload and its deduplication key.
		var titleEn, textEn string
		err := tx.QueryRow(ctx, `
			SELECT COALESCE(data->>'titleEn', ''), COALESCE(data->>'textEn', '')
			FROM notification_broadcasts WHERE id = $1::uuid`, id).Scan(&titleEn, &textEn)
		if err != nil {
			return fmt.Errorf("notifications edit: read translation: %w", err)
		}
		announcement := edit.merge(titleEn, textEn)
		raw, err := json.Marshal(announcement.data())
		if err != nil {
			return fmt.Errorf("notifications edit: encode data: %w", err)
		}
		for _, q := range []string{
			`UPDATE notification_broadcasts SET data = $2::jsonb WHERE id = $1::uuid`,
			`UPDATE notifications SET data = $2::jsonb WHERE broadcast_id = $1::uuid`,
			`UPDATE notifications_withdrawn SET data = $2::jsonb WHERE broadcast_id = $1::uuid`,
		} {
			if _, err := tx.Exec(ctx, q, id, raw); err != nil {
				return fmt.Errorf("notifications edit: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `
				INSERT INTO notification_broadcasts (key, type, data, recipients, deleted_at)
				VALUES ($1, $2, $3::jsonb, 0, now())
				ON CONFLICT (key) DO NOTHING`, announcement.key(), typ, raw); err != nil {
			return fmt.Errorf("notifications edit: reserve key: %w", err)
		}
		return nil
	})
}

// DeleteBroadcast removes a broadcast's entries everywhere and hides it from
// the history. The record stays (deleted_at), so its key is not broadcast
// again — a release would otherwise return on the next start.
func (s *PGStore) DeleteBroadcast(ctx context.Context, id string) error {
	return s.broadcastTx(ctx, id, func(tx pgx.Tx, id, _ string, _ bool) error {
		for _, q := range []string{
			`DELETE FROM notifications WHERE broadcast_id = $1::uuid`,
			`DELETE FROM notifications_withdrawn WHERE broadcast_id = $1::uuid`,
			`UPDATE notification_broadcasts SET deleted_at = now(), withdrawn_at = NULL WHERE id = $1::uuid`,
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return fmt.Errorf("notifications delete broadcast: %w", err)
			}
		}
		return nil
	})
}

// conflictAttempts bounds retryConflicts.
const conflictAttempts = 3

// retryConflicts runs fn again (up to conflictAttempts in all) when it failed
// on a concurrent change rather than on its input: a recipient whose account
// was deleted between the snapshot and the insert (23503 on the user FK), a
// deadlock with an account delete (40P01), a serialization failure (40001).
// Every fn here is one statement or one transaction that rolled back, so a
// rerun starts clean and no longer sees the deleted account.
func retryConflicts(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 0; attempt < conflictAttempts; attempt++ {
		if err = fn(); err == nil || !isConcurrentConflict(err) || ctx.Err() != nil {
			return err
		}
	}
	return err
}

func isConcurrentConflict(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	switch pgErr.Code {
	case "40P01", "40001", "23503":
		return true
	}
	return false
}
