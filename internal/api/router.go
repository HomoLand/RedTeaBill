package api

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/buildinfo"
	"github.com/HomoLand/RedTeaBill/internal/metrics"
	webembed "github.com/HomoLand/RedTeaBill/web"
)

//go:embed openapi.yaml
var openAPISpec embed.FS

// NewRouter creates the complete HTTP handler serving API, OpenAPI, /metrics, and embedded React SPA.
func (s *Server) NewRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(routeScopedTimeoutMiddleware(60*time.Second, 150*time.Second))
	r.Use(securityHeaders)

	loginLimiter := newIPRateLimiter(authRateLimitMax, authRateLimitWindow)
	bi := buildinfo.Current()

	// Health check (K8s liveness/readiness)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		payload := map[string]string{"status": "ok", "version": bi.Version}
		if bi.Commit != "" {
			payload["commit"] = bi.Commit
		}
		writeJSON(w, http.StatusOK, payload)
	})

	// Native system-level Prometheus /metrics endpoint (no tenant billing or PII data)
	sysReg := prometheus.NewRegistry()
	sysReg.MustRegister(collectors.NewGoCollector())
	sysReg.MustRegister(metrics.NewSystemCollector(&metrics.SystemProvider{
		Store:     s.Store,
		Version:   bi.Version,
		StartedAt: s.StartedAt,
	}))
	r.With(s.Auth.MetricsAuth).Handle("/metrics", promhttp.HandlerFor(sysReg, promhttp.HandlerOpts{}))

	userMetricsProvider := &metrics.UserProvider{
		Store:   s.Store,
		FX:      s.FX,
		BaseCur: s.GetAccountingCurrency,
		MonthlyBudg: func(ctx context.Context, userID string) float64 {
			return s.GetMonthlyBudgetIn(ctx, userID, s.GetAccountingCurrency(ctx, userID))
		},
		ElecStats: func(ctx context.Context, userID string) (float64, float64) {
			return s.GetElectricityStatsIn(ctx, userID, s.GetAccountingCurrency(ctx, userID))
		},
		ProviderMTDDedups: func(p string) bool {
			return s.providerCaps(p).MTDDedupsSyncedSubs
		},
	}

	// OpenAPI spec & embedded lightweight docs viewer
	r.Get("/api/v1/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		data, err := openAPISpec.ReadFile("openapi.yaml")
		if err != nil {
			http.Error(w, "spec not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(data)
	})
	r.Get("/api/docs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(swaggerHTML))
	})

	// Public auth routes
	r.Route("/api/v1/auth", func(ar chi.Router) {
		ar.Get("/status", s.handleAuthStatus)
		ar.With(auth.RequireSameOrigin, authRateLimitMiddleware(loginLimiter, s.Auth)).Post("/setup", s.handleAuthSetup)
		ar.With(auth.RequireSameOrigin, authRateLimitMiddleware(loginLimiter, s.Auth)).Post("/login", s.handleAuthLogin)
		ar.With(auth.RequireSameOrigin).Post("/logout", s.handleAuthLogout)
		ar.Get("/oidc/login", s.Auth.HandleOIDCLogin)
		ar.Get("/oidc/callback", s.Auth.HandleOIDCCallback)
	})

	// Protected API v1 routes
	r.Group(func(pr chi.Router) {
		pr.Use(s.Auth.RequireAuth)
		pr.Use(auth.RequireSameOrigin)

		// Current user & Personal API Tokens
		pr.Get("/api/v1/auth/me", s.handleAuthMe)
		pr.Put("/api/v1/auth/password", s.handleChangePassword)
		pr.Get("/api/v1/tokens", s.handleListTokens)
		pr.Post("/api/v1/tokens", s.handleCreateToken)
		pr.Delete("/api/v1/tokens/{id}", s.handleRevokeToken)

		// Per-user Prometheus billing & quota metrics (strictly requires Personal API Token)
		pr.Get("/api/v1/metrics", func(w http.ResponseWriter, r *http.Request) {
			if auth.AuthViaFromContext(r.Context()) != "api_token" {
				w.Header().Set("WWW-Authenticate", `Bearer realm="user-metrics"`)
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "personal API token required"})
				return
			}
			u := auth.UserFromContext(r.Context())
			if u == nil {
				w.Header().Set("WWW-Authenticate", `Bearer realm="user-metrics"`)
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			uReg := prometheus.NewRegistry()
			uReg.MustRegister(metrics.NewUserCollector(r.Context(), userMetricsProvider, u.ID))
			promhttp.HandlerFor(uReg, promhttp.HandlerOpts{}).ServeHTTP(w, r)
		})

		// Dashboard & Calendar
		pr.Get("/api/v1/dashboard/overview", s.handleDashboardOverview)
		pr.Get("/api/v1/dashboard/calendar", s.handleDashboardCalendar)
		pr.Get("/api/v1/dashboard/forecast", s.handleDashboardForecast)
		pr.Get("/api/v1/reports/wrapped", s.handleGetWrappedReport)
		pr.Post("/api/v1/reports/wrapped/commentary", s.handleGenerateWrappedCommentary)

		// Usage & Quotas (Domains/RDAP, AI Credits, Electricity, VPS Traffic)
		pr.Get("/api/v1/infrastructure/overview", s.handleInfrastructureOverview)
		pr.Post("/api/v1/domains/rdap-sync", s.handleRDAPSync)
		pr.Post("/api/v1/prometheus/sync", s.handlePrometheusSync)

		// Data Sources & Cloud Accounts
		pr.Get("/api/v1/sources/providers", s.handleListProviders)
		pr.Get("/api/v1/sources", s.handleListSources)
		pr.Post("/api/v1/sources", s.handleCreateSource)
		pr.Post("/api/v1/sources/test", s.handleTestSource)
		pr.Post("/api/v1/sources/sync-all", s.handleSyncAllSources)
		pr.Get("/api/v1/sources/{id}", s.handleGetSource)
		pr.Put("/api/v1/sources/{id}", s.handleUpdateSource)
		pr.Delete("/api/v1/sources/{id}", s.handleDeleteSource)
		pr.Post("/api/v1/sources/{id}/sync", s.handleSyncSource)

		// Subscriptions & Fixed Assets Ledger
		pr.Get("/api/v1/subscriptions", s.handleListSubscriptions)
		pr.Post("/api/v1/subscriptions", s.handleCreateSubscription)
		pr.Get("/api/v1/subscriptions/export", s.handleExportSubscriptions)
		pr.Post("/api/v1/subscriptions/import", s.handleImportSubscriptions)
		pr.Get("/api/v1/subscriptions/{id}", s.handleGetSubscription)
		pr.Put("/api/v1/subscriptions/{id}", s.handleUpdateSubscription)
		pr.Delete("/api/v1/subscriptions/{id}", s.handleDeleteSubscription)
		pr.Post("/api/v1/subscriptions/{id}/renew", s.handleRenewSubscription)

		// Actual Bills Ledger (renewals & standalone payments)
		pr.Get("/api/v1/bills", s.handleListBills)
		pr.Post("/api/v1/bills", s.handleCreateBill)
		pr.Put("/api/v1/bills/{id}", s.handleUpdateBill)
		pr.Delete("/api/v1/bills/{id}", s.handleDeleteBill)

		// MCP Streamable HTTP endpoint (strictly requires Personal API Token rtb_...)
		pr.HandleFunc("/api/v1/mcp", s.handleMCP)

		// Entry Drafts Box (manual, smart entry, bulk import, AI console, Telegram, MCP)
		pr.Get("/api/v1/drafts", s.handleListDrafts)
		pr.Post("/api/v1/drafts", s.handleCreateDrafts)
		pr.Post("/api/v1/drafts/apply-batch", s.handleApplyDraftBatch)
		pr.Post("/api/v1/drafts/delete-batch", s.handleDeleteDraftBatch)
		pr.Put("/api/v1/drafts/{id}", s.handleUpdateDraft)
		pr.Delete("/api/v1/drafts/{id}", s.handleDeleteDraft)
		pr.Post("/api/v1/drafts/{id}/apply", s.handleApplyDraft)

		// Email Billing Inboxes (Multi-IMAP + Inbound Webhook + Notice -> Paid -> Confirmed)
		pr.Get("/api/v1/email/inboxes", s.handleListEmailInboxes)
		pr.Post("/api/v1/email/inboxes", s.handleCreateEmailInbox)
		pr.Post("/api/v1/email/inboxes/test", s.handleTestEmailInboxAdHoc)
		pr.Put("/api/v1/email/inboxes/{id}", s.handleUpdateEmailInbox)
		pr.Delete("/api/v1/email/inboxes/{id}", s.handleDeleteEmailInbox)
		pr.Post("/api/v1/email/inboxes/{id}/test", s.handleTestEmailInboxByID)
		pr.Post("/api/v1/email/inboxes/{id}/sync", s.handleSyncEmailInbox)
		pr.Get("/api/v1/email/messages", s.handleListEmailMessages)
		pr.Post("/api/v1/email/messages/{id}/stage-draft", s.handleStageEmailMessageDraft)
		pr.Post("/api/v1/email/inbound", s.handleEmailInboundWebhook)

		// LLM Smart Entry, Cost Insights, AI Helpers, Multi-Turn Console & Full Backup
		pr.Post("/api/v1/llm/parse-subscription", s.handleLLMParseSubscription)
		pr.Post("/api/v1/llm/import-parse", s.handleLLMImportParse)
		pr.Post("/api/v1/llm/adapt-api", s.handleLLMAdaptAPI)
		pr.Get("/api/v1/llm/insights", s.handleGetCostInsights)
		pr.Post("/api/v1/llm/insights", s.handleGenerateCostInsights)
		pr.Post("/api/v1/llm/consolidate", s.handleLLMConsolidate)
		pr.Post("/api/v1/llm/digest/send", s.handleSendAIDigest)
		pr.Post("/api/v1/llm/promql-assist", s.handleLLMPromQLAssist)
		pr.Post("/api/v1/llm/renewal-advice", s.handleLLMRenewalAdvice)
		pr.Post("/api/v1/llm/ask", s.handleLLMAsk)
		pr.Get("/api/v1/llm/suggestions", s.handleLLMSuggestions)
		pr.Post("/api/v1/llm/chat", s.handleLLMChat)
		pr.Post("/api/v1/llm/what-if", s.handleLLMWhatIf)
		pr.Post("/api/v1/llm/actions/{id}/confirm", s.handleConfirmAssistantAction)
		pr.Post("/api/v1/llm/actions/{id}/draft", s.handleDraftAssistantAction)
		pr.Post("/api/v1/llm/actions/{id}/cancel", s.handleCancelAssistantAction)
		pr.Get("/api/v1/backup/export", s.handleBackupExport)

		// Notifications & Alert Rules
		pr.Get("/api/v1/notifications/channels", s.handleListChannels)
		pr.Post("/api/v1/notifications/channels", s.handleCreateChannel)
		pr.Put("/api/v1/notifications/channels/{id}", s.handleUpdateChannel)
		pr.Delete("/api/v1/notifications/channels/{id}", s.handleDeleteChannel)
		pr.Post("/api/v1/notifications/channels/{id}/test", s.handleTestChannelByID)
		pr.Post("/api/v1/notifications/channels/test", s.handleTestChannelAdHoc)
		pr.Get("/api/v1/alerts/rules", s.handleListAlertRules)
		pr.Put("/api/v1/alerts/rules", s.handleUpdateAlertRules)
		pr.Post("/api/v1/alerts/evaluate", s.handleEvaluateAlerts)
		pr.Get("/api/v1/alerts/logs", s.handleListAlertLogs)

		// Settings & Currency (per-user except FX mutation & auth)
		pr.Get("/api/v1/settings/general", s.handleGetGeneralSettings)
		pr.Put("/api/v1/settings/general", s.handleUpdateGeneralSettings)
		pr.Get("/api/v1/currency/rates", s.handleListRates)
		pr.Get("/api/v1/settings/prometheus", s.handleGetPrometheusSettings)
		pr.Put("/api/v1/settings/prometheus", s.handleUpdatePrometheusSettings)
		pr.Post("/api/v1/settings/prometheus/test", s.handleTestPrometheusSettings)
		pr.Post("/api/v1/settings/prometheus/query-test", s.handleTestPrometheusQuery)
		pr.Get("/api/v1/settings/power-source", s.handleGetPowerSourceSettings)
		pr.Put("/api/v1/settings/power-source", s.handleUpdatePowerSourceSettings)
		pr.Post("/api/v1/settings/power-source/test", s.handleTestPowerSourceSettings)
		pr.Get("/api/v1/settings/traffic-source", s.handleGetTrafficSourceSettings)
		pr.Put("/api/v1/settings/traffic-source", s.handleUpdateTrafficSourceSettings)
		pr.Get("/api/v1/settings/electricity", s.handleGetElectricitySettings)
		pr.Put("/api/v1/settings/electricity", s.handleUpdateElectricitySettings)
		pr.Get("/api/v1/settings/llm", s.handleGetLLMSettings)
		pr.Put("/api/v1/settings/llm", s.handleUpdateLLMSettings)
		pr.Post("/api/v1/settings/llm/test", s.handleTestLLMSettings)

		// Admin-only system controls
		pr.Group(func(ar chi.Router) {
			ar.Use(s.Auth.RequireAdmin)
			ar.Get("/api/v1/users", s.handleListUsers)
			ar.Post("/api/v1/users", s.handleCreateUser)
			ar.Put("/api/v1/users/{id}", s.handleUpdateUser)
			ar.Delete("/api/v1/users/{id}", s.handleDeleteUser)
			ar.Post("/api/v1/currency/sync", s.handleSyncRates)
			ar.Put("/api/v1/currency/override", s.handleOverrideRate)
			ar.Get("/api/v1/settings/auth", s.handleGetAuthSettings)
			ar.Put("/api/v1/settings/auth", s.handleUpdateAuthSettings)
		})
	})

	// Embedded React SPA fallback
	distFS, err := fs.Sub(webembed.DistFS, "dist")
	if err == nil {
		r.NotFound(spaHandler(distFS))
	}

	return r
}

var sseCapableRoutes = map[string]bool{
	"/api/v1/llm/chat":                  true,
	"/api/v1/llm/insights":              true,
	"/api/v1/llm/consolidate":           true,
	"/api/v1/llm/promql-assist":         true,
	"/api/v1/llm/renewal-advice":        true,
	"/api/v1/llm/parse-subscription":    true,
	"/api/v1/llm/import-parse":          true,
	"/api/v1/llm/adapt-api":             true,
	"/api/v1/reports/wrapped/commentary": true,
}

func routeScopedTimeoutMiddleware(normal, stream time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			d := normal
			if r.Method == http.MethodPost && sseCapableRoutes[r.URL.Path] && wantsSSE(r) {
				d = stream
			}
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/metrics" {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func spaHandler(dist fs.FS) http.HandlerFunc {
	fileServer := http.FileServer(http.FS(dist))
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		cleanPath := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if cleanPath == "" || cleanPath == "." || cleanPath == "index.html" {
			serveIndexHTML(w, dist)
			return
		}
		f, err := dist.Open(cleanPath)
		if err != nil {
			serveIndexHTML(w, dist)
			return
		}
		stat, statErr := f.Stat()
		_ = f.Close()
		if statErr != nil || stat.IsDir() {
			serveIndexHTML(w, dist)
			return
		}
		switch {
		case cleanPath == "sw.js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
		case cleanPath == "manifest.webmanifest":
			w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
		case strings.HasPrefix(cleanPath, "assets/"):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		fileServer.ServeHTTP(w, r)
	}
}

func serveIndexHTML(w http.ResponseWriter, dist fs.FS) {
	raw, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<!doctype html><html><body><div id="root">RedTeaBill API Running</div></body></html>`))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeInternalError(w http.ResponseWriter, msg string, err error) {
	slog.Error(msg, "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return readJSONLimit(w, r, dst, 2<<20)
}

func readJSONLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	defer func() { _ = r.Body.Close() }()
	return json.NewDecoder(r.Body).Decode(dst)
}

func writeJSONDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large"})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
}

const swaggerHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>RedTeaBill API Docs</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
<link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css">
</head><body>
<div id="swagger-ui"></div>
<script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
<script>window.ui=SwaggerUIBundle({url:'/api/v1/openapi.yaml',dom_id:'#swagger-ui'});</script>
</body></html>`
