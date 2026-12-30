package metrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/HomoLand/RedTeaBill/internal/currency"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

func TestSystemMetricsExposition(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "sys_metrics.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()

	admin := &db.User{Username: "admin-secret-name", Role: "admin", Enabled: true}
	bob := &db.User{Username: "bob-tenant", Role: "user", Enabled: true}
	disabled := &db.User{Username: "disabled-user", Role: "user", Enabled: false}
	_ = store.CreateUser(ctx, admin)
	_ = store.CreateUser(ctx, bob)
	_ = store.CreateUser(ctx, disabled)

	_ = store.CreateSession(ctx, admin.ID, "sess-1", time.Now().UTC().Add(time.Hour))
	_ = store.CreateSession(ctx, bob.ID, "sess-exp", time.Now().UTC().Add(-time.Hour))

	_ = store.CreateAPIToken(ctx, &db.APIToken{UserID: admin.ID, Name: "tok-active", TokenPrefix: "rtb_1", TokenHash: "h1"})
	rev := &db.APIToken{UserID: bob.ID, Name: "tok-rev", TokenPrefix: "rtb_2", TokenHash: "h2"}
	_ = store.CreateAPIToken(ctx, rev)
	_, _ = store.RevokeAPIToken(ctx, bob.ID, rev.ID)

	dsOK := &db.DataSource{UserID: admin.ID, Name: "AWS-Private-Acct", Provider: "aws", Category: "cloud", Enabled: true, SecretsEnc: "enc:v1:TOPSECRET999"}
	dsErr := &db.DataSource{UserID: bob.ID, Name: "GCP-Private-Acct", Provider: "gcp", Category: "cloud", Enabled: true}
	dsPend := &db.DataSource{UserID: bob.ID, Name: "Ali-Private-Acct", Provider: "aliyun", Category: "cloud", Enabled: true}
	dsDis := &db.DataSource{UserID: bob.ID, Name: "Az-Disabled", Provider: "azure", Category: "cloud", Enabled: false}
	for _, ds := range []*db.DataSource{dsOK, dsErr, dsPend, dsDis} {
		_ = store.CreateDataSource(ctx, ds)
	}
	_, _ = store.Exec(ctx, `UPDATE data_sources SET last_status = 'ok' WHERE id = ?`, dsOK.ID)
	_, _ = store.Exec(ctx, `UPDATE data_sources SET last_status = 'error' WHERE id = ?`, dsErr.ID)
	_, _ = store.Exec(ctx, `UPDATE data_sources SET last_status = 'pending' WHERE id = ?`, dsPend.ID)

	_ = store.UpsertExchangeRate(ctx, "USD", 1.0)
	_ = store.UpsertExchangeRate(ctx, "CNY", 7.2)

	// Tenant financial records MUST NOT appear in system /metrics
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{UserID: admin.ID, SourceID: dsOK.ID, Provider: "aws", AccountName: "AWS-Private-Acct", Balance: 999, MTDSpend: 123, Currency: "USD"})
	_ = store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{UserID: admin.ID, SourceID: "a1", Provider: "openrouter", AccountName: "OR-Main", RemainingBalance: 45, Currency: "USD"})
	_ = store.UpsertDomainRecord(ctx, &db.DomainRecord{UserID: admin.ID, Domain: "private-domain.example", Registrar: "Cloudflare", ExpiresAt: "2027-06-01T00:00:00Z"})
	_ = store.CreateSubscription(ctx, &db.Subscription{UserID: admin.ID, Name: "Secret-VPS", Category: "vps", Vendor: "hidden", Currency: "USD", Amount: 20, BillingCycle: "monthly", NextRenewalDate: "2027-01-01", Status: "active"})

	reg := prometheus.NewRegistry()
	reg.MustRegister(NewSystemCollector(&SystemProvider{
		Store:     store,
		Version:   "1.0.0",
		StartedAt: time.Now().UTC().Add(-10 * time.Second),
	}))

	w := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	expected := []string{
		`redteabill_build_info{db_driver="sqlite",version="1.0.0"} 1`,
		`redteabill_start_time_seconds`,
		`redteabill_uptime_seconds`,
		`redteabill_db_up 1`,
		`redteabill_users_total{status="enabled"} 2`,
		`redteabill_users_total{status="disabled"} 1`,
		`redteabill_users_by_role{role="admin"} 1`,
		`redteabill_users_by_role{role="user"} 2`,
		`redteabill_active_sessions 1`,
		`redteabill_api_tokens_active 1`,
		`redteabill_data_sources_total{status="enabled"} 3`,
		`redteabill_data_sources_total{status="disabled"} 1`,
		`redteabill_data_sources_by_sync_status{status="ok"} 1`,
		`redteabill_data_sources_by_sync_status{status="error"} 1`,
		`redteabill_data_sources_by_sync_status{status="pending"} 1`,
		`redteabill_fx_rates_total 2`,
		`redteabill_fx_last_sync_timestamp_seconds`,
	}
	for _, m := range expected {
		if !strings.Contains(body, m) {
			t.Errorf("missing system metric %q in output:\n%s", m, body)
		}
	}
	forbidden := []string{
		"finops_",
		"cloud_",
		"domain_",
		"ai_credit_",
		"admin-secret-name",
		"bob-tenant",
		"AWS-Private-Acct",
		"GCP-Private-Acct",
		"private-domain.example",
		"Secret-VPS",
		"TOPSECRET999",
	}
	for _, bad := range forbidden {
		if strings.Contains(body, bad) {
			t.Errorf("unexpected tenant/secret data %q leaked in system /metrics:\n%s", bad, body)
		}
	}
}

func TestUserMetricsIsolationAndNoSecretLeak(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()
	fx := currency.NewService(store)

	alice := &db.User{Username: "alice", Role: "admin", Enabled: true}
	bob := &db.User{Username: "bob", Role: "user", Enabled: true}
	_ = store.CreateUser(ctx, alice)
	_ = store.CreateUser(ctx, bob)

	_ = store.CreateDataSource(ctx, &db.DataSource{
		UserID: alice.ID, Name: "AWS-Prod", Provider: "aws", Category: "cloud", Enabled: true,
		SecretsEnc: "enc:v1:SUPERSECRETKEY12345",
	})
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: alice.ID, SourceID: "s1", Provider: "aws", AccountName: "AWS-Prod", Balance: 150, CashBalance: 0, CreditBalance: 150, CreditsApplied: 12.5, MTDSpend: 0, Currency: "USD",
	})
	// Duplicate display name must NOT cause HTTP 500 in promhttp
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: alice.ID, SourceID: "s2", Provider: "aws", AccountName: "AWS-Prod", Balance: 200, MTDSpend: 5, Currency: "USD",
	})
	_ = store.ReplacePanelTrafficSnapshots(ctx, alice.ID, "vf1", []db.PanelTrafficSnapshot{
		{UserID: alice.ID, SourceID: "vf1", Provider: "virtfusion", AccountName: "VF", ServerID: "1", ServerName: "panel-node", Hostname: "vf-hk-01", UsedGB: 90, QuotaGB: 100, PercentUsed: 90},
	})
	_ = store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: alice.ID, SourceID: "a1", Provider: "openrouter", AccountName: "Main", RemainingBalance: 45.2, Currency: "USD",
	})
	_ = store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID: alice.ID, Domain: "alice.example.com", Registrar: "Cloudflare", ExpiresAt: "2027-06-01T00:00:00Z",
	})
	_ = store.CreateSubscription(ctx, &db.Subscription{
		UserID: alice.ID, Name: "Alice-VPS", Category: "vps", Vendor: "alice-vendor", Currency: "USD", Amount: 12, BillingCycle: "monthly", NextRenewalDate: "2027-01-10", Status: "active",
	})

	// Bob's isolated data
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: bob.ID, SourceID: "b-s1", Provider: "gcp", AccountName: "Bob-GCP", Balance: 88, MTDSpend: 11, Currency: "USD",
	})
	_ = store.ReplacePanelTrafficSnapshots(ctx, bob.ID, "b-vf1", []db.PanelTrafficSnapshot{
		{UserID: bob.ID, SourceID: "b-vf1", Provider: "virtfusion", AccountName: "Bob-VF", ServerID: "9", ServerName: "bob-node", Hostname: "bob-sg-01", UsedGB: 12, QuotaGB: 500, PercentUsed: 2.4},
	})
	_ = store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID: bob.ID, Domain: "bob.example.org", Registrar: "Spaceship", ExpiresAt: "2027-08-01T00:00:00Z",
	})
	_ = store.CreateSubscription(ctx, &db.Subscription{
		UserID: bob.ID, Name: "Bob-Sub", Category: "saas", Vendor: "bob-vendor", Currency: "USD", Amount: 30, BillingCycle: "monthly", NextRenewalDate: "2027-01-15", Status: "active",
	})

	provider := &UserProvider{
		Store:       store,
		FX:          fx,
		BaseCur:     func(context.Context, string) string { return "CNY" },
		MonthlyBudg: func(context.Context, string) float64 { return 500 },
		ElecStats:   func(context.Context, string) (float64, float64) { return 180, 95.4 },
	}

	scrape := func(uid string) string {
		reg := prometheus.NewRegistry()
		reg.MustRegister(NewUserCollector(ctx, provider, uid))
		w := httptest.NewRecorder()
		promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		return w.Body.String()
	}

	aliceBody := scrape(alice.ID)
	expectedAlice := []string{
		"finops_monthly_total_cost",
		"finops_monthly_budget",
		"finops_electricity_kwh_30d",
		"finops_vps_traffic_usage_ratio",
		`node="vf-hk-01"`,
		"cloud_account_balance",
		"cloud_credit_balance",
		"cloud_mtd_spend",
		`domain="alice.example.com"`,
		`name="Alice-VPS"`,
		"domain_days_until_expiry",
		"ai_credit_balance",
	}
	for _, m := range expectedAlice {
		if !strings.Contains(aliceBody, m) {
			t.Errorf("missing metric %q in alice output", m)
		}
	}
	forbiddenAlice := []string{
		"cloudflare_tunnel_up",
		"cloudflare_zone_waf_blocked_24h",
		"cloudflare_zone_requests_24h",
		"cloudflare_zone_bandwidth_bytes_24h",
		"cloudflare_zone_cache_hit_ratio",
		"cloudflare_r2_buckets_count",
		"cloudflare_workers_scripts_count",
		"domain_dnssec_enabled",
		"Bob-GCP",
		"bob-sg-01",
		"bob.example.org",
		"Bob-Sub",
		"SUPERSECRETKEY12345",
	}
	for _, m := range forbiddenAlice {
		if strings.Contains(aliceBody, m) {
			t.Errorf("unexpected metric/data %q in alice output", m)
		}
	}

	bobBody := scrape(bob.ID)
	for _, m := range []string{`account="Bob-GCP"`, `node="bob-sg-01"`, `domain="bob.example.org"`, `name="Bob-Sub"`} {
		if !strings.Contains(bobBody, m) {
			t.Errorf("missing bob metric %q in bob output", m)
		}
	}
	for _, m := range []string{"AWS-Prod", "vf-hk-01", "alice.example.com", "Alice-VPS", "SUPERSECRETKEY12345"} {
		if strings.Contains(bobBody, m) {
			t.Errorf("alice data %q leaked into bob output", m)
		}
	}
}

func TestUserCollectorDefensiveGuardsAndElecStats(t *testing.T) {
	ctx := context.Background()

	// 1. Nil providers must not panic
	for _, col := range []prometheus.Collector{
		NewSystemCollector(nil),
		NewUserCollector(ctx, nil, "u1"),
		NewUserCollector(ctx, &UserProvider{}, "u1"),
	} {
		nilReg := prometheus.NewRegistry()
		nilReg.MustRegister(col)
		wNil := httptest.NewRecorder()
		promhttp.HandlerFor(nilReg, promhttp.HandlerOpts{}).ServeHTTP(wNil, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if wNil.Code != http.StatusOK {
			t.Fatalf("expected 200 on nil provider, got %d", wNil.Code)
		}
	}

	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "guards.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()

	u := &db.User{Username: "guard-user", Role: "user", Enabled: true}
	_ = store.CreateUser(ctx, u)
	_ = store.CreateSubscription(ctx, &db.Subscription{
		UserID: u.ID, Name: "Native-CNY", Category: "saas", Currency: "CNY", Amount: 50, BillingCycle: "monthly", Status: "active",
	})
	_ = store.CreateSubscription(ctx, &db.Subscription{
		UserID: u.ID, Name: "Foreign-USD", Category: "saas", Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active",
	})
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: u.ID, SourceID: "cs1", Provider: "aliyun", AccountName: "Ali", Balance: 100, MTDSpend: 25, Currency: "CNY",
	})
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: u.ID, SourceID: "cs2", Provider: "aws", AccountName: "AWS", Balance: 10, MTDSpend: 5, Currency: "USD",
	})

	// 2. Nil FX must not panic and ElecStats must be called once
	elecStatsCalls := 0
	reg := prometheus.NewRegistry()
	reg.MustRegister(NewUserCollector(ctx, &UserProvider{
		Store: store,
		FX:    nil,
		BaseCur: func(context.Context, string) string {
			return "CNY"
		},
		ElecStats: func(context.Context, string) (float64, float64) {
			elecStatsCalls++
			return 120, 60
		},
	}, u.ID))
	w := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with nil FX, got %d", w.Code)
	}
	body := w.Body.String()
	if elecStatsCalls != 1 {
		t.Fatalf("expected ElecStats called once, got elecStats=%d", elecStatsCalls)
	}
	// Native CNY total: 50 (sub) + 25 (cloud) + 60 (elec) = 135; USD entries skipped cleanly without FX
	for _, want := range []string{
		`finops_electricity_kwh_30d 120`,
		`finops_electricity_cost_30d{currency="CNY"} 60`,
		`finops_monthly_total_cost{currency="CNY"} 135`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in output:\n%s", want, body)
		}
	}

	// 3. Canceled context must short-circuit without emitting bogus 0 totals
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	cReg := prometheus.NewRegistry()
	cReg.MustRegister(NewUserCollector(canceledCtx, &UserProvider{
		Store: store,
		ElecStats: func(context.Context, string) (float64, float64) {
			t.Fatalf("ElecStats must not run on canceled context")
			return 0, 0
		},
	}, u.ID))
	wCancel := httptest.NewRecorder()
	promhttp.HandlerFor(cReg, promhttp.HandlerOpts{}).ServeHTTP(wCancel, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
	if wCancel.Code != http.StatusOK {
		t.Fatalf("expected 200 on canceled ctx scrape, got %d", wCancel.Code)
	}
	if strings.Contains(wCancel.Body.String(), "finops_monthly_total_cost") || strings.Contains(wCancel.Body.String(), "finops_electricity_kwh_30d") {
		t.Fatalf("expected no emitted metrics on canceled context, got:\n%s", wCancel.Body.String())
	}

	// 4. Panel snapshot dedups Prometheus snapshot for the same subscription even when node names differ
	dupSub := &db.Subscription{
		UserID: u.ID, Name: "HK-Renamed-Metrics", Category: "vps", Vendor: "Wawo",
		Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active",
		ExternalRef: "source:vf-dedup:vf:srv-77",
	}
	_ = store.CreateSubscription(ctx, dupSub)
	_ = store.ReplacePanelTrafficSnapshots(ctx, u.ID, "vf-dedup", []db.PanelTrafficSnapshot{
		{UserID: u.ID, SourceID: "vf-dedup", Provider: "virtfusion", AccountName: "Wawo", ServerID: "srv-77", ServerName: "raw-vf", Hostname: "vf-raw-host", UsedGB: 50, QuotaGB: 100, PercentUsed: 50},
	})
	_ = store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: u.ID, SubscriptionID: dupSub.ID, NodeName: "prom-different-name",
		UsedGB: 60, QuotaGB: 100, PercentUsed: 60, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-26",
	})
	dReg := prometheus.NewRegistry()
	dReg.MustRegister(NewUserCollector(ctx, &UserProvider{
		Store:   store,
		BaseCur: func(context.Context, string) string { return "CNY" },
	}, u.ID))
	wDedup := httptest.NewRecorder()
	promhttp.HandlerFor(dReg, promhttp.HandlerOpts{}).ServeHTTP(wDedup, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
	if wDedup.Code != http.StatusOK {
		t.Fatalf("expected 200 on dedup scrape, got %d", wDedup.Code)
	}
	dedupBody := wDedup.Body.String()
	if !strings.Contains(dedupBody, `finops_vps_traffic_usage_ratio{node="HK-Renamed-Metrics"} 0.5`) {
		t.Fatalf("expected panel metric with renamed node label, got:\n%s", dedupBody)
	}
	if strings.Contains(dedupBody, `prom-different-name`) {
		t.Fatalf("expected Prometheus duplicate suppressed by seenPanelSubIDs, got:\n%s", dedupBody)
	}
}

func TestUserMetricsFiatOnlyNoRTB(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "fiat_only.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()
	fx := currency.NewService(store)
	_ = store.UpsertExchangeRate(ctx, "CNY", 7.2)

	u := &db.User{Username: "fiat-user", Role: "user", Enabled: true}
	_ = store.CreateUser(ctx, u)
	_ = store.CreateSubscription(ctx, &db.Subscription{
		UserID: u.ID, Name: "Sub-USD", Category: "vps", Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active",
	})
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: u.ID, SourceID: "cs-rtb", Provider: "aws", AccountName: "RTB-Cloud",
		Balance: 10, CreditBalance: 5, MTDSpend: 2, Currency: "RTB",
	})
	_ = store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: u.ID, SourceID: "ai-rtb", Provider: "openrouter", AccountName: "RTB-AI",
		RemainingBalance: 3, Currency: "RTB",
	})

	reg := prometheus.NewRegistry()
	reg.MustRegister(NewUserCollector(ctx, &UserProvider{
		Store:       store,
		FX:          fx,
		BaseCur:     func(context.Context, string) string { return "RTB" },
		MonthlyBudg: func(context.Context, string) float64 { return 500 },
		ElecStats:   func(context.Context, string) (float64, float64) { return 100, 60 },
	}, u.ID))
	w := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	if strings.Contains(body, `currency="RTB"`) {
		t.Fatalf("metrics must never emit currency=\"RTB\", got:\n%s", body)
	}
	// Default RTB rate = 4 CNY/bottle: cloud balance 10->40, credit 5->20, mtd 2->8, ai 3->12
	// Sub 10 USD -> 72 CNY, cloud MTD 8 CNY, elec 60 CNY -> total 140 CNY
	for _, want := range []string{
		`finops_monthly_budget{currency="CNY"} 500`,
		`finops_electricity_cost_30d{currency="CNY"} 60`,
		`finops_monthly_total_cost{currency="CNY"} 140`,
		`cloud_account_balance{account="RTB-Cloud",currency="CNY",provider="aws"} 40`,
		`cloud_credit_balance{account="RTB-Cloud",currency="CNY",provider="aws"} 20`,
		`cloud_mtd_spend{account="RTB-Cloud",currency="CNY",provider="aws"} 8`,
		`ai_credit_balance{account="RTB-AI",currency="CNY",provider="openrouter"} 12`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing expected fiat metric %q in output:\n%s", want, body)
		}
	}
}

func TestUserMetricsSourceRenameDedupAndUncollectedPanel(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "rename_dedup.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()

	u := &db.User{Username: "ops", Role: "user", Enabled: true}
	_ = store.CreateUser(ctx, u)

	cfDS := &db.DataSource{UserID: u.ID, Name: "CF-Renamed", Provider: "cloudflare", Category: "cloud", Enabled: true}
	aiDS := &db.DataSource{UserID: u.ID, Name: "OR-Renamed", Provider: "openrouter", Category: "ai", Enabled: true}
	_ = store.CreateDataSource(ctx, cfDS)
	_ = store.CreateDataSource(ctx, aiDS)

	// Stale snapshot account_name must be overridden by live DataSource.Name
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: u.ID, SourceID: cfDS.ID, Provider: "cloudflare", AccountName: "Old-CF",
		Balance: 0, CreditBalance: 0, MTDSpend: 25, Currency: "USD",
	})
	_ = store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: u.ID, SourceID: aiDS.ID, Provider: "openrouter", AccountName: "Old-OR",
		RemainingBalance: 42, Currency: "USD",
	})
	// Synced Cloudflare plan ($20/mo) dedups against cloud snapshot MTD ($25) -> effective cloud MTD = $5, total = $25
	_ = store.CreateSubscription(ctx, &db.Subscription{
		UserID: u.ID, Name: "CF Pro", Category: "cloud_fixed", Vendor: "cloudflare",
		Currency: "USD", Amount: 20, BillingCycle: "monthly", Status: "active",
		ExternalRef: "source:" + cfDS.ID + ":sub:cf-pro",
	})
	// Uncollected panel row (0/0) must be skipped and must NOT suppress valid Prometheus snapshot for same sub
	vpsSub := &db.Subscription{
		UserID: u.ID, Name: "Uncollected-Panel-VPS", Category: "vps", Vendor: "virtfusion",
		Currency: "USD", Amount: 0, BillingCycle: "monthly", Status: "active",
		ExternalRef: "source:vf-empty:vf:srv-1",
	}
	_ = store.CreateSubscription(ctx, vpsSub)
	_ = store.ReplacePanelTrafficSnapshots(ctx, u.ID, "vf-empty", []db.PanelTrafficSnapshot{
		{UserID: u.ID, SourceID: "vf-empty", Provider: "virtfusion", AccountName: "VF", ServerID: "srv-1", ServerName: "zero-panel", UsedGB: 0, QuotaGB: 0, PercentUsed: 0},
	})
	_ = store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: u.ID, SubscriptionID: vpsSub.ID, NodeName: "prom-fallback-node",
		UsedGB: 10, QuotaGB: 100, PercentUsed: 10, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31",
	})

	reg := prometheus.NewRegistry()
	reg.MustRegister(NewUserCollector(ctx, &UserProvider{
		Store:             store,
		BaseCur:           func(context.Context, string) string { return "USD" },
		ProviderMTDDedups: func(p string) bool { return p == "cloudflare" },
	}, u.ID))
	w := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`cloud_mtd_spend{account="CF-Renamed",currency="USD",provider="cloudflare"} 25`,
		`ai_credit_balance{account="OR-Renamed",currency="USD",provider="openrouter"} 42`,
		`finops_monthly_total_cost{currency="USD"} 25`,
		`finops_vps_traffic_usage_ratio{node="prom-fallback-node"} 0.1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing expected metric %q in output:\n%s", want, body)
		}
	}
	for _, bad := range []string{"Old-CF", "Old-OR", "zero-panel"} {
		if strings.Contains(body, bad) {
			t.Errorf("unexpected stale/uncollected label %q in output:\n%s", bad, body)
		}
	}
}

func TestUserMetricsMultiBillAndOneOffTotal(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "multibill.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()

	u := &db.User{Username: "acct", Role: "user", Enabled: true}
	_ = store.CreateUser(ctx, u)

	now := time.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	nextMonthStart := monthStart.AddDate(0, 1, 0)
	afterNextStart := monthStart.AddDate(0, 2, 0)
	todayStr := now.Format("2006-01-02")

	// Fixed monthly sub with $20 initial + $100 mid-cycle upgrade -> $120/mo (early next-month renewal excluded)
	fixedSub := &db.Subscription{
		UserID: u.ID, Name: "ChatGPT", Category: "ai_member", Currency: "USD",
		Amount: 200, BillingCycle: "monthly", Status: "active", NextRenewalDate: nextMonthStart.Format("2006-01-02"),
	}
	_ = store.CreateSubscription(ctx, fixedSub)
	_ = store.CreateBill(ctx, &db.Bill{
		UserID: u.ID, SubscriptionID: fixedSub.ID, Title: "Init", Category: "ai_member",
		PaidDate: monthStart.Format("2006-01-02"), PeriodStart: monthStart.Format("2006-01-02"), PeriodEnd: nextMonthStart.Format("2006-01-02"),
		PaidAmount: 20, Currency: "USD", BaseAmount: 20, BaseCurrency: "USD", FXRate: 1,
	})
	_ = store.CreateBill(ctx, &db.Bill{
		UserID: u.ID, SubscriptionID: fixedSub.ID, Title: "Upgrade", Category: "ai_member",
		PaidDate: todayStr, PeriodStart: todayStr, PeriodEnd: nextMonthStart.Format("2006-01-02"),
		PaidAmount: 100, Currency: "USD", BaseAmount: 100, BaseCurrency: "USD", FXRate: 1,
	})
	_ = store.CreateBill(ctx, &db.Bill{
		UserID: u.ID, SubscriptionID: fixedSub.ID, Title: "Early Next", Category: "ai_member",
		PaidDate: todayStr, PeriodStart: nextMonthStart.Format("2006-01-02"), PeriodEnd: afterNextStart.Format("2006-01-02"),
		PaidAmount: 200, Currency: "USD", BaseAmount: 200, BaseCurrency: "USD", FXRate: 1,
	})

	// Floating zero-amount sub bill ($15 this month -> counted in oneOffTotal)
	floatSub := &db.Subscription{
		UserID: u.ID, Name: "Floating", Category: "other", Currency: "USD",
		Amount: 0, BillingCycle: "monthly", Status: "active",
	}
	_ = store.CreateSubscription(ctx, floatSub)
	_ = store.CreateBill(ctx, &db.Bill{
		UserID: u.ID, SubscriptionID: floatSub.ID, Title: "Float Bill", Category: "other",
		PaidDate: todayStr, PaidAmount: 15, Currency: "USD", BaseAmount: 15, BaseCurrency: "USD", FXRate: 1,
	})

	// Standalone 3-year SSL bill ($360 / 36m = $10/mo)
	_ = store.CreateBill(ctx, &db.Bill{
		UserID: u.ID, Title: "3Y SSL", Category: "domain",
		PaidDate: monthStart.Format("2006-01-02"), PeriodStart: monthStart.Format("2006-01-02"), PeriodEnd: monthStart.AddDate(3, 0, 0).Format("2006-01-02"),
		PaidAmount: 360, Currency: "USD", BaseAmount: 360, BaseCurrency: "USD", FXRate: 1,
	})

	// Electricity bill must NOT double-count into oneOffTotal
	_ = store.CreateBill(ctx, &db.Bill{
		UserID: u.ID, Title: "Power", Category: "electricity",
		PaidDate: todayStr, PaidAmount: 99, Currency: "USD", BaseAmount: 99, BaseCurrency: "USD", FXRate: 1,
	})

	// Expected total: 120 (fixed multi-bill) + 15 (floating) + 10 (3Y SSL) = 145
	reg := prometheus.NewRegistry()
	reg.MustRegister(NewUserCollector(ctx, &UserProvider{
		Store:   store,
		BaseCur: func(context.Context, string) string { return "USD" },
	}, u.ID))
	w := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`finops_subscription_monthly_cost{category="ai_member",currency="USD"} 120`,
		`finops_monthly_total_cost{currency="USD"} 145`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing expected metric %q in output:\n%s", want, body)
		}
	}
}
