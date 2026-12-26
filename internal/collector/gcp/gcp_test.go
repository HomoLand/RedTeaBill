package gcp

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGCPJWTAndBigQuery(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("gen rsa key: %v", err)
	}
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(priv)
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))

	jwtStr, err := BuildRS256JWT("finops@proj.iam.gserviceaccount.com", pemStr, "https://www.googleapis.com/auth/bigquery.readonly", "https://oauth2.googleapis.com/token", time.Now().UTC())
	if err != nil {
		t.Fatalf("build jwt: %v", err)
	}
	parts := strings.Split(jwtStr, ".")
	if len(parts) != 3 {
		t.Fatalf("expected 3 JWT parts, got %d", len(parts))
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&priv.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("JWT RS256 verification failed: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"mock-gcp-tok"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer mock-gcp-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body struct {
			Query string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if strings.Contains(body.Query, "used_credits") {
			_, _ = w.Write([]byte(`{"rows":[{"f":[{"v":"115.00"}]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"rows":[
			{"f":[{"v":"Compute Engine"},{"v":"30.00"},{"v":"30.00"},{"v":"0.00"}]},
			{"f":[{"v":"Cloud Storage"},{"v":"7.80"},{"v":"4.20"},{"v":"3.60"}]}
		]}`))
	}))
	defer srv.Close()

	saJSON, _ := json.Marshal(ServiceAccount{
		ClientEmail: "finops@proj.iam.gserviceaccount.com",
		PrivateKey:  pemStr,
		ProjectID:   "my-proj",
		TokenURI:    srv.URL + "/token",
	})

	c := &Collector{Client: srv.Client(), TokenURIOverride: srv.URL + "/token", BQBaseURL: srv.URL}
	res, err := c.Collect(context.Background(), map[string]any{
		"billing_table":           "my-proj.billing.gcp_billing_export_v1_ABC",
		"currency":                "USD",
		"promo_credit_total":      300,
		"promo_credit_start_date": "2026-01-01",
	}, map[string]string{
		"service_account_json": string(saJSON),
	})
	if err != nil {
		t.Fatalf("gcp collect: %v", err)
	}
	if math.Abs(res.Cloud.MTDSpend-3.60) > 1e-6 || math.Abs(res.Cloud.CreditsApplied-34.20) > 1e-6 {
		t.Fatalf("unexpected gcp spend/credits: %#v", res.Cloud)
	}
	if math.Abs(res.Cloud.CreditBalance-185.0) > 1e-6 || math.Abs(res.Cloud.Balance-185.0) > 1e-6 {
		t.Fatalf("unexpected gcp promo credit balance: %#v", res.Cloud)
	}
	if len(res.Cloud.Services) != 1 || res.Cloud.Services[0].Service != "Cloud Storage" {
		t.Fatalf("unexpected gcp services: %#v", res.Cloud.Services)
	}

	// Reject SQL-injection table names
	_, err = c.Collect(context.Background(), map[string]any{
		"billing_table": "bad; DROP TABLE users;--",
	}, map[string]string{
		"service_account_json": string(saJSON),
	})
	if err == nil {
		t.Fatalf("expected invalid table name error")
	}
}
