package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

var validDraftSources = map[string]bool{
	"manual":      true,
	"smart_entry": true,
	"import":      true,
	"ai_console":  true,
	"telegram":    true,
	"mcp":         true,
	"email":       true,
}

var validDraftActions = map[string]bool{
	"create_subscription":          true,
	"create_subscription_and_bill": true,
	"add_bill":                     true,
	"update_subscription":          true,
}

func (s *Server) executeParsedEntry(ctx context.Context, uid string, p llm.ParsedSubscription) (map[string]any, error) {
	llm.NormalizeParsedItem(&p)
	action := strings.ToLower(strings.TrimSpace(p.Action))
	if !validDraftActions[action] {
		action = "create_subscription"
	}
	now := time.Now().UTC()
	today := now.Format("2006-01-02")

	createSub := func() (*db.Subscription, error) {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return nil, fmt.Errorf("subscription name is required")
		}
		cycle := strings.TrimSpace(p.BillingCycle)
		if cycle == "" {
			cycle = "monthly"
		}
		customMonths := p.CustomCycleMonths
		if customMonths <= 0 {
			customMonths = 1
		}
		nextDate := strings.TrimSpace(p.NextRenewalDate)
		if nextDate == "" {
			nextDate = today
		}
		status := strings.TrimSpace(p.Status)
		if status == "" {
			status = "active"
		}
		cur := strings.ToUpper(strings.TrimSpace(p.Currency))
		if cur == "" {
			cur = s.GetAccountingCurrency(ctx, uid)
		}
		if cur == "RTB" {
			return nil, fmt.Errorf("subscription currency must be a fiat currency (RTB is display-only)")
		}
		if !isValidCurrencyCode(cur) {
			return nil, fmt.Errorf("invalid subscription currency: %s", cur)
		}
		if !isFiniteNonNeg(p.Amount) {
			return nil, fmt.Errorf("subscription amount must be a non-negative finite number")
		}
		sub := &db.Subscription{
			UserID:            uid,
			Name:              name,
			Category:          p.Category,
			Vendor:            collector.NormalizeVendor(p.Vendor),
			BillingType:       p.BillingType,
			Currency:          cur,
			Amount:            p.Amount,
			BillingCycle:      cycle,
			CustomCycleMonths: customMonths,
			NextRenewalDate:   nextDate,
			AutoRenew:         p.AutoRenew,
			Status:            status,
			LinkedEntity:      p.LinkedEntity,
			PrometheusNode:    p.PrometheusNode,
			TrafficQuotaGB:    p.TrafficQuotaGB,
			TrafficResetDay:   p.TrafficResetDay,
			TrafficMode:       p.TrafficMode,
			Tags:              p.Tags,
			Notes:             p.Notes,
		}
		if err := s.Store.CreateSubscription(ctx, sub); err != nil {
			return nil, err
		}
		return sub, nil
	}

	createBill := func(subID string, matched *db.Subscription) (*db.Bill, error) {
		if !isFiniteNonNeg(p.Amount) || !isFiniteNonNeg(p.PaidAmount) || !isFiniteNonNeg(p.ListAmount) || !isFiniteNonNeg(p.DiscountAmount) || !isFiniteNonNeg(p.UsageKWh) || !isFiniteNonNeg(p.YTDCumulativeKWh) {
			return nil, fmt.Errorf("bill amounts and kWh values must be non-negative finite numbers")
		}
		paid := p.PaidAmount
		if paid <= 0 && p.Amount > 0 && p.ListAmount <= 0 && p.DiscountAmount <= 0 {
			paid = p.Amount
		}
		listAmt := p.ListAmount
		if listAmt <= 0 {
			listAmt = paid + p.DiscountAmount
		}
		disc := p.DiscountAmount
		if disc <= 0 && listAmt > paid {
			disc = round2(listAmt - paid)
		}
		cur := strings.ToUpper(strings.TrimSpace(p.Currency))
		if cur == "" {
			if matched != nil && matched.Currency != "" {
				cur = matched.Currency
			} else {
				cur = s.GetAccountingCurrency(ctx, uid)
			}
		}
		if cur == "RTB" {
			return nil, fmt.Errorf("bill currency must be a fiat currency (RTB is display-only)")
		}
		if !isValidCurrencyCode(cur) {
			return nil, fmt.Errorf("invalid bill currency: %s", cur)
		}
		paidDate := strings.TrimSpace(p.PaidDate)
		if paidDate == "" {
			paidDate = today
		}
		title := strings.TrimSpace(p.Name)
		if title == "" && matched != nil {
			title = matched.Name
		}
		cat := strings.TrimSpace(p.Category)
		if cat == "" && matched != nil {
			cat = matched.Category
		}
		if cat == "" {
			cat = "other"
		}
		vendor := collector.NormalizeVendor(p.Vendor)
		if vendor == "" && matched != nil {
			vendor = matched.Vendor
		}
		baseCur, fxRate, baseAmt, fxSrc := s.resolveBillFX(ctx, uid, paid, cur, "", nil, nil, nil)
		bill := &db.Bill{
			UserID:         uid,
			SubscriptionID: subID,
			Title:          title,
			Vendor:         vendor,
			Category:       cat,
			PaidDate:       paidDate,
			PeriodStart:    strings.TrimSpace(p.PeriodStart),
			PeriodEnd:      strings.TrimSpace(p.PeriodEnd),
			ListAmount:     round2(listAmt),
			DiscountAmount: round2(disc),
			PaidAmount:     round2(paid),
			Currency:       cur,
			BaseAmount:     baseAmt,
			BaseCurrency:   baseCur,
			FXRate:         fxRate,
			FXSource:       fxSrc,
			PromoNote:      strings.TrimSpace(p.PromoNote),
			Notes:          strings.TrimSpace(p.Notes),
			UsageKWh:       p.UsageKWh,
		}
		if err := s.Store.CreateBill(ctx, bill); err != nil {
			return nil, err
		}
		if strings.EqualFold(cat, "electricity") && p.YTDCumulativeKWh > 0 {
			tariff := s.GetElectricityTariff(ctx, uid)
			tariff.YTDBaseKWh = p.YTDCumulativeKWh
			if p.YTDYear >= 2000 && p.YTDYear <= 2100 {
				tariff.YTDBaseYear = p.YTDYear
			} else {
				tariff.YTDBaseYear = now.Year()
			}
			if p.YTDMonth > 0 && p.YTDMonth <= 12 {
				tariff.YTDBaseMonth = p.YTDMonth
			} else {
				tariff.YTDBaseMonth = int(now.Month())
			}
			if b, err := json.Marshal(tariff); err == nil {
				_ = s.Store.SetUserSetting(ctx, uid, "electricity_tariff", string(b), false)
			}
		}
		return bill, nil
	}

	switch action {
	case "create_subscription":
		sub, err := createSub()
		if err != nil {
			return nil, err
		}
		return map[string]any{"action": action, "subscription": sub}, nil

	case "create_subscription_and_bill":
		sub, err := createSub()
		if err != nil {
			return nil, err
		}
		bill, err := createBill(sub.ID, sub)
		if err != nil {
			return nil, err
		}
		return map[string]any{"action": action, "subscription": sub, "bill": bill}, nil

	case "update_subscription":
		subID := strings.TrimSpace(p.MatchedSubscriptionID)
		if subID == "" {
			return nil, fmt.Errorf("matched_subscription_id is required for update_subscription")
		}
		sub, err := s.Store.GetSubscription(ctx, uid, subID)
		if err != nil || sub == nil {
			return nil, fmt.Errorf("matched subscription not found")
		}
		if strings.TrimSpace(p.Name) != "" {
			sub.Name = strings.TrimSpace(p.Name)
		}
		if strings.TrimSpace(p.Vendor) != "" {
			sub.Vendor = collector.NormalizeVendor(p.Vendor)
		}
		if strings.TrimSpace(p.Category) != "" {
			sub.Category = strings.TrimSpace(p.Category)
		}
		if !isFiniteNonNeg(p.Amount) {
			return nil, fmt.Errorf("subscription amount must be a non-negative finite number")
		}
		if p.Amount > 0 {
			sub.Amount = p.Amount
		}
		if cur := strings.ToUpper(strings.TrimSpace(p.Currency)); cur != "" {
			if cur == "RTB" {
				return nil, fmt.Errorf("subscription currency must be a fiat currency (RTB is display-only)")
			}
			if !isValidCurrencyCode(cur) {
				return nil, fmt.Errorf("invalid subscription currency: %s", cur)
			}
			sub.Currency = cur
		}
		if strings.TrimSpace(p.BillingCycle) != "" {
			sub.BillingCycle = strings.TrimSpace(p.BillingCycle)
		}
		if p.CustomCycleMonths > 0 {
			sub.CustomCycleMonths = p.CustomCycleMonths
		}
		if strings.TrimSpace(p.NextRenewalDate) != "" {
			sub.NextRenewalDate = strings.TrimSpace(p.NextRenewalDate)
		}
		if p.Status == "active" || p.Status == "paused" || p.Status == "retired" {
			sub.Status = p.Status
		}
		if p.TrafficQuotaGB > 0 {
			sub.TrafficQuotaGB = p.TrafficQuotaGB
		}
		if p.TrafficResetDay >= 1 && p.TrafficResetDay <= 31 {
			sub.TrafficResetDay = p.TrafficResetDay
		}
		if p.TrafficMode != "" {
			sub.TrafficMode = p.TrafficMode
		}
		if strings.TrimSpace(p.PrometheusNode) != "" {
			sub.PrometheusNode = strings.TrimSpace(p.PrometheusNode)
		}
		if len(p.Tags) > 0 {
			sub.Tags = p.Tags
		}
		if strings.TrimSpace(p.Notes) != "" {
			sub.Notes = strings.TrimSpace(p.Notes)
		}
		if err := s.Store.UpdateSubscription(ctx, sub); err != nil {
			return nil, err
		}
		return map[string]any{"action": action, "subscription": sub}, nil

	default: // add_bill
		var matched *db.Subscription
		subID := strings.TrimSpace(p.MatchedSubscriptionID)
		if subID != "" {
			sub, err := s.Store.GetSubscription(ctx, uid, subID)
			if err != nil || sub == nil {
				return nil, fmt.Errorf("matched subscription not found")
			}
			matched = sub
		}
		bill, err := createBill(subID, matched)
		if err != nil {
			return nil, err
		}
		if matched != nil && p.AdvanceRenewal && strings.TrimSpace(matched.NextRenewalDate) != "" {
			if nextDate, err := renewal.AdvanceDateString(matched.NextRenewalDate, matched.BillingCycle, matched.CustomCycleMonths); err == nil {
				matched.NextRenewalDate = nextDate
				if p.UpdateDefaultAmount && bill.PaidAmount > 0 {
					matched.Amount = bill.PaidAmount
					matched.Currency = bill.Currency
				}
				_ = s.Store.UpdateSubscription(ctx, matched)
			}
		}
		return map[string]any{"action": "add_bill", "bill": bill, "subscription": matched}, nil
	}
}

func (s *Server) stageDraftFromParsed(ctx context.Context, uid, source string, p llm.ParsedSubscription, note string) (*db.EntryDraft, error) {
	llm.NormalizeParsedItem(&p)
	src := strings.ToLower(strings.TrimSpace(source))
	if !validDraftSources[src] {
		src = "manual"
	}
	act := strings.ToLower(strings.TrimSpace(p.Action))
	if !validDraftActions[act] {
		act = "create_subscription"
	}
	p.Action = act
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(p.Name)
	if title == "" {
		title = act
	}
	dr := &db.EntryDraft{
		UserID:      uid,
		Source:      src,
		Status:      "pending",
		Title:       title,
		Action:      act,
		PayloadJSON: string(raw),
		Note:        strings.TrimSpace(note),
	}
	if err := s.Store.CreateEntryDraft(ctx, dr); err != nil {
		return nil, err
	}
	return dr, nil
}

func (s *Server) handleListDrafts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		status = "pending"
	}
	if status == "all" {
		status = ""
	}
	items, err := s.Store.ListEntryDrafts(ctx, uid, status)
	if err != nil {
		writeInternalError(w, "list drafts failed", err)
		return
	}
	pendingCount, _ := s.Store.CountPendingEntryDrafts(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"items":         items,
		"pending_count": pendingCount,
	})
}

type draftCreateInput struct {
	Source  string                 `json:"source"`
	Title   string                 `json:"title"`
	Action  string                 `json:"action"`
	Payload map[string]any         `json:"payload"`
	Entry   *llm.ParsedSubscription `json:"entry"`
	Note    string                 `json:"note"`
}

func (s *Server) createOneDraft(ctx context.Context, uid string, in draftCreateInput) (*db.EntryDraft, error) {
	src := strings.ToLower(strings.TrimSpace(in.Source))
	if !validDraftSources[src] {
		src = "manual"
	}
	if in.Entry != nil {
		return s.stageDraftFromParsed(ctx, uid, src, *in.Entry, in.Note)
	}
	act := strings.ToLower(strings.TrimSpace(in.Action))
	if !validDraftActions[act] {
		act = "create_subscription"
	}
	raw := "{}"
	if in.Payload != nil {
		if _, ok := in.Payload["action"]; !ok {
			in.Payload["action"] = act
		}
		b, err := json.Marshal(in.Payload)
		if err != nil {
			return nil, err
		}
		raw = string(b)
	}
	title := strings.TrimSpace(in.Title)
	if title == "" && in.Payload != nil {
		if nm, ok := in.Payload["name"].(string); ok && strings.TrimSpace(nm) != "" {
			title = strings.TrimSpace(nm)
		} else if ti, ok := in.Payload["title"].(string); ok && strings.TrimSpace(ti) != "" {
			title = strings.TrimSpace(ti)
		}
	}
	if title == "" {
		title = act
	}
	dr := &db.EntryDraft{
		UserID:      uid,
		Source:      src,
		Status:      "pending",
		Title:       title,
		Action:      act,
		PayloadJSON: raw,
		Note:        strings.TrimSpace(in.Note),
	}
	if err := s.Store.CreateEntryDraft(ctx, dr); err != nil {
		return nil, err
	}
	return dr, nil
}

func (s *Server) handleCreateDrafts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		draftCreateInput
		Items []draftCreateInput `json:"items"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	inputs := req.Items
	if len(inputs) == 0 {
		inputs = []draftCreateInput{req.draftCreateInput}
	}
	if len(inputs) > 50 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at most 50 drafts per request"})
		return
	}
	created := make([]db.EntryDraft, 0, len(inputs))
	for _, in := range inputs {
		dr, err := s.createOneDraft(ctx, uid, in)
		if err != nil {
			writeInternalError(w, "create draft failed", err)
			return
		}
		created = append(created, *dr)
	}
	pendingCount, _ := s.Store.CountPendingEntryDrafts(ctx, uid)
	writeJSON(w, http.StatusCreated, map[string]any{
		"items":         created,
		"pending_count": pendingCount,
	})
}

func (s *Server) handleUpdateDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	dr, err := s.Store.GetEntryDraft(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get draft failed", err)
		return
	}
	if dr == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "draft not found"})
		return
	}
	var req struct {
		Title       *string         `json:"title"`
		Action      *string         `json:"action"`
		Status      *string         `json:"status"`
		Note        *string         `json:"note"`
		PayloadJSON *string         `json:"payload_json"`
		Payload     json.RawMessage `json:"payload"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.Title != nil {
		dr.Title = strings.TrimSpace(*req.Title)
	}
	if req.Action != nil {
		act := strings.ToLower(strings.TrimSpace(*req.Action))
		if !validDraftActions[act] {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid draft action"})
			return
		}
		dr.Action = act
	}
	if req.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*req.Status))
		if st != "pending" && st != "applied" && st != "discarded" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid draft status"})
			return
		}
		if dr.Status == "applied" && st == "pending" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "cannot revert an applied draft to pending"})
			return
		}
		dr.Status = st
	}
	if req.Note != nil {
		dr.Note = strings.TrimSpace(*req.Note)
	}
	if len(req.Payload) > 0 && string(req.Payload) != "null" {
		if !json.Valid(req.Payload) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload JSON"})
			return
		}
		dr.PayloadJSON = string(req.Payload)
	} else if req.PayloadJSON != nil {
		if !json.Valid([]byte(*req.PayloadJSON)) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload_json"})
			return
		}
		dr.PayloadJSON = *req.PayloadJSON
	}
	if err := s.Store.UpdateEntryDraft(ctx, dr); err != nil {
		writeInternalError(w, "update draft failed", err)
		return
	}
	writeJSON(w, http.StatusOK, dr)
}

func (s *Server) handleDeleteDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	ok, err := s.Store.DeleteEntryDraft(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "delete draft failed", err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "draft not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteDraftBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if len(req.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ids is required"})
		return
	}
	if len(req.IDs) > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at most 100 drafts per batch"})
		return
	}
	deleted := 0
	failed := 0
	for _, id := range req.IDs {
		ok, err := s.Store.DeleteEntryDraft(ctx, uid, id)
		if err != nil || !ok {
			failed++
			continue
		}
		deleted++
	}
	pendingCount, _ := s.Store.CountPendingEntryDrafts(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":       deleted,
		"failed":        failed,
		"pending_count": pendingCount,
	})
}

func (s *Server) applyOneDraft(ctx context.Context, uid string, dr *db.EntryDraft) (map[string]any, error) {
	var p llm.ParsedSubscription
	if err := json.Unmarshal([]byte(dr.PayloadJSON), &p); err != nil {
		return nil, fmt.Errorf("invalid draft payload: %w", err)
	}
	if strings.TrimSpace(p.Action) == "" {
		p.Action = dr.Action
	}
	if strings.TrimSpace(p.Name) == "" {
		p.Name = dr.Title
	}
	res, err := s.executeParsedEntry(ctx, uid, p)
	if err != nil {
		return nil, err
	}
	dr.Status = "applied"
	if err := s.Store.UpdateEntryDraft(ctx, dr); err != nil {
		return nil, fmt.Errorf("mark draft applied: %w", err)
	}
	return res, nil
}

func (s *Server) handleApplyDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	dr, err := s.Store.GetEntryDraft(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get draft failed", err)
		return
	}
	if dr == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "draft not found"})
		return
	}
	if dr.Status != "pending" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "draft is already " + dr.Status})
		return
	}
	res, err := s.applyOneDraft(ctx, uid, dr)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	pendingCount, _ := s.Store.CountPendingEntryDrafts(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"result":        res,
		"draft":         dr,
		"pending_count": pendingCount,
	})
}

func (s *Server) handleApplyDraftBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if len(req.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ids is required"})
		return
	}
	if len(req.IDs) > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at most 100 drafts per batch"})
		return
	}
	applied := 0
	var errs []map[string]string
	for _, id := range req.IDs {
		dr, err := s.Store.GetEntryDraft(ctx, uid, id)
		if err != nil || dr == nil {
			errs = append(errs, map[string]string{"id": id, "error": "draft not found"})
			continue
		}
		if dr.Status != "pending" {
			errs = append(errs, map[string]string{"id": id, "error": "draft already " + dr.Status})
			continue
		}
		if _, err := s.applyOneDraft(ctx, uid, dr); err != nil {
			errs = append(errs, map[string]string{"id": id, "error": err.Error()})
			continue
		}
		applied++
	}
	if applied > 0 {
		s.RollupCurrentMonth(ctx, uid)
	}
	pendingCount, _ := s.Store.CountPendingEntryDrafts(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"applied":       applied,
		"failed":        len(errs),
		"errors":        errs,
		"pending_count": pendingCount,
	})
}

func (s *Server) handleLLMImportParse(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	var req struct {
		Content      string `json:"content"`
		Filename     string `json:"filename"`
		SaveToDrafts bool   `json:"save_to_drafts"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "content is required"})
		return
	}
	if len(req.Content) > 64*1024 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "content must be 64 KB or fewer"})
		return
	}
	existing := s.buildExistingSubscriptionsForLLM(ctx, uid)
	safeContent := redactInlineSecrets(req.Content, cfg.APIKey)
	if wantsSSE(r) {
		sseLang := "zh"
		if cfg.InsightsLang == "en" {
			sseLang = "en"
		}
		sse := startSSE(w)
		sse.Stage("thinking", sseStageLabel("thinking", sseLang))
		sCtx := attachLLMStream(ctx, sse, "", sseLang)
		parsed, err := llm.ParseBulkStatement(sCtx, nil, cfg, safeContent, req.Filename, existing, time.Now().UTC())
		if err != nil {
			sse.Error(err.Error())
			return
		}
		if !req.SaveToDrafts {
			sse.Result(parsed)
			return
		}
		drafts := make([]db.EntryDraft, 0, len(parsed.Items))
		note := strings.TrimSpace(req.Filename)
		for _, it := range parsed.Items {
			dr, err := s.stageDraftFromParsed(ctx, uid, "import", it, note)
			if err != nil {
				sse.Error("save import draft failed")
				return
			}
			drafts = append(drafts, *dr)
		}
		pendingCount, _ := s.Store.CountPendingEntryDrafts(ctx, uid)
		sse.Result(map[string]any{
			"summary":       parsed.Summary,
			"items":         parsed.Items,
			"drafts":        drafts,
			"pending_count": pendingCount,
		})
		return
	}
	parsed, err := llm.ParseBulkStatement(ctx, nil, cfg, safeContent, req.Filename, existing, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if !req.SaveToDrafts {
		writeJSON(w, http.StatusOK, parsed)
		return
	}
	drafts := make([]db.EntryDraft, 0, len(parsed.Items))
	note := strings.TrimSpace(req.Filename)
	for _, it := range parsed.Items {
		dr, err := s.stageDraftFromParsed(ctx, uid, "import", it, note)
		if err != nil {
			writeInternalError(w, "save import draft failed", err)
			return
		}
		drafts = append(drafts, *dr)
	}
	pendingCount, _ := s.Store.CountPendingEntryDrafts(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"summary":       parsed.Summary,
		"items":         parsed.Items,
		"drafts":        drafts,
		"pending_count": pendingCount,
	})
}

func (s *Server) buildExistingSubscriptionsForLLM(ctx context.Context, uid string) []llm.ExistingSubscription {
	var existing []llm.ExistingSubscription
	if subs, err := s.Store.ListSubscriptions(ctx, uid); err == nil {
		for _, sub := range subs {
			if strings.EqualFold(sub.Status, "retired") {
				continue
			}
			existing = append(existing, llm.ExistingSubscription{
				ID:                sub.ID,
				Name:              sub.Name,
				Vendor:            sub.Vendor,
				Category:          sub.Category,
				Currency:          sub.Currency,
				Amount:            sub.Amount,
				BillingCycle:      sub.BillingCycle,
				CustomCycleMonths: sub.CustomCycleMonths,
				NextRenewalDate:   sub.NextRenewalDate,
				AutoRenew:         sub.AutoRenew,
				Status:            sub.Status,
				LinkedEntity:      sub.LinkedEntity,
				Tags:              cloneTags(sub.Tags),
				TrafficQuotaGB:    sub.TrafficQuotaGB,
				TrafficResetDay:   sub.TrafficResetDay,
				TrafficMode:       sub.TrafficMode,
			})
		}
	}
	return existing
}
