package docling

import (
	"context"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/parser"
)

// blockingParser waits until its context ends and returns its error.
type blockingParser struct{}

func (blockingParser) Name() string              { return "blocking" }
func (blockingParser) CanParse(_, _ string) bool { return true }
func (blockingParser) Parse(ctx context.Context, _ parser.ParseContext) (*parser.ParseResult, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// ctxCheckingParser fails when its context has already ended.
type ctxCheckingParser struct{}

func (ctxCheckingParser) Name() string              { return "ctx-checking" }
func (ctxCheckingParser) CanParse(_, _ string) bool { return true }
func (ctxCheckingParser) Parse(ctx context.Context, _ parser.ParseContext) (*parser.ParseResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &parser.ParseResult{Text: "fallback"}, nil
}

// A slow Docling must leave the fallback time to run inside the caller's
// budget (library text parses on the request path under one timeout).
func TestFallbackParser_PrimaryTimeoutLeavesTimeForFallback(t *testing.T) {
	p := &FallbackParser{Primary: blockingParser{}, Fallback: ctxCheckingParser{}, PrimaryTimeout: 20 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	res, err := p.Parse(ctx, parser.ParseContext{FileName: "invoice.pdf"})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if res.Text != "fallback" || !res.Degraded {
		t.Fatalf("got %+v, want the degraded fallback result", res)
	}
}
