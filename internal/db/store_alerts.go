package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// --- Notification Channels & Alert Rules/Logs ---

func (d *DB) ListNotificationChannels(ctx context.Context, userID string) ([]NotificationChannel, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, name, type, enabled, config_json, secrets_enc,
		last_test_at, last_test_status, last_test_error, created_at, updated_at
		FROM notification_channels WHERE user_id = ? ORDER BY created_at ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []NotificationChannel
	for rows.Next() {
		var c NotificationChannel
		var en int
		if err := rows.Scan(&c.ID, &c.UserID, &c.Name, &c.Type, &en, &c.ConfigJSON, &c.SecretsEnc,
			&c.LastTestAt, &c.LastTestStatus, &c.LastTestError, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.Enabled = intToBool(en)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) GetNotificationChannel(ctx context.Context, userID, id string) (*NotificationChannel, error) {
	var c NotificationChannel
	var en int
	err := d.QueryRow(ctx, `SELECT id, user_id, name, type, enabled, config_json, secrets_enc,
		last_test_at, last_test_status, last_test_error, created_at, updated_at
		FROM notification_channels WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&c.ID, &c.UserID, &c.Name, &c.Type, &en, &c.ConfigJSON, &c.SecretsEnc,
			&c.LastTestAt, &c.LastTestStatus, &c.LastTestError, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.Enabled = intToBool(en)
	return &c, nil
}

func (d *DB) CreateNotificationChannel(ctx context.Context, c *NotificationChannel) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	if c.ConfigJSON == "" {
		c.ConfigJSON = "{}"
	}
	now := NowRFC3339()
	c.CreatedAt = now
	c.UpdatedAt = now
	_, err := d.Exec(ctx, `INSERT INTO notification_channels
		(id, user_id, name, type, enabled, config_json, secrets_enc, last_test_at, last_test_status, last_test_error, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, '', '', '', ?, ?)`,
		c.ID, c.UserID, c.Name, c.Type, boolToInt(c.Enabled), c.ConfigJSON, c.SecretsEnc, c.CreatedAt, c.UpdatedAt)
	return err
}

func (d *DB) UpdateNotificationChannel(ctx context.Context, c *NotificationChannel) error {
	if c.ConfigJSON == "" {
		c.ConfigJSON = "{}"
	}
	c.UpdatedAt = NowRFC3339()
	_, err := d.Exec(ctx, `UPDATE notification_channels SET name = ?, type = ?, enabled = ?, config_json = ?, secrets_enc = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		c.Name, c.Type, boolToInt(c.Enabled), c.ConfigJSON, c.SecretsEnc, c.UpdatedAt, c.ID, c.UserID)
	return err
}

func (d *DB) UpdateNotificationChannelTest(ctx context.Context, userID, id, status, errMsg string) error {
	now := NowRFC3339()
	_, err := d.Exec(ctx, `UPDATE notification_channels SET last_test_at = ?, last_test_status = ?, last_test_error = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		now, status, errMsg, now, id, userID)
	return err
}

func (d *DB) DeleteNotificationChannel(ctx context.Context, userID, id string) (bool, error) {
	res, err := d.Exec(ctx, `DELETE FROM notification_channels WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (d *DB) ListAlertRules(ctx context.Context, userID string) ([]AlertRule, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, rule_type, enabled, threshold_json, updated_at FROM alert_rules WHERE user_id = ? ORDER BY rule_type ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AlertRule
	for rows.Next() {
		var r AlertRule
		var en int
		if err := rows.Scan(&r.ID, &r.UserID, &r.RuleType, &en, &r.ThresholdJSON, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Enabled = intToBool(en)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) UpsertAlertRule(ctx context.Context, userID, ruleType string, enabled bool, thresholdJSON string) error {
	if thresholdJSON == "" {
		thresholdJSON = "{}"
	}
	now := NowRFC3339()
	_, err := d.Exec(ctx, `INSERT INTO alert_rules (id, user_id, rule_type, enabled, threshold_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, rule_type) DO UPDATE SET enabled = excluded.enabled, threshold_json = excluded.threshold_json, updated_at = excluded.updated_at`,
		uuid.NewString(), userID, ruleType, boolToInt(enabled), thresholdJSON, now)
	return err
}

func (d *DB) HasAlertLogToday(ctx context.Context, userID, ruleType, entityKey, dedupDate, channelID string) (bool, error) {
	var n int
	err := d.QueryRow(ctx, `SELECT COUNT(*) FROM alert_logs WHERE user_id = ? AND rule_type = ? AND entity_key = ? AND dedup_date = ? AND channel_id = ?`,
		userID, ruleType, entityKey, dedupDate, channelID).Scan(&n)
	return n > 0, err
}

func (d *DB) InsertAlertLog(ctx context.Context, l *AlertLog) error {
	if l.ID == "" {
		l.ID = uuid.NewString()
	}
	if l.CreatedAt == "" {
		l.CreatedAt = NowRFC3339()
	}
	_, err := d.Exec(ctx, `INSERT INTO alert_logs
		(id, user_id, rule_type, entity_key, dedup_date, severity, title, message, channel_id, status, error_text, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, rule_type, entity_key, dedup_date, channel_id) DO NOTHING`,
		l.ID, l.UserID, l.RuleType, l.EntityKey, l.DedupDate, l.Severity, l.Title, l.Message, l.ChannelID, l.Status, l.ErrorText, l.CreatedAt)
	return err
}

func (d *DB) ListAlertLogs(ctx context.Context, userID string, limit int) ([]AlertLog, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.Query(ctx, fmt.Sprintf(`SELECT id, user_id, rule_type, entity_key, dedup_date, severity, title, message, channel_id, status, error_text, created_at
		FROM alert_logs WHERE user_id = ? ORDER BY created_at DESC LIMIT %d`, limit), userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AlertLog
	for rows.Next() {
		var l AlertLog
		if err := rows.Scan(&l.ID, &l.UserID, &l.RuleType, &l.EntityKey, &l.DedupDate, &l.Severity, &l.Title, &l.Message, &l.ChannelID, &l.Status, &l.ErrorText, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// PruneOldAlertLogs deletes alert log rows created before cutoffRFC3339.
func (d *DB) PruneOldAlertLogs(ctx context.Context, cutoffRFC3339 string) error {
	_, err := d.Exec(ctx, `DELETE FROM alert_logs WHERE created_at < ?`, cutoffRFC3339)
	return err
}
