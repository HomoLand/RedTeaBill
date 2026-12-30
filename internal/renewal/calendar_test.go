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

func TestResolveActiveBillsBySubAndPaidCheck(t *testing.T) {
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	subs := []db.Subscription{
		{ID: "s-inferred", BillingCycle: "monthly", NextRenewalDate: "2027-01-10"},
		{ID: "s-early", BillingCycle: "annual", NextRenewalDate: "2028-01-15"},
		{ID: "s-free", BillingCycle: "monthly", NextRenewalDate: "2027-01-05"},
		{ID: "s-far", BillingCycle: "annual", NextRenewalDate: "2028-06-01"},
	}
	bills := []db.Bill{
		// Inferred window from PaidDate (2026-12-10 -> 2027-01-10)
		{ID: "b-inferred", SubscriptionID: "s-inferred", PaidDate: "2026-12-10", PaidAmount: 15, ListAmount: 25, DiscountAmount: 10},
		// Early renewal paid <= today, starts 18 days later and ends on NextRenewalDate
		{ID: "b-early", SubscriptionID: "s-early", PaidDate: "2026-12-28", PeriodStart: "2027-01-15", PeriodEnd: "2028-01-15", PaidAmount: 80, ListAmount: 120, DiscountAmount: 40},
		// 100% discounted bill covering today
		{ID: "b-free", SubscriptionID: "s-free", PaidDate: "2026-12-05", PeriodStart: "2026-12-05", PeriodEnd: "2027-01-05", PaidAmount: 0, ListAmount: 20, DiscountAmount: 20},
		// Far-future bill (> 45 days after PaidDate and doesn't end on NextRenewalDate)
		{ID: "b-far", SubscriptionID: "s-far", PaidDate: "2026-12-01", PeriodStart: "2027-04-01", PeriodEnd: "2028-04-01", PaidAmount: 50},
	}

	active := ResolveActiveBillsBySub(subs, bills, now)
	if active["s-inferred"].ID != "b-inferred" {
		t.Fatalf("expected inferred bill b-inferred active, got %+v", active["s-inferred"])
	}
	if active["s-early"].ID != "b-early" {
		t.Fatalf("expected early renewal bill b-early active, got %+v", active["s-early"])
	}
	if active["s-free"].ID != "b-free" || active["s-free"].PaidAmount != 0 {
		t.Fatalf("expected 100%% discounted bill b-free active, got %+v", active["s-free"])
	}
	if _, ok := active["s-far"]; ok {
		t.Fatalf("expected far-future bill s-far NOT active")
	}

	if !IsSubPaidForDueDate("s-inferred", "2026-12-29", bills) {
		t.Fatalf("expected s-inferred marked paid for Dec 2026 due date")
	}
	if IsSubPaidForDueDate("s-inferred", "2027-01-10", bills) {
		t.Fatalf("expected s-inferred NOT marked paid for Jan 2027 due date")
	}
	if !IsSubPaidForDueDate("s-early", "2027-01-20", bills) {
		t.Fatalf("expected s-early marked paid for due date covered by PeriodStart..PeriodEnd")
	}
	if IsSubPaidForDueDate("s-early", "2028-01-15", bills) {
		t.Fatalf("expected s-early NOT marked paid at exclusive PeriodEnd")
	}

	// Explicit PeriodStart..PeriodEnd ending on dueDate must NOT match even if PaidDate is in the same YYYY-MM
	explicitBills := []db.Bill{
		{ID: "b-prev", SubscriptionID: "s-exp", PaidDate: "2026-12-01", PeriodStart: "2026-12-01", PeriodEnd: "2026-12-29", PaidAmount: 10},
	}
	if IsSubPaidForDueDate("s-exp", "2026-12-29", explicitBills) {
		t.Fatalf("expected explicit prior-cycle bill ending on dueDate NOT to mark dueDate paid")
	}
	if !IsSubPaidForDueDate("s-exp", "2026-12-15", explicitBills) {
		t.Fatalf("expected explicit bill to mark mid-cycle dueDate paid")
	}

	// Late same-month manual payment with auto-populated [paidToday, nextMonth) must still mark same-month dueDate paid
	lateBills := []db.Bill{
		{ID: "b-late", SubscriptionID: "s-late", PaidDate: "2026-12-28", PeriodStart: "2026-12-28", PeriodEnd: "2027-01-28", PaidAmount: 30},
	}
	if !IsSubPaidForDueDate("s-late", "2026-12-15", lateBills) {
		t.Fatalf("expected late same-month payment to mark dueDate 2026-12-15 paid")
	}

	// ShiftDateString negative clamping across leap-year / month-end boundaries
	if got, err := ShiftDateString("2024-03-31", -1); err != nil || got != "2024-02-29" {
		t.Fatalf("ShiftDateString(2024-03-31, -1) = %q err=%v, want 2024-02-29", got, err)
	}
	if got, err := ShiftDateString("2025-01-31", -11); err != nil || got != "2024-02-29" {
		t.Fatalf("ShiftDateString(2025-01-31, -11) = %q err=%v, want 2024-02-29", got, err)
	}

	// Overlapping bills: newest-first wins; custom cycle infers window
	ovSubs := []db.Subscription{
		{ID: "s-ov", BillingCycle: "custom", CustomCycleMonths: 3},
	}
	ovBills := []db.Bill{
		{ID: "b-newest", SubscriptionID: "s-ov", PaidDate: "2026-12-20", PaidAmount: 18},
		{ID: "b-older", SubscriptionID: "s-ov", PaidDate: "2026-11-20", PaidAmount: 30},
	}
	ovActive := ResolveActiveBillsBySub(ovSubs, ovBills, now)
	if ovActive["s-ov"].ID != "b-newest" {
		t.Fatalf("expected newest overlapping custom-cycle bill b-newest, got %+v", ovActive["s-ov"])
	}
}

func fptr(v float64) *float64 { return &v }

func TestEvaluateBurnRate(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	pts := []SpendPoint{
		{Timestamp: now.Add(-6 * 24 * time.Hour), CumulativeSpend: 0, RemainingBalance: 35},
		{Timestamp: now.Add(-1 * 24 * time.Hour), CumulativeSpend: 10, RemainingBalance: 25},
		{Timestamp: now, CumulativeSpend: 20, RemainingBalance: 15},
	}
	res := EvaluateBurnRate(pts, 3.0, 5.0, now)
	if !res.IsSpike || math.Abs(res.SpikeRatio-5.0) > 0.1 || math.Abs(res.RunwayHours-36.0) > 0.1 {
		t.Fatalf("unexpected spike/ratio/runway: %+v", res)
	}

	if resLow := EvaluateBurnRate(pts, 3.0, 20.0, now); resLow.IsSpike {
		t.Fatalf("expected no spike below minDailyNative, got %+v", resLow)
	}

	shortPts := []SpendPoint{
		{Timestamp: now.Add(-2 * 24 * time.Hour), CumulativeSpend: 0, RemainingBalance: 50},
		{Timestamp: now.Add(-1 * 24 * time.Hour), CumulativeSpend: 2, RemainingBalance: 48},
		{Timestamp: now, CumulativeSpend: 12, RemainingBalance: 38},
	}
	if resShort := EvaluateBurnRate(shortPts, 3.0, 5.0, now); resShort.IsSpike {
		t.Fatalf("expected no spike with <2d baseline, got %+v", resShort)
	}

	decNow := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	resetPts := []SpendPoint{
		{Timestamp: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC), CumulativeSpend: 94, RemainingBalance: 100},
		{Timestamp: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), CumulativeSpend: 100, RemainingBalance: 94},
		{Timestamp: decNow, CumulativeSpend: 12, RemainingBalance: 82},
	}
	resReset := EvaluateBurnRate(resetPts, 3.0, 5.0, decNow)
	if math.Abs(resReset.BaselineDailyRate-2.0) > 0.1 || math.Abs(resReset.DailyRate24h-12.0) > 0.1 || !resReset.IsSpike {
		t.Fatalf("expected proper month-boundary reset handling, got %+v", resReset)
	}

	// NaN/Inf inputs never propagate
	nanPts := []SpendPoint{
		{Timestamp: now.Add(-3 * 24 * time.Hour), CumulativeSpend: math.NaN(), RemainingBalance: math.Inf(1)},
		{Timestamp: now, CumulativeSpend: math.Inf(1), RemainingBalance: math.Inf(1)},
	}
	resNaN := EvaluateBurnRate(nanPts, math.NaN(), math.Inf(-1), now)
	if resNaN.IsSpike || !isFinite(resNaN.DailyRate24h) || !isFinite(resNaN.RunwayHours) {
		t.Fatalf("expected finite safe burn rate result, got %+v", resNaN)
	}
}

func TestComputeVPSEfficiency(t *testing.T) {
	inputs := []VPSEfficiencyInput{
		{
			SubscriptionID:   "idle",
			Name:             "Idle Box",
			MonthlyCost:      50,
			Currency:         "CNY",
			CPUCores:         fptr(2),
			MemTotalGB:       fptr(4),
			DiskTotalGB:      fptr(40),
			QuotaGB:          1000,
			TrafficCollected: true,
			PercentUsed:      5,
			CPUAvg7dPct:      fptr(4),
			MemAvg7dPct:      fptr(10),
			DiskUsedPct:      fptr(12),
		},
		{
			SubscriptionID:   "uncol",
			Name:             "Uncollected Box",
			MonthlyCost:      30,
			Currency:         "CNY",
			QuotaGB:          0,
			TrafficCollected: false,
			CPUAvg7dPct:      fptr(math.Inf(1)),
		},
		{
			SubscriptionID:   "work",
			Name:             "Workhorse Box",
			MonthlyCost:      80,
			Currency:         "CNY",
			CPUCores:         fptr(4),
			MemTotalGB:       fptr(8),
			DiskTotalGB:      fptr(160),
			QuotaGB:          1000,
			TrafficCollected: true,
			PercentUsed:      75,
			CPUAvg7dPct:      fptr(60),
			MemAvg7dPct:      fptr(68),
			DiskUsedPct:      fptr(55),
		},
	}

	res := ComputeVPSEfficiency(inputs, 4.0)
	if res.WorkhorseCount != 1 || res.IdleCount != 1 || res.UncollectedCount != 1 {
		t.Fatalf("unexpected tier counts: %+v", res)
	}
	if math.Abs(res.IdleMonthlyCost-50) > 1e-6 || math.Abs(res.IdleMonthlyRTB-12.5) > 1e-6 {
		t.Fatalf("unexpected idle cost: %.2f / %.2f RTB", res.IdleMonthlyCost, res.IdleMonthlyRTB)
	}
	if res.Items[0].SubscriptionID != "work" || res.Items[0].Rank != 1 {
		t.Fatalf("expected workhorse at #1, got %+v", res.Items[0])
	}
	if res.Items[1].SubscriptionID != "idle" || res.Items[1].Rank != 2 {
		t.Fatalf("expected idle at #2, got %+v", res.Items[1])
	}
	if res.Items[2].SubscriptionID != "uncol" || res.Items[2].Rank != 0 || res.Items[2].EffectiveUtilPct != nil || res.Items[2].Tier != "uncollected" {
		t.Fatalf("uncollected/Inf must stay unranked and not idle: %+v", res.Items[2])
	}
}

func TestBuildCashflowForecast(t *testing.T) {
	now := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	subs := []db.Subscription{
		{ID: "s1", Name: "VPS Monthly", Category: "vps", Status: "active", BillingType: "fixed", Amount: 100, Currency: "CNY", BillingCycle: "monthly", NextRenewalDate: "2026-11-20"},
		{ID: "s2", Name: "BF Annual", Category: "vps", Status: "active", BillingType: "fixed", Amount: 1200, Currency: "CNY", BillingCycle: "annual", NextRenewalDate: "2026-11-28"},
		{ID: "s3", Name: "example.com", Category: "domain", LinkedEntity: "example.com", Status: "active", BillingType: "fixed", Amount: 100, Currency: "CNY", BillingCycle: "annual", NextRenewalDate: "2027-02-10"},
		{ID: "s-bad", Name: "NaN Sub", Category: "vps", Status: "active", BillingType: "fixed", Amount: math.NaN(), Currency: "CNY", BillingCycle: "monthly", NextRenewalDate: "2026-11-20"},
	}
	doms := []db.DomainRecord{
		{ID: "d1", Domain: "example.com", ExpiresAt: "2027-02-10"},
		{ID: "d2", Domain: "extra.org", ExpiresAt: "2027-03-05"},
	}
	clouds := []db.CloudSnapshot{
		{SourceID: "c1", Provider: "aliyun", AccountName: "Aliyun Main", CreditBalance: 300, Currency: "CNY", ExtraJSON: `{"credit_expires_at":"2027-01-10"}`},
		{SourceID: "c2", Provider: "aws", AccountName: "AWS", CreditBalance: 50, Currency: "CNY", ExtraJSON: `{}`},
		{SourceID: "c3", Provider: "gcp", AccountName: "GCP", CreditBalance: math.Inf(1), Currency: "CNY", ExtraJSON: `{"credit_expires_at":"2027-01-10"}`},
	}
	calcPower := func(kwh, prior float64) float64 {
		rem := 1000.0 - prior
		if rem <= 0 {
			return kwh * 1.00
		}
		if kwh <= rem {
			return kwh * 0.50
		}
		return rem*0.50 + (kwh-rem)*1.00
	}
	convert := func(amt float64, from, to string) float64 { return amt }

	fc := BuildCashflowForecast(subs, doms, clouds, 0, "CNY", true, calcPower, 900, 200, 50, 500, "CNY", convert, now)
	if len(fc.Months) != 12 {
		t.Fatalf("expected 12 months, got %d", len(fc.Months))
	}
	if math.Abs(fc.Months[0].PowerEst-150) > 1e-6 || math.Abs(fc.Months[0].Total-1500) > 1e-6 || !fc.Months[0].ExceedsBudget || !fc.Months[0].IsPeak {
		t.Fatalf("unexpected Nov 2026 month: %+v", fc.Months[0])
	}
	if math.Abs(fc.Months[2].PowerEst-100) > 1e-6 {
		t.Fatalf("expected Jan 2027 power reset to 100, got %f", fc.Months[2].PowerEst)
	}
	if fc.PeakMonth != "2026-11" || math.Abs(fc.PeakAmount-1500) > 1e-6 {
		t.Fatalf("unexpected peak: %s %.2f", fc.PeakMonth, fc.PeakAmount)
	}
	if math.Abs(fc.SinkingFundMonthly-108.33) > 0.02 {
		t.Fatalf("expected sinking fund ~108.33, got %f", fc.SinkingFundMonthly)
	}
	if len(fc.Months[3].Items) != 2 {
		t.Fatalf("expected 2 items in 2027-02 (deduped domain), got %+v", fc.Months[3].Items)
	}
	foundExtra := false
	for _, it := range fc.Months[4].Items {
		if it.Kind == "domain" && it.Name == "extra.org" {
			foundExtra = true
		}
	}
	if !foundExtra {
		t.Fatalf("expected extra.org in 2027-03, got %+v", fc.Months[4].Items)
	}
	if len(fc.ExpiringCredits) != 1 || fc.ExpiringCredits[0].SourceID != "c1" {
		t.Fatalf("expected 1 expiring credit c1, got %+v", fc.ExpiringCredits)
	}
}

func TestPeriodMonthsMultiBillAndOneOffActivity(t *testing.T) {
	// PeriodMonths: exclusive, inclusive, short proration clamped to 1, 36-month SSL
	cases := []struct {
		start, end string
		want       float64
	}{
		{"2026-12-01", "2027-01-01", 1},
		{"2026-12-01", "2026-12-31", 1},
		{"2026-12-15", "2027-01-01", 1}, // 17-day proration must NOT scale up
		{"2026-12-01", "2027-12-01", 12},
		{"2026-12-01", "2029-12-01", 36},
		{"2026-12-01", "2029-11-30", 36}, // inclusive 3-year window
		{"bad", "2026-12-01", 1},
		{"2026-12-10", "2026-12-01", 1},
	}
	for _, tc := range cases {
		if got := PeriodMonths(tc.start, tc.end); math.Abs(got-tc.want) > 1e-6 {
			t.Errorf("PeriodMonths(%q, %q) = %.4f, want %.4f", tc.start, tc.end, got, tc.want)
		}
	}

	// ResolveActiveBillsListBySub: sums multiple bills covering today; excludes early renewal when active bill exists
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	subs := []db.Subscription{
		{ID: "s-upgrade", BillingCycle: "monthly", Amount: 200, NextRenewalDate: "2027-01-01"},
		{ID: "s-free", BillingCycle: "monthly", Amount: 20, NextRenewalDate: "2027-01-01"},
		{ID: "s-early", BillingCycle: "monthly", Amount: 30, NextRenewalDate: "2027-02-01"},
	}
	bills := []db.Bill{
		{ID: "b-init", SubscriptionID: "s-upgrade", PaidDate: "2026-12-01", PeriodStart: "2026-12-01", PeriodEnd: "2027-01-01", PaidAmount: 20},
		{ID: "b-pro", SubscriptionID: "s-upgrade", PaidDate: "2026-12-15", PeriodStart: "2026-12-15", PeriodEnd: "2027-01-01", PaidAmount: 100},
		{ID: "b-next", SubscriptionID: "s-upgrade", PaidDate: "2026-12-20", PeriodStart: "2027-01-01", PeriodEnd: "2027-02-01", PaidAmount: 200},
		{ID: "b-zero", SubscriptionID: "s-free", PaidDate: "2026-12-01", PeriodStart: "2026-12-01", PeriodEnd: "2027-01-01", PaidAmount: 0, ListAmount: 20, DiscountAmount: 20},
		{ID: "b-early", SubscriptionID: "s-early", PaidDate: "2026-12-20", PeriodStart: "2027-01-01", PeriodEnd: "2027-02-01", PaidAmount: 25},
	}
	grouped := ResolveActiveBillsListBySub(subs, bills, now)
	if len(grouped["s-upgrade"]) != 2 {
		t.Fatalf("expected 2 active bills for s-upgrade (excluding early renewal), got %+v", grouped["s-upgrade"])
	}
	var sum float64
	for _, b := range grouped["s-upgrade"] {
		sum += BillMonthlyAmortized(b, &subs[0], b.PaidAmount)
	}
	if math.Abs(sum-120) > 1e-6 {
		t.Fatalf("expected s-upgrade monthly sum 120, got %.2f", sum)
	}
	if len(grouped["s-free"]) != 1 || grouped["s-free"][0].PaidAmount != 0 {
		t.Fatalf("expected 1 zero-paid bill for s-free, got %+v", grouped["s-free"])
	}
	if len(grouped["s-early"]) != 1 || grouped["s-early"][0].ID != "b-early" {
		t.Fatalf("expected early renewal b-early when no Pass 1 bill exists, got %+v", grouped["s-early"])
	}

	// IsOneOffBillActiveForDate
	bBlankCur := db.Bill{PaidDate: "2026-12-05"}
	bBlankPrev := db.Bill{PaidDate: "2026-11-29"}
	bPeriodActive := db.Bill{PaidDate: "2026-01-01", PeriodStart: "2026-01-01", PeriodEnd: "2029-01-01"}
	bPeriodExpired := db.Bill{PaidDate: "2026-12-01", PeriodStart: "2026-12-01", PeriodEnd: "2026-12-15"}
	if !IsOneOffBillActiveForDate(bBlankCur, now) {
		t.Fatalf("expected blank-period Dec bill active in Dec")
	}
	if IsOneOffBillActiveForDate(bBlankPrev, now) {
		t.Fatalf("expected blank-period Nov bill inactive in Dec")
	}
	if !IsOneOffBillActiveForDate(bPeriodActive, now) {
		t.Fatalf("expected 3-year period bill active in Dec 2026")
	}
	if IsOneOffBillActiveForDate(bPeriodExpired, now) {
		t.Fatalf("expected expired period bill inactive on Dec 20")
	}
	if got := BillMonthlyAmortized(bPeriodActive, nil, 360); math.Abs(got-10) > 1e-6 {
		t.Fatalf("expected 360 over 36m = 10/mo, got %.4f", got)
	}
	// Inclusive end-date active on last day; exclusive end-date inactive on boundary day
	bInclusive := db.Bill{PaidDate: "2026-12-01", PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31"}
	bExclusive := db.Bill{PaidDate: "2026-12-01", PeriodStart: "2026-12-01", PeriodEnd: "2027-01-01"}
	if !IsOneOffBillActiveForDate(bInclusive, time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("expected inclusive 2026-12-01..2026-12-31 active on Dec 31")
	}
	if IsOneOffBillActiveForDate(bExclusive, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("expected exclusive 2026-12-01..2027-01-01 inactive on Jan 1")
	}
	// Leap-year Feb inclusive active on Feb 29
	bLeap := db.Bill{PaidDate: "2024-02-01", PeriodStart: "2024-02-01", PeriodEnd: "2024-02-29"}
	if !IsOneOffBillActiveForDate(bLeap, time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("expected leap-year inclusive Feb bill active on Feb 29")
	}
	// Inverted period falls back to paid_date month and is excluded from ResolveActiveBillsListBySub Pass 2
	bInv := db.Bill{ID: "b-inv", SubscriptionID: "s-early", PaidDate: "2026-12-01", PeriodStart: "2027-02-01", PeriodEnd: "2027-01-01", PaidAmount: 99}
	if got := ResolveActiveBillsListBySub(subs, []db.Bill{bInv}, now); len(got["s-early"]) != 0 {
		t.Fatalf("expected inverted period excluded from active bills, got %+v", got["s-early"])
	}
	// NaN/Inf guards
	if BillMonthlyAmortized(bBlankCur, nil, math.NaN()) != 0 || MonthlyAmortized(math.Inf(1), "monthly", 1) != 0 {
		t.Fatalf("expected non-finite amortization to return 0")
	}
}
