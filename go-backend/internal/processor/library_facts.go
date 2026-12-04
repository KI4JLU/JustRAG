package processor

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/libfacts"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/safego"
)

const (
	// librarySummaryTimeout bounds one background summary call.
	librarySummaryTimeout = 2 * time.Minute
	// librarySummaryMaxTokens caps the summary call's output.
	librarySummaryMaxTokens = 300
	// librarySummaryMaxRunes cuts a summary that ran past the prompt's limit.
	librarySummaryMaxRunes = 600
)

// librarySummarySlots bounds the summaries running in the background per
// process; a parse that finds them all busy skips its summary (the next
// parse writes it).
var librarySummarySlots = make(chan struct{}, 2)

// SetLibraryFacts attaches the library facts store (Atlas#244): a library
// copy's parse then records the file's token and page counts, and its
// summary when a fast tier is configured.
func (p *Processor) SetLibraryFacts(s libfacts.Store) { p.libFacts = s }

// recordLibraryFacts records what the library file of in still lacks: the
// counts now, the summary in the background. A degraded parse records
// nothing. Failures are logged; facts never block an ingest.
func (p *Processor) recordLibraryFacts(ctx context.Context, in ProcessFileInput, res *parser.ParseResult) {
	if in.UserFileID == "" || p.libFacts == nil || res == nil || res.Degraded {
		return
	}
	missing, err := p.libFacts.MissingFacts(ctx, in.UserFileID)
	if err != nil {
		logctx.From(ctx).Warn("processor: read library facts failed", "user_file_id", in.UserFileID, "error", err)
		return
	}
	if err := libfacts.RecordCountsIfMissing(ctx, p.libFacts, in.UserFileID, res, missing, chat.CountTokensApprox); err != nil {
		logctx.From(ctx).Warn("processor: record library counts failed", "user_file_id", in.UserFileID, "error", err)
	}
	if !missing.Summary || p.aiResolver == nil {
		return
	}
	// Only with a fast tier: a summary per file is not worth the chat model.
	model := chat.ChatModelTierFast(ctx, p.siteConfigReader)
	if model == "" {
		return
	}
	excerpt := libfacts.Excerpt(libfacts.Text(res), libfacts.SummaryExcerptRunes)
	if strings.TrimSpace(excerpt) == "" {
		return
	}
	select {
	case librarySummarySlots <- struct{}{}:
	default:
		return
	}
	bctx := context.WithoutCancel(ctx)
	safego.Go(func() {
		defer func() { <-librarySummarySlots }()
		sctx, cancel := context.WithTimeout(bctx, librarySummaryTimeout)
		defer cancel()
		p.writeLibrarySummary(sctx, in, model, excerpt)
	})
}

// summarizeLibraryFile asks the fast tier for the summary; a test seam.
var summarizeLibraryFile = func(ctx context.Context, resolver *ai.ConfigResolver, in ProcessFileInput, model, excerpt string) (string, error) {
	// Only the fast model itself: an override the provider lacks would fall
	// back to the chat model, which a summary per file is not worth.
	cfg, err := resolver.Resolve(ctx, in.KBID)
	if err != nil {
		return "", err
	}
	if cfg.EffectiveChatModel(model) != model {
		return "", nil
	}
	res, err := ai.GenerateCompletionCapped(ctx, resolver,
		prompts.LibraryFileSummaryUser(in.FileName, excerpt), prompts.LibraryFileSummarySystem(),
		in.KBID, model, librarySummaryMaxTokens, "library_summary")
	if err != nil || res == nil {
		return "", err
	}
	return res.Content, nil
}

func (p *Processor) writeLibrarySummary(ctx context.Context, in ProcessFileInput, model, excerpt string) {
	content, err := summarizeLibraryFile(ctx, p.aiResolver, in, model, excerpt)
	if err != nil {
		logctx.From(ctx).Warn("processor: library summary failed", "user_file_id", in.UserFileID, "error", err)
		return
	}
	summary := strings.TrimSpace(content)
	if summary == "" {
		return
	}
	if utf8.RuneCountInString(summary) > librarySummaryMaxRunes {
		summary = libfacts.Excerpt(summary, librarySummaryMaxRunes) + "…"
	}
	if err := p.libFacts.RecordSummary(ctx, in.UserFileID, summary); err != nil {
		logctx.From(ctx).Warn("processor: record library summary failed", "user_file_id", in.UserFileID, "error", err)
	}
}
