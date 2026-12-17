package chat

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// Build once per connector catalog. Replace the whole authorization value
// first so a truncated result cannot expose part of the credential.
func credentialRedactor(token string) *strings.Replacer {
	var forms []string
	if token != "" {
		for _, v := range []string{token, "Bearer " + token} {
			quoted, _ := json.Marshal(v)
			forms = append(forms, v, url.QueryEscape(v), url.PathEscape(v), string(quoted[1:len(quoted)-1]))
			for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
				forms = append(forms, encoding.EncodeToString([]byte(v)))
			}
		}
	}
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	var pairs []string
	for _, v := range forms {
		pairs = append(pairs, v, "[REDACTED]")
	}
	return strings.NewReplacer(pairs...)
}

// A schema may quote the credential in a property name, enum or annotation.
// Drop such a declaration as a unit: rewriting a parameter changes the call.
func credentialInSchema(redact *strings.Replacer, schema json.RawMessage) bool {
	raw := string(schema)
	if redact.Replace(raw) != raw {
		return true
	}
	dec := json.NewDecoder(bytes.NewReader(schema))
	for {
		token, err := dec.Token()
		if err != nil {
			return false
		}
		if s, ok := token.(string); ok && redact.Replace(s) != s {
			return true
		}
	}
}
