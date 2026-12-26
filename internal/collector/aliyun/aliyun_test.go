package aliyun

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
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
	if len(res.Subscriptions) != 1 || res.Subscriptions[0].ExternalKey != "inst:i-bp123" || !res.Subscriptions[0].AutoRenew {
		t.Fatalf("unexpected synced instances: %#v", res.Subscriptions)
	}
}
