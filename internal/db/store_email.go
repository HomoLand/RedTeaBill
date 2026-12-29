package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
)

func (d *DB) ListEmailInboxes(ctx context.Context, userID string) ([]EmailInbox, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, name, host, port, use_tls, starttls, username, secrets_enc,
		folder, sender_filter, lookback_days, sync_interval_minutes, enabled, last_uid, last_sync_at, last_status, last_error, created_at, updated_at
		FROM email_inboxes WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]EmailInbox, 0)
	for rows.Next() {
		var it EmailInbox
		var tlsInt, stlsInt, enInt int
		var uid int64
		if err := rows.Scan(
			&it.ID, &it.UserID, &it.Name, &it.Host, &it.Port, &tlsInt, &stlsInt, &it.Username, &it.SecretsEnc,
			&it.Folder, &it.SenderFilter, &it.LookbackDays, &it.SyncIntervalMinutes, &enInt, &uid,
			&it.LastSyncAt, &it.LastStatus, &it.LastError, &it.CreatedAt, &it.UpdatedAt,
		); err != nil {
			return nil, err
		}
		it.UseTLS = intToBool(tlsInt)
		it.StartTLS = intToBool(stlsInt)
		it.Enabled = intToBool(enInt)
		if uid > 0 {
			it.LastUID = uint32(uid)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (d *DB) GetEmailInbox(ctx context.Context, userID, id string) (*EmailInbox, error) {
	var it EmailInbox
	var tlsInt, stlsInt, enInt int
	var uid int64
	err := d.QueryRow(ctx, `SELECT id, user_id, name, host, port, use_tls, starttls, username, secrets_enc,
		folder, sender_filter, lookback_days, sync_interval_minutes, enabled, last_uid, last_sync_at, last_status, last_error, created_at, updated_at
		FROM email_inboxes WHERE id = ? AND user_id = ?`, id, userID).Scan(
		&it.ID, &it.UserID, &it.Name, &it.Host, &it.Port, &tlsInt, &stlsInt, &it.Username, &it.SecretsEnc,
		&it.Folder, &it.SenderFilter, &it.LookbackDays, &it.SyncIntervalMinutes, &enInt, &uid,
		&it.LastSyncAt, &it.LastStatus, &it.LastError, &it.CreatedAt, &it.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	it.UseTLS = intToBool(tlsInt)
	it.StartTLS = intToBool(stlsInt)
	it.Enabled = intToBool(enInt)
	if uid > 0 {
		it.LastUID = uint32(uid)
	}
	return &it, nil
}

func (d *DB) CreateEmailInbox(ctx context.Context, it *EmailInbox) error {
	if it.ID == "" {
		it.ID = uuid.NewString()
	}
	if it.Port <= 0 {
		it.Port = 993
	}
	if strings.TrimSpace(it.Folder) == "" {
		it.Folder = "INBOX"
	}
	if it.LookbackDays <= 0 {
		it.LookbackDays = 7
	}
	if it.SyncIntervalMinutes <= 0 {
		it.SyncIntervalMinutes = 30
	}
	if strings.TrimSpace(it.LastStatus) == "" {
		it.LastStatus = "pending"
	}
	now := NowRFC3339()
	if it.CreatedAt == "" {
		it.CreatedAt = now
	}
	it.UpdatedAt = now
	_, err := d.Exec(ctx, `INSERT INTO email_inboxes (
		id, user_id, name, host, port, use_tls, starttls, username, secrets_enc,
		folder, sender_filter, lookback_days, sync_interval_minutes, enabled, last_uid,
		last_sync_at, last_status, last_error, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		it.ID, it.UserID, it.Name, it.Host, it.Port, boolToInt(it.UseTLS), boolToInt(it.StartTLS),
		it.Username, it.SecretsEnc, it.Folder, it.SenderFilter, it.LookbackDays, it.SyncIntervalMinutes,
		boolToInt(it.Enabled), int64(it.LastUID), it.LastSyncAt, it.LastStatus, it.LastError, it.CreatedAt, it.UpdatedAt,
	)
	return err
}

func (d *DB) UpdateEmailInbox(ctx context.Context, it *EmailInbox) error {
	it.UpdatedAt = NowRFC3339()
	if it.Port <= 0 {
		it.Port = 993
	}
	if strings.TrimSpace(it.Folder) == "" {
		it.Folder = "INBOX"
	}
	if it.LookbackDays <= 0 {
		it.LookbackDays = 7
	}
	if it.SyncIntervalMinutes <= 0 {
		it.SyncIntervalMinutes = 30
	}
	_, err := d.Exec(ctx, `UPDATE email_inboxes SET
		name = ?, host = ?, port = ?, use_tls = ?, starttls = ?, username = ?, secrets_enc = ?,
		folder = ?, sender_filter = ?, lookback_days = ?, sync_interval_minutes = ?, enabled = ?,
		last_uid = ?, last_sync_at = ?, last_status = ?, last_error = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		it.Name, it.Host, it.Port, boolToInt(it.UseTLS), boolToInt(it.StartTLS), it.Username, it.SecretsEnc,
		it.Folder, it.SenderFilter, it.LookbackDays, it.SyncIntervalMinutes, boolToInt(it.Enabled),
		int64(it.LastUID), it.LastSyncAt, it.LastStatus, it.LastError, it.UpdatedAt, it.ID, it.UserID,
	)
	return err
}

func (d *DB) UpdateEmailInboxSyncState(ctx context.Context, userID, id string, lastUID uint32, syncAt, status, errMsg string) error {
	_, err := d.Exec(ctx, `UPDATE email_inboxes SET last_uid = ?, last_sync_at = ?, last_status = ?, last_error = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		int64(lastUID), syncAt, status, errMsg, NowRFC3339(), id, userID,
	)
	return err
}

func (d *DB) DeleteEmailInbox(ctx context.Context, userID, id string) (bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, d.Rebind(`DELETE FROM email_messages WHERE inbox_id = ? AND user_id = ?`), id, userID); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, d.Rebind(`DELETE FROM email_inboxes WHERE id = ? AND user_id = ?`), id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (d *DB) HasEmailMessage(ctx context.Context, userID, inboxID, messageID string) (bool, error) {
	var cnt int
	err := d.QueryRow(ctx, `SELECT COUNT(*) FROM email_messages WHERE user_id = ? AND inbox_id = ? AND message_id = ?`,
		userID, inboxID, messageID).Scan(&cnt)
	return cnt > 0, err
}

func (d *DB) scanEmailMessageRow(sc interface{ Scan(...any) error }) (EmailMessage, error) {
	var m EmailMessage
	var uid int64
	var notified int
	err := sc.Scan(
		&m.ID, &m.UserID, &m.InboxID, &m.MessageID, &uid, &m.FromAddr, &m.Subject, &m.ReceivedAt,
		&m.Stage, &m.MergeStatus, &m.InvoiceKey, &m.InvoiceNumber, &m.Vendor, &m.Amount, &m.Currency,
		&m.DueDate, &m.PaidDate, &m.MatchedSubscriptionID, &m.DraftID, &notified, &m.Summary, &m.RawExcerpt,
		&m.CreatedAt, &m.UpdatedAt,
	)
	if uid > 0 {
		m.IMAPUID = uint32(uid)
	}
	m.NoticeNotified = intToBool(notified)
	return m, err
}

const emailMessageSelectCols = `id, user_id, inbox_id, message_id, imap_uid, from_addr, subject, received_at,
	stage, merge_status, invoice_key, invoice_number, vendor, amount, currency,
	due_date, paid_date, matched_subscription_id, draft_id, notice_notified, summary, raw_excerpt,
	created_at, updated_at`

func (d *DB) GetEmailMessage(ctx context.Context, userID, id string) (*EmailMessage, error) {
	row := d.QueryRow(ctx, `SELECT `+emailMessageSelectCols+` FROM email_messages WHERE id = ? AND user_id = ?`, id, userID)
	m, err := d.scanEmailMessageRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (d *DB) InsertEmailMessage(ctx context.Context, m *EmailMessage) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	now := NowRFC3339()
	if m.CreatedAt == "" {
		m.CreatedAt = now
	}
	m.UpdatedAt = now
	if strings.TrimSpace(m.Stage) == "" {
		m.Stage = "irrelevant"
	}
	if strings.TrimSpace(m.MergeStatus) == "" {
		m.MergeStatus = "ignored"
	}
	_, err := d.Exec(ctx, `INSERT INTO email_messages (
		id, user_id, inbox_id, message_id, imap_uid, from_addr, subject, received_at,
		stage, merge_status, invoice_key, invoice_number, vendor, amount, currency,
		due_date, paid_date, matched_subscription_id, draft_id, notice_notified, summary, raw_excerpt,
		created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.UserID, m.InboxID, m.MessageID, int64(m.IMAPUID), m.FromAddr, m.Subject, m.ReceivedAt,
		m.Stage, m.MergeStatus, m.InvoiceKey, m.InvoiceNumber, m.Vendor, m.Amount, m.Currency,
		m.DueDate, m.PaidDate, m.MatchedSubscriptionID, m.DraftID, boolToInt(m.NoticeNotified), m.Summary, m.RawExcerpt,
		m.CreatedAt, m.UpdatedAt,
	)
	return err
}

func (d *DB) UpdateEmailMessage(ctx context.Context, m *EmailMessage) error {
	m.UpdatedAt = NowRFC3339()
	_, err := d.Exec(ctx, `UPDATE email_messages SET
		stage = ?, merge_status = ?, invoice_key = ?, invoice_number = ?, vendor = ?,
		amount = ?, currency = ?, due_date = ?, paid_date = ?, matched_subscription_id = ?,
		draft_id = ?, notice_notified = ?, summary = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		m.Stage, m.MergeStatus, m.InvoiceKey, m.InvoiceNumber, m.Vendor,
		m.Amount, m.Currency, m.DueDate, m.PaidDate, m.MatchedSubscriptionID,
		m.DraftID, boolToInt(m.NoticeNotified), m.Summary, m.UpdatedAt, m.ID, m.UserID,
	)
	return err
}

func (d *DB) ListEmailMessages(ctx context.Context, userID string, limit int) ([]EmailMessage, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.Query(ctx, `SELECT `+emailMessageSelectCols+` FROM email_messages
		WHERE user_id = ? ORDER BY created_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]EmailMessage, 0)
	for rows.Next() {
		m, err := d.scanEmailMessageRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DB) ListRecentInvoiceThreads(ctx context.Context, userID, sinceISO string, limit int) ([]EmailMessage, error) {
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	rows, err := d.Query(ctx, `SELECT `+emailMessageSelectCols+` FROM email_messages
		WHERE user_id = ? AND stage IN ('notice', 'paid', 'confirmed') AND invoice_key != '' AND created_at >= ?
		ORDER BY created_at DESC LIMIT ?`, userID, sinceISO, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]EmailMessage, 0)
	for rows.Next() {
		m, err := d.scanEmailMessageRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DB) FindEmailMessagesByInvoiceKey(ctx context.Context, userID, invoiceKey string) ([]EmailMessage, error) {
	if strings.TrimSpace(invoiceKey) == "" {
		return nil, nil
	}
	rows, err := d.Query(ctx, `SELECT `+emailMessageSelectCols+` FROM email_messages
		WHERE user_id = ? AND invoice_key = ? ORDER BY created_at ASC`, userID, invoiceKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]EmailMessage, 0)
	for rows.Next() {
		m, err := d.scanEmailMessageRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
