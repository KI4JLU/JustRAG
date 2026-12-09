package docling

import (
	"context"
	"fmt"
	"time"

	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/parser"
)

// FallbackParser tries Primary first; on any error, logs a warn and
// delegates to Fallback. Used to keep ingestion robust when Docling Serve
// is misbehaving or unreachable.
type FallbackParser struct {
	// Label prefixes Name() and the warn log line. It identifies what the
	// fallback stands in for — historically Docling, now also the Rust
	// fileparser. Empty defaults to "docling", so existing log lines and
	// names are unchanged.
	Label    string
	Primary  parser.Parser
	Fallback parser.Parser
	// PrimaryTimeout, when > 0, bounds the Primary parse on its own, so a
	// slow sidecar leaves the Fallback the rest of the caller's budget (a
	// library parse on the request path runs under one timeout). 0 = the
	// caller's context only, as in the worker.
	PrimaryTimeout time.Duration
}

// label is the identity used in Name() and the fallback warn line.
func (p *FallbackParser) label() string {
	if p.Label != "" {
		return p.Label
	}
	return "docling"
}

// Name returns the parser name (used in logs).
func (p *FallbackParser) Name() string { return p.label() + "-fallback" }

// CanParse delegates to either underlying parser.
func (p *FallbackParser) CanParse(mt, fn string) bool {
	if p.Primary != nil && p.Primary.CanParse(mt, fn) {
		return true
	}
	if p.Fallback != nil && p.Fallback.CanParse(mt, fn) {
		return true
	}
	return false
}

// Parse tries Primary first; on any error, falls back to Fallback. The
// failure is logged at warn level via logctx so it carries request_id and
// trace context.
func (p *FallbackParser) Parse(ctx context.Context, pctx parser.ParseContext) (*parser.ParseResult, error) {
	if p.Primary == nil {
		if p.Fallback == nil {
			return nil, fmt.Errorf("no parser configured: both Primary and Fallback are nil")
		}
		return p.Fallback.Parse(ctx, pctx)
	}
	primaryCtx, cancel := ctx, context.CancelFunc(func() {})
	if p.PrimaryTimeout > 0 {
		primaryCtx, cancel = context.WithTimeout(ctx, p.PrimaryTimeout)
	}
	res, err := p.Primary.Parse(primaryCtx, pctx)
	cancel()
	if err == nil {
		return res, nil
	}
	logctx.From(ctx).Warn(p.label()+" parse failed; falling back",
		"fileName", pctx.FileName,
		"error", err.Error(),
	)
	if p.Fallback == nil {
		return nil, err
	}
	fres, ferr := p.Fallback.Parse(ctx, pctx)
	if ferr == nil && fres != nil {
		fres.Degraded = true
	}
	return fres, ferr
}
