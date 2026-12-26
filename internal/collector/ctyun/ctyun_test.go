package ctyun

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCTYunSignEOPAndCollect(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://example.com/v4/ecs/list?z=1&a=hello%20world", strings.NewReader(`{"pageNo":1}`))
	fixedTime := time.Date(2026, 5, 1, 4, 0, 0, 0, time.UTC) // 12:00:00 UTC+8
	sig := SignEOP(req, []byte(`{"pageNo":1}`), "ak-test", "sk-test", "req-123", fixedTime)
	if sig == "" {
		t.Fatal("expected non-empty signature")
	}
	if got := req.Header.Get("eop-date"); got != "20260501T120000Z" {
		t.Fatalf("expected UTC+8 eop-date 20260501T120000Z, got %q", got)
	}
	if auth := req.Header.Get("Eop-Authorization"); !strings.HasPrefix(auth, "ak-test Headers=ctyun-eop-request-id;eop-date Signature=") {
		t.Fatalf("unexpected Eop-Authorization header: %q", auth)
	}
	// Deterministic check
	req2, _ := http.NewRequest(http.MethodPost, "https://example.com/v4/ecs/list?a=hello%20world&z=1", strings.NewReader(`{"pageNo":1}`))
	sig2 := SignEOP(req2, []byte(`{"pageNo":1}`), "ak-test", "sk-test", "req-123", fixedTime)
	if sig != sig2 {
		t.Fatalf("expected deterministic signature independent of query order: %q != %q", sig, sig2)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Eop-Authorization") == "" || r.Header.Get("ctyun-eop-request-id") == "" {
			t.Errorf("missing EOP auth headers on %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v4/billing/query-account-balance":
			_, _ = w.Write([]byte(`{"statusCode":800,"returnObj":{"cashBalance":"120.50","voucherBalance":"300.00","currency":"CNY"}}`))
		case "/v4/billing/query-bill-summary":
			_, _ = w.Write([]byte(`{"statusCode":800,"returnObj":{"cashAmount":"45.20","voucherAmount":"30.00","items":[{"productName":"弹性云主机","cashAmount":45.20}]}}`))
		case "/v4/ecs/list":
			_, _ = w.Write([]byte(`{"statusCode":800,"returnObj":{"results":[{"instanceID":"ecs-001","displayName":"ctyun-hk-1","expiredTime":"2027-02-15T00:00:00Z","autoRenew":true,"monthlyPrice":39}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), ECSEndpoint: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{
		"billing_endpoint": srv.URL,
		"include_credits":  true,
		"sync_instances":   true,
		"region_ids":       "reg-1",
	}, map[string]string{
		"access_key": "ak-1",
		"secret_key": "sk-1",
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if math.Abs(res.Cloud.CashBalance-120.5) > 1e-6 || math.Abs(res.Cloud.CreditBalance-300) > 1e-6 || math.Abs(res.Cloud.Balance-420.5) > 1e-6 {
		t.Fatalf("unexpected balances: %#v", res.Cloud)
	}
	if math.Abs(res.Cloud.MTDSpend-45.2) > 1e-6 || math.Abs(res.Cloud.CreditsApplied-30) > 1e-6 {
		t.Fatalf("unexpected spend/applied: %#v", res.Cloud)
	}
	if len(res.Subscriptions) != 1 || res.Subscriptions[0].NextRenewalDate != "2027-02-15" || res.Subscriptions[0].ExternalKey != "ecs:ecs-001" {
		t.Fatalf("unexpected synced subscriptions: %#v", res.Subscriptions)
	}
}
