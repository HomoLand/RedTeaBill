package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	promcol "github.com/HomoLand/RedTeaBill/internal/collector/prometheus"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

func (s *Server) handleDashboardOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	baseCur := s.GetDisplayCurrency(ctx, uid)
	acctCur := s.GetAccountingCurrency(ctx, uid)
	budNative, budCur := s.GetMonthlyBudgetNative(ctx, uid)
	budget := s.GetMonthlyBudget(ctx, uid)
	now := time.Now().UTC()

	subs, _ := s.Store.ListSubscriptions(ctx, uid)
	allBills, _ := s.Store.ListBills(ctx, uid, "")
	cloudSnaps, _ := s.Store.ListLatestCloudSnapshots(ctx, uid)
	aiSnaps, _ := s.Store.ListLatestAICreditSnapshots(ctx, uid)
	doms, _ := s.Store.ListDomainRecords(ctx, uid)
	s.enrichCloudSnapshots(ctx, uid, cloudSnaps)
	sourceNames := s.sourceNameMap(ctx, uid)
	for i := range aiSnaps {
		if nm := sourceNames[aiSnaps[i].SourceID]; nm != "" {
			aiSnaps[i].AccountName = nm
		}
	}

	type expiringItem struct {
		Kind          string  `json:"kind"` // subscription | domain
		ID            string  `json:"id"`
		Name          string  `json:"name"`
		Vendor        string  `json:"vendor"`
		Category      string  `json:"category"`
		Date          string  `json:"date"`
		DaysUntil     int     `json:"days_until"`
		Amount        float64 `json:"amount"`
		Currency      string  `json:"currency"`
		AutoRenew     bool    `json:"auto_renew"`
		CanQuickRenew bool    `json:"can_quick_renew"`
	}

	activeBills := renewal.ResolveActiveBillsListBySub(subs, allBills, now)
	subByID := make(map[string]db.Subscription, len(subs))
	var fixedMonthly float64
	var activeSubsCount int
	byCategory := map[string]float64{}
	byVendor := map[string]float64{}
	seenDomains := map[string]bool{}
	type domainSubInfo struct {
		ID        string
		Name      string
		Vendor    string
		DueDate   string
		Amount    float64
		Currency  string
		AutoRenew bool
	}
	domainSubByKey := map[string]domainSubInfo{}
	var activeDomainSubs []domainSubInfo
	var expiring []expiringItem

	for _, sub := range subs {
		subByID[sub.ID] = sub
		if strings.EqualFold(sub.Category, "domain") {
			if le := strings.ToLower(strings.TrimSpace(sub.LinkedEntity)); le != "" {
				seenDomains[le] = true
			}
			if nm := strings.ToLower(strings.TrimSpace(sub.Name)); nm != "" {
				seenDomains[nm] = true
			}
			if sub.Status == "active" {
				info := domainSubInfo{
					ID:        sub.ID,
					Name:      sub.Name,
					Vendor:    sub.Vendor,
					DueDate:   sub.NextRenewalDate,
					Amount:    sub.Amount,
					Currency:  sub.Currency,
					AutoRenew: sub.AutoRenew,
				}
				activeDomainSubs = append(activeDomainSubs, info)
				if le := strings.ToLower(strings.TrimSpace(sub.LinkedEntity)); le != "" {
					domainSubByKey[le] = info
				}
				if nm := strings.ToLower(strings.TrimSpace(sub.Name)); nm != "" {
					if _, exists := domainSubByKey[nm]; !exists {
						domainSubByKey[nm] = info
					}
				}
			}
		}
		if sub.Status != "active" {
			continue
		}
		activeSubsCount++
		mAmt, _ := s.effectiveSubMonthlyAmount(ctx, sub, activeBills, baseCur)
		fixedMonthly += mAmt
		byCategory[sub.Category] += mAmt
		vendor := collector.NormalizeVendor(sub.Vendor)
		if vendor == "" {
			vendor = sub.Name
		}
		byVendor[vendor] += mAmt

		if days, ok := renewal.DaysUntil(sub.NextRenewalDate, now); ok && days <= 30 {
			expiring = append(expiring, expiringItem{
				Kind:          "subscription",
				ID:            sub.ID,
				Name:          sub.Name,
				Vendor:        sub.Vendor,
				Category:      sub.Category,
				Date:          sub.NextRenewalDate,
				DaysUntil:     days,
				Amount:        sub.Amount,
				Currency:      sub.Currency,
				AutoRenew:     sub.AutoRenew,
				CanQuickRenew: true,
			})
		}
	}

	syncedBySource := s.syncedCloudMonthlyBySource(ctx, subs, activeBills, baseCur)
	var cloudMTD, cloudBalance float64
	for _, cs := range cloudSnaps {
		mBase := s.FX.Convert(cs.MTDSpend, cs.Currency, baseCur)
		effMTD := s.effectiveCloudSnapshotMTD(cs, mBase, syncedBySource)
		bBase := s.FX.Convert(cs.Balance, cs.Currency, baseCur)
		cloudMTD += effMTD
		cloudBalance += bBase
		byCategory["cloud_usage"] += effMTD
		byVendor[collector.NormalizeVendor(cs.Provider)] += effMTD
	}

	var aiBalance float64
	for _, as := range aiSnaps {
		aiBalance += s.FX.Convert(as.RemainingBalance, as.Currency, baseCur)
	}

	elecEst := s.ResolveElectricityEstimate(ctx, uid)
	elecKWh, elecCost := elecEst.KWh, elecEst.Cost
	elecAnnual := s.EstimateAnnualElectricityCostIn(ctx, uid, elecEst, baseCur)
	if elecCost > 0 {
		byCategory["electricity"] += elecCost
		byVendor["homelab_power"] += elecCost
	}

	oneOffMonthly := s.accumulateOneOffBills(ctx, allBills, subByID, now, baseCur, byCategory, byVendor)

	for _, dom := range doms {
		if seenDomains[strings.ToLower(strings.TrimSpace(dom.Domain))] {
			continue
		}
		if days, ok := renewal.DaysUntil(dom.ExpiresAt, now); ok && days <= 30 {
			dateShort := dom.ExpiresAt
			if len(dateShort) >= 10 {
				dateShort = dateShort[:10]
			}
			expiring = append(expiring, expiringItem{
				Kind:      "domain",
				ID:        dom.ID,
				Name:      dom.Domain,
				Vendor:    dom.Registrar,
				Category:  "domain",
				Date:      dateShort,
				DaysUntil: days,
				AutoRenew: dom.AutoRenew,
			})
		}
	}
	sort.Slice(expiring, func(i, j int) bool { return expiring[i].DaysUntil < expiring[j].DaysUntil })

	type dashboardDomainItem struct {
		ID             string  `json:"id"`
		Domain         string  `json:"domain"`
		Registrar      string  `json:"registrar"`
		ExpiresAt      string  `json:"expires_at"`
		DaysUntil      *int    `json:"days_until"`
		AutoRenew      bool    `json:"auto_renew"`
		SourceType     string  `json:"source_type"`
		SubscriptionID string  `json:"subscription_id,omitempty"`
		Amount         float64 `json:"amount,omitempty"`
		Currency       string  `json:"currency,omitempty"`
	}
	domainViews := make([]dashboardDomainItem, 0, len(doms))
	coveredDom := make(map[string]bool, len(doms))
	for _, dom := range doms {
		key := strings.ToLower(strings.TrimSpace(dom.Domain))
		if key != "" {
			coveredDom[key] = true
		}
		var du *int
		if days, ok := renewal.DaysUntil(dom.ExpiresAt, now); ok {
			d := days
			du = &d
		}
		item := dashboardDomainItem{
			ID:         dom.ID,
			Domain:     dom.Domain,
			Registrar:  dom.Registrar,
			ExpiresAt:  dom.ExpiresAt,
			DaysUntil:  du,
			AutoRenew:  dom.AutoRenew,
			SourceType: dom.SourceType,
		}
		if sub, ok := domainSubByKey[key]; ok {
			item.SubscriptionID = sub.ID
			item.Amount = sub.Amount
			item.Currency = sub.Currency
			if !s.domainSourceHasAutoRenew(dom.SourceType) {
				item.AutoRenew = sub.AutoRenew
			}
		}
		domainViews = append(domainViews, item)
	}
	for _, sub := range activeDomainSubs {
		nmKey := strings.ToLower(strings.TrimSpace(sub.Name))
		if nmKey != "" && coveredDom[nmKey] {
			continue
		}
		// Avoid duplicating if the subscription's linked_entity matched a domain record
		matched := false
		for _, orig := range subs {
			if orig.ID == sub.ID {
				leKey := strings.ToLower(strings.TrimSpace(orig.LinkedEntity))
				if leKey != "" && coveredDom[leKey] {
					matched = true
				}
				break
			}
		}
		if matched {
			continue
		}
		if nmKey != "" {
			coveredDom[nmKey] = true
		}
		var du *int
		if days, ok := renewal.DaysUntil(sub.DueDate, now); ok {
			d := days
			du = &d
		}
		domainViews = append(domainViews, dashboardDomainItem{
			ID:             "sub:" + sub.ID,
			Domain:         sub.Name,
			Registrar:      sub.Vendor,
			ExpiresAt:      sub.DueDate,
			DaysUntil:      du,
			AutoRenew:      sub.AutoRenew,
			SourceType:     "subscription",
			SubscriptionID: sub.ID,
			Amount:         sub.Amount,
			Currency:       sub.Currency,
		})
	}
	sort.Slice(domainViews, func(i, j int) bool {
		di, dj := domainViews[i].DaysUntil, domainViews[j].DaysUntil
		if di != nil && dj != nil {
			if *di != *dj {
				return *di < *dj
			}
			return strings.ToLower(domainViews[i].Domain) < strings.ToLower(domainViews[j].Domain)
		}
		if di != nil {
			return true
		}
		if dj != nil {
			return false
		}
		return strings.ToLower(domainViews[i].Domain) < strings.ToLower(domainViews[j].Domain)
	})

	type nameValue struct {
		Name  string  `json:"name"`
		Value float64 `json:"value"`
	}
	var catList []nameValue
	for k, v := range byCategory {
		if v > 0 {
			catList = append(catList, nameValue{Name: k, Value: round2(v)})
		}
	}
	sort.Slice(catList, func(i, j int) bool { return catList[i].Value > catList[j].Value })

	var vendorList []nameValue
	for k, v := range byVendor {
		if v > 0 {
			vendorList = append(vendorList, nameValue{Name: k, Value: round2(v)})
		}
	}
	sort.Slice(vendorList, func(i, j int) bool { return vendorList[i].Value > vendorList[j].Value })
	if len(vendorList) > 10 {
		vendorList = vendorList[:10]
	}

	s.RollupCurrentMonth(ctx, uid)
	hist, _ := s.Store.ListMonthlySpendHistory(ctx, uid, 12)
	for i := range hist {
		if !strings.EqualFold(hist[i].Currency, baseCur) {
			hist[i].FixedAmount = round2(s.FX.Convert(hist[i].FixedAmount, hist[i].Currency, baseCur))
			hist[i].CloudAmount = round2(s.FX.Convert(hist[i].CloudAmount, hist[i].Currency, baseCur))
			hist[i].ElectricityAmount = round2(s.FX.Convert(hist[i].ElectricityAmount, hist[i].Currency, baseCur))
			hist[i].OneOffAmount = round2(s.FX.Convert(hist[i].OneOffAmount, hist[i].Currency, baseCur))
			hist[i].TotalAmount = round2(s.FX.Convert(hist[i].TotalAmount, hist[i].Currency, baseCur))
			hist[i].Currency = baseCur
		}
	}
	momPct := 0.0
	if len(hist) >= 2 && hist[len(hist)-2].TotalAmount > 0 {
		prev := hist[len(hist)-2].TotalAmount
		cur := hist[len(hist)-1].TotalAmount
		momPct = round2(((cur - prev) / prev) * 100.0)
	}

	vpsList, _ := s.buildVPSTrafficViews(ctx, uid, now)
	highTrafficVPS := 0
	for _, v := range vpsList {
		if v.TrafficCollected && v.QuotaGB > 0 && v.PercentUsed >= 85 {
			highTrafficVPS++
		}
	}

	totalMonthly := round2(fixedMonthly + cloudMTD + elecCost + oneOffMonthly)
	budgetRemaining := 0.0
	if budget > 0 {
		budgetRemaining = round2(budget - totalMonthly)
	}

	curMonth := now.Format("2006-01")
	var monthActualPaid float64
	for _, b := range allBills {
		if !strings.HasPrefix(b.PaidDate, curMonth) {
			continue
		}
		paidBase, _ := s.billBaseAmounts(ctx, b, baseCur)
		monthActualPaid += paidBase
	}
	var monthPendingEstimate float64
	for _, sub := range subs {
		if sub.Status != "active" || !strings.HasPrefix(sub.NextRenewalDate, curMonth) {
			continue
		}
		if renewal.IsSubPaidForDueDate(sub.ID, sub.NextRenewalDate, allBills) {
			continue
		}
		monthPendingEstimate += s.FX.Convert(sub.Amount, sub.Currency, baseCur)
	}
	if elecCost > 0 && !hasCurrentMonthElectricityBill(allBills, curMonth) {
		monthPendingEstimate += elecCost
	}
	monthActualPaid = round2(monthActualPaid)
	monthPendingEstimate = round2(monthPendingEstimate)
	monthCashProjected := round2(monthActualPaid + monthPendingEstimate)

	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency":           baseCur,
		"display_currency":        baseCur,
		"accounting_currency":     acctCur,
		"monthly_budget_native":   round2(budNative),
		"monthly_budget_currency": budCur,
		"redtea_unit_price":       round4(s.FX.Convert(1, "RTB", baseCur)),
		"monthly_budget":          round2(budget),
		"budget_used_pct": func() float64 {
			if budget <= 0 {
				return 0
			}
			return round2((totalMonthly / budget) * 100.0)
		}(),
		"kpis": map[string]any{
			"total_monthly":            totalMonthly,
			"budget_remaining":         budgetRemaining,
			"fixed_monthly":            round2(fixedMonthly),
			"fixed_annual":             round2(fixedMonthly * 12),
			"one_off_monthly":          round2(oneOffMonthly),
			"fixed_plus_power_monthly": round2(fixedMonthly + elecCost),
			"fixed_plus_power_annual":  round2(fixedMonthly*12 + elecAnnual),
			"cloud_mtd":                round2(cloudMTD),
			"cloud_balance":            round2(cloudBalance),
			"ai_balance":               round2(aiBalance),
			"electricity_30d_kwh":      round2(elecKWh),
			"electricity_30d_cost":     round2(elecCost),
			"electricity_annual":       round2(elecAnnual),
			"mom_pct":                  momPct,
			"active_subs":            activeSubsCount,
			"domains_count":          len(domainViews),
			"high_traffic_vps":       highTrafficVPS,
			"month_actual_paid":      monthActualPaid,
			"month_pending_estimate": monthPendingEstimate,
			"month_cash_projected":   monthCashProjected,
		},
		"expiring_30d":       expiring,
		"category_share":     catList,
		"top_vendors":        vendorList,
		"monthly_history":    hist,
		"cloud_accounts":     cloudSnaps,
		"ai_accounts":        aiSnaps,
		"domains":            domainViews,
		"vps_traffic":        vpsList,
		"electricity_source": elecEst.Source,
	})
}

func (s *Server) handleDashboardCalendar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	now := time.Now().UTC()
	year := now.Year()
	month := now.Month()
	if y, err := strconv.Atoi(r.URL.Query().Get("year")); err == nil && y >= 2000 && y <= 2100 {
		year = y
	}
	if m, err := strconv.Atoi(r.URL.Query().Get("month")); err == nil && m >= 1 && m <= 12 {
		month = time.Month(m)
	}
	baseCur := s.GetDisplayCurrency(ctx, uid)
	subs, _ := s.Store.ListSubscriptions(ctx, uid)
	doms, _ := s.Store.ListDomainRecords(ctx, uid)
	allBills, _ := s.Store.ListBills(ctx, uid, "")

	rawEvents := renewal.CalendarEventsForMonth(subs, doms, year, month, func(amt float64, from string) float64 {
		return round2(s.FX.Convert(amt, from, baseCur))
	}, now)
	events := make([]renewal.CalendarEvent, 0, len(rawEvents))
	pendingTotal := 0.0
	for _, ev := range rawEvents {
		if ev.Kind == "subscription" && renewal.IsSubPaidForDueDate(ev.ID, ev.Date, allBills) {
			continue
		}
		events = append(events, ev)
		pendingTotal += ev.BaseAmount
	}

	ym := fmt.Sprintf("%04d-%02d", year, month)
	type paidEvent struct {
		ID                 string  `json:"id"`
		SubscriptionID     string  `json:"subscription_id"`
		Title              string  `json:"title"`
		Vendor             string  `json:"vendor"`
		Category           string  `json:"category"`
		Date               string  `json:"date"`
		PaidAmount         float64 `json:"paid_amount"`
		Currency           string  `json:"currency"`
		BaseAmount         float64 `json:"base_amount"`
		BaseCurrency       string  `json:"base_currency"`
		AccountingCurrency string  `json:"accounting_currency,omitempty"`
		FXRate             float64 `json:"fx_rate"`
		FXSource           string  `json:"fx_source"`
		DiscountAmount     float64 `json:"discount_amount"`
		PromoNote          string  `json:"promo_note"`
	}
	paidEvents := []paidEvent{}
	paidTotal := 0.0
	for _, b := range allBills {
		if !strings.HasPrefix(b.PaidDate, ym) {
			continue
		}
		paidBase, _ := s.billBaseAmounts(ctx, b, baseCur)
		paidTotal += paidBase
		displayFXRate := s.billDisplayFXRate(b, baseCur, paidBase)
		fxSource := ""
		if !strings.EqualFold(b.Currency, baseCur) && !strings.EqualFold(b.Currency, b.BaseCurrency) {
			fxSource = b.FXSource
			if fxSource == "" {
				fxSource = "auto"
			}
		}
		paidEvents = append(paidEvents, paidEvent{
			ID:                 b.ID,
			SubscriptionID:     b.SubscriptionID,
			Title:              b.Title,
			Vendor:             b.Vendor,
			Category:           b.Category,
			Date:               b.PaidDate,
			PaidAmount:         b.PaidAmount,
			Currency:           b.Currency,
			BaseAmount:         paidBase,
			BaseCurrency:       baseCur,
			AccountingCurrency: b.BaseCurrency,
			FXRate:             displayFXRate,
			FXSource:           fxSource,
			DiscountAmount:     b.DiscountAmount,
			PromoNote:          b.PromoNote,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"year":          year,
		"month":         int(month),
		"base_currency": baseCur,
		"pending_total": round2(pendingTotal),
		"paid_total":    round2(paidTotal),
		"month_total":   round2(paidTotal + pendingTotal),
		"events":        events,
		"paid_events":   paidEvents,
	})
}

func (s *Server) buildCashflowForecast(ctx context.Context, uid, displayCur string, now time.Time) renewal.CashflowForecast {
	subs, _ := s.Store.ListSubscriptions(ctx, uid)
	doms, _ := s.Store.ListDomainRecords(ctx, uid)
	cloudSnaps, _ := s.Store.ListLatestCloudSnapshots(ctx, uid)
	sourceNames := s.sourceNameMap(ctx, uid)
	for i := range cloudSnaps {
		if nm := sourceNames[cloudSnaps[i].SourceID]; nm != "" {
			cloudSnaps[i].AccountName = nm
		}
	}
	allBills, _ := s.Store.ListBills(ctx, uid, "")
	activeBills := renewal.ResolveActiveBillsListBySub(subs, allBills, now)
	syncedBySource := s.syncedCloudMonthlyBySource(ctx, subs, activeBills, displayCur)
	var cloudBaseline float64
	for _, cs := range cloudSnaps {
		mBase := s.FX.Convert(cs.MTDSpend, cs.Currency, displayCur)
		cloudBaseline += s.effectiveCloudSnapshotMTD(cs, mBase, syncedBySource)
	}
	tariff := s.GetElectricityTariff(ctx, uid)
	est := s.ResolveElectricityEstimateIn(ctx, uid, tariff.Currency)
	isAnnualTiered := strings.EqualFold(tariff.Mode, "tiered") && strings.EqualFold(tariff.TierCycle, "annual") && len(tariff.Tiers) > 0
	calcPower := func(kwh, prior float64) float64 {
		cost, _ := promcol.CalculateElectricityCostWithOffset(kwh, prior, tariff)
		return cost
	}
	budget := s.GetMonthlyBudgetIn(ctx, uid, displayCur)
	return renewal.BuildCashflowForecast(
		subs,
		doms,
		cloudSnaps,
		est.Cost,
		tariff.Currency,
		isAnnualTiered,
		calcPower,
		est.PriorYTDKWh,
		est.KWh,
		cloudBaseline,
		budget,
		displayCur,
		s.FX.Convert,
		now,
	)
}

func (s *Server) handleDashboardForecast(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	displayCur := s.GetDisplayCurrency(ctx, uid)
	fc := s.buildCashflowForecast(ctx, uid, displayCur, time.Now().UTC())
	writeJSON(w, http.StatusOK, fc)
}
