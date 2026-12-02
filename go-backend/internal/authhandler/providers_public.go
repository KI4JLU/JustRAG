package authhandler

import (
	"net/http"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/logctx"
)

// publicProvider is the no-secret projection of an auth_providers row returned
// to unauthenticated clients so the login form can decide which buttons to
// render (e.g. "Sign in with SSO" for OIDC).
type publicProvider struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Name string `json:"name"`
}

// publicProvidersResponse is the public auth-config projection consumed by the
// login page. localAuthEnabled is the local-login switch (admin setting,
// overridden by the deprecated DISABLE_LOCAL_AUTH env var) so the page knows
// whether to render the username/password form; localAuthEnvOverride tells
// the admin panel that the env var holds the switch off.
type publicProvidersResponse struct {
	Providers            []publicProvider `json:"providers"`
	LocalAuthEnabled     bool             `json:"localAuthEnabled"`
	LocalAuthEnvOverride bool             `json:"localAuthEnvOverride"`
}

// ListPublicProviders handles GET /api/auth/providers. No auth required; the
// response intentionally excludes the config JSONB so client_secret and
// bindCredentials can't leak.
func (h *Handler) ListPublicProviders(w http.ResponseWriter, r *http.Request) {
	rows, err := h.store.GetActiveAuthProviders(r.Context())
	if err != nil {
		logctx.From(r.Context()).Error("list public providers", "err", err)
		httputil.WriteJSONCtx(r.Context(), w, http.StatusInternalServerError, map[string]string{"error": "Internal server error"})
		return
	}
	out := make([]publicProvider, 0, len(rows))
	for _, p := range rows {
		out = append(out, publicProvider{ID: p.ID, Type: p.Type, Name: p.Name})
	}
	// An unreadable switch hides the local form (fail closed, as the login
	// handler refuses local logins then) but keeps the SSO and LDAP buttons.
	localOn, err := localauth.Enabled(r.Context(), h.config)
	if err != nil {
		logctx.From(r.Context()).Error("list public providers: local-login switch", "err", err)
		localOn = false
	}
	resp := publicProvidersResponse{
		Providers:            out,
		LocalAuthEnabled:     localOn,
		LocalAuthEnvOverride: localauth.EnvDisabled(),
	}
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, resp)
}
