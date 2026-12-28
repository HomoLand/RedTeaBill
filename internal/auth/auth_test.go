package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

	// Trusted proxy SSO Header: default auto_register=false MUST deny unknown user
	trustedReq := httptest.NewRequest(http.MethodGet, "/", nil)
	trustedReq.RemoteAddr = "127.0.0.1:4444"
	trustedReq.Header.Set("Remote-User", "alice")
	trustedReq.Header.Set("Remote-Email", "alice@example.com")
	if gotUser, via, ssoErr := svc.AuthenticateRequestDetail(trustedReq); gotUser != nil || via != "" || ssoErr != "sso_not_allowed" {
		t.Fatalf("expected unregistered SSO user denied (sso_not_allowed), got user=%#v via=%s err=%s", gotUser, via, ssoErr)
	}

	// Pre-register alice (enabled) -> matches by case-insensitive username OR email
	alice := &db.User{Username: "Alice", Email: "alice@example.com", Role: "user", AuthProvider: "sso_header", Enabled: true}
	if err := svc.store.CreateUser(ctx, alice); err != nil {
		t.Fatalf("create pre-registered alice: %v", err)
	}
	gotUser, via = svc.AuthenticateRequest(trustedReq)
	if gotUser == nil || gotUser.ID != alice.ID || via != "sso_header" {
		t.Fatalf("pre-registered SSO user failed: %#v via=%s", gotUser, via)
	}
	// Email-only fallback match
	emailReq := httptest.NewRequest(http.MethodGet, "/", nil)
	emailReq.RemoteAddr = "127.0.0.1:4444"
	emailReq.Header.Set("Remote-User", "different-handle")
	emailReq.Header.Set("Remote-Email", "ALICE@EXAMPLE.COM")
	if gotUser, via = svc.AuthenticateRequest(emailReq); gotUser == nil || gotUser.ID != alice.ID || via != "sso_header" {
		t.Fatalf("SSO email match failed: %#v via=%s", gotUser, via)
	}

	// Disabled user must be rejected across session, API token, and SSO header
	alice.Enabled = false
	if err := svc.store.UpdateUser(ctx, alice); err != nil {
		t.Fatalf("disable alice: %v", err)
	}
	if gotUser, via, ssoErr := svc.AuthenticateRequestDetail(trustedReq); gotUser != nil || via != "" || ssoErr != "user_disabled" {
		t.Fatalf("expected disabled SSO user rejected, got user=%#v via=%s err=%s", gotUser, via, ssoErr)
	}
	aliceRec := httptest.NewRecorder()
	_ = svc.IssueSession(ctx, alice.ID, authReq, aliceRec)
	aliceSessReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	aliceSessReq.AddCookie(aliceRec.Result().Cookies()[0])
	if gotUser, _ = svc.AuthenticateRequest(aliceSessReq); gotUser != nil {
		t.Fatalf("disabled user session must be rejected")
	}
	aliceTok, _, _ := svc.CreateAPIToken(ctx, alice.ID, "AliceCLI", "")
	aliceTokReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	aliceTokReq.Header.Set("Authorization", "Bearer "+aliceTok)
	if gotUser, _ = svc.AuthenticateRequest(aliceTokReq); gotUser != nil {
		t.Fatalf("disabled user API token must be rejected")
	}

	// Enable auto_register -> unknown SSO user is created as role="user" (NEVER "admin")
	if err := svc.SaveSSOConfig(ctx, SSOConfig{
		Mode:           "header",
		AutoRegister:   true,
		HeaderUser:     "Remote-User",
		HeaderEmail:    "Remote-Email",
		TrustedProxies: "127.0.0.1/32",
	}); err != nil {
		t.Fatalf("save sso auto_register: %v", err)
	}
	bobReq := httptest.NewRequest(http.MethodGet, "/", nil)
	bobReq.RemoteAddr = "127.0.0.1:4444"
	bobReq.Header.Set("Remote-User", "bob")
	bobReq.Header.Set("Remote-Email", "bob@example.com")
	if gotUser, via = svc.AuthenticateRequest(bobReq); gotUser == nil || gotUser.Username != "bob" || gotUser.Role != "user" || !gotUser.Enabled || via != "sso_header" {
		t.Fatalf("auto_register SSO user should be enabled role=user, got %#v via=%s", gotUser, via)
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

	// HashPassword rejects whitespace-only passwords
	if _, err := HashPassword("      "); err == nil {
		t.Fatalf("expected HashPassword to reject whitespace-only password")
	}

	// Bearer mode with empty token MUST fail closed with 401
	emptyBearerSvc := NewService(svc.store, svc.cipher, "false", SSOConfig{Mode: "disabled"}, MetricsAuthConfig{Mode: "bearer", BearerToken: ""})
	emptyHandler := emptyBearerSvc.MetricsAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	w = httptest.NewRecorder()
	emptyHandler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("expected 401 fail-closed for bearer mode with empty token, got %d www-auth=%q", w.Code, w.Header().Get("WWW-Authenticate"))
	}

	// API token touch throttling: immediate duplicate skipped, stale entry re-touches
	t0 := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	if !svc.shouldTouchAPIToken("tok-1", t0) {
		t.Fatalf("expected first touch allowed")
	}
	if svc.shouldTouchAPIToken("tok-1", t0.Add(30*time.Second)) {
		t.Fatalf("expected touch within throttle interval skipped")
	}
	if !svc.shouldTouchAPIToken("tok-1", t0.Add(apiTokenTouchInterval)) {
		t.Fatalf("expected touch after throttle interval allowed")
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

func TestResolveOIDCRedirectURLAndCallbackFlow(t *testing.T) {
	defaultProxies := "127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7"

	// 1. Explicit override wins (trimmed)
	r1 := httptest.NewRequest(http.MethodGet, "http://internal:8080/api/v1/auth/oidc/login", nil)
	got := resolveOIDCRedirectURL(r1, SSOConfig{OIDCRedirect: "  https://bill.example.com/api/v1/auth/oidc/callback  "})
	if got != "https://bill.example.com/api/v1/auth/oidc/callback" {
		t.Fatalf("explicit redirect mismatch: %s", got)
	}

	// 2. Trusted IPv4/IPv6/Tailscale proxy with multi-value X-Forwarded-Proto & X-Forwarded-Host
	for _, peer := range []string{"127.0.0.1:4444", "[::1]:4444", "100.64.1.5:4444"} {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/v1/auth/oidc/login", nil)
		r.RemoteAddr = peer
		r.Header.Set("X-Forwarded-Proto", "https, http")
		r.Header.Set("X-Forwarded-Host", "bill.example.com, internal:8080")
		got = resolveOIDCRedirectURL(r, SSOConfig{TrustedProxies: defaultProxies})
		if got != "https://bill.example.com/api/v1/auth/oidc/callback" {
			t.Fatalf("peer %s redirect mismatch: %s", peer, got)
		}
	}

	// 3. RFC 7239 Forwarded header from trusted proxy
	rFwd := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/v1/auth/oidc/login", nil)
	rFwd.RemoteAddr = "10.0.0.2:4444"
	rFwd.Header.Set("Forwarded", `for=198.51.100.1;proto=https;host="bill.example.com"`)
	if got = resolveOIDCRedirectURL(rFwd, SSOConfig{TrustedProxies: defaultProxies}); got != "https://bill.example.com/api/v1/auth/oidc/callback" {
		t.Fatalf("Forwarded header mismatch: %s", got)
	}

	// 4. Untrusted peer still honors X-Forwarded-Proto: https for redirect_uri (ignores X-Forwarded-Host)
	rExt := httptest.NewRequest(http.MethodGet, "http://bill.example.com/api/v1/auth/oidc/login", nil)
	rExt.RemoteAddr = "203.0.113.99:4444"
	rExt.Header.Set("X-Forwarded-Proto", "https")
	rExt.Header.Set("X-Forwarded-Host", "evil.example.com")
	if got = resolveOIDCRedirectURL(rExt, SSOConfig{TrustedProxies: "127.0.0.1/32"}); got != "https://bill.example.com/api/v1/auth/oidc/callback" {
		t.Fatalf("external proto mismatch: %s", got)
	}

	// 5. Full HandleOIDCLogin -> HandleOIDCCallback round-trip with client_secret_basic retry on 401
	var capturedRedirectLogin, capturedRedirectToken string
	var basicRetrySeen bool
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"authorization_endpoint": idp.URL + "/authorize",
				"token_endpoint":         idp.URL + "/token",
				"userinfo_endpoint":      idp.URL + "/userinfo",
			})
		case "/token":
			_ = r.ParseForm()
			capturedRedirectToken = r.FormValue("redirect_uri")
			user, pass, ok := r.BasicAuth()
			if !ok {
				// Require client_secret_basic (like Authelia default)
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
				return
			}
			if user != "cid" || pass != "csecret" || r.FormValue("client_secret") != "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			basicRetrySeen = true
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok-123"})
		case "/userinfo":
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tok-123") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"preferred_username": "sso-user", "email": "sso@example.com"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()

	ctx := context.Background()
	svc := newTestAuthService(t) // cookieSecure="false"
	if err := svc.SaveSSOConfig(ctx, SSOConfig{
		Mode:           "oidc",
		AutoRegister:   false,
		OIDCIssuer:     idp.URL,
		OIDCClientID:   "cid",
		OIDCSecret:     "csecret",
		OIDCScopes:     "openid profile email",
		TrustedProxies: defaultProxies,
	}); err != nil {
		t.Fatalf("save sso config: %v", err)
	}

	runOIDC := func() *httptest.ResponseRecorder {
		t.Helper()
		loginReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/v1/auth/oidc/login", nil)
		loginReq.RemoteAddr = "127.0.0.1:5000"
		loginReq.Header.Set("X-Forwarded-Proto", "https")
		loginReq.Header.Set("X-Forwarded-Host", "bill.example.com")
		loginRec := httptest.NewRecorder()
		svc.HandleOIDCLogin(loginRec, loginReq)
		if loginRec.Code != http.StatusFound {
			t.Fatalf("login status = %d body=%s", loginRec.Code, loginRec.Body.String())
		}
		loc, _ := url.Parse(loginRec.Header().Get("Location"))
		capturedRedirectLogin = loc.Query().Get("redirect_uri")
		if capturedRedirectLogin != "https://bill.example.com/api/v1/auth/oidc/callback" {
			t.Fatalf("login redirect_uri = %s", capturedRedirectLogin)
		}
		state := loc.Query().Get("state")

		cbReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/v1/auth/oidc/callback?code=abc&state="+state, nil)
		cbReq.RemoteAddr = "127.0.0.1:5000"
		cbReq.Header.Set("X-Forwarded-Proto", "https")
		cbReq.Header.Set("X-Forwarded-Host", "bill.example.com")
		for _, c := range loginRec.Result().Cookies() {
			cbReq.AddCookie(c)
		}
		cbRec := httptest.NewRecorder()
		svc.HandleOIDCCallback(cbRec, cbReq)
		return cbRec
	}

	// Default auto_register=false redirects unregistered OIDC user to /?auth_error=sso_not_allowed
	deniedRec := runOIDC()
	if deniedRec.Code != http.StatusFound || deniedRec.Header().Get("Location") != "/?auth_error=sso_not_allowed" {
		t.Fatalf("expected sso_not_allowed redirect, got %d %s", deniedRec.Code, deniedRec.Header().Get("Location"))
	}

	// Pre-create disabled user -> redirects to /?auth_error=user_disabled
	ssoUser := &db.User{Username: "sso-user", Email: "sso@example.com", Role: "user", AuthProvider: "oidc", Enabled: false}
	if err := svc.store.CreateUser(ctx, ssoUser); err != nil {
		t.Fatalf("create disabled sso user: %v", err)
	}
	disabledRec := runOIDC()
	if disabledRec.Code != http.StatusFound || disabledRec.Header().Get("Location") != "/?auth_error=user_disabled" {
		t.Fatalf("expected user_disabled redirect, got %d %s", disabledRec.Code, disabledRec.Header().Get("Location"))
	}

	// Enable user -> OIDC callback succeeds and issues session cookie
	ssoUser.Enabled = true
	if err := svc.store.UpdateUser(ctx, ssoUser); err != nil {
		t.Fatalf("enable sso user: %v", err)
	}
	cbRec := runOIDC()
	if cbRec.Code != http.StatusFound || cbRec.Header().Get("Location") != "/" {
		t.Fatalf("callback status = %d loc=%s body=%s", cbRec.Code, cbRec.Header().Get("Location"), cbRec.Body.String())
	}
	if !basicRetrySeen || capturedRedirectToken != capturedRedirectLogin {
		t.Fatalf("basicRetry=%v redirectToken=%s redirectLogin=%s", basicRetrySeen, capturedRedirectToken, capturedRedirectLogin)
	}

	// Reject malformed oidc_redirect_url on save
	if err := svc.SaveSSOConfig(ctx, SSOConfig{Mode: "oidc", OIDCIssuer: idp.URL, OIDCClientID: "cid", OIDCRedirect: "javascript:alert(1)"}); err == nil {
		t.Fatalf("expected error for non-http oidc_redirect_url")
	}
	// Reject mode=oidc missing issuer or client_id
	if err := svc.SaveSSOConfig(ctx, SSOConfig{Mode: "oidc", OIDCIssuer: idp.URL}); err == nil {
		t.Fatalf("expected error for missing oidc_client_id")
	}
	// Reject invalid trusted_proxies entry
	if err := svc.SaveSSOConfig(ctx, SSOConfig{Mode: "header", TrustedProxies: "not-a-cidr"}); err == nil {
		t.Fatalf("expected error for invalid trusted_proxies CIDR")
	}
}

func TestSSOLinkingGuards(t *testing.T) {
	ctx := context.Background()
	svc := newTestAuthService(t)
	if err := svc.BootstrapAdmin(ctx, "admin", "strongpass"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	localAdmin, _ := svc.store.GetUserByUsername(ctx, "admin")
	localAdmin.Email = "admin@example.com"
	_ = svc.store.UpdateUser(ctx, localAdmin)

	// Never auto-link SSO login onto existing local account (by username or verified email)
	if _, err := svc.ResolveOrProvisionSSOUser(ctx, "admin", "other@example.com", "oidc", true); err != ErrSSONotAllowed {
		t.Fatalf("expected ErrSSONotAllowed linking local username, got %v", err)
	}
	if _, err := svc.ResolveOrProvisionSSOUser(ctx, "other-handle", "admin@example.com", "oidc", true); err != ErrSSONotAllowed {
		t.Fatalf("expected ErrSSONotAllowed linking local email, got %v", err)
	}

	// Pre-provisioned SSO user: unverified email MUST NOT link by email; verified email MUST succeed
	ssoOnly := &db.User{Username: "carol", Email: "carol@example.com", Role: "user", AuthProvider: "oidc", Enabled: true}
	if err := svc.store.CreateUser(ctx, ssoOnly); err != nil {
		t.Fatalf("create sso user: %v", err)
	}
	if _, err := svc.ResolveOrProvisionSSOUser(ctx, "carol-alt", "carol@example.com", "oidc", false); err != ErrSSONotAllowed {
		t.Fatalf("expected ErrSSONotAllowed on unverified email match, got %v", err)
	}
	if u, err := svc.ResolveOrProvisionSSOUser(ctx, "carol-alt", "carol@example.com", "oidc", true); err != nil || u == nil || u.ID != ssoOnly.ID {
		t.Fatalf("expected verified email match to succeed, got u=%#v err=%v", u, err)
	}
}
