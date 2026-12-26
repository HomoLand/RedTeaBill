package metrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/HomoLand/RedTeaBill/internal/currency"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

func TestMetricsExpositionAndNoSecretLeak(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()
	fx := currency.NewService(store)

	_ = store.CreateDataSource(ctx, &db.DataSource{
		Name: "AWS-Prod", Provider: "aws", Category: "cloud", Enabled: true,
		SecretsEnc: "enc:v1:SUPERSECRETKEY12345",
	})
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		SourceID: "s1", Provider: "aws", AccountName: "AWS-Prod", Balance: 150, CashBalance: 0, CreditBalance: 150, CreditsApplied: 12.5, MTDSpend: 0, Currency: "USD",
	})
	// Duplicate display name must NOT cause HTTP 500 in promhttp
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		SourceID: "s2", Provider: "aws", AccountName: "AWS-Prod", Balance: 200, MTDSpend: 5, Currency: "USD",
	})
	_ = store.ReplacePanelTrafficSnapshots(ctx, "vf1", []db.PanelTrafficSnapshot{
		{SourceID: "vf1", Provider: "virtfusion", AccountName: "VF", ServerID: "1", ServerName: "panel-node", Hostname: "vf-hk-01", UsedGB: 90, QuotaGB: 100, PercentUsed: 90},
	})
	_ = store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		SourceID: "a1", Provider: "openrouter", AccountName: "Main", RemainingBalance: 45.2, Currency: "USD",
	})
	_ = store.UpsertDomainRecord(ctx, &db.DomainRecord{
		Domain: "example.com", Registrar: "Cloudflare", ExpiresAt: "2027-06-01T00:00:00Z",
	})

	reg := prometheus.NewRegistry()
	reg.MustRegister(NewCollector(&Provider{
		Store:       store,
		FX:          fx,
		BaseCur:     func(context.Context) string { return "CNY" },
		MonthlyBudg: func(context.Context) float64 { return 500 },
		ElecKWh30d:  func(context.Context) float64 { return 180 },
		ElecCost30d: func(context.Context) float64 { return 95.4 },
	}))

	w := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	expected := []string{
		"finops_monthly_total_cost",
		"finops_monthly_budget",
		"finops_electricity_kwh_30d",
		"finops_vps_traffic_usage_ratio",
		`node="vf-hk-01"`,
		"cloud_account_balance",
		"cloud_credit_balance",
		"cloud_mtd_spend",
		"domain_days_until_expiry",
		"ai_credit_balance",
	}
	for _, m := range expected {
		if !strings.Contains(body, m) {
			t.Errorf("missing metric %q in output", m)
		}
	}
	forbidden := []string{
		"cloudflare_tunnel_up",
		"cloudflare_zone_waf_blocked_24h",
		"cloudflare_zone_requests_24h",
		"cloudflare_zone_bandwidth_bytes_24h",
		"cloudflare_zone_cache_hit_ratio",
		"cloudflare_r2_buckets_count",
		"cloudflare_workers_scripts_count",
		"domain_dnssec_enabled",
	}
	for _, m := range forbidden {
		if strings.Contains(body, m) {
			t.Errorf("unexpected removed metric %q in output", m)
		}
	}
	if strings.Contains(body, "SUPERSECRETKEY12345") {
		t.Fatalf("secret leaked into /metrics output!")
	}
}
