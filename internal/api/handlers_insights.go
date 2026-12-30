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

	if wantsSSE(r) {
		sse := startSSE(w)
		sse.Stage("collecting", sseStageLabel("collecting", lang))
		sCtx := attachLLMStream(ctx, sse, "summary", lang)
		report, err := s.runCostInsights(sCtx, uid, cfg, lang, time.Now().UTC())
		if err != nil {
			sse.Error(err.Error())
			return
		}
		sse.Result(map[string]any{
			"llm_enabled":       true,
			"insights_enabled":  true,
			"insights_schedule": llm.NormalizeInsightsSchedule(cfg.InsightsSchedule),
			"report":            report,
		})
		return
	}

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
				CPUCores:    snap.CPUCores,
				MemTotalGB:  snap.MemTotalGB,
				DiskTotalGB: snap.DiskTotalGB,
			}
		}
	}
	return out
}

func parseDomainStatuses(statusJSON string) []string {
	if strings.TrimSpace(statusJSON) == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(statusJSON), &out); err != nil {
		return nil
	}
	clean := make([]string, 0, len(out))
	for _, st := range out {
		if t := strings.TrimSpace(st); t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		return nil
	}
	return clean
}

func cloneTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		if t := strings.TrimSpace(tag); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func extraFloat(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	default:
		return 0
	}
}

func extraBoolPtr(m map[string]any, key string) *bool {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	b, ok := v.(bool)
	if !ok {
		return nil
	}
	return &b
}

func extraString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func (s *Server) computeMonthCashflow(ctx context.Context, uid string, now time.Time, displayCur string, subs []db.Subscription, allBills []db.Bill, scopes llm.InsightsScopes) (actualPaid, pendingEst float64) {
	curMonth := now.Format("2006-01")
	for _, b := range allBills {
		if !strings.HasPrefix(b.PaidDate, curMonth) {
			continue
		}
		isElec := strings.EqualFold(b.Category, "electricity")
		if (isElec && !scopes.Electricity) || (!isElec && !scopes.Subscriptions) {
			continue
		}
		paidBase, _ := s.billBaseAmounts(ctx, b, displayCur)
		actualPaid += paidBase
	}
	if scopes.Subscriptions {
		for _, sub := range subs {
			if sub.Status != "active" || !strings.HasPrefix(sub.NextRenewalDate, curMonth) {
				continue
			}
			if renewal.IsSubPaidForDueDate(sub.ID, sub.NextRenewalDate, allBills) {
				continue
			}
			pendingEst += s.FX.Convert(sub.Amount, sub.Currency, displayCur)
		}
	}
	if scopes.Electricity && !hasCurrentMonthElectricityBill(allBills, curMonth) {
		if elecEst := s.ResolveElectricityEstimateIn(ctx, uid, displayCur); elecEst.Cost > 0 {
			pendingEst += elecEst.Cost
		}
	}
	return round2(actualPaid), round2(pendingEst)
}

func (s *Server) buildInsightPowerSummary(ctx context.Context, uid string, now time.Time, displayCur string, allBills []db.Bill) (*llm.InsightPowerSummary, float64) {
	tariff := s.GetElectricityTariff(ctx, uid)
	powerCfg := s.GetPowerSourceConfig(ctx, uid)
	elecEst := s.ResolveElectricityEstimateIn(ctx, uid, displayCur)

	isTiered := strings.EqualFold(tariff.Mode, "tiered") && len(tariff.Tiers) > 0
	isAnnual := strings.EqualFold(tariff.TierCycle, "annual")

	var tiers []llm.InsightPowerTier
	if isTiered {
		var bounded, unbounded []promcol.TariffTier
		for _, t := range tariff.Tiers {
			if t.UpToKWh > 0 {
				bounded = append(bounded, t)
			} else {
				unbounded = append(unbounded, t)
			}
		}
		sort.SliceStable(bounded, func(i, j int) bool { return bounded[i].UpToKWh < bounded[j].UpToKWh })
		prevCap := 0.0
		for _, t := range bounded {
			if t.UpToKWh <= prevCap {
				continue
			}
			prevCap = t.UpToKWh
			tiers = append(tiers, llm.InsightPowerTier{UpToKWh: round2(t.UpToKWh), Rate: t.Rate})
		}
		for _, t := range unbounded {
			tiers = append(tiers, llm.InsightPowerTier{UpToKWh: 0, Rate: t.Rate})
			break
		}
	}

	var curTotal, nextTierCap, nextTierRate, remainingToNext float64
	if isTiered {
		if isAnnual {
			curTotal = elecEst.PriorYTDKWh + elecEst.KWh
		} else {
			curTotal = elecEst.KWh
		}
		for i, t := range tiers {
			if t.UpToKWh > 0 && t.UpToKWh > curTotal {
				nextTierCap = t.UpToKWh
				remainingToNext = round2(t.UpToKWh - curTotal)
				if i+1 < len(tiers) {
					nextTierRate = tiers[i+1].Rate
				}
				break
			}
		}
	}

	var breakdown []llm.InsightPowerTierUsage
	if len(elecEst.Breakdown) > 0 {
		breakdown = make([]llm.InsightPowerTierUsage, 0, len(elecEst.Breakdown))
		for _, bd := range elecEst.Breakdown {
			breakdown = append(breakdown, llm.InsightPowerTierUsage{
				Label:  bd.Label,
				KWh:    round2(bd.KWh),
				Rate:   bd.Rate,
				Amount: round2(bd.Amount),
			})
		}
	}

	curYearPrefix := fmt.Sprintf("%04d-", now.Year())
	prevYearPrefix := fmt.Sprintf("%04d-", now.Year()-1)
	var ytdKWh, ytdPaid, prevKWh, prevPaid float64
	recentBills := make([]llm.InsightPowerBill, 0, 12)
	for _, b := range allBills {
		if !strings.EqualFold(b.Category, "electricity") {
			continue
		}
		paidBase, _ := s.billBaseAmounts(ctx, b, displayCur)
		switch {
		case strings.HasPrefix(b.PaidDate, curYearPrefix):
			ytdKWh += b.UsageKWh
			ytdPaid += paidBase
		case strings.HasPrefix(b.PaidDate, prevYearPrefix):
			prevKWh += b.UsageKWh
			prevPaid += paidBase
		}
		if len(recentBills) < 12 {
			recentBills = append(recentBills, llm.InsightPowerBill{
				PaidDate:      b.PaidDate,
				PeriodStart:   b.PeriodStart,
				PeriodEnd:     b.PeriodEnd,
				UsageKWh:      round2(b.UsageKWh),
				PaidAmount:    round2(b.PaidAmount),
				Currency:      b.Currency,
				DisplayAmount: round2(paidBase),
				Vendor:        collector.NormalizeVendor(b.Vendor),
			})
		}
	}

	summary := &llm.InsightPowerSummary{
		KWh30d:                 round2(elecEst.KWh),
		Cost30d:                round2(elecEst.Cost),
		Source:                 elecEst.Source,
		PowerSourceMode:        powerCfg.Mode,
		StaticWatts:            round2(powerCfg.StaticWatts),
		StaleReason:            elecEst.StaleReason,
		SyncedAt:               elecEst.SyncedAt,
		TariffMode:             tariff.Mode,
		TierCycle:              tariff.TierCycle,
		TariffCurrency:         tariff.Currency,
		Tiers:                  tiers,
		CurrentBreakdown:       breakdown,
		PriorYTDKWh:            round2(elecEst.PriorYTDKWh),
		PriorYTDSource:         elecEst.PriorYTDSource,
		NextTierCapKWh:         round2(nextTierCap),
		NextTierRate:           nextTierRate,
		RemainingToNextTierKWh: remainingToNext,
		YTDUsageKWh:            round2(ytdKWh),
		YTDPaidDisplay:         round2(ytdPaid),
		PrevYearUsageKWh:       round2(prevKWh),
		PrevYearPaidDisplay:    round2(prevPaid),
		RecentBills:            recentBills,
	}
	if !strings.EqualFold(tariff.Mode, "tiered") {
		summary.FlatRate = tariff.FlatRate
	}
	if isAnnual {
		summary.CurrentYTDTotalKWh = round2(elecEst.PriorYTDKWh + elecEst.KWh)
		if tariff.YTDBaseKWh > 0 {
			summary.YTDBaseKWh = round2(tariff.YTDBaseKWh)
			summary.YTDBaseYear = tariff.YTDBaseYear
			summary.YTDBaseMonth = tariff.YTDBaseMonth
		}
	}
	return summary, elecEst.Cost
}

func (s *Server) buildInsightCloudItems(ctx context.Context, uid, displayCur string, subs []db.Subscription, activeBills map[string][]db.Bill, sourceNames map[string]string) ([]llm.InsightCloudItem, float64, map[string]float64) {
	cloudSnaps, _ := s.Store.ListLatestCloudSnapshots(ctx, uid)
	syncedBySource := s.syncedCloudMonthlyBySource(ctx, subs, activeBills, displayCur)
	items := make([]llm.InsightCloudItem, 0, len(cloudSnaps))
	byVendor := map[string]float64{}
	var cloudMTD float64
	for _, cs := range cloudSnaps {
		acctName := cs.AccountName
		if nm := sourceNames[cs.SourceID]; nm != "" {
			acctName = nm
		}
		mBase := s.FX.Convert(cs.MTDSpend, cs.Currency, displayCur)
		effMTD := s.effectiveCloudSnapshotMTD(cs, mBase, syncedBySource)
		cloudMTD += effMTD
		byVendor[collector.NormalizeVendor(cs.Provider)] += effMTD

		var topSvcs []llm.InsightNameValue
		var parsedSvcs []db.CloudServiceCost
		if json.Unmarshal([]byte(cs.ServicesJSON), &parsedSvcs) == nil {
			sort.Slice(parsedSvcs, func(i, j int) bool { return parsedSvcs[i].Amount > parsedSvcs[j].Amount })
			for i, svc := range parsedSvcs {
				if i >= 8 || svc.Amount <= 0 {
					break
				}
				topSvcs = append(topSvcs, llm.InsightNameValue{
					Name:  svc.Service,
					Value: round2(svc.Amount),
				})
			}
		}

		// Extract strictly whitelisted non-secret extra metadata (never account_id/project_id/billing_table).
		var extra map[string]any
		if strings.TrimSpace(cs.ExtraJSON) != "" {
			_ = json.Unmarshal([]byte(cs.ExtraJSON), &extra)
		}
		items = append(items, llm.InsightCloudItem{
			Provider:                 cs.Provider,
			AccountName:              acctName,
			Currency:                 cs.Currency,
			TotalBalance:             round2(cs.Balance),
			CashBalance:              round2(cs.CashBalance),
			CreditBalance:            round2(cs.CreditBalance),
			CreditsApplied:           round2(cs.CreditsApplied),
			MTDSpend:                 round2(cs.MTDSpend),
			EffectiveMTDSpendDisplay: round2(effMTD),
			TrafficTotalGB:           round2(cs.TrafficTotalGB),
			TrafficRemainingGB:       round2(cs.TrafficRemainingGB),
			BalanceSupported:         extraBoolPtr(extra, "balance_supported"),
			PromoCreditTotal:         round2(extraFloat(extra, "promo_credit_total")),
			PromoCreditUsed:          round2(extraFloat(extra, "promo_credit_used")),
			Site:                     extraString(extra, "site"),
			SyncedAt:                 cs.SyncedAt,
			TopServices:              topSvcs,
		})
	}
	return items, cloudMTD, byVendor
}

func (s *Server) buildInsightAIItems(ctx context.Context, uid, displayCur string, sourceNames map[string]string) []llm.InsightAIItem {
	aiSnaps, _ := s.Store.ListLatestAICreditSnapshots(ctx, uid)
	items := make([]llm.InsightAIItem, 0, len(aiSnaps))
	for _, as := range aiSnaps {
		acctName := as.AccountName
		if nm := sourceNames[as.SourceID]; nm != "" {
			acctName = nm
		}
		var extra map[string]any
		if strings.TrimSpace(as.ExtraJSON) != "" {
			_ = json.Unmarshal([]byte(as.ExtraJSON), &extra)
		}
		usageOnly := false
		if uo := extraBoolPtr(extra, "usage_only"); uo != nil {
			usageOnly = *uo
		}
		remDisplay := 0.0
		if !usageOnly && as.RemainingBalance != 0 {
			remDisplay = round2(s.FX.Convert(as.RemainingBalance, as.Currency, displayCur))
		}
		items = append(items, llm.InsightAIItem{
			Provider:                as.Provider,
			AccountName:             acctName,
			Currency:                as.Currency,
			RemainingBalance:        round2(as.RemainingBalance),
			RemainingBalanceDisplay: remDisplay,
			TotalUsage:              round2(as.TotalUsage),
			UsageOnly:               usageOnly,
			TotalCredits:            round2(extraFloat(extra, "total_credits")),
			IsAvailable:             extraBoolPtr(extra, "is_available"),
			VoucherBalance:          round2(extraFloat(extra, "voucher")),
			CashBalance:             round2(extraFloat(extra, "cash")),
			SyncedAt:                as.SyncedAt,
		})
	}
	return items
}

func (s *Server) buildInsightVPSItems(ctx context.Context, uid string, now time.Time, subs []db.Subscription, subByID map[string]db.Subscription, subMonthlyByID map[string]float64, nodeResBySubID map[string]promcol.NodeResourceUsage) []llm.InsightVPSItem {
	panelSnapsByID := map[string]db.PanelTrafficSnapshot{}
	if pts, err := s.Store.ListPanelTrafficSnapshots(ctx, uid); err == nil {
		for _, pt := range pts {
			panelSnapsByID["panel:"+pt.ID] = pt
		}
	}
	vpsViews, _ := s.buildVPSTrafficViews(ctx, uid, now)
	vpsItems := make([]llm.InsightVPSItem, 0, len(vpsViews))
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
		var tags []string
		var daysPtr *int
		if matched != nil {
			mCost = subMonthlyByID[matched.ID]
			cycle = matched.BillingCycle
			autoRenew = matched.AutoRenew
			tags = cloneTags(matched.Tags)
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
		if nodeResBySubID != nil {
			if matched != nil {
				res = nodeResBySubID[matched.ID]
			}
		} else {
			res = promcol.NodeResourceUsage{
				CPUAvg7dPct: v.CPUAvg7dPct,
				MemAvg7dPct: v.MemAvg7dPct,
				DiskUsedPct: v.DiskUsedPct,
				CPUCores:    v.CPUCores,
				MemTotalGB:  v.MemTotalGB,
				DiskTotalGB: v.DiskTotalGB,
			}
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
			Name:              v.Name,
			Vendor:            collector.NormalizeVendor(v.Vendor),
			Provider:          v.Provider,
			MonthlyCost:       round2(mCost),
			BillingCycle:      cycle,
			UsedGB:            round2(v.UsedGB),
			QuotaGB:           round2(v.QuotaGB),
			PercentUsed:       round2(v.PercentUsed),
			TrafficCollected:  v.TrafficCollected,
			TrafficMode:       v.TrafficMode,
			Source:            v.Source,
			PeriodStart:       v.PeriodStart,
			PeriodEnd:         v.PeriodEnd,
			ResetDay:          v.ResetDay,
			TrafficSyncedAt:   v.SyncedAt,
			ResourcesStatus:   v.ResourcesStatus,
			ResourcesSyncedAt: v.ResourcesSyncedAt,
			CostPerUsedGB:     costPerGB,
			LowUtilization:    lowUtil,
			AutoRenew:         autoRenew,
			DaysUntilRenewal:  daysPtr,
			Tags:              tags,
			CPUAvg7dPct:       res.CPUAvg7dPct,
			MemAvg7dPct:       res.MemAvg7dPct,
			DiskUsedPct:       res.DiskUsedPct,
			CPUCores:          res.CPUCores,
			MemTotalGB:        res.MemTotalGB,
			DiskTotalGB:       res.DiskTotalGB,
		})
	}
	if len(vpsItems) > 40 {
		vpsItems = vpsItems[:40]
	}
	return vpsItems
}

func (s *Server) buildInsightMonthlyHistory(ctx context.Context, uid, displayCur string, scopes llm.InsightsScopes, limit int) ([]llm.InsightHistoryPoint, float64) {
	histRaw, _ := s.Store.ListMonthlySpendHistory(ctx, uid, limit)
	hist := make([]llm.InsightHistoryPoint, 0, len(histRaw))
	for _, h := range histRaw {
		var fxAmt, clAmt, elAmt, ooAmt float64
		if scopes.Subscriptions {
			fxAmt = round2(s.FX.Convert(h.FixedAmount, h.Currency, displayCur))
			ooAmt = round2(s.FX.Convert(h.OneOffAmount, h.Currency, displayCur))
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
			OneOffAmount:      ooAmt,
			TotalAmount:       round2(fxAmt + clAmt + elAmt + ooAmt),
		})
	}
	momPct := 0.0
	if len(hist) >= 2 && hist[len(hist)-2].TotalAmount > 0 {
		prev := hist[len(hist)-2].TotalAmount
		cur := hist[len(hist)-1].TotalAmount
		momPct = round2(((cur - prev) / prev) * 100.0)
	}
	return hist, momPct
}

// buildInsightsSnapshot constructs a strictly sanitized, secret-free FinOps snapshot for LLM analysis.
// Only categories explicitly enabled in scopes are collected and emitted.
// It deliberately excludes credentials, DB IDs, notes, linked_entity, prometheus_node, and external_ref.
func (s *Server) buildInsightsSnapshot(ctx context.Context, uid string, now time.Time, scopes llm.InsightsScopes) llm.InsightsSnapshot {
	return s.buildInsightsSnapshotWithOptions(ctx, uid, now, scopes, true)
}

func (s *Server) buildInsightsSnapshotWithOptions(ctx context.Context, uid string, now time.Time, scopes llm.InsightsScopes, liveProm bool) llm.InsightsSnapshot {
	displayCur := s.GetDisplayCurrency(ctx, uid)
	acctCur := s.GetAccountingCurrency(ctx, uid)
	hasSpendScope := scopes.Subscriptions || scopes.Cloud || scopes.Electricity
	budget := 0.0
	budgetNative := 0.0
	budgetCur := ""
	if hasSpendScope {
		budget = s.GetMonthlyBudget(ctx, uid)
		if budget > 0 {
			budgetNative, budgetCur = s.GetMonthlyBudgetNative(ctx, uid)
		}
	}
	var subs []db.Subscription
	var allBills []db.Bill
	var activeBills map[string]db.Bill
	var activeBillsList map[string][]db.Bill
	if scopes.Subscriptions || scopes.VPS || scopes.Cloud || scopes.Electricity {
		subs, _ = s.Store.ListSubscriptions(ctx, uid)
		allBills, _ = s.Store.ListBills(ctx, uid, "")
		activeBillsList = renewal.ResolveActiveBillsListBySub(subs, allBills, now)
		activeBills = make(map[string]db.Bill, len(activeBillsList))
		for k, list := range activeBillsList {
			if len(list) > 0 {
				activeBills[k] = list[0]
			}
		}
	}
	var sourceNames map[string]string
	if scopes.Cloud || scopes.AI {
		sourceNames = s.sourceNameMap(ctx, uid)
	}
	var nodeResBySubID map[string]promcol.NodeResourceUsage
	if scopes.VPS && liveProm {
		nodeResBySubID = s.fetchNodeResourcesForInsights(ctx, uid, subs)
	}

	byCategory := map[string]float64{}
	byVendor := map[string]float64{}
	subByID := make(map[string]db.Subscription, len(subs))
	subMonthlyByID := make(map[string]float64, len(subs))
	seenDomains := map[string]bool{}
	var subItems []llm.InsightSubItem
	var upcomingRenewals []llm.InsightRenewalItem
	var fixedMonthly float64

	for _, sub := range subs {
		subByID[sub.ID] = sub
		if strings.EqualFold(sub.Category, "domain") {
			if le := strings.ToLower(strings.TrimSpace(sub.LinkedEntity)); le != "" {
				seenDomains[le] = true
			}
			if nm := strings.ToLower(strings.TrimSpace(sub.Name)); nm != "" {
				seenDomains[nm] = true
			}
		}
		if sub.Status != "active" {
			continue
		}
		mAmt, discounted := s.effectiveSubMonthlyAmount(ctx, sub, activeBillsList, displayCur)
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
		item := llm.InsightSubItem{
			Name:              sub.Name,
			Vendor:            vendor,
			Category:          sub.Category,
			BillingType:       sub.BillingType,
			Amount:            round2(sub.Amount),
			Currency:          sub.Currency,
			MonthlyCost:       round2(mAmt),
			AnnualCost:        round2(mAmt * 12),
			BillingCycle:      sub.BillingCycle,
			CustomCycleMonths: sub.CustomCycleMonths,
			NextRenewalDate:   sub.NextRenewalDate,
			Status:            sub.Status,
			AutoRenew:         sub.AutoRenew,
			DaysUntilRenewal:  daysPtr,
			DiscountedActive:  discounted,
			Tags:              cloneTags(sub.Tags),
			TrafficQuotaGB:    round2(sub.TrafficQuotaGB),
			TrafficResetDay:   sub.TrafficResetDay,
			TrafficMode:       sub.TrafficMode,
			CPUAvg7dPct:       nodeRes.CPUAvg7dPct,
			MemAvg7dPct:       nodeRes.MemAvg7dPct,
			DiskUsedPct:       nodeRes.DiskUsedPct,
			CPUCores:          nodeRes.CPUCores,
			MemTotalGB:        nodeRes.MemTotalGB,
			DiskTotalGB:       nodeRes.DiskTotalGB,
		}
		if b, ok := activeBills[sub.ID]; ok {
			if discounted {
				regBase := s.FX.Convert(sub.Amount, sub.Currency, displayCur)
				item.RegularMonthlyCost = round2(renewal.MonthlyAmortized(regBase, sub.BillingCycle, sub.CustomCycleMonths))
			}
			item.LastPaidAmount = round2(b.PaidAmount)
			item.LastListAmount = round2(b.ListAmount)
			item.LastDiscountAmount = round2(b.DiscountAmount)
			item.LastPromoNote = strings.TrimSpace(b.PromoNote)
		}
		subItems = append(subItems, item)
	}
	if len(subItems) > 0 {
		sort.Slice(subItems, func(i, j int) bool { return subItems[i].MonthlyCost > subItems[j].MonthlyCost })
		if len(subItems) > 60 {
			subItems = subItems[:60]
		}
	}

	var domItems []llm.InsightDomainItem
	var recentBills []llm.InsightBillItem
	var ytdTotalPaid, ytdTotalDiscount float64
	if scopes.Subscriptions {
		if doms, err := s.Store.ListDomainRecords(ctx, uid); err == nil {
			domItems = make([]llm.InsightDomainItem, 0, minInt(len(doms), 40))
			for _, dom := range doms {
				var du *int
				if d, ok := renewal.DaysUntil(dom.ExpiresAt, now); ok {
					dv := d
					du = &dv
					if !seenDomains[strings.ToLower(strings.TrimSpace(dom.Domain))] && d >= -3 && d <= 30 {
						dt := dom.ExpiresAt
						if len(dt) >= 10 {
							dt = dt[:10]
						}
						upcomingRenewals = append(upcomingRenewals, llm.InsightRenewalItem{
							Name:      dom.Domain,
							Vendor:    collector.NormalizeVendor(dom.Registrar),
							Category:  "domain",
							Date:      dt,
							DaysUntil: d,
							AutoRenew: dom.AutoRenew,
						})
					}
				}
				if len(domItems) < 40 {
					domItems = append(domItems, llm.InsightDomainItem{
						Domain:     dom.Domain,
						Registrar:  collector.NormalizeVendor(dom.Registrar),
						ExpiresAt:  dom.ExpiresAt,
						DaysUntil:  du,
						AutoRenew:  dom.AutoRenew,
						SourceType: dom.SourceType,
						Status:     parseDomainStatuses(dom.StatusJSON),
						SyncedAt:   dom.SyncedAt,
					})
				}
			}
		}
		curYearPrefix := fmt.Sprintf("%04d-", now.Year())
		recentBills = make([]llm.InsightBillItem, 0, 20)
		for _, b := range allBills {
			if strings.EqualFold(b.Category, "electricity") {
				continue
			}
			paidBase, discBase := s.billBaseAmounts(ctx, b, displayCur)
			if strings.HasPrefix(b.PaidDate, curYearPrefix) {
				ytdTotalPaid += paidBase
				ytdTotalDiscount += discBase
			}
			if len(recentBills) < 20 {
				recentBills = append(recentBills, llm.InsightBillItem{
					Title:          b.Title,
					Vendor:         collector.NormalizeVendor(b.Vendor),
					Category:       b.Category,
					PaidDate:       b.PaidDate,
					PeriodStart:    b.PeriodStart,
					PeriodEnd:      b.PeriodEnd,
					ListAmount:     round2(b.ListAmount),
					DiscountAmount: round2(b.DiscountAmount),
					PaidAmount:     round2(b.PaidAmount),
					Currency:       b.Currency,
					DisplayAmount:  round2(paidBase),
					PromoNote:      strings.TrimSpace(b.PromoNote),
				})
			}
		}
	}

	var cloudMTD float64
	var cloudItems []llm.InsightCloudItem
	if scopes.Cloud {
		var cloudByVendor map[string]float64
		cloudItems, cloudMTD, cloudByVendor = s.buildInsightCloudItems(ctx, uid, displayCur, subs, activeBillsList, sourceNames)
		if cloudMTD > 0 {
			byCategory["cloud_usage"] += cloudMTD
		}
		for v, amt := range cloudByVendor {
			byVendor[v] += amt
		}
	}

	var aiItems []llm.InsightAIItem
	if scopes.AI {
		aiItems = s.buildInsightAIItems(ctx, uid, displayCur, sourceNames)
	}

	var elecSummary *llm.InsightPowerSummary
	var elecCost30d, elecAnnual float64
	if scopes.Electricity {
		elecSummary, elecCost30d = s.buildInsightPowerSummary(ctx, uid, now, displayCur, allBills)
		elecEst := s.ResolveElectricityEstimateIn(ctx, uid, displayCur)
		elecAnnual = s.EstimateAnnualElectricityCostIn(ctx, uid, elecEst, displayCur)
		if elecCost30d > 0 {
			byCategory["electricity"] += elecCost30d
			byVendor["homelab_power"] += elecCost30d
		}
	}

	var oneOffMonthly float64
	if scopes.Subscriptions {
		oneOffMonthly = s.accumulateOneOffBills(ctx, allBills, subByID, now, displayCur, byCategory, byVendor)
	}

	var vpsItems []llm.InsightVPSItem
	trafficSourceMode := ""
	if scopes.VPS {
		trafficSourceMode = s.GetTrafficSourceConfig(ctx, uid).Mode
		vpsItems = s.buildInsightVPSItems(ctx, uid, now, subs, subByID, subMonthlyByID, nodeResBySubID)
	}

	var hist []llm.InsightHistoryPoint
	var momPct float64
	var monthActualPaid, monthPendingEst float64
	if hasSpendScope {
		hist, momPct = s.buildInsightMonthlyHistory(ctx, uid, displayCur, scopes, 12)
		monthActualPaid, monthPendingEst = s.computeMonthCashflow(ctx, uid, now, displayCur, subs, allBills, scopes)
	}

	// Recent 90-day discount savings (only when subscriptions scope is enabled)
	var recentSaved float64
	if scopes.Subscriptions {
		cutoff := now.AddDate(0, 0, -90).Format("2006-01-02")
		for _, b := range allBills {
			if b.PaidDate >= cutoff && b.DiscountAmount > 0 && !strings.EqualFold(b.Category, "electricity") {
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
		totalMonthly = round2(fixedMonthly + cloudMTD + elecCost30d + oneOffMonthly)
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

	fc := s.buildCashflowForecast(ctx, uid, displayCur, now)
	if elecSummary != nil {
		tariff := s.GetElectricityTariff(ctx, uid)
		est := s.ResolveElectricityEstimateIn(ctx, uid, displayCur)
		if tf := promcol.PredictAnnualTierJump(est.KWh, est.PriorYTDKWh, tariff, now); tf != nil && !tf.AlreadyMaxTier {
			elecSummary.EstimatedJumpDate = tf.EstimatedJumpDate
			elecSummary.DaysUntilJump = tf.DaysUntilJump
			elecSummary.WillJumpThisYear = tf.WillJumpThisYear
			elecSummary.DeltaPer100WMonthly = tf.DeltaPer100WMonthly
		}
	}

	return llm.InsightsSnapshot{
		AsOfDate:              now.Format("2006-01-02"),
		DisplayCurrency:       displayCur,
		AccountingCurrency:    acctCur,
		IncludedScopes:        scopes.EnabledList(),
		TotalMonthly:          totalMonthly,
		FixedMonthly:          round2(fixedMonthly),
		CloudMTD:              round2(cloudMTD),
		Electricity30dCost:    round2(elecCost30d),
		ElectricityAnnual:     round2(elecAnnual),
		OneOffMonthly:         round2(oneOffMonthly),
		MonthlyBudget:         round2(budget),
		MonthlyBudgetNative:   round2(budgetNative),
		MonthlyBudgetCurrency: budgetCur,
		BudgetUsedPct:         budgetUsedPct,
		MoMPct:                momPct,
		MonthActualPaid:       monthActualPaid,
		MonthPendingEstimate:  monthPendingEst,
		SinkingFundMonthly:    fc.SinkingFundMonthly,
		ForecastPeakMonth:     fc.PeakMonth,
		ForecastPeakAmount:    fc.PeakAmount,
		TrafficSourceMode:     trafficSourceMode,
		CategoryShare:         catList,
		TopVendors:            vendorList,
		MonthlyHistory:        hist,
		UpcomingRenewals:      upcomingRenewals,
		VPSTraffic:            vpsItems,
		Subscriptions:         subItems,
		Domains:               domItems,
		RecentBills:           recentBills,
		YTDTotalPaid:          round2(ytdTotalPaid),
		YTDTotalDiscount:      round2(ytdTotalDiscount),
		CloudAccounts:         cloudItems,
		AIAccounts:            aiItems,
		Electricity:           elecSummary,
		RecentDiscountSaved:   round2(recentSaved),
	}
}

func (s *Server) handleLLMConsolidate(w http.ResponseWriter, r *http.Request) {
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
	displayCur := s.GetDisplayCurrency(ctx, uid)
	now := time.Now().UTC()
	vpsList, _ := s.buildVPSTrafficViews(ctx, uid, now)
	summary := s.buildVPSEfficiencySummary(ctx, uid, displayCur, vpsList, now)
	if len(summary.Items) < 2 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at least 2 VPS nodes are required for consolidation analysis"})
		return
	}
	rtbUnitPrice := s.FX.Convert(1, "RTB", displayCur)
	if wantsSSE(r) {
		sse := startSSE(w)
		sse.Stage("thinking", sseStageLabel("thinking", lang))
		sCtx := attachLLMStream(ctx, sse, "summary", lang)
		plan, err := llm.AnalyzeConsolidation(sCtx, nil, cfg, summary, displayCur, rtbUnitPrice, lang)
		if err != nil {
			sse.Error(err.Error())
			return
		}
		sse.Result(plan)
		return
	}
	plan, err := llm.AnalyzeConsolidation(ctx, nil, cfg, summary, displayCur, rtbUnitPrice, lang)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, plan)
}
