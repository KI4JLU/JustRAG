package adminproviders_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/adminproviders"
)

// ---------------------------------------------------------------------------
// Mock store
// ---------------------------------------------------------------------------

type mockStore struct {
	listed  []adminproviders.AuthProviderRow
	fetched *adminproviders.AuthProviderRow
	created *adminproviders.AuthProviderRow
	updated *adminproviders.AuthProviderRow
	err     error

	// lastCreate / lastUpdate capture what the handler asked the store to
	// persist so tests can assert on the (post-encryption) config.
	lastCreate *adminproviders.AuthProviderCreate
	lastUpdate *adminproviders.AuthProviderUpdate

	// scopedUsers is HasLDAPScopedUsers' answer; scopedChecked records the
	// provider ids it was asked about.
	scopedUsers   bool
	scopedChecked []string
}

var _ adminproviders.Store = (*mockStore)(nil)

func (m *mockStore) ListAuthProviders(_ context.Context) ([]adminproviders.AuthProviderRow, error) {
	return m.listed, m.err
}

func (m *mockStore) GetAuthProvider(_ context.Context, _ string) (*adminproviders.AuthProviderRow, error) {
	return m.fetched, m.err
}

func (m *mockStore) CreateAuthProvider(_ context.Context, data adminproviders.AuthProviderCreate) (*adminproviders.AuthProviderRow, error) {
	m.lastCreate = &data
	return m.created, m.err
}

func (m *mockStore) UpdateAuthProvider(_ context.Context, _ string, data adminproviders.AuthProviderUpdate) (*adminproviders.AuthProviderRow, error) {
	m.lastUpdate = &data
	return m.updated, m.err
}

func (m *mockStore) DeleteAuthProvider(_ context.Context, _ string) error {
	return m.err
}

func (m *mockStore) HasLDAPScopedUsers(_ context.Context, providerID string) (bool, error) {
	m.scopedChecked = append(m.scopedChecked, providerID)
	return m.scopedUsers, nil
}

func (m *mockStore) LogAuditAction(_ context.Context, _, _, _, _ string, _ any) error {
	return nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func makeProvider(id, typ, name string) adminproviders.AuthProviderRow {
	return adminproviders.AuthProviderRow{
		ID:        id,
		Type:      typ,
		Name:      name,
		Config:    json.RawMessage(`{"host":"ldap.example.com"}`),
		IsActive:  true,
		CreatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

// ---------------------------------------------------------------------------
// Tests: ListAuthProviders
// ---------------------------------------------------------------------------

func TestListAuthProviders_ReturnsArray(t *testing.T) {
	provider := makeProvider("provider-1", "ldap", "Corporate LDAP")
	store := &mockStore{listed: []adminproviders.AuthProviderRow{provider}}
	h := adminproviders.NewHandler(store)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/auth-providers", nil)
	rr := httptest.NewRecorder()

	h.ListAuthProviders(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}

	var body []map[string]any
	if err := json.NewDecoder(rr.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("expected 1 provider, got %d", len(body))
	}
	if body[0]["id"] != "provider-1" {
		t.Errorf("expected id=provider-1, got %v", body[0]["id"])
	}
	if body[0]["type"] != "ldap" {
		t.Errorf("expected type=ldap, got %v", body[0]["type"])
	}
}

// ---------------------------------------------------------------------------
// Tests: CreateAuthProvider
// ---------------------------------------------------------------------------

func TestCreateAuthProvider_Valid_Returns201(t *testing.T) {
	provider := makeProvider("new-id", "oauth2", "Google OAuth")
	store := &mockStore{created: &provider}
	h := adminproviders.NewHandler(store)

	bodyJSON := `{"type":"oauth2","name":"Google OAuth","config":{"client_id":"abc123"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/admin/auth-providers", bytes.NewBufferString(bodyJSON))
	rr := httptest.NewRecorder()

	h.CreateAuthProvider(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}

	var body map[string]any
	if err := json.NewDecoder(rr.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if body["id"] != "new-id" {
		t.Errorf("expected id=new-id, got %v", body["id"])
	}
}

func TestCreateAuthProvider_MissingName_Returns400(t *testing.T) {
	store := &mockStore{}
	h := adminproviders.NewHandler(store)

	bodyJSON := `{"type":"ldap","config":{"host":"ldap.example.com"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/admin/auth-providers", bytes.NewBufferString(bodyJSON))
	rr := httptest.NewRecorder()

	h.CreateAuthProvider(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}

	var body map[string]any
	if err := json.NewDecoder(rr.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if body["error"] == nil {
		t.Error("expected error field in response")
	}
}

func TestCreateAuthProvider_InvalidType_Returns400(t *testing.T) {
	store := &mockStore{}
	h := adminproviders.NewHandler(store)

	bodyJSON := `{"type":"unknown","name":"Test","config":{"host":"example.com"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/admin/auth-providers", bytes.NewBufferString(bodyJSON))
	rr := httptest.NewRecorder()

	h.CreateAuthProvider(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}

	var body map[string]any
	if err := json.NewDecoder(rr.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if body["error"] == nil {
		t.Error("expected error field in response")
	}
}

// ---------------------------------------------------------------------------
// Tests: LDAP bindCredentials encryption (M2)
// ---------------------------------------------------------------------------

// fakeWrap is a stand-in for the AES secret wrapper. The real round-trip is
// covered by authhandler/secrets_test.go; here we only need to observe that
// the handler routes the value through the wrapper.
func fakeWrap(plaintext string) (string, error) { return "enc:" + plaintext, nil }

// bindCreds pulls the bindCredentials field out of a stored config blob.
func bindCreds(t *testing.T, cfg json.RawMessage) (string, bool) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(cfg, &m); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	v, ok := m["bindCredentials"].(string)
	return v, ok
}

func TestCreateLDAPProvider_EncryptsBindCredentials(t *testing.T) {
	provider := makeProvider("ldap-1", "ldap", "Corp LDAP")
	store := &mockStore{created: &provider}
	h := adminproviders.NewHandler(store).WithOIDCHooks(fakeWrap, nil, nil)

	bodyJSON := `{"type":"ldap","name":"Corp LDAP","config":{"url":"ldap://x","bindCredentials":"s3cr3t"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/admin/auth-providers", bytes.NewBufferString(bodyJSON))
	rr := httptest.NewRecorder()

	h.CreateAuthProvider(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.lastCreate == nil {
		t.Fatal("store.CreateAuthProvider was not called")
	}
	got, ok := bindCreds(t, store.lastCreate.Config)
	if !ok {
		t.Fatal("bindCredentials missing from stored config")
	}
	if got != "enc:s3cr3t" {
		t.Errorf("expected encrypted bindCredentials, got %q", got)
	}
}

func TestUpdateLDAPProvider_PreservesMaskedBindCredentials(t *testing.T) {
	existing := makeProvider("ldap-1", "ldap", "Corp LDAP")
	existing.Config = json.RawMessage(`{"url":"ldap://x","bindCredentials":"enc:original"}`)
	updated := existing
	store := &mockStore{fetched: &existing, updated: &updated}
	h := adminproviders.NewHandler(store).WithOIDCHooks(fakeWrap, nil, nil)

	// Admin edits the URL but leaves the masked password untouched.
	bodyJSON := `{"type":"ldap","config":{"url":"ldap://y","bindCredentials":"********"}}`
	req := httptest.NewRequest(http.MethodPatch, "/api/admin/auth-providers/ldap-1", bytes.NewBufferString(bodyJSON))
	req.SetPathValue("id", "ldap-1")
	rr := httptest.NewRecorder()

	h.UpdateAuthProvider(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.lastUpdate == nil || store.lastUpdate.Config == nil {
		t.Fatal("store.UpdateAuthProvider was not called with a config")
	}
	got, ok := bindCreds(t, *store.lastUpdate.Config)
	if !ok {
		t.Fatal("bindCredentials missing from stored config")
	}
	if got != "enc:original" {
		t.Errorf("expected preserved encrypted value, got %q", got)
	}
}

func TestUpdateLDAPProvider_EncryptsNewBindCredentials(t *testing.T) {
	existing := makeProvider("ldap-1", "ldap", "Corp LDAP")
	existing.Config = json.RawMessage(`{"url":"ldap://x","bindCredentials":"enc:original"}`)
	updated := existing
	store := &mockStore{fetched: &existing, updated: &updated}
	h := adminproviders.NewHandler(store).WithOIDCHooks(fakeWrap, nil, nil)

	bodyJSON := `{"type":"ldap","config":{"url":"ldap://x","bindCredentials":"rotated"}}`
	req := httptest.NewRequest(http.MethodPatch, "/api/admin/auth-providers/ldap-1", bytes.NewBufferString(bodyJSON))
	req.SetPathValue("id", "ldap-1")
	rr := httptest.NewRecorder()

	h.UpdateAuthProvider(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	got, ok := bindCreds(t, *store.lastUpdate.Config)
	if !ok {
		t.Fatal("bindCredentials missing from stored config")
	}
	if got != "enc:rotated" {
		t.Errorf("expected newly encrypted value, got %q", got)
	}
}

// Oracle: uniqueIdAttribute is an LDAP attribute name (a descriptor; no
// numeric OID, no options). A valid one is stored trimmed, an empty one is
// dropped (the login's defaults apply), anything else is a 400 that stores
// nothing.
func TestLDAPProvider_UniqueIDAttribute(t *testing.T) {
	cases := []struct {
		name    string
		value   string // JSON value
		status  int
		stored  string
		present bool
	}{
		{"descriptor", `" entryUUID "`, http.StatusCreated, "entryUUID", true},
		{"numeric oid", `"1.3.6.1.1.16.4"`, http.StatusBadRequest, "", false},
		{"empty", `""`, http.StatusCreated, "", false},
		{"null", `null`, http.StatusCreated, "", false},
		{"with option", `"objectGUID;binary"`, http.StatusBadRequest, "", false},
		{"filter text", `"(uid=*)"`, http.StatusBadRequest, "", false},
		{"not a string", `42`, http.StatusBadRequest, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := makeProvider("ldap-1", "ldap", "Corp LDAP")
			store := &mockStore{created: &provider}
			h := adminproviders.NewHandler(store).WithOIDCHooks(fakeWrap, nil, nil)
			body := `{"type":"ldap","name":"Corp LDAP","config":{"url":"ldap://x","uniqueIdAttribute":` + tc.value + `}}`
			rr := httptest.NewRecorder()
			h.CreateAuthProvider(rr, httptest.NewRequest(http.MethodPost, "/api/admin/auth-providers", bytes.NewBufferString(body)))
			if rr.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.status, rr.Body.String())
			}
			if tc.status != http.StatusCreated {
				if store.lastCreate != nil {
					t.Fatal("a refused config must not be stored")
				}
				return
			}
			var cfg map[string]any
			if err := json.Unmarshal(store.lastCreate.Config, &cfg); err != nil {
				t.Fatalf("unmarshal stored config: %v", err)
			}
			v, ok := cfg["uniqueIdAttribute"]
			if ok != tc.present || (ok && v != tc.stored) {
				t.Fatalf("stored uniqueIdAttribute = %v (present %v), want %q (present %v)", v, ok, tc.stored, tc.present)
			}
		})
	}
}

// Oracle: a PATCH that omits `type` still writes an LDAP row's config, so
// the stored row's type decides — the config is validated and a new
// bindCredentials encrypted exactly as with `type: "ldap"`.
func TestUpdateLDAPProvider_WithoutType(t *testing.T) {
	cases := []struct {
		name   string
		config string
		status int
		creds  string
	}{
		{"encrypts", `{"url":"ldap://x","bindCredentials":"rotated"}`, http.StatusOK, "enc:rotated"},
		{"keeps masked", `{"url":"ldap://x","bindCredentials":"********"}`, http.StatusOK, "enc:original"},
		{"validates", `{"url":"ldap://x","uniqueIdAttribute":"objectGUID;binary"}`, http.StatusBadRequest, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			existing := makeProvider("ldap-1", "ldap", "Corp LDAP")
			existing.Config = json.RawMessage(`{"url":"ldap://x","bindCredentials":"enc:original"}`)
			updated := existing
			store := &mockStore{fetched: &existing, updated: &updated}
			h := adminproviders.NewHandler(store).WithOIDCHooks(fakeWrap, nil, nil)

			req := httptest.NewRequest(http.MethodPatch, "/api/admin/auth-providers/ldap-1",
				bytes.NewBufferString(`{"config":`+tc.config+`}`))
			req.SetPathValue("id", "ldap-1")
			rr := httptest.NewRecorder()
			h.UpdateAuthProvider(rr, req)

			if rr.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.status, rr.Body.String())
			}
			if tc.status != http.StatusOK {
				if store.lastUpdate != nil {
					t.Fatal("a refused config must not be stored")
				}
				return
			}
			got, ok := bindCreds(t, *store.lastUpdate.Config)
			if !ok || got != tc.creds {
				t.Fatalf("stored bindCredentials = %q, want %q", got, tc.creds)
			}
		})
	}
}

// patchLDAP sends PATCH /api/admin/auth-providers/ldap-1 with body against a
// stored LDAP row with storedConfig.
func patchLDAP(t *testing.T, store *mockStore, storedConfig, body string) *httptest.ResponseRecorder {
	t.Helper()
	existing := makeProvider("ldap-1", "ldap", "Corp LDAP")
	existing.Config = json.RawMessage(storedConfig)
	updated := existing
	store.fetched, store.updated = &existing, &updated
	h := adminproviders.NewHandler(store).WithOIDCHooks(fakeWrap, nil, nil)
	req := httptest.NewRequest(http.MethodPatch, "/api/admin/auth-providers/ldap-1", bytes.NewBufferString(body))
	req.SetPathValue("id", "ldap-1")
	rr := httptest.NewRecorder()
	h.UpdateAuthProvider(rr, req)
	return rr
}

// Oracle (review): accounts bound under a custom id attribute hold ids
// scoped to the provider; changing the attribute (to another one or back to
// the defaults) while any exist would lock them all out, so it is refused
// with 400 ldap_id_attribute_in_use. Without such accounts, and when
// switching from the defaults to a custom attribute (old ids are unscoped),
// the change is saved.
func TestUpdateLDAPProvider_IDAttributeChange(t *testing.T) {
	cases := []struct {
		name        string
		stored, now string
		scopedUsers bool
		status      int
		code        string
	}{
		{"custom to custom, accounts bound", "employeeNumber", "uidNumber", true, http.StatusBadRequest, "ldap_id_attribute_in_use"},
		{"custom to defaults, accounts bound", "employeeNumber", "", true, http.StatusBadRequest, "ldap_id_attribute_in_use"},
		{"custom to custom, none bound", "employeeNumber", "uidNumber", false, http.StatusOK, ""},
		{"defaults to custom", "", "employeeNumber", false, http.StatusOK, ""},
		{"same attribute, other letter case", "employeeNumber", "EmployeeNumber", true, http.StatusOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &mockStore{scopedUsers: tc.scopedUsers}
			stored := `{"url":"ldap://x","uniqueIdAttribute":"` + tc.stored + `"}`
			rr := patchLDAP(t, store, stored, `{"type":"ldap","config":{"url":"ldap://x","uniqueIdAttribute":"`+tc.now+`"}}`)
			if rr.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.status, rr.Body.String())
			}
			var body struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(rr.Body.Bytes(), &body)
			if body.Code != tc.code {
				t.Fatalf("code = %q, want %q", body.Code, tc.code)
			}
			if tc.status != http.StatusOK && store.lastUpdate != nil {
				t.Fatal("a refused change must not be stored")
			}
		})
	}
}

// Oracle (review): re-saving an LDAP row whose bind password is still the
// plaintext from before encryption (the form sends the mask) stores it
// encrypted; an encrypted one is kept as it is.
func TestUpdateLDAPProvider_EncryptsLegacyPlaintext(t *testing.T) {
	for stored, want := range map[string]string{"legacy-plain": "enc:legacy-plain", "enc:already": "enc:already"} {
		store := &mockStore{}
		rr := patchLDAP(t, store, `{"url":"ldap://x","bindCredentials":"`+stored+`"}`,
			`{"type":"ldap","config":{"url":"ldap://x","bindCredentials":"********"}}`)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rr.Code, rr.Body.String())
		}
		if got, _ := bindCreds(t, *store.lastUpdate.Config); got != want {
			t.Fatalf("stored %q → %q, want %q", stored, got, want)
		}
	}
}

// Oracle (review): the login decodes the config into a struct that matches
// keys in any letter case, so a duplicate key, a letter-case variant of a
// checked key, or the other protocol's credential would bypass validation or
// encryption: each is refused with 400 and nothing is stored.
func TestProviderConfig_RefusesAmbiguousKeys(t *testing.T) {
	cases := []struct{ name, typ, config string }{
		{"duplicate key", "ldap", `{"url":"ldap://x","bindCredentials":"a","bindCredentials":"b"}`},
		{"case variant of a credential", "ldap", `{"url":"ldap://x","BindCredentials":"plain"}`},
		{"case variant of the id attribute", "ldap", `{"url":"ldap://x","UniqueIdAttribute":"x;binary"}`},
		{"case-insensitive duplicate", "ldap", `{"url":"ldap://x","URL":"ldap://y"}`},
		{"oidc secret on ldap", "ldap", `{"url":"ldap://x","clientSecret":"s"}`},
		{"ldap secret on oidc", "oidc", `{"issuerURL":"https://idp","clientID":"c","redirectURI":"https://app/cb","bindCredentials":"s"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := makeProvider("p-1", tc.typ, "P")
			store := &mockStore{created: &provider}
			h := adminproviders.NewHandler(store).WithOIDCHooks(fakeWrap, nil, nil)
			body := `{"type":"` + tc.typ + `","name":"P","config":` + tc.config + `}`
			rr := httptest.NewRecorder()
			h.CreateAuthProvider(rr, httptest.NewRequest(http.MethodPost, "/api/admin/auth-providers", bytes.NewBufferString(body)))
			if rr.Code != http.StatusBadRequest || store.lastCreate != nil {
				t.Fatalf("create: status %d, stored %v; want 400 and nothing stored", rr.Code, store.lastCreate != nil)
			}
		})
	}
	t.Run("patch without type, by the stored type", func(t *testing.T) {
		store := &mockStore{}
		rr := patchLDAP(t, store, `{"url":"ldap://x"}`, `{"config":{"url":"ldap://x","ClientSecret":"s"}}`)
		if rr.Code != http.StatusBadRequest || store.lastUpdate != nil {
			t.Fatalf("patch: status %d; want 400 and nothing stored", rr.Code)
		}
	})
}

// ---------------------------------------------------------------------------
// Tests: DeleteAuthProvider
// ---------------------------------------------------------------------------

func TestDeleteAuthProvider_Returns204(t *testing.T) {
	store := &mockStore{err: nil}
	h := adminproviders.NewHandler(store)

	req := httptest.NewRequest(http.MethodDelete, "/api/admin/auth-providers/provider-1", nil)
	req.SetPathValue("id", "provider-1")
	rr := httptest.NewRecorder()

	h.DeleteAuthProvider(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rr.Code, rr.Body.String())
	}
}
