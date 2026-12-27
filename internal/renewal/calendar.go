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
