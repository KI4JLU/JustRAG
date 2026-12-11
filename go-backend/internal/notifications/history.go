package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/justrag/go-backend/internal/httputil"
)

// historyTypes are the broadcasts the admin's history lists: the mirrored
// system notices and the release entries („Ankündigungen").
var historyTypes = []Type{TypeAnnouncement, TypeRelease}

const historyDefaultLimit = 20

type historyResponse struct {
	Items      []PastBroadcast `json:"items"`
	NextCursor string          `json:"nextCursor,omitempty"`
}

// ListAnnouncements handles GET /api/admin/announcements (admin chain):
// past announcements and release entries, newest first, with how many users
// got each and how many of those entries are read (while they exist).
// Query: limit (1–100, default 20), before (cursor). 400 on a bad value.
func (h *Handler) ListAnnouncements(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	qv := r.URL.Query()
	limit := historyDefaultLimit
	if l := qv.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "limit must be a number")
			return
		}
		limit = min(max(n, 1), listMaxLimit)
	}
	var before *Cursor
	if b := qv.Get("before"); b != "" {
		c, err := DecodeCursor(b)
		if err != nil {
			httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "malformed cursor")
			return
		}
		before = c
	}
	// One more than asked tells whether there is a next page.
	items, err := h.store.ListBroadcasts(ctx, historyTypes, limit+1, before)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	resp := historyResponse{Items: items}
	if len(items) > limit {
		resp.Items = items[:limit]
		last := resp.Items[limit-1]
		resp.NextCursor = Cursor{CreatedAt: last.CreatedAt, ID: last.ID}.Encode()
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, resp)
}

// AnnouncementValidator checks both language versions, tone and link
// of an edited announcement using the system notice's rules
// (siteconfig.ValidateNoticeContent). Nil accepts any non-empty text.
type AnnouncementValidator func(title, text, titleEn, textEn, tone, linkURL, linkLabel string) error

// SetAnnouncementValidator sets the validator EditAnnouncement uses.
func (h *Handler) SetAnnouncementValidator(v AnnouncementValidator) { h.validateAnnouncement = v }

// broadcastAction runs one admin action on the broadcast {id} and answers
// 204, 404 for an unknown or deleted one; every stream then refetches.
func (h *Handler) broadcastAction(w http.ResponseWriter, r *http.Request, act func(ctx context.Context, id string) error) {
	ctx := r.Context()
	if err := act(ctx, r.PathValue("id")); err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "Announcement not found")
		case errors.Is(err, ErrBroadcastNotEditable):
			httputil.WriteCodedErrorCtx(ctx, w, http.StatusConflict, "announcement_not_editable", "only announcements can be edited")
		default:
			httputil.WriteInternalErrorCtx(ctx, w, err)
		}
		return
	}
	h.pub.AllChanged(ctx)
	w.WriteHeader(http.StatusNoContent)
}

// WithdrawAnnouncement handles POST /api/admin/announcements/{id}/withdraw:
// out of every feed, kept for publishing again.
func (h *Handler) WithdrawAnnouncement(w http.ResponseWriter, r *http.Request) {
	h.broadcastAction(w, r, h.store.WithdrawBroadcast)
}

// PublishAnnouncement handles POST /api/admin/announcements/{id}/publish:
// a withdrawn one back into the feeds, read state as it was.
func (h *Handler) PublishAnnouncement(w http.ResponseWriter, r *http.Request) {
	h.broadcastAction(w, r, h.store.PublishBroadcast)
}

// DeleteAnnouncement handles DELETE /api/admin/announcements/{id}: gone from
// every feed and from the history.
func (h *Handler) DeleteAnnouncement(w http.ResponseWriter, r *http.Request) {
	h.broadcastAction(w, r, h.store.DeleteBroadcast)
}

// AnnouncementEdit carries the replacement German content and optional English changes.
type AnnouncementEdit struct {
	Title     string  `json:"title"`
	Text      string  `json:"text"`
	TitleEn   *string `json:"titleEn"`
	TextEn    *string `json:"textEn"`
	Tone      string  `json:"tone"`
	LinkURL   string  `json:"linkUrl"`
	LinkLabel string  `json:"linkLabel"`
}

func (edit AnnouncementEdit) merge(titleEn, textEn string) Announcement {
	if edit.TitleEn != nil {
		titleEn = strings.TrimSpace(*edit.TitleEn)
	}
	if edit.TextEn != nil {
		textEn = strings.TrimSpace(*edit.TextEn)
	}
	a := Announcement{
		Title: strings.TrimSpace(edit.Title), Text: strings.TrimSpace(edit.Text), Tone: edit.Tone,
		TitleEn: titleEn, TextEn: textEn,
		LinkURL: strings.TrimSpace(edit.LinkURL), LinkLabel: strings.TrimSpace(edit.LinkLabel),
	}
	if a.LinkURL == "" {
		a.LinkLabel = ""
	}
	return a
}

// EditAnnouncement handles PATCH /api/admin/announcements/{id} with
// {title?, text, titleEn?, textEn?, tone, linkUrl?, linkLabel?}: the content changes in place in
// every entry — no new notification, read state kept. 400
// announcement_invalid (the system notice's rules), 409
// announcement_not_editable for a release entry, 404.
func (h *Handler) EditAnnouncement(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body AnnouncementEdit
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	// Exactly one object: trailing input is refused before anything is written.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	a := body.merge("", "")
	var verr error
	if h.validateAnnouncement != nil {
		verr = h.validateAnnouncement(a.Title, a.Text, a.TitleEn, a.TextEn, a.Tone, a.LinkURL, a.LinkLabel)
	} else if a.Text == "" {
		verr = errors.New("text: must not be empty")
	}
	if verr != nil {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "announcement_invalid", verr.Error())
		return
	}
	h.broadcastAction(w, r, func(ctx context.Context, id string) error {
		return h.store.EditBroadcast(ctx, id, body)
	})
}
