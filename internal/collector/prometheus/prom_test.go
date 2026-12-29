package prometheus

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestPredictAnnualTierJump(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	tariff := ElectricityTariff{
		Mode:      "tiered",
		TierCycle: "annual",
		Currency:  "CNY",
		Tiers: []TariffTier{
			{UpToKWh: 0, Rate: 0.90},
			{UpToKWh: 5000, Rate: 0.65},
			{UpToKWh: 2000, Rate: 0.60},
		},
	}

	// Non-annual returns nil
	monthly := tariff
	monthly.TierCycle = "monthly"
	if got := PredictAnnualTierJump(300, 1800, monthly, now); got != nil {
		t.Fatalf("expected nil for monthly tariff, got %+v", got)
	}

	// Zero usage returns nil
	if got := PredictAnnualTierJump(0, 1800, tariff, now); got != nil {
		t.Fatalf("expected nil for zero kwh30d, got %+v", got)
	}

	// Prior 4400 + 300 = 4700 (Tier 2 @ 0.65), remaining 300 to Tier 3 (5000 @ 0.90), daily 10 -> 30 days -> 2026-10-01
	f := PredictAnnualTierJump(300, 4400, tariff, now)
	if f == nil {
		t.Fatal("expected forecast, got nil")
	}
	if f.CurrentTier != 2 || f.TotalTiers != 3 || f.AlreadyMaxTier {
		t.Fatalf("unexpected tier info: %+v", f)
	}
	if !f.WillJumpThisYear || f.DaysUntilJump != 30 || f.EstimatedJumpDate != "2026-10-01" {
		t.Fatalf("unexpected jump timing: %+v", f)
	}
	if math.Abs(f.RemainingKWh-300) > 1e-6 || math.Abs(f.DeltaPer100WMonthly-18.0) > 1e-6 {
		t.Fatalf("unexpected delta/remaining: %+v", f)
	}

	// Already past max tier
	fMax := PredictAnnualTierJump(300, 5000, tariff, now)
	if fMax == nil || !fMax.AlreadyMaxTier || fMax.CurrentTier != 3 {
		t.Fatalf("expected max tier forecast, got %+v", fMax)
	}

	// Jump lands in next year
	fNext := PredictAnnualTierJump(150, 1000, tariff, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if fNext == nil || fNext.WillJumpThisYear {
		t.Fatalf("expected WillJumpThisYear=false, got %+v", fNext)
	}

	// Non-finite UpToKWh / Rate are sanitized safely
	badTariff := ElectricityTariff{
		Mode:      "tiered",
		TierCycle: "annual",
		Currency:  "CNY",
		Tiers: []TariffTier{
			{UpToKWh: math.Inf(1), Rate: math.NaN()},
		},
	}
	fBad := PredictAnnualTierJump(100, 0, badTariff, now)
	if fBad == nil || !fBad.AlreadyMaxTier || math.IsNaN(fBad.CurrentRate) || fBad.CurrentRate != 0 {
		t.Fatalf("expected sanitized non-finite tier forecast, got %+v", fBad)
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
		case "scalar":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"scalar","result":[1735000000,"42.5"]}}`))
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
	mode = "scalar"
	v, found, err = cli.QueryScalarOptional(ctx, "scalar_expr")
	if err != nil || !found || math.Abs(v-42.5) > 1e-6 {
		t.Fatalf("scalar case got v=%f found=%v err=%v", v, found, err)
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

func TestQueryNodeResources(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "node_cpu_seconds_total"):
			// Exceeds 100 -> must clamp to 100
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"112.5"]}]}}`))
		case strings.Contains(q, "node_memory_MemAvailable_bytes"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"64.326"]}]}}`))
		case strings.Contains(q, "node_filesystem_avail_bytes"):
			// Empty result -> must remain nil
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		default:
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1735000000,"NaN"]}]}}`))
		}
	}))
	defer srv.Close()

	cli := &Client{Config: Config{URL: srv.URL}, HTTPClient: srv.Client()}
	res := cli.QueryNodeResources(context.Background(), "hk-node-1", "", "", "")
	if !res.HasAny() {
		t.Fatal("expected HasAny() to be true")
	}
	if res.CPUAvg7dPct == nil || *res.CPUAvg7dPct != 100 {
		t.Fatalf("expected CPU clamped to 100, got %v", res.CPUAvg7dPct)
	}
	if res.MemAvg7dPct == nil || math.Abs(*res.MemAvg7dPct-64.33) > 1e-6 {
		t.Fatalf("expected Mem rounded to 64.33, got %v", res.MemAvg7dPct)
	}
	if res.DiskUsedPct != nil {
		t.Fatalf("expected missing Disk to stay nil, got %v", *res.DiskUsedPct)
	}

	// Custom NaN expr stays nil -> status no_data
	nanRes := cli.QueryNodeResources(context.Background(), "hk-node-1", "custom_nan", "custom_nan", "custom_nan")
	if nanRes.HasAny() || nanRes.Status() != "no_data" {
		t.Fatalf("expected NaN metrics to stay nil with status=no_data, got %+v (%s)", nanRes, nanRes.Status())
	}
	if res.Status() != "partial" {
		t.Fatalf("expected partial status when 2/3 metrics collected, got %s", res.Status())
	}
	allOK := NodeResourceUsage{CPUAvg7dPct: nanRes.CPUAvg7dPct}
	zero := 0.0
	allOK.CPUAvg7dPct, allOK.MemAvg7dPct, allOK.DiskUsedPct = &zero, &zero, &zero
	if allOK.Status() != "ok" {
		t.Fatalf("expected ok status when all 3 metrics present (even 0%%), got %s", allOK.Status())
	}
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errSrv.Close()
	errCli := &Client{Config: Config{URL: errSrv.URL}, HTTPClient: errSrv.Client()}
	errRes := errCli.QueryNodeResources(context.Background(), "hk-node-1", "", "", "")
	if errRes.HasAny() || !errRes.HadError || errRes.Status() != "error" {
		t.Fatalf("expected status=error on HTTP 500, got %+v (%s)", errRes, errRes.Status())
	}
}

func TestListMetricNamesAndFilterRelevantMetrics(t *testing.T) {
	var sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/label/__name__/values" {
			http.NotFound(w, r)
			return
		}
		sawAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":["go_gc_duration_seconds","hass_entity_power_w","ha_sensor_energy_kwh","node_cpu_seconds_total","node_memory_MemAvailable_bytes","node_network_transmit_bytes_total","hass_entity_power_w"]}`))
	}))
	defer srv.Close()

	cli := &Client{
		Config:     Config{URL: srv.URL, AuthType: "bearer", BearerToken: "tok-123"},
		HTTPClient: srv.Client(),
	}
	names, err := cli.ListMetricNames(context.Background())
	if err != nil {
		t.Fatalf("ListMetricNames error: %v", err)
	}
	if sawAuth != "Bearer tok-123" {
		t.Fatalf("expected Bearer auth header, got %q", sawAuth)
	}
	if len(names) != 6 || names[0] != "go_gc_duration_seconds" {
		t.Fatalf("expected 6 sorted unique metric names, got %v", names)
	}

	powerFiltered := FilterRelevantMetrics(names, "power_30d", "use hass_entity_power_w", 5)
	if len(powerFiltered) == 0 || powerFiltered[0] != "hass_entity_power_w" {
		t.Fatalf("expected hass_entity_power_w ranked first, got %v", powerFiltered)
	}
	txFiltered := FilterRelevantMetrics(names, "vps_tx", "", 3)
	if len(txFiltered) == 0 || txFiltered[0] != "node_network_transmit_bytes_total" {
		t.Fatalf("expected node_network_transmit_bytes_total first for vps_tx, got %v", txFiltered)
	}
	cpuFiltered := FilterRelevantMetrics(names, "node_cpu", "", 3)
	if len(cpuFiltered) == 0 || cpuFiltered[0] != "node_cpu_seconds_total" {
		t.Fatalf("expected node_cpu_seconds_total first for node_cpu, got %v", cpuFiltered)
	}

	// Broad auto query ranks subsystem metrics above noisy node_arp_*
	broadNames := []string{
		"node_arp_entries",
		"node_arp_table_size",
		"node_filesystem_avail_bytes",
		"node_network_transmit_bytes_total",
	}
	broadFiltered := FilterRelevantMetrics(broadNames, "", "vps promql", 2)
	if len(broadFiltered) != 2 || broadFiltered[0] != "node_network_transmit_bytes_total" || broadFiltered[1] != "node_filesystem_avail_bytes" {
		t.Fatalf("expected subsystem metrics ranked above node_arp_*, got %v", broadFiltered)
	}

	// Reference expression prefix boosts matching exporter metrics
	expNames := []string{
		"node_cpu_seconds_total",
		"node_memory_MemAvailable_bytes",
		"telegraf_cpu_usage",
		"telegraf_mem_used_percent",
		"unrelated_metric_total",
	}
	refFiltered := FilterRelevantMetrics(expNames, "", `sum(increase(telegraf_net_bytes_sent{host="{{node}}"}[{{window}}]))`, 3)
	if len(refFiltered) < 2 || !strings.HasPrefix(refFiltered[0], "telegraf_") || !strings.HasPrefix(refFiltered[1], "telegraf_") {
		t.Fatalf("expected telegraf_* exporter metrics boosted by reference expr, got %v", refFiltered)
	}

	// Stopwords like "in" / "use" must not match unrelated metrics, and fallback deduplicates
	unmatched := FilterRelevantMetrics([]string{"alpha_metric", "alpha_metric", "beta_metric"}, "unknown_goal", "use in the of", 5)
	if len(unmatched) != 2 || unmatched[0] != "alpha_metric" || unmatched[1] != "beta_metric" {
		t.Fatalf("expected deduped fallback metrics, got %v", unmatched)
	}

	// Prometheus query error redacts BearerToken & truncates
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"error","error":"bad token SECRET_PROM_999"}`))
	}))
	defer errSrv.Close()
	errCli := &Client{Config: Config{URL: errSrv.URL, AuthType: "bearer", BearerToken: "SECRET_PROM_999"}, HTTPClient: errSrv.Client()}
	if _, _, err := errCli.QueryScalarOptional(context.Background(), "up"); err == nil || strings.Contains(err.Error(), "SECRET_PROM_999") {
		t.Fatalf("expected redacted query error, got %v", err)
	}
	if _, err := errCli.ListMetricNames(context.Background()); err == nil || strings.Contains(err.Error(), "SECRET_PROM_999") {
		t.Fatalf("expected redacted ListMetricNames error, got %v", err)
	}
}

func TestRenderPromQLNodeEscaping(t *testing.T) {
	// Normal hostnames and IPv4s unchanged
	if got := RenderNodeExpr(`up{instance=~"{{node}}.*"}`, "hk-node-1"); got != `up{instance=~"hk-node-1.*"}` {
		t.Fatalf("unexpected normal hostname expr: %s", got)
	}
	if got := RenderVPSTrafficExpr(`tx{instance=~"{{node}}.*"}[{{window}}]`, "10.0.1.5", "24h"); got != `tx{instance=~"10.0.1.5.*"}[24h]` {
		t.Fatalf("unexpected normal IP expr: %s", got)
	}

	// Hostile characters escaped / stripped so they cannot break out of PromQL string literal
	hostile := "hk\"}\r\n+ up{\\x"
	wantEscaped := `hk\"}+ up{\\x`
	if got := RenderNodeExpr(`cpu{instance=~"{{node}}.*"}`, hostile); got != `cpu{instance=~"`+wantEscaped+`.*"}` {
		t.Fatalf("unexpected escaped RenderNodeExpr: %q", got)
	}
	if got := RenderVPSTrafficExpr(`tx{instance=~"{{node}}.*"}[{{window}}]`, hostile, "12h"); got != `tx{instance=~"`+wantEscaped+`.*"}[12h]` {
		t.Fatalf("unexpected escaped RenderVPSTrafficExpr: %q", got)
	}
}

func TestQueryNodeResourcesWithConfigCapacity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "cap_empty"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		case strings.Contains(q, "cap_cores"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"4"]}]}}`))
		case strings.Contains(q, "cap_mem"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"15.63"]}]}}`))
		case strings.Contains(q, "cap_disk"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"2048.4"]}]}}`))
		case strings.Contains(q, "u_cpu"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"63.6"]}]}}`))
		case strings.Contains(q, "u_mem"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"62.77"]}]}}`))
		case strings.Contains(q, "u_disk"):
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"71.26"]}]}}`))
		default:
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		}
	}))
	defer srv.Close()

	cli := &Client{Config: Config{URL: srv.URL}, HTTPClient: srv.Client()}
	res := cli.QueryNodeResourcesWithConfig(context.Background(), "hoh.ap-east-1.edge", Config{
		NodeCPUExpr:       "u_cpu",
		NodeMemExpr:       "u_mem",
		NodeDiskExpr:      "u_disk",
		NodeCPUCoresExpr:  "cap_cores",
		NodeMemTotalExpr:  "cap_mem",
		NodeDiskTotalExpr: "cap_disk",
	})
	if res.Status() != "ok" {
		t.Fatalf("expected status ok, got %s", res.Status())
	}
	if res.CPUCores == nil || *res.CPUCores != 4 || res.MemTotalGB == nil || *res.MemTotalGB != 15.6 || res.DiskTotalGB == nil || *res.DiskTotalGB != 2048.4 {
		t.Fatalf("unexpected capacity specs: %#v", res)
	}

	// Missing/failed capacity queries must NOT degrade healthy utilization Status()
	resEmpty := cli.QueryNodeResourcesWithConfig(context.Background(), "hoh.ap-east-1.edge", Config{
		NodeCPUExpr:       "u_cpu",
		NodeMemExpr:       "u_mem",
		NodeDiskExpr:      "u_disk",
		NodeCPUCoresExpr:  "cap_empty",
		NodeMemTotalExpr:  "cap_empty",
		NodeDiskTotalExpr: "cap_empty",
	})
	if resEmpty.Status() != "ok" || resEmpty.CPUCores != nil || resEmpty.MemTotalGB != nil || resEmpty.DiskTotalGB != nil {
		t.Fatalf("expected ok status with nil specs, got %#v (%s)", resEmpty, resEmpty.Status())
	}
}
