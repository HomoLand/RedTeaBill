package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	promcol "github.com/HomoLand/RedTeaBill/internal/collector/prometheus"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

const costInsightsSettingKey = "llm_cost_insights"

func (s *Server) loadSavedCostInsights(ctx context.Context, userID string) *llm.CostInsightsReport {
	st, ok, err := s.Store.GetUserSetting(ctx, userID, costInsightsSettingKey)
	if err != nil || !ok || strings.TrimSpace(st.ValueText) == "" {
		return nil
	}
	var report llm.CostInsightsReport
	if err := json.Unmarshal([]byte(st.ValueText), &report); err != nil {
		return nil
	}
	if report.Recommendations == nil {
		report.Recommendations = []llm.CostInsightItem{}
	}
	return &report
}

func insightsPeriodKey(schedule string, now time.Time) string {
	utc := now.UTC()
	switch llm.NormalizeInsightsSchedule(schedule) {
	case "daily":
		return utc.Format("2006-01-02")
	case "weekly":
		y, w := utc.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", y, w)
	case "monthly":
		return utc.Format("2006-01")
	default:
		return ""
	}
}

func (s *Server) isInsightsDue(ctx context.Context, uid string, cfg llm.Config, now time.Time) bool {
	if !cfg.InsightsEnabled || !cfg.IsReady() || !cfg.EffectiveInsightsScopes().Any() {
		return false
	}
	sched := llm.NormalizeInsightsSchedule(cfg.InsightsSchedule)
	if sched == "manual" {
		return false
	}
	s.syncMu.Lock()
	retryUntil, hasBackoff := s.insightsRetryAfter[uid]
	s.syncMu.Unlock()
	if hasBackoff && now.Before(retryUntil) {
		return false
	}
	if report := s.loadSavedCostInsights(ctx, uid); report != nil {
		if ts, err := time.Parse(time.RFC3339, strings.TrimSpace(report.GeneratedAt)); err == nil {
			if insightsPeriodKey(sched, ts.UTC()) == insightsPeriodKey(sched, now.UTC()) {
				return false
			}
		}
	}
	return true
}

func (s *Server) runCostInsights(ctx context.Context, uid string, cfg llm.Config, lang string, now time.Time) (*llm.CostInsightsReport, error) {
	snap := s.buildInsightsSnapshot(ctx, uid, now, cfg.EffectiveInsightsScopes())
	report, err := llm.GenerateCostInsights(ctx, nil, cfg, snap, lang, now)
	if err != nil {
		return nil, err
	}
	if b, err := json.Marshal(report); err == nil {
		_ = s.Store.SetUserSetting(ctx, uid, costInsightsSettingKey, string(b), false)
	}
	s.clearInsightsRetryBackoff(uid)
	return report, nil
}

// RunScheduledCostInsights generates and persists a periodic cost & utilization report,
// applying a 1-hour retry backoff on failure.
func (s *Server) RunScheduledCostInsights(ctx context.Context, uid string, cfg llm.Config, now time.Time) (*llm.CostInsightsReport, error) {
	lang := "zh"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.InsightsLang)), "en") {
		lang = "en"
	}
	report, err := s.runCostInsights(ctx, uid, cfg, lang, now)
	if err != nil {
		s.setInsightsRetryBackoff(uid, now.Add(time.Hour))
		return nil, err
	}
	return report, nil
}

func (s *Server) handleGetCostInsights(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetLLMConfig(ctx, uid)
	llmEnabled := cfg.IsReady()
	insightsEnabled := llmEnabled && cfg.InsightsEnabled
	writeJSON(w, http.StatusOK, map[string]any{
		"llm_enabled":       llmEnabled,
		"insights_enabled":  insightsEnabled,
		"insights_schedule": llm.NormalizeInsightsSchedule(cfg.InsightsSchedule),
		"report":            s.loadSavedCostInsights(ctx, uid),
	})
}

func (s *Server) handleGenerateCostInsights(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		Lang string `json:"lang"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := readJSON(w, r, &req); err != nil {
			writeJSONDecodeError(w, err)
			return
		}
	}
	lang := strings.ToLower(strings.TrimSpace(req.Lang))
	if !strings.HasPrefix(lang, "zh") {
		lang = "en"
	}

	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	if !cfg.InsightsEnabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI cost insights is disabled. Enable it in Settings -> AI Assistant."})
		return
	}
	scopes := cfg.EffectiveInsightsScopes()
	if !scopes.Any() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "select at least one analysis scope for AI cost insights"})
		return
	}

	s.syncMu.Lock()
	if s.insightsRunning[uid] {
		s.syncMu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "cost insights analysis already in progress"})
		return
	}
	s.insightsRunning[uid] = true
	s.syncMu.Unlock()
	defer func() {
		s.syncMu.Lock()
		delete(s.insightsRunning, uid)
		s.syncMu.Unlock()
	}()

	report, err := s.runCostInsights(ctx, uid, cfg, lang, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"llm_enabled":       true,
		"insights_enabled":  true,
		"insights_schedule": llm.NormalizeInsightsSchedule(cfg.InsightsSchedule),
		"report":            report,
	})
}

// fetchNodeResourcesForInsights refreshes cached Prometheus CPU/Mem/Disk snapshots and returns
// them as NodeResourceUsage keyed by subscription ID. Node identifiers, URLs, and credentials
// remain strictly server-side and are never sent to the LLM.
func (s *Server) fetchNodeResourcesForInsights(ctx context.Context, uid string, subs []db.Subscription) map[string]promcol.NodeResourceUsage {
	snaps := s.SyncPrometheusNodeResources(ctx, uid, subs)
	if len(snaps) == 0 {
		return nil
	}
	out := make(map[string]promcol.NodeResourceUsage, len(snaps))
	for subID, snap := range snaps {
		if snap.CPUAvg7dPct != nil || snap.MemAvg7dPct != nil || snap.DiskUsedPct != nil {
			out[subID] = promcol.NodeResourceUsage{
				CPUAvg7dPct: snap.CPUAvg7dPct,
				MemAvg7dPct: snap.MemAvg7dPct,
				DiskUsedPct: snap.DiskUsedPct,
			}
		}
	}
	return out
}

// buildInsightsSnapshot constructs a strictly sanitized, secret-free FinOps snapshot for LLM analysis.
// Only categories explicitly enabled in scopes are collected and emitted.
// It deliberately excludes credentials, DB IDs, notes, linked_entity, prometheus_node, and external_ref.
func (s *Server) buildInsightsSnapshot(ctx context.Context, uid string, now time.Time, scopes llm.InsightsScopes) llm.InsightsSnapshot {
	displayCur := s.GetDisplayCurrency(ctx, uid)
	hasSpendScope := scopes.Subscriptions || scopes.Cloud || scopes.Electricity
	budget := 0.0
	if hasSpendScope {
		budget = s.GetMonthlyBudget(ctx, uid)
	}
	var subs []db.Subscription
	var allBills []db.Bill
	var activeBills map[string]db.Bill
	if scopes.Subscriptions || scopes.VPS || scopes.Cloud {
		subs, _ = s.Store.ListSubscriptions(ctx, uid)
		allBills, _ = s.Store.ListBills(ctx, uid, "")
		activeBills = renewal.ResolveActiveBillsBySub(subs, allBills, now)
	}
	var cloudSnaps []db.CloudSnapshot
	if scopes.Cloud {
		cloudSnaps, _ = s.Store.ListLatestCloudSnapshots(ctx, uid)
	}
	var aiSnaps []db.AICreditSnapshot
	if scopes.AI {
		aiSnaps, _ = s.Store.ListLatestAICreditSnapshots(ctx, uid)
	}
	var sourceNames map[string]string
	if scopes.Cloud || scopes.AI {
		sourceNames = s.sourceNameMap(ctx, uid)
	}
	var nodeResBySubID map[string]promcol.NodeResourceUsage
	if scopes.VPS {
		nodeResBySubID = s.fetchNodeResourcesForInsights(ctx, uid, subs)
	}

	byCategory := map[string]float64{}
	byVendor := map[string]float64{}
	subByID := make(map[string]db.Subscription, len(subs))
	subMonthlyByID := make(map[string]float64, len(subs))
	var subItems []llm.InsightSubItem
	var upcomingRenewals []llm.InsightRenewalItem
	var fixedMonthly float64

	for _, sub := range subs {
		subByID[sub.ID] = sub
		if sub.Status != "active" {
			continue
		}
		baseAmt, discounted := s.effectiveSubBaseAmount(ctx, sub, activeBills, displayCur)
		mAmt := renewal.MonthlyAmortized(baseAmt, sub.BillingCycle, sub.CustomCycleMonths)
		subMonthlyByID[sub.ID] = mAmt
		if !scopes.Subscriptions {
			continue
		}
		fixedMonthly += mAmt
		byCategory[sub.Category] += mAmt
		vendor := collector.NormalizeVendor(sub.Vendor)
		if vendor == "" {
			vendor = sub.Name
		}
		byVendor[vendor] += mAmt

		var daysPtr *int
		if d, ok := renewal.DaysUntil(sub.NextRenewalDate, now); ok {
			days := d
			daysPtr = &days
			if days >= -3 && days <= 30 && !renewal.IsSubPaidForDueDate(sub.ID, sub.NextRenewalDate, allBills) {
				upcomingRenewals = append(upcomingRenewals, llm.InsightRenewalItem{
					Name:      sub.Name,
					Vendor:    vendor,
					Category:  sub.Category,
					Date:      sub.NextRenewalDate,
					DaysUntil: days,
					Amount:    round2(sub.Amount),
					Currency:  sub.Currency,
					AutoRenew: sub.AutoRenew,
				})
			}
		}
		var nodeRes promcol.NodeResourceUsage
		if scopes.VPS {
			nodeRes = nodeResBySubID[sub.ID]
		}
		subItems = append(subItems, llm.InsightSubItem{
			Name:             sub.Name,
			Vendor:           vendor,
			Category:         sub.Category,
			MonthlyCost:      round2(mAmt),
			AnnualCost:       round2(mAmt * 12),
			BillingCycle:     sub.BillingCycle,
			Status:           sub.Status,
			AutoRenew:        sub.AutoRenew,
			DaysUntilRenewal: daysPtr,
			DiscountedActive: discounted,
			CPUAvg7dPct:      nodeRes.CPUAvg7dPct,
			MemAvg7dPct:      nodeRes.MemAvg7dPct,
			DiskUsedPct:      nodeRes.DiskUsedPct,
		})
	}
	if len(subItems) > 0 {
		sort.Slice(subItems, func(i, j int) bool { return subItems[i].MonthlyCost > subItems[j].MonthlyCost })
		if len(subItems) > 60 {
			subItems = subItems[:60]
		}
	}

	var cloudMTD float64
	var cloudItems []llm.InsightCloudItem
	if scopes.Cloud {
		syncedBySource := s.syncedCloudMonthlyBySource(ctx, subs, activeBills, displayCur)
		cloudItems = make([]llm.InsightCloudItem, 0, len(cloudSnaps))
		for _, cs := range cloudSnaps {
			acctName := cs.AccountName
			if nm := sourceNames[cs.SourceID]; nm != "" {
				acctName = nm
			}
			mBase := s.FX.Convert(cs.MTDSpend, cs.Currency, displayCur)
			effMTD := s.effectiveCloudSnapshotMTD(cs, mBase, syncedBySource)
			cloudMTD += effMTD
			byCategory["cloud_usage"] += effMTD
			byVendor[collector.NormalizeVendor(cs.Provider)] += effMTD

			var topSvcs []llm.InsightNameValue
			var parsedSvcs []db.CloudServiceCost
			if json.Unmarshal([]byte(cs.ServicesJSON), &parsedSvcs) == nil {
				sort.Slice(parsedSvcs, func(i, j int) bool { return parsedSvcs[i].Amount > parsedSvcs[j].Amount })
				for i, svc := range parsedSvcs {
					if i >= 5 || svc.Amount <= 0 {
						break
					}
					topSvcs = append(topSvcs, llm.InsightNameValue{
						Name:  svc.Service,
						Value: round2(svc.Amount),
					})
				}
			}
			cloudItems = append(cloudItems, llm.InsightCloudItem{
				Provider:      cs.Provider,
				AccountName:   acctName,
				Currency:      cs.Currency,
				CashBalance:   round2(cs.CashBalance),
				CreditBalance: round2(cs.CreditBalance),
				MTDSpend:      round2(cs.MTDSpend),
				TopServices:   topSvcs,
			})
		}
	}

	var aiItems []llm.InsightAIItem
	if scopes.AI {
		aiItems = make([]llm.InsightAIItem, 0, len(aiSnaps))
		for _, as := range aiSnaps {
			acctName := as.AccountName
			if nm := sourceNames[as.SourceID]; nm != "" {
				acctName = nm
			}
			aiItems = append(aiItems, llm.InsightAIItem{
				Provider:         as.Provider,
				AccountName:      acctName,
				Currency:         as.Currency,
				RemainingBalance: round2(as.RemainingBalance),
				TotalUsage:       round2(as.TotalUsage),
			})
		}
	}

	var elecSummary *llm.InsightPowerSummary
	var elecCost30d float64
	if scopes.Electricity {
		tariff := s.GetElectricityTariff(ctx, uid)
		elecEst := s.ResolveElectricityEstimateIn(ctx, uid, displayCur)
		elecCost30d = elecEst.Cost
		if elecEst.Cost > 0 {
			byCategory["electricity"] += elecEst.Cost
			byVendor["homelab_power"] += elecEst.Cost
		}
		nextTierCap := 0.0
		if strings.EqualFold(tariff.Mode, "tiered") && len(tariff.Tiers) > 0 {
			curTotal := elecEst.PriorYTDKWh + elecEst.KWh
			var caps []float64
			for _, t := range tariff.Tiers {
				if t.UpToKWh > 0 {
					caps = append(caps, t.UpToKWh)
				}
			}
			sort.Float64s(caps)
			for _, c := range caps {
				if c > curTotal {
					nextTierCap = c
					break
				}
			}
		}
		elecSummary = &llm.InsightPowerSummary{
			KWh30d:         round2(elecEst.KWh),
			Cost30d:        round2(elecEst.Cost),
			Source:         elecEst.Source,
			TariffMode:     tariff.Mode,
			TierCycle:      tariff.TierCycle,
			PriorYTDKWh:    round2(elecEst.PriorYTDKWh),
			NextTierCapKWh: round2(nextTierCap),
		}
	}

	// Build VPS utilization list enriched with matched subscription costs (without leaking IDs/nodes)
	var vpsItems []llm.InsightVPSItem
	if scopes.VPS {
		panelSnapsByID := map[string]db.PanelTrafficSnapshot{}
		if pts, err := s.Store.ListPanelTrafficSnapshots(ctx, uid); err == nil {
			for _, pt := range pts {
				panelSnapsByID["panel:"+pt.ID] = pt
			}
		}
		vpsViews, _ := s.buildVPSTrafficViews(ctx, uid, now)
		vpsItems = make([]llm.InsightVPSItem, 0, len(vpsViews))
		for _, v := range vpsViews {
			var matched *db.Subscription
			if sub, ok := subByID[v.SubscriptionID]; ok {
				cp := sub
				matched = &cp
			} else if pt, ok := panelSnapsByID[v.SubscriptionID]; ok {
				matched = db.MatchPanelSubscription(pt, subs)
			}
			mCost := 0.0
			cycle := ""
			autoRenew := false
			var daysPtr *int
			if matched != nil {
				mCost = subMonthlyByID[matched.ID]
				cycle = matched.BillingCycle
				autoRenew = matched.AutoRenew
				if d, ok := renewal.DaysUntil(matched.NextRenewalDate, now); ok {
					days := d
					daysPtr = &days
				}
			}
			costPerGB := 0.0
			if mCost > 0 && v.UsedGB > 0 {
				costPerGB = round2(mCost / v.UsedGB)
			}
			var res promcol.NodeResourceUsage
			if matched != nil {
				res = nodeResBySubID[matched.ID]
			}
			trafficActive := v.TrafficCollected && ((v.QuotaGB > 0 && v.PercentUsed >= 25) || (v.QuotaGB == 0 && v.UsedGB >= 100))
			trafficLow := v.TrafficCollected && ((v.QuotaGB > 0 && v.PercentUsed < 15) || (v.QuotaGB == 0 && v.UsedGB < 10))
			computeActive := (res.CPUAvg7dPct != nil && *res.CPUAvg7dPct >= 20) ||
				(res.MemAvg7dPct != nil && *res.MemAvg7dPct >= 40) ||
				(res.DiskUsedPct != nil && *res.DiskUsedPct >= 60)
			computeIdle := res.HasAny() &&
				(res.CPUAvg7dPct == nil || *res.CPUAvg7dPct < 10) &&
				(res.MemAvg7dPct == nil || *res.MemAvg7dPct < 25) &&
				(res.DiskUsedPct == nil || *res.DiskUsedPct < 30)
			lowUtil := mCost > 0 && !computeActive && !trafficActive && (trafficLow || computeIdle)
			vpsItems = append(vpsItems, llm.InsightVPSItem{
				Name:             v.Name,
				Vendor:           collector.NormalizeVendor(v.Vendor),
				MonthlyCost:      round2(mCost),
				BillingCycle:     cycle,
				UsedGB:           round2(v.UsedGB),
				QuotaGB:          round2(v.QuotaGB),
				PercentUsed:      round2(v.PercentUsed),
				TrafficCollected: v.TrafficCollected,
				TrafficMode:      v.TrafficMode,
				Source:           v.Source,
				ResourcesStatus:  v.ResourcesStatus,
				CostPerUsedGB:    costPerGB,
				LowUtilization:   lowUtil,
				AutoRenew:        autoRenew,
				DaysUntilRenewal: daysPtr,
				CPUAvg7dPct:      res.CPUAvg7dPct,
				MemAvg7dPct:      res.MemAvg7dPct,
				DiskUsedPct:      res.DiskUsedPct,
			})
		}
		if len(vpsItems) > 40 {
			vpsItems = vpsItems[:40]
		}
	}

	// Normalized spend history (last 6 months), strictly scoped to enabled spend categories
	var hist []llm.InsightHistoryPoint
	momPct := 0.0
	if hasSpendScope {
		histRaw, _ := s.Store.ListMonthlySpendHistory(ctx, uid, 6)
		hist = make([]llm.InsightHistoryPoint, 0, len(histRaw))
		for _, h := range histRaw {
			var fxAmt, clAmt, elAmt float64
			if scopes.Subscriptions {
				fxAmt = round2(s.FX.Convert(h.FixedAmount, h.Currency, displayCur))
			}
			if scopes.Cloud {
				clAmt = round2(s.FX.Convert(h.CloudAmount, h.Currency, displayCur))
			}
			if scopes.Electricity {
				elAmt = round2(s.FX.Convert(h.ElectricityAmount, h.Currency, displayCur))
			}
			hist = append(hist, llm.InsightHistoryPoint{
				Month:             h.Month,
				FixedAmount:       fxAmt,
				CloudAmount:       clAmt,
				ElectricityAmount: elAmt,
				TotalAmount:       round2(fxAmt + clAmt + elAmt),
			})
		}
		if len(hist) >= 2 && hist[len(hist)-2].TotalAmount > 0 {
			prev := hist[len(hist)-2].TotalAmount
			cur := hist[len(hist)-1].TotalAmount
			momPct = round2(((cur - prev) / prev) * 100.0)
		}
	}

	// Recent 90-day discount savings (only when subscriptions scope is enabled)
	var recentSaved float64
	if scopes.Subscriptions {
		cutoff := now.AddDate(0, 0, -90).Format("2006-01-02")
		for _, b := range allBills {
			if b.PaidDate >= cutoff && b.DiscountAmount > 0 {
				_, discBase := s.billBaseAmounts(ctx, b, displayCur)
				recentSaved += discBase
			}
		}
	}

	var catList []llm.InsightNameValue
	for k, v := range byCategory {
		if v > 0 {
			catList = append(catList, llm.InsightNameValue{Name: k, Value: round2(v)})
		}
	}
	sort.Slice(catList, func(i, j int) bool { return catList[i].Value > catList[j].Value })

	var vendorList []llm.InsightNameValue
	for k, v := range byVendor {
		if v > 0 {
			vendorList = append(vendorList, llm.InsightNameValue{Name: k, Value: round2(v)})
		}
	}
	sort.Slice(vendorList, func(i, j int) bool { return vendorList[i].Value > vendorList[j].Value })
	if len(vendorList) > 10 {
		vendorList = vendorList[:10]
	}

	totalMonthly := 0.0
	budgetUsedPct := 0.0
	if hasSpendScope {
		totalMonthly = round2(fixedMonthly + cloudMTD + elecCost30d)
		if budget > 0 {
			budgetUsedPct = round2((totalMonthly / budget) * 100.0)
		}
	}

	if len(upcomingRenewals) > 0 {
		sort.Slice(upcomingRenewals, func(i, j int) bool { return upcomingRenewals[i].DaysUntil < upcomingRenewals[j].DaysUntil })
		if len(upcomingRenewals) > 15 {
			upcomingRenewals = upcomingRenewals[:15]
		}
	}

	return llm.InsightsSnapshot{
		AsOfDate:            now.Format("2006-01-02"),
		DisplayCurrency:     displayCur,
		IncludedScopes:      scopes.EnabledList(),
		TotalMonthly:        totalMonthly,
		FixedMonthly:        round2(fixedMonthly),
		CloudMTD:            round2(cloudMTD),
		Electricity30dCost:  round2(elecCost30d),
		MonthlyBudget:       round2(budget),
		BudgetUsedPct:       budgetUsedPct,
		MoMPct:              momPct,
		CategoryShare:       catList,
		TopVendors:          vendorList,
		MonthlyHistory:      hist,
		UpcomingRenewals:    upcomingRenewals,
		VPSTraffic:          vpsItems,
		Subscriptions:       subItems,
		CloudAccounts:       cloudItems,
		AIAccounts:          aiItems,
		Electricity:         elecSummary,
		RecentDiscountSaved: round2(recentSaved),
	}
}
