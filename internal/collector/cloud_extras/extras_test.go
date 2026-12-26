package cloud_extras

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCloudExtrasCollectors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v2/customers/my/balance":
			_, _ = w.Write([]byte(`{"month_to_date_usage":"12.34","account_balance":"-50.00"}`))
		case "/v2/account":
			_, _ = w.Write([]byte(`{"account":{"balance":-25.5,"pending_charges":6.25}}`))
		case "/v4/account":
			_, _ = w.Write([]byte(`{"balance":-10.0,"balance_uninvoiced":4.5}`))
		case "/v1/servers":
			_, _ = w.Write([]byte(`{"servers":[{"id":42,"name":"web-1","created":"2026-01-12T10:00:00+00:00","datacenter":{"location":{"name":"fsn1"}},"server_type":{"name":"cpx11","prices":[{"location":"fsn1","price_monthly":{"gross":"4.55"}}]}} ]}`))
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	do := &DigitalOcean{Client: srv.Client(), BaseURL: srv.URL}
	r1, err := do.Collect(ctx, nil, map[string]string{"api_token": "t"})
	if err != nil || math.Abs(r1.Cloud.Balance-50) > 1e-6 || math.Abs(r1.Cloud.MTDSpend-12.34) > 1e-6 {
		t.Fatalf("DO mismatch: %#v err=%v", r1, err)
	}

	vu := &Vultr{Client: srv.Client(), BaseURL: srv.URL}
	r2, err := vu.Collect(ctx, nil, map[string]string{"api_key": "t"})
	if err != nil || math.Abs(r2.Cloud.Balance-25.5) > 1e-6 || math.Abs(r2.Cloud.MTDSpend-6.25) > 1e-6 {
		t.Fatalf("Vultr mismatch: %#v err=%v", r2, err)
	}

	li := &Linode{Client: srv.Client(), BaseURL: srv.URL}
	r3, err := li.Collect(ctx, nil, map[string]string{"api_token": "t"})
	if err != nil || math.Abs(r3.Cloud.Balance-10) > 1e-6 || math.Abs(r3.Cloud.MTDSpend-4.5) > 1e-6 {
		t.Fatalf("Linode mismatch: %#v err=%v", r3, err)
	}

	hz := &Hetzner{Client: srv.Client(), BaseURL: srv.URL}
	r4, err := hz.Collect(ctx, nil, map[string]string{"api_token": "t"})
	if err != nil || math.Abs(r4.Cloud.MTDSpend-4.55) > 1e-6 || r4.Cloud.Currency != "EUR" {
		t.Fatalf("Hetzner mismatch: %#v err=%v", r4, err)
	}
	if len(r4.Subscriptions) != 1 || r4.Subscriptions[0].ExternalKey != "server:42" || r4.Subscriptions[0].Vendor != "hetzner" {
		t.Fatalf("Hetzner synced subscription mismatch: %#v", r4.Subscriptions)
	}
}
