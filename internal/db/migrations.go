package db

import (
	"context"
	"fmt"
	"time"
)

type migration struct {
	version    int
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
				rate_to_usd REAL NOT NULL,
				manual_override REAL,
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
				balance REAL NOT NULL DEFAULT 0,
				cash_balance REAL NOT NULL DEFAULT 0,
				credit_balance REAL NOT NULL DEFAULT 0,
				credits_applied REAL NOT NULL DEFAULT 0,
				mtd_spend REAL NOT NULL DEFAULT 0,
				currency TEXT NOT NULL DEFAULT 'USD',
				services_json TEXT NOT NULL DEFAULT '[]',
				traffic_remaining_gb REAL NOT NULL DEFAULT 0,
				traffic_total_gb REAL NOT NULL DEFAULT 0,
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
				remaining_balance REAL NOT NULL DEFAULT 0,
				total_usage REAL NOT NULL DEFAULT 0,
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
				amount REAL NOT NULL DEFAULT 0,
				billing_cycle TEXT NOT NULL DEFAULT 'monthly',
				custom_cycle_months INTEGER NOT NULL DEFAULT 1,
				next_renewal_date TEXT NOT NULL DEFAULT '',
				auto_renew INTEGER NOT NULL DEFAULT 1,
				status TEXT NOT NULL DEFAULT 'active',
				linked_entity TEXT NOT NULL DEFAULT '',
				traffic_quota_gb REAL NOT NULL DEFAULT 0,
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
				list_amount REAL NOT NULL DEFAULT 0,
				discount_amount REAL NOT NULL DEFAULT 0,
				paid_amount REAL NOT NULL DEFAULT 0,
				currency TEXT NOT NULL DEFAULT 'CNY',
				base_amount REAL NOT NULL DEFAULT 0,
				base_currency TEXT NOT NULL DEFAULT 'CNY',
				fx_rate REAL NOT NULL DEFAULT 1,
				fx_source TEXT NOT NULL DEFAULT 'auto',
				promo_note TEXT NOT NULL DEFAULT '',
				notes TEXT NOT NULL DEFAULT '',
				usage_kwh REAL NOT NULL DEFAULT 0,
				created_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_bills_paid_date ON bills(paid_date DESC, created_at DESC)`,
			`CREATE INDEX IF NOT EXISTS idx_bills_sub ON bills(subscription_id, paid_date DESC)`,
			`CREATE TABLE IF NOT EXISTS vps_traffic_snapshots (
				id TEXT PRIMARY KEY,
				subscription_id TEXT NOT NULL,
				node_name TEXT NOT NULL,
				used_gb REAL NOT NULL DEFAULT 0,
				quota_gb REAL NOT NULL DEFAULT 0,
				percent_used REAL NOT NULL DEFAULT 0,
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
				used_gb REAL NOT NULL DEFAULT 0,
				quota_gb REAL NOT NULL DEFAULT 0,
				percent_used REAL NOT NULL DEFAULT 0,
				period_start TEXT NOT NULL DEFAULT '',
				period_end TEXT NOT NULL DEFAULT '',
				synced_at TEXT NOT NULL
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_panel_traffic_unique ON panel_traffic_snapshots(source_id, server_id)`,
			`CREATE TABLE IF NOT EXISTS monthly_spend_history (
				month TEXT PRIMARY KEY,
				currency TEXT NOT NULL DEFAULT 'CNY',
				fixed_amount REAL NOT NULL DEFAULT 0,
				cloud_amount REAL NOT NULL DEFAULT 0,
				electricity_amount REAL NOT NULL DEFAULT 0,
				total_amount REAL NOT NULL DEFAULT 0,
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
	_ = rows.Close()

	now := time.Now().UTC().Format(time.RFC3339)
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		for _, stmt := range m.statements {
			if _, err := d.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("migration v%d statement failed: %w\nSQL: %s", m.version, err, stmt)
			}
		}
		if _, err := d.Exec(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, m.version, now); err != nil {
			return fmt.Errorf("record migration v%d: %w", m.version, err)
		}
	}

	// Seed default alert rules idempotently.
	defaults := []struct {
		id        string
		ruleType  string
		threshold string
	}{
		{"rule-expiry", "expiry_reminder", `{"days":[30,7,1]}`},
		{"rule-cloud-bal", "cloud_low_balance", `{"min_balance":100}`},
		{"rule-ai-bal", "ai_low_balance", `{"min_balance":30}`},
		{"rule-budget", "monthly_budget_exceeded", `{"percent":100}`},
		{"rule-sync-fail", "sync_failure", `{"consecutive_failures":3}`},
		{"rule-vps-traffic", "vps_traffic_high", `{"percent":85}`},
	}
	for _, r := range defaults {
		if _, err := d.Exec(ctx, `INSERT INTO alert_rules (id, rule_type, enabled, threshold_json, updated_at)
			VALUES (?, ?, 1, ?, ?)
			ON CONFLICT (rule_type) DO NOTHING`, r.id, r.ruleType, r.threshold, now); err != nil {
			return fmt.Errorf("seed alert rule %s: %w", r.ruleType, err)
		}
	}

	return nil
}
