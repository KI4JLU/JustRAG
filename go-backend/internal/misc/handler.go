// Package misc implements miscellaneous utility endpoints:
//   - POST /api/enhance        — query enhancement (rewrite / expand / spell)
//   - POST /api/research/{sessionId}/bibtex          — research BibTeX export
package misc

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/research"
)

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

// Finding represents a single research finding with associated sources.
type Finding struct {
	Sources []Source `json:"sources"`
}

// Source represents a document source cited in a research finding.
type Source struct {
	FileID   string `json:"fileId"`
	FileName string `json:"fileName"`
	URL      string `json:"url"`
}

// ---------------------------------------------------------------------------
// Handler
// ---------------------------------------------------------------------------

// Handler holds the dependencies for the misc endpoints.
type Handler struct {
	aiResolver *ai.ConfigResolver
	siteConfig chat.SiteConfigReader // nil disables describe-image
	appName    string                // names the app in exports; "" leaves it out
}

// NewHandler creates a new Handler.
func NewHandler(aiResolver *ai.ConfigResolver) *Handler {
	return &Handler{aiResolver: aiResolver}
}

// SetSiteConfig attaches the site_config reader used to gate and configure the
// describe-image endpoint. Without it, describe-image stays disabled.
func (h *Handler) SetSiteConfig(scr chat.SiteConfigReader) { h.siteConfig = scr }

// SetAppName sets the app name the exports cite as their source (config
// AppName), e.g. the BibTeX note "Accessed via JLU RAG".
func (h *Handler) SetAppName(name string) { h.appName = name }

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// POST /api/enhance
// ---------------------------------------------------------------------------

type enhanceRequest struct {
	Query    string `json:"query"`
	Text     string `json:"text"`     // alias for Query (Node.js compat)
	Type     string `json:"type"`     // "rewrite" | "expand" | "spell"
	Method   string `json:"method"`   // alias for Type (Node.js compat)
	KbID     string `json:"kbId"`     // optional
	Language string `json:"language"` // "de" | "en"
}

type enhanceResponse struct {
	Original string `json:"original"`
	Enhanced string `json:"enhanced"`
}

// Enhance handles POST /api/enhance.
// It requires auth and is expected to sit behind a rate limiter in the router.
func (h *Handler) Enhance(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	var req enhanceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Accept both "query" and "text" fields; prefer "query".
	q := strings.TrimSpace(req.Query)
	if q == "" {
		q = strings.TrimSpace(req.Text)
	}
	if q == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "query is required")
		return
	}

	// Accept both "type" and "method" fields; prefer "type".
	enhanceType := strings.TrimSpace(req.Type)
	if enhanceType == "" {
		enhanceType = strings.TrimSpace(req.Method)
	}

	lang := req.Language
	if lang == "" {
		lang = "en"
	}

	ctx := r.Context()
	var enhanced string
	var err error

	switch enhanceType {
	case "rewrite":
		enhanced, err = ai.RewriteQuery(ctx, h.aiResolver, q, req.KbID, lang)
	case "expand":
		enhanced, err = ai.ExpandQuery(ctx, h.aiResolver, q, req.KbID, lang)
	case "spell":
		enhanced, err = ai.SpellCorrect(ctx, h.aiResolver, q, req.KbID, lang)
	default:
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "type must be one of: rewrite, expand, spell")
		return
	}

	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "enhancement failed")
		return
	}

	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, enhanceResponse{Original: q, Enhanced: enhanced})
}

// ---------------------------------------------------------------------------
// POST /api/kb/{id}/export/docx
// ---------------------------------------------------------------------------

type exportDocxRequest struct {
	Report string `json:"report"`
	Goal   string `json:"goal"`
}

// ExportDocx handles POST /api/kb/{id}/export/docx.
// Takes the report markdown and goal directly from the request body and
// returns a downloadable DOCX file. This matches the frontend contract
// (ResearchMode).
func (h *Handler) ExportDocx(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	var req exportDocxRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Report == "" || req.Goal == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "report and goal are required")
		return
	}

	docxBytes := research.GenerateDocx(req.Goal, req.Report)

	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	w.Header().Set("Content-Disposition", `attachment; filename="Research_Report.docx"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(docxBytes)
}

// ---------------------------------------------------------------------------
// POST /api/research/{sessionId}/bibtex
// ---------------------------------------------------------------------------

type researchBibtexRequest struct {
	Findings []Finding `json:"findings"`
}

// ResearchBibtex handles POST /api/research/{sessionId}/bibtex.
func (h *Handler) ResearchBibtex(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	var req researchBibtexRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid request body")
		return
	}

	bib := GenerateResearchBibtex(req.Findings, h.appName)

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=citations.bib")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, bib)
}

// ---------------------------------------------------------------------------
// BibTeX generation — research
// ---------------------------------------------------------------------------

// nonAlphanumRe matches any character that is not a letter, digit, or hyphen.
var nonAlphanumRe = regexp.MustCompile(`[^a-zA-Z0-9\-]`)

// sanitizeFilename converts a filename into a BibTeX-safe string by replacing
// spaces and non-alphanumeric characters with underscores and lowercasing.
func sanitizeFilename(name string) string {
	// Strip extension.
	if idx := strings.LastIndex(name, "."); idx > 0 {
		name = name[:idx]
	}
	name = strings.ToLower(name)
	// Replace any non-alphanumeric/hyphen character with underscore.
	name = nonAlphanumRe.ReplaceAllString(name, "_")
	// Collapse repeated underscores.
	for strings.Contains(name, "__") {
		name = strings.ReplaceAll(name, "__", "_")
	}
	name = strings.Trim(name, "_")
	if name == "" {
		name = "source"
	}
	return name
}

// shortHash returns the first 4 hex characters of a SHA-256 hash of s.
func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", h[:2])[:4]
}

// GenerateResearchBibtex builds a BibTeX string from a list of findings.
// Sources are deduplicated by FileID; entries with a URL use @online, others @misc.
// Each entry notes appName (the app's name) as where it was accessed; an empty
// appName leaves the note out.
func GenerateResearchBibtex(findings []Finding, appName string) string {
	today := time.Now().UTC().Format("2006-01-02")

	// Deduplicate by FileID while preserving first-seen order.
	seen := make(map[string]struct{})
	var unique []Source
	for _, f := range findings {
		for _, s := range f.Sources {
			if s.FileID == "" {
				continue
			}
			if _, ok := seen[s.FileID]; ok {
				continue
			}
			seen[s.FileID] = struct{}{}
			unique = append(unique, s)
		}
	}

	var sb strings.Builder
	for _, s := range unique {
		key := sanitizeFilename(s.FileName) + "_" + shortHash(s.FileID)
		if s.URL != "" {
			fmt.Fprintf(&sb, "@online{%s,\n", key)
			fmt.Fprintf(&sb, "  title = {%s},\n", escapeLaTeX(s.FileName))
			fmt.Fprintf(&sb, "  url = {%s},\n", s.URL)
			fmt.Fprintf(&sb, "  urldate = {%s},\n", today)
			writeAccessedVia(&sb, appName)
			sb.WriteString("}\n\n")
		} else {
			fmt.Fprintf(&sb, "@misc{%s,\n", key)
			fmt.Fprintf(&sb, "  title = {%s},\n", escapeLaTeX(s.FileName))
			writeAccessedVia(&sb, appName)
			sb.WriteString("}\n\n")
		}
	}

	return strings.TrimRight(sb.String(), "\n")
}

// writeAccessedVia writes the entry's note field naming the app, if any.
// BibTeX tolerates the trailing comma the previous field leaves.
func writeAccessedVia(sb *strings.Builder, appName string) {
	if appName != "" {
		fmt.Fprintf(sb, "  note = {Accessed via %s}\n", escapeLaTeX(appName))
	}
}

// ---------------------------------------------------------------------------
// LaTeX special-character escaping
// ---------------------------------------------------------------------------

// latexReplacer escapes LaTeX special characters in BibTeX field values.
// The order matters: backslash must come first to avoid double-escaping.
var latexReplacer = strings.NewReplacer(
	`\`, `\textbackslash{}`,
	`&`, `\&`,
	`%`, `\%`,
	`$`, `\$`,
	`#`, `\#`,
	`_`, `\_`,
	`{`, `\{`,
	`}`, `\}`,
	`~`, `\textasciitilde{}`,
	`^`, `\textasciicircum{}`,
)

// escapeLaTeX escapes special LaTeX characters in s.
func escapeLaTeX(s string) string {
	return latexReplacer.Replace(s)
}
