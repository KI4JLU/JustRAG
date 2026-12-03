package authhandler

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-ldap/ldap/v3"
)

// rawEntry builds an entry the way go-ldap decodes a search result: every
// value as text and as the raw bytes the server sent.
func rawEntry(attrs map[string][][]byte) *ldap.Entry {
	e := &ldap.Entry{DN: "uid=jdoe,ou=people,dc=example,dc=org"}
	for name, vals := range attrs {
		a := &ldap.EntryAttribute{Name: name, ByteValues: vals}
		for _, v := range vals {
			a.Values = append(a.Values, string(v))
		}
		e.Attributes = append(e.Attributes, a)
	}
	return e
}

func one(v []byte) [][]byte { return [][]byte{v} }

// Oracle: Microsoft's GUID layout — Data1 (4 bytes), Data2 and Data3 (2 bytes
// each) are little-endian, Data4 (8 bytes) is in byte order. The GUID
// 00112233-4455-6677-8899-aabbccddeeff is therefore stored as
// 33 22 11 00 55 44 77 66 88 99 aa bb cc dd ee ff.
func TestFormatObjectGUID_ByteOrder(t *testing.T) {
	raw := []byte{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	got, ok := formatObjectGUID(raw)
	if !ok || got != "00112233-4455-6677-8899-aabbccddeeff" {
		t.Fatalf("formatObjectGUID = %q, %v; want 00112233-4455-6677-8899-aabbccddeeff", got, ok)
	}
	for _, n := range []int{0, 15, 17} {
		if _, ok := formatObjectGUID(make([]byte, n)); ok {
			t.Errorf("a %d-byte value is no objectGUID, but was accepted", n)
		}
	}
}

// Oracle: the stored id is the first usable value in attribute order; a
// default (UUID) attribute is stored unscoped as "ldap:<uuid>" in lower case
// (they match case-insensitively), objectGUID as its GUID string; a
// configured custom attribute replaces the defaults and is stored as
// "ldap:<provider id>:<hex of the raw bytes>" — one encoding for every value.
func TestStableID(t *testing.T) {
	guid := []byte{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	custom := LDAPConfig{UniqueIDAttribute: " employeeNumber ", ProviderID: "p1"}
	cases := []struct {
		name  string
		attrs map[string][][]byte
		cfg   LDAPConfig
		want  string
	}{
		{
			name:  "entryUUID lower-cased",
			attrs: map[string][][]byte{"entryUUID": one([]byte("6E1B8F2C-0D3A-4C8E-9F11-2B7A3C4D5E6F"))},
			want:  "ldap:6e1b8f2c-0d3a-4c8e-9f11-2b7a3c4d5e6f",
		},
		{
			name:  "attribute name in another letter case",
			attrs: map[string][][]byte{"entryuuid": one([]byte("6e1b8f2c-0d3a-4c8e-9f11-2b7a3c4d5e6f"))},
			want:  "ldap:6e1b8f2c-0d3a-4c8e-9f11-2b7a3c4d5e6f",
		},
		{
			name:  "objectGUID as GUID string",
			attrs: map[string][][]byte{"objectGUID": one(guid)},
			want:  "ldap:00112233-4455-6677-8899-aabbccddeeff",
		},
		{
			name:  "entryUUID wins over objectGUID",
			attrs: map[string][][]byte{"objectGUID": one(guid), "entryUUID": one([]byte("aaaaaaaa-0000-0000-0000-000000000001"))},
			want:  "ldap:aaaaaaaa-0000-0000-0000-000000000001",
		},
		{
			name:  "malformed objectGUID falls through to nsUniqueId",
			attrs: map[string][][]byte{"objectGUID": one([]byte{1, 2, 3}), "nsUniqueId": one([]byte("66446001-1DD211B2-8B5ACF0A-F0E5D2B8"))},
			want:  "ldap:66446001-1dd211b2-8b5acf0a-f0e5d2b8",
		},
		{
			name:  "ipaUniqueID",
			attrs: map[string][][]byte{"ipaUniqueID": one([]byte("1c3e5a2e-9f4b-11ee-8c90-0242ac120002"))},
			want:  "ldap:1c3e5a2e-9f4b-11ee-8c90-0242ac120002",
		},
		{
			name:  "default attribute explicitly configured stays unscoped",
			attrs: map[string][][]byte{"objectGUID": one(guid)},
			cfg:   LDAPConfig{UniqueIDAttribute: "objectGUID", ProviderID: "p1"},
			want:  "ldap:00112233-4455-6677-8899-aabbccddeeff",
		},
		{
			name:  "blank value is no id",
			attrs: map[string][][]byte{"entryUUID": one([]byte("  "))},
			want:  "",
		},
		{
			name:  "no id attribute",
			attrs: map[string][][]byte{"mail": one([]byte("jdoe@example.org"))},
			want:  "",
		},
		{
			name:  "custom attribute scoped to the provider, as hex",
			attrs: map[string][][]byte{"employeeNumber": one([]byte("Ab-1")), "entryUUID": one([]byte("aaaaaaaa-0000-0000-0000-000000000001"))},
			cfg:   custom,
			want:  "ldap:p1:41622d31",
		},
		{
			name:  "custom value with a NUL byte",
			attrs: map[string][][]byte{"employeeNumber": one([]byte("a\x00b"))},
			cfg:   custom,
			want:  "ldap:p1:610062",
		},
		{
			name:  "configured attribute missing: no fallback to the defaults",
			attrs: map[string][][]byte{"entryUUID": one([]byte("aaaaaaaa-0000-0000-0000-000000000001"))},
			cfg:   custom,
			want:  "",
		},
		{
			name:  "value too long for external_id",
			attrs: map[string][][]byte{"employeeNumber": one([]byte(strings.Repeat("x", maxExternalIDLen/2)))},
			cfg:   custom,
			want:  "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := stableID(rawEntry(tc.attrs), tc.cfg)
			if err != nil || got != tc.want {
				t.Fatalf("stableID = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// Oracle: a custom value is encoded one way only, so a text value and a
// binary value that read alike under a text/hex mix ("01fffe" as text, the
// bytes 01 ff fe) get different ids.
func TestStableID_CustomEncodingDoesNotCollide(t *testing.T) {
	cfg := LDAPConfig{UniqueIDAttribute: "objectSid", ProviderID: "p1"}
	text, _ := stableID(rawEntry(map[string][][]byte{"objectSid": one([]byte("01fffe"))}), cfg)
	bin, _ := stableID(rawEntry(map[string][][]byte{"objectSid": one([]byte{0x01, 0xff, 0xfe})}), cfg)
	if text == "" || bin == "" || text == bin {
		t.Fatalf("text %q and binary %q must be distinct ids", text, bin)
	}
}

// Oracle: an attribute with two values names no single entry for good; the
// login is refused rather than one value picked.
func TestStableID_MultiValuedRefused(t *testing.T) {
	for _, cfg := range []LDAPConfig{{}, {UniqueIDAttribute: "employeeNumber", ProviderID: "p1"}} {
		attr := "entryUUID"
		if cfg.UniqueIDAttribute != "" {
			attr = cfg.UniqueIDAttribute
		}
		e := rawEntry(map[string][][]byte{attr: {[]byte("aaaaaaaa-0000-0000-0000-000000000001"), []byte("bbbbbbbb-0000-0000-0000-000000000002")}})
		if id, err := stableID(e, cfg); !errors.Is(err, errLDAPIDMultiValued) || id != "" {
			t.Fatalf("%s: got %q, %v; want errLDAPIDMultiValued", attr, id, err)
		}
	}
}

// Oracle: the search must ask for the id attributes (entryUUID is
// operational and only returned when named) — the configured one alone, else
// every default — and for every alias attribute the reconciliation reads.
func TestSearchAttributes(t *testing.T) {
	if got := (LDAPConfig{}).idAttributes(); strings.Join(got, ",") != "entryUUID,objectGUID,nsUniqueId,ipaUniqueID" {
		t.Fatalf("default id attributes = %v", got)
	}
	if got := (LDAPConfig{UniqueIDAttribute: "uidNumber"}).idAttributes(); len(got) != 1 || got[0] != "uidNumber" {
		t.Fatalf("configured id attributes = %v", got)
	}
	got := strings.Join(searchAttributes(DefaultLDAPIDAttributes), ",")
	for _, a := range append(append([]string{}, aliasAttributes...), DefaultLDAPIDAttributes...) {
		if !strings.Contains(","+got+",", ","+a+",") {
			t.Fatalf("search attributes %s lack %s", got, a)
		}
	}
	n := 0
	for _, a := range searchAttributes(DefaultLDAPIDAttributes) {
		if a == "cn" || a == "mail" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("search attributes %s repeat cn or mail", got)
	}
}

// Oracle (review): the aliases are every value of uid, mail,
// sAMAccountName and userPrincipalName, trimmed, each exact value once —
// letter case is left to the database — and not cn (not unique).
func TestEntryAliases(t *testing.T) {
	e := rawEntry(map[string][][]byte{
		"uid":               one([]byte("jdoe")),
		"mail":              {[]byte("jdoe@uni.example"), []byte(" jdoe@uni.example "), []byte("JDoe@Uni.Example")},
		"userPrincipalName": one([]byte("JDOE")),
		"cn":                one([]byte("Jane Doe")),
		"sn":                one([]byte("Doe")),
	})
	got := entryAliases(e)
	if strings.Join(got, "|") != "jdoe|jdoe@uni.example|JDoe@Uni.Example|JDOE" {
		t.Fatalf("aliases = %v", got)
	}
	many := make([][]byte, maxAliases+5)
	for i := range many {
		many[i] = []byte(strings.Repeat("m", i+1))
	}
	if got := entryAliases(rawEntry(map[string][][]byte{"mail": many})); len(got) != len(many) {
		t.Fatalf("aliases were cut to %d of %d", len(got), len(many))
	}
}

func TestIsLDAPExternalID(t *testing.T) {
	if !IsLDAPExternalID("ldap:abc") || IsLDAPExternalID("abc") || IsLDAPExternalID("LDAP:abc") {
		t.Fatal("IsLDAPExternalID must match exactly the ldap: prefix")
	}
}
