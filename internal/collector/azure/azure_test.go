package azure

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAzureCollect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "oauth2") {
			_, _ = w.Write([]byte(`{"access_token":"az-token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"properties":{
			"columns":[{"name":"Cost"},{"name":"ServiceName"},{"name":"Currency"}],
			"rows":[[18.5,"Virtual Machines","USD"],[4.25,"Storage","USD"]]
		}}`))
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), LoginBaseURL: srv.URL, ARMBaseURL: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{
		"tenant_id": "t1", "subscription_id": "sub1", "client_id": "cid",
	}, map[string]string{"client_secret": "sec"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if math.Abs(res.Cloud.MTDSpend-22.75) > 1e-6 || len(res.Cloud.Services) != 2 {
		t.Fatalf("unexpected azure result: %#v", res.Cloud)
	}
}

func TestAzureChina21VianetCollect(t *testing.T) {
	var gotScope string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "oauth2") {
			_ = r.ParseForm()
			gotScope = r.FormValue("scope")
			_, _ = w.Write([]byte(`{"access_token":"az-cn-token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"properties":{
			"columns":[{"name":"Cost"},{"name":"ServiceName"},{"name":"Currency"}],
			"rows":[[120.5,"Virtual Machines",""]]
		}}`))
	}))
	defer srv.Close()

	c := &Collector{Client: srv.Client(), LoginBaseURL: srv.URL, ARMBaseURL: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{
		"tenant_id": "t1", "subscription_id": "sub1", "client_id": "cid", "site": "cn",
	}, map[string]string{"client_secret": "sec"})
	if err != nil {
		t.Fatalf("collect cn: %v", err)
	}
	if gotScope != "https://management.chinacloudapi.cn/.default" {
		t.Fatalf("expected chinacloudapi scope, got %q", gotScope)
	}
	if res.Cloud.Currency != "CNY" || res.Cloud.Extra["site"] != "cn" {
		t.Fatalf("expected CNY & site=cn, got %#v", res.Cloud)
	}
	if math.Abs(res.Cloud.MTDSpend-120.5) > 1e-6 || len(res.Cloud.Services) != 1 || res.Cloud.Services[0].Currency != "CNY" {
		t.Fatalf("unexpected azure-cn result: %#v", res.Cloud)
	}
}
