package renewal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/db"
)

// CycleMonths returns the number of months for a billing cycle.
func CycleMonths(cycle string, customMonths int) int {
	switch strings.ToLower(strings.TrimSpace(cycle)) {
	case "monthly":
		return 1
	case "quarterly":
		return 3
	case "semiannual":
		return 6
	case "annual", "yearly":
		return 12
	case "biennial":
		return 24
	case "triennial":
		return 36
	case "custom":
		if customMonths > 0 {
			return customMonths
		}
		return 1
	default:
		return 1
	}
}

// DaysInMonth returns the number of days in the given year and month (leap-year aware).
func DaysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// MonthlyCycleWindow returns the inclusive [start, end] UTC dates for a monthly cycle anchored
// at resetDay (1..31, defaulting to 1), clamping month-end and leap-year dates.
func MonthlyCycleWindow(resetDay int, now time.Time) (time.Time, time.Time) {
	if resetDay < 1 || resetDay > 31 {
		resetDay = 1
	}
	utc := now.UTC()
	y, m := utc.Year(), utc.Month()
	clampedCur := minDays(resetDay, DaysInMonth(y, m))
	var start time.Time
	if utc.Day() >= clampedCur {
		start = time.Date(y, m, clampedCur, 0, 0, 0, 0, time.UTC)
	} else {
		prev := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
		clampedPrev := minDays(resetDay, DaysInMonth(prev.Year(), prev.Month()))
		start = time.Date(prev.Year(), prev.Month(), clampedPrev, 0, 0, 0, 0, time.UTC)
	}
	nextMonth := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
	nextAnchor := time.Date(nextMonth.Year(), nextMonth.Month(), minDays(resetDay, DaysInMonth(nextMonth.Year(), nextMonth.Month())), 0, 0, 0, 0, time.UTC)
	end := nextAnchor.AddDate(0, 0, -1)
	if end.Before(start) {
		end = start
	}
	return start, end
}

func minDays(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// AdvanceRenewalDate advances current by the billing cycle while clamping end-of-month
// and leap-year dates (e.g., 2024-01-31 + 1m -> 2024-02-29; 2024-02-29 + 12m -> 2025-02-28).
func AdvanceRenewalDate(current time.Time, cycle string, customMonths int) time.Time {
	months := CycleMonths(cycle, customMonths)
	y := current.Year()
	m := int(current.Month()) - 1 + months
	ny := y + m/12
	nm := time.Month(m%12 + 1)
	if m%12 < 0 {
		ny--
		nm = time.Month(m%12 + 13)
	}
	day := current.Day()
	maxDay := DaysInMonth(ny, nm)
	if day > maxDay {
		day = maxDay
	}
	return time.Date(ny, nm, day, 0, 0, 0, 0, time.UTC)
}

// ShiftDateString parses YYYY-MM-DD (or RFC3339), shifts it by months (positive or negative)
// with end-of-month/leap-year clamping, and returns YYYY-MM-DD.
func ShiftDateString(dateStr string, months int) (string, error) {
	t, err := ParseDate(dateStr)
	if err != nil {
		return "", err
	}
	y := t.Year()
	m := int(t.Month()) - 1 + months
	ny := y + m/12
	rem := m % 12
	if rem < 0 {
		ny--
		rem += 12
	}
	nm := time.Month(rem + 1)
	day := t.Day()
	maxDay := DaysInMonth(ny, nm)
	if day > maxDay {
		day = maxDay
	}
	return time.Date(ny, nm, day, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), nil
}

// ResolveActiveBillsBySub returns the most recent bill representing the active billing cycle
// for each subscription. Bills should be ordered newest-first (paid_date DESC, created_at DESC).
// When period_start/period_end are omitted on a linked bill, the window is inferred from
// paid_date (or period_start/period_end) plus the subscription's billing cycle.
// A second pass accepts early renewals paid on or before today whose cycle starts within 45 days
// (or ends on the subscription's next_renewal_date).
func ResolveActiveBillsBySub(subs []db.Subscription, bills []db.Bill, now time.Time) map[string]db.Bill {
	grouped := ResolveActiveBillsListBySub(subs, bills, now)
	out := make(map[string]db.Bill, len(grouped))
	for k, list := range grouped {
		if len(list) > 0 {
			out[k] = list[0]
		}
	}
	return out
}

// ResolveActiveBillsListBySub returns all bills covering today's date [start, end) for each
// subscription (e.g. an initial monthly charge plus a mid-cycle proration/upgrade).
// Only when a subscription has no bill covering today does a second pass accept early renewals
// paid on or before today whose cycle starts within 45 days or ends on next_renewal_date.
func ResolveActiveBillsListBySub(subs []db.Subscription, bills []db.Bill, now time.Time) map[string][]db.Bill {
	todayT := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	today := todayT.Format("2006-01-02")

	subByID := make(map[string]db.Subscription, len(subs))
	for _, s := range subs {
		subByID[s.ID] = s
	}

	type billWindow struct {
		bill  db.Bill
		start string
		end   string
	}
	windows := make([]billWindow, 0, len(bills))
	for _, b := range bills {
		if b.SubscriptionID == "" {
			continue
		}
		ps := strings.TrimSpace(b.PeriodStart)
		pe := strings.TrimSpace(b.PeriodEnd)
		if len(ps) > 10 {
			ps = ps[:10]
		}
		if len(pe) > 10 {
			pe = pe[:10]
		}
		sub, hasSub := subByID[b.SubscriptionID]
		switch {
		case ps != "" && pe != "":
			// explicit window
		case ps != "" && hasSub:
			if adv, err := AdvanceDateString(ps, sub.BillingCycle, sub.CustomCycleMonths); err == nil {
				pe = adv
			}
		case pe != "" && hasSub:
			if shift, err := ShiftDateString(pe, -CycleMonths(sub.BillingCycle, sub.CustomCycleMonths)); err == nil {
				ps = shift
			}
		case strings.TrimSpace(b.PaidDate) != "" && hasSub:
			pd := strings.TrimSpace(b.PaidDate)
			if len(pd) > 10 {
				pd = pd[:10]
			}
			ps = pd
			if adv, err := AdvanceDateString(pd, sub.BillingCycle, sub.CustomCycleMonths); err == nil {
				pe = adv
			}
		}
		if ps == "" || pe == "" {
			continue
		}
		psT, err1 := ParseDate(ps)
		peT, err2 := ParseDate(pe)
		if err1 != nil || err2 != nil || !peT.After(psT) {
			continue
		}
		windows = append(windows, billWindow{bill: b, start: psT.Format("2006-01-02"), end: peT.Format("2006-01-02")})
	}

	out := map[string][]db.Bill{}
	// Pass 1: collect ALL bills directly covering today's date [start, end)
	for _, w := range windows {
		if w.start <= today && today < w.end {
			out[w.bill.SubscriptionID] = append(out[w.bill.SubscriptionID], w.bill)
		}
	}
	// Pass 2: early renewal paid <= today for the upcoming active cycle (only if no Pass 1 bill)
	hasDirect := make(map[string]bool, len(out))
	for k := range out {
		hasDirect[k] = true
	}
	for _, w := range windows {
		if hasDirect[w.bill.SubscriptionID] {
			continue
		}
		pd := strings.TrimSpace(w.bill.PaidDate)
		if len(pd) > 10 {
			pd = pd[:10]
		}
		if pd == "" || pd > today || w.start <= today {
			continue
		}
		sub, hasSub := subByID[w.bill.SubscriptionID]
		subNext := ""
		if hasSub {
			subNext = strings.TrimSpace(sub.NextRenewalDate)
			if len(subNext) > 10 {
				subNext = subNext[:10]
			}
		}
		if subNext != "" && w.end == subNext {
			out[w.bill.SubscriptionID] = append(out[w.bill.SubscriptionID], w.bill)
			continue
		}
		if pdT, err := ParseDate(pd); err == nil {
			if stT, err := ParseDate(w.start); err == nil {
				if diffDays := stT.Sub(pdT).Hours() / 24; diffDays >= 0 && diffDays <= 45 {
					out[w.bill.SubscriptionID] = append(out[w.bill.SubscriptionID], w.bill)
				}
			}
		}
	}
	return out
}

// PeriodMonths returns the effective amortization span in months between startStr and endStr.
// It clamps durations shorter than one month to 1 so mid-cycle prorations are never scaled up.
func PeriodMonths(startStr, endStr string) float64 {
	st, err1 := ParseDate(startStr)
	en, err2 := ParseDate(endStr)
	if err1 != nil || err2 != nil || !en.After(st) {
		return 1
	}
	if en.Day() == st.Day() {
		m := (en.Year()-st.Year())*12 + int(en.Month()-st.Month())
		if m >= 1 {
			return float64(m)
		}
		return 1
	}
	if enNext := en.AddDate(0, 0, 1); enNext.Day() == st.Day() {
		m := (enNext.Year()-st.Year())*12 + int(enNext.Month()-st.Month())
		if m >= 1 {
			return float64(m)
		}
	}
	m := en.Sub(st).Hours() / 24.0 / 30.436875
	if m < 1 {
		return 1
	}
	rounded := math.Round(m)
	if rounded >= 1 && math.Abs(m-rounded) <= 0.10 {
		return rounded
	}
	return math.Round(m*100) / 100
}

// BillMonthlyAmortized returns the monthly amortized amount for a bill.
// When both period_start and period_end are valid, it divides by PeriodMonths (>= 1).
// Otherwise it falls back to the linked fixed subscription's billing cycle, or returns paidBase.
func BillMonthlyAmortized(b db.Bill, sub *db.Subscription, paidBase float64) float64 {
	if !isFinite(paidBase) {
		return 0
	}
	ps := strings.TrimSpace(b.PeriodStart)
	pe := strings.TrimSpace(b.PeriodEnd)
	if ps != "" && pe != "" {
		st, err1 := ParseDate(ps)
		en, err2 := ParseDate(pe)
		if err1 == nil && err2 == nil && en.After(st) {
			return paidBase / PeriodMonths(ps, pe)
		}
	}
	if sub != nil && isFinite(sub.Amount) && sub.Amount > 0 {
		return MonthlyAmortized(paidBase, sub.BillingCycle, sub.CustomCycleMonths)
	}
	return paidBase
}

// IsOneOffBillActiveForDate reports whether an ad-hoc / floating bill applies to now's date.
// Bills with an explicit valid period use inclusive end matching when end+1day shares start's
// day-of-month (e.g. 2026-12-01..2026-12-31 is active on Dec 31), and exclusive [start, end)
// otherwise (e.g. 2026-12-01..2027-01-01 is inactive on Jan 1). Bills without a valid period
// apply strictly to paid_date's calendar month (YYYY-MM).
func IsOneOffBillActiveForDate(b db.Bill, now time.Time) bool {
	utc := now.UTC()
	today := utc.Format("2006-01-02")
	ps := strings.TrimSpace(b.PeriodStart)
	pe := strings.TrimSpace(b.PeriodEnd)
	if ps != "" && pe != "" {
		st, err1 := ParseDate(ps)
		en, err2 := ParseDate(pe)
		if err1 == nil && err2 == nil && en.After(st) {
			stStr := st.Format("2006-01-02")
			enStr := en.Format("2006-01-02")
			if en.AddDate(0, 0, 1).Day() == st.Day() {
				return stStr <= today && today <= enStr
			}
			return stStr <= today && today < enStr
		}
	}
	curMonth := utc.Format("2006-01")
	return strings.HasPrefix(strings.TrimSpace(b.PaidDate), curMonth)
}

// IsSubPaidForDueDate reports whether a subscription already has a recorded bill paying for
// the given dueDate (either paid in the same YYYY-MM month or explicitly covering dueDate).
func IsSubPaidForDueDate(subID, dueDate string, bills []db.Bill) bool {
	if subID == "" || strings.TrimSpace(dueDate) == "" {
		return false
	}
	due := strings.TrimSpace(dueDate)
	if len(due) > 10 {
		due = due[:10]
	}
	dueYM := ""
	if len(due) >= 7 {
		dueYM = due[:7]
	}
	for _, b := range bills {
		if b.SubscriptionID != subID {
			continue
		}
		ps := strings.TrimSpace(b.PeriodStart)
		pe := strings.TrimSpace(b.PeriodEnd)
		if len(ps) > 10 {
			ps = ps[:10]
		}
		if len(pe) > 10 {
			pe = pe[:10]
		}
		if ps != "" && pe != "" {
			if ps <= due && due < pe {
				return true
			}
			if pe <= due {
				continue
			}
		}
		pd := strings.TrimSpace(b.PaidDate)
		if dueYM != "" && strings.HasPrefix(pd, dueYM) {
			return true
		}
	}
	return false
}

// AdvanceDateString parses YYYY-MM-DD, advances it by cycle, and returns YYYY-MM-DD.
func AdvanceDateString(dateStr, cycle string, customMonths int) (string, error) {
	t, err := ParseDate(dateStr)
	if err != nil {
		return "", err
	}
	return AdvanceRenewalDate(t, cycle, customMonths).Format("2006-01-02"), nil
}

// ParseDate parses YYYY-MM-DD or RFC3339 timestamps into a UTC midnight date.
func ParseDate(s string) (time.Time, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return time.Time{}, fmt.Errorf("empty date")
	}
	if len(trimmed) >= 10 {
		if t, err := time.Parse("2006-01-02", trimmed[:10]); err == nil {
			return t.UTC(), nil
		}
	}
	t, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q: %w", s, err)
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), nil
}

// MonthlyAmortized converts a periodic amount into a normalized monthly FOCUS cost.
func MonthlyAmortized(amount float64, cycle string, customMonths int) float64 {
	if !isFinite(amount) {
		return 0
	}
	m := CycleMonths(cycle, customMonths)
	if m <= 0 {
		return amount
	}
	return amount / float64(m)
}

// AnnualAmortized converts a periodic amount into a normalized annual cost.
func AnnualAmortized(amount float64, cycle string, customMonths int) float64 {
	return MonthlyAmortized(amount, cycle, customMonths) * 12
}

// DaysUntil returns whole days between today (UTC date) and dateStr (negative if past).
func DaysUntil(dateStr string, now time.Time) (int, bool) {
	target, err := ParseDate(dateStr)
	if err != nil {
		return 0, false
	}
	today := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	diff := target.Sub(today).Hours() / 24
	return int(math.Round(diff)), true
}

// CalendarEvent represents a subscription renewal or domain expiry event on a day.
type CalendarEvent struct {
	Date           string  `json:"date"` // YYYY-MM-DD
	Kind           string  `json:"kind"` // subscription | domain
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Vendor         string  `json:"vendor"`
	Category       string  `json:"category"`
	Amount         float64 `json:"amount"`
	Currency       string  `json:"currency"`
	BaseAmount     float64 `json:"base_amount"`
	AutoRenew      bool    `json:"auto_renew"`
	BillingCycle   string  `json:"billing_cycle"`
	DaysUntilEvent int     `json:"days_until"`
}

// CalendarEventsForMonth projects recurring subscriptions and domain expirations within (year, month).
func CalendarEventsForMonth(
	subs []db.Subscription,
	domains []db.DomainRecord,
	year int,
	month time.Month,
	convert func(amount float64, from string) float64,
	now time.Time,
) []CalendarEvent {
	monthStart := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	monthEnd := time.Date(year, month, DaysInMonth(year, month), 0, 0, 0, 0, time.UTC)

	seenDomains := map[string]bool{}
	var events []CalendarEvent
	for _, s := range subs {
		if strings.EqualFold(s.Category, "domain") && (s.Status != "active" || strings.TrimSpace(s.NextRenewalDate) != "") {
			if le := strings.ToLower(strings.TrimSpace(s.LinkedEntity)); le != "" {
				seenDomains[le] = true
			}
			if nm := strings.ToLower(strings.TrimSpace(s.Name)); nm != "" {
				seenDomains[nm] = true
			}
		}
		if s.Status != "active" || strings.TrimSpace(s.NextRenewalDate) == "" {
			continue
		}
		cur, err := ParseDate(s.NextRenewalDate)
		if err != nil {
			continue
		}
		// Walk forward from next_renewal_date up to monthEnd to project future occurrences.
		// Also include exact date if it falls inside the month.
		step := CycleMonths(s.BillingCycle, s.CustomCycleMonths)
		if step <= 0 {
			step = 1
		}
		guard := 0
		for !cur.After(monthEnd) && guard < 120 {
			if !cur.Before(monthStart) {
				ds := cur.Format("2006-01-02")
				days, _ := DaysUntil(ds, now)
				baseAmt := s.Amount
				if convert != nil {
					baseAmt = convert(s.Amount, s.Currency)
				}
				events = append(events, CalendarEvent{
					Date:           ds,
					Kind:           "subscription",
					ID:             s.ID,
					Title:          s.Name,
					Vendor:         s.Vendor,
					Category:       s.Category,
					Amount:         s.Amount,
					Currency:       s.Currency,
					BaseAmount:     baseAmt,
					AutoRenew:      s.AutoRenew,
					BillingCycle:   s.BillingCycle,
					DaysUntilEvent: days,
				})
			}
			cur = AdvanceRenewalDate(cur, s.BillingCycle, s.CustomCycleMonths)
			guard++
		}
	}

	for _, dom := range domains {
		if strings.TrimSpace(dom.ExpiresAt) == "" {
			continue
		}
		if seenDomains[strings.ToLower(strings.TrimSpace(dom.Domain))] {
			continue
		}
		dt, err := ParseDate(dom.ExpiresAt)
		if err != nil {
			continue
		}
		if !dt.Before(monthStart) && !dt.After(monthEnd) {
			ds := dt.Format("2006-01-02")
			days, _ := DaysUntil(ds, now)
			events = append(events, CalendarEvent{
				Date:           ds,
				Kind:           "domain",
				ID:             dom.ID,
				Title:          dom.Domain,
				Vendor:         dom.Registrar,
				Category:       "domain",
				AutoRenew:      dom.AutoRenew,
				DaysUntilEvent: days,
			})
		}
	}

	sort.Slice(events, func(i, j int) bool {
		if events[i].Date != events[j].Date {
			return events[i].Date < events[j].Date
		}
		return events[i].Title < events[j].Title
	})
	return events
}
