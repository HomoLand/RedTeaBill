package api

import (
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

func (s *Server) handleListBills(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	subFilter := strings.TrimSpace(r.URL.Query().Get("subscription_id"))
	monthFilter := strings.TrimSpace(r.URL.Query().Get("month"))
	catFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("category")))
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	raw, err := s.Store.ListBills(ctx, uid, subFilter)
	if err != nil {
		writeInternalError(w, "list bills failed", err)
		return
	}
	baseCur := s.GetDisplayCurrency(ctx, uid)
	acctCur := s.GetAccountingCurrency(ctx, uid)
	curMonth := time.Now().UTC().Format("2006-01")

	out := make([]db.Bill, 0, len(raw))
	var totalPaid, totalDiscount, monthPaid, monthDiscount float64
	for _, b := range raw {
		if monthFilter != "" && !strings.HasPrefix(b.PaidDate, monthFilter) {
			continue
		}
		if catFilter != "" && catFilter != "all" && !strings.EqualFold(b.Category, catFilter) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(b.Title + " " + b.Vendor + " " + b.Category + " " + b.PromoNote + " " + b.Notes + " " + b.PaidDate)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		paidBase, discBase := s.billBaseAmounts(ctx, b, baseCur)
		totalPaid += paidBase
		totalDiscount += discBase
		if strings.HasPrefix(b.PaidDate, curMonth) {
			monthPaid += paidBase
			monthDiscount += discBase
		}
		if strings.EqualFold(b.BaseCurrency, baseCur) {
			b.BaseAmount = paidBase
		}
		out = append(out, b)
	}

	monthPendingEstimate := 0.0
	if subs, err := s.Store.ListSubscriptions(ctx, uid); err == nil {
		for _, sub := range subs {
			if subFilter != "" && sub.ID != subFilter {
				continue
			}
			if sub.Status != "active" || sub.Amount <= 0 || !strings.HasPrefix(sub.NextRenewalDate, curMonth) {
				continue
			}
			if renewal.IsSubPaidForDueDate(sub.ID, sub.NextRenewalDate, raw) {
				continue
			}
			monthPendingEstimate += s.FX.Convert(sub.Amount, sub.Currency, baseCur)
		}
	}
	if subFilter == "" && !hasCurrentMonthElectricityBill(raw, curMonth) {
		if elecEst := s.ResolveElectricityEstimateIn(ctx, uid, baseCur); elecEst.Cost > 0 {
			monthPendingEstimate += elecEst.Cost
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":               out,
		"base_currency":       baseCur,
		"display_currency":    baseCur,
		"accounting_currency": acctCur,
		"redtea_unit_price":   round4(s.FX.Convert(1, "RTB", baseCur)),
		"summary": map[string]any{
			"count":                  len(out),
			"total_paid":             round2(totalPaid),
			"total_discount":         round2(totalDiscount),
			"month_paid":             round2(monthPaid),
			"month_discount":         round2(monthDiscount),
			"month_pending_estimate": round2(monthPendingEstimate),
			"month_projected_total":  round2(monthPaid + monthPendingEstimate),
		},
	})
}

func (s *Server) handleCreateBill(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		db.Bill
		FXRate     *float64 `json:"fx_rate"`
		BaseAmount *float64 `json:"base_amount"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	b := req.Bill
	b.ID = ""
	b.UserID = uid
	b.SubscriptionID = strings.TrimSpace(b.SubscriptionID)
	var linkedSub *db.Subscription
	if b.SubscriptionID != "" {
		sub, err := s.Store.GetSubscription(ctx, uid, b.SubscriptionID)
		if err != nil {
			writeInternalError(w, "lookup subscription failed", err)
			return
		}
		if sub == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "referenced subscription not found"})
			return
		}
		linkedSub = sub
		if strings.TrimSpace(b.Title) == "" {
			b.Title = sub.Name
		}
		if strings.TrimSpace(b.Vendor) == "" {
			b.Vendor = sub.Vendor
		}
		if strings.TrimSpace(b.Category) == "" {
			b.Category = sub.Category
		}
		if strings.TrimSpace(b.Currency) == "" {
			b.Currency = sub.Currency
		}
	}
	if strings.TrimSpace(b.Title) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title is required"})
		return
	}
	acctCur := s.GetAccountingCurrency(ctx, uid)
	b.Vendor = collector.NormalizeVendor(b.Vendor)
	b.Currency = strings.ToUpper(strings.TrimSpace(b.Currency))
	if b.Currency == "" {
		b.Currency = acctCur
	}
	if b.Currency == "RTB" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bill currency must be a fiat currency (RTB is display-only)"})
		return
	}
	if !isFiniteNonNeg(b.PaidAmount) || !isFiniteNonNeg(b.ListAmount) || !isFiniteNonNeg(b.DiscountAmount) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bill amounts must be non-negative finite numbers"})
		return
	}
	if strings.TrimSpace(b.Category) == "" {
		b.Category = "other"
	}
	if strings.TrimSpace(b.PaidDate) == "" {
		b.PaidDate = time.Now().UTC().Format("2006-01-02")
	}
	if linkedSub != nil && linkedSub.Amount > 0 && strings.TrimSpace(b.PeriodStart) == "" && strings.TrimSpace(b.PeriodEnd) == "" {
		if adv, err := renewal.AdvanceDateString(b.PaidDate, linkedSub.BillingCycle, linkedSub.CustomCycleMonths); err == nil {
			b.PeriodStart = b.PaidDate
			b.PeriodEnd = adv
		}
	}
	if !validateBillPeriodRange(b.PeriodStart, b.PeriodEnd) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "period_end must be on or after period_start"})
		return
	}
	normalizeBillAmounts(&b)
	if math.IsNaN(b.UsageKWh) || math.IsInf(b.UsageKWh, 0) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "usage_kwh must be a finite number"})
		return
	}
	if b.UsageKWh < 0 {
		b.UsageKWh = 0
	}
	resolvedBaseCur, fxRate, baseAmt, fxSource := s.resolveBillFX(ctx, uid, b.PaidAmount, b.Currency, b.BaseCurrency, req.FXRate, req.BaseAmount, nil)
	b.BaseCurrency = resolvedBaseCur
	b.FXRate = fxRate
	b.BaseAmount = baseAmt
	b.FXSource = fxSource
	if err := s.Store.CreateBill(ctx, &b); err != nil {
		writeInternalError(w, "create bill failed", err)
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) handleUpdateBill(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	existing, err := s.Store.GetBill(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get bill failed", err)
		return
	}
	if existing == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "bill not found"})
		return
	}
	var req struct {
		db.Bill
		FXRate     *float64 `json:"fx_rate"`
		BaseAmount *float64 `json:"base_amount"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	b := req.Bill
	b.ID = id
	b.UserID = uid
	b.SubscriptionID = strings.TrimSpace(b.SubscriptionID)
	if b.SubscriptionID != "" {
		sub, err := s.Store.GetSubscription(ctx, uid, b.SubscriptionID)
		if err != nil {
			writeInternalError(w, "lookup subscription failed", err)
			return
		}
		if sub == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "referenced subscription not found"})
			return
		}
	}
	b.Vendor = collector.NormalizeVendor(b.Vendor)
	b.Currency = strings.ToUpper(strings.TrimSpace(b.Currency))
	if b.Currency == "" {
		b.Currency = existing.Currency
	}
	if b.Currency == "RTB" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bill currency must be a fiat currency (RTB is display-only)"})
		return
	}
	if !isFiniteNonNeg(b.PaidAmount) || !isFiniteNonNeg(b.ListAmount) || !isFiniteNonNeg(b.DiscountAmount) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bill amounts must be non-negative finite numbers"})
		return
	}
	if strings.TrimSpace(b.Category) == "" {
		b.Category = existing.Category
	}
	if strings.TrimSpace(b.PaidDate) == "" {
		b.PaidDate = existing.PaidDate
	}
	if strings.TrimSpace(b.Title) == "" {
		b.Title = existing.Title
	}
	if !validateBillPeriodRange(b.PeriodStart, b.PeriodEnd) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "period_end must be on or after period_start"})
		return
	}
	normalizeBillAmounts(&b)
	if math.IsNaN(b.UsageKWh) || math.IsInf(b.UsageKWh, 0) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "usage_kwh must be a finite number"})
		return
	}
	if b.UsageKWh < 0 {
		b.UsageKWh = 0
	}
	resolvedBaseCur, fxRate, baseAmt, fxSource := s.resolveBillFX(ctx, uid, b.PaidAmount, b.Currency, b.BaseCurrency, req.FXRate, req.BaseAmount, existing)
	b.BaseCurrency = resolvedBaseCur
	b.FXRate = fxRate
	b.BaseAmount = baseAmt
	b.FXSource = fxSource
	if err := s.Store.UpdateBill(ctx, &b); err != nil {
		writeInternalError(w, "update bill failed", err)
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	writeJSON(w, http.StatusOK, b)
}

func normalizeBillAmounts(b *db.Bill) {
	if b.ListAmount <= 0 && b.PaidAmount > 0 {
		b.ListAmount = round2(b.PaidAmount + math.Max(0, b.DiscountAmount))
	}
	if b.PaidAmount == 0 && b.ListAmount > 0 && b.DiscountAmount > 0 {
		b.PaidAmount = math.Max(0, round2(b.ListAmount-b.DiscountAmount))
	}
	if b.DiscountAmount == 0 && b.ListAmount > b.PaidAmount {
		b.DiscountAmount = round2(b.ListAmount - b.PaidAmount)
	}
}

func (s *Server) handleDeleteBill(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	existing, err := s.Store.GetBill(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get bill failed", err)
		return
	}
	if existing == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "bill not found"})
		return
	}
	if _, err := s.Store.DeleteBill(ctx, uid, id); err != nil {
		writeInternalError(w, "delete bill failed", err)
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}
