package tencent

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

	var mu sync.Mutex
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
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			lhCalls++
			lhBody = string(raw)
			mu.Unlock()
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
	mu.Lock()
	gotLHCalls, gotLHBody := lhCalls, lhBody
	mu.Unlock()
	if gotLHCalls != 2 || !strings.Contains(gotLHBody, `"Limit":100`) {
		t.Fatalf("expected 2 deduped region calls with Limit=100, got calls=%d body=%s", gotLHCalls, gotLHBody)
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
	var mu sync.Mutex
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
			reg := r.Header.Get("X-TC-Region")
			mu.Lock()
			seenRegions = append(seenRegions, reg)
			mu.Unlock()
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
	mu.Lock()
	gotRegions := append([]string(nil), seenRegions...)
	mu.Unlock()
	if len(gotRegions) != 1 || gotRegions[0] != "ap-guangzhou" {
		t.Fatalf("expected auto-discovered ap-guangzhou, got %#v", gotRegions)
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

func TestTencentLighthouseUnlimitedRazorspeedAndRegionDiscovery(t *testing.T) {
	var mu sync.Mutex
	var tpRegions []string
	var renewCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		reg := r.Header.Get("X-TC-Region")
		switch r.Header.Get("X-TC-Action") {
		case "DescribeAccountBalance":
			_, _ = w.Write([]byte(`{"Response":{"RealBalance":10000}}`))
		case "DescribeRenewInstances":
			mu.Lock()
			renewCalls++
			callNum := renewCalls
			mu.Unlock()
			if callNum == 1 {
				_, _ = w.Write([]byte(`{"Response":{"NextToken":"page2","InstanceList":[
					{"InstanceId":"lhins-razor1","InstanceName":"sh-锐驰","ProductCode":"p_lighthouse","RegionCode":"ap-others","ExpireTime":"2027-08-01 00:00:00","RenewFlag":"NOTIFY_AND_AUTO_RENEW","Fee":40,"RenewPeriod":1,"RenewPeriodUnit":"m"}
				]}}`))
			} else {
				if !strings.Contains(body, `"NextToken":"page2"`) {
					t.Errorf("expected NextToken=page2 on page 2, got %s", body)
				}
				_, _ = w.Write([]byte(`{"Response":{"InstanceList":[
					{"InstanceId":"lhins-std","InstanceName":"gz-std","ProductCode":"p_lighthouse","RegionCode":"ap-guangzhou","ExpireTime":"2027-09-01 00:00:00","Fee":60,"RenewPeriod":1,"RenewPeriodUnit":"m"}
				]}}`))
			}
		case "DescribeRegions":
			_, _ = w.Write([]byte(`{"Response":{"RegionSet":[
				{"Region":"ap-shanghai","RegionState":"AVAILABLE"},
				{"Region":"ap-tokyo","RegionState":"AVAILABLE"},
				{"Region":"ap-guangzhou","RegionState":"AVAILABLE"},
				{"Region":"ap-disabled","RegionState":"UNAVAILABLE"}
			]}}`))
		case "DescribeInstances":
			switch reg {
			case "ap-shanghai":
				_, _ = w.Write([]byte(`{"Response":{"TotalCount":5,"InstanceSet":[
					{"InstanceId":"lhins-razor1","InstanceName":"sh-razor-1","InstanceState":"RUNNING","BundleId":"bundle_rs_nmc_lin_med2_01","CreatedTime":"2026-04-12T05:00:00Z","ExpiredTime":"2027-08-01T00:00:00Z","RenewFlag":"NOTIFY_AND_AUTO_RENEW"},
					{"InstanceId":"lhins-razor2","InstanceName":"sh-razor-empty","InstanceState":"STOPPED","BundleId":"bundle_rs_nmc_lin_med2_01","CreatedTime":"2026-05-09T05:00:00Z","ExpiredTime":"2027-08-01T00:00:00Z","RenewFlag":"NOTIFY_AND_MANUAL_RENEW"},
					{"InstanceId":"lhins-razor-new","InstanceName":"sh-razor-new","InstanceState":"RUNNING","BundleId":"bundle_rs_nmc_lin_med2_01","CreatedTime":"2026-06-20T05:00:00Z","ExpiredTime":"2027-07-01T00:00:00Z","RenewFlag":"NOTIFY_AND_AUTO_RENEW"},
					{"InstanceId":"lhins-shut","InstanceName":"sh-shutdown","InstanceState":"SHUTDOWN","CreatedTime":"2026-01-01T00:00:00Z","ExpiredTime":"2027-01-01T00:00:00Z"},
					{"InstanceId":"lhins-term","InstanceName":"sh-terminating","InstanceState":"TERMINATING","CreatedTime":"2026-01-01T00:00:00Z","ExpiredTime":"2027-01-01T00:00:00Z"}
				]}}`))
			case "ap-tokyo":
				_, _ = w.Write([]byte(`{"Response":{"TotalCount":0,"InstanceSet":[]}}`))
			case "ap-guangzhou":
				_, _ = w.Write([]byte(`{"Response":{"TotalCount":1,"InstanceSet":[
					{"InstanceId":"lhins-std","InstanceName":"gz-std","InstanceState":"RUNNING","CreatedTime":"2026-03-01T00:00:00Z","ExpiredTime":"2027-09-01T00:00:00Z"}
				]}}`))
			default:
				t.Errorf("unexpected DescribeInstances region: %s", reg)
			}
		case "DescribeInstancesTrafficPackages":
			mu.Lock()
			tpRegions = append(tpRegions, reg)
			mu.Unlock()
			switch reg {
			case "ap-shanghai":
				// lhins-razor1 is intentionally omitted; lhins-razor2 has empty TrafficPackageSet; lhins-razor3 has 0 quota + 30 GiB used
				_, _ = w.Write([]byte(`{"Response":{"TotalCount":2,"InstanceTrafficPackageSet":[
					{"InstanceId":"lhins-razor2","TrafficPackageSet":[]},
					{"InstanceId":"lhins-razor3","TrafficPackageSet":[
						{"TrafficPackageTotal":0,"TrafficPackageRemaining":0,"TrafficUsed":32212254720,"StartTime":"2026-12-03T00:00:00Z","EndTime":"2027-01-02T23:59:59Z"}
					]}
				]}}`))
			case "ap-guangzhou":
				_, _ = w.Write([]byte(`{"Response":{"TotalCount":1,"InstanceTrafficPackageSet":[
					{"InstanceId":"lhins-std","TrafficPackageSet":[
						{"TrafficPackageTotal":214748364800,"TrafficPackageRemaining":107374182400,"TrafficUsed":107374182400,"StartTime":"2026-12-01T00:00:00Z","EndTime":"2026-12-31T23:59:59Z"}
					]}
				]}}`))
			default:
				t.Errorf("should not query TrafficPackages on empty discovered region %s", reg)
			}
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
		"sync_domains":       false,
		"sync_instances":     true,
	}, map[string]string{"secret_id": "id1", "secret_key": "key1"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	mu.Lock()
	gotRenewCalls := renewCalls
	gotTPRegions := append([]string(nil), tpRegions...)
	mu.Unlock()
	if gotRenewCalls != 2 {
		t.Fatalf("expected 2 DescribeRenewInstances pages, got %d", gotRenewCalls)
	}
	for _, r := range gotTPRegions {
		if r == "ap-tokyo" || r == "ap-disabled" {
			t.Fatalf("unexpected TrafficPackages call on region %s (all: %v)", r, gotTPRegions)
		}
	}
	if math.Abs(res.Cloud.TrafficTotalGB-200) > 1e-6 || math.Abs(res.Cloud.TrafficRemainingGB-100) > 1e-6 {
		t.Fatalf("unlimited instances must not inflate account traffic totals, got total=%.2f rem=%.2f", res.Cloud.TrafficTotalGB, res.Cloud.TrafficRemainingGB)
	}

	trafficByID := map[string]struct {
		used, quota float64
		mode, start, end string
	}{}
	for _, tr := range res.Traffic {
		trafficByID[tr.ServerID] = struct {
			used, quota float64
			mode, start, end string
		}{tr.UsedGB, tr.QuotaGB, tr.TrafficMode, tr.PeriodStart, tr.PeriodEnd}
	}
	if len(trafficByID) != 5 {
		t.Fatalf("expected 5 traffic items (3 shanghai + 1 razor3 + 1 guangzhou; shut/term skipped), got %#v", res.Traffic)
	}
	if r1, ok := trafficByID["lhins-razor1"]; !ok || r1.quota != 0 || r1.used != 0 || r1.mode != "both" || r1.start == "" || r1.end == "" {
		t.Fatalf("unexpected lhins-razor1 traffic: ok=%v %+v", ok, r1)
	}
	if r2, ok := trafficByID["lhins-razor2"]; !ok || r2.quota != 0 || r2.used != 0 || r2.mode != "both" {
		t.Fatalf("unexpected lhins-razor2 (STOPPED + empty TrafficPackageSet): ok=%v %+v", ok, r2)
	}
	if r3, ok := trafficByID["lhins-razor3"]; !ok || r3.quota != 0 || math.Abs(r3.used-30) > 1e-6 || r3.mode != "both" {
		t.Fatalf("unexpected lhins-razor3 (0 quota + 30 GiB used): ok=%v %+v", ok, r3)
	}
	if _, skipped := trafficByID["lhins-shut"]; skipped {
		t.Fatalf("expected SHUTDOWN instance skipped")
	}
	if _, skipped := trafficByID["lhins-term"]; skipped {
		t.Fatalf("expected TERMINATING instance skipped")
	}

	subByKey := map[string]struct {
		cat   string
		quota float64
		rday  int
		auto  bool
	}{}
	for _, s := range res.Subscriptions {
		subByKey[s.ExternalKey] = struct {
			cat   string
			quota float64
			rday  int
			auto  bool
		}{s.Category, s.TrafficQuotaGB, s.TrafficResetDay, s.AutoRenew}
	}
	if s1, ok := subByKey["inst:lhins-razor1"]; !ok || s1.cat != "vps" || s1.quota != 0 || s1.rday != 12 || !s1.auto {
		t.Fatalf("unexpected lhins-razor1 sub: ok=%v %+v", ok, s1)
	}
	if sn, ok := subByKey["inst:lhins-razor-new"]; !ok || sn.cat != "vps" || sn.quota != 0 || sn.rday != 20 || !sn.auto {
		t.Fatalf("expected newly discovered lhins-razor-new sub, got ok=%v %+v", ok, sn)
	}
}
