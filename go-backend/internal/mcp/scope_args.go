package mcp

import (
	"maps"
	"strings"
)

// SetScopeArgs puts the turn's trusted kb_id and chat_id into tool arguments
// and returns the map (a new one when args is nil). Ids the model or client
// sent are dropped, under every key encoding/json would match to those
// fields: it ignores case by Unicode folding, as strings.EqualFold does. An
// empty id leaves its key out.
func SetScopeArgs(args map[string]any, kbID, chatID string) map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	for k := range args {
		if strings.EqualFold(k, "kb_id") || strings.EqualFold(k, "chat_id") {
			delete(args, k)
		}
	}
	if kbID != "" {
		args["kb_id"] = kbID
	}
	if chatID != "" {
		args["chat_id"] = chatID
	}
	return args
}

// SetRemoteScopeArgs is SetScopeArgs for a tool of a remote MCP server. There
// chat_id is the server's own parameter (a messenger's room, say): the model's
// value stays, and our chat id is never sent.
func SetRemoteScopeArgs(args map[string]any, kbID string) map[string]any {
	kept := map[string]any{}
	for k, v := range args {
		if strings.EqualFold(k, "chat_id") {
			kept[k] = v
		}
	}
	args = SetScopeArgs(args, kbID, "")
	maps.Copy(args, kept)
	return args
}
