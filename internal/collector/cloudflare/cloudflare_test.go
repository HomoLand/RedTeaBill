package cloudflare

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCloudflareCollectAsCloud(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/accounts/acc1/subscriptions":
			_, _ = w.Write([]byte(`{"success":true,"result":[
				{"id":"sub-r2","state":"Paid","price":5,"currency":"USD","frequency":"monthly","current_period_end":"2027-01-15T00:00:00Z","rate_plan":{"id":"r2_paid","public_name":"R2 Paid"}},
				{"id":"sub-free","state":"Paid","price":0,"currency":"USD","frequency":"monthly","rate_plan":{"id":"free","public_name":"Free"}}
			]}`))
		case "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[
				{"id":"z1","name":"free.example.com","plan":{"name":"Free Website"}},
				{"id":"z2","name":"pro.example.com","plan":{"name":"Pro Website"}}
			]}`))
		case "/zones/z2/subscription":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"sub-z2","state":"Paid","price":20,"currency":"USD","frequency":"monthly","current_period_end":"2027-01-20T00:00:00Z","rate_plan":{"id":"pro","public_name":"Pro Website"}}}`))
		case "/accounts/acc1/registrar/domains":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"name":"example.com","expires_at":"2027-08-01T00:00:00Z","auto_renew":true}]}`))
		case "/graphql", "/accounts/acc1/r2/buckets", "/accounts/acc1/workers/scripts":
			t.Errorf("removed legacy endpoint %s should not be called", r.URL.Path)
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), BaseURL: srv.URL}
	if c.Meta().Category != "cloud" {
		t.Fatalf("expected category cloud, got %q", c.Meta().Category)
	}
	res, err := c.Collect(context.Background(), map[string]any{"account_id": "acc1"}, map[string]string{"api_token": "cf-tok"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if res.Category != "cloud" || res.Cloud == nil {
		t.Fatalf("expected cloud result, got %#v", res)
	}
	if math.Abs(res.Cloud.MTDSpend-25.0) > 1e-6 {
		t.Fatalf("expected MTD 25.0 USD, got %f", res.Cloud.MTDSpend)
	}
	if len(res.Subscriptions) != 2 {
		t.Fatalf("expected 2 synced paid subscriptions, got %#v", res.Subscriptions)
	}
	if res.Subscriptions[0].LinkedEntity != "sub-r2" || res.Subscriptions[1].LinkedEntity != "pro.example.com" {
		t.Fatalf("unexpected cloudflare linked_entity values: %#v", res.Subscriptions)
	}
	if len(res.Domains) != 1 || res.Domains[0].Domain != "example.com" {
		t.Fatalf("unexpected domains: %#v", res.Domains)
	}
}
