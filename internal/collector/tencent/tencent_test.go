package tencent

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTencentTC3SignAndCollect(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	req, _ := http.NewRequest(http.MethodPost, "https://billing.tencentcloudapi.com/", nil)
	sig := SignTC3(req, []byte("{}"), "billing", "AKID", "SECRET", now)
	if sig == "" || !strings.HasPrefix(req.Header.Get("Authorization"), "TC3-HMAC-SHA256 Credential=AKID/2026-12-25/billing/tc3_request") {
		t.Fatalf("unexpected TC3 header: %s", req.Header.Get("Authorization"))
	}

	var lhCalls int
	var lhBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("X-TC-Action") {
		case "DescribeAccountBalance":
			_, _ = w.Write([]byte(`{"Response":{"RealBalance":50025}}`))
		case "DescribeVoucherInfo":
			_, _ = w.Write([]byte(`{"Response":{"Unit":"分","VoucherInfos":[{"Balance":15000},{"Balance":5000}]}}`))
		case "DescribeBillSummaryByProduct":
			_, _ = w.Write([]byte(`{"Response":{"SummaryOverview":[
				{"BusinessCodeName":"CVM","RealTotalCost":"88.50","VoucherPayAmount":"20.00"},
				{"BusinessCodeName":"COS","RealTotalCost":"11.50","VoucherPayAmount":"5.00"}
			]}}`))
		case "DescribeInstancesTrafficPackages":
			lhCalls++
			raw, _ := io.ReadAll(r.Body)
			lhBody = string(raw)
			// Return the same InstanceId across both regions to verify deduplication
			_, _ = w.Write([]byte(`{"Response":{"InstanceTrafficPackageSet":[{"InstanceId":"ins-tx1","TrafficPackageSet":[
				{"TrafficPackageTotal":107374182400,"TrafficPackageRemaining":53687091200,"TrafficUsed":53687091200,"StartTime":"2026-12-15 00:00:00","EndTime":"2027-01-14 23:59:59"}
			]}]}}`))
		case "DescribeDomainNameList":
			_, _ = w.Write([]byte(`{"Response":{"DomainSet":[{"DomainName":"tx-demo.com","ExpirationDate":"2027-07-01 00:00:00","AutoRenewFlag":1}]}}`))
		case "DescribeRenewInstances":
			_, _ = w.Write([]byte(`{"Response":{"InstanceList":[{"InstanceId":"ins-tx1","InstanceName":"sh-lh-1","ExpireTime":"2027-04-20 12:00:00","RenewFlag":"NOTIFY_AND_AUTO_RENEW","Fee":45,"TimeSpan":1,"TimeUnit":"y"}]}}`))
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), BillingEndpoint: srv.URL, LighthouseEndpoint: srv.URL, DomainEndpoint: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{
		"enable_lighthouse":  true,
		"lighthouse_regions": "ap-shanghai, ap-shanghai, ap-hongkong",
		"include_credits":    true,
		"sync_domains":       true,
		"sync_instances":     true,
	}, map[string]string{"secret_id": "id1", "secret_key": "key1"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if lhCalls != 2 || !strings.Contains(lhBody, `"Limit":100`) {
		t.Fatalf("expected 2 deduped region calls with Limit=100, got calls=%d body=%s", lhCalls, lhBody)
	}
	if res.SkipTrafficReplace {
		t.Fatalf("expected SkipTrafficReplace=false when Lighthouse succeeded")
	}
	if math.Abs(res.Cloud.CashBalance-500.25) > 1e-6 || math.Abs(res.Cloud.CreditBalance-200.0) > 1e-6 || math.Abs(res.Cloud.Balance-700.25) > 1e-6 {
		t.Fatalf("unexpected balances: %#v", res.Cloud)
	}
	if math.Abs(res.Cloud.MTDSpend-100.0) > 1e-6 || math.Abs(res.Cloud.CreditsApplied-25.0) > 1e-6 {
		t.Fatalf("unexpected billing amounts: %#v", res.Cloud)
	}
	if math.Abs(res.Cloud.TrafficTotalGB-100) > 1e-6 || math.Abs(res.Cloud.TrafficRemainingGB-50) > 1e-6 {
		t.Fatalf("unexpected deduped lighthouse traffic: %#v", res.Cloud)
	}
	if len(res.Traffic) != 1 || res.Traffic[0].ServerID != "ins-tx1" || res.Traffic[0].ServerName != "sh-lh-1" || res.Traffic[0].TrafficMode != "both" || math.Abs(res.Traffic[0].UsedGB-50) > 1e-6 || math.Abs(res.Traffic[0].QuotaGB-100) > 1e-6 || res.Traffic[0].PeriodStart != "2026-12-15" || res.Traffic[0].PeriodEnd != "2027-01-14" {
		t.Fatalf("unexpected per-instance lighthouse traffic: %#v", res.Traffic)
	}
	if len(res.Domains) != 1 || res.Domains[0].Domain != "tx-demo.com" || !res.Domains[0].AutoRenew {
		t.Fatalf("unexpected domains: %#v", res.Domains)
	}
	if len(res.Subscriptions) != 1 || res.Subscriptions[0].ExternalKey != "inst:ins-tx1" || res.Subscriptions[0].Category != "vps" || res.Subscriptions[0].BillingCycle != "annual" || math.Abs(res.Subscriptions[0].TrafficQuotaGB-100) > 1e-6 || res.Subscriptions[0].TrafficResetDay != 15 || !res.Subscriptions[0].AutoRenew {
		t.Fatalf("unexpected instances: %#v", res.Subscriptions)
	}
}

func TestTencentClassificationAndAutoRegionDiscovery(t *testing.T) {
	var seenRegions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("X-TC-Action") {
		case "DescribeAccountBalance":
			_, _ = w.Write([]byte(`{"Response":{"RealBalance":5000}}`))
		case "DescribeRenewInstances":
			_, _ = w.Write([]byte(`{"Response":{"InstanceList":[
				{"InstanceId":"lhins-abc","InstanceName":"gz-lh","ProductCode":"p_lighthouse","RegionCode":"ap-guangzhou","ExpireTime":"2027-06-01 00:00:00","RenewPeriod":1,"RenewPeriodUnit":"y","TimeSpan":1,"TimeUnit":"m","Fee":199},
				{"InstanceId":"cos-bucket-1","ProductName":"对象存储","ProductCode":"p_cos","ExpireTime":"2027-06-01 00:00:00","Fee":9.9},
				{"InstanceId":"dom-tx-1","ProductCode":"p_domain","ProductName":"域名注册","ExpireTime":"2027-07-01 00:00:00","Fee":55},
				{"InstanceId":"lhins-exp2025","InstanceName":"old-lh","ProductCode":"p_lighthouse","RegionCode":"ap-beijing","ExpireTime":"2025-03-10 00:00:00","Fee":99},
				{"InstanceId":"ins-isolated","InstanceName":"iso-cvm","ProductCode":"p_cvm","Status":"isolated","ExpireTime":"2027-06-01 00:00:00","Fee":88}
			]}}`))
		case "DescribeInstancesTrafficPackages":
			seenRegions = append(seenRegions, r.Header.Get("X-TC-Region"))
			_, _ = w.Write([]byte(`{"Response":{"InstanceTrafficPackageSet":[{"InstanceId":"lhins-abc","TrafficPackageSet":[
				{"TrafficPackageTotal":214748364800,"TrafficPackageRemaining":107374182400,"TrafficUsed":107374182400,"StartTime":"2026-12-05 00:00:00","EndTime":"2027-01-04 23:59:59"}
			]}]}}`))
		default:
			_, _ = w.Write([]byte(`{"Response":{}}`))
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), BillingEndpoint: srv.URL, LighthouseEndpoint: srv.URL, DomainEndpoint: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{
		"enable_lighthouse":  true,
		"lighthouse_regions": "",
		"include_credits":    false,
		"sync_domains":       true,
		"sync_instances":     true,
	}, map[string]string{"secret_id": "id1", "secret_key": "key1"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(seenRegions) != 1 || seenRegions[0] != "ap-guangzhou" {
		t.Fatalf("expected auto-discovered ap-guangzhou, got %#v", seenRegions)
	}
	if len(res.Subscriptions) != 2 {
		t.Fatalf("expected 2 subscriptions (domain skipped), got %#v", res.Subscriptions)
	}
	if res.Subscriptions[0].Category != "vps" || res.Subscriptions[0].BillingCycle != "annual" || math.Abs(res.Subscriptions[0].TrafficQuotaGB-200) > 1e-6 || res.Subscriptions[0].TrafficResetDay != 5 {
		t.Fatalf("unexpected lighthouse sub: %#v", res.Subscriptions[0])
	}
	if res.Subscriptions[1].Category != "cloud_fixed" {
		t.Fatalf("unexpected cos sub: %#v", res.Subscriptions[1])
	}
	if len(res.Traffic) != 1 || res.Traffic[0].TrafficMode != "both" || res.Traffic[0].ServerName != "gz-lh" {
		t.Fatalf("unexpected traffic: %#v", res.Traffic)
	}
}

func TestTencentLighthouseAllRegionsFailedSkipsReplace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("X-TC-Action") {
		case "DescribeAccountBalance":
			_, _ = w.Write([]byte(`{"Response":{"RealBalance":10000}}`))
		case "DescribeInstancesTrafficPackages":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InternalError","Message":"timeout"}}}`))
		default:
			_, _ = w.Write([]byte(`{"Response":{}}`))
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), BillingEndpoint: srv.URL, LighthouseEndpoint: srv.URL, DomainEndpoint: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{
		"enable_lighthouse":  true,
		"lighthouse_regions": "ap-shanghai,ap-hongkong",
		"include_credits":    false,
		"sync_domains":       false,
		"sync_instances":     false,
	}, map[string]string{"secret_id": "id1", "secret_key": "key1"})
	if err != nil {
		t.Fatalf("collect should succeed with warning, got: %v", err)
	}
	if !res.SkipTrafficReplace {
		t.Fatalf("expected SkipTrafficReplace=true when all Lighthouse regions failed")
	}
	joinedWarnings := strings.Join(res.Warnings, "\n")
	if len(res.Warnings) != 2 || !strings.Contains(joinedWarnings, "lighthouse(ap-shanghai)") || !strings.Contains(joinedWarnings, "lighthouse(ap-hongkong)") {
		t.Fatalf("expected warnings for both failed regions, got: %#v", res.Warnings)
	}
}
