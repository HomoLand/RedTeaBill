package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// --- Exchange Rates ---

func (d *DB) ListExchangeRates(ctx context.Context) ([]ExchangeRate, error) {
	rows, err := d.Query(ctx, `SELECT currency, rate_to_usd, manual_override, is_override, updated_at
		FROM exchange_rates ORDER BY currency ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ExchangeRate
	for rows.Next() {
		var r ExchangeRate
		var ov sql.NullFloat64
		var isOv int
		if err := rows.Scan(&r.Currency, &r.RateToUSD, &ov, &isOv, &r.UpdatedAt); err != nil {
			return nil, err
		}
		if ov.Valid {
			v := ov.Float64
			r.ManualOverride = &v
		}
		r.IsOverride = intToBool(isOv)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) UpsertExchangeRate(ctx context.Context, currency string, rateToUSD float64) error {
	now := NowRFC3339()
	_, err := d.Exec(ctx, `INSERT INTO exchange_rates (currency, rate_to_usd, manual_override, is_override, updated_at)
		VALUES (?, ?, NULL, 0, ?)
		ON CONFLICT (currency) DO UPDATE SET rate_to_usd = excluded.rate_to_usd, updated_at = excluded.updated_at`,
		currency, rateToUSD, now)
	return err
}

func (d *DB) SetExchangeRateOverride(ctx context.Context, currency string, override *float64) error {
	now := NowRFC3339()
	if override == nil {
		_, err := d.Exec(ctx, `UPDATE exchange_rates SET manual_override = NULL, is_override = 0, updated_at = ? WHERE currency = ?`,
			now, currency)
		return err
	}
	_, err := d.Exec(ctx, `INSERT INTO exchange_rates (currency, rate_to_usd, manual_override, is_override, updated_at)
		VALUES (?, ?, ?, 1, ?)
		ON CONFLICT (currency) DO UPDATE SET manual_override = excluded.manual_override, is_override = 1, updated_at = excluded.updated_at`,
		currency, *override, *override, now)
	return err
}

// --- Data Sources ---

func (d *DB) ListDataSources(ctx context.Context, userID string) ([]DataSource, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, name, provider, category, enabled, sync_interval_minutes, config_json, secrets_enc,
		last_sync_at, last_status, last_error, consecutive_failures, created_at, updated_at
		FROM data_sources WHERE user_id = ? ORDER BY category, provider, name`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []DataSource
	for rows.Next() {
		var ds DataSource
		var en int
		if err := rows.Scan(&ds.ID, &ds.UserID, &ds.Name, &ds.Provider, &ds.Category, &en, &ds.SyncIntervalMinutes,
			&ds.ConfigJSON, &ds.SecretsEnc, &ds.LastSyncAt, &ds.LastStatus, &ds.LastError,
			&ds.ConsecutiveFailures, &ds.CreatedAt, &ds.UpdatedAt); err != nil {
			return nil, err
		}
		ds.Enabled = intToBool(en)
		out = append(out, ds)
	}
	return out, rows.Err()
}

func (d *DB) GetDataSource(ctx context.Context, userID, id string) (*DataSource, error) {
	var ds DataSource
	var en int
	err := d.QueryRow(ctx, `SELECT id, user_id, name, provider, category, enabled, sync_interval_minutes, config_json, secrets_enc,
		last_sync_at, last_status, last_error, consecutive_failures, created_at, updated_at
		FROM data_sources WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&ds.ID, &ds.UserID, &ds.Name, &ds.Provider, &ds.Category, &en, &ds.SyncIntervalMinutes,
			&ds.ConfigJSON, &ds.SecretsEnc, &ds.LastSyncAt, &ds.LastStatus, &ds.LastError,
			&ds.ConsecutiveFailures, &ds.CreatedAt, &ds.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ds.Enabled = intToBool(en)
	return &ds, nil
}

func (d *DB) CreateDataSource(ctx context.Context, ds *DataSource) error {
	if ds.ID == "" {
		ds.ID = uuid.NewString()
	}
	if ds.ConfigJSON == "" {
		ds.ConfigJSON = "{}"
	}
	if ds.SyncIntervalMinutes <= 0 {
		ds.SyncIntervalMinutes = 60
	}
	now := NowRFC3339()
	ds.CreatedAt = now
	ds.UpdatedAt = now
	ds.LastStatus = "pending"
	_, err := d.Exec(ctx, `INSERT INTO data_sources
		(id, user_id, name, provider, category, enabled, sync_interval_minutes, config_json, secrets_enc,
		last_sync_at, last_status, last_error, consecutive_failures, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', 'pending', '', 0, ?, ?)`,
		ds.ID, ds.UserID, ds.Name, ds.Provider, ds.Category, boolToInt(ds.Enabled), ds.SyncIntervalMinutes,
		ds.ConfigJSON, ds.SecretsEnc, ds.CreatedAt, ds.UpdatedAt)
	return err
}

func (d *DB) UpdateDataSource(ctx context.Context, ds *DataSource) error {
	if ds.ConfigJSON == "" {
		ds.ConfigJSON = "{}"
	}
	if ds.SyncIntervalMinutes <= 0 {
		ds.SyncIntervalMinutes = 60
	}
	ds.UpdatedAt = NowRFC3339()
	_, err := d.Exec(ctx, `UPDATE data_sources SET
		name = ?, provider = ?, category = ?, enabled = ?, sync_interval_minutes = ?,
		config_json = ?, secrets_enc = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		ds.Name, ds.Provider, ds.Category, boolToInt(ds.Enabled), ds.SyncIntervalMinutes,
		ds.ConfigJSON, ds.SecretsEnc, ds.UpdatedAt, ds.ID, ds.UserID)
	return err
}

func (d *DB) UpdateDataSourceSyncResult(ctx context.Context, userID, id, status, errMsg string, failures int) error {
	now := NowRFC3339()
	_, err := d.Exec(ctx, `UPDATE data_sources SET
		last_sync_at = ?, last_status = ?, last_error = ?, consecutive_failures = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`, now, status, errMsg, failures, now, id, userID)
	return err
}

func (d *DB) DeleteDataSource(ctx context.Context, userID, id string) (bool, error) {
	_, _ = d.Exec(ctx, `DELETE FROM cloud_snapshots WHERE source_id = ? AND user_id = ?`, id, userID)
	_, _ = d.Exec(ctx, `DELETE FROM panel_traffic_snapshots WHERE source_id = ? AND user_id = ?`, id, userID)
	_, _ = d.Exec(ctx, `DELETE FROM ai_credit_snapshots WHERE source_id = ? AND user_id = ?`, id, userID)
	_, _ = d.Exec(ctx, `DELETE FROM domain_records WHERE source_id = ? AND user_id = ?`, id, userID)
	res, err := d.Exec(ctx, `DELETE FROM data_sources WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// --- Snapshots ---

func (d *DB) InsertCloudSnapshot(ctx context.Context, s *CloudSnapshot) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.ServicesJSON == "" {
		s.ServicesJSON = "[]"
	}
	if s.ExtraJSON == "" {
		s.ExtraJSON = "{}"
	}
	if s.SyncedAt == "" {
		s.SyncedAt = NowRFC3339()
	}
	_, err := d.Exec(ctx, `INSERT INTO cloud_snapshots
		(id, user_id, source_id, provider, account_name, balance, cash_balance, credit_balance, credits_applied, mtd_spend, currency, services_json, traffic_remaining_gb, traffic_total_gb, extra_json, synced_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.UserID, s.SourceID, s.Provider, s.AccountName, s.Balance, s.CashBalance, s.CreditBalance, s.CreditsApplied, s.MTDSpend, s.Currency,
		s.ServicesJSON, s.TrafficRemainingGB, s.TrafficTotalGB, s.ExtraJSON, s.SyncedAt)
	return err
}

func (d *DB) ListLatestCloudSnapshots(ctx context.Context, userID string) ([]CloudSnapshot, error) {
	rows, err := d.Query(ctx, `SELECT c.id, c.user_id, c.source_id, c.provider, c.account_name, c.balance, c.cash_balance, c.credit_balance, c.credits_applied, c.mtd_spend, c.currency,
		c.services_json, c.traffic_remaining_gb, c.traffic_total_gb, c.extra_json, c.synced_at
		FROM cloud_snapshots c
		INNER JOIN (
			SELECT source_id, MAX(synced_at) AS max_synced FROM cloud_snapshots WHERE user_id = ? GROUP BY source_id
		) latest ON c.source_id = latest.source_id AND c.synced_at = latest.max_synced
		WHERE c.user_id = ?
		ORDER BY c.provider, c.account_name`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]bool{}
	var out []CloudSnapshot
	for rows.Next() {
		var s CloudSnapshot
		if err := rows.Scan(&s.ID, &s.UserID, &s.SourceID, &s.Provider, &s.AccountName, &s.Balance, &s.CashBalance, &s.CreditBalance, &s.CreditsApplied, &s.MTDSpend, &s.Currency,
			&s.ServicesJSON, &s.TrafficRemainingGB, &s.TrafficTotalGB, &s.ExtraJSON, &s.SyncedAt); err != nil {
			return nil, err
		}
		if seen[s.SourceID] {
			continue
		}
		seen[s.SourceID] = true
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListCloudSnapshotsSince returns historical cloud snapshots since cutoffRFC3339 ordered chronologically per source.
func (d *DB) ListCloudSnapshotsSince(ctx context.Context, userID, cutoffRFC3339 string) ([]CloudSnapshot, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, source_id, provider, account_name, balance, cash_balance, credit_balance, credits_applied, mtd_spend, currency,
		services_json, traffic_remaining_gb, traffic_total_gb, extra_json, synced_at
		FROM cloud_snapshots
		WHERE user_id = ? AND synced_at >= ?
		ORDER BY source_id ASC, synced_at ASC`, userID, cutoffRFC3339)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudSnapshot
	for rows.Next() {
		var s CloudSnapshot
		if err := rows.Scan(&s.ID, &s.UserID, &s.SourceID, &s.Provider, &s.AccountName, &s.Balance, &s.CashBalance, &s.CreditBalance, &s.CreditsApplied, &s.MTDSpend, &s.Currency,
			&s.ServicesJSON, &s.TrafficRemainingGB, &s.TrafficTotalGB, &s.ExtraJSON, &s.SyncedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) UpsertDomainRecord(ctx context.Context, r *DomainRecord) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.StatusJSON == "" {
		r.StatusJSON = "[]"
	}
	if r.SyncedAt == "" {
		r.SyncedAt = NowRFC3339()
	}
	_, err := d.Exec(ctx, `INSERT INTO domain_records
		(id, user_id, source_id, domain, registrar, expires_at, auto_renew, status_json, source_type, synced_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, domain) DO UPDATE SET
			source_id = CASE WHEN excluded.source_id != '' THEN excluded.source_id ELSE domain_records.source_id END,
			registrar = CASE
				WHEN excluded.source_type = 'rdap' AND domain_records.source_type != 'rdap' AND domain_records.registrar != '' THEN domain_records.registrar
				WHEN excluded.registrar != '' THEN excluded.registrar
				ELSE domain_records.registrar
			END,
			expires_at = CASE WHEN excluded.expires_at != '' THEN excluded.expires_at ELSE domain_records.expires_at END,
			auto_renew = CASE WHEN excluded.source_type = 'rdap' AND domain_records.source_type != 'rdap' THEN domain_records.auto_renew ELSE excluded.auto_renew END,
			status_json = excluded.status_json,
			source_type = CASE WHEN excluded.source_type = 'rdap' AND domain_records.source_type != 'rdap' THEN domain_records.source_type ELSE excluded.source_type END,
			synced_at = excluded.synced_at`,
		r.ID, r.UserID, r.SourceID, r.Domain, r.Registrar, r.ExpiresAt, boolToInt(r.AutoRenew),
		r.StatusJSON, r.SourceType, r.SyncedAt)
	return err
}

func (d *DB) ListDomainRecords(ctx context.Context, userID string) ([]DomainRecord, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, source_id, domain, registrar, expires_at, auto_renew, status_json, source_type, synced_at
		FROM domain_records WHERE user_id = ? ORDER BY expires_at ASC, domain ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []DomainRecord
	for rows.Next() {
		var r DomainRecord
		var ar int
		if err := rows.Scan(&r.ID, &r.UserID, &r.SourceID, &r.Domain, &r.Registrar, &r.ExpiresAt, &ar, &r.StatusJSON, &r.SourceType, &r.SyncedAt); err != nil {
			return nil, err
		}
		r.AutoRenew = intToBool(ar)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) InsertAICreditSnapshot(ctx context.Context, s *AICreditSnapshot) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.ExtraJSON == "" {
		s.ExtraJSON = "{}"
	}
	if s.SyncedAt == "" {
		s.SyncedAt = NowRFC3339()
	}
	_, err := d.Exec(ctx, `INSERT INTO ai_credit_snapshots
		(id, user_id, source_id, provider, account_name, remaining_balance, total_usage, currency, extra_json, synced_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.UserID, s.SourceID, s.Provider, s.AccountName, s.RemainingBalance, s.TotalUsage, s.Currency, s.ExtraJSON, s.SyncedAt)
	return err
}

func (d *DB) ListLatestAICreditSnapshots(ctx context.Context, userID string) ([]AICreditSnapshot, error) {
	rows, err := d.Query(ctx, `SELECT c.id, c.user_id, c.source_id, c.provider, c.account_name, c.remaining_balance, c.total_usage, c.currency, c.extra_json, c.synced_at
		FROM ai_credit_snapshots c
		INNER JOIN (
			SELECT source_id, MAX(synced_at) AS max_synced FROM ai_credit_snapshots WHERE user_id = ? GROUP BY source_id
		) latest ON c.source_id = latest.source_id AND c.synced_at = latest.max_synced
		WHERE c.user_id = ?
		ORDER BY c.provider, c.account_name`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]bool{}
	var out []AICreditSnapshot
	for rows.Next() {
		var s AICreditSnapshot
		if err := rows.Scan(&s.ID, &s.UserID, &s.SourceID, &s.Provider, &s.AccountName, &s.RemainingBalance, &s.TotalUsage, &s.Currency, &s.ExtraJSON, &s.SyncedAt); err != nil {
			return nil, err
		}
		if seen[s.SourceID] {
			continue
		}
		seen[s.SourceID] = true
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListAICreditSnapshotsSince returns historical AI credit snapshots since cutoffRFC3339 ordered chronologically per source.
func (d *DB) ListAICreditSnapshotsSince(ctx context.Context, userID, cutoffRFC3339 string) ([]AICreditSnapshot, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, source_id, provider, account_name, remaining_balance, total_usage, currency, extra_json, synced_at
		FROM ai_credit_snapshots
		WHERE user_id = ? AND synced_at >= ?
		ORDER BY source_id ASC, synced_at ASC`, userID, cutoffRFC3339)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AICreditSnapshot
	for rows.Next() {
		var s AICreditSnapshot
		if err := rows.Scan(&s.ID, &s.UserID, &s.SourceID, &s.Provider, &s.AccountName, &s.RemainingBalance, &s.TotalUsage, &s.Currency, &s.ExtraJSON, &s.SyncedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PruneOldSnapshots removes historical snapshot rows older than cutoffRFC3339 while retaining
// the latest row per source_id / subscription_id (SQLite & PostgreSQL portable).
func (d *DB) PruneOldSnapshots(ctx context.Context, cutoffRFC3339 string) error {
	stmts := []struct {
		query string
	}{
		{`DELETE FROM cloud_snapshots WHERE synced_at < ? AND id NOT IN (
			SELECT c.id FROM cloud_snapshots c
			INNER JOIN (SELECT user_id, source_id, MAX(synced_at) AS max_synced FROM cloud_snapshots GROUP BY user_id, source_id) latest
			ON c.user_id = latest.user_id AND c.source_id = latest.source_id AND c.synced_at = latest.max_synced
		)`},
		{`DELETE FROM ai_credit_snapshots WHERE synced_at < ? AND id NOT IN (
			SELECT c.id FROM ai_credit_snapshots c
			INNER JOIN (SELECT user_id, source_id, MAX(synced_at) AS max_synced FROM ai_credit_snapshots GROUP BY user_id, source_id) latest
			ON c.user_id = latest.user_id AND c.source_id = latest.source_id AND c.synced_at = latest.max_synced
		)`},
		{`DELETE FROM vps_traffic_snapshots WHERE synced_at < ? AND id NOT IN (
			SELECT v.id FROM vps_traffic_snapshots v
			INNER JOIN (SELECT user_id, subscription_id, MAX(synced_at) AS max_synced FROM vps_traffic_snapshots GROUP BY user_id, subscription_id) latest
			ON v.user_id = latest.user_id AND v.subscription_id = latest.subscription_id AND v.synced_at = latest.max_synced
		)`},
	}
	for _, st := range stmts {
		if _, err := d.Exec(ctx, st.query, cutoffRFC3339); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ReplacePanelTrafficSnapshots(ctx context.Context, userID, sourceID string, items []PanelTrafficSnapshot) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, d.Rebind(`DELETE FROM panel_traffic_snapshots WHERE source_id = ? AND user_id = ?`), sourceID, userID); err != nil {
		return err
	}
	now := NowRFC3339()
	seen := make(map[string]bool, len(items))
	for _, s := range items {
		if seen[s.ServerID] {
			continue
		}
		seen[s.ServerID] = true
		if s.ID == "" {
			s.ID = uuid.NewString()
		}
		if s.SyncedAt == "" {
			s.SyncedAt = now
		}
		if _, err := tx.ExecContext(ctx, d.Rebind(`INSERT INTO panel_traffic_snapshots
			(id, user_id, source_id, provider, account_name, server_id, server_name, hostname, used_gb, quota_gb, percent_used, traffic_mode, period_start, period_end, synced_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			s.ID, userID, sourceID, s.Provider, s.AccountName, s.ServerID, s.ServerName, s.Hostname,
			s.UsedGB, s.QuotaGB, s.PercentUsed, s.TrafficMode, s.PeriodStart, s.PeriodEnd, s.SyncedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) ListPanelTrafficSnapshots(ctx context.Context, userID string) ([]PanelTrafficSnapshot, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, source_id, provider, account_name, server_id, server_name, hostname,
		used_gb, quota_gb, percent_used, traffic_mode, period_start, period_end, synced_at
		FROM panel_traffic_snapshots WHERE user_id = ? ORDER BY percent_used DESC, server_name ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []PanelTrafficSnapshot
	for rows.Next() {
		var s PanelTrafficSnapshot
		if err := rows.Scan(&s.ID, &s.UserID, &s.SourceID, &s.Provider, &s.AccountName, &s.ServerID, &s.ServerName, &s.Hostname,
			&s.UsedGB, &s.QuotaGB, &s.PercentUsed, &s.TrafficMode, &s.PeriodStart, &s.PeriodEnd, &s.SyncedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SyncDataSourceRename propagates a DataSource rename to existing snapshots and (for multi-vendor panels)
// synced subscriptions whose vendor still matches the old source name or generic panel slug.
func (d *DB) SyncDataSourceRename(ctx context.Context, userID, sourceID, oldName, newName string, isMultiVendorPanel bool) error {
	newName = strings.TrimSpace(newName)
	oldName = strings.TrimSpace(oldName)
	if sourceID == "" || newName == "" || newName == oldName {
		return nil
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, d.Rebind(`UPDATE cloud_snapshots SET account_name = ? WHERE user_id = ? AND source_id = ?`), newName, userID, sourceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, d.Rebind(`UPDATE ai_credit_snapshots SET account_name = ? WHERE user_id = ? AND source_id = ?`), newName, userID, sourceID); err != nil {
		return err
	}
	if isMultiVendorPanel {
		if _, err := tx.ExecContext(ctx, d.Rebind(`UPDATE panel_traffic_snapshots SET account_name = ? WHERE user_id = ? AND source_id = ?`), newName, userID, sourceID); err != nil {
			return err
		}
		prefix := "source:" + sourceID + ":%"
		if _, err := tx.ExecContext(ctx, d.Rebind(`UPDATE subscriptions SET vendor = ?, updated_at = ?
			WHERE user_id = ? AND external_ref LIKE ?
			AND (LOWER(TRIM(vendor)) IN ('', 'virtfusion', 'virtualizor') OR ( ? != '' AND LOWER(TRIM(vendor)) = LOWER(TRIM(?)) ))`),
			newName, NowRFC3339(), userID, prefix, oldName, oldName); err != nil {
			return err
		}
	}
	return tx.Commit()
}
