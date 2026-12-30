package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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
		custom_cycle_months, next_renewal_date, auto_renew, status, linked_entity, prometheus_node, traffic_quota_gb,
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
			&s.BillingCycle, &s.CustomCycleMonths, &s.NextRenewalDate, &ar, &s.Status, &s.LinkedEntity, &s.PrometheusNode,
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
		custom_cycle_months, next_renewal_date, auto_renew, status, linked_entity, prometheus_node, traffic_quota_gb,
		traffic_reset_day, traffic_mode, tags_json, notes, external_ref, created_at, updated_at
		FROM subscriptions WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&s.ID, &s.UserID, &s.Name, &s.Category, &s.Vendor, &s.BillingType, &s.Currency, &s.Amount,
			&s.BillingCycle, &s.CustomCycleMonths, &s.NextRenewalDate, &ar, &s.Status, &s.LinkedEntity, &s.PrometheusNode,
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
		next_renewal_date, auto_renew, status, linked_entity, prometheus_node, traffic_quota_gb, traffic_reset_day,
		traffic_mode, tags_json, notes, external_ref, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.UserID, s.Name, s.Category, s.Vendor, s.BillingType, s.Currency, s.Amount, s.BillingCycle,
		s.CustomCycleMonths, s.NextRenewalDate, boolToInt(s.AutoRenew), s.Status, s.LinkedEntity, s.PrometheusNode,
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
		status = ?, linked_entity = ?, prometheus_node = ?, traffic_quota_gb = ?, traffic_reset_day = ?,
		traffic_mode = ?, tags_json = ?, notes = ?, external_ref = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		s.Name, s.Category, s.Vendor, s.BillingType, s.Currency, s.Amount,
		s.BillingCycle, s.CustomCycleMonths, s.NextRenewalDate, boolToInt(s.AutoRenew),
		s.Status, s.LinkedEntity, s.PrometheusNode, s.TrafficQuotaGB, s.TrafficResetDay,
		s.TrafficMode, s.TagsJSON, s.Notes, s.ExternalRef, s.UpdatedAt, s.ID, s.UserID)
	return err
}

func isGenericPanelVendor(v string) bool {
	lv := strings.ToLower(strings.TrimSpace(v))
	return lv == "" || lv == "virtfusion" || lv == "virtualizor"
}

func isNumericID(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// MatchPanelSubscription links a PanelTrafficSnapshot to a user's Subscription,
// checking exact ExternalRef first, then LinkedEntity (ServerID/UUID, Hostname, ServerName)
// on VPS or cloud_fixed subscriptions (preferring active status, matching vendor, then vps category on tie).
func MatchPanelSubscription(pt PanelTrafficSnapshot, subs []Subscription) *Subscription {
	if pt.SourceID != "" && pt.ServerID != "" {
		for i := range subs {
			ref := strings.TrimSpace(subs[i].ExternalRef)
			parts := strings.SplitN(ref, ":", 4)
			if len(parts) == 4 && parts[0] == "source" && parts[1] == pt.SourceID && parts[2] != "" && parts[3] == pt.ServerID {
				return &subs[i]
			}
		}
	}

	candidates := []string{
		strings.ToLower(strings.TrimSpace(pt.ServerID)),
		strings.ToLower(strings.TrimSpace(pt.Hostname)),
		strings.ToLower(strings.TrimSpace(pt.ServerName)),
	}
	acctLower := strings.ToLower(strings.TrimSpace(pt.AccountName))
	for idx, cand := range candidates {
		if cand == "" {
			continue
		}
		requireVendor := idx == 0 && isNumericID(cand)
		var best *Subscription
		bestScore := -1
		for i := range subs {
			sub := &subs[i]
			if sub.Category != "vps" && sub.Category != "cloud_fixed" {
				continue
			}
			le := strings.ToLower(strings.TrimSpace(sub.LinkedEntity))
			if le == "" || le != cand {
				continue
			}
			vendorMatch := acctLower != "" && strings.EqualFold(strings.TrimSpace(sub.Vendor), acctLower)
			if requireVendor && !vendorMatch {
				continue
			}
			score := 0
			if sub.Status == "active" {
				score += 4
			}
			if vendorMatch {
				score += 2
			}
			if sub.Category == "vps" {
				score++
			}
			if score > bestScore {
				bestScore = score
				best = sub
			}
		}
		if best != nil {
			return best
		}
	}
	return nil
}

// ResolvePanelDisplay returns the user-facing name, vendor, and secondary node label
// for a panel traffic snapshot, preferring updated values from the matched subscription.
func ResolvePanelDisplay(pt PanelTrafficSnapshot, sub *Subscription) (name, vendor, nodeName string) {
	firstNonEmpty := func(vals ...string) string {
		for _, v := range vals {
			if t := strings.TrimSpace(v); t != "" {
				return t
			}
		}
		return ""
	}
	subName := ""
	subVendor := ""
	subLinked := ""
	if sub != nil {
		subName = strings.TrimSpace(sub.Name)
		subVendor = strings.TrimSpace(sub.Vendor)
		subLinked = strings.TrimSpace(sub.LinkedEntity)
	}
	name = firstNonEmpty(subName, pt.ServerName, pt.Hostname, pt.ServerID)
	if !isGenericPanelVendor(subVendor) {
		vendor = subVendor
	} else {
		vendor = firstNonEmpty(pt.AccountName, pt.Provider)
	}
	sn := strings.TrimSpace(pt.ServerName)
	if h := strings.TrimSpace(pt.Hostname); h != "" {
		nodeName = h
	} else if subLinked != "" && !(strings.EqualFold(subLinked, strings.TrimSpace(pt.ServerID)) && sn != "" && !strings.EqualFold(sn, name)) {
		nodeName = subLinked
	} else if sn != "" && !strings.EqualFold(sn, name) {
		nodeName = sn
	} else if subLinked != "" {
		nodeName = subLinked
	}
	return name, vendor, nodeName
}

// isPlaceholderSubName reports whether name is empty, equal to linkedEntity, or in the
// raw auto-generated "<CODE> (<linkedEntity>)" format (e.g. "ACE_EWEB (b8b544...)" or "ECS (i-bp1...)").
func isPlaceholderSubName(name, linkedEntity string) bool {
	n := strings.TrimSpace(name)
	if n == "" {
		return true
	}
	le := strings.TrimSpace(linkedEntity)
	if le == "" {
		return false
	}
	if strings.EqualFold(n, le) {
		return true
	}
	suffix := " (" + le + ")"
	if len(n) > len(suffix) && strings.HasSuffix(strings.ToLower(n), strings.ToLower(suffix)) {
		prefix := strings.TrimSpace(n[:len(n)-len(suffix)])
		if prefix != "" && !strings.ContainsAny(prefix, " \t\n") {
			return true
		}
	}
	return false
}

// UpsertSyncedSubscription inserts or refreshes a subscription synced from a cloud data source.
// When updating an existing record matched by (user_id, external_ref), user-editable fields (name,
// customized vendor, linked_entity, tags, notes, status) are preserved, while placeholder names,
// generic cloud_fixed categories, and unset $0 billing cycles can be upgraded from richer sync data.
func (d *DB) UpsertSyncedSubscription(ctx context.Context, s *Subscription) error {
	if s.ExternalRef == "" {
		return fmt.Errorf("external_ref is required for synced subscription")
	}
	var existingID, existingName, existingCategory, existingRenewal, existingCur, existingCycle, existingVendor, existingLinked string
	var existingAmt, existingQuota float64
	var existingResetDay int
	err := d.QueryRow(ctx, `SELECT id, name, category, next_renewal_date, amount, currency, billing_cycle, vendor, linked_entity, traffic_quota_gb, traffic_reset_day FROM subscriptions WHERE user_id = ? AND external_ref = ? LIMIT 1`, s.UserID, s.ExternalRef).
		Scan(&existingID, &existingName, &existingCategory, &existingRenewal, &existingAmt, &existingCur, &existingCycle, &existingVendor, &existingLinked, &existingQuota, &existingResetDay)
	if errors.Is(err, sql.ErrNoRows) {
		return d.CreateSubscription(ctx, s)
	}
	if err != nil {
		return err
	}
	s.ID = existingID
	name := existingName
	if isPlaceholderSubName(existingName, existingLinked) && strings.TrimSpace(s.Name) != "" {
		name = strings.TrimSpace(s.Name)
	}
	category := existingCategory
	if (existingCategory == "" || existingCategory == "cloud_fixed") && s.Category != "" && s.Category != "cloud_fixed" {
		category = s.Category
	}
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
	} else if existingAmt == 0 && (existingCycle == "" || existingCycle == "monthly") && s.BillingCycle != "" {
		cycle = s.BillingCycle
	}
	vendor := existingVendor
	normIncoming := NormalizeVendor(s.Vendor)
	if (isGenericPanelVendor(existingVendor) || (normIncoming != "" && IsSameVendor(existingVendor, normIncoming) && existingVendor != normIncoming)) && normIncoming != "" {
		vendor = normIncoming
	}
	linked := existingLinked
	if strings.TrimSpace(existingLinked) == "" && strings.TrimSpace(s.LinkedEntity) != "" {
		linked = strings.TrimSpace(s.LinkedEntity)
	}
	quota := existingQuota
	if s.TrafficQuotaGB > 0 {
		quota = s.TrafficQuotaGB
	}
	resetDay := existingResetDay
	if s.TrafficResetDay >= 1 && s.TrafficResetDay <= 31 {
		resetDay = s.TrafficResetDay
	}
	s.UpdatedAt = NowRFC3339()
	_, err = d.Exec(ctx, `UPDATE subscriptions SET
		name = ?, category = ?, next_renewal_date = ?, auto_renew = ?, amount = ?, currency = ?, billing_cycle = ?, vendor = ?, linked_entity = ?, traffic_quota_gb = ?, traffic_reset_day = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		name, category, nextRenewal, boolToInt(s.AutoRenew), amt, cur, cycle, vendor, linked, quota, resetDay, s.UpdatedAt, existingID, s.UserID)
	return err
}

// UpsertSyncedDomainSubscription inserts or refreshes a domain subscription synced from a registrar,
// cloud provider, or RDAP source. It deduplicates against existing domain subscriptions matched by
// canonical external_ref ("domain:<name>") or lowercase linked_entity/name, and strictly preserves
// user-editable fields (name, amount, currency, billing_cycle, status, tags, notes).
func (d *DB) UpsertSyncedDomainSubscription(ctx context.Context, s *Subscription, updateAutoRenew bool) error {
	domain := strings.ToLower(strings.TrimSpace(s.LinkedEntity))
	if domain == "" {
		domain = strings.ToLower(strings.TrimSpace(s.Name))
	}
	if domain == "" {
		return nil
	}
	extRef := "domain:" + domain

	var existingID, existingRenewal, existingVendor, existingLinked, existingExtRef, existingCur string
	var existingAmt float64
	var existingAR int
	err := d.QueryRow(ctx, `SELECT id, next_renewal_date, vendor, linked_entity, external_ref, auto_renew, amount, currency
		FROM subscriptions
		WHERE user_id = ? AND (external_ref = ? OR (category = 'domain' AND (LOWER(TRIM(linked_entity)) = ? OR LOWER(TRIM(name)) = ?)))
		ORDER BY CASE WHEN external_ref = ? THEN 0 WHEN status = 'active' THEN 1 ELSE 2 END
		LIMIT 1`,
		s.UserID, extRef, domain, domain, extRef).
		Scan(&existingID, &existingRenewal, &existingVendor, &existingLinked, &existingExtRef, &existingAR, &existingAmt, &existingCur)
	if errors.Is(err, sql.ErrNoRows) {
		if strings.TrimSpace(s.Name) == "" {
			s.Name = domain
		}
		s.Category = "domain"
		s.BillingType = "fixed"
		s.BillingCycle = "annual"
		s.Status = "active"
		s.LinkedEntity = domain
		s.ExternalRef = extRef
		s.AutoRenew = s.AutoRenew && updateAutoRenew
		return d.CreateSubscription(ctx, s)
	}
	if err != nil {
		return err
	}

	nextRenewal := existingRenewal
	if strings.TrimSpace(s.NextRenewalDate) != "" {
		nextRenewal = strings.TrimSpace(s.NextRenewalDate)
	}
	autoRenew := existingAR
	if updateAutoRenew {
		autoRenew = boolToInt(s.AutoRenew)
	}
	vendor := existingVendor
	normIncomingDom := NormalizeVendor(s.Vendor)
	if (strings.TrimSpace(existingVendor) == "" || (normIncomingDom != "" && IsSameVendor(existingVendor, normIncomingDom) && existingVendor != normIncomingDom)) && normIncomingDom != "" {
		vendor = normIncomingDom
	}
	linked := existingLinked
	if strings.TrimSpace(existingLinked) == "" {
		linked = domain
	}
	newExtRef := existingExtRef
	if strings.TrimSpace(existingExtRef) == "" {
		newExtRef = extRef
	}
	amt := existingAmt
	cur := existingCur
	if existingAmt <= 0 && s.Amount > 0 {
		amt = s.Amount
		if strings.TrimSpace(s.Currency) != "" {
			cur = strings.ToUpper(strings.TrimSpace(s.Currency))
		}
	}
	now := NowRFC3339()
	_, err = d.Exec(ctx, `UPDATE subscriptions SET
		next_renewal_date = ?, auto_renew = ?, vendor = ?, linked_entity = ?, external_ref = ?, amount = ?, currency = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		nextRenewal, autoRenew, vendor, linked, newExtRef, amt, cur, now, existingID, s.UserID)
	return err
}

// RefreshDomainSubscriptionExpiry updates next_renewal_date on an existing domain subscription without creating new rows.
func (d *DB) RefreshDomainSubscriptionExpiry(ctx context.Context, userID, domain, nextRenewalDate string) error {
	dom := strings.ToLower(strings.TrimSpace(domain))
	exp := strings.TrimSpace(nextRenewalDate)
	if dom == "" || exp == "" {
		return nil
	}
	extRef := "domain:" + dom
	_, err := d.Exec(ctx, `UPDATE subscriptions SET next_renewal_date = ?, updated_at = ?
		WHERE user_id = ? AND (external_ref = ? OR (category = 'domain' AND (LOWER(TRIM(linked_entity)) = ? OR LOWER(TRIM(name)) = ?)))`,
		exp, NowRFC3339(), userID, extRef, dom, dom)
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
		(user_id, month, currency, fixed_amount, cloud_amount, electricity_amount, one_off_amount, total_amount, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, month) DO UPDATE SET
			currency = excluded.currency,
			fixed_amount = excluded.fixed_amount,
			cloud_amount = excluded.cloud_amount,
			electricity_amount = excluded.electricity_amount,
			one_off_amount = excluded.one_off_amount,
			total_amount = excluded.total_amount,
			updated_at = excluded.updated_at`,
		h.UserID, h.Month, h.Currency, h.FixedAmount, h.CloudAmount, h.ElectricityAmount, h.OneOffAmount, h.TotalAmount, h.UpdatedAt)
	return err
}

func (d *DB) ListMonthlySpendHistory(ctx context.Context, userID string, limit int) ([]MonthlySpendHistory, error) {
	if limit <= 0 {
		limit = 12
	}
	rows, err := d.Query(ctx, fmt.Sprintf(`SELECT user_id, month, currency, fixed_amount, cloud_amount, electricity_amount, one_off_amount, total_amount, updated_at
		FROM monthly_spend_history WHERE user_id = ? ORDER BY month DESC LIMIT %d`, limit), userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var rev []MonthlySpendHistory
	for rows.Next() {
		var h MonthlySpendHistory
		if err := rows.Scan(&h.UserID, &h.Month, &h.Currency, &h.FixedAmount, &h.CloudAmount, &h.ElectricityAmount, &h.OneOffAmount, &h.TotalAmount, &h.UpdatedAt); err != nil {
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
