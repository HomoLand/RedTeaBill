package aws

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSignV4DeterministicAndCloudWatchAndCE(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	req, _ := http.NewRequest(http.MethodPost, "https://monitoring.us-east-1.amazonaws.com/", nil)
	sig1 := SignV4(req, []byte("a=1"), "AKIDEXAMPLE", "SECRETEXAMPLE", "", "us-east-1", "monitoring", now)
	sig2 := SignV4(req, []byte("a=1"), "AKIDEXAMPLE", "SECRETEXAMPLE", "", "us-east-1", "monitoring", now)
	if sig1 == "" || sig1 != sig2 {
		t.Fatalf("expected deterministic SigV4, got %q vs %q", sig1, sig2)
	}
	if !strings.HasPrefix(req.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261225/us-east-1/monitoring/aws4_request") {
		t.Fatalf("unexpected Authorization header: %s", req.Header.Get("Authorization"))
	}

	cwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Errorf("missing SigV4 header")
		}
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<GetMetricStatisticsResponse>
			<GetMetricStatisticsResult>
				<Datapoints>
					<member><Timestamp>2026-12-25T06:00:00Z</Timestamp><Maximum>42.50</Maximum></member>
					<member><Timestamp>2026-12-25T10:00:00Z</Timestamp><Maximum>48.75</Maximum></member>
				</Datapoints>
			</GetMetricStatisticsResult>
		</GetMetricStatisticsResponse>`))
	}))
	defer cwSrv.Close()

	ceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"ResultsByTime": [{
				"Groups": [
					{"Keys": ["Amazon EC2", "Usage"], "Metrics": {"UnblendedCost": {"Amount": "30.25", "Unit": "USD"}}},
					{"Keys": ["Amazon S3", "Usage"], "Metrics": {"UnblendedCost": {"Amount": "12.50", "Unit": "USD"}}},
					{"Keys": ["Amazon EC2", "Credit"], "Metrics": {"UnblendedCost": {"Amount": "-20.00", "Unit": "USD"}}}
				]
			}]
		}`))
	}))
	defer ceSrv.Close()

	r53Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Amz-Target") != "Route53Domains_v20140515.ListDomains" {
			t.Errorf("unexpected target: %s", r.Header.Get("X-Amz-Target"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Domains":[{"DomainName":"aws-demo.io","AutoRenew":true,"Expiry":1820000000}]}`))
	}))
	defer r53Srv.Close()

	c := &Collector{Client: cwSrv.Client(), CWEndpoint: cwSrv.URL, CEEndpoint: ceSrv.URL, R53DomainsEndpoint: r53Srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{"region": "us-east-1", "sync_domains": true}, map[string]string{
		"access_key_id": "AKIDEXAMPLE", "secret_access_key": "SECRETEXAMPLE",
	})
	if err != nil {
		t.Fatalf("cloudwatch collect: %v", err)
	}
	if math.Abs(res.Cloud.MTDSpend-48.75) > 1e-6 {
		t.Fatalf("expected 48.75, got %f", res.Cloud.MTDSpend)
	}
	if len(res.Domains) != 1 || res.Domains[0].Domain != "aws-demo.io" {
		t.Fatalf("unexpected r53 domains: %#v", res.Domains)
	}

	resCE, err := c.Collect(context.Background(), map[string]any{
		"region":               "us-east-1",
		"enable_cost_explorer": true,
		"promo_credit_total":   100,
		"sync_domains":         false,
	}, map[string]string{
		"access_key_id": "AKIDEXAMPLE", "secret_access_key": "SECRETEXAMPLE",
	})
	if err != nil {
		t.Fatalf("cost explorer collect: %v", err)
	}
	if math.Abs(resCE.Cloud.MTDSpend-22.75) > 1e-6 || math.Abs(resCE.Cloud.CreditsApplied-20.0) > 1e-6 || math.Abs(resCE.Cloud.CreditBalance-80.0) > 1e-6 || len(resCE.Cloud.Services) != 2 {
		t.Fatalf("unexpected CE result: %#v", resCE.Cloud)
	}

	// Invalid region rejected (SSRF protection)
	if _, err := c.Collect(context.Background(), map[string]any{"region": "evil.com#"}, map[string]string{
		"access_key_id": "AKIDEXAMPLE", "secret_access_key": "SECRETEXAMPLE",
	}); err == nil {
		t.Fatal("expected invalid aws region rejected")
	}

	// CloudWatch rollover: newer lower datapoint wins over older higher datapoint
	rollSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<GetMetricStatisticsResponse>
			<GetMetricStatisticsResult>
				<Datapoints>
					<member><Timestamp>2026-12-31T23:00:00Z</Timestamp><Maximum>120.00</Maximum></member>
					<member><Timestamp>2027-01-01T01:00:00Z</Timestamp><Maximum>1.25</Maximum></member>
				</Datapoints>
			</GetMetricStatisticsResult>
		</GetMetricStatisticsResponse>`))
	}))
	defer rollSrv.Close()
	cRoll := &Collector{Client: rollSrv.Client(), CWEndpoint: rollSrv.URL}
	rRoll, err := cRoll.Collect(context.Background(), map[string]any{"region": "us-east-1", "sync_domains": false}, map[string]string{
		"access_key_id": "AKIDEXAMPLE", "secret_access_key": "SECRETEXAMPLE",
	})
	if err != nil || math.Abs(rRoll.Cloud.MTDSpend-1.25) > 1e-6 {
		t.Fatalf("expected latest rollover datapoint 1.25, got %#v err=%v", rRoll, err)
	}
}

func TestAWSChinaSiteSupport(t *testing.T) {
	var cwBody string
	var ceAuth string
	r53Called := false

	cwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		cwBody = string(buf)
		if !strings.Contains(r.Header.Get("Authorization"), "/cn-northwest-1/monitoring/aws4_request") {
			t.Errorf("expected cn-northwest-1 CloudWatch signing scope, got %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<GetMetricStatisticsResponse>
			<GetMetricStatisticsResult>
				<Datapoints>
					<member><Timestamp>2026-12-25T10:00:00Z</Timestamp><Maximum>188.50</Maximum></member>
				</Datapoints>
			</GetMetricStatisticsResult>
		</GetMetricStatisticsResponse>`))
	}))
	defer cwSrv.Close()

	ceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ceAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"ResultsByTime": [{
				"Groups": [
					{"Keys": ["Amazon EC2", "Usage"], "Metrics": {"UnblendedCost": {"Amount": "99.00", "Unit": ""}}}
				]
			}]
		}`))
	}))
	defer ceSrv.Close()

	r53Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r53Called = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer r53Srv.Close()

	c := &Collector{Client: cwSrv.Client(), CWEndpoint: cwSrv.URL, CEEndpoint: ceSrv.URL, R53DomainsEndpoint: r53Srv.URL}

	// Default global region "us-east-1" should switch to "cn-northwest-1" for site=cn
	res, err := c.Collect(context.Background(), map[string]any{
		"site":         "cn",
		"region":       "us-east-1",
		"sync_domains": true,
	}, map[string]string{
		"access_key_id": "AKIDCN", "secret_access_key": "SECRETCN",
	})
	if err != nil {
		t.Fatalf("aws-cn cloudwatch collect: %v", err)
	}
	if res.Cloud.Currency != "CNY" || res.Cloud.Extra["site"] != "cn" {
		t.Fatalf("expected CNY & site=cn, got %#v", res.Cloud)
	}
	if !strings.Contains(cwBody, "Dimensions.member.1.Value=CNY") {
		t.Fatalf("expected CNY dimension in CloudWatch query, got %s", cwBody)
	}
	if math.Abs(res.Cloud.MTDSpend-188.50) > 1e-6 {
		t.Fatalf("expected 188.50 CNY, got %f", res.Cloud.MTDSpend)
	}
	if r53Called {
		t.Fatal("expected Route 53 domains to be skipped in aws-cn")
	}

	resCE, err := c.Collect(context.Background(), map[string]any{
		"site":                 "cn",
		"enable_cost_explorer": true,
		"sync_domains":         true,
	}, map[string]string{
		"access_key_id": "AKIDCN", "secret_access_key": "SECRETCN",
	})
	if err != nil {
		t.Fatalf("aws-cn cost explorer collect: %v", err)
	}
	if !strings.Contains(ceAuth, "/cn-northwest-1/ce/aws4_request") {
		t.Fatalf("expected cn-northwest-1 CE signing scope, got %s", ceAuth)
	}
	if len(resCE.Cloud.Services) != 1 || resCE.Cloud.Services[0].Currency != "CNY" {
		t.Fatalf("expected fallback CNY service currency, got %#v", resCE.Cloud.Services)
	}
	if r53Called {
		t.Fatal("expected Route 53 domains to be skipped in aws-cn CE mode")
	}
}
