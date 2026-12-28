package registrar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSpaceshipDynadotAndRDAP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/domains":
			_, _ = w.Write([]byte(`{"items":[{"name":"demo.dev","expirationDate":"2027-06-01T00:00:00Z","autoRenew":true,"lifecycleStatus":"registered"}]}`))
		case "/api3.json":
			_, _ = w.Write([]byte(`{"ListDomainInfoResponse":{"ResponseCode":"0","MainDomains":[{"Name":"myhome.org","Expiration":1800000000000,"RenewOption":"auto-renew"}]}}`))
		case "/dns.json":
			_, _ = w.Write([]byte(`{"services":[[["example"],["` + "http://" + r.Host + `"]]]}`))
		case "/domain/test.example":
			_, _ = w.Write([]byte(`{
				"ldhName":"test.example",
				"status":["client transfer prohibited"],
				"events":[{"eventAction":"expiration","eventDate":"2028-03-15T12:00:00Z"}],
				"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["fn",{},"text","Acme Registrar"]]]}]
			}`))
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	sp := &Spaceship{Client: srv.Client(), BaseURL: srv.URL}
	r1, err := sp.Collect(ctx, nil, map[string]string{"api_key": "k", "api_secret": "s"})
	if err != nil || len(r1.Domains) != 1 || r1.Domains[0].Domain != "demo.dev" {
		t.Fatalf("spaceship mismatch: %#v err=%v", r1, err)
	}

	dy := &Dynadot{Client: srv.Client(), BaseURL: srv.URL}
	r2, err := dy.Collect(ctx, nil, map[string]string{"api_key": "k"})
	if err != nil || len(r2.Domains) != 1 || !r2.Domains[0].AutoRenew {
		t.Fatalf("dynadot mismatch: %#v err=%v", r2, err)
	}

	rd := &RDAP{Client: srv.Client(), BootstrapURL: srv.URL + "/dns.json", tldServers: map[string]string{}}
	r3, err := rd.Collect(ctx, map[string]any{"domains": "test.example"}, nil)
	if err != nil || len(r3.Domains) != 1 {
		t.Fatalf("rdap collect error: %v", err)
	}
	dom := r3.Domains[0]
	if dom.Registrar != "Acme Registrar" || dom.ExpiresAt != "2028-03-15T12:00:00Z" {
		t.Fatalf("unexpected rdap domain: %#v", dom)
	}

	// Reject path-traversal domain input
	if _, err := rd.Lookup(ctx, "example.com/../../admin"); err == nil {
		t.Fatal("expected invalid domain rejected")
	}
}

func TestDynadotEscapingAndRedaction(t *testing.T) {
	rawKey := "dy+secret&key=123"
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.URL.Query().Get("key")
		http.Error(w, "bad key "+rawKey, http.StatusForbidden)
	}))
	defer srv.Close()

	dy := &Dynadot{Client: srv.Client(), BaseURL: srv.URL}
	_, err := dy.Collect(context.Background(), nil, map[string]string{"api_key": rawKey})
	if gotKey != rawKey {
		t.Fatalf("expected properly escaped query key %q, got %q", rawKey, gotKey)
	}
	if err == nil || len(err.Error()) == 0 {
		t.Fatal("expected error")
	}
	if got := err.Error(); got == "" || (contains(got, rawKey) || contains(got, "dy%2Bsecret")) {
		t.Fatalf("dynadot error leaked api_key: %s", got)
	}
}

func TestSavCollectAndErrorRedaction(t *testing.T) {
	secretKey := "sav_secret_key_999"
	mode := "ok"
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("APIKEY")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/domains_api_v1/get_active_domains_in_account":
			switch mode {
			case "ok", "pricing_fail":
				_, _ = w.Write([]byte(`{"auth_success":true,"request_success":true,"response":{"domain_count":2,"domains":[
					{"domain_id":"123","domain_name":"Example.COM","sld":"example","tld":"com","backend":"verisign","internal_status":"in_account","whois_privacy_enabled":"1","auto_renew_enabled":"1","date_registered":"1767225600","date_expiration":"1798761600"},
					{"domain_id":"456","domain_name":"no-price.net","sld":"no-price","tld":"net","internal_status":"in_account","auto_renew_enabled":"0","date_expiration":"1815004800"}
				]}}`))
			case "empty":
				_, _ = w.Write([]byte(`{"auth_success":true,"request_success":true,"response":{"domain_count":0,"domains":[]}}`))
			case "biz_err":
				_, _ = w.Write([]byte(`{"auth_success":true,"request_success":false,"error_message":"Unable to retrieve active domains","response":""}`))
			case "err401":
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"auth_success":false,"request_success":false,"error_message":"Invalid API key or request IP is not allow-listed (` + secretKey + `)"}`))
			case "err429":
				w.Header().Set("Retry-After", "12")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"auth_success":true,"request_success":false,"error_message":"Rate limit exceeded. Retry after some time."}`))
			}
		case "/domains_api_v1/get_domain_pricing":
			if mode == "pricing_fail" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"auth_success":true,"request_success":false,"error_message":"Unable to retrieve domain pricing"}`))
				return
			}
			_, _ = w.Write([]byte(`{"auth_success":true,"request_success":true,"response":{
				"com":{"registration_retail_amount_usd":"10.00","backorder_retail_amount_usd":null,"renewal_retail_amount_usd":"12.00","transfer_retail_amount_usd":"10.00","privacy_allowed":true}
			}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sav := &Sav{Client: srv.Client(), BaseURL: srv.URL}
	ctx := context.Background()

	// 1. Official success payload + pricing merge
	res, err := sav.Collect(ctx, nil, map[string]string{"api_key": secretKey})
	if err != nil {
		t.Fatalf("sav collect failed: %v", err)
	}
	if gotHeader != secretKey {
		t.Fatalf("expected APIKEY header %q, got %q", secretKey, gotHeader)
	}
	if len(res.Domains) != 2 || len(res.Warnings) != 0 {
		t.Fatalf("expected 2 domains and 0 warnings, got %#v warnings=%v", res.Domains, res.Warnings)
	}
	d0, d1 := res.Domains[0], res.Domains[1]
	if d0.Domain != "example.com" || d0.Registrar != "sav" || !d0.AutoRenew || d0.ExpiresAt != "2027-01-01T00:00:00Z" || d0.RenewalPrice != 12.00 || d0.RenewalCurrency != "USD" {
		t.Fatalf("unexpected domain[0]: %#v", d0)
	}
	if len(d0.Status) != 1 || d0.Status[0] != "in_account" {
		t.Fatalf("unexpected domain[0] status: %#v", d0.Status)
	}
	if d1.Domain != "no-price.net" || d1.AutoRenew || d1.RenewalPrice != 0 || d1.RenewalCurrency != "" {
		t.Fatalf("unexpected domain[1]: %#v", d1)
	}

	// 2. Empty account
	mode = "empty"
	resEmpty, err := sav.Collect(ctx, nil, map[string]string{"api_key": secretKey})
	if err != nil || len(resEmpty.Domains) != 0 {
		t.Fatalf("unexpected empty collect: %#v err=%v", resEmpty, err)
	}

	// 3. Pricing failure degrades gracefully with warning
	mode = "pricing_fail"
	resDegraded, err := sav.Collect(ctx, nil, map[string]string{"api_key": secretKey})
	if err != nil || len(resDegraded.Domains) != 2 || len(resDegraded.Warnings) != 1 {
		t.Fatalf("expected graceful pricing fallback, got domains=%d warnings=%v err=%v", len(resDegraded.Domains), resDegraded.Warnings, err)
	}

	// 4. HTTP 200 with request_success=false
	mode = "biz_err"
	_, err = sav.Collect(ctx, nil, map[string]string{"api_key": secretKey})
	if err == nil || !contains(err.Error(), "Unable to retrieve active domains") {
		t.Fatalf("expected business error on HTTP 200 request_success=false, got: %v", err)
	}

	// 5. HTTP 401 redacts API key
	mode = "err401"
	_, err = sav.Collect(ctx, nil, map[string]string{"api_key": secretKey})
	if err == nil || !contains(err.Error(), "allow-listed") || contains(err.Error(), secretKey) || !contains(err.Error(), "***") {
		t.Fatalf("expected redacted 401 error, got: %v", err)
	}

	// 6. HTTP 429 includes Retry-After
	mode = "err429"
	_, err = sav.Collect(ctx, nil, map[string]string{"api_key": secretKey})
	if err == nil || !contains(err.Error(), "429") || !contains(err.Error(), "12s") {
		t.Fatalf("expected 429 error with Retry-After, got: %v", err)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) > 0 && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
