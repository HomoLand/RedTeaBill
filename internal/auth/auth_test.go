package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

func newTestAuthService(t *testing.T) *Service {
	t.Helper()
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	k, _ := crypto.LoadOrCreateMasterKey("test-key-auth", t.TempDir())
	c, _ := crypto.NewCipher(k)
	return NewService(store, c, "false", SSOConfig{
		Mode:           "header",
		HeaderUser:     "Remote-User",
		HeaderEmail:    "Remote-Email",
		TrustedProxies: "127.0.0.1/32",
	}, MetricsAuthConfig{Mode: "none"})
}

func TestPasswordSessionAPITokenAndSSO(t *testing.T) {
	ctx := context.Background()
	svc := newTestAuthService(t)

	if err := svc.BootstrapAdmin(ctx, "admin", "strongpass"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	u, err := svc.store.GetUserByUsername(ctx, "admin")
	if err != nil || u == nil {
		t.Fatalf("admin missing")
	}
	if !VerifyPassword(u.PasswordHash, "strongpass") || VerifyPassword(u.PasswordHash, "wrong") {
		t.Fatalf("password verification mismatch")
	}

	// Session cookie flow
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/login", nil)
	if err := svc.IssueSession(ctx, u.ID, req, rec); err != nil {
		t.Fatalf("issue session: %v", err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly session cookie")
	}
	authReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	authReq.AddCookie(cookies[0])
	gotUser, via := svc.AuthenticateRequest(authReq)
	if gotUser == nil || gotUser.Username != "admin" || via != "session" {
		t.Fatalf("session auth failed: %#v via=%s", gotUser, via)
	}

	// Personal API Token + Revocation
	plainTok, tokMeta, err := svc.CreateAPIToken(ctx, u.ID, "CLI", "")
	if err != nil {
		t.Fatalf("create api token: %v", err)
	}
	tokReq := httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions", nil)
	tokReq.Header.Set("Authorization", "Bearer "+plainTok)
	gotUser, via = svc.AuthenticateRequest(tokReq)
	if gotUser == nil || via != "api_token" {
		t.Fatalf("api token auth failed: %#v via=%s", gotUser, via)
	}
	if revoked, err := svc.store.RevokeAPIToken(ctx, u.ID, tokMeta.ID); err != nil || !revoked {
		t.Fatalf("revoke token failed: revoked=%v err=%v", revoked, err)
	}
	if revoked, err := svc.store.RevokeAPIToken(ctx, u.ID, "nonexistent"); err != nil || revoked {
		t.Fatalf("expected revoked=false for missing token, got revoked=%v err=%v", revoked, err)
	}
	if gotUser, _ = svc.AuthenticateRequest(tokReq); gotUser != nil {
		t.Fatalf("revoked token should be rejected")
	}

	// Trusted proxy SSO Header
	trustedReq := httptest.NewRequest(http.MethodGet, "/", nil)
	trustedReq.RemoteAddr = "127.0.0.1:4444"
	trustedReq.Header.Set("Remote-User", "alice")
	trustedReq.Header.Set("Remote-Email", "alice@example.com")
	gotUser, via = svc.AuthenticateRequest(trustedReq)
	if gotUser == nil || gotUser.Username != "alice" || via != "sso_header" {
		t.Fatalf("trusted proxy sso failed: %#v via=%s", gotUser, via)
	}

	// Untrusted proxy IP must be rejected
	untrustedReq := httptest.NewRequest(http.MethodGet, "/", nil)
	untrustedReq.RemoteAddr = "203.0.113.10:4444"
	untrustedReq.Header.Set("Remote-User", "mallory")
	if gotUser, _ = svc.AuthenticateRequest(untrustedReq); gotUser != nil {
		t.Fatalf("untrusted proxy header should be rejected")
	}
}

func TestMetricsBearerAuth(t *testing.T) {
	ctx := context.Background()
	svc := newTestAuthService(t)
	handler := svc.MetricsAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Default none -> 200
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 when mode=none, got %d", w.Code)
	}

	// Enable bearer token
	if err := svc.SaveMetricsAuthConfig(ctx, "bearer", "secret-scrape-token"); err != nil {
		t.Fatalf("save metrics auth: %v", err)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	bad := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	bad.Header.Set("Authorization", "Bearer wrong")
	handler.ServeHTTP(w, bad)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 wrong token, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	okReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	okReq.Header.Set("Authorization", "Bearer secret-scrape-token")
	handler.ServeHTTP(w, okReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 valid token, got %d", w.Code)
	}
}

func TestAPITokenExpiryAndClientIPHardening(t *testing.T) {
	ctx := context.Background()
	svc := newTestAuthService(t)
	_ = svc.BootstrapAdmin(ctx, "admin", "strongpass")
	u, _ := svc.store.GetUserByUsername(ctx, "admin")

	// Reject malformed and past expires_at on creation
	if _, _, err := svc.CreateAPIToken(ctx, u.ID, "bad", "not-a-date"); err == nil {
		t.Fatalf("expected error for malformed expires_at")
	}
	if _, _, err := svc.CreateAPIToken(ctx, u.ID, "past", "2020-01-01"); err == nil {
		t.Fatalf("expected error for past expires_at")
	}

	// Malformed expires_at stored directly in DB must fail-closed (rejected)
	badHash := HashToken("rtb_malformed_expiry_token")
	_ = svc.store.CreateAPIToken(ctx, &db.APIToken{
		UserID: u.ID, Name: "Malformed", TokenPrefix: "rtb_malf", TokenHash: badHash, ExpiresAt: "invalid-ts",
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer rtb_malformed_expiry_token")
	if gotUser, _ := svc.AuthenticateRequest(req); gotUser != nil {
		t.Fatalf("malformed expires_at token must fail-closed")
	}

	// ClientIP must ignore X-Forwarded-For from untrusted peer
	untrusted := httptest.NewRequest(http.MethodGet, "/", nil)
	untrusted.RemoteAddr = "203.0.113.55:12345"
	untrusted.Header.Set("X-Forwarded-For", "127.0.0.1")
	if ip := ClientIP(untrusted, "127.0.0.1/32"); ip != "203.0.113.55" {
		t.Fatalf("expected untrusted peer IP 203.0.113.55, got %s", ip)
	}
	trusted := httptest.NewRequest(http.MethodGet, "/", nil)
	trusted.RemoteAddr = "127.0.0.1:12345"
	trusted.Header.Set("X-Forwarded-For", "198.51.100.7, 127.0.0.1")
	if ip := ClientIP(trusted, "127.0.0.1/32"); ip != "198.51.100.7" {
		t.Fatalf("expected forwarded client IP 198.51.100.7, got %s", ip)
	}

	// Password max 72 bytes check
	if _, err := HashPassword(string(make([]byte, 73))); err == nil {
		t.Fatalf("expected error for >72 byte password")
	}
}
