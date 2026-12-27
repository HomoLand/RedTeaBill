package vpspanel

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVirtFusionCollect(t *testing.T) {
	statusCode := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer vf-secret-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if statusCode != http.StatusOK {
			http.Error(w, "bad token vf-secret-tok", statusCode)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/servers/user/7":
			_, _ = w.Write([]byte(`{"data":[
				{"id":101,"name":"spokane-1","hostname":"us-spokane-01"},
				{"id":102,"name":"unmetered-1","hostname":"eu-unm-01"}
			]}`))
		case "/api/v1/servers/101/traffic":
			_, _ = w.Write([]byte(`{"data":{"traffic":{"used":1420000000000,"limit":4000000000000,"periodStart":"2026-12-01T00:00:00Z","periodEnd":"2026-12-31T23:59:59Z"},"trafficBytesPerGb":1000000000}}`))
		case "/api/v1/servers/102/traffic":
			_, _ = w.Write([]byte(`{"data":{"used":500000000000,"unlimited":true}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	vf := &VirtFusion{Client: srv.Client()}
	res, err := vf.Collect(context.Background(), map[string]any{
		"panel_url":      srv.URL + "/api/v1/",
		"user_id":        "7",
		"vendor_label":   "Crunchbits",
		"sync_instances": true,
	}, map[string]string{"api_token": "vf-secret-tok"})
	if err != nil {
		t.Fatalf("virtfusion collect: %v", err)
	}
	if res.Category != "vps_panel" || len(res.Traffic) != 2 {
		t.Fatalf("unexpected traffic result: %#v", res)
	}
	if math.Abs(res.Traffic[0].UsedGB-1420) > 1e-6 || math.Abs(res.Traffic[0].QuotaGB-4000) > 1e-6 || res.Traffic[0].PeriodStart != "2026-12-01" {
		t.Fatalf("unexpected server 101 traffic: %#v", res.Traffic[0])
	}
	if math.Abs(res.Traffic[1].UsedGB-500) > 1e-6 || res.Traffic[1].QuotaGB != 0 {
		t.Fatalf("expected server 102 unlimited quota=0, got %#v", res.Traffic[1])
	}
	if len(res.Subscriptions) != 2 || res.Subscriptions[0].ExternalKey != "vf:101" || res.Subscriptions[0].Vendor != "Crunchbits" || res.Subscriptions[0].LinkedEntity != "us-spokane-01" || res.Subscriptions[0].TrafficResetDay != 1 || math.Abs(res.Subscriptions[0].TrafficQuotaGB-4000) > 1e-6 {
		t.Fatalf("unexpected synced subscriptions: %#v", res.Subscriptions)
	}

	// 401 redacts token
	statusCode = http.StatusUnauthorized
	_, err = vf.Collect(context.Background(), map[string]any{"panel_url": srv.URL, "user_id": "7"}, map[string]string{"api_token": "vf-secret-tok"})
	if err == nil || strings.Contains(err.Error(), "vf-secret-tok") {
		t.Fatalf("expected redacted 401 error, got %v", err)
	}
}

func TestVirtFusionEndUserCollect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer eu-tok-99" {
			t.Errorf("unexpected auth header: %q", r.Header.Get("Authorization"))
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/server":
			// Include network.primary.limit in list row to verify ?state=true is STILL called
			_, _ = w.Write([]byte(`{"data":[{"id":201,"name":"gc-tyo","hostname":null,"network":{"primary":{"limit":"3000 GB"}}}],"links":{"next":null}}`))
		case "/api/server/201":
			if r.URL.Query().Get("state") != "true" {
				t.Errorf("expected ?state=true on /api/server/201, got %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"data":{"id":201,"name":"gc-tyo","hostname":null,"network":{"primary":{"limit":"3000 GB"}},"currentMonthlyPeriod":{"start":"2026-12-10T00:00:00Z","end":"2027-01-09T23:59:59Z"},"state":{"network":{"primary":{"traffic":{"rx":45591018544,"tx":21014595620,"total":66605614164}}}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	vf := &VirtFusion{Client: srv.Client()}
	res, err := vf.Collect(context.Background(), map[string]any{
		"panel_url":      srv.URL + "/api/",
		"sync_instances": true,
	}, map[string]string{"api_token": "Bearer eu-tok-99"})
	if err != nil {
		t.Fatalf("enduser collect: %v", err)
	}
	if len(res.Traffic) != 1 {
		t.Fatalf("expected 1 traffic item, got %#v", res.Traffic)
	}
	tr := res.Traffic[0]
	if math.Abs(tr.UsedGB-66.61) > 1e-6 || math.Abs(tr.QuotaGB-3000) > 1e-6 || tr.TrafficMode != "both" || tr.PeriodStart != "2026-12-10" || tr.PeriodEnd != "2027-01-09" || tr.Hostname != "" {
		t.Fatalf("unexpected enduser traffic: %#v", tr)
	}
	if len(res.Subscriptions) != 1 || res.Subscriptions[0].ExternalKey != "vf:201" || res.Subscriptions[0].Vendor != "" || res.Subscriptions[0].LinkedEntity != "201" || res.Subscriptions[0].TrafficResetDay != 10 || math.Abs(res.Subscriptions[0].TrafficQuotaGB-3000) > 1e-6 {
		t.Fatalf("unexpected enduser sub: %#v", res.Subscriptions)
	}

	// Explicit traffic_mode overrides: max (45.59 GB) and tx (21.01 GB)
	resMax, err := vf.Collect(context.Background(), map[string]any{"panel_url": srv.URL + "/api/", "traffic_mode": "max"}, map[string]string{"api_token": "eu-tok-99"})
	if err != nil || math.Abs(resMax.Traffic[0].UsedGB-45.59) > 1e-6 || resMax.Traffic[0].TrafficMode != "max" {
		t.Fatalf("expected vf max 45.59/max, got %#v err=%v", resMax, err)
	}
	resTX, err := vf.Collect(context.Background(), map[string]any{"panel_url": srv.URL + "/api/", "traffic_mode": "tx"}, map[string]string{"api_token": "eu-tok-99"})
	if err != nil || math.Abs(resTX.Traffic[0].UsedGB-21.01) > 1e-6 || resTX.Traffic[0].TrafficMode != "tx" {
		t.Fatalf("expected vf tx 21.01/tx, got %#v err=%v", resTX, err)
	}

	// parseVFSizeGB checks: "1.5 TB", "Unlimited", "500 MB", "3,000 GB"
	if gb, unl, ok := parseVFSizeGB("1.5 TB", 1e9); !ok || unl || math.Abs(gb-1500) > 1e-6 {
		t.Fatalf("1.5 TB parse failed: gb=%f unl=%v ok=%v", gb, unl, ok)
	}
	if gb, unl, ok := parseVFSizeGB("Unlimited", 1e9); !ok || !unl || gb != 0 {
		t.Fatalf("Unlimited parse failed: gb=%f unl=%v ok=%v", gb, unl, ok)
	}
	if gb, unl, ok := parseVFSizeGB("500 MB", 1e9); !ok || unl || math.Abs(gb-0.5) > 1e-6 {
		t.Fatalf("500 MB parse failed: gb=%f unl=%v ok=%v", gb, unl, ok)
	}
	if gb, unl, ok := parseVFSizeGB("3,000 GB", 1e9); !ok || unl || math.Abs(gb-3000) > 1e-6 {
		t.Fatalf("3,000 GB parse failed: gb=%f unl=%v ok=%v", gb, unl, ok)
	}

	// Laravel array-shaped pagination links + next_page_url
	_, nextArr, err := parseVFServers([]byte(`{"data":[{"id":1,"name":"a"}],"links":[{"label":"&laquo; Previous","url":null},{"label":"Next &raquo;","url":"https://panel.example.com/api/server?page=2"}]}`))
	if err != nil || nextArr != "https://panel.example.com/api/server?page=2" {
		t.Fatalf("laravel array links parse failed: next=%q err=%v", nextArr, err)
	}
	_, nextNull, err := parseVFServers([]byte(`{"data":{"data":[{"id":2,"name":"b"}],"next_page_url":"https://panel.example.com/api/server?page=3","links":[{"label":"Next &raquo;","url":null}]}}`))
	if err != nil || nextNull != "https://panel.example.com/api/server?page=3" {
		t.Fatalf("nested next_page_url parse failed: next=%q err=%v", nextNull, err)
	}
}

func TestVirtualizorCollect(t *testing.T) {
	mode := "normal"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		act := r.URL.Query().Get("act")
		switch mode {
		case "empty":
			_, _ = w.Write([]byte(`{"vs":[]}`))
		case "error":
			http.Error(w, "invalid apikey=VZKEY123 apipass=VZPASS456", http.StatusForbidden)
		default:
			if act == "listvs" {
				_, _ = w.Write([]byte(`{"vs":{"50":{"vpsid":"50","hostname":"hk-vz-01","used_bandwidth":"10","bandwidth":"500"}}}`))
				return
			}
			if act == "bandwidth" && r.URL.Query().Get("svs") == "50" {
				_, _ = w.Write([]byte(`{"bandwidth":{"used_gb":"110","limit_gb":1000,"in":{"used_gb":30},"out":{"used_gb":80}}}`))
				return
			}
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	vz := &Virtualizor{Client: srv.Client()}
	res, err := vz.Collect(context.Background(), map[string]any{
		"panel_url":      srv.URL + "/index.php",
		"vendor_label":   "VZHost",
		"sync_instances": true,
	}, map[string]string{"api_key": "VZKEY123", "api_pass": "VZPASS456"})
	if err != nil {
		t.Fatalf("virtualizor collect: %v", err)
	}
	if len(res.Traffic) != 1 || math.Abs(res.Traffic[0].UsedGB-110) > 1e-6 || math.Abs(res.Traffic[0].QuotaGB-1000) > 1e-6 || res.Traffic[0].TrafficMode != "both" {
		t.Fatalf("unexpected vz traffic: %#v", res.Traffic)
	}
	resVZMax, err := vz.Collect(context.Background(), map[string]any{
		"panel_url":    srv.URL + "/index.php",
		"traffic_mode": "max",
	}, map[string]string{"api_key": "VZKEY123", "api_pass": "VZPASS456"})
	if err != nil || math.Abs(resVZMax.Traffic[0].UsedGB-80) > 1e-6 || resVZMax.Traffic[0].TrafficMode != "max" {
		t.Fatalf("expected vz max 80/max, got %#v err=%v", resVZMax, err)
	}
	if len(res.Subscriptions) != 1 || res.Subscriptions[0].ExternalKey != "vz:50" || res.Subscriptions[0].Vendor != "VZHost" || res.Subscriptions[0].LinkedEntity != "hk-vz-01" {
		t.Fatalf("unexpected vz subs: %#v", res.Subscriptions)
	}

	// Empty array vs:[]
	mode = "empty"
	resEmpty, err := vz.Collect(context.Background(), map[string]any{"panel_url": srv.URL}, map[string]string{"api_key": "VZKEY123", "api_pass": "VZPASS456"})
	if err != nil || len(resEmpty.Traffic) != 0 {
		t.Fatalf("expected 0 servers for vs:[], got %#v err=%v", resEmpty, err)
	}

	// Error redacts credentials
	mode = "error"
	_, err = vz.Collect(context.Background(), map[string]any{"panel_url": srv.URL}, map[string]string{"api_key": "VZKEY123", "api_pass": "VZPASS456"})
	if err == nil || strings.Contains(err.Error(), "VZKEY123") || strings.Contains(err.Error(), "VZPASS456") {
		t.Fatalf("expected redacted error without credentials, got %v", err)
	}
}

func TestVirtualizorFallbackTrafficModeAndResetDay(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		act := r.URL.Query().Get("act")
		if act == "listvs" {
			_, _ = w.Write([]byte(`{"vs":{"77":{"vpsid":"77","hostname":"tw-vz-01","used_bandwidth":"47.7","bandwidth":"1000","band_reset":"10"}}}`))
			return
		}
		// Return error on act=bandwidth to force listvs fallback
		http.Error(w, "endpoint disabled", http.StatusNotFound)
	}))
	defer srv.Close()

	vz := &Virtualizor{Client: srv.Client()}
	res, err := vz.Collect(context.Background(), map[string]any{
		"panel_url":      srv.URL + "/index.php",
		"vendor_label":   "Nimbus",
		"traffic_mode":   "both",
		"sync_instances": true,
	}, map[string]string{"api_key": "K", "api_pass": "P"})
	if err != nil {
		t.Fatalf("vz fallback collect: %v", err)
	}
	if len(res.Traffic) != 1 {
		t.Fatalf("expected 1 traffic item, got %#v", res.Traffic)
	}
	tr := res.Traffic[0]
	if tr.TrafficMode != "both" || math.Abs(tr.UsedGB-47.7) > 1e-6 || math.Abs(tr.QuotaGB-1000) > 1e-6 {
		t.Fatalf("expected preserved traffic_mode=both on fallback, got %#v", tr)
	}
	if tr.PeriodStart == "" || tr.PeriodEnd == "" {
		t.Fatalf("expected cycle PeriodStart/PeriodEnd derived from band_reset=10, got %#v", tr)
	}
	if len(res.Subscriptions) != 1 || res.Subscriptions[0].TrafficResetDay != 10 {
		t.Fatalf("expected TrafficResetDay=10 on synced sub, got %#v", res.Subscriptions)
	}
}
