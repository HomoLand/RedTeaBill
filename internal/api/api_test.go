package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/collector/ai"
	"github.com/HomoLand/RedTeaBill/internal/collector/aliyun"
	"github.com/HomoLand/RedTeaBill/internal/collector/aws"
	"github.com/HomoLand/RedTeaBill/internal/collector/azure"
	"github.com/HomoLand/RedTeaBill/internal/collector/cloud_extras"
	"github.com/HomoLand/RedTeaBill/internal/collector/cloudflare"
	"github.com/HomoLand/RedTeaBill/internal/collector/ctyun"
	"github.com/HomoLand/RedTeaBill/internal/collector/gcp"
	"github.com/HomoLand/RedTeaBill/internal/collector/huawei"
	"github.com/HomoLand/RedTeaBill/internal/collector/registrar"
	"github.com/HomoLand/RedTeaBill/internal/collector/tencent"
	"github.com/HomoLand/RedTeaBill/internal/collector/vpspanel"
	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/currency"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
)

func newTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	key, _ := crypto.LoadOrCreateMasterKey("api-integration-key", t.TempDir())
	cipher, _ := crypto.NewCipher(key)
	fx := currency.NewService(store)
	_ = fx.SeedAndLoad(ctx)
	authSvc := auth.NewService(store, cipher, "false", auth.SSOConfig{Mode: "disabled"}, auth.MetricsAuthConfig{Mode: "none"})
	reg := collector.NewRegistry()
	rdap := registrar.NewRDAP()
	reg.Register(aws.New())
	reg.Register(gcp.New())
	reg.Register(aliyun.New())
	reg.Register(tencent.New())
	reg.Register(huawei.New())
	reg.Register(ctyun.New())
	reg.Register(azure.New())
	reg.Register(cloud_extras.NewDigitalOcean())
	reg.Register(cloud_extras.NewVultr())
	reg.Register(cloud_extras.NewLinode())
	reg.Register(cloud_extras.NewHetzner())
	reg.Register(cloudflare.New())
	reg.Register(vpspanel.NewVirtFusion())
	reg.Register(vpspanel.NewVirtualizor())
	reg.Register(registrar.NewSpaceship())
	reg.Register(registrar.NewDynadot())
	reg.Register(registrar.NewSav())
	reg.Register(rdap)
	reg.Register(ai.NewOpenAI())
	reg.Register(ai.NewOpenRouter())
	reg.Register(ai.NewDeepSeek())
	reg.Register(ai.NewSiliconFlow())
	reg.Register(ai.NewMoonshot())
	reg.Register(ai.NewCustomAI())

	srv := NewServer(store, cipher, fx, authSvc, reg, rdap, "CNY")
	t.Cleanup(srv.WaitBackground)
	return srv, srv.NewRouter()
}

func TestAPIEndToEndFlow(t *testing.T) {
	_, handler := newTestServer(t)

	// 1. Health, Auth Status App Info & OpenAPI
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("healthz status=%d", w.Code)
	}
	var healthResp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &healthResp); err != nil || healthResp["version"] == "" {
		t.Fatalf("healthz missing version: %s (err=%v)", w.Body.String(), err)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("auth/status failed: %d %s", w.Code, w.Body.String())
	}
	var statusResp struct {
		App struct {
			Version    string `json:"version"`
			RepoURL    string `json:"repo_url"`
			License    string `json:"license"`
			LicenseURL string `json:"license_url"`
			Copyright  string `json:"copyright"`
		} `json:"app"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("decode auth/status failed: %v", err)
	}
	if statusResp.App.Version == "" || statusResp.App.RepoURL != "https://github.com/HomoLand/RedTeaBill" ||
		statusResp.App.License != "MITNC-1.0" || statusResp.App.LicenseURL == "" || statusResp.App.Copyright == "" {
		t.Fatalf("unexpected auth/status app metadata: %+v", statusResp.App)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.yaml", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "openapi: 3.1") {
		t.Fatalf("openapi failed: %d", w.Code)
	}

	// 2. Unauthenticated protected route -> 401
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}

	// 3. Initial setup -> sets HttpOnly cookie
	setupBody := `{"username":"admin","password":"password123","base_currency":"CNY"}`
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(setupBody)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 4. Create Personal API Token
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens", bytes.NewBufferString(`{"name":"integration-cli"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create token failed: %d %s", w.Code, w.Body.String())
	}
	var tokResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &tokResp)
	if !strings.HasPrefix(tokResp.Token, "rtb_") {
		t.Fatalf("unexpected token: %s", tokResp.Token)
	}

	// 5. Create data source with secret -> verify masked on GET & preserved on PUT with masked placeholder
	dsBody := `{"name":"AWS Main","provider":"aws","config":{"region":"us-east-1"},"secrets":{"access_key_id":"AKIA1234567890ABCD","secret_access_key":"supersecret9876"}}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(dsBody))
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create source failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "supersecret9876") || !strings.Contains(w.Body.String(), "****9876") {
		t.Fatalf("secret masking failed: %s", w.Body.String())
	}
	var dsCreated struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &dsCreated)

	// Update keeping masked secret
	updBody := `{"name":"AWS Prod Renamed","secrets":{"secret_access_key":"****9876"}}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/sources/"+dsCreated.ID, bytes.NewBufferString(updBody))
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "****9876") {
		t.Fatalf("update source failed: %d %s", w.Code, w.Body.String())
	}

	// 6. Create subscription on leap day -> Renew rolls to 2025-02-28
	subBody := `{"name":"Leap VPS","category":"vps","vendor":"greencloudvps","currency":"USD","amount":24,"billing_cycle":"annual","next_renewal_date":"2024-02-29","auto_renew":false,"linked_entity":"jp-01","traffic_quota_gb":1000,"traffic_reset_day":15}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions", bytes.NewBufferString(subBody))
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create sub failed: %d %s", w.Code, w.Body.String())
	}
	var subCreated struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &subCreated)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+subCreated.ID+"/renew", bytes.NewBufferString(`{"notes":"manual renew"}`))
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"2025-02-28"`) {
		t.Fatalf("leap-year renew failed: %d %s", w.Code, w.Body.String())
	}

	// 7. Export CSV & Dashboard Overview & Metrics
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions/export?format=csv", nil)
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Leap VPS") {
		t.Fatalf("csv export failed: %d", w.Code)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"fixed_monthly"`) {
		t.Fatalf("dashboard overview failed: %d %s", w.Code, w.Body.String())
	}

	// System /metrics exposes instance telemetry only (no user billing data or secrets)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("system /metrics failed: %d", w.Code)
	}
	sysMetrics := w.Body.String()
	for _, want := range []string{"redteabill_build_info", "redteabill_users_total", "go_goroutines"} {
		if !strings.Contains(sysMetrics, want) {
			t.Fatalf("system /metrics missing %q", want)
		}
	}
	for _, bad := range []string{"finops_monthly_total_cost", "AWS Prod Renamed", "Leap VPS", "supersecret9876"} {
		if strings.Contains(sysMetrics, bad) {
			t.Fatalf("system /metrics leaked tenant/secret data %q", bad)
		}
	}

	// User /api/v1/metrics requires authentication and returns the caller's FinOps metrics
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected /api/v1/metrics 401 unauthenticated, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	userMetrics := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(userMetrics, "finops_monthly_total_cost") || !strings.Contains(userMetrics, "Leap VPS") || strings.Contains(userMetrics, "supersecret9876") {
		t.Fatalf("/api/v1/metrics failed or leaked secret: %d", w.Code)
	}

	// 8. Toggle /metrics bearer auth
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/auth", bytes.NewBufferString(`{"metrics":{"mode":"bearer","bearer_token":"prom-scrape-secret"}}`))
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update metrics auth failed: %d", w.Code)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected /metrics 401 after enabling bearer, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	mReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	mReq.Header.Set("Authorization", "Bearer prom-scrape-secret")
	handler.ServeHTTP(w, mReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected /metrics 200 with bearer, got %d", w.Code)
	}
}

func TestDemoSeedIdempotent(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	if err := srv.SeedDemoData(ctx); err != nil {
		t.Fatalf("seed demo: %v", err)
	}
	// Second run must be a no-op
	if err := srv.SeedDemoData(ctx); err != nil {
		t.Fatalf("re-seed demo: %v", err)
	}
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if admin == nil {
		t.Fatalf("expected seeded demo admin")
	}
	subs, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	if len(subs) != 11 {
		t.Fatalf("expected 11 demo subscriptions (10 manual + 1 synced, idempotent), got %d", len(subs))
	}
	hasSynced := false
	for _, sub := range subs {
		if sub.ExternalRef != "" {
			hasSynced = true
			break
		}
	}
	if !hasSynced {
		t.Fatalf("expected at least 1 demo subscription with external_ref")
	}
	sources, _ := srv.Store.ListDataSources(ctx, admin.ID)
	if len(sources) != 11 {
		t.Fatalf("expected 11 demo sources, got %d", len(sources))
	}
	for _, ds := range sources {
		if ds.Category == "cloudflare" {
			t.Fatalf("expected cloudflare source to be categorized as cloud, got %+v", ds)
		}
	}
	doms, _ := srv.Store.ListDomainRecords(ctx, admin.ID)
	if len(doms) != 4 {
		t.Fatalf("expected 4 demo domains, got %d", len(doms))
	}
	aiSnaps, _ := srv.Store.ListLatestAICreditSnapshots(ctx, admin.ID)
	hasOpenAIUsageOnly := false
	for _, as := range aiSnaps {
		if as.Provider == "openai" && strings.Contains(as.ExtraJSON, `"usage_only":true`) && math.Abs(as.TotalUsage-18.6) < 1e-6 {
			hasOpenAIUsageOnly = true
		}
	}
	if !hasOpenAIUsageOnly {
		t.Fatalf("expected OpenAI usage_only demo snapshot (18.60 USD), got %+v", aiSnaps)
	}
	cloudSnaps, _ := srv.Store.ListLatestCloudSnapshots(ctx, admin.ID)
	hasAliCredits, hasGCPCredits, hasCFCloud := false, false, false
	for _, cs := range cloudSnaps {
		if cs.Provider == "aliyun" && math.Abs(cs.CreditBalance-300) < 1e-6 && math.Abs(cs.CashBalance-220) < 1e-6 {
			hasAliCredits = true
		}
		if cs.Provider == "gcp" && math.Abs(cs.CreditBalance-185) < 1e-6 && math.Abs(cs.CreditsApplied-34.2) < 1e-6 {
			hasGCPCredits = true
		}
		if cs.Provider == "cloudflare" && math.Abs(cs.MTDSpend-20) < 1e-6 {
			hasCFCloud = true
		}
	}
	if !hasAliCredits || !hasGCPCredits || !hasCFCloud {
		t.Fatalf("missing expected demo cloud snapshots (ali=%v gcp=%v cf=%v): %+v", hasAliCredits, hasGCPCredits, hasCFCloud, cloudSnaps)
	}

	// Verify demo login works and dashboard returns populated KPIs
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"admin","password":"redteabill123"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("demo login failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"monthly_history"`) {
		t.Fatalf("demo dashboard failed: %d %s", w.Code, w.Body.String())
	}

	// Simulate server restart on the same DB (empty in-memory lastElec* cache)
	restarted := NewServer(srv.Store, srv.Cipher, srv.FX, srv.Auth, srv.Registry, srv.RDAP, "CNY")
	restartedHandler := restarted.NewRouter()
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(cookie)
	restartedHandler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("restarted infrastructure overview failed: %d %s", w.Code, w.Body.String())
	}
	var infraResp struct {
		Electricity struct {
			KWh30d    float64 `json:"kwh_30d"`
			Cost30d   float64 `json:"cost_30d"`
			Breakdown []struct {
				Label  string  `json:"label"`
				KWh    float64 `json:"kwh"`
				Amount float64 `json:"amount"`
			} `json:"breakdown"`
		} `json:"electricity"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &infraResp); err != nil {
		t.Fatalf("decode infrastructure overview: %v", err)
	}
	if infraResp.Electricity.KWh30d <= 0 || infraResp.Electricity.Cost30d <= 0 || len(infraResp.Electricity.Breakdown) == 0 {
		t.Fatalf("expected non-zero electricity stats & breakdown after restart, got %+v", infraResp.Electricity)
	}
}

func TestBillsCRUDAndRenewDiscount(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// Create subscription (amount=100 CNY)
	subBody := `{"name":"Test VPS","category":"vps","vendor":"greencloud","currency":"CNY","amount":100,"billing_cycle":"annual","next_renewal_date":"2026-12-01","auto_renew":false}`
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions", bytes.NewBufferString(subBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create sub failed: %d %s", w.Code, w.Body.String())
	}
	var sub db.Subscription
	_ = json.Unmarshal(w.Body.Bytes(), &sub)

	// 1. Renew with discount (paid=80, list=100, update_default_amount=false)
	renewBody := `{"list_amount":100,"paid_amount":80,"promo_note":"BF20","notes":"black friday"}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+sub.ID+"/renew", bytes.NewBufferString(renewBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("renew with discount failed: %d %s", w.Code, w.Body.String())
	}
	var r1 struct {
		Subscription db.Subscription `json:"subscription"`
		Bill         db.Bill         `json:"bill"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &r1)
	if r1.Subscription.Amount != 100 {
		t.Fatalf("expected sub.Amount to remain 100, got %v", r1.Subscription.Amount)
	}
	if r1.Bill.ListAmount != 100 || r1.Bill.DiscountAmount != 20 || r1.Bill.PaidAmount != 80 || r1.Bill.PromoNote != "BF20" {
		t.Fatalf("unexpected discount bill: %+v", r1.Bill)
	}

	// 2. Renew with update_default_amount=true (paid=90)
	renewBody2 := `{"paid_amount":90,"update_default_amount":true}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+sub.ID+"/renew", bytes.NewBufferString(renewBody2))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("renew update default failed: %d %s", w.Code, w.Body.String())
	}
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	reloaded, _ := srv.Store.GetSubscription(ctx, admin.ID, sub.ID)
	if reloaded.Amount != 90 {
		t.Fatalf("expected sub.Amount updated to 90, got %v", reloaded.Amount)
	}

	// 3. Create standalone bill (list=68, discount=10, paid=58)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(`{"title":"SSL Cert","category":"domain","currency":"CNY","list_amount":68,"discount_amount":10,"paid_amount":58,"promo_note":"coupon"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create standalone bill failed: %d %s", w.Code, w.Body.String())
	}
	var createdBill db.Bill
	_ = json.Unmarshal(w.Body.Bytes(), &createdBill)
	if createdBill.ID == "" || createdBill.PaidAmount != 58 {
		t.Fatalf("unexpected created bill: %+v", createdBill)
	}

	// 4. Update standalone bill
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/bills/"+createdBill.ID, bytes.NewBufferString(`{"title":"SSL Cert Pro","category":"domain","currency":"CNY","list_amount":68,"discount_amount":8,"paid_amount":60,"notes":"updated"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update bill failed: %d %s", w.Code, w.Body.String())
	}

	// 5. List all bills & verify summary (80+90+60=230 paid; 20+10+8=38 discount)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/bills", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list bills failed: %d %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Items   []db.Bill `json:"items"`
		Summary struct {
			Count         int     `json:"count"`
			TotalPaid     float64 `json:"total_paid"`
			TotalDiscount float64 `json:"total_discount"`
			MonthPaid     float64 `json:"month_paid"`
			MonthDiscount float64 `json:"month_discount"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode bills response: %v", err)
	}
	if listResp.Summary.Count != 3 || listResp.Summary.TotalPaid != 230 || listResp.Summary.TotalDiscount != 38 {
		t.Fatalf("unexpected bills summary: %+v", listResp.Summary)
	}
	if listResp.Summary.MonthPaid != 230 || listResp.Summary.MonthDiscount != 38 {
		t.Fatalf("expected current-month totals 230/38, got %+v", listResp.Summary)
	}

	// 6. Standalone filter
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/bills?subscription_id=standalone", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "SSL Cert Pro") || strings.Contains(w.Body.String(), "Test VPS") {
		t.Fatalf("standalone filter failed: %d %s", w.Code, w.Body.String())
	}

	// 7. Backup export includes bills
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/backup/export", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"bills"`) {
		t.Fatalf("backup export missing bills: %d", w.Code)
	}

	// 8. Delete standalone bill
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/bills/"+createdBill.ID, nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete bill failed: %d %s", w.Code, w.Body.String())
	}
	after, _ := srv.Store.ListBills(ctx, admin.ID, "")
	if len(after) != 2 {
		t.Fatalf("expected 2 bills after delete, got %d", len(after))
	}
}

func TestLLMParseSmartRouting(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// Seed existing subscriptions
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	gc := &db.Subscription{
		UserID: admin.ID,
		Name:   "GreenCloud Tokyo JP", Category: "vps", Vendor: "greencloudvps",
		Currency: "USD", Amount: 25, BillingCycle: "annual",
		NextRenewalDate: "2027-01-15", LinkedEntity: "jp-tyo-01", Status: "active",
	}
	claude := &db.Subscription{
		UserID: admin.ID,
		Name:   "Claude Pro", Category: "ai_member", Vendor: "Anthropic",
		Currency: "USD", Amount: 20, BillingCycle: "monthly",
		NextRenewalDate: "2027-01-02", Status: "active",
	}
	_ = srv.Store.CreateSubscription(ctx, gc)
	_ = srv.Store.CreateSubscription(ctx, claude)

	// Mock OpenAI server checking existing subscriptions injected into system prompt
	callIdx := 0
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		callIdx++
		if callIdx == 1 {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"add_bill\",\"matched_subscription_id\":\"` + gc.ID + `\",\"match_reason\":\"Matches existing GreenCloud Tokyo JP\",\"name\":\"GreenCloud Tokyo JP\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"paid_amount\":20,\"list_amount\":25,\"promo_note\":\"BF20\",\"billing_cycle\":\"annual\"}"}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"create_subscription\",\"name\":\"Cursor Pro\",\"vendor\":\"Cursor\",\"category\":\"ai_member\",\"currency\":\"USD\",\"amount\":20,\"billing_cycle\":\"monthly\"}"}}]}`))
	}))
	defer mockLLM.Close()

	// Save LLM settings pointing to mock server
	llmCfg := `{"enabled":true,"provider":"openai","base_url":"` + mockLLM.URL + `/v1","model":"gpt-4o-mini","api_key":"sk-mock"}`
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(llmCfg))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update llm settings failed: %d %s", w.Code, w.Body.String())
	}

	// 1. Existing subscription -> add_bill (inside items array)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/parse-subscription", bytes.NewBufferString(`{"text":"Renewed GreenCloud Tokyo JP with BF20 for $20"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("smart parse existing failed: %d %s", w.Code, w.Body.String())
	}
	var res1 struct {
		Items []struct {
			Action                string  `json:"action"`
			MatchedSubscriptionID string  `json:"matched_subscription_id"`
			DiscountAmount        float64 `json:"discount_amount"`
			MatchedSubscription   *struct {
				Name string `json:"name"`
			} `json:"matched_subscription"`
		} `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res1)
	if len(res1.Items) != 1 || res1.Items[0].Action != "add_bill" || res1.Items[0].MatchedSubscriptionID != gc.ID || res1.Items[0].MatchedSubscription == nil || res1.Items[0].DiscountAmount != 5 {
		t.Fatalf("expected add_bill for GreenCloud with discount 5, got %+v", res1)
	}

	// 2. New service Cursor Pro -> create_subscription (no false match on Claude Pro)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/parse-subscription", bytes.NewBufferString(`{"text":"New Cursor Pro $20/month"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("smart parse new failed: %d %s", w.Code, w.Body.String())
	}
	var res2 struct {
		Items []struct {
			Action                string `json:"action"`
			MatchedSubscriptionID string `json:"matched_subscription_id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res2)
	if len(res2.Items) != 1 || res2.Items[0].Action != "create_subscription" || res2.Items[0].MatchedSubscriptionID != "" {
		t.Fatalf("expected create_subscription for Cursor Pro, got %+v", res2)
	}
}

func TestBillFXLockingAndCalendarCashflow(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()
	curMonth := now.Format("2006-01")
	dueDate := now.Format("2006-01-02")

	// Setup admin with CNY base currency
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// Create active USD subscription due this month
	subBody := fmt.Sprintf(`{"name":"Monthly USD Sub","category":"ai_member","vendor":"AcmeAI","currency":"USD","amount":10,"billing_cycle":"monthly","next_renewal_date":"%s","status":"active"}`, dueDate)
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions", bytes.NewBufferString(subBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create sub failed: %d %s", w.Code, w.Body.String())
	}
	var sub db.Subscription
	_ = json.Unmarshal(w.Body.Bytes(), &sub)

	// (1) Create standalone USD bill with manual base_amount=146.40 for paid_amount=20 -> fx_rate=7.32, fx_source="manual"
	billBody := fmt.Sprintf(`{"title":"GreenCloud Manual FX","category":"vps","currency":"USD","paid_date":"%s","list_amount":25,"discount_amount":5,"paid_amount":20,"base_amount":146.40}`, dueDate)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(billBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bill failed: %d %s", w.Code, w.Body.String())
	}
	var created db.Bill
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.BaseCurrency != "CNY" || math.Abs(created.BaseAmount-146.40) > 1e-6 || math.Abs(created.FXRate-7.32) > 1e-4 || created.FXSource != "manual" {
		t.Fatalf("expected manual FX lock 146.40 @7.32, got %+v", created)
	}

	// (2) Override live CNY rate to 8.00 -> locked bill summary MUST stay 146.40, while month_pending_estimate updates to 10 * 8.00 = 80.00
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/currency/override", bytes.NewBufferString(`{"currency":"CNY","manual_override":8.0}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("override fx failed: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/bills", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var listResp struct {
		Summary struct {
			TotalPaid            float64 `json:"total_paid"`
			TotalDiscount        float64 `json:"total_discount"`
			MonthPaid            float64 `json:"month_paid"`
			MonthPendingEstimate float64 `json:"month_pending_estimate"`
			MonthProjectedTotal  float64 `json:"month_projected_total"`
		} `json:"summary"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if math.Abs(listResp.Summary.TotalPaid-146.40) > 1e-6 || math.Abs(listResp.Summary.MonthPaid-146.40) > 1e-6 {
		t.Fatalf("locked bill summary drifted after FX override: %+v", listResp.Summary)
	}
	if math.Abs(listResp.Summary.MonthPendingEstimate-80.00) > 1e-6 || math.Abs(listResp.Summary.MonthProjectedTotal-226.40) > 1e-6 {
		t.Fatalf("expected pending=80.00 projected=226.40 at live FX 8.0, got %+v", listResp.Summary)
	}
	if math.Abs(listResp.Summary.TotalDiscount-36.60) > 1e-6 {
		t.Fatalf("expected locked discount 5 * 7.32 = 36.60, got %+v", listResp.Summary)
	}

	// (3) PUT editing notes ONLY preserves locked fx_rate=7.32, base_amount=146.40, fx_source="manual"
	updBody := fmt.Sprintf(`{"title":"GreenCloud Manual FX","category":"vps","currency":"USD","paid_date":"%s","list_amount":25,"discount_amount":5,"paid_amount":20,"notes":"edited note only"}`, dueDate)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/bills/"+created.ID, bytes.NewBufferString(updBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update bill notes failed: %d %s", w.Code, w.Body.String())
	}
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	reloadedBill, _ := srv.Store.GetBill(ctx, admin.ID, created.ID)
	if reloadedBill.FXSource != "manual" || math.Abs(reloadedBill.FXRate-7.32) > 1e-4 || math.Abs(reloadedBill.BaseAmount-146.40) > 1e-6 {
		t.Fatalf("editing notes overwrote locked FX: %+v", reloadedBill)
	}

	// (4) Calendar before renew: pending_total=80.00, paid_total=146.40
	calURL := fmt.Sprintf("/api/v1/dashboard/calendar?year=%d&month=%d", now.Year(), int(now.Month()))
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, calURL, nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var calBefore struct {
		PaidTotal    float64 `json:"paid_total"`
		PendingTotal float64 `json:"pending_total"`
		MonthTotal   float64 `json:"month_total"`
		PaidEvents   []any   `json:"paid_events"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &calBefore)
	if math.Abs(calBefore.PaidTotal-146.40) > 1e-6 || math.Abs(calBefore.PendingTotal-80.00) > 1e-6 || math.Abs(calBefore.MonthTotal-226.40) > 1e-6 {
		t.Fatalf("unexpected calendar before renew (%s): %+v", curMonth, calBefore)
	}

	// Renew subscription (10 USD @ live 8.00 -> locks 80.00 CNY bill)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions/"+sub.ID+"/renew", bytes.NewBufferString(`{"paid_date":"`+dueDate+`"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("renew failed: %d %s", w.Code, w.Body.String())
	}

	// Calendar after renew: subscription moved from pending_total (0) to paid_total (146.40 + 80.00 = 226.40)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, calURL, nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var calAfter struct {
		PaidTotal    float64 `json:"paid_total"`
		PendingTotal float64 `json:"pending_total"`
		MonthTotal   float64 `json:"month_total"`
		PaidEvents   []any   `json:"paid_events"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &calAfter)
	if math.Abs(calAfter.PaidTotal-226.40) > 1e-6 || math.Abs(calAfter.PendingTotal-0) > 1e-6 || math.Abs(calAfter.MonthTotal-226.40) > 1e-6 || len(calAfter.PaidEvents) != 2 {
		t.Fatalf("unexpected calendar after renew: %+v", calAfter)
	}
}

func TestCalendarPaidEventDisplayFXRate(t *testing.T) {
	_, handler := newTestServer(t)
	now := time.Now().UTC()
	dueDate := now.Format("2006-01-02")

	// Setup admin with CNY accounting currency
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// Set CNY rate to 7.20 first, then redtea_unit_price_cny to 4.0 so RTB rate = 1.80 (1 CNY = 0.25 RTB)
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/currency/override", bytes.NewBufferString(`{"currency":"CNY","manual_override":7.20}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("override CNY fx failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"redtea_unit_price_cny":4.0}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("set redtea price failed: %d %s", w.Code, w.Body.String())
	}

	// Create foreign USD bill with manual base_amount=146.40 for paid_amount=20 (fx_rate=7.32, fx_source="manual")
	usdBill := fmt.Sprintf(`{"title":"USD Manual FX","category":"vps","currency":"USD","paid_date":"%s","paid_amount":20,"base_amount":146.40}`, dueDate)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(usdBill))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create USD bill failed: %d %s", w.Code, w.Body.String())
	}

	// Create same-currency CNY bill (fx_rate=1.0, fx_source="auto")
	cnyBill := fmt.Sprintf(`{"title":"CNY Local Bill","category":"other","currency":"CNY","paid_date":"%s","paid_amount":100}`, dueDate)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(cnyBill))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create CNY bill failed: %d %s", w.Code, w.Body.String())
	}

	type paidEv struct {
		Title              string  `json:"title"`
		Currency           string  `json:"currency"`
		BaseAmount         float64 `json:"base_amount"`
		BaseCurrency       string  `json:"base_currency"`
		AccountingCurrency string  `json:"accounting_currency"`
		FXRate             float64 `json:"fx_rate"`
		FXSource           string  `json:"fx_source"`
	}
	fetchCalendar := func(displayCur string) map[string]paidEv {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(fmt.Sprintf(`{"display_currency":"%s"}`, displayCur)))
		req.AddCookie(cookie)
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("set display_currency=%s failed: %d %s", displayCur, w.Code, w.Body.String())
		}
		calURL := fmt.Sprintf("/api/v1/dashboard/calendar?year=%d&month=%d", now.Year(), int(now.Month()))
		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, calURL, nil)
		req.AddCookie(cookie)
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("get calendar (%s) failed: %d %s", displayCur, w.Code, w.Body.String())
		}
		var resp struct {
			PaidEvents []paidEv `json:"paid_events"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode calendar (%s) failed: %v", displayCur, err)
		}
		out := make(map[string]paidEv, len(resp.PaidEvents))
		for _, ev := range resp.PaidEvents {
			out[ev.Title] = ev
		}
		return out
	}

	// (1) display_currency = CNY
	cnyView := fetchCalendar("CNY")
	if ev := cnyView["USD Manual FX"]; ev.BaseCurrency != "CNY" || math.Abs(ev.BaseAmount-146.40) > 1e-6 || math.Abs(ev.FXRate-7.32) > 1e-4 || ev.FXSource != "manual" {
		t.Fatalf("CNY view USD bill mismatch: %+v", ev)
	}
	if ev := cnyView["CNY Local Bill"]; ev.BaseCurrency != "CNY" || math.Abs(ev.BaseAmount-100.00) > 1e-6 || ev.FXRate != 0 || ev.FXSource != "" {
		t.Fatalf("CNY view CNY bill mismatch: %+v", ev)
	}

	// (2) display_currency = RTB
	rtbView := fetchCalendar("RTB")
	if ev := rtbView["USD Manual FX"]; ev.BaseCurrency != "RTB" || math.Abs(ev.BaseAmount-36.60) > 1e-6 || math.Abs(ev.FXRate-1.83) > 1e-4 || ev.FXSource != "manual" {
		t.Fatalf("RTB view USD bill mismatch: %+v", ev)
	}
	if ev := rtbView["CNY Local Bill"]; ev.BaseCurrency != "RTB" || math.Abs(ev.BaseAmount-25.00) > 1e-6 || math.Abs(ev.FXRate-0.25) > 1e-4 || ev.FXSource != "" {
		t.Fatalf("RTB view CNY bill mismatch: %+v", ev)
	}

	// (3) display_currency = USD
	usdView := fetchCalendar("USD")
	if ev := usdView["USD Manual FX"]; ev.BaseCurrency != "USD" || ev.FXRate != 0 || ev.FXSource != "" {
		t.Fatalf("USD view USD bill mismatch: %+v", ev)
	}
	if ev := usdView["CNY Local Bill"]; ev.BaseCurrency != "USD" || math.Abs(ev.FXRate-(1.0/7.20)) > 1e-4 || ev.FXSource != "" {
		t.Fatalf("USD view CNY bill mismatch: %+v", ev)
	}
}

func TestRTBCurrencySettingsAndBaseConversion(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// Create 20 CNY/month subscription -> default 4 CNY/RTB = 5 RTB
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: admin.ID, Name: "Test Plan", Category: "saas", Currency: "CNY", Amount: 20, BillingCycle: "monthly", Status: "active",
	})

	// Update redtea_unit_price_cny to 5.0 via PUT /api/v1/settings/general
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"redtea_unit_price_cny":5.0}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update general settings failed: %d %s", w.Code, w.Body.String())
	}
	var gen struct {
		BaseCurrency        string  `json:"base_currency"`
		RedTeaUnitPriceCNY  float64 `json:"redtea_unit_price_cny"`
		RedTeaRateToUSD     float64 `json:"redtea_rate_to_usd"`
		RedTeaUnitPriceBase float64 `json:"redtea_unit_price_base"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &gen)
	if math.Abs(gen.RedTeaUnitPriceCNY-5.0) > 1e-6 || math.Abs(gen.RedTeaRateToUSD-1.45) > 1e-4 || math.Abs(gen.RedTeaUnitPriceBase-5.0) > 1e-4 {
		t.Fatalf("unexpected general settings after RTB update: %+v", gen)
	}

	// Dashboard & bills expose updated redtea_unit_price=5.0
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var ov struct {
		RedTeaUnitPrice float64 `json:"redtea_unit_price"`
		KPIs            struct {
			FixedMonthly float64 `json:"fixed_monthly"`
		} `json:"kpis"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &ov)
	if math.Abs(ov.RedTeaUnitPrice-5.0) > 1e-4 {
		t.Fatalf("expected dashboard redtea_unit_price=5.0, got %+v", ov)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/bills", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var billsResp struct {
		RedTeaUnitPrice float64 `json:"redtea_unit_price"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &billsResp)
	if math.Abs(billsResp.RedTeaUnitPrice-5.0) > 1e-4 {
		t.Fatalf("expected bills redtea_unit_price=5.0, got %+v", billsResp)
	}

	// Switch base_currency to RTB -> 20 CNY / 5 CNY per RTB = 4.0 RTB
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"base_currency":"RTB"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("switch base currency to RTB failed: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var rtbOv struct {
		BaseCurrency    string  `json:"base_currency"`
		RedTeaUnitPrice float64 `json:"redtea_unit_price"`
		KPIs            struct {
			FixedMonthly float64 `json:"fixed_monthly"`
		} `json:"kpis"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &rtbOv)
	if rtbOv.BaseCurrency != "RTB" || math.Abs(rtbOv.RedTeaUnitPrice-1.0) > 1e-4 || math.Abs(rtbOv.KPIs.FixedMonthly-4.0) > 1e-4 {
		t.Fatalf("expected base=RTB, unit=1.0, fixed_monthly=4.0, got %+v", rtbOv)
	}

	// Verify natural-month cashflow KPIs are present and consistent on overview
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var cashResp struct {
		KPIs map[string]float64 `json:"kpis"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cashResp); err != nil {
		t.Fatalf("decode cashflow KPIs: %v", err)
	}
	actual, hasActual := cashResp.KPIs["month_actual_paid"]
	pending, hasPending := cashResp.KPIs["month_pending_estimate"]
	projected, hasProjected := cashResp.KPIs["month_cash_projected"]
	if !hasActual || !hasPending || !hasProjected {
		t.Fatalf("missing cashflow KPI keys: %+v", cashResp.KPIs)
	}
	if math.Abs(projected-round2(actual+pending)) > 1e-6 {
		t.Fatalf("month_cash_projected mismatch: actual=%v pending=%v projected=%v", actual, pending, projected)
	}
}

func TestRedTeaUnitScaleSettings(t *testing.T) {
	_, handler := newTestServer(t)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"RTB"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	checkScale := func(path, want string) {
		t.Helper()
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(cookie)
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d %s", path, rr.Code, rr.Body.String())
		}
		var resp struct {
			RedTeaUnitScale string `json:"redtea_unit_scale"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		if resp.RedTeaUnitScale != want {
			t.Fatalf("%s redtea_unit_scale = %q, want %q", path, resp.RedTeaUnitScale, want)
		}
	}

	// Default is "auto"
	checkScale("/api/v1/settings/general", "auto")
	checkScale("/api/v1/auth/status", "auto")

	// Reject invalid scale
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"redtea_unit_scale":"gallon"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid redtea_unit_scale, got %d %s", w.Code, w.Body.String())
	}

	// Switch to "bottle" and verify persistence on both endpoints
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"redtea_unit_scale":"bottle"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update redtea_unit_scale failed: %d %s", w.Code, w.Body.String())
	}
	checkScale("/api/v1/settings/general", "bottle")
	checkScale("/api/v1/auth/status", "bottle")
}

func TestSecurityHardeningRegressions(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie1 := w.Result().Cookies()[0]

	// Second login for multi-session password-change invalidation check
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"admin","password":"password123"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("login2 failed: %d", w.Code)
	}
	cookie2 := w.Result().Cookies()[0]

	// Enable ForwardAuth SSO header mode trusting only 127.0.0.1/32
	_ = srv.Auth.SaveSSOConfig(ctx, auth.SSOConfig{
		Mode:           "header",
		HeaderUser:     "Remote-User",
		HeaderEmail:    "Remote-Email",
		TrustedProxies: "127.0.0.1/32",
	})

	// 1. Untrusted X-Forwarded-For + Remote-User MUST NOT bypass ForwardAuth SSO (401)
	w = httptest.NewRecorder()
	spoofReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	spoofReq.RemoteAddr = "203.0.113.99:5555"
	spoofReq.Header.Set("X-Forwarded-For", "127.0.0.1")
	spoofReq.Header.Set("Remote-User", "admin")
	handler.ServeHTTP(w, spoofReq)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for spoofed X-Forwarded-For ForwardAuth, got %d", w.Code)
	}

	// Create API token for CSRF exemption & expiry tests
	plainTok, _, err := srv.Auth.CreateAPIToken(ctx, func() string {
		u, _ := srv.Store.GetUserByUsername(ctx, "admin")
		return u.ID
	}(), "csrf-test", "")
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	// 2. CSRF: Cross-site Origin on session-cookie POST -> 403; same-origin -> 201; API token ignores Origin
	w = httptest.NewRecorder()
	csrfReq := httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(`{"title":"CSRF Test","paid_amount":10}`))
	csrfReq.Host = "app.local"
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfReq.AddCookie(cookie1)
	handler.ServeHTTP(w, csrfReq)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site session POST, got %d", w.Code)
	}

	w = httptest.NewRecorder()
	sameReq := httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(`{"title":"Same Origin","paid_amount":10}`))
	sameReq.Host = "app.local"
	sameReq.Header.Set("Origin", "http://app.local")
	sameReq.AddCookie(cookie1)
	handler.ServeHTTP(w, sameReq)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for same-origin session POST, got %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	tokReq := httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(`{"title":"Token Bill","paid_amount":10}`))
	tokReq.Host = "app.local"
	tokReq.Header.Set("Origin", "https://evil.example")
	tokReq.Header.Set("Authorization", "Bearer "+plainTok)
	handler.ServeHTTP(w, tokReq)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for API token POST ignoring Origin, got %d %s", w.Code, w.Body.String())
	}

	// 3. Password change invalidates other session (cookie2) and rotates current session (cookie1)
	w = httptest.NewRecorder()
	pwReq := httptest.NewRequest(http.MethodPut, "/api/v1/auth/password", bytes.NewBufferString(`{"current_password":"password123","new_password":"newpassword456"}`))
	pwReq.AddCookie(cookie1)
	handler.ServeHTTP(w, pwReq)
	if w.Code != http.StatusOK {
		t.Fatalf("change password failed: %d %s", w.Code, w.Body.String())
	}
	var rotatedCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			rotatedCookie = c
		}
	}
	if rotatedCookie == nil {
		t.Fatalf("expected rotated session cookie after password change")
	}
	// Old cookie2 must be rejected (401)
	w = httptest.NewRecorder()
	oldReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	oldReq.AddCookie(cookie2)
	handler.ServeHTTP(w, oldReq)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected old session invalidated (401), got %d", w.Code)
	}
	// Rotated cookie must succeed (200)
	w = httptest.NewRecorder()
	newReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	newReq.AddCookie(rotatedCookie)
	handler.ServeHTTP(w, newReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected rotated session valid (200), got %d", w.Code)
	}

	// 4. Oversized JSON body (> 2 MiB) rejected cleanly (400 or 413)
	bigPayload := `{"title":"` + strings.Repeat("A", (2<<20)+1024) + `","paid_amount":1}`
	w = httptest.NewRecorder()
	bigReq := httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(bigPayload))
	bigReq.Header.Set("Authorization", "Bearer "+plainTok)
	handler.ServeHTTP(w, bigReq)
	if w.Code != http.StatusRequestEntityTooLarge && w.Code != http.StatusBadRequest {
		t.Fatalf("expected 413/400 for oversized JSON body, got %d", w.Code)
	}

	// 5. Expired & malformed API token rejected (401)
	u, _ := srv.Store.GetUserByUsername(ctx, "admin")
	_ = srv.Store.CreateAPIToken(ctx, &db.APIToken{
		UserID: u.ID, Name: "Expired", TokenPrefix: "rtb_exp", TokenHash: auth.HashToken("rtb_expired_tok"),
		ExpiresAt: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
	})
	_ = srv.Store.CreateAPIToken(ctx, &db.APIToken{
		UserID: u.ID, Name: "BadDate", TokenPrefix: "rtb_bad", TokenHash: auth.HashToken("rtb_baddate_tok"),
		ExpiresAt: "not-rfc3339",
	})
	for _, tok := range []string{"rtb_expired_tok", "rtb_baddate_tok"} {
		w = httptest.NewRecorder()
		er := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		er.Header.Set("Authorization", "Bearer "+tok)
		handler.ServeHTTP(w, er)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for token %s, got %d", tok, w.Code)
		}
	}

	// 6. CSV export neutralizes formula injection with leading single quote
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: u.ID, Name: `=cmd|'/C calc'!A0`, Category: "other", Currency: "CNY", Amount: 1, BillingCycle: "monthly", Status: "active",
	})
	w = httptest.NewRecorder()
	csvReq := httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions/export?format=csv", nil)
	csvReq.Header.Set("Authorization", "Bearer "+plainTok)
	handler.ServeHTTP(w, csvReq)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"'=cmd|'/C calc'!A0"`) && !strings.Contains(w.Body.String(), `'=cmd|'/C calc'!A0`) {
		t.Fatalf("expected formula-neutralized CSV cell, got: %s", w.Body.String())
	}

	// 7. Login rate limiter triggers 429 after 10 attempts (we already did 1 login on this router)
	rlHandler := srv.NewRouter()
	saw429 := false
	for i := 0; i < 12; i++ {
		w = httptest.NewRecorder()
		lr := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"admin","password":"wrong"}`))
		lr.RemoteAddr = "198.51.100.42:4000"
		rlHandler.ServeHTTP(w, lr)
		if w.Code == http.StatusTooManyRequests {
			saw429 = true
			if w.Header().Get("Retry-After") == "" {
				t.Fatalf("expected Retry-After header on 429")
			}
			break
		}
	}
	if !saw429 {
		t.Fatalf("expected 429 rate limit after 10 login attempts")
	}

	// 8. Revoking non-existent token returns 404
	w = httptest.NewRecorder()
	revReq := httptest.NewRequest(http.MethodDelete, "/api/v1/tokens/does-not-exist", nil)
	revReq.Header.Set("Authorization", "Bearer "+plainTok)
	handler.ServeHTTP(w, revReq)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 revoking unknown token, got %d", w.Code)
	}
}

func TestLLMParseMultimodalAndVisionToggle(t *testing.T) {
	_, handler := newTestServer(t)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	mockVLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"summary\":\"2 items\",\"items\":[{\"action\":\"create_subscription\",\"name\":\"Screenshot SaaS\",\"category\":\"saas\",\"currency\":\"USD\",\"amount\":15,\"billing_cycle\":\"monthly\"},{\"action\":\"create_subscription_and_bill\",\"name\":\"Spotify Duo\",\"category\":\"media\",\"vendor\":\"Spotify\",\"currency\":\"USD\",\"amount\":16.99,\"paid_amount\":11.99,\"list_amount\":16.99,\"billing_cycle\":\"monthly\"}]}"}}]}`))
	}))
	defer mockVLM.Close()

	const pngB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="
	body := `{"text":"","images":[{"mime_type":"image/png","data":"` + pngB64 + `"}]}`

	// 1. supports_vision=false -> 400
	cfgOff := `{"enabled":true,"provider":"openai","base_url":"` + mockVLM.URL + `/v1","model":"text-only","api_key":"sk-mock","supports_vision":false}`
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(cfgOff))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save llm off failed: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/parse-subscription", bytes.NewBufferString(body))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when supports_vision=false, got %d %s", w.Code, w.Body.String())
	}

	// 2. supports_vision=true -> 200 multi-item multimodal pass
	cfgOn := `{"enabled":true,"provider":"openai","base_url":"` + mockVLM.URL + `/v1","model":"gpt-4o-mini","api_key":"sk-mock","supports_vision":true}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(cfgOn))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save llm on failed: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/parse-subscription", bytes.NewBufferString(body))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Screenshot SaaS") || !strings.Contains(w.Body.String(), "create_subscription_and_bill") {
		t.Fatalf("expected 200 multi-item multimodal parse, got %d %s", w.Code, w.Body.String())
	}
}

func TestUnifiedElectricityBillsAndRemovedLegacyRoute(t *testing.T) {
	_, handler := newTestServer(t)
	today := time.Now().UTC().Format("2006-01-02")

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 1. Legacy /api/v1/electricity/bills route must return 404
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/electricity/bills", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for removed /api/v1/electricity/bills, got %d", w.Code)
	}

	// 2. Create unified bill with category="electricity" and usage_kwh=310.5
	billBody := fmt.Sprintf(`{"title":"Homelab Power","vendor":"State Grid","category":"electricity","paid_date":"%s","paid_amount":168.5,"currency":"CNY","usage_kwh":310.5}`, today)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(billBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create electricity bill failed: %d %s", w.Code, w.Body.String())
	}

	// 3. Infrastructure overview exposes it in electricity_bills and electricity.kwh_30d/cost_30d
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("infra overview failed: %d %s", w.Code, w.Body.String())
	}
	var infra struct {
		Electricity struct {
			KWh30d  float64 `json:"kwh_30d"`
			Cost30d float64 `json:"cost_30d"`
		} `json:"electricity"`
		ElectricityBills []db.Bill `json:"electricity_bills"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &infra); err != nil {
		t.Fatalf("decode infra overview: %v", err)
	}
	if len(infra.ElectricityBills) != 1 || math.Abs(infra.ElectricityBills[0].UsageKWh-310.5) > 1e-6 {
		t.Fatalf("expected 1 unified electricity bill with 310.5 kWh, got %+v", infra.ElectricityBills)
	}
	if math.Abs(infra.Electricity.KWh30d-310.5) > 1e-6 || math.Abs(infra.Electricity.Cost30d-168.5) > 1e-6 {
		t.Fatalf("expected electricity stats 310.5 kWh / 168.5, got %+v", infra.Electricity)
	}
}

func TestLLMSettingsReuseAISourceSecurity(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// Seed an AI model provider source (deepseek) and a non-AI source (aws)
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	aiEnc, _ := srv.Cipher.EncryptMap(map[string]string{"api_key": "sk-reused-secret-9999"})
	aiSrc := &db.DataSource{
		UserID: admin.ID, Name: "DeepSeek Main", Provider: "deepseek", Category: "ai", Enabled: true, SecretsEnc: aiEnc,
	}
	if err := srv.Store.CreateDataSource(ctx, aiSrc); err != nil {
		t.Fatalf("create ai source: %v", err)
	}
	awsEnc, _ := srv.Cipher.EncryptMap(map[string]string{"access_key_id": "AKIA", "secret_access_key": "aws-secret"})
	awsSrc := &db.DataSource{
		UserID: admin.ID, Name: "AWS Prod", Provider: "aws", Category: "cloud", Enabled: true, SecretsEnc: awsEnc,
	}
	if err := srv.Store.CreateDataSource(ctx, awsSrc); err != nil {
		t.Fatalf("create aws source: %v", err)
	}

	// 1. Reusing non-AI source_id MUST fail with 400
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":"https://api.deepseek.com/v1","model":"deepseek-chat","source_id":"%s"}`, awsSrc.ID)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 reusing non-AI aws source, got %d %s", w.Code, w.Body.String())
	}

	// 2. Mock OpenAI server verifies Authorization header uses the reused key
	var gotAuth string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"name\":\"Test VPS\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":10,\"billing_cycle\":\"monthly\"}"}}]}`))
	}))
	defer mockLLM.Close()

	// 3. Reusing deepseek AI source_id succeeds, masks key as ****9999, never leaks plaintext
	cfgBody := fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":"%s/v1","model":"deepseek-chat","source_id":"%s","supports_vision":false}`, mockLLM.URL, aiSrc.ID)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(cfgBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 reusing AI source, got %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-reused-secret-9999") || !strings.Contains(w.Body.String(), "****9999") {
		t.Fatalf("expected masked ****9999 without plaintext leak, got: %s", w.Body.String())
	}

	// 4. POST /api/v1/settings/llm/test resolves reused secret server-side
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/settings/llm/test", bytes.NewBufferString(cfgBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("expected llm test ok:true, got %d %s", w.Code, w.Body.String())
	}
	if gotAuth != "Bearer sk-reused-secret-9999" {
		t.Fatalf("expected upstream Bearer sk-reused-secret-9999, got %q", gotAuth)
	}
}

func TestCloudCreditsSyncedSubsAndOpenAIReuseError(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 1. OpenAI source with only admin_api_key must fail clearly on LLM reuse
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	oaAdminEnc, _ := srv.Cipher.EncryptMap(map[string]string{"admin_api_key": "sk-admin-only"})
	oaSrc := &db.DataSource{
		UserID: admin.ID, Name: "OpenAI Org", Provider: "openai", Category: "ai", Enabled: false, SecretsEnc: oaAdminEnc,
	}
	if err := srv.Store.CreateDataSource(ctx, oaSrc); err != nil {
		t.Fatalf("create openai source: %v", err)
	}
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":"https://api.openai.com/v1","model":"gpt-4o-mini","source_id":"%s"}`, oaSrc.ID)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "admin_api_key") {
		t.Fatalf("expected clear 400 mentioning admin_api_key, got %d %s", w.Code, w.Body.String())
	}

	// 2. CloudSnapshot persists cash_balance, credit_balance, credits_applied
	_ = srv.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: admin.ID, SourceID: "c1", Provider: "aliyun", AccountName: "Aliyun CN",
		Balance: 520, CashBalance: 220, CreditBalance: 300, CreditsApplied: 48.5, MTDSpend: 109.5, Currency: "CNY",
	})
	snaps, err := srv.Store.ListLatestCloudSnapshots(ctx, admin.ID)
	if err != nil || len(snaps) != 1 {
		t.Fatalf("list cloud snapshots failed: %v %+v", err, snaps)
	}
	if math.Abs(snaps[0].CashBalance-220) > 1e-6 || math.Abs(snaps[0].CreditBalance-300) > 1e-6 || math.Abs(snaps[0].CreditsApplied-48.5) > 1e-6 {
		t.Fatalf("unexpected cloud credit fields: %+v", snaps[0])
	}

	// 3. UpsertSyncedSubscription preserves user-editable fields on update
	sub := &db.Subscription{
		UserID:      admin.ID,
		ExternalRef: "source:s1:inst:ecs-1", Name: "ECS Raw", Category: "cloud_fixed", Vendor: "aliyun",
		Currency: "CNY", Amount: 50, BillingCycle: "monthly", NextRenewalDate: "2027-01-10", AutoRenew: false,
	}
	if err := srv.Store.UpsertSyncedSubscription(ctx, sub); err != nil {
		t.Fatalf("insert synced sub: %v", err)
	}
	// Simulate user editing name, linked_entity, notes, tags, traffic_quota_gb, status
	sub.Name = "My Prod Gateway"
	sub.LinkedEntity = "gw-01"
	sub.TrafficQuotaGB = 1000
	sub.Tags = []string{"prod"}
	sub.Notes = "user note"
	sub.Status = "paused"
	if err := srv.Store.UpdateSubscription(ctx, sub); err != nil {
		t.Fatalf("user update synced sub: %v", err)
	}
	// Re-sync with new renewal date & zero amount (should keep amount=50 & all user fields)
	resync := &db.Subscription{
		UserID:      admin.ID,
		ExternalRef: "source:s1:inst:ecs-1", Name: "ECS Overwrite Attempt", Category: "cloud_fixed", Vendor: "aliyun",
		Currency: "USD", Amount: 0, BillingCycle: "annual", NextRenewalDate: "2027-02-10", AutoRenew: true,
	}
	if err := srv.Store.UpsertSyncedSubscription(ctx, resync); err != nil {
		t.Fatalf("resync sub: %v", err)
	}
	got, err := srv.Store.GetSubscription(ctx, admin.ID, sub.ID)
	if err != nil || got == nil {
		t.Fatalf("get sub: %v", err)
	}
	if got.Name != "My Prod Gateway" || got.LinkedEntity != "gw-01" || got.TrafficQuotaGB != 1000 || got.Notes != "user note" || got.Status != "paused" {
		t.Fatalf("user fields were overwritten by sync: %+v", got)
	}
	if got.NextRenewalDate != "2027-02-10" || !got.AutoRenew || math.Abs(got.Amount-50) > 1e-6 || got.Currency != "CNY" || got.BillingCycle != "monthly" {
		t.Fatalf("unexpected synced fields: %+v", got)
	}

	// 4. Re-sync with positive amount updates amount/currency/billing_cycle
	resync2 := &db.Subscription{
		UserID:      admin.ID,
		ExternalRef: "source:s1:inst:ecs-1", Amount: 88, Currency: "CNY", BillingCycle: "quarterly", NextRenewalDate: "2027-05-10", AutoRenew: true,
	}
	if err := srv.Store.UpsertSyncedSubscription(ctx, resync2); err != nil {
		t.Fatalf("resync2 sub: %v", err)
	}
	got2, _ := srv.Store.GetSubscription(ctx, admin.ID, sub.ID)
	if math.Abs(got2.Amount-88) > 1e-6 || got2.BillingCycle != "quarterly" || got2.Name != "My Prod Gateway" {
		t.Fatalf("unexpected resync2 fields: %+v", got2)
	}
}

func TestElectricityFallbackAndLastKnownGood(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	promMode := "live"
	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch promMode {
		case "live":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"250.0"]}]}}`))
		case "empty":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		}
	}))
	defer promSrv.Close()

	// Configure pure Prometheus connection + power source (prometheus_fallback)
	promCfgBody := fmt.Sprintf(`{"enabled":true,"url":"%s","auth_type":"none"}`, promSrv.URL)
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/prometheus", bytes.NewBufferString(promCfgBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save prometheus settings failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/power-source", bytes.NewBufferString(`{"mode":"prometheus_fallback","promql_expr":"sum(increase(ha_energy[30d]))","static_watts":150}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save power source settings failed: %d %s", w.Code, w.Body.String())
	}

	// (1) prometheus_fallback live -> cached hold on empty vector + power-source/test has_sample:false
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/prometheus/sync", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("prom sync live failed: %d %s", w.Code, w.Body.String())
	}
	var syncLive struct {
		OK     bool    `json:"ok"`
		KWh30d float64 `json:"kwh_30d"`
		Cost   float64 `json:"cost_30d"`
		Source string  `json:"source"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &syncLive)
	if !syncLive.OK || syncLive.Source != "live" || math.Abs(syncLive.KWh30d-250.0) > 1e-6 || syncLive.Cost <= 0 {
		t.Fatalf("expected live 250 kWh, got %+v", syncLive)
	}
	admin1, _ := srv.Store.GetUserByUsername(ctx, "admin")
	cachedKWh, cachedAt := srv.loadLastGoodElectricity(ctx, admin1.ID)
	if math.Abs(cachedKWh-250.0) > 1e-6 || cachedAt == "" {
		t.Fatalf("expected persisted last_good_electricity=250, got kwh=%f at=%q", cachedKWh, cachedAt)
	}

	promMode = "empty"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/prometheus/sync", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var syncEmpty struct {
		OK          bool    `json:"ok"`
		KWh30d      float64 `json:"kwh_30d"`
		Cost        float64 `json:"cost_30d"`
		Source      string  `json:"source"`
		StaleReason string  `json:"stale_reason"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &syncEmpty)
	if !syncEmpty.OK || syncEmpty.Source != "cached" || syncEmpty.StaleReason != "no_data" || math.Abs(syncEmpty.KWh30d-250.0) > 1e-6 || syncEmpty.Cost <= 0 {
		t.Fatalf("expected cached hold on empty vector, got %+v", syncEmpty)
	}

	// /settings/prometheus/test is pure vector(1) connectivity check
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/settings/prometheus/test", bytes.NewBufferString(promCfgBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var promTestResp struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &promTestResp)
	if !promTestResp.OK {
		t.Fatalf("expected prometheus connection test ok=true, got %+v", promTestResp)
	}

	// /settings/power-source/test reports has_sample:false on empty vector
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/settings/power-source/test", bytes.NewBufferString(`{"promql_expr":"sum(increase(ha_energy[30d]))"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var testResp struct {
		OK        bool `json:"ok"`
		HasSample bool `json:"has_sample"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &testResp)
	if !testResp.OK || testResp.HasSample {
		t.Fatalf("expected ok=true has_sample=false, got %+v", testResp)
	}

	// (2)-(5) Fresh server covering static, manual, prometheus (no static), and prometheus_fallback
	srv2, handler2 := newTestServer(t)
	w = httptest.NewRecorder()
	handler2.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	cookie2 := w.Result().Cookies()[0]

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/electricity", bytes.NewBufferString(`{"mode":"flat","currency":"CNY","flat_rate":0.52}`))
	req.AddCookie(cookie2)
	handler2.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save electricity tariff failed: %d %s", w.Code, w.Body.String())
	}

	setPower := func(body string) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/api/v1/settings/power-source", bytes.NewBufferString(body))
		r.AddCookie(cookie2)
		handler2.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("save power source %s failed: %d %s", body, w.Code, w.Body.String())
		}
	}

	admin2, _ := srv2.Store.GetUserByUsername(ctx, "admin")
	// prometheus_fallback -> static_fallback (108.0 kWh / 56.16) when no live/cache/bill
	setPower(`{"mode":"prometheus_fallback","static_watts":150}`)
	est := srv2.ResolveElectricityEstimate(ctx, admin2.ID)
	if est.Source != "static_fallback" || math.Abs(est.KWh-108.0) > 1e-6 || math.Abs(est.Cost-56.16) > 1e-6 {
		t.Fatalf("expected static_fallback 108 kWh / 56.16, got %+v", est)
	}

	// prometheus mode must NOT use static_watts
	setPower(`{"mode":"prometheus","static_watts":150}`)
	if estP := srv2.ResolveElectricityEstimate(ctx, admin2.ID); estP.Source != "none" || estP.KWh != 0 {
		t.Fatalf("expected prometheus mode without sample/bill to return none, got %+v", estP)
	}

	// manual mode without bill -> none
	setPower(`{"mode":"manual","static_watts":150}`)
	if estM := srv2.ResolveElectricityEstimate(ctx, admin2.ID); estM.Source != "none" {
		t.Fatalf("expected manual mode without bill to return none, got %+v", estM)
	}

	// Add current-month electricity bill
	today := time.Now().UTC().Format("2006-01-02")
	billBody := fmt.Sprintf(`{"title":"Power Bill","vendor":"State Grid","category":"electricity","paid_date":"%s","paid_amount":123.45,"currency":"CNY","usage_kwh":210}`, today)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(billBody))
	req.AddCookie(cookie2)
	handler2.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create electricity bill failed: %d %s", w.Code, w.Body.String())
	}

	// manual mode -> bill
	if estMB := srv2.ResolveElectricityEstimate(ctx, admin2.ID); estMB.Source != "bill" || math.Abs(estMB.KWh-210.0) > 1e-6 || math.Abs(estMB.Cost-123.45) > 1e-6 {
		t.Fatalf("expected manual mode bill 210 kWh / 123.45, got %+v", estMB)
	}

	// prometheus_fallback -> bill overrides static_fallback
	setPower(`{"mode":"prometheus_fallback","static_watts":150}`)
	if estFB := srv2.ResolveElectricityEstimate(ctx, admin2.ID); estFB.Source != "bill" || math.Abs(estFB.KWh-210.0) > 1e-6 {
		t.Fatalf("expected prometheus_fallback bill override, got %+v", estFB)
	}

	// static mode ignores bill and always returns static (108.0 kWh)
	setPower(`{"mode":"static","static_watts":150}`)
	if estS := srv2.ResolveElectricityEstimate(ctx, admin2.ID); estS.Source != "static" || math.Abs(estS.KWh-108.0) > 1e-6 || math.Abs(estS.Cost-56.16) > 1e-6 {
		t.Fatalf("expected static mode 108 kWh / 56.16 even with bill present, got %+v", estS)
	}

	// (6) Traffic source modes filter vps_traffic properly
	_ = srv2.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: admin2.ID, SourceID: "ali-1", Provider: "aliyun", AccountName: "Aliyun CDT",
		Balance: 100, Currency: "CNY", TrafficTotalGB: 200, TrafficRemainingGB: 50, SyncedAt: time.Now().UTC().Format(time.RFC3339),
	})
	_ = srv2.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: admin2.ID, Name: "Manual VPS", Category: "vps", Vendor: "bandwagon",
		Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active",
		LinkedEntity: "bwg-01", TrafficQuotaGB: 1000, TrafficResetDay: 1,
	})
	// Synced VPS belonging to ali-1 should be deduped in provider_first mode
	_ = srv2.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: admin2.ID, Name: "Aliyun Synced ECS", Category: "vps", Vendor: "aliyun",
		Currency: "CNY", Amount: 50, BillingCycle: "monthly", Status: "active",
		LinkedEntity: "ali-ecs-01", TrafficQuotaGB: 200, TrafficResetDay: 1, ExternalRef: "source:ali-1:inst:ecs-1",
	})

	getTraffic := func(mode string) []struct {
		SubscriptionID string `json:"subscription_id"`
		Source         string `json:"source"`
	} {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/api/v1/settings/traffic-source", bytes.NewBufferString(fmt.Sprintf(`{"mode":"%s"}`, mode)))
		r.AddCookie(cookie2)
		handler2.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("set traffic mode %s failed: %d %s", mode, w.Code, w.Body.String())
		}
		w = httptest.NewRecorder()
		r = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
		r.AddCookie(cookie2)
		handler2.ServeHTTP(w, r)
		var resp struct {
			VPSTraffic []struct {
				SubscriptionID string `json:"subscription_id"`
				Source         string `json:"source"`
			} `json:"vps_traffic"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return resp.VPSTraffic
	}

	pf := getTraffic("provider_first")
	if len(pf) != 2 {
		t.Fatalf("provider_first expected 2 items (1 provider + 1 manual VPS, synced ali-1 deduped), got %+v", pf)
	}
	po := getTraffic("prometheus_only")
	if len(po) != 2 || po[0].Source != "prometheus" || po[1].Source != "prometheus" {
		t.Fatalf("prometheus_only expected 2 prometheus items, got %+v", po)
	}
	prOnly := getTraffic("provider_only")
	if len(prOnly) != 1 || prOnly[0].Source != "provider" || prOnly[0].SubscriptionID != "cloud:ali-1" {
		t.Fatalf("provider_only expected 1 provider item (cloud:ali-1), got %+v", prOnly)
	}
}

func TestVPSPanelIntegrationAndCleanup(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 1. Both virtfusion & virtualizor appear in /api/v1/sources/providers under vps_panel
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sources/providers", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `"provider":"virtfusion"`) || !strings.Contains(w.Body.String(), `"provider":"virtualizor"`) || !strings.Contains(w.Body.String(), `"category":"vps_panel"`) {
		t.Fatalf("missing vps_panel providers: %s", w.Body.String())
	}

	// 2. Mock VirtFusion panel & create source
	panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/server":
			_, _ = w.Write([]byte(`{"data":[{"id":77,"name":"panel-box","hostname":"us-panel-01"}]}`))
		case "/api/server/77":
			if r.URL.Query().Get("state") != "true" {
				t.Errorf("expected ?state=true on /api/server/77, got %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"data":{"id":77,"name":"panel-box","hostname":"us-panel-01","network":{"primary":{"limit":"2000 GB"}},"state":{"network":{"primary":{"traffic":{"total":1800000000000}}}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer panelSrv.Close()

	createBody := fmt.Sprintf(`{"name":"VF Test","provider":"virtfusion","config":{"panel_url":"%s","sync_instances":true},"secrets":{"api_token":"vf-tok-1"}}`, panelSrv.URL)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(createBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create vf source failed: %d %s", w.Code, w.Body.String())
	}
	var created db.DataSource
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	// Add a manual VPS sharing the same hostname to verify host-based dedup under provider_first
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: admin.ID, Name: "Dup Host VPS", Category: "vps", Vendor: "manual",
		Currency: "USD", Amount: 5, BillingCycle: "monthly", Status: "active",
		LinkedEntity: "us-panel-01", TrafficQuotaGB: 2000, TrafficResetDay: 1,
	})

	// 3. Sync VirtFusion source
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/"+created.ID+"/sync", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("sync vf failed: %d %s", w.Code, w.Body.String())
	}

	// Verify panel traffic snapshot, vps_traffic & high_traffic_vps KPI (1800/2000 = 90% >= 85%)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var dash struct {
		KPIs struct {
			HighTrafficVPS int `json:"high_traffic_vps"`
		} `json:"kpis"`
		VPSTraffic        []map[string]any `json:"vps_traffic"`
		ElectricitySource string           `json:"electricity_source"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &dash)
	if dash.KPIs.HighTrafficVPS != 1 {
		t.Fatalf("expected high_traffic_vps=1, got %d", dash.KPIs.HighTrafficVPS)
	}
	if len(dash.VPSTraffic) != 1 || dash.ElectricitySource == "" {
		t.Fatalf("expected vps_traffic and electricity_source on dashboard overview, got %+v", dash)
	}

	// Verify /api/v1/infrastructure/overview exposes cloud_accounts
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `"cloud_accounts"`) {
		t.Fatalf("expected cloud_accounts on infrastructure overview: %s", w.Body.String())
	}

	// 4. Verify filtering across provider_first / provider_only / prometheus_only
	fetchTraffic := func(mode string) []map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/api/v1/settings/traffic-source", bytes.NewBufferString(fmt.Sprintf(`{"mode":"%s"}`, mode)))
		r.AddCookie(cookie)
		handler.ServeHTTP(w, r)
		w = httptest.NewRecorder()
		r = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
		r.AddCookie(cookie)
		handler.ServeHTTP(w, r)
		var out struct {
			VPSTraffic []map[string]any `json:"vps_traffic"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out.VPSTraffic
	}

	pf := fetchTraffic("provider_first")
	if len(pf) != 1 || pf[0]["provider"] != "virtfusion" || pf[0]["traffic_mode"] == "virtfusion" || pf[0]["source"] != "provider" {
		t.Fatalf("provider_first expected 1 deduped virtfusion item with separate provider/traffic_mode, got %+v", pf)
	}
	po := fetchTraffic("provider_only")
	if len(po) != 1 || po[0]["provider"] != "virtfusion" {
		t.Fatalf("provider_only expected 1 virtfusion item, got %+v", po)
	}
	prom := fetchTraffic("prometheus_only")
	if len(prom) != 2 {
		t.Fatalf("prometheus_only expected 2 subscription items, got %+v", prom)
	}

	// 5. Deleting source cleans up panel_traffic_snapshots
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/sources/"+created.ID, nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete vf source failed: %d %s", w.Code, w.Body.String())
	}
	remaining, _ := srv.Store.ListPanelTrafficSnapshots(ctx, admin.ID)
	if len(remaining) != 0 {
		t.Fatalf("expected panel_traffic_snapshots cleaned up on delete, got %+v", remaining)
	}
}

func TestPreReleaseHardeningBackupValidationAndPruning(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 1. Source URL validation rejects file://
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(`{"name":"Bad AI","provider":"custom_ai","config":{"endpoint_url":"file:///etc/passwd"},"secrets":{"api_key":"k"}}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for file:// custom_ai endpoint_url, got %d %s", w.Code, w.Body.String())
	}

	// 2. Webhook channel rejects file:// URL at save time
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/notifications/channels", bytes.NewBufferString(`{"name":"BadWH","type":"webhook","config":{"url":"file:///etc/passwd"}}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for file:// webhook url, got %d %s", w.Code, w.Body.String())
	}

	// 3. Alert rules reject unknown rule_type and non-object threshold_json
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/alerts/rules", bytes.NewBufferString(`{"rules":[{"rule_type":"bogus_rule","enabled":true,"threshold_json":"{}"}]}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown rule_type, got %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/alerts/rules", bytes.NewBufferString(`{"rules":[{"rule_type":"ai_low_balance","enabled":true,"threshold_json":"not-json"}]}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid threshold_json, got %d %s", w.Code, w.Body.String())
	}

	// 4. SyncDataSource clears stale panel_traffic_snapshots when panel returns 0 servers
	empty := false
	vfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if empty {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		if r.URL.Path == "/api/server" {
			_, _ = w.Write([]byte(`{"data":[{"id":1,"name":"temp-box"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"id":1,"name":"temp-box","network":{"primary":{"limit":"100 GB"}},"state":{"network":{"primary":{"traffic":{"total":10000000000}}}}}}`))
	}))
	defer vfSrv.Close()

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(fmt.Sprintf(`{"name":"VF Clear","provider":"virtfusion","config":{"panel_url":"%s"},"secrets":{"api_token":"tok-clear"}}`, vfSrv.URL)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	var vfSrc db.DataSource
	_ = json.Unmarshal(w.Body.Bytes(), &vfSrc)
	if _, err := srv.SyncDataSource(ctx, admin.ID, vfSrc.ID); err != nil {
		t.Fatalf("first vf sync: %v", err)
	}
	if snaps, _ := srv.Store.ListPanelTrafficSnapshots(ctx, admin.ID); len(snaps) != 1 {
		t.Fatalf("expected 1 panel snapshot, got %d", len(snaps))
	}
	empty = true
	if _, err := srv.SyncDataSource(ctx, admin.ID, vfSrc.ID); err != nil {
		t.Fatalf("second empty vf sync: %v", err)
	}
	if snaps, _ := srv.Store.ListPanelTrafficSnapshots(ctx, admin.ID); len(snaps) != 0 {
		t.Fatalf("expected stale panel snapshot cleared when panel returned 0 servers, got %+v", snaps)
	}

	// 5. Backup export includes decoupled non-secret settings and leaks zero secrets
	_ = srv.Store.SetUserSetting(ctx, admin.ID, "prometheus_secrets", "enc:v1:PROM_SECRET_999", true)
	_ = srv.Store.SetUserSetting(ctx, admin.ID, "llm_api_key", "enc:v1:LLM_SECRET_888", true)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/backup/export", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	body := w.Body.String()
	for _, key := range []string{`"power_source_config"`, `"traffic_source_config"`, `"prometheus_config"`, `"electricity_tariff"`, `"llm_config"`, `"redtea_unit_price_cny"`} {
		if !strings.Contains(body, key) {
			t.Fatalf("backup export missing %s", key)
		}
	}
	for _, sec := range []string{"PROM_SECRET_999", "LLM_SECRET_888", "tok-clear"} {
		if strings.Contains(body, sec) {
			t.Fatalf("backup export leaked secret %s", sec)
		}
	}

	// 6. Retention pruning removes old non-latest snapshots & old alert logs while keeping latest snapshot
	oldTime := time.Now().UTC().AddDate(0, 0, -120).Format(time.RFC3339)
	newTime := time.Now().UTC().Format(time.RFC3339)
	cutoff := time.Now().UTC().AddDate(0, 0, -90).Format(time.RFC3339)
	_ = srv.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{UserID: admin.ID, SourceID: "p1", Provider: "aws", AccountName: "A", Currency: "USD", SyncedAt: oldTime})
	_ = srv.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{UserID: admin.ID, SourceID: "p2", Provider: "aws", AccountName: "B", Currency: "USD", SyncedAt: oldTime})
	_ = srv.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{UserID: admin.ID, SourceID: "p2", Provider: "aws", AccountName: "B", Currency: "USD", SyncedAt: newTime})
	_ = srv.Store.InsertAlertLog(ctx, &db.AlertLog{UserID: admin.ID, RuleType: "expiry_reminder", EntityKey: "old", DedupDate: "2026-01-01", Severity: "info", Title: "old", Message: "m", Status: "sent", CreatedAt: oldTime})
	_ = srv.Store.InsertAlertLog(ctx, &db.AlertLog{UserID: admin.ID, RuleType: "expiry_reminder", EntityKey: "new", DedupDate: "2026-12-26", Severity: "info", Title: "new", Message: "m", Status: "sent", CreatedAt: newTime})
	if err := srv.Store.PruneOldSnapshots(ctx, cutoff); err != nil {
		t.Fatalf("prune snapshots: %v", err)
	}
	if err := srv.Store.PruneOldAlertLogs(ctx, cutoff); err != nil {
		t.Fatalf("prune alert logs: %v", err)
	}
	if snaps, _ := srv.Store.ListLatestCloudSnapshots(ctx, admin.ID); len(snaps) != 2 {
		t.Fatalf("expected both latest snapshots retained (incl. p1), got %+v", snaps)
	}
	var p2Count int
	_ = srv.Store.QueryRow(ctx, `SELECT COUNT(*) FROM cloud_snapshots WHERE source_id = 'p2'`).Scan(&p2Count)
	if p2Count != 1 {
		t.Fatalf("expected old p2 snapshot pruned leaving 1 row, got %d", p2Count)
	}
	if logs, _ := srv.Store.ListAlertLogs(ctx, admin.ID, 10); len(logs) != 1 || logs[0].EntityKey != "new" {
		t.Fatalf("expected only new alert log retained, got %+v", logs)
	}
}

func TestMultiTenantIsolationAndUserManagement(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// 1. Setup primary admin (alice)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"alice","email":"alice@example.com","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup alice failed: %d %s", w.Code, w.Body.String())
	}
	aliceCookie := w.Result().Cookies()[0]
	alice, _ := srv.Store.GetUserByUsername(ctx, "alice")

	// 2. Admin guards: cannot disable, demote, or delete self (or last active admin)
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodPut, "/api/v1/users/" + alice.ID, `{"enabled":false}`},
		{http.MethodPut, "/api/v1/users/" + alice.ID, `{"role":"user"}`},
		{http.MethodDelete, "/api/v1/users/" + alice.ID, ``},
	} {
		w = httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		r.AddCookie(aliceCookie)
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s %s %s, got %d %s", tc.method, tc.path, tc.body, w.Code, w.Body.String())
		}
	}

	// 3. Create standard user (bob) + duplicate username/email checks (409)
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewBufferString(`{"username":"bob","email":"bob@example.com","password":"bobpassword1","role":"user","auth_provider":"local"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bob failed: %d %s", w.Code, w.Body.String())
	}
	var bobResp struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &bobResp)
	bobID := bobResp.User.ID

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewBufferString(`{"username":"BOB","password":"bobpassword1","role":"user","auth_provider":"local"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate username, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewBufferString(`{"username":"charlie","email":"BOB@example.com","password":"bobpassword1","role":"user","auth_provider":"local"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate email, got %d", w.Code)
	}

	// Login as bob
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"bob","password":"bobpassword1"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("bob login failed: %d %s", w.Code, w.Body.String())
	}
	bobCookie := w.Result().Cookies()[0]

	// Create API token for bob to test disable invalidation
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tokens", bytes.NewBufferString(`{"name":"bob-cli"}`))
	req.AddCookie(bobCookie)
	handler.ServeHTTP(w, req)
	var bobTok struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &bobTok)

	// 4. Non-admin bob gets 403 on admin-only routes
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/v1/users", ``},
		{http.MethodPost, "/api/v1/users", `{"username":"x","password":"password123"}`},
		{http.MethodGet, "/api/v1/settings/auth", ``},
		{http.MethodPut, "/api/v1/settings/auth", `{"sso":{"mode":"disabled"}}`},
		{http.MethodPost, "/api/v1/currency/sync", ``},
		{http.MethodPut, "/api/v1/currency/override", `{"currency":"CNY","manual_override":7.5}`},
	} {
		w = httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		r.AddCookie(bobCookie)
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for bob on %s %s, got %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// 5. Alice creates source, AI source, subscription, bill, notification channel, and settings
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(`{"name":"Alice DeepSeek","provider":"deepseek","secrets":{"api_key":"sk-alice-1234"}}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	var aliceSrc db.DataSource
	_ = json.Unmarshal(w.Body.Bytes(), &aliceSrc)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/subscriptions", bytes.NewBufferString(`{"name":"Alice Secret VPS","category":"vps","currency":"USD","amount":99,"billing_cycle":"monthly","status":"active"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	var aliceSub db.Subscription
	_ = json.Unmarshal(w.Body.Bytes(), &aliceSub)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(fmt.Sprintf(`{"subscription_id":"%s","title":"Alice Secret Bill","paid_amount":99,"currency":"USD"}`, aliceSub.ID)))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	var aliceBill db.Bill
	_ = json.Unmarshal(w.Body.Bytes(), &aliceBill)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/notifications/channels", bytes.NewBufferString(`{"name":"Alice TG","type":"telegram","config":{"chat_id":"111"},"secrets":{"bot_token":"tok-alice"}}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	var aliceCh db.NotificationChannel
	_ = json.Unmarshal(w.Body.Bytes(), &aliceCh)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"base_currency":"USD","monthly_budget":500}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)

	// 6. Verify bob sees ZERO of alice's data across all read endpoints + own settings are independent
	for _, path := range []string{
		"/api/v1/sources",
		"/api/v1/subscriptions",
		"/api/v1/bills",
		"/api/v1/notifications/channels",
		"/api/v1/backup/export",
		"/api/v1/dashboard/overview",
		"/api/v1/infrastructure/overview",
	} {
		w = httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(bobCookie)
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("bob GET %s failed: %d", path, w.Code)
		}
		if strings.Contains(w.Body.String(), "Alice") {
			t.Fatalf("TENANT LEAK: bob saw alice data on %s: %s", path, w.Body.String())
		}
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/settings/general", nil)
	req.AddCookie(bobCookie)
	handler.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `"base_currency":"CNY"`) || !strings.Contains(w.Body.String(), `"monthly_budget":0`) {
		t.Fatalf("expected bob isolated default settings CNY/0, got %s", w.Body.String())
	}

	// 7. IDOR checks: bob cannot read/modify/delete/sync/test/reuse alice's resources
	idorCases := []struct {
		method, path, body string
		wantStatus         int
	}{
		{http.MethodGet, "/api/v1/sources/" + aliceSrc.ID, "", http.StatusNotFound},
		{http.MethodPut, "/api/v1/sources/" + aliceSrc.ID, `{"name":"Pwned"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/v1/sources/" + aliceSrc.ID, "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/sources/" + aliceSrc.ID + "/sync", "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/sources/test", fmt.Sprintf(`{"id":"%s"}`, aliceSrc.ID), http.StatusNotFound},
		{http.MethodGet, "/api/v1/subscriptions/" + aliceSub.ID, "", http.StatusNotFound},
		{http.MethodPut, "/api/v1/subscriptions/" + aliceSub.ID, `{"name":"Pwned"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/v1/subscriptions/" + aliceSub.ID, "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/subscriptions/" + aliceSub.ID + "/renew", `{}`, http.StatusNotFound},
		{http.MethodPut, "/api/v1/bills/" + aliceBill.ID, `{"title":"Pwned"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/v1/bills/" + aliceBill.ID, "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"subscription_id":"%s","title":"CrossSub","paid_amount":10}`, aliceSub.ID), http.StatusBadRequest},
		{http.MethodPut, "/api/v1/notifications/channels/" + aliceCh.ID, `{"name":"Pwned"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/v1/notifications/channels/" + aliceCh.ID, "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/notifications/channels/" + aliceCh.ID + "/test", "", http.StatusNotFound},
		{http.MethodPut, "/api/v1/settings/llm", fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":"https://api.deepseek.com/v1","model":"deepseek-chat","source_id":"%s"}`, aliceSrc.ID), http.StatusBadRequest},
	}
	for _, tc := range idorCases {
		w = httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		r.AddCookie(bobCookie)
		handler.ServeHTTP(w, r)
		if w.Code != tc.wantStatus {
			t.Fatalf("IDOR %s %s expected %d, got %d %s", tc.method, tc.path, tc.wantStatus, w.Code, w.Body.String())
		}
	}

	// Same domain name allowed independently for bob and alice
	_ = srv.Store.UpsertDomainRecord(ctx, &db.DomainRecord{UserID: alice.ID, Domain: "shared.example.com", Registrar: "CF"})
	if err := srv.Store.UpsertDomainRecord(ctx, &db.DomainRecord{UserID: bobID, Domain: "shared.example.com", Registrar: "Spaceship"}); err != nil {
		t.Fatalf("expected same domain allowed across tenants, got: %v", err)
	}

	// 8. Disabling bob invalidates session & API token and blocks local login (403)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/users/"+bobID, bytes.NewBufferString(`{"enabled":false}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("disable bob failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.AddCookie(bobCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected disabled bob session 401, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+bobTok.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected disabled bob token 401, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"bob","password":"bobpassword1"}`)))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected disabled bob login 403, got %d", w.Code)
	}

	// 9. Deleting bob purges bob's tenant rows while keeping alice's intact
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{UserID: bobID, Name: "Bob VPS", Category: "vps", Currency: "USD", Amount: 5, BillingCycle: "monthly", Status: "active"})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/users/"+bobID, nil)
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete bob failed: %d %s", w.Code, w.Body.String())
	}
	if bobSubs, _ := srv.Store.ListSubscriptions(ctx, bobID); len(bobSubs) != 0 {
		t.Fatalf("expected bob subs purged on delete, got %+v", bobSubs)
	}
	if aliceSubs, _ := srv.Store.ListSubscriptions(ctx, alice.ID); len(aliceSubs) != 1 {
		t.Fatalf("expected alice subs untouched, got %+v", aliceSubs)
	}
}

func TestAuthAndUserSecurityRegressions(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup local admin (alice) — returns userView with has_password: true
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"alice","email":"alice@example.com","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"has_password":true`) {
		t.Fatalf("expected has_password:true on /auth/setup, got %s", w.Body.String())
	}
	aliceCookie := w.Result().Cookies()[0]

	// Login returns userView with has_password: true
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"alice","password":"password123"}`)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"has_password":true`) {
		t.Fatalf("expected 200 and has_password:true on /auth/login, got %d %s", w.Code, w.Body.String())
	}

	// /api/v1/metrics strictly requires Personal API Token (session cookie rejected with 401 + WWW-Authenticate)
	w = httptest.NewRecorder()
	reqM := httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	reqM.AddCookie(aliceCookie)
	handler.ServeHTTP(w, reqM)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), `realm="user-metrics"`) {
		t.Fatalf("expected 401 + user-metrics WWW-Authenticate for session cookie on /api/v1/metrics, got %d %q %s", w.Code, w.Header().Get("WWW-Authenticate"), w.Body.String())
	}

	// M8: cross-site Origin blocked on POST /api/v1/auth/login
	w = httptest.NewRecorder()
	crossLogin := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"alice","password":"password123"}`))
	crossLogin.Header.Set("Origin", "https://evil.example")
	handler.ServeHTTP(w, crossLogin)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 cross-site login CSRF block, got %d", w.Code)
	}

	// has_password: true on /api/v1/auth/status & /api/v1/auth/me for local admin
	for _, ep := range []string{"/api/v1/auth/status", "/api/v1/auth/me"} {
		w = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, ep, nil)
		req.AddCookie(aliceCookie)
		handler.ServeHTTP(w, req)
		if !strings.Contains(w.Body.String(), `"has_password":true`) {
			t.Fatalf("expected has_password:true on %s, got %s", ep, w.Body.String())
		}
	}

	// Reject creating non-local user with a password
	w = httptest.NewRecorder()
	reqBadSSO := httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewBufferString(`{"username":"badssouser","email":"badssouser@example.com","role":"user","auth_provider":"oidc","password":"password123"}`))
	reqBadSSO.AddCookie(aliceCookie)
	handler.ServeHTTP(w, reqBadSSO)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 creating oidc user with password, got %d %s", w.Code, w.Body.String())
	}

	// Create SSO-only user (ssobob)
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewBufferString(`{"username":"ssobob","email":"ssobob@example.com","role":"user","auth_provider":"oidc"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create ssobob failed: %d %s", w.Code, w.Body.String())
	}
	var bobResp struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &bobResp)
	bobID := bobResp.User.ID

	// Reject setting a valid password on an SSO user
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/users/"+bobID, bytes.NewBufferString(`{"password":"validpassword123"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 setting password on oidc user, got %d %s", w.Code, w.Body.String())
	}

	// H1: PUT /api/v1/users/{id} with valid email + invalid short password -> 400 and NO partial email mutation
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/users/"+bobID, bytes.NewBufferString(`{"email":"changed@example.com","password":"123"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on short password, got %d %s", w.Code, w.Body.String())
	}
	bobAfter, _ := srv.Store.GetUserByID(ctx, bobID)
	if bobAfter.Email != "ssobob@example.com" {
		t.Fatalf("partial write leaked email change: got %s", bobAfter.Email)
	}

	// Non-local account cannot log in via password (empty or non-empty)
	for _, pw := range []string{"", "password123"} {
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(fmt.Sprintf(`{"username":"ssobob","password":%q}`, pw))))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 password login for oidc user (pw=%q), got %d %s", pw, w.Code, w.Body.String())
		}
	}

	// Switch ssobob to local with password -> login works -> switch back to oidc clears password_hash & revokes sessions
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/users/"+bobID, bytes.NewBufferString(`{"auth_provider":"local","password":"localpassword123"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"has_password":true`) {
		t.Fatalf("expected 200 switching ssobob to local, got %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"ssobob","password":"localpassword123"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("expected local login for converted ssobob, got %d %s", w.Code, w.Body.String())
	}
	bobSessionCookie := w.Result().Cookies()[0]
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/users/"+bobID, bytes.NewBufferString(`{"auth_provider":"oidc"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"has_password":false`) {
		t.Fatalf("expected 200 switching ssobob back to oidc with has_password:false, got %d %s", w.Code, w.Body.String())
	}
	if bobRec, _ := srv.Store.GetUserByID(ctx, bobID); bobRec.PasswordHash != "" {
		t.Fatalf("expected password_hash cleared when switching local -> oidc")
	}
	// Old local session must be revoked
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.AddCookie(bobSessionCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked session after switching local -> oidc, got %d", w.Code)
	}
	// Password login with previous password must fail
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"ssobob","password":"localpassword123"}`)))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 password login after switching local -> oidc, got %d", w.Code)
	}

	// M5: switching SSO-only user to local without password -> 400
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/users/"+bobID, bytes.NewBufferString(`{"auth_provider":"local"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 switching SSO-only user to local without password, got %d %s", w.Code, w.Body.String())
	}

	// M6: SSO-only user calling PUT /api/v1/auth/password via API token -> 403
	bobTok, _, err := srv.Auth.CreateAPIToken(ctx, bobID, "cli", "")
	if err != nil {
		t.Fatalf("create bob token: %v", err)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/auth/password", bytes.NewBufferString(`{"new_password":"newpassword123"}`))
	req.Header.Set("Authorization", "Bearer "+bobTok)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 setting password on SSO-only user via API token, got %d %s", w.Code, w.Body.String())
	}

	// M9: non-admin modifying redtea_unit_price_cny -> 403
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"redtea_unit_price_cny":9.99}`))
	req.Header.Set("Authorization", "Bearer "+bobTok)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin changing redtea_unit_price_cny, got %d %s", w.Code, w.Body.String())
	}

	// M7: test endpoints must reject sending stored secrets to a different host
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(`{"name":"CustomAI","provider":"custom_ai","config":{"endpoint_url":"https://good.example/v1/balance"},"secrets":{"api_key":"sk-saved-1234"}}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	var src db.DataSource
	_ = json.Unmarshal(w.Body.Bytes(), &src)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/test", bytes.NewBufferString(fmt.Sprintf(`{"id":"%s","config":{"endpoint_url":"https://evil.example/steal"}}`, src.ID)))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 sending stored source secret to different host, got %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(`{"enabled":true,"provider":"openai","base_url":"https://api.openai.com/v1","model":"gpt-4o-mini","api_key":"sk-llm-saved"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/settings/llm/test", bytes.NewBufferString(`{"provider":"openai","base_url":"https://evil.example/v1","model":"gpt-4o-mini","api_key":"****aved"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 sending stored llm secret to different host, got %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/prometheus", bytes.NewBufferString(`{"enabled":true,"url":"https://prom.good.example","bearer_token":"prom-tok-saved"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/settings/prometheus/test", bytes.NewBufferString(`{"url":"https://evil.example","bearer_token":"****aved"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 sending stored prometheus secret to different host, got %d %s", w.Code, w.Body.String())
	}

	// M11: PUT /api/v1/subscriptions/{id} omitting external_ref preserves it
	alice, _ := srv.Store.GetUserByUsername(ctx, "alice")
	synced := &db.Subscription{
		UserID:       alice.ID,
		Name:         "CF Pro",
		Category:     "cloud_fixed",
		Currency:     "USD",
		Amount:       20,
		BillingCycle: "monthly",
		Status:       "active",
		ExternalRef:  "source:src1:zone1",
	}
	if err := srv.Store.CreateSubscription(ctx, synced); err != nil {
		t.Fatalf("create synced sub: %v", err)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/subscriptions/"+synced.ID, bytes.NewBufferString(`{"name":"CF Pro Renamed","category":"cloud_fixed","currency":"USD","amount":20,"billing_cycle":"monthly","status":"active"}`))
	req.AddCookie(aliceCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update synced sub failed: %d %s", w.Code, w.Body.String())
	}
	gotSub, _ := srv.Store.GetSubscription(ctx, alice.ID, synced.ID)
	if gotSub.ExternalRef != "source:src1:zone1" {
		t.Fatalf("expected external_ref preserved, got %q", gotSub.ExternalRef)
	}
}

func TestUserMetricsMultiTenantIsolation(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	adminCookie := w.Result().Cookies()[0]

	// Create second standard user bob
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewBufferString(`{"username":"bob","password":"password123","role":"user","auth_provider":"local","enabled":true}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bob failed: %d %s", w.Code, w.Body.String())
	}
	var bobCreated struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &bobCreated)
	bobID := bobCreated.User.ID
	if bobID == "" {
		t.Fatalf("empty bob user id in response: %s", w.Body.String())
	}

	// Login as bob
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"bob","password":"password123"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("bob login failed: %d %s", w.Code, w.Body.String())
	}
	bobCookie := w.Result().Cookies()[0]

	// Issue Personal API Tokens for both users
	issueToken := func(cookie *http.Cookie, name string) string {
		tw := httptest.NewRecorder()
		tr := httptest.NewRequest(http.MethodPost, "/api/v1/tokens", bytes.NewBufferString(fmt.Sprintf(`{"name":%q}`, name)))
		tr.AddCookie(cookie)
		handler.ServeHTTP(tw, tr)
		if tw.Code != http.StatusCreated {
			t.Fatalf("issue token %s failed: %d %s", name, tw.Code, tw.Body.String())
		}
		var resp struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(tw.Body.Bytes(), &resp)
		return resp.Token
	}
	adminTok := issueToken(adminCookie, "admin-prom")
	bobTok := issueToken(bobCookie, "bob-prom")

	// Seed distinct subscriptions and domains per user
	adminUser, _ := srv.Store.GetUserByUsername(ctx, "admin")
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: adminUser.ID, Name: "Admin-Box", Category: "vps", Vendor: "admin-vendor", Currency: "USD", Amount: 10, BillingCycle: "monthly", NextRenewalDate: "2027-02-01", Status: "active",
	})
	_ = srv.Store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID: adminUser.ID, Domain: "admin-only.example", Registrar: "Cloudflare", ExpiresAt: "2027-06-01T00:00:00Z",
	})
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: bobID, Name: "Bob-Box", Category: "vps", Vendor: "bob-vendor", Currency: "USD", Amount: 25, BillingCycle: "monthly", NextRenewalDate: "2027-02-05", Status: "active",
	})
	_ = srv.Store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID: bobID, Domain: "bob-only.example", Registrar: "Dynadot", ExpiresAt: "2027-07-01T00:00:00Z",
	})

	// Admin token sees only admin data
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+adminTok)
	handler.ServeHTTP(w, req)
	adminBody := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(adminBody, "Admin-Box") || !strings.Contains(adminBody, "admin-only.example") {
		t.Fatalf("admin metrics missing expected entries: %d", w.Code)
	}
	if strings.Contains(adminBody, "Bob-Box") || strings.Contains(adminBody, "bob-only.example") {
		t.Fatalf("bob data leaked into admin metrics")
	}

	// Bob token works via both Bearer and X-API-Key and sees only bob data
	for _, hdr := range []struct{ k, v string }{
		{"Authorization", "Bearer " + bobTok},
		{"X-API-Key", bobTok},
	} {
		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
		req.Header.Set(hdr.k, hdr.v)
		handler.ServeHTTP(w, req)
		bobBody := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(bobBody, "Bob-Box") || !strings.Contains(bobBody, "bob-only.example") {
			t.Fatalf("bob metrics (%s) missing expected entries: %d", hdr.k, w.Code)
		}
		if strings.Contains(bobBody, "Admin-Box") || strings.Contains(bobBody, "admin-only.example") {
			t.Fatalf("admin data leaked into bob metrics (%s)", hdr.k)
		}
	}

	// System /metrics reports 2 enabled users and leaks neither tenant's data
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	sysBody := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(sysBody, `redteabill_users_total{status="enabled"} 2`) {
		t.Fatalf("system /metrics unexpected status=%d or user count", w.Code)
	}
	for _, leak := range []string{"Admin-Box", "admin-only.example", "Bob-Box", "bob-only.example", "finops_"} {
		if strings.Contains(sysBody, leak) {
			t.Fatalf("system /metrics leaked %q", leak)
		}
	}

	// Disabling bob immediately blocks bob's token on /api/v1/metrics
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/users/"+bobID, bytes.NewBufferString(`{"enabled":false}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("disable bob failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+bobTok)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected disabled bob token 401 on /api/v1/metrics, got %d", w.Code)
	}
}

func TestMetricsSecurityHeadersTokensAndSameURLOrigin(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	adminCookie := w.Result().Cookies()[0]

	// Issue active token
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens", bytes.NewBufferString(`{"name":"metrics-test"}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("issue token failed: %d %s", w.Code, w.Body.String())
	}
	var tokResp struct {
		Token string `json:"token"`
		Meta  struct {
			ID string `json:"id"`
		} `json:"api_token"`
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &tokResp)
	tokID := tokResp.ID
	if tokID == "" {
		tokID = tokResp.Meta.ID
	}

	// Cache-Control: no-store on both /metrics and /api/v1/metrics
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected 200 and Cache-Control: no-store on /metrics, got %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected 200 and Cache-Control: no-store on /api/v1/metrics, got %d %q", w.Code, w.Header().Get("Cache-Control"))
	}

	// Revoked token -> 401 on /api/v1/metrics
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if tokID == "" {
		toks, _ := srv.Store.ListAPITokens(ctx, admin.ID)
		if len(toks) > 0 {
			tokID = toks[0].ID
		}
	}
	if revoked, err := srv.Store.RevokeAPIToken(ctx, admin.ID, tokID); err != nil || !revoked {
		t.Fatalf("revoke token failed: revoked=%v err=%v id=%q", revoked, err, tokID)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked token 401 on /api/v1/metrics, got %d", w.Code)
	}

	// Expired token -> 401 on /api/v1/metrics
	expiredRaw := "rtb_expired_metrics_token_12345"
	if err := srv.Store.CreateAPIToken(ctx, &db.APIToken{
		UserID:      admin.ID,
		Name:        "Expired",
		TokenPrefix: "rtb_expire",
		TokenHash:   auth.HashToken(expiredRaw),
		ExpiresAt:   time.Now().UTC().Add(-1 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("create expired token: %v", err)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+expiredRaw)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected expired token 401 on /api/v1/metrics, got %d", w.Code)
	}

	// Bearer mode on /metrics -> 401 missing header, 403 wrong token, 200 valid token
	if err := srv.Auth.SaveMetricsAuthConfig(ctx, "bearer", "metrics-secret-123"); err != nil {
		t.Fatalf("save metrics auth: %v", err)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusUnauthorized || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected /metrics 401 with no-store, got %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer wrong-secret")
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected /metrics 403 for wrong bearer token, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer metrics-secret-123")
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected /metrics 200 for valid bearer token, got %d", w.Code)
	}

	// sameURLOrigin default port normalization (:443 for https, :80 for http)
	cases := []struct {
		saved string
		cand  string
		want  bool
	}{
		{"https://api.example.com", "https://api.example.com:443/v1", true},
		{"https://api.example.com:443/a", "https://API.EXAMPLE.COM/b", true},
		{"http://api.example.com", "http://api.example.com:80/v1", true},
		{"http://api.example.com:80", "http://api.example.com/v2", true},
		{"http://[::1]:80", "http://[::1]/metrics", true},
		{"https://api.example.com", "https://api.example.com:8443/v1", false},
		{"http://api.example.com:443", "http://api.example.com:80", false},
		{"https://api.example.com", "http://api.example.com", false},
		{"https://api.example.com", "https://evil.example.com", false},
	}
	for _, tc := range cases {
		if got := sameURLOrigin(tc.saved, tc.cand); got != tc.want {
			t.Fatalf("sameURLOrigin(%q, %q) = %v, want %v", tc.saved, tc.cand, got, tc.want)
		}
	}
}

func TestPanelTrafficSubscriptionNameAndVendorSync(t *testing.T) {
	srv, handler := newTestServer(t)

	// Mock VirtFusion end-user panel without vendor_label configured
	vfPanel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/server":
			_, _ = w.Write([]byte(`{"data":[{"id":"b0833298-db52-44bd-a50c-02bdc0ab5188","name":"Dear Desire","hostname":null}]}`))
		case "/api/server/b0833298-db52-44bd-a50c-02bdc0ab5188":
			_, _ = w.Write([]byte(`{"data":{"id":"b0833298-db52-44bd-a50c-02bdc0ab5188","name":"Dear Desire","hostname":null,"network":{"primary":{"limit":"3000 GB"}},"currentMonthlyPeriod":{"start":"2026-12-10T00:00:00Z","end":"2027-01-09T23:59:59Z"},"state":{"network":{"primary":{"traffic":{"rx":45000000000,"tx":23000000000,"total":68000000000}}}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer vfPanel.Close()

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	adminCookie := w.Result().Cookies()[0]

	// Create VirtFusion data source named "Wawo" with NO vendor_label
	dsBody := fmt.Sprintf(`{"name":"Wawo","provider":"virtfusion","config":{"panel_url":%q,"sync_instances":true},"secrets":{"api_token":"tok-vf-123"}}`, vfPanel.URL)
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(dsBody))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create vf source failed: %d %s", w.Code, w.Body.String())
	}
	var dsCreated struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &dsCreated)

	// Trigger sync
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/"+dsCreated.ID+"/sync", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("sync vf source failed: %d %s", w.Code, w.Body.String())
	}

	// Verify synced subscription inherited Vendor="Wawo", LinkedEntity=UUID, TrafficResetDay=10
	ctx := context.Background()
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	subs, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	if len(subs) != 1 {
		t.Fatalf("expected 1 synced sub, got %d", len(subs))
	}
	sub := subs[0]
	if sub.Vendor != "Wawo" || sub.LinkedEntity != "b0833298-db52-44bd-a50c-02bdc0ab5188" || sub.TrafficResetDay != 10 {
		t.Fatalf("unexpected synced sub defaults: %+v", sub)
	}

	// Rename subscription and customize vendor
	updBody := `{"name":"HK-Simple-2G-47","category":"vps","vendor":"Wawo HK","currency":"CNY","amount":59,"billing_cycle":"annual","status":"active","linked_entity":"b0833298-db52-44bd-a50c-02bdc0ab5188","traffic_quota_gb":3000,"traffic_reset_day":10}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/subscriptions/"+sub.ID, bytes.NewBufferString(updBody))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("rename sub failed: %d %s", w.Code, w.Body.String())
	}

	// Verify infrastructure overview uses updated name & vendor with no duplicates
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("infra overview failed: %d %s", w.Code, w.Body.String())
	}
	var infraResp struct {
		VPSTraffic []vpsTrafficView `json:"vps_traffic"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &infraResp)
	if len(infraResp.VPSTraffic) != 1 {
		t.Fatalf("expected 1 vps_traffic entry (no duplicates), got %+v", infraResp.VPSTraffic)
	}
	if infraResp.VPSTraffic[0].Name != "HK-Simple-2G-47" || infraResp.VPSTraffic[0].Vendor != "Wawo HK" {
		t.Fatalf("expected updated name/vendor in infra overview, got %+v", infraResp.VPSTraffic[0])
	}

	// Verify dashboard overview reflects updated name & vendor
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"HK-Simple-2G-47"`) || !strings.Contains(w.Body.String(), `"Wawo HK"`) {
		t.Fatalf("dashboard overview missing updated panel name/vendor: %d", w.Code)
	}

	// Verify /api/v1/metrics strictly rejects session cookie and accepts Personal API Token (X-API-Key)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), `realm="user-metrics"`) {
		t.Fatalf("expected 401 for session cookie on /api/v1/metrics, got %d %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}
	adminUser, _ := srv.Store.GetUserByUsername(ctx, "admin")
	adminTok, _, err := srv.Auth.CreateAPIToken(ctx, adminUser.ID, "vf-scrape", "")
	if err != nil {
		t.Fatalf("create admin token: %v", err)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("X-API-Key", adminTok)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `node="HK-Simple-2G-47"`) {
		t.Fatalf("/api/v1/metrics missing updated node label: %d", w.Code)
	}
}

func TestTencentLighthousePerInstanceTrafficAndCyclePreservation(t *testing.T) {
	srv, handler := newTestServer(t)

	txSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("X-TC-Action") {
		case "DescribeAccountBalance":
			_, _ = w.Write([]byte(`{"Response":{"RealBalance":20000}}`))
		case "DescribeBillSummaryByProduct":
			_, _ = w.Write([]byte(`{"Response":{"SummaryOverview":[]}}`))
		case "DescribeRenewInstances":
			_, _ = w.Write([]byte(`{"Response":{"InstanceList":[{"InstanceId":"lhins-sh1","InstanceName":"sh-lh-raw","ExpireTime":"2027-06-01 00:00:00","RenewFlag":"NOTIFY_AND_AUTO_RENEW","Fee":99}]}}`))
		case "DescribeInstancesTrafficPackages":
			_, _ = w.Write([]byte(`{"Response":{"InstanceTrafficPackageSet":[{"InstanceId":"lhins-sh1","TrafficPackageSet":[{"TrafficPackageTotal":214748364800,"TrafficPackageRemaining":107374182400,"TrafficUsed":107374182400,"StartTime":"2026-12-01 00:00:00","EndTime":"2026-12-31 23:59:59"}]}]}}`))
		}
	}))
	defer txSrv.Close()

	// Replace registered tencent collector with mock endpoints
	srv.Registry.Register(&tencent.Collector{
		Client:             txSrv.Client(),
		BillingEndpoint:    txSrv.URL,
		LighthouseEndpoint: txSrv.URL,
		DomainEndpoint:     txSrv.URL,
	})

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	adminCookie := w.Result().Cookies()[0]

	// Create Tencent source with Lighthouse enabled
	dsBody := `{"name":"TX Main","provider":"tencent","config":{"enable_lighthouse":true,"lighthouse_regions":"ap-shanghai","sync_instances":true,"sync_domains":false,"include_credits":false},"secrets":{"secret_id":"sid","secret_key":"skey"}}`
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(dsBody))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create tencent source failed: %d %s", w.Code, w.Body.String())
	}
	var dsCreated struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &dsCreated)

	// First sync
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/"+dsCreated.ID+"/sync", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("first tencent sync failed: %d %s", w.Code, w.Body.String())
	}

	// Verify exactly 1 per-instance traffic entry (no duplicate cloud: shared pack)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	var infraResp struct {
		VPSTraffic []vpsTrafficView `json:"vps_traffic"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &infraResp)
	if len(infraResp.VPSTraffic) != 1 || strings.HasPrefix(infraResp.VPSTraffic[0].SubscriptionID, "cloud:") {
		t.Fatalf("expected 1 per-instance lighthouse card (no cloud: dup), got %+v", infraResp.VPSTraffic)
	}

	// Rename subscription & switch billing_cycle to annual
	ctx := context.Background()
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	subs, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	if len(subs) != 1 {
		t.Fatalf("expected 1 synced sub, got %d", len(subs))
	}
	sub := subs[0]
	updBody := `{"name":"上海轻量主力","category":"cloud_fixed","vendor":"tencent","currency":"CNY","amount":99,"billing_cycle":"annual","status":"active","linked_entity":"lhins-sh1"}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/subscriptions/"+sub.ID, bytes.NewBufferString(updBody))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update tencent sub failed: %d %s", w.Code, w.Body.String())
	}

	// Second sync must NOT revert billing_cycle to monthly, and infra overview shows renamed title
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/"+dsCreated.ID+"/sync", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("second tencent sync failed: %d %s", w.Code, w.Body.String())
	}
	gotSub, _ := srv.Store.GetSubscription(ctx, admin.ID, sub.ID)
	if gotSub.BillingCycle != "annual" || gotSub.Name != "上海轻量主力" {
		t.Fatalf("expected annual cycle & renamed title preserved, got %+v", gotSub)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	_ = json.Unmarshal(w.Body.Bytes(), &infraResp)
	if len(infraResp.VPSTraffic) != 1 || infraResp.VPSTraffic[0].Name != "上海轻量主力" {
		t.Fatalf("expected renamed lighthouse traffic card, got %+v", infraResp.VPSTraffic)
	}

	// Unmatched CVM from the same Tencent source (no panel row) MUST NOT be suppressed,
	// and a numeric panel ServerID ("1") MUST NOT suppress an unrelated Prometheus VPS with LinkedEntity="1".
	cvmSub := &db.Subscription{
		UserID: admin.ID, Name: "TX-CVM-Prom", Category: "vps", Vendor: "tencent",
		Currency: "CNY", Amount: 100, BillingCycle: "monthly", Status: "active",
		TrafficQuotaGB: 500, LinkedEntity: "ins-cvm-1", ExternalRef: "source:" + dsCreated.ID + ":inst:cvm-1",
	}
	_ = srv.Store.CreateSubscription(ctx, cvmSub)
	_ = srv.Store.ReplacePanelTrafficSnapshots(ctx, admin.ID, "vf-num", []db.PanelTrafficSnapshot{
		{UserID: admin.ID, SourceID: "vf-num", Provider: "virtfusion", AccountName: "VFNum", ServerID: "1", ServerName: "vf-node-one", Hostname: "vf-one.example", UsedGB: 10, QuotaGB: 100, PercentUsed: 10},
	})
	promNumSub := &db.Subscription{
		UserID: admin.ID, Name: "Prom-Node-One", Category: "vps", Vendor: "OtherHost",
		Currency: "USD", Amount: 5, BillingCycle: "monthly", Status: "active",
		TrafficQuotaGB: 200, LinkedEntity: "1",
	}
	_ = srv.Store.CreateSubscription(ctx, promNumSub)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("infra overview with CVM & numeric ServerID failed: %d", w.Code)
	}
	_ = json.Unmarshal(w.Body.Bytes(), &infraResp)
	seenNames := map[string]bool{}
	for _, item := range infraResp.VPSTraffic {
		seenNames[item.Name] = true
	}
	for _, want := range []string{"上海轻量主力", "TX-CVM-Prom", "vf-node-one", "Prom-Node-One"} {
		if !seenNames[want] {
			t.Fatalf("expected %q in vps_traffic (got %+v)", want, infraResp.VPSTraffic)
		}
	}
}

func TestScopedSyncAllAndPanelTrafficUnification(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	adminCookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if admin == nil {
		t.Fatalf("admin user missing after setup")
	}

	// Virtualizor source configured with traffic_mode="both", but snapshot has empty TrafficMode & Period dates
	vzDS := &db.DataSource{
		UserID:              admin.ID,
		Name:                "Nimbus VZ",
		Provider:            "virtualizor",
		Category:            "vps_panel",
		Enabled:             true,
		SyncIntervalMinutes: 60,
		ConfigJSON:          `{"panel_url":"http://127.0.0.1:1","traffic_mode":"both"}`,
		SecretsEnc:          "{}",
	}
	if err := srv.Store.CreateDataSource(ctx, vzDS); err != nil {
		t.Fatalf("create vz source: %v", err)
	}
	if err := srv.Store.ReplacePanelTrafficSnapshots(ctx, admin.ID, vzDS.ID, []db.PanelTrafficSnapshot{
		{
			UserID: admin.ID, SourceID: vzDS.ID, Provider: "virtualizor", AccountName: "Nimbus VZ",
			ServerID: "50", ServerName: "TWG1", Hostname: "twg1.example",
			UsedGB: 47.7, QuotaGB: 1000, PercentUsed: 4.77,
			// Intentionally leave TrafficMode, PeriodStart, PeriodEnd empty
		},
	}); err != nil {
		t.Fatalf("seed vz snapshot: %v", err)
	}

	// Verify /api/v1/infrastructure/overview fills traffic_mode from DataSource config and derives full cycle window
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("infra overview failed: %d %s", w.Code, w.Body.String())
	}
	var infra struct {
		VPSTraffic []struct {
			Name        string `json:"name"`
			TrafficMode string `json:"traffic_mode"`
			PeriodStart string `json:"period_start"`
			PeriodEnd   string `json:"period_end"`
			ResetDay    int    `json:"reset_day"`
		} `json:"vps_traffic"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &infra)
	if len(infra.VPSTraffic) != 1 {
		t.Fatalf("expected 1 vps traffic item, got %+v", infra.VPSTraffic)
	}
	got := infra.VPSTraffic[0]
	if got.TrafficMode != "both" || got.PeriodStart == "" || got.PeriodEnd == "" || got.ResetDay != 1 {
		t.Fatalf("expected unified traffic_mode=both and cycle period, got %+v", got)
	}

	// Verify invalid scope -> 400
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/sync-all?scope=bogus", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid scope, got %d %s", w.Code, w.Body.String())
	}

	// Verify scoped sync for "cloud" skips the vps_panel source (0 targets)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/sync-all?scope=cloud", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("cloud sync-all failed: %d %s", w.Code, w.Body.String())
	}
	var cloudRes struct {
		Scope    string         `json:"scope"`
		OkCount  int            `json:"ok_count"`
		ErrCount int            `json:"err_count"`
		Results  map[string]any `json:"results"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &cloudRes)
	if cloudRes.Scope != "cloud" || cloudRes.OkCount != 0 || cloudRes.ErrCount != 0 || len(cloudRes.Results) != 0 {
		t.Fatalf("expected cloud scope to skip vps_panel source, got %+v", cloudRes)
	}

	// Verify scoped sync for "ai" skips the vps_panel source (0 targets)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/sync-all?scope=ai", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("ai sync-all failed: %d %s", w.Code, w.Body.String())
	}
	var aiRes struct {
		Scope   string         `json:"scope"`
		Results map[string]any `json:"results"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &aiRes)
	if aiRes.Scope != "ai" || len(aiRes.Results) != 0 {
		t.Fatalf("expected ai scope to skip vps_panel source, got %+v", aiRes)
	}

	// Verify scoped sync for "vps" DOES include the vps_panel source
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/sync-all?scope=vps", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("vps sync-all failed: %d %s", w.Code, w.Body.String())
	}
	var vpsRes struct {
		Scope    string         `json:"scope"`
		ErrCount int            `json:"err_count"`
		Results  map[string]any `json:"results"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &vpsRes)
	if vpsRes.Scope != "vps" || vpsRes.ErrCount != 1 || vpsRes.Results["Nimbus VZ"] == nil {
		t.Fatalf("expected vps scope to target Nimbus VZ, got %+v", vpsRes)
	}

	// Verify scoped sync for "domains" succeeds and returns rdap_checked field
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/sync-all?scope=domains", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("domains sync-all failed: %d %s", w.Code, w.Body.String())
	}
	var domRes struct {
		Scope       string   `json:"scope"`
		RDAPChecked int      `json:"rdap_checked"`
		Warnings    []string `json:"warnings"`
		Results     map[string]any `json:"results"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &domRes)
	if domRes.Scope != "domains" || len(domRes.Results) != 0 || domRes.Warnings == nil {
		t.Fatalf("unexpected domains sync response: %+v", domRes)
	}
}

func TestBillFXSmallUnitVND(t *testing.T) {
	_, handler := newTestServer(t)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// VND bill converted to CNY (default base currency: 1 USD = 7.25 CNY, 25400 VND)
	billCNY := `{"title":"vHost VN","category":"vps","currency":"VND","paid_date":"2026-12-27","list_amount":599000,"discount_amount":0,"paid_amount":599000}`
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(billCNY))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create VND->CNY bill failed: %d %s", w.Code, w.Body.String())
	}
	var gotCNY db.Bill
	_ = json.Unmarshal(w.Body.Bytes(), &gotCNY)
	wantCNYRate := 7.25 / 25400.0
	wantCNYAmt := math.Round((599000.0*wantCNYRate)*100) / 100
	if gotCNY.FXRate <= 0 || math.Abs(gotCNY.FXRate-wantCNYRate) > 1e-7 {
		t.Fatalf("VND->CNY fx_rate = %.10f, want ~%.10f", gotCNY.FXRate, wantCNYRate)
	}
	if math.Abs(gotCNY.BaseAmount-wantCNYAmt) > 0.01 {
		t.Fatalf("VND->CNY base_amount = %.2f, want %.2f", gotCNY.BaseAmount, wantCNYAmt)
	}

	// Switch accounting & display currency to USD and verify tiny VND->USD rate does not round to 0
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"display_currency":"USD","accounting_currency":"USD"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("switch accounting/display currency to USD failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(billCNY))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create VND->USD bill failed: %d %s", w.Code, w.Body.String())
	}
	var gotUSD db.Bill
	_ = json.Unmarshal(w.Body.Bytes(), &gotUSD)
	wantUSDRate := 1.0 / 25400.0
	wantUSDAmt := math.Round((599000.0*wantUSDRate)*100) / 100
	if gotUSD.FXRate <= 0 || math.Abs(gotUSD.FXRate-wantUSDRate) > 1e-7 {
		t.Fatalf("VND->USD fx_rate = %.10f, want ~%.10f", gotUSD.FXRate, wantUSDRate)
	}
	if math.Abs(gotUSD.BaseAmount-wantUSDAmt) > 0.01 {
		t.Fatalf("VND->USD base_amount = %.2f, want %.2f", gotUSD.BaseAmount, wantUSDAmt)
	}
}

func TestDomainSyncToSubscriptionsAndDedup(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/domains":
			_, _ = w.Write([]byte(`{"total":2,"items":[
				{"name":"xchen.im","expirationDate":"2027-04-08T00:00:00Z","autoRenew":true,"lifecycleStatus":"registered"},
				{"name":"homo.land","expirationDate":"2027-06-12T00:00:00Z","autoRenew":true,"lifecycleStatus":"registered"}
			]}`))
		case "/dns.json":
			_, _ = w.Write([]byte(`{"services":[[["land","ltd"],["http://` + r.Host + `"]]]}`))
		case "/domain/homo.land":
			_, _ = w.Write([]byte(`{"ldhName":"homo.land","events":[{"eventAction":"expiration","eventDate":"2028-06-12T00:00:00Z"}],"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["fn",{},"text","Spaceship, Inc."]]]}]}`))
		case "/domain/rano.ltd":
			_, _ = w.Write([]byte(`{"ldhName":"rano.ltd","events":[{"eventAction":"expiration","eventDate":"2035-12-01T00:00:00Z"}],"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["fn",{},"text","DNSPod, Inc."]]]}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()

	srv.Registry.Register(&registrar.Spaceship{Client: mockSrv.Client(), BaseURL: mockSrv.URL})
	rd := registrar.NewRDAP()
	rd.Client = mockSrv.Client()
	rd.BootstrapURL = mockSrv.URL + "/dns.json"
	srv.Registry.Register(rd)

	// Create & sync Spaceship source
	spEnc, _ := srv.Cipher.EncryptMap(map[string]string{"api_key": "k", "api_secret": "s"})
	spDS := &db.DataSource{
		UserID: admin.ID, Name: "Spaceship", Provider: "spaceship", Category: "registrar",
		Enabled: true, SyncIntervalMinutes: 60, ConfigJSON: `{"sync_subscriptions":true}`, SecretsEnc: spEnc,
	}
	if err := srv.Store.CreateDataSource(ctx, spDS); err != nil {
		t.Fatalf("create spaceship source: %v", err)
	}
	if _, err := srv.SyncDataSource(ctx, admin.ID, spDS.ID); err != nil {
		t.Fatalf("sync spaceship: %v", err)
	}

	doms, _ := srv.Store.ListDomainRecords(ctx, admin.ID)
	if len(doms) != 2 {
		t.Fatalf("expected 2 domain_records, got %+v", doms)
	}
	subs, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	if len(subs) != 2 {
		t.Fatalf("expected 2 synced domain subscriptions, got %+v", subs)
	}
	var homoSub db.Subscription
	for _, s := range subs {
		if s.Category != "domain" || s.BillingCycle != "annual" || s.Vendor != "spaceship" || s.Currency != "USD" || !s.AutoRenew {
			t.Fatalf("unexpected synced domain sub: %+v", s)
		}
		if !strings.HasPrefix(s.ExternalRef, "domain:") {
			t.Fatalf("expected canonical domain: external_ref, got %q", s.ExternalRef)
		}
		if s.LinkedEntity == "homo.land" {
			homoSub = s
		}
	}

	// User edits homo.land subscription
	homoSub.Name = "Main Domain"
	homoSub.Amount = 10.18
	homoSub.Notes = "keep"
	if err := srv.Store.UpdateSubscription(ctx, &homoSub); err != nil {
		t.Fatalf("update homo.land sub: %v", err)
	}

	// Create & sync RDAP source containing homo.land (overlap) and rano.ltd (new DNSPod)
	rdapDS := &db.DataSource{
		UserID: admin.ID, Name: "RDAP", Provider: "rdap", Category: "rdap",
		Enabled: true, SyncIntervalMinutes: 60, ConfigJSON: `{"domains":"homo.land,rano.ltd","sync_subscriptions":true}`,
	}
	if err := srv.Store.CreateDataSource(ctx, rdapDS); err != nil {
		t.Fatalf("create rdap source: %v", err)
	}
	if _, err := srv.SyncDataSource(ctx, admin.ID, rdapDS.ID); err != nil {
		t.Fatalf("sync rdap: %v", err)
	}

	// Verify dedup, preserved user edits, preserved registrar metadata, and DNSPod CNY default
	subsAfter, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	if len(subsAfter) != 3 {
		t.Fatalf("expected 3 domain subs (no duplicate for homo.land), got %+v", subsAfter)
	}
	var gotHomo, gotRano *db.Subscription
	for i := range subsAfter {
		switch subsAfter[i].LinkedEntity {
		case "homo.land":
			gotHomo = &subsAfter[i]
		case "rano.ltd":
			gotRano = &subsAfter[i]
		}
	}
	if gotHomo == nil || gotHomo.Name != "Main Domain" || math.Abs(gotHomo.Amount-10.18) > 1e-6 || gotHomo.Notes != "keep" || !gotHomo.AutoRenew || gotHomo.NextRenewalDate != "2028-06-12" {
		t.Fatalf("RDAP clobbered or failed to refresh homo.land: %+v", gotHomo)
	}
	if gotRano == nil || gotRano.Currency != "CNY" || gotRano.BillingCycle != "annual" || gotRano.Vendor != "tencent" {
		t.Fatalf("unexpected rano.ltd sub: %+v", gotRano)
	}
	domsAfter, _ := srv.Store.ListDomainRecords(ctx, admin.ID)
	for _, d := range domsAfter {
		if d.Domain == "homo.land" && (d.Registrar != "spaceship" || d.SourceType != "spaceship" || !d.AutoRenew) {
			t.Fatalf("RDAP clobbered homo.land domain_record metadata: %+v", d)
		}
	}

	// Verify scope=domains includes AWS source with sync_domains=true
	awsEnc, _ := srv.Cipher.EncryptMap(map[string]string{"access_key_id": "ak", "secret_access_key": "sk"})
	awsDS := &db.DataSource{
		UserID: admin.ID, Name: "AWS Test", Provider: "aws", Category: "cloud",
		Enabled: true, SyncIntervalMinutes: 60, ConfigJSON: `{"sync_domains":true}`, SecretsEnc: awsEnc,
	}
	_ = srv.Store.CreateDataSource(ctx, awsDS)
	// Point AWS endpoints at mockSrv so sync fails fast instead of hitting public internet
	srv.Registry.Register(&aws.Collector{Client: mockSrv.Client(), CWEndpoint: mockSrv.URL + "/cw", CEEndpoint: mockSrv.URL + "/ce", R53DomainsEndpoint: mockSrv.URL + "/r53"})
	// Disable Spaceship & RDAP temporarily so only AWS is verified in scope=domains
	spDS.Enabled = false
	rdapDS.Enabled = false
	_ = srv.Store.UpdateDataSource(ctx, spDS)
	_ = srv.Store.UpdateDataSource(ctx, rdapDS)

	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sources/sync-all?scope=domains", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("domains sync-all failed: %d %s", w.Code, w.Body.String())
	}
	var syncRes struct {
		Results map[string]any `json:"results"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &syncRes)
	if syncRes.Results["AWS Test"] == nil {
		t.Fatalf("expected scope=domains to include AWS Test with sync_domains=true, got %+v", syncRes.Results)
	}
}

func TestCloudMTDSyncedSubNoDoubleCount(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"servers":[{"id":99,"name":"app-1","created":"2026-01-12T10:00:00+00:00","datacenter":{"location":{"name":"fsn1"}},"server_type":{"name":"cpx21","prices":[{"location":"fsn1","price_monthly":{"gross":"10.00"}}]}} ]}`))
	}))
	defer mockSrv.Close()

	srv.Registry.Register(&cloud_extras.Hetzner{Client: mockSrv.Client(), BaseURL: mockSrv.URL})
	hzEnc, _ := srv.Cipher.EncryptMap(map[string]string{"api_token": "tok"})
	hzDS := &db.DataSource{
		UserID: admin.ID, Name: "Hetzner Prod", Provider: "hetzner", Category: "cloud",
		Enabled: true, SyncIntervalMinutes: 60, ConfigJSON: `{"sync_instances":true}`, SecretsEnc: hzEnc,
	}
	if err := srv.Store.CreateDataSource(ctx, hzDS); err != nil {
		t.Fatalf("create hetzner source: %v", err)
	}
	if _, err := srv.SyncDataSource(ctx, admin.ID, hzDS.ID); err != nil {
		t.Fatalf("sync hetzner: %v", err)
	}

	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard overview failed: %d %s", w.Code, w.Body.String())
	}
	var ov struct {
		KPIs struct {
			FixedMonthly float64 `json:"fixed_monthly"`
			CloudMTD     float64 `json:"cloud_mtd"`
			TotalMonthly float64 `json:"total_monthly"`
		} `json:"kpis"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &ov)
	want := math.Round(srv.FX.Convert(10.0, "EUR", "CNY")*100) / 100
	if math.Abs(ov.KPIs.FixedMonthly-want) > 0.05 {
		t.Fatalf("expected fixed_monthly=%.2f, got %+v", want, ov.KPIs)
	}
	if math.Abs(ov.KPIs.CloudMTD) > 0.05 || math.Abs(ov.KPIs.TotalMonthly-ov.KPIs.FixedMonthly) > 0.05 {
		t.Fatalf("double-counted Hetzner server in cloud_mtd/total_monthly: %+v", ov.KPIs)
	}
}

func TestSavSyncToDomainAndSubscription(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("APIKEY") != "sav-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"auth_success":false,"request_success":false,"error_message":"Invalid API key or request IP is not allow-listed"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/domains_api_v1/get_active_domains_in_account":
			_, _ = w.Write([]byte(`{"auth_success":true,"request_success":true,"response":{"domain_count":1,"domains":[{"domain_id":"1","domain_name":"sav-demo.com","tld":"com","internal_status":"in_account","auto_renew_enabled":"1","date_expiration":"1823558400"}]}}`))
		case "/domains_api_v1/get_domain_pricing":
			_, _ = w.Write([]byte(`{"auth_success":true,"request_success":true,"response":{"com":{"renewal_retail_amount_usd":"12.00"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()

	srv.Registry.Register(&registrar.Sav{Client: mockSrv.Client(), BaseURL: mockSrv.URL})
	savEnc, _ := srv.Cipher.EncryptMap(map[string]string{"api_key": "sav-key"})
	savDS := &db.DataSource{
		UserID: admin.ID, Name: "Sav", Provider: "sav", Category: "registrar",
		Enabled: true, SyncIntervalMinutes: 60, ConfigJSON: `{"sync_subscriptions":true}`, SecretsEnc: savEnc,
	}
	if err := srv.Store.CreateDataSource(ctx, savDS); err != nil {
		t.Fatalf("create sav source: %v", err)
	}
	if _, err := srv.SyncDataSource(ctx, admin.ID, savDS.ID); err != nil {
		t.Fatalf("sync sav source: %v", err)
	}

	doms, _ := srv.Store.ListDomainRecords(ctx, admin.ID)
	if len(doms) != 1 || doms[0].Domain != "sav-demo.com" || doms[0].Registrar != "sav" || doms[0].SourceType != "sav" || !doms[0].AutoRenew {
		t.Fatalf("unexpected sav domain_records: %+v", doms)
	}
	subs, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	if len(subs) != 1 || subs[0].Category != "domain" || subs[0].Vendor != "sav" || subs[0].Currency != "USD" || subs[0].BillingCycle != "annual" || !subs[0].AutoRenew || subs[0].ExternalRef != "domain:sav-demo.com" || math.Abs(subs[0].Amount-12.00) > 1e-6 {
		t.Fatalf("unexpected sav synced subscription: %+v", subs)
	}
}

func TestUnifiedVendorNoSourceNameLeakAndPanelRename(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	// 1. Single-vendor Hetzner source with custom nickname must NOT leak ds.Name into subscriptions.vendor or top_vendors
	mockHZ := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"servers":[{"id":7,"name":"eu-node","created":"2026-01-12T10:00:00+00:00","datacenter":{"location":{"name":"fsn1"}},"server_type":{"name":"cpx11","prices":[{"location":"fsn1","price_monthly":{"gross":"5.00"}}]}} ]}`))
	}))
	defer mockHZ.Close()
	srv.Registry.Register(&cloud_extras.Hetzner{Client: mockHZ.Client(), BaseURL: mockHZ.URL})
	hzEnc, _ := srv.Cipher.EncryptMap(map[string]string{"api_token": "tok"})
	hzDS := &db.DataSource{
		UserID: admin.ID, Name: "我的欧洲备用账号", Provider: "hetzner", Category: "cloud",
		Enabled: true, SyncIntervalMinutes: 60, ConfigJSON: `{"sync_instances":true}`, SecretsEnc: hzEnc,
	}
	_ = srv.Store.CreateDataSource(ctx, hzDS)
	if _, err := srv.SyncDataSource(ctx, admin.ID, hzDS.ID); err != nil {
		t.Fatalf("sync hetzner: %v", err)
	}
	// Cloud snapshot MTD from a separate AWS account nickname should aggregate under "aws", not nickname
	awsDS := &db.DataSource{UserID: admin.ID, Name: "公司AWS主账", Provider: "aws", Category: "cloud", Enabled: true}
	_ = srv.Store.CreateDataSource(ctx, awsDS)
	_ = srv.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: admin.ID, SourceID: awsDS.ID, Provider: "aws", AccountName: awsDS.Name, MTDSpend: 10, Currency: "USD",
	})

	subs, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	if len(subs) != 1 || subs[0].Vendor != "hetzner" {
		t.Fatalf("expected canonical vendor 'hetzner' without ds.Name leak, got %+v", subs)
	}

	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var ov struct {
		TopVendors []struct {
			Name  string  `json:"name"`
			Value float64 `json:"value"`
		} `json:"top_vendors"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &ov)
	seenVendors := map[string]bool{}
	for _, v := range ov.TopVendors {
		seenVendors[v.Name] = true
		if v.Name == "我的欧洲备用账号" || v.Name == "公司AWS主账" {
			t.Fatalf("source nickname %q leaked into top_vendors: %+v", v.Name, ov.TopVendors)
		}
	}
	if !seenVendors["hetzner"] || !seenVendors["aws"] {
		t.Fatalf("expected canonical 'hetzner' and 'aws' in top_vendors, got %+v", ov.TopVendors)
	}

	// 2. Multi-vendor panel (VirtFusion) uses ds.Name as vendor and propagates renames via handleUpdateSource
	mockVF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/server":
			_, _ = w.Write([]byte(`{"data":[{"id":301,"name":"vf-box","hostname":"vf-hk"}]}`))
		case "/api/server/301":
			_, _ = w.Write([]byte(`{"data":{"id":301,"name":"vf-box","hostname":"vf-hk","network":{"primary":{"limit":"1000 GB"}},"state":{"network":{"primary":{"traffic":{"rx":1000000000,"tx":1000000000,"total":2000000000}}}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockVF.Close()
	vfEnc, _ := srv.Cipher.EncryptMap(map[string]string{"api_token": "tok"})
	vfDS := &db.DataSource{
		UserID: admin.ID, Name: "OldHost", Provider: "virtfusion", Category: "vps_panel",
		Enabled: true, SyncIntervalMinutes: 60,
		ConfigJSON: `{"panel_url":"` + mockVF.URL + `","sync_instances":true}`, SecretsEnc: vfEnc,
	}
	_ = srv.Store.CreateDataSource(ctx, vfDS)
	if _, err := srv.SyncDataSource(ctx, admin.ID, vfDS.ID); err != nil {
		t.Fatalf("sync vf: %v", err)
	}

	// Rename VirtFusion source via PUT /api/v1/sources/{id}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/sources/"+vfDS.ID, bytes.NewBufferString(`{"name":"NewHost"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("rename vf source failed: %d %s", w.Code, w.Body.String())
	}

	if pts, _ := srv.Store.ListPanelTrafficSnapshots(ctx, admin.ID); len(pts) != 1 || pts[0].AccountName != "NewHost" {
		t.Fatalf("expected panel traffic AccountName updated to NewHost, got %+v", pts)
	}
	allSubs, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	foundVF := false
	for _, sub := range allSubs {
		if sub.ExternalRef == "source:"+vfDS.ID+":vf:301" {
			foundVF = true
			if sub.Vendor != "NewHost" {
				t.Fatalf("expected renamed panel sub vendor 'NewHost', got %q", sub.Vendor)
			}
		}
	}
	if !foundVF {
		t.Fatalf("expected synced VirtFusion subscription not found: %+v", allSubs)
	}
}

func TestAnnualTieredElectricityPriorYTDResolution(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()
	setupReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"strongpassword123"}`))
	sw := httptest.NewRecorder()
	handler.ServeHTTP(sw, setupReq)
	if sw.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", sw.Code, sw.Body.String())
	}
	cookie := sw.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	setBaseCur := func() {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"base_currency":"CNY","monthly_budget":0}`))
		req.AddCookie(cookie)
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("set general: %d %s", w.Code, w.Body.String())
		}
	}
	setBaseCur()

	putTariff := func(body string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/electricity", bytes.NewBufferString(body))
		req.AddCookie(cookie)
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("put tariff: %d %s", w.Code, w.Body.String())
		}
	}
	// Static watts yielding exactly 800 kWh / 30d: 800 * 1000 / 720
	watts800 := 800.0 * 1000.0 / 720.0
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/power-source", bytes.NewBufferString(fmt.Sprintf(`{"mode":"static","static_watts":%.8f}`, watts800)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("put power-source: %d %s", w.Code, w.Body.String())
	}

	now := time.Now().UTC()
	curYear := now.Year()

	// 1. Annual tiered: prior 4500 kWh + 800 kWh -> 500*0.65 + 300*0.90 = 595.00
	putTariff(fmt.Sprintf(`{
		"mode":"tiered","tier_cycle":"annual","currency":"CNY",
		"tiers":[{"up_to_kwh":2000,"rate":0.60},{"up_to_kwh":5000,"rate":0.65},{"up_to_kwh":0,"rate":0.90}],
		"ytd_base_kwh":4500,"ytd_base_year":%d,"ytd_base_month":11
	}`, curYear))

	est := srv.ResolveElectricityEstimate(ctx, admin.ID)
	if math.Abs(est.PriorYTDKWh-4500) > 1e-6 || est.PriorYTDSource != "baseline" {
		t.Fatalf("expected prior_ytd=4500 (baseline), got %+v", est)
	}
	if math.Abs(est.Cost-595.0) > 0.05 {
		t.Fatalf("expected annual tiered cost ~595.00, got %.4f (bd=%+v)", est.Cost, est.Breakdown)
	}

	// Infrastructure endpoint exposes prior_ytd_kwh & prior_ytd_source
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("get infra: %d", w.Code)
	}
	var infra struct {
		Electricity struct {
			PriorYTDKWh    float64 `json:"prior_ytd_kwh"`
			PriorYTDSource string  `json:"prior_ytd_source"`
		} `json:"electricity"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &infra)
	if math.Abs(infra.Electricity.PriorYTDKWh-4500) > 0.01 || infra.Electricity.PriorYTDSource != "baseline" {
		t.Fatalf("infra mismatch: %+v", infra.Electricity)
	}

	// 2. Prior-year baseline auto-resets to 0
	putTariff(fmt.Sprintf(`{
		"mode":"tiered","tier_cycle":"annual","currency":"CNY",
		"tiers":[{"up_to_kwh":2000,"rate":0.60},{"up_to_kwh":5000,"rate":0.65},{"up_to_kwh":0,"rate":0.90}],
		"ytd_base_kwh":4500,"ytd_base_year":%d,"ytd_base_month":11
	}`, curYear-1))
	estReset := srv.ResolveElectricityEstimate(ctx, admin.ID)
	if estReset.PriorYTDKWh != 0 || math.Abs(estReset.Cost-480.0) > 0.05 {
		t.Fatalf("expected prior-year baseline reset to 0 (cost ~480), got %+v", estReset)
	}

	// 3. Bills strictly after ytd_base_month and before current month accumulate without double counting
	if int(now.Month()) >= 3 {
		// Baseline covers through month 1; bill in month 1 must NOT double-count, bill in month 2 MUST add
		putTariff(fmt.Sprintf(`{
			"mode":"tiered","tier_cycle":"annual","currency":"CNY",
			"tiers":[{"up_to_kwh":2000,"rate":0.60},{"up_to_kwh":5000,"rate":0.65},{"up_to_kwh":0,"rate":0.90}],
			"ytd_base_kwh":4000,"ytd_base_year":%d,"ytd_base_month":1
		}`, curYear))
		_ = srv.Store.CreateBill(ctx, &db.Bill{
			UserID: admin.ID, Title: "Jan Bill (covered)", Vendor: "Grid", Category: "electricity",
			PaidDate: fmt.Sprintf("%04d-01-15", curYear), PaidAmount: 100, Currency: "CNY", UsageKWh: 300,
		})
		_ = srv.Store.CreateBill(ctx, &db.Bill{
			UserID: admin.ID, Title: "Feb Bill (after base)", Vendor: "Grid", Category: "electricity",
			PaidDate: fmt.Sprintf("%04d-02-15", curYear), PaidAmount: 200, Currency: "CNY", UsageKWh: 500,
		})
		estMixed := srv.ResolveElectricityEstimate(ctx, admin.ID)
		if math.Abs(estMixed.PriorYTDKWh-4500) > 1e-6 || estMixed.PriorYTDSource != "baseline_and_bills" {
			t.Fatalf("expected prior_ytd=4500 (baseline_and_bills), got %+v", estMixed)
		}
		if math.Abs(estMixed.Cost-595.0) > 0.05 {
			t.Fatalf("expected mixed cost ~595.00, got %.4f", estMixed.Cost)
		}
	}
}

func TestPrometheusNodeDecoupledFromLinkedEntity(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()
	sw := httptest.NewRecorder()
	handler.ServeHTTP(sw, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"strongpassword123"}`)))
	cookie := sw.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	var queriesMu sync.Mutex
	var queries []string
	mockProm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queriesMu.Lock()
		queries = append(queries, r.URL.Query().Get("query"))
		queriesMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		// 10 GiB
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"10737418240"]}]}}`))
	}))
	defer mockProm.Close()

	// Configure Prometheus and prometheus_only traffic mode
	for _, ep := range []struct{ path, body string }{
		{"/api/v1/settings/prometheus", fmt.Sprintf(`{"enabled":true,"url":"%s","auth_type":"none"}`, mockProm.URL)},
		{"/api/v1/settings/power-source", `{"mode":"manual"}`},
		{"/api/v1/settings/traffic-source", `{"mode":"prometheus_only"}`},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, ep.path, bytes.NewBufferString(ep.body))
		req.AddCookie(cookie)
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT %s failed: %d %s", ep.path, w.Code, w.Body.String())
		}
	}

	sub := &db.Subscription{
		UserID: admin.ID, Name: "Shanghai ECS", Category: "vps", Vendor: "aliyun",
		Currency: "CNY", Amount: 50, BillingCycle: "monthly", Status: "active",
		LinkedEntity: "i-bp1ecs123", PrometheusNode: "sh-ecs-01",
		TrafficQuotaGB: 1000, TrafficResetDay: 1, TrafficMode: "both",
		ExternalRef: "source:s-ali:inst:i-bp1ecs123",
	}
	if err := srv.Store.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("create sub: %v", err)
	}

	if err := srv.SyncPrometheus(ctx, admin.ID); err != nil {
		t.Fatalf("SyncPrometheus: %v", err)
	}
	queriesMu.Lock()
	gotQueries := append([]string(nil), queries...)
	queriesMu.Unlock()
	if len(gotQueries) != 8 {
		t.Fatalf("expected 8 PromQL queries (tx+rx+cpu+mem+disk+cpu_cores+mem_total+disk_total), got %d: %v", len(gotQueries), gotQueries)
	}
	for _, q := range gotQueries {
		if !strings.Contains(q, "sh-ecs-01") || strings.Contains(q, "i-bp1ecs123") {
			t.Fatalf("expected PromQL to use prometheus_node sh-ecs-01, got: %s", q)
		}
	}

	snaps, _ := srv.Store.ListLatestVPSTrafficSnapshots(ctx, admin.ID)
	if len(snaps) != 1 || snaps[0].NodeName != "sh-ecs-01" || math.Abs(snaps[0].UsedGB-20) > 0.01 {
		t.Fatalf("unexpected traffic snapshot: %+v", snaps)
	}

	// Re-syncing cloud subscription must NOT wipe prometheus_node
	if err := srv.Store.UpsertSyncedSubscription(ctx, &db.Subscription{
		UserID: admin.ID, Name: "Shanghai ECS", Category: "vps", Vendor: "aliyun",
		Currency: "CNY", Amount: 55, BillingCycle: "monthly", Status: "active",
		LinkedEntity: "i-bp1ecs123", ExternalRef: "source:s-ali:inst:i-bp1ecs123",
	}); err != nil {
		t.Fatalf("resync sub: %v", err)
	}
	if got, _ := srv.Store.GetSubscription(ctx, admin.ID, sub.ID); got.PrometheusNode != "sh-ecs-01" || got.LinkedEntity != "i-bp1ecs123" {
		t.Fatalf("expected prometheus_node preserved after resync, got %+v", got)
	}

	// Unlimited-traffic VPS (quota=0) with prometheus_node is scraped and included in infrastructure overview
	unmetered := &db.Subscription{
		UserID: admin.ID, Name: "Unmetered Box", Category: "vps", Vendor: "aliyun",
		Currency: "CNY", Amount: 99, BillingCycle: "monthly", Status: "active",
		PrometheusNode: "unmetered-01", TrafficQuotaGB: 0, TrafficResetDay: 1, TrafficMode: "both",
	}
	if err := srv.Store.CreateSubscription(ctx, unmetered); err != nil {
		t.Fatalf("create unmetered sub: %v", err)
	}
	if err := srv.SyncPrometheus(ctx, admin.ID); err != nil {
		t.Fatalf("SyncPrometheus unmetered: %v", err)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("get infra overview: %d", w.Code)
	}
	var infra struct {
		VPSTraffic []struct {
			SubscriptionID string  `json:"subscription_id"`
			NodeName       string  `json:"node_name"`
			QuotaGB        float64 `json:"quota_gb"`
			UsedGB         float64 `json:"used_gb"`
			PercentUsed    float64 `json:"percent_used"`
		} `json:"vps_traffic"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &infra)
	foundUnmetered := false
	for _, item := range infra.VPSTraffic {
		if item.SubscriptionID == unmetered.ID {
			foundUnmetered = true
			if item.NodeName != "unmetered-01" || item.QuotaGB != 0 || item.PercentUsed != 0 || math.Abs(item.UsedGB-20) > 0.01 {
				t.Fatalf("unexpected unmetered traffic view: %+v", item)
			}
		}
	}
	if !foundUnmetered {
		t.Fatalf("expected unmetered VPS in vps_traffic overview, got %+v", infra.VPSTraffic)
	}
}

func TestTencentRazorspeedPrometheusTakeover(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	txSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("X-TC-Action") {
		case "DescribeAccountBalance":
			_, _ = w.Write([]byte(`{"Response":{"RealBalance":5000}}`))
		case "DescribeRenewInstances":
			_, _ = w.Write([]byte(`{"Response":{"InstanceList":[
				{"InstanceId":"lhins-razor1","InstanceName":"sh-锐驰","ProductCode":"p_lighthouse","RegionCode":"ap-shanghai","ExpireTime":"2027-08-01 00:00:00","Fee":40,"RenewPeriod":1,"RenewPeriodUnit":"m"}
			]}}`))
		case "DescribeInstances":
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":1,"InstanceSet":[
				{"InstanceId":"lhins-razor1","InstanceName":"sh-锐驰","InstanceState":"RUNNING","CreatedTime":"2026-04-12T05:00:00Z","ExpiredTime":"2027-08-01T00:00:00Z"}
			]}}`))
		case "DescribeInstancesTrafficPackages":
			// 锐驰型 omitted from TrafficPackages
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":0,"InstanceTrafficPackageSet":[]}}`))
		default:
			_, _ = w.Write([]byte(`{"Response":{}}`))
		}
	}))
	defer txSrv.Close()

	srv.Registry.Register(&tencent.Collector{
		Client:             txSrv.Client(),
		BillingEndpoint:    txSrv.URL,
		LighthouseEndpoint: txSrv.URL,
		DomainEndpoint:     txSrv.URL,
	})

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	dsBody := `{"name":"TX Main","provider":"tencent","config":{"enable_lighthouse":true,"lighthouse_regions":"ap-shanghai","sync_instances":true,"sync_domains":false,"include_credits":false},"secrets":{"secret_id":"sid","secret_key":"skey"}}`
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sources", bytes.NewBufferString(dsBody))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create tencent source failed: %d %s", w.Code, w.Body.String())
	}
	var dsCreated struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &dsCreated)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/"+dsCreated.ID+"/sync", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("sync tencent source failed: %d %s", w.Code, w.Body.String())
	}

	// 1. Before Prometheus reports usage, the 0-byte Tencent 锐驰型 provider card MUST appear.
	getInfra := func() []vpsTrafficView {
		rw := httptest.NewRecorder()
		rr := httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
		rr.AddCookie(cookie)
		handler.ServeHTTP(rw, rr)
		if rw.Code != http.StatusOK {
			t.Fatalf("get infra overview: %d %s", rw.Code, rw.Body.String())
		}
		var out struct {
			VPSTraffic []vpsTrafficView `json:"vps_traffic"`
		}
		_ = json.Unmarshal(rw.Body.Bytes(), &out)
		return out.VPSTraffic
	}

	list1 := getInfra()
	if len(list1) != 1 || list1[0].Provider != "tencent" || list1[0].Source != "provider" || list1[0].QuotaGB != 0 || list1[0].UsedGB != 0 || list1[0].Name != "sh-锐驰" {
		t.Fatalf("expected 1 Tencent 锐驰型 provider card with 0 quota/used, got %+v", list1)
	}

	// 2. Once Prometheus records real UsedGB > 0 for the matched subscription in provider_first mode,
	// Prometheus seamlessly takes over with NO duplicate cards.
	subs, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	if len(subs) != 1 {
		t.Fatalf("expected 1 synced sub, got %+v", subs)
	}
	sub := subs[0]
	sub.PrometheusNode = "tx-razor-01"
	if err := srv.Store.UpdateSubscription(ctx, &sub); err != nil {
		t.Fatalf("update sub prometheus_node: %v", err)
	}
	if err := srv.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: admin.ID, SubscriptionID: sub.ID, NodeName: "tx-razor-01",
		UsedGB: 42.5, QuotaGB: 0, PercentUsed: 0,
		PeriodStart: "2026-12-12", PeriodEnd: "2027-01-11",
		SyncedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("insert prom traffic snapshot: %v", err)
	}

	list2 := getInfra()
	if len(list2) != 1 || list2[0].Source != "prometheus" || list2[0].Provider != "prometheus" || list2[0].NodeName != "tx-razor-01" || math.Abs(list2[0].UsedGB-42.5) > 0.01 || list2[0].QuotaGB != 0 {
		t.Fatalf("expected Prometheus to take over 0-byte Tencent 锐驰型 without duplicates, got %+v", list2)
	}
}

func TestDiscountedBillSpendAndProjectedDeduplication(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()
	curMonth := now.Format("2006-01")
	dueThisMonth := now.Format("2006-01") + "-15"
	paidToday := now.Format("2006-01-02")

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	// Subscription A: 100 CNY/mo, due this month; paid with discounted bill 60 CNY (no period_start/end supplied!)
	subA := &db.Subscription{
		UserID: admin.ID, Name: "Discounted VPS", Category: "vps", Vendor: "greencloud",
		Currency: "CNY", Amount: 100, BillingCycle: "monthly", NextRenewalDate: dueThisMonth, Status: "active",
	}
	// Subscription B: 50 CNY/mo, due this month; paid with 100%-discounted free promo bill (0 CNY)
	subB := &db.Subscription{
		UserID: admin.ID, Name: "Free Promo SaaS", Category: "saas", Vendor: "demo",
		Currency: "CNY", Amount: 50, BillingCycle: "monthly", NextRenewalDate: dueThisMonth, Status: "active",
	}
	// Subscription C: 30 CNY/mo, due this month; NOT paid yet
	subC := &db.Subscription{
		UserID: admin.ID, Name: "Unpaid Media", Category: "media", Vendor: "stream",
		Currency: "CNY", Amount: 30, BillingCycle: "monthly", NextRenewalDate: dueThisMonth, Status: "active",
	}
	for _, s := range []*db.Subscription{subA, subB, subC} {
		if err := srv.Store.CreateSubscription(ctx, s); err != nil {
			t.Fatalf("create sub %s: %v", s.Name, err)
		}
	}

	// Create discounted bill for A WITHOUT explicit period_start/period_end -> API must auto-populate window
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(fmt.Sprintf(
		`{"subscription_id":%q,"title":"Discounted VPS","list_amount":100,"discount_amount":40,"paid_amount":60,"currency":"CNY","paid_date":%q}`,
		subA.ID, paidToday,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bill A failed: %d %s", w.Code, w.Body.String())
	}
	var billA db.Bill
	_ = json.Unmarshal(w.Body.Bytes(), &billA)
	if billA.PeriodStart != paidToday || billA.PeriodEnd == "" {
		t.Fatalf("expected bill A PeriodStart/PeriodEnd auto-populated, got %+v", billA)
	}

	// Create 100%-discounted bill for B
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(fmt.Sprintf(
		`{"subscription_id":%q,"title":"Free Promo SaaS","list_amount":50,"discount_amount":50,"paid_amount":0,"currency":"CNY","paid_date":%q}`,
		subB.ID, paidToday,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bill B failed: %d %s", w.Code, w.Body.String())
	}

	// Dashboard overview:
	// fixed_monthly = 60 (A discounted) + 0 (B 100% discounted) + 30 (C unpaid) = 90
	// month_actual_paid = 60, month_pending_estimate = 30 (C only), month_cash_projected = 90
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard overview failed: %d %s", w.Code, w.Body.String())
	}
	var dash struct {
		KPIs struct {
			FixedMonthly         float64 `json:"fixed_monthly"`
			MonthActualPaid      float64 `json:"month_actual_paid"`
			MonthPendingEstimate float64 `json:"month_pending_estimate"`
			MonthCashProjected   float64 `json:"month_cash_projected"`
		} `json:"kpis"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &dash)
	if math.Abs(dash.KPIs.FixedMonthly-90) > 0.01 || math.Abs(dash.KPIs.MonthActualPaid-60) > 0.01 || math.Abs(dash.KPIs.MonthPendingEstimate-30) > 0.01 || math.Abs(dash.KPIs.MonthCashProjected-90) > 0.01 {
		t.Fatalf("expected discounted fixed=90, paid=60, pending=30, projected=90, got %+v", dash.KPIs)
	}

	// Bills summary must match pending=30, projected=90
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/bills", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var billsResp struct {
		Summary struct {
			MonthPaid            float64 `json:"month_paid"`
			MonthPendingEstimate float64 `json:"month_pending_estimate"`
			MonthProjectedTotal  float64 `json:"month_projected_total"`
		} `json:"summary"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &billsResp)
	if math.Abs(billsResp.Summary.MonthPaid-60) > 0.01 || math.Abs(billsResp.Summary.MonthPendingEstimate-30) > 0.01 || math.Abs(billsResp.Summary.MonthProjectedTotal-90) > 0.01 {
		t.Fatalf("unexpected bills summary: %+v", billsResp.Summary)
	}

	// Calendar must exclude paid subs A & B from pending events
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/dashboard/calendar?year=%d&month=%d", now.Year(), int(now.Month())), nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var cal struct {
		PendingTotal float64 `json:"pending_total"`
		PaidTotal    float64 `json:"paid_total"`
		MonthTotal   float64 `json:"month_total"`
		Events       []struct {
			ID string `json:"id"`
		} `json:"events"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &cal)
	if len(cal.Events) != 1 || cal.Events[0].ID != subC.ID || math.Abs(cal.PendingTotal-30) > 0.01 || math.Abs(cal.PaidTotal-60) > 0.01 || math.Abs(cal.MonthTotal-90) > 0.01 {
		t.Fatalf("unexpected calendar totals/events for %s: %+v", curMonth, cal)
	}
}

func TestAccountingVsDisplayCurrencySeparation(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup admin with CNY
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	// Set deterministic FX: 1 USD = 7.2 CNY (RTB defaults to 4 CNY/bottle)
	_ = srv.FX.SetOverride(ctx, "CNY", floatPtr(7.2))

	// Reject RTB as accounting_currency and electricity tariff currency
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"accounting_currency":"RTB"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for accounting_currency=RTB, got %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/electricity", bytes.NewBufferString(`{"mode":"flat","flat_rate":1.0,"currency":"RTB"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for electricity currency=RTB, got %d %s", w.Code, w.Body.String())
	}

	// Configure: accounting=CNY, display=USD, budget=100 USD, electricity=flat 0.72 CNY/kWh @ static 100 kWh (= 72 CNY = 10 USD)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"display_currency":"USD","accounting_currency":"CNY","monthly_budget":100,"monthly_budget_currency":"USD"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update general settings failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/electricity", bytes.NewBufferString(`{"mode":"flat","flat_rate":0.72,"currency":"CNY"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update electricity tariff failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/power-source", bytes.NewBufferString(`{"mode":"static","static_watts":100}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update power source failed: %d %s", w.Code, w.Body.String())
	}

	// Bill created without explicit base_currency must lock to accounting_currency (CNY), NOT display_currency (USD)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(`{"title":"HK VPS","currency":"USD","paid_amount":10,"list_amount":10}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bill failed: %d %s", w.Code, w.Body.String())
	}
	var createdBill db.Bill
	_ = json.Unmarshal(w.Body.Bytes(), &createdBill)
	if createdBill.BaseCurrency != "CNY" || math.Abs(createdBill.BaseAmount-72) > 0.01 {
		t.Fatalf("expected bill locked to accounting CNY (72), got %+v", createdBill)
	}

	// Seed a historical month in CNY (720 CNY = 100 USD) and confirm dashboard converts it to USD
	_ = srv.Store.UpsertMonthlySpend(ctx, &db.MonthlySpendHistory{
		UserID: admin.ID, Month: "2026-01", Currency: "CNY", FixedAmount: 720, TotalAmount: 720,
	})

	// Dashboard in USD display currency: budget=100 USD, electricity = 72h? 100W * 720h = 72kWh * 0.72CNY = 51.84CNY = 7.20 USD
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var dash struct {
		BaseCurrency          string  `json:"base_currency"`
		DisplayCurrency       string  `json:"display_currency"`
		AccountingCurrency    string  `json:"accounting_currency"`
		MonthlyBudget         float64 `json:"monthly_budget"`
		MonthlyBudgetNative   float64 `json:"monthly_budget_native"`
		MonthlyBudgetCurrency string  `json:"monthly_budget_currency"`
		KPIs                  struct {
			Electricity30dKWh  float64 `json:"electricity_30d_kwh"`
			Electricity30dCost float64 `json:"electricity_30d_cost"`
		} `json:"kpis"`
		MonthlyHistory []db.MonthlySpendHistory `json:"monthly_history"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &dash)
	if dash.DisplayCurrency != "USD" || dash.AccountingCurrency != "CNY" || math.Abs(dash.MonthlyBudget-100) > 0.01 || dash.MonthlyBudgetCurrency != "USD" {
		t.Fatalf("unexpected dashboard currency fields: %+v", dash)
	}
	if math.Abs(dash.KPIs.Electricity30dKWh-72) > 0.01 || math.Abs(dash.KPIs.Electricity30dCost-7.2) > 0.05 {
		t.Fatalf("expected electricity 72kWh / 7.20 USD, got %+v", dash.KPIs)
	}
	if len(dash.MonthlyHistory) == 0 || dash.MonthlyHistory[0].Currency != "USD" || math.Abs(dash.MonthlyHistory[0].TotalAmount-100) > 0.1 {
		t.Fatalf("expected 2026-01 history converted to 100 USD, got %+v", dash.MonthlyHistory)
	}

	// Switch display_currency to RTB — accounting_currency must STAY CNY and budget converts to RTB
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"display_currency":"RTB"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("switch display to RTB failed: %d %s", w.Code, w.Body.String())
	}
	if gotAcct := srv.GetAccountingCurrency(ctx, admin.ID); gotAcct != "CNY" {
		t.Fatalf("expected accounting_currency preserved as CNY when display switched to RTB, got %q", gotAcct)
	}
	if gotBud := srv.GetMonthlyBudget(ctx, admin.ID); gotBud <= 100 {
		t.Fatalf("expected 100 USD budget converted into >100 RTB bottles, got %.2f", gotBud)
	}

	// Pinning accounting_currency on display switch without explicit accounting_currency:
	// create a bill while display=RTB -> must still lock to CNY (never RTB)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bills", bytes.NewBufferString(`{"title":"RTB Test","currency":"CNY","paid_amount":40,"list_amount":40}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var b2 db.Bill
	_ = json.Unmarshal(w.Body.Bytes(), &b2)
	if b2.BaseCurrency != "CNY" {
		t.Fatalf("expected bill locked to CNY even when display_currency=RTB, got %q", b2.BaseCurrency)
	}

	// Infra overview exposes tariff_currency=CNY and cost_30d_native=51.84 alongside display currency
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var infra struct {
		Electricity struct {
			Currency       string  `json:"currency"`
			TariffCurrency string  `json:"tariff_currency"`
			Cost30dNative  float64 `json:"cost_30d_native"`
		} `json:"electricity"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &infra)
	if infra.Electricity.Currency != "RTB" || infra.Electricity.TariffCurrency != "CNY" || math.Abs(infra.Electricity.Cost30dNative-51.84) > 0.05 {
		t.Fatalf("unexpected infra electricity currencies: %+v", infra.Electricity)
	}

	// Per-user /api/v1/metrics must stay strictly in fiat accounting_currency (CNY), never RTB
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tokens", bytes.NewBufferString(`{"name":"metrics-fiat-test"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create api token failed: %d %s", w.Code, w.Body.String())
	}
	var tokResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &tokResp)
	if tokResp.Token == "" {
		t.Fatalf("expected non-empty token from POST /api/v1/tokens")
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+tokResp.Token)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("scrape /api/v1/metrics failed: %d %s", w.Code, w.Body.String())
	}
	mBody := w.Body.String()
	if strings.Contains(mBody, `currency="RTB"`) {
		t.Fatalf("expected /api/v1/metrics to never emit currency=\"RTB\", got:\n%s", mBody)
	}
	var gotBudget, gotElec, gotTotal float64
	var seenBudget, seenElec, seenTotal bool
	for _, line := range strings.Split(mBody, "\n") {
		if strings.HasPrefix(line, `finops_monthly_budget{currency="CNY"} `) {
			_, _ = fmt.Sscanf(strings.TrimPrefix(line, `finops_monthly_budget{currency="CNY"} `), "%f", &gotBudget)
			seenBudget = true
		}
		if strings.HasPrefix(line, `finops_electricity_cost_30d{currency="CNY"} `) {
			_, _ = fmt.Sscanf(strings.TrimPrefix(line, `finops_electricity_cost_30d{currency="CNY"} `), "%f", &gotElec)
			seenElec = true
		}
		if strings.HasPrefix(line, `finops_monthly_total_cost{currency="CNY"} `) {
			_, _ = fmt.Sscanf(strings.TrimPrefix(line, `finops_monthly_total_cost{currency="CNY"} `), "%f", &gotTotal)
			seenTotal = true
		}
	}
	if !seenBudget || math.Abs(gotBudget-720) > 0.01 || !seenElec || math.Abs(gotElec-51.84) > 0.01 || !seenTotal {
		t.Fatalf("unexpected CNY metrics in /api/v1/metrics (budget=%v/%v elec=%v/%v total=%v/%v):\n%s",
			seenBudget, gotBudget, seenElec, gotElec, seenTotal, gotTotal, mBody)
	}
}

func TestLLMCostInsightsEndToEnd(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	var seenBody string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seenBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		content := "```json\n" + `{"summary":"One idle VPS detected.","health_score":74,"potential_monthly_saving":20,"highlights":["Low usage VPS"],"recommendations":[{"severity":"high","category":"low_utilization","title":"Rightsize idle node","summary":"Only 2% traffic used.","evidence":"20/1000 GB","action":"Downgrade or retire.","estimated_monthly_saving":20,"related_targets":["Idle Tokyo"]}]}` + "\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
		})
	}))
	defer llmSrv.Close()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"USD"}`)))
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	// 1. Disabled LLM: GET returns llm_enabled=false & report=null; POST returns 400
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/llm/insights", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var get1 struct {
		LLMEnabled bool `json:"llm_enabled"`
		Report     any  `json:"report"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &get1)
	if get1.LLMEnabled || get1.Report != nil {
		t.Fatalf("expected disabled/empty insights initially, got %+v", get1)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/insights", bytes.NewBufferString(`{"lang":"en"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when LLM disabled, got %d", w.Code)
	}

	// 2. Seed sensitive fields that MUST NOT leak to LLM
	sub := &db.Subscription{
		UserID: admin.ID, Name: "Idle Tokyo", Category: "vps", Vendor: "greencloud",
		Currency: "USD", Amount: 20, BillingCycle: "monthly", Status: "active",
		LinkedEntity: "secret-uuid-999", PrometheusNode: "private-ip-10-0-0-9",
		Notes: "TOP-SECRET-NOTE", ExternalRef: "source:secret-src:vf:999",
		TrafficQuotaGB: 1000, TrafficResetDay: 1,
	}
	_ = srv.Store.CreateSubscription(ctx, sub)
	_ = srv.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: admin.ID, SubscriptionID: sub.ID, NodeName: "private-ip-10-0-0-9",
		UsedGB: 20, QuotaGB: 1000, PercentUsed: 2,
		PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31",
		SyncedAt: time.Now().UTC().Format(time.RFC3339),
	})

	// Enable LLM WITHOUT insights_enabled (defaults to false)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"provider":"openai","base_url":%q,"model":"mock-gpt","api_key":"sk-super-secret-key"}`,
		llmSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("enable LLM failed: %d %s", w.Code, w.Body.String())
	}

	// GET reports llm_enabled=true, insights_enabled=false; POST returns 400
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/llm/insights", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var getOff struct {
		LLMEnabled      bool `json:"llm_enabled"`
		InsightsEnabled bool `json:"insights_enabled"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &getOff)
	if !getOff.LLMEnabled || getOff.InsightsEnabled {
		t.Fatalf("expected llm_enabled=true and insights_enabled=false by default, got %+v", getOff)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/insights", bytes.NewBufferString(`{"lang":"en"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when insights_enabled is false, got %d %s", w.Code, w.Body.String())
	}

	// Enable insights_enabled=true and keep smart_entry_enabled=true
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"provider":"openai","base_url":%q,"model":"mock-gpt","insights_enabled":true,"smart_entry_enabled":true}`,
		llmSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("enable insights failed: %d %s", w.Code, w.Body.String())
	}

	// 3. POST generates and persists report without leaking secrets/notes/internal IDs
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/insights", bytes.NewBufferString(`{"lang":"en"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST insights failed: %d %s", w.Code, w.Body.String())
	}
	for _, secret := range []string{"sk-super-secret-key", "TOP-SECRET-NOTE", "secret-uuid-999", "private-ip-10-0-0-9", "source:secret-src", sub.ID} {
		if strings.Contains(seenBody, secret) {
			t.Fatalf("LLM insights prompt leaked sensitive value %q", secret)
		}
	}
	if !strings.Contains(seenBody, "Idle Tokyo") {
		t.Fatalf("expected sanitized prompt to include subscription name Idle Tokyo")
	}

	// 4. Subsequent GET returns cached report with insights_enabled=true
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/llm/insights", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	var get2 struct {
		LLMEnabled      bool                    `json:"llm_enabled"`
		InsightsEnabled bool                    `json:"insights_enabled"`
		Report          *llm.CostInsightsReport `json:"report"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &get2)
	if !get2.LLMEnabled || !get2.InsightsEnabled || get2.Report == nil || get2.Report.HealthScore != 74 || len(get2.Report.Recommendations) != 1 || get2.Report.Recommendations[0].ID != "rec-1" {
		t.Fatalf("unexpected cached insights report: %+v", get2)
	}

	// 5. Turning smart_entry_enabled=false blocks /api/v1/llm/parse-subscription with 400
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"provider":"openai","base_url":%q,"model":"mock-gpt","insights_enabled":true,"smart_entry_enabled":false}`,
		llmSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("disable smart_entry failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/parse-subscription", bytes.NewBufferString(`{"text":"VPS 10 USD monthly"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when smart_entry_enabled is false, got %d %s", w.Code, w.Body.String())
	}
}

func TestLLMCostInsightsWithPrometheusNodeResources(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer prom-secret-tok-xyz" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		q := r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		val := ""
		switch {
		case strings.Contains(q, "node-busy-internal") && strings.Contains(q, "node_cpu_seconds_total"):
			val = "42.0"
		case strings.Contains(q, "node-busy-internal") && strings.Contains(q, "node_memory_MemAvailable_bytes"):
			val = "68.0"
		case strings.Contains(q, "node-busy-internal") && strings.Contains(q, "node_filesystem_avail_bytes"):
			val = "55.0"
		case strings.Contains(q, "node-idle-internal") && strings.Contains(q, "node_cpu_seconds_total"):
			val = "2.5"
		case strings.Contains(q, "node-idle-internal") && strings.Contains(q, "node_memory_MemAvailable_bytes"):
			val = "14.0"
		case strings.Contains(q, "node-idle-internal") && strings.Contains(q, "node_filesystem_avail_bytes"):
			val = "11.0"
		}
		if val == "" {
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
			return
		}
		_, _ = w.Write([]byte(fmt.Sprintf(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,%q]}]}}`, val)))
	}))
	defer promSrv.Close()

	var seenBody string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seenBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		content := "```json\n" + `{"summary":"1 idle VPS.","health_score":80,"potential_monthly_saving":15,"recommendations":[]}` + "\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": content}}},
		})
	}))
	defer llmSrv.Close()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"USD"}`)))
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	busySub := &db.Subscription{
		UserID: admin.ID, Name: "DB Compute Node", Category: "vps", Vendor: "hetzner",
		Currency: "USD", Amount: 25, BillingCycle: "monthly", Status: "active",
		PrometheusNode: "node-busy-internal", TrafficQuotaGB: 1000, TrafficResetDay: 1,
	}
	idleSub := &db.Subscription{
		UserID: admin.ID, Name: "Idle Backup Box", Category: "vps", Vendor: "vultr",
		Currency: "USD", Amount: 15, BillingCycle: "monthly", Status: "active",
		PrometheusNode: "node-idle-internal", TrafficQuotaGB: 1000, TrafficResetDay: 1,
	}
	_ = srv.Store.CreateSubscription(ctx, busySub)
	_ = srv.Store.CreateSubscription(ctx, idleSub)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_ = srv.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: admin.ID, SubscriptionID: busySub.ID, NodeName: "node-busy-internal",
		UsedGB: 20, QuotaGB: 1000, PercentUsed: 2, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31", SyncedAt: nowStr,
	})
	_ = srv.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: admin.ID, SubscriptionID: idleSub.ID, NodeName: "node-idle-internal",
		UsedGB: 20, QuotaGB: 1000, PercentUsed: 2, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31", SyncedAt: nowStr,
	})

	// Configure Prometheus with bearer token
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/prometheus", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"url":%q,"auth_type":"bearer","bearer_token":"prom-secret-tok-xyz"}`,
		promSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save prometheus failed: %d %s", w.Code, w.Body.String())
	}

	// Configure LLM with insights_enabled=true
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"provider":"openai","base_url":%q,"model":"mock-gpt","api_key":"sk-test","insights_enabled":true}`,
		llmSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("enable LLM insights failed: %d %s", w.Code, w.Body.String())
	}

	// Run insights
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/insights", bytes.NewBufferString(`{"lang":"en"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST insights failed: %d %s", w.Code, w.Body.String())
	}

	// No secret/node/URL leakage
	for _, secret := range []string{"node-busy-internal", "node-idle-internal", "prom-secret-tok-xyz", promSrv.URL, "sk-test"} {
		if strings.Contains(seenBody, secret) {
			t.Fatalf("insights prompt leaked sensitive value %q", secret)
		}
	}

	// Parse user message JSON snapshot from LLM request payload
	var llmReq struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(seenBody), &llmReq); err != nil {
		t.Fatalf("unmarshal llm req: %v", err)
	}
	var userMsg string
	for _, m := range llmReq.Messages {
		if m.Role == "user" {
			userMsg = m.Content
		}
	}
	idx := strings.Index(userMsg, "{")
	if idx < 0 {
		t.Fatalf("no JSON snapshot found in user prompt: %s", userMsg)
	}
	var snap llm.InsightsSnapshot
	if err := json.Unmarshal([]byte(userMsg[idx:]), &snap); err != nil {
		t.Fatalf("unmarshal insights snapshot: %v", err)
	}
	foundBusy, foundIdle := false, false
	for _, v := range snap.VPSTraffic {
		switch v.Name {
		case "DB Compute Node":
			foundBusy = true
			if v.LowUtilization {
				t.Fatalf("busy compute node with low traffic must NOT be flagged low_utilization: %+v", v)
			}
			if v.CPUAvg7dPct == nil || *v.CPUAvg7dPct != 42 || v.MemAvg7dPct == nil || *v.MemAvg7dPct != 68 || v.DiskUsedPct == nil || *v.DiskUsedPct != 55 {
				t.Fatalf("unexpected busy node metrics: %+v", v)
			}
		case "Idle Backup Box":
			foundIdle = true
			if !v.LowUtilization {
				t.Fatalf("idle node must be flagged low_utilization: %+v", v)
			}
			if v.CPUAvg7dPct == nil || *v.CPUAvg7dPct != 2.5 || v.MemAvg7dPct == nil || *v.MemAvg7dPct != 14 || v.DiskUsedPct == nil || *v.DiskUsedPct != 11 {
				t.Fatalf("unexpected idle node metrics: %+v", v)
			}
		}
	}
	if !foundBusy || !foundIdle {
		t.Fatalf("expected both VPS items in snapshot, got %+v", snap.VPSTraffic)
	}
}

func TestVPSViewsDistinguishCollectedVsMissingData(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		val := ""
		switch {
		case strings.Contains(q, "node-full") && strings.Contains(q, "node_cpu_seconds_total"):
			val = "0"
		case strings.Contains(q, "node-full") && strings.Contains(q, "node_memory_MemAvailable_bytes"):
			val = "35.5"
		case strings.Contains(q, "node-full") && strings.Contains(q, "node_filesystem_avail_bytes"):
			val = "48.0"
		case strings.Contains(q, "node-partial") && strings.Contains(q, "node_cpu_seconds_total"):
			val = "12.3"
		}
		if val == "" {
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
			return
		}
		_, _ = w.Write([]byte(fmt.Sprintf(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,%q]}]}}`, val)))
	}))
	defer promSrv.Close()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"USD"}`)))
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	subFull := &db.Subscription{
		UserID: admin.ID, Name: "VPS-Full", Category: "vps", Vendor: "hetzner",
		Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active",
		PrometheusNode: "node-full", TrafficQuotaGB: 1000, TrafficResetDay: 1,
	}
	subPartial := &db.Subscription{
		UserID: admin.ID, Name: "VPS-Partial", Category: "vps", Vendor: "vultr",
		Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active",
		PrometheusNode: "node-partial", TrafficQuotaGB: 1000, TrafficResetDay: 1,
	}
	subEmpty := &db.Subscription{
		UserID: admin.ID, Name: "VPS-NoData", Category: "vps", Vendor: "linode",
		Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active",
		PrometheusNode: "node-empty", TrafficQuotaGB: 1000, TrafficResetDay: 1,
	}
	subUnlinked := &db.Subscription{
		UserID: admin.ID, Name: "VPS-Unlinked", Category: "vps", Vendor: "dmit",
		Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active",
		TrafficQuotaGB: 500, TrafficResetDay: 1,
	}
	for _, sub := range []*db.Subscription{subFull, subPartial, subEmpty, subUnlinked} {
		if err := srv.Store.CreateSubscription(ctx, sub); err != nil {
			t.Fatalf("create sub %s: %v", sub.Name, err)
		}
	}
	// Genuine 0.0 GB synced traffic snapshot on subFull; subPartial/subEmpty/subUnlinked have no snapshot
	_ = srv.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: admin.ID, SubscriptionID: subFull.ID, NodeName: "node-full",
		UsedGB: 0, QuotaGB: 1000, PercentUsed: 0, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31",
		SyncedAt: time.Now().UTC().Format(time.RFC3339),
	})

	getVPSMap := func() map[string]vpsTrafficView {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
		req.AddCookie(cookie)
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("infra overview failed: %d %s", w.Code, w.Body.String())
		}
		var resp struct {
			VPSTraffic []vpsTrafficView `json:"vps_traffic"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode infra overview: %v", err)
		}
		m := map[string]vpsTrafficView{}
		for _, v := range resp.VPSTraffic {
			m[v.Name] = v
		}
		return m
	}

	// 1. Before Prometheus enabled: resources_status == "disabled"
	before := getVPSMap()
	if before["VPS-Full"].ResourcesStatus != "disabled" || !before["VPS-Full"].TrafficCollected {
		t.Fatalf("expected VPS-Full disabled + traffic_collected=true, got %+v", before["VPS-Full"])
	}
	if before["VPS-Unlinked"].TrafficCollected {
		t.Fatalf("expected VPS-Unlinked traffic_collected=false, got %+v", before["VPS-Unlinked"])
	}

	// 2. Enable Prometheus + set traffic_mode="provider_only", then sync-all?scope=vps
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/prometheus", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"url":%q,"auth_type":"none"}`, promSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save prometheus failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/traffic-source", bytes.NewBufferString(`{"mode":"provider_only"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save traffic-source failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/sync-all?scope=vps", nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("sync-all scope=vps failed: %d %s", w.Code, w.Body.String())
	}

	// Switch back to provider_first to inspect all 4 Prometheus-backed VPS cards
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/traffic-source", bytes.NewBufferString(`{"mode":"provider_first"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)

	after := getVPSMap()
	full := after["VPS-Full"]
	if !full.TrafficCollected || full.ResourcesStatus != "ok" || full.CPUAvg7dPct == nil || *full.CPUAvg7dPct != 0 || full.MemAvg7dPct == nil || *full.MemAvg7dPct != 35.5 || full.DiskUsedPct == nil || *full.DiskUsedPct != 48 {
		t.Fatalf("unexpected VPS-Full view: %+v", full)
	}
	partial := after["VPS-Partial"]
	if partial.TrafficCollected || partial.ResourcesStatus != "partial" || partial.CPUAvg7dPct == nil || *partial.CPUAvg7dPct != 12.3 || partial.MemAvg7dPct != nil || partial.DiskUsedPct != nil {
		t.Fatalf("unexpected VPS-Partial view: %+v", partial)
	}
	empty := after["VPS-NoData"]
	if empty.TrafficCollected || empty.ResourcesStatus != "no_data" || empty.CPUAvg7dPct != nil || empty.MemAvg7dPct != nil || empty.DiskUsedPct != nil {
		t.Fatalf("unexpected VPS-NoData view: %+v", empty)
	}
	unlinked := after["VPS-Unlinked"]
	if unlinked.TrafficCollected || unlinked.ResourcesStatus != "unlinked" {
		t.Fatalf("unexpected VPS-Unlinked view: %+v", unlinked)
	}
}

func TestLLMCostInsightsScopeFiltering(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	var promQueries atomic.Int64
	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		promQueries.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"25.0"]}]}}`))
	}))
	defer promSrv.Close()

	var seenMu sync.Mutex
	var seenBody string
	getSeenBody := func() string {
		seenMu.Lock()
		defer seenMu.Unlock()
		return seenBody
	}
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seenMu.Lock()
		seenBody = string(raw)
		seenMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		content := "```json\n" + `{"summary":"Scoped analysis.","health_score":85,"potential_monthly_saving":0,"recommendations":[]}` + "\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": content}}},
		})
	}))
	defer llmSrv.Close()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"USD"}`)))
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	// Seed data across all 5 scopes
	vpsSub := &db.Subscription{
		UserID: admin.ID, Name: "Scoped-VPS", Category: "vps", Vendor: "hetzner",
		Currency: "USD", Amount: 12, BillingCycle: "monthly", Status: "active",
		PrometheusNode: "node-scoped", TrafficQuotaGB: 1000, TrafficResetDay: 1,
	}
	_ = srv.Store.CreateSubscription(ctx, vpsSub)
	_ = srv.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: admin.ID, SubscriptionID: vpsSub.ID, NodeName: "node-scoped",
		UsedGB: 100, QuotaGB: 1000, PercentUsed: 10, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31",
		SyncedAt: time.Now().UTC().Format(time.RFC3339),
	})
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: admin.ID, Name: "SecretSaaSPlan", Category: "saas", Vendor: "notion",
		Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active",
	})
	_ = srv.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: admin.ID, SourceID: "c1", Provider: "aws", AccountName: "SecretCloudAcct",
		Balance: 100, MTDSpend: 25, Currency: "USD",
	})
	_ = srv.Store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: admin.ID, SourceID: "a1", Provider: "openrouter", AccountName: "SecretAIAcct",
		RemainingBalance: 50, TotalUsage: 15, Currency: "USD",
	})
	_ = srv.Store.UpsertMonthlySpend(ctx, &db.MonthlySpendHistory{
		UserID: admin.ID, Month: "2026-11", Currency: "USD",
		FixedAmount: 22, CloudAmount: 25, ElectricityAmount: 10, TotalAmount: 57,
	})

	// Configure Prometheus and static electricity
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/prometheus", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"url":%q,"auth_type":"none"}`, promSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/power-source", bytes.NewBufferString(`{"mode":"static","static_watts":100}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)

	// 1. Reject insights_enabled=true with all scopes disabled
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"provider":"openai","base_url":%q,"model":"mock-gpt","api_key":"sk-scope","insights_enabled":true,"insights_scopes":{"subscriptions":false,"vps":false,"cloud":false,"ai":false,"electricity":false}}`,
		llmSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when all scopes disabled, got %d %s", w.Code, w.Body.String())
	}

	parseSnap := func() llm.InsightsSnapshot {
		t.Helper()
		var llmReq struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal([]byte(getSeenBody()), &llmReq); err != nil {
			t.Fatalf("unmarshal llm req: %v", err)
		}
		var userMsg string
		for _, m := range llmReq.Messages {
			if m.Role == "user" {
				userMsg = m.Content
			}
		}
		idx := strings.Index(userMsg, "{")
		if idx < 0 {
			t.Fatalf("no snapshot JSON in user msg: %s", userMsg)
		}
		var snap llm.InsightsSnapshot
		if err := json.Unmarshal([]byte(userMsg[idx:]), &snap); err != nil {
			t.Fatalf("unmarshal snap: %v", err)
		}
		return snap
	}

	// 2. VPS-only scope: NO subscriptions/cloud/ai/electricity/history leaked
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"provider":"openai","base_url":%q,"model":"mock-gpt","api_key":"sk-scope","insights_enabled":true,"insights_scopes":{"subscriptions":false,"vps":true,"cloud":false,"ai":false,"electricity":false}}`,
		llmSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save vps-only scope failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/insights", bytes.NewBufferString(`{"lang":"en"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST insights (vps-only) failed: %d %s", w.Code, w.Body.String())
	}
	body1 := getSeenBody()
	for _, excluded := range []string{"SecretSaaSPlan", "SecretCloudAcct", "SecretAIAcct", "homelab_power"} {
		if strings.Contains(body1, excluded) {
			t.Fatalf("vps-only insights leaked excluded data %q", excluded)
		}
	}
	snap1 := parseSnap()
	if len(snap1.IncludedScopes) != 1 || snap1.IncludedScopes[0] != "vps" || len(snap1.VPSTraffic) != 1 {
		t.Fatalf("unexpected vps-only snap: %+v", snap1)
	}
	if len(snap1.Subscriptions) != 0 || len(snap1.CloudAccounts) != 0 || len(snap1.AIAccounts) != 0 || snap1.Electricity != nil || len(snap1.MonthlyHistory) != 0 || len(snap1.CategoryShare) != 0 || len(snap1.TopVendors) != 0 {
		t.Fatalf("expected non-VPS fields empty in vps-only snap: %+v", snap1)
	}

	// 3. Subscriptions + AI only: NO VPS/cloud/electricity and ZERO Prometheus queries
	promQueries.Store(0)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewBufferString(fmt.Sprintf(
		`{"enabled":true,"provider":"openai","base_url":%q,"model":"mock-gpt","insights_enabled":true,"insights_scopes":{"subscriptions":true,"vps":false,"cloud":false,"ai":true,"electricity":false}}`,
		llmSrv.URL,
	)))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save subs+ai scope failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/insights", bytes.NewBufferString(`{"lang":"en"}`))
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST insights (subs+ai) failed: %d %s", w.Code, w.Body.String())
	}
	if gotProm := promQueries.Load(); gotProm != 0 {
		t.Fatalf("expected 0 Prometheus queries when vps scope disabled, got %d", gotProm)
	}
	body2 := getSeenBody()
	if strings.Contains(body2, "SecretCloudAcct") || strings.Contains(body2, "cpu_avg_7d_pct") {
		t.Fatalf("subs+ai insights leaked cloud or Prometheus node metrics")
	}
	snap2 := parseSnap()
	if len(snap2.Subscriptions) != 2 || len(snap2.AIAccounts) != 1 || len(snap2.VPSTraffic) != 0 || len(snap2.CloudAccounts) != 0 || snap2.Electricity != nil {
		t.Fatalf("unexpected subs+ai snap: %+v", snap2)
	}
	if len(snap2.MonthlyHistory) == 0 || snap2.MonthlyHistory[0].CloudAmount != 0 || snap2.MonthlyHistory[0].ElectricityAmount != 0 || snap2.MonthlyHistory[0].TotalAmount != 22 {
		t.Fatalf("expected history restricted to subscriptions only (22), got %+v", snap2.MonthlyHistory)
	}
}

func TestRound1HardeningValidationAndCurrencySeparation(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// 1. Setup writes explicit display_currency, accounting_currency, and base_currency
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	u, _ := srv.Store.GetUserByUsername(ctx, "admin")
	for _, k := range []string{"display_currency", "accounting_currency", "base_currency"} {
		st, ok, err := srv.Store.GetUserSetting(ctx, u.ID, k)
		if err != nil || !ok || st.ValueText != "CNY" {
			t.Fatalf("expected setup setting %s=CNY, got ok=%v val=%q err=%v", k, ok, st.ValueText, err)
		}
	}

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.AddCookie(cookie)
		handler.ServeHTTP(rr, req)
		return rr
	}

	// 2. General settings validation
	for _, bad := range []string{
		`{"monthly_budget":-10}`,
		`{"redtea_unit_price_cny":0}`,
		`{"redtea_unit_price_cny":-2}`,
		`{"accounting_currency":"USD;DROP"}`,
		`{"display_currency":"12"}`,
		`{"monthly_budget_currency":"US"}`,
	} {
		if rr := doReq(http.MethodPut, "/api/v1/settings/general", bad); rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for general %s, got %d %s", bad, rr.Code, rr.Body.String())
		}
	}

	// 3. Electricity settings validation
	for _, bad := range []string{
		`{"mode":"flat","flat_rate":-0.5,"currency":"CNY"}`,
		`{"mode":"tiered","flat_rate":0,"currency":"CNY","tiers":[{"up_to_kwh":100,"rate":-0.2}]}`,
		`{"mode":"tiered","flat_rate":0,"currency":"CNY","tiers":[{"up_to_kwh":-10,"rate":0.5}]}`,
	} {
		if rr := doReq(http.MethodPut, "/api/v1/settings/electricity", bad); rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for electricity %s, got %d %s", bad, rr.Code, rr.Body.String())
		}
	}

	// 4. Alert rules threshold validation
	for _, bad := range []string{
		`{"rules":[{"rule_type":"cloud_low_balance","enabled":true,"threshold_json":"{\"min_balance\":50,\"currency\":\"RTB\"}"}]}`,
		`{"rules":[{"rule_type":"ai_low_balance","enabled":true,"threshold_json":"{\"min_balance\":10,\"currency\":\"rtb\"}"}]}`,
		`{"rules":[{"rule_type":"cloud_low_balance","enabled":true,"threshold_json":"{\"min_balance\":-1}"}]}`,
		`{"rules":[{"rule_type":"vps_traffic_high","enabled":true,"threshold_json":"{\"percent\":-5}"}]}`,
		`{"rules":[{"rule_type":"expiry_reminder","enabled":true,"threshold_json":"{\"days\":[7,-1]}"}]}`,
		`{"rules":[{"rule_type":"sync_failure","enabled":true,"threshold_json":"{\"consecutive_failures\":0}"}]}`,
	} {
		if rr := doReq(http.MethodPut, "/api/v1/alerts/rules", bad); rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for alerts %s, got %d %s", bad, rr.Code, rr.Body.String())
		}
	}

	// 5. Bills & subscriptions reject RTB currency and negative amounts, and normalize bill amounts on PUT
	for _, bad := range []string{
		`{"name":"BadRTB","category":"vps","currency":"RTB","amount":10,"billing_cycle":"monthly"}`,
		`{"name":"NegAmt","category":"vps","currency":"USD","amount":-5,"billing_cycle":"monthly"}`,
	} {
		if rr := doReq(http.MethodPost, "/api/v1/subscriptions", bad); rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for subscription %s, got %d %s", bad, rr.Code, rr.Body.String())
		}
	}
	for _, bad := range []string{
		`{"title":"BadRTB","currency":"RTB","paid_amount":10}`,
		`{"title":"NegPaid","currency":"USD","paid_amount":-1}`,
		`{"title":"NegList","currency":"USD","list_amount":-1}`,
		`{"title":"NegDisc","currency":"USD","discount_amount":-1}`,
	} {
		if rr := doReq(http.MethodPost, "/api/v1/bills", bad); rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for bill %s, got %d %s", bad, rr.Code, rr.Body.String())
		}
	}
	createBillRR := doReq(http.MethodPost, "/api/v1/bills", `{"title":"NormalizeMe","currency":"CNY","paid_amount":80,"list_amount":100}`)
	if createBillRR.Code != http.StatusCreated {
		t.Fatalf("create bill failed: %d %s", createBillRR.Code, createBillRR.Body.String())
	}
	var createdBill db.Bill
	_ = json.Unmarshal(createBillRR.Body.Bytes(), &createdBill)
	updBillRR := doReq(http.MethodPut, "/api/v1/bills/"+createdBill.ID, `{"title":"NormalizeMe","currency":"CNY","list_amount":120,"discount_amount":30,"paid_amount":0}`)
	if updBillRR.Code != http.StatusOK {
		t.Fatalf("update bill failed: %d %s", updBillRR.Code, updBillRR.Body.String())
	}
	var updatedBill db.Bill
	_ = json.Unmarshal(updBillRR.Body.Bytes(), &updatedBill)
	if math.Abs(updatedBill.PaidAmount-90) > 1e-6 {
		t.Fatalf("expected normalized paid_amount=90 on PUT, got %+v", updatedBill)
	}

	// 6. Renewal ALWAYS rolls up current month even when update_default_amount=false
	now := time.Now().UTC()
	subRR := doReq(http.MethodPost, "/api/v1/subscriptions", fmt.Sprintf(`{"name":"RollupSub","category":"vps","currency":"CNY","amount":100,"billing_cycle":"monthly","next_renewal_date":%q,"status":"active"}`, now.Format("2006-01-02")))
	if subRR.Code != http.StatusCreated {
		t.Fatalf("create sub failed: %d %s", subRR.Code, subRR.Body.String())
	}
	var sub db.Subscription
	_ = json.Unmarshal(subRR.Body.Bytes(), &sub)
	renBad := doReq(http.MethodPost, "/api/v1/subscriptions/"+sub.ID+"/renew", `{"paid_amount":-5}`)
	if renBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for negative renew paid_amount, got %d", renBad.Code)
	}
	renRR := doReq(http.MethodPost, "/api/v1/subscriptions/"+sub.ID+"/renew", fmt.Sprintf(`{"paid_amount":40,"paid_date":%q,"update_default_amount":false}`, now.Format("2006-01-02")))
	if renRR.Code != http.StatusOK {
		t.Fatalf("renew failed: %d %s", renRR.Code, renRR.Body.String())
	}
	hist, _ := srv.Store.ListMonthlySpendHistory(ctx, u.ID, 2)
	if len(hist) == 0 || math.Abs(hist[len(hist)-1].FixedAmount-40) > 1e-6 {
		t.Fatalf("expected monthly history rolled up to discounted 40 CNY without update_default_amount, got %+v", hist)
	}

	// 7. Backup export separates display_currency, accounting_currency, and native monthly_budget, and scrubs secrets
	if rr := doReq(http.MethodPut, "/api/v1/settings/general", `{"display_currency":"RTB","accounting_currency":"CNY","monthly_budget":200,"monthly_budget_currency":"USD"}`); rr.Code != http.StatusOK {
		t.Fatalf("update general failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", `{"enabled":true,"provider":"openai","base_url":"","model":"gpt-4o-mini","api_key":"sk-super-secret-backup-check"}`); rr.Code != http.StatusOK {
		t.Fatalf("save llm failed: %d %s", rr.Code, rr.Body.String())
	}
	bakRR := doReq(http.MethodGet, "/api/v1/backup/export", "")
	if bakRR.Code != http.StatusOK {
		t.Fatalf("backup export failed: %d %s", bakRR.Code, bakRR.Body.String())
	}
	if strings.Contains(bakRR.Body.String(), "sk-super-secret-backup-check") {
		t.Fatalf("backup export leaked llm api_key!")
	}
	var bak map[string]any
	_ = json.Unmarshal(bakRR.Body.Bytes(), &bak)
	if bak["display_currency"] != "RTB" || bak["base_currency"] != "RTB" || bak["accounting_currency"] != "CNY" || bak["monthly_budget_currency"] != "USD" || bak["monthly_budget"] != float64(200) {
		t.Fatalf("unexpected backup currency fields: display=%v base=%v acct=%v budget=%v budget_cur=%v",
			bak["display_currency"], bak["base_currency"], bak["accounting_currency"], bak["monthly_budget"], bak["monthly_budget_currency"])
	}

	// 8. handleTestLLMSettings blocks sending stored key when existing.BaseURL is empty and target origin differs,
	//    and clears masked api_key when switching from source_id reuse to manual.
	testDiffHost := doReq(http.MethodPost, "/api/v1/settings/llm/test", `{"provider":"openai","base_url":"https://evil.example.com/v1","model":"gpt-4o-mini","api_key":""}`)
	if testDiffHost.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when sending stored key with empty existing BaseURL to different origin, got %d %s", testDiffHost.Code, testDiffHost.Body.String())
	}
	var seenAuth string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key"}`))
	}))
	defer mockLLM.Close()
	encSrc, _ := srv.Cipher.EncryptMap(map[string]string{"api_key": "sk-from-source-123"})
	ds := &db.DataSource{UserID: u.ID, Provider: "openai", Category: "ai", Name: "OA", Enabled: true, SecretsEnc: encSrc}
	if err := srv.Store.CreateDataSource(ctx, ds); err != nil {
		t.Fatalf("create source: %v", err)
	}
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":%q,"model":"gpt-4o-mini","source_id":%q}`, mockLLM.URL, ds.ID)); rr.Code != http.StatusOK {
		t.Fatalf("save llm source reuse failed: %d %s", rr.Code, rr.Body.String())
	}
	testMasked := doReq(http.MethodPost, "/api/v1/settings/llm/test", fmt.Sprintf(`{"provider":"openai","base_url":%q,"model":"gpt-4o-mini","source_id":"","api_key":"****-123"}`, mockLLM.URL))
	if testMasked.Code != http.StatusOK {
		t.Fatalf("expected 200 ok=false response, got %d %s", testMasked.Code, testMasked.Body.String())
	}
	if strings.Contains(seenAuth, "****") {
		t.Fatalf("handleTestLLMSettings forwarded literal masked API key upstream: %q", seenAuth)
	}

	// 9. Dashboard high_traffic_vps ignores uncollected VPS snapshots
	if rr := doReq(http.MethodPost, "/api/v1/subscriptions", `{"name":"UncollectedVPS","category":"vps","currency":"USD","amount":5,"billing_cycle":"monthly","traffic_quota_gb":1000,"status":"active"}`); rr.Code != http.StatusCreated {
		t.Fatalf("create uncollected vps failed: %d %s", rr.Code, rr.Body.String())
	}
	dashRR := doReq(http.MethodGet, "/api/v1/dashboard/overview", "")
	if dashRR.Code != http.StatusOK {
		t.Fatalf("dashboard overview failed: %d %s", dashRR.Code, dashRR.Body.String())
	}
	var dash struct {
		KPIs struct {
			HighTrafficVPS int `json:"high_traffic_vps"`
		} `json:"kpis"`
	}
	_ = json.Unmarshal(dashRR.Body.Bytes(), &dash)
	if dash.KPIs.HighTrafficVPS != 0 {
		t.Fatalf("expected high_traffic_vps=0 for uncollected VPS, got %d", dash.KPIs.HighTrafficVPS)
	}
}

func TestAIFeaturesDigestPromQLRenewalAndQA(t *testing.T) {
	ctx := context.Background()
	srv, handler := newTestServer(t)
	defer func() { _ = srv.Store.Close() }()

	// Setup admin
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", strings.NewReader(`{"username":"admin","password":"Password123!","base_currency":"CNY"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, r)
		return rr
	}

	// auth/status shows ai flags all false when unconfigured
	var statusOff struct {
		AI map[string]bool `json:"ai"`
	}
	_ = json.Unmarshal(doReq(http.MethodGet, "/api/v1/auth/status", "").Body.Bytes(), &statusOff)
	if statusOff.AI["ready"] || statusOff.AI["smart_entry"] || statusOff.AI["qa"] {
		t.Fatalf("expected all ai capability flags false when unconfigured, got %+v", statusOff.AI)
	}

	// Mock Prometheus server for metric discovery
	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/label/__name__/values" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","data":["hass_entity_power_w","node_cpu_seconds_total","unrelated_metric"]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer promSrv.Close()
	if rr := doReq(http.MethodPut, "/api/v1/settings/prometheus", fmt.Sprintf(`{"enabled":true,"url":%q,"auth_type":"none"}`, promSrv.URL)); rr.Code != http.StatusOK {
		t.Fatalf("save prometheus failed: %d %s", rr.Code, rr.Body.String())
	}

	// Mock webhook for digest push
	var webhookHits int
	var webhookBody string
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits++
		b, _ := io.ReadAll(r.Body)
		webhookBody = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	if rr := doReq(http.MethodPost, "/api/v1/notifications/channels", fmt.Sprintf(`{"name":"TestWH","type":"webhook","enabled":true,"config":{"url":%q}}`, whSrv.URL)); rr.Code != http.StatusCreated {
		t.Fatalf("create webhook failed: %d %s", rr.Code, rr.Body.String())
	}

	// Mock LLM server handling digest, promql, renewal, and qa
	var lastPromQLPrompt string
	var lastQAPrompt string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		var sys, user string
		for _, m := range payload.Messages {
			if m.Role == "system" {
				sys = m.Content
			} else if m.Role == "user" {
				user = m.Content
			}
		}
		var out string
		switch {
		case strings.Contains(sys, "digest writer"):
			out = "```json\n{\"title\":\"月度账单摘要\",\"body\":\"- 本月固定支出正常\",\"severity\":\"info\"}\n```"
		case strings.Contains(sys, "PromQL expert"):
			lastPromQLPrompt = user
			out = "```json\n{\"summary\":\"Generated power queries\",\"items\":[{\"goal\":\"power_30d\",\"expr\":\"sum(avg_over_time(hass_entity_power_w[30d])) * 720 / 1000\",\"explanation\":\"ok\",\"matched_metrics\":[\"hass_entity_power_w\"]},{\"goal\":\"power_ytd\",\"expr\":\"sum(max_over_time(hass_entity_energy_ytd_kwh[365d]))\",\"explanation\":\"ytd\"}]}\n```"
		case strings.Contains(sys, "renewal advisor"):
			out = "```json\n{\"verdict\":\"review\",\"headline\":\"Price jump detected\",\"summary\":\"Last bill had discount\",\"reasons\":[\"Paid 10 vs list 30\"],\"suggested_action\":\"Verify coupon\",\"estimated_annual_saving\":20}\n```"
		case strings.Contains(sys, "ledger Q&A"):
			lastQAPrompt = user
			out = "```json\n{\"answer\":\"今年总支出 ¥120.00\",\"key_metrics\":[{\"label\":\"今年实付\",\"value\":\"¥120.00\"}],\"suggested_nav\":{\"page\":\"subscriptions\",\"sub_tab\":\"bills\",\"category\":\"domain\",\"label\":\"查看账单\"}}\n```"
		default:
			out = "```json\n{\"summary\":\"fallback\"}\n```"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": out}}},
		})
	}))
	defer llmSrv.Close()

	// Configure LLM with scopes excluding cloud & ai
	llmBody := fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":%q,"model":"gpt-test","api_key":"sk-ai-all","smart_entry_enabled":true,"supports_vision":true,"insights_enabled":true,"digest_enabled":true,"digest_schedule":"monthly","digest_lang":"zh","renewal_advice_enabled":true,"promql_assist_enabled":true,"qa_enabled":true,"insights_scopes":{"subscriptions":true,"vps":true,"cloud":false,"ai":false,"electricity":false}}`, llmSrv.URL)
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", llmBody); rr.Code != http.StatusOK {
		t.Fatalf("save llm settings failed: %d %s", rr.Code, rr.Body.String())
	}

	// auth/status now reports all AI flags ready
	var statusOn struct {
		AI map[string]bool `json:"ai"`
	}
	_ = json.Unmarshal(doReq(http.MethodGet, "/api/v1/auth/status", "").Body.Bytes(), &statusOn)
	if !statusOn.AI["ready"] || !statusOn.AI["digest"] || !statusOn.AI["renewal_advice"] || !statusOn.AI["promql_assist"] || !statusOn.AI["qa"] {
		t.Fatalf("expected all ai flags true when enabled, got %+v", statusOn.AI)
	}

	// Create a domain subscription and bill with discount
	subRR := doReq(http.MethodPost, "/api/v1/subscriptions", `{"name":"homo.land","category":"domain","vendor":"spaceship","currency":"CNY","amount":30,"billing_cycle":"annual","next_renewal_date":"2027-01-10","status":"active"}`)
	if subRR.Code != http.StatusCreated {
		t.Fatalf("create sub failed: %d %s", subRR.Code, subRR.Body.String())
	}
	var createdSub db.Subscription
	_ = json.Unmarshal(subRR.Body.Bytes(), &createdSub)
	paidDate := time.Now().UTC().Format("2006-01-02")
	if rr := doReq(http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"subscription_id":%q,"title":"homo.land","category":"domain","currency":"CNY","list_amount":150,"discount_amount":30,"paid_amount":120,"paid_date":%q,"promo_note":"SAVE30"}`, createdSub.ID, paidDate)); rr.Code != http.StatusCreated {
		t.Fatalf("create bill failed: %d %s", rr.Code, rr.Body.String())
	}

	// 1. Manual digest send
	dgRR := doReq(http.MethodPost, "/api/v1/llm/digest/send", `{}`)
	if dgRR.Code != http.StatusOK {
		t.Fatalf("digest send failed: %d %s", dgRR.Code, dgRR.Body.String())
	}
	if webhookHits != 1 || !strings.Contains(webhookBody, "月度账单摘要") {
		t.Fatalf("expected webhook hit with digest title, hits=%d body=%s", webhookHits, webhookBody)
	}
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	logs, _ := srv.Store.ListAlertLogs(ctx, admin.ID, 10)
	foundDigestLog := false
	for _, l := range logs {
		if l.RuleType == "ai_digest" && l.Status == "sent" {
			foundDigestLog = true
		}
	}
	if !foundDigestLog {
		t.Fatalf("expected ai_digest sent entry in alert_logs, got %+v", logs)
	}

	// 2. PromQL assist discovers Prometheus metrics, falls back to saved current_exprs, and returns multi-item output
	if rr := doReq(http.MethodPut, "/api/v1/settings/power-source", `{"mode":"prometheus_fallback","promql_expr":"sum(increase(saved_ref_power_kwh[30d]))","static_watts":0}`); rr.Code != http.StatusOK {
		t.Fatalf("save power source failed: %d %s", rr.Code, rr.Body.String())
	}
	pqRR := doReq(http.MethodPost, "/api/v1/llm/promql-assist", `{"goal":"auto","context_tab":"power","description":"use hass_entity_power_w","lang":"zh"}`)
	if pqRR.Code != http.StatusOK {
		t.Fatalf("promql-assist failed: %d %s", pqRR.Code, pqRR.Body.String())
	}
	var pqResp struct {
		Summary string `json:"summary"`
		Items   []struct {
			Goal string `json:"goal"`
			Expr string `json:"expr"`
		} `json:"items"`
	}
	_ = json.Unmarshal(pqRR.Body.Bytes(), &pqResp)
	if len(pqResp.Items) != 2 || pqResp.Items[0].Goal != "power_30d" || pqResp.Items[1].Goal != "power_ytd" || !strings.Contains(pqResp.Items[0].Expr, "hass_entity_power_w") {
		t.Fatalf("expected multi-item PromQL response [power_30d power_ytd], got %+v", pqResp)
	}
	if !strings.Contains(lastPromQLPrompt, "hass_entity_power_w") || !strings.Contains(lastPromQLPrompt, "saved_ref_power_kwh") {
		t.Fatalf("expected discovered metric and saved current_exprs in promql prompt, got %s", lastPromQLPrompt)
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/promql-assist", `{"goal":"bogus_goal","description":"x"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid non-auto goal, got %d", rr.Code)
	}

	// 3. Renewal advice works for owned sub and 404s for unknown sub
	raRR := doReq(http.MethodPost, "/api/v1/llm/renewal-advice", fmt.Sprintf(`{"subscription_id":%q,"lang":"zh"}`, createdSub.ID))
	if raRR.Code != http.StatusOK {
		t.Fatalf("renewal-advice failed: %d %s", raRR.Code, raRR.Body.String())
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/renewal-advice", `{"subscription_id":"nonexistent-sub","lang":"zh"}`); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown sub, got %d", rr.Code)
	}

	// 4. Ledger Q&A includes exact YTD total (120) and omits excluded cloud/ai scopes
	qaRR := doReq(http.MethodPost, "/api/v1/llm/ask", `{"question":"今年花了多少","lang":"zh"}`)
	if qaRR.Code != http.StatusOK {
		t.Fatalf("ask failed: %d %s", qaRR.Code, qaRR.Body.String())
	}
	if !strings.Contains(lastQAPrompt, `"total_paid":120`) || strings.Contains(lastQAPrompt, `"cloud_accounts"`) || strings.Contains(lastQAPrompt, `"ai_accounts"`) {
		t.Fatalf("unexpected QA prompt scoping/totals: %s", lastQAPrompt)
	}

	// Disabled toggles reject requests with 400
	disableBody := fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":%q,"model":"gpt-test","smart_entry_enabled":true,"supports_vision":true,"insights_enabled":true,"digest_enabled":false,"renewal_advice_enabled":false,"promql_assist_enabled":false,"qa_enabled":false,"insights_scopes":{"subscriptions":true,"vps":false,"cloud":false,"ai":false,"electricity":false}}`, llmSrv.URL)
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", disableBody); rr.Code != http.StatusOK {
		t.Fatalf("disable ai toggles failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/promql-assist", `{"goal":"power_30d","description":"x"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when promql_assist disabled, got %d", rr.Code)
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/renewal-advice", fmt.Sprintf(`{"subscription_id":%q}`, createdSub.ID)); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when renewal_advice disabled, got %d", rr.Code)
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/ask", `{"question":"hi"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when qa disabled, got %d", rr.Code)
	}
}

func TestScheduledCostInsightsPeriodAndBackoff(t *testing.T) {
	ctx := context.Background()
	srv, handler := newTestServer(t)
	defer func() { _ = srv.Store.Close() }()

	if w := httptest.NewRecorder(); true {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"strongpassword123"}`))
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
		}
	}
	loginW := httptest.NewRecorder()
	handler.ServeHTTP(loginW, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"admin","password":"strongpassword123"}`)))
	if loginW.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginW.Code, loginW.Body.String())
	}
	cookies := loginW.Result().Cookies()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		for _, c := range cookies {
			req.AddCookie(c)
		}
		handler.ServeHTTP(w, req)
		return w
	}

	admin, err := srv.Store.GetUserByUsername(ctx, "admin")
	if err != nil || admin == nil {
		t.Fatalf("get admin failed: %v", err)
	}

	var failLLM atomic.Bool
	var llmCalls atomic.Int64
	var llmMu sync.Mutex
	var lastPrompt string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		if failLLM.Load() {
			http.Error(w, "upstream failure", http.StatusInternalServerError)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		llmMu.Lock()
		lastPrompt = string(raw)
		llmMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": "```json\n{\"summary\":\"Periodic check OK\",\"health_score\":88,\"potential_monthly_saving\":0,\"recommendations\":[]}\n```"}},
			},
		})
	}))
	defer llmSrv.Close()

	// 1. Save manual schedule & verify GET /api/v1/llm/insights returns insights_schedule
	saveManual := fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":%q,"model":"gpt-test","api_key":"sk-sched","insights_enabled":true,"insights_schedule":"manual","insights_lang":"zh","insights_scopes":{"subscriptions":true,"vps":false,"cloud":false,"ai":false,"electricity":false}}`, llmSrv.URL)
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", saveManual); rr.Code != http.StatusOK {
		t.Fatalf("save manual llm settings failed: %d %s", rr.Code, rr.Body.String())
	}
	var getManual struct {
		InsightsSchedule string `json:"insights_schedule"`
	}
	_ = json.Unmarshal(doReq(http.MethodGet, "/api/v1/llm/insights", "").Body.Bytes(), &getManual)
	if getManual.InsightsSchedule != "manual" {
		t.Fatalf("expected insights_schedule=manual, got %q", getManual.InsightsSchedule)
	}
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC) // Tuesday of 2026-W53
	cfg := srv.GetLLMConfig(ctx, admin.ID)
	if srv.isInsightsDue(ctx, admin.ID, cfg, now) {
		t.Fatalf("expected isInsightsDue=false for manual schedule")
	}

	// 2. Weekly schedule runs once per ISO week
	saveWeekly := fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":%q,"model":"gpt-test","insights_enabled":true,"insights_schedule":"weekly","insights_lang":"en","insights_scopes":{"subscriptions":true,"vps":false,"cloud":false,"ai":false,"electricity":false}}`, llmSrv.URL)
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", saveWeekly); rr.Code != http.StatusOK {
		t.Fatalf("save weekly llm settings failed: %d %s", rr.Code, rr.Body.String())
	}
	cfg = srv.GetLLMConfig(ctx, admin.ID)
	if cfg.InsightsSchedule != "weekly" || cfg.InsightsLang != "en" {
		t.Fatalf("unexpected weekly cfg: sched=%q lang=%q", cfg.InsightsSchedule, cfg.InsightsLang)
	}
	if !srv.isInsightsDue(ctx, admin.ID, cfg, now) {
		t.Fatalf("expected isInsightsDue=true when no report exists for weekly schedule")
	}
	report, err := srv.RunScheduledCostInsights(ctx, admin.ID, cfg, now)
	if err != nil {
		t.Fatalf("RunScheduledCostInsights weekly failed: %v", err)
	}
	llmMu.Lock()
	gotLastPrompt := lastPrompt
	llmMu.Unlock()
	if report.Language != "en" || llmCalls.Load() != 1 || !strings.Contains(gotLastPrompt, "English") {
		t.Fatalf("expected English report on first scheduled run, report=%+v calls=%d", report, llmCalls.Load())
	}
	if srv.isInsightsDue(ctx, admin.ID, cfg, now.Add(48*time.Hour)) {
		t.Fatalf("expected isInsightsDue=false within same ISO week")
	}
	if !srv.isInsightsDue(ctx, admin.ID, cfg, now.Add(7*24*time.Hour)) {
		t.Fatalf("expected isInsightsDue=true in next ISO week")
	}

	// 3. Daily & monthly boundaries
	cfgDaily := cfg
	cfgDaily.InsightsSchedule = "daily"
	if srv.isInsightsDue(ctx, admin.ID, cfgDaily, now.Add(2*time.Hour)) {
		t.Fatalf("expected daily isInsightsDue=false on same UTC day")
	}
	if !srv.isInsightsDue(ctx, admin.ID, cfgDaily, now.Add(24*time.Hour)) {
		t.Fatalf("expected daily isInsightsDue=true on next UTC day")
	}
	cfgMonthly := cfg
	cfgMonthly.InsightsSchedule = "monthly"
	if srv.isInsightsDue(ctx, admin.ID, cfgMonthly, now.Add(24*time.Hour)) {
		t.Fatalf("expected monthly isInsightsDue=false in same UTC month (2026-12)")
	}
	if !srv.isInsightsDue(ctx, admin.ID, cfgMonthly, time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("expected monthly isInsightsDue=true in next UTC month (2027-01)")
	}

	// 4. Upstream error triggers 1-hour retry backoff; saving settings clears backoff
	failLLM.Store(true)
	nextWeek := now.Add(7 * 24 * time.Hour)
	if _, err := srv.RunScheduledCostInsights(ctx, admin.ID, cfg, nextWeek); err == nil {
		t.Fatalf("expected error on upstream 500")
	}
	if srv.isInsightsDue(ctx, admin.ID, cfg, nextWeek.Add(10*time.Minute)) {
		t.Fatalf("expected isInsightsDue=false during 1h retry backoff")
	}
	if !srv.isInsightsDue(ctx, admin.ID, cfg, nextWeek.Add(61*time.Minute)) {
		t.Fatalf("expected isInsightsDue=true after 1h retry backoff expires")
	}
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", saveWeekly); rr.Code != http.StatusOK {
		t.Fatalf("re-save llm settings failed: %d %s", rr.Code, rr.Body.String())
	}
	if !srv.isInsightsDue(ctx, admin.ID, cfg, nextWeek.Add(10*time.Minute)) {
		t.Fatalf("expected saving llm settings to clear insights retry backoff")
	}
}

func TestPrometheusQueryTestAllGoals(t *testing.T) {
	ctx := context.Background()
	srv, handler := newTestServer(t)
	defer func() { _ = srv.Store.Close() }()

	wSetup := httptest.NewRecorder()
	handler.ServeHTTP(wSetup, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"strongpassword123","base_currency":"CNY"}`)))
	if wSetup.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", wSetup.Code, wSetup.Body.String())
	}
	wLogin := httptest.NewRecorder()
	handler.ServeHTTP(wLogin, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"admin","password":"strongpassword123"}`)))
	cookies := wLogin.Result().Cookies()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		for _, c := range cookies {
			req.AddCookie(c)
		}
		handler.ServeHTTP(w, req)
		return w
	}

	var promMu sync.Mutex
	var lastQuery string
	var emptyMode atomic.Bool
	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		promMu.Lock()
		lastQuery = q
		promMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if emptyMode.Load() {
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
			return
		}
		switch {
		case strings.Contains(q, "ha_energy"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"200.5"]}]}}`))
		case strings.Contains(q, "sgcc_year"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"scalar","result":[1735000000,"3210.4"]}}`))
		case strings.Contains(q, "tx_bytes"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"10737418240"]}]}}`))
		case strings.Contains(q, "cpu_usage"):
			// Deliberately > 100 to verify no clamping on query-test
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"123.45"]}]}}`))
		default:
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"1"]}]}}`))
		}
	}))
	defer promSrv.Close()

	// Save Prometheus & electricity tariff & an active VPS subscription with prometheus_node
	if rr := doReq(http.MethodPut, "/api/v1/settings/electricity", `{"mode":"flat","currency":"CNY","flat_rate":0.5}`); rr.Code != http.StatusOK {
		t.Fatalf("save electricity failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPut, "/api/v1/settings/prometheus", fmt.Sprintf(`{"enabled":true,"url":%q,"auth_type":"bearer","bearer_token":"secret-prom-tok"}`, promSrv.URL)); rr.Code != http.StatusOK {
		t.Fatalf("save prometheus failed: %d %s", rr.Code, rr.Body.String())
	}
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if err := srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID:          admin.ID,
		Name:            "Tokyo VPS",
		Category:        "vps",
		Vendor:          "dmit",
		Currency:        "USD",
		Amount:          10,
		BillingCycle:    "monthly",
		NextRenewalDate: "2027-01-15",
		Status:          "active",
		PrometheusNode:  "jp-tyo-01",
	}); err != nil {
		t.Fatalf("create vps sub failed: %v", err)
	}

	// 1. power_30d returns kWh + estimated cost
	var rPower struct {
		OK            bool    `json:"ok"`
		HasSample     bool    `json:"has_sample"`
		SampleKWh     float64 `json:"sample_kwh"`
		EstimatedCost float64 `json:"estimated_cost"`
		Unit          string  `json:"unit"`
	}
	rr := doReq(http.MethodPost, "/api/v1/settings/prometheus/query-test", `{"goal":"power_30d","expr":"sum(increase(ha_energy[30d]))"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("power_30d test failed: %d %s", rr.Code, rr.Body.String())
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &rPower)
	if !rPower.OK || !rPower.HasSample || rPower.Unit != "kWh" || math.Abs(rPower.SampleKWh-200.5) > 0.01 || rPower.EstimatedCost <= 0 {
		t.Fatalf("unexpected power_30d response: %+v", rPower)
	}

	// 2. power_ytd supports scalar response
	var rYTD struct {
		OK        bool    `json:"ok"`
		HasSample bool    `json:"has_sample"`
		SampleKWh float64 `json:"sample_kwh"`
	}
	_ = json.Unmarshal(doReq(http.MethodPost, "/api/v1/settings/prometheus/query-test", `{"goal":"power_ytd","expr":"sgcc_year_kwh"}`).Body.Bytes(), &rYTD)
	if !rYTD.OK || !rYTD.HasSample || math.Abs(rYTD.SampleKWh-3210.4) > 0.01 {
		t.Fatalf("unexpected power_ytd response: %+v", rYTD)
	}

	// 3. vps_tx auto-picks subscription node & defaults window to 30d
	var rTX struct {
		OK           bool    `json:"ok"`
		HasSample    bool    `json:"has_sample"`
		RawValue     float64 `json:"raw_value"`
		SampleGB     float64 `json:"sample_gb"`
		TestedNode   string  `json:"tested_node"`
		TestedWindow string  `json:"tested_window"`
	}
	_ = json.Unmarshal(doReq(http.MethodPost, "/api/v1/settings/prometheus/query-test", `{"goal":"vps_tx","expr":"tx_bytes{instance=~\"{{node}}.*\"}[{{window}}]"}`).Body.Bytes(), &rTX)
	promMu.Lock()
	gotLastQuery := lastQuery
	promMu.Unlock()
	if !rTX.OK || !rTX.HasSample || rTX.TestedNode != "jp-tyo-01" || rTX.TestedWindow != "30d" || math.Abs(rTX.SampleGB-10.0) > 0.01 || !strings.Contains(gotLastQuery, "jp-tyo-01") || !strings.Contains(gotLastQuery, "[30d]") {
		t.Fatalf("unexpected vps_tx response: %+v lastQuery=%q", rTX, gotLastQuery)
	}

	// 4. node_cpu uses explicit node override and stays unclamped
	var rCPU struct {
		OK         bool    `json:"ok"`
		HasSample  bool    `json:"has_sample"`
		SamplePct  float64 `json:"sample_pct"`
		TestedNode string  `json:"tested_node"`
	}
	_ = json.Unmarshal(doReq(http.MethodPost, "/api/v1/settings/prometheus/query-test", `{"goal":"node_cpu","node":"custom-01","expr":"cpu_usage{instance=\"{{node}}\"}"}`).Body.Bytes(), &rCPU)
	if !rCPU.OK || !rCPU.HasSample || rCPU.TestedNode != "custom-01" || math.Abs(rCPU.SamplePct-123.45) > 0.01 {
		t.Fatalf("expected unclamped node_cpu 123.45 on custom-01, got %+v", rCPU)
	}

	// 5. Empty vector returns ok=true, has_sample=false
	emptyMode.Store(true)
	var rEmpty struct {
		OK        bool `json:"ok"`
		HasSample bool `json:"has_sample"`
	}
	_ = json.Unmarshal(doReq(http.MethodPost, "/api/v1/settings/prometheus/query-test", `{"goal":"power_30d","expr":"ha_energy"}`).Body.Bytes(), &rEmpty)
	if !rEmpty.OK || rEmpty.HasSample {
		t.Fatalf("expected ok=true has_sample=false on empty vector, got %+v", rEmpty)
	}

	// 6. Cross-origin override with masked/empty secret is rejected with 400
	if rr := doReq(http.MethodPost, "/api/v1/settings/prometheus/query-test", `{"goal":"power_30d","expr":"ha_energy","prometheus":{"url":"http://evil.example:9090","auth_type":"bearer","bearer_token":""}}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on cross-origin secret reuse, got %d %s", rr.Code, rr.Body.String())
	}

	// 7. Invalid goal returns 400
	if rr := doReq(http.MethodPost, "/api/v1/settings/prometheus/query-test", `{"goal":"unknown","expr":"up"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid goal, got %d %s", rr.Code, rr.Body.String())
	}
}

func TestAIHardeningScopesBoundsRedactionAndBackoff(t *testing.T) {
	ctx := context.Background()
	srv, handler := newTestServer(t)
	defer func() { _ = srv.Store.Close() }()

	// 1. Demo seed sets InsightsSchedule=manual so DEMO_MODE never calls out on a schedule
	if err := srv.SeedDemoData(ctx); err != nil {
		t.Fatalf("SeedDemoData failed: %v", err)
	}
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	demoCfg := srv.GetLLMConfig(ctx, admin.ID)
	if demoCfg.InsightsSchedule != "manual" {
		t.Fatalf("expected demo InsightsSchedule=manual, got %q", demoCfg.InsightsSchedule)
	}

	// Authenticate as seeded demo admin (fresh password via store not needed — use fresh server below)
	srv2, handler2 := newTestServer(t)
	defer func() { _ = srv2.Store.Close() }()
	wSetup := httptest.NewRecorder()
	handler2.ServeHTTP(wSetup, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", strings.NewReader(`{"username":"admin","password":"Password123!","base_currency":"CNY"}`)))
	if wSetup.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", wSetup.Code, wSetup.Body.String())
	}
	cookies := wSetup.Result().Cookies()
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rr := httptest.NewRecorder()
		handler2.ServeHTTP(rr, req)
		return rr
	}
	u, _ := srv2.Store.GetUserByUsername(ctx, "admin")

	var failLLM atomic.Bool
	var llmMu sync.Mutex
	var lastPromQLUser string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failLLM.Load() {
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		var sys, user string
		for _, m := range payload.Messages {
			if m.Role == "system" {
				sys = m.Content
			} else if m.Role == "user" {
				user = m.Content
			}
		}
		var out string
		if strings.Contains(sys, "PromQL expert") {
			llmMu.Lock()
			lastPromQLUser = user
			llmMu.Unlock()
			out = "```json\n{\"items\":[{\"goal\":\"power_30d\",\"expr\":\"sum(increase(ha_kwh[30d]))\",\"explanation\":\"ok\"}]}\n```"
		} else {
			out = "```json\n{\"title\":\"Digest\",\"body\":\"- OK\",\"severity\":\"info\"}\n```"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": out}}},
		})
	}))
	defer llmSrv.Close()

	// Save Prometheus with a bearer secret & LLM with electricity-only scope
	if rr := doReq(http.MethodPut, "/api/v1/settings/prometheus", `{"enabled":false,"url":"http://prom.local:9090","auth_type":"bearer","bearer_token":"prom-super-secret-token"}`); rr.Code != http.StatusOK {
		t.Fatalf("save prom failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":%q,"model":"gpt-test","api_key":"sk-hard","promql_assist_enabled":true,"qa_enabled":true,"digest_enabled":true,"digest_schedule":"weekly","insights_scopes":{"subscriptions":false,"vps":false,"cloud":false,"ai":false,"electricity":true}}`, llmSrv.URL)); rr.Code != http.StatusOK {
		t.Fatalf("save llm failed: %d %s", rr.Code, rr.Body.String())
	}

	// 2. PromQL input bounds, unknown current_exprs key dropped, and bearer secret redacted
	if rr := doReq(http.MethodPost, "/api/v1/llm/promql-assist", fmt.Sprintf(`{"description":%q}`, strings.Repeat("a", 1001))); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >1000 rune description, got %d", rr.Code)
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/promql-assist", fmt.Sprintf(`{"last_error":%q}`, strings.Repeat("e", 2001))); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >2000 rune last_error, got %d", rr.Code)
	}
	pqRR := doReq(http.MethodPost, "/api/v1/llm/promql-assist", `{"goal":"power_30d","description":"fix auth","last_error":"401 with token prom-super-secret-token","current_exprs":{"bogus_key":"should_drop","power_30d":"sum(ha_kwh{token=\"prom-super-secret-token\"})"}}`)
	if pqRR.Code != http.StatusOK {
		t.Fatalf("promql assist failed: %d %s", pqRR.Code, pqRR.Body.String())
	}
	llmMu.Lock()
	gotPromQLUser := lastPromQLUser
	llmMu.Unlock()
	if strings.Contains(gotPromQLUser, "prom-super-secret-token") || !strings.Contains(gotPromQLUser, "[REDACTED]") || strings.Contains(gotPromQLUser, "bogus_key") || !strings.Contains(gotPromQLUser, `ha_kwh{token=\"[REDACTED]\"}`) {
		t.Fatalf("expected prom secret redacted in last_error and current_exprs and bogus_key dropped, got: %s", gotPromQLUser)
	}

	// 3. buildLedgerQAContext with subscriptions=false & electricity=true populates BOTH YTD and PrevYear
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	_ = srv2.Store.CreateBill(ctx, &db.Bill{UserID: u.ID, Title: "2026 Elec", Category: "electricity", Currency: "CNY", PaidAmount: 100, ListAmount: 100, BaseAmount: 100, BaseCurrency: "CNY", FXRate: 1, PaidDate: "2026-06-15"})
	_ = srv2.Store.CreateBill(ctx, &db.Bill{UserID: u.ID, Title: "2025 Elec", Category: "electricity", Currency: "CNY", PaidAmount: 250, ListAmount: 250, BaseAmount: 250, BaseCurrency: "CNY", FXRate: 1, PaidDate: "2025-06-15"})
	_ = srv2.Store.CreateBill(ctx, &db.Bill{UserID: u.ID, Title: "2025 SaaS", Category: "saas", Currency: "CNY", PaidAmount: 99, ListAmount: 99, BaseAmount: 99, BaseCurrency: "CNY", FXRate: 1, PaidDate: "2025-06-15"})
	elecOnly := llm.InsightsScopes{Electricity: true}
	qCtx := srv2.buildLedgerQAContext(ctx, u.ID, now, elecOnly)
	if qCtx.YTD == nil || qCtx.YTD.TotalPaid != 100 || qCtx.PrevYear == nil || qCtx.PrevYear.TotalPaid != 250 || len(qCtx.RecentBills) != 2 {
		t.Fatalf("unexpected electricity-only QA context: ytd=%+v prev=%+v bills=%+v", qCtx.YTD, qCtx.PrevYear, qCtx.RecentBills)
	}

	// 3b. Cross-origin secret reuse guards on PUT settings/prometheus & settings/llm,
	//     switching prometheus auth_type=none clears secrets cleanly, and negative static_watts -> 400
	if rr := doReq(http.MethodPut, "/api/v1/settings/prometheus", `{"enabled":false,"url":"http://other.example:9090","auth_type":"bearer","bearer_token":""}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on PUT prometheus cross-origin secret reuse, got %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", `{"enabled":true,"provider":"openai","base_url":"https://evil.example/v1","model":"gpt-test","api_key":""}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on PUT llm cross-origin secret reuse, got %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPut, "/api/v1/settings/power-source", `{"mode":"static","static_watts":-10}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on negative static_watts, got %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPut, "/api/v1/settings/prometheus", `{"enabled":false,"url":"http://other.example:9090","auth_type":"none"}`); rr.Code != http.StatusOK {
		t.Fatalf("expected 200 switching prometheus auth_type=none to another host, got %d %s", rr.Code, rr.Body.String())
	}
	if cleared := srv2.GetPrometheusConfig(ctx, u.ID); cleared.BearerToken != "" || cleared.Password != "" {
		t.Fatalf("expected prometheus secrets cleared when switching auth_type=none, got %+v", cleared)
	}

	// 4. handleLLMAsk rejects empty scopes with 400
	if err := srv2.Store.SetUserSetting(ctx, u.ID, "llm_config", fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":%q,"model":"gpt-test","qa_enabled":true,"insights_scopes":{"subscriptions":false,"vps":false,"cloud":false,"ai":false,"electricity":false}}`, llmSrv.URL), false); err != nil {
		t.Fatalf("set empty scopes failed: %v", err)
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/ask", `{"question":"hello"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on /api/v1/llm/ask with empty scopes, got %d %s", rr.Code, rr.Body.String())
	}

	// 5. Scheduled digest sets 1h backoff on upstream failure and clears it on success
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	if rr := doReq(http.MethodPost, "/api/v1/notifications/channels", fmt.Sprintf(`{"name":"WH","type":"webhook","enabled":true,"config":{"url":%q}}`, whSrv.URL)); rr.Code != http.StatusCreated {
		t.Fatalf("create wh failed: %d %s", rr.Code, rr.Body.String())
	}
	if err := srv2.Store.SetUserSetting(ctx, u.ID, "llm_config", fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":%q,"model":"gpt-test","digest_enabled":true,"digest_schedule":"weekly","insights_scopes":{"subscriptions":false,"vps":false,"cloud":false,"ai":false,"electricity":true}}`, llmSrv.URL), false); err != nil {
		t.Fatalf("set digest cfg failed: %v", err)
	}
	monday := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	failLLM.Store(true)
	if _, _, err := srv2.SendAIDigest(ctx, u.ID, monday, false); err == nil {
		t.Fatalf("expected scheduled digest failure on 502")
	}
	if srv2.isDigestDue(ctx, u.ID, "weekly", monday.Add(10*time.Minute)) {
		t.Fatalf("expected isDigestDue=false during 1h retry backoff")
	}
	if !srv2.isDigestDue(ctx, u.ID, "weekly", monday.Add(61*time.Minute)) {
		t.Fatalf("expected isDigestDue=true after 1h retry backoff expires")
	}
	failLLM.Store(false)
	if _, sent, err := srv2.SendAIDigest(ctx, u.ID, monday.Add(61*time.Minute), false); err != nil || sent != 1 {
		t.Fatalf("expected scheduled digest success after backoff, sent=%d err=%v", sent, err)
	}
	if srv2.isDigestDue(ctx, u.ID, "weekly", monday.Add(2*time.Hour)) {
		t.Fatalf("expected isDigestDue=false after digest sent in same ISO week")
	}
	_ = handler
}

func TestEnrichedLLMContextsAndElectricityTiers(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	wSetup := httptest.NewRecorder()
	handler.ServeHTTP(wSetup, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"strongpassword123","base_currency":"CNY"}`)))
	if wSetup.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", wSetup.Code, wSetup.Body.String())
	}
	cookies := wSetup.Result().Cookies()
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		handler.ServeHTTP(w, req)
		return w
	}
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	// Annual tiered electricity with unsorted tiers + baseline + historical bills
	if rr := doReq(http.MethodPut, "/api/v1/settings/electricity", `{"mode":"tiered","tier_cycle":"annual","currency":"CNY","tiers":[{"up_to_kwh":0,"rate":0.9},{"up_to_kwh":5000,"rate":0.65},{"up_to_kwh":2000,"rate":0.6}],"ytd_base_kwh":4200,"ytd_base_year":2026,"ytd_base_month":10}`); rr.Code != http.StatusOK {
		t.Fatalf("save electricity failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPut, "/api/v1/settings/power-source", `{"mode":"static","static_watts":500}`); rr.Code != http.StatusOK {
		t.Fatalf("save power source failed: %d %s", rr.Code, rr.Body.String())
	}
	// Nov 2026 bill (300 kWh) -> priorYTD = 4200 + 300 = 4500; static 500W = 360 kWh -> total 4860, remaining to 5000 = 140 @ next rate 0.9
	_ = srv.Store.CreateBill(ctx, &db.Bill{UserID: admin.ID, Title: "Nov Power", Vendor: "State Grid", Category: "electricity", PaidDate: "2026-11-15", PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", PaidAmount: 195, ListAmount: 195, BaseAmount: 195, BaseCurrency: "CNY", FXRate: 1, Currency: "CNY", UsageKWh: 300})
	_ = srv.Store.CreateBill(ctx, &db.Bill{UserID: admin.ID, Title: "2025 Dec Power", Vendor: "State Grid", Category: "electricity", PaidDate: "2025-12-15", PaidAmount: 210, ListAmount: 210, BaseAmount: 210, BaseCurrency: "CNY", FXRate: 1, Currency: "CNY", UsageKWh: 350})

	// VPS with tags, traffic, promo cliff bill, and private fields that must NOT leak
	vpsSub := &db.Subscription{
		UserID: admin.ID, Name: "Tokyo Relay", Category: "vps", Vendor: "dmit",
		Currency: "USD", Amount: 20, BillingCycle: "monthly", Status: "active",
		NextRenewalDate: "2027-01-15", Tags: []string{"proxy", "edge"},
		TrafficQuotaGB: 1000, TrafficResetDay: 5, TrafficMode: "both",
		LinkedEntity: "secret-vps-uuid", PrometheusNode: "priv-node-10-0-0-5",
		Notes: "SECRET-VPS-NOTE", ExternalRef: "source:priv-src:vf:9",
	}
	_ = srv.Store.CreateSubscription(ctx, vpsSub)
	_ = srv.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: admin.ID, SubscriptionID: vpsSub.ID, NodeName: "priv-node-10-0-0-5",
		UsedGB: 180, QuotaGB: 1000, PercentUsed: 18, PeriodStart: "2026-12-05", PeriodEnd: "2027-01-04",
		SyncedAt: "2026-12-28T00:00:00Z",
	})
	_ = srv.Store.CreateBill(ctx, &db.Bill{
		UserID: admin.ID, SubscriptionID: vpsSub.ID, Title: "Tokyo Relay Promo", Vendor: "dmit",
		Category: "vps", PaidDate: "2026-12-15", PeriodStart: "2026-12-15", PeriodEnd: "2027-01-15",
		ListAmount: 20, DiscountAmount: 10, PaidAmount: 10, Currency: "USD",
		BaseAmount: 72, BaseCurrency: "CNY", FXRate: 7.2, PromoNote: "HALF50", Notes: "SECRET-BILL-NOTE",
	})
	// Peer VPS & domain with EPP status
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: admin.ID, Name: "Backup EU", Category: "vps", Vendor: "hetzner",
		Currency: "EUR", Amount: 5, BillingCycle: "monthly", Status: "active", Tags: []string{"backup"},
	})
	domSub := &db.Subscription{
		UserID: admin.ID, Name: "tea.example", Category: "domain", Vendor: "spaceship",
		Currency: "USD", Amount: 10, BillingCycle: "annual", Status: "active",
		LinkedEntity: "tea.example", NextRenewalDate: "2027-06-01",
	}
	_ = srv.Store.CreateSubscription(ctx, domSub)
	_ = srv.Store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID: admin.ID, Domain: "tea.example", Registrar: "spaceship", ExpiresAt: "2027-06-01T00:00:00Z",
		AutoRenew: true, SourceType: "spaceship", StatusJSON: `["clientTransferProhibited"]`, SyncedAt: "2026-12-28T00:00:00Z",
	})

	// Cloud snapshot (balance_supported=false + private account_id that must NOT leak) & AI snapshot (usage_only=true)
	_ = srv.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: admin.ID, SourceID: "ct-1", Provider: "ctyun", AccountName: "CTYun Main",
		Balance: 0, CreditsApplied: 15, MTDSpend: 80, Currency: "CNY",
		ServicesJSON: `[{"service":"ECS","amount":80,"currency":"CNY"}]`,
		ExtraJSON:    `{"balance_supported":false,"account_id":"SECRET_ACCT_ID_777"}`,
		SyncedAt:     "2026-12-28T00:00:00Z",
	})
	_ = srv.Store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: admin.ID, SourceID: "oa-1", Provider: "openai", AccountName: "OpenAI Org",
		RemainingBalance: 0, TotalUsage: 18.6, Currency: "USD",
		ExtraJSON: `{"usage_only":true}`, SyncedAt: "2026-12-28T00:00:00Z",
	})

	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)

	// 1. Electricity-only InsightsSnapshot includes full tier definitions, breakdown, and historical bills
	elecSnap := srv.buildInsightsSnapshot(ctx, admin.ID, now, llm.InsightsScopes{Electricity: true})
	if elecSnap.Electricity == nil || elecSnap.Electricity.TariffMode != "tiered" || elecSnap.Electricity.TierCycle != "annual" || elecSnap.Electricity.PowerSourceMode != "static" {
		t.Fatalf("missing electricity tariff metadata: %+v", elecSnap.Electricity)
	}
	if len(elecSnap.Electricity.Tiers) != 3 || elecSnap.Electricity.Tiers[0].UpToKWh != 2000 || elecSnap.Electricity.Tiers[1].UpToKWh != 5000 || elecSnap.Electricity.Tiers[2].UpToKWh != 0 {
		t.Fatalf("expected sorted tiers [2000,5000,0], got %+v", elecSnap.Electricity.Tiers)
	}
	if math.Abs(elecSnap.Electricity.PriorYTDKWh-4500) > 0.01 || math.Abs(elecSnap.Electricity.CurrentYTDTotalKWh-4860) > 0.01 || math.Abs(elecSnap.Electricity.RemainingToNextTierKWh-140) > 0.01 || elecSnap.Electricity.NextTierRate != 0.9 {
		t.Fatalf("unexpected annual tier proximity math: %+v", elecSnap.Electricity)
	}
	if len(elecSnap.Electricity.CurrentBreakdown) != 1 || math.Abs(elecSnap.Electricity.YTDUsageKWh-300) > 0.01 || math.Abs(elecSnap.Electricity.PrevYearUsageKWh-350) > 0.01 || len(elecSnap.Electricity.RecentBills) != 2 {
		t.Fatalf("unexpected electricity breakdown/history: %+v", elecSnap.Electricity)
	}

	// 2. Full InsightsSnapshot populates enriched fields and leaks ZERO secrets/internal fields
	fullSnap := srv.buildInsightsSnapshot(ctx, admin.ID, now, llm.DefaultInsightsScopes())
	rawFull, _ := json.Marshal(fullSnap)
	fullStr := string(rawFull)
	for _, secret := range []string{"secret-vps-uuid", "priv-node-10-0-0-5", "SECRET-VPS-NOTE", "SECRET-BILL-NOTE", "source:priv-src", "SECRET_ACCT_ID_777", vpsSub.ID} {
		if strings.Contains(fullStr, secret) {
			t.Fatalf("full InsightsSnapshot leaked sensitive value %q", secret)
		}
	}
	if len(fullSnap.VPSTraffic) != 1 || fullSnap.VPSTraffic[0].PeriodStart == "" || len(fullSnap.VPSTraffic[0].Tags) != 2 {
		t.Fatalf("expected VPS cycle window and tags, got %+v", fullSnap.VPSTraffic)
	}
	if len(fullSnap.Domains) != 1 || len(fullSnap.Domains[0].Status) != 1 || len(fullSnap.RecentBills) != 1 {
		t.Fatalf("expected enriched domains and recent_bills, got doms=%+v bills=%+v", fullSnap.Domains, fullSnap.RecentBills)
	}
	var foundPromoSub bool
	for _, sItem := range fullSnap.Subscriptions {
		if sItem.Name == "Tokyo Relay" && sItem.DiscountedActive && sItem.LastPromoNote == "HALF50" && sItem.RegularMonthlyCost > sItem.MonthlyCost {
			foundPromoSub = true
		}
	}
	if !foundPromoSub {
		t.Fatalf("expected promo cliff metadata on Tokyo Relay, got %+v", fullSnap.Subscriptions)
	}
	if len(fullSnap.CloudAccounts) != 1 || fullSnap.CloudAccounts[0].BalanceSupported == nil || *fullSnap.CloudAccounts[0].BalanceSupported || fullSnap.CloudAccounts[0].CreditsApplied != 15 {
		t.Fatalf("expected enriched cloud account metadata, got %+v", fullSnap.CloudAccounts)
	}
	if len(fullSnap.AIAccounts) != 1 || !fullSnap.AIAccounts[0].UsageOnly {
		t.Fatalf("expected usage_only=true on OpenAI account, got %+v", fullSnap.AIAccounts)
	}

	// 3. Q&A context mirrors enriched electricity tiers & history
	qaCtx := srv.buildLedgerQAContext(ctx, admin.ID, now, llm.InsightsScopes{Electricity: true})
	if qaCtx.Electricity == nil || len(qaCtx.Electricity.Tiers) != 3 || len(qaCtx.Electricity.RecentBills) != 2 || math.Abs(qaCtx.Electricity.RemainingToNextTierKWh-140) > 0.01 {
		t.Fatalf("expected enriched electricity in QA context, got %+v", qaCtx.Electricity)
	}

	// 4. Renewal advisor endpoint sends enriched native_currency, peers_same_category, domain_info without leaking secrets
	var renewalMu sync.Mutex
	var lastRenewalReq string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		renewalMu.Lock()
		lastRenewalReq = string(raw)
		renewalMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": "```json\n{\"verdict\":\"review\",\"headline\":\"Promo cliff\",\"summary\":\"Verify renewal price\",\"reasons\":[\"HALF50\"],\"suggested_action\":\"Check coupon\",\"estimated_annual_saving\":120}\n```"}}},
		})
	}))
	defer llmSrv.Close()
	if rr := doReq(http.MethodPut, "/api/v1/settings/llm", fmt.Sprintf(`{"enabled":true,"provider":"openai","base_url":%q,"model":"gpt-test","api_key":"sk-ren","renewal_advice_enabled":true}`, llmSrv.URL)); rr.Code != http.StatusOK {
		t.Fatalf("save llm failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/renewal-advice", fmt.Sprintf(`{"subscription_id":%q,"lang":"en"}`, vpsSub.ID)); rr.Code != http.StatusOK {
		t.Fatalf("renewal advice vps failed: %d %s", rr.Code, rr.Body.String())
	}
	renewalMu.Lock()
	vpsDossier := lastRenewalReq
	renewalMu.Unlock()
	for _, want := range []string{`\"native_currency\":\"USD\"`, `\"peers_same_category\"`, "Backup EU", `\"proxy\"`, `\"period_start\"`} {
		if !strings.Contains(vpsDossier, want) {
			t.Fatalf("expected VPS renewal dossier to contain %s, got: %s", want, vpsDossier)
		}
	}
	for _, secret := range []string{"secret-vps-uuid", "priv-node-10-0-0-5", "SECRET-VPS-NOTE", "SECRET-BILL-NOTE", "sk-ren"} {
		if strings.Contains(vpsDossier, secret) {
			t.Fatalf("VPS renewal dossier leaked %q", secret)
		}
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/renewal-advice", fmt.Sprintf(`{"subscription_id":%q,"lang":"en"}`, domSub.ID)); rr.Code != http.StatusOK {
		t.Fatalf("renewal advice domain failed: %d %s", rr.Code, rr.Body.String())
	}
	renewalMu.Lock()
	domDossier := lastRenewalReq
	renewalMu.Unlock()
	if !strings.Contains(domDossier, "clientTransferProhibited") {
		t.Fatalf("expected domain EPP status in renewal dossier, got: %s", domDossier)
	}
}

func floatPtr(v float64) *float64 { return &v }

func TestSPAHandlerPWAHeaders(t *testing.T) {
	mockFS := fstest.MapFS{
		"index.html":           {Data: []byte("<html></html>")},
		"sw.js":                {Data: []byte("self.addEventListener('fetch',()=>{})")},
		"manifest.webmanifest": {Data: []byte(`{"name":"RedTeaBill"}`)},
		"assets/app-123.js":    {Data: []byte("console.log(1)")},
	}
	h := spaHandler(mockFS)

	cases := []struct {
		path   string
		wantCT string
		wantCC string
	}{
		{"/", "text/html", "no-cache"},
		{"/index.html", "", "no-cache"},
		{"/sw.js", "application/javascript", "no-cache"},
		{"/manifest.webmanifest", "application/manifest+json", "no-cache"},
		{"/assets/app-123.js", "", "immutable"},
		{"/unknown-route", "text/html", "no-cache"},
	}
	for _, tc := range cases {
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rw.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", tc.path, rw.Code)
		}
		if tc.wantCT != "" && !strings.Contains(rw.Header().Get("Content-Type"), tc.wantCT) {
			t.Fatalf("%s: expected Content-Type containing %q, got %q", tc.path, tc.wantCT, rw.Header().Get("Content-Type"))
		}
		if tc.wantCC != "" && !strings.Contains(rw.Header().Get("Cache-Control"), tc.wantCC) {
			t.Fatalf("%s: expected Cache-Control containing %q, got %q", tc.path, tc.wantCC, rw.Header().Get("Cache-Control"))
		}
	}
}

func TestDashboardDomainsAndCloudSite(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	u, err := srv.Store.GetUserByUsername(ctx, "admin")
	if err != nil || u == nil {
		t.Fatalf("load admin: %v", err)
	}

	// Create cloud source with site=cn and latest snapshot
	ds := &db.DataSource{
		UserID:     u.ID,
		Name:       "AWS China",
		Provider:   "aws",
		Category:   "cloud",
		Enabled:    true,
		ConfigJSON: `{"site":"cn"}`,
		SecretsEnc: "",
	}
	if err := srv.Store.CreateDataSource(ctx, ds); err != nil {
		t.Fatalf("create source: %v", err)
	}
	if err := srv.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID:      u.ID,
		SourceID:    ds.ID,
		Provider:    "aws",
		AccountName: "AWS China",
		MTDSpend:    120.5,
		Currency:    "CNY",
		ExtraJSON:   `{"site":"cn"}`,
	}); err != nil {
		t.Fatalf("insert snapshot: %v", err)
	}

	// Seed two domain records out of order + one manual domain subscription
	now := time.Now().UTC()
	soon := now.AddDate(0, 0, 10).Format(time.RFC3339)
	later := now.AddDate(0, 0, 90).Format(time.RFC3339)
	if err := srv.Store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID:     u.ID,
		SourceID:   ds.ID,
		Domain:     "later.example.com",
		Registrar:  "cloudflare",
		ExpiresAt:  later,
		SourceType: "cloudflare",
	}); err != nil {
		t.Fatalf("upsert later domain: %v", err)
	}
	if err := srv.Store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID:     u.ID,
		SourceID:   ds.ID,
		Domain:     "soon.example.com",
		Registrar:  "spaceship",
		ExpiresAt:  soon,
		SourceType: "spaceship",
	}); err != nil {
		t.Fatalf("upsert soon domain: %v", err)
	}
	if err := srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID:          u.ID,
		Name:            "manual.example.org",
		Category:        "domain",
		Vendor:          "dynadot",
		BillingType:     "fixed",
		Currency:        "USD",
		Amount:          12.5,
		BillingCycle:    "annual",
		NextRenewalDate: now.AddDate(0, 0, 5).Format("2006-01-02"),
		Status:          "active",
	}); err != nil {
		t.Fatalf("create domain sub: %v", err)
	}

	// Fetch dashboard overview
	req := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/overview", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("overview failed: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		KPIs struct {
			DomainsCount int `json:"domains_count"`
		} `json:"kpis"`
		CloudAccounts []struct {
			Provider string `json:"provider"`
			Site     string `json:"site"`
		} `json:"cloud_accounts"`
		Domains []struct {
			Domain     string  `json:"domain"`
			DaysUntil  *int    `json:"days_until"`
			SourceType string  `json:"source_type"`
			Amount     float64 `json:"amount"`
		} `json:"domains"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if len(resp.CloudAccounts) != 1 || resp.CloudAccounts[0].Site != "cn" {
		t.Fatalf("expected cloud_accounts[0].site=cn, got %+v", resp.CloudAccounts)
	}
	if resp.KPIs.DomainsCount != 3 || len(resp.Domains) != 3 {
		t.Fatalf("expected 3 domains, got count=%d len=%d (%+v)", resp.KPIs.DomainsCount, len(resp.Domains), resp.Domains)
	}
	if resp.Domains[0].Domain != "manual.example.org" || resp.Domains[1].Domain != "soon.example.com" || resp.Domains[2].Domain != "later.example.com" {
		t.Fatalf("expected domains sorted by days_until asc, got %+v", resp.Domains)
	}
	if resp.Domains[0].SourceType != "subscription" || resp.Domains[0].Amount != 12.5 {
		t.Fatalf("expected manual domain sub metadata, got %+v", resp.Domains[0])
	}
}

func TestUnifiedAccrualOneOffFloatingAndElectricityAnnual(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()
	curStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	nextStart := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	next2Start := time.Date(now.Year(), now.Month()+2, 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	prevDate := time.Date(now.Year(), now.Month()-1, 15, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	today := now.Format("2006-01-02")
	sslEnd := time.Date(now.Year()+3, now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		r.AddCookie(cookie)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, r)
		return rr
	}

	// Set budget=1000 CNY and annual-tiered electricity tariff: 0..2000 @0.5, 2000..4000 @0.8, >4000 @1.0
	if rr := doJSON(http.MethodPut, "/api/v1/settings/general", `{"monthly_budget":1000}`); rr.Code != http.StatusOK {
		t.Fatalf("set budget failed: %d %s", rr.Code, rr.Body.String())
	}
	tariffJSON := `{"mode":"tiered","tier_cycle":"annual","currency":"CNY","tiers":[{"up_to_kwh":2000,"rate":0.5},{"up_to_kwh":4000,"rate":0.8},{"up_to_kwh":0,"rate":1.0}]}`
	if rr := doJSON(http.MethodPut, "/api/v1/settings/electricity", tariffJSON); rr.Code != http.StatusOK {
		t.Fatalf("set tariff failed: %d %s", rr.Code, rr.Body.String())
	}

	// 1. Fixed monthly subscription (ChatGPT, 200 CNY/mo) with TWO bills covering today (20 + 100 proration = 120)
	//    plus an early renewal for next month (200, MUST be excluded from current month)
	rr := doJSON(http.MethodPost, "/api/v1/subscriptions", fmt.Sprintf(`{"name":"ChatGPT","category":"ai_member","vendor":"OpenAI","currency":"CNY","amount":200,"billing_cycle":"monthly","next_renewal_date":"%s","status":"active"}`, nextStart))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create fixed sub failed: %d %s", rr.Code, rr.Body.String())
	}
	var fixedSub db.Subscription
	_ = json.Unmarshal(rr.Body.Bytes(), &fixedSub)
	for _, body := range []string{
		fmt.Sprintf(`{"subscription_id":%q,"title":"ChatGPT Plus","vendor":"OpenAI","category":"ai_member","currency":"CNY","paid_date":%q,"period_start":%q,"period_end":%q,"paid_amount":20}`, fixedSub.ID, curStart, curStart, nextStart),
		fmt.Sprintf(`{"subscription_id":%q,"title":"ChatGPT Pro Upgrade","vendor":"OpenAI","category":"ai_member","currency":"CNY","paid_date":%q,"period_start":%q,"period_end":%q,"paid_amount":100}`, fixedSub.ID, today, today, nextStart),
		fmt.Sprintf(`{"subscription_id":%q,"title":"ChatGPT Next Month","vendor":"OpenAI","category":"ai_member","currency":"CNY","paid_date":%q,"period_start":%q,"period_end":%q,"paid_amount":200}`, fixedSub.ID, today, nextStart, next2Start),
	} {
		if r := doJSON(http.MethodPost, "/api/v1/bills", body); r.Code != http.StatusCreated {
			t.Fatalf("create fixed sub bill failed: %d %s", r.Code, r.Body.String())
		}
	}

	// 2. Zero-amount floating subscription (OpenRouter, amount=0) with TWO blank-period bills in current month (100 + 50 = 150)
	rr = doJSON(http.MethodPost, "/api/v1/subscriptions", fmt.Sprintf(`{"name":"OpenRouter Credits","category":"saas","vendor":"OpenRouter","currency":"CNY","amount":0,"billing_cycle":"monthly","next_renewal_date":"%s","status":"active"}`, nextStart))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create floating sub failed: %d %s", rr.Code, rr.Body.String())
	}
	var floatSub db.Subscription
	_ = json.Unmarshal(rr.Body.Bytes(), &floatSub)
	rr = doJSON(http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"subscription_id":%q,"title":"OpenRouter Topup 1","vendor":"OpenRouter","category":"saas","currency":"CNY","paid_date":%q,"paid_amount":100}`, floatSub.ID, today))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create floating bill 1 failed: %d %s", rr.Code, rr.Body.String())
	}
	var floatBill1 db.Bill
	_ = json.Unmarshal(rr.Body.Bytes(), &floatBill1)
	if floatBill1.PeriodStart != "" || floatBill1.PeriodEnd != "" {
		t.Fatalf("expected 0-amount floating sub bill to keep blank period, got %s..%s", floatBill1.PeriodStart, floatBill1.PeriodEnd)
	}
	if r := doJSON(http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"subscription_id":%q,"title":"OpenRouter Topup 2","vendor":"OpenRouter","category":"saas","currency":"CNY","paid_date":%q,"paid_amount":50}`, floatSub.ID, today)); r.Code != http.StatusCreated {
		t.Fatalf("create floating bill 2 failed: %d %s", r.Code, r.Body.String())
	}

	// 3. Standalone bills: current-month blank (252.44), prior-month blank (999 excluded), 36-month SSL (360 -> 10/mo)
	rr = doJSON(http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"title":"DeepSeek API","vendor":"DeepSeek","category":"saas","currency":"CNY","paid_date":%q,"paid_amount":252.44}`, today))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create deepseek bill failed: %d %s", rr.Code, rr.Body.String())
	}
	var dsBill db.Bill
	_ = json.Unmarshal(rr.Body.Bytes(), &dsBill)
	if r := doJSON(http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"title":"Old Standalone","vendor":"OldVendor","category":"other","currency":"CNY","paid_date":%q,"paid_amount":999}`, prevDate)); r.Code != http.StatusCreated {
		t.Fatalf("create prior-month bill failed: %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"title":"Wildcard SSL","vendor":"Namecheap","category":"domain","currency":"CNY","paid_date":%q,"period_start":%q,"period_end":%q,"paid_amount":360}`, curStart, curStart, sslEnd)); r.Code != http.StatusCreated {
		t.Fatalf("create 36m SSL bill failed: %d %s", r.Code, r.Body.String())
	}

	// 4. Manual power mode with only a prior-month electricity bill (400 kWh) -> bill_history fallback
	//    Full-year annual-tiered cost for 400*12 = 4800 kWh/yr: 2000*0.5 + 2000*0.8 + 800*1.0 = 3400 CNY
	if r := doJSON(http.MethodPut, "/api/v1/settings/power-source", `{"mode":"manual"}`); r.Code != http.StatusOK {
		t.Fatalf("set power manual failed: %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"title":"Last Month Power","vendor":"State Grid","category":"electricity","currency":"CNY","paid_date":%q,"paid_amount":200,"usage_kwh":400}`, prevDate)); r.Code != http.StatusCreated {
		t.Fatalf("create prior electricity bill failed: %d %s", r.Code, r.Body.String())
	}

	estHist := srv.ResolveElectricityEstimate(ctx, admin.ID)
	if estHist.Source != "bill_history" || math.Abs(estHist.KWh-400) > 1e-6 {
		t.Fatalf("expected bill_history fallback 400 kWh, got %+v", estHist)
	}
	wantElec := estHist.Cost
	wantElecAnnual := 3400.0
	wantOneOff := 150.0 + 252.44 + 10.0 // 412.44
	wantFixed := 120.0
	wantTotal := round2(wantFixed + wantElec + wantOneOff)

	fetchOverview := func() (map[string]any, map[string]float64) {
		t.Helper()
		r := doJSON(http.MethodGet, "/api/v1/dashboard/overview", "")
		if r.Code != http.StatusOK {
			t.Fatalf("overview failed: %d %s", r.Code, r.Body.String())
		}
		var raw map[string]any
		if err := json.Unmarshal(r.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode overview: %v", err)
		}
		kpis := map[string]float64{}
		for k, v := range raw["kpis"].(map[string]any) {
			if f, ok := v.(float64); ok {
				kpis[k] = f
			}
		}
		return raw, kpis
	}

	raw, kpis := fetchOverview()
	if raw["electricity_source"] != "bill_history" {
		t.Fatalf("expected electricity_source=bill_history, got %v", raw["electricity_source"])
	}
	if math.Abs(kpis["fixed_monthly"]-wantFixed) > 0.01 || math.Abs(kpis["one_off_monthly"]-wantOneOff) > 0.01 ||
		math.Abs(kpis["total_monthly"]-wantTotal) > 0.02 || math.Abs(kpis["electricity_annual"]-wantElecAnnual) > 0.01 ||
		math.Abs(kpis["fixed_plus_power_annual"]-(wantFixed*12+wantElecAnnual)) > 0.02 {
		t.Fatalf("unexpected overview kpis: %+v (want fixed=%.2f oneOff=%.2f elec=%.2f total=%.2f elecAnnual=%.2f)", kpis, wantFixed, wantOneOff, wantElec, wantTotal, wantElecAnnual)
	}
	if math.Abs(kpis["month_pending_estimate"]-round2(wantElec)) > 0.02 {
		t.Fatalf("expected unpaid electricity %.2f in month_pending_estimate, got %.2f", wantElec, kpis["month_pending_estimate"])
	}
	if got := srv.ComputeCurrentMonthlyTotal(ctx, admin.ID); math.Abs(got-wantTotal) > 0.02 {
		t.Fatalf("ComputeCurrentMonthlyTotal = %.2f, want %.2f", got, wantTotal)
	}
	// Verify monthly_history rollup
	histRaw := raw["monthly_history"].([]any)
	lastHist := histRaw[len(histRaw)-1].(map[string]any)
	if math.Abs(lastHist["one_off_amount"].(float64)-wantOneOff) > 0.01 || math.Abs(lastHist["total_amount"].(float64)-wantTotal) > 0.02 {
		t.Fatalf("unexpected current month history: %+v", lastHist)
	}
	// Verify MCP get_overview matches
	mcpOut, err := srv.callMCPTool(ctx, admin.ID, "get_overview", nil)
	if err != nil {
		t.Fatalf("MCP get_overview failed: %v", err)
	}
	mcpMap := mcpOut.(map[string]any)
	if math.Abs(mcpMap["total_monthly"].(float64)-wantTotal) > 0.02 || math.Abs(mcpMap["one_off_monthly"].(float64)-wantOneOff) > 0.01 || math.Abs(mcpMap["electricity_annual"].(float64)-wantElecAnnual) > 0.01 {
		t.Fatalf("unexpected MCP overview: %+v", mcpMap)
	}

	// 5. Verify vendors include DeepSeek and OpenRouter
	vendorSeen := map[string]bool{}
	for _, item := range raw["top_vendors"].([]any) {
		v := item.(map[string]any)
		vendorSeen[strings.ToLower(v["name"].(string))] = true
	}
	if !vendorSeen["deepseek"] || !vendorSeen["openrouter"] {
		t.Fatalf("expected deepseek and openrouter in top_vendors, got %+v", raw["top_vendors"])
	}

	// 6. Log current-month electricity bill (80 CNY) -> overrides bill_history & clears pending electricity estimate
	if r := doJSON(http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"title":"Current Power","vendor":"State Grid","category":"electricity","currency":"CNY","paid_date":%q,"paid_amount":80,"usage_kwh":400}`, today)); r.Code != http.StatusCreated {
		t.Fatalf("create current electricity bill failed: %d %s", r.Code, r.Body.String())
	}
	raw2, kpis2 := fetchOverview()
	if raw2["electricity_source"] != "bill" || math.Abs(kpis2["electricity_30d_cost"]-80) > 0.01 || math.Abs(kpis2["month_pending_estimate"]) > 0.01 {
		t.Fatalf("expected current power bill override and pending=0, got source=%v kpis=%+v", raw2["electricity_source"], kpis2)
	}

	// 7. Deleting standalone DeepSeek bill immediately triggers RollupCurrentMonth
	if r := doJSON(http.MethodDelete, "/api/v1/bills/"+dsBill.ID, ""); r.Code != http.StatusOK {
		t.Fatalf("delete deepseek bill failed: %d %s", r.Code, r.Body.String())
	}
	hist, _ := srv.Store.ListMonthlySpendHistory(ctx, admin.ID, 1)
	if len(hist) != 1 || math.Abs(hist[0].OneOffAmount-160.0) > 0.01 {
		t.Fatalf("expected one_off_amount=160.0 after deleting DeepSeek bill, got %+v", hist)
	}
}

func TestCoreAccountingAndSettingsRegressions(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()
	curStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	nextStart := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	prevDate := time.Date(now.Year(), now.Month()-1, 15, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	today := now.Format("2006-01-02")

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	adminCookie := w.Result().Cookies()[0]
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")

	doAs := func(cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, r)
		return rr
	}

	// 1. Atomic validation in PUT /api/v1/settings/general: invalid redtea_unit_scale must NOT mutate monthly_budget
	if rr := doAs(adminCookie, http.MethodPut, "/api/v1/settings/general", `{"monthly_budget":500}`); rr.Code != http.StatusOK {
		t.Fatalf("seed budget failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doAs(adminCookie, http.MethodPut, "/api/v1/settings/general", `{"monthly_budget":999,"redtea_unit_scale":"invalid"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid redtea_unit_scale, got %d %s", rr.Code, rr.Body.String())
	}
	if got := srv.GetMonthlyBudgetIn(ctx, admin.ID, "CNY"); math.Abs(got-500) > 1e-6 {
		t.Fatalf("monthly_budget mutated despite 400 validation failure: got %.2f, want 500", got)
	}

	// 2. Non-admin can save redtea_unit_scale without modifying redtea_unit_price_cny
	if rr := doAs(adminCookie, http.MethodPost, "/api/v1/users", `{"username":"member","password":"memberpass123","role":"user","auth_provider":"local"}`); rr.Code != http.StatusCreated {
		t.Fatalf("create member failed: %d %s", rr.Code, rr.Body.String())
	}
	memberLogin := doAs(nil, http.MethodPost, "/api/v1/auth/login", `{"username":"member","password":"memberpass123"}`)
	if memberLogin.Code != http.StatusOK {
		t.Fatalf("member login failed: %d %s", memberLogin.Code, memberLogin.Body.String())
	}
	memberCookie := memberLogin.Result().Cookies()[0]
	if rr := doAs(memberCookie, http.MethodPut, "/api/v1/settings/general", `{"redtea_unit_scale":"bottle"}`); rr.Code != http.StatusOK {
		t.Fatalf("expected non-admin to save redtea_unit_scale, got %d %s", rr.Code, rr.Body.String())
	}
	if rr := doAs(memberCookie, http.MethodGet, "/api/v1/settings/general", ""); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"redtea_unit_scale":"bottle"`) {
		t.Fatalf("expected member redtea_unit_scale=bottle, got %d %s", rr.Code, rr.Body.String())
	}

	// 3. Bill period validation rejects inverted period_start > period_end on both create and update
	if rr := doAs(adminCookie, http.MethodPost, "/api/v1/bills", `{"title":"Bad Period","currency":"CNY","paid_amount":50,"period_start":"2026-12-31","period_end":"2026-12-01"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for inverted create bill period, got %d %s", rr.Code, rr.Body.String())
	}
	rrOK := doAs(adminCookie, http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"title":"Good Bill","currency":"CNY","paid_date":%q,"paid_amount":50,"period_start":%q,"period_end":%q}`, today, curStart, nextStart))
	if rrOK.Code != http.StatusCreated {
		t.Fatalf("create good bill failed: %d %s", rrOK.Code, rrOK.Body.String())
	}
	var goodBill db.Bill
	_ = json.Unmarshal(rrOK.Body.Bytes(), &goodBill)
	if rr := doAs(adminCookie, http.MethodPut, "/api/v1/bills/"+goodBill.ID, `{"title":"Good Bill","currency":"CNY","paid_amount":50,"period_start":"2026-12-31","period_end":"2026-12-01"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for inverted update bill period, got %d %s", rr.Code, rr.Body.String())
	}

	// 4. handleListSubscriptions uses multi-bill effectiveSubMonthlyAmount and returns 0 for floating 0-amount sub
	rrSub := doAs(adminCookie, http.MethodPost, "/api/v1/subscriptions", fmt.Sprintf(`{"name":"MultiBill Pro","category":"ai_member","vendor":"OpenAI","currency":"CNY","amount":200,"billing_cycle":"monthly","next_renewal_date":%q,"status":"active"}`, nextStart))
	if rrSub.Code != http.StatusCreated {
		t.Fatalf("create MultiBill Pro failed: %d %s", rrSub.Code, rrSub.Body.String())
	}
	var multiSub db.Subscription
	_ = json.Unmarshal(rrSub.Body.Bytes(), &multiSub)
	for _, b := range []string{
		fmt.Sprintf(`{"subscription_id":%q,"title":"Base","currency":"CNY","paid_date":%q,"period_start":%q,"period_end":%q,"paid_amount":20}`, multiSub.ID, curStart, curStart, nextStart),
		fmt.Sprintf(`{"subscription_id":%q,"title":"Upgrade","currency":"CNY","paid_date":%q,"period_start":%q,"period_end":%q,"paid_amount":100}`, multiSub.ID, today, today, nextStart),
	} {
		if rr := doAs(adminCookie, http.MethodPost, "/api/v1/bills", b); rr.Code != http.StatusCreated {
			t.Fatalf("create multiSub bill failed: %d %s", rr.Code, rr.Body.String())
		}
	}
	rrFloat := doAs(adminCookie, http.MethodPost, "/api/v1/subscriptions", fmt.Sprintf(`{"name":"Float Sub","category":"saas","currency":"CNY","amount":0,"billing_cycle":"monthly","next_renewal_date":%q,"status":"active"}`, nextStart))
	if rrFloat.Code != http.StatusCreated {
		t.Fatalf("create Float Sub failed: %d %s", rrFloat.Code, rrFloat.Body.String())
	}
	var floatSub db.Subscription
	_ = json.Unmarshal(rrFloat.Body.Bytes(), &floatSub)
	if rr := doAs(adminCookie, http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"subscription_id":%q,"title":"Topup","currency":"CNY","paid_date":%q,"paid_amount":80}`, floatSub.ID, today)); rr.Code != http.StatusCreated {
		t.Fatalf("create floatSub bill failed: %d %s", rr.Code, rr.Body.String())
	}
	rrListSubs := doAs(adminCookie, http.MethodGet, "/api/v1/subscriptions", "")
	if rrListSubs.Code != http.StatusOK {
		t.Fatalf("list subscriptions failed: %d %s", rrListSubs.Code, rrListSubs.Body.String())
	}
	var subListResp struct {
		Items []struct {
			ID              string  `json:"id"`
			BaseAmount      float64 `json:"base_amount"`
			MonthlyBaseCost float64 `json:"monthly_base_cost"`
			AnnualBaseCost  float64 `json:"annual_base_cost"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rrListSubs.Body.Bytes(), &subListResp); err != nil {
		t.Fatalf("decode subs list: %v", err)
	}
	seenSub := map[string]float64{}
	for _, it := range subListResp.Items {
		seenSub[it.ID] = it.MonthlyBaseCost
		if it.ID == multiSub.ID && (math.Abs(it.BaseAmount-120) > 0.01 || math.Abs(it.AnnualBaseCost-1440) > 0.01) {
			t.Fatalf("expected MultiBill Pro base_amount=120 annual_base_cost=1440, got base=%.2f annual=%.2f", it.BaseAmount, it.AnnualBaseCost)
		}
		if it.ID == floatSub.ID && math.Abs(it.BaseAmount) > 0.01 {
			t.Fatalf("expected Float Sub base_amount=0, got %.2f", it.BaseAmount)
		}
	}
	if math.Abs(seenSub[multiSub.ID]-120) > 0.01 {
		t.Fatalf("expected MultiBill Pro monthly_base_cost=120 (20+100), got %.2f", seenSub[multiSub.ID])
	}
	if math.Abs(seenSub[floatSub.ID]) > 0.01 {
		t.Fatalf("expected Float Sub monthly_base_cost=0, got %.2f", seenSub[floatSub.ID])
	}

	// 5. GET /api/v1/bills?subscription_id=... must scope month_pending_estimate to that subscription only
	_ = doAs(adminCookie, http.MethodPut, "/api/v1/settings/power-source", `{"mode":"manual"}`)
	_ = doAs(adminCookie, http.MethodPut, "/api/v1/settings/electricity", `{"mode":"flat","currency":"CNY","flat_rate":0.6}`)
	if rr := doAs(adminCookie, http.MethodPost, "/api/v1/bills", fmt.Sprintf(`{"title":"Prev Power","vendor":"Grid","category":"electricity","currency":"CNY","paid_date":%q,"paid_amount":120,"usage_kwh":200}`, prevDate)); rr.Code != http.StatusCreated {
		t.Fatalf("create prev power bill failed: %d %s", rr.Code, rr.Body.String())
	}
	rrDue := doAs(adminCookie, http.MethodPost, "/api/v1/subscriptions", fmt.Sprintf(`{"name":"Due Sub","category":"saas","currency":"CNY","amount":55,"billing_cycle":"monthly","next_renewal_date":%q,"status":"active"}`, today))
	if rrDue.Code != http.StatusCreated {
		t.Fatalf("create Due Sub failed: %d %s", rrDue.Code, rrDue.Body.String())
	}
	var dueSub db.Subscription
	_ = json.Unmarshal(rrDue.Body.Bytes(), &dueSub)

	rrFilteredBills := doAs(adminCookie, http.MethodGet, "/api/v1/bills?subscription_id="+multiSub.ID, "")
	if rrFilteredBills.Code != http.StatusOK {
		t.Fatalf("filtered bills failed: %d %s", rrFilteredBills.Code, rrFilteredBills.Body.String())
	}
	var filteredResp struct {
		Summary struct {
			MonthPendingEstimate float64 `json:"month_pending_estimate"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(rrFilteredBills.Body.Bytes(), &filteredResp); err != nil {
		t.Fatalf("decode filtered bills: %v", err)
	}
	if math.Abs(filteredResp.Summary.MonthPendingEstimate) > 0.01 {
		t.Fatalf("expected filtered bills summary.month_pending_estimate=0 (no other sub or house electricity leak), got %.2f", filteredResp.Summary.MonthPendingEstimate)
	}
	rrDueBills := doAs(adminCookie, http.MethodGet, "/api/v1/bills?subscription_id="+dueSub.ID, "")
	var dueResp struct {
		Summary struct {
			MonthPendingEstimate float64 `json:"month_pending_estimate"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(rrDueBills.Body.Bytes(), &dueResp); err != nil {
		t.Fatalf("decode due sub bills: %v", err)
	}
	if math.Abs(dueResp.Summary.MonthPendingEstimate-55) > 0.01 {
		t.Fatalf("expected due sub bills summary.month_pending_estimate=55, got %.2f", dueResp.Summary.MonthPendingEstimate)
	}
	rrAllBills := doAs(adminCookie, http.MethodGet, "/api/v1/bills", "")
	var allResp struct {
		Summary struct {
			MonthPendingEstimate float64 `json:"month_pending_estimate"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(rrAllBills.Body.Bytes(), &allResp); err != nil {
		t.Fatalf("decode all bills: %v", err)
	}
	if math.Abs(allResp.Summary.MonthPendingEstimate-175) > 0.01 {
		t.Fatalf("expected unfiltered bills summary.month_pending_estimate=175 (55 due sub + 120 elec), got %.2f", allResp.Summary.MonthPendingEstimate)
	}

	// 6. computeMonthCashflow + scope isolation across insights & QA context
	subs, _ := srv.Store.ListSubscriptions(ctx, admin.ID)
	bills, _ := srv.Store.ListBills(ctx, admin.ID, "")
	_, pendWithElec := srv.computeMonthCashflow(ctx, admin.ID, now, "CNY", subs, bills, llm.InsightsScopes{Electricity: true})
	_, pendNoElec := srv.computeMonthCashflow(ctx, admin.ID, now, "CNY", subs, bills, llm.InsightsScopes{Subscriptions: true})
	if math.Abs(pendWithElec-120) > 0.01 || math.Abs(pendNoElec-55) > 0.01 {
		t.Fatalf("computeMonthCashflow mismatch: withElec=%.2f (want 120), noElec=%.2f (want 55)", pendWithElec, pendNoElec)
	}
	snapNoSub := srv.buildInsightsSnapshotWithOptions(ctx, admin.ID, now, llm.InsightsScopes{Electricity: true}, false)
	if snapNoSub.OneOffMonthly != 0 {
		t.Fatalf("scope leak: expected OneOffMonthly=0 when Subscriptions=false, got %.2f", snapNoSub.OneOffMonthly)
	}
	snapNoElec := srv.buildInsightsSnapshotWithOptions(ctx, admin.ID, now, llm.InsightsScopes{Subscriptions: true}, false)
	if snapNoElec.ElectricityAnnual != 0 {
		t.Fatalf("scope leak: expected ElectricityAnnual=0 when Electricity=false, got %.2f", snapNoElec.ElectricityAnnual)
	}
	qaNoSub := srv.buildLedgerQAContext(ctx, admin.ID, now, llm.InsightsScopes{Electricity: true})
	if qaNoSub.OneOffMonthly != 0 {
		t.Fatalf("QA scope leak: expected OneOffMonthly=0 when Subscriptions=false, got %.2f", qaNoSub.OneOffMonthly)
	}
	qaNoElec := srv.buildLedgerQAContext(ctx, admin.ID, now, llm.InsightsScopes{Subscriptions: true})
	if qaNoElec.ElectricityAnnual != 0 {
		t.Fatalf("QA scope leak: expected ElectricityAnnual=0 when Electricity=false, got %.2f", qaNoElec.ElectricityAnnual)
	}

	// 7. billDisplayFXRate ignores legacy RTB FXRate and derives cleanly from paidBase/PaidAmount
	legacyBill := db.Bill{Currency: "USD", BaseCurrency: "RTB", PaidAmount: 10, FXRate: 999}
	gotFX := srv.billDisplayFXRate(legacyBill, "CNY", 72.5)
	if math.Abs(gotFX-7.25) > 1e-4 {
		t.Fatalf("expected legacy RTB billDisplayFXRate=7.25 from paidBase/PaidAmount, got %.6f", gotFX)
	}
}
