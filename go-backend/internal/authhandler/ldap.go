package authhandler

import (
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// LDAPConfig holds the connection and search parameters for an LDAP provider.
type LDAPConfig struct {
	URL             string `json:"url"`
	BindDN          string `json:"bindDN"`
	BindCredentials string `json:"bindCredentials"`
	SearchBase      string `json:"searchBase"`
	SearchFilter    string `json:"searchFilter"`
	// UniqueIDAttribute names the entry attribute that identifies the person
	// for good (it survives renames and is the same under every alias the
	// search filter accepts). Empty = the first of DefaultLDAPIDAttributes the
	// entry carries. When set, an entry without a usable value cannot log in.
	UniqueIDAttribute string `json:"uniqueIdAttribute,omitempty"`
	// ProviderID is the auth_providers row's id (not stored in the config);
	// it scopes the ids read from a custom UniqueIDAttribute.
	ProviderID string `json:"-"`
}

// LDAPResult carries the outcome of an LDAP authentication attempt.
type LDAPResult struct {
	Success   bool
	FirstName string
	LastName  string
	Email     string
	// StableID is the entry's stable identifier as users.external_id stores
	// it (see stableID); empty when the entry carries none of the attributes
	// asked for.
	StableID string
	// StableIDErr is set when the id attribute is unusable as an identity
	// (multi-valued); the login is refused.
	StableIDErr error
	// IDRequired is set when the provider names its id attribute: an entry
	// without a usable value is then refused instead of matched by username.
	IDRequired bool
	// Aliases are the names the entry carries that a search filter commonly
	// accepts (aliasAttributes); a login reconciles accounts from before
	// stable ids against every one of them.
	Aliases []string
}

// AuthenticateLDAP authenticates username/password against an LDAP server
// described by config. Returns nil on connection/bind errors; returns a
// LDAPResult with Success=false when the credentials are wrong.
func AuthenticateLDAP(username, password string, config LDAPConfig) *LDAPResult {
	// Connect with a 5-second dial timeout.
	conn, err := ldap.DialURL(config.URL, ldap.DialWithDialer(&net.Dialer{
		Timeout: 5 * time.Second,
	}))
	if err != nil {
		slog.Warn("ldap dial failed", "url", config.URL, "err", err)
		return nil
	}
	defer conn.Close()

	// Bind with the service account.
	if err = conn.Bind(config.BindDN, config.BindCredentials); err != nil {
		slog.Warn("ldap service bind failed", "bindDN", config.BindDN, "err", err)
		return nil
	}

	// Search for the user entry, asking for the stable id attributes too:
	// entryUUID is operational and only comes back when named.
	idAttrs := config.idAttributes()
	filter := strings.ReplaceAll(config.SearchFilter, "{{username}}", escapeLDAPFilter(username))
	searchReq := ldap.NewSearchRequest(
		config.SearchBase,
		ldap.ScopeWholeSubtree,
		ldap.NeverDerefAliases,
		1, // size limit
		0, // time limit
		false,
		filter,
		searchAttributes(idAttrs),
		nil,
	)

	sr, err := conn.Search(searchReq)
	if err != nil {
		slog.Warn("ldap search failed", "base", config.SearchBase, "filter", filter, "err", err)
		return &LDAPResult{Success: false}
	}
	if len(sr.Entries) == 0 {
		slog.Warn("ldap search returned no entries", "base", config.SearchBase, "filter", filter)
		return &LDAPResult{Success: false}
	}

	entry := sr.Entries[0]
	userDN := entry.DN

	// Rebind as the user.
	if err = conn.Bind(userDN, password); err != nil {
		slog.Warn("ldap user bind failed", "userDN", userDN, "err", err)
		return &LDAPResult{Success: false}
	}

	// Extract attributes.
	firstName := firstNonEmpty(
		entry.GetAttributeValue("eduPersonNickname"),
		entry.GetAttributeValue("givenName"),
		entry.GetAttributeValue("cn"),
	)
	lastName := entry.GetAttributeValue("sn")
	email := entry.GetAttributeValue("mail")

	id, idErr := stableID(entry, config)
	return &LDAPResult{
		Success:     true,
		FirstName:   firstName,
		LastName:    lastName,
		Email:       email,
		StableID:    id,
		StableIDErr: idErr,
		IDRequired:  strings.TrimSpace(config.UniqueIDAttribute) != "",
		Aliases:     entryAliases(entry),
	}
}

// escapeLDAPFilter escapes special characters in an LDAP filter value per RFC 4515.
func escapeLDAPFilter(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch c {
		case '\\':
			b.WriteString(`\5c`)
		case '*':
			b.WriteString(`\2a`)
		case '(':
			b.WriteString(`\28`)
		case ')':
			b.WriteString(`\29`)
		case '[':
			b.WriteString(`\5b`)
		case ']':
			b.WriteString(`\5d`)
		case 0:
			b.WriteString(`\00`)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// firstNonEmpty returns the first non-empty string from the provided values.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
