package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// --- Subscriptions ---

func normalizeTags(s *Subscription) {
	if s.Tags != nil {
		b, err := json.Marshal(s.Tags)
		if err == nil {
			s.TagsJSON = string(b)
		}
	}
	if s.TagsJSON == "" {
		s.TagsJSON = "[]"
	}
}

func hydrateTags(s *Subscription) {
	if s.TagsJSON == "" {
		s.Tags = []string{}
		return
	}
	var tags []string
	if err := json.Unmarshal([]byte(s.TagsJSON), &tags); err == nil {
		s.Tags = tags
	} else {
		s.Tags = []string{}
	}
}

func (d *DB) ListSubscriptions(ctx context.Context, userID string) ([]Subscription, error) {
	rows, err := d.Query(ctx, `SELECT id, user_id, name, category, vendor, billing_type, currency, amount, billing_cycle,
		custom_cycle_months, next_renewal_date, auto_renew, status, linked_entity, traffic_quota_gb,
		traffic_reset_day, traffic_mode, tags_json, notes, external_ref, created_at, updated_at
		FROM subscriptions WHERE user_id = ? ORDER BY CASE WHEN next_renewal_date = '' THEN 1 ELSE 0 END, next_renewal_date ASC, name ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Subscription
	for rows.Next() {
		var s Subscription
		var ar int
		if err := rows.Scan(&s.ID, &s.UserID, &s.Name, &s.Category, &s.Vendor, &s.BillingType, &s.Currency, &s.Amount,
			&s.BillingCycle, &s.CustomCycleMonths, &s.NextRenewalDate, &ar, &s.Status, &s.LinkedEntity,
			&s.TrafficQuotaGB, &s.TrafficResetDay, &s.TrafficMode, &s.TagsJSON, &s.Notes, &s.ExternalRef, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		s.AutoRenew = intToBool(ar)
		hydrateTags(&s)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) GetSubscription(ctx context.Context, userID, id string) (*Subscription, error) {
	var s Subscription
	var ar int
	err := d.QueryRow(ctx, `SELECT id, user_id, name, category, vendor, billing_type, currency, amount, billing_cycle,
		custom_cycle_months, next_renewal_date, auto_renew, status, linked_entity, traffic_quota_gb,
		traffic_reset_day, traffic_mode, tags_json, notes, external_ref, created_at, updated_at
		FROM subscriptions WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&s.ID, &s.UserID, &s.Name, &s.Category, &s.Vendor, &s.BillingType, &s.Currency, &s.Amount,
			&s.BillingCycle, &s.CustomCycleMonths, &s.NextRenewalDate, &ar, &s.Status, &s.LinkedEntity,
			&s.TrafficQuotaGB, &s.TrafficResetDay, &s.TrafficMode, &s.TagsJSON, &s.Notes, &s.ExternalRef, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.AutoRenew = intToBool(ar)
	hydrateTags(&s)
	return &s, nil
}

func (d *DB) CreateSubscription(ctx context.Context, s *Subscription) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.Status == "" {
		s.Status = "active"
	}
	if s.BillingType == "" {
		s.BillingType = "fixed"
	}
	if s.BillingCycle == "" {
		s.BillingCycle = "monthly"
	}
	if s.CustomCycleMonths <= 0 {
		s.CustomCycleMonths = 1
	}
	if s.Currency == "" {
		s.Currency = "CNY"
	}
	if s.TrafficResetDay < 1 || s.TrafficResetDay > 31 {
		s.TrafficResetDay = 1
	}
	if s.TrafficMode == "" {
		s.TrafficMode = "both"
	}
	normalizeTags(s)
	now := NowRFC3339()
	s.CreatedAt = now
	s.UpdatedAt = now
	_, err := d.Exec(ctx, `INSERT INTO subscriptions
		(id, user_id, name, category, vendor, billing_type, currency, amount, billing_cycle, custom_cycle_months,
		next_renewal_date, auto_renew, status, linked_entity, traffic_quota_gb, traffic_reset_day,
		traffic_mode, tags_json, notes, external_ref, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.UserID, s.Name, s.Category, s.Vendor, s.BillingType, s.Currency, s.Amount, s.BillingCycle,
		s.CustomCycleMonths, s.NextRenewalDate, boolToInt(s.AutoRenew), s.Status, s.LinkedEntity,
		s.TrafficQuotaGB, s.TrafficResetDay, s.TrafficMode, s.TagsJSON, s.Notes, s.ExternalRef, s.CreatedAt, s.UpdatedAt)
	return err
}

func (d *DB) UpdateSubscription(ctx context.Context, s *Subscription) error {
	if s.CustomCycleMonths <= 0 {
		s.CustomCycleMonths = 1
	}
	if s.TrafficResetDay < 1 || s.TrafficResetDay > 31 {
		s.TrafficResetDay = 1
	}
	if s.TrafficMode == "" {
		s.TrafficMode = "both"
	}
	normalizeTags(s)
	s.UpdatedAt = NowRFC3339()
	_, err := d.Exec(ctx, `UPDATE subscriptions SET
		name = ?, category = ?, vendor = ?, billing_type = ?, currency = ?, amount = ?,
		billing_cycle = ?, custom_cycle_months = ?, next_renewal_date = ?, auto_renew = ?,
		status = ?, linked_entity = ?, traffic_quota_gb = ?, traffic_reset_day = ?,
		traffic_mode = ?, tags_json = ?, notes = ?, external_ref = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		s.Name, s.Category, s.Vendor, s.BillingType, s.Currency, s.Amount,
		s.BillingCycle, s.CustomCycleMonths, s.NextRenewalDate, boolToInt(s.AutoRenew),
		s.Status, s.LinkedEntity, s.TrafficQuotaGB, s.TrafficResetDay,
		s.TrafficMode, s.TagsJSON, s.Notes, s.ExternalRef, s.UpdatedAt, s.ID, s.UserID)
	return err
}

// UpsertSyncedSubscription inserts or refreshes a subscription synced from a cloud data source.
// When updating an existing record matched by (user_id, external_ref), user-editable fields (name,
// linked_entity, traffic_quota_gb, tags, notes, status) are preserved.
func (d *DB) UpsertSyncedSubscription(ctx context.Context, s *Subscription) error {
	if s.ExternalRef == "" {
		return fmt.Errorf("external_ref is required for synced subscription")
	}
	var existingID, existingRenewal, existingCur, existingCycle string
	var existingAmt, existingQuota float64
	err := d.QueryRow(ctx, `SELECT id, next_renewal_date, amount, currency, billing_cycle, traffic_quota_gb FROM subscriptions WHERE user_id = ? AND external_ref = ? LIMIT 1`, s.UserID, s.ExternalRef).
		Scan(&existingID, &existingRenewal, &existingAmt, &existingCur, &existingCycle, &existingQuota)
	if errors.Is(err, sql.ErrNoRows) {
		return d.CreateSubscription(ctx, s)
	}
	if err != nil {
		return err
	}
	s.ID = existingID
	nextRenewal := existingRenewal
	if s.NextRenewalDate != "" {
		nextRenewal = s.NextRenewalDate
	}
	amt := existingAmt
	cur := existingCur
	cycle := existingCycle
	if s.Amount > 0 {
		amt = s.Amount
		if s.Currency != "" {
			cur = s.Currency
		}
		if s.BillingCycle != "" {
			cycle = s.BillingCycle
		}
	}
	quota := existingQuota
	if s.TrafficQuotaGB > 0 {
		quota = s.TrafficQuotaGB
	}
	s.UpdatedAt = NowRFC3339()
	_, err = d.Exec(ctx, `UPDATE subscriptions SET
		next_renewal_date = ?, auto_renew = ?, amount = ?, currency = ?, billing_cycle = ?, traffic_quota_gb = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		nextRenewal, boolToInt(s.AutoRenew), amt, cur, cycle, quota, s.UpdatedAt, existingID, s.UserID)
	return err
}

func (d *DB) DeleteSubscription(ctx context.Context, userID, id string) (bool, error) {
	_, _ = d.Exec(ctx, `DELETE FROM vps_traffic_snapshots WHERE subscription_id = ? AND user_id = ?`, id, userID)
	res, err := d.Exec(ctx, `DELETE FROM subscriptions WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// --- Bills (Actual Payments) ---

func (d *DB) ListBills(ctx context.Context, userID, subID string) ([]Bill, error) {
	var (
		rows *sql.Rows
		err  error
	)
	switch {
	case subID == "standalone":
		rows, err = d.Query(ctx, `SELECT id, user_id, subscription_id, title, vendor, category, paid_date, period_start, period_end,
			list_amount, discount_amount, paid_amount, currency, base_amount, base_currency, fx_rate, fx_source, promo_note, notes, usage_kwh, created_at
			FROM bills WHERE user_id = ? AND subscription_id = '' ORDER BY paid_date DESC, created_at DESC`, userID)
	case subID != "":
		rows, err = d.Query(ctx, `SELECT id, user_id, subscription_id, title, vendor, category, paid_date, period_start, period_end,
			list_amount, discount_amount, paid_amount, currency, base_amount, base_currency, fx_rate, fx_source, promo_note, notes, usage_kwh, created_at
			FROM bills WHERE user_id = ? AND subscription_id = ? ORDER BY paid_date DESC, created_at DESC`, userID, subID)
	default:
		rows, err = d.Query(ctx, `SELECT id, user_id, subscription_id, title, vendor, category, paid_date, period_start, period_end,
			list_amount, discount_amount, paid_amount, currency, base_amount, base_currency, fx_rate, fx_source, promo_note, notes, usage_kwh, created_at
			FROM bills WHERE user_id = ? ORDER BY paid_date DESC, created_at DESC`, userID)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Bill
	for rows.Next() {
		var b Bill
		if err := rows.Scan(&b.ID, &b.UserID, &b.SubscriptionID, &b.Title, &b.Vendor, &b.Category, &b.PaidDate, &b.PeriodStart, &b.PeriodEnd,
			&b.ListAmount, &b.DiscountAmount, &b.PaidAmount, &b.Currency, &b.BaseAmount, &b.BaseCurrency, &b.FXRate, &b.FXSource, &b.PromoNote, &b.Notes, &b.UsageKWh, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (d *DB) GetBill(ctx context.Context, userID, id string) (*Bill, error) {
	var b Bill
	err := d.QueryRow(ctx, `SELECT id, user_id, subscription_id, title, vendor, category, paid_date, period_start, period_end,
		list_amount, discount_amount, paid_amount, currency, base_amount, base_currency, fx_rate, fx_source, promo_note, notes, usage_kwh, created_at
		FROM bills WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&b.ID, &b.UserID, &b.SubscriptionID, &b.Title, &b.Vendor, &b.Category, &b.PaidDate, &b.PeriodStart, &b.PeriodEnd,
			&b.ListAmount, &b.DiscountAmount, &b.PaidAmount, &b.Currency, &b.BaseAmount, &b.BaseCurrency, &b.FXRate, &b.FXSource, &b.PromoNote, &b.Notes, &b.UsageKWh, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (d *DB) CreateBill(ctx context.Context, b *Bill) error {
	if b.ID == "" {
		b.ID = uuid.NewString()
	}
	if b.Category == "" {
		b.Category = "other"
	}
	if b.Currency == "" {
		b.Currency = "CNY"
	}
	if b.BaseCurrency == "" {
		b.BaseCurrency = b.Currency
	}
	if b.FXSource == "" {
		b.FXSource = "auto"
	}
	if b.CreatedAt == "" {
		b.CreatedAt = NowRFC3339()
	}
	_, err := d.Exec(ctx, `INSERT INTO bills
		(id, user_id, subscription_id, title, vendor, category, paid_date, period_start, period_end,
		list_amount, discount_amount, paid_amount, currency, base_amount, base_currency, fx_rate, fx_source, promo_note, notes, usage_kwh, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.UserID, b.SubscriptionID, b.Title, b.Vendor, b.Category, b.PaidDate, b.PeriodStart, b.PeriodEnd,
		b.ListAmount, b.DiscountAmount, b.PaidAmount, b.Currency, b.BaseAmount, b.BaseCurrency, b.FXRate, b.FXSource, b.PromoNote, b.Notes, b.UsageKWh, b.CreatedAt)
	return err
}

func (d *DB) UpdateBill(ctx context.Context, b *Bill) error {
	if b.Category == "" {
		b.Category = "other"
	}
	if b.Currency == "" {
		b.Currency = "CNY"
	}
	if b.BaseCurrency == "" {
		b.BaseCurrency = b.Currency
	}
	if b.FXSource == "" {
		b.FXSource = "auto"
	}
	_, err := d.Exec(ctx, `UPDATE bills SET
		subscription_id = ?, title = ?, vendor = ?, category = ?, paid_date = ?, period_start = ?, period_end = ?,
		list_amount = ?, discount_amount = ?, paid_amount = ?, currency = ?, base_amount = ?, base_currency = ?, fx_rate = ?, fx_source = ?, promo_note = ?, notes = ?, usage_kwh = ?
		WHERE id = ? AND user_id = ?`,
		b.SubscriptionID, b.Title, b.Vendor, b.Category, b.PaidDate, b.PeriodStart, b.PeriodEnd,
		b.ListAmount, b.DiscountAmount, b.PaidAmount, b.Currency, b.BaseAmount, b.BaseCurrency, b.FXRate, b.FXSource, b.PromoNote, b.Notes, b.UsageKWh, b.ID, b.UserID)
	return err
}

func (d *DB) DeleteBill(ctx context.Context, userID, id string) (bool, error) {
	res, err := d.Exec(ctx, `DELETE FROM bills WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// --- VPS Traffic Snapshots ---

func (d *DB) InsertVPSTrafficSnapshot(ctx context.Context, s *VPSTrafficSnapshot) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.SyncedAt == "" {
		s.SyncedAt = NowRFC3339()
	}
	_, err := d.Exec(ctx, `INSERT INTO vps_traffic_snapshots
		(id, user_id, subscription_id, node_name, used_gb, quota_gb, percent_used, period_start, period_end, synced_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.UserID, s.SubscriptionID, s.NodeName, s.UsedGB, s.QuotaGB, s.PercentUsed, s.PeriodStart, s.PeriodEnd, s.SyncedAt)
	return err
}

func (d *DB) ListLatestVPSTrafficSnapshots(ctx context.Context, userID string) ([]VPSTrafficSnapshot, error) {
	rows, err := d.Query(ctx, `SELECT v.id, v.user_id, v.subscription_id, v.node_name, v.used_gb, v.quota_gb, v.percent_used, v.period_start, v.period_end, v.synced_at
		FROM vps_traffic_snapshots v
		INNER JOIN (
			SELECT subscription_id, MAX(synced_at) AS max_synced FROM vps_traffic_snapshots WHERE user_id = ? GROUP BY subscription_id
		) latest ON v.subscription_id = latest.subscription_id AND v.synced_at = latest.max_synced
		WHERE v.user_id = ?
		ORDER BY v.percent_used DESC`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]bool{}
	var out []VPSTrafficSnapshot
	for rows.Next() {
		var s VPSTrafficSnapshot
		if err := rows.Scan(&s.ID, &s.UserID, &s.SubscriptionID, &s.NodeName, &s.UsedGB, &s.QuotaGB, &s.PercentUsed, &s.PeriodStart, &s.PeriodEnd, &s.SyncedAt); err != nil {
			return nil, err
		}
		if seen[s.SubscriptionID] {
			continue
		}
		seen[s.SubscriptionID] = true
		out = append(out, s)
	}
	return out, rows.Err()
}

// --- Monthly Spend History ---

func (d *DB) UpsertMonthlySpend(ctx context.Context, h *MonthlySpendHistory) error {
	h.UpdatedAt = NowRFC3339()
	_, err := d.Exec(ctx, `INSERT INTO monthly_spend_history
		(user_id, month, currency, fixed_amount, cloud_amount, electricity_amount, total_amount, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, month) DO UPDATE SET
			currency = excluded.currency,
			fixed_amount = excluded.fixed_amount,
			cloud_amount = excluded.cloud_amount,
			electricity_amount = excluded.electricity_amount,
			total_amount = excluded.total_amount,
			updated_at = excluded.updated_at`,
		h.UserID, h.Month, h.Currency, h.FixedAmount, h.CloudAmount, h.ElectricityAmount, h.TotalAmount, h.UpdatedAt)
	return err
}

func (d *DB) ListMonthlySpendHistory(ctx context.Context, userID string, limit int) ([]MonthlySpendHistory, error) {
	if limit <= 0 {
		limit = 12
	}
	rows, err := d.Query(ctx, fmt.Sprintf(`SELECT user_id, month, currency, fixed_amount, cloud_amount, electricity_amount, total_amount, updated_at
		FROM monthly_spend_history WHERE user_id = ? ORDER BY month DESC LIMIT %d`, limit), userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var rev []MonthlySpendHistory
	for rows.Next() {
		var h MonthlySpendHistory
		if err := rows.Scan(&h.UserID, &h.Month, &h.Currency, &h.FixedAmount, &h.CloudAmount, &h.ElectricityAmount, &h.TotalAmount, &h.UpdatedAt); err != nil {
			return nil, err
		}
		rev = append(rev, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]MonthlySpendHistory, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out, nil
}
