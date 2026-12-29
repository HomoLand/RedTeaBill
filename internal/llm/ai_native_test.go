package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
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
