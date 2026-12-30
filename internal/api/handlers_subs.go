package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

const maxImportSubscriptions = 2000

func csvCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}

func (s *Server) handleListSubscriptions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	items, err := s.Store.ListSubscriptions(ctx, uid)
	if err != nil {
		writeInternalError(w, "list subscriptions failed", err)
		return
	}
	baseCur := s.GetDisplayCurrency(ctx, uid)
	acctCur := s.GetAccountingCurrency(ctx, uid)
	now := time.Now().UTC()
	catFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("category")))
	statusFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	type enrichedSub struct {
		db.Subscription
		BaseAmount      float64 `json:"base_amount"`
		MonthlyBaseCost float64 `json:"monthly_base_cost"`
		AnnualBaseCost  float64 `json:"annual_base_cost"`
		DaysUntil       *int    `json:"days_until"`
		FXLocked        bool    `json:"fx_locked"`
	}
	allBills, _ := s.Store.ListBills(ctx, uid, "")
	activeBills := renewal.ResolveActiveBillsListBySub(items, allBills, now)
	out := make([]enrichedSub, 0, len(items))
	for _, it := range items {
		if catFilter != "" && catFilter != "all" && strings.ToLower(it.Category) != catFilter {
			continue
		}
		if statusFilter != "" && statusFilter != "all" && strings.ToLower(it.Status) != statusFilter {
			continue
		}
		if q != "" {
			hay := strings.ToLower(it.Name + " " + it.Vendor + " " + it.LinkedEntity + " " + it.PrometheusNode + " " + it.Notes + " " + strings.Join(it.Tags, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		mAmt, fxLocked := s.effectiveSubMonthlyAmount(ctx, it, activeBills, baseCur)
		baseAmt := s.FX.Convert(it.Amount, it.Currency, baseCur)
		if fxLocked {
			var sum float64
			for _, b := range activeBills[it.ID] {
				if b.PaidAmount > 0 || b.DiscountAmount > 0 || b.ListAmount > 0 || b.BaseAmount > 0 {
					if pb, _ := s.billBaseAmounts(ctx, b, baseCur); pb >= 0 {
						sum += pb
					}
				}
			}
			baseAmt = sum
		} else if it.Amount <= 0 {
			baseAmt = 0
		}
		var du *int
		if d, ok := renewal.DaysUntil(it.NextRenewalDate, now); ok {
			du = &d
		}
		out = append(out, enrichedSub{
			Subscription:    it,
			BaseAmount:      round2(baseAmt),
			MonthlyBaseCost: round2(mAmt),
			AnnualBaseCost:  round2(mAmt * 12),
			DaysUntil:       du,
			FXLocked:        fxLocked,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":               out,
		"base_currency":       baseCur,
		"display_currency":    baseCur,
		"accounting_currency": acctCur,
	})
}

func (s *Server) handleGetSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	sub, err := s.Store.GetSubscription(ctx, uid, chi.URLParam(r, "id"))
	if err != nil {
		writeInternalError(w, "get subscription failed", err)
		return
	}
	if sub == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}
	writeJSON(w, http.StatusOK, sub)
}

func (s *Server) handleCreateSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var sub db.Subscription
	if err := readJSON(w, r, &sub); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	sub.ID = ""
	sub.UserID = uid
	if strings.TrimSpace(sub.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}
	sub.Vendor = collector.NormalizeVendor(sub.Vendor)
	sub.Currency = strings.ToUpper(strings.TrimSpace(sub.Currency))
	if sub.Currency == "RTB" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "subscription currency must be a fiat currency (RTB is display-only)"})
		return
	}
	if !isFiniteNonNeg(sub.Amount) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "amount must be a non-negative finite number"})
		return
	}
	if err := s.Store.CreateSubscription(ctx, &sub); err != nil {
		writeInternalError(w, "create subscription failed", err)
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	if shouldRefreshNodeResources(&sub) {
		s.triggerNodeResourceSync(uid, 15*time.Second)
	}
	writeJSON(w, http.StatusCreated, sub)
}

func (s *Server) handleUpdateSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	existing, err := s.Store.GetSubscription(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get subscription failed", err)
		return
	}
	if existing == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}
	var sub db.Subscription
	if err := readJSON(w, r, &sub); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	sub.ID = id
	sub.UserID = uid
	if strings.TrimSpace(sub.ExternalRef) == "" {
		sub.ExternalRef = existing.ExternalRef
	}
	sub.Vendor = collector.NormalizeVendor(sub.Vendor)
	sub.Currency = strings.ToUpper(strings.TrimSpace(sub.Currency))
	if sub.Currency == "RTB" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "subscription currency must be a fiat currency (RTB is display-only)"})
		return
	}
	if !isFiniteNonNeg(sub.Amount) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "amount must be a non-negative finite number"})
		return
	}
	if err := s.Store.UpdateSubscription(ctx, &sub); err != nil {
		writeInternalError(w, "update subscription failed", err)
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	if shouldRefreshNodeResources(&sub) &&
		(existing.EffectivePrometheusNode() != sub.EffectivePrometheusNode() ||
			existing.Status != sub.Status ||
			existing.Category != sub.Category) {
		s.triggerNodeResourceSync(uid, 15*time.Second)
	}
	writeJSON(w, http.StatusOK, sub)
}

func shouldRefreshNodeResources(sub *db.Subscription) bool {
	if sub == nil || sub.Status != "active" {
		return false
	}
	cat := strings.ToLower(strings.TrimSpace(sub.Category))
	return (cat == "vps" || cat == "cloud_fixed" || cat == "hardware") &&
		strings.TrimSpace(sub.EffectivePrometheusNode()) != ""
}

func (s *Server) handleDeleteSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	deleted, err := s.Store.DeleteSubscription(ctx, uid, chi.URLParam(r, "id"))
	if err != nil {
		writeInternalError(w, "delete subscription failed", err)
		return
	}
	if !deleted {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleRenewSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	sub, err := s.Store.GetSubscription(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get subscription failed", err)
		return
	}
	if sub == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription not found"})
		return
	}
	var req struct {
		PaidAmount          *float64 `json:"paid_amount"`
		ListAmount          *float64 `json:"list_amount"`
		DiscountAmount      *float64 `json:"discount_amount"`
		PaidDate            string   `json:"paid_date"`
		PromoNote           string   `json:"promo_note"`
		Notes               string   `json:"notes"`
		UpdateDefaultAmount bool     `json:"update_default_amount"`
		FXRate              *float64 `json:"fx_rate"`
		BaseAmount          *float64 `json:"base_amount"`
		BaseCurrency        string   `json:"base_currency"`
	}
	if err := readJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeJSONDecodeError(w, err)
		return
	}

	prevDate := sub.NextRenewalDate
	if prevDate == "" {
		prevDate = time.Now().UTC().Format("2006-01-02")
	}
	newDate, err := renewal.AdvanceDateString(prevDate, sub.BillingCycle, sub.CustomCycleMonths)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	if (req.ListAmount != nil && !isFiniteNonNeg(*req.ListAmount)) ||
		(req.PaidAmount != nil && !isFiniteNonNeg(*req.PaidAmount)) ||
		(req.DiscountAmount != nil && !isFiniteNonNeg(*req.DiscountAmount)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "renewal amounts must be non-negative finite numbers"})
		return
	}
	listAmt := sub.Amount
	if req.ListAmount != nil {
		listAmt = *req.ListAmount
	}
	paidAmt := sub.Amount
	switch {
	case req.PaidAmount != nil:
		paidAmt = *req.PaidAmount
	case req.DiscountAmount != nil:
		paidAmt = math.Max(0, listAmt-*req.DiscountAmount)
	}
	discAmt := math.Max(0, round2(listAmt-paidAmt))
	if req.DiscountAmount != nil {
		discAmt = *req.DiscountAmount
	}
	paidDate := strings.TrimSpace(req.PaidDate)
	if paidDate == "" {
		paidDate = time.Now().UTC().Format("2006-01-02")
	}

	sub.NextRenewalDate = newDate
	if req.UpdateDefaultAmount {
		sub.Amount = round2(paidAmt)
	}
	if err := s.Store.UpdateSubscription(ctx, sub); err != nil {
		writeInternalError(w, "update subscription failed", err)
		return
	}
	baseCur, fxRate, baseAmt, fxSource := s.resolveBillFX(ctx, uid, round2(paidAmt), sub.Currency, req.BaseCurrency, req.FXRate, req.BaseAmount, nil)

	bill := &db.Bill{
		UserID:         uid,
		SubscriptionID: sub.ID,
		Title:          sub.Name,
		Vendor:         sub.Vendor,
		Category:       sub.Category,
		PaidDate:       paidDate,
		PeriodStart:    prevDate,
		PeriodEnd:      newDate,
		ListAmount:     round2(listAmt),
		DiscountAmount: round2(discAmt),
		PaidAmount:     round2(paidAmt),
		Currency:       sub.Currency,
		BaseAmount:     baseAmt,
		BaseCurrency:   baseCur,
		FXRate:         fxRate,
		FXSource:       fxSource,
		PromoNote:      strings.TrimSpace(req.PromoNote),
		Notes:          req.Notes,
	}
	if err := s.Store.CreateBill(ctx, bill); err != nil {
		writeInternalError(w, "create renewal bill failed", err)
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{"subscription": sub, "bill": bill})
}

func (s *Server) handleExportSubscriptions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	items, err := s.Store.ListSubscriptions(ctx, uid)
	if err != nil {
		writeInternalError(w, "export subscriptions failed", err)
		return
	}
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "csv" {
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		_ = cw.Write([]string{"name", "category", "vendor", "billing_type", "currency", "amount", "billing_cycle", "custom_cycle_months", "next_renewal_date", "auto_renew", "status", "linked_entity", "prometheus_node", "traffic_quota_gb", "traffic_reset_day", "traffic_mode", "tags", "notes"})
		for _, it := range items {
			_ = cw.Write([]string{
				csvCell(it.Name), csvCell(it.Category), csvCell(it.Vendor), csvCell(it.BillingType), csvCell(it.Currency),
				strconv.FormatFloat(it.Amount, 'f', 2, 64),
				csvCell(it.BillingCycle), strconv.Itoa(it.CustomCycleMonths),
				csvCell(it.NextRenewalDate), strconv.FormatBool(it.AutoRenew), csvCell(it.Status),
				csvCell(it.LinkedEntity), csvCell(it.PrometheusNode), strconv.FormatFloat(it.TrafficQuotaGB, 'f', 2, 64),
				strconv.Itoa(it.TrafficResetDay), csvCell(it.TrafficMode),
				csvCell(strings.Join(it.Tags, ";")), csvCell(it.Notes),
			})
		}
		cw.Flush()
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="redteabill-subscriptions.csv"`)
		_, _ = w.Write(buf.Bytes())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="redteabill-subscriptions.json"`)
	_ = json.NewEncoder(w).Encode(items)
}

func (s *Server) handleImportSubscriptions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Format string            `json:"format"` // json | csv
		Data   string            `json:"data"`
		Items  []db.Subscription `json:"items"`
	}
	if err := readJSONLimit(w, r, &req, 5<<20); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	items := req.Items
	if len(items) == 0 && strings.TrimSpace(req.Data) != "" {
		if strings.EqualFold(req.Format, "csv") {
			parsed, err := parseSubscriptionsCSV(req.Data)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			items = parsed
		} else {
			if err := json.Unmarshal([]byte(req.Data), &items); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON array: " + err.Error()})
				return
			}
		}
	}
	if len(items) > maxImportSubscriptions {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("import exceeds max %d items", maxImportSubscriptions)})
		return
	}
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	imported := 0
	for i := range items {
		sub := items[i]
		sub.ID = ""
		sub.UserID = uid
		if strings.TrimSpace(sub.Name) == "" {
			continue
		}
		if err := s.Store.CreateSubscription(ctx, &sub); err == nil {
			imported++
		}
	}
	s.RollupCurrentMonth(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{"imported": imported})
}

func parseSubscriptionsCSV(raw string) ([]db.Subscription, error) {
	cr := csv.NewReader(strings.NewReader(raw))
	records, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse csv: %w", err)
	}
	if len(records) < 2 {
		return nil, fmt.Errorf("csv requires header and at least one row")
	}
	idx := map[string]int{}
	for i, h := range records[0] {
		idx[strings.ToLower(strings.TrimSpace(h))] = i
	}
	col := func(row []string, key string) string {
		if i, ok := idx[key]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	var out []db.Subscription
	for _, row := range records[1:] {
		amt, _ := strconv.ParseFloat(col(row, "amount"), 64)
		cm, _ := strconv.Atoi(col(row, "custom_cycle_months"))
		tq, _ := strconv.ParseFloat(col(row, "traffic_quota_gb"), 64)
		rd, _ := strconv.Atoi(col(row, "traffic_reset_day"))
		ar := true
		if v := col(row, "auto_renew"); v != "" {
			ar = strings.EqualFold(v, "true") || v == "1"
		}
		var tags []string
		if tv := col(row, "tags"); tv != "" {
			for _, t := range strings.Split(tv, ";") {
				if tt := strings.TrimSpace(t); tt != "" {
					tags = append(tags, tt)
				}
			}
		}
		out = append(out, db.Subscription{
			Name:              col(row, "name"),
			Category:          col(row, "category"),
			Vendor:            col(row, "vendor"),
			BillingType:       col(row, "billing_type"),
			Currency:          col(row, "currency"),
			Amount:            amt,
			BillingCycle:      col(row, "billing_cycle"),
			CustomCycleMonths: cm,
			NextRenewalDate:   col(row, "next_renewal_date"),
			AutoRenew:         ar,
			Status:            col(row, "status"),
			LinkedEntity:      col(row, "linked_entity"),
			PrometheusNode:    col(row, "prometheus_node"),
			TrafficQuotaGB:    tq,
			TrafficResetDay:   rd,
			TrafficMode:       col(row, "traffic_mode"),
			Tags:              tags,
			Notes:             col(row, "notes"),
		})
	}
	return out, nil
}

func (s *Server) handleLLMParseSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		Text   string           `json:"text"`
		Images []llm.ImageInput `json:"images"`
	}
	if err := readJSONLimit(w, r, &req, 12<<20); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.Text) == "" && len(req.Images) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text or screenshot is required"})
		return
	}
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.Enabled || cfg.APIKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	if !cfg.SmartEntryEnabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Smart entry is disabled. Enable it in Settings -> AI Assistant."})
		return
	}
	if len(req.Images) > 0 && !cfg.SupportsVision {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Screenshot vision is disabled. Enable it in Settings -> AI Assistant."})
		return
	}
	existing := s.buildExistingSubscriptionsForLLM(ctx, uid)
	if wantsSSE(r) {
		sseLang := "zh"
		if cfg.InsightsLang == "en" {
			sseLang = "en"
		}
		sse := startSSE(w)
		sse.Stage("thinking", sseStageLabel("thinking", sseLang))
		sCtx := attachLLMStream(ctx, sse, "", sseLang)
		parsed, err := llm.ParseSmartEntry(sCtx, nil, cfg, req.Text, req.Images, existing, time.Now().UTC())
		if err != nil {
			sse.Error(err.Error())
			return
		}
		sse.Result(parsed)
		return
	}
	parsed, err := llm.ParseSmartEntry(ctx, nil, cfg, req.Text, req.Images, existing, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, parsed)
}

func (s *Server) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	subs, _ := s.Store.ListSubscriptions(ctx, uid)
	allBills, _ := s.Store.ListBills(ctx, uid, "")
	doms, _ := s.Store.ListDomainRecords(ctx, uid)
	hist, _ := s.Store.ListMonthlySpendHistory(ctx, uid, 24)
	rules, _ := s.Store.ListAlertRules(ctx, uid)
	rates, _ := s.Store.ListExchangeRates(ctx)
	sources, _ := s.Store.ListDataSources(ctx, uid)
	maskedSources := make([]db.DataSource, 0, len(sources))
	for _, ds := range sources {
		maskedSources = append(maskedSources, s.maskSource(ds))
	}

	promCfg := s.GetPrometheusConfig(ctx, uid)
	promCfg.Password = ""
	promCfg.BearerToken = ""
	llmCfg := s.GetLLMConfig(ctx, uid)
	llmCfg.APIKey = ""

	dispCur := s.GetDisplayCurrency(ctx, uid)
	acctCur := s.GetAccountingCurrency(ctx, uid)
	budNative, budCur := s.GetMonthlyBudgetNative(ctx, uid)

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="redteabill-backup-%s.json"`, time.Now().UTC().Format("20060102")))
	_ = json.NewEncoder(w).Encode(map[string]any{
		"exported_at":             db.NowRFC3339(),
		"base_currency":           dispCur,
		"display_currency":        dispCur,
		"accounting_currency":     acctCur,
		"monthly_budget":          round2(budNative),
		"monthly_budget_currency": budCur,
		"redtea_unit_price_cny":   round2(s.FX.RedTeaPriceCNY()),
		"power_source_config":   s.GetPowerSourceConfig(ctx, uid),
		"traffic_source_config": s.GetTrafficSourceConfig(ctx, uid),
		"prometheus_config":     promCfg,
		"electricity_tariff":    s.GetElectricityTariff(ctx, uid),
		"llm_config":            llmCfg,
		"subscriptions":         subs,
		"bills":                 allBills,
		"domains":               doms,
		"spend_history":         hist,
		"alert_rules":           rules,
		"exchange_rates":        rates,
		"data_sources":          maskedSources,
	})
}
