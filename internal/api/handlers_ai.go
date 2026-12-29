package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	promcol "github.com/HomoLand/RedTeaBill/internal/collector/prometheus"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/notify"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

const digestLastPeriodSettingKey = "ai_digest_last_period"

func digestPeriodKey(schedule string, now time.Time) string {
	utc := now.UTC()
	if strings.EqualFold(schedule, "weekly") {
		y, w := utc.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", y, w)
	}
	return utc.Format("2006-01")
}

func (s *Server) isDigestDue(ctx context.Context, uid, schedule string, now time.Time) bool {
	utc := now.UTC()
	if strings.EqualFold(schedule, "weekly") {
		wd := utc.Weekday()
		if wd != time.Monday && wd != time.Tuesday {
			return false
		}
	} else if utc.Day() > 3 {
		return false
	}
	s.syncMu.Lock()
	retryUntil, hasBackoff := s.digestRetryAfter[uid]
	s.syncMu.Unlock()
	if hasBackoff && utc.Before(retryUntil) {
		return false
	}
	periodKey := digestPeriodKey(schedule, utc)
	if st, ok, err := s.Store.GetUserSetting(ctx, uid, digestLastPeriodSettingKey); err == nil && ok {
		if strings.TrimSpace(st.ValueText) == periodKey {
			return false
		}
	}
	return true
}

func redactInlineSecrets(msg string, secrets ...string) string {
	out := msg
	for _, sec := range secrets {
		s := strings.TrimSpace(sec)
		if len(s) >= 4 && strings.Contains(out, s) {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	return out
}

// SendAIDigest generates a concise FinOps digest and delivers it via enabled notification channels.
func (s *Server) SendAIDigest(ctx context.Context, uid string, now time.Time, manual bool) (*llm.DigestReport, int, error) {
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		return nil, 0, fmt.Errorf("AI assistant is not configured. Enable it in Settings -> AI Assistant.")
	}
	if !manual && !cfg.DigestEnabled {
		return nil, 0, fmt.Errorf("AI periodic digest is disabled")
	}
	scopes := cfg.EffectiveInsightsScopes()
	if !scopes.Any() {
		return nil, 0, fmt.Errorf("select at least one analysis scope for AI periodic digest")
	}
	channels, err := s.Store.ListNotificationChannels(ctx, uid)
	if err != nil {
		return nil, 0, err
	}
	enabledChannels := make([]db.NotificationChannel, 0, len(channels))
	for _, ch := range channels {
		if ch.Enabled {
			enabledChannels = append(enabledChannels, ch)
		}
	}
	if len(enabledChannels) == 0 {
		return nil, 0, fmt.Errorf("no enabled notification channels found. Configure one in Settings -> Alerts.")
	}

	schedule := "monthly"
	if strings.EqualFold(cfg.DigestSchedule, "weekly") {
		schedule = "weekly"
	}
	lang := "zh"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.DigestLang)), "en") {
		lang = "en"
	}
	periodKey := digestPeriodKey(schedule, now)
	snap := s.buildInsightsSnapshot(ctx, uid, now, scopes)
	report, err := llm.GenerateDigest(ctx, nil, cfg, snap, schedule, periodKey, lang, now)
	if err != nil {
		if !manual {
			s.setDigestRetryBackoff(uid, now.UTC().Add(time.Hour))
		}
		return nil, 0, err
	}

	sent := 0
	dedupDate := now.UTC().Format("2006-01-02")
	for _, ch := range enabledChannels {
		secrets, decErr := s.Cipher.DecryptMap(ch.SecretsEnc)
		if decErr != nil {
			_ = s.Store.InsertAlertLog(ctx, &db.AlertLog{
				UserID:    uid,
				RuleType:  "ai_digest",
				EntityKey: periodKey,
				DedupDate: dedupDate,
				Severity:  report.Severity,
				Title:     report.Title,
				Message:   report.Body,
				ChannelID: ch.ID,
				Status:    "failed",
				ErrorText: "decrypt secrets: " + decErr.Error(),
			})
			continue
		}
		notifier, buildErr := notify.BuildNotifier(ch, secrets, s.Notifier.HTTPClient)
		if buildErr != nil {
			_ = s.Store.InsertAlertLog(ctx, &db.AlertLog{
				UserID:    uid,
				RuleType:  "ai_digest",
				EntityKey: periodKey,
				DedupDate: dedupDate,
				Severity:  report.Severity,
				Title:     report.Title,
				Message:   report.Body,
				ChannelID: ch.ID,
				Status:    "failed",
				ErrorText: buildErr.Error(),
			})
			continue
		}
		sendErr := notifier.Send(ctx, notify.AlertPayload{
			RuleType:  "ai_digest",
			EntityKey: periodKey,
			Severity:  report.Severity,
			Title:     report.Title,
			Message:   report.Body,
			Timestamp: now.UTC().Format(time.RFC3339),
		})
		status := "sent"
		errTxt := ""
		if sendErr != nil {
			status = "failed"
			errTxt = sendErr.Error()
		} else {
			sent++
		}
		_ = s.Store.InsertAlertLog(ctx, &db.AlertLog{
			UserID:    uid,
			RuleType:  "ai_digest",
			EntityKey: periodKey,
			DedupDate: dedupDate,
			Severity:  report.Severity,
			Title:     report.Title,
			Message:   report.Body,
			ChannelID: ch.ID,
			Status:    status,
			ErrorText: errTxt,
		})
	}
	if sent > 0 {
		s.clearDigestRetryBackoff(uid)
		if !manual {
			_ = s.Store.SetUserSetting(ctx, uid, digestLastPeriodSettingKey, periodKey, false)
		}
	} else if !manual {
		s.setDigestRetryBackoff(uid, now.UTC().Add(time.Hour))
	}
	return report, sent, nil
}

func (s *Server) handleSendAIDigest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	if !cfg.EffectiveInsightsScopes().Any() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "select at least one analysis scope for AI periodic digest"})
		return
	}
	channels, err := s.Store.ListNotificationChannels(ctx, uid)
	if err != nil {
		writeInternalError(w, "list notification channels failed", err)
		return
	}
	hasEnabled := false
	for _, ch := range channels {
		if ch.Enabled {
			hasEnabled = true
			break
		}
	}
	if !hasEnabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no enabled notification channels found. Configure one in Settings -> Alerts."})
		return
	}

	s.syncMu.Lock()
	if s.digestRunning[uid] {
		s.syncMu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "digest delivery already in progress"})
		return
	}
	s.digestRunning[uid] = true
	s.syncMu.Unlock()
	defer func() {
		s.syncMu.Lock()
		delete(s.digestRunning, uid)
		s.syncMu.Unlock()
	}()

	report, sent, err := s.SendAIDigest(ctx, uid, time.Now().UTC(), true)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     sent > 0,
		"sent":   sent,
		"report": report,
	})
}

func (s *Server) handleLLMPromQLAssist(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	if !cfg.PromQLAssistEnabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI PromQL assistant is disabled. Enable it in Settings -> AI Assistant."})
		return
	}
	var req struct {
		Goal         string            `json:"goal"`
		ContextTab   string            `json:"context_tab"`
		Description  string            `json:"description"`
		CurrentExpr  string            `json:"current_expr"`
		CurrentExprs map[string]string `json:"current_exprs"`
		LastError    string            `json:"last_error"`
		Lang         string            `json:"lang"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	goal := strings.ToLower(strings.TrimSpace(req.Goal))
	if goal != "" && goal != "auto" && !llm.ValidPromQLGoals[goal] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid PromQL goal"})
		return
	}
	if utf8.RuneCountInString(req.Description) > 1000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "description must be 1000 characters or fewer"})
		return
	}
	if utf8.RuneCountInString(req.CurrentExpr) > 2000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "current_expr must be 2000 characters or fewer"})
		return
	}
	if utf8.RuneCountInString(req.LastError) > 2000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "last_error must be 2000 characters or fewer"})
		return
	}
	ctxTab := strings.ToLower(strings.TrimSpace(req.ContextTab))
	switch ctxTab {
	case "power", "traffic", "node":
	default:
		ctxTab = ""
	}
	promCfg := s.GetPrometheusConfig(ctx, uid)
	var currentExprs map[string]string
	if req.CurrentExprs != nil {
		currentExprs = make(map[string]string, len(req.CurrentExprs))
		for k, v := range req.CurrentExprs {
			key := strings.ToLower(strings.TrimSpace(k))
			if !llm.ValidPromQLGoals[key] {
				continue
			}
			if utf8.RuneCountInString(v) > 2000 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "current_exprs value must be 2000 characters or fewer"})
				return
			}
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				currentExprs[key] = trimmed
			}
		}
	} else {
		powerCfg := s.GetPowerSourceConfig(ctx, uid)
		trafficCfg := s.GetTrafficSourceConfig(ctx, uid)
		currentExprs = map[string]string{
			"power_30d": powerCfg.PromQLExpr,
			"power_ytd": powerCfg.YTDPromQLExpr,
			"vps_tx":    trafficCfg.VPSTXExpr,
			"vps_rx":    trafficCfg.VPSRXExpr,
			"node_cpu":  promCfg.NodeCPUExpr,
			"node_mem":  promCfg.NodeMemExpr,
			"node_disk": promCfg.NodeDiskExpr,
		}
	}
	for k, v := range currentExprs {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			currentExprs[k] = redactInlineSecrets(trimmed, promCfg.Password, promCfg.BearerToken)
		}
	}
	cleanDesc := redactInlineSecrets(strings.TrimSpace(req.Description), promCfg.Password, promCfg.BearerToken)
	cleanErr := redactInlineSecrets(strings.TrimSpace(req.LastError), promCfg.Password, promCfg.BearerToken)
	cleanExpr := redactInlineSecrets(strings.TrimSpace(req.CurrentExpr), promCfg.Password, promCfg.BearerToken)
	if cleanDesc == "" && cleanErr == "" && !llm.HasAnyPromQLExpr(cleanExpr, currentExprs) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "description or current expression/error is required"})
		return
	}

	filterGoal := goal
	if filterGoal == "auto" {
		filterGoal = ""
	}
	var hintParts []string
	if cleanDesc != "" {
		hintParts = append(hintParts, cleanDesc)
	}
	if cleanExpr != "" {
		hintParts = append(hintParts, cleanExpr)
	}
	keys := make([]string, 0, len(currentExprs))
	for k := range currentExprs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := strings.TrimSpace(currentExprs[k]); v != "" {
			hintParts = append(hintParts, v)
		}
	}
	filterHint := strings.Join(hintParts, " ")

	var available []string
	if promCfg.Enabled && strings.TrimSpace(promCfg.URL) != "" {
		pCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		if names, err := promcol.NewClient(promCfg).ListMetricNames(pCtx); err == nil {
			available = promcol.FilterRelevantMetrics(names, filterGoal, filterHint, 80)
		}
		cancel()
	}
	lang := "en"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Lang)), "zh") {
		lang = "zh"
	}
	res, err := llm.GeneratePromQLAssist(ctx, nil, cfg, llm.PromQLAssistRequest{
		Goal:             goal,
		ContextTab:       ctxTab,
		Description:      cleanDesc,
		CurrentExpr:      cleanExpr,
		CurrentExprs:     currentExprs,
		LastError:        cleanErr,
		AvailableMetrics: available,
		Lang:             lang,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLLMRenewalAdvice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	if !cfg.RenewalAdviceEnabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI renewal advisor is disabled. Enable it in Settings -> AI Assistant."})
		return
	}
	var req struct {
		SubscriptionID string `json:"subscription_id"`
		Lang           string `json:"lang"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	subID := strings.TrimSpace(req.SubscriptionID)
	if subID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "subscription_id is required"})
		return
	}
	sub, err := s.Store.GetSubscription(ctx, uid, subID)
	if err != nil {
		writeInternalError(w, "get subscription failed", err)
		return
	}
	if sub == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}

	now := time.Now().UTC()
	displayCur := s.GetDisplayCurrency(ctx, uid)
	allSubs, _ := s.Store.ListSubscriptions(ctx, uid)
	allBills, _ := s.Store.ListBills(ctx, uid, sub.ID)
	peerCount := 0
	for _, other := range allSubs {
		if other.ID != sub.ID && other.Status == "active" && strings.EqualFold(other.Category, sub.Category) {
			peerCount++
		}
	}

	recentBills := make([]llm.RenewalBillFact, 0, minInt(len(allBills), 6))
	for i, b := range allBills {
		if i >= 6 {
			break
		}
		recentBills = append(recentBills, llm.RenewalBillFact{
			PaidDate:       b.PaidDate,
			ListAmount:     round2(b.ListAmount),
			DiscountAmount: round2(b.DiscountAmount),
			PaidAmount:     round2(b.PaidAmount),
			Currency:       b.Currency,
			PromoNote:      strings.TrimSpace(b.PromoNote),
		})
	}

	var daysPtr *int
	if d, ok := renewal.DaysUntil(sub.NextRenewalDate, now); ok {
		days := d
		daysPtr = &days
	}

	var vpsUsage *llm.RenewalVPSUsage
	if strings.EqualFold(sub.Category, "vps") {
		vpsViews, _ := s.buildVPSTrafficViews(ctx, uid, now)
		panelBySub := map[string]db.PanelTrafficSnapshot{}
		if pts, err := s.Store.ListPanelTrafficSnapshots(ctx, uid); err == nil {
			for _, pt := range pts {
				if m := db.MatchPanelSubscription(pt, allSubs); m != nil && m.ID == sub.ID {
					panelBySub["panel:"+pt.ID] = pt
				}
			}
		}
		for _, v := range vpsViews {
			if v.SubscriptionID == sub.ID || panelBySub[v.SubscriptionID].ID != "" {
				vpsUsage = &llm.RenewalVPSUsage{
					TrafficCollected: v.TrafficCollected,
					UsedGB:           round2(v.UsedGB),
					QuotaGB:          round2(v.QuotaGB),
					PercentUsed:      round2(v.PercentUsed),
					TrafficMode:      v.TrafficMode,
					ResourcesStatus:  v.ResourcesStatus,
					CPUAvg7dPct:      v.CPUAvg7dPct,
					MemAvg7dPct:      v.MemAvg7dPct,
					DiskUsedPct:      v.DiskUsedPct,
				}
				break
			}
		}
	}

	baseAmt := s.FX.Convert(sub.Amount, sub.Currency, displayCur)
	mCost := renewal.MonthlyAmortized(baseAmt, sub.BillingCycle, sub.CustomCycleMonths)
	dossier := llm.RenewalDossier{
		AsOfDate:          now.Format("2006-01-02"),
		Currency:          displayCur,
		Name:              sub.Name,
		Vendor:            collector.NormalizeVendor(sub.Vendor),
		Category:          sub.Category,
		BillingCycle:      sub.BillingCycle,
		CustomCycleMonths: sub.CustomCycleMonths,
		Amount:            round2(sub.Amount),
		MonthlyCost:       round2(mCost),
		AnnualCost:        round2(mCost * 12),
		NextRenewalDate:   sub.NextRenewalDate,
		DaysUntilRenewal:  daysPtr,
		AutoRenew:         sub.AutoRenew,
		RecentBills:       recentBills,
		VPSUsage:          vpsUsage,
		PeerCountSameCat:  peerCount,
	}

	lang := "en"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Lang)), "zh") {
		lang = "zh"
	}
	advice, err := llm.GenerateRenewalAdvice(ctx, nil, cfg, dossier, lang, now)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, advice)
}

func (s *Server) summarizeBillsForYear(ctx context.Context, bills []db.Bill, year int, displayCur string, scopes llm.InsightsScopes) *llm.QAYearBillsSummary {
	prefix := fmt.Sprintf("%04d-", year)
	byCat := map[string]float64{}
	byVendor := map[string]float64{}
	byMonth := map[string]float64{}
	var totalPaid, totalDisc float64
	count := 0
	for _, b := range bills {
		if !strings.HasPrefix(b.PaidDate, prefix) {
			continue
		}
		isElec := strings.EqualFold(b.Category, "electricity")
		if isElec && !scopes.Electricity {
			continue
		}
		if !isElec && !scopes.Subscriptions {
			continue
		}
		paidBase, discBase := s.billBaseAmounts(ctx, b, displayCur)
		totalPaid += paidBase
		totalDisc += discBase
		count++
		byCat[b.Category] += paidBase
		vendor := collector.NormalizeVendor(b.Vendor)
		if vendor == "" {
			vendor = b.Title
		}
		byVendor[vendor] += paidBase
		if len(b.PaidDate) >= 7 {
			byMonth[b.PaidDate[:7]] += paidBase
		}
	}
	if count == 0 {
		return &llm.QAYearBillsSummary{Year: year}
	}
	catList := sortedNameValues(byCat, 12)
	vendorList := sortedNameValues(byVendor, 12)
	monthList := make([]llm.InsightNameValue, 0, len(byMonth))
	for k, v := range byMonth {
		monthList = append(monthList, llm.InsightNameValue{Name: k, Value: round2(v)})
	}
	sort.Slice(monthList, func(i, j int) bool { return monthList[i].Name < monthList[j].Name })
	return &llm.QAYearBillsSummary{
		Year:          year,
		TotalPaid:     round2(totalPaid),
		TotalDiscount: round2(totalDisc),
		BillCount:     count,
		ByCategory:    catList,
		ByVendor:      vendorList,
		ByMonth:       monthList,
	}
}

func sortedNameValues(m map[string]float64, limit int) []llm.InsightNameValue {
	out := make([]llm.InsightNameValue, 0, len(m))
	for k, v := range m {
		if v > 0 {
			out = append(out, llm.InsightNameValue{Name: k, Value: round2(v)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Value > out[j].Value })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *Server) buildLedgerQAContext(ctx context.Context, uid string, now time.Time, scopes llm.InsightsScopes) llm.LedgerQAContext {
	displayCur := s.GetDisplayCurrency(ctx, uid)
	hasSpend := scopes.Subscriptions || scopes.Cloud || scopes.Electricity
	budget := 0.0
	if hasSpend {
		budget = s.GetMonthlyBudget(ctx, uid)
	}
	qCtx := llm.LedgerQAContext{
		AsOfDate:        now.Format("2006-01-02"),
		DisplayCurrency: displayCur,
		IncludedScopes:  scopes.EnabledList(),
		MonthlyBudget:   round2(budget),
	}

	var subs []db.Subscription
	var bills []db.Bill
	var activeBills map[string]db.Bill
	if scopes.Subscriptions || scopes.VPS || scopes.Cloud || scopes.Electricity {
		subs, _ = s.Store.ListSubscriptions(ctx, uid)
		bills, _ = s.Store.ListBills(ctx, uid, "")
		activeBills = renewal.ResolveActiveBillsBySub(subs, bills, now)
	}

	var fixedMonthly, cloudMTD, elecCost30d float64
	seenDomains := map[string]bool{}
	if scopes.Subscriptions {
		subItems := make([]llm.QASubItem, 0, len(subs))
		for _, sub := range subs {
			if strings.EqualFold(sub.Category, "domain") {
				if le := strings.ToLower(strings.TrimSpace(sub.LinkedEntity)); le != "" {
					seenDomains[le] = true
				}
				if nm := strings.ToLower(strings.TrimSpace(sub.Name)); nm != "" {
					seenDomains[nm] = true
				}
			}
			baseAmt, _ := s.effectiveSubBaseAmount(ctx, sub, activeBills, displayCur)
			mAmt := renewal.MonthlyAmortized(baseAmt, sub.BillingCycle, sub.CustomCycleMonths)
			if sub.Status == "active" {
				fixedMonthly += mAmt
				if d, ok := renewal.DaysUntil(sub.NextRenewalDate, now); ok && d >= -3 && d <= 90 && !renewal.IsSubPaidForDueDate(sub.ID, sub.NextRenewalDate, bills) {
					qCtx.Upcoming90d = append(qCtx.Upcoming90d, llm.QAUpcomingItem{
						Name:      sub.Name,
						Kind:      "subscription",
						Category:  sub.Category,
						Vendor:    collector.NormalizeVendor(sub.Vendor),
						Date:      sub.NextRenewalDate,
						DaysUntil: d,
						Amount:    round2(sub.Amount),
						Currency:  sub.Currency,
						AutoRenew: sub.AutoRenew,
					})
				}
			}
			subItems = append(subItems, llm.QASubItem{
				Name:            sub.Name,
				Vendor:          collector.NormalizeVendor(sub.Vendor),
				Category:        sub.Category,
				BillingCycle:    sub.BillingCycle,
				Amount:          round2(sub.Amount),
				Currency:        sub.Currency,
				MonthlyDisplay:  round2(mAmt),
				NextRenewalDate: sub.NextRenewalDate,
				Status:          sub.Status,
				AutoRenew:       sub.AutoRenew,
			})
		}
		sort.Slice(subItems, func(i, j int) bool { return subItems[i].MonthlyDisplay > subItems[j].MonthlyDisplay })
		if len(subItems) > 60 {
			subItems = subItems[:60]
		}
		qCtx.Subscriptions = subItems

		if doms, err := s.Store.ListDomainRecords(ctx, uid); err == nil {
			domItems := make([]llm.QADomainItem, 0, len(doms))
			for _, dom := range doms {
				var du *int
				if d, ok := renewal.DaysUntil(dom.ExpiresAt, now); ok {
					dv := d
					du = &dv
					if !seenDomains[strings.ToLower(strings.TrimSpace(dom.Domain))] && d >= -3 && d <= 90 {
						dt := dom.ExpiresAt
						if len(dt) >= 10 {
							dt = dt[:10]
						}
						qCtx.Upcoming90d = append(qCtx.Upcoming90d, llm.QAUpcomingItem{
							Name:      dom.Domain,
							Kind:      "domain",
							Category:  "domain",
							Vendor:    collector.NormalizeVendor(dom.Registrar),
							Date:      dt,
							DaysUntil: d,
							AutoRenew: dom.AutoRenew,
						})
					}
				}
				domItems = append(domItems, llm.QADomainItem{
					Domain:    dom.Domain,
					Registrar: collector.NormalizeVendor(dom.Registrar),
					ExpiresAt: dom.ExpiresAt,
					DaysUntil: du,
					AutoRenew: dom.AutoRenew,
				})
			}
			if len(domItems) > 40 {
				domItems = domItems[:40]
			}
			qCtx.Domains = domItems
		}
		sort.Slice(qCtx.Upcoming90d, func(i, j int) bool { return qCtx.Upcoming90d[i].DaysUntil < qCtx.Upcoming90d[j].DaysUntil })
		if len(qCtx.Upcoming90d) > 30 {
			qCtx.Upcoming90d = qCtx.Upcoming90d[:30]
		}
	}

	if scopes.Subscriptions || scopes.Electricity {
		qCtx.YTD = s.summarizeBillsForYear(ctx, bills, now.Year(), displayCur, scopes)
		qCtx.PrevYear = s.summarizeBillsForYear(ctx, bills, now.Year()-1, displayCur, scopes)
		recent := make([]llm.QABillItem, 0, minInt(len(bills), 40))
		for _, b := range bills {
			isElec := strings.EqualFold(b.Category, "electricity")
			if (isElec && !scopes.Electricity) || (!isElec && !scopes.Subscriptions) {
				continue
			}
			paidBase, _ := s.billBaseAmounts(ctx, b, displayCur)
			recent = append(recent, llm.QABillItem{
				Title:          b.Title,
				Vendor:         collector.NormalizeVendor(b.Vendor),
				Category:       b.Category,
				PaidDate:       b.PaidDate,
				PaidAmount:     round2(b.PaidAmount),
				DiscountAmount: round2(b.DiscountAmount),
				Currency:       b.Currency,
				DisplayAmount:  round2(paidBase),
				PromoNote:      strings.TrimSpace(b.PromoNote),
				UsageKWh:       round2(b.UsageKWh),
			})
			if len(recent) >= 40 {
				break
			}
		}
		qCtx.RecentBills = recent
	}

	var sourceNames map[string]string
	if scopes.Cloud || scopes.AI {
		sourceNames = s.sourceNameMap(ctx, uid)
	}
	if scopes.Cloud {
		cloudSnaps, _ := s.Store.ListLatestCloudSnapshots(ctx, uid)
		syncedBySource := s.syncedCloudMonthlyBySource(ctx, subs, activeBills, displayCur)
		qCtx.CloudAccounts = make([]llm.InsightCloudItem, 0, len(cloudSnaps))
		for _, cs := range cloudSnaps {
			acctName := cs.AccountName
			if nm := sourceNames[cs.SourceID]; nm != "" {
				acctName = nm
			}
			mBase := s.FX.Convert(cs.MTDSpend, cs.Currency, displayCur)
			cloudMTD += s.effectiveCloudSnapshotMTD(cs, mBase, syncedBySource)
			qCtx.CloudAccounts = append(qCtx.CloudAccounts, llm.InsightCloudItem{
				Provider:      cs.Provider,
				AccountName:   acctName,
				Currency:      cs.Currency,
				CashBalance:   round2(cs.CashBalance),
				CreditBalance: round2(cs.CreditBalance),
				MTDSpend:      round2(cs.MTDSpend),
			})
		}
	}
	if scopes.AI {
		aiSnaps, _ := s.Store.ListLatestAICreditSnapshots(ctx, uid)
		qCtx.AIAccounts = make([]llm.InsightAIItem, 0, len(aiSnaps))
		for _, as := range aiSnaps {
			acctName := as.AccountName
			if nm := sourceNames[as.SourceID]; nm != "" {
				acctName = nm
			}
			qCtx.AIAccounts = append(qCtx.AIAccounts, llm.InsightAIItem{
				Provider:         as.Provider,
				AccountName:      acctName,
				Currency:         as.Currency,
				RemainingBalance: round2(as.RemainingBalance),
				TotalUsage:       round2(as.TotalUsage),
			})
		}
	}
	if scopes.Electricity {
		tariff := s.GetElectricityTariff(ctx, uid)
		elecEst := s.ResolveElectricityEstimateIn(ctx, uid, displayCur)
		elecCost30d = elecEst.Cost
		qCtx.Electricity = &llm.InsightPowerSummary{
			KWh30d:      round2(elecEst.KWh),
			Cost30d:     round2(elecEst.Cost),
			Source:      elecEst.Source,
			TariffMode:  tariff.Mode,
			TierCycle:   tariff.TierCycle,
			PriorYTDKWh: round2(elecEst.PriorYTDKWh),
		}
	}
	if scopes.VPS {
		vpsViews, _ := s.buildVPSTrafficViews(ctx, uid, now)
		qCtx.VPSTraffic = make([]llm.InsightVPSItem, 0, minInt(len(vpsViews), 40))
		for i, v := range vpsViews {
			if i >= 40 {
				break
			}
			qCtx.VPSTraffic = append(qCtx.VPSTraffic, llm.InsightVPSItem{
				Name:             v.Name,
				Vendor:           collector.NormalizeVendor(v.Vendor),
				UsedGB:           round2(v.UsedGB),
				QuotaGB:          round2(v.QuotaGB),
				PercentUsed:      round2(v.PercentUsed),
				TrafficCollected: v.TrafficCollected,
				TrafficMode:      v.TrafficMode,
				Source:           v.Source,
				ResourcesStatus:  v.ResourcesStatus,
				CPUAvg7dPct:      v.CPUAvg7dPct,
				MemAvg7dPct:      v.MemAvg7dPct,
				DiskUsedPct:      v.DiskUsedPct,
			})
		}
	}

	if hasSpend {
		qCtx.FixedMonthly = round2(fixedMonthly)
		qCtx.CloudMTD = round2(cloudMTD)
		qCtx.Electricity30dCost = round2(elecCost30d)
		qCtx.TotalMonthly = round2(fixedMonthly + cloudMTD + elecCost30d)
	}
	return qCtx
}

func (s *Server) handleLLMAsk(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	if !cfg.QAEnabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI ledger Q&A is disabled. Enable it in Settings -> AI Assistant."})
		return
	}
	scopes := cfg.EffectiveInsightsScopes()
	if !scopes.Any() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "select at least one analysis scope for AI ledger Q&A"})
		return
	}
	var req struct {
		Question string `json:"question"`
		Lang     string `json:"lang"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	q := strings.TrimSpace(req.Question)
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "question is required"})
		return
	}
	if utf8.RuneCountInString(q) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "question must be 500 characters or fewer"})
		return
	}
	lang := "en"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Lang)), "zh") {
		lang = "zh"
	}
	now := time.Now().UTC()
	qCtx := s.buildLedgerQAContext(ctx, uid, now, scopes)
	res, err := llm.AnswerLedgerQuestion(ctx, nil, cfg, qCtx, q, lang, now)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
