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
	var gotOpenAIReq, gotGeminiReq map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/chat/completions" {
			_ = json.Unmarshal(raw, &gotOpenAIReq)
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"name\":\"GreenCloud JP\",\"category\":\"vps\",\"vendor\":\"greencloudvps\",\"currency\":\"USD\",\"amount\":25,\"billing_cycle\":\"annual\",\"next_renewal_date\":\"2027-01-15\",\"traffic_quota_gb\":1000,\"traffic_reset_day\":15,\"auto_renew\":false}"}}]}`))
			return
		}
		_ = json.Unmarshal(raw, &gotGeminiReq)
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"name\":\"ChatGPT Plus\",\"category\":\"ai_member\",\"vendor\":\"OpenAI\",\"currency\":\"USD\",\"amount\":20,\"billing_cycle\":\"monthly\",\"auto_renew\":true}"}]}}]}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	r1, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test",
	}, "GreenCloud JP 25 USD/year renew 2027-01-15 1000GB reset 15th", nil, nil, now)
	if err != nil {
		t.Fatalf("openai parse: %v", err)
	}
	if len(r1.Items) != 1 {
		t.Fatalf("expected 1 item from openai, got %d", len(r1.Items))
	}
	p1 := &r1.Items[0]
	if p1.Category != "vps" || math.Abs(p1.Amount-25) > 1e-6 || p1.TrafficQuotaGB != 1000 {
		t.Fatalf("unexpected openai parsed: %#v", p1)
	}
	for _, forbidden := range []string{"tools", "tool_choice", "temperature", "response_format"} {
		if _, exists := gotOpenAIReq[forbidden]; exists {
			t.Fatalf("expected openai payload to omit %q, got %#v", forbidden, gotOpenAIReq)
		}
	}
	msgs, _ := gotOpenAIReq["messages"].([]any)
	sysMsg, _ := msgs[0].(map[string]any)
	sysContent, _ := sysMsg["content"].(string)
	for _, want := range []string{jsonFence + "json", "create_subscription", "create_subscription_and_bill", "update_subscription", "add_bill", "Example 1", "Example 2", "Example 3"} {
		if !strings.Contains(sysContent, want) {
			t.Fatalf("expected openai system prompt to contain %q, got %s", want, sysContent)
		}
	}

	r2, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "gemini", BaseURL: srv.URL, Model: "gemini-2.0-flash", APIKey: "gem-key",
	}, "ChatGPT Plus $20/month", nil, nil, now)
	if err != nil {
		t.Fatalf("gemini parse: %v", err)
	}
	if len(r2.Items) != 1 {
		t.Fatalf("expected 1 item from gemini, got %d", len(r2.Items))
	}
	p2 := &r2.Items[0]
	if p2.Category != "ai_member" || math.Abs(p2.Amount-20) > 1e-6 || !p2.AutoRenew {
		t.Fatalf("unexpected gemini parsed: %#v", p2)
	}
	for _, forbidden := range []string{"tools", "toolConfig"} {
		if _, exists := gotGeminiReq[forbidden]; exists {
			t.Fatalf("expected gemini payload to omit %q, got %#v", forbidden, gotGeminiReq)
		}
	}
	gemSys, _ := gotGeminiReq["systemInstruction"].(map[string]any)
	gemParts, _ := gemSys["parts"].([]any)
	gemPart0, _ := gemParts[0].(map[string]any)
	gemSysText, _ := gemPart0["text"].(string)
	for _, want := range []string{jsonFence + "json", "create_subscription", "create_subscription_and_bill", "update_subscription", "add_bill", "Example 1", "Example 2", "Example 3"} {
		if !strings.Contains(gemSysText, want) {
			t.Fatalf("expected gemini system prompt to contain %q, got %s", want, gemSysText)
		}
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
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"add_bill\",\"matched_subscription_id\":\"sub-gc\",\"match_reason\":\"Matches GreenCloud Tokyo JP\",\"name\":\"GreenCloud Tokyo JP\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"paid_amount\":20,\"list_amount\":25,\"promo_note\":\"BF20\",\"billing_cycle\":\"annual\"}"}}]}`))
		case "new_cursor":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"create_subscription\",\"matched_subscription_id\":\"\",\"name\":\"Cursor Pro\",\"vendor\":\"Cursor\",\"category\":\"ai_member\",\"currency\":\"USD\",\"amount\":20,\"billing_cycle\":\"monthly\"}"}}]}`))
		case "fallback_omit":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"name\":\"GreenCloud Tokyo JP\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"billing_cycle\":\"annual\"}"}}]}`))
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	cfg := Config{Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}

	// (a) LLM matches existing subscription -> add_bill with discount & matched_subscription
	mode = "match"
	r1, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "Renewed GreenCloud Tokyo JP with BF20 for $20", nil, existing, now)
	if err != nil {
		t.Fatalf("match parse: %v", err)
	}
	p1 := &r1.Items[0]
	if p1.Action != "add_bill" || p1.MatchedSubscriptionID != "sub-gc" || p1.MatchedSubscription == nil {
		t.Fatalf("expected add_bill matched sub-gc, got %#v", p1)
	}
	if math.Abs(p1.ListAmount-25) > 1e-6 || math.Abs(p1.PaidAmount-20) > 1e-6 || math.Abs(p1.DiscountAmount-5) > 1e-6 || !p1.AdvanceRenewal {
		t.Fatalf("unexpected discount/advance fields: %+v", p1)
	}

	// (b) New service "Cursor Pro" must NOT falsely match "Claude Pro"
	mode = "new_cursor"
	r2, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "Subscribed to Cursor Pro $20/month", nil, existing, now)
	if err != nil {
		t.Fatalf("new_cursor parse: %v", err)
	}
	p2 := &r2.Items[0]
	if p2.Action != "create_subscription" || p2.MatchedSubscriptionID != "" || p2.MatchedSubscription != nil {
		t.Fatalf("expected create_subscription without false match, got %#v", p2)
	}

	// (c) Deterministic fallback matches jp-tyo-01 / GreenCloud Tokyo JP even when LLM omits matched_subscription_id
	mode = "fallback_omit"
	r3, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "Renewed jp-tyo-01 for $20 today", nil, existing, now)
	if err != nil {
		t.Fatalf("fallback parse: %v", err)
	}
	p3 := &r3.Items[0]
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
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"add_bill\",\"matched_subscription_id\":\"sub-gc\",\"name\":\"GreenCloud Tokyo JP\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"paid_amount\":20,\"list_amount\":25,\"promo_note\":\"BF20\",\"billing_cycle\":\"annual\"}"}}]}`))
			return
		}
		gotGeminiQuery = r.URL.RawQuery
		gotGeminiAPIKeyHeader = r.Header.Get("x-goog-api-key")
		gotGeminiReq = string(raw)
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"action\":\"add_bill\",\"matched_subscription_id\":\"sub-gc\",\"name\":\"GreenCloud Tokyo JP\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"paid_amount\":20,\"list_amount\":25,\"billing_cycle\":\"annual\"}"}]}}]}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

	// 1. OpenAI multimodal (text + image_url with detail:"high") + add_bill match reconciliation
	r1, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-vlm", SupportsVision: true,
	}, "BF20 receipt", []ImageInput{validPNG}, existing, now)
	if err != nil {
		t.Fatalf("openai multimodal parse: %v", err)
	}
	p1 := &r1.Items[0]
	if p1.Action != "add_bill" || p1.MatchedSubscriptionID != "sub-gc" || math.Abs(p1.DiscountAmount-5) > 1e-6 {
		t.Fatalf("unexpected openai multimodal result: %+v", p1)
	}
	if !strings.Contains(gotOpenAIReq, `"image_url"`) || !strings.Contains(gotOpenAIReq, `"detail":"high"`) || !strings.Contains(gotOpenAIReq, "BF20 receipt") {
		t.Fatalf("unexpected openai multimodal payload: %s", gotOpenAIReq)
	}
	if strings.Contains(gotOpenAIReq, `"tools"`) || strings.Contains(gotOpenAIReq, `"tool_choice"`) || strings.Contains(gotOpenAIReq, `"temperature"`) {
		t.Fatalf("openai multimodal payload must not include tools/tool_choice/temperature: %s", gotOpenAIReq)
	}

	// 2. Gemini image-only (inlineData + x-goog-api-key header, NO ?key= in URL)
	r2, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "gemini", BaseURL: srv.URL, Model: "gemini-2.0-flash", APIKey: "gem-vlm-key", SupportsVision: true,
	}, "", []ImageInput{validPNG}, existing, now)
	if err != nil {
		t.Fatalf("gemini multimodal parse: %v", err)
	}
	p2 := &r2.Items[0]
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
	if strings.Contains(gotGeminiReq, `"functionDeclarations"`) || strings.Contains(gotGeminiReq, `"toolConfig"`) {
		t.Fatalf("gemini multimodal payload must not include functionDeclarations/toolConfig: %s", gotGeminiReq)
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
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"name\":\"2026-12 机房电费\",\"vendor\":\"国家电网\",\"category\":\"electricity\",\"currency\":\"CNY\",\"amount\":157.95,\"paid_amount\":157.95,\"usage_kwh\":296.4,\"billing_cycle\":\"monthly\"}"}}]}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	r, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test", SupportsVision: true,
	}, "12月机房电费 296.4度 157.95元", nil, nil, now)
	if err != nil {
		t.Fatalf("electricity parse: %v", err)
	}
	p := &r.Items[0]
	if p.Action != "add_bill" || p.Category != "electricity" || math.Abs(p.UsageKWh-296.4) > 1e-6 || math.Abs(p.PaidAmount-157.95) > 1e-6 {
		t.Fatalf("expected add_bill electricity with 296.4 kWh / 157.95, got %+v", p)
	}
}

func TestParseSmartEntryGPT6NoToolsOrTemperature(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		w.Header().Set("Content-Type", "application/json")
		if _, hasTools := payload["tools"]; hasTools {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{ "error": { "message": "On this model, function tools conflict with the default 'reasoning_effort' in Chat Completions. For reasoning across tool turns, check whether /v1/responses supports your model and settings. To use its sampling defaults, omit 'temperature'.", "type": "invalid_request_error", "param": "reasoning_effort", "code": null } }`))
			return
		}
		if _, hasToolChoice := payload["tool_choice"]; hasToolChoice {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"tool_choice is not supported"}}`))
			return
		}
		if _, hasTemp := payload["temperature"]; hasTemp {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"To use its sampling defaults, omit 'temperature'."}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"name\":\"GPT-6 VPS\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":12,\"billing_cycle\":\"monthly\"}"}}]}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	r, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-6.2", APIKey: "sk-gpt6",
	}, "VPS 12 USD/month", nil, nil, now)
	if err != nil {
		t.Fatalf("gpt-6.2 parse failed: %v", err)
	}
	p := &r.Items[0]
	if calls != 1 {
		t.Fatalf("expected 1 request, got %d", calls)
	}
	if p.Name != "GPT-6 VPS" || p.Category != "vps" || math.Abs(p.Amount-12) > 1e-6 {
		t.Fatalf("unexpected parsed result: %+v", p)
	}
}

func TestParseSmartEntryResponsesFallback(t *testing.T) {
	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=")
	validPNG := ImageInput{
		MIMEType: "image/png",
		Data:     base64.StdEncoding.EncodeToString(pngBytes),
	}

	var gotResponsesBodies []map[string]any
	chatCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/chat/completions" {
			chatCalls++
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"This model is only supported in v1/responses and not in v1/chat/completions."}}`))
			return
		}
		if r.URL.Path == "/v1/responses" {
			var payload map[string]any
			_ = json.Unmarshal(raw, &payload)
			for _, forbidden := range []string{"tools", "tool_choice", "temperature"} {
				if _, exists := payload[forbidden]; exists {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"message":"forbidden param ` + forbidden + `"}}`))
					return
				}
			}
			gotResponsesBodies = append(gotResponsesBodies, payload)
			_, _ = w.Write([]byte(`{"output":[{"type":"reasoning","summary":[]},{"type":"message","content":[{"type":"output_text","text":"{\"name\":\"Responses Pro\",\"category\":\"ai_member\",\"currency\":\"USD\",\"amount\":30,\"billing_cycle\":\"monthly\"}"}]}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	cfg := Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-6-pro", APIKey: "sk-resp", SupportsVision: true,
	}

	// 1. Text request falls back to /v1/responses
	r1, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "Responses Pro $30/month", nil, nil, now)
	if err != nil {
		t.Fatalf("responses text fallback failed: %v", err)
	}
	p1 := &r1.Items[0]
	if p1.Name != "Responses Pro" || math.Abs(p1.Amount-30) > 1e-6 {
		t.Fatalf("unexpected responses parsed: %+v", p1)
	}

	// 2. Multimodal request falls back to /v1/responses using input_text + input_image
	r2, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "Check receipt", []ImageInput{validPNG}, nil, now)
	if err != nil {
		t.Fatalf("responses multimodal fallback failed: %v", err)
	}
	p2 := &r2.Items[0]
	if p2.Name != "Responses Pro" || chatCalls != 2 || len(gotResponsesBodies) != 2 {
		t.Fatalf("unexpected fallback call counts: chat=%d resp=%d parsed=%+v", chatCalls, len(gotResponsesBodies), p2)
	}
	if _, ok := gotResponsesBodies[0]["instructions"].(string); !ok {
		t.Fatalf("expected instructions string in responses payload: %#v", gotResponsesBodies[0])
	}
	mmRaw, _ := json.Marshal(gotResponsesBodies[1]["input"])
	mmStr := string(mmRaw)
	if !strings.Contains(mmStr, `"input_text"`) || !strings.Contains(mmStr, `"input_image"`) || !strings.Contains(mmStr, `"detail":"high"`) {
		t.Fatalf("expected input_text + input_image in multimodal responses input: %s", mmStr)
	}
}

func TestExtractJSONObjectAndResponseVariants(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantErr bool
		wantKey string
		wantVal string
	}{
		{
			name:    "fenced json",
			input:   "```json\n{\"name\":\"Fenced VPS\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":5,\"billing_cycle\":\"monthly\"}\n```",
			wantKey: "name",
			wantVal: "Fenced VPS",
		},
		{
			name:    "plain fence with prose",
			input:   "Here is the parsed entry:\n```\n{\"name\":\"Plain Fence\",\"category\":\"saas\",\"currency\":\"EUR\",\"amount\":9,\"billing_cycle\":\"monthly\"}\n```\nHope this helps!",
			wantKey: "name",
			wantVal: "Plain Fence",
		},
		{
			name:    "think block with fake braces",
			input:   "<think>Consider {\"wrong\":1} or {draft}</think>\n{\"name\":\"After Think\",\"category\":\"domain\",\"currency\":\"USD\",\"amount\":10,\"billing_cycle\":\"annual\"}",
			wantKey: "name",
			wantVal: "After Think",
		},
		{
			name:    "stray unclosed brace and braces in string",
			input:   "Note {unclosed prose before JSON: {\"name\":\"Brace Safe\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"billing_cycle\":\"annual\",\"notes\":\"use {BF20} coupon\"}",
			wantKey: "notes",
			wantVal: "use {BF20} coupon",
		},
		{
			name:    "multiple fenced blocks pick final answer",
			input:   "Existing item looked like:\n```json\n{\"id\":\"sub-gc\",\"name\":\"Quoted Existing\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":99,\"billing_cycle\":\"annual\"}\n```\nSo the final bill is:\n```json\n{\"action\":\"add_bill\",\"matched_subscription_id\":\"sub-gc\",\"name\":\"Final Answer\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":20,\"billing_cycle\":\"annual\"}\n```",
			wantKey: "name",
			wantVal: "Final Answer",
		},
		{
			name:    "reasoning and thought tags stripped",
			input:   "<reasoning>Draft {\"name\":\"Wrong Reasoning\",\"category\":\"other\",\"currency\":\"USD\",\"amount\":1,\"billing_cycle\":\"monthly\"}</reasoning>\n<thought>Check {\"fake\":true}</thought>\n```json\n{\"name\":\"After Reasoning\",\"category\":\"saas\",\"currency\":\"USD\",\"amount\":18,\"billing_cycle\":\"monthly\"}\n```",
			wantKey: "name",
			wantVal: "After Reasoning",
		},
		{
			name:    "unclosed trailing fence",
			input:   "Here is the result:\n```json\n{\"name\":\"Unclosed Fence\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":8,\"billing_cycle\":\"monthly\"}",
			wantKey: "name",
			wantVal: "Unclosed Fence",
		},
		{
			name:    "single-line inline fence",
			input:   "Output: ```json {\"name\":\"Inline Fence\",\"category\":\"domain\",\"currency\":\"USD\",\"amount\":12,\"billing_cycle\":\"annual\"} ```",
			wantKey: "name",
			wantVal: "Inline Fence",
		},
		{
			name:    "non-schema fenced json falls back to unfenced schema json",
			input:   "Debug:\n```json\n{\"status\":\"ok\"}\n```\nResult: {\"name\":\"Unfenced Winner\",\"category\":\"vps\",\"currency\":\"USD\",\"amount\":11,\"billing_cycle\":\"monthly\"}",
			wantKey: "name",
			wantVal: "Unfenced Winner",
		},
		{
			name:    "unclosed trailing think block drops draft after valid schema json",
			input:   "{\"name\":\"Before Unclosed Think\",\"category\":\"saas\",\"currency\":\"USD\",\"amount\":9,\"billing_cycle\":\"monthly\"}\n<think>Draft {\"name\":\"Wrong Draft\",\"amount\":99}",
			wantKey: "name",
			wantVal: "Before Unclosed Think",
		},
		{
			name:    "empty content",
			input:   "   \n  ",
			wantErr: true,
		},
		{
			name:    "non json text",
			input:   "Sorry, I could not understand that receipt.",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := extractJSONPayload(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %s", string(raw))
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var obj map[string]any
			if err := json.Unmarshal(raw, &obj); err != nil {
				t.Fatalf("invalid extracted JSON %q: %v", string(raw), err)
			}
			if obj[tc.wantKey] != tc.wantVal {
				t.Fatalf("expected %s=%q, got %#v", tc.wantKey, tc.wantVal, obj[tc.wantKey])
			}
		})
	}

	// OpenAI array message.content, reasoning + quoted JSON + final fenced block, and Gemini thought:true part skipped
	openAICall := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/chat/completions" {
			openAICall++
			if openAICall == 1 {
				_, _ = w.Write([]byte("{\"choices\":[{\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"Result:\\n```json\\n{\\\"name\\\":\\\"Array Content\\\",\\\"category\\\":\\\"saas\\\",\\\"currency\\\":\\\"USD\\\",\\\"amount\\\":7,\\\"billing_cycle\\\":\\\"monthly\\\"}\\n```\"}]}}]}"))
				return
			}
			_, _ = w.Write([]byte("{\"choices\":[{\"message\":{\"content\":\"Comparing with quoted entry:\\n```json\\n{\\\"id\\\":\\\"sub-old\\\",\\\"name\\\":\\\"Old Draft\\\",\\\"category\\\":\\\"vps\\\",\\\"currency\\\":\\\"USD\\\",\\\"amount\\\":99,\\\"billing_cycle\\\":\\\"annual\\\"}\\n```\\nFinal output:\\n```json\\n{\\\"name\\\":\\\"Final Fenced\\\",\\\"category\\\":\\\"vps\\\",\\\"currency\\\":\\\"USD\\\",\\\"amount\\\":14,\\\"billing_cycle\\\":\\\"monthly\\\"}\\n```\"}}]}"))
			return
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"thought":true,"text":"{\"name\":\"WRONG THOUGHT\",\"category\":\"other\",\"currency\":\"USD\",\"amount\":999,\"billing_cycle\":\"monthly\"}"},{"text":"{\"name\":\"Gemini Final\",\"category\":\"media\",\"currency\":\"CNY\",\"amount\":15,\"billing_cycle\":\"monthly\"}"}]}}]}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	r1, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-6", APIKey: "sk-test",
	}, "saas 7 usd monthly", nil, nil, now)
	if err != nil || len(r1.Items) != 1 || r1.Items[0].Name != "Array Content" || math.Abs(r1.Items[0].Amount-7) > 1e-6 {
		t.Fatalf("openai array content failed: err=%v parsed=%+v", err, r1)
	}

	r1b, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-6", APIKey: "sk-test",
	}, "vps 14 usd monthly", nil, nil, now)
	if err != nil || len(r1b.Items) != 1 || r1b.Items[0].Name != "Final Fenced" || math.Abs(r1b.Items[0].Amount-14) > 1e-6 {
		t.Fatalf("openai multi-fence final block failed: err=%v parsed=%+v", err, r1b)
	}

	r2, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "gemini", BaseURL: srv.URL, Model: "gemini-2.5-flash", APIKey: "gem-test",
	}, "media 15 cny monthly", nil, nil, now)
	if err != nil || len(r2.Items) != 1 || r2.Items[0].Name != "Gemini Final" || math.Abs(r2.Items[0].Amount-15) > 1e-6 {
		t.Fatalf("gemini thought skipping failed: err=%v parsed=%+v", err, r2)
	}
}

func TestParseSmartEntryMultiItemAndActions(t *testing.T) {
	existing := []ExistingSubscription{
		{
			ID: "sub-yt", Name: "YouTube Premium", Vendor: "Google",
			Category: "media", Currency: "USD", Amount: 13.99, BillingCycle: "monthly",
			NextRenewalDate: "2026-12-27", AutoRenew: true, Status: "active",
		},
		{
			ID: "sub-gc", Name: "GreenCloud Tokyo JP", Vendor: "greencloudvps",
			Category: "vps", Currency: "USD", Amount: 25, BillingCycle: "annual",
			NextRenewalDate: "2027-01-15", LinkedEntity: "jp-tyo-01", AutoRenew: false, Status: "active",
		},
	}

	mode := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "overview":
			// Mixed Google Subscriptions overview: 1 new create_subscription, 1 matched create_subscription with no payment (should route to update_subscription),
			// 1 matched explicit update_subscription with status canceled->retired and omitted auto_renew (must preserve true).
			content := "```json\n" +
				`{"summary":"3 subscriptions from Google Play overview","items":[` +
				`{"action":"create_subscription","name":"Google One 2TB","category":"saas","vendor":"Google","currency":"USD","amount":9.99,"billing_cycle":"monthly","next_renewal_date":"2027-01-20","auto_renew":true,"status":"active"},` +
				`{"action":"create_subscription","name":"YouTube Premium","category":"media","vendor":"Google","currency":"USD","amount":15.99,"billing_cycle":"monthly","next_renewal_date":"2027-01-27"},` +
				`{"action":"update_subscription","matched_subscription_id":"sub-gc","name":"GreenCloud Tokyo JP","status":"canceled"}` +
				`]}` + "\n```"
			resp, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": content}}}})
			_, _ = w.Write(resp)
		case "receipt_and_cross_match":
			// Bare JSON array: item 1 is a NEW receipt (create_subscription_and_bill), item 2 is a NEW subscription.
			// Shared rawText mentions "jp-tyo-01" to prove multi-item responses do NOT cross-match unrelated items!
			content := `[` +
				`{"action":"create_subscription_and_bill","name":"Spotify Duo","category":"media","vendor":"Spotify","currency":"USD","amount":16.99,"billing_cycle":"monthly","next_renewal_date":"2027-01-27","auto_renew":true,"list_amount":16.99,"paid_amount":11.99,"promo_note":"Intro","paid_date":"2026-12-27"},` +
				`{"action":"create_subscription","name":"iCloud+ 200GB","category":"saas","vendor":"Apple","currency":"USD","amount":2.99,"billing_cycle":"monthly","next_renewal_date":"2027-01-10","auto_renew":true}` +
				`]`
			resp, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": content}}}})
			_, _ = w.Write(resp)
		case "receipt_existing":
			// Receipt for an ALREADY existing sub where LLM mistakenly said create_subscription_and_bill -> must dedupe to add_bill
			content := `{"summary":"Receipt for YouTube Premium","items":[{"action":"create_subscription_and_bill","matched_subscription_id":"sub-yt","name":"YouTube Premium","category":"media","vendor":"Google","currency":"USD","amount":13.99,"paid_amount":11.99,"paid_date":"2026-12-27"}]}`
			resp, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": content}}}})
			_, _ = w.Write(resp)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	cfg := Config{Provider: "openai", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini", APIKey: "sk-test"}

	// 1. Multi-item Google overview
	mode = "overview"
	r1, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "Google Play subscriptions page", nil, existing, now)
	if err != nil {
		t.Fatalf("overview parse failed: %v", err)
	}
	if r1.Summary != "3 subscriptions from Google Play overview" || len(r1.Items) != 3 {
		t.Fatalf("unexpected overview result: %+v", r1)
	}
	if r1.Items[0].Action != ActionCreateSubscription || r1.Items[0].PaidDate != "" {
		t.Fatalf("expected create_subscription without fabricated paid_date for item 0, got %+v", r1.Items[0])
	}
	if r1.Items[1].Action != ActionUpdateSubscription || r1.Items[1].MatchedSubscriptionID != "sub-yt" || !r1.Items[1].AutoRenew || r1.Items[1].PaidDate != "" {
		t.Fatalf("expected matched overview item to route to update_subscription preserving auto_renew, got %+v", r1.Items[1])
	}
	if r1.Items[2].Action != ActionUpdateSubscription || r1.Items[2].MatchedSubscriptionID != "sub-gc" || r1.Items[2].Status != "retired" || math.Abs(r1.Items[2].Amount-25) > 1e-6 {
		t.Fatalf("expected status canceled->retired and preserved amount=25, got %+v", r1.Items[2])
	}

	// 2. Bare array + create_subscription_and_bill + cross-match isolation
	mode = "receipt_and_cross_match"
	r2, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "compare against jp-tyo-01 note", nil, existing, now)
	if err != nil {
		t.Fatalf("receipt_and_cross_match failed: %v", err)
	}
	if len(r2.Items) != 2 {
		t.Fatalf("expected 2 items from bare array, got %d", len(r2.Items))
	}
	sp := r2.Items[0]
	if sp.Action != ActionCreateSubscriptionAndBill || sp.MatchedSubscriptionID != "" || math.Abs(sp.Amount-16.99) > 1e-6 || math.Abs(sp.PaidAmount-11.99) > 1e-6 || math.Abs(sp.DiscountAmount-5) > 1e-6 {
		t.Fatalf("unexpected Spotify create_subscription_and_bill item: %+v", sp)
	}
	ic := r2.Items[1]
	if ic.Action != ActionCreateSubscription || ic.MatchedSubscriptionID != "" {
		t.Fatalf("expected iCloud+ NOT to cross-match jp-tyo-01, got %+v", ic)
	}

	// 3. Receipt colliding with existing sub dedupes to add_bill
	mode = "receipt_existing"
	r3, err := ParseSmartEntry(context.Background(), srv.Client(), cfg, "YouTube receipt", nil, existing, now)
	if err != nil {
		t.Fatalf("receipt_existing failed: %v", err)
	}
	yt := r3.Items[0]
	if yt.Action != ActionAddBill || yt.MatchedSubscriptionID != "sub-yt" || math.Abs(yt.DiscountAmount-2) > 1e-6 || !yt.AdvanceRenewal {
		t.Fatalf("expected existing receipt to dedupe to add_bill, got %+v", yt)
	}

	// Reject invalid BaseURL scheme and Gemini model path traversal
	if _, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "openai", BaseURL: "file:///etc/passwd", Model: "gpt-4o-mini", APIKey: "sk-test",
	}, "test", nil, nil, now); err == nil {
		t.Fatal("expected non-http base_url rejected")
	}
	if _, err := ParseSmartEntry(context.Background(), srv.Client(), Config{
		Provider: "gemini", BaseURL: srv.URL, Model: "../../secret?x=1", APIKey: "gem-test",
	}, "test", nil, nil, now); err == nil {
		t.Fatal("expected invalid gemini model rejected")
	}
}
