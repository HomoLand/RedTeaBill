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
