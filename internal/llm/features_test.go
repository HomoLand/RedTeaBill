package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSmartEntryVPSTrafficAndElectricityYTDNormalization(t *testing.T) {
	raw := `{"summary":"VPS + Electricity","items":[{"action":"create_subscription","name":"DMIT LAX","category":"vps","vendor":"DMIT","currency":"USD","amount":36.9,"billing_cycle":"annual","traffic_quota_gb":2048,"traffic_reset_day":15,"traffic_mode":"outbound","prometheus_node":" lax-01 "},{"action":"add_bill","name":"Dec Power","category":"electricity","currency":"CNY","amount":268.5,"paid_amount":268.5,"paid_date":"2026-12-28","usage_kwh":420,"ytd_cumulative_kwh":4920}]}`
	dec, err := decodeParsedJSON([]byte(raw))
	if err != nil {
		t.Fatalf("decodeParsedJSON error: %v", err)
	}
	res := reconcileAll(dec, nil, "", time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC))
	if len(res.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(res.Items))
	}
	vps := res.Items[0]
	if vps.TrafficQuotaGB != 2048 || vps.TrafficResetDay != 15 || vps.TrafficMode != "tx" || vps.PrometheusNode != "lax-01" {
		t.Fatalf("unexpected normalized VPS traffic fields: %+v", vps)
	}
	elec := res.Items[1]
	if elec.UsageKWh != 420 || elec.YTDCumulativeKWh != 4920 || elec.YTDYear != 2026 || elec.YTDMonth != 12 {
		t.Fatalf("unexpected normalized electricity YTD fields: %+v", elec)
	}
}

func TestGenerateDigestAndPromQLAndRenewalAndQA(t *testing.T) {
	var lastSys string
	var lastUser string
	mode := "digest"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range req.Messages {
			if m.Role == "system" {
				lastSys = m.Content
			} else if m.Role == "user" {
				lastUser = m.Content
			}
		}
		var reply string
		switch mode {
		case "digest":
			reply = "```json\n{\"title\":\"12月账单月报\",\"body\":\"- 总支出 ¥520.00\\n- 预算剩余 ¥280.00\",\"severity\":\"warning\"}\n```"
		case "promql":
			reply = "```json\n{\"summary\":\"Generated VPS expressions\",\"items\":[{\"goal\":\"vps_tx\",\"expr\":\"sum(increase(node_network_transmit_bytes_total{instance=~\\\"{{node}}.*\\\"}[{{window}}]))\",\"explanation\":\"Outbound traffic bytes\",\"matched_metrics\":[\"node_network_transmit_bytes_total\"],\"notes\":\"ok\"},{\"goal\":\"vps_rx\",\"expr\":\"sum(increase(node_network_receive_bytes_total{instance=~\\\"{{node}}.*\\\"}[{{window}}]))\",\"explanation\":\"Inbound traffic bytes\",\"matched_metrics\":[\"node_network_receive_bytes_total\"]},{\"goal\":\"vps_tx\",\"expr\":\"duplicate_should_be_dropped\",\"explanation\":\"dup\"},{\"goal\":\"node_cpu\",\"expr\":\"100 * (1 - avg(rate(node_cpu_seconds_total{instance=~\\\"{{node}}.*\\\",mode=\\\"idle\\\"}[7d])))\",\"explanation\":\"CPU 7d avg\"}]}\n```"
		case "promql_flat":
			reply = "```json\n{\"goal\":\"power_30d\",\"expr\":\"sum(avg_over_time(hass_entity_power_w[30d])) * 720 / 1000\",\"explanation\":\"Convert watts to 30d kWh\",\"matched_metrics\":[\"hass_entity_power_w\"]}\n```"
		case "renewal":
			reply = "```json\n{\"verdict\":\"downgrade\",\"headline\":\"Promo expired and traffic low\",\"summary\":\"Consider downsizing\",\"reasons\":[\"Paid $10 vs list $25\",\"Used 3%\"],\"suggested_action\":\"Check smaller tier\",\"estimated_annual_saving\":180}\n```"
		case "qa":
			reply = "```json\n{\"answer\":\"今年域名共花费 ¥188.00\",\"key_metrics\":[{\"label\":\"域名支出\",\"value\":\"¥188.00\"}],\"matched_items\":[{\"name\":\"example.com\",\"amount\":\"¥68.00\"}],\"suggested_nav\":{\"page\":\"subscriptions\",\"sub_tab\":\"bills\",\"category\":\"domain\",\"label\":\"查看域名账单\"}}\n```"
		case "qa_long_nav":
			reply = "```json\n{\"answer\":\"ok\",\"suggested_nav\":{\"page\":\"subscriptions\",\"sub_tab\":\"bills\",\"category\":\"" + strings.Repeat("c", 60) + "\",\"query\":\"" + strings.Repeat("q", 200) + "\",\"label\":\"" + strings.Repeat("l", 120) + "\"}}\n```"
		case "renewal_empty":
			reply = "```json\n{\"verdict\":\"renew\",\"headline\":\"  \",\"summary\":\"\"}\n```"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": reply}}},
		})
	}))
	defer srv.Close()

	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv.URL, Model: "gpt-test", APIKey: "sk-test"}
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)

	// 1. Digest
	mode = "digest"
	dg, err := GenerateDigest(context.Background(), srv.Client(), cfg, InsightsSnapshot{
		DisplayCurrency: "CNY",
		IncludedScopes:  []string{"subscriptions"},
		TotalMonthly:    520,
		MonthlyBudget:   800,
	}, "monthly", "2026-12", "zh", now)
	if err != nil {
		t.Fatalf("GenerateDigest failed: %v", err)
	}
	if dg.Severity != "warning" || dg.PeriodKey != "2026-12" || !strings.Contains(lastSys, "traffic_collected=false") {
		t.Fatalf("unexpected digest result: %+v", dg)
	}

	// 2. PromQL (multi-item auto-inferred goals with existing reference exprs)
	mode = "promql"
	pq, err := GeneratePromQLAssist(context.Background(), srv.Client(), cfg, PromQLAssistRequest{
		Goal:        "auto",
		ContextTab:  "power",
		Description: "help write VPS collection promql",
		CurrentExprs: map[string]string{
			"power_30d": "sum(increase(ha_energy_kwh[30d]))",
		},
		AvailableMetrics: []string{"node_network_transmit_bytes_total"},
		Lang:             "zh",
	})
	if err != nil {
		t.Fatalf("GeneratePromQLAssist failed: %v", err)
	}
	if len(pq.Items) != 3 || pq.Items[0].Goal != "vps_tx" || pq.Items[1].Goal != "vps_rx" || pq.Items[2].Goal != "node_cpu" {
		t.Fatalf("expected deduplicated multi-item PromQL result [vps_tx vps_rx node_cpu], got %+v", pq)
	}
	if !strings.Contains(pq.Items[0].Expr, "node_network_transmit_bytes_total") || len(pq.Items[0].MatchedMetrics) != 1 {
		t.Fatalf("unexpected first PromQL item: %+v", pq.Items[0])
	}
	if !strings.Contains(lastSys, "Automatically infer") || !strings.Contains(lastSys, "reference") || !strings.Contains(lastUser, "ha_energy_kwh") {
		t.Fatalf("expected auto/reference instructions and current_exprs in prompt, sys=%s user=%s", lastSys, lastUser)
	}

	// Explicit goal stays locked to the caller-requested goal (1 item)
	pqExplicit, err := GeneratePromQLAssist(context.Background(), srv.Client(), cfg, PromQLAssistRequest{
		Goal:        "power_30d",
		Description: "use hass_entity_power_w",
		Lang:        "zh",
	})
	if err != nil {
		t.Fatalf("GeneratePromQLAssist explicit failed: %v", err)
	}
	if len(pqExplicit.Items) != 1 || pqExplicit.Items[0].Goal != "power_30d" {
		t.Fatalf("expected 1 item locked to power_30d, got %+v", pqExplicit)
	}

	// Flat single-object LLM response fallback still decodes into 1-item Items slice
	mode = "promql_flat"
	pqFlat, err := GeneratePromQLAssist(context.Background(), srv.Client(), cfg, PromQLAssistRequest{
		Goal:        "auto",
		Description: "use hass_entity_power_w",
		Lang:        "zh",
	})
	if err != nil {
		t.Fatalf("GeneratePromQLAssist flat fallback failed: %v", err)
	}
	if len(pqFlat.Items) != 1 || pqFlat.Items[0].Goal != "power_30d" || !strings.Contains(pqFlat.Items[0].Expr, "hass_entity_power_w") {
		t.Fatalf("unexpected flat fallback PromQL result: %+v", pqFlat)
	}

	// 3. Renewal Advisor
	mode = "renewal"
	adv, err := GenerateRenewalAdvice(context.Background(), srv.Client(), cfg, RenewalDossier{
		Currency:     "USD",
		Name:         "JP Box",
		Category:     "vps",
		BillingCycle: "annual",
		Amount:       25,
		MonthlyCost:  2.08,
		AnnualCost:   25,
		VPSUsage:     &RenewalVPSUsage{TrafficCollected: false, UsedGB: 0, QuotaGB: 1000},
	}, "en", now)
	if err != nil {
		t.Fatalf("GenerateRenewalAdvice failed: %v", err)
	}
	if adv.Verdict != "downgrade" || adv.EstimatedAnnualSaving != 180 || !strings.Contains(lastSys, "traffic_collected is false") {
		t.Fatalf("unexpected renewal advice: %+v", adv)
	}

	// 4. QA
	mode = "qa"
	qa, err := AnswerLedgerQuestion(context.Background(), srv.Client(), cfg, LedgerQAContext{
		DisplayCurrency: "CNY",
		IncludedScopes:  []string{"subscriptions"},
		YTD:             &QAYearBillsSummary{Year: 2026, TotalPaid: 188, BillCount: 3},
	}, "今年域名花了多少", "zh", now)
	if err != nil {
		t.Fatalf("AnswerLedgerQuestion failed: %v", err)
	}
	if qa.SuggestedNav == nil || qa.SuggestedNav.Page != "subscriptions" || qa.SuggestedNav.SubTab != "bills" || !strings.Contains(lastUser, "188") {
		t.Fatalf("unexpected QA result: %+v", qa)
	}

	// 5. Empty renewal advice rejected
	mode = "renewal_empty"
	if _, err := GenerateRenewalAdvice(context.Background(), srv.Client(), cfg, RenewalDossier{Currency: "USD", Name: "Empty"}, "en", now); err == nil {
		t.Fatalf("expected error on empty renewal advice headline+summary")
	}

	// 6. Oversized QA nav fields clamped
	mode = "qa_long_nav"
	qaLong, err := AnswerLedgerQuestion(context.Background(), srv.Client(), cfg, LedgerQAContext{DisplayCurrency: "CNY"}, "test", "en", now)
	if err != nil {
		t.Fatalf("AnswerLedgerQuestion long nav failed: %v", err)
	}
	if qaLong.SuggestedNav == nil || len([]rune(qaLong.SuggestedNav.Category)) != 40 || len([]rune(qaLong.SuggestedNav.Query)) != 120 || len([]rune(qaLong.SuggestedNav.Label)) != 80 {
		t.Fatalf("expected clamped nav fields (40/120/80), got %+v", qaLong.SuggestedNav)
	}
}
