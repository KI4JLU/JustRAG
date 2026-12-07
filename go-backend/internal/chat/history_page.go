package chat

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// HistoryPageParams selects a page of the caller's plain sidebar history.
type HistoryPageParams struct {
	includeAgentChats bool
	Limit             int
	Sort              string
	KBID              string
	Section           string
	Since             *time.Time
	Cursor            *historyCursor
}

type historyCursor struct {
	key time.Time
	id  string
}

func (c historyCursor) encode(order string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(order + "|" + c.key.UTC().Format(time.RFC3339Nano) + "|" + c.id))
}

func decodeHistoryCursor(token, order string) (*historyCursor, error) {
	invalid := errors.New("invalid cursor for this sort")
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return nil, invalid
	}
	fields := strings.SplitN(string(raw), "|", 3)
	if len(fields) != 3 || fields[0] != order {
		return nil, invalid
	}
	key, err := time.Parse(time.RFC3339Nano, fields[1])
	if err != nil {
		return nil, invalid
	}
	id, err := uuid.Parse(fields[2])
	if err != nil {
		return nil, invalid
	}
	cursor := historyCursor{key: key, id: id.String()}
	if cursor.encode(order) != token {
		return nil, invalid
	}
	return &cursor, nil
}

// time.Parse alone also accepts single-digit hours, decimal commas and
// out-of-range zone offsets.
// historyLimit admits plain decimals only: no sign, no leading zero.
var historyLimit = regexp.MustCompile(`^[1-9][0-9]{0,2}$`)

var historyTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,6}([0-9]*))?(?:Z|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])$`)

func parseHistoryPage(rawQuery string) (*HistoryPageParams, error) {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		// ParseQuery drops malformed values, including limit=%XX. Keep the
		// historical behavior for requests without a limit.
		for param := range strings.SplitSeq(rawQuery, "&") {
			key, _, _ := strings.Cut(param, "=")
			if name, _ := url.QueryUnescape(key); name == "limit" {
				return nil, errors.New("invalid paging query")
			}
		}
	}
	if !q.Has("limit") {
		return nil, nil
	}
	for _, name := range []string{"limit", "sort", "kbId", "section", "since", "cursor"} {
		if values := q[name]; len(values) > 1 || (len(values) == 1 && values[0] == "") {
			return nil, fmt.Errorf("provide one nonempty %s", name)
		}
	}
	rawLimit := q.Get("limit")
	limit, err := strconv.Atoi(rawLimit)
	if err != nil || !historyLimit.MatchString(rawLimit) || limit < 1 || limit > AllChatsLimit {
		return nil, fmt.Errorf("limit must be an integer between 1 and %d", AllChatsLimit)
	}
	p := HistoryPageParams{Limit: limit, Sort: "activity", Section: q.Get("section")}
	if q.Has("sort") {
		p.Sort = q.Get("sort")
		if p.Sort != "activity" && p.Sort != "created" {
			return nil, errors.New("invalid sort")
		}
	}
	if raw := q.Get("kbId"); raw != "" {
		if err := uuid.Validate(raw); err != nil {
			return nil, errors.New("invalid kbId")
		}
		id, _ := uuid.Parse(raw) // Validated above, including the braces of a wrapped UUID.
		p.KBID = id.String()
	}
	switch p.Section {
	case "", "my-topics", "shared-topics", "discover":
	default:
		return nil, errors.New("invalid section")
	}
	if raw := q.Get("since"); raw != "" {
		raw = strings.ToUpper(raw)
		since, err := time.Parse(time.RFC3339Nano, raw)
		fraction := historyTimestamp.FindStringSubmatch(raw)
		if err != nil || fraction == nil {
			return nil, errors.New("since must be an RFC 3339 timestamp")
		}
		// Chat timestamps are UTC wall times at PostgreSQL microsecond precision.
		// Round a finer lower bound up so a row just before it stays excluded.
		since = since.UTC()
		if strings.Trim(fraction[1], "0") != "" {
			since = since.Truncate(time.Microsecond).Add(time.Microsecond)
		}
		p.Since = &since
	}
	if q.Has("cursor") {
		p.Cursor, err = decodeHistoryCursor(q.Get("cursor"), p.Sort)
		if err != nil {
			return nil, err
		}
	}
	return &p, nil
}

type historyPage struct {
	Chats      []ChatListRow `json:"chats"`
	Kept       []ChatListRow `json:"kept,omitzero"`
	NextCursor *string       `json:"nextCursor"`
}

func (p HistoryPageParams) response(rows []ChatListRow) historyPage {
	page := historyPage{Chats: []ChatListRow{}}
	if p.Cursor == nil {
		page.Kept = []ChatListRow{}
	}
	for _, row := range rows {
		if row.PinnedAt != nil || row.SectionID != nil {
			page.Kept = append(page.Kept, row)
		} else {
			page.Chats = append(page.Chats, row)
		}
	}
	if len(page.Chats) > p.Limit {
		page.Chats = page.Chats[:p.Limit]
		last := page.Chats[p.Limit-1]
		key := last.UpdatedAt
		if p.Sort == "created" {
			key = last.CreatedAt
		}
		token := (historyCursor{key: key, id: last.ID}).encode(p.Sort)
		page.NextCursor = &token
	}
	return page
}
