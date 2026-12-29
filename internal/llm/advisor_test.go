package llm

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGenerateCostInsightsOpenAIAndClamping(t *testing.T) {
	var seenPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seenPrompt = string(raw)
		w.Header().Set("Content-Type", "application/json")
		content := "<think>analyzing nodes</think>\n```json\n" + `{
			"summary": "发现 1 台低利用率节点，建议合并或降配。",
			"health_score": 142,
			"potential_monthly_saving": 0,
			"highlights": ["本月预算使用 85%", ""],
			"recommendations": [
				{
					"severity": "low",
					"category": "power_efficiency",
					"title": "关注年度阶梯阈值",
					"summary": "接近第三档电价。",
					"evidence": "年累计 4500 kWh",
					"action": "优化闲置设备功耗",
					"estimated_monthly_saving": -5,
					"related_targets": ["Homelab Power"]
				},
				{
					"severity": "HIGH",
					"category": "low_utilization",
					"title": "闲置东京节点",
					"summary": "流量利用率仅 3%。",
					"evidence": "已用 30 GB / 1000 GB，月费 50 CNY",
					"action": "迁移后停用或降级套餐",
					"estimated_monthly_saving": 50.126,
					"related_targets": ["jp-idle-01"]
				}
			]
		}` + "\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
		})
	}))
	defer srv.Close()

	cfg := Config{
		Enabled:  true,
		Provider: "openai",
		BaseURL:  srv.URL,
		Model:    "gpt-4o-mini",
		APIKey:   "sk-test-123456",
	}
	snap := InsightsSnapshot{
		AsOfDate:        "2026-12-28",
		DisplayCurrency: "CNY",
		TotalMonthly:    300,
		VPSTraffic: []InsightVPSItem{
			{Name: "jp-idle-01", Vendor: "greencloud", MonthlyCost: 50, UsedGB: 30, QuotaGB: 1000, PercentUsed: 3, LowUtilization: true},
		},
	}
	report, err := GenerateCostInsights(context.Background(), srv.Client(), cfg, snap, "zh", time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("GenerateCostInsights failed: %v", err)
	}
	if !strings.Contains(seenPrompt, "jp-idle-01") || strings.Contains(seenPrompt, "sk-test-123456") {
		t.Fatalf("unexpected prompt content or leaked key")
	}
	if report.HealthScore != 100 {
		t.Fatalf("expected health_score clamped to 100, got %d", report.HealthScore)
	}
	if report.Currency != "CNY" || report.Language != "zh" || report.Model != "gpt-4o-mini" {
		t.Fatalf("unexpected report metadata: %+v", report)
	}
	if len(report.Highlights) != 1 {
		t.Fatalf("expected empty highlights filtered, got %+v", report.Highlights)
	}
	if len(report.Recommendations) != 2 {
		t.Fatalf("expected 2 recommendations, got %d", len(report.Recommendations))
	}
	if report.Recommendations[0].Severity != "high" || report.Recommendations[0].ID != "rec-1" || math.Abs(report.Recommendations[0].EstimatedMonthlySaving-50.13) > 1e-6 {
		t.Fatalf("expected high-severity recommendation sorted first and rounded, got %+v", report.Recommendations[0])
	}
	if report.Recommendations[1].EstimatedMonthlySaving != 0 {
		t.Fatalf("expected negative saving clamped to 0, got %+v", report.Recommendations[1])
	}
	if math.Abs(report.PotentialMonthlySaving-50.13) > 1e-6 {
		t.Fatalf("expected computed potential_monthly_saving=50.13, got %.2f", report.PotentialMonthlySaving)
	}
}

func TestGenerateCostInsightsGeminiAndSnapshotSanitization(t *testing.T) {
	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seenBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		content := "```json\n" + `{"summary":"All looks lean.","health_score":91,"potential_monthly_saving":12.5,"recommendations":[{"severity":"medium","category":"unknown_cat","title":"Switch to annual billing","summary":"Save ~15%","evidence":"Monthly 10 USD","action":"Consider annual","estimated_monthly_saving":12.5}]}` + "\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{"content": map[string]any{
					"parts": []map[string]any{
						{"text": "reasoning", "thought": true},
						{"text": content},
					},
				}},
			},
		})
	}))
	defer srv.Close()

	cfg := Config{
		Enabled:  true,
		Provider: "gemini",
		BaseURL:  srv.URL,
		Model:    "gemini-2.0-flash",
		APIKey:   "gem-secret-key",
	}
	balFalse := false
	snap := InsightsSnapshot{
		DisplayCurrency:    "USD",
		AccountingCurrency: "CNY",
		TotalMonthly:       42,
		VPSTraffic: []InsightVPSItem{
			{Name: "jp-01", PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31", ResetDay: 1, Tags: []string{"backup"}},
		},
		CloudAccounts: []InsightCloudItem{
			{Provider: "ctyun", AccountName: "CTYun", Currency: "CNY", CreditsApplied: 10, BalanceSupported: &balFalse},
		},
		AIAccounts: []InsightAIItem{
			{Provider: "openai", AccountName: "OpenAI", Currency: "USD", TotalUsage: 12, UsageOnly: true},
		},
		Electricity: &InsightPowerSummary{
			KWh30d: 300, Cost30d: 195, Source: "live", PowerSourceMode: "prometheus_fallback",
			TariffMode: "tiered", TierCycle: "annual", TariffCurrency: "CNY",
			Tiers: []InsightPowerTier{{UpToKWh: 2000, Rate: 0.6}, {UpToKWh: 5000, Rate: 0.65}, {UpToKWh: 0, Rate: 0.9}},
			CurrentBreakdown: []InsightPowerTierUsage{{Label: "Tier 2", KWh: 300, Rate: 0.65, Amount: 195}},
			RecentBills: []InsightPowerBill{{PaidDate: "2026-11-15", UsageKWh: 310, PaidAmount: 190, Currency: "CNY", DisplayAmount: 27}},
		},
		Domains: []InsightDomainItem{
			{Domain: "example.com", Registrar: "spaceship", ExpiresAt: "2027-06-01", Status: []string{"ok"}},
		},
		RecentBills: []InsightBillItem{
			{Title: "Box", Category: "vps", PaidDate: "2026-12-01", PaidAmount: 10, Currency: "USD", DisplayAmount: 10},
		},
	}
	rawSnap, _ := json.Marshal(snap)
	for _, forbidden := range []string{"secret", "api_key", "password", "linked_entity", "prometheus_node", "external_ref", "notes"} {
		if strings.Contains(strings.ToLower(string(rawSnap)), forbidden) {
			t.Fatalf("InsightsSnapshot unexpectedly contains field %q: %s", forbidden, string(rawSnap))
		}
	}

	report, err := GenerateCostInsights(context.Background(), srv.Client(), cfg, snap, "en", time.Now().UTC())
	if err != nil {
		t.Fatalf("Gemini GenerateCostInsights failed: %v", err)
	}
	for _, want := range []string{"tariff_mode", "current_breakdown", "balance_supported", "usage_only", "period_start"} {
		if !strings.Contains(seenBody, want) {
			t.Fatalf("expected Gemini prompt/payload to include %q", want)
		}
	}
	if report.HealthScore != 91 || report.PotentialMonthlySaving != 12.5 || report.Language != "en" {
		t.Fatalf("unexpected gemini report: %+v", report)
	}
	if report.Recommendations[0].Category != "cost_anomaly" {
		t.Fatalf("expected invalid category normalized to cost_anomaly, got %q", report.Recommendations[0].Category)
	}

	// Disabled LLM must fail loudly and mention Settings -> AI Assistant
	cfg.Enabled = false
	if _, err := GenerateCostInsights(context.Background(), srv.Client(), cfg, snap, "en", time.Now().UTC()); err == nil || !strings.Contains(err.Error(), "Settings -> AI Assistant") {
		t.Fatalf("expected AI Assistant disabled error, got %v", err)
	}
}

func TestGenerateCostInsightsUncollectedVPSTrafficRule(t *testing.T) {
	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seenBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		content := "```json\n" + `{"summary":"No idle finding without traffic telemetry.","health_score":80,"potential_monthly_saving":0,"recommendations":[]}` + "\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
		})
	}))
	defer srv.Close()

	cfg := Config{
		Enabled:  true,
		Provider: "openai",
		BaseURL:  srv.URL,
		Model:    "gpt-4o-mini",
		APIKey:   "sk-uncollected",
	}
	snap := InsightsSnapshot{
		AsOfDate:        "2026-12-29",
		DisplayCurrency: "CNY",
		IncludedScopes:  []string{"vps"},
		VPSTraffic: []InsightVPSItem{
			{
				Name:             "vps-no-telemetry",
				Vendor:           "hetzner",
				MonthlyCost:      35,
				UsedGB:           0,
				QuotaGB:          1000,
				PercentUsed:      0,
				TrafficCollected: false,
				ResourcesStatus:  "unlinked",
				LowUtilization:   false,
			},
		},
	}
	if _, err := GenerateCostInsights(context.Background(), srv.Client(), cfg, snap, "en", time.Now().UTC()); err != nil {
		t.Fatalf("GenerateCostInsights failed: %v", err)
	}
	if !strings.Contains(seenBody, `\"traffic_collected\":false`) || !strings.Contains(seenBody, `\"resources_status\":\"unlinked\"`) {
		t.Fatalf("expected traffic_collected=false and resources_status=unlinked in request JSON, got:\n%s", seenBody)
	}
	if !strings.Contains(seenBody, "when traffic_collected is false") || !strings.Contains(seenBody, "NEVER interpret used_gb: 0 or percent_used: 0") {
		t.Fatalf("expected explicit uncollected traffic rule in system prompt, got:\n%s", seenBody)
	}
}
