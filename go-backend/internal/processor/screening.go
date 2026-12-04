package processor

import (
	"context"
	"sort"
	"time"

	"github.com/justrag/go-backend/internal/libscreen"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/observability"
)

// screenedOrigins are the files.origin values whose parsed text goes through
// the ingest prompt-injection screen (W5-R8).
//
// User-added origins are deliberately absent: they are screened only in
// public KBs — see publicOnlyOrigins. Any other origin (e.g. "websearch",
// which no ingest path currently writes) is not screened: it would be
// agent-produced, answer-scoped content rather than corpus content.
var screenedOrigins = map[string]bool{
	"rss":        true,
	"confluence": true,
	"git":        true,
	"crawl":      true,
}

// publicOnlyOrigins are user-added origins (upload, text, url and "research",
// third-party PDFs from the academic import, which was removed; existing files
// keep the origin and are still screened when their KB is published):
// screened only when the file
// lands in a PUBLIC KB, where it is third-party content for every other
// reader (user file library spec §11.2). In a private KB the uploader is
// the audience, and flagging their own text trains operators to ignore
// the badge.
var publicOnlyOrigins = map[string]bool{
	"upload":   true,
	"text":     true,
	"url":      true,
	"research": true,
}

// PublicOnlyOrigins returns the user-added origins in a stable order. The
// KB-publish screening job passes it to the files store, so the SQL filter
// and ShouldScreen cannot drift apart.
func PublicOnlyOrigins() []string {
	out := make([]string, 0, len(publicOnlyOrigins))
	for o := range publicOnlyOrigins {
		out = append(out, o)
	}
	sort.Strings(out)
	return out
}

// ShouldScreen reports whether a file of this origin, in a KB of this
// visibility, goes through the ingest prompt-injection screen.
func ShouldScreen(origin, kbVisibility string) bool {
	if screenedOrigins[origin] {
		return true
	}
	return publicOnlyOrigins[origin] && kbVisibility == "public"
}

// ScreeningStore is what ScreenAndRecord writes the verdict through.
// *files.PGStore satisfies it.
type ScreeningStore interface {
	SetInjectionFlag(ctx context.Context, fileID string, detail []byte) error
	MarkInjectionScreenedClean(ctx context.Context, fileID string, detail []byte) error
}

// ScreeningEnabled reports the ingest_screening_enabled kill switch.
func ScreeningEnabled(ctx context.Context, reader SiteConfigReader) bool {
	return resolveScreeningEnabled(ctx, reader)
}

// screenIfEligible runs the prompt-injection screen over a file's parsed
// text when its origin (and, for user-added origins, its KB's visibility)
// calls for it, and records the verdict on the files row. It is advisory in the
// strongest sense: it never blocks ingestion, never changes what is chunked,
// embedded or retrieved, and every one of its own failures is swallowed
// after a log line. The only effect of a hit is files.injection_flag and a
// badge in the admin UI.
//
// The origin and KB visibility are read from the store rather than threaded
// through ProcessFileInput: there are six ProcessFileInput construction
// sites and a missed one would silently disable screening for that source,
// which is the failure mode with no symptom. One extra small SELECT per file
// is a rounding error next to parsing it.
//
// Called after a successful parse and before chunking, on the non-spreadsheet
// branch only — a spreadsheet's "text" is a generated key:value render of
// typed cells, and the cell-level equivalent of this check already runs
// inside the sheet profiler (internal/promptsafety via tabular/profile).
func (p *Processor) screenIfEligible(ctx context.Context, fileID, text, userFileID string, degraded bool) {
	if p.store == nil || !resolveScreeningEnabled(ctx, p.siteConfigReader) {
		return
	}
	origin, kbVisibility, err := p.store.GetFileScreeningInfo(ctx, fileID)
	if err != nil {
		logctx.From(ctx).Warn("processor: read screening info failed",
			"fileId", fileID, "error", err)
		return
	}
	// A library copy reads its library file's verdict, screened once when the
	// file was first parsed (Atlas#246); the topic copy gets the verdict only
	// where the topic screen applies (ShouldScreen).
	// A degraded parse may miss text a complete one finds: it screens the
	// topic copy as before, but never becomes the library file's verdict.
	if userFileID != "" && p.libScreen != nil && !degraded {
		v, err := libscreen.Ensure(ctx, p.libScreen, p.siteConfigReader, userFileID, text)
		if err != nil {
			logctx.From(ctx).Warn("processor: library screening failed", "fileId", fileID, "error", err)
		} else if v.Screened {
			if ShouldScreen(origin, kbVisibility) {
				ApplyVerdict(ctx, p.store, fileID, origin, v)
			}
			return
		}
	}
	if !ShouldScreen(origin, kbVisibility) {
		return
	}
	ScreenAndRecord(ctx, p.store, p.siteConfigReader, fileID, origin, text)
}

// ApplyVerdict records a library file's stored verdict on one of its topic
// copies, as ScreenAndRecord would have. Failures are logged and swallowed.
func ApplyVerdict(ctx context.Context, store ScreeningStore, fileID, origin string, v libscreen.Verdict) {
	var err error
	if v.Flag {
		if err = store.SetInjectionFlag(ctx, fileID, v.Detail); err == nil {
			observability.RecordIngestInjectionFlag(origin)
		}
	} else {
		err = store.MarkInjectionScreenedClean(ctx, fileID, v.Detail)
	}
	if err != nil {
		logctx.From(ctx).Warn("processor: apply library verdict failed", "fileId", fileID, "error", err)
	}
}

// ScreenAndRecord runs the screen over text and records the verdict on the
// files row. Callers have already applied the kill switch and ShouldScreen.
// Every failure is logged and swallowed — screening never blocks anything.
func ScreenAndRecord(ctx context.Context, store ScreeningStore, reader SiteConfigReader, fileID, origin, text string) {
	hit, finding, detail, err := libscreen.Screen(text, resolveScreeningWindowRunes(ctx, reader), time.Now())
	if err != nil {
		// Cannot happen for these shapes, but a marshal failure must not
		// leave a stale flag behind either.
		logctx.From(ctx).Warn("processor: marshal screening detail failed",
			"fileId", fileID, "error", err)
		return
	}
	if !hit {
		// Record the clean verdict rather than leaving the row alone: it
		// drops a stale badge from a previous pass (the upstream page was
		// fixed, or the pattern set changed) AND it is what makes "screened,
		// clean" visible at all. The store makes the write conditional so an
		// already-clean row is not rewritten on every poll.
		if err := store.MarkInjectionScreenedClean(ctx, fileID, detail); err != nil {
			logctx.From(ctx).Warn("processor: mark injection screened clean failed",
				"fileId", fileID, "error", err)
		}
		return
	}
	if err := store.SetInjectionFlag(ctx, fileID, detail); err != nil {
		logctx.From(ctx).Warn("processor: set injection flag failed",
			"fileId", fileID, "error", err)
		return
	}
	observability.RecordIngestInjectionFlag(origin)

	// Info, not Warn: a hit is expected background noise on a security-
	// advisory or documentation corpus (a page ABOUT prompt injection trips
	// every one of these rules), and a Warn-level stream of quoted attacker
	// text is both alert fatigue and an untrusted string in an operator's
	// terminal. The preview is bounded and the full snippet stays in the
	// jsonb column where the UI renders it as data.
	logctx.From(ctx).Info("ingest.injection.flagged",
		"file_id", fileID,
		"origin", origin,
		"rule", finding.Rule,
		"position", finding.Position,
		"preview", previewRunes(finding.Snippet, 120))
}

// previewRunes truncates s to at most n runes, appending an ellipsis when it
// cut. Rune-based so a German preview never ends mid-codepoint.
func previewRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// resolveScreeningEnabled gates the ingest prompt-injection screen
// (site_config: ingest_screening_enabled, default on). The setting lives in
// internal/libscreen, which chat reads too.
func resolveScreeningEnabled(ctx context.Context, reader SiteConfigReader) bool {
	return libscreen.Enabled(ctx, reader)
}

// resolveScreeningWindowRunes sizes the screen's sliding window
// (site_config: ingest_screening_window_runes); see libscreen.WindowRunes.
func resolveScreeningWindowRunes(ctx context.Context, reader SiteConfigReader) int {
	return libscreen.WindowRunes(ctx, reader)
}
