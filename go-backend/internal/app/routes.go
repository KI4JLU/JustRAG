package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hibiken/asynq"
	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/adminagentmetrics"
	"github.com/justrag/go-backend/internal/adminconfigs"
	"github.com/justrag/go-backend/internal/admineval"
	"github.com/justrag/go-backend/internal/adminfeedback"
	"github.com/justrag/go-backend/internal/adminglobalkbs"
	"github.com/justrag/go-backend/internal/adminkboverview"
	"github.com/justrag/go-backend/internal/adminmaintenance"
	"github.com/justrag/go-backend/internal/adminmcp"
	"github.com/justrag/go-backend/internal/adminproviders"
	"github.com/justrag/go-backend/internal/adminusers"
	"github.com/justrag/go-backend/internal/agentresults"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/analytics"
	"github.com/justrag/go-backend/internal/apidocs"
	"github.com/justrag/go-backend/internal/apikeyauth"
	"github.com/justrag/go-backend/internal/apikeys"
	"github.com/justrag/go-backend/internal/auditlogs"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/canonicalize"
	"github.com/justrag/go-backend/internal/cascade"
	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/chatattach"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/community"
	"github.com/justrag/go-backend/internal/config"
	"github.com/justrag/go-backend/internal/confluence"
	"github.com/justrag/go-backend/internal/contentgen"
	"github.com/justrag/go-backend/internal/crawler"
	"github.com/justrag/go-backend/internal/eval"
	"github.com/justrag/go-backend/internal/feedback"
	"github.com/justrag/go-backend/internal/fetcher"
	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/gencontent"
	"github.com/justrag/go-backend/internal/gitrepo"
	"github.com/justrag/go-backend/internal/globalsearch"
	"github.com/justrag/go-backend/internal/health"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/kb"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbassistant"
	"github.com/justrag/go-backend/internal/kbbehavior"
	"github.com/justrag/go-backend/internal/kbcatalog"
	"github.com/justrag/go-backend/internal/kbcategories"
	"github.com/justrag/go-backend/internal/kbconfig"
	"github.com/justrag/go-backend/internal/kbfeedback"
	"github.com/justrag/go-backend/internal/kbfilters"
	"github.com/justrag/go-backend/internal/kbinvites"
	"github.com/justrag/go-backend/internal/kbmembers"
	"github.com/justrag/go-backend/internal/kbstartpage"
	"github.com/justrag/go-backend/internal/kbvisibility"
	"github.com/justrag/go-backend/internal/kg"
	"github.com/justrag/go-backend/internal/kgevents"
	"github.com/justrag/go-backend/internal/kggraph"
	"github.com/justrag/go-backend/internal/libfacts"
	"github.com/justrag/go-backend/internal/libscreen"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/longmem"
	"github.com/justrag/go-backend/internal/mailer"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/mcp/builtin"
	"github.com/justrag/go-backend/internal/mcpserver"
	memorypkg "github.com/justrag/go-backend/internal/memory"
	"github.com/justrag/go-backend/internal/middleware"
	"github.com/justrag/go-backend/internal/misc"
	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/openaicompat"
	"github.com/justrag/go-backend/internal/owuicompat"
	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/parser/docling"
	"github.com/justrag/go-backend/internal/pipeline"
	"github.com/justrag/go-backend/internal/policyaccept"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/proxy"
	"github.com/justrag/go-backend/internal/publicapi"
	"github.com/justrag/go-backend/internal/publicconfigs"
	"github.com/justrag/go-backend/internal/recencylister"
	"github.com/justrag/go-backend/internal/research"
	"github.com/justrag/go-backend/internal/rss"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/sessionmem"
	"github.com/justrag/go-backend/internal/siteconfig"
	"github.com/justrag/go-backend/internal/sserelay"
	"github.com/justrag/go-backend/internal/systemhealth"
	"github.com/justrag/go-backend/internal/tabular"
	"github.com/justrag/go-backend/internal/tabular/rematerialize"
	"github.com/justrag/go-backend/internal/tabular/sqlexec"
	"github.com/justrag/go-backend/internal/usage"
	"github.com/justrag/go-backend/internal/userfiles"
	"github.com/justrag/go-backend/internal/users"
	"github.com/justrag/go-backend/internal/vector"
	"github.com/justrag/go-backend/internal/websearch"
)

// routeCtx holds shared dependencies used across route registration functions.
type routeCtx struct {
	// notify turns domain events (shares, the system notice) into
	// notifications; set before the route groups register.
	notify *notifications.Producers
	// feedbackHandler serves the group feedback routes; set by
	// registerPublicationRoutes before the chat routes install its hook.
	feedbackHandler *kbfeedback.Handler
	mux             *http.ServeMux
	infra           *serverInfra
	cfg             *config.Config
	authMw          *auth.Middleware
	kbMw            *kbaccess.Middleware
	kbAccessStore   *kbaccess.PGStore
	aiResolver      *ai.ConfigResolver
	searchService   *vector.SearchService
	chatStore       *chat.PGStore
	filesStore      *files.PGStore
	filesHandler    *files.Handler
	libraryIngester *userfiles.Ingester
	genContentStore *gencontent.PGStore
	chunkService    *vector.ChunkService
	cascadeDeleter  *cascade.Deleter
	kbStore         *kb.PGStore
	sharedFetcher   *fetcher.Fetcher
	asynqInspector  *asynq.Inspector
	// agentDecisionStore is the Phase 1 §1.4 agent_decisions persistence
	// shared between the admin metrics handler (read path) and the chat
	// handler (fire-and-forget write path). Constructed in setupRoutes
	// before any register* call so registration order is not load-bearing.
	agentDecisionStore *adminagentmetrics.PgStore

	// kgStore is the AP-C3 / AP-C4 read-side KG store. Shared
	// between the graph_search MCP tool, the chat handler's AP-C4
	// router heuristic, the graph overview handler (kggraph), and
	// the KG file-eventer hook. *kg.PgStore satisfies both kg.Store
	// and kggraph.Store so we store the concrete pointer.
	kgStore *kg.PgStore

	// kgGraphHandler is the KB mind-map HTTP handler. Stored here so
	// registerResearchRoutes can inject the SSE relay after it is
	// constructed in registerKBRoutes.
	kgGraphHandler *kggraph.Handler

	// feedbackReader aggregates per-chunk feedback signals from the main
	// DB. Shared between the server-side SearchService (retrieval boost,
	// gated by chat_feedback_boost_enabled) and the admin review endpoint
	// (GET /api/admin/feedback/chunks).
	feedbackReader *feedback.Reader

	// Middleware chains
	superadminChain func(http.HandlerFunc) http.Handler
	adminChain      func(http.HandlerFunc) http.Handler
	kbViewChain     func(http.HandlerFunc) http.Handler
	// kbUseChain also requires joining when the only access is public view.
	// It admits a request that previews a role
	// (kbaccess.PreviewRoleHeader) even when it writes. For the routes that
	// use a KB without changing it — chat, generate, export, research — so a
	// previewing admin can ask questions as the previewed role. Every other
	// KB chain refuses a preview anything but reads.
	kbUseChain      func(http.HandlerFunc) http.Handler
	kbEditChain     func(http.HandlerFunc) http.Handler
	kbAdminChain    func(http.HandlerFunc) http.Handler
	kbAdvancedChain func(http.HandlerFunc) http.Handler
	analyticsChain  func(http.HandlerFunc) http.Handler
	apiKeyChain     func(http.HandlerFunc) http.Handler

	// The four source-permission chains (migration 0089): a KB role plus
	// a kbaccess capability (for list/add/preview one the KB's flags may
	// withhold from viewers and editors). See sourceListInner /
	// sourcePreviewInner / addSourcesInner / manageSourcesInner.
	kbSourceListChain    func(http.HandlerFunc) http.Handler
	kbSourcePreviewChain func(http.HandlerFunc) http.Handler
	kbAddSourcesChain    func(http.HandlerFunc) http.Handler
	kbManageSourcesChain func(http.HandlerFunc) http.Handler

	// Per-KB settings
	kbConfigStore   *kbconfig.Store
	kbConfigHandler *kbconfig.Handler
	workflowHandler *pipeline.Handler

	// The role templates („Vorlagen" › Rollen): the store the admin routes
	// write through, which also keeps this process's catalog current.
	roleTemplates *kbbehavior.TemplateStore
}

// setupRoutes registers all HTTP routes on the given mux using the provided
// infrastructure and config. The returned cleanup function shuts down any
// background goroutines created during route setup (e.g. rate limiters).
func setupRoutes(ctx context.Context, mux *http.ServeMux, infra *serverInfra, cfg *config.Config, buildVersion string) (func(), error) {
	authMiddleware := auth.NewMiddleware(cfg.JWTSecret, infra.blacklist)
	filesStore := files.NewStore(infra.db.Main)
	genContentStore := gencontent.NewStore(infra.db.Main)
	kbAccessStore := kbaccess.NewStore(infra.db.Main)
	kbMw := kbaccess.NewMiddleware(kbAccessStore)
	chunkService := vector.NewChunkService(infra.db.Vector)
	cascadeDeleter := cascade.New(infra.db.Main, infra.db.Vector, infra.stor)
	aiResolver := ai.NewConfigResolver(ai.NewStore(infra.db.Main))
	embeddingCache := ai.NewEmbeddingCache(infra.rdb.Client, cfg.EmbeddingCacheTTL)
	chatStore := chat.NewStore(infra.db.Main)
	kbConfigStore := kbconfig.NewStore(infra.db.Main)
	kbConfigHandler := kbconfig.NewHandler(kbConfigStore, chatStore)
	workflowHandler := pipeline.NewHandler(kbConfigStore, chatStore)
	queryCache := vector.NewQueryCache(infra.db.Vector)
	queryCache.StartWriter(ctx)
	// Track the sweeper goroutine so routeCleanup can drain it before the
	// infra cleanup() closes the vector pool — mirrors the schedulerWg /
	// sigWg shutdown discipline in RunServer. Its own cancelable context
	// lets routeCleanup stop it deterministically without depending on the
	// outer ctx (which, on a startup error path, is canceled only by the
	// final LIFO defer — after routeCleanup has already run). safego.Go
	// adds panic recovery, matching StartWriter and the schedulers.
	// The role templates come from role_templates (migration 0095): seeded and
	// loaded before the first request, reloaded so another instance's admin
	// change arrives within the interval. Stopped in cleanup, before the pool closes.
	roleTemplates := kbbehavior.NewTemplateStore(infra.db.Main)
	stopTemplateRefresher := kbbehavior.StartTemplateRefresher(ctx, roleTemplates, 30*time.Second)
	sweeperCtx, sweeperCancel := context.WithCancel(ctx)
	var sweeperWg sync.WaitGroup
	sweeperWg.Add(1)
	safego.Go(func() {
		defer sweeperWg.Done()
		runQueryCacheSweeper(sweeperCtx, queryCache)
	})
	searchService := vector.NewSearchService(infra.db.Vector, infra.db.Main, aiResolver,
		vector.WithEmbeddingCache(embeddingCache),
		vector.WithSiteConfigReader(chatStore),
		vector.WithChunkService(chunkService),
		vector.WithQueryCache(queryCache),
	)
	kbStore := kb.NewStore(infra.db.Main)

	// kgStore is created once here so it can be shared between the KG graph
	// handler (registerKBRoutes), the graph_search MCP tool (registerChatRoutes),
	// and the KG file-eventer hook on filesHandler (wired below).
	kgStore := kg.NewPgStore(infra.db.Main)

	// Shared Fetcher used by the crawler and web search.
	//
	// AllowNoSandbox is gated on FETCHER_ALLOW_NO_SANDBOX — only set to
	// true inside the container image, where /app/server runs as root and
	// Chromium refuses to start without --no-sandbox. Local `go run` and
	// bare-metal deployments keep Chromium's OS sandbox enabled.
	fetcherCfg := fetcher.DefaultConfig()
	fetcherCfg.AllowNoSandbox = cfg.FetcherAllowNoSandbox
	sharedFetcher := fetcher.New(ctx, fetcherCfg)

	// Single shared files handler — stateless beyond injected deps, so the
	// previous per-route construction allocated identical objects twice.
	filesHandler := files.NewHandler(filesStore, infra.stor, chunkService, infra.asynqClient)
	filesHandler.SetFetcher(sharedFetcher)
	// Wire the QueryCache invalidator so file-mutation handlers (delete)
	// nuke cached SearchResults whose chunks may reference outdated content.
	filesHandler.SetQueryCacheInvalidator(searchService)
	// Wire the KG file-eventer so file-delete handlers clean up KG data and
	// notify mindmap subscribers via Redis pub/sub.
	kgFileHook := kgevents.NewFileHook(kgevents.NewPublisher(infra.rdb.Client), kgStore)
	filesHandler.SetKGFileEventer(kgFileHook)
	// The shared per-file cleanup carries the same KG hook, and the files
	// handler's Delete delegates to it.
	cascadeDeleter.SetKGFileHook(kgFileHook)
	filesHandler.SetFileDeleter(cascadeDeleter)
	// Wire the spreadsheet table dropper so deleting a file also removes the
	// `tabular.sheet_*` tables it materialised. Without it the tabular_catalog
	// row (keyed on the file id) goes with the files row and the physical
	// tables become unreachable orphans (C1/R20).
	filesHandler.SetTableDropper(tabular.NewMaterializer(infra.db.Main))
	// Wire the upload sizing-knob resolver so Upload can reject an oversize
	// spreadsheet with a 413 naming the configured tabular_max_file_bytes
	// limit. Adapter, not a direct chat.SiteConfigReader wiring, so
	// internal/files stays free of the internal/chat import.
	filesHandler.SetUploadLimits(tabularUploadLimits{reader: chatStore})
	cascadeDeleter.SetQueryCacheInvalidator(searchService)

	// Online feedback loop: per-chunk feedback aggregate reader (main DB).
	// Attached to the request-time SearchService for the retrieval boost
	// (gated by chat_feedback_boost_enabled) and reused by the admin review
	// endpoint below.
	feedbackReader := feedback.NewReader(infra.db.Main)
	searchService.SetFeedbackReader(feedbackReader)

	// Single shared asynq Inspector — each Inspector owns its own Redis
	// connection, so creating one per route group multiplied connections.
	asynqInspector := asynq.NewInspector(asynq.RedisClientOpt{
		Addr:     infra.rdb.Options().Addr,
		Password: infra.rdb.Options().Password,
	})

	// Phase 1 §1.4 agent_decisions store — shared between the admin
	// metrics handler (read path) and the chat handler (fire-and-forget
	// write path). Constructed here so neither registerAdminRoutes nor
	// registerChatRoutes is responsible for initialization order.
	agentDecisionStore := adminagentmetrics.NewPgStore(infra.db.Main)

	rc := &routeCtx{
		mux:                mux,
		infra:              infra,
		cfg:                cfg,
		authMw:             authMiddleware,
		kbMw:               kbMw,
		kbAccessStore:      kbAccessStore,
		aiResolver:         aiResolver,
		searchService:      searchService,
		chatStore:          chatStore,
		filesStore:         filesStore,
		filesHandler:       filesHandler,
		genContentStore:    genContentStore,
		chunkService:       chunkService,
		cascadeDeleter:     cascadeDeleter,
		kbStore:            kbStore,
		kgStore:            kgStore,
		sharedFetcher:      sharedFetcher,
		asynqInspector:     asynqInspector,
		agentDecisionStore: agentDecisionStore,
		feedbackReader:     feedbackReader,
		superadminChain:    auth.RoleChain(authMiddleware, auth.RoleSuperAdmin),
		adminChain:         auth.RoleChain(authMiddleware, auth.RoleAdmin, auth.RoleSuperAdmin),
		kbViewChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(kbMw.RequireKBRole(kbaccess.RoleView)(http.HandlerFunc(h)))
		},
		kbUseChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(kbMw.RequireKBUse()(http.HandlerFunc(h)))
		},
		kbEditChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(kbMw.RequireKBRole(kbaccess.RoleEdit)(http.HandlerFunc(h)))
		},
		// kbAdminChain is the plain four-role gate: KB role 'admin' or better,
		// independent of the system role. It carries the per-KB decisions any
		// KB admin may make — description/prompt/models, membership,
		// categories, canonicalize, community build, tabular rematerialize.
		// One exception sits
		// inside PATCH /api/kb/{id}: the `name` field is owner-only
		// (system admin on a public KB) — see kbaccess.CanRename.
		kbAdminChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(kbAdminInner(kbMw)(h))
		},
		// kbAdvancedChain gates the KB "advanced settings" surface
		// (KbSettingsPanel: RAG settings, Agenten & Teams, Evals, Workflow)
		// on the system role admin (or superadmin), on every global or shared
		// KB whatever the caller's KB role and on their own — see
		// kbAdvancedInner. Order —
		// Authenticate -> RequireRole -> RequireOperableKB — matches adminChain/superadminChain
		// (auth.RoleChain) with the KB lookup appended, and puts the free
		// in-memory system-role test ahead of the lookup's database round-trip.
		//
		// This restores the hurdle the deleted kbTuningChain used to impose
		// and that 9a4f83a dropped when it folded that chain into
		// kbAdminChain. Dropping it made every KB owner — i.e. every ordinary
		// user who ever created a KB — an operator of the 52-key per-KB
		// site_config registry (three of whose keys force a full re-ingest),
		// of eval runs, and of the workflow presets that rewrite how the KB
		// answers. Those are deployment-operator controls, so the system role
		// is the permission for them, not the KB role. Note this sits beside
		// kbaccess.EffectiveRole, which is unchanged: KB roles still mean
		// exactly what they meant.
		//
		// Superadmin passes RequireRole via its hoisted bypass.
		kbAdvancedChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(kbAdvancedInner(authMiddleware, kbMw)(h))
		},
		kbSourceListChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(sourceListInner(kbMw)(h))
		},
		kbSourcePreviewChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(sourcePreviewInner(kbMw)(h))
		},
		kbAddSourcesChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(addSourcesInner(kbMw)(h))
		},
		kbManageSourcesChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(manageSourcesInner(kbMw)(h))
		},
		kbConfigStore:   kbConfigStore,
		kbConfigHandler: kbConfigHandler,
		workflowHandler: workflowHandler,
		roleTemplates:   roleTemplates,
		analyticsChain: func(h http.HandlerFunc) http.Handler {
			return authMiddleware.Authenticate(
				kbMw.RequireKBRole(kbaccess.RoleView)(
					kbMw.RequireAnalyticsAccess(http.HandlerFunc(h))))
		},
		apiKeyChain: auth.RoleChain(authMiddleware, auth.RoleAdmin, auth.RoleSuperAdmin, auth.RoleAPIUser),
	}

	// Per-endpoint Redis rate limiters. Most use the cheap fixed-window
	// counter (INCR + EXPIRE). Login flips to ModeSlidingWindow so an
	// attacker can't double the per-window budget by straddling the
	// boundary — the failure-counting path here is the one place where
	// the 2x burst gap actually changes the security posture.
	loginRL := middleware.NewRedisRateLimiter(infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 5, Window: 15 * time.Minute, Category: "login",
		Mode: middleware.ModeSlidingWindow, FailClosed: true,
	})
	chatRL := middleware.NewRedisRateLimiter(infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 20, Window: time.Minute, Category: "chat",
	})
	researchRL := middleware.NewRedisRateLimiter(infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 5, Window: time.Minute, Category: "research",
	})
	generateRL := middleware.NewRedisRateLimiter(infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 10, Window: time.Minute, Category: "generate",
	})
	// Starter questions get their own budget instead of sharing generate's:
	// the UI fetches them on every chat open (cache hits count too, since the
	// limiter runs before the handler), so behind one campus NAT address they
	// would drain the 10/min generate budget and block real content generation.
	starterRL := middleware.NewRedisRateLimiter(infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 30, Window: time.Minute, Category: "starter_questions",
	})
	apiRL := middleware.NewRedisRateLimiter(infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 100, Window: time.Minute, Category: "api",
	})
	// Invite-link redemption is guessing-resistant by entropy (43 base64url
	// chars); this limiter is the second line of defence and keeps a leaked
	// link from being hammered. Keyed on client IP and outside Authenticate,
	// so a lecture hall of students redeeming the same link behind one NAT
	// is the normal case, not an attack — set generously above that.
	inviteRL := middleware.NewRedisRateLimiter(infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 30, Window: time.Minute, Category: "invite",
	})
	searchRL := newSearchRateLimiter(infra.rdb.Client)

	// First: the other route groups report events through rc.notify.
	notificationPub := notifications.NewPublisher(infra.rdb.Client)
	notifySvc, stopNotifications := registerNotificationRoutes(ctx, rc, notificationPub)
	rc.notify = notifications.NewProducers(infra.db.Main, notifySvc)
	announceRelease(ctx, rc.notify, buildVersion)

	registerHealthRoutes(rc, buildVersion)
	loginLimiter := registerAuthRoutes(ctx, rc, loginRL)
	registerAdminRoutes(rc)
	registerKBRoutes(rc, inviteRL)
	registerSearchRoutes(rc, searchRL, globalsearch.NewStore(infra.db.Main))
	registerPublicationRoutes(rc)
	stopChatTurns, turnRunner, turnReader := registerChatTurnRoutes(ctx, rc, notificationPub)
	registerChatRoutes(ctx, rc, chatRL, starterRL, generateRL, turnRunner, turnReader)
	registerFileRoutes(rc)
	registerLibraryRoutes(rc)
	registerContentGenRoutes(rc, generateRL)
	wireTranslatorRoutes(rc, inviteRL)
	registerRoleWriterRoutes(rc, generateRL)
	registerResearchRoutes(rc, researchRL)
	registerPublicAPIRoutes(rc, apiRL)
	registerOWUICompatRoutes(rc)
	registerMiscRoutes(rc)

	// Only the in-memory loginLimiter (returned from registerAuthRoutes) owns
	// a background goroutine and needs an explicit Shutdown. The Redis-backed
	// limiters above (chatRL, researchRL, generateRL, starterRL, apiRL, loginRL) keep no
	// long-lived state — they call INCR/EXPIRE per request — so there is
	// nothing to stop. The standalone in-memory apiLimiter created in
	// RunServer is shut down via its own defer there.
	cleanup := func() {
		// Stop the query-cache sweeper and wait for any in-flight
		// SweepExpired to unwind before the caller's infra cleanup closes
		// the vector pool — avoids a pool-close race / log noise on shutdown.
		sweeperCancel()
		sweeperWg.Wait()
		stopTemplateRefresher()
		stopChatTurns()
		stopNotifications()
		loginLimiter.Shutdown()
	}

	if err := registerFrontendServing(rc); err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}

func registerHealthRoutes(rc *routeCtx, buildVersion string) {
	healthHandler := health.NewHandler(rc.infra.db, buildVersion, health.WithRedis(rc.infra.rdb))
	rc.mux.HandleFunc("GET /health", healthHandler.Health)
	rc.mux.HandleFunc("GET /ready", healthHandler.Ready)
	rc.mux.HandleFunc("GET /version", healthHandler.Version)

	// Prometheus metrics — admin-only.
	rc.mux.Handle("GET /metrics", rc.adminChain(middleware.MetricsHandler()))

	docsHandler := apidocs.NewHandler(rc.cfg.AppName())
	rc.mux.HandleFunc("GET /api/v1/openapi.json", docsHandler.ServeSpec)
	rc.mux.HandleFunc("GET /api/v1/docs", docsHandler.ServeDocs)
}

func registerAuthRoutes(ctx context.Context, rc *routeCtx, redisRL *middleware.RedisRateLimiter) *middleware.RateLimiter {
	authHandler := authhandler.NewHandler(authhandler.NewStore(rc.infra.db.Main), rc.cfg.JWTSecret, rc.infra.blacklist)
	// Pass the server ctx (not context.Background) so the limiter's
	// internal cleanup goroutine stops when the server cancels — defence
	// in depth: even if Shutdown() is skipped on an early-error path,
	// the goroutine winds down with the surrounding server.
	loginLimiter := middleware.NewRateLimiter(ctx, rc.cfg.RateLimitLogin)

	// Wire up failure-only rate limiting: CheckOnly blocks already-exceeded IPs,
	// RecordFailure is called by the handler only on failed login attempts.
	authHandler.SetFailureRecorders(redisRL, loginLimiter)
	authHandler.SetConfigReader(siteconfig.NewStore(rc.infra.db.Main))
	rc.mux.Handle("POST /api/auth/login", redisRL.CheckOnly(loginLimiter.CheckOnly(http.HandlerFunc(authHandler.Login))))
	// Setup and reset links (admin users panel). Public, behind the login
	// limiters: an unknown link counts as a failed login.
	rc.mux.Handle("POST /api/auth/password-setup/check", redisRL.CheckOnly(loginLimiter.CheckOnly(http.HandlerFunc(authHandler.CheckPasswordSetup))))
	rc.mux.Handle("POST /api/auth/password-setup", redisRL.CheckOnly(loginLimiter.CheckOnly(http.HandlerFunc(authHandler.CompletePasswordSetup))))
	rc.mux.Handle("POST /api/auth/logout", rc.authMw.Authenticate(http.HandlerFunc(authHandler.Logout)))
	rc.mux.Handle("POST /api/auth/refresh", rc.authMw.Authenticate(http.HandlerFunc(authHandler.Refresh)))

	// OIDC SSO — public; the login form discovers it via GET /api/auth/providers.
	rc.mux.HandleFunc("GET /api/auth/providers", authHandler.ListPublicProviders)
	rc.mux.HandleFunc("GET /api/auth/oidc/login", authHandler.OIDCLogin)
	rc.mux.HandleFunc("GET /api/auth/oidc/callback", authHandler.OIDCCallback)
	rc.mux.HandleFunc("GET /api/auth/oidc/logout", authHandler.OIDCLogout)
	// Back-Channel Logout 1.0: the IdP POSTs a signed logout_token (server-to-
	// server, no JustRAG JWT) when the user's SSO session ends in another RP.
	rc.mux.HandleFunc("POST /api/auth/oidc/logout", authHandler.OIDCBackchannelLogout)

	// Site config — optional auth (parses token if present so admin sees all keys)
	siteConfigHandler := siteconfig.NewHandler(siteconfig.NewStore(rc.infra.db.Main),
		siteconfig.WithAppName(rc.cfg.AppNamePrefix, rc.cfg.AppNameProduct),
		siteconfig.WithNoticeSaved(rc.mirrorNotice))
	rc.mux.Handle("GET /api/site-config", rc.authMw.OptionalAuth(http.HandlerFunc(siteConfigHandler.GetSiteConfig)))
	rc.mux.Handle("POST /api/site-config", rc.superadminChain(siteConfigHandler.UpdateSiteConfig))
	// The system notice (system_notice_* keys only) is editable by plain admins too.
	rc.mux.Handle("PUT /api/admin/system-notice", rc.adminChain(siteConfigHandler.UpdateSystemNotice))

	// Public configs — requires auth
	publicConfigsHandler := publicconfigs.NewHandler(publicconfigs.NewStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/public/configs", rc.authMw.Authenticate(http.HandlerFunc(publicConfigsHandler.GetConfigs)))

	// Users — auth required
	usersHandler := users.NewHandler(users.NewStore(rc.infra.db.Main), rc.infra.blacklist, redisRL, loginLimiter)
	rc.mux.Handle("GET /api/users/{id}", rc.authMw.Authenticate(http.HandlerFunc(usersHandler.GetUser)))
	// The profile route checks a current password on a self-change, so that
	// change shares the login failure budget: wrong guesses count, and a
	// caller over the budget is blocked as at login. Other edits are not
	// credential checks and skip the limiters.
	usersHandler.SetSelfPasswordLimit(func(next http.Handler) http.Handler {
		return redisRL.CheckOnly(loginLimiter.CheckOnly(next))
	})
	rc.mux.Handle("PATCH /api/users/{id}", rc.authMw.Authenticate(http.HandlerFunc(usersHandler.UpdateUser)))

	// My Memory (GDPR: list / delete one / bulk clear / export). Available
	// to every authenticated user regardless of chat_longmem_enabled.
	memoryHandler := memorypkg.NewHandler(longmem.NewPgStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/user/memory", rc.authMw.Authenticate(http.HandlerFunc(memoryHandler.List)))
	rc.mux.Handle("GET /api/user/memory/export", rc.authMw.Authenticate(http.HandlerFunc(memoryHandler.Export)))
	rc.mux.Handle("DELETE /api/user/memory/{id}", rc.authMw.Authenticate(http.HandlerFunc(memoryHandler.DeleteOne)))
	rc.mux.Handle("DELETE /api/user/memory", rc.authMw.Authenticate(http.HandlerFunc(memoryHandler.DeleteAll)))

	// Usage-policy acceptance (AI-use notice). The web app shows the notice
	// until the caller accepted policy_acceptance_version; nothing else is gated.
	// The version is read uncached (not through chatStore's snapshot), so a
	// changed version is refused at once instead of accepted for a few seconds.
	policyHandler := policyaccept.NewHandler(policyaccept.NewStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/user/policy-acceptance", rc.authMw.Authenticate(http.HandlerFunc(policyHandler.Get)))
	rc.mux.Handle("POST /api/user/policy-acceptance", rc.authMw.Authenticate(http.HandlerFunc(policyHandler.Accept)))

	// API Keys
	apiKeysHandler := apikeys.NewHandler(apikeys.NewStore(rc.infra.db.Main))
	rc.mux.Handle("POST /api/api-keys", rc.apiKeyChain(apiKeysHandler.CreateApiKey))
	rc.mux.Handle("GET /api/api-keys", rc.apiKeyChain(apiKeysHandler.ListApiKeys))
	rc.mux.Handle("DELETE /api/api-keys/{id}", rc.apiKeyChain(apiKeysHandler.DeleteApiKey))

	return loginLimiter
}

func registerAdminRoutes(rc *routeCtx) {
	// System health
	systemHealthSvc := systemhealth.NewService(systemhealth.NewStore(rc.infra.db.Main), rc.infra.db.Main, rc.infra.db.Vector, rc.infra.rdb.Client, rc.asynqInspector, rc.cfg.S3.S3Enabled())
	systemHealthHandler := systemhealth.NewHandler(systemHealthSvc, rc.aiResolver)
	rc.mux.Handle("GET /api/system-health/live", rc.adminChain(systemHealthHandler.GetLiveMetrics))
	rc.mux.Handle("GET /api/system-health/history", rc.adminChain(systemHealthHandler.GetHistoricalMetrics))
	rc.mux.Handle("GET /api/system-health/subsystems", rc.adminChain(systemHealthHandler.GetSubsystems))
	rc.mux.Handle("POST /api/system-health/ai-check", rc.adminChain(systemHealthHandler.CheckAIHealth))

	kbOverviewStore := adminkboverview.NewStore(rc.infra.db.Main)
	kbOverviewSvc := adminkboverview.NewService(kbOverviewStore, rc.asynqInspector)
	// kb_stale_days is global-only (W3-R12): read straight off the shared
	// site_config reader, with no per-KB overlay and no registry entry.
	kbOverviewSvc.SetSiteConfig(rc.chatStore)
	kbOverviewHandler := adminkboverview.NewHandlerWithActions(kbOverviewSvc, kbOverviewStore, rc.cascadeDeleter)
	rc.mux.Handle("GET /api/admin/kb-overview", rc.adminChain(kbOverviewHandler.Overview))
	// Mutating KB actions are superadmin-only: the KB-Übersicht tab itself is
	// visible to plain admins, so the chain — not the UI — is the boundary.
	rc.mux.Handle("DELETE /api/admin/kbs/{id}", rc.superadminChain(kbOverviewHandler.DeleteKB))
	rc.mux.Handle("PATCH /api/admin/kbs/{id}/owner", rc.superadminChain(kbOverviewHandler.TransferOwner))

	// Audit Logs — superadmin only
	auditLogsHandler := auditlogs.NewHandler(auditlogs.NewStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/admin/audit-logs", rc.superadminChain(auditLogsHandler.GetAuditLogs))

	// Admin AI Configs
	adminConfigsHandler := adminconfigs.NewHandler(adminconfigs.NewStore(rc.infra.db.Main), func() { rc.aiResolver.InvalidateAll() })
	rc.mux.Handle("GET /api/admin/configs", rc.adminChain(adminConfigsHandler.ListConfigs))
	rc.mux.Handle("POST /api/admin/configs", rc.adminChain(adminConfigsHandler.CreateConfig))
	rc.mux.Handle("PATCH /api/admin/configs/{id}", rc.adminChain(adminConfigsHandler.UpdateConfig))
	rc.mux.Handle("DELETE /api/admin/configs/{id}", rc.adminChain(adminConfigsHandler.DeleteConfig))
	rc.mux.Handle("POST /api/admin/configs/{id}/activate", rc.adminChain(adminConfigsHandler.ActivateConfig))
	rc.mux.Handle("POST /api/admin/configs/{id}/test", rc.adminChain(adminConfigsHandler.TestConfig))
	rc.mux.Handle("GET /api/admin/configs/{id}/model-info", rc.adminChain(adminConfigsHandler.ModelInfo))

	registerAuthProviderRoutes(rc)

	// Admin Users
	adminUsersHandler := adminusers.NewHandler(adminusers.NewStore(rc.infra.db.Main), rc.infra.blacklist, rc.cascadeDeleter)
	adminUsersSiteConfig := siteconfig.NewStore(rc.infra.db.Main)
	adminUsersHandler.SetConfigReader(adminUsersSiteConfig)
	// Setup and reset links by mail: the notification mailer, links to
	// APP_PUBLIC_URL, the expiry in the zone the chat uses for "today".
	linkMail := adminusers.LinkMail{
		PublicURL: rc.cfg.SMTP.PublicURL,
		Zone: func(ctx context.Context) *time.Location {
			loc, err := time.LoadLocation(chat.ChatDateTimezone(ctx, adminUsersSiteConfig))
			if err != nil {
				return time.UTC
			}
			return loc
		},
	}
	if m := mailer.NewSMTP(rc.cfg.SMTP); m != nil {
		linkMail.Mailer = m
	}
	adminUsersHandler.SetLinkMail(linkMail)
	rc.mux.Handle("GET /api/admin/users", rc.adminChain(adminUsersHandler.ListUsers))
	rc.mux.Handle("GET /api/admin/users/mail-status", rc.adminChain(adminUsersHandler.LinkMailStatus))
	// Local accounts: the handlers keep admin and superadmin targets (and
	// creating an admin) to superadmins.
	rc.mux.Handle("POST /api/admin/users", rc.adminChain(adminUsersHandler.CreateUser))
	rc.mux.Handle("PATCH /api/admin/users/{id}", rc.adminChain(adminUsersHandler.UpdateUser))
	rc.mux.Handle("POST /api/admin/users/{id}/password-link", rc.adminChain(adminUsersHandler.IssuePasswordLink))
	rc.mux.Handle("POST /api/admin/users/{id}/password-link/email", rc.adminChain(adminUsersHandler.MailPasswordLink))
	rc.mux.Handle("POST /api/admin/users/{id}/disable", rc.adminChain(adminUsersHandler.DisableUser))
	rc.mux.Handle("POST /api/admin/users/{id}/enable", rc.adminChain(adminUsersHandler.EnableUser))
	rc.mux.Handle("PATCH /api/admin/users/{id}/role", rc.adminChain(adminUsersHandler.UpdateUserRole))
	rc.mux.Handle("DELETE /api/admin/users/{id}", rc.superadminChain(adminUsersHandler.DeleteUser))

	// Admin Global KBs
	adminGlobalKBsHandler := adminglobalkbs.NewHandlerWithDeleter(adminglobalkbs.NewStore(rc.infra.db.Main), rc.cascadeDeleter)
	rc.mux.Handle("GET /api/admin/global-kbs", rc.adminChain(adminGlobalKBsHandler.ListGlobalKBs))
	rc.mux.Handle("POST /api/admin/global-kbs", rc.adminChain(adminGlobalKBsHandler.CreateGlobalKB))
	rc.mux.Handle("PATCH /api/admin/global-kbs/{id}", rc.adminChain(adminGlobalKBsHandler.UpdateGlobalKB))
	rc.mux.Handle("DELETE /api/admin/global-kbs/{id}", rc.adminChain(adminGlobalKBsHandler.DeleteGlobalKB))
	rc.mux.Handle("GET /api/admin/global-kbs/{id}/editors", rc.adminChain(adminGlobalKBsHandler.ListEditors))
	rc.mux.Handle("POST /api/admin/global-kbs/{id}/editors", rc.adminChain(adminGlobalKBsHandler.AddEditor))
	rc.mux.Handle("DELETE /api/admin/global-kbs/{id}/editors/{userId}", rc.adminChain(adminGlobalKBsHandler.RemoveEditor))

	// Veroeffentlichen/Zuruecknehmen liegt auf adminChain, nicht auf
	// kbAdminChain: eine KB oeffentlich zu machen gibt JEDEM authentifizierten
	// Zugang view-Recht (Regel 4 der Zugriffsaufloesung). Das ist eine
	// System-, keine KB-Entscheidung.
	kbVisibilityHandler := kbvisibility.NewHandler(
		kbvisibility.NewStore(rc.infra.db.Main), kbOverviewStore)
	kbVisibilityHandler.SetScreeningEnqueuer(func(ctx context.Context, kbID string) error {
		payload, err := json.Marshal(jobs.KBScreeningPayload{KbID: kbID})
		if err != nil {
			return err
		}
		_, err = rc.infra.asynqClient.EnqueueContext(ctx,
			asynq.NewTask(jobs.TypeKBScreening, payload),
			asynq.Queue(jobs.QueueBatch),
			asynq.Timeout(jobs.TimeoutFor(jobs.TypeKBScreening)),
			asynq.MaxRetry(1),
		)
		return err
	})
	rc.mux.Handle("POST /api/admin/kb/{id}/publish", rc.adminChain(kbVisibilityHandler.Publish))
	rc.mux.Handle("POST /api/admin/kb/{id}/unpublish", rc.adminChain(kbVisibilityHandler.Unpublish))
	rc.mux.Handle("GET /api/admin/kb/{id}/unpublish-impact", rc.adminChain(kbVisibilityHandler.UnpublishImpact))

	// Maintenance endpoints — bulk re-embed sweep, user-memory re-embed, and agent template upload.
	maintenanceHandler := adminmaintenance.NewHandler(rc.kbStore, rc.infra.asynqClient, longmem.NewPgStore(rc.infra.db.Main))
	rc.mux.Handle("POST /api/admin/reembed-all", rc.superadminChain(maintenanceHandler.ReembedAll))
	rc.mux.Handle("POST /api/admin/reembed-user-memory", rc.superadminChain(maintenanceHandler.ReembedUserMemory))
	rc.mux.Handle("POST /api/admin/agent/template", rc.superadminChain(maintenanceHandler.UploadAgentTemplate))
	// The per-KB sweep sits on kbAdvancedChain, not kbAdminChain: its only
	// caller is the advanced settings panel's Save flow, which offers it after
	// a key marked requiresReingest changes (`reembedKb` in the panel's api.ts
	// is the only frontend request to it). Leaving it a rung lower would
	// hand anyone refused the settings themselves a way to queue a full
	// re-ingest of the KB anyway.
	rc.mux.Handle("POST /api/kb/{id}/reembed", rc.kbAdvancedChain(maintenanceHandler.ReembedKB))

	// Admin-triggered batch entity canonicalization (EDC dedup) for a KB.
	canonicalizeHandler := kggraph.NewCanonicalizeHandler(
		rc.infra.asynqClient,
		rc.chatStore,
		func(ctx context.Context, r kggraph.CanonReader) bool { return canonicalize.Enabled(ctx, r) },
	)
	rc.mux.Handle("POST /api/kb/{id}/canonicalize", rc.kbAdminChain(canonicalizeHandler.PostCanonicalize))

	communitiesHandler := kggraph.NewCommunitiesHandler(
		rc.infra.asynqClient, rc.chatStore,
		func(ctx context.Context, r kggraph.CanonReader) bool { return community.Enabled(ctx, r) },
	)
	rc.mux.Handle("POST /api/kb/{id}/communities/build", rc.kbAdminChain(communitiesHandler.PostBuildCommunities))

	// Admin-triggered tabular rematerialize: re-ingests every spreadsheet
	// file in a KB (full re-embedding pipeline, which also rebuilds the
	// per-file SQL tables) so an operator can apply changed tabular_*
	// settings without re-uploading. No tabular-only job type.
	rematerializeHandler := rematerialize.NewHandler(rc.infra.asynqClient, rc.filesStore, rc.chatStore)
	rc.mux.Handle("POST /api/kb/{id}/tabular/rematerialize", rc.kbAdminChain(rematerializeHandler.PostRematerialize))

	// Phase 1 §1.4 admin agent-metrics panel — per-(window,kb) outcome
	// distributions for the agentic / plan-execute / CRAG paths. Reads
	// from the agent_decisions table populated fire-and-forget at the
	// end of each chat run. Both the read store and the chat-handler
	// recorder share the *PgStore instance constructed in setupRoutes.
	agentMetricsHandler := adminagentmetrics.NewHandler(rc.agentDecisionStore)
	rc.mux.Handle("GET /api/admin/agent-metrics", rc.adminChain(agentMetricsHandler.GetMetrics))

	// Online feedback loop: admin review endpoint for the most net-negative
	// chunks. Backed by the same feedbackReader attached to the SearchService
	// so the two share a single DB pool and construction path.
	feedbackHandler := adminfeedback.NewHandler(rc.feedbackReader)
	rc.mux.Handle("GET /api/admin/feedback/chunks", rc.adminChain(feedbackHandler.GetNegativeChunks))

	// In-app eval runner — guarded by eval_ui_enabled site-config kill switch.
	registerAdminEvalRoutes(rc)
}

// ---------------------------------------------------------------------------
// registerAdminEvalRoutes — eval run management (kill-switch guarded)
// ---------------------------------------------------------------------------

// evalUIEnabled reads the eval_ui_enabled site-config key at startup time.
// Returns true when the key is absent, empty, or any truthy value, and
// false on DB error (fail-closed): if we can't reach the kill switch we
// don't expose the routes it gates.
//
// Setting "false", "0", "off", or "no" disables the eval endpoints at
// boot. The DB call is wrapped in a 5s timeout so a stuck/overloaded DB
// at boot doesn't block HTTP route registration indefinitely.
//
// Note: this runs once at startup. Flipping eval_ui_enabled at runtime
// requires a server restart — moving the guard into per-request handler
// logic would add a DB lookup to every admin call without enough payoff
// for an admin-only kill switch.
// registerAuthProviderRoutes wires the login-provider admin API. Superadmin
// only: whoever configures a provider decides which identities the app
// trusts — an OIDC issuer or LDAP server the caller runs can vouch for any
// username — so on adminChain a plain admin could sign in as a superadmin
// through a provider of their own. Its own function so a test can drive the
// real registration without the rest of registerAdminRoutes' dependencies.
// OIDC hooks live in authhandler, so the wrap + invalidate functions are
// passed in here.
func registerAuthProviderRoutes(rc *routeCtx) {
	adminProvidersStore := adminproviders.NewStore(rc.infra.db.Main)
	adminProvidersHandler := adminproviders.NewHandler(adminProvidersStore).WithOIDCHooks(
		authhandler.EncryptProviderSecret,
		adminProvidersStore.HasActiveOIDCProviderOtherThan,
		authhandler.InvalidateOIDCProviderCache,
	)
	rc.mux.Handle("GET /api/admin/auth-providers", rc.superadminChain(adminProvidersHandler.ListAuthProviders))
	rc.mux.Handle("POST /api/admin/auth-providers", rc.superadminChain(adminProvidersHandler.CreateAuthProvider))
	rc.mux.Handle("PATCH /api/admin/auth-providers/{id}", rc.superadminChain(adminProvidersHandler.UpdateAuthProvider))
	rc.mux.Handle("DELETE /api/admin/auth-providers/{id}", rc.superadminChain(adminProvidersHandler.DeleteAuthProvider))
}

func evalUIEnabled(reader interface {
	GetSiteConfigValue(ctx context.Context, key string) (*string, error)
}) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, err := reader.GetSiteConfigValue(ctx, "eval_ui_enabled")
	if err != nil {
		slog.Warn("eval UI: site_configs read failed; fail-closed (eval routes disabled). Restart after DB recovery.", "error", err)
		return false
	}
	if v == nil {
		return true // key absent → default enabled
	}
	s := strings.ToLower(strings.TrimSpace(*v))
	return !(s == "false" || s == "0" || s == "off" || s == "no")
}

// registerAdminEvalRoutes wires the five eval-run HTTP endpoints.
// All endpoints are guarded by the admin middleware chain.
// The routes are skipped entirely when eval_ui_enabled is falsy in site_configs.
func registerAdminEvalRoutes(rc *routeCtx) {
	if !evalUIEnabled(siteconfig.NewStore(rc.infra.db.Main)) {
		slog.Info("eval UI disabled via eval_ui_enabled=false (or DB unreachable); skipping eval routes")
		return
	}

	evalStore := eval.NewStore(rc.infra.db.Main)
	goldenSetStore := eval.NewGoldenSetStore(rc.infra.db.Main)
	genJobStore := eval.NewGenJobStore(rc.infra.db.Main)
	h := admineval.NewHandler(
		evalStore,
		rc.kbStore,
		rc.chatStore,
		rc.infra.asynqClient,
		goldenSetStore,
		genJobStore,
	).WithKBOverrides(rc.kbConfigStore)

	rc.mux.Handle("POST /api/admin/eval/runs", rc.adminChain(h.CreateRun))
	rc.mux.Handle("GET /api/admin/eval/runs", rc.adminChain(h.ListRuns))
	rc.mux.Handle("GET /api/admin/eval/runs/{id}", rc.adminChain(h.GetRun))
	rc.mux.Handle("GET /api/admin/eval/runs/{id}/export", rc.adminChain(h.ExportRun))
	rc.mux.Handle("DELETE /api/admin/eval/runs/{id}", rc.adminChain(h.DeleteRun))

	rc.mux.Handle("POST /api/admin/eval/golden-sets", rc.adminChain(h.CreateGoldenSet))
	rc.mux.Handle("GET /api/admin/eval/golden-sets", rc.adminChain(h.ListGoldenSets))
	rc.mux.Handle("DELETE /api/admin/eval/golden-sets/{id}", rc.adminChain(h.DeleteGoldenSet))
	rc.mux.Handle("PATCH /api/admin/eval/golden-sets/{id}", rc.adminChain(h.UpdateGoldenSet))

	rc.mux.Handle("POST /api/admin/eval/golden-sets/generate", rc.adminChain(h.GenerateGoldenSet))
	rc.mux.Handle("GET /api/admin/eval/golden-sets/jobs", rc.adminChain(h.ListGenJobs))
	rc.mux.Handle("GET /api/admin/eval/golden-sets/{id}", rc.adminChain(h.GetGoldenSet))

	// Per-KB eval surface — the Evals tab of the advanced settings panel, so
	// kbAdvancedChain: KB role admin AND a system role in
	// {api-user, admin, superadmin}.
	rc.mux.Handle("GET /api/kb/{id}/eval/golden-sets", rc.kbAdvancedChain(h.ListGoldenSetsForKB))
	rc.mux.Handle("POST /api/kb/{id}/eval/golden-sets", rc.kbAdvancedChain(h.CreateGoldenSetForKB))
	rc.mux.Handle("POST /api/kb/{id}/eval/golden-sets/generate", rc.kbAdvancedChain(h.GenerateGoldenSetForKB))
	rc.mux.Handle("GET /api/kb/{id}/eval/golden-sets/jobs", rc.kbAdvancedChain(h.ListGenJobsForKB))
	rc.mux.Handle("GET /api/kb/{id}/eval/golden-sets/{gsId}", rc.kbAdvancedChain(h.GetGoldenSetForKB))
	rc.mux.Handle("DELETE /api/kb/{id}/eval/golden-sets/{gsId}", rc.kbAdvancedChain(h.DeleteGoldenSetForKB))
	rc.mux.Handle("PATCH /api/kb/{id}/eval/golden-sets/{gsId}", rc.kbAdvancedChain(h.UpdateGoldenSetForKB))
	rc.mux.Handle("POST /api/kb/{id}/eval/runs", rc.kbAdvancedChain(h.CreateRunForKB))
	rc.mux.Handle("GET /api/kb/{id}/eval/runs", rc.kbAdvancedChain(h.ListRunsForKB))
	rc.mux.Handle("GET /api/kb/{id}/eval/runs/{runId}", rc.kbAdvancedChain(h.GetRunForKB))
	rc.mux.Handle("GET /api/kb/{id}/eval/runs/{runId}/export", rc.kbAdvancedChain(h.ExportRunForKB))
	rc.mux.Handle("DELETE /api/kb/{id}/eval/runs/{runId}", rc.kbAdvancedChain(h.DeleteRunForKB))
}

// pendingInviteAdapter narrows *kb.PGStore down to kbmembers.PendingInviteStore:
// same pending_kb_invites table, same three underlying methods, just
// ListPendingInvites needs its return type translated from kb.PendingInviteRow
// (JSON tag "permission") to kbmembers.PendingInvite (JSON tag "role") for the
// /members response shape. GetUserIDByUsername and UpsertPendingInvite are
// promoted unchanged via the embedded *kb.PGStore.
type pendingInviteAdapter struct{ *kb.PGStore }

func (a pendingInviteAdapter) ListPendingInvites(ctx context.Context, kbID string) ([]kbmembers.PendingInvite, error) {
	rows, err := a.PGStore.ListPendingInvites(ctx, kbID)
	if err != nil {
		return nil, err
	}
	out := make([]kbmembers.PendingInvite, len(rows))
	for i, r := range rows {
		out[i] = kbmembers.PendingInvite{Username: r.Username, Role: r.Permission, CreatedAt: r.CreatedAt}
	}
	return out, nil
}

// topicFileStore is the part of *kb.PGStore topicFileLister reads.
type topicFileStore interface {
	ListFiles(ctx context.Context, kbID string, limit, offset int) ([]kb.FileRow, int, error)
}

// topicFileLister adapts *kb.PGStore to chat.TopicFileLister: the files of a
// topic that are searchable (completed or partial, the latter flagged), sorted
// by name so the inlined rule sources are numbered the same way on every turn.
type topicFileLister struct{ store topicFileStore }

func (l topicFileLister) ListReadyFiles(ctx context.Context, kbID string) ([]chat.TopicFile, error) {
	// One query, so one snapshot: between two pages a deleted file would move
	// another one over the page break, and the list would miss it.
	rows, _, err := l.store.ListFiles(ctx, kbID, math.MaxInt32, 0)
	if err != nil {
		return nil, err
	}
	var out []chat.TopicFile
	for _, r := range rows {
		if r.Status == "completed" || r.Status == "partial" {
			out = append(out, chat.TopicFile{ID: r.ID, Name: r.Name, Partial: r.Status == "partial"})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// tabularUploadLimits adapts chat.TabularMaxFileBytes to files.UploadLimits.
// internal/files must not import internal/chat (its much larger dependency
// graph, and the two packages' Store/Handler names would collide badly), so
// this narrow adapter is the one place that bridges them.
type tabularUploadLimits struct{ reader chat.SiteConfigReader }

func (a tabularUploadLimits) TabularMaxFileBytes(ctx context.Context) int {
	return chat.TabularMaxFileBytes(ctx, a.reader)
}

// userFileQuota adapts chat.UserFileQuotaBytes to userfiles.QuotaReader.
type userFileQuota struct{ reader chat.SiteConfigReader }

func (a userFileQuota) GlobalQuotaBytes(ctx context.Context) int64 {
	return chat.UserFileQuotaBytes(ctx, a.reader)
}

// registerLibraryRoutes wires the per-user file library API. Owner-only:
// authentication is the only gate, ownership is enforced per id in the store.
func registerLibraryRoutes(rc *routeCtx) {
	store := userfiles.NewStore(rc.infra.db.Main)
	quota := userFileQuota{reader: rc.chatStore}
	ingester := userfiles.NewIngester(store, rc.infra.stor, quota)
	rc.libraryIngester = ingester
	h := userfiles.NewHandler(store, ingester, rc.infra.stor, tabularUploadLimits{reader: rc.chatStore}, quota)
	h.SetDeleter(rc.cascadeDeleter)
	// KB uploads and add-from-library go through the same library.
	rc.filesHandler.SetLibrary(libraryAdapter{Ingester: ingester, PGStore: store})
	rc.filesHandler.SetAdopter(userfiles.NewAdopter(userfiles.NewAdoptStore(rc.infra.db.Main), store, rc.infra.stor, quota))
	wrap := func(f http.HandlerFunc) http.Handler { return rc.authMw.Authenticate(f) }
	rc.mux.Handle("GET /api/library/files", wrap(h.List))
	rc.mux.Handle("POST /api/library/files", wrap(h.Upload))
	rc.mux.Handle("GET /api/library/files/{id}", wrap(h.Get))
	rc.mux.Handle("PATCH /api/library/files/{id}", wrap(h.Rename))
	rc.mux.Handle("DELETE /api/library/files/{id}", wrap(h.Delete))
	rc.mux.Handle("GET /api/library/files/{id}/download", wrap(h.Download))
	rc.mux.Handle("GET /api/library/files/{id}/text", wrap(rc.filesHandler.LibraryText))
	rc.mux.Handle("GET /api/library/files/{id}/usage", wrap(h.Usage))
	rc.mux.Handle("GET /api/library/quota", wrap(h.Quota))
	rc.mux.Handle("POST /api/library/files/move", wrap(h.MoveFiles))
	// Replace = relink every topic from one library file to another (Atlas#242).
	rc.filesHandler.SetLibraryReplace(store, rc.filesStore, files.NewSwapFinalizer(rc.infra.db.Main, rc.cascadeDeleter), rc.cascadeDeleter)
	rc.mux.Handle("POST /api/library/files/{id}/replace", wrap(rc.filesHandler.ReplaceLibraryFile))
	rc.mux.Handle("GET /api/library/folders", wrap(h.ListFolders))
	rc.mux.Handle("POST /api/library/folders", wrap(h.CreateFolder))
	rc.mux.Handle("PATCH /api/library/folders/{id}", wrap(h.UpdateFolder))
	rc.mux.Handle("DELETE /api/library/folders/{id}", wrap(h.DeleteFolder))
	// Synced sources (RSS feeds, Confluence spaces, git repositories, crawls):
	// one library entry each, which a user can put in a folder.
	sources := userfiles.NewSourcesHandler(userfiles.NewSourceStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/library/sources", wrap(sources.List))
	rc.mux.Handle("POST /api/library/sources/move", wrap(sources.Move))
	// Crawls and fetched pages are recorded in their topic as web sources,
	// so the library can list each one and they sync like a feed.
	rc.filesHandler.SetCrawlRecorder(rc.filesStore)
	rc.filesHandler.SetWebSources(rc.filesStore)
}

// libraryAdapter combines the userfiles ingester and store into the
// files.Library surface the KB file handlers need.
type libraryAdapter struct {
	*userfiles.Ingester
	*userfiles.PGStore
}

func registerKBRoutes(rc *routeCtx, inviteRL *middleware.RedisRateLimiter) {
	kbHandler := kb.NewHandler(rc.kbStore)
	kbUpdateHandler := kb.NewUpdateHandler(rc.kbStore)
	kbDeleteHandler := kb.NewDeleteHandler(rc.cascadeDeleter)

	// Four-role member management (Task 6 of the KB-role-model plan).
	// knowledge_base_shares itself is untouched — dropping it is a later,
	// separate migration — but the /share* HTTP surface that wrote it is
	// gone as of Task 9; kb_members (via kbMembersStore) is now the only
	// grant path.
	kbMembersStore := kbmembers.NewStore(rc.infra.db.Main)
	kbMembersHandler := kbmembers.NewHandler(kbMembersStore, pendingInviteAdapter{rc.kbStore})
	kbMembersHandler.SetNotifier(rc.notify)
	kbMembersHandler.SetSnapshotMover(rc.cascadeDeleter)

	// Invite links. The audit logger is adminkboverview's store, which is the
	// same LogAuditAction implementation internal/kbvisibility uses.
	kbInvitesHandler := kbinvites.NewHandler(
		kbinvites.NewStore(rc.infra.db.Main), adminkboverview.NewStore(rc.infra.db.Main))

	// KB listing (auth only)
	rc.mux.Handle("GET /api/kb", rc.authMw.Authenticate(http.HandlerFunc(kbHandler.ListKnowledgeBases)))
	rc.mux.Handle("GET /api/kb/global", rc.authMw.Authenticate(http.HandlerFunc(kbHandler.ListGlobalKnowledgeBases)))
	rc.mux.Handle("POST /api/kb", rc.authMw.Authenticate(http.HandlerFunc(kbHandler.CreateKnowledgeBase)))
	// Single-KB read. Unlike the two list routes above this is view-gated
	// rather than auth-only, because it addresses one KB by id: the chain's
	// RequireKBRole(view) is the whole access decision, and the handler
	// deliberately carries no visibility predicate of its own. Serves the
	// discovery panel, where opening an unjoined public KB needs the
	// full row that GET /api/kb/global will not return.
	rc.mux.Handle("GET /api/kb/{id}", rc.kbViewChain(kbHandler.GetKnowledgeBase))

	// Per-KB settings (registry-driven RAG-pipeline overrides). This and the
	// workflow routes below are the KB "advanced settings" surface, hence
	// kbAdvancedChain rather than kbAdminChain — see its definition for why
	// the KB role alone is not the permission here.
	rc.mux.Handle("GET /api/kb/{id}/settings", rc.kbAdvancedChain(rc.kbConfigHandler.GetSettings))
	rc.mux.Handle("PUT /api/kb/{id}/settings", rc.kbAdvancedChain(rc.kbConfigHandler.PutSettings))
	rc.mux.Handle("DELETE /api/kb/{id}/settings/{key}", rc.kbAdvancedChain(rc.kbConfigHandler.DeleteSetting))
	// Read-only pipeline projection ("what actually runs for this KB?").
	// Node edits go through PUT /api/kb/{id}/settings above, so validation
	// stays in one place.
	rc.mux.Handle("GET /api/kb/{id}/workflow", rc.kbAdvancedChain(rc.workflowHandler.GetWorkflow))
	// Applying a curated preset. POST writes the preset's bundle plus the
	// workflow_preset provenance marker in one statement; GET on the same path
	// (?preset=<id>) previews the same apply without writing, so the UI can
	// warn "this overwrites N of your settings" before destroying any. Same
	// kbAdvancedChain as the projection above — a preset rewrites how the KB
	// answers, which is an operator decision, not merely an edit.
	rc.mux.Handle("GET /api/kb/{id}/workflow/preset", rc.kbAdvancedChain(rc.workflowHandler.PreviewPreset))
	rc.mux.Handle("POST /api/kb/{id}/workflow/preset", rc.kbAdvancedChain(rc.workflowHandler.ApplyPreset))
	// Curated presets are deployment-wide, not per-KB — authenticated only,
	// same "no KB in the path" pattern as GET /api/kb / GET /api/kb/global
	// above (and GET /api/kb/catalog, GET /api/kb-categories below).
	rc.mux.Handle("GET /api/workflow/presets", rc.authMw.Authenticate(http.HandlerFunc(rc.workflowHandler.ListPresets)))

	// KB operations (need KB permission middleware)
	rc.mux.Handle("PATCH /api/kb/{id}", rc.kbAdminChain(kbUpdateHandler.UpdateKB))
	// DELETE stays on kbEditChain: the handler itself further restricts
	// deletion to owner-or-superadmin (see http_delete.go), so gating the
	// middleware chain any tighter than edit would be redundant.
	rc.mux.Handle("DELETE /api/kb/{id}", rc.kbEditChain(kbDeleteHandler.DeleteKB))
	// The source list is the sidebar's file list, so it needs the
	// seeSources capability on top of view (viewer_/editor_see_sources).
	rc.mux.Handle("GET /api/kb/{id}/files", rc.kbSourceListChain(kbUpdateHandler.ListFiles))
	// The "Tabellen" file-detail panel: the persisted spreadsheet ingest
	// report plus the tabular_catalog projection for one file. It and the
	// rows route below are the spreadsheet source preview, so both sit on
	// kbSourcePreviewChain (previewSources: the viewer_/editor_preview_sources
	// or _download_sources flag), like GET /api/files/{id}/preview.
	// GetFileTabular's own fileBelongsToKB
	// guard rejects a fileId that belongs to a different KB.
	rc.mux.Handle("GET /api/kb/{id}/files/{fileId}/tabular", rc.kbSourcePreviewChain(kbHandler.GetFileTabular))
	// One page of a file's materialized table for the source preview; the
	// table must be one of that file's own catalog entries.
	rc.mux.Handle("GET /api/kb/{id}/files/{fileId}/tabular/rows", rc.kbSourcePreviewChain(kbHandler.GetFileTabularRows))

	// Member management — the four-role successor to the deprecated /share*
	// surface, removed in Task 9 of the four-role KB permission model (see
	// git history for kb.SharingHandler). GET /members sits on kbAdminChain,
	// not view: on a public KB every authenticated user resolves to view,
	// and the membership roster is not theirs to read.
	rc.mux.Handle("GET /api/kb/{id}/members", rc.kbAdminChain(kbMembersHandler.ListMembers))
	rc.mux.Handle("PUT /api/kb/{id}/members/{userId}", rc.kbAdminChain(kbMembersHandler.SetMemberRole))
	rc.mux.Handle("DELETE /api/kb/{id}/members/{userId}", rc.kbAdminChain(kbMembersHandler.RemoveMember))
	rc.mux.Handle("POST /api/kb/{id}/members/bulk", rc.kbAdminChain(kbMembersHandler.BulkInvite))
	rc.mux.Handle("DELETE /api/kb/{id}/members/pending/{username}", rc.kbAdminChain(kbMembersHandler.RevokePendingInvite))

	// Invite links: minting and revoking are KB-admin decisions...
	rc.mux.Handle("GET /api/kb/{id}/invite-links", rc.kbAdminChain(kbInvitesHandler.ListLinks))
	rc.mux.Handle("POST /api/kb/{id}/invite-links", rc.kbAdminChain(kbInvitesHandler.CreateLink))
	rc.mux.Handle("DELETE /api/kb/{id}/invite-links/{linkId}", rc.kbAdminChain(kbInvitesHandler.DeleteLink))
	// ...but resolving and redeeming are not: the caller has no KB role yet, so kbViewChain
	// would 403 them before they could join. Authenticated + rate-limited.
	rc.mux.Handle("GET /api/invites/{token}",
		inviteRL.Middleware(rc.authMw.Authenticate(http.HandlerFunc(kbInvitesHandler.Preview))))
	rc.mux.Handle("POST /api/invites/{token}/redeem",
		inviteRL.Middleware(rc.authMw.Authenticate(http.HandlerFunc(kbInvitesHandler.Redeem))))

	// transfer-owner and membership sit on kbViewChain, not kbAdminChain:
	// RequireKBRole has no owner tier to gate on without also excluding
	// superadmins (they resolve to RoleOwner and must be let through), and
	// membership/impact, DELETE /membership and POST /leave apply to any member leaving,
	// admin or not. Each handler enforces its own tighter check.
	rc.mux.Handle("POST /api/kb/{id}/transfer-owner", rc.kbViewChain(kbMembersHandler.TransferOwner))
	rc.mux.Handle("POST /api/kb/{id}/join", rc.kbViewChain(kbMembersHandler.JoinPublicKB))
	rc.mux.Handle("DELETE /api/kb/{id}/membership", rc.kbViewChain(kbMembersHandler.LeaveKB))
	rc.mux.Handle("POST /api/kb/{id}/leave", rc.kbViewChain(kbMembersHandler.Leave))
	rc.mux.Handle("GET /api/kb/{id}/membership/impact", rc.kbViewChain(kbMembersHandler.MembershipImpact))

	kbCatalogHandler := kbcatalog.NewHandler(kbcatalog.NewStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/kb/catalog", rc.authMw.Authenticate(http.HandlerFunc(kbCatalogHandler.Catalog)))

	// Per-user topic filters — the shell's chip row ("Alle" / "Favoriten" /
	// the caller's own categories). Display state only: a favorite or a tag
	// grants nothing, and nothing in the access ladder reads either table.
	//
	// The {id} routes sit on kbViewChain rather than auth-only: starring is
	// not a privilege, but it should only be possible on a topic the caller
	// can open, and RequireKBRole(view) already decides that — 404 for a KB
	// that does not exist, 403 for one the caller may not see, the same as
	// every other {id} route. The category routes carry no KB at all and
	// touch only rows the caller owns, so authentication is the whole gate
	// (same pattern as GET /api/kb and GET /api/kb/catalog above).
	//
	// Cross-user assignment is refused by the composite FK
	// (category_id, user_id) -> kb_user_categories (id, user_id) in migration
	// 0086, not by a handler guard; kbfilters maps that rejection to 404.
	kbFiltersHandler := kbfilters.NewHandler(kbfilters.NewStore(rc.infra.db.Main))
	rc.mux.Handle("PUT /api/kb/{id}/favorite", rc.kbViewChain(kbFiltersHandler.AddFavorite))
	rc.mux.Handle("DELETE /api/kb/{id}/favorite", rc.kbViewChain(kbFiltersHandler.RemoveFavorite))
	rc.mux.Handle("GET /api/kb-user-categories",
		rc.authMw.Authenticate(http.HandlerFunc(kbFiltersHandler.ListCategories)))
	rc.mux.Handle("POST /api/kb-user-categories",
		rc.authMw.Authenticate(http.HandlerFunc(kbFiltersHandler.CreateCategory)))
	rc.mux.Handle("PATCH /api/kb-user-categories/{catId}",
		rc.authMw.Authenticate(http.HandlerFunc(kbFiltersHandler.UpdateCategory)))
	rc.mux.Handle("DELETE /api/kb-user-categories/{catId}",
		rc.authMw.Authenticate(http.HandlerFunc(kbFiltersHandler.DeleteCategory)))
	rc.mux.Handle("PUT /api/kb/{id}/user-categories/{catId}", rc.kbViewChain(kbFiltersHandler.AssignCategory))
	rc.mux.Handle("DELETE /api/kb/{id}/user-categories/{catId}", rc.kbViewChain(kbFiltersHandler.UnassignCategory))
	// The caller's own drag order of the topic views ("my", "shared"). Like the
	// category routes these name no KB in the path and touch only the caller's
	// rows, so authentication is the whole gate. The stored ids are not checked
	// against access: an order only sorts topics a view already lists.
	rc.mux.Handle("GET /api/kb-user-order",
		rc.authMw.Authenticate(http.HandlerFunc(kbFiltersHandler.ListOrders)))
	rc.mux.Handle("PUT /api/kb-user-order/{view}",
		rc.authMw.Authenticate(http.HandlerFunc(kbFiltersHandler.SetOrder)))

	// Catalog categories — a flat, system-admin curated taxonomy (adminChain
	// on the CRUD routes: the list is shared across the whole deployment).
	// Assigning a KB to categories is a per-KB decision (kbAdminChain);
	// reading a KB's categories only needs kbViewChain.
	kbCategoriesHandler := kbcategories.NewHandler(kbcategories.NewStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/admin/kb-categories", rc.adminChain(kbCategoriesHandler.List))
	rc.mux.Handle("POST /api/admin/kb-categories", rc.adminChain(kbCategoriesHandler.Create))
	rc.mux.Handle("PATCH /api/admin/kb-categories/{catId}", rc.adminChain(kbCategoriesHandler.Update))
	rc.mux.Handle("DELETE /api/admin/kb-categories/{catId}", rc.adminChain(kbCategoriesHandler.Delete))
	// Reading the taxonomy is authentication-only: the discovery panel renders
	// it as its filter tabs, and it is the same list every catalog row already
	// carries category ids into. Behind adminChain the tabs were invisible to
	// exactly the ordinary users the catalog exists for.
	rc.mux.Handle("GET /api/kb-categories", rc.authMw.Authenticate(http.HandlerFunc(kbCategoriesHandler.List)))
	rc.mux.Handle("GET /api/kb/{id}/categories", rc.kbViewChain(kbCategoriesHandler.ListKBCategories))
	rc.mux.Handle("PUT /api/kb/{id}/categories", rc.kbAdminChain(kbCategoriesHandler.SetKBCategories))

	// Behavior settings: roles and rules (internal/kbbehavior, migration 0092).
	// The catalog is the same for everyone (authentication only); a KB's
	// settings are read on kbViewChain — a viewer's chat header names the
	// chat's role, and GET /api/kb/{id} already showed the systemPrompt to
	// viewers — and written on kbAdminChain, the gate of PATCH systemPrompt.
	kbBehaviorHandler := kbbehavior.NewHandler(kbbehavior.NewStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/kb-behavior/catalog", rc.authMw.Authenticate(http.HandlerFunc(kbBehaviorHandler.Catalog)))
	rc.mux.Handle("GET /api/kb/{id}/behavior", rc.kbViewChain(kbBehaviorHandler.Get))
	rc.mux.Handle("PUT /api/kb/{id}/behavior", rc.kbAdminChain(kbBehaviorHandler.Put))
	// The role templates themselves: system admins, like the catalog categories.
	templatesHandler := kbbehavior.NewTemplatesHandler(rc.roleTemplates, kbstartpage.ValidateTemplateStart)
	rc.mux.Handle("GET /api/admin/role-templates", rc.adminChain(templatesHandler.List))
	rc.mux.Handle("POST /api/admin/role-templates", rc.adminChain(templatesHandler.Create))
	rc.mux.Handle("PUT /api/admin/role-templates/order", rc.adminChain(templatesHandler.Reorder))
	rc.mux.Handle("PUT /api/admin/role-templates/{roleId}", rc.adminChain(templatesHandler.Update))
	rc.mux.Handle("DELETE /api/admin/role-templates/{roleId}", rc.adminChain(templatesHandler.Delete))

	// The settings dialog's „Startseite" + „Verhalten" save through one
	// transaction with a version history (internal/kbassistant, migration
	// 0094); the two routes above stay for single-part API use. All on
	// kbAdminChain; the title keeps the stricter rename rule.
	kbAssistantHandler := kbassistant.NewHandler(kbassistant.NewStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/kb/{id}/assistant-settings", rc.kbAdminChain(kbAssistantHandler.Get))
	rc.mux.Handle("PUT /api/kb/{id}/assistant-settings", rc.kbAdminChain(kbAssistantHandler.Put))
	rc.mux.Handle("GET /api/kb/{id}/assistant-settings/versions", rc.kbAdminChain(kbAssistantHandler.Versions))
	rc.mux.Handle("POST /api/kb/{id}/assistant-settings/versions/{n}/restore", rc.kbAdminChain(kbAssistantHandler.Restore))
	// The behavior's „Löschen" writes a version too, so it can be restored.
	rc.mux.Handle("DELETE /api/kb/{id}/behavior", rc.kbAdminChain(kbAssistantHandler.ResetBehavior))

	// Start page settings (internal/kbstartpage, migration 0093): read by every
	// member, written by a KB admin like the behavior settings.
	kbStartPageHandler := kbstartpage.NewHandler(kbstartpage.NewStore(rc.infra.db.Main), kbbehavior.NewStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/kb/{id}/start-page", rc.kbViewChain(kbStartPageHandler.Get))
	rc.mux.Handle("PUT /api/kb/{id}/start-page", rc.kbAdminChain(kbStartPageHandler.Put))

	// Analytics
	analyticsHandler := analytics.NewHandler(analytics.NewStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/kb/{id}/analytics", rc.analyticsChain(analyticsHandler.GetDashboard))
	rc.mux.Handle("GET /api/kb/{id}/analytics/files", rc.analyticsChain(analyticsHandler.GetFiles))
	rc.mux.Handle("GET /api/kb/{id}/analytics/activity", rc.analyticsChain(analyticsHandler.GetActivity))
	rc.mux.Handle("GET /api/kb/{id}/analytics/chats", rc.analyticsChain(analyticsHandler.GetChats))
	rc.mux.Handle("GET /api/kb/{id}/analytics/generated", rc.analyticsChain(analyticsHandler.GetGenerated))
	rc.mux.Handle("GET /api/kb/{id}/analytics/retrieval-quality", rc.analyticsChain(analyticsHandler.GetRetrievalQuality))

	// RSS feeds (KB-level)
	rssHandler := rss.NewHandler(rss.NewStore(rc.infra.db.Main), rc.infra.asynqClient)
	// R60: wire the spreadsheet table dropper so deleting a feed also drops
	// the `tabular.sheet_*` tables its files materialised. DeleteRSSFeed
	// relies on files.rss_feed_id ON DELETE CASCADE, which removes the
	// files rows but never drops the physical tables (C1/R20, R60).
	rssHandler.SetTableDropper(tabular.NewMaterializer(rc.infra.db.Main))
	rc.mux.Handle("POST /api/kb/{id}/rss", rc.kbAddSourcesChain(rssHandler.CreateRSSFeed))
	rc.mux.Handle("GET /api/kb/{id}/rss", rc.kbSourceListChain(rssHandler.ListRSSFeeds))
	rc.mux.Handle("PATCH /api/kb/{id}/rss/{feedId}", rc.kbManageSourcesChain(rssHandler.UpdateRSSFeed))
	rc.mux.Handle("DELETE /api/kb/{id}/rss/{feedId}", rc.kbManageSourcesChain(rssHandler.DeleteRSSFeed))
	rc.mux.Handle("POST /api/kb/{id}/rss/{feedId}/poll", rc.kbManageSourcesChain(rssHandler.TriggerPoll))

	// Confluence connections (auth only, user-level)
	confluenceHandler := confluence.NewHandler(confluence.NewStore(rc.infra.db.Main), rc.cfg.JWTSecret, rc.infra.asynqClient)
	// R60: wire the spreadsheet table dropper so deleting a source also
	// drops the `tabular.sheet_*` tables its files materialised.
	// DeleteConfluenceSource relies on files.confluence_source_id ON
	// DELETE CASCADE, which removes the files rows but never drops the
	// physical tables (C1/R20, R60).
	confluenceHandler.SetTableDropper(tabular.NewMaterializer(rc.infra.db.Main))
	rc.mux.Handle("GET /api/confluence/connections", rc.authMw.Authenticate(http.HandlerFunc(confluenceHandler.GetConnection)))
	rc.mux.Handle("POST /api/confluence/connections", rc.authMw.Authenticate(http.HandlerFunc(confluenceHandler.CreateConnection)))
	rc.mux.Handle("PUT /api/confluence/connections/{id}", rc.authMw.Authenticate(http.HandlerFunc(confluenceHandler.UpdateConnection)))
	rc.mux.Handle("DELETE /api/confluence/connections/{id}", rc.authMw.Authenticate(http.HandlerFunc(confluenceHandler.DeleteConnection)))
	rc.mux.Handle("POST /api/confluence/connections/{id}/verify", rc.authMw.Authenticate(http.HandlerFunc(confluenceHandler.VerifyConnection)))
	rc.mux.Handle("GET /api/confluence/spaces", rc.authMw.Authenticate(http.HandlerFunc(confluenceHandler.ListSpaces)))
	rc.mux.Handle("GET /api/confluence/spaces/{spaceKey}/pages", rc.authMw.Authenticate(http.HandlerFunc(confluenceHandler.ListSpacePages)))
	rc.mux.Handle("GET /api/confluence/spaces/{spaceKey}/pages/all", rc.authMw.Authenticate(http.HandlerFunc(confluenceHandler.ListAllSpacePages)))
	rc.mux.Handle("GET /api/confluence/pages/{pageId}/children", rc.authMw.Authenticate(http.HandlerFunc(confluenceHandler.ListPageChildren)))

	// Confluence sources (KB-level)
	rc.mux.Handle("POST /api/kb/{id}/confluence-sources", rc.kbAddSourcesChain(confluenceHandler.CreateSource))
	rc.mux.Handle("GET /api/kb/{id}/confluence-sources", rc.kbSourceListChain(confluenceHandler.ListSources))
	rc.mux.Handle("PATCH /api/kb/{id}/confluence-sources/{sourceId}", rc.kbManageSourcesChain(confluenceHandler.UpdateSource))
	rc.mux.Handle("DELETE /api/kb/{id}/confluence-sources/{sourceId}", rc.kbManageSourcesChain(confluenceHandler.DeleteSource))
	rc.mux.Handle("POST /api/kb/{id}/confluence-sources/{sourceId}/sync", rc.kbManageSourcesChain(confluenceHandler.TriggerSync))

	// Git repo sources (KB-level)
	gitRepoHandler := gitrepo.NewHandler(gitrepo.NewStore(rc.infra.db.Main), rc.cfg.JWTSecret, rc.infra.asynqClient)
	// R60: wire the spreadsheet table dropper so deleting a source also
	// drops the `tabular.sheet_*` tables its files materialised.
	// DeleteGitRepoSource relies on files.git_repo_source_id ON DELETE
	// CASCADE, which removes the files rows but never drops the physical
	// tables (C1/R20, R60).
	gitRepoHandler.SetTableDropper(tabular.NewMaterializer(rc.infra.db.Main))
	rc.mux.Handle("POST /api/kb/{id}/git-repos", rc.kbAddSourcesChain(gitRepoHandler.CreateSource))
	// The lookup makes an outbound ls-remote to a user-supplied host, so it
	// runs through the same SSRF-safe transport as the worker's clone and
	// has its own per-user budget (the dialog looks up as the user types).
	gitrepo.InstallSafeGitTransport(fetcher.SafeHTTPClient(0).Transport)
	gitLookupRL := middleware.NewRedisRateLimiter(rc.infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 30, Window: time.Minute, Category: "git_repo_lookup", Key: userRateKey,
	})
	rc.mux.Handle("POST /api/kb/{id}/git-repos/lookup",
		rc.kbAddSourcesChain(gitLookupRL.Middleware(http.HandlerFunc(gitRepoHandler.LookupRepo)).ServeHTTP))
	rc.mux.Handle("GET /api/kb/{id}/git-repos", rc.kbSourceListChain(gitRepoHandler.ListSources))
	rc.mux.Handle("PATCH /api/kb/{id}/git-repos/{sourceId}", rc.kbManageSourcesChain(gitRepoHandler.UpdateSource))
	rc.mux.Handle("DELETE /api/kb/{id}/git-repos/{sourceId}", rc.kbManageSourcesChain(gitRepoHandler.DeleteSource))
	rc.mux.Handle("POST /api/kb/{id}/git-repos/{sourceId}/sync", rc.kbManageSourcesChain(gitRepoHandler.TriggerSync))

	// Web search (KB view permission)
	webSearchHandler := websearch.NewHandler(rc.chatStore)
	rc.mux.Handle("POST /api/kb/{id}/websearch", rc.kbUseChain(webSearchHandler.WebSearch))

	// Knowledge-graph overview (frontend mind map) — KB view permission.
	// Returns empty nodes/edges on KBs without KG extraction.
	// kgStore was created in setupRoutes and propagated via rc so it is
	// shared with the graph_search MCP tool (registerChatRoutes) and the
	// KG file-eventer hook.
	rc.kgGraphHandler = kggraph.NewHandler(rc.kgStore)
	rc.mux.Handle("GET /api/kb/{id}/graph", rc.kbViewChain(rc.kgGraphHandler.GetGraph))
	rc.mux.Handle("GET /api/kb/{id}/graph/stream", rc.kbViewChain(rc.kgGraphHandler.StreamGraph))
	rc.mux.Handle("GET /api/kb/{id}/graph/entity/{entityId}", rc.kbViewChain(rc.kgGraphHandler.GetEntity))

	// Adding sources needs the addSources capability (edit role plus
	// editor_add_sources and editor_see_sources; KB admin and above always;
	// a viewer never). add-sources is also where the web search's
	// "add to KB" lands.
	rc.mux.Handle("POST /api/kb/{id}/add-sources", rc.kbAddSourcesChain(rc.filesHandler.AddSources))
	// Fetch a URL and either preview its extracted content (previewOnly=true)
	// or ingest it into the KB via the URL-processing pipeline. Uses the
	// shared Fetcher when available (browser fallback + readability).
	rc.mux.Handle("POST /api/kb/{id}/fetch-url", rc.kbAddSourcesChain(rc.filesHandler.FetchURL))
	rc.mux.Handle("POST /api/kb/{id}/text", rc.kbAddSourcesChain(rc.filesHandler.AddTextSource))
	// Web sources (crawls, fetched pages; migration 0125): listed like the
	// topic's feeds, managed (schedule, pause, sync now, remove) like them.
	rc.mux.Handle("GET /api/kb/{id}/web-sources", rc.kbSourceListChain(rc.filesHandler.ListWebSourcesHandler))
	rc.mux.Handle("PATCH /api/kb/{id}/web-sources/{sourceId}", rc.kbManageSourcesChain(rc.filesHandler.UpdateWebSourceHandler))
	rc.mux.Handle("DELETE /api/kb/{id}/web-sources/{sourceId}", rc.kbManageSourcesChain(rc.filesHandler.DeleteWebSourceHandler))
	rc.mux.Handle("POST /api/kb/{id}/web-sources/{sourceId}/sync", rc.kbManageSourcesChain(rc.filesHandler.SyncWebSourceHandler))

	// Crawl is async: the POST enqueues a TypeCrawl job onto rag-quick and
	// returns a jobId immediately; the BFS crawl itself runs in a worker
	// (see internal/worker/crawl.go) so Chromium doesn't live in the
	// HTTP server process. The client polls the status endpoint until the
	// job reaches a terminal state and the pages list is in Redis.
	crawlerHandler := crawler.NewHandler(rc.infra.asynqClient, rc.asynqInspector, rc.infra.rdb.Client)
	rc.mux.Handle("POST /api/kb/{id}/crawl", rc.kbAddSourcesChain(crawlerHandler.Crawl))
	rc.mux.Handle("GET /api/kb/{id}/crawl/status/{jobId}", rc.kbSourceListChain(crawlerHandler.GetCrawlStatus))
}

func registerChatTurnRoutes(ctx context.Context, rc *routeCtx, hook chatturn.StateChangeHook) (func(), *chatturn.Runner, *chatturn.Handler) {
	store := chatturn.NewStore(rc.infra.db.Main, rc.chatStore, hook)
	relay := chatturn.NewRelay(rc.infra.rdb.Client)
	runner := chatturn.NewRunner(ctx, store, relay, siteconfig.NewStore(rc.infra.db.Main))
	h := chatturn.NewHandler(store, relay, runner, rc.kbAccessStore, rc.authMw, chat.StripCitationMarkers)

	rc.mux.Handle("POST /api/chats/{id}/read", rc.authMw.Authenticate(http.HandlerFunc(h.MarkRead)))
	rc.mux.Handle("POST /api/chats/{id}/unread", rc.authMw.Authenticate(http.HandlerFunc(h.MarkUnread)))
	rc.mux.Handle("GET /api/chats/{id}/turns", rc.authMw.Authenticate(http.HandlerFunc(h.List)))
	rc.mux.Handle("GET /api/chats/{id}/turns/{turnId}/stream", rc.authMw.Authenticate(http.HandlerFunc(h.Stream)))
	rc.mux.Handle("POST /api/chats/{id}/turns/{turnId}/cancel", rc.authMw.Authenticate(http.HandlerFunc(h.Cancel)))

	maintenanceCtx, cancelMaintenance := context.WithCancel(ctx)
	maintenanceDone := make(chan struct{})
	safego.GoCtx(maintenanceCtx, func() {
		defer close(maintenanceDone)
		runner.Maintain(maintenanceCtx)
	})
	// Drain in parallel with HTTP shutdown so live attachments can reconnect
	// and the grace window fits inside the server's shutdown budget.
	stop := sync.OnceFunc(func() {
		drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := runner.Shutdown(drainCtx); err != nil {
			logctx.From(ctx).Warn("chatturn: shutdown", "error", err)
		}
		cancelMaintenance()
		<-maintenanceDone
	})
	rc.infra.onShutdown = append(rc.infra.onShutdown, stop)
	return stop, runner, h
}

// The authenticated agent surface has two user-keyed Redis budgets.
func (rc *routeCtx) agentChatChain(h http.HandlerFunc) http.Handler {
	return rc.agentLimit("agent_chat", 20, h)
}

// AgentGenerateChain meters model-backed agent actions such as context compaction.
func (rc *routeCtx) AgentGenerateChain(h http.HandlerFunc) http.Handler {
	return rc.agentLimit("agent_generate", 10, h)
}

func (rc *routeCtx) pluginWebhookChain(h http.HandlerFunc) http.Handler {
	limit := middleware.NewRedisRateLimiter(rc.infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 60, Window: time.Minute, Category: "plugin_webhook", FailClosed: true,
	})
	return limit.Middleware(h)
}

func (rc *routeCtx) agentLimit(category string, maxRequests int, h http.HandlerFunc) http.Handler {
	limit := middleware.NewRedisRateLimiter(rc.infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: maxRequests, Window: time.Minute, Category: category, Key: userRateKey,
	})
	return rc.authMw.Authenticate(limit.Middleware(h))
}

func registerChatRoutes(ctx context.Context, rc *routeCtx, chatRL, starterRL, generateRL *middleware.RedisRateLimiter, turnRunner *chatturn.Runner, turnReader *chatturn.Handler) {
	// Phase 2 §2.1: build the MCP registry and register the in-process
	// built-in tools (kb_search, web_search). Per-KB remote MCP servers
	// (if any) are added via Registry.Configure on demand from the chat
	// hot path or admin-knob flips. The registry is wired into the chat
	// handler as a tool dispatcher — actual use is gated by the
	// chat_use_mcp_tools site_config flag (default off).
	mcpRegistry := mcp.NewRegistry()
	mcpRegistry.RegisterBuiltin(builtin.NewKbSearch(rc.searchService))
	// AP-B1 Phase B retrieval-tier expansion: keyword_search (BM25-only,
	// fast exact-match), chunk_read (sibling navigation), and
	// document_outline (heading breadcrumbs). All three reuse the
	// shared per-KB chunks-table cache on SearchService — first call
	// per KB pays one probe query, subsequent calls hit the sync.Map.
	mcpRegistry.RegisterBuiltin(builtin.NewKeywordSearch(rc.searchService))
	mcpRegistry.RegisterBuiltin(builtin.NewCountMentions(rc.searchService))
	mcpRegistry.RegisterBuiltin(builtin.NewChunkRead(rc.searchService))
	mcpRegistry.RegisterBuiltin(builtin.NewDocumentOutline(rc.searchService))

	// Date-aware listing: recent_documents lists files added to a KB in a
	// date window. Gated by chat_date_tools_enabled (default off); the
	// answer LLM computes the window from the injected current date.
	dateToolsEnabled := func(ctx context.Context) bool {
		return chat.ChatDateToolsEnabled(ctx, rc.chatStore)
	}
	dateToolsMaxResults := func(ctx context.Context) int {
		return chat.ChatDateToolsMaxResults(ctx, rc.chatStore)
	}
	mcpRegistry.RegisterBuiltin(builtin.NewRecentDocuments(
		builtin.NewPgxRecentDocsStore(rc.infra.db.Main), dateToolsEnabled, dateToolsMaxResults))

	// AP-B2 non-retrieval tools: calculator (in-process arithmetic),
	// sql_query (read-only SELECT against allowlisted tables),
	// code_exec (Python in the sandbox service). The sql_query tool MUST run
	// against a SELECT-only role — operators configure it via
	// JUSTRAG_DB_URL_READONLY. Fail closed: when that role is unset or
	// unreachable (sqlToolDB == nil) we register a disabled stub rather
	// than falling through to the read/write main pool, so flipping
	// chat_use_mcp_tools on without provisioning the role cannot expose
	// the RW pool to LLM-authored SQL. The tool's string validator is
	// defence-in-depth only; the role's GRANTs are the real boundary, and
	// they are not scoped per user or KB — hence the global-only
	// chat_sql_query_enabled gate (default off), checked per call.
	mcpRegistry.RegisterBuiltin(builtin.NewCalculator())
	if rc.infra.sqlToolDB != nil {
		sqlQueryEnabled := func(ctx context.Context) bool {
			return chat.ChatSQLQueryEnabled(ctx, rc.chatStore)
		}
		mcpRegistry.RegisterBuiltin(builtin.NewSQLQuery(rc.infra.sqlToolDB, sqlQueryEnabled))
	} else {
		slog.Warn("sql_query tool registered in disabled state; set JUSTRAG_DB_URL_READONLY to a SELECT-only role to enable it")
		mcpRegistry.RegisterBuiltin(builtin.NewSQLQueryUnconfigured())
	}
	codeExecEnabled := func(ctx context.Context) bool {
		return chat.ChatCodeExecEnabled(ctx, rc.chatStore)
	}
	userFileStore := userfiles.NewStore(rc.infra.db.Main)
	// A chat that offers code_exec asks chat.ChatCodeExecAvailable first and
	// attaches a codeexec.Turn; without one the tool refuses.
	codeExecutor := newCodeExecutor(rc.cfg, userFileStore, rc.infra.stor,
		userfiles.NewIngester(userFileStore, rc.infra.stor, userFileQuota{reader: rc.chatStore}))
	var runCode func(context.Context, string) (mcp.ToolResult, error)
	if codeExecutor != nil {
		runCode = codeExecutor.Run
	}
	mcpRegistry.RegisterBuiltin(builtin.NewCodeExec(runCode, codeExecEnabled))

	tabularEnabled := func(ctx context.Context) bool {
		return chat.ChatTabularQueryEnabled(ctx, rc.chatStore)
	}
	if rc.infra.sqlToolDB != nil {
		mcpRegistry.RegisterBuiltin(builtin.NewTableQuery(rc.infra.sqlToolDB, sqlexec.NewReadOnly(rc.infra.sqlToolDB), tabularEnabled))
	} else {
		mcpRegistry.RegisterBuiltin(builtin.NewTableQueryUnconfigured())
	}

	// AP-C3 graph_search: traverses kg_entities + kg_edges populated
	// by the AP-C1 ingestion stage. The KG read-side store is
	// created once in setupRoutes and propagated via rc.kgStore so it is
	// shared between the MCP tool (planner-callable), the AP-C4 router
	// heuristic (chat pre-step), the graph handler (registerKBRoutes), and
	// the KG file-eventer hook (filesHandler).
	mcpRegistry.RegisterBuiltin(builtin.NewGraphSearch(rc.kgStore))

	// AP-D1 long-term memory: per-user durable facts. Wired only
	// when chat_longmem_enabled flips it on; the chat handler's
	// nil-store branch short-circuits otherwise.
	longmemStore := longmem.NewPgStore(rc.infra.db.Main)
	webClient := research.NewWebClient(rc.chatStore, rc.sharedFetcher)
	mcpRegistry.RegisterBuiltin(builtin.NewWebSearch(webClient))

	// Phase 2 §2.3: chat-session memory store + the corresponding MCP
	// built-in tools (memory_read / memory_write). The session-memory
	// store is shared between the chat handler (which reads it at turn
	// start to prepend the Conversation memory: block) and the MCP
	// tools (which read/write it as the LLM directs).
	sessionMemoryStore := sessionmem.NewRedisStore(rc.infra.rdb.Client, sessionmem.DefaultTTL)
	mcpRegistry.RegisterBuiltin(builtin.NewMemoryRead(sessionMemoryStore))
	// Per-turn rate limiting is enforced via a context-attached
	// sessionmem.WriteCounter (see chat handler) — the production
	// memory_write tool reads it via sessionmem.FromContext. Passing
	// nil here means "no override; honor the per-turn counter the
	// caller attached".
	mcpRegistry.RegisterBuiltin(builtin.NewMemoryWrite(sessionMemoryStore, nil))

	// AP-A4: adapter that translates the KB membership list
	// result into the candidate shape the chat-side router expects.
	// Lives here in routes (the wiring layer) instead of inside the
	// chat package so the chat package doesn't gain a dependency on
	// kb just for this one feature.
	kbRouterLister := &kbRouterCandidateAdapter{store: rc.kbStore}

	// Deterministic tabular router (design §5.1): answers spreadsheet
	// questions with one validated read-only SQL statement and hands
	// retrieval its two hints (quoted id phrases, forced simple BM25 arm).
	// Built ONLY when the SELECT-only role is configured and reachable —
	// same boundary as the sql_query / table_query tools: LLM-authored SQL
	// never touches the read/write pool. Left nil otherwise, which makes
	// the router a no-op on every chat turn.
	// tabularCatalog is the single main-pool tabular.Catalog instance shared
	// by the router, the chart-guidance gate (WithTabularCatalog) and the
	// SQL query-log writer (WithTabularQueryLog) — all three read/write the
	// same tabular_* tables, so one *Catalog per pool is all that's needed.
	tabularCatalog := tabular.NewCatalog(rc.infra.db.Main)

	var tabularRouter *chat.TabularRouter
	if rc.infra.sqlToolDB != nil {
		tabularRouter = chat.NewTabularRouter(
			tabularCatalog,
			sqlexec.NewReadOnly(rc.infra.sqlToolDB),
			func(ctx context.Context, req ai.TabularSQLRequest, kbID, model string) (ai.TabularSQLProposal, error) {
				return ai.GenerateTabularSQL(ctx, rc.aiResolver, req, kbID, model)
			},
			// Fallback config only: the chat paths resolve the six keys
			// themselves from the per-KB overlaid reader and pass the
			// result via TabularRouterInput.Config. This closure reads the
			// GLOBAL reader, so it would miss a per-KB override.
			func(ctx context.Context) chat.TabularRouterConfig {
				return chat.ResolveTabularRouterConfig(ctx, rc.chatStore)
			},
		)
	} else if chat.ChatTabularQueryEnabled(context.Background(), rc.chatStore) {
		// Only worth an operator's attention when the tabular feature is
		// actually switched on — otherwise the missing read-only role is
		// the expected state, not a misconfiguration.
		slog.Warn("tabular router disabled although chat_tabular_query_enabled is on; set JUSTRAG_DB_URL_READONLY to a SELECT-only role to enable the deterministic spreadsheet path")
	}

	chatOpts := []chat.HandlerOption{
		chat.WithAgentHistory(rc.chatStore),
		chat.WithAsyncTurns(turnRunner, turnReader, rc.chatStore),
		chat.WithRedis(rc.infra.rdb.Client),
		chat.WithCodeExecutor(codeExecutor),
		chat.WithSiteConfigReader(rc.chatStore),
		chat.WithKBConfigStore(rc.kbConfigStore),
		chat.WithKBAccess(rc.kbAccessStore),
		feedbackHookOption(rc),
		chat.WithAsynqClient(rc.infra.asynqClient),
		chat.WithToolDispatcher(&chat.MCPDispatcher{Registry: mcpRegistry, SiteConfig: rc.chatStore}),
		chat.WithSessionMemory(sessionMemoryStore),
		chat.WithKBRouterCandidates(kbRouterLister),
		chat.WithKGStore(rc.kgStore),
		chat.WithLongmemStore(longmemStore),
		chat.WithTabularCatalog(tabularCatalog),
		// SQL audit log (Task 7, R26): one tabular_query_log row per turn
		// the router had an opinion on, written post-response with the AI
		// message id. Same catalog/pool as the router above.
		chat.WithTabularQueryLog(tabularCatalog),
		// Phase F RAPTOR: vector.ChunkService implements the
		// RaptorDescendantsResolver shape via
		// GetRaptorDescendantLeafContentsAcrossDims. When summary
		// chunks land in the citation pool the validator expands
		// them to their leaf descendants for the n-gram check.
		chat.WithRaptorDescendantsResolver(rc.chunkService),
		// Corpus-table: vector.ChunkService satisfies CorpusChunkReader
		// via GetChunksByFileID — used by RunCorpusTableChat to assemble
		// full per-file text for comparison queries.
		chat.WithCorpusChunks(rc.chunkService),
		chat.WithFileExcerpts(rc.chunkService),
		// Document-check agent: ready files of a topic, inlined as rules.
		chat.WithTopicFileLister(topicFileLister{store: rc.kbStore}),
		// Topic agent mode: answers with the allowlisted registry tools on
		// ADK, with the same model resolution as every other chat call.
		chat.WithTopicAgent(chat.TopicAgentDeps{Registry: mcpRegistry, Models: adkbridge.NewModelFactory(rc.aiResolver)}),
		// In-chat document comparison: Redis-backed store for parsed
		// uploaded attachments (compared against a KB, never ingested).
		// Reuses the shared Redis client. TTL is read once at startup from
		// chat_compare_attachment_ttl_hours (default 24h); changes need a
		// restart. NewRedisStore guards ttl<=0 → chatattach.DefaultTTL.
		// parserFactory is left unset — the handler's lazy attachmentFactory()
		// falls back to parser.DefaultFactoryWith(nil).
		chat.WithAttachmentStore(chatattach.NewRedisStore(
			rc.infra.rdb.Client,
			time.Duration(chat.CompareAttachmentTTLHours(context.Background(), rc.chatStore))*time.Hour,
		)),
		// Deterministic recency listing for "what is new / recently
		// added" queries: window-scoped retrieval + complete file
		// listing addendum. Reuses the recent_documents store; the
		// adapter exists because chat cannot import mcp/builtin
		// (import cycle).
		chat.WithRecencyLister(recencylister.New(rc.infra.db.Main)),
		// nil when no read-only DSN is configured — the option is safe to
		// pass unconditionally (the router is nil-receiver safe and the
		// chat paths skip a nil pointer outright).
		chat.WithTabularRouter(tabularRouter),
		chat.WithUsageRecorder(usage.NewRecorder(rc.infra.db.Main)),
		// Freshness dates on the answer's sources: one batched
		// created_at/published_at lookup per turn, stamped onto the
		// sources before they are streamed and persisted.
		chat.WithFileDates(&fileDatesAdapter{store: rc.filesStore}),
		// KB-less library chat (user file library, phase 3): the chat store
		// holds the library chats + file refs, the userfiles store resolves
		// files owner-scoped, and the text source parses with the same
		// built-in factory the comparison-attachment upload falls back to
		// (KbID "" → global provider; no transcriber on the server).
		chat.WithLibraryChat(
			rc.chatStore,
			userfiles.NewStore(rc.infra.db.Main),
			libraryTextSource(ctx, rc),
		),
		// Chat attachments (migration 0090): chat-scoped user files stored
		// through the library ingester (shared quota and dedup), read with the
		// library text source above, removed through the cascade deleter.
		chat.WithChatAttachments(
			rc.chatStore,
			userfiles.NewIngester(userfiles.NewStore(rc.infra.db.Main), rc.infra.stor, userFileQuota{reader: rc.chatStore}),
			rc.cascadeDeleter,
			tabularUploadLimits{reader: rc.chatStore},
		),
	}
	savedResults := agentresults.New(rc.infra.db.Main, rc.infra.stor)
	chatOpts = append(chatOpts, chat.WithSavedResults(savedResults))
	if rc.agentDecisionStore != nil {
		chatOpts = append(chatOpts, chat.WithDecisionRecorder(&decisionRecorderAdapter{store: rc.agentDecisionStore}))
	}
	chatHandler := chat.NewHandler(rc.chatStore, rc.aiResolver, rc.searchService, chatOpts...)
	agentChatConfluence := confluence.NewStore(rc.infra.db.Main)
	agentChat := chat.NewAgentChatHandler(chat.AgentChatDeps{
		CodeExecutor:  codeExecutor,
		PluginQueue:   rc.infra.asynqClient,
		Store:         rc.chatStore,
		SiteConfig:    rc.chatStore,
		KBConfig:      rc.kbConfigStore,
		AI:            rc.aiResolver,
		Search:        rc.searchService,
		Registry:      mcpRegistry,
		WebSearch:     webClient,
		WebFetcher:    rc.sharedFetcher,
		Sessions:      adkbridge.NewPGSessionService(rc.infra.db.Main),
		Auth:          rc.authMw,
		Runs:          adkbridge.NewRunStore(rc.infra.db.Main, 24*time.Hour),
		Usage:         usage.NewRecorder(rc.infra.db.Main),
		TurnRunner:    turnRunner,
		TurnReader:    turnReader,
		SessionMemory: sessionMemoryStore,
		// Bridge-only write tools (never registered in mcpRegistry).
		Importer:        confluence.NewImporter(agentChatConfluence, rc.infra.asynqClient),
		ConfluenceConns: agentChatConfluence,
		Library:         rc.filesHandler,
		LibraryFiles:    userfiles.NewIngester(userfiles.NewStore(rc.infra.db.Main), rc.infra.stor, userFileQuota{reader: rc.chatStore}),
		Results:         savedResults,
		Files:           rc.filesStore,
		FileDates:       &fileDatesAdapter{store: rc.filesStore},
	})

	installPlatformPlugins(ctx, rc.chatStore)

	// Phase 2 admin UI: load configured remote MCP servers from
	// site_configs at startup and expose status / reload endpoints so
	// admins can edit the config and apply it without restarting. The
	// registry is the same instance the chat handler dispatches against,
	// so a successful reload takes effect on the next chat request.
	//
	// Bounded context: without a deadline a slow/unreachable remote MCP
	// server would block server startup indefinitely. 15s comfortably
	// covers the per-server dialTimeout used by probeServers while still
	// failing fast enough that operators notice. Parented to the server ctx
	// (not context.Background) so a SIGTERM during init aborts the probe
	// instead of holding startup for the full 15s.
	mcpStartupCtx, mcpStartupCancel := context.WithTimeout(ctx, 15*time.Second)
	adminmcp.LoadAndApplyAtStartup(mcpStartupCtx, mcpRegistry, rc.chatStore)
	mcpStartupCancel()
	mcpAdminHandler := adminmcp.NewHandler(mcpRegistry, rc.chatStore)
	rc.mux.Handle("GET /api/admin/mcp/status", rc.adminChain(mcpAdminHandler.GetStatus))
	rc.mux.Handle("POST /api/admin/mcp/reload", rc.adminChain(mcpAdminHandler.PostReload))
	genContentHandler := gencontent.NewHandler(rc.genContentStore)

	// Generated content listing (high-frequency polling)
	rc.mux.Handle("GET /api/kb/{id}/generated-content", rc.kbViewChain(genContentHandler.ListGenContent))

	// Chat — listing
	rc.mux.Handle("GET /api/kb/{id}/chats", rc.kbViewChain(chatHandler.ListChats))
	// Starter questions for an empty chat, generated from the KB's documents
	// by an LLM call — behind their own "starter_questions" limiter (see
	// starterRL), wrapped outside the auth chain like the generate routes.
	rc.mux.Handle("GET /api/kb/{id}/starter-questions", starterRL.Middleware(rc.kbViewChain(chatHandler.StarterQuestions)))
	// A description draft for the start page editor, from the same documents:
	// one synchronous LLM call for KB admins, on the generate budget.
	rc.mux.Handle("POST /api/kb/{id}/description/generate", generateRL.Middleware(middleware.Timeout(90*time.Second)(rc.kbAdminChain(chatHandler.GenerateDescription))))

	// Chat — messages and deletion (auth only, ownership checked in handler)
	rc.mux.Handle("GET /api/chat/rag-system-prompt", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.RAGSystemPrompt)))
	rc.mux.Handle("GET /api/chats", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.ListAllChats)))
	rc.mux.Handle("GET /api/chats/{id}", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.GetChat)))
	rc.mux.Handle("GET /api/chats/{id}/messages", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.GetMessages)))
	rc.mux.Handle("GET /api/chats/{id}/tool-calls/{callId}/code", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.GetAgentToolCode)))
	rc.mux.Handle("DELETE /api/chats/{id}", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.DeleteChat)))
	rc.mux.Handle("PATCH /api/chats/{id}", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.RenameChat)))
	// The user's own sections of the chat history; a chat is filed in one
	// with PUT /api/chats/{id}/pin.
	chatSections := chat.NewSectionsHandler(chat.NewSectionStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/chat-sections", rc.authMw.Authenticate(http.HandlerFunc(chatSections.List)))
	rc.mux.Handle("POST /api/chat-sections", rc.authMw.Authenticate(http.HandlerFunc(chatSections.Create)))
	rc.mux.Handle("PUT /api/chat-sections/order", rc.authMw.Authenticate(http.HandlerFunc(chatSections.SetOrder)))
	rc.mux.Handle("PATCH /api/chat-sections/{id}", rc.authMw.Authenticate(http.HandlerFunc(chatSections.Rename)))
	rc.mux.Handle("DELETE /api/chat-sections/{id}", rc.authMw.Authenticate(http.HandlerFunc(chatSections.Delete)))
	rc.mux.Handle("PUT /api/chats/pin-order", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.SetPinnedOrder)))
	rc.mux.Handle("PUT /api/chats/{id}/pin", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.PinChat)))
	rc.mux.Handle("DELETE /api/chats/{id}/pin", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.UnpinChat)))
	rc.mux.Handle("POST /api/chats/{id}/branch", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.BranchChat)))
	// How the owner left the chat on screen (side panel, details card).
	viewState := chat.NewViewStateHandler(chat.NewViewStateStore(rc.infra.db.Main))
	rc.mux.Handle("GET /api/chats/{id}/view-state", rc.authMw.Authenticate(http.HandlerFunc(viewState.Get)))
	rc.mux.Handle("PUT /api/chats/{id}/view-state", rc.authMw.Authenticate(http.HandlerFunc(viewState.Put)))

	// Chat — send message (KB view permission). The rate limiter wraps the
	// auth chain from the outside so unauthenticated requests don't consume
	// quota — matching the pattern used by registerContentGenRoutes.
	rc.mux.Handle("POST /api/kb/{id}/chat", chatRL.Middleware(rc.kbUseChain(chatHandler.SendMessage)))
	// Agentic chat (AG-UI). 404 unless chat_agent_chat_enabled is on for the
	// KB; same auth + KB-view chain and "chat" rate limiter as the route above.
	rc.mux.Handle("GET /api/admin/agent-plugins", rc.adminChain(agentChat.AdminPlugins))
	rc.mux.Handle("POST /api/admin/agent-plugins", rc.adminChain(agentChat.AdminPlugins))
	rc.mux.Handle("GET /api/admin/agent-plugins/{id}", rc.adminChain(agentChat.AdminPlugins))
	rc.mux.Handle("PUT /api/admin/agent-plugins/{id}", rc.adminChain(agentChat.AdminPlugins))
	rc.mux.Handle("DELETE /api/admin/agent-plugins/{id}", rc.adminChain(agentChat.AdminPlugins))
	rc.mux.Handle("POST /api/webhooks/agent-plugins/{id}", rc.pluginWebhookChain(agentChat.PluginWebhook))
	rc.mux.Handle("POST /api/admin/agent-plugins/{id}/webhook-secret", rc.adminChain(agentChat.AdminPlugins))
	rc.mux.Handle("DELETE /api/admin/agent-plugins/{id}/webhook-secret", rc.adminChain(agentChat.AdminPlugins))
	rc.mux.Handle("POST /api/admin/agent-plugins/{id}/sync", rc.adminChain(agentChat.AdminPlugins))
	rc.mux.Handle("POST /api/admin/agent-plugins/{id}/activate", rc.adminChain(agentChat.AdminPlugins))
	rc.mux.Handle("POST /api/admin/agent-plugins/upload", rc.pluginUploadChain(agentChat.AdminPluginUpload))
	rc.mux.Handle("POST /api/admin/agent-plugins/{id}/upload", rc.pluginUploadChain(agentChat.AdminPluginUpload))
	rc.mux.Handle("GET /api/agents/{agentId}/plugins", rc.authMw.Authenticate(http.HandlerFunc(agentChat.UserPlugins)))
	rc.mux.Handle("PUT /api/agents/{agentId}/plugins", rc.authMw.Authenticate(http.HandlerFunc(agentChat.UserPlugins)))
	rc.mux.Handle("GET /api/agents/{agentId}/skills", rc.authMw.Authenticate(http.HandlerFunc(agentChat.UserSkills)))
	rc.mux.Handle("GET /api/admin/agents", rc.adminChain(agentChat.AdminAgents))
	rc.mux.Handle("PUT /api/admin/agents/{agentId}", rc.adminChain(agentChat.UpdateAgent))
	rc.mux.Handle("GET /api/chats/{id}/agent-events", rc.adminChain(agentChat.AgentEvents))
	rc.mux.Handle("GET /api/agents", rc.authMw.Authenticate(http.HandlerFunc(agentChat.ListAgents)))
	rc.mux.Handle("GET /api/agents/{agentId}/chats", rc.authMw.Authenticate(http.HandlerFunc(agentChat.ListAgentChats)))
	rc.mux.Handle("GET /api/chats/{id}/context", rc.authMw.Authenticate(http.HandlerFunc(agentChat.GetAgentContext)))
	rc.mux.Handle("PUT /api/chats/{id}/topics/{kbId}", rc.authMw.Authenticate(http.HandlerFunc(agentChat.ChatTopics)))
	rc.mux.Handle("DELETE /api/chats/{id}/topics/{kbId}", rc.authMw.Authenticate(http.HandlerFunc(agentChat.ChatTopics)))
	rc.mux.Handle("POST /api/chats/{id}/context/compact", rc.AgentGenerateChain(agentChat.CompactAgentContext))
	rc.mux.Handle("POST /api/agents/{agentId}/agui/chat", rc.agentChatChain(agentChat.SendAgent))
	rc.mux.Handle("POST /api/kb/{id}/agui/chat", chatRL.Middleware(rc.kbUseChain(agentChat.ServeHTTP)))
	// In-chat document comparison: upload a document to compare against the KB.
	// Same auth + KB-view ACL chain and "chat" rate limiter as the chat send route —
	// the upload triggers synchronous parsing + a Redis write, so it must be metered.
	rc.mux.Handle("POST /api/kb/{id}/chat/attachment", chatRL.Middleware(rc.kbUseChain(chatHandler.UploadAttachment)))
	// Chat attachments as context: own budget, counted per user after
	// authentication (the composer uploads several files at once, which would
	// drain the per-IP chat budget the message itself needs).
	attachRL := middleware.NewRedisRateLimiter(rc.infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 60, Window: time.Minute, Category: "chat_attachments", Key: userRateKey,
	})
	rc.mux.Handle("POST /api/kb/{id}/chat/attachments",
		rc.kbUseChain(attachRL.Middleware(http.HandlerFunc(chatHandler.UploadChatAttachment)).ServeHTTP))

	// KB-less library chat (owner-only; ownership checked in the handler).
	// The send route shares the KB chat rate limiter, wrapped outside auth.
	// Messages and deletion reuse GET /api/chats/{id}/messages and
	// DELETE /api/chats/{id} above.
	rc.mux.Handle("POST /api/library/chat", chatRL.Middleware(rc.authMw.Authenticate(http.HandlerFunc(chatHandler.SendLibraryMessage))))
	rc.mux.Handle("GET /api/library/chats", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.ListLibraryChats)))
	rc.mux.Handle("GET /api/library/chats/{id}", rc.authMw.Authenticate(http.HandlerFunc(chatHandler.GetLibraryChat)))

	rc.mux.Handle("POST /api/library/chats/{chatId}/messages/{messageId}/feedback",
		rc.authMw.Authenticate(http.HandlerFunc(chatHandler.SubmitFeedback)))

	// Chat — feedback
	rc.mux.Handle("POST /api/kb/{id}/chats/{chatId}/messages/{messageId}/feedback", rc.kbUseChain(chatHandler.SubmitFeedback))
}

func registerFileRoutes(rc *routeCtx) {
	rc.mux.Handle("GET /api/files/{id}/download", rc.authMw.Authenticate(http.HandlerFunc(rc.filesHandler.Download)))
	// The in-app preview's read of a source file: previewSources, which the
	// download flag also grants. The gate is handler-internal (no {id} KB in
	// the path), like download and text.
	rc.mux.Handle("GET /api/files/{id}/preview", rc.authMw.Authenticate(http.HandlerFunc(rc.filesHandler.Preview)))
	rc.mux.Handle("GET /api/files/{id}/text", rc.authMw.Authenticate(http.HandlerFunc(rc.filesHandler.Text)))
	rc.mux.Handle("GET /api/files/{id}/version", rc.authMw.Authenticate(http.HandlerFunc(rc.filesHandler.Version)))
	rc.mux.Handle("DELETE /api/files/{id}", rc.authMw.Authenticate(http.HandlerFunc(rc.filesHandler.Delete)))
	rc.mux.Handle("POST /api/files/{id}/retry", rc.authMw.Authenticate(http.HandlerFunc(rc.filesHandler.Retry)))
	rc.mux.Handle("POST /api/kb/{id}/files", rc.kbAddSourcesChain(rc.filesHandler.Upload))
	rc.mux.Handle("POST /api/kb/{id}/files/from-library", rc.kbAddSourcesChain(rc.filesHandler.AddFromLibrary))
	rc.mux.Handle("POST /api/kb/{id}/files/retry-failed", rc.kbManageSourcesChain(rc.filesHandler.RetryFailed))
	// Owner/system-admin check is stricter than the chain; done in the handler.
	rc.mux.Handle("POST /api/kb/{id}/files/adopt", rc.kbAdminChain(rc.filesHandler.AdoptLegacy))

	// Generated content — CRUD + download + stream (auth required)
	genContentHandler := gencontent.NewHandler(rc.genContentStore)
	rc.mux.Handle("PATCH /api/generated-content/{id}", rc.authMw.Authenticate(http.HandlerFunc(genContentHandler.UpdateGenContent)))
	rc.mux.Handle("DELETE /api/generated-content/{id}", rc.authMw.Authenticate(http.HandlerFunc(genContentHandler.DeleteGenContent)))
	rc.mux.Handle("GET /api/generated-content/{id}/download", rc.authMw.Authenticate(http.HandlerFunc(genContentHandler.DownloadGenContent)))
	rc.mux.Handle("GET /api/generated-content/{id}/stream", rc.authMw.Authenticate(http.HandlerFunc(genContentHandler.StreamGenContent)))
}

// registerRoleWriterRoutes mounts the role edit screen's AI help: one
// synchronous LLM call each, for KB admins (and system admins editing a role
// template), on the generate budget, on the fast tier (model_tier_fast, else
// the default chat model).
func registerRoleWriterRoutes(rc *routeCtx, generateRL *middleware.RedisRateLimiter) {
	h := kbbehavior.NewRoleWriterHandler(rc.aiResolver, func(ctx context.Context) string {
		return chat.ChatModelTierFast(ctx, rc.chatStore)
	})
	// A role template's texts saved in one language are translated into the
	// other in the background, on the same fast tier (no KB: the active provider).
	rc.roleTemplates.SetTranslator(func(ctx context.Context, texts ai.RoleTexts, to string) (ai.RoleTexts, error) {
		return ai.TranslateRole(ctx, rc.aiResolver, chat.ChatModelTierFast(ctx, rc.chatStore), texts, to)
	}, kbstartpage.ValidateTemplateStart)
	llmTimeout := middleware.Timeout(90 * time.Second)
	rc.mux.Handle("POST /api/kb/{id}/behavior/role-writer/generate", generateRL.Middleware(llmTimeout(rc.kbAdminChain(h.Generate))))
	rc.mux.Handle("POST /api/kb/{id}/behavior/role-writer/revise", generateRL.Middleware(llmTimeout(rc.kbAdminChain(h.Revise))))
	rc.mux.Handle("POST /api/kb/{id}/behavior/role-writer/describe", generateRL.Middleware(llmTimeout(rc.kbAdminChain(h.Describe))))
	// The same help in „Vorlagen": a role template's editor is the KB role
	// editor, for system admins and without a KB.
	rc.mux.Handle("POST /api/admin/role-templates/role-writer/generate", generateRL.Middleware(llmTimeout(rc.adminChain(h.Generate))))
	rc.mux.Handle("POST /api/admin/role-templates/role-writer/revise", generateRL.Middleware(llmTimeout(rc.adminChain(h.Revise))))
	rc.mux.Handle("POST /api/admin/role-templates/role-writer/describe", generateRL.Middleware(llmTimeout(rc.adminChain(h.Describe))))
}

func registerContentGenRoutes(rc *routeCtx, generateRL *middleware.RedisRateLimiter) {
	contentGenHandler := contentgen.NewHandler(rc.genContentStore, rc.aiResolver, rc.searchService, rc.infra.asynqClient, rc.asynqInspector, rc.infra.rdb.Client)
	// Chart generation hybrid SQL path needs the tabular catalog + the
	// SELECT-only pool. When the read-only pool is unconfigured the handler
	// falls back to the LLM-from-context chart path.
	if rc.infra.sqlToolDB != nil {
		contentGenHandler.SetChartDeps(tabular.NewCatalog(rc.infra.db.Main), rc.infra.sqlToolDB)
	}
	rc.mux.Handle("POST /api/kb/{id}/generate/cards", generateRL.Middleware(rc.kbUseChain(contentGenHandler.GenerateCards)))
	rc.mux.Handle("POST /api/kb/{id}/generate/quiz", generateRL.Middleware(rc.kbUseChain(contentGenHandler.GenerateQuiz)))
	rc.mux.Handle("POST /api/kb/{id}/generate/presentation", generateRL.Middleware(rc.kbUseChain(contentGenHandler.GeneratePresentation)))
	rc.mux.Handle("POST /api/kb/{id}/generate/podcast", generateRL.Middleware(rc.kbUseChain(contentGenHandler.GeneratePodcast)))
	rc.mux.Handle("GET /api/kb/{id}/generate/podcast/status/{jobId}", rc.kbViewChain(contentGenHandler.GetPodcastStatus))
	rc.mux.Handle("POST /api/kb/{id}/generate/chart", generateRL.Middleware(rc.kbUseChain(contentGenHandler.GenerateChart)))
	rc.mux.Handle("POST /api/kb/{id}/generate/abstract", generateRL.Middleware(rc.kbUseChain(contentGenHandler.GenerateAbstract)))

	// Markdown-text study artifacts (briefing doc, FAQ, study guide, timeline)
	// share one generic handler; each is one ArtifactSpec in the registry.
	for _, spec := range contentgen.TextArtifacts {
		rc.mux.Handle("POST /api/kb/{id}/generate/"+spec.Type, generateRL.Middleware(rc.kbUseChain(contentGenHandler.GenerateArtifact(spec))))
	}
}

func registerResearchRoutes(rc *routeCtx, researchRL *middleware.RedisRateLimiter) {
	relay := sserelay.New(rc.infra.rdb.Client, rc.infra.asynqClient)
	// Wire the shared SSE relay into the KG graph handler so the /graph/stream
	// endpoint can push live mindmap updates to the browser.
	if rc.kgGraphHandler != nil {
		rc.kgGraphHandler.SetRelay(relay)
	}
	researchLibrary := userfiles.NewStore(rc.infra.db.Main)
	researchHandler := research.NewHandler(research.NewRunStore(rc.infra.db.Main), relay, rc.infra.asynqClient,
		rc.infra.rdb.Client, rc.chatStore, researchLibrary, rc.infra.stor)
	researchQuota := userFileQuota{reader: rc.chatStore}
	researchHandler.SetQuotaCheck(func(ctx context.Context, ownerID string) error {
		return userfiles.CheckRoom(ctx, researchLibrary, researchQuota, ownerID, 0)
	})

	// Misc endpoints — enhance, export (auth required)
	miscHandler := misc.NewHandler(rc.aiResolver)
	miscHandler.SetAppName(rc.cfg.AppName())
	// Both routes block on a single synchronous LLM call. The 90s ceiling
	// cancels the upstream call and returns a 503 before the server's 120s
	// WriteTimeout would silently drop the connection with the call still
	// running.
	llmTimeout := middleware.Timeout(90 * time.Second)
	rc.mux.Handle("POST /api/enhance", rc.authMw.Authenticate(llmTimeout(http.HandlerFunc(miscHandler.Enhance))))
	miscHandler.SetSiteConfig(rc.chatStore)
	rc.mux.Handle("POST /api/describe-image", rc.authMw.Authenticate(llmTimeout(http.HandlerFunc(miscHandler.DescribeImage))))
	// Export endpoints matching the frontend contract (POST /api/kb/{id}/export/...).
	rc.mux.Handle("POST /api/kb/{id}/export/docx", rc.kbUseChain(miscHandler.ExportDocx))
	rc.mux.Handle("POST /api/kb/{id}/export/bibtex", rc.kbUseChain(miscHandler.ResearchBibtex))
	// Legacy routes (kept for backwards compat with any direct API callers).
	rc.mux.Handle("POST /api/research/{sessionId}/bibtex", rc.authMw.Authenticate(http.HandlerFunc(miscHandler.ResearchBibtex)))

	// Web research (Atlas#314): a run is a job of its own whose report ends
	// as a library source of the topic, so starting one is gated like adding
	// a source. The stream only listens: closing it does not stop the run,
	// the cancel button (abort) does.
	rc.mux.Handle("POST /api/kb/{id}/web-research", researchRL.Middleware(rc.kbAddSourcesChain(researchHandler.StartWebResearch)))
	rc.mux.Handle("GET /api/kb/{id}/research-runs", rc.kbViewChain(researchHandler.ListRunning))
	rc.mux.Handle("GET /api/research/{runId}/status", rc.authMw.Authenticate(http.HandlerFunc(researchHandler.GetStatus)))
	rc.mux.Handle("GET /api/research/{runId}/events", rc.authMw.Authenticate(http.HandlerFunc(researchHandler.Events)))
	rc.mux.Handle("POST /api/research/{runId}/abort", rc.authMw.Authenticate(http.HandlerFunc(researchHandler.Abort)))
	rc.mux.Handle("GET /api/library/files/{id}/docx", rc.authMw.Authenticate(http.HandlerFunc(researchHandler.ExportLibraryReport)))
}

func registerPublicAPIRoutes(rc *routeCtx, apiRL *middleware.RedisRateLimiter) {
	apiKeyAuth := apikeyauth.NewMiddleware(apikeyauth.NewStore(rc.infra.db.Main))
	openaiHandler := openaicompat.NewHandler(&openaiDeps{PGStore: rc.kbStore, kbAccessStore: rc.kbAccessStore}, rc.aiResolver, rc.searchService)
	openaiHandler.SetUsageRecorder(usage.NewRecorder(rc.infra.db.Main))
	openaiHandler.SetFileDates(&fileDatesAdapter{store: rc.filesStore})
	// Only for the degenerate-run guard's limit — this surface otherwise
	// reads no site_config.
	openaiHandler.SetSiteConfig(rc.chatStore)

	rc.mux.Handle("GET /openai/v1/models", apiRL.Middleware(apiKeyAuth.Authenticate(http.HandlerFunc(openaiHandler.ListModels))))
	rc.mux.Handle("POST /openai/v1/chat/completions", apiRL.Middleware(apiKeyAuth.Authenticate(http.HandlerFunc(openaiHandler.ChatCompletions))))

	publicHandler := publicapi.NewHandler(&publicAPIDeps{PGStore: rc.chatStore, kbStore: rc.kbStore}, rc.aiResolver, rc.searchService)
	publicHandler.SetResearchDeps(rc.infra.rdb.Client)
	publicHandler.SetUsageRecorder(usage.NewRecorder(rc.infra.db.Main))
	publicHandler.SetFileDates(&fileDatesAdapter{store: rc.filesStore})
	// Only for the degenerate-run guard's limit — this surface otherwise
	// runs the pipeline with a nil site-config reader by design.
	publicHandler.SetSiteConfig(rc.chatStore)

	// The agent surfaces need no membership of a published public topic,
	// but a self-joined reader of a staged one may only read
	// (RequireKBAgentUse on the routes that use the KB).
	rc.mux.Handle("GET /api/v1/kb", apiRL.Middleware(apiKeyAuth.Authenticate(http.HandlerFunc(publicHandler.ListKBs))))
	rc.mux.Handle("GET /api/v1/kb/{id}/chats", apiRL.Middleware(apiKeyAuth.Authenticate(
		rc.kbMw.RequireKBRole(kbaccess.RoleView)(http.HandlerFunc(publicHandler.ListChats)))))
	rc.mux.Handle("GET /api/v1/kb/{id}/chats/{chatId}/messages", apiRL.Middleware(apiKeyAuth.Authenticate(
		rc.kbMw.RequireKBRole(kbaccess.RoleView)(http.HandlerFunc(publicHandler.GetMessages)))))
	rc.mux.Handle("POST /api/v1/kb/{id}/chat", apiRL.Middleware(apiKeyAuth.Authenticate(
		rc.kbMw.RequireKBAgentUse()(http.HandlerFunc(publicHandler.SendMessage)))))
	rc.mux.Handle("POST /api/v1/kb/{id}/research", apiRL.Middleware(apiKeyAuth.Authenticate(
		rc.kbMw.RequireKBAgentUse()(http.HandlerFunc(publicHandler.Research)))))

	// KB-as-MCP-server: expose each KB as an MCP server (one tool, ask_kb).
	// Gated by the mcp_server_enabled site_config flag (default off); per-KB
	// access is enforced by the same apiKeyAuth + RequireKBAgentUse chain as
	// the public chat endpoint.
	mcpAnswerer := mcpserver.NewPipelineAnswerer(rc.aiResolver, rc.searchService, rc.chatStore, rc.chatStore,
		mcpserver.WithFileDates(&fileDatesAdapter{store: rc.filesStore}))
	mcpKBHandler := mcpserver.NewHandler(mcpAnswerer, rc.chatStore)
	mcpKBHandler.SetUsageRecorder(usage.NewRecorder(rc.infra.db.Main))
	rc.mux.Handle("POST /api/v1/kb/{id}/mcp", apiRL.Middleware(apiKeyAuth.Authenticate(
		rc.kbMw.RequireKBAgentUse()(http.HandlerFunc(mcpKBHandler.ServeHTTP)))))

	// The system notice banner, for automation (a monitoring job switching it
	// on during an outage). The API key's owner must be an admin or a
	// superadmin — the same people who edit it in the admin dialog.
	noticeHandler := siteconfig.NewHandler(siteconfig.NewStore(rc.infra.db.Main),
		siteconfig.WithNoticeSaved(rc.mirrorNotice))
	adminKey := func(h http.HandlerFunc) http.Handler {
		return apiRL.Middleware(apiKeyAuth.Authenticate(rc.authMw.RequireRole(auth.RoleAdmin)(h)))
	}
	rc.mux.Handle("GET /api/v1/system-notice", adminKey(noticeHandler.GetSystemNoticeAPI))
	rc.mux.Handle("PUT /api/v1/system-notice", adminKey(noticeHandler.UpdateSystemNoticeAPI))
}

func registerMiscRoutes(rc *routeCtx) {
	// Data Explorer — disabled (requires DuckDB/CGo, not ported)
	dataExplorerDisabled := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotImplemented, "Data Explorer is not available (DuckDB not ported to Go backend)")
	})
	rc.mux.Handle("GET /api/kb/{id}/data-explorer/schema", rc.kbViewChain(dataExplorerDisabled))
	rc.mux.Handle("POST /api/kb/{id}/data-explorer/query", rc.kbViewChain(dataExplorerDisabled))
	rc.mux.Handle("POST /api/kb/{id}/data-explorer/export", rc.kbViewChain(dataExplorerDisabled))
}

func registerFrontendServing(rc *routeCtx) error {
	if rc.cfg.IsProduction() {
		// Resolve once so request-time os.Stat doesn't depend on CWD.
		distDir := "client/dist"
		if abs, err := filepath.Abs(distDir); err == nil {
			distDir = abs
		} else {
			slog.Warn("could not resolve client/dist to absolute path; serving relative", "error", err)
		}
		setupStaticServing(rc.mux, distDir, func(ctx context.Context) (string, string) {
			n := kbbehavior.ReadNames(ctx, rc.chatStore)
			return n.Institution, n.System
		})
		return nil
	}

	legacyURL := fmt.Sprintf("http://%s:%d", rc.cfg.LegacyHost, rc.cfg.LegacyPort)
	legacyProxy, err := proxy.New(legacyURL)
	if err != nil {
		return fmt.Errorf("create dev proxy: %w", err)
	}
	rc.mux.Handle("/", legacyProxy)
	return nil
}

// setupStaticServing registers a catch-all handler on mux that serves the
// React SPA from staticDir. API and OpenAI routes are left to their own
// handlers (already registered before this is called); the handler returns
// 404 for those prefixes so the mux falls through. The app shell and the PWA
// manifest are renamed for the app name appName reads, on the way out
// (app_shell.go).
func setupStaticServing(mux *http.ServeMux, staticDir string, appName appNameReader) {
	fs := http.FileServer(http.Dir(staticDir))

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path

		// API and OpenAI routes have dedicated handlers — skip here.
		if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/openai/") {
			http.NotFound(w, r)
			return
		}

		// Health / ready / version are already registered — skip.
		if path == "/health" || path == "/ready" || path == "/version" {
			http.NotFound(w, r)
			return
		}

		// Uploads are never public files (the logo upload, their last
		// public use, is gone) — keep them out of the file server.
		if strings.HasPrefix(path, "/uploads/") {
			http.NotFound(w, r)
			return
		}

		// The two files that name the app. "/" must not reach the file server
		// either: the dist DIRECTORY exists, so it would answer with
		// index.html unrenamed.
		if path == "/" || path == "/index.html" {
			serveAppShell(w, r, staticDir, appName)
			return
		}
		if path == "/manifest.webmanifest" {
			serveManifest(w, r, staticDir, appName)
			return
		}

		// Try to serve a real file from the dist directory.
		filePath := filepath.Join(staticDir, path)
		if _, err := os.Stat(filePath); err == nil {
			// `immutable` promises the bytes at a URL will never change. That
			// holds for exactly one thing Vite emits: the content-hashed
			// bundles under /assets, whose filename changes whenever their
			// content does. Everything else in dist keeps a stable name across
			// deploys and is overwritten in place — the favicon, the
			// apple-touch icon, the onboarding screenshots, the PWA bootstrap
			// files. Pinning any of those strands clients on last year's copy
			// with no revalidation request to correct it.
			//
			// So: allowlist the hashed path, revalidate everything else. A file
			// added to web/public/ later then defaults to correct behaviour
			// instead of being silently frozen for a year.
			if isImmutableAsset(path) {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fs.ServeHTTP(w, r)
			return
		}

		// A miss under /assets/ is not a client-side route — it is a stale app
		// shell asking for a bundle this deploy no longer ships. Falling
		// through to the catch-all would answer a script request with
		// index.html under a 200, so the browser reports a module/MIME parse
		// error instead of a missing file, and any retry logic sees success.
		// Answer honestly; the frontend's preload-error handler reloads to
		// pick up the current shell.
		if isImmutableAsset(path) {
			http.NotFound(w, r)
			return
		}

		// SPA catch-all: serve the app shell for all non-file routes.
		serveAppShell(w, r, staticDir, appName)
	})
}

// isImmutableAsset reports whether path may be served with a one-year
// immutable cache lifetime.
//
// Only Vite's content-hashed build output qualifies. Vite writes it to
// /assets with the content hash in the filename (app-BVbTMSpP.js), so a
// changed file is a changed URL and the old entry is never consulted again.
//
// Everything outside /assets keeps a stable name across deploys — files copied
// verbatim from web/public/, the PWA bootstrap files (sw.js, registerSW.js,
// manifest.webmanifest) that gate update discovery for installed clients, and
// index.html itself. Those are overwritten in place, so they must revalidate.
func isImmutableAsset(path string) bool {
	return strings.HasPrefix(path, "/assets/")
}

// decisionRecorderAdapter implements chat.DecisionRecorder by forwarding
// to the adminagentmetrics PgStore. Lives in this package (routes layer)
// so the chat package keeps no dependency on adminagentmetrics — and the
// per-package ToolCallRecord / ToolCallEntry slice conversion lands in
// one place.
//
// The conversion is a flat field-by-field copy. If the two structs ever
// drift, a compile-time error here is the canary; this adapter is the
// only call site that touches both.
type decisionRecorderAdapter struct {
	store *adminagentmetrics.PgStore
}

func (a *decisionRecorderAdapter) Record(ctx context.Context, kbID, mode, outcome string, hops, rounds, latencyMs int, toolCalls []chat.ToolCallRecord, policyRule *int) {
	if a.store == nil {
		return
	}
	entries := make([]adminagentmetrics.ToolCallEntry, len(toolCalls))
	for i, c := range toolCalls {
		entries[i] = adminagentmetrics.ToolCallEntry{
			Tool:       c.Tool,
			DurationMs: c.DurationMs,
			Status:     c.Status,
		}
	}
	a.store.Record(ctx, kbID, mode, outcome, hops, rounds, latencyMs, entries, policyRule)
}

// fileDatesAdapter implements chat.FileDateLookup over the main-DB files
// store. It lives here (routes layer) for the same reason UploadLimits does:
// internal/files must not import internal/chat, so the two identical little
// date structs meet in one flat copy, and a drift between them is a
// compile-time error at this single call site.
type fileDatesAdapter struct {
	store *files.PGStore
}

func (a *fileDatesAdapter) FileDatesByIDs(ctx context.Context, ids []string) (map[string]chat.FileDates, error) {
	if a.store == nil {
		return nil, nil
	}
	rows, err := a.store.FileDatesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]chat.FileDates, len(rows))
	for id, d := range rows {
		out[id] = chat.FileDates{CreatedAt: d.CreatedAt, PublishedAt: d.PublishedAt, UserFileID: d.UserFileID}
	}
	return out, nil
}

// The router moves the conversation before creating it, so candidates must
// be topics the caller may use: joined ones, minus staged topics the caller
// only reads (kbaccess.StagedReadOnly, via KBRow.ChatReadOnly for the
// caller's system role). Unjoined public topics are reachable through the
// Atlas#228 agent tools, /api/v1 and MCP. The chat handler checks the pick
// again (kbaccess.MayUse), since the model may answer any id.
type kbRouterCandidateAdapter struct {
	store *kb.PGStore
}

func (a *kbRouterCandidateAdapter) ListKBRouterCandidates(ctx context.Context, userID string) ([]prompts.KBRouterCandidate, error) {
	rows, err := a.store.ListMemberKnowledgeBases(ctx, userID, 100, 0)
	if err != nil {
		return nil, err
	}
	sysRole := ""
	if u := auth.UserFromContext(ctx); u != nil && u.ID == userID {
		sysRole = u.Role
	}
	out := make([]prompts.KBRouterCandidate, 0, len(rows))
	for _, r := range rows {
		if r.ResolveCapabilities(sysRole); r.ChatReadOnly {
			continue
		}
		desc := ""
		if r.Description != nil {
			desc = *r.Description
		}
		out = append(out, prompts.KBRouterCandidate{
			ID:          r.ID,
			Name:        r.Name,
			Description: desc,
		})
	}
	return out, nil
}

// sourceListInner, sourcePreviewInner and manageSourcesInner are the
// authorization cores of the three source-permission chains, without the
// outer Authenticate wrapper. Named functions for the reason kbAdvancedInner
// is: the chain tests exercise the composition this file installs, not a
// copy. Each is a KB role (kbaccess.RequireKBRole) followed by a capability
// (kbaccess.RequireCapability), resolved by kbaccess.CapabilitiesFor:
//
//   - sourceListInner: view + seeSources — the sidebar source lists
//     (files, RSS feeds, Confluence and git sources, crawl status).
//   - sourcePreviewInner: view + previewSources — the spreadsheet source
//     preview, the in-KB twin of GET /api/files/{id}/preview.
//   - addSourcesInner: edit + addSources — every route that creates a
//     source (upload, text, URL, crawl, add from the library, add-sources,
//     and creating an RSS feed / Confluence source / git repository). A
//     viewer never adds; editor_add_sources = false keeps an editor out.
//   - manageSourcesInner: edit + manageSources — every route that changes,
//     syncs, polls, deletes or retries a source. manageSources is role
//     only (edit and above), so the capability check repeats the role
//     check; it is kept so every source gate reads the same object.
func sourceListInner(kbMw *kbaccess.Middleware) func(http.HandlerFunc) http.Handler {
	return func(h http.HandlerFunc) http.Handler {
		return kbMw.RequireKBCapability(kbaccess.RoleView, kbaccess.CapSeeSources)(h)
	}
}

func sourcePreviewInner(kbMw *kbaccess.Middleware) func(http.HandlerFunc) http.Handler {
	return func(h http.HandlerFunc) http.Handler {
		return kbMw.RequireKBCapability(kbaccess.RoleView, kbaccess.CapPreviewSources)(h)
	}
}

func addSourcesInner(kbMw *kbaccess.Middleware) func(http.HandlerFunc) http.Handler {
	return func(h http.HandlerFunc) http.Handler {
		return kbMw.RequireKBCapability(kbaccess.RoleEdit, kbaccess.CapAddSources)(h)
	}
}

func manageSourcesInner(kbMw *kbaccess.Middleware) func(http.HandlerFunc) http.Handler {
	return func(h http.HandlerFunc) http.Handler {
		return kbMw.RequireKBCapability(kbaccess.RoleEdit, kbaccess.CapManageSources)(h)
	}
}

// kbAdminInner is the authorization core of kbAdminChain, without the outer
// Authenticate wrapper. A named function so the chain tests exercise what is
// installed, not a copy of it (see kbAdvancedInner).
func kbAdminInner(kbMw *kbaccess.Middleware) func(http.HandlerFunc) http.Handler {
	return func(h http.HandlerFunc) http.Handler {
		return kbMw.RequireKBRole(kbaccess.RoleAdmin)(h)
	}
}

// kbAdvancedInner is the authorization core of kbAdvancedChain: the system-role
// test and the KB lookup, without the outer Authenticate wrapper.
//
// It exists as a named function for one reason: the chain tests must exercise
// the composition this file actually installs, not a copy of it. They used to
// rebuild the same nesting themselves, which meant the most security-relevant
// line in the gate was unpinned — adding auth.RoleUser to the argument list
// below left the entire suite green, because the tests were asserting against
// their own mirror. Anything that changes who passes must change this function,
// and every caller sees it.
//
// System admins (admin, superadmin) only, on every global or shared KB
// whatever their role in it, and on their own (kbaccess.SystemAdminMayOperate):
// the admin console's KB-Übersicht is the surface's one entry point
// („RAG-Settings"). Somebody else's private KB nobody shares stays closed —
// its evals would read its content. No KB role opens the surface — not to a plain user, not to an
// api-user, however high their KB role.
//
// The nesting order is load-bearing: RequireRole outside, the KB lookup inside,
// so a caller without the system role is refused before any lookup runs.
func kbAdvancedInner(authMw *auth.Middleware, kbMw *kbaccess.Middleware) func(http.HandlerFunc) http.Handler {
	return func(h http.HandlerFunc) http.Handler {
		return authMw.RequireRole(auth.RoleAdmin)(kbMw.RequireOperableKB()(h))
	}
}

// registerOWUICompatRoutes wires the Open WebUI compatibility surface for the
// ILIAS LfAssistant plugin (internal/owuicompat). Gated by the global
// owui_compat_enabled flag inside the handler; limits key on the API key, not
// the IP, because one ILIAS server carries every student.
func registerOWUICompatRoutes(rc *routeCtx) {
	apiKeyAuth := apikeyauth.NewMiddleware(apikeyauth.NewStore(rc.infra.db.Main))
	byKey := func(r *http.Request) string {
		if id := auth.APIKeyIDFromContext(r.Context()); id != nil {
			return "key:" + *id
		}
		return ""
	}
	dataRL := middleware.NewRedisRateLimiter(rc.infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 300, Window: time.Minute, Category: "owui_data", Key: byKey,
	})
	h := owuicompat.NewHandler(owuicompat.Deps{
		Store:    owuicompat.NewPGStore(rc.infra.db.Main),
		Library:  rc.libraryIngester,
		Adder:    rc.filesHandler,
		Creator:  rc.kbStore,
		Deleter:  rc.cascadeDeleter,
		Config:   rc.chatStore,
		Guard:    rc.chatStore,
		Usage:    usage.NewRecorder(rc.infra.db.Main),
		Answerer: owuicompat.NewPipelineAnswerer(rc.aiResolver, rc.searchService, rc.kbStore, &fileDatesAdapter{store: rc.filesStore}),
		AppName:  rc.cfg.AppName(),
	})
	chatRL := middleware.NewRedisRateLimiter(rc.infra.rdb.Client, middleware.RedisRateLimitConfig{
		Max: 600, Window: time.Minute, Category: "owui_chat", Key: byKey,
	})
	// The limiter sits inside Authenticate so byKey sees the key id.
	data := func(f http.HandlerFunc) http.Handler { return apiKeyAuth.Authenticate(dataRL.Middleware(h.Gate(f))) }

	chatChain := func(f http.HandlerFunc) http.Handler { return apiKeyAuth.Authenticate(chatRL.Middleware(h.Gate(f))) }

	rc.mux.Handle("POST /owui/api/chat/completions", chatChain(h.ChatCompletions))
	rc.mux.Handle("GET /owui/api/models", data(h.Models))
	rc.mux.Handle("POST /owui/api/v1/files/{$}", data(h.UploadFile))
	rc.mux.Handle("POST /owui/api/v1/files", data(h.UploadFile))
	rc.mux.Handle("GET /owui/api/v1/files/{$}", data(h.ListFiles))
	rc.mux.Handle("GET /owui/api/v1/files/{id}", data(h.FileStatus))
	rc.mux.Handle("DELETE /owui/api/v1/files/{id}", data(h.DeleteFile))
	rc.mux.Handle("GET /owui/api/v1/files/{id}/data/content", data(h.FileContent))
	rc.mux.Handle("POST /owui/api/v1/knowledge/create", data(h.CreateKnowledge))
	rc.mux.Handle("POST /owui/api/v1/knowledge/{id}/file/add", data(h.AddToKnowledge))
	rc.mux.Handle("POST /owui/api/v1/knowledge/{id}/file/remove", data(h.RemoveFromKnowledge))
	rc.mux.Handle("DELETE /owui/api/v1/knowledge/{id}/delete", data(h.DeleteKnowledge))
}

// libraryTextSource is the text source of library chat and chat
// attachments: the parsers of the ingest (Docling first when docling_enabled,
// read at startup like the worker), and screening each library file once for
// prompt injection (Atlas#246).
func libraryTextSource(ctx context.Context, rc *routeCtx) *chat.LibraryTextSource {
	// The settings reads go to the database at startup: bounded, and
	// cancelled with the startup context.
	bctx, cancel := context.WithTimeout(ctx, doclingStartupTimeout)
	dc := buildDoclingClient(bctx, rc.chatStore, rc.aiResolver)
	cancel()
	if dc != nil {
		slog.Info("docling parser enabled for library text and chat attachments", "base_url", dc.BaseURL())
	}
	src := chat.NewLibraryTextSource(rc.infra.stor, libraryParserFactory(dc))
	src.SetScreening(libscreen.NewStore(rc.infra.db.Main), rc.chatStore)
	src.SetFacts(libfacts.NewStore(rc.infra.db.Main))
	return src
}

// doclingStartupTimeout bounds the server's startup read of the docling_*
// settings (a failed read leaves Docling off, as in the worker).
const doclingStartupTimeout = 10 * time.Second

// libraryParserFactory is the parser factory of library text: the built-in
// parsers behind the Docling ones (none when dc is nil), each Docling attempt
// bounded by chat.LibraryDoclingTimeout.
func libraryParserFactory(dc *docling.Client) *parser.Factory {
	return parser.DefaultFactoryWith(nil, doclingFrontParsers(dc, chat.LibraryDoclingTimeout)...)
}
