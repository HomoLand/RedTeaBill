package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type sqlExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type migration struct {
	version    int
	driver     string // "" = all drivers, "postgres" = PostgreSQL only
	statements []string
}

var migrations = []migration{
	{
		version: 1,
		statements: []string{
			`CREATE TABLE IF NOT EXISTS users (
				id TEXT PRIMARY KEY,
				username TEXT NOT NULL UNIQUE,
				email TEXT NOT NULL DEFAULT '',
				password_hash TEXT NOT NULL DEFAULT '',
				role TEXT NOT NULL DEFAULT 'admin',
				auth_provider TEXT NOT NULL DEFAULT 'local',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS sessions (
				id TEXT PRIMARY KEY,
				user_id TEXT NOT NULL,
				token_hash TEXT NOT NULL UNIQUE,
				expires_at TEXT NOT NULL,
				created_at TEXT NOT NULL,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
			)`,
			`CREATE TABLE IF NOT EXISTS api_tokens (
				id TEXT PRIMARY KEY,
				user_id TEXT NOT NULL,
				name TEXT NOT NULL,
				token_prefix TEXT NOT NULL,
				token_hash TEXT NOT NULL UNIQUE,
				last_used_at TEXT NOT NULL DEFAULT '',
				expires_at TEXT NOT NULL DEFAULT '',
				revoked_at TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
			)`,
			`CREATE TABLE IF NOT EXISTS settings (
				key TEXT PRIMARY KEY,
				value_text TEXT NOT NULL DEFAULT '',
				is_secret INTEGER NOT NULL DEFAULT 0,
				updated_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS exchange_rates (
				currency TEXT PRIMARY KEY,
				rate_to_usd DOUBLE PRECISION NOT NULL,
				manual_override DOUBLE PRECISION,
				is_override INTEGER NOT NULL DEFAULT 0,
				updated_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS data_sources (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				provider TEXT NOT NULL,
				category TEXT NOT NULL,
				enabled INTEGER NOT NULL DEFAULT 1,
				sync_interval_minutes INTEGER NOT NULL DEFAULT 60,
				config_json TEXT NOT NULL DEFAULT '{}',
				secrets_enc TEXT NOT NULL DEFAULT '',
				last_sync_at TEXT NOT NULL DEFAULT '',
				last_status TEXT NOT NULL DEFAULT 'pending',
				last_error TEXT NOT NULL DEFAULT '',
				consecutive_failures INTEGER NOT NULL DEFAULT 0,
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS cloud_snapshots (
				id TEXT PRIMARY KEY,
				source_id TEXT NOT NULL,
				provider TEXT NOT NULL,
				account_name TEXT NOT NULL,
				balance DOUBLE PRECISION NOT NULL DEFAULT 0,
				cash_balance DOUBLE PRECISION NOT NULL DEFAULT 0,
				credit_balance DOUBLE PRECISION NOT NULL DEFAULT 0,
				credits_applied DOUBLE PRECISION NOT NULL DEFAULT 0,
				mtd_spend DOUBLE PRECISION NOT NULL DEFAULT 0,
				currency TEXT NOT NULL DEFAULT 'USD',
				services_json TEXT NOT NULL DEFAULT '[]',
				traffic_remaining_gb DOUBLE PRECISION NOT NULL DEFAULT 0,
				traffic_total_gb DOUBLE PRECISION NOT NULL DEFAULT 0,
				extra_json TEXT NOT NULL DEFAULT '{}',
				synced_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_cloud_snapshots_source ON cloud_snapshots(source_id, synced_at)`,
			`CREATE TABLE IF NOT EXISTS domain_records (
				id TEXT PRIMARY KEY,
				source_id TEXT NOT NULL DEFAULT '',
				domain TEXT NOT NULL UNIQUE,
				registrar TEXT NOT NULL DEFAULT '',
				expires_at TEXT NOT NULL DEFAULT '',
				auto_renew INTEGER NOT NULL DEFAULT 0,
				status_json TEXT NOT NULL DEFAULT '[]',
				source_type TEXT NOT NULL DEFAULT 'rdap',
				synced_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS ai_credit_snapshots (
				id TEXT PRIMARY KEY,
				source_id TEXT NOT NULL,
				provider TEXT NOT NULL,
				account_name TEXT NOT NULL,
				remaining_balance DOUBLE PRECISION NOT NULL DEFAULT 0,
				total_usage DOUBLE PRECISION NOT NULL DEFAULT 0,
				currency TEXT NOT NULL DEFAULT 'USD',
				extra_json TEXT NOT NULL DEFAULT '{}',
				synced_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_ai_snapshots_source ON ai_credit_snapshots(source_id, synced_at)`,
			`CREATE TABLE IF NOT EXISTS subscriptions (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				category TEXT NOT NULL,
				vendor TEXT NOT NULL DEFAULT '',
				billing_type TEXT NOT NULL DEFAULT 'fixed',
				currency TEXT NOT NULL DEFAULT 'CNY',
				amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				billing_cycle TEXT NOT NULL DEFAULT 'monthly',
				custom_cycle_months INTEGER NOT NULL DEFAULT 1,
				next_renewal_date TEXT NOT NULL DEFAULT '',
				auto_renew INTEGER NOT NULL DEFAULT 1,
				status TEXT NOT NULL DEFAULT 'active',
				linked_entity TEXT NOT NULL DEFAULT '',
				traffic_quota_gb DOUBLE PRECISION NOT NULL DEFAULT 0,
				traffic_reset_day INTEGER NOT NULL DEFAULT 1,
				traffic_mode TEXT NOT NULL DEFAULT 'both',
				tags_json TEXT NOT NULL DEFAULT '[]',
				notes TEXT NOT NULL DEFAULT '',
				external_ref TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_subscriptions_ext_ref ON subscriptions(external_ref)`,
			`CREATE TABLE IF NOT EXISTS bills (
				id TEXT PRIMARY KEY,
				subscription_id TEXT NOT NULL DEFAULT '',
				title TEXT NOT NULL,
				vendor TEXT NOT NULL DEFAULT '',
				category TEXT NOT NULL DEFAULT 'other',
				paid_date TEXT NOT NULL DEFAULT '',
				period_start TEXT NOT NULL DEFAULT '',
				period_end TEXT NOT NULL DEFAULT '',
				list_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				discount_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				paid_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				currency TEXT NOT NULL DEFAULT 'CNY',
				base_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				base_currency TEXT NOT NULL DEFAULT 'CNY',
				fx_rate DOUBLE PRECISION NOT NULL DEFAULT 1,
				fx_source TEXT NOT NULL DEFAULT 'auto',
				promo_note TEXT NOT NULL DEFAULT '',
				notes TEXT NOT NULL DEFAULT '',
				usage_kwh DOUBLE PRECISION NOT NULL DEFAULT 0,
				created_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_bills_paid_date ON bills(paid_date DESC, created_at DESC)`,
			`CREATE INDEX IF NOT EXISTS idx_bills_sub ON bills(subscription_id, paid_date DESC)`,
			`CREATE TABLE IF NOT EXISTS vps_traffic_snapshots (
				id TEXT PRIMARY KEY,
				subscription_id TEXT NOT NULL,
				node_name TEXT NOT NULL,
				used_gb DOUBLE PRECISION NOT NULL DEFAULT 0,
				quota_gb DOUBLE PRECISION NOT NULL DEFAULT 0,
				percent_used DOUBLE PRECISION NOT NULL DEFAULT 0,
				period_start TEXT NOT NULL,
				period_end TEXT NOT NULL,
				synced_at TEXT NOT NULL,
				FOREIGN KEY (subscription_id) REFERENCES subscriptions(id) ON DELETE CASCADE
			)`,
			`CREATE INDEX IF NOT EXISTS idx_vps_traffic_sub ON vps_traffic_snapshots(subscription_id, synced_at)`,
			`CREATE TABLE IF NOT EXISTS panel_traffic_snapshots (
				id TEXT PRIMARY KEY,
				source_id TEXT NOT NULL,
				provider TEXT NOT NULL,
				account_name TEXT NOT NULL,
				server_id TEXT NOT NULL,
				server_name TEXT NOT NULL,
				hostname TEXT NOT NULL DEFAULT '',
				used_gb DOUBLE PRECISION NOT NULL DEFAULT 0,
				quota_gb DOUBLE PRECISION NOT NULL DEFAULT 0,
				percent_used DOUBLE PRECISION NOT NULL DEFAULT 0,
				period_start TEXT NOT NULL DEFAULT '',
				period_end TEXT NOT NULL DEFAULT '',
				synced_at TEXT NOT NULL
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_panel_traffic_unique ON panel_traffic_snapshots(source_id, server_id)`,
			`CREATE TABLE IF NOT EXISTS monthly_spend_history (
				month TEXT PRIMARY KEY,
				currency TEXT NOT NULL DEFAULT 'CNY',
				fixed_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				cloud_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				electricity_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				total_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				updated_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS notification_channels (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				type TEXT NOT NULL,
				enabled INTEGER NOT NULL DEFAULT 1,
				config_json TEXT NOT NULL DEFAULT '{}',
				secrets_enc TEXT NOT NULL DEFAULT '',
				last_test_at TEXT NOT NULL DEFAULT '',
				last_test_status TEXT NOT NULL DEFAULT '',
				last_test_error TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS alert_rules (
				id TEXT PRIMARY KEY,
				rule_type TEXT NOT NULL UNIQUE,
				enabled INTEGER NOT NULL DEFAULT 1,
				threshold_json TEXT NOT NULL DEFAULT '{}',
				updated_at TEXT NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS alert_logs (
				id TEXT PRIMARY KEY,
				rule_type TEXT NOT NULL,
				entity_key TEXT NOT NULL,
				dedup_date TEXT NOT NULL,
				severity TEXT NOT NULL,
				title TEXT NOT NULL,
				message TEXT NOT NULL,
				channel_id TEXT NOT NULL DEFAULT '',
				status TEXT NOT NULL,
				error_text TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_alert_dedup ON alert_logs(rule_type, entity_key, dedup_date, channel_id)`,
		},
	},
	{
		version: 2,
		statements: []string{
			`ALTER TABLE panel_traffic_snapshots ADD COLUMN traffic_mode TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		version: 3,
		statements: []string{
			`ALTER TABLE users ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1`,
			`CREATE TABLE IF NOT EXISTS user_settings (
				user_id TEXT NOT NULL,
				key TEXT NOT NULL,
				value_text TEXT NOT NULL DEFAULT '',
				is_secret INTEGER NOT NULL DEFAULT 0,
				updated_at TEXT NOT NULL,
				PRIMARY KEY (user_id, key),
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
			)`,
			`ALTER TABLE data_sources ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE cloud_snapshots ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE ai_credit_snapshots ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE subscriptions ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE bills ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE vps_traffic_snapshots ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE panel_traffic_snapshots ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE notification_channels ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE alert_logs ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`CREATE TABLE domain_records_v3 (
				id TEXT PRIMARY KEY,
				user_id TEXT NOT NULL DEFAULT '',
				source_id TEXT NOT NULL DEFAULT '',
				domain TEXT NOT NULL,
				registrar TEXT NOT NULL DEFAULT '',
				expires_at TEXT NOT NULL DEFAULT '',
				auto_renew INTEGER NOT NULL DEFAULT 0,
				status_json TEXT NOT NULL DEFAULT '[]',
				source_type TEXT NOT NULL DEFAULT 'rdap',
				synced_at TEXT NOT NULL,
				UNIQUE (user_id, domain)
			)`,
			`INSERT INTO domain_records_v3 (id, user_id, source_id, domain, registrar, expires_at, auto_renew, status_json, source_type, synced_at)
				SELECT id, '', source_id, domain, registrar, expires_at, auto_renew, status_json, source_type, synced_at FROM domain_records`,
			`DROP TABLE domain_records`,
			`ALTER TABLE domain_records_v3 RENAME TO domain_records`,
			`CREATE INDEX IF NOT EXISTS idx_domain_records_user ON domain_records(user_id, expires_at, domain)`,
			`CREATE TABLE monthly_spend_history_v3 (
				user_id TEXT NOT NULL DEFAULT '',
				month TEXT NOT NULL,
				currency TEXT NOT NULL DEFAULT 'CNY',
				fixed_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				cloud_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				electricity_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				total_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				updated_at TEXT NOT NULL,
				PRIMARY KEY (user_id, month)
			)`,
			`INSERT INTO monthly_spend_history_v3 (user_id, month, currency, fixed_amount, cloud_amount, electricity_amount, total_amount, updated_at)
				SELECT '', month, currency, fixed_amount, cloud_amount, electricity_amount, total_amount, updated_at FROM monthly_spend_history`,
			`DROP TABLE monthly_spend_history`,
			`ALTER TABLE monthly_spend_history_v3 RENAME TO monthly_spend_history`,
			`CREATE TABLE alert_rules_v3 (
				id TEXT PRIMARY KEY,
				user_id TEXT NOT NULL DEFAULT '',
				rule_type TEXT NOT NULL,
				enabled INTEGER NOT NULL DEFAULT 1,
				threshold_json TEXT NOT NULL DEFAULT '{}',
				updated_at TEXT NOT NULL,
				UNIQUE (user_id, rule_type)
			)`,
			`INSERT INTO alert_rules_v3 (id, user_id, rule_type, enabled, threshold_json, updated_at)
				SELECT id, '', rule_type, enabled, threshold_json, updated_at FROM alert_rules`,
			`DROP TABLE alert_rules`,
			`ALTER TABLE alert_rules_v3 RENAME TO alert_rules`,
			`DROP INDEX IF EXISTS idx_alert_dedup`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_alert_dedup ON alert_logs(user_id, rule_type, entity_key, dedup_date, channel_id)`,
			`CREATE INDEX IF NOT EXISTS idx_data_sources_user ON data_sources(user_id, category, provider)`,
			`CREATE INDEX IF NOT EXISTS idx_cloud_snapshots_user ON cloud_snapshots(user_id, source_id, synced_at)`,
			`CREATE INDEX IF NOT EXISTS idx_ai_snapshots_user ON ai_credit_snapshots(user_id, source_id, synced_at)`,
			`CREATE INDEX IF NOT EXISTS idx_subscriptions_user ON subscriptions(user_id, external_ref)`,
			`CREATE INDEX IF NOT EXISTS idx_bills_user ON bills(user_id, paid_date DESC, created_at DESC)`,
			`CREATE INDEX IF NOT EXISTS idx_vps_traffic_user ON vps_traffic_snapshots(user_id, subscription_id, synced_at)`,
			`CREATE INDEX IF NOT EXISTS idx_panel_traffic_user ON panel_traffic_snapshots(user_id, percent_used DESC)`,
			`CREATE INDEX IF NOT EXISTS idx_channels_user ON notification_channels(user_id, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_alert_logs_user ON alert_logs(user_id, created_at DESC)`,
		},
	},
	{
		version: 4,
		statements: []string{
			`ALTER TABLE subscriptions ADD COLUMN prometheus_node TEXT NOT NULL DEFAULT ''`,
		},
	},
	{
		version: 5,
		driver:  "postgres",
		statements: []string{
			`SET LOCAL extra_float_digits = 1`,
			`ALTER TABLE exchange_rates
				ALTER COLUMN rate_to_usd TYPE DOUBLE PRECISION USING rate_to_usd::text::double precision,
				ALTER COLUMN manual_override TYPE DOUBLE PRECISION USING manual_override::text::double precision`,
			`ALTER TABLE cloud_snapshots
				ALTER COLUMN balance TYPE DOUBLE PRECISION USING balance::text::double precision,
				ALTER COLUMN cash_balance TYPE DOUBLE PRECISION USING cash_balance::text::double precision,
				ALTER COLUMN credit_balance TYPE DOUBLE PRECISION USING credit_balance::text::double precision,
				ALTER COLUMN credits_applied TYPE DOUBLE PRECISION USING credits_applied::text::double precision,
				ALTER COLUMN mtd_spend TYPE DOUBLE PRECISION USING mtd_spend::text::double precision,
				ALTER COLUMN traffic_remaining_gb TYPE DOUBLE PRECISION USING traffic_remaining_gb::text::double precision,
				ALTER COLUMN traffic_total_gb TYPE DOUBLE PRECISION USING traffic_total_gb::text::double precision`,
			`ALTER TABLE ai_credit_snapshots
				ALTER COLUMN remaining_balance TYPE DOUBLE PRECISION USING remaining_balance::text::double precision,
				ALTER COLUMN total_usage TYPE DOUBLE PRECISION USING total_usage::text::double precision`,
			`ALTER TABLE subscriptions
				ALTER COLUMN amount TYPE DOUBLE PRECISION USING amount::text::double precision,
				ALTER COLUMN traffic_quota_gb TYPE DOUBLE PRECISION USING traffic_quota_gb::text::double precision`,
			`ALTER TABLE bills
				ALTER COLUMN list_amount TYPE DOUBLE PRECISION USING list_amount::text::double precision,
				ALTER COLUMN discount_amount TYPE DOUBLE PRECISION USING discount_amount::text::double precision,
				ALTER COLUMN paid_amount TYPE DOUBLE PRECISION USING paid_amount::text::double precision,
				ALTER COLUMN base_amount TYPE DOUBLE PRECISION USING base_amount::text::double precision,
				ALTER COLUMN fx_rate TYPE DOUBLE PRECISION USING fx_rate::text::double precision,
				ALTER COLUMN usage_kwh TYPE DOUBLE PRECISION USING usage_kwh::text::double precision`,
			`ALTER TABLE vps_traffic_snapshots
				ALTER COLUMN used_gb TYPE DOUBLE PRECISION USING used_gb::text::double precision,
				ALTER COLUMN quota_gb TYPE DOUBLE PRECISION USING quota_gb::text::double precision,
				ALTER COLUMN percent_used TYPE DOUBLE PRECISION USING percent_used::text::double precision`,
			`ALTER TABLE panel_traffic_snapshots
				ALTER COLUMN used_gb TYPE DOUBLE PRECISION USING used_gb::text::double precision,
				ALTER COLUMN quota_gb TYPE DOUBLE PRECISION USING quota_gb::text::double precision,
				ALTER COLUMN percent_used TYPE DOUBLE PRECISION USING percent_used::text::double precision`,
			`ALTER TABLE monthly_spend_history
				ALTER COLUMN fixed_amount TYPE DOUBLE PRECISION USING fixed_amount::text::double precision,
				ALTER COLUMN cloud_amount TYPE DOUBLE PRECISION USING cloud_amount::text::double precision,
				ALTER COLUMN electricity_amount TYPE DOUBLE PRECISION USING electricity_amount::text::double precision,
				ALTER COLUMN total_amount TYPE DOUBLE PRECISION USING total_amount::text::double precision`,
		},
	},
	{
		version: 6,
		statements: []string{
			`CREATE TABLE IF NOT EXISTS entry_drafts (
				id TEXT PRIMARY KEY,
				user_id TEXT NOT NULL DEFAULT '',
				source TEXT NOT NULL DEFAULT 'manual',
				status TEXT NOT NULL DEFAULT 'pending',
				title TEXT NOT NULL DEFAULT '',
				action TEXT NOT NULL DEFAULT 'create_subscription',
				payload_json TEXT NOT NULL DEFAULT '{}',
				note TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_entry_drafts_user ON entry_drafts(user_id, status, created_at DESC)`,
		},
	},
	{
		version: 7,
		statements: []string{
			`INSERT INTO alert_rules (id, user_id, rule_type, enabled, threshold_json, updated_at)
			SELECT 'rule-' || id || '-burn-spike', id, 'spend_velocity_spike', 1, '{"multiplier":3,"min_daily_amount":5,"currency":"USD"}', created_at
			FROM users WHERE 1=1
			ON CONFLICT (user_id, rule_type) DO NOTHING`,
			`INSERT INTO alert_rules (id, user_id, rule_type, enabled, threshold_json, updated_at)
			SELECT 'rule-' || id || '-power-tier', id, 'power_tier_jump', 1, '{"days_before":14}', created_at
			FROM users WHERE 1=1
			ON CONFLICT (user_id, rule_type) DO NOTHING`,
		},
	},
	{
		version: 8,
		statements: []string{
			`CREATE TABLE IF NOT EXISTS email_inboxes (
				id TEXT PRIMARY KEY,
				user_id TEXT NOT NULL DEFAULT '',
				name TEXT NOT NULL DEFAULT '',
				host TEXT NOT NULL DEFAULT '',
				port INTEGER NOT NULL DEFAULT 993,
				use_tls INTEGER NOT NULL DEFAULT 1,
				starttls INTEGER NOT NULL DEFAULT 0,
				username TEXT NOT NULL DEFAULT '',
				secrets_enc TEXT NOT NULL DEFAULT '',
				folder TEXT NOT NULL DEFAULT 'INBOX',
				sender_filter TEXT NOT NULL DEFAULT '',
				lookback_days INTEGER NOT NULL DEFAULT 7,
				sync_interval_minutes INTEGER NOT NULL DEFAULT 30,
				enabled INTEGER NOT NULL DEFAULT 1,
				last_uid INTEGER NOT NULL DEFAULT 0,
				last_sync_at TEXT NOT NULL DEFAULT '',
				last_status TEXT NOT NULL DEFAULT 'pending',
				last_error TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_email_inboxes_user ON email_inboxes(user_id, created_at DESC)`,
			`CREATE TABLE IF NOT EXISTS email_messages (
				id TEXT PRIMARY KEY,
				user_id TEXT NOT NULL DEFAULT '',
				inbox_id TEXT NOT NULL DEFAULT '',
				message_id TEXT NOT NULL DEFAULT '',
				imap_uid INTEGER NOT NULL DEFAULT 0,
				from_addr TEXT NOT NULL DEFAULT '',
				subject TEXT NOT NULL DEFAULT '',
				received_at TEXT NOT NULL DEFAULT '',
				stage TEXT NOT NULL DEFAULT 'irrelevant',
				merge_status TEXT NOT NULL DEFAULT 'ignored',
				invoice_key TEXT NOT NULL DEFAULT '',
				invoice_number TEXT NOT NULL DEFAULT '',
				vendor TEXT NOT NULL DEFAULT '',
				amount DOUBLE PRECISION NOT NULL DEFAULT 0,
				currency TEXT NOT NULL DEFAULT '',
				due_date TEXT NOT NULL DEFAULT '',
				paid_date TEXT NOT NULL DEFAULT '',
				matched_subscription_id TEXT NOT NULL DEFAULT '',
				draft_id TEXT NOT NULL DEFAULT '',
				notice_notified INTEGER NOT NULL DEFAULT 0,
				summary TEXT NOT NULL DEFAULT '',
				raw_excerpt TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_email_messages_dedup ON email_messages(user_id, inbox_id, message_id)`,
			`CREATE INDEX IF NOT EXISTS idx_email_messages_thread ON email_messages(user_id, invoice_key, created_at DESC)`,
			`CREATE INDEX IF NOT EXISTS idx_email_messages_recent ON email_messages(user_id, created_at DESC)`,
		},
	},
	{
		version: 9,
		statements: []string{
			`ALTER TABLE monthly_spend_history ADD COLUMN one_off_amount DOUBLE PRECISION NOT NULL DEFAULT 0`,
		},
	},
}

// Migrate applies all pending schema migrations and seeds default alert rules.
func (d *DB) Migrate(ctx context.Context) error {
	if _, err := d.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	applied := map[int]bool{}
	rows, err := d.Query(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("query schema_migrations: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			_ = rows.Close()
			return err
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate schema_migrations: %w", err)
	}
	_ = rows.Close()

	now := time.Now().UTC().Format(time.RFC3339)
	appliedV3 := false
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		tx, err := d.SQL.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration v%d tx: %w", m.version, err)
		}
		if m.driver == "" || m.driver == d.Driver {
			for _, stmt := range m.statements {
				if _, err := tx.ExecContext(ctx, d.Rebind(stmt)); err != nil {
					_ = tx.Rollback()
					return fmt.Errorf("migration v%d statement failed: %w\nSQL: %s", m.version, err, stmt)
				}
			}
		}
		if _, err := tx.ExecContext(ctx, d.Rebind(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`), m.version, now); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration v%d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration v%d: %w", m.version, err)
		}
		if m.version == 3 {
			appliedV3 = true
		}
	}

	// Backfill legacy single-tenant rows once when v3 is newly applied.
	if !appliedV3 {
		return nil
	}
	var primaryUID string
	err = d.QueryRow(ctx, `SELECT id FROM users ORDER BY CASE WHEN role = 'admin' THEN 0 ELSE 1 END, created_at ASC LIMIT 1`).Scan(&primaryUID)
	if err == nil && primaryUID != "" {
		tenantTables := []string{
			"data_sources",
			"cloud_snapshots",
			"domain_records",
			"ai_credit_snapshots",
			"subscriptions",
			"bills",
			"vps_traffic_snapshots",
			"panel_traffic_snapshots",
			"monthly_spend_history",
			"notification_channels",
			"alert_rules",
			"alert_logs",
		}
		for _, tbl := range tenantTables {
			if _, err := d.Exec(ctx, fmt.Sprintf(`UPDATE %s SET user_id = ? WHERE user_id = ''`, tbl), primaryUID); err != nil {
				return fmt.Errorf("backfill %s user_id: %w", tbl, err)
			}
		}

		tenantSettingKeys := []string{
			"base_currency",
			"monthly_budget",
			"prometheus_config",
			"prometheus_secrets",
			"power_source_config",
			"traffic_source_config",
			"electricity_tariff",
			"llm_config",
			"llm_api_key",
			"last_good_electricity",
		}
		for _, key := range tenantSettingKeys {
			if _, err := d.Exec(ctx, `INSERT INTO user_settings (user_id, key, value_text, is_secret, updated_at)
				SELECT ?, key, value_text, is_secret, updated_at FROM settings WHERE key = ?
				ON CONFLICT (user_id, key) DO NOTHING`, primaryUID, key); err != nil {
				return fmt.Errorf("migrate setting %s: %w", key, err)
			}
			if _, err := d.Exec(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
				return fmt.Errorf("delete migrated global setting %s: %w", key, err)
			}
		}

		uRows, err := d.Query(ctx, `SELECT id FROM users`)
		if err != nil {
			return fmt.Errorf("query users for alert rules: %w", err)
		}
		var userIDs []string
		for uRows.Next() {
			var uid string
			if err := uRows.Scan(&uid); err != nil {
				_ = uRows.Close()
				return err
			}
			userIDs = append(userIDs, uid)
		}
		_ = uRows.Close()
		for _, uid := range userIDs {
			if err := d.EnsureUserAlertRules(ctx, uid); err != nil {
				return err
			}
		}
	} else {
		if _, err := d.Exec(ctx, `DELETE FROM alert_rules WHERE user_id = ''`); err != nil {
			return fmt.Errorf("clean orphan alert rules: %w", err)
		}
	}

	return nil
}

// EnsureUserAlertRules seeds default alert rules idempotently for one user.
func (d *DB) EnsureUserAlertRules(ctx context.Context, userID string) error {
	return d.ensureUserAlertRulesExec(ctx, d.SQL, userID)
}

func (d *DB) ensureUserAlertRulesTx(ctx context.Context, tx *sql.Tx, userID string) error {
	return d.ensureUserAlertRulesExec(ctx, tx, userID)
}

func (d *DB) ensureUserAlertRulesExec(ctx context.Context, exec sqlExecutor, userID string) error {
	if userID == "" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	defaults := []struct {
		suffix    string
		ruleType  string
		threshold string
	}{
		{"expiry", "expiry_reminder", `{"days":[30,7,1]}`},
		{"cloud-bal", "cloud_low_balance", `{"min_balance":100}`},
		{"ai-bal", "ai_low_balance", `{"min_balance":30}`},
		{"budget", "monthly_budget_exceeded", `{"percent":100}`},
		{"sync-fail", "sync_failure", `{"consecutive_failures":3}`},
		{"vps-traffic", "vps_traffic_high", `{"percent":85}`},
		{"burn-spike", "spend_velocity_spike", `{"multiplier":3,"min_daily_amount":5,"currency":"USD"}`},
		{"power-tier", "power_tier_jump", `{"days_before":14}`},
	}
	for _, r := range defaults {
		id := fmt.Sprintf("rule-%s-%s", userID, r.suffix)
		if _, err := exec.ExecContext(ctx, d.Rebind(`INSERT INTO alert_rules (id, user_id, rule_type, enabled, threshold_json, updated_at)
			VALUES (?, ?, ?, 1, ?, ?)
			ON CONFLICT (user_id, rule_type) DO NOTHING`), id, userID, r.ruleType, r.threshold, now); err != nil {
			return fmt.Errorf("seed alert rule %s for user %s: %w", r.ruleType, userID, err)
		}
	}
	return nil
}
