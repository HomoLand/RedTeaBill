package aliyun

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAliyunSignAndCollect(t *testing.T) {
	sig := SignRPC("GET", map[string]string{"Action": "QueryAccountBalance", "AccessKeyId": "testid"}, "testsecret")
	if sig == "" {
		t.Fatalf("empty signature")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("Signature") == "" {
			t.Errorf("missing Signature param")
		}
		w.Header().Set("Content-Type", "application/json")
		switch q.Get("Action") {
		case "QueryAccountBalance":
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"AvailableCashAmount":"1,000.00","AvailableAmount":"1,234.56","Currency":"CNY"}}`))
		case "QueryCashCoupons":
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"CashCoupon":[{"Balance":"300.00"},{"Balance":"50.00"}]}}`))
		case "QueryBillOverview":
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"Items":{"Item":[
				{"ProductName":"ECS","PretaxAmount":120.5,"DeductedByCashCoupons":20.0},
				{"ProductName":"OSS","PretaxAmount":15.25,"DeductedByCoupons":5.25}
			]}}}`))
		case "QueryResourcePackageInstances":
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"Instances":{"Instance":[
				{"PackageType":"CDT","TotalAmount":"200","RemainingAmount":"145.5","TotalAmountUnit":"GB"}
			]}}}`))
		case "QueryDomainList":
			_, _ = w.Write([]byte(`{"Data":{"Domain":[{"DomainName":"ali-demo.cn","ExpirationDate":"2027-09-01 00:00:00"}]}}`))
		case "QueryAvailableInstances":
			_, _ = w.Write([]byte(`{"Data":{"InstanceList":[{"InstanceID":"i-bp123","ProductCode":"ecs","EndTime":"2027-03-10T16:00:00Z","RenewStatus":"AutoRenewal"}]}}`))
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), Endpoint: srv.URL, DomainEndpoint: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{"site": "cn", "include_traffic_packages": true, "include_credits": true, "sync_domains": true, "sync_instances": true}, map[string]string{
		"access_key_id": "ak123", "access_key_secret": "sk456",
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if math.Abs(res.Cloud.CashBalance-1000.0) > 1e-6 || math.Abs(res.Cloud.CreditBalance-350.0) > 1e-6 || math.Abs(res.Cloud.Balance-1350.0) > 1e-6 {
		t.Fatalf("unexpected balances: %#v", res.Cloud)
	}
	if math.Abs(res.Cloud.MTDSpend-135.75) > 1e-6 || math.Abs(res.Cloud.CreditsApplied-25.25) > 1e-6 {
		t.Fatalf("unexpected spend/applied: %#v", res.Cloud)
	}
	if math.Abs(res.Cloud.TrafficRemainingGB-145.5) > 1e-6 {
		t.Fatalf("unexpected traffic remaining: %f", res.Cloud.TrafficRemainingGB)
	}
	if len(res.Domains) != 1 || res.Domains[0].Domain != "ali-demo.cn" {
		t.Fatalf("unexpected domains: %#v", res.Domains)
	}
	if len(res.Subscriptions) != 1 || res.Subscriptions[0].ExternalKey != "inst:i-bp123" || res.Subscriptions[0].Category != "vps" || !res.Subscriptions[0].AutoRenew {
		t.Fatalf("unexpected synced instances: %#v", res.Subscriptions)
	}
}

func TestAliyunSWASTrafficAndClassification(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		switch q.Get("Action") {
		case "QueryAccountBalance":
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"AvailableCashAmount":"100.00","Currency":"CNY"}}`))
		case "QueryResourcePackageInstances":
			// Use Data.Instance shape (not Data.Instances.Instance) and include expired/ossbag/CDT bags
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"Instance":[
				{"InstanceId":"package-cn-active","PackageType":"CDT","Remark":"华东 CDT 流量包","Status":"Available","ExpiryTime":"2029-01-01T00:00:00Z","TotalAmount":"200","RemainingAmount":"150","TotalAmountUnit":"GB"},
				{"InstanceId":"package-cn-oss","PackageType":"ossbag","Remark":"OSS 存储包","Status":"Available","ExpiryTime":"2029-01-01T00:00:00Z","TotalAmount":"500","RemainingAmount":"400","TotalAmountUnit":"GB"},
				{"InstanceId":"package-cn-exp","PackageType":"CDT","Remark":"过期流量包","Status":"Expired","ExpiryTime":"2020-01-01T00:00:00Z","TotalAmount":"100","RemainingAmount":"100","TotalAmountUnit":"GB"}
			]}}`))
		case "QueryAvailableInstances":
			recentExp := time.Now().UTC().AddDate(0, 0, -5).Format(time.RFC3339)
			_, _ = w.Write([]byte(`{"Data":{"TotalCount":8,"InstanceList":[
				{"InstanceID":"b8b54402ff2e4a81a1","ProductCode":"ace_eweb","Region":"cn-hangzhou","CreateTime":"2026-04-10T06:00:00Z","EndTime":"2027-04-10T16:00:00Z","RenewStatus":"AutoRenewal","RenewalDuration":1,"RenewalDurationUnit":"Year"},
				{"InstanceID":"i-bp1ecs","ProductCode":"ecs","Region":"cn-shanghai","EndTime":"2027-05-01T16:00:00Z","RenewStatus":"ManualRenewal","RenewalDuration":3,"RenewalDurationUnit":"Month"},
				{"InstanceID":"149493168","ProductCode":"MPAPI-MT9-DT57","EndTime":"2027-06-01T16:00:00Z","RenewStatus":"ManualRenewal"},
				{"InstanceID":"package-cn-active","ProductCode":"cdt","EndTime":"2027-08-01T16:00:00Z","RenewStatus":"ManualRenewal"},
				{"InstanceID":"dom-1","ProductCode":"domain","EndTime":"2027-09-01T16:00:00Z","RenewStatus":"ManualRenewal"},
				{"InstanceID":"package-cn-apg44mvtg0ct","Status":"Normal","SubStatus":"Normal","EndTime":"2025-03-10T16:00:00Z","CreateTime":"2025-02-10T03:29:05Z","RenewalDuration":0,"RenewalDurationUnit":"M","RenewStatus":"ManualRenewal"},
				{"InstanceID":"i-released","ProductCode":"ecs","Status":"Released","EndTime":"2027-09-01T16:00:00Z","RenewStatus":"ManualRenewal"},
				{"InstanceID":"i-grace","ProductCode":"ecs","Status":"Normal","EndTime":"` + recentExp + `","RenewStatus":"ManualRenewal"}
			]}}`))
		case "DescribeInstanceBill":
			_, _ = w.Write([]byte(`{"Data":{"Items":[
				{"InstanceID":"149493168","NickName":"企业邮箱市场版","SubscriptionType":"Subscription","PretaxAmount":88.5},
				{"InstanceID":"i-bp1ecs","NickName":"bss-fallback-name","SubscriptionType":"Subscription","PretaxAmount":120}
			]}}`))
		case "DescribeInstances":
			_, _ = w.Write([]byte(`{"Instances":{"Instance":[
				{"InstanceId":"i-bp1ecs","InstanceName":"sh-ecs-prod","HostName":"ecs-host"}
			]}}`))
		case "ListInstances":
			_, _ = w.Write([]byte(`{"Instances":[
				{"InstanceId":"b8b54402ff2e4a81a1","InstanceName":"hz-swas-web","RegionId":"cn-hangzhou","CreationTime":"2026-04-10T06:00:00Z","ExpiredTime":"2027-04-10T16:00:00Z","ResourceSpec":{"Flow":1024}},
				{"InstanceId":"swas-unmetered-1","InstanceName":"sh-swas-200m","RegionId":"cn-hangzhou","CreationTime":"2026-04-12T06:00:00Z","ExpiredTime":"2027-04-12T16:00:00Z","ResourceSpec":{"Flow":0}}
			]}`))
		case "ListInstancesTrafficPackages":
			_, _ = w.Write([]byte(`{"InstanceTrafficPackageUsages":[
				{"InstanceId":"b8b54402ff2e4a81a1","TrafficUsed":107374182400,"TrafficOverflow":5368709120},
				{"InstanceId":"swas-unmetered-1","TrafficUsed":21474836480,"TrafficOverflow":0}
			]}`))
		case "QueryDomainList":
			_, _ = w.Write([]byte(`{"Data":{"Domain":[{"DomainName":"ali-test.cn","ExpirationDate":"2027-09-01 00:00:00"}]}}`))
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), Endpoint: srv.URL, DomainEndpoint: srv.URL, SWASEndpoint: srv.URL, ECSEndpoint: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{
		"site":                     "cn",
		"include_credits":          false,
		"include_traffic_packages": true,
		"sync_domains":             true,
		"sync_instances":           true,
		"enable_swas":              true,
	}, map[string]string{"access_key_id": "ak", "access_key_secret": "sk"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	// CDT (200 total, 150 rem) + SWAS (1024 total, 1024-105=919 rem); ossbag and expired excluded
	if math.Abs(res.Cloud.TrafficTotalGB-1224) > 0.01 || math.Abs(res.Cloud.TrafficRemainingGB-1069) > 0.01 {
		t.Fatalf("unexpected combined traffic totals: total=%.2f rem=%.2f", res.Cloud.TrafficTotalGB, res.Cloud.TrafficRemainingGB)
	}
	if len(res.Traffic) != 2 || res.Traffic[0].ServerID != "b8b54402ff2e4a81a1" || res.Traffic[0].ServerName != "hz-swas-web" || res.Traffic[0].TrafficMode != "both" || math.Abs(res.Traffic[0].UsedGB-105) > 0.01 || math.Abs(res.Traffic[0].QuotaGB-1024) > 0.01 {
		t.Fatalf("unexpected SWAS traffic snapshot: %#v", res.Traffic)
	}
	if res.Traffic[1].ServerID != "swas-unmetered-1" || res.Traffic[1].ServerName != "sh-swas-200m" || res.Traffic[1].QuotaGB != 0 || math.Abs(res.Traffic[1].UsedGB-20) > 0.01 {
		t.Fatalf("expected unlimited SWAS traffic snapshot (quota=0, used=20), got: %#v", res.Traffic[1])
	}
	if res.SkipTrafficReplace {
		t.Fatalf("expected SkipTrafficReplace=false")
	}
	// domain, 2025 expired package, and Released instance skipped; recently overdue (5d) & unlimited SWAS kept
	if len(res.Subscriptions) != 6 {
		t.Fatalf("expected 6 subscriptions (domain/expired/released skipped, grace & unmetered SWAS kept), got %d: %#v", len(res.Subscriptions), res.Subscriptions)
	}
	byKey := map[string]struct {
		name, cat, cycle string
		amt              float64
		quota            float64
		resetDay         int
	}{}
	for _, s := range res.Subscriptions {
		byKey[s.ExternalKey] = struct {
			name, cat, cycle string
			amt              float64
			quota            float64
			resetDay         int
		}{s.Name, s.Category, s.BillingCycle, s.Amount, s.TrafficQuotaGB, s.TrafficResetDay}
	}
	if got := byKey["inst:b8b54402ff2e4a81a1"]; got.name != "hz-swas-web" || got.cat != "vps" || got.cycle != "annual" || math.Abs(got.quota-1024) > 0.01 || got.resetDay != 10 {
		t.Fatalf("unexpected SWAS sub: %#v", got)
	}
	if got := byKey["inst:i-bp1ecs"]; got.name != "sh-ecs-prod" || got.cat != "vps" || got.cycle != "quarterly" || math.Abs(got.amt-120) > 0.01 {
		t.Fatalf("unexpected ECS sub: %#v", got)
	}
	if got := byKey["inst:149493168"]; got.name != "企业邮箱市场版" || got.cat != "saas" || math.Abs(got.amt-88.5) > 0.01 {
		t.Fatalf("unexpected Marketplace sub: %#v", got)
	}
	if got := byKey["inst:package-cn-active"]; got.name != "华东 CDT 流量包" || got.cat != "cloud_fixed" {
		t.Fatalf("unexpected package sub: %#v", got)
	}
	if _, found := byKey["inst:package-cn-apg44mvtg0ct"]; found {
		t.Fatalf("expected 2025 expired package to be filtered out")
	}
	if _, found := byKey["inst:i-released"]; found {
		t.Fatalf("expected Released instance to be filtered out")
	}
	if got, found := byKey["inst:i-grace"]; !found || got.cat != "vps" {
		t.Fatalf("expected recently overdue instance within 30d grace window to be kept, got found=%v %#v", found, got)
	}
}
