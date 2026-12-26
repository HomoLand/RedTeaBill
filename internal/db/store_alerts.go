package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// --- Notification Channels & Alert Rules/Logs ---

func (d *DB) ListNotificationChannels(ctx context.Context) ([]NotificationChannel, error) {
	rows, err := d.Query(ctx, `SELECT id, name, type, enabled, config_json, secrets_enc,
		last_test_at, last_test_status, last_test_error, created_at, updated_at
		FROM notification_channels ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []NotificationChannel
	for rows.Next() {
		var c NotificationChannel
		var en int
		if err := rows.Scan(&c.ID, &c.Name, &c.Type, &en, &c.ConfigJSON, &c.SecretsEnc,
			&c.LastTestAt, &c.LastTestStatus, &c.LastTestError, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.Enabled = intToBool(en)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) GetNotificationChannel(ctx context.Context, id string) (*NotificationChannel, error) {
	var c NotificationChannel
	var en int
	err := d.QueryRow(ctx, `SELECT id, name, type, enabled, config_json, secrets_enc,
		last_test_at, last_test_status, last_test_error, created_at, updated_at
		FROM notification_channels WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Type, &en, &c.ConfigJSON, &c.SecretsEnc,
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
		(id, name, type, enabled, config_json, secrets_enc, last_test_at, last_test_status, last_test_error, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, '', '', '', ?, ?)`,
		c.ID, c.Name, c.Type, boolToInt(c.Enabled), c.ConfigJSON, c.SecretsEnc, c.CreatedAt, c.UpdatedAt)
	return err
}

func (d *DB) UpdateNotificationChannel(ctx context.Context, c *NotificationChannel) error {
	if c.ConfigJSON == "" {
		c.ConfigJSON = "{}"
	}
	c.UpdatedAt = NowRFC3339()
	_, err := d.Exec(ctx, `UPDATE notification_channels SET name = ?, type = ?, enabled = ?, config_json = ?, secrets_enc = ?, updated_at = ? WHERE id = ?`,
		c.Name, c.Type, boolToInt(c.Enabled), c.ConfigJSON, c.SecretsEnc, c.UpdatedAt, c.ID)
	return err
}

func (d *DB) UpdateNotificationChannelTest(ctx context.Context, id, status, errMsg string) error {
	now := NowRFC3339()
	_, err := d.Exec(ctx, `UPDATE notification_channels SET last_test_at = ?, last_test_status = ?, last_test_error = ?, updated_at = ? WHERE id = ?`,
		now, status, errMsg, now, id)
	return err
}

func (d *DB) DeleteNotificationChannel(ctx context.Context, id string) error {
	_, err := d.Exec(ctx, `DELETE FROM notification_channels WHERE id = ?`, id)
	return err
}

func (d *DB) ListAlertRules(ctx context.Context) ([]AlertRule, error) {
	rows, err := d.Query(ctx, `SELECT id, rule_type, enabled, threshold_json, updated_at FROM alert_rules ORDER BY rule_type ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AlertRule
	for rows.Next() {
		var r AlertRule
		var en int
		if err := rows.Scan(&r.ID, &r.RuleType, &en, &r.ThresholdJSON, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Enabled = intToBool(en)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) UpsertAlertRule(ctx context.Context, ruleType string, enabled bool, thresholdJSON string) error {
	if thresholdJSON == "" {
		thresholdJSON = "{}"
	}
	now := NowRFC3339()
	_, err := d.Exec(ctx, `INSERT INTO alert_rules (id, rule_type, enabled, threshold_json, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (rule_type) DO UPDATE SET enabled = excluded.enabled, threshold_json = excluded.threshold_json, updated_at = excluded.updated_at`,
		uuid.NewString(), ruleType, boolToInt(enabled), thresholdJSON, now)
	return err
}

func (d *DB) HasAlertLogToday(ctx context.Context, ruleType, entityKey, dedupDate, channelID string) (bool, error) {
	var n int
	err := d.QueryRow(ctx, `SELECT COUNT(*) FROM alert_logs WHERE rule_type = ? AND entity_key = ? AND dedup_date = ? AND channel_id = ?`,
		ruleType, entityKey, dedupDate, channelID).Scan(&n)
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
		(id, rule_type, entity_key, dedup_date, severity, title, message, channel_id, status, error_text, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (rule_type, entity_key, dedup_date, channel_id) DO NOTHING`,
		l.ID, l.RuleType, l.EntityKey, l.DedupDate, l.Severity, l.Title, l.Message, l.ChannelID, l.Status, l.ErrorText, l.CreatedAt)
	return err
}

func (d *DB) ListAlertLogs(ctx context.Context, limit int) ([]AlertLog, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.Query(ctx, fmt.Sprintf(`SELECT id, rule_type, entity_key, dedup_date, severity, title, message, channel_id, status, error_text, created_at
		FROM alert_logs ORDER BY created_at DESC LIMIT %d`, limit))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AlertLog
	for rows.Next() {
		var l AlertLog
		if err := rows.Scan(&l.ID, &l.RuleType, &l.EntityKey, &l.DedupDate, &l.Severity, &l.Title, &l.Message, &l.ChannelID, &l.Status, &l.ErrorText, &l.CreatedAt); err != nil {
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
