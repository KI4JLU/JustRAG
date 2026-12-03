package authhandler

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

// LDAPExternalIDPrefix namespaces an LDAP entry's stable id in
// users.external_id. The column's unique index is shared with OIDC subjects,
// and the OIDC lookups refuse ldap rows, so the two kinds cannot be mistaken
// for each other.
//
// An id from one of DefaultLDAPIDAttributes is stored as "ldap:<uuid>": those
// are UUIDs, unique across directories, so the id needs no provider key and
// outlives a re-created provider row. An id from a custom attribute is
// stored as "ldap:<provider id>:<hex of the raw value>": its uniqueness is
// only the directory's, so it is scoped to the provider.
const LDAPExternalIDPrefix = "ldap:"

// maxExternalIDLen is the width of users.external_id (varchar(255)).
const maxExternalIDLen = 255

// DefaultLDAPIDAttributes are tried in order when a provider names no
// uniqueIdAttribute: OpenLDAP and most RFC 4530 servers (entryUUID), Active
// Directory (objectGUID), 389 Directory Server (nsUniqueId) and FreeIPA
// (ipaUniqueID). A server ignores the names it does not know.
var DefaultLDAPIDAttributes = []string{"entryUUID", "objectGUID", "nsUniqueId", "ipaUniqueID"}

// errLDAPIDMultiValued refuses an id attribute with more than one value: it
// does not name one entry for good.
var errLDAPIDMultiValued = errors.New("ldap id attribute is multi-valued")

// aliasAttributes are the entry's names a search filter commonly accepts
// (uid, mail, the AD logon names). A login checks the accounts from before
// stable ids against all of them. Not cn: it is not unique, and people who
// share one must not lock each other out.
var aliasAttributes = []string{"uid", "mail", "sAMAccountName", "userPrincipalName"}

// maxAliases bounds the names one entry may carry; an entry with more is
// refused rather than checked in part.
const maxAliases = 64

// profileAttributes are read for the account's name and e-mail.
var profileAttributes = []string{"eduPersonNickname", "givenName", "cn", "sn", "mail"}

// searchAttributes is the attribute list of the user search: profile,
// aliases and the id attributes (entryUUID is operational and only comes
// back when named).
func searchAttributes(idAttrs []string) []string {
	out := []string{"dn"}
	seen := map[string]bool{"dn": true}
	for _, list := range [][]string{profileAttributes, aliasAttributes, idAttrs} {
		for _, a := range list {
			if k := strings.ToLower(a); !seen[k] {
				seen[k] = true
				out = append(out, a)
			}
		}
	}
	return out
}

// knownIDAttribute reports whether attr is one of DefaultLDAPIDAttributes,
// in any letter case.
func knownIDAttribute(attr string) bool {
	for _, a := range DefaultLDAPIDAttributes {
		if strings.EqualFold(a, attr) {
			return true
		}
	}
	return false
}

// idAttributes returns the attributes the stable id is read from, in order:
// the configured one alone, else the defaults.
func (c LDAPConfig) idAttributes() []string {
	if a := strings.TrimSpace(c.UniqueIDAttribute); a != "" {
		return []string{a}
	}
	return DefaultLDAPIDAttributes
}

// stableID returns the entry's stable id as users.external_id stores it, from
// the first attribute of cfg.idAttributes() the entry carries a usable value
// of; "" when there is none. A multi-valued id attribute is an error.
func stableID(entry *ldap.Entry, cfg LDAPConfig) (string, error) {
	for _, a := range cfg.idAttributes() {
		vals := entry.GetEqualFoldRawAttributeValues(a)
		if len(vals) == 0 {
			continue
		}
		if len(vals) > 1 {
			return "", fmt.Errorf("%w: %s", errLDAPIDMultiValued, a)
		}
		if id, ok := ldapIDValue(a, vals[0], cfg.ProviderID); ok {
			return id, nil
		}
	}
	return "", nil
}

// ldapIDValue builds the stored id from one raw value. The default
// attributes keep their text form — objectGUID as its canonical GUID
// string, the others lower-cased (they match case-insensitively) — and are
// not scoped. Any other attribute is scoped to the provider and always
// stored as the hex of its raw bytes: one encoding for every value, so text
// and binary values cannot collide and a NUL byte cannot break the column.
func ldapIDValue(attr string, raw []byte, providerID string) (string, bool) {
	var id string
	switch {
	case len(raw) == 0:
		return "", false
	case strings.EqualFold(attr, "objectGUID"):
		guid, ok := formatObjectGUID(raw)
		if !ok {
			return "", false
		}
		id = LDAPExternalIDPrefix + guid
	case knownIDAttribute(attr):
		v := strings.ToLower(strings.TrimSpace(string(raw)))
		if v == "" || strings.ContainsRune(v, 0) {
			return "", false
		}
		id = LDAPExternalIDPrefix + v
	default:
		if providerID == "" {
			return "", false
		}
		id = LDAPExternalIDPrefix + providerID + ":" + hex.EncodeToString(raw)
	}
	if len(id) > maxExternalIDLen {
		return "", false
	}
	return id, true
}

// formatObjectGUID renders Active Directory's 16-byte objectGUID as the GUID
// string AD tools show. The first three fields are stored little-endian, the
// last two in byte order.
func formatObjectGUID(b []byte) (string, bool) {
	if len(b) != 16 {
		return "", false
	}
	return fmt.Sprintf("%02x%02x%02x%02x-%02x%02x-%02x%02x-%02x%02x-%02x%02x%02x%02x%02x%02x",
		b[3], b[2], b[1], b[0],
		b[5], b[4],
		b[7], b[6],
		b[8], b[9],
		b[10], b[11], b[12], b[13], b[14], b[15]), true
}

// entryAliases returns every value of the entry's aliasAttributes, trimmed,
// each once. Values longer than users.username (255) are left out: no
// account can carry them. Letter case is compared by the database, not here.
func entryAliases(entry *ldap.Entry) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range aliasAttributes {
		for _, v := range entry.GetEqualFoldAttributeValues(a) {
			v = strings.TrimSpace(v)
			if v == "" || len(v) > maxUsernameLen || seen[v] {
				continue
			}
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// maxUsernameLen is the width of users.username (varchar(255)).
const maxUsernameLen = 255

// IsLDAPExternalID reports whether an external_id is an LDAP entry's stable
// id rather than an OIDC subject.
func IsLDAPExternalID(id string) bool {
	return strings.HasPrefix(id, LDAPExternalIDPrefix)
}
