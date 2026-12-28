package api

import (
	"log/slog"
	"net/http"
	"net/mail"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

func isValidEmail(email string) bool {
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return false
	}
	parts := strings.SplitN(email, "@", 2)
	return len(parts) == 2 && parts[0] != "" && strings.Contains(parts[1], ".")
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "23505")
}

type userView struct {
	db.User
	HasPassword bool `json:"has_password"`
}

func toUserView(u db.User) userView {
	return userView{
		User:        u,
		HasPassword: u.PasswordHash != "",
	}
}

func normalizeAuthProvider(p string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", "local":
		return "local", true
	case "oidc":
		return "oidc", true
	case "sso_header":
		return "sso_header", true
	default:
		return "", false
	}
}

func normalizeRole(r string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "", "user":
		return "user", true
	case "admin":
		return "admin", true
	default:
		return "", false
	}
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		writeInternalError(w, "list users failed", err)
		return
	}
	out := make([]userView, 0, len(users))
	for _, u := range users {
		out = append(out, toUserView(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Username     string `json:"username"`
		Email        string `json:"email"`
		Password     string `json:"password"`
		Role         string `json:"role"`
		AuthProvider string `json:"auth_provider"`
		Enabled      *bool  `json:"enabled"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" || len(username) > 64 || strings.ContainsAny(username, " \t\r\n") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "username must be 1-64 non-whitespace characters"})
		return
	}
	email := strings.TrimSpace(req.Email)
	if email != "" && !isValidEmail(email) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid email address"})
		return
	}
	role, ok := normalizeRole(req.Role)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "role must be admin or user"})
		return
	}
	provider, ok := normalizeAuthProvider(req.AuthProvider)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "auth_provider must be local, oidc, or sso_header"})
		return
	}
	if existing, err := s.Store.GetUserByUsername(ctx, username); err != nil {
		writeInternalError(w, "lookup username failed", err)
		return
	} else if existing != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "username already exists"})
		return
	}
	if email != "" {
		if existing, err := s.Store.GetUserByEmail(ctx, email); err != nil {
			writeInternalError(w, "lookup email failed", err)
			return
		} else if existing != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "email already in use"})
			return
		}
	}
	var pwHash string
	if provider != "local" {
		if req.Password != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "SSO accounts cannot have a local password"})
			return
		}
	} else {
		if strings.TrimSpace(req.Password) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password is required for local accounts"})
			return
		}
		var err error
		pwHash, err = auth.HashPassword(req.Password)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	u := &db.User{
		Username:     username,
		Email:        email,
		PasswordHash: pwHash,
		Role:         role,
		AuthProvider: provider,
		Enabled:      enabled,
	}
	if err := s.Store.CreateUser(ctx, u); err != nil {
		if isUniqueConstraintError(err) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "username or email already exists"})
			return
		}
		writeInternalError(w, "create user failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": toUserView(*u)})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	current := auth.UserFromContext(ctx)
	id := chi.URLParam(r, "id")
	target, err := s.Store.GetUserByID(ctx, id)
	if err != nil {
		writeInternalError(w, "get user failed", err)
		return
	}
	if target == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	var req struct {
		Email        *string `json:"email"`
		Role         *string `json:"role"`
		AuthProvider *string `json:"auth_provider"`
		Enabled      *bool   `json:"enabled"`
		Password     *string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.Email != nil {
		email := strings.TrimSpace(*req.Email)
		if email != "" && !isValidEmail(email) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid email address"})
			return
		}
		if email != "" {
			other, err := s.Store.GetUserByEmail(ctx, email)
			if err != nil {
				writeInternalError(w, "lookup email failed", err)
				return
			}
			if other != nil && other.ID != target.ID {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "email already in use"})
				return
			}
		}
		target.Email = email
	}
	newRole := target.Role
	if req.Role != nil {
		rNorm, ok := normalizeRole(*req.Role)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "role must be admin or user"})
			return
		}
		newRole = rNorm
	}
	newEnabled := target.Enabled
	if req.Enabled != nil {
		newEnabled = *req.Enabled
	}
	if current != nil && target.ID == current.ID {
		if !newEnabled {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot disable your own account"})
			return
		}
		if newRole != "admin" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot remove admin role from your own account"})
			return
		}
	}
	if target.Role == "admin" && target.Enabled && (newRole != "admin" || !newEnabled) {
		admins, err := s.Store.CountEnabledAdmins(ctx)
		if err != nil {
			writeInternalError(w, "count enabled admins failed", err)
			return
		}
		if admins <= 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot disable or demote the last active admin"})
			return
		}
	}
	target.Role = newRole
	target.Enabled = newEnabled

	prevProvider := target.AuthProvider
	if req.AuthProvider != nil {
		prov, ok := normalizeAuthProvider(*req.AuthProvider)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "auth_provider must be local, oidc, or sso_header"})
			return
		}
		target.AuthProvider = prov
	}
	var newPwHash string
	if req.Password != nil && *req.Password != "" {
		if target.AuthProvider != "local" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "SSO accounts cannot have a local password"})
			return
		}
		hash, err := auth.HashPassword(*req.Password)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		newPwHash = hash
	}
	if target.AuthProvider == "local" && target.PasswordHash == "" && newPwHash == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password is required when switching to local auth"})
		return
	}
	switchedToSSO := prevProvider == "local" && target.AuthProvider != "local"
	if err := s.Store.UpdateUser(ctx, target); err != nil {
		if isUniqueConstraintError(err) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "email already in use"})
			return
		}
		writeInternalError(w, "update user failed", err)
		return
	}
	if switchedToSSO {
		if err := s.Store.UpdateUserPassword(ctx, target.ID, ""); err != nil {
			writeInternalError(w, "clear user password failed", err)
			return
		}
		target.PasswordHash = ""
		if err := s.Store.DeleteUserSessions(ctx, target.ID); err != nil {
			slog.Warn("revoke user sessions after switching to SSO failed", "user_id", target.ID, "err", err)
		}
	} else if newPwHash != "" {
		if err := s.Store.UpdateUserPassword(ctx, target.ID, newPwHash); err != nil {
			writeInternalError(w, "update user password failed", err)
			return
		}
		target.PasswordHash = newPwHash
		if err := s.Store.DeleteUserSessions(ctx, target.ID); err != nil {
			slog.Warn("revoke user sessions after password reset failed", "user_id", target.ID, "err", err)
		}
	}
	if !target.Enabled {
		if err := s.Store.DeleteUserSessions(ctx, target.ID); err != nil {
			slog.Warn("revoke disabled user sessions failed", "user_id", target.ID, "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": toUserView(*target)})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	current := auth.UserFromContext(ctx)
	id := chi.URLParam(r, "id")
	if current != nil && id == current.ID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot delete your own account"})
		return
	}
	target, err := s.Store.GetUserByID(ctx, id)
	if err != nil {
		writeInternalError(w, "get user failed", err)
		return
	}
	if target == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	if target.Role == "admin" && target.Enabled {
		admins, err := s.Store.CountEnabledAdmins(ctx)
		if err != nil {
			writeInternalError(w, "count enabled admins failed", err)
			return
		}
		if admins <= 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot delete the last active admin"})
			return
		}
	}
	if err := s.Store.DeleteUser(ctx, id); err != nil {
		writeInternalError(w, "delete user failed", err)
		return
	}
	s.clearUserElecState(id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}
