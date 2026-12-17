package kbfeedback

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/notifications"
)

type additionalStore interface {
	listTechGroups(context.Context, techQuery) (techPage, error)
	techOpenCount(context.Context) (int, error)
	getTechGroup(context.Context, string, *notifications.Cursor) (*techGroup, []techReport, *notifications.Cursor, error)
	patchTechGroup(context.Context, string, techPatch) ([]notifications.Created, error)
	markTechRead(context.Context, string, bool) error
	techSnapshot(context.Context, string, string) (json.RawMessage, error)
	topicSnapshot(context.Context, string, string) (json.RawMessage, error)
	updateInterval(context.Context, string, bool, *int) (topicFreshness, error)
}

// AdditionalHandler serves topic copy and freshness settings and the admin
// technical report queue. Route middleware supplies their respective gates.
type AdditionalHandler struct {
	store   additionalStore
	publish func(context.Context, []notifications.Created)
}

// NewAdditionalHandler creates the additional feedback and settings handlers.
func NewAdditionalHandler(store *PGStore, publish func(context.Context, []notifications.Created)) *AdditionalHandler {
	return &AdditionalHandler{store: store, publish: publish}
}

func parseTechQuery(r *http.Request, now time.Time) (techQuery, bool) {
	p := r.URL.Query()
	q := techQuery{Status: p.Get("status"), Kind: p.Get("kind"), Model: p.Get("model"), Since: now.AddDate(0, 0, -30)}
	if q.Status == "" {
		q.Status = "open"
	}
	if q.Status != "all" && q.Status != "open" && q.Status != "resolved" {
		return q, false
	}
	switch q.Kind {
	case "", "truncated", "formatting", "language", "source_link", "other":
	default:
		return q, false
	}
	if len(q.Model) > 1024 {
		return q, false
	}
	if val := p.Get("days"); val != "" {
		days, err := strconv.Atoi(val)
		if err != nil || days < 1 || days > 365 {
			return q, false
		}
		q.Since = now.AddDate(0, 0, -days)
	}
	if val := p.Get("offset"); val != "" {
		n, err := strconv.Atoi(val)
		if err != nil || n < 0 {
			return q, false
		}
		q.Offset = n
	}
	return q, true
}

// ListTech lists report groups within the requested filter.
func (h *AdditionalHandler) ListTech(w http.ResponseWriter, r *http.Request) {
	q, ok := parseTechQuery(r, time.Now())
	if !ok {
		httputil.WriteCodedErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid_tech_report_filter", "invalid technical report filter")
		return
	}
	out, err := h.store.listTechGroups(r.Context(), q)
	writeAdditional(w, r, out, err)
}

// TechCount returns the total number of open technical report groups.
func (h *AdditionalHandler) TechCount(w http.ResponseWriter, r *http.Request) {
	count, err := h.store.techOpenCount(r.Context())
	writeAdditional(w, r, map[string]int{"count": count}, err)
}

// TechDetail returns a group with one page of its reports (?cursor= for the
// next one).
func (h *AdditionalHandler) TechDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := techPathID(w, r, "groupId")
	if !ok {
		return
	}
	var before *notifications.Cursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		c, err := notifications.DecodeCursor(raw)
		if err != nil {
			httputil.WriteCodedErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid_tech_report_filter", "invalid cursor")
			return
		}
		before = c
	}
	group, reports, next, err := h.store.getTechGroup(r.Context(), id, before)
	out := struct {
		Group      *techGroup   `json:"group"`
		Reports    []techReport `json:"reports"`
		NextCursor string       `json:"nextCursor,omitempty"`
	}{Group: group, Reports: reports}
	if next != nil {
		out.NextCursor = next.Encode()
	}
	writeAdditional(w, r, out, err)
}

// TechPatch changes a group's status and administrative note and issue URL.
func (h *AdditionalHandler) TechPatch(w http.ResponseWriter, r *http.Request) {
	id, ok := techPathID(w, r, "groupId")
	if !ok {
		return
	}
	var in techPatch
	ctx := r.Context()
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !validateTechPatch(&in) {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "invalid_tech_report_update", "invalid technical report status, note or issue URL")
		return
	}
	created, err := h.store.patchTechGroup(ctx, id, in)
	if err != nil {
		writeAdditional(w, r, nil, err)
		return
	}
	if h.publish != nil {
		h.publish(ctx, created)
	}
	w.WriteHeader(http.StatusNoContent)
}

// TechRead marks a group read or unread for all system admins: {read}.
func (h *AdditionalHandler) TechRead(w http.ResponseWriter, r *http.Request) {
	id, ok := techPathID(w, r, "groupId")
	if !ok {
		return
	}
	ctx := r.Context()
	var in struct {
		Read *bool `json:"read"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Read == nil {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "invalid_tech_report_update", "read must be true or false")
		return
	}
	if err := h.store.markTechRead(ctx, id, *in.Read); err != nil {
		writeAdditional(w, r, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validateTechPatch(in *techPatch) bool {
	in.Note, in.IssueURL = strings.TrimSpace(in.Note), strings.TrimSpace(in.IssueURL)
	if in.Status != "new" && in.Status != "reviewing" && in.Status != "resolved" {
		return false
	}
	if utf8.RuneCountInString(in.Note) > 2000 || len(in.IssueURL) > 2048 {
		return false
	}
	if in.IssueURL == "" {
		return true
	}
	u, err := url.Parse(in.IssueURL)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

// TechSnapshot serves a single technical report's transcript.
func (h *AdditionalHandler) TechSnapshot(w http.ResponseWriter, r *http.Request) {
	group, ok := techPathID(w, r, "groupId")
	if !ok {
		return
	}
	message, ok := techPathID(w, r, "reportId")
	if !ok {
		return
	}
	raw, err := h.store.techSnapshot(r.Context(), group, message)
	writeAdditional(w, r, raw, err)
}

// TopicSnapshot serves a topic feedback transcript to the topic's admins.
func (h *AdditionalHandler) TopicSnapshot(w http.ResponseWriter, r *http.Request) {
	raw, err := h.store.topicSnapshot(r.Context(), kbID(r), r.PathValue("itemId"))
	writeAdditional(w, r, raw, err)
}

func techPathID(w http.ResponseWriter, r *http.Request, key string) (string, bool) {
	id, err := parseUUID(r.PathValue(key))
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "technical report not found")
	}
	return id, err == nil
}

func writeAdditional(w http.ResponseWriter, r *http.Request, v any, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "feedback item not found")
	case err != nil:
		httputil.WriteInternalErrorCtx(r.Context(), w, err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, v)
	}
}
