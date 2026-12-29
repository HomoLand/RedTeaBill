package llm

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

func newMockOpenAIServer(t *testing.T, handler func(turn int, body string) string) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		raw, _ := json.Marshal(req)
		mu.Lock()
		turn := len(calls)
		calls = append(calls, string(raw))
		mu.Unlock()
		content := handler(turn, string(raw))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestAdaptCustomAPI(t *testing.T) {
	srv, _ := newMockOpenAIServer(t, func(_ int, body string) string {
		if !strings.Contains(body, "remain_quota") {
			t.Errorf("expected sample JSON in prompt, got %s", body)
		}
		return "```json\n{\"endpoint_url\":\"https://api.example.com/api/user/self\",\"auth_header\":\"Authorization\",\"auth_prefix\":\"Bearer \",\"balance_path\":\"data.remain_quota\",\"usage_path\":\"data.used_quota\",\"currency\":\"USD\",\"scale_divisor\":500000,\"usage_only\":false,\"explanation\":\"OneAPI quota scaled by 500000\",\"warnings\":[]}\n```"
	})
	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}
	res, err := AdaptCustomAPI(context.Background(), srv.Client(), cfg, APIAdaptRequest{
		SampleJSON: `{"data":{"remain_quota":2500000,"used_quota":500000}}`,
		Lang:       "en",
	})
	if err != nil {
		t.Fatalf("AdaptCustomAPI: %v", err)
	}
	if res.BalancePath != "data.remain_quota" || res.UsagePath != "data.used_quota" || res.ScaleDivisor != 500000 {
		t.Fatalf("unexpected adapt result: %#v", res)
	}

	// Invalid inferred endpoint_url (e.g. file://) is ignored with warning
	badSrv, _ := newMockOpenAIServer(t, func(_ int, _ string) string {
		return "```json\n{\"endpoint_url\":\"file:///etc/passwd\",\"balance_path\":\"data.balance\",\"scale_divisor\":1}\n```"
	})
	badCfg := Config{Enabled: true, Provider: "openai", BaseURL: badSrv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}
	badRes, err := AdaptCustomAPI(context.Background(), badSrv.Client(), badCfg, APIAdaptRequest{
		SampleJSON: `{"data":{"balance":10}}`,
		Lang:       "en",
	})
	if err != nil || badRes.EndpointURL != "" || len(badRes.Warnings) == 0 {
		t.Fatalf("expected invalid inferred endpoint_url stripped with warning, got %#v err=%v", badRes, err)
	}
}

func TestParseBulkStatement(t *testing.T) {
	srv, _ := newMockOpenAIServer(t, func(_ int, body string) string {
		if !strings.Contains(body, "Alipay") {
			t.Errorf("expected statement content in prompt")
		}
		return "```json\n{\"summary\":\"2 items parsed\",\"items\":[{\"action\":\"add_bill\",\"name\":\"Cloudflare\",\"category\":\"domain\",\"vendor\":\"Cloudflare\",\"currency\":\"USD\",\"paid_amount\":10.44,\"paid_date\":\"2026-12-01\"},{\"action\":\"create_subscription\",\"name\":\"Hetzner CAX11\",\"category\":\"vps\",\"vendor\":\"Hetzner\",\"currency\":\"EUR\",\"amount\":4.5,\"billing_cycle\":\"monthly\"}]}\n```"
	})
	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}
	res, err := ParseBulkStatement(context.Background(), srv.Client(), cfg, "Alipay CSV\n2026-12-01,Cloudflare,10.44\n", "alipay.csv", nil, time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ParseBulkStatement: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(res.Items))
	}
}

func TestGenerateAlertAttribution(t *testing.T) {
	srv, _ := newMockOpenAIServer(t, func(_ int, body string) string {
		if !strings.Contains(body, "monthly_budget_exceeded") {
			t.Errorf("expected rule type in prompt")
		}
		return "<think>reasoning</think>主要因电费逼近第二阶梯导致超预算。\n建议检查机房待机功耗并适当上调预警阈值。"
	})
	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}
	out, err := GenerateAlertAttribution(context.Background(), srv.Client(), cfg, "monthly_budget_exceeded", "预算超支", "本月支出 105%", InsightsSnapshot{DisplayCurrency: "CNY"}, "zh", time.Now())
	if err != nil {
		t.Fatalf("GenerateAlertAttribution: %v", err)
	}
	if strings.Contains(out, "<think>") || !strings.Contains(out, "第二阶梯") {
		t.Fatalf("unexpected attribution output: %q", out)
	}

	// Fenced text block strips opening language tag cleanly
	fenceSrv, _ := newMockOpenAIServer(t, func(_ int, _ string) string {
		return "```text\nRoot cause: high disk.\nAction: prune logs.\n```"
	})
	fenceCfg := Config{Enabled: true, Provider: "openai", BaseURL: fenceSrv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}
	fenced, err := GenerateAlertAttribution(context.Background(), fenceSrv.Client(), fenceCfg, "vps_traffic_high", "High", "90%", InsightsSnapshot{DisplayCurrency: "USD"}, "en", time.Now())
	if err != nil || strings.HasPrefix(fenced, "text") || !strings.Contains(fenced, "Root cause: high disk.") {
		t.Fatalf("expected fenced text stripped cleanly, got %q err=%v", fenced, err)
	}
}

func TestEvaluateWhatIf(t *testing.T) {
	srv, _ := newMockOpenAIServer(t, func(_ int, _ string) string {
		return "```json\n{\"verdict\":\"caution\",\"headline\":\"Overlaps with Tokyo VPS\",\"summary\":\"Similar region\",\"candidate\":{\"name\":\"RackNerd LA\",\"category\":\"vps\",\"vendor\":\"RackNerd\",\"amount\":24,\"currency\":\"USD\",\"billing_cycle\":\"annual\"},\"overlapping_assets\":[{\"name\":\"GreenCloud Tokyo\",\"category\":\"vps\",\"reason\":\"Same proxy role\"}],\"pros\":[\"Cheap\"],\"cons\":[\"Redundant\"],\"suggested_action\":\"Consider replacing\"}\n```"
	})
	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}
	rep, err := EvaluateWhatIf(context.Background(), srv.Client(), cfg, LedgerQAContext{DisplayCurrency: "CNY"}, 4.0, "RackNerd LA $24/year", nil, "en", time.Now())
	if err != nil {
		t.Fatalf("EvaluateWhatIf: %v", err)
	}
	if rep.Verdict != "caution" || rep.Candidate.Name != "RackNerd LA" || len(rep.OverlappingAssets) != 1 {
		t.Fatalf("unexpected what-if report: %#v", rep)
	}
}

func TestRunAssistantTurnIntents(t *testing.T) {
	srv, calls := newMockOpenAIServer(t, func(turn int, body string) string {
		if turn == 1 && !strings.Contains(body, "Previous Q") {
			t.Errorf("expected multi-turn history in second call")
		}
		if turn == 0 {
			return "```json\n{\"intent\":\"qa\",\"answer\":\"Previous A\",\"suggested_nav\":{\"page\":\"subscriptions\",\"sub_tab\":\"drafts\",\"label\":\"Drafts\"}}\n```"
		}
		return "```json\n{\"intent\":\"mutate\",\"answer\":\"Ready to retire old VPS\",\"proposed_actions\":[{\"type\":\"update_subscription\",\"summary\":\"Retire Tokyo VPS\",\"target_id\":\"sub-1\",\"update_sub\":{\"status\":\"retired\"}}]}\n```"
	})
	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}
	r1, err := RunAssistantTurn(context.Background(), srv.Client(), cfg, LedgerQAContext{DisplayCurrency: "CNY"}, 4, nil, nil, nil, "Previous Q", nil, "auto", "en", time.Now())
	if err != nil || r1.Intent != "qa" || r1.SuggestedNav == nil || r1.SuggestedNav.SubTab != "drafts" {
		t.Fatalf("turn 1 failed: %#v err=%v", r1, err)
	}
	r2, err := RunAssistantTurn(context.Background(), srv.Client(), cfg, LedgerQAContext{DisplayCurrency: "CNY"}, 4, []ExistingSubscription{{ID: "sub-1", Name: "Tokyo VPS"}}, nil, []ChatMessage{{Role: "user", Content: "Previous Q"}, {Role: "assistant", Content: "Previous A"}}, "retire it", nil, "auto", "en", time.Now())
	if err != nil || r2.Intent != "mutate" || len(r2.ProposedActions) != 1 || r2.ProposedActions[0].TargetID != "sub-1" {
		t.Fatalf("turn 2 failed: %#v err=%v", r2, err)
	}
	if len(*calls) != 2 {
		t.Fatalf("expected 2 LLM calls, got %d", len(*calls))
	}
}

func TestAnalyzeConsolidationDeterministicHeadroomAndSavings(t *testing.T) {
	srv, _ := newMockOpenAIServer(t, func(_ int, _ string) string {
		return "```json\n" + `{"summary":"Merge idle node into target","moves":[{"source_nodes":["Idle-A"],"target_node":"Target-B","rationale":"Low load","latest_cancel_date":"2027-01-20"},{"source_nodes":["Heavy-C"],"target_node":"Hot-D","rationale":"Risky merge","latest_cancel_date":"not-a-date"}]}` + "\n```"
	})

	cpu10, cpu20, cpu50, cpu40 := 10.0, 20.0, 50.0, 40.0
	summary := renewal.VPSEfficiencySummary{
		Items: []renewal.VPSEfficiencyItem{
			{Name: "Idle-A", MonthlyCost: 30, CPUAvg7dPct: &cpu10, Tier: "idle"},
			{Name: "Target-B", MonthlyCost: 50, CPUAvg7dPct: &cpu20, Tier: "balanced"},
			{Name: "Heavy-C", MonthlyCost: 40, CPUAvg7dPct: &cpu50, Tier: "balanced"},
			{Name: "Hot-D", MonthlyCost: 60, CPUAvg7dPct: &cpu40, Tier: "workhorse"},
		},
	}

	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv.URL, APIKey: "sk-test", Model: "gpt-test"}
	plan, err := AnalyzeConsolidation(context.Background(), srv.Client(), cfg, summary, "CNY", 4.0, "zh")
	if err != nil {
		t.Fatalf("AnalyzeConsolidation failed: %v", err)
	}
	if len(plan.Moves) != 2 {
		t.Fatalf("expected 2 moves, got %d", len(plan.Moves))
	}
	if !plan.Moves[0].SafeHeadroom || math.Abs(plan.Moves[0].MonthlySaving-30) > 1e-6 || plan.Moves[0].LatestCancelDate != "2027-01-20" {
		t.Fatalf("expected safe move saving 30, got %+v", plan.Moves[0])
	}
	if plan.Moves[1].SafeHeadroom || plan.Moves[1].LatestCancelDate != "" {
		t.Fatalf("expected projected 90%% CPU move unsafe with invalid date cleared: %+v", plan.Moves[1])
	}
	if math.Abs(plan.EstimatedAnnualSaving-840) > 1e-6 || math.Abs(plan.EstimatedAnnualRTB-210) > 1e-6 {
		t.Fatalf("unexpected totals: %+v", plan)
	}

	// Non-finite source costs / RTB unit price are ignored safely
	nanVal := math.NaN()
	nanSummary := renewal.VPSEfficiencySummary{
		Items: []renewal.VPSEfficiencyItem{
			{Name: "Idle-A", MonthlyCost: math.Inf(1), CPUAvg7dPct: &nanVal, Tier: "idle"},
			{Name: "Target-B", MonthlyCost: 50, CPUAvg7dPct: &cpu20, Tier: "balanced"},
		},
	}
	nanPlan, err := AnalyzeConsolidation(context.Background(), srv.Client(), cfg, nanSummary, "CNY", math.NaN(), "en")
	if err != nil {
		t.Fatalf("AnalyzeConsolidation NaN input failed: %v", err)
	}
	if math.IsNaN(nanPlan.EstimatedAnnualSaving) || math.IsInf(nanPlan.EstimatedAnnualSaving, 0) || nanPlan.EstimatedAnnualRTB != 0 {
		t.Fatalf("expected finite sanitized totals, got %+v", nanPlan)
	}
}

func TestParseBillingEmailLifecycleStages(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	srv1, _ := newMockOpenAIServer(t, func(_ int, _ string) string {
		return "```json\n" + `{
			"stage": "confirmed",
			"vendor": "Hetzner",
			"invoice_number": "INV-2026-1288",
			"amount": 4.51,
			"currency": "eur",
			"period_start": "2027-01-01",
			"period_end": "2027-02-01",
			"matched_thread_key": "hetzner:inv-2026-1288",
			"summary": "Hetzner 续费已确认",
			"entry": {
				"action": "add_bill",
				"name": "Hetzner Falkenstein",
				"category": "vps",
				"amount": 4.51,
				"currency": "EUR"
			}
		}` + "\n```"
	})
	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv1.URL, APIKey: "sk-test", Model: "gpt-test"}

	res, err := ParseBillingEmail(
		t.Context(), srv1.Client(), cfg,
		"billing@hetzner.com", "Service renewed INV-2026-1288", "Your server is renewed through 2027-02-01.",
		now.Format(time.RFC3339), nil,
		[]EmailThreadHint{{InvoiceKey: "hetzner:inv-2026-1288", Stage: "paid", Vendor: "hetzner", InvoiceNumber: "INV-2026-1288", Amount: 4.51, Currency: "EUR"}},
		"zh", now,
	)
	if err != nil {
		t.Fatalf("ParseBillingEmail confirmed: %v", err)
	}
	if res.Stage != "confirmed" || res.MatchedThreadKey != "hetzner:inv-2026-1288" || res.Currency != "EUR" || res.PeriodEnd != "2027-02-01" {
		t.Fatalf("unexpected confirmed result: %+v", res)
	}
	if res.Entry == nil || res.Entry.PaidAmount != 4.51 || res.Entry.Vendor != "Hetzner" {
		t.Fatalf("expected normalized entry, got %+v", res.Entry)
	}

	srv2, _ := newMockOpenAIServer(t, func(_ int, _ string) string {
		return "```json\n" + `{"stage":"irrelevant","summary":"newsletter","entry":{"name":"ignore"}}` + "\n```"
	})
	cfg2 := Config{Enabled: true, Provider: "openai", BaseURL: srv2.URL, APIKey: "sk-test", Model: "gpt-test"}
	res2, err := ParseBillingEmail(t.Context(), srv2.Client(), cfg2, "news@blog.dev", "Weekly", "Read more", now.Format(time.RFC3339), nil, nil, "en", now)
	if err != nil {
		t.Fatalf("ParseBillingEmail irrelevant: %v", err)
	}
	if res2.Stage != "irrelevant" || res2.Entry != nil {
		t.Fatalf("expected irrelevant with nil entry, got %+v", res2)
	}
}

func TestExtractAllowlistedURLsAndSSRF(t *testing.T) {
	allowed := []string{"lowendtalk.com", "nodeseek.com"}
	text := "Check https://www.lowendtalk.com/discussion/123/bf-deal and https://evil.example.com/steal plus https://user:pass@lowendtalk.com/x and https://lowendtalk.com@evil.com/y and https://nodeseek.com/post-42."
	entities := []string{"https://lowendtalk.com/discussion/999/extra", "https://127.0.0.1/admin"}

	urls := ExtractAllowlistedURLs(text, entities, allowed)
	if len(urls) != 2 {
		t.Fatalf("expected capped 2 allowlisted URLs, got %+v", urls)
	}
	for _, u := range urls {
		if strings.Contains(u, "evil.example.com") || strings.Contains(u, "127.0.0.1") || strings.Contains(u, "@") {
			t.Fatalf("disallowed URL leaked: %s", u)
		}
	}

	blocked := []string{
		"127.0.0.1", "10.0.0.1", "100.64.0.1", "0.0.0.1", "198.18.0.1", "240.0.0.1",
		"::ffff:127.0.0.1", "::ffff:100.64.0.1", "64:ff9b::127.0.0.1", "64:ff9b:1::1",
		"2002:7f00:1::1", "2001:0000:4136:e378:8000:63bf:3fff:fdd2",
	}
	for _, ip := range blocked {
		if !isBlockedOfferIP(net.ParseIP(ip)) {
			t.Fatalf("expected IP %s to be blocked", ip)
		}
	}
	allowedIPs := []string{"1.1.1.1", "64:ff9b::1.1.1.1"}
	for _, ip := range allowedIPs {
		if isBlockedOfferIP(net.ParseIP(ip)) {
			t.Fatalf("expected IP %s to be allowed", ip)
		}
	}
}

func TestExtractHTMLTextAndFetchWithTestTransport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>BF VPS $15/yr</title><script>alert(1)</script><style>body{color:red}</style></head><body><h1>2C2G 2TB</h1><p>Price: $15/year &amp; NVMe</p></body></html>`))
	}))
	defer srv.Close()

	u := strings.TrimPrefix(srv.URL, "http://")
	host := u
	if h, _, err := net.SplitHostPort(u); err == nil {
		host = h
	}
	pages := fetchOfferPagesWithGuard(context.Background(), srv.Client(), []string{srv.URL}, []string{host}, false)
	if len(pages) != 1 {
		t.Fatalf("expected 1 page, got %d", len(pages))
	}
	if pages[0].Title != "BF VPS $15/yr" {
		t.Fatalf("unexpected title: %q", pages[0].Title)
	}
	if strings.Contains(pages[0].Excerpt, "alert(1)") || !strings.Contains(pages[0].Excerpt, "$15/year & NVMe") {
		t.Fatalf("unexpected excerpt: %q", pages[0].Excerpt)
	}
	ctxStr := FormatOfferPagesContext("LowEndTalk Offers", pages)
	if !strings.Contains(ctxStr, "[Forwarded from: LowEndTalk Offers]") || !strings.Contains(ctxStr, "BF VPS $15/yr") {
		t.Fatalf("unexpected formatted context: %q", ctxStr)
	}
}

func TestQAVisualAndWhatIfNormalization(t *testing.T) {
	if got := normalizeQAVisual(nil); got != nil {
		t.Fatalf("expected nil for nil input, got %+v", got)
	}
	if got := normalizeQAVisual(&QAVisual{Type: "scatter", Data: []QAVisualPoint{{Label: "A", Value: 1}}}); got != nil {
		t.Fatalf("expected nil for unsupported chart type, got %+v", got)
	}

	pts := make([]QAVisualPoint, 0, 18)
	vInf := math.Inf(1)
	pts = append(pts,
		QAVisualPoint{Label: "   ", Value: 10},
		QAVisualPoint{Label: "bad-nan", Value: math.NaN()},
		QAVisualPoint{Label: "bad-inf", Value: math.Inf(-1)},
		QAVisualPoint{Label: "keep-drop-v2", Value: 12.3456, Value2: &vInf},
	)
	for i := 0; i < 15; i++ {
		v2 := float64(i) + 0.666
		pts = append(pts, QAVisualPoint{Label: "Item", Value: float64(i) + 0.1234, Value2: &v2})
	}
	bar := normalizeQAVisual(&QAVisual{Type: " BAR ", Title: "  Top Vendors  ", Unit: " CNY ", Data: pts})
	if bar == nil || bar.Type != "bar" || bar.Title != "Top Vendors" || bar.Unit != "CNY" || len(bar.Data) != 12 {
		t.Fatalf("unexpected bar visual: %+v", bar)
	}
	if bar.Data[0].Label != "keep-drop-v2" || bar.Data[0].Value != 12.35 || bar.Data[0].Value2 != nil {
		t.Fatalf("unexpected first bar point: %+v", bar.Data[0])
	}
	if bar.Data[1].Value != 0.12 || bar.Data[1].Value2 == nil || *bar.Data[1].Value2 != 0.67 {
		t.Fatalf("unexpected rounding on second bar point: %+v", bar.Data[1])
	}

	rows := [][]string{{}}
	for i := 0; i < 14; i++ {
		rows = append(rows, []string{" r ", "1", "2"})
	}
	tbl := normalizeQAVisual(&QAVisual{Type: "table", Columns: []string{"C1", "C2", "C3", "C4", "C5", "C6"}, Rows: rows})
	if tbl == nil || len(tbl.Columns) != 5 || len(tbl.Rows) != 12 || len(tbl.Rows[0]) != 5 || tbl.Rows[0][0] != "r" {
		t.Fatalf("unexpected table visual: %+v", tbl)
	}

	// What-if normalization: deal_grade fallback, NaN/Inf guards, invalid cancel date stripped
	nanVal := math.NaN()
	rep := &WhatIfReport{
		Verdict: "skip",
		PeerComparisons: []WhatIfPeerComparison{
			{Name: "PeerA", MonthlyCost: math.Inf(1), UtilPct: &nanVal},
		},
		TradeInPlan: &WhatIfTradeInPlan{
			ReplaceTargets:   []string{"OldVPS"},
			NetMonthlyDelta:  math.NaN(),
			NetAnnualRTB:     math.Inf(-1),
			LatestCancelDate: "soon",
			Summary:          "Drop old VPS",
		},
	}
	normalizeWhatIfReport(rep, "CNY", "test-model", time.Now())
	if rep.DealGrade != "pass" {
		t.Fatalf("expected deal_grade pass for skip, got %q", rep.DealGrade)
	}
	if len(rep.PeerComparisons) != 1 || rep.PeerComparisons[0].MonthlyCost != 0 || rep.PeerComparisons[0].UtilPct != nil {
		t.Fatalf("unexpected sanitized peer comparison: %+v", rep.PeerComparisons)
	}
	if rep.TradeInPlan == nil || rep.TradeInPlan.NetMonthlyDelta != 0 || rep.TradeInPlan.NetAnnualRTB != 0 || rep.TradeInPlan.LatestCancelDate != "" {
		t.Fatalf("unexpected sanitized trade-in plan: %+v", rep.TradeInPlan)
	}
}

func TestThinkTagSplitterAcrossChunks(t *testing.T) {
	var thoughts, texts strings.Builder
	sp := newThinkTagSplitter(func(ev StreamEvent) {
		if ev.Kind == "thought" {
			thoughts.WriteString(ev.Delta)
		} else {
			texts.WriteString(ev.Delta)
		}
	})
	for _, ch := range []string{"<th", "ink>step ", "1</t", "hink>{\"ans", "wer\":\"ok\"}"} {
		sp.Feed(ch)
	}
	sp.Flush()
	if thoughts.String() != "step 1" {
		t.Fatalf("unexpected thought: %q", thoughts.String())
	}
	if texts.String() != `{"answer":"ok"}` || sp.Output() != `{"answer":"ok"}` {
		t.Fatalf("unexpected text/output: %q / %q", texts.String(), sp.Output())
	}

	// Regression: Unicode runes whose lowercase form expands in byte length (e.g. U+0130 'İ')
	// must not shift byte indices or panic when splitting <think> tags.
	thoughts.Reset()
	texts.Reset()
	sp2 := newThinkTagSplitter(func(ev StreamEvent) {
		if ev.Kind == "thought" {
			thoughts.WriteString(ev.Delta)
		} else {
			texts.WriteString(ev.Delta)
		}
	})
	sp2.Feed("İstanbul <THINK>r</TH")
	sp2.Feed("INK>done")
	sp2.Flush()
	if thoughts.String() != "r" || texts.String() != "İstanbul done" || sp2.Output() != "İstanbul done" {
		t.Fatalf("unicode byte-offset bug: thoughts=%q texts=%q out=%q", thoughts.String(), texts.String(), sp2.Output())
	}
}

func TestOpenAIStreamReasoningAndJSONFallback(t *testing.T) {
	// 1. SSE stream with reasoning_content + content chunks
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"checking \"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"totals\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"answer\\\":\\\"hi\\\"}\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var thoughts strings.Builder
	ctx := WithStreamObserver(context.Background(), func(ev StreamEvent) {
		if ev.Kind == "thought" {
			thoughts.WriteString(ev.Delta)
		}
	})
	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv.URL, APIKey: "sk-test", Model: "deepseek-reasoner"}
	out, err := completeText(ctx, srv.Client(), cfg, "sys", "hi", nil)
	if err != nil {
		t.Fatalf("completeText SSE failed: %v", err)
	}
	if thoughts.String() != "checking totals" || out != `{"answer":"hi"}` {
		t.Fatalf("unexpected SSE result: thoughts=%q out=%q", thoughts.String(), out)
	}

	// 2. Non-SSE JSON fallback
	srvJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"reasoning_content":"fallback think","content":"{\"answer\":\"json\"}"}}]}`)
	}))
	defer srvJSON.Close()
	thoughts.Reset()
	cfg2 := Config{Enabled: true, Provider: "openai", BaseURL: srvJSON.URL, APIKey: "sk-test", Model: "gpt-4o-mini"}
	out2, err := completeText(ctx, srvJSON.Client(), cfg2, "sys", "hi", nil)
	if err != nil {
		t.Fatalf("completeText JSON fallback failed: %v", err)
	}
	if thoughts.String() != "fallback think" || out2 != `{"answer":"json"}` {
		t.Fatalf("unexpected fallback result: thoughts=%q out=%q", thoughts.String(), out2)
	}
}

func TestGeminiStreamThoughtAndText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "alt=sse") || !strings.Contains(r.URL.Path, "streamGenerateContent") {
			t.Fatalf("unexpected gemini stream endpoint: %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"plan \",\"thought\":true}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"{\\\"answer\\\":\\\"done\\\"}\"}]}}]}\n\n")
	}))
	defer srv.Close()

	var thoughts strings.Builder
	ctx := WithStreamObserver(context.Background(), func(ev StreamEvent) {
		if ev.Kind == "thought" {
			thoughts.WriteString(ev.Delta)
		}
	})
	cfg := Config{Enabled: true, Provider: "gemini", BaseURL: srv.URL, APIKey: "gk-test", Model: "gemini-2.5-flash"}
	out, err := completeText(ctx, srv.Client(), cfg, "sys", "hi", nil)
	if err != nil {
		t.Fatalf("gemini stream failed: %v", err)
	}
	if thoughts.String() != "plan " || out != `{"answer":"done"}` {
		t.Fatalf("unexpected gemini stream result: thoughts=%q out=%q", thoughts.String(), out)
	}
}

func TestAssistantSuggestionsNormalization(t *testing.T) {
	raw := []string{
		" - Check idle VPS ",
		"1. Check idle VPS",
		"• Show top vendors\nthis year",
		"Repeat me",
		"* " + strings.Repeat("x", 80),
		"Fourth item should be dropped",
	}
	got := normalizeAssistantSuggestions(raw, "repeat me")
	if len(got) != 3 {
		t.Fatalf("expected 3 normalized suggestions, got %d: %#v", len(got), got)
	}
	if got[0] != "Check idle VPS" || got[1] != "Show top vendors this year" {
		t.Fatalf("unexpected normalized values: %#v", got)
	}
	if len([]rune(got[2])) != 60 {
		t.Fatalf("expected 60-rune clamp, got %d (%q)", len([]rune(got[2])), got[2])
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"intent\":\"qa\",\"answer\":\"OK\",\"suggestions\":[\"Next A\",\"Next B\"]}"}}]}`)
	}))
	defer srv.Close()

	cfg := Config{Enabled: true, Provider: "openai", BaseURL: srv.URL, APIKey: "sk-test", Model: "gpt-4o-mini"}
	res, err := RunAssistantTurn(context.Background(), srv.Client(), cfg, LedgerQAContext{DisplayCurrency: "CNY"}, 0, nil, nil, nil, "What is spend?", nil, "auto", "en", time.Now())
	if err != nil {
		t.Fatalf("RunAssistantTurn failed: %v", err)
	}
	if len(res.Suggestions) != 2 || res.Suggestions[0] != "Next A" || res.Suggestions[1] != "Next B" {
		t.Fatalf("unexpected suggestions from RunAssistantTurn: %#v", res.Suggestions)
	}
}

func TestStreamDisabledAndAutoFallback(t *testing.T) {
	// 1. StreamEnabled=false calls non-streaming OpenAI, forwards reasoning, emits no text deltas.
	var sawStreamTrue bool
	srvNonStream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if v, ok := body["stream"].(bool); ok && v {
			sawStreamTrue = true
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"reasoning_content":"non-stream thought","content":"<think>inline</think>{\"answer\":\"ok\"}"}}]}`)
	}))
	defer srvNonStream.Close()

	var thoughts strings.Builder
	var textEvents int
	ctx := WithStreamObserver(context.Background(), func(ev StreamEvent) {
		if ev.Kind == "thought" {
			thoughts.WriteString(ev.Delta)
		} else if ev.Kind == "text" {
			textEvents++
		}
	})
	off := false
	cfgOff := Config{Enabled: true, Provider: "openai", BaseURL: srvNonStream.URL, APIKey: "sk-test", Model: "gpt-4o-mini", StreamEnabled: &off}
	out, err := completeText(ctx, srvNonStream.Client(), cfgOff, "sys", "hi", nil)
	if err != nil {
		t.Fatalf("non-streaming completeText failed: %v", err)
	}
	if sawStreamTrue || textEvents != 0 || out != `{"answer":"ok"}` || thoughts.String() != "non-stream thoughtinline" {
		t.Fatalf("unexpected non-stream result: sawStreamTrue=%v textEvents=%d thoughts=%q out=%q", sawStreamTrue, textEvents, thoughts.String(), out)
	}

	// 2. OpenAI auto-fallback on HTTP 400 stream unsupported
	var openaiCalls int
	srvFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openaiCalls++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if v, ok := body["stream"].(bool); ok && v {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"unsupported_value: stream is not supported with this model"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"reasoning_content":"fb thought","content":"{\"answer\":\"fb-ok\"}"}}]}`)
	}))
	defer srvFallback.Close()
	thoughts.Reset()
	on := true
	cfgOn := Config{Enabled: true, Provider: "openai", BaseURL: srvFallback.URL, APIKey: "sk-test", Model: "o1", StreamEnabled: &on}
	outFB, err := completeText(ctx, srvFallback.Client(), cfgOn, "sys", "hi", nil)
	if err != nil || openaiCalls != 2 || outFB != `{"answer":"fb-ok"}` || thoughts.String() != "fb thought" {
		t.Fatalf("unexpected OpenAI fallback result: calls=%d thoughts=%q out=%q err=%v", openaiCalls, thoughts.String(), outFB, err)
	}

	// 3. Gemini auto-fallback from :streamGenerateContent (404) to :generateContent
	var gemPaths []string
	srvGem := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gemPaths = append(gemPaths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "streamGenerateContent") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"message":"not found"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"gem thought","thought":true},{"text":"{\"answer\":\"gem-ok\"}"}]}}]}`)
	}))
	defer srvGem.Close()
	thoughts.Reset()
	cfgGem := Config{Enabled: true, Provider: "gemini", BaseURL: srvGem.URL, APIKey: "gk-test", Model: "gemini-2.5-flash", StreamEnabled: &on}
	outGem, err := completeText(ctx, srvGem.Client(), cfgGem, "sys", "hi", nil)
	if err != nil || len(gemPaths) != 2 || !strings.Contains(gemPaths[1], ":generateContent") || outGem != `{"answer":"gem-ok"}` || thoughts.String() != "gem thought" {
		t.Fatalf("unexpected Gemini fallback result: paths=%v thoughts=%q out=%q err=%v", gemPaths, thoughts.String(), outGem, err)
	}

	// 4. OpenAI Responses stream surfaces response.failed error cleanly
	srvFailed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"message\":\"quota exceeded\"}}}\n\n")
	}))
	defer srvFailed.Close()
	_, err = callOpenAIResponsesStream(context.Background(), srvFailed.Client(), srvFailed.URL+"/responses", "sk-test", "gpt-5", "sys", "hi", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("expected response.failed error message, got: %v", err)
	}
}
