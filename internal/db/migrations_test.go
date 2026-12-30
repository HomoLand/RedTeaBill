package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestMigrationsAndCRUD(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "test.db")
	d, err := Open(ctx, "sqlite", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = d.Close() }()

	// Idempotent re-migrate
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}

	u := &User{Username: "admin", Role: "admin", AuthProvider: "local", Enabled: true}
	if err := d.CreateUser(ctx, u); err != nil {
		t.Fatalf("create user: %v", err)
	}

	rules, err := d.ListAlertRules(ctx, u.ID)
	if err != nil || len(rules) < 6 {
		t.Fatalf("expected seeded alert rules >= 6, got %d err=%v", len(rules), err)
	}

	// Postgres rebind check
	pg := &DB{Driver: "postgres"}
	got := pg.Rebind("SELECT * FROM users WHERE a = ? AND b = '?' AND c = ?")
	want := "SELECT * FROM users WHERE a = $1 AND b = '?' AND c = $2"
	if got != want {
		t.Fatalf("rebind mismatch: got %q want %q", got, want)
	}

	// Subscription CRUD
	sub := &Subscription{
		UserID:          u.ID,
		Name:            "GreenCloud Tokyo",
		Category:        "vps",
		Vendor:          "greencloudvps",
		BillingType:     "fixed",
		Currency:        "USD",
		Amount:          25,
		BillingCycle:    "annual",
		NextRenewalDate: "2027-01-15",
		AutoRenew:       true,
		Status:          "active",
		LinkedEntity:    "jp-tyo-01",
		TrafficQuotaGB:  1000,
		TrafficResetDay: 15,
		Tags:            []string{"homelab", "jp"},
	}
	if err := d.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("create sub: %v", err)
	}
	loaded, err := d.GetSubscription(ctx, u.ID, sub.ID)
	if err != nil || loaded == nil || loaded.Name != sub.Name || len(loaded.Tags) != 2 {
		t.Fatalf("get sub failed: %#v err=%v", loaded, err)
	}
	if err := d.CreateBill(ctx, &Bill{
		UserID:         u.ID,
		SubscriptionID: sub.ID,
		Title:          sub.Name,
		Vendor:         sub.Vendor,
		Category:       sub.Category,
		PaidDate:       "2026-01-15",
		PeriodStart:    "2026-01-15",
		PeriodEnd:      "2027-01-15",
		ListAmount:     25,
		PaidAmount:     25,
		Currency:       "USD",
		BaseAmount:     180,
		BaseCurrency:   "CNY",
		FXRate:         7.2,
		FXSource:       "auto",
		Notes:          "renewed",
	}); err != nil {
		t.Fatalf("create bill: %v", err)
	}
	bills, err := d.ListBills(ctx, u.ID, sub.ID)
	if err != nil || len(bills) != 1 {
		t.Fatalf("expected 1 bill, got %d err=%v", len(bills), err)
	}
}

func TestV3MigrationBackfillsLegacyData(t *testing.T) {
	ctx := context.Background()
	// Build a clean v2 database from scratch using migrations[:2]
	v2Path := filepath.Join(t.TempDir(), "v2.db")
	sqldb, err := sql.Open("sqlite", v2Path)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	raw := &DB{SQL: sqldb, Driver: "sqlite"}
	if _, err := raw.Exec(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, m := range migrations[:2] {
		for _, stmt := range m.statements {
			if _, err := raw.Exec(ctx, stmt); err != nil {
				t.Fatalf("apply v%d: %v", m.version, err)
			}
		}
		if _, err := raw.Exec(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, '2026-01-01T00:00:00Z')`, m.version); err != nil {
			t.Fatalf("record v%d: %v", m.version, err)
		}
	}
	// Seed legacy v2 single-tenant data
	stmts := []string{
		`INSERT INTO users (id, username, email, password_hash, role, auth_provider, created_at, updated_at) VALUES ('u-admin', 'admin', 'admin@example.com', 'hash', 'admin', 'local', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO settings (key, value_text, is_secret, updated_at) VALUES ('base_currency', 'USD', 0, '2026-01-01T00:00:00Z')`,
		`INSERT INTO settings (key, value_text, is_secret, updated_at) VALUES ('monthly_budget', '999.00', 0, '2026-01-01T00:00:00Z')`,
		`INSERT INTO settings (key, value_text, is_secret, updated_at) VALUES ('sso_config', '{"mode":"oidc"}', 0, '2026-01-01T00:00:00Z')`,
		`INSERT INTO data_sources (id, name, provider, category, enabled, sync_interval_minutes, config_json, secrets_enc, last_sync_at, last_status, last_error, consecutive_failures, created_at, updated_at) VALUES ('ds-1', 'Legacy AWS', 'aws', 'cloud', 1, 60, '{}', '', '', 'ok', '', 0, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO subscriptions (id, name, category, vendor, billing_type, currency, amount, billing_cycle, custom_cycle_months, next_renewal_date, auto_renew, status, linked_entity, traffic_quota_gb, traffic_reset_day, traffic_mode, tags_json, notes, external_ref, created_at, updated_at) VALUES ('sub-1', 'Legacy VPS', 'vps', 'gc', 'fixed', 'USD', 10, 'monthly', 1, '2027-01-01', 1, 'active', '', 0, 1, 'both', '[]', '', '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO bills (id, subscription_id, title, vendor, category, paid_date, period_start, period_end, list_amount, discount_amount, paid_amount, currency, base_amount, base_currency, fx_rate, fx_source, promo_note, notes, usage_kwh, created_at) VALUES ('bill-1', 'sub-1', 'Legacy Bill', 'gc', 'vps', '2026-12-01', '', '', 10, 0, 10, 'USD', 10, 'USD', 1, 'auto', '', '', 0, '2026-12-01T00:00:00Z')`,
		`INSERT INTO domain_records (id, source_id, domain, registrar, expires_at, auto_renew, status_json, source_type, synced_at) VALUES ('dom-1', '', 'example.com', 'CF', '2027-06-01', 1, '[]', 'rdap', '2026-12-01T00:00:00Z')`,
		`INSERT INTO monthly_spend_history (month, currency, fixed_amount, cloud_amount, electricity_amount, total_amount, updated_at) VALUES ('2026-12', 'USD', 10, 0, 0, 10, '2026-12-01T00:00:00Z')`,
		`INSERT INTO alert_rules (id, rule_type, enabled, threshold_json, updated_at) VALUES ('rule-old', 'expiry_reminder', 1, '{"days":[14,3]}', '2026-12-01T00:00:00Z')`,
	}
	for _, s := range stmts {
		if _, err := raw.Exec(ctx, s); err != nil {
			t.Fatalf("seed v2: %v\nSQL: %s", err, s)
		}
	}
	_ = raw.Close()

	// Run full Open() which triggers v3 migration + backfill
	upgraded, err := Open(ctx, "sqlite", v2Path)
	if err != nil {
		t.Fatalf("upgrade v2 -> v3 failed: %v", err)
	}
	defer func() { _ = upgraded.Close() }()

	// Verify admin enabled=true and all tenant data owned by u-admin
	admin, err := upgraded.GetUserByID(ctx, "u-admin")
	if err != nil || admin == nil || !admin.Enabled {
		t.Fatalf("expected legacy admin enabled=true, got %+v err=%v", admin, err)
	}
	if srcs, _ := upgraded.ListDataSources(ctx, "u-admin"); len(srcs) != 1 || srcs[0].Name != "Legacy AWS" {
		t.Fatalf("expected legacy source backfilled, got %+v", srcs)
	}
	if subs, _ := upgraded.ListSubscriptions(ctx, "u-admin"); len(subs) != 1 || subs[0].Name != "Legacy VPS" {
		t.Fatalf("expected legacy sub backfilled, got %+v", subs)
	}
	if bills, _ := upgraded.ListBills(ctx, "u-admin", ""); len(bills) != 1 || bills[0].Title != "Legacy Bill" {
		t.Fatalf("expected legacy bill backfilled, got %+v", bills)
	}
	if doms, _ := upgraded.ListDomainRecords(ctx, "u-admin"); len(doms) != 1 || doms[0].Domain != "example.com" {
		t.Fatalf("expected legacy domain backfilled, got %+v", doms)
	}
	if hist, _ := upgraded.ListMonthlySpendHistory(ctx, "u-admin", 12); len(hist) != 1 || hist[0].Month != "2026-12" {
		t.Fatalf("expected legacy history backfilled, got %+v", hist)
	}
	if rules, _ := upgraded.ListAlertRules(ctx, "u-admin"); len(rules) != 8 {
		t.Fatalf("expected 8 alert rules (1 migrated + 7 seeded), got %+v", rules)
	}
	// Verify tenant settings moved to user_settings while global sso_config stayed in settings
	if st, ok, _ := upgraded.GetUserSetting(ctx, "u-admin", "base_currency"); !ok || st.ValueText != "USD" {
		t.Fatalf("expected base_currency=USD in user_settings, got ok=%v st=%+v", ok, st)
	}
	if _, ok, _ := upgraded.GetSetting(ctx, "base_currency"); ok {
		t.Fatalf("expected base_currency removed from global settings")
	}
	if st, ok, _ := upgraded.GetSetting(ctx, "sso_config"); !ok || st.ValueText != `{"mode":"oidc"}` {
		t.Fatalf("expected sso_config retained in global settings, got ok=%v st=%+v", ok, st)
	}
}

func TestStoreTransactionsDomainRDAPAndSystemMetricsStats(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, "sqlite", filepath.Join(t.TempDir(), "tx_test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = d.Close() }()

	disabled := &User{Username: "disabled-admin", Role: "admin", AuthProvider: "local", Enabled: false}
	if err := d.CreateUser(ctx, disabled); err != nil {
		t.Fatalf("create disabled user: %v", err)
	}
	u1 := &User{Username: "alice", Role: "admin", AuthProvider: "local", Enabled: true}
	u2 := &User{Username: "bob", Role: "user", AuthProvider: "local", Enabled: true}
	if err := d.CreateUser(ctx, u1); err != nil {
		t.Fatalf("create u1: %v", err)
	}
	if err := d.CreateUser(ctx, u2); err != nil {
		t.Fatalf("create u2: %v", err)
	}

	// Sessions: 1 active, 1 expired
	if err := d.CreateSession(ctx, u1.ID, "sess-active", time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("create active session: %v", err)
	}
	if err := d.CreateSession(ctx, u2.ID, "sess-expired", time.Now().UTC().Add(-time.Hour)); err != nil {
		t.Fatalf("create expired session: %v", err)
	}

	// API Tokens: 2 active (1 no expiry, 1 future expiry), 1 revoked, 1 expired
	if err := d.CreateAPIToken(ctx, &APIToken{UserID: u1.ID, Name: "tok-perm", TokenPrefix: "rtb_1", TokenHash: "hash-perm"}); err != nil {
		t.Fatalf("create permanent token: %v", err)
	}
	if err := d.CreateAPIToken(ctx, &APIToken{UserID: u1.ID, Name: "tok-future", TokenPrefix: "rtb_2", TokenHash: "hash-future", ExpiresAt: time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}); err != nil {
		t.Fatalf("create future token: %v", err)
	}
	revokedTok := &APIToken{UserID: u2.ID, Name: "tok-rev", TokenPrefix: "rtb_3", TokenHash: "hash-rev"}
	if err := d.CreateAPIToken(ctx, revokedTok); err != nil {
		t.Fatalf("create revoked token: %v", err)
	}
	if _, err := d.RevokeAPIToken(ctx, u2.ID, revokedTok.ID); err != nil {
		t.Fatalf("revoke token: %v", err)
	}
	if err := d.CreateAPIToken(ctx, &APIToken{UserID: u2.ID, Name: "tok-exp", TokenPrefix: "rtb_4", TokenHash: "hash-exp", ExpiresAt: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)}); err != nil {
		t.Fatalf("create expired token: %v", err)
	}

	// Data sources: 1 enabled ok, 1 enabled error, 1 enabled pending, 1 disabled error
	for _, ds := range []*DataSource{
		{UserID: u1.ID, Name: "src-ok", Provider: "aws", Category: "cloud", Enabled: true, LastStatus: "ok"},
		{UserID: u1.ID, Name: "src-err", Provider: "gcp", Category: "cloud", Enabled: true, LastStatus: "error"},
		{UserID: u2.ID, Name: "src-pend", Provider: "aliyun", Category: "cloud", Enabled: true, LastStatus: "pending"},
		{UserID: u2.ID, Name: "src-dis", Provider: "azure", Category: "cloud", Enabled: false, LastStatus: "error"},
	} {
		desiredStatus := ds.LastStatus
		if err := d.CreateDataSource(ctx, ds); err != nil {
			t.Fatalf("create data source %s: %v", ds.Name, err)
		}
		if _, err := d.Exec(ctx, `UPDATE data_sources SET last_status = ? WHERE id = ?`, desiredStatus, ds.ID); err != nil {
			t.Fatalf("set data source status %s: %v", ds.Name, err)
		}
	}

	// FX rates
	if err := d.UpsertExchangeRate(ctx, "USD", 1.0); err != nil {
		t.Fatalf("upsert USD: %v", err)
	}
	if err := d.UpsertExchangeRate(ctx, "CNY", 7.2); err != nil {
		t.Fatalf("upsert CNY: %v", err)
	}

	stats, err := d.GetSystemMetricsStats(ctx)
	if err != nil {
		t.Fatalf("GetSystemMetricsStats: %v", err)
	}
	if stats.UsersEnabled != 2 || stats.UsersDisabled != 1 || stats.UsersAdmin != 2 || stats.UsersStandard != 1 {
		t.Fatalf("unexpected user stats: %+v", stats)
	}
	if stats.ActiveSessions != 1 || stats.ActiveAPITokens != 2 {
		t.Fatalf("unexpected session/token stats: %+v", stats)
	}
	if stats.DataSourcesEnabled != 3 || stats.DataSourcesDisabled != 1 || stats.SourcesSyncOK != 1 || stats.SourcesSyncError != 1 || stats.SourcesSyncPending != 1 {
		t.Fatalf("unexpected data source stats: %+v", stats)
	}
	if stats.FXRatesCount != 2 || stats.FXLastUpdatedAt == "" {
		t.Fatalf("unexpected FX stats: %+v", stats)
	}

	// ReplacePanelTrafficSnapshots deduplicates server_id safely in a transaction
	err = d.ReplacePanelTrafficSnapshots(ctx, u1.ID, "src-vf", []PanelTrafficSnapshot{
		{SourceID: "src-vf", Provider: "virtfusion", AccountName: "VF", ServerID: "101", ServerName: "node-a", UsedGB: 10, QuotaGB: 100, PercentUsed: 10},
		{SourceID: "src-vf", Provider: "virtfusion", AccountName: "VF", ServerID: "101", ServerName: "node-a-dup", UsedGB: 20, QuotaGB: 100, PercentUsed: 20},
		{SourceID: "src-vf", Provider: "virtfusion", AccountName: "VF", ServerID: "102", ServerName: "node-b", UsedGB: 30, QuotaGB: 100, PercentUsed: 30},
	})
	if err != nil {
		t.Fatalf("replace panel traffic failed: %v", err)
	}
	if snaps, _ := d.ListPanelTrafficSnapshots(ctx, u1.ID); len(snaps) != 2 {
		t.Fatalf("expected 2 deduped panel traffic rows, got %d", len(snaps))
	}

	// UpsertDomainRecord: RDAP must preserve registrar auto_renew & source_type while updating expires_at
	if err := d.UpsertDomainRecord(ctx, &DomainRecord{
		UserID: u1.ID, SourceID: "cf-1", Domain: "keep-renew.dev", Registrar: "Cloudflare Registrar",
		ExpiresAt: "2027-01-01T00:00:00Z", AutoRenew: true, SourceType: "cloudflare",
	}); err != nil {
		t.Fatalf("upsert registrar domain: %v", err)
	}
	if err := d.UpsertDomainRecord(ctx, &DomainRecord{
		UserID: u1.ID, Domain: "keep-renew.dev", Registrar: "Cloudflare, Inc.",
		ExpiresAt: "2028-01-01T00:00:00Z", AutoRenew: false, SourceType: "rdap",
	}); err != nil {
		t.Fatalf("upsert rdap domain: %v", err)
	}
	doms, err := d.ListDomainRecords(ctx, u1.ID)
	if err != nil || len(doms) != 1 {
		t.Fatalf("expected 1 domain, got %+v err=%v", doms, err)
	}
	if !doms[0].AutoRenew || doms[0].SourceType != "cloudflare" || doms[0].ExpiresAt != "2028-01-01T00:00:00Z" || doms[0].Registrar != "Cloudflare Registrar" {
		t.Fatalf("RDAP clobbered registrar metadata: %+v", doms[0])
	}

	// UpsertSyncedDomainSubscription: create, preserve user edits, dedup manual sub, protect auto_renew from RDAP
	if err := d.UpsertSyncedDomainSubscription(ctx, &Subscription{
		UserID: u1.ID, Name: "example-reg.dev", Vendor: "Spaceship", Currency: "USD",
		NextRenewalDate: "2027-06-01", AutoRenew: true, LinkedEntity: "example-reg.dev",
	}, true); err != nil {
		t.Fatalf("upsert new domain sub: %v", err)
	}
	subs1, err := d.ListSubscriptions(ctx, u1.ID)
	if err != nil || len(subs1) != 1 || subs1[0].BillingCycle != "annual" || subs1[0].Category != "domain" || subs1[0].ExternalRef != "domain:example-reg.dev" || !subs1[0].AutoRenew {
		t.Fatalf("unexpected synced domain sub: %+v err=%v", subs1, err)
	}
	// Simulate user editing name, amount, currency, cycle, status, notes
	edited := subs1[0]
	edited.Name = "Primary Dev Domain"
	edited.Amount = 10.18
	edited.Currency = "EUR"
	edited.BillingCycle = "biennial"
	edited.Status = "paused"
	edited.Notes = "keep note"
	if err := d.UpdateSubscription(ctx, &edited); err != nil {
		t.Fatalf("edit domain sub: %v", err)
	}
	// RDAP re-sync (updateAutoRenew=false) updates expiry without clobbering user edits or auto_renew
	if err := d.UpsertSyncedDomainSubscription(ctx, &Subscription{
		UserID: u1.ID, Name: "example-reg.dev", Vendor: "Spaceship, Inc.", Currency: "CNY",
		NextRenewalDate: "2028-06-01", AutoRenew: false, LinkedEntity: "example-reg.dev",
	}, false); err != nil {
		t.Fatalf("rdap upsert domain sub: %v", err)
	}
	subsAfter, _ := d.ListSubscriptions(ctx, u1.ID)
	if len(subsAfter) != 1 {
		t.Fatalf("expected 1 deduped domain sub, got %d", len(subsAfter))
	}
	got := subsAfter[0]
	if got.Name != "Primary Dev Domain" || got.Amount != 10.18 || got.Currency != "EUR" || got.BillingCycle != "biennial" || got.Status != "paused" || got.Notes != "keep note" || !got.AutoRenew || got.NextRenewalDate != "2028-06-01" || got.Vendor != "spaceship" {
		t.Fatalf("re-sync clobbered user-edited domain sub: %+v", got)
	}
	// Dedup against an existing manual domain subscription
	if err := d.CreateSubscription(ctx, &Subscription{
		UserID: u1.ID, Name: "manual.org", Category: "domain", Vendor: "Dynadot",
		Currency: "USD", Amount: 9.99, BillingCycle: "annual", Status: "active", LinkedEntity: "manual.org",
	}); err != nil {
		t.Fatalf("create manual domain sub: %v", err)
	}
	if err := d.UpsertSyncedDomainSubscription(ctx, &Subscription{
		UserID: u1.ID, Name: "manual.org", Vendor: "Dynadot", Currency: "USD",
		NextRenewalDate: "2027-09-09", AutoRenew: true, LinkedEntity: "manual.org",
	}, true); err != nil {
		t.Fatalf("upsert onto manual domain sub: %v", err)
	}
	if subsDedup, _ := d.ListSubscriptions(ctx, u1.ID); len(subsDedup) != 2 {
		t.Fatalf("expected 2 total domain subs (no duplicate for manual.org), got %d", len(subsDedup))
	}
	// Cleanup so subsequent DeleteUser test starts from known state
	for _, s := range func() []Subscription { x, _ := d.ListSubscriptions(ctx, u1.ID); return x }() {
		_, _ = d.DeleteSubscription(ctx, u1.ID, s.ID)
	}

	// DeleteUser atomically wipes u1's records while preserving u2's records
	if err := d.CreateSubscription(ctx, &Subscription{UserID: u1.ID, Name: "U1 Sub", Category: "vps", Currency: "USD", Amount: 5}); err != nil {
		t.Fatalf("create u1 sub: %v", err)
	}
	if err := d.CreateSubscription(ctx, &Subscription{UserID: u2.ID, Name: "U2 Sub", Category: "vps", Currency: "USD", Amount: 9}); err != nil {
		t.Fatalf("create u2 sub: %v", err)
	}
	if err := d.DeleteUser(ctx, u1.ID); err != nil {
		t.Fatalf("delete u1: %v", err)
	}
	if gone, _ := d.GetUserByID(ctx, u1.ID); gone != nil {
		t.Fatalf("expected u1 deleted, got %+v", gone)
	}
	if s1, _ := d.ListSubscriptions(ctx, u1.ID); len(s1) != 0 {
		t.Fatalf("expected u1 subscriptions deleted, got %d", len(s1))
	}
	if s2, _ := d.ListSubscriptions(ctx, u2.ID); len(s2) != 1 {
		t.Fatalf("expected u2 subscription preserved, got %d", len(s2))
	}
	if p1, _ := d.ListPanelTrafficSnapshots(ctx, u1.ID); len(p1) != 0 {
		t.Fatalf("expected u1 panel traffic deleted, got %d", len(p1))
	}
	if d1, _ := d.ListDomainRecords(ctx, u1.ID); len(d1) != 0 {
		t.Fatalf("expected u1 domains deleted, got %d", len(d1))
	}
}

func TestPanelSubscriptionMatchingAndVendorUpgrade(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, "sqlite", filepath.Join(t.TempDir(), "panel_match.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = d.Close() }()

	u := &User{Username: "alice", Role: "admin", AuthProvider: "local", Enabled: true}
	if err := d.CreateUser(ctx, u); err != nil {
		t.Fatalf("create user: %v", err)
	}

	// 1. Existing synced subscription with generic vendor "virtfusion" should upgrade to data source name
	subGeneric := &Subscription{
		UserID: u.ID, Name: "Dear Desire", Category: "vps", Vendor: "virtfusion",
		BillingCycle: "monthly", Currency: "USD", Status: "active",
		LinkedEntity: "", TrafficQuotaGB: 3000, ExternalRef: "source:src-wawo:vf:uuid-1",
	}
	if err := d.UpsertSyncedSubscription(ctx, subGeneric); err != nil {
		t.Fatalf("insert subGeneric: %v", err)
	}
	if err := d.UpsertSyncedSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "Ignored New Name", Category: "vps", Vendor: "Wawo",
		BillingCycle: "monthly", Currency: "USD", Status: "active",
		LinkedEntity: "uuid-1", TrafficQuotaGB: 3000, TrafficResetDay: 10, ExternalRef: "source:src-wawo:vf:uuid-1",
	}); err != nil {
		t.Fatalf("upgrade subGeneric: %v", err)
	}
	got, _ := d.GetSubscription(ctx, u.ID, subGeneric.ID)
	if got.Vendor != "Wawo" || got.Name != "Dear Desire" || got.LinkedEntity != "uuid-1" || got.TrafficResetDay != 10 {
		t.Fatalf("unexpected upgraded sub: %+v", got)
	}

	// 2. User-customized vendor & name must NOT be overwritten on subsequent sync
	got.Name = "HK-Simple-2G-47"
	got.Vendor = "Wawo HK"
	got.LinkedEntity = "custom-host"
	if err := d.UpdateSubscription(ctx, got); err != nil {
		t.Fatalf("rename sub: %v", err)
	}
	if err := d.UpsertSyncedSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "Dear Desire", Category: "vps", Vendor: "OtherDefault",
		BillingCycle: "monthly", Currency: "USD", Status: "active",
		LinkedEntity: "uuid-1", TrafficQuotaGB: 3200, TrafficResetDay: 12, ExternalRef: "source:src-wawo:vf:uuid-1",
	}); err != nil {
		t.Fatalf("re-sync sub: %v", err)
	}
	got2, _ := d.GetSubscription(ctx, u.ID, subGeneric.ID)
	if got2.Name != "HK-Simple-2G-47" || got2.Vendor != "Wawo HK" || got2.LinkedEntity != "custom-host" || got2.TrafficQuotaGB != 3200 || got2.TrafficResetDay != 12 {
		t.Fatalf("user-customized fields were clobbered: %+v", got2)
	}

	// 3. MatchPanelSubscription matches ExternalRef first, then LinkedEntity (ServerID / Hostname / ServerName)
	manual := Subscription{
		ID: "m-1", Name: "My Manual VPS", Category: "vps", Vendor: "GreenCloud",
		Status: "active", LinkedEntity: "uuid-manual",
	}
	subs := []Subscription{*got2, manual}

	ptRef := PanelTrafficSnapshot{SourceID: "src-wawo", Provider: "virtfusion", AccountName: "Wawo", ServerID: "uuid-1", ServerName: "Dear Desire"}
	matched := MatchPanelSubscription(ptRef, subs)
	if matched == nil || matched.ID != got2.ID {
		t.Fatalf("expected ExternalRef match, got %+v", matched)
	}
	name, vendor, node := ResolvePanelDisplay(ptRef, matched)
	if name != "HK-Simple-2G-47" || vendor != "Wawo HK" || node != "custom-host" {
		t.Fatalf("unexpected ResolvePanelDisplay: name=%q vendor=%q node=%q", name, vendor, node)
	}

	ptUUID := PanelTrafficSnapshot{SourceID: "src-other", Provider: "virtfusion", AccountName: "GreenCloudVPS", ServerID: "uuid-manual", ServerName: "GreenCloud.999"}
	matchedManual := MatchPanelSubscription(ptUUID, subs)
	if matchedManual == nil || matchedManual.ID != manual.ID {
		t.Fatalf("expected UUID LinkedEntity match, got %+v", matchedManual)
	}
	name2, vendor2, _ := ResolvePanelDisplay(ptUUID, matchedManual)
	if name2 != "My Manual VPS" || vendor2 != "GreenCloud" {
		t.Fatalf("unexpected manual ResolvePanelDisplay: name=%q vendor=%q", name2, vendor2)
	}

	// Unmatched fallback
	ptUnmatched := PanelTrafficSnapshot{SourceID: "src-x", Provider: "virtfusion", AccountName: "HostX", ServerID: "id-x", ServerName: "raw-node", Hostname: "host-x.local"}
	n3, v3, node3 := ResolvePanelDisplay(ptUnmatched, nil)
	if n3 != "raw-node" || v3 != "HostX" || node3 != "host-x.local" {
		t.Fatalf("unexpected unmatched display: %q %q %q", n3, v3, node3)
	}

	// BillingCycle preservation: empty incoming cycle defaults to "monthly" on insert,
	// and never overwrites a user-changed "annual" cycle even when Amount > 0.
	txSub := &Subscription{
		UserID: u.ID, Name: "TX-LH-1", Category: "cloud_fixed", Vendor: "tencent",
		Currency: "CNY", Amount: 45, BillingCycle: "", Status: "active",
		LinkedEntity: "lhins-1", ExternalRef: "source:src-tx:inst:lhins-1",
	}
	if err := d.UpsertSyncedSubscription(ctx, txSub); err != nil {
		t.Fatalf("insert txSub: %v", err)
	}
	gotTX, _ := d.GetSubscription(ctx, u.ID, txSub.ID)
	if gotTX.BillingCycle != "monthly" {
		t.Fatalf("expected default monthly billing_cycle on insert, got %q", gotTX.BillingCycle)
	}
	gotTX.BillingCycle = "annual"
	if err := d.UpdateSubscription(ctx, gotTX); err != nil {
		t.Fatalf("update txSub cycle: %v", err)
	}
	if err := d.UpsertSyncedSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "TX-LH-1", Category: "cloud_fixed", Vendor: "tencent",
		Currency: "CNY", Amount: 50, BillingCycle: "", Status: "active",
		LinkedEntity: "lhins-1", ExternalRef: "source:src-tx:inst:lhins-1",
	}); err != nil {
		t.Fatalf("resync txSub empty cycle: %v", err)
	}
	gotTX2, _ := d.GetSubscription(ctx, u.ID, txSub.ID)
	if gotTX2.BillingCycle != "annual" || gotTX2.Amount != 50 {
		t.Fatalf("expected annual cycle preserved with updated amount=50, got %+v", gotTX2)
	}
	if err := d.UpsertSyncedSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "TX-LH-1", Category: "cloud_fixed", Vendor: "tencent",
		Currency: "CNY", Amount: 60, BillingCycle: "quarterly", Status: "active",
		LinkedEntity: "lhins-1", ExternalRef: "source:src-tx:inst:lhins-1",
	}); err != nil {
		t.Fatalf("resync txSub authoritative cycle: %v", err)
	}
	gotTX3, _ := d.GetSubscription(ctx, u.ID, txSub.ID)
	if gotTX3.BillingCycle != "quarterly" || gotTX3.Amount != 60 {
		t.Fatalf("expected authoritative quarterly cycle applied, got %+v", gotTX3)
	}

	// Pass 2 matches manual cloud_fixed subscriptions via LinkedEntity (e.g. Tencent Lighthouse)
	manualLH := Subscription{
		ID: "lh-manual-1", Name: "Manual Lighthouse", Category: "cloud_fixed", Vendor: "tencent",
		Status: "active", LinkedEntity: "lhins-manual",
	}
	ptLH := PanelTrafficSnapshot{SourceID: "src-tx-other", Provider: "tencent", AccountName: "tencent", ServerID: "lhins-manual", ServerName: "raw-lh"}
	if m := MatchPanelSubscription(ptLH, []Subscription{manualLH}); m == nil || m.ID != manualLH.ID {
		t.Fatalf("expected Pass 2 cloud_fixed LinkedEntity match, got %+v", m)
	}

	// Pass 2 tie-breaking: active > matching vendor > exact vps category
	tieSubs := []Subscription{
		{ID: "paused-match", Category: "vps", Vendor: "HostA", Status: "paused", LinkedEntity: "shared-node"},
		{ID: "active-cf", Category: "cloud_fixed", Vendor: "Other", Status: "active", LinkedEntity: "shared-node"},
		{ID: "active-vps", Category: "vps", Vendor: "Other", Status: "active", LinkedEntity: "shared-node"},
		{ID: "active-cf-vendor", Category: "cloud_fixed", Vendor: "HostA", Status: "active", LinkedEntity: "shared-node"},
	}
	ptTie := PanelTrafficSnapshot{SourceID: "src-tie", Provider: "virtfusion", AccountName: "HostA", ServerID: "shared-node"}
	if m := MatchPanelSubscription(ptTie, tieSubs); m == nil || m.ID != "active-cf-vendor" {
		t.Fatalf("expected active+vendor to beat active+vps and paused+vendor+vps, got %+v", m)
	}
	tieNoVendor := []Subscription{tieSubs[0], tieSubs[1], tieSubs[2]}
	if m := MatchPanelSubscription(ptTie, tieNoVendor); m == nil || m.ID != "active-vps" {
		t.Fatalf("expected active+vps to beat active+cloud_fixed, got %+v", m)
	}

	// Strict Pass 1 ExternalRef parsing (multi-colon server ID must not falsely match suffix)
	colonSub := Subscription{ID: "colon-sub", Category: "vps", Status: "active", ExternalRef: "source:src-c:inst:foo:1"}
	if m := MatchPanelSubscription(PanelTrafficSnapshot{SourceID: "src-c", ServerID: "1"}, []Subscription{colonSub}); m != nil {
		t.Fatalf("expected suffix '1' NOT to match 'foo:1', got %+v", m)
	}
	if m := MatchPanelSubscription(PanelTrafficSnapshot{SourceID: "src-c", ServerID: "foo:1"}, []Subscription{colonSub}); m == nil || m.ID != colonSub.ID {
		t.Fatalf("expected exact 'foo:1' match, got %+v", m)
	}

	// ResolvePanelDisplay prefers friendly ServerName over raw UUID LinkedEntity when Hostname is empty
	uuidSub := &Subscription{ID: "uuid-sub", Name: "HK-Main", Vendor: "Wawo", LinkedEntity: "b0833298-uuid"}
	ptUUIDNoHost := PanelTrafficSnapshot{SourceID: "src-w", Provider: "virtfusion", AccountName: "Wawo", ServerID: "b0833298-uuid", ServerName: "Dear Desire", Hostname: ""}
	rn, rv, rnode := ResolvePanelDisplay(ptUUIDNoHost, uuidSub)
	if rn != "HK-Main" || rv != "Wawo" || rnode != "Dear Desire" {
		t.Fatalf("expected ServerName 'Dear Desire' instead of raw UUID, got %q %q %q", rn, rv, rnode)
	}
	// When not renamed (name == ServerName), falls back to sub.LinkedEntity
	uuidUnrenamed := &Subscription{ID: "uuid-sub", Name: "Dear Desire", Vendor: "Wawo", LinkedEntity: "b0833298-uuid"}
	_, _, rnode2 := ResolvePanelDisplay(ptUUIDNoHost, uuidUnrenamed)
	if rnode2 != "b0833298-uuid" {
		t.Fatalf("expected fallback to LinkedEntity when ServerName == name, got %q", rnode2)
	}

	// Placeholder name, cloud_fixed category, and $0 default monthly cycle upgrade cleanly on richer sync
	aliPlaceholder := &Subscription{
		UserID: u.ID, Name: "ACE_EWEB (b8b54402ff2e4a81a1)", Category: "cloud_fixed", Vendor: "aliyun",
		Currency: "CNY", Amount: 0, BillingCycle: "monthly", Status: "active",
		LinkedEntity: "b8b54402ff2e4a81a1", ExternalRef: "source:src-ali:inst:b8b54402ff2e4a81a1",
	}
	if err := d.UpsertSyncedSubscription(ctx, aliPlaceholder); err != nil {
		t.Fatalf("insert aliPlaceholder: %v", err)
	}
	if err := d.UpsertSyncedSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "hz-swas-web", Category: "vps", Vendor: "aliyun",
		Currency: "CNY", Amount: 0, BillingCycle: "annual", Status: "active",
		LinkedEntity: "b8b54402ff2e4a81a1", ExternalRef: "source:src-ali:inst:b8b54402ff2e4a81a1",
		TrafficQuotaGB: 1024, TrafficResetDay: 10,
	}); err != nil {
		t.Fatalf("upgrade aliPlaceholder: %v", err)
	}
	gotAli, _ := d.GetSubscription(ctx, u.ID, aliPlaceholder.ID)
	if gotAli.Name != "hz-swas-web" || gotAli.Category != "vps" || gotAli.BillingCycle != "annual" || gotAli.TrafficQuotaGB != 1024 || gotAli.TrafficResetDay != 10 {
		t.Fatalf("expected placeholder upgraded, got %+v", gotAli)
	}
	// User-renamed title must be preserved on subsequent sync
	gotAli.Name = "我的主力轻量"
	if err := d.UpdateSubscription(ctx, gotAli); err != nil {
		t.Fatalf("rename ali sub: %v", err)
	}
	if err := d.UpsertSyncedSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "hz-swas-web-renamed-remote", Category: "vps", Vendor: "aliyun",
		Currency: "CNY", Amount: 0, BillingCycle: "monthly", Status: "active",
		LinkedEntity: "b8b54402ff2e4a81a1", ExternalRef: "source:src-ali:inst:b8b54402ff2e4a81a1",
	}); err != nil {
		t.Fatalf("resync renamed ali sub: %v", err)
	}
	gotAli2, _ := d.GetSubscription(ctx, u.ID, aliPlaceholder.ID)
	if gotAli2.Name != "我的主力轻量" {
		t.Fatalf("expected user-renamed name preserved, got %q", gotAli2.Name)
	}
}

func TestNormalizeVendorAndAutoHeal(t *testing.T) {
	cases := map[string]string{
		"Alibaba Cloud":         "aliyun",
		"阿里云":                   "aliyun",
		"HiChina (China)":       "aliyun",
		"Tencent Cloud":         "tencent",
		"DNSPod, Inc.":          "tencent",
		"Huawei Cloud":          "huawei",
		"AWS Route 53":          "aws",
		"Amazon Registrar, Inc.": "aws",
		"Google Cloud":          "gcp",
		"Cloudflare Registrar":  "cloudflare",
		"Cloudflare, Inc.":      "cloudflare",
		"Spaceship, Inc.":       "spaceship",
		"Dynadot LLC":           "dynadot",
		"Sav.com, LLC":          "sav",
		"Homelab Power":         "homelab_power",
		"机房电费":                  "homelab_power",
		"SiliconFlow":           "siliconflow",
		"硅基流动":                  "siliconflow",
		// Must NOT corrupt custom vendors or unrelated words
		"SavingClub":    "SavingClub",
		"China Telecom": "China Telecom",
		"GreenCloudVPS": "GreenCloudVPS",
		"Porkbun LLC":   "Porkbun LLC",
		"Wawo":          "Wawo",
		"":              "",
	}
	for in, want := range cases {
		if got := NormalizeVendor(in); got != want {
			t.Errorf("NormalizeVendor(%q) = %q, want %q", in, got, want)
		}
	}
	if !IsSameVendor("Alibaba Cloud", "aliyun") || !IsSameVendor("Spaceship, Inc.", "spaceship") || IsSameVendor("SavingClub", "sav") {
		t.Fatalf("IsSameVendor mismatch")
	}

	ctx := context.Background()
	d, err := Open(ctx, "sqlite", filepath.Join(t.TempDir(), "vendor_heal.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = d.Close() }()
	u := &User{Username: "heal-user", Role: "admin", Enabled: true}
	_ = d.CreateUser(ctx, u)

	// Legacy alias vendor auto-heals on UpsertSyncedSubscription & UpsertSyncedDomainSubscription
	sub := &Subscription{
		UserID: u.ID, Name: "ECS-1", Category: "cloud_fixed", Vendor: "Alibaba Cloud",
		Currency: "CNY", Amount: 100, BillingCycle: "monthly", ExternalRef: "source:s-ali:inst:i-1",
	}
	_ = d.UpsertSyncedSubscription(ctx, sub)
	_ = d.UpsertSyncedSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "ECS-1", Category: "cloud_fixed", Vendor: "aliyun",
		Currency: "CNY", Amount: 100, BillingCycle: "monthly", ExternalRef: "source:s-ali:inst:i-1",
	})
	if got, _ := d.GetSubscription(ctx, u.ID, sub.ID); got.Vendor != "aliyun" {
		t.Fatalf("expected auto-healed vendor 'aliyun', got %q", got.Vendor)
	}

	dom := &Subscription{
		UserID: u.ID, Name: "example.org", Category: "domain", Vendor: "Spaceship, Inc.",
		Currency: "USD", Amount: 10, BillingCycle: "annual", LinkedEntity: "example.org",
	}
	_ = d.UpsertSyncedDomainSubscription(ctx, dom, true)
	_ = d.UpsertSyncedDomainSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "example.org", Category: "domain", Vendor: "spaceship",
		Currency: "USD", Amount: 10, BillingCycle: "annual", LinkedEntity: "example.org",
	}, true)
	if got, _ := d.GetSubscription(ctx, u.ID, dom.ID); got.Vendor != "spaceship" {
		t.Fatalf("expected auto-healed domain vendor 'spaceship', got %q", got.Vendor)
	}

	// Custom vendor edit MUST NOT be overwritten
	custom := &Subscription{
		UserID: u.ID, Name: "custom.net", Category: "domain", Vendor: "My Reseller",
		Currency: "USD", Amount: 12, BillingCycle: "annual", LinkedEntity: "custom.net",
	}
	_ = d.UpsertSyncedDomainSubscription(ctx, custom, true)
	_ = d.UpsertSyncedDomainSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "custom.net", Category: "domain", Vendor: "cloudflare",
		Currency: "USD", Amount: 12, BillingCycle: "annual", LinkedEntity: "custom.net",
	}, true)
	if got, _ := d.GetSubscription(ctx, u.ID, custom.ID); got.Vendor != "My Reseller" {
		t.Fatalf("expected custom vendor preserved, got %q", got.Vendor)
	}

	// SyncDataSourceRename updates snapshots and multi-vendor panel subscriptions
	_ = d.InsertCloudSnapshot(ctx, &CloudSnapshot{UserID: u.ID, SourceID: "src-vf", Provider: "virtfusion", AccountName: "OldPanel"})
	_ = d.InsertAICreditSnapshot(ctx, &AICreditSnapshot{UserID: u.ID, SourceID: "src-vf", Provider: "virtfusion", AccountName: "OldPanel"})
	_ = d.ReplacePanelTrafficSnapshots(ctx, u.ID, "src-vf", []PanelTrafficSnapshot{
		{SourceID: "src-vf", Provider: "virtfusion", AccountName: "OldPanel", ServerID: "1", ServerName: "s1", UsedGB: 1, QuotaGB: 10, PercentUsed: 10},
	})
	panelSub := &Subscription{
		UserID: u.ID, Name: "s1", Category: "vps", Vendor: "OldPanel",
		Currency: "USD", Amount: 5, BillingCycle: "monthly", ExternalRef: "source:src-vf:vf:1",
	}
	_ = d.CreateSubscription(ctx, panelSub)
	customPanelSub := &Subscription{
		UserID: u.ID, Name: "s2", Category: "vps", Vendor: "CustomBrand",
		Currency: "USD", Amount: 5, BillingCycle: "monthly", ExternalRef: "source:src-vf:vf:2",
	}
	_ = d.CreateSubscription(ctx, customPanelSub)

	if err := d.SyncDataSourceRename(ctx, u.ID, "src-vf", "OldPanel", "NewPanel", true); err != nil {
		t.Fatalf("SyncDataSourceRename: %v", err)
	}
	if cs, _ := d.ListLatestCloudSnapshots(ctx, u.ID); len(cs) != 1 || cs[0].AccountName != "NewPanel" {
		t.Fatalf("expected cloud snapshot renamed, got %+v", cs)
	}
	if pts, _ := d.ListPanelTrafficSnapshots(ctx, u.ID); len(pts) != 1 || pts[0].AccountName != "NewPanel" {
		t.Fatalf("expected panel traffic renamed, got %+v", pts)
	}
	if got, _ := d.GetSubscription(ctx, u.ID, panelSub.ID); got.Vendor != "NewPanel" {
		t.Fatalf("expected panel sub vendor renamed to NewPanel, got %q", got.Vendor)
	}
	if got, _ := d.GetSubscription(ctx, u.ID, customPanelSub.ID); got.Vendor != "CustomBrand" {
		t.Fatalf("expected custom panel sub vendor preserved, got %q", got.Vendor)
	}

	// prometheus_node persists independently from linked_entity and survives UpsertSyncedSubscription
	promSub := &Subscription{
		UserID: u.ID, Name: "sh-ecs", Category: "vps", Vendor: "aliyun",
		Currency: "CNY", Amount: 50, BillingCycle: "monthly",
		LinkedEntity: "i-bp1ecs123", ExternalRef: "source:src-ali:inst:i-bp1ecs123",
	}
	if promSub.EffectivePrometheusNode() != "i-bp1ecs123" {
		t.Fatalf("expected fallback to LinkedEntity, got %q", promSub.EffectivePrometheusNode())
	}
	if err := d.CreateSubscription(ctx, promSub); err != nil {
		t.Fatalf("create promSub: %v", err)
	}
	promSub.PrometheusNode = "sh-ecs-01"
	if err := d.UpdateSubscription(ctx, promSub); err != nil {
		t.Fatalf("update promSub: %v", err)
	}
	if err := d.UpsertSyncedSubscription(ctx, &Subscription{
		UserID: u.ID, Name: "sh-ecs", Category: "vps", Vendor: "aliyun",
		Currency: "CNY", Amount: 60, BillingCycle: "monthly",
		LinkedEntity: "i-bp1ecs123", ExternalRef: "source:src-ali:inst:i-bp1ecs123",
	}); err != nil {
		t.Fatalf("resync promSub: %v", err)
	}
	gotProm, _ := d.GetSubscription(ctx, u.ID, promSub.ID)
	if gotProm.LinkedEntity != "i-bp1ecs123" || gotProm.PrometheusNode != "sh-ecs-01" || gotProm.EffectivePrometheusNode() != "sh-ecs-01" || gotProm.Amount != 60 {
		t.Fatalf("expected prometheus_node preserved across cloud sync, got %+v", gotProm)
	}
}

func TestFloat64PrecisionAndPostgresV5Migration(t *testing.T) {
	realRe := regexp.MustCompile(`(?i)\bREAL\b`)
	for _, m := range migrations {
		for _, stmt := range m.statements {
			if realRe.MatchString(stmt) {
				t.Fatalf("migration v%d still contains REAL column type: %s", m.version, stmt)
			}
		}
	}

	var v5 *migration
	for i := range migrations {
		if migrations[i].version == 5 {
			v5 = &migrations[i]
			break
		}
	}
	if v5 == nil {
		t.Fatalf("expected migration v5 to exist")
	}
	if v5.driver != "postgres" {
		t.Fatalf("expected migration v5 driver=postgres, got %q", v5.driver)
	}
	if len(v5.statements) == 0 || v5.statements[0] != "SET LOCAL extra_float_digits = 1" {
		t.Fatalf("expected migration v5 to start with SET LOCAL extra_float_digits = 1, got %#v", v5.statements)
	}
	joined := strings.Join(v5.statements, "\n")
	wantCols := map[string][]string{
		"exchange_rates":          {"rate_to_usd", "manual_override"},
		"cloud_snapshots":         {"balance", "cash_balance", "credit_balance", "credits_applied", "mtd_spend", "traffic_remaining_gb", "traffic_total_gb"},
		"ai_credit_snapshots":     {"remaining_balance", "total_usage"},
		"subscriptions":           {"amount", "traffic_quota_gb"},
		"bills":                   {"list_amount", "discount_amount", "paid_amount", "base_amount", "fx_rate", "usage_kwh"},
		"vps_traffic_snapshots":   {"used_gb", "quota_gb", "percent_used"},
		"panel_traffic_snapshots": {"used_gb", "quota_gb", "percent_used"},
		"monthly_spend_history":   {"fixed_amount", "cloud_amount", "electricity_amount", "total_amount"},
	}
	for tbl, cols := range wantCols {
		if !strings.Contains(joined, "ALTER TABLE "+tbl) {
			t.Fatalf("migration v5 missing ALTER TABLE %s", tbl)
		}
		for _, col := range cols {
			clause := "ALTER COLUMN " + col + " TYPE DOUBLE PRECISION USING " + col + "::text::double precision"
			if !strings.Contains(joined, clause) {
				t.Fatalf("migration v5 missing clause for %s.%s: %s", tbl, col, clause)
			}
		}
	}

	ctx := context.Background()
	d, err := Open(ctx, "sqlite", filepath.Join(t.TempDir(), "float64.db"))
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = d.Close() }()

	var v5Count int
	if err := d.QueryRow(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 5`).Scan(&v5Count); err != nil || v5Count != 1 {
		t.Fatalf("expected schema_migrations to record v5 on sqlite, count=%d err=%v", v5Count, err)
	}
	// Idempotent re-migrate
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}

	u := &User{Username: "fp-user", Role: "admin", Enabled: true}
	if err := d.CreateUser(ctx, u); err != nil {
		t.Fatalf("create user: %v", err)
	}
	sub := &Subscription{
		UserID: u.ID, Name: "Exact Sub", Category: "vps", Currency: "USD",
		Amount: 11.94, BillingCycle: "monthly", Status: "active",
	}
	if err := d.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("create sub: %v", err)
	}
	gotSub, err := d.GetSubscription(ctx, u.ID, sub.ID)
	if err != nil || gotSub == nil || gotSub.Amount != 11.94 {
		t.Fatalf("expected exact subscription amount 11.94, got %+v err=%v", gotSub, err)
	}
	bill := &Bill{
		UserID: u.ID, SubscriptionID: sub.ID, Title: "Exact Bill", Category: "vps",
		PaidDate: "2026-12-28", ListAmount: 11.94, PaidAmount: 11.94, Currency: "USD",
		BaseAmount: 11.94, BaseCurrency: "USD", FXRate: 1, FXSource: "auto",
	}
	if err := d.CreateBill(ctx, bill); err != nil {
		t.Fatalf("create bill: %v", err)
	}
	gotBills, err := d.ListBills(ctx, u.ID, sub.ID)
	if err != nil || len(gotBills) != 1 || gotBills[0].PaidAmount != 11.94 {
		t.Fatalf("expected exact bill paid_amount 11.94, got %+v err=%v", gotBills, err)
	}
	if err := d.UpsertExchangeRate(ctx, "VND", 0.00003937); err != nil {
		t.Fatalf("upsert exchange rate: %v", err)
	}
	rates, err := d.ListExchangeRates(ctx)
	if err != nil {
		t.Fatalf("list exchange rates: %v", err)
	}
	foundVND := false
	for _, r := range rates {
		if r.Currency == "VND" {
			foundVND = true
			if r.RateToUSD != 0.00003937 {
				t.Fatalf("expected exact VND rate 0.00003937, got %.12f", r.RateToUSD)
			}
		}
	}
	if !foundVND {
		t.Fatalf("expected VND rate to be persisted")
	}
}

func TestEntryDraftsCRUDAndIsolation(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, "sqlite", filepath.Join(t.TempDir(), "drafts.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = d.Close() }()

	u1 := &User{Username: "alice", Role: "admin", AuthProvider: "local", Enabled: true}
	u2 := &User{Username: "bob", Role: "user", AuthProvider: "local", Enabled: true}
	if err := d.CreateUser(ctx, u1); err != nil {
		t.Fatalf("create u1: %v", err)
	}
	if err := d.CreateUser(ctx, u2); err != nil {
		t.Fatalf("create u2: %v", err)
	}

	dr := &EntryDraft{
		UserID:      u1.ID,
		Source:      "mcp",
		Title:       "Draft VPS",
		Action:      "create_subscription",
		PayloadJSON: `{"name":"Draft VPS","amount":12,"currency":"USD"}`,
		Note:        "pending review",
	}
	if err := d.CreateEntryDraft(ctx, dr); err != nil {
		t.Fatalf("create draft: %v", err)
	}
	if cnt, err := d.CountPendingEntryDrafts(ctx, u1.ID); err != nil || cnt != 1 {
		t.Fatalf("expected pending count 1, got %d err=%v", cnt, err)
	}
	if other, err := d.GetEntryDraft(ctx, u2.ID, dr.ID); err != nil || other != nil {
		t.Fatalf("expected cross-user get nil, got %+v err=%v", other, err)
	}
	if deleted, err := d.DeleteEntryDraft(ctx, u2.ID, dr.ID); err != nil || deleted {
		t.Fatalf("expected cross-user delete false, got %v err=%v", deleted, err)
	}
	dr.Title = "Updated Draft VPS"
	dr.Status = "applied"
	if err := d.UpdateEntryDraft(ctx, dr); err != nil {
		t.Fatalf("update draft: %v", err)
	}
	if cnt, _ := d.CountPendingEntryDrafts(ctx, u1.ID); cnt != 0 {
		t.Fatalf("expected pending count 0 after applied, got %d", cnt)
	}
	items, err := d.ListEntryDrafts(ctx, u1.ID, "applied")
	if err != nil || len(items) != 1 || items[0].Title != "Updated Draft VPS" {
		t.Fatalf("list applied drafts failed: %+v err=%v", items, err)
	}
	if ok, err := d.DeleteEntryDraft(ctx, u1.ID, dr.ID); err != nil || !ok {
		t.Fatalf("delete draft failed: %v %v", ok, err)
	}
}

func TestEmailInboxesAndMessagesCRUD(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, "sqlite", filepath.Join(t.TempDir(), "email.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = d.Close() }()

	u1 := &User{Username: "alice", Role: "admin", AuthProvider: "local", Enabled: true}
	u2 := &User{Username: "bob", Role: "user", AuthProvider: "local", Enabled: true}
	if err := d.CreateUser(ctx, u1); err != nil {
		t.Fatalf("create u1: %v", err)
	}
	if err := d.CreateUser(ctx, u2); err != nil {
		t.Fatalf("create u2: %v", err)
	}

	inbox := &EmailInbox{
		UserID:   u1.ID,
		Name:     "Primary IMAP",
		Host:     "imap.example.com",
		Port:     993,
		UseTLS:   true,
		Username: "alice@example.com",
		Enabled:  true,
	}
	if err := d.CreateEmailInbox(ctx, inbox); err != nil {
		t.Fatalf("create inbox: %v", err)
	}
	if other, err := d.GetEmailInbox(ctx, u2.ID, inbox.ID); err != nil || other != nil {
		t.Fatalf("expected cross-user get nil, got %+v err=%v", other, err)
	}
	if err := d.UpdateEmailInboxSyncState(ctx, u1.ID, inbox.ID, 42, "2026-12-29T10:00:00Z", "ok", ""); err != nil {
		t.Fatalf("update sync state: %v", err)
	}
	gotInbox, err := d.GetEmailInbox(ctx, u1.ID, inbox.ID)
	if err != nil || gotInbox == nil || gotInbox.LastUID != 42 || gotInbox.LastStatus != "ok" {
		t.Fatalf("unexpected inbox after sync state update: %+v err=%v", gotInbox, err)
	}

	msg := &EmailMessage{
		UserID:        u1.ID,
		InboxID:       inbox.ID,
		MessageID:     "<inv-1@hetzner.com>",
		IMAPUID:       42,
		FromAddr:      "billing@hetzner.com",
		Subject:       "Invoice #INV-1",
		ReceivedAt:    "2026-12-29T09:59:00Z",
		Stage:         "notice",
		MergeStatus:   "awaiting_payment",
		InvoiceKey:    "hetzner:inv-1",
		InvoiceNumber: "INV-1",
		Vendor:        "hetzner",
		Amount:        4.51,
		Currency:      "EUR",
		DueDate:       "2027-01-05",
		Summary:       "Upcoming Hetzner renewal",
	}
	if err := d.InsertEmailMessage(ctx, msg); err != nil {
		t.Fatalf("insert email message: %v", err)
	}
	if has, err := d.HasEmailMessage(ctx, u1.ID, inbox.ID, msg.MessageID); err != nil || !has {
		t.Fatalf("expected HasEmailMessage true, got %v err=%v", has, err)
	}
	if has, err := d.HasEmailMessage(ctx, u2.ID, inbox.ID, msg.MessageID); err != nil || has {
		t.Fatalf("expected cross-user HasEmailMessage false, got %v err=%v", has, err)
	}
	thread, err := d.FindEmailMessagesByInvoiceKey(ctx, u1.ID, "hetzner:inv-1")
	if err != nil || len(thread) != 1 || thread[0].Amount != 4.51 {
		t.Fatalf("unexpected thread lookup: %+v err=%v", thread, err)
	}
	if deleted, err := d.DeleteEmailInbox(ctx, u1.ID, inbox.ID); err != nil || !deleted {
		t.Fatalf("delete inbox failed: %v %v", deleted, err)
	}
}

func TestV9OneOffAmountMigrationAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v8_to_v9.db")
	sqldb, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	raw := &DB{SQL: sqldb, Driver: "sqlite"}
	if _, err := raw.Exec(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, m := range migrations {
		if m.version >= 9 {
			continue
		}
		if m.driver != "" && m.driver != "sqlite" {
			continue
		}
		for _, stmt := range m.statements {
			if _, err := raw.Exec(ctx, stmt); err != nil {
				t.Fatalf("apply v%d: %v", m.version, err)
			}
		}
		if _, err := raw.Exec(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, '2026-12-01T00:00:00Z')`, m.version); err != nil {
			t.Fatalf("record v%d: %v", m.version, err)
		}
	}
	if _, err := raw.Exec(ctx, `INSERT INTO monthly_spend_history (user_id, month, currency, fixed_amount, cloud_amount, electricity_amount, total_amount, updated_at)
		VALUES ('u1', '2026-11', 'CNY', 100, 20, 30, 150, '2026-11-30T00:00:00Z')`); err != nil {
		t.Fatalf("seed v8 monthly_spend_history: %v", err)
	}
	_ = raw.Close()

	// Upgrade v8 -> v9
	d, err := Open(ctx, "sqlite", dbPath)
	if err != nil {
		t.Fatalf("upgrade v8 -> v9: %v", err)
	}
	defer func() { _ = d.Close() }()

	hist, err := d.ListMonthlySpendHistory(ctx, "u1", 12)
	if err != nil || len(hist) != 1 || hist[0].OneOffAmount != 0 || hist[0].TotalAmount != 150 {
		t.Fatalf("expected existing row backfilled with one_off_amount=0, got %+v err=%v", hist, err)
	}

	// Upsert & conflict update round-trip
	if err := d.UpsertMonthlySpend(ctx, &MonthlySpendHistory{
		UserID: "u1", Month: "2026-12", Currency: "CNY",
		FixedAmount: 120, CloudAmount: 10, ElectricityAmount: 40, OneOffAmount: 55.5, TotalAmount: 225.5,
	}); err != nil {
		t.Fatalf("upsert one_off_amount: %v", err)
	}
	if err := d.UpsertMonthlySpend(ctx, &MonthlySpendHistory{
		UserID: "u1", Month: "2026-12", Currency: "CNY",
		FixedAmount: 120, CloudAmount: 10, ElectricityAmount: 40, OneOffAmount: 72.25, TotalAmount: 242.25,
	}); err != nil {
		t.Fatalf("update one_off_amount on conflict: %v", err)
	}
	hist2, err := d.ListMonthlySpendHistory(ctx, "u1", 12)
	if err != nil || len(hist2) != 2 || hist2[1].OneOffAmount != 72.25 || hist2[1].TotalAmount != 242.25 {
		t.Fatalf("unexpected round-trip history: %+v err=%v", hist2, err)
	}
}
