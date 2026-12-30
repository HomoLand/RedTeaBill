package api

import (
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/buildinfo"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

var authSetupMu sync.Mutex

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	needsSetup, err := s.Auth.NeedsSetup(ctx)
	if err != nil {
		writeInternalError(w, "check setup status failed", err)
		return
	}
	user, via, ssoErr := s.Auth.AuthenticateRequestDetail(r)
	sso := s.Auth.GetSSOConfig(ctx)
	baseCur := s.BaseCurDefault
	if baseCur == "" {
		baseCur = "CNY"
	}
	acctCur := baseCur
	if acctCur == "RTB" {
		acctCur = "CNY"
	}
	var userOut any
	var aiCaps map[string]bool
	rtbScale := "auto"
	if user != nil {
		baseCur = s.GetDisplayCurrency(ctx, user.ID)
		acctCur = s.GetAccountingCurrency(ctx, user.ID)
		rtbScale = s.GetRedTeaUnitScale(ctx, user.ID)
		userOut = toUserView(*user)
		cfg := s.GetLLMConfig(ctx, user.ID)
		ready := cfg.IsReady()
		aiCaps = map[string]bool{
			"ready":             ready,
			"smart_entry":       ready && cfg.SmartEntryEnabled,
			"vision":            ready && cfg.SmartEntryEnabled && cfg.SupportsVision,
			"insights":          ready && cfg.InsightsEnabled,
			"digest":            ready && cfg.DigestEnabled,
			"renewal_advice":    ready && cfg.RenewalAdviceEnabled,
			"promql_assist":     ready && cfg.PromQLAssistEnabled,
			"qa":                ready && cfg.QAEnabled,
			"assistant":         ready && cfg.QAEnabled,
			"what_if":           ready,
			"alert_attribution": ready && cfg.AlertAttributionEnabled,
		}
	}
	resp := map[string]any{
		"setup_required":      needsSetup,
		"authenticated":       user != nil,
		"auth_via":            via,
		"user":                userOut,
		"sso_mode":            sso.Mode,
		"sso_name":            sso.DisplayName,
		"base_currency":       baseCur,
		"display_currency":    baseCur,
		"accounting_currency": acctCur,
		"redtea_unit_scale":   rtbScale,
		"app":                 buildinfo.Current(),
	}
	if aiCaps != nil {
		resp["ai"] = aiCaps
	}
	if ssoErr != "" {
		resp["sso_error"] = ssoErr
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	authSetupMu.Lock()
	defer authSetupMu.Unlock()
	ctx := r.Context()
	needsSetup, err := s.Auth.NeedsSetup(ctx)
	if err != nil {
		writeInternalError(w, "check setup status failed", err)
		return
	}
	if !needsSetup {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "already initialized"})
		return
	}
	var req struct {
		Username     string `json:"username"`
		Email        string `json:"email"`
		Password     string `json:"password"`
		BaseCurrency string `json:"base_currency"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "username is required"})
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	u := &db.User{
		Username:     req.Username,
		Email:        strings.TrimSpace(req.Email),
		PasswordHash: hash,
		Role:         "admin",
		AuthProvider: "local",
		Enabled:      true,
	}
	if err := s.Store.CreateUser(ctx, u); err != nil {
		writeInternalError(w, "create initial admin failed", err)
		return
	}
	if cur := strings.ToUpper(strings.TrimSpace(req.BaseCurrency)); isValidCurrencyCode(cur) {
		_ = s.Store.SetUserSetting(ctx, u.ID, "display_currency", cur, false)
		_ = s.Store.SetUserSetting(ctx, u.ID, "base_currency", cur, false)
		if cur != "RTB" {
			_ = s.Store.SetUserSetting(ctx, u.ID, "accounting_currency", cur, false)
		}
	}
	if err := s.Auth.IssueSession(ctx, u.ID, r, w); err != nil {
		writeInternalError(w, "issue setup session failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": toUserView(*u)})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	u, err := s.Store.GetUserByUsername(ctx, strings.TrimSpace(req.Username))
	if err != nil {
		writeInternalError(w, "lookup user failed", err)
		return
	}
	if u == nil || !strings.EqualFold(u.AuthProvider, "local") || u.PasswordHash == "" {
		_ = auth.VerifyPassword(auth.DummyPasswordHash(), req.Password)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid username or password"})
		return
	}
	if !auth.VerifyPassword(u.PasswordHash, req.Password) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid username or password"})
		return
	}
	if !u.Enabled {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "account is disabled"})
		return
	}
	if err := s.Auth.IssueSession(ctx, u.ID, r, w); err != nil {
		writeInternalError(w, "issue login session failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": toUserView(*u)})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.Auth.ClearSession(r.Context(), r, w)
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var userOut any
	if u != nil {
		userOut = toUserView(*u)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":     userOut,
		"auth_via": auth.AuthViaFromContext(r.Context()),
	})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := auth.UserFromContext(ctx)
	via := auth.AuthViaFromContext(ctx)
	if !strings.EqualFold(u.AuthProvider, "local") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "password login is managed by your SSO provider"})
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if u.PasswordHash == "" && via != "session" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "setting a local password requires an interactive browser session"})
		return
	}
	if u.PasswordHash != "" && !auth.VerifyPassword(u.PasswordHash, req.CurrentPassword) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "current password incorrect"})
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Store.UpdateUserPassword(ctx, u.ID, hash); err != nil {
		writeInternalError(w, "update user password failed", err)
		return
	}
	if err := s.Store.DeleteUserSessions(ctx, u.ID); err != nil {
		writeInternalError(w, "revoke user sessions failed", err)
		return
	}
	if via == "session" {
		if err := s.Auth.IssueSession(ctx, u.ID, r, w); err != nil {
			writeInternalError(w, "re-issue session failed", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	tokens, err := s.Store.ListAPITokens(r.Context(), u.ID)
	if err != nil {
		writeInternalError(w, "list api tokens failed", err)
		return
	}
	if tokens == nil {
		tokens = []db.APIToken{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": tokens})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var req struct {
		Name      string `json:"name"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	plain, meta, err := s.Auth.CreateAPIToken(r.Context(), u.ID, req.Name, req.ExpiresAt)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidExpiry) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeInternalError(w, "create api token failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": plain, "item": meta})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id := chi.URLParam(r, "id")
	revoked, err := s.Store.RevokeAPIToken(r.Context(), u.ID, id)
	if err != nil {
		writeInternalError(w, "revoke api token failed", err)
		return
	}
	if !revoked {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "token not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}
