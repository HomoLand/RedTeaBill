package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type oidcDiscovery struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
}

func validateOIDCURL(raw string) error {
	if strings.ContainsAny(raw, "\r\n") {
		return fmt.Errorf("invalid URL control characters")
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("URL must use http or https with a non-empty host")
	}
	return nil
}

func fetchOIDCDiscovery(ctx context.Context, issuer string) (*oidcDiscovery, error) {
	if err := validateOIDCURL(issuer); err != nil {
		return nil, fmt.Errorf("invalid issuer URL: %w", err)
	}
	wellKnown := strings.TrimRight(strings.TrimSpace(issuer), "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, wellKnown, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc discovery HTTP %d", resp.StatusCode)
	}
	var doc oidcDiscovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return nil, err
	}
	if err := validateOIDCURL(doc.AuthorizationEndpoint); err != nil {
		return nil, fmt.Errorf("invalid authorization_endpoint: %w", err)
	}
	if err := validateOIDCURL(doc.TokenEndpoint); err != nil {
		return nil, fmt.Errorf("invalid token_endpoint: %w", err)
	}
	if doc.UserinfoEndpoint != "" {
		if err := validateOIDCURL(doc.UserinfoEndpoint); err != nil {
			return nil, fmt.Errorf("invalid userinfo_endpoint: %w", err)
		}
	}
	return &doc, nil
}

func clearOIDCCookies(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name: "rtb_oidc_state", Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure,
	})
	http.SetCookie(w, &http.Cookie{
		Name: "rtb_oidc_verifier", Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure,
	})
}

// HandleOIDCLogin redirects the browser to the configured OIDC provider with PKCE + state.
func (s *Service) HandleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetSSOConfig(r.Context())
	if cfg.Mode != "oidc" || cfg.OIDCIssuer == "" || cfg.OIDCClientID == "" {
		http.Error(w, "OIDC SSO is not configured", http.StatusBadRequest)
		return
	}
	doc, err := fetchOIDCDiscovery(r.Context(), cfg.OIDCIssuer)
	if err != nil {
		slog.Warn("oidc discovery failed", "err", err)
		http.Error(w, "OIDC discovery failed", http.StatusBadGateway)
		return
	}

	state, err := randomURLToken(16)
	if err != nil {
		slog.Warn("oidc state generation failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	verifierBytes := make([]byte, 32)
	if _, err := rand.Read(verifierBytes); err != nil {
		slog.Warn("oidc verifier generation failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	verifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	secure := s.isSecureRequest(r)
	http.SetCookie(w, &http.Cookie{
		Name: "rtb_oidc_state", Value: state, Path: "/", MaxAge: 300,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure,
	})
	http.SetCookie(w, &http.Cookie{
		Name: "rtb_oidc_verifier", Value: verifier, Path: "/", MaxAge: 300,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure,
	})

	redirectURL := cfg.OIDCRedirect
	if redirectURL == "" {
		scheme := "http"
		if secure {
			scheme = "https"
		}
		redirectURL = fmt.Sprintf("%s://%s/api/v1/auth/oidc/callback", scheme, r.Host)
	}

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", cfg.OIDCClientID)
	q.Set("redirect_uri", redirectURL)
	q.Set("scope", cfg.OIDCScopes)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	http.Redirect(w, r, doc.AuthorizationEndpoint+"?"+q.Encode(), http.StatusFound)
}

// HandleOIDCCallback exchanges the authorization code, fetches verified userinfo claims, and issues a local session.
func (s *Service) HandleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	secure := s.isSecureRequest(r)
	defer clearOIDCCookies(w, secure)

	cfg := s.GetSSOConfig(r.Context())
	if cfg.Mode != "oidc" {
		http.Error(w, "OIDC SSO is not enabled", http.StatusBadRequest)
		return
	}
	stateCookie, err := r.Cookie("rtb_oidc_state")
	queryState := r.URL.Query().Get("state")
	if err != nil || stateCookie.Value == "" || subtle.ConstantTimeCompare([]byte(queryState), []byte(stateCookie.Value)) != 1 {
		http.Error(w, "invalid OIDC state", http.StatusBadRequest)
		return
	}
	verifierCookie, _ := r.Cookie("rtb_oidc_verifier")
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "missing authorization code", http.StatusBadRequest)
		return
	}

	doc, err := fetchOIDCDiscovery(r.Context(), cfg.OIDCIssuer)
	if err != nil {
		slog.Warn("oidc discovery failed in callback", "err", err)
		http.Error(w, "OIDC discovery failed", http.StatusBadGateway)
		return
	}
	if doc.UserinfoEndpoint == "" {
		slog.Warn("oidc provider missing userinfo_endpoint")
		http.Error(w, "OIDC provider missing userinfo_endpoint", http.StatusBadGateway)
		return
	}

	redirectURL := cfg.OIDCRedirect
	if redirectURL == "" {
		scheme := "http"
		if secure {
			scheme = "https"
		}
		redirectURL = fmt.Sprintf("%s://%s/api/v1/auth/oidc/callback", scheme, r.Host)
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURL)
	form.Set("client_id", cfg.OIDCClientID)
	if cfg.OIDCSecret != "" {
		form.Set("client_secret", cfg.OIDCSecret)
	}
	if verifierCookie != nil && verifierCookie.Value != "" {
		form.Set("code_verifier", verifierCookie.Value)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	tokenReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		slog.Warn("oidc build token request failed", "err", err)
		http.Error(w, "token exchange failed", http.StatusBadGateway)
		return
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenResp, err := client.Do(tokenReq)
	if err != nil {
		slog.Warn("oidc token exchange failed", "err", err)
		http.Error(w, "token exchange failed", http.StatusBadGateway)
		return
	}
	defer func() { _ = tokenResp.Body.Close() }()
	if tokenResp.StatusCode != http.StatusOK {
		slog.Warn("oidc token endpoint returned non-200", "status", tokenResp.StatusCode)
		http.Error(w, "token exchange failed", http.StatusBadGateway)
		return
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(tokenResp.Body, 1<<20)).Decode(&tok); err != nil || tok.AccessToken == "" {
		slog.Warn("oidc invalid token response", "err", err)
		http.Error(w, "invalid token response", http.StatusBadGateway)
		return
	}

	uiReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, doc.UserinfoEndpoint, nil)
	if err != nil {
		slog.Warn("oidc build userinfo request failed", "err", err)
		http.Error(w, "userinfo request failed", http.StatusBadGateway)
		return
	}
	uiReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	uiResp, err := client.Do(uiReq)
	if err != nil {
		slog.Warn("oidc userinfo request failed", "err", err)
		http.Error(w, "userinfo request failed", http.StatusBadGateway)
		return
	}
	defer func() { _ = uiResp.Body.Close() }()
	if uiResp.StatusCode != http.StatusOK {
		slog.Warn("oidc userinfo endpoint returned non-200", "status", uiResp.StatusCode)
		http.Error(w, "userinfo request failed", http.StatusBadGateway)
		return
	}
	var claims map[string]any
	if err := json.NewDecoder(io.LimitReader(uiResp.Body, 1<<20)).Decode(&claims); err != nil {
		slog.Warn("oidc decode userinfo failed", "err", err)
		http.Error(w, "invalid userinfo response", http.StatusBadGateway)
		return
	}
	username := claimString(claims, "preferred_username", "nickname", "name", "email", "sub")
	email := claimString(claims, "email")
	if username == "" {
		http.Error(w, "unable to determine SSO user identity", http.StatusBadGateway)
		return
	}

	u, err := s.ResolveOrProvisionSSOUser(r.Context(), username, email, "oidc")
	if err != nil {
		slog.Warn("oidc provision user failed", "err", err)
		http.Error(w, "provision user failed", http.StatusInternalServerError)
		return
	}
	if err := s.IssueSession(r.Context(), u.ID, r, w); err != nil {
		slog.Warn("oidc issue session failed", "err", err)
		http.Error(w, "issue session failed", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

func claimString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
