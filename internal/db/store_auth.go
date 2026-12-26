package db

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func intToBool(i int) bool {
	return i != 0
}

// --- Settings ---

func (d *DB) GetSetting(ctx context.Context, key string) (Setting, bool, error) {
	var s Setting
	var isSec int
	err := d.QueryRow(ctx, `SELECT key, value_text, is_secret, updated_at FROM settings WHERE key = ?`, key).
		Scan(&s.Key, &s.ValueText, &isSec, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	s.IsSecret = intToBool(isSec)
	return s, true, nil
}

func (d *DB) SetSetting(ctx context.Context, key, value string, isSecret bool) error {
	now := NowRFC3339()
	_, err := d.Exec(ctx, `INSERT INTO settings (key, value_text, is_secret, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value_text = excluded.value_text, is_secret = excluded.is_secret, updated_at = excluded.updated_at`,
		key, value, boolToInt(isSecret), now)
	return err
}

// --- Users & Sessions ---

func (d *DB) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := d.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (d *DB) CreateUser(ctx context.Context, u *User) error {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	now := NowRFC3339()
	u.CreatedAt = now
	u.UpdatedAt = now
	if u.Role == "" {
		u.Role = "admin"
	}
	if u.AuthProvider == "" {
		u.AuthProvider = "local"
	}
	_, err := d.Exec(ctx, `INSERT INTO users (id, username, email, password_hash, role, auth_provider, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.Email, u.PasswordHash, u.Role, u.AuthProvider, u.CreatedAt, u.UpdatedAt)
	return err
}

func (d *DB) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	err := d.QueryRow(ctx, `SELECT id, username, email, password_hash, role, auth_provider, created_at, updated_at
		FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.AuthProvider, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (d *DB) GetUserByID(ctx context.Context, id string) (*User, error) {
	var u User
	err := d.QueryRow(ctx, `SELECT id, username, email, password_hash, role, auth_provider, created_at, updated_at
		FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.AuthProvider, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (d *DB) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	_, err := d.Exec(ctx, `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`,
		passwordHash, NowRFC3339(), userID)
	return err
}

func (d *DB) CreateSession(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error {
	_, err := d.Exec(ctx, `INSERT INTO sessions (id, user_id, token_hash, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		uuid.NewString(), userID, tokenHash, expiresAt.UTC().Format(time.RFC3339), NowRFC3339())
	return err
}

func (d *DB) GetSessionUser(ctx context.Context, tokenHash string) (*User, error) {
	var u User
	var expStr string
	err := d.QueryRow(ctx, `SELECT u.id, u.username, u.email, u.password_hash, u.role, u.auth_provider, u.created_at, u.updated_at, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?`, tokenHash).
		Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.AuthProvider, &u.CreatedAt, &u.UpdatedAt, &expStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil || time.Now().UTC().After(exp) {
		_, _ = d.Exec(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
		return nil, nil
	}
	return &u, nil
}

func (d *DB) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := d.Exec(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (d *DB) DeleteUserSessions(ctx context.Context, userID string) error {
	_, err := d.Exec(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

func (d *DB) PruneExpiredSessions(ctx context.Context) error {
	_, err := d.Exec(ctx, `DELETE FROM sessions WHERE expires_at < ?`, NowRFC3339())
	return err
}

// --- Personal API Tokens ---

func (d *DB) CreateAPIToken(ctx context.Context, t *APIToken) error {
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	t.CreatedAt = NowRFC3339()
	_, err := d.Exec(ctx, `INSERT INTO api_tokens (id, user_id, name, token_prefix, token_hash, last_used_at, expires_at, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?, '', ?, '', ?)`,
		t.ID, t.UserID, t.Name, t.TokenPrefix, t.TokenHash, t.ExpiresAt, t.CreatedAt)
	return err
}

func (d *DB) ListAPITokens(ctx context.Context, userID string) ([]APIToken, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, name, token_prefix, last_used_at, expires_at, revoked_at, created_at
		FROM api_tokens WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []APIToken
	for rows.Next() {
		var t APIToken
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenPrefix, &t.LastUsedAt, &t.ExpiresAt, &t.RevokedAt, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) LookupAPITokenUser(ctx context.Context, tokenHash string) (*User, string, error) {
	var u User
	var tokenID, expiresAt, revokedAt string
	err := d.QueryRow(ctx, `SELECT u.id, u.username, u.email, u.password_hash, u.role, u.auth_provider, u.created_at, u.updated_at, t.id, t.expires_at, t.revoked_at
		FROM api_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = ?`, tokenHash).
		Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.AuthProvider, &u.CreatedAt, &u.UpdatedAt, &tokenID, &expiresAt, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	if revokedAt != "" {
		return nil, "", nil
	}
	if expiresAt != "" {
		exp, err := time.Parse(time.RFC3339, expiresAt)
		if err != nil || time.Now().UTC().After(exp) {
			return nil, "", nil
		}
	}
	return &u, tokenID, nil
}

func (d *DB) TouchAPIToken(ctx context.Context, tokenID string) error {
	_, err := d.Exec(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, NowRFC3339(), tokenID)
	return err
}

func (d *DB) RevokeAPIToken(ctx context.Context, userID, tokenID string) (bool, error) {
	res, err := d.Exec(ctx, `UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND user_id = ?`, NowRFC3339(), tokenID, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
