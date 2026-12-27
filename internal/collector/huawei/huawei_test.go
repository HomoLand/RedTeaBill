package huawei

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHuaweiSignAndCollect(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://bss.myhuaweicloud.com/v2/accounts/customer-accounts/balances", nil)
	sig := SignSDKHMAC(req, nil, "HWAK", "HWSK", time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC))
	if sig == "" || !strings.HasPrefix(req.Header.Get("Authorization"), "SDK-HMAC-SHA256 Access=HWAK") {
		t.Fatalf("bad huawei auth header: %s", req.Header.Get("Authorization"))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "balances"):
			_, _ = w.Write([]byte(`{"account_balances":[{"account_type":1,"amount":320.5,"currency":"CNY"},{"account_type":5,"amount":50,"currency":"CNY"}]}`))
		case strings.Contains(r.URL.Path, "coupons"):
			_, _ = w.Write([]byte(`{"quota_list":[{"balance":100}]}`))
		case strings.Contains(r.URL.Path, "subscriptions/resources/query"):
			_, _ = w.Write([]byte(`{"data":[
				{"resource_id":"hw-res-1","resource_name":"ecs-hw","status":2,"expired_time":"2027-06-15T00:00:00Z"},
				{"resource_id":"hw-exp-2025","resource_name":"old-pkg","status":2,"expired_time":"2025-03-10T00:00:00Z"},
				{"resource_id":"hw-released","resource_name":"del-ecs","status":6,"expired_time":"2027-06-15T00:00:00Z"}
			]}`))
		default:
			_, _ = w.Write([]byte(`{"consume_amount":95.25,"currency":"CNY"}`))
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), Endpoint: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{"site": "cn", "include_credits": true, "sync_instances": true}, map[string]string{"access_key": "ak", "secret_key": "sk"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if math.Abs(res.Cloud.CashBalance-320.5) > 1e-6 || math.Abs(res.Cloud.CreditBalance-150.0) > 1e-6 || math.Abs(res.Cloud.Balance-470.5) > 1e-6 || math.Abs(res.Cloud.MTDSpend-95.25) > 1e-6 {
		t.Fatalf("unexpected huawei result: %#v", res.Cloud)
	}
	if len(res.Subscriptions) != 1 || res.Subscriptions[0].ExternalKey != "res:hw-res-1" || res.Subscriptions[0].Category != "cloud_fixed" {
		t.Fatalf("unexpected huawei instances: %#v", res.Subscriptions)
	}
}

func TestHuaweiCategoryClassification(t *testing.T) {
	if got := classifyHuaweiCategory("hws.service.type.ec2", ""); got != "vps" {
		t.Fatalf("expected ec2 -> vps, got %q", got)
	}
	if got := classifyHuaweiCategory("", "云耀云服务器HECS"); got != "vps" {
		t.Fatalf("expected HECS -> vps, got %q", got)
	}
	if got := classifyHuaweiCategory("hws.service.type.obs", "对象存储服务"); got != "cloud_fixed" {
		t.Fatalf("expected obs -> cloud_fixed, got %q", got)
	}
}
