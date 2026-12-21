// Package kb provides HTTP handlers for listing and creating knowledge bases.
package kb

import (
	"context"
	"encoding/json"
	"github.com/justrag/go-backend/internal/kbstartpage"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/tabular"
)

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

// KBRow is the full knowledge-base shape returned to API consumers.
type KBRow struct {
	ID          string  `json:"id"             db:"id"`
	Name        string  `json:"name"           db:"name"`
	UserID      *string `json:"userId"         db:"user_id"`
	Description *string `json:"description"    db:"description"`
	IsGlobal    bool    `json:"isGlobal"       db:"is_global"`
	Visibility  string  `json:"visibility"     db:"visibility"`
	IsPublished bool    `json:"isPublished"    db:"is_published"`
	// RepublishedAt is when the public topic was released again after it had
	// been taken offline, nil if that never happened (migration 0156). A chat
	// whose last message is older says that new answers can differ.
	RepublishedAt  *time.Time `json:"republishedAt,omitempty" db:"republished_at"`
	Language       string     `json:"language"       db:"language"`
	SystemPrompt   *string    `json:"systemPrompt"   db:"system_prompt"`
	HeaderText     *string    `json:"headerText"     db:"header_text"`
	ExamplePrompts *string    `json:"examplePrompts" db:"example_prompts"`
	ChunkSize      *int       `json:"chunkSize"      db:"chunk_size"`
	ChunkOverlap   *int       `json:"chunkOverlap"   db:"chunk_overlap"`
	CreatedAt      time.Time  `json:"createdAt"      db:"created_at"`

	// Source permissions (migration 0089): the flags a KB admin sets through
	// PATCH /api/kb/{id} to decide what viewers (viewer*) and editors
	// (editor*) may do with the KB's sources. They are the stored settings;
	// what the CALLER may do is Capabilities below.
	ViewerSeeSources      bool `json:"viewerSeeSources"      db:"viewer_see_sources"`
	ViewerPreviewSources  bool `json:"viewerPreviewSources" db:"viewer_preview_sources"`
	ViewerDownloadSources bool `json:"viewerDownloadSources" db:"viewer_download_sources"`
	ViewerSeeCitations    bool `json:"viewerSeeCitations"    db:"viewer_see_citations"`
	EditorSeeSources      bool `json:"editorSeeSources"      db:"editor_see_sources"`
	EditorAddSources      bool `json:"editorAddSources"   db:"editor_add_sources"`
	EditorPreviewSources  bool `json:"editorPreviewSources" db:"editor_preview_sources"`
	EditorDownloadSources bool `json:"editorDownloadSources" db:"editor_download_sources"`
	EditorSeeCitations    bool `json:"editorSeeCitations"    db:"editor_see_citations"`

	// Owner attribution — populated by ListKnowledgeBases so the UI can show
	// "shared by …" for KBs the current user does not own. Null when the KB
	// has no owner row.
	OwnerFirstName *string `json:"ownerFirstName,omitempty" db:"owner_first_name"`
	OwnerLastName  *string `json:"ownerLastName,omitempty"  db:"owner_last_name"`
	OwnerUsername  *string `json:"ownerUsername,omitempty"  db:"owner_username"`

	// Card information-scent metadata — populated by the list queries and
	// GetKnowledgeBase via cheap per-row LATERAL aggregates, so the Home KB
	// cards can show size + freshness without an N+1 fetch. Zero/omitted on
	// the create and update RETURNING rows.
	FileCount           int        `json:"fileCount"`
	FailedFileCount     int        `json:"failedFileCount"`
	ProcessingFileCount int        `json:"processingFileCount"`
	TurnCount           int        `json:"turnCount"`
	LastActivityAt      *time.Time `json:"lastActivityAt,omitempty"`
	// MyLastActivityAt is the caller's own last turn in the KB (any surface),
	// what the card's „Genutzt" line shows: LastActivityAt is everyone's, which
	// tells a reader of a shared topic nothing about their own use. Only on
	// session reads (the per-user columns); nil when the caller never used it.
	MyLastActivityAt *time.Time `json:"myLastActivityAt,omitempty"`
	// OldestFileAt is MIN(COALESCE(published_at, created_at)) over the KB's
	// files — how far back the corpus reaches, so a card can say "covers
	// documents since 2019" next to the file count. Nil for an empty KB and
	// on the RETURNING rows, like the other card metadata above.
	OldestFileAt *time.Time `json:"oldestFileAt,omitempty"`
	// LastIngestedAt is when content was last successfully ingested into the
	// KB: MAX(COALESCE(progress_updated_at, created_at)) over files whose
	// status is 'completed' or 'partial'. It backs the card's „Aktualisiert"
	// line, which means "last ingest", not "newest document date" — so
	// published_at plays no part, and failed, pending and still-processing
	// files are ignored. progress_updated_at is the worker's last heartbeat on
	// the file, written by every processing run (internal/files
	// UpdateFileProgress/UpdateFileStage), which is what moves the date on a
	// retry or re-embed that keeps the row — created_at would not move. A
	// re-synced git/Confluence document is deleted and re-created, so it is a
	// fresh row either way. created_at is only the fallback for a row the
	// worker never stamped (rows older than migration 0009). Nil when no file
	// has been ingested.
	LastIngestedAt *time.Time `json:"lastIngestedAt,omitempty"`
	// Category is the KB's catalog category as its title card shows it —
	// {id, name, sortOrder, colorSlot}, the first by the taxonomy's order —
	// for the home cards. Absent when the KB has none, and on the create and
	// update RETURNING rows.
	Category json.RawMessage `json:"category,omitempty"`
	// Colors is the start page's {from, to}, the card's cover band: the
	// default ones while the KB has no start page; absent when it chose none,
	// and on the create and update RETURNING rows.
	Colors *kbstartpage.Colors `json:"colors,omitempty"`

	// MyRole is the caller's own kb_members.role for this KB, and MemberCount
	// the KB's total member count — populated by the same queries as the
	// card metadata above, via correlated subqueries. MyRole
	// is null when the caller has no kb_members row (a published global KB
	// grants an implicit 'view' role to any authenticated user without one);
	// the frontend must treat a null MyRole as an implicit viewer, never as
	// owner. Zero/nil on the create and update RETURNING rows.
	MyRole      *string `json:"myRole"`
	MemberCount int     `json:"memberCount"`

	// EffectiveRole is the caller's role on this KB as kbaccess.EffectiveRole
	// resolves it — unlike MyRole also for an implicit role — and RoleOrigin
	// the rung that granted it (kbaccess.Origin*: member, public,
	// systemAdmin, superadmin). RoleGrantedBy is {firstName, lastName,
	// username, role} of whoever added the caller's kb_members row, absent when
	// nobody else did. Set with Capabilities by ResolveCapabilities; absent
	// where Capabilities is.
	EffectiveRole string          `json:"effectiveRole,omitempty"`
	RoleOrigin    string          `json:"roleOrigin,omitempty"`
	RoleGrantedBy json.RawMessage `json:"roleGrantedBy,omitempty"`
	// ChatReadOnly: the caller reads this KB and their chats on it but may
	// not use it for now (kbaccess.StagedReadOnly) — their role is a
	// self-join and the public KB is staged. The web chat and the
	// OpenAI-compatible chat refuse with kb_not_published_readonly until it
	// is published again. Set with Capabilities, never in a preview.
	ChatReadOnly bool `json:"chatReadOnly,omitempty"`
	// joinedPublic is kb_members.joined_public of MyRole's row, read by
	// resolveRole for ChatReadOnly.
	joinedPublic bool
	// shared is kbaccess.SharedSQL over the row (kbMembershipCols), read by
	// accessKB: it gives a system admin their rung on a shared KB. False on
	// a row read without kbMembershipCols, which fails closed.
	shared bool
	// PreviewRole is the role GET /api/kb/{id} was previewed as
	// (kbaccess.PreviewRoleHeader); EffectiveRole and Capabilities are then
	// that role's. Absent outside a preview.
	PreviewRole string `json:"previewRole,omitempty"`

	// Capabilities is what the caller may do with this KB's sources, resolved
	// server-side by kbaccess.CapabilitiesFor from the caller's effective role
	// (kbaccess.EffectiveRole) and the flags above, so the UI reads the
	// decision instead of re-deriving the ladder — which it could not do for
	// an implicit viewer anyway, whose MyRole is null. Set by the session
	// routes (GET /api/kb, GET /api/kb/global, GET/PATCH /api/kb/{id},
	// POST /api/kb) and by GET /api/v1/kb (for the API key's owner); nil, and
	// therefore absent, on /openai/v1/models.
	Capabilities *kbaccess.Capabilities `json:"capabilities,omitempty"`

	// UserFilters carries the caller's own topic filters for the shell's chip
	// row (migration 0086, owned by internal/kbfilters). Embedded as a
	// pointer so encoding/json flattens isFavorite/userCategoryIds into the
	// row when it is set and omits both keys when it is nil.
	//
	// Set only by the session-facing reads — ListKnowledgeBasesWithUserFilters,
	// ListGlobalKnowledgeBasesWithUserFilters and GetKnowledgeBase — and on
	// CreateKnowledgeBase's result (a KB that did not exist a moment ago has
	// no filters yet). Nil on everything an API key reaches: the plain
	// KB list queries behind GET /api/v1/kb,
	// /openai/v1/models and the KB router never run the per-user subqueries,
	// so personal display state does not leak into integrations.
	*UserFilters
}

// accessKB is the kbaccess view of the row: the fields EffectiveRole and
// CapabilitiesFor read, taken from the same columns kbaccess.PGStore.GetKBByID
// selects (IsGlobal is visibility = 'public' in both, Shared is SharedSQL).
func (r *KBRow) accessKB() *kbaccess.KnowledgeBase {
	return &kbaccess.KnowledgeBase{
		ID:          r.ID,
		UserID:      r.UserID,
		IsGlobal:    r.IsGlobal,
		IsPublished: r.IsPublished,
		Shared:      r.shared,
		Sources: kbaccess.SourcePermissions{
			ViewerSeeSources:      r.ViewerSeeSources,
			ViewerPreviewSources:  r.ViewerPreviewSources,
			ViewerDownloadSources: r.ViewerDownloadSources,
			ViewerSeeCitations:    r.ViewerSeeCitations,
			EditorSeeSources:      r.EditorSeeSources,
			EditorAddSources:      r.EditorAddSources,
			EditorPreviewSources:  r.EditorPreviewSources,
			EditorDownloadSources: r.EditorDownloadSources,
			EditorSeeCitations:    r.EditorSeeCitations,
		},
	}
}

// ResolveCapabilities sets r.Capabilities for a caller with system role
// sysRole whose own kb_members role is r.MyRole: the role through
// kbaccess.EffectiveRole, the capabilities through kbaccess.CapabilitiesFor.
// Requires a row read with kbMembershipCols (the list queries and
// GetKnowledgeBase), since a nil MyRole is read as "no kb_members row".
func (r *KBRow) ResolveCapabilities(sysRole string) {
	r.resolveRole(sysRole, "")
}

// ResolvePreview is ResolveCapabilities for a request that previews the KB
// as preview (a role kbaccess.ParsePreviewRole accepted): the role is capped
// by kbaccess.PreviewedRole, which keeps it when the caller may not preview.
func (r *KBRow) ResolvePreview(sysRole, preview string) {
	r.resolveRole(sysRole, preview)
}

func (r *KBRow) resolveRole(sysRole, preview string) {
	memberRole := ""
	if r.MyRole != nil {
		memberRole = *r.MyRole
	}
	kb := r.accessKB()
	role, origin := kbaccess.ResolveRole(kb, sysRole, memberRole)
	if previewed := kbaccess.PreviewedRole(role, preview); previewed != role {
		role, r.PreviewRole = previewed, preview
	}
	caps := kbaccess.CapabilitiesFor(kb, role)
	r.Capabilities = &caps
	r.EffectiveRole, r.RoleOrigin = role, origin
	r.ChatReadOnly = r.PreviewRole == "" && kbaccess.StagedReadOnly(kb, sysRole, memberRole, r.joinedPublic)
}

// ResolveAllCapabilities runs ResolveCapabilities over a list response.
// Shared with internal/publicapi, whose GET /api/v1/kb resolves for the API
// key's owner.
func ResolveAllCapabilities(rows []KBRow, sysRole string) {
	for i := range rows {
		rows[i].ResolveCapabilities(sysRole)
	}
}

// UserFilters is the caller's per-user state on one KB. Both fields are the
// caller's own and say nothing about anyone else's.
type UserFilters struct {
	// IsFavorite is true when the caller starred this KB (a kb_favorites
	// row exists). The star pins a visible topic to the
	// "Favoriten" chip, while subscribing decides whether a global topic is
	// in the overview at all.
	IsFavorite bool `json:"isFavorite"`
	// UserCategoryIDs are the ids of the caller's own categories this KB is
	// tagged with. Never nil when UserFilters is set — the query COALESCEs
	// to an empty array — so the JSON is [] rather than null.
	UserCategoryIDs []string `json:"userCategoryIds"`
}

// ---------------------------------------------------------------------------
// Store interface
// ---------------------------------------------------------------------------

// Store is the persistence interface required by Handler.
//
// The two list methods are the *WithUserFilters variants on purpose: this
// handler serves the session UI, which needs the caller's favorite and
// category state on every card. The plain ListKnowledgeBases /
// ListGlobalKnowledgeBases on PGStore are the API-key surface and leave
// UserFilters nil.
type Store interface {
	ListKnowledgeBasesWithUserFilters(ctx context.Context, userID string, limit, offset int) ([]KBRow, error)
	ListGlobalKnowledgeBasesWithUserFilters(ctx context.Context, userID string, isAdmin bool) ([]KBRow, error)
	GetKnowledgeBase(ctx context.Context, kbID, userID string) (*KBRow, error)
	CreateKnowledgeBase(ctx context.Context, name string, description *string, userID string, systemPrompt *string) (*KBRow, error)

	// GetFileByID returns the (id, kb_id) of fileID, or (nil, nil) when no
	// such file exists — mirrors internal/files.PGStore.GetFileByID's
	// not-found convention. GetFileTabular uses it to reject a file id that
	// belongs to a different KB than {id} in the route (kbViewChain only
	// proves the caller holds view on {id}, not that {fileId} is one of its
	// files).
	GetFileByID(ctx context.Context, fileID string) (*FileRef, error)
	// GetFileParseReport returns the file's persisted spreadsheet ingest
	// report (files.parse_report), nil when that column is NULL — a
	// non-spreadsheet file, or one not yet materialised. Returns
	// store.ErrNotFound when no file with that id exists.
	GetFileParseReport(ctx context.Context, fileID string) (json.RawMessage, error)
	// ListTabularCatalogByFile returns the tabular_catalog rows for fileID
	// (empty for a non-spreadsheet file).
	ListTabularCatalogByFile(ctx context.Context, fileID string) ([]tabular.CatalogEntry, error)
	// PreviewTabularRows reads one page of a catalog entry's materialized
	// table (tabular.Catalog.PreviewRows): its columns and each cell as SQL
	// text, searched, sorted and empty-row filtered per pq.
	PreviewTabularRows(ctx context.Context, entry tabular.CatalogEntry, pq tabular.PreviewQuery) (*tabular.PreviewPage, error)
}

// FileRef is the minimal file/KB-ownership pair GetFileTabular's cross-KB
// guard needs.
type FileRef struct {
	ID   string
	KbID string
}

// ---------------------------------------------------------------------------
// Handler
// ---------------------------------------------------------------------------

// Handler holds the dependencies for the KB endpoints.
type Handler struct {
	store Store
}

// NewHandler creates a Handler backed by store.
func NewHandler(store Store) *Handler {
	return &Handler{store: store}
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Endpoint handlers
// ---------------------------------------------------------------------------

// ListKnowledgeBases handles GET /api/kb: one page of the caller's private
// KBs (owned or shared with them; global KBs come from GET /api/kb/global).
// Paged by ?limit= (default 50, values above 100 are clamped to 100,
// non-positive or non-numeric values fall back to the default) and ?offset=
// (default 0).
func (h *Handler) ListKnowledgeBases(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	limit := 50
	offset := 0

	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}

	kbs, err := h.store.ListKnowledgeBasesWithUserFilters(r.Context(), user.ID, limit, offset)
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch knowledge bases")
		return
	}
	if kbs == nil {
		kbs = []KBRow{}
	}
	ResolveAllCapabilities(kbs, user.Role)
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, kbs)
}

// ListGlobalKnowledgeBases lists the caller's public memberships, including staged topics.
func (h *Handler) ListGlobalKnowledgeBases(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	kbs, err := h.store.ListGlobalKnowledgeBasesWithUserFilters(r.Context(), user.ID, false)
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch global knowledge bases")
		return
	}
	if kbs == nil {
		kbs = []KBRow{}
	}
	ResolveAllCapabilities(kbs, user.Role)
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, kbs)
}

// GetKnowledgeBase handles GET /api/kb/{id} — one KB in the same shape the
// list endpoints return.
//
// The route sits on kbViewChain, so by the time this runs the caller already
// holds at least `view` on the KB; there is no access check here on purpose
// (see the store method's comment). A 404 therefore means the row is gone,
// not that it is hidden — hiding is the chain's 403.
//
// This exists for the discovery panel: a public KB the caller has not
// joined is absent from GET /api/kb/global by design, yet opening it
// needs the full row, and the catalog list is a thin projection.
func (h *Handler) GetKnowledgeBase(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	kbID := r.PathValue("id")
	if kbID == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "missing KB id")
		return
	}

	row, err := h.store.GetKnowledgeBase(r.Context(), kbID, user.ID)
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch knowledge base")
		return
	}
	if row == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "knowledge base not found")
		return
	}
	// RequireKBRole already validated and authorised a preview; the access
	// result carries it.
	preview := ""
	if a := kbaccess.AccessFromContext(r.Context()); a != nil {
		preview = a.PreviewRole
	}
	row.ResolvePreview(user.Role, preview)
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, row)
}

// createKBRequest is the parsed JSON body for POST /api/kb.
type createKBRequest struct {
	Name         string  `json:"name"`
	Description  *string `json:"description"`
	SystemPrompt *string `json:"systemPrompt"`
}

// CreateKnowledgeBase handles POST /api/kb.
// Creates a new knowledge base owned by the authenticated user.
func (h *Handler) CreateKnowledgeBase(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	var body createKBRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return
	}

	name := strings.TrimSpace(body.Name)
	if name == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "name is required")
		return
	}
	if utf8.RuneCountInString(name) > 255 {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "name must not exceed 255 characters")
		return
	}
	if body.Description != nil && utf8.RuneCountInString(*body.Description) > 2000 {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "description must not exceed 2000 characters")
		return
	}
	if body.SystemPrompt != nil && utf8.RuneCountInString(*body.SystemPrompt) > 8000 {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "systemPrompt must not exceed 8000 characters")
		return
	}

	kb, err := h.store.CreateKnowledgeBase(r.Context(), name, body.Description, user.ID, body.SystemPrompt)
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to create knowledge base")
		return
	}
	// The creator holds the owner row the store wrote in the same
	// transaction, and is the only member. The RETURNING row carries neither
	// myRole nor memberCount, so both are set here: the response has to read
	// like the GET routes the UI merges it with, where a null myRole means
	// "somebody else's KB".
	owner := kbaccess.RoleOwner
	kb.MyRole = &owner
	kb.MemberCount = 1
	caps := kbaccess.CapabilitiesFor(kb.accessKB(), kbaccess.RoleOwner)
	kb.Capabilities = &caps

	httputil.WriteJSONCtx(r.Context(), w, http.StatusCreated, kb)
}
