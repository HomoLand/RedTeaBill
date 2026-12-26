package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseSubscriptionOpenAIAndGemini(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/chat/completions" {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"fill_subscription_form","arguments":"{\"name\":\"GreenCloud JP\",\"category\":\"vps\",\"vendor\":\"greencloudvps\",\"currency\":\"USD\",\"amount\":25,\"billing_cycle\":\"annual\",\"next_renewal_date\":\"2027-01-15\",\"traffic_quota_gb\":1000,\"traffic_reset_day\":15,\"auto_renew\":false}"}}]}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"fill_subscription_form","args":{"name":"ChatGPT Plus","category":"ai_member","vendor":"OpenAI","currency":"USD","amount":20,"billing_cycle":"monthly","auto_renew":true}}}]}}]}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	p1, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test",
	}, "GreenCloud JP 25 USD/year renew 2027-01-15 1000GB reset 15th", nil, nil, now)
	if err != nil {
		t.Fatalf("openai parse: %v", err)
	}
	if p1.Category != "vps" || math.Abs(p1.Amount-25) > 1e-6 || p1.TrafficQuotaGB != 1000 {
		t.Fatalf("unexpected openai parsed: %#v", p1)
	}

	p2, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "gemini", BaseURL: srv.URL, Model: "gemini-2.0-flash", APIKey: "gem-key",
	}, "ChatGPT Plus $20/month", nil, nil, now)
	if err != nil {
		t.Fatalf("gemini parse: %v", err)
	}
	if p2.Category != "ai_member" || math.Abs(p2.Amount-20) > 1e-6 || !p2.AutoRenew {
		t.Fatalf("unexpected gemini parsed: %#v", p2)
	}
}

func TestParseSmartEntryExistingVsNew(t *testing.T) {
	existing := []ExistingSubscription{
		{
			ID: "sub-gc", Name: "GreenCloud Tokyo JP", Vendor: "greencloudvps",
			Category: "vps", Currency: "USD", Amount: 25, BillingCycle: "annual",
			NextRenewalDate: "2027-01-15", LinkedEntity: "jp-tyo-01",
		},
		{
			ID: "sub-claude", Name: "Claude Pro", Vendor: "Anthropic",
			Category: "ai_member", Currency: "USD", Amount: 20, BillingCycle: "monthly",
			NextRenewalDate: "2027-01-02",
		},
	}

	mode := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "match":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"fill_subscription_form","arguments":"{\"action\":\"add_bill\",\"matched_subscription_id\":\"sub-gc\",\"match_reason\":\"Matches GreenCloud Tokyo JP\",\"name\":\"GreenCloud Tokyo JP\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"paid_amount\":20,\"list_amount\":25,\"promo_note\":\"BF20\",\"billing_cycle\":\"annual\"}"}}]}}]}`))
		case "new_cursor":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"fill_subscription_form","arguments":"{\"action\":\"create_subscription\",\"matched_subscription_id\":\"\",\"name\":\"Cursor Pro\",\"vendor\":\"Cursor\",\"category\":\"ai_member\",\"currency\":\"USD\",\"amount\":20,\"billing_cycle\":\"monthly\"}"}}]}}]}`))
		case "fallback_omit":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"fill_subscription_form","arguments":"{\"name\":\"GreenCloud Tokyo JP\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"billing_cycle\":\"annual\"}"}}]}}]}`))
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	cfg := Config{Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}

	// (a) LLM matches existing subscription -> add_bill with discount & matched_subscription
	mode = "match"
	p1, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "Renewed GreenCloud Tokyo JP with BF20 for $20", nil, existing, now)
	if err != nil {
		t.Fatalf("match parse: %v", err)
	}
	if p1.Action != "add_bill" || p1.MatchedSubscriptionID != "sub-gc" || p1.MatchedSubscription == nil {
		t.Fatalf("expected add_bill matched sub-gc, got %#v", p1)
	}
	if math.Abs(p1.ListAmount-25) > 1e-6 || math.Abs(p1.PaidAmount-20) > 1e-6 || math.Abs(p1.DiscountAmount-5) > 1e-6 || !p1.AdvanceRenewal {
		t.Fatalf("unexpected discount/advance fields: %+v", p1)
	}

	// (b) New service "Cursor Pro" must NOT falsely match "Claude Pro"
	mode = "new_cursor"
	p2, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "Subscribed to Cursor Pro $20/month", nil, existing, now)
	if err != nil {
		t.Fatalf("new_cursor parse: %v", err)
	}
	if p2.Action != "create_subscription" || p2.MatchedSubscriptionID != "" || p2.MatchedSubscription != nil {
		t.Fatalf("expected create_subscription without false match, got %#v", p2)
	}

	// (c) Deterministic fallback matches jp-tyo-01 / GreenCloud Tokyo JP even when LLM omits matched_subscription_id
	mode = "fallback_omit"
	p3, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "Renewed jp-tyo-01 for $20 today", nil, existing, now)
	if err != nil {
		t.Fatalf("fallback parse: %v", err)
	}
	if p3.Action != "add_bill" || p3.MatchedSubscriptionID != "sub-gc" || p3.MatchedSubscription == nil || !p3.AdvanceRenewal {
		t.Fatalf("expected deterministic fallback match sub-gc, got %#v", p3)
	}
	if math.Abs(p3.ListAmount-25) > 1e-6 || math.Abs(p3.DiscountAmount-5) > 1e-6 {
		t.Fatalf("expected fallback discount calc 25->20 (5), got list=%v paid=%v disc=%v", p3.ListAmount, p3.PaidAmount, p3.DiscountAmount)
	}
}

func TestParseSmartEntryMultimodalOpenAIAndGemini(t *testing.T) {
	// Minimal valid 1x1 PNG bytes
	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=")
	validPNG := ImageInput{
		MIMEType: "image/png",
		Data:     "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
	}
	existing := []ExistingSubscription{
		{
			ID: "sub-gc", Name: "GreenCloud Tokyo JP", Vendor: "greencloudvps",
			Category: "vps", Currency: "USD", Amount: 25, BillingCycle: "annual",
			NextRenewalDate: "2027-01-15", LinkedEntity: "jp-tyo-01",
		},
	}

	var gotOpenAIReq, gotGeminiReq string
	var gotGeminiQuery, gotGeminiAPIKeyHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/chat/completions" {
			gotOpenAIReq = string(raw)
			_, _ = w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"fill_subscription_form","arguments":"{\"action\":\"add_bill\",\"matched_subscription_id\":\"sub-gc\",\"name\":\"GreenCloud Tokyo JP\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"paid_amount\":20,\"list_amount\":25,\"promo_note\":\"BF20\",\"billing_cycle\":\"annual\"}"}}]}}]}`))
			return
		}
		gotGeminiQuery = r.URL.RawQuery
		gotGeminiAPIKeyHeader = r.Header.Get("x-goog-api-key")
		gotGeminiReq = string(raw)
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"fill_subscription_form","args":{"action":"add_bill","matched_subscription_id":"sub-gc","name":"GreenCloud Tokyo JP","category":"vps","currency":"USD","amount":20,"paid_amount":20,"list_amount":25,"billing_cycle":"annual"}}}]}}]}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

	// 1. OpenAI multimodal (text + image_url with detail:"high") + add_bill match reconciliation
	p1, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-vlm", SupportsVision: true,
	}, "BF20 receipt", []ImageInput{validPNG}, existing, now)
	if err != nil {
		t.Fatalf("openai multimodal parse: %v", err)
	}
	if p1.Action != "add_bill" || p1.MatchedSubscriptionID != "sub-gc" || math.Abs(p1.DiscountAmount-5) > 1e-6 {
		t.Fatalf("unexpected openai multimodal result: %+v", p1)
	}
	if !strings.Contains(gotOpenAIReq, `"image_url"`) || !strings.Contains(gotOpenAIReq, `"detail":"high"`) || !strings.Contains(gotOpenAIReq, "BF20 receipt") {
		t.Fatalf("unexpected openai multimodal payload: %s", gotOpenAIReq)
	}

	// 2. Gemini image-only (inlineData + x-goog-api-key header, NO ?key= in URL)
	p2, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "gemini", BaseURL: srv.URL, Model: "gemini-2.0-flash", APIKey: "gem-vlm-key", SupportsVision: true,
	}, "", []ImageInput{validPNG}, existing, now)
	if err != nil {
		t.Fatalf("gemini multimodal parse: %v", err)
	}
	if p2.Action != "add_bill" || p2.MatchedSubscriptionID != "sub-gc" {
		t.Fatalf("unexpected gemini multimodal result: %+v", p2)
	}
	if gotGeminiAPIKeyHeader != "gem-vlm-key" || strings.Contains(gotGeminiQuery, "key=") {
		t.Fatalf("expected x-goog-api-key header and no ?key= query, header=%q query=%q", gotGeminiAPIKeyHeader, gotGeminiQuery)
	}
	var gemPayload map[string]any
	if err := json.Unmarshal([]byte(gotGeminiReq), &gemPayload); err != nil || !strings.Contains(gotGeminiReq, `"inlineData"`) || !strings.Contains(gotGeminiReq, `"image/png"`) {
		t.Fatalf("unexpected gemini multimodal payload: %s", gotGeminiReq)
	}

	// 3. Reject when supports_vision=false
	if _, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "text-only", APIKey: "sk-text", SupportsVision: false,
	}, "", []ImageInput{validPNG}, nil, now); err == nil {
		t.Fatalf("expected error when supports_vision=false")
	}

	// 4. Reject >4 images
	if _, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", APIKey: "sk-vlm", SupportsVision: true,
	}, "", []ImageInput{validPNG, validPNG, validPNG, validPNG, validPNG}, nil, now); err == nil {
		t.Fatalf("expected error for >4 images")
	}

	// 5. Reject SVG / non-image bytes
	svgB64 := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	if _, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", APIKey: "sk-vlm", SupportsVision: true,
	}, "", []ImageInput{{MIMEType: "image/png", Data: svgB64}}, nil, now); err == nil {
		t.Fatalf("expected error for SVG disguised as image/png")
	}

	// 6. Reject invalid base64
	if _, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", APIKey: "sk-vlm", SupportsVision: true,
	}, "", []ImageInput{{MIMEType: "image/png", Data: "!!!not-base64!!!"}}, nil, now); err == nil {
		t.Fatalf("expected error for invalid base64")
	}
}

func TestParseSmartEntryStandaloneElectricityRoutesToBill(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"fill_subscription_form","arguments":"{\"name\":\"2026-12 机房电费\",\"vendor\":\"国家电网\",\"category\":\"electricity\",\"currency\":\"CNY\",\"amount\":157.95,\"paid_amount\":157.95,\"usage_kwh\":296.4,\"billing_cycle\":\"monthly\"}"}}]}}]}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	p, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test", SupportsVision: true,
	}, "12月机房电费 296.4度 157.95元", nil, nil, now)
	if err != nil {
		t.Fatalf("electricity parse: %v", err)
	}
	if p.Action != "add_bill" || p.Category != "electricity" || math.Abs(p.UsageKWh-296.4) > 1e-6 || math.Abs(p.PaidAmount-157.95) > 1e-6 {
		t.Fatalf("expected add_bill electricity with 296.4 kWh / 157.95, got %+v", p)
	}
}
