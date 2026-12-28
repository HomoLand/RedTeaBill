package prometheus

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTieredElectricityTariff(t *testing.T) {
	tariff := ElectricityTariff{
		Mode:     "tiered",
		Currency: "CNY",
		Tiers: []TariffTier{
			{UpToKWh: 220, Rate: 0.50},
			{UpToKWh: 400, Rate: 0.60},
			{UpToKWh: 0, Rate: 0.80},
		},
	}

	if cost, _ := CalculateElectricityCost(0, tariff); cost != 0 {
		t.Fatalf("0 kWh should cost 0, got %f", cost)
	}
	// Exact tier 1 boundary
	if cost, _ := CalculateElectricityCost(220, tariff); math.Abs(cost-110) > 1e-6 {
		t.Fatalf("220 kWh want 110, got %f", cost)
	}
	// Multi-tier: 220*0.5 + 180*0.6 + 100*0.8 = 110 + 108 + 80 = 298
	cost, bd := CalculateElectricityCost(500, tariff)
	if math.Abs(cost-298) > 1e-6 || len(bd) != 3 {
		t.Fatalf("500 kWh want 298 (3 tiers), got %f (%d)", cost, len(bd))
	}

	// Flat mode
	flat := ElectricityTariff{Mode: "flat", FlatRate: 0.55}
	if c, _ := CalculateElectricityCost(100, flat); math.Abs(c-55) > 1e-6 {
		t.Fatalf("flat 100 kWh want 55, got %f", c)
	}

	// Duplicate bounded tier skipped instead of acting as unbounded
	dup := ElectricityTariff{
		Mode: "tiered",
		Tiers: []TariffTier{
			{UpToKWh: 200, Rate: 0.50},
			{UpToKWh: 200, Rate: 9.99},
			{UpToKWh: 0, Rate: 0.80},
		},
	}
	if cost, _ := CalculateElectricityCost(250, dup); math.Abs(cost-140) > 1e-6 {
		t.Fatalf("duplicate tier want 140 (200*0.5+50*0.8), got %f", cost)
	}
}

func TestAnnualTieredElectricityTariff(t *testing.T) {
	// User's example: 0-2000 @ 0.60, 2001-5000 @ 0.65, 5001+ @ 0.90
	tariff := ElectricityTariff{
		Mode:      "tiered",
		TierCycle: "annual",
		Currency:  "CNY",
		Tiers: []TariffTier{
			{UpToKWh: 0, Rate: 0.90},    // intentionally unsorted to test ordering
			{UpToKWh: 5000, Rate: 0.65},
			{UpToKWh: 2000, Rate: 0.60},
		},
	}

	// prior 4500, period 300 -> stays inside Tier 2: 300 * 0.65 = 195
	if cost, bd := CalculateElectricityCostWithOffset(300, 4500, tariff); math.Abs(cost-195) > 1e-6 || len(bd) != 1 {
		t.Fatalf("prior 4500 + 300 want 195 (1 tier), got %f (%d: %+v)", cost, len(bd), bd)
	}
	// prior 4500, period 800 -> 500 * 0.65 + 300 * 0.90 = 325 + 270 = 595
	if cost, bd := CalculateElectricityCostWithOffset(800, 4500, tariff); math.Abs(cost-595) > 1e-6 || len(bd) != 2 {
		t.Fatalf("prior 4500 + 800 want 595 (2 tiers), got %f (%d: %+v)", cost, len(bd), bd)
	}
	// prior 5200, period 300 -> entirely Tier 3: 300 * 0.90 = 270
	if cost, bd := CalculateElectricityCostWithOffset(300, 5200, tariff); math.Abs(cost-270) > 1e-6 || len(bd) != 1 {
		t.Fatalf("prior 5200 + 300 want 270 (1 tier), got %f (%d: %+v)", cost, len(bd), bd)
	}
	// prior 1800, period 3500 -> 200*0.60 + 3000*0.65 + 300*0.90 = 120 + 1950 + 270 = 2340
	if cost, bd := CalculateElectricityCostWithOffset(3500, 1800, tariff); math.Abs(cost-2340) > 1e-6 || len(bd) != 3 {
		t.Fatalf("prior 1800 + 3500 want 2340 (3 tiers), got %f (%d: %+v)", cost, len(bd), bd)
	}
	// Monthly mode ignores priorKWh
	monthly := tariff
	monthly.TierCycle = "monthly"
	if cost, bd := CalculateElectricityCostWithOffset(300, 4500, monthly); math.Abs(cost-180) > 1e-6 || len(bd) != 1 {
		t.Fatalf("monthly mode should ignore prior offset: want 180 (300*0.60), got %f (%+v)", cost, bd)
	}
}

func TestBillingCycleWindowAndPromQuery(t *testing.T) {
	// Before reset day in Feb (non-leap): reset 31 -> Jan 31
	now := time.Date(2025, 2, 10, 12, 0, 0, 0, time.UTC)
	start, _, win := BillingCycleWindow(31, now)
	if start.Format("2006-01-02") != "2025-01-31" || win == "" {
		t.Fatalf("unexpected window start=%s win=%s", start, win)
	}
	// After reset day in same month
	now2 := time.Date(2025, 3, 20, 6, 0, 0, 0, time.UTC)
	start2, _, _ := BillingCycleWindow(15, now2)
	if start2.Format("2006-01-02") != "2025-03-15" {
		t.Fatalf("expected 2025-03-15, got %s", start2)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1735000000,"321.5"]}]}}`))
	}))
	defer srv.Close()

	cli := &Client{Config: Config{URL: srv.URL}, HTTPClient: srv.Client()}
	v, err := cli.QueryScalar(context.Background(), "sum(increase(ha_sensor_energy_kwh[30d]))")
	if err != nil || math.Abs(v-321.5) > 1e-6 {
		t.Fatalf("query scalar mismatch: %f err=%v", v, err)
	}
}

func TestFallbackKWh30dAndQueryScalarOptional(t *testing.T) {
	if got := FallbackKWh30d(150); math.Abs(got-108.0) > 1e-6 {
		t.Fatalf("150W want 108.0 kWh, got %f", got)
	}
	if got := FallbackKWh30d(0); got != 0 {
		t.Fatalf("0W want 0, got %f", got)
	}
	if got := FallbackKWh30d(-25); got != 0 {
		t.Fatalf("-25W want 0, got %f", got)
	}
	if got := FallbackKWh30d(math.NaN()); got != 0 {
		t.Fatalf("NaN want 0, got %f", got)
	}

	mode := "valid"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "valid":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"144.2"]}]}}`))
		case "empty":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		case "nan":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"NaN"]}]}}`))
		case "http_err":
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	cli := &Client{Config: Config{URL: srv.URL}, HTTPClient: srv.Client()}
	ctx := context.Background()

	v, found, err := cli.QueryScalarOptional(ctx, "expr")
	if err != nil || !found || math.Abs(v-144.2) > 1e-6 {
		t.Fatalf("valid case got v=%f found=%v err=%v", v, found, err)
	}
	mode = "empty"
	v, found, err = cli.QueryScalarOptional(ctx, "expr")
	if err != nil || found || v != 0 {
		t.Fatalf("empty case got v=%f found=%v err=%v", v, found, err)
	}
	mode = "nan"
	v, found, err = cli.QueryScalarOptional(ctx, "expr")
	if err != nil || found || v != 0 {
		t.Fatalf("nan case got v=%f found=%v err=%v", v, found, err)
	}
	mode = "http_err"
	if _, _, err := cli.QueryScalarOptional(ctx, "expr"); err == nil {
		t.Fatal("expected HTTP error")
	}
}
