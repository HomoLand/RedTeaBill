package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

const (
	SessionCookieName = "redteabill_session"
	SessionTTL        = 7 * 24 * time.Hour
	APITokenPrefix    = "rtb_"
)

// ErrInvalidExpiry is returned when an API token expiry is malformed or in the past.
var ErrInvalidExpiry = errors.New("invalid or past expires_at")

var dummyPasswordHash string

func init() {
	b, err := bcrypt.GenerateFromPassword([]byte("redteabill-dummy-password-timing-guard"), 12)
	if err == nil {
		dummyPasswordHash = string(b)
	}
}

// DummyPasswordHash returns a precomputed bcrypt hash for constant-work login failure paths.
func DummyPasswordHash() string {
	return dummyPasswordHash
}

// SSOConfig holds web-configurable SSO settings (persisted in settings table).
type SSOConfig struct {
	Mode           string `json:"mode"` // disabled | header | oidc
	HeaderUser     string `json:"header_user"`
	HeaderEmail    string `json:"header_email"`
	TrustedProxies string `json:"trusted_proxies"`
	OIDCIssuer     string `json:"oidc_issuer"`
	OIDCClientID   string `json:"oidc_client_id"`
	OIDCSecret     string `json:"oidc_client_secret,omitempty"`
	OIDCRedirect   string `json:"oidc_redirect_url"`
	OIDCScopes     string `json:"oidc_scopes"`
	DisplayName    string `json:"display_name"`
}

// MetricsAuthConfig configures /metrics endpoint access.
type MetricsAuthConfig struct {
	Mode        string `json:"mode"` // none | bearer
	BearerToken string `json:"bearer_token,omitempty"`
}

type ctxKey string

const (
	ctxUserKey ctxKey = "auth_user"
	ctxViaKey  ctxKey = "auth_via"
)

func UserFromContext(ctx context.Context) *db.User {
	u, _ := ctx.Value(ctxUserKey).(*db.User)
	return u
}

func AuthViaFromContext(ctx context.Context) string {
	v, _ := ctx.Value(ctxViaKey).(string)
	return v
}

// Service handles passwords, local sessions, Personal API Tokens, SSO, and /metrics auth.
type Service struct {
	store        *db.DB
	cipher       *crypto.Cipher
	cookieSecure string // auto | true | false
	defaultSSO   SSOConfig
	defaultMet   MetricsAuthConfig
}

func NewService(store *db.DB, cipher *crypto.Cipher, cookieSecure string, defSSO SSOConfig, defMet MetricsAuthConfig) *Service {
	if defSSO.Mode == "" {
		defSSO.Mode = "disabled"
	}
	if defSSO.HeaderUser == "" {
		defSSO.HeaderUser = "Remote-User"
	}
	if defSSO.HeaderEmail == "" {
		defSSO.HeaderEmail = "Remote-Email"
	}
	if defSSO.TrustedProxies == "" {
		defSSO.TrustedProxies = "127.0.0.1/32,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
	}
	if defSSO.OIDCScopes == "" {
		defSSO.OIDCScopes = "openid profile email"
	}
	if defMet.Mode == "" {
		defMet.Mode = "none"
	}
	return &Service{
		store:        store,
		cipher:       cipher,
		cookieSecure: cookieSecure,
		defaultSSO:   defSSO,
		defaultMet:   defMet,
	}
}

func HashPassword(pw string) (string, error) {
	if len(pw) < 6 {
		return "", errors.New("password must be at least 6 characters")
	}
	if len(pw) > 72 {
		return "", errors.New("password must be at most 72 bytes")
	}
	b, err := bcrypt.GenerateFromPassword([]byte(pw), 12)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func VerifyPassword(hash, pw string) bool {
	if hash == "" || pw == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomURLToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// BootstrapAdmin creates the initial admin user if none exist and credentials are provided.
func (s *Service) BootstrapAdmin(ctx context.Context, username, password string) error {
	if strings.TrimSpace(username) == "" || strings.TrimSpace(password) == "" {
		return nil
	}
	count, err := s.store.CountUsers(ctx)
	if err != nil || count > 0 {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	return s.store.CreateUser(ctx, &db.User{
		Username:     strings.TrimSpace(username),
		PasswordHash: hash,
		Role:         "admin",
		AuthProvider: "local",
	})
}

func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	n, err := s.store.CountUsers(ctx)
	return n == 0, err
}

func (s *Service) IssueSession(ctx context.Context, userID string, r *http.Request, w http.ResponseWriter) error {
	raw, err := randomURLToken(32)
	if err != nil {
		return err
	}
	exp := time.Now().UTC().Add(SessionTTL)
	if err := s.store.CreateSession(ctx, userID, HashToken(raw), exp); err != nil {
		return err
	}
	secure := s.isSecureRequest(r)
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    raw,
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(SessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
	return nil
}

func (s *Service) ClearSession(ctx context.Context, r *http.Request, w http.ResponseWriter) {
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		_ = s.store.DeleteSession(ctx, HashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.isSecureRequest(r),
	})
}

func (s *Service) isSecureRequest(r *http.Request) bool {
	switch s.cookieSecure {
	case "true":
		return true
	case "false":
		return false
	default:
		if r.TLS != nil {
			return true
		}
		if isTrustedRemote(r.RemoteAddr, s.GetSSOConfig(r.Context()).TrustedProxies) {
			return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
		}
		return false
	}
}

// ClientIP extracts the direct TCP peer IP, trusting X-Forwarded-For only when the direct peer
// matches trustedProxies.
func ClientIP(r *http.Request, trustedProxies string) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := strings.TrimSpace(host)
	if isTrustedRemote(r.RemoteAddr, trustedProxies) {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			if first := strings.TrimSpace(parts[0]); first != "" && net.ParseIP(first) != nil {
				return first
			}
		}
	}
	return peer
}

func normalizeTokenExpiry(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	var exp time.Time
	var err error
	if len(trimmed) == 10 {
		exp, err = time.Parse("2006-01-02", trimmed)
		if err != nil {
			return "", ErrInvalidExpiry
		}
		exp = time.Date(exp.Year(), exp.Month(), exp.Day(), 23, 59, 59, 0, time.UTC)
	} else {
		exp, err = time.Parse(time.RFC3339, trimmed)
		if err != nil {
			return "", ErrInvalidExpiry
		}
		exp = exp.UTC()
	}
	if !exp.After(time.Now().UTC()) {
		return "", ErrInvalidExpiry
	}
	return exp.Format(time.RFC3339), nil
}

// CreateAPIToken generates a Personal API Token (`rtb_...`), persists only its SHA-256 hash,
// and returns the plaintext token once.
func (s *Service) CreateAPIToken(ctx context.Context, userID, name string, expiresAt string) (string, *db.APIToken, error) {
	normalizedExp, err := normalizeTokenExpiry(expiresAt)
	if err != nil {
		return "", nil, err
	}
	rawRand, err := randomURLToken(24)
	if err != nil {
		return "", nil, err
	}
	full := APITokenPrefix + rawRand
	prefix := full
	if len(prefix) > 10 {
		prefix = prefix[:10]
	}
	rec := &db.APIToken{
		UserID:      userID,
		Name:        strings.TrimSpace(name),
		TokenPrefix: prefix,
		TokenHash:   HashToken(full),
		ExpiresAt:   normalizedExp,
	}
	if rec.Name == "" {
		rec.Name = "API Token"
	}
	if err := s.store.CreateAPIToken(ctx, rec); err != nil {
		return "", nil, err
	}
	return full, rec, nil
}

// GetSSOConfig loads SSO settings from DB (falling back to env defaults), decrypting client secret.
func (s *Service) GetSSOConfig(ctx context.Context) SSOConfig {
	cfg := s.defaultSSO
	if st, ok, err := s.store.GetSetting(ctx, "sso_config"); err == nil && ok && st.ValueText != "" {
		_ = json.Unmarshal([]byte(st.ValueText), &cfg)
	}
	if sec, ok, err := s.store.GetSetting(ctx, "sso_oidc_secret"); err == nil && ok && sec.ValueText != "" {
		if plain, err := s.cipher.DecryptString(sec.ValueText); err == nil {
			cfg.OIDCSecret = plain
		}
	}
	if cfg.Mode == "" {
		cfg.Mode = "disabled"
	}
	if cfg.HeaderUser == "" {
		cfg.HeaderUser = "Remote-User"
	}
	if cfg.HeaderEmail == "" {
		cfg.HeaderEmail = "Remote-Email"
	}
	if cfg.OIDCScopes == "" {
		cfg.OIDCScopes = "openid profile email"
	}
	return cfg
}

func (s *Service) SaveSSOConfig(ctx context.Context, cfg SSOConfig) error {
	secret := strings.TrimSpace(cfg.OIDCSecret)
	cfg.OIDCSecret = ""
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err := s.store.SetSetting(ctx, "sso_config", string(b), false); err != nil {
		return err
	}
	if secret != "" && !crypto.IsMasked(secret) {
		enc, err := s.cipher.EncryptString(secret)
		if err != nil {
			return err
		}
		if err := s.store.SetSetting(ctx, "sso_oidc_secret", enc, true); err != nil {
			return err
		}
	}
	return nil
}

// GetMetricsAuthConfig loads /metrics auth settings from DB (falling back to env defaults).
func (s *Service) GetMetricsAuthConfig(ctx context.Context) MetricsAuthConfig {
	cfg := s.defaultMet
	if st, ok, err := s.store.GetSetting(ctx, "metrics_auth_mode"); err == nil && ok && st.ValueText != "" {
		cfg.Mode = strings.ToLower(strings.TrimSpace(st.ValueText))
	}
	if st, ok, err := s.store.GetSetting(ctx, "metrics_bearer_token"); err == nil && ok && st.ValueText != "" {
		if plain, err := s.cipher.DecryptString(st.ValueText); err == nil {
			cfg.BearerToken = plain
		}
	}
	if cfg.Mode != "bearer" {
		cfg.Mode = "none"
	}
	return cfg
}

func (s *Service) SaveMetricsAuthConfig(ctx context.Context, mode, bearerToken string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "bearer" {
		mode = "none"
	}
	if err := s.store.SetSetting(ctx, "metrics_auth_mode", mode, false); err != nil {
		return err
	}
	token := strings.TrimSpace(bearerToken)
	if token != "" && !crypto.IsMasked(token) {
		enc, err := s.cipher.EncryptString(token)
		if err != nil {
			return err
		}
		if err := s.store.SetSetting(ctx, "metrics_bearer_token", enc, true); err != nil {
			return err
		}
	}
	return nil
}

// ResolveOrProvisionSSOUser finds an existing user or creates one for SSO logins.
func (s *Service) ResolveOrProvisionSSOUser(ctx context.Context, username, email, provider string) (*db.User, error) {
	u, err := s.store.GetUserByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	if u != nil {
		return u, nil
	}
	nu := &db.User{
		Username:     username,
		Email:        email,
		Role:         "admin",
		AuthProvider: provider,
	}
	if err := s.store.CreateUser(ctx, nu); err != nil {
		return nil, err
	}
	return nu, nil
}

func isTrustedRemote(remoteAddr, trustedCSV string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	for _, entry := range strings.Split(trustedCSV, ",") {
		cidr := strings.TrimSpace(entry)
		if cidr == "" {
			continue
		}
		if !strings.Contains(cidr, "/") {
			if ip2 := net.ParseIP(cidr); ip2 != nil && ip2.Equal(ip) {
				return true
			}
			continue
		}
		_, network, err := net.ParseCIDR(cidr)
		if err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

// AuthenticateRequest resolves the user from API Token, Session Cookie, or Trusted-Proxy SSO Header.
func (s *Service) AuthenticateRequest(r *http.Request) (*db.User, string) {
	ctx := r.Context()

	// 1. Personal API Token (Authorization: Bearer rtb_... or X-API-Key)
	rawToken := ""
	authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
		cand := strings.TrimSpace(authHdr[7:])
		if strings.HasPrefix(cand, APITokenPrefix) {
			rawToken = cand
		}
	}
	if rawToken == "" {
		if xk := strings.TrimSpace(r.Header.Get("X-API-Key")); strings.HasPrefix(xk, APITokenPrefix) {
			rawToken = xk
		}
	}
	if rawToken != "" {
		if u, tid, err := s.store.LookupAPITokenUser(ctx, HashToken(rawToken)); err == nil && u != nil {
			go func() {
				_ = s.store.TouchAPIToken(context.Background(), tid)
			}()
			return u, "api_token"
		}
		return nil, ""
	}

	// 2. Session Cookie
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		if u, err := s.store.GetSessionUser(ctx, HashToken(c.Value)); err == nil && u != nil {
			return u, "session"
		}
	}

	// 3. Trusted Proxy SSO Header (Authentik / Authelia ForwardAuth)
	ssoCfg := s.GetSSOConfig(ctx)
	if ssoCfg.Mode == "header" && isTrustedRemote(r.RemoteAddr, ssoCfg.TrustedProxies) {
		userHdr := strings.TrimSpace(r.Header.Get(ssoCfg.HeaderUser))
		if userHdr != "" {
			emailHdr := strings.TrimSpace(r.Header.Get(ssoCfg.HeaderEmail))
			if u, err := s.ResolveOrProvisionSSOUser(ctx, userHdr, emailHdr, "sso_header"); err == nil && u != nil {
				return u, "sso_header"
			}
		}
	}
	return nil, ""
}

// RequireAuth protects API routes.
func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, via := s.AuthenticateRequest(r)
		if u == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		ctx := context.WithValue(r.Context(), ctxUserKey, u)
		ctx = context.WithValue(ctx, ctxViaKey, via)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireSameOrigin enforces CSRF protection on state-changing browser requests while exempting API tokens.
func RequireSameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			next.ServeHTTP(w, r)
			return
		}
		if AuthViaFromContext(r.Context()) == "api_token" {
			next.ServeHTTP(w, r)
			return
		}
		reject := func() {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"cross-site request blocked"}`))
		}
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
			reject()
			return
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) {
				reject()
				return
			}
		} else if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" {
			u, err := url.Parse(referer)
			if err != nil || !strings.EqualFold(u.Host, r.Host) {
				reject()
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// MetricsAuth protects /metrics with optional constant-time Bearer Token check.
func (s *Service) MetricsAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.GetMetricsAuthConfig(r.Context())
		if cfg.Mode == "bearer" && cfg.BearerToken != "" {
			authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
			const prefix = "Bearer "
			if len(authHdr) < len(prefix) || !strings.EqualFold(authHdr[:len(prefix)], prefix) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			provided := strings.TrimSpace(authHdr[len(prefix):])
			if subtle.ConstantTimeCompare([]byte(provided), []byte(cfg.BearerToken)) != 1 {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
