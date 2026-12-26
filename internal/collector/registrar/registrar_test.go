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
