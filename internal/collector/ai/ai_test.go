package ai

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAICollectors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/organization/costs":
			if r.Header.Get("Authorization") != "Bearer sk-admin-test" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("page") == "" {
				_, _ = w.Write([]byte(`{"data":[{"results":[{"amount":{"value":10.25,"currency":"usd"}}]}],"has_more":true,"next_page":"p2"}`))
			} else {
				_, _ = w.Write([]byte(`{"data":[{"results":[{"amount":{"value":8.35,"currency":"usd"}}]}],"has_more":false,"next_page":""}`))
			}
		case "/api/v1/credits":
			_, _ = w.Write([]byte(`{"data":{"total_credits":50,"total_usage":12.5}}`))
		case "/user/balance":
			_, _ = w.Write([]byte(`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"88.20"}]}`))
		case "/v1/user/info":
			_, _ = w.Write([]byte(`{"data":{"totalBalance":"42.5"}}`))
		case "/v1/users/me/balance":
			_, _ = w.Write([]byte(`{"data":{"available_balance":19.8,"voucher_balance":5,"cash_balance":14.8}}`))
		case "/custom":
			_, _ = w.Write([]byte(`{"wallet":{"remain":"77.5"}}`))
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	oa := &OpenAI{Client: srv.Client(), BaseURL: srv.URL}
	rOA, err := oa.Collect(ctx, map[string]any{"credit_budget": 0}, map[string]string{"admin_api_key": "sk-admin-test"})
	if err != nil || math.Abs(rOA.AI.TotalUsage-18.6) > 1e-6 || rOA.AI.RemainingBalance != 0 {
		t.Fatalf("openai usage-only mismatch: %#v err=%v", rOA, err)
	}
	if uo, ok := rOA.AI.Extra["usage_only"].(bool); !ok || !uo {
		t.Fatalf("expected usage_only=true, got %#v", rOA.AI.Extra)
	}
	rOAB, err := oa.Collect(ctx, map[string]any{"credit_budget": 50}, map[string]string{"admin_api_key": "sk-admin-test"})
	if err != nil || math.Abs(rOAB.AI.RemainingBalance-31.4) > 1e-6 {
		t.Fatalf("openai budget mismatch: %#v err=%v", rOAB, err)
	}
	if uo, ok := rOAB.AI.Extra["usage_only"].(bool); !ok || uo {
		t.Fatalf("expected usage_only=false, got %#v", rOAB.AI.Extra)
	}

	or := &OpenRouter{Client: srv.Client(), BaseURL: srv.URL}
	r1, err := or.Collect(ctx, nil, map[string]string{"api_key": "k"})
	if err != nil || math.Abs(r1.AI.RemainingBalance-37.5) > 1e-6 {
		t.Fatalf("openrouter mismatch: %#v err=%v", r1, err)
	}

	ds := &DeepSeek{Client: srv.Client(), BaseURL: srv.URL}
	r2, err := ds.Collect(ctx, nil, map[string]string{"api_key": "k"})
	if err != nil || math.Abs(r2.AI.RemainingBalance-88.2) > 1e-6 {
		t.Fatalf("deepseek mismatch: %#v err=%v", r2, err)
	}

	sf := &SiliconFlow{Client: srv.Client(), BaseURL: srv.URL}
	r3, err := sf.Collect(ctx, nil, map[string]string{"api_key": "k"})
	if err != nil || math.Abs(r3.AI.RemainingBalance-42.5) > 1e-6 {
		t.Fatalf("siliconflow mismatch: %#v err=%v", r3, err)
	}

	ms := &Moonshot{Client: srv.Client(), BaseURL: srv.URL}
	r4, err := ms.Collect(ctx, nil, map[string]string{"api_key": "k"})
	if err != nil || math.Abs(r4.AI.RemainingBalance-19.8) > 1e-6 {
		t.Fatalf("moonshot mismatch: %#v err=%v", r4, err)
	}

	ca := &CustomAI{Client: srv.Client()}
	r5, err := ca.Collect(ctx, map[string]any{
		"endpoint_url": srv.URL + "/custom",
		"balance_path": "wallet.remain",
		"currency":     "USD",
	}, map[string]string{"api_key": "k"})
	if err != nil || math.Abs(r5.AI.RemainingBalance-77.5) > 1e-6 {
		t.Fatalf("custom ai mismatch: %#v err=%v", r5, err)
	}

	// CustomAI rejects CRLF header injection & preserves trailing space in auth_prefix
	var gotAuth string
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/err" {
			http.Error(w, "denied secret_tok_xyz", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"balance":12}}`))
	}))
	defer authSrv.Close()
	ca2 := &CustomAI{Client: authSrv.Client()}
	if _, err := ca2.Collect(ctx, map[string]any{
		"endpoint_url": authSrv.URL,
		"auth_prefix":  "Token ",
	}, map[string]string{"api_key": "secret_tok_xyz"}); err != nil || gotAuth != "Token secret_tok_xyz" {
		t.Fatalf("expected auth_prefix trailing space preserved, got %q err=%v", gotAuth, err)
	}
	if _, err := ca2.Collect(ctx, map[string]any{
		"endpoint_url": authSrv.URL,
		"auth_header":  "X-Bad\r\nInjected",
	}, map[string]string{"api_key": "k"}); err == nil {
		t.Fatal("expected CRLF auth_header rejected")
	}
	if _, err := ca2.Collect(ctx, map[string]any{
		"endpoint_url": authSrv.URL + "/err",
	}, map[string]string{"api_key": "secret_tok_xyz"}); err == nil || containsStr(err.Error(), "secret_tok_xyz") {
		t.Fatalf("expected redacted HTTP error, got %v", err)
	}

	// CustomAI usage_path + scale_divisor (OneAPI 500000) + usage_only
	oneAPISrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/quota":
			_, _ = w.Write([]byte(`{"data":{"remain_quota":2500000,"used_quota":750000}}`))
		case "/usage-only":
			_, _ = w.Write([]byte(`{"data":{"used_quota":1500000}}`))
		}
	}))
	defer oneAPISrv.Close()
	ca3 := &CustomAI{Client: oneAPISrv.Client()}
	rQ, err := ca3.Collect(ctx, map[string]any{
		"endpoint_url":  oneAPISrv.URL + "/quota",
		"balance_path":  "data.remain_quota",
		"usage_path":    "data.used_quota",
		"scale_divisor": 500000,
		"currency":      "USD",
	}, map[string]string{"api_key": "k"})
	if err != nil || math.Abs(rQ.AI.RemainingBalance-5.0) > 1e-6 || math.Abs(rQ.AI.TotalUsage-1.5) > 1e-6 {
		t.Fatalf("oneapi scaled quota mismatch: %#v err=%v", rQ, err)
	}
	if uo, ok := rQ.AI.Extra["usage_only"].(bool); ok && uo {
		t.Fatalf("expected usage_only=false when balance_path present, got %#v", rQ.AI.Extra)
	}
	rU, err := ca3.Collect(ctx, map[string]any{
		"endpoint_url":  oneAPISrv.URL + "/usage-only",
		"usage_path":    "data.used_quota",
		"scale_divisor": 500000,
		"usage_only":    true,
		"currency":      "USD",
	}, map[string]string{"api_key": "k"})
	if err != nil || rU.AI.RemainingBalance != 0 || math.Abs(rU.AI.TotalUsage-3.0) > 1e-6 {
		t.Fatalf("custom ai usage_only mismatch: %#v err=%v", rU, err)
	}
	if uo, ok := rU.AI.Extra["usage_only"].(bool); !ok || !uo {
		t.Fatalf("expected usage_only=true, got %#v", rU.AI.Extra)
	}

	// Missing both balance_path and usage_path returns error; NaN scale_divisor falls back to 1
	if _, err := ca3.Collect(ctx, map[string]any{
		"endpoint_url": oneAPISrv.URL + "/usage-only",
		"balance_path": "",
		"usage_path":   "",
		"usage_only":   true,
	}, map[string]string{"api_key": "k"}); err == nil {
		t.Fatal("expected error when both balance_path and usage_path are empty")
	}
	rNaNDiv, err := ca3.Collect(ctx, map[string]any{
		"endpoint_url":  oneAPISrv.URL + "/quota",
		"balance_path":  "data.remain_quota",
		"scale_divisor": math.NaN(),
	}, map[string]string{"api_key": "k"})
	if err != nil || math.Abs(rNaNDiv.AI.RemainingBalance-2500000) > 1e-6 {
		t.Fatalf("expected NaN scale_divisor to fall back to 1, got %#v err=%v", rNaNDiv, err)
	}
}

func containsStr(s, sub string) bool {
	return len(sub) > 0 && len(s) >= len(sub) && (s == sub || (len(s) > len(sub) && (s[:len(sub)] == sub || containsStr(s[1:], sub))))
}
