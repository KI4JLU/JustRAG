package httputil

import (
	"context"
	"errors"
	"net/http"

	"github.com/justrag/go-backend/internal/logctx"
)

// PublicError is a refusal from a function that an HTTP route shares with
// another caller (an agent action). Msg is safe to show the user; Status and
// Code are what the route answers.
type PublicError struct {
	Status int
	Code   string // "" = no code in the response
	Msg    string
	Err    error // the cause, never shown
}

func (e *PublicError) Error() string { return e.Msg }
func (e *PublicError) Unwrap() error { return e.Err }

// WriteServiceErrorCtx answers with err's PublicError, or with a redacted 500
// for any other error.
func WriteServiceErrorCtx(ctx context.Context, w http.ResponseWriter, err error) {
	var pe *PublicError
	if !errors.As(err, &pe) {
		WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if pe.Status >= http.StatusInternalServerError && pe.Err != nil {
		logctx.From(ctx).ErrorContext(ctx, "httputil: internal error", "error", pe.Err)
	}
	switch {
	case pe.Code != "":
		WriteCodedErrorCtx(ctx, w, pe.Status, pe.Code, pe.Msg)
	default:
		WriteErrorCtx(ctx, w, pe.Status, pe.Msg)
	}
}
