package ai

import (
	"encoding/json"
	"errors"
	"strings"
)

var streamUsageRejected = &endpointModelSet{}

func rejectsStreamUsage(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !rejectedRequestParams(err) {
		return false
	}
	isField := func(s string) bool {
		return s == "stream_options" || s == "include_usage" || s == "stream_options.include_usage"
	}
	// Inspect diagnostic fields only. Validation errors may echo the entire
	// request body, including stream_options, for an unrelated error.
	var diagnostic struct {
		Error  struct{ Param, Message string }
		Detail []struct {
			Loc []any
		}
	}
	message := apiErr.Body
	if json.Valid([]byte(message)) {
		_ = json.Unmarshal([]byte(message), &diagnostic)
		if isField(diagnostic.Error.Param) {
			return true
		}
		for _, issue := range diagnostic.Detail {
			for _, location := range issue.Loc {
				if field, ok := location.(string); ok && isField(field) {
					return true
				}
			}
		}
		message = diagnostic.Error.Message
	}
	message = strings.ToLower(message)
	return (strings.Contains(message, "stream_options") || strings.Contains(message, "include_usage")) &&
		(strings.Contains(message, "unsupported") || strings.Contains(message, "not support") ||
			strings.Contains(message, "unknown") || strings.Contains(message, "unrecognized") ||
			strings.Contains(message, "not permitted") || strings.Contains(message, "unexpected"))
}
