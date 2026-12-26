package currency

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/HomoLand/RedTeaBill/internal/db"
)

func TestCurrencySyncConvertAndOverride(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "fx.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"success","rates":{"USD":1,"CNY":7.2,"EUR":0.9,"HKD":7.8,"JPY":150}}`))
	}))
	defer srv.Close()

	svc := NewService(store)
	if err := svc.SeedAndLoad(ctx); err != nil {
		t.Fatalf("seed: %v", err)
	}
	svc.SetEndpoints(srv.URL, srv.URL)
	if err := svc.SyncRates(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}

	if got := svc.Convert(10, "USD", "CNY"); math.Abs(got-72) > 1e-6 {
		t.Fatalf("USD->CNY = %f, want 72", got)
	}
	if got := svc.Convert(9, "EUR", "CNY"); math.Abs(got-72) > 1e-6 {
		t.Fatalf("EUR->CNY = %f, want 72", got)
	}

	ov := 7.5
	if err := svc.SetOverride(ctx, "CNY", &ov); err != nil {
		t.Fatalf("set override: %v", err)
	}
	if got := svc.Convert(10, "USD", "CNY"); math.Abs(got-75) > 1e-6 {
		t.Fatalf("overridden USD->CNY = %f, want 75", got)
	}
	// Syncing again must preserve override
	if err := svc.SyncRates(ctx); err != nil {
		t.Fatalf("re-sync: %v", err)
	}
	if got := svc.Convert(10, "USD", "CNY"); math.Abs(got-75) > 1e-6 {
		t.Fatalf("override lost after sync: %f", got)
	}
	// Clearing override restores synced rate
	if err := svc.SetOverride(ctx, "CNY", nil); err != nil {
		t.Fatalf("clear override: %v", err)
	}
	if got := svc.Convert(10, "USD", "CNY"); math.Abs(got-72) > 1e-6 {
		t.Fatalf("cleared USD->CNY = %f, want 72", got)
	}

	// RTB (Black Tea bottle) default 4.0 CNY -> 1 USD = 7.2 / 4.0 = 1.8 RTB
	if got := svc.Convert(1, "USD", "RTB"); math.Abs(got-1.8) > 1e-6 {
		t.Fatalf("USD->RTB = %f, want 1.8", got)
	}
	if got := svc.Convert(4, "CNY", "RTB"); math.Abs(got-1.0) > 1e-6 {
		t.Fatalf("4 CNY->RTB = %f, want 1.0", got)
	}
	// Update redtea_unit_price_cny to 5.0 -> 7.2 / 5.0 = 1.44 RTB/USD
	if err := svc.SetRedTeaPriceCNY(ctx, 5.0); err != nil {
		t.Fatalf("set black tea price: %v", err)
	}
	if got := svc.EffectiveRateToUSD("RTB"); math.Abs(got-1.44) > 1e-6 {
		t.Fatalf("expected RTB rate 1.44, got %f", got)
	}
	// Manual override on RTB must survive SyncRates
	rtbOv := 2.0
	if err := svc.SetOverride(ctx, "RTB", &rtbOv); err != nil {
		t.Fatalf("set RTB override: %v", err)
	}
	if err := svc.SyncRates(ctx); err != nil {
		t.Fatalf("sync with RTB override: %v", err)
	}
	if got := svc.EffectiveRateToUSD("RTB"); math.Abs(got-2.0) > 1e-6 {
		t.Fatalf("RTB override lost after sync: %f", got)
	}
}
