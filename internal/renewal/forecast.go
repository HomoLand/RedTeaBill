package renewal

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/db"
)

// ForecastItem represents one projected renewal or domain expiry in a forecast month.
type ForecastItem struct {
	Kind     string  `json:"kind"` // subscription | domain
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Category string  `json:"category,omitempty"`
	DueDate  string  `json:"due_date"`
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency,omitempty"`
	Cycle    string  `json:"cycle,omitempty"`
}

// ForecastMonth represents cashflow projections for a single calendar month.
type ForecastMonth struct {
	Month         string         `json:"month"` // YYYY-MM
	FixedSubs     float64        `json:"fixed_subs"`
	Domains       float64        `json:"domains"`
	PowerEst      float64        `json:"power_est"`
	CloudEst      float64        `json:"cloud_est"`
	Total         float64        `json:"total"`
	ExceedsBudget bool           `json:"exceeds_budget"`
	IsPeak        bool           `json:"is_peak"`
	Items         []ForecastItem `json:"items,omitempty"`
}

// ExpiringCredit captures a cloud account credit/voucher balance with a known expiry date.
type ExpiringCredit struct {
	SourceID  string  `json:"source_id"`
	Provider  string  `json:"provider"`
	Account   string  `json:"account"`
	Balance   float64 `json:"balance"`
	Currency  string  `json:"currency"`
	ExpiresAt string  `json:"expires_at"`
	DaysUntil int     `json:"days_until"`
}

// CashflowForecast summarizes 12-month projected cashflow, sinking fund reserve, and expiring credits.
type CashflowForecast struct {
	Currency              string           `json:"currency"`
	MonthlyBudget         float64          `json:"monthly_budget"`
	Total12M              float64          `json:"total_12m"`
	AvgMonthly            float64          `json:"avg_monthly"`
	NonMonthlyAnnualTotal float64          `json:"non_monthly_annual_total"`
	SinkingFundMonthly    float64          `json:"sinking_fund_monthly"`
	PeakMonth             string           `json:"peak_month,omitempty"`
	PeakAmount            float64          `json:"peak_amount"`
	PeakCount             int              `json:"peak_count"`
	Months                []ForecastMonth  `json:"months"`
	ExpiringCredits       []ExpiringCredit `json:"expiring_credits,omitempty"`
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func roundForecast2(v float64) float64 {
	if !isFinite(v) {
		return 0
	}
	return math.Round(v*100) / 100
}

// BuildCashflowForecast projects subscriptions, domains, electricity (including annual tier progression),
// and cloud baseline spend across the next 12 calendar months starting at now.UTC().
func BuildCashflowForecast(
	subs []db.Subscription,
	domains []db.DomainRecord,
	cloudSnaps []db.CloudSnapshot,
	monthlyPowerNative float64,
	tariffCur string,
	isAnnualTiered bool,
	calcPowerCost func(kwh, priorYTD float64) float64,
	priorYTDKWh, kwh30d, monthlyCloudBaseline, monthlyBudgetDisplay float64,
	displayCur string,
	convert func(amt float64, from, to string) float64,
	now time.Time,
) CashflowForecast {
	if displayCur == "" {
		displayCur = "CNY"
	}
	if convert == nil {
		convert = func(amt float64, from, to string) float64 { return amt }
	}
	nowUTC := now.UTC()
	startMonth := time.Date(nowUTC.Year(), nowUTC.Month(), 1, 0, 0, 0, 0, time.UTC)
	endWindow := startMonth.AddDate(1, 0, 0) // exclusive

	months := make([]ForecastMonth, 12)
	monthIdx := make(map[string]int, 12)
	for i := 0; i < 12; i++ {
		mTime := startMonth.AddDate(0, i, 0)
		key := mTime.Format("2006-01")
		months[i] = ForecastMonth{Month: key}
		monthIdx[key] = i
	}

	seenDomains := make(map[string]bool)
	var nonMonthlyAnnual float64

	for _, sub := range subs {
		if strings.EqualFold(sub.Category, "domain") {
			if le := strings.ToLower(strings.TrimSpace(sub.LinkedEntity)); le != "" {
				seenDomains[le] = true
			}
			if nm := strings.ToLower(strings.TrimSpace(sub.Name)); nm != "" {
				seenDomains[nm] = true
			}
		}
		if sub.Status != "active" || strings.EqualFold(sub.BillingType, "usage") || !isFinite(sub.Amount) || sub.Amount <= 0 {
			continue
		}
		due, err := ParseDate(sub.NextRenewalDate)
		if err != nil {
			continue
		}
		amtDisplay := roundForecast2(convert(sub.Amount, sub.Currency, displayCur))
		cycleM := CycleMonths(sub.BillingCycle, sub.CustomCycleMonths)
		if cycleM > 1 {
			nonMonthlyAnnual += amtDisplay * (12.0 / float64(cycleM))
		}

		// Project forward if due date already passed before startMonth
		guard := 0
		for due.Before(startMonth) && guard < 120 {
			due = AdvanceRenewalDate(due, sub.BillingCycle, sub.CustomCycleMonths)
			guard++
		}
		for !due.Before(startMonth) && due.Before(endWindow) && guard < 240 {
			key := due.Format("2006-01")
			if idx, ok := monthIdx[key]; ok {
				isDom := strings.EqualFold(sub.Category, "domain")
				if isDom {
					months[idx].Domains += amtDisplay
				} else {
					months[idx].FixedSubs += amtDisplay
				}
				months[idx].Items = append(months[idx].Items, ForecastItem{
					Kind:     "subscription",
					ID:       sub.ID,
					Name:     sub.Name,
					Category: sub.Category,
					DueDate:  due.Format("2006-01-02"),
					Amount:   amtDisplay,
					Currency: displayCur,
					Cycle:    sub.BillingCycle,
				})
			}
			due = AdvanceRenewalDate(due, sub.BillingCycle, sub.CustomCycleMonths)
			guard++
		}
	}

	// Project managed domains not already tracked by domain subscriptions
	for _, dom := range domains {
		dName := strings.ToLower(strings.TrimSpace(dom.Domain))
		if dName == "" || seenDomains[dName] {
			continue
		}
		exp, err := ParseDate(dom.ExpiresAt)
		if err != nil || exp.Before(startMonth) || !exp.Before(endWindow) {
			continue
		}
		key := exp.Format("2006-01")
		if idx, ok := monthIdx[key]; ok {
			months[idx].Items = append(months[idx].Items, ForecastItem{
				Kind:     "domain",
				ID:       dom.ID,
				Name:     dom.Domain,
				Category: "domain",
				DueDate:  exp.Format("2006-01-02"),
				Amount:   0,
				Currency: displayCur,
			})
		}
	}

	// Electricity projection (supports annual tiered progression with Jan 1 reset)
	if !isFinite(monthlyPowerNative) || monthlyPowerNative < 0 {
		monthlyPowerNative = 0
	}
	if !isFinite(kwh30d) || kwh30d < 0 {
		kwh30d = 0
	}
	if !isFinite(monthlyCloudBaseline) || monthlyCloudBaseline < 0 {
		monthlyCloudBaseline = 0
	}
	if !isFinite(monthlyBudgetDisplay) || monthlyBudgetDisplay < 0 {
		monthlyBudgetDisplay = 0
	}
	useAnnualProgression := isAnnualTiered && calcPowerCost != nil && kwh30d > 0
	tariffCur = strings.ToUpper(strings.TrimSpace(tariffCur))
	if tariffCur == "" {
		tariffCur = displayCur
	}
	runningYTD := priorYTDKWh
	if !isFinite(runningYTD) || runningYTD < 0 {
		runningYTD = 0
	}
	prevYear := startMonth.Year()
	for i := 0; i < 12; i++ {
		mTime := startMonth.AddDate(0, i, 0)
		if mTime.Year() != prevYear {
			runningYTD = 0
			prevYear = mTime.Year()
		}
		var powerDisplay float64
		if useAnnualProgression {
			costNative := calcPowerCost(kwh30d, runningYTD)
			powerDisplay = convert(costNative, tariffCur, displayCur)
			runningYTD += kwh30d
		} else if monthlyPowerNative > 0 {
			powerDisplay = convert(monthlyPowerNative, tariffCur, displayCur)
		}
		months[i].PowerEst = roundForecast2(powerDisplay)
		if monthlyCloudBaseline > 0 {
			months[i].CloudEst = roundForecast2(monthlyCloudBaseline)
		}
	}

	var total12M float64
	for i := range months {
		months[i].FixedSubs = roundForecast2(months[i].FixedSubs)
		months[i].Domains = roundForecast2(months[i].Domains)
		months[i].Total = roundForecast2(months[i].FixedSubs + months[i].Domains + months[i].PowerEst + months[i].CloudEst)
		total12M += months[i].Total
		sort.SliceStable(months[i].Items, func(a, b int) bool {
			return months[i].Items[a].DueDate < months[i].Items[b].DueDate
		})
	}
	total12M = roundForecast2(total12M)
	avgMonthly := roundForecast2(total12M / 12.0)

	var peakMonth string
	var peakAmount float64
	var peakCount int
	for i := range months {
		m := &months[i]
		if monthlyBudgetDisplay > 0 && m.Total > monthlyBudgetDisplay {
			m.ExceedsBudget = true
		}
		if m.ExceedsBudget || (avgMonthly > 0 && m.Total >= avgMonthly*1.30 && m.Total > avgMonthly+10) {
			m.IsPeak = true
			peakCount++
		}
		if m.Total > peakAmount {
			peakAmount = m.Total
			peakMonth = m.Month
		}
	}

	// Extract expiring credits from cloud snapshot ExtraJSON
	expiryKeys := []string{"credit_expires_at", "credits_expire_at", "expires_at", "voucher_expires_at"}
	var expiringCredits []ExpiringCredit
	for _, cs := range cloudSnaps {
		if !isFinite(cs.CreditBalance) || cs.CreditBalance <= 0 || strings.TrimSpace(cs.ExtraJSON) == "" {
			continue
		}
		var extra map[string]any
		if err := json.Unmarshal([]byte(cs.ExtraJSON), &extra); err != nil || extra == nil {
			continue
		}
		var expStr string
		for _, k := range expiryKeys {
			if raw, ok := extra[k].(string); ok && strings.TrimSpace(raw) != "" {
				expStr = strings.TrimSpace(raw)
				break
			}
		}
		if expStr == "" {
			continue
		}
		days, ok := DaysUntil(expStr, nowUTC)
		if !ok || days < 0 || days > 365 {
			continue
		}
		expDate := expStr
		if len(expDate) > 10 {
			expDate = expDate[:10]
		}
		expiringCredits = append(expiringCredits, ExpiringCredit{
			SourceID:  cs.SourceID,
			Provider:  cs.Provider,
			Account:   cs.AccountName,
			Balance:   roundForecast2(convert(cs.CreditBalance, cs.Currency, displayCur)),
			Currency:  displayCur,
			ExpiresAt: expDate,
			DaysUntil: days,
		})
	}
	sort.SliceStable(expiringCredits, func(i, j int) bool {
		return expiringCredits[i].DaysUntil < expiringCredits[j].DaysUntil
	})

	return CashflowForecast{
		Currency:              displayCur,
		MonthlyBudget:         roundForecast2(monthlyBudgetDisplay),
		Total12M:              total12M,
		AvgMonthly:            avgMonthly,
		NonMonthlyAnnualTotal: roundForecast2(nonMonthlyAnnual),
		SinkingFundMonthly:    roundForecast2(nonMonthlyAnnual / 12.0),
		PeakMonth:             peakMonth,
		PeakAmount:            roundForecast2(peakAmount),
		PeakCount:             peakCount,
		Months:                months,
		ExpiringCredits:       expiringCredits,
	}
}
