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
	// Gateways send the error and the detail as an object, a list or a plain
	// string, which can also be the whole body; message is the top-level form.
	var diagnostic struct {
		Error, Detail json.RawMessage
		Message       string
	}
	message := apiErr.Body
	if json.Valid([]byte(message)) {
		_ = json.Unmarshal([]byte(message), &diagnostic)
		var object struct{ Param, Message string }
		_ = json.Unmarshal(diagnostic.Error, &object)
		if isField(object.Param) {
			return true
		}
		var issues []struct{ Loc []any }
		_ = json.Unmarshal(diagnostic.Detail, &issues)
		for _, issue := range issues {
			for _, location := range issue.Loc {
				if field, ok := location.(string); ok && isField(field) {
					return true
				}
			}
		}
		texts := []string{object.Message, diagnostic.Message}
		for _, raw := range []json.RawMessage{diagnostic.Error, diagnostic.Detail, json.RawMessage(message)} {
			var text string
			if json.Unmarshal(raw, &text) == nil {
				texts = append(texts, text)
			}
		}
		message = strings.Join(texts, "\n")
	}
	message = strings.ToLower(message)
	return (strings.Contains(message, "stream_options") || strings.Contains(message, "include_usage")) &&
		(strings.Contains(message, "unsupported") || strings.Contains(message, "not support") ||
			strings.Contains(message, "unknown") || strings.Contains(message, "unrecognized") ||
			strings.Contains(message, "not permitted") || strings.Contains(message, "unexpected"))
}
