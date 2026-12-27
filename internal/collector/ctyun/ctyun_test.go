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
	req, _ := http.NewRequest(http.MethodPost, "https://example.com/v4/ecs/list-instances?z=1&a=hello%20world", strings.NewReader(`{"pageNo":1}`))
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
	req2, _ := http.NewRequest(http.MethodPost, "https://example.com/v4/ecs/list-instances?a=hello%20world&z=1", strings.NewReader(`{"pageNo":1}`))
	sig2 := SignEOP(req2, []byte(`{"pageNo":1}`), "ak-test", "sk-test", "req-123", fixedTime)
	if sig != sig2 {
		t.Fatalf("expected deterministic signature independent of query order: %q != %q", sig, sig2)
	}

	// Legacy wrong endpoint auto-migration
	if got := normalizeBillingEndpoint("https://ctbilling-global.ctapi.ctyun.cn/"); got != defaultBillingEndpoint {
		t.Fatalf("expected legacy billing endpoint rewritten to %q, got %q", defaultBillingEndpoint, got)
	}
	if got := normalizeBillingEndpoint(""); got != defaultBillingEndpoint {
		t.Fatalf("expected empty billing endpoint defaulted to %q, got %q", defaultBillingEndpoint, got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Eop-Authorization") == "" || r.Header.Get("ctyun-eop-request-id") == "" {
			t.Errorf("missing EOP auth headers on %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/acct/acct-openapi/queryProductCycleBill":
			if r.Method != http.MethodPost {
				t.Errorf("expected POST for queryProductCycleBill, got %s", r.Method)
			}
			// Uses official 2026-07-01 root `result` envelope with amounts in yuan (including refund & coupon)
			_, _ = w.Write([]byte(`{"statusCode":"800","msg":"成功","result":{"pageNo":1,"pageSize":100,"totalCount":3,"result":[
				{"productName":"弹性云主机","payableAmount":"120.50","amount":"100.50","coupon":"20.00"},
				{"productName":"对象存储","payableAmount":"15.25","amount":"15.25","coupon":"0.00"},
				{"productName":"弹性云主机","payableAmount":"-20.50","amount":"-20.50","coupon":"0.00"}
			]}}`))
		case "/v4/ecs/list-instances":
			if r.Method != http.MethodPost {
				t.Errorf("expected POST for list-instances, got %s", r.Method)
			}
			_, _ = w.Write([]byte(`{"statusCode":800,"returnObj":{"results":[
				{"instanceID":"ecs-001","displayName":"ctyun-hk-1","onDemand":false,"instanceStatus":"active","expiredTime":"2027-02-15T00:00:00Z"},
				{"instanceID":"ecs-od","displayName":"ctyun-ondemand","onDemand":true,"expiredTime":""},
				{"instanceID":"ecs-exp2025","displayName":"ctyun-old","onDemand":false,"instanceStatus":"active","expiredTime":"2025-03-10T00:00:00Z"},
				{"instanceID":"ecs-released","displayName":"ctyun-del","onDemand":false,"instanceStatus":"released","expiredTime":"2027-02-15T00:00:00Z"}
			]}}`))
		case "/v4/ecs/get-auto-renew-config":
			if r.URL.Query().Get("regionID") != "reg-1" || r.URL.Query().Get("instanceID") != "ecs-001" {
				t.Errorf("unexpected auto-renew query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"statusCode":800,"returnObj":{"instanceID":"ecs-001","autoRenewStatus":1,"autoRenewCycleType":"YEAR","autoRenewCycleCount":1}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), ECSEndpoint: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{
		"billing_endpoint": srv.URL,
		"sync_instances":   true,
		"region_ids":       "reg-1",
	}, map[string]string{
		"access_key": "ak-1",
		"secret_key": "sk-1",
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if math.Abs(res.Cloud.MTDSpend-115.25) > 1e-6 || math.Abs(res.Cloud.CreditsApplied-20.0) > 1e-6 {
		t.Fatalf("unexpected spend/applied: %#v", res.Cloud)
	}
	if res.Cloud.Extra["balance_supported"] != false || res.Cloud.Extra["billing_api"] != "queryProductCycleBill" {
		t.Fatalf("unexpected extra metadata: %#v", res.Cloud.Extra)
	}
	if len(res.Cloud.Services) != 2 || res.Cloud.Services[0].Service != "弹性云主机" || math.Abs(res.Cloud.Services[0].Amount-100.0) > 1e-6 {
		t.Fatalf("unexpected services: %#v", res.Cloud.Services)
	}
	if len(res.Subscriptions) != 1 || res.Subscriptions[0].NextRenewalDate != "2027-02-15" || res.Subscriptions[0].ExternalKey != "ecs:ecs-001" || res.Subscriptions[0].Category != "vps" || !res.Subscriptions[0].AutoRenew || res.Subscriptions[0].BillingCycle != "annual" {
		t.Fatalf("unexpected synced subscriptions: %#v", res.Subscriptions)
	}
}

func TestCTYunLegacyV2022BillingFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/acct/acct-openapi/queryProductCycleBill":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_msg":"ctyun-EOP: API Not Found","statusCode":"CTAPI_10000"}`))
		case "/monthly_bill_summary_billType":
			_, _ = w.Write([]byte(`{"statusCode":"800","message":"OK","returnObj":{"totalAmount":"10456.00000","totalCashAmount":"10456.00000","totalCouponAmount":"500.00000"}}`))
		case "/qryOnDemandBillDetail_Prod_CycleId":
			// Unsettled current-month row: amount="0", payableAmount="6356" (fen -> 63.56 yuan)
			_, _ = w.Write([]byte(`{"statusCode":"800","msg":"OK","returnObj":{"pageNo":1,"pageSize":100,"totalCount":1,"result":[
				{"productName":"云主机带宽按需","payableAmount":"6356","amount":"0","coupon":"0"}
			]}}`))
		case "/qryCycleBillDetail_Prod_CycleId":
			// Subscription row: amount="4100", payableAmount="4100" (fen -> 41.00 yuan)
			_, _ = w.Write([]byte(`{"statusCode":"800","msg":"OK","returnObj":{"pageNo":1,"pageSize":100,"totalCount":1,"result":[
				{"productName":"云主机(OVMS)","payableAmount":"4100","amount":"4100","coupon":"500"}
			]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client()}
	res, err := c.Collect(context.Background(), map[string]any{
		"billing_endpoint": srv.URL,
		"sync_instances":   false,
	}, map[string]string{
		"access_key": "ak-1",
		"secret_key": "sk-1",
	})
	if err != nil {
		t.Fatalf("collect fallback: %v", err)
	}
	if res.Cloud.Extra["billing_api"] != "v2022-03-08" {
		t.Fatalf("expected v2022-03-08 fallback, got %#v", res.Cloud.Extra)
	}
	if math.Abs(res.Cloud.MTDSpend-104.56) > 1e-6 || math.Abs(res.Cloud.CreditsApplied-5.0) > 1e-6 {
		t.Fatalf("unexpected fallback spend/coupon: %#v", res.Cloud)
	}
	if len(res.Cloud.Services) != 2 || res.Cloud.Services[0].Service != "云主机带宽按需" || math.Abs(res.Cloud.Services[0].Amount-63.56) > 1e-6 || res.Cloud.Services[1].Service != "云主机(OVMS)" || math.Abs(res.Cloud.Services[1].Amount-41.0) > 1e-6 {
		t.Fatalf("unexpected fallback services: %#v", res.Cloud.Services)
	}
}

func TestCTYunAuthErrorDoesNotFallback(t *testing.T) {
	legacyCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/acct/acct-openapi/queryProductCycleBill" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_msg":"signature verification failed","statusCode":"CTAPI_10009"}`))
			return
		}
		legacyCalled = true
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client()}
	_, err := c.Collect(context.Background(), map[string]any{
		"billing_endpoint": srv.URL,
		"sync_instances":   false,
	}, map[string]string{
		"access_key": "ak-1",
		"secret_key": "sk-1",
	})
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected HTTP 403 error, got %v", err)
	}
	if legacyCalled {
		t.Fatal("legacy fallback endpoint must not be called on 403 auth error")
	}
}
