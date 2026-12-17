// Package agentplugin defines the on-disk Atlas plugin format and its source policy.
package agentplugin

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

const SourcesKey = "agent_plugin_allowed_sources"

var sourcePath = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*/?$`)

// ValidURL accepts canonical HTTPS URLs. Path-segment matching keeps adjacent
// namespaces distinct, including on forges with nested groups.
func ValidURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.String() != raw || strings.ContainsAny(raw, "%?#\\") || !sourcePath.MatchString(u.Path) {
		return false
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

func ParseSources(raw string) ([]string, error) {
	var entries []string
	if strings.TrimSpace(raw) == "" {
		return entries, nil
	}
	if len(raw) > 32768 || json.Unmarshal([]byte(raw), &entries) != nil || entries == nil || len(entries) > 64 {
		return nil, errors.New("expected at most 64 HTTPS source prefixes")
	}
	for _, p := range entries {
		if !ValidURL(p) {
			return nil, errors.New("invalid HTTPS source prefix")
		}
	}
	return entries, nil
}

func Allowed(entries []string, src string) bool {
	if !ValidURL(src) {
		return false
	}
	for _, entry := range entries {
		prefix := strings.TrimSuffix(entry, "/")
		if src == prefix || strings.HasPrefix(src, prefix+"/") {
			return true
		}
	}
	return false
}
