package renewal

import (
	"math"
	"testing"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/db"
)

func TestAdvanceRenewalDateLeapYearAndEndOfMonth(t *testing.T) {
	cases := []struct {
		start  string
		cycle  string
		custom int
		want   string
	}{
		{"2024-01-31", "monthly", 0, "2024-02-29"},
		{"2025-01-31", "monthly", 0, "2025-02-28"},
		{"2024-02-29", "annual", 0, "2025-02-28"},
		{"2024-02-29", "custom", 48, "2028-02-29"},
		{"2025-08-31", "monthly", 0, "2025-09-30"},
		{"2025-01-31", "quarterly", 0, "2025-04-30"},
		{"2024-02-29", "biennial", 0, "2026-02-28"},
		{"2024-03-15", "triennial", 0, "2027-03-15"},
		{"2024-06-30", "semiannual", 0, "2024-12-30"},
	}

	for _, tc := range cases {
		got, err := AdvanceDateString(tc.start, tc.cycle, tc.custom)
		if err != nil {
			t.Fatalf("AdvanceDateString(%s, %s, %d) error: %v", tc.start, tc.cycle, tc.custom, err)
		}
		if got != tc.want {
			t.Errorf("AdvanceDateString(%s, %s, %d) = %s, want %s", tc.start, tc.cycle, tc.custom, got, tc.want)
		}
	}
}

func TestAmortization(t *testing.T) {
	if got := MonthlyAmortized(120, "annual", 0); math.Abs(got-10) > 1e-6 {
		t.Fatalf("expected 10, got %f", got)
	}
	if got := MonthlyAmortized(60, "quarterly", 0); math.Abs(got-20) > 1e-6 {
		t.Fatalf("expected 20, got %f", got)
	}
	if got := AnnualAmortized(25, "monthly", 0); math.Abs(got-300) > 1e-6 {
		t.Fatalf("expected 300, got %f", got)
	}
}

func TestCalendarEventsForMonth(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	subs := []db.Subscription{
		{
			ID:              "s1",
			Name:            "VPS A",
			Category:        "vps",
			Vendor:          "greencloud",
			Amount:          10,
			Currency:        "USD",
			BillingCycle:    "monthly",
			NextRenewalDate: "2026-12-28",
			Status:          "active",
		},
		{
			ID:              "s2",
			Name:            "Paused Sub",
			Category:        "saas",
			Amount:          5,
			Currency:        "USD",
			BillingCycle:    "monthly",
			NextRenewalDate: "2026-12-29",
			Status:          "paused",
		},
	}
	domains := []db.DomainRecord{
		{ID: "d1", Domain: "example.com", Registrar: "Cloudflare", ExpiresAt: "2027-01-10T00:00:00Z"},
	}
	events := CalendarEventsForMonth(subs, domains, 2027, time.January, func(a float64, _ string) float64 { return a * 7.2 }, now)
	if len(events) != 2 {
		t.Fatalf("expected 2 events in Jan 2027, got %d: %#v", len(events), events)
	}
	if events[0].Kind != "domain" || events[1].Kind != "subscription" || events[1].Date != "2027-01-28" {
		t.Fatalf("unexpected events order/content: %#v", events)
	}
}

func TestCalendarEventsDeduplicatesDomainSubscriptions(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	subs := []db.Subscription{
		{
			ID:              "dsub1",
			Name:            "Primary Domain",
			Category:        "domain",
			LinkedEntity:    "RedTeaBill.DEV",
			Amount:          12.18,
			Currency:        "USD",
			BillingCycle:    "annual",
			NextRenewalDate: "2027-01-05",
			Status:          "active",
		},
	}
	domains := []db.DomainRecord{
		{ID: "d1", Domain: "redteabill.dev", Registrar: "Cloudflare", ExpiresAt: "2027-01-05T00:00:00Z"},
		{ID: "d2", Domain: "other.org", Registrar: "Spaceship", ExpiresAt: "2027-01-18T00:00:00Z"},
	}
	events := CalendarEventsForMonth(subs, domains, 2027, time.January, nil, now)
	if len(events) != 2 {
		t.Fatalf("expected 2 deduplicated events, got %d: %#v", len(events), events)
	}
	if events[0].Kind != "subscription" || events[0].ID != "dsub1" {
		t.Fatalf("expected subscription event to win for redteabill.dev, got %#v", events[0])
	}
	if events[1].Kind != "domain" || events[1].Title != "other.org" {
		t.Fatalf("expected non-duplicate domain event for other.org, got %#v", events[1])
	}
}

func TestMonthlyCycleWindow(t *testing.T) {
	cases := []struct {
		resetDay int
		now      string
		wantS    string
		wantE    string
	}{
		{1, "2026-12-27", "2026-12-01", "2026-12-31"},
		{10, "2026-12-27", "2026-12-10", "2027-01-09"},
		{10, "2026-12-05", "2026-11-10", "2026-12-09"},
		{31, "2026-02-15", "2026-01-31", "2026-02-27"},
		{31, "2024-02-15", "2024-01-31", "2024-02-28"},
		{0, "2026-12-27", "2026-12-01", "2026-12-31"},
	}
	for _, tc := range cases {
		now, _ := time.Parse("2006-01-02", tc.now)
		s, e := MonthlyCycleWindow(tc.resetDay, now)
		if s.Format("2006-01-02") != tc.wantS || e.Format("2006-01-02") != tc.wantE {
			t.Errorf("MonthlyCycleWindow(%d, %s) = %s..%s, want %s..%s",
				tc.resetDay, tc.now, s.Format("2006-01-02"), e.Format("2006-01-02"), tc.wantS, tc.wantE)
		}
	}
}
