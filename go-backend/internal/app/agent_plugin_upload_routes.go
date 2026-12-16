package app

import (
	"net/http"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/middleware"
)

// pluginUploadChain admits system admins and then meters their zip uploads on
// a user-keyed budget: each request reads up to 8 MiB into memory and inflates it.
func (rc *routeCtx) pluginUploadChain(h http.HandlerFunc) http.Handler {
	limit := middleware.NewRedisRateLimiter(rc.infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 10, Window: time.Minute, Category: "agent_plugin_upload", Key: userRateKey,
	})
	return rc.authMw.Authenticate(rc.authMw.RequireRole(auth.RoleAdmin, auth.RoleSuperAdmin)(limit.Middleware(h)))
}

// isPluginRevisionUpload matches exactly POST /api/admin/agent-plugins/{id}/upload
// for isUploadExempt; the handler caps the body itself.
func isPluginRevisionUpload(path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/admin/agent-plugins/")
	id, tail, found := strings.Cut(rest, "/")
	return ok && found && id != "" && tail == "upload"
}
