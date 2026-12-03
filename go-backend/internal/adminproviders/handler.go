// Package adminproviders provides CRUD handlers for the auth_providers table.
// All endpoints require admin role — enforced by middleware registered in main.go.
package adminproviders

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/store"
)

// AuthProviderRow holds a full auth_provider record from the database.
type AuthProviderRow struct {
	ID        string          `json:"id" db:"id"`
	Type      string          `json:"type" db:"type"`
	Name      string          `json:"name" db:"name"`
	Config    json.RawMessage `json:"config" db:"config"`
	IsActive  bool            `json:"isActive" db:"is_active"`
	CreatedAt time.Time       `json:"createdAt" db:"created_at"`
}

// sensitiveConfigKeys lists JSON keys in auth provider configs that contain secrets.
var sensitiveConfigKeys = map[string]bool{
	"bindCredentials": true,
	"clientSecret":    true,
}

// maskProviderConfig redacts sensitive fields in the config JSON before returning to clients.
func maskProviderConfig(row *AuthProviderRow) {
	if row == nil || len(row.Config) == 0 {
		return
	}
	var cfg map[string]any
	if err := json.Unmarshal(row.Config, &cfg); err != nil {
		return
	}
	for key := range sensitiveConfigKeys {
		if v, ok := cfg[key]; ok {
			if s, isStr := v.(string); isStr && len(s) > 0 {
				cfg[key] = "********"
			}
		}
	}
	masked, err := json.Marshal(cfg)
	if err != nil {
		return
	}
	row.Config = masked
}

// maskProviderConfigs applies masking to a slice of rows.
func maskProviderConfigs(rows []AuthProviderRow) {
	for i := range rows {
		maskProviderConfig(&rows[i])
	}
}

// AuthProviderCreate carries the fields for inserting a new auth provider.
type AuthProviderCreate struct {
	Type     string          `json:"type"`
	Name     string          `json:"name"`
	Config   json.RawMessage `json:"config"`
	IsActive *bool           `json:"isActive"`
}

// AuthProviderUpdate carries the fields for updating an existing auth provider.
// Only non-nil fields are applied.
type AuthProviderUpdate struct {
	Type     *string          `json:"type"`
	Name     *string          `json:"name"`
	Config   *json.RawMessage `json:"config"`
	IsActive *bool            `json:"isActive"`
}

// Store is the persistence interface used by the adminproviders handlers.
type Store interface {
	ListAuthProviders(ctx context.Context) ([]AuthProviderRow, error)
	GetAuthProvider(ctx context.Context, id string) (*AuthProviderRow, error)
	CreateAuthProvider(ctx context.Context, data AuthProviderCreate) (*AuthProviderRow, error)
	UpdateAuthProvider(ctx context.Context, id string, data AuthProviderUpdate) (*AuthProviderRow, error)
	DeleteAuthProvider(ctx context.Context, id string) error
	// HasLDAPScopedUsers reports whether any user holds an id scoped to the
	// LDAP provider (external_id "ldap:<providerID>:…").
	HasLDAPScopedUsers(ctx context.Context, providerID string) (bool, error)
	LogAuditAction(ctx context.Context, operatorID, action, targetType, targetID string, diff any) error
}

// operatorID extracts the authenticated admin's user ID from the request
// context for audit-log attribution. Empty when unauthenticated, which cannot
// happen behind the admin middleware.
func operatorID(r *http.Request) string {
	claims := auth.UserFromContext(r.Context())
	if claims == nil {
		return ""
	}
	return claims.ID
}

// providerSecretMask is the placeholder maskProviderConfig substitutes for
// sensitive values before returning configs to clients. When a create/update
// submits this exact value we treat it as "unchanged" and preserve the stored
// secret rather than persisting the mask.
const providerSecretMask = "********"

// Handler holds the dependencies for the auth provider endpoints.
type Handler struct {
	store               Store
	wrapSecret          ProviderSecretWrapper
	checkOIDCConflict   OIDCConflictChecker
	invalidateOIDCCache func(providerID string)
}

// NewHandler creates a new Handler backed by store.
func NewHandler(store Store) *Handler {
	return &Handler{store: store}
}

// WithOIDCHooks wires the OIDC-specific helpers. The handler still works
// without them (LDAP-only deployments), but OIDC create/update needs them to
// enforce single-active and to encrypt clientSecret at rest.
func (h *Handler) WithOIDCHooks(wrap ProviderSecretWrapper, conflict OIDCConflictChecker, invalidate func(string)) *Handler {
	h.wrapSecret = wrap
	h.checkOIDCConflict = conflict
	h.invalidateOIDCCache = invalidate
	return h
}

// prepareOIDCConfig validates an OIDC config blob, encrypts clientSecret, and
// returns the rewritten JSON. Called on create/update before the row hits
// the DB. If the caller PATCHed without clientSecret (i.e. left the masked
// placeholder in the field), we preserve the existing encrypted value by
// returning a "skip" sentinel — see UpdateAuthProvider for the merge logic.
func (h *Handler) prepareOIDCConfig(raw json.RawMessage) (json.RawMessage, string, error) {
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, "", errors.New("config must be a valid JSON object")
	}
	for _, k := range []string{"issuerURL", "clientID", "redirectURI"} {
		v, ok := cfg[k]
		if !ok {
			return nil, "missing " + k, nil
		}
		s, isStr := v.(string)
		if !isStr || strings.TrimSpace(s) == "" {
			return nil, "missing " + k, nil
		}
	}
	if secretRaw, ok := cfg["clientSecret"]; ok {
		if secretStr, isStr := secretRaw.(string); isStr && secretStr != "" && secretStr != "********" {
			if h.wrapSecret == nil {
				return nil, "", errors.New("OIDC clientSecret cannot be stored: encryption helper not configured")
			}
			encrypted, err := h.wrapSecret(secretStr)
			if err != nil {
				return nil, "", fmt.Errorf("encrypt clientSecret: %w", err)
			}
			cfg["clientSecret"] = encrypted
		} else if secretStr == "********" {
			// Caller submitted the masked placeholder — strip it so the
			// existing encrypted value persists (handled by the update path).
			delete(cfg, "clientSecret")
		}
	}
	out, err := json.Marshal(cfg)
	if err != nil {
		return nil, "", err
	}
	return out, "", nil
}

// ldapAttributeName is an LDAP attribute name: a descriptor (RFC 4512
// keystring) without options. Numeric OIDs are refused: the login reads the
// value by the name it asked for, and a server answers with the descriptor.
var ldapAttributeName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)

// encryptedSecretPrefix marks a secret the ProviderSecretWrapper encrypted
// (authhandler's secretEncryptedPrefix; the login decrypts by it and passes
// any other value through as legacy plaintext).
const encryptedSecretPrefix = "enc:"

// credentialKeys are the secret config keys per provider type; validatedKeys
// are the keys the handlers check or encrypt. The login decodes the config
// into a struct, which matches keys in any letter case, so a key that only
// differs in case from one of these would slip past the checks.
var (
	credentialKeys = map[string]string{"ldap": "bindCredentials", "oidc": "clientSecret"}
	validatedKeys  = []string{"bindCredentials", "clientSecret", "uniqueIdAttribute"}
)

// checkConfigKeys returns why the config's top-level keys are refused, or ""
// when they are fine: a key given twice (in any letter case), a letter-case
// variant of a checked key, or the credential of the other protocol.
func checkConfigKeys(raw json.RawMessage, providerType string) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return "config must be a JSON object"
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return "config must be a JSON object"
		}
		key, _ := tok.(string)
		lower := strings.ToLower(key)
		if seen[lower] {
			return "duplicate key " + key
		}
		seen[lower] = true
		for _, k := range validatedKeys {
			if key != k && strings.EqualFold(key, k) {
				return "key " + key + " must be spelled " + k
			}
		}
		_, known := credentialKeys[providerType]
		for typ, k := range credentialKeys {
			if known && typ != providerType && strings.EqualFold(key, k) {
				return k + " does not belong to a " + providerType + " provider"
			}
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return "config must be a JSON object"
		}
	}
	return ""
}

// ldapIDAttribute returns a stored or submitted LDAP config's
// uniqueIdAttribute, trimmed ("" = the defaults).
func ldapIDAttribute(cfg json.RawMessage) string {
	var c struct {
		UniqueIDAttribute string `json:"uniqueIdAttribute"`
	}
	_ = json.Unmarshal(cfg, &c)
	return strings.TrimSpace(c.UniqueIDAttribute)
}

// errResponseWritten tells a caller that the helper answered the request.
var errResponseWritten = errors.New("response written")

// writeLDAPConfig prepares an LDAP config for storing into *out, or answers
// the request (400 or 500) and returns errResponseWritten.
func (h *Handler) writeLDAPConfig(w http.ResponseWriter, r *http.Request, raw, existing json.RawMessage, out **json.RawMessage) error {
	prepared, badField, err := h.prepareLDAPConfig(raw, existing)
	if err != nil {
		httputil.WriteInternalErrorCtx(r.Context(), w, err)
		return errResponseWritten
	}
	if badField != "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "LDAP config: "+badField)
		return errResponseWritten
	}
	*out = &prepared
	return nil
}

// prepareLDAPConfig checks uniqueIdAttribute and encrypts a newly supplied
// bindCredentials with the secret wrapper, or preserves the existing
// encrypted value when the caller submitted the masked placeholder (i.e.
// edited an LDAP provider without re-typing the password). existingConfig is
// the currently stored config JSON (nil on create). Returns the rewritten
// config to persist, or a non-empty badField naming what the caller got
// wrong.
func (h *Handler) prepareLDAPConfig(raw json.RawMessage, existingConfig json.RawMessage) (json.RawMessage, string, error) {
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, "", errors.New("config must be a valid JSON object")
	}

	// uniqueIdAttribute names the entry attribute that identifies a person
	// across aliases (empty = the login's defaults, see authhandler).
	const idKey = "uniqueIdAttribute"
	if v, ok := cfg[idKey]; ok {
		s, isStr := v.(string)
		s = strings.TrimSpace(s)
		switch {
		case !isStr && v != nil:
			return nil, "uniqueIdAttribute must be a string", nil
		case s == "":
			delete(cfg, idKey)
		case !ldapAttributeName.MatchString(s):
			return nil, "uniqueIdAttribute must be an attribute name (no OID, no options)", nil
		default:
			cfg[idKey] = s
		}
	}

	const key = "bindCredentials"
	v, ok := cfg[key]
	s, isStr := v.(string)
	switch {
	case ok && isStr && s == providerSecretMask:
		// Unchanged — carry the existing value forward so we never persist
		// the literal mask (which would break the LDAP service bind). A value
		// from before LDAP encryption is still plaintext: encrypt it now.
		prev, had := existingSensitiveValue(existingConfig, key)
		switch {
		case !had:
			delete(cfg, key)
		case strings.HasPrefix(prev, encryptedSecretPrefix):
			cfg[key] = prev
		default:
			if h.wrapSecret == nil {
				return nil, "", errors.New("LDAP bindCredentials cannot be stored: encryption helper not configured")
			}
			encrypted, err := h.wrapSecret(prev)
			if err != nil {
				return nil, "", fmt.Errorf("encrypt stored bindCredentials: %w", err)
			}
			cfg[key] = encrypted
		}
	case ok && isStr && s != "":
		// New plaintext secret — encrypt at rest.
		if h.wrapSecret == nil {
			return nil, "", errors.New("LDAP bindCredentials cannot be stored: encryption helper not configured")
		}
		encrypted, err := h.wrapSecret(s)
		if err != nil {
			return nil, "", fmt.Errorf("encrypt bindCredentials: %w", err)
		}
		cfg[key] = encrypted
	}

	out, err := json.Marshal(cfg)
	if err != nil {
		return nil, "", fmt.Errorf("encode LDAP config: %w", err)
	}
	return out, "", nil
}

// existingSensitiveValue extracts a (still-encrypted) sensitive field from a
// stored config JSON blob. Returns ("", false) when the blob is empty, invalid,
// or lacks a string value for key.
func existingSensitiveValue(existingConfig json.RawMessage, key string) (string, bool) {
	if len(existingConfig) == 0 {
		return "", false
	}
	var existing map[string]any
	if err := json.Unmarshal(existingConfig, &existing); err != nil {
		return "", false
	}
	if v, ok := existing[key]; ok {
		if s, isStr := v.(string); isStr && s != "" {
			return s, true
		}
	}
	return "", false
}

// validProviderTypes is the set of accepted provider type values.
var validProviderTypes = map[string]bool{
	"ldap":   true,
	"oidc":   true,
	"oauth2": true,
	"saml":   true,
}

// ProviderSecretWrapper encrypts clientSecret (and other sensitive fields)
// before they're persisted to auth_providers.config. Wired by main.go so the
// adminproviders package stays decoupled from the encryption helper that
// lives in authhandler.
type ProviderSecretWrapper func(plaintext string) (string, error)

// OIDCConflictChecker reports whether enabling/creating an OIDC provider with
// the given excludeID (empty on create) would create more than one active
// OIDC row. The handler enforces the single-active invariant up front.
type OIDCConflictChecker func(ctx context.Context, excludeID string) (bool, error)

// ListAuthProviders handles GET /api/admin/auth-providers.
func (h *Handler) ListAuthProviders(w http.ResponseWriter, r *http.Request) {
	providers, err := h.store.ListAuthProviders(r.Context())
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to list auth providers")
		return
	}
	maskProviderConfigs(providers)
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, providers)
}

// createBody is the expected JSON body for POST /api/admin/auth-providers.
type createBody struct {
	Type     string          `json:"type"`
	Name     string          `json:"name"`
	Config   json.RawMessage `json:"config"`
	IsActive *bool           `json:"isActive"`
}

// CreateAuthProvider handles POST /api/admin/auth-providers.
func (h *Handler) CreateAuthProvider(w http.ResponseWriter, r *http.Request) {
	var body createBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	// Validate name
	if len(body.Name) == 0 || len(body.Name) > 100 {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "name is required and must be 1-100 characters")
		return
	}

	// Validate type
	if !validProviderTypes[body.Type] {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "type must be one of: ldap, oidc, oauth2, saml")
		return
	}

	// Validate config: must be a non-empty, valid JSON object
	if len(body.Config) == 0 {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "config is required")
		return
	}
	var configObj map[string]any
	if err := json.Unmarshal(body.Config, &configObj); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "config must be a valid JSON object")
		return
	}
	if bad := checkConfigKeys(body.Config, body.Type); bad != "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "config: "+bad)
		return
	}

	cfgToStore := body.Config
	if body.Type == "oidc" {
		// Single-active invariant — refuse a 2nd active OIDC row.
		wantActive := body.IsActive == nil || *body.IsActive
		if wantActive && h.checkOIDCConflict != nil {
			conflict, err := h.checkOIDCConflict(r.Context(), "")
			if err != nil {
				httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to check OIDC conflict")
				return
			}
			if conflict {
				httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "an active OIDC provider already exists; deactivate it first or update the existing row")
				return
			}
		}
		prepared, badField, err := h.prepareOIDCConfig(body.Config)
		if err != nil {
			httputil.WriteInternalErrorCtx(r.Context(), w, err)
			return
		}
		if badField != "" {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "OIDC config: "+badField)
			return
		}
		cfgToStore = prepared
	} else if body.Type == "ldap" {
		prepared := &body.Config
		if err := h.writeLDAPConfig(w, r, body.Config, nil, &prepared); err != nil {
			return
		}
		cfgToStore = *prepared
	}

	created, err := h.store.CreateAuthProvider(r.Context(), AuthProviderCreate{
		Type:     body.Type,
		Name:     body.Name,
		Config:   cfgToStore,
		IsActive: body.IsActive,
	})
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to create auth provider")
		return
	}

	// Audit log — never include the config (it carries encrypted secrets).
	_ = h.store.LogAuditAction(r.Context(), operatorID(r), "auth_provider.create", "auth_provider", created.ID, map[string]any{"name": created.Name, "type": created.Type})

	maskProviderConfig(created)
	httputil.WriteJSONCtx(r.Context(), w, http.StatusCreated, created)
}

// updateBody is the expected JSON body for PATCH /api/admin/auth-providers/{id}.
type updateBody struct {
	Type     *string          `json:"type"`
	Name     *string          `json:"name"`
	Config   *json.RawMessage `json:"config"`
	IsActive *bool            `json:"isActive"`
}

// UpdateAuthProvider handles PATCH /api/admin/auth-providers/{id}.
func (h *Handler) UpdateAuthProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "missing id")
		return
	}

	var body updateBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	// Validate provided fields
	if body.Name != nil && (len(*body.Name) == 0 || len(*body.Name) > 100) {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "name must be 1-100 characters")
		return
	}
	if body.Type != nil && !validProviderTypes[*body.Type] {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "type must be one of: ldap, oidc, oauth2, saml")
		return
	}
	// A config write is checked by the provider's effective type: the
	// body's, else the stored row's.
	var existing *AuthProviderRow
	effectiveType := ""
	if body.Config != nil {
		var configObj map[string]any
		if err := json.Unmarshal(*body.Config, &configObj); err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "config must be a valid JSON object")
			return
		}
		var getErr error
		existing, getErr = h.store.GetAuthProvider(r.Context(), id)
		if getErr != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to load auth provider")
			return
		}
		if existing == nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "auth provider not found")
			return
		}
		effectiveType = existing.Type
		if body.Type != nil {
			effectiveType = *body.Type
		}
		if bad := checkConfigKeys(*body.Config, effectiveType); bad != "" {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "config: "+bad)
			return
		}
	}

	// OIDC-specific: enforce single-active and encrypt clientSecret on update.
	cfgForStore := body.Config
	isOIDCUpdate := (body.Type != nil && *body.Type == "oidc")
	if isOIDCUpdate {
		// We only know the existing type when body.Type is unset — for that
		// branch the conflict check is skipped (toggling is_active on a row
		// whose type is unchanged can't create a new conflict that wasn't
		// already there). For explicit type=oidc PATCHes we re-check.
		wantActive := body.IsActive == nil || *body.IsActive
		if wantActive && h.checkOIDCConflict != nil {
			conflict, err := h.checkOIDCConflict(r.Context(), id)
			if err != nil {
				httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to check OIDC conflict")
				return
			}
			if conflict {
				httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "another active OIDC provider already exists")
				return
			}
		}
		if body.Config != nil {
			prepared, badField, err := h.prepareOIDCConfig(*body.Config)
			if err != nil {
				httputil.WriteInternalErrorCtx(r.Context(), w, err)
				return
			}
			if badField != "" {
				httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "OIDC config: "+badField)
				return
			}
			cfgForStore = &prepared
		}
	}

	// LDAP-specific: validate, and encrypt a new bindCredentials or preserve
	// the stored one when the caller submitted the masked placeholder. Every
	// config write to an LDAP row goes through this, also a PATCH without
	// `type` (the stored row's type applies then).
	if body.Config != nil && effectiveType == "ldap" {
		if err := h.writeLDAPConfig(w, r, *body.Config, existing.Config, &cfgForStore); err != nil {
			return
		}
		// Accounts bound under this provider's custom id attribute hold ids
		// scoped to it (ldap:<provider id>:…); another attribute would make
		// every one of them unreachable. Their ids are cleared first
		// (docs/feature-reference.md), then the attribute can change.
		if old, next := ldapIDAttribute(existing.Config), ldapIDAttribute(*cfgForStore); existing.Type == "ldap" && !strings.EqualFold(old, next) {
			inUse, err := h.store.HasLDAPScopedUsers(r.Context(), id)
			if err != nil {
				httputil.WriteInternalErrorCtx(r.Context(), w, fmt.Errorf("check ldap-bound users: %w", err))
				return
			}
			if inUse {
				httputil.WriteCodedErrorCtx(r.Context(), w, http.StatusBadRequest, "ldap_id_attribute_in_use",
					"uniqueIdAttribute cannot change while accounts are bound under it; clear their ids first")
				return
			}
		}
	}

	updated, err := h.store.UpdateAuthProvider(r.Context(), id, AuthProviderUpdate{
		Type:     body.Type,
		Name:     body.Name,
		Config:   cfgForStore,
		IsActive: body.IsActive,
	})
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to update auth provider")
		return
	}
	if updated == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "auth provider not found")
		return
	}

	if h.invalidateOIDCCache != nil {
		h.invalidateOIDCCache(updated.ID)
	}

	// Audit log — never include the config (it carries encrypted secrets).
	_ = h.store.LogAuditAction(r.Context(), operatorID(r), "auth_provider.update", "auth_provider", updated.ID, map[string]any{"name": updated.Name, "type": updated.Type, "isActive": updated.IsActive})

	maskProviderConfig(updated)
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, updated)
}

// DeleteAuthProvider handles DELETE /api/admin/auth-providers/{id}.
func (h *Handler) DeleteAuthProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "missing id")
		return
	}

	if err := h.store.DeleteAuthProvider(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "auth provider not found")
			return
		}
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to delete auth provider")
		return
	}

	if h.invalidateOIDCCache != nil {
		h.invalidateOIDCCache(id)
	}

	_ = h.store.LogAuditAction(r.Context(), operatorID(r), "auth_provider.delete", "auth_provider", id, nil)

	w.WriteHeader(http.StatusNoContent)
}
