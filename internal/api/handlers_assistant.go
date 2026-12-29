package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

const (
	assistantSessionTTL     = 30 * time.Minute
	assistantMaxMessages    = 20
	assistantMaxSessions    = 256
	pendingActionTTL        = 15 * time.Minute
	pendingActionMaxStored  = 512
	tgSuggestionTTL         = 30 * time.Minute
	tgSuggestionMaxStored   = 512
)

type assistantSession struct {
	userID    string
	messages  []llm.ChatMessage
	updatedAt time.Time
}

type pendingActionBatch struct {
	ID        string
	UserID    string
	Source    string // ai_console | telegram
	Actions   []llm.ProposedAction
	CreatedAt time.Time
}

type tgPendingSuggestion struct {
	UserID    string
	ChatID    string
	Prompt    string
	CreatedAt time.Time
}

type assistantEntity struct {
	Kind   string `json:"kind"` // subscription | vendor | domain
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

type assistantTurnResponse struct {
	SessionID string `json:"session_id"`
	ActionID  string `json:"action_id,omitempty"`
	*llm.AssistantTurnResult
}

func newRandomHexID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) pruneAssistantStateLocked(now time.Time) {
	if s.assistantSessions == nil {
		s.assistantSessions = map[string]*assistantSession{}
	}
	if s.pendingActions == nil {
		s.pendingActions = map[string]*pendingActionBatch{}
	}
	if s.tgSuggestions == nil {
		s.tgSuggestions = map[string]*tgPendingSuggestion{}
	}
	for k, sess := range s.assistantSessions {
		if now.Sub(sess.updatedAt) > assistantSessionTTL {
			delete(s.assistantSessions, k)
		}
	}
	if len(s.assistantSessions) > assistantMaxSessions {
		// Evict oldest sessions when full.
		type kv struct {
			k string
			t time.Time
		}
		list := make([]kv, 0, len(s.assistantSessions))
		for k, v := range s.assistantSessions {
			list = append(list, kv{k: k, t: v.updatedAt})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].t.Before(list[j].t) })
		for i := 0; i < len(list)-assistantMaxSessions; i++ {
			delete(s.assistantSessions, list[i].k)
		}
	}
	for k, b := range s.pendingActions {
		if now.Sub(b.CreatedAt) > pendingActionTTL {
			delete(s.pendingActions, k)
		}
	}
	if len(s.pendingActions) > pendingActionMaxStored {
		type kv struct {
			k string
			t time.Time
		}
		list := make([]kv, 0, len(s.pendingActions))
		for k, v := range s.pendingActions {
			list = append(list, kv{k: k, t: v.CreatedAt})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].t.Before(list[j].t) })
		for i := 0; i < len(list)-pendingActionMaxStored; i++ {
			delete(s.pendingActions, list[i].k)
		}
	}
	for k, sg := range s.tgSuggestions {
		if now.Sub(sg.CreatedAt) > tgSuggestionTTL {
			delete(s.tgSuggestions, k)
		}
	}
	if len(s.tgSuggestions) > tgSuggestionMaxStored {
		type kv struct {
			k string
			t time.Time
		}
		list := make([]kv, 0, len(s.tgSuggestions))
		for k, v := range s.tgSuggestions {
			list = append(list, kv{k: k, t: v.CreatedAt})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].t.Before(list[j].t) })
		for i := 0; i < len(list)-tgSuggestionMaxStored; i++ {
			delete(s.tgSuggestions, list[i].k)
		}
	}
}

func (s *Server) storeTGSuggestions(uid, chatID string, prompts []string) []struct{ ID, Prompt string } {
	if len(prompts) == 0 {
		return nil
	}
	now := time.Now().UTC()
	out := make([]struct{ ID, Prompt string }, 0, min(len(prompts), 3))
	s.assistantMu.Lock()
	s.pruneAssistantStateLocked(now)
	for _, p := range prompts {
		prompt := strings.TrimSpace(p)
		if prompt == "" {
			continue
		}
		id := newRandomHexID(4)
		for _, exists := s.tgSuggestions[id]; exists; _, exists = s.tgSuggestions[id] {
			id = newRandomHexID(4)
		}
		s.tgSuggestions[id] = &tgPendingSuggestion{
			UserID:    uid,
			ChatID:    chatID,
			Prompt:    prompt,
			CreatedAt: now,
		}
		out = append(out, struct{ ID, Prompt string }{ID: id, Prompt: prompt})
		if len(out) >= 3 {
			break
		}
	}
	s.assistantMu.Unlock()
	return out
}

func (s *Server) popTGSuggestion(uid, chatID, id string) (string, bool) {
	now := time.Now().UTC()
	s.assistantMu.Lock()
	defer s.assistantMu.Unlock()
	s.pruneAssistantStateLocked(now)
	sg := s.tgSuggestions[id]
	if sg == nil || sg.UserID != uid || sg.ChatID != chatID {
		return "", false
	}
	delete(s.tgSuggestions, id)
	return sg.Prompt, true
}

func (s *Server) getAssistantHistory(uid, sessionKey string, reset bool) []llm.ChatMessage {
	now := time.Now().UTC()
	s.assistantMu.Lock()
	defer s.assistantMu.Unlock()
	s.pruneAssistantStateLocked(now)
	fullKey := uid + ":" + sessionKey
	if reset {
		delete(s.assistantSessions, fullKey)
		return nil
	}
	sess := s.assistantSessions[fullKey]
	if sess == nil || sess.userID != uid {
		return nil
	}
	out := make([]llm.ChatMessage, len(sess.messages))
	copy(out, sess.messages)
	return out
}

func (s *Server) appendAssistantHistory(uid, sessionKey, userText, assistantText string) {
	now := time.Now().UTC()
	s.assistantMu.Lock()
	defer s.assistantMu.Unlock()
	s.pruneAssistantStateLocked(now)
	fullKey := uid + ":" + sessionKey
	sess := s.assistantSessions[fullKey]
	if sess == nil || sess.userID != uid {
		sess = &assistantSession{userID: uid}
		s.assistantSessions[fullKey] = sess
	}
	sess.messages = append(sess.messages,
		llm.ChatMessage{Role: "user", Content: userText},
		llm.ChatMessage{Role: "assistant", Content: assistantText},
	)
	if len(sess.messages) > assistantMaxMessages {
		sess.messages = append([]llm.ChatMessage(nil), sess.messages[len(sess.messages)-assistantMaxMessages:]...)
	}
	sess.updatedAt = now
}

func (s *Server) clearAssistantHistory(uid, sessionKey string) {
	s.assistantMu.Lock()
	delete(s.assistantSessions, uid+":"+sessionKey)
	s.assistantMu.Unlock()
}

func (s *Server) storePendingActions(uid, source string, actions []llm.ProposedAction) string {
	now := time.Now().UTC()
	id := "act_" + newRandomHexID(8)
	s.assistantMu.Lock()
	s.pruneAssistantStateLocked(now)
	s.pendingActions[id] = &pendingActionBatch{
		ID:        id,
		UserID:    uid,
		Source:    source,
		Actions:   actions,
		CreatedAt: now,
	}
	s.assistantMu.Unlock()
	return id
}

func (s *Server) enrichWhatIfReport(ctx context.Context, uid, displayCur string, rep *llm.WhatIfReport) {
	if rep == nil {
		return
	}
	c := &rep.Candidate
	baseAmt := s.FX.Convert(c.Amount, c.Currency, displayCur)
	monthly := renewal.MonthlyAmortized(baseAmt, c.BillingCycle, c.CustomCycleMonths)
	annual := monthly * 12
	rtbUnit := s.FX.Convert(1, "RTB", displayCur)
	var annualRTB float64
	if rtbUnit > 0 {
		annualRTB = round2(annual / rtbUnit)
	}
	c.MonthlyDisplay = round2(monthly)
	c.AnnualDisplay = round2(annual)
	c.AnnualRTB = annualRTB

	curMonthly := s.ComputeCurrentMonthlyTotal(ctx, uid)
	budget := s.GetMonthlyBudget(ctx, uid)
	afterMonthly := curMonthly + monthly
	var curPct, afterPct, deltaPct float64
	willExceed := false
	if budget > 0 {
		curPct = round2((curMonthly / budget) * 100.0)
		afterPct = round2((afterMonthly / budget) * 100.0)
		deltaPct = round2(afterPct - curPct)
		willExceed = afterMonthly > budget
	}
	rep.BudgetImpact = llm.WhatIfBudgetImpact{
		CurrentMonthly:   round2(curMonthly),
		AfterMonthly:     round2(afterMonthly),
		MonthlyBudget:    round2(budget),
		CurrentPct:       curPct,
		AfterPct:         afterPct,
		DeltaPct:         deltaPct,
		WillExceedBudget: willExceed,
	}
	rep.Currency = displayCur

	subs, _ := s.Store.ListSubscriptions(ctx, uid)
	subMonthly := map[string]float64{}
	for _, sub := range subs {
		if sub.Status != "active" {
			continue
		}
		amt := s.FX.Convert(sub.Amount, sub.Currency, displayCur)
		subMonthly[strings.ToLower(strings.TrimSpace(sub.Name))] = round2(renewal.MonthlyAmortized(amt, sub.BillingCycle, sub.CustomCycleMonths))
	}
	for i := range rep.OverlappingAssets {
		key := strings.ToLower(strings.TrimSpace(rep.OverlappingAssets[i].Name))
		if m, ok := subMonthly[key]; ok {
			rep.OverlappingAssets[i].MonthlyDisplay = m
		}
	}
	for i := range rep.ReplaceableCandidates {
		key := strings.ToLower(strings.TrimSpace(rep.ReplaceableCandidates[i].Name))
		if m, ok := subMonthly[key]; ok {
			rep.ReplaceableCandidates[i].MonthlyDisplay = m
			rep.ReplaceableCandidates[i].NetMonthlyDelta = round2(monthly - m)
		}
	}
}

func (s *Server) buildActionDiffs(ctx context.Context, uid string, actions []llm.ProposedAction) []llm.ProposedAction {
	out := make([]llm.ProposedAction, 0, len(actions))
	subs, _ := s.Store.ListSubscriptions(ctx, uid)
	subByID := make(map[string]db.Subscription, len(subs))
	for _, sub := range subs {
		subByID[sub.ID] = sub
	}
	rules, _ := s.Store.ListAlertRules(ctx, uid)
	ruleByType := make(map[string]db.AlertRule, len(rules))
	for _, r := range rules {
		ruleByType[r.RuleType] = r
	}
	budAmt, budCur := s.GetMonthlyBudgetNative(ctx, uid)

	for _, act := range actions {
		var diffs []llm.ActionDiff
		switch act.Type {
		case "create_subscription":
			if act.Entry == nil {
				continue
			}
			e := act.Entry
			diffs = append(diffs,
				llm.ActionDiff{Field: "name", Before: "-", After: e.Name},
				llm.ActionDiff{Field: "amount", Before: "-", After: fmt.Sprintf("%.2f %s / %s", e.Amount, e.Currency, e.BillingCycle)},
			)
			if e.NextRenewalDate != "" {
				diffs = append(diffs, llm.ActionDiff{Field: "next_renewal_date", Before: "-", After: e.NextRenewalDate})
			}
			if e.TrafficQuotaGB > 0 {
				diffs = append(diffs, llm.ActionDiff{Field: "traffic_quota_gb", Before: "-", After: fmt.Sprintf("%.0f GB", e.TrafficQuotaGB)})
			}
			if act.TargetName == "" {
				act.TargetName = e.Name
			}
		case "create_subscription_and_bill":
			if act.Entry == nil {
				continue
			}
			e := act.Entry
			diffs = append(diffs,
				llm.ActionDiff{Field: "name", Before: "-", After: e.Name},
				llm.ActionDiff{Field: "amount", Before: "-", After: fmt.Sprintf("%.2f %s / %s", e.Amount, e.Currency, e.BillingCycle)},
				llm.ActionDiff{Field: "paid_amount", Before: "-", After: fmt.Sprintf("%.2f %s (%s)", e.PaidAmount, e.Currency, e.PaidDate)},
			)
			if act.TargetName == "" {
				act.TargetName = e.Name
			}
		case "add_bill":
			if act.Entry == nil {
				continue
			}
			e := act.Entry
			paid := e.PaidAmount
			if paid <= 0 {
				paid = e.Amount
			}
			diffs = append(diffs,
				llm.ActionDiff{Field: "title", Before: "-", After: e.Name},
				llm.ActionDiff{Field: "paid_amount", Before: "-", After: fmt.Sprintf("%.2f %s (%s)", paid, e.Currency, e.PaidDate)},
			)
			if e.UsageKWh > 0 {
				diffs = append(diffs, llm.ActionDiff{Field: "usage_kwh", Before: "-", After: fmt.Sprintf("%.1f kWh", e.UsageKWh)})
			}
			if act.TargetID != "" {
				if sub, ok := subByID[act.TargetID]; ok {
					act.TargetName = sub.Name
				}
			}
			if act.TargetName == "" {
				act.TargetName = e.Name
			}
		case "update_subscription":
			if act.TargetID == "" {
				continue
			}
			sub, ok := subByID[act.TargetID]
			if !ok {
				continue
			}
			act.TargetName = sub.Name
			if act.UpdateSub != nil {
				u := act.UpdateSub
				if u.Name != nil && strings.TrimSpace(*u.Name) != sub.Name {
					diffs = append(diffs, llm.ActionDiff{Field: "name", Before: sub.Name, After: strings.TrimSpace(*u.Name)})
				}
				if u.Vendor != nil && strings.TrimSpace(*u.Vendor) != sub.Vendor {
					diffs = append(diffs, llm.ActionDiff{Field: "vendor", Before: sub.Vendor, After: strings.TrimSpace(*u.Vendor)})
				}
				if u.Status != nil && (*u.Status == "active" || *u.Status == "paused" || *u.Status == "retired") && *u.Status != sub.Status {
					diffs = append(diffs, llm.ActionDiff{Field: "status", Before: sub.Status, After: *u.Status})
				}
				if u.AutoRenew != nil && *u.AutoRenew != sub.AutoRenew {
					diffs = append(diffs, llm.ActionDiff{Field: "auto_renew", Before: fmt.Sprint(sub.AutoRenew), After: fmt.Sprint(*u.AutoRenew)})
				}
				if u.Amount != nil && math.Abs(*u.Amount-sub.Amount) > 1e-6 && *u.Amount >= 0 {
					diffs = append(diffs, llm.ActionDiff{Field: "amount", Before: fmt.Sprintf("%.2f", sub.Amount), After: fmt.Sprintf("%.2f", *u.Amount)})
				}
				if u.Currency != nil && strings.ToUpper(strings.TrimSpace(*u.Currency)) != sub.Currency {
					diffs = append(diffs, llm.ActionDiff{Field: "currency", Before: sub.Currency, After: strings.ToUpper(strings.TrimSpace(*u.Currency))})
				}
				if u.BillingCycle != nil && *u.BillingCycle != sub.BillingCycle {
					diffs = append(diffs, llm.ActionDiff{Field: "billing_cycle", Before: sub.BillingCycle, After: *u.BillingCycle})
				}
				if u.NextRenewalDate != nil && strings.TrimSpace(*u.NextRenewalDate) != sub.NextRenewalDate {
					diffs = append(diffs, llm.ActionDiff{Field: "next_renewal_date", Before: sub.NextRenewalDate, After: strings.TrimSpace(*u.NextRenewalDate)})
				}
				if len(u.AddTags) > 0 || len(u.RemoveTags) > 0 {
					nextTags := mergeTags(sub.Tags, u.AddTags, u.RemoveTags)
					diffs = append(diffs, llm.ActionDiff{
						Field:  "tags",
						Before: strings.Join(sub.Tags, ", "),
						After:  strings.Join(nextTags, ", "),
					})
				}
			} else if act.Entry != nil {
				e := act.Entry
				if e.Amount > 0 && math.Abs(e.Amount-sub.Amount) > 1e-6 {
					diffs = append(diffs, llm.ActionDiff{Field: "amount", Before: fmt.Sprintf("%.2f", sub.Amount), After: fmt.Sprintf("%.2f", e.Amount)})
				}
				if e.NextRenewalDate != "" && e.NextRenewalDate != sub.NextRenewalDate {
					diffs = append(diffs, llm.ActionDiff{Field: "next_renewal_date", Before: sub.NextRenewalDate, After: e.NextRenewalDate})
				}
			}
		case "renew_subscription":
			if act.TargetID == "" || act.RenewSub == nil {
				continue
			}
			sub, ok := subByID[act.TargetID]
			if !ok {
				continue
			}
			act.TargetName = sub.Name
			nextDate := sub.NextRenewalDate
			if nd, err := renewal.AdvanceDateString(sub.NextRenewalDate, sub.BillingCycle, sub.CustomCycleMonths); err == nil {
				nextDate = nd
			}
			diffs = append(diffs,
				llm.ActionDiff{Field: "next_renewal_date", Before: sub.NextRenewalDate, After: nextDate},
				llm.ActionDiff{Field: "paid_amount", Before: "-", After: fmt.Sprintf("%.2f %s", act.RenewSub.PaidAmount, sub.Currency)},
			)
		case "update_budget":
			if act.UpdateBudget == nil || act.UpdateBudget.MonthlyBudget < 0 {
				continue
			}
			nextCur := strings.ToUpper(strings.TrimSpace(act.UpdateBudget.MonthlyBudgetCurrency))
			if nextCur == "" {
				nextCur = budCur
			}
			act.TargetName = "Monthly Budget"
			diffs = append(diffs, llm.ActionDiff{
				Field:  "monthly_budget",
				Before: fmt.Sprintf("%.2f %s", budAmt, budCur),
				After:  fmt.Sprintf("%.2f %s", act.UpdateBudget.MonthlyBudget, nextCur),
			})
		case "update_alert_rule":
			if act.UpdateAlertRule == nil {
				continue
			}
			rt := strings.ToLower(strings.TrimSpace(act.UpdateAlertRule.RuleType))
			if !validAlertRuleTypes[rt] {
				continue
			}
			curRule := ruleByType[rt]
			act.TargetName = rt
			if act.UpdateAlertRule.Enabled != nil {
				diffs = append(diffs, llm.ActionDiff{
					Field:  "enabled",
					Before: fmt.Sprint(curRule.Enabled),
					After:  fmt.Sprint(*act.UpdateAlertRule.Enabled),
				})
			}
			if th := strings.TrimSpace(act.UpdateAlertRule.ThresholdJSON); th != "" && json.Valid([]byte(th)) {
				diffs = append(diffs, llm.ActionDiff{
					Field:  "threshold_json",
					Before: curRule.ThresholdJSON,
					After:  th,
				})
			}
		}
		if len(diffs) == 0 {
			continue
		}
		act.Diffs = diffs
		out = append(out, act)
	}
	return out
}

func mergeTags(cur, add, remove []string) []string {
	rm := map[string]bool{}
	for _, r := range remove {
		rm[strings.ToLower(strings.TrimSpace(r))] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range cur {
		tt := strings.TrimSpace(t)
		lt := strings.ToLower(tt)
		if tt != "" && !rm[lt] && !seen[lt] {
			seen[lt] = true
			out = append(out, tt)
		}
	}
	for _, a := range add {
		aa := strings.TrimSpace(a)
		la := strings.ToLower(aa)
		if aa != "" && !rm[la] && !seen[la] {
			seen[la] = true
			out = append(out, aa)
		}
	}
	return out
}

func (s *Server) runAssistantTurn(ctx context.Context, uid, sessionKey, source, message string, images []llm.ImageInput, modeHint, lang string, reset bool) (*assistantTurnResponse, error) {
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured. Enable it in Settings -> AI Assistant.")
	}
	if !cfg.QAEnabled && source == "ai_console" {
		return nil, fmt.Errorf("AI ledger Q&A is disabled. Enable it in Settings -> AI Assistant.")
	}
	scopes := cfg.EffectiveInsightsScopes()
	if !scopes.Any() {
		return nil, fmt.Errorf("select at least one analysis scope in Settings -> AI Assistant")
	}
	if sessionKey == "" {
		sessionKey = "sess_" + newRandomHexID(8)
	}
	reportStage(ctx, "collecting", lang)
	history := s.getAssistantHistory(uid, sessionKey, reset)
	now := time.Now().UTC()
	displayCur := s.GetDisplayCurrency(ctx, uid)
	rtbPrice := s.FX.Convert(1, "RTB", displayCur)
	qCtx := s.buildLedgerQAContext(ctx, uid, now, scopes)
	existing := s.buildExistingSubscriptionsForLLM(ctx, uid)
	var ruleFacts []llm.AssistantRuleFact
	if rules, err := s.Store.ListAlertRules(ctx, uid); err == nil {
		for _, r := range rules {
			ruleFacts = append(ruleFacts, llm.AssistantRuleFact{
				RuleType:      r.RuleType,
				Enabled:       r.Enabled,
				ThresholdJSON: r.ThresholdJSON,
			})
		}
	}

	enrichedMsg := message
	if source != "telegram" && strings.TrimSpace(message) != "" {
		allowedDomains := cfg.EffectiveOfferAllowedDomains()
		if offerURLs := llm.ExtractAllowlistedURLs(message, nil, allowedDomains); len(offerURLs) > 0 {
			reportStage(ctx, "fetching", lang)
			if pages := llm.FetchOfferPages(ctx, nil, offerURLs, allowedDomains); len(pages) > 0 {
				if block := llm.FormatOfferPagesContext("", pages); block != "" {
					enrichedMsg = strings.TrimSpace(message + "\n\n" + block)
				}
			}
		}
	}
	reportStage(ctx, "thinking", lang)

	res, err := llm.RunAssistantTurn(ctx, nil, cfg, qCtx, rtbPrice, existing, ruleFacts, history, enrichedMsg, images, modeHint, lang, now)
	if err != nil {
		return nil, err
	}
	if res.WhatIf != nil {
		s.enrichWhatIfReport(ctx, uid, displayCur, res.WhatIf)
	}
	var actionID string
	if len(res.ProposedActions) > 0 {
		res.ProposedActions = s.buildActionDiffs(ctx, uid, res.ProposedActions)
		if len(res.ProposedActions) > 0 {
			actionID = s.storePendingActions(uid, source, res.ProposedActions)
		}
	}

	userSummary := strings.TrimSpace(message)
	if userSummary == "" && len(images) > 0 {
		userSummary = fmt.Sprintf("[%d image(s)]", len(images))
	}
	s.appendAssistantHistory(uid, sessionKey, userSummary, res.Answer)
	return &assistantTurnResponse{
		SessionID:           sessionKey,
		ActionID:            actionID,
		AssistantTurnResult: res,
	}, nil
}

func (s *Server) popPendingActionBatch(uid, actionID string) (*pendingActionBatch, bool) {
	now := time.Now().UTC()
	s.assistantMu.Lock()
	defer s.assistantMu.Unlock()
	s.pruneAssistantStateLocked(now)
	b := s.pendingActions[actionID]
	if b == nil || b.UserID != uid {
		return nil, false
	}
	delete(s.pendingActions, actionID)
	return b, true
}

func (s *Server) confirmPendingActionBatch(ctx context.Context, uid, actionID string, selectedIndexes []int) (map[string]any, error) {
	batch, ok := s.popPendingActionBatch(uid, actionID)
	if !ok {
		return nil, fmt.Errorf("pending action not found or expired")
	}
	selected := map[int]bool{}
	if len(selectedIndexes) == 0 {
		for i := range batch.Actions {
			selected[i] = true
		}
	} else {
		for _, idx := range selectedIndexes {
			if idx >= 0 && idx < len(batch.Actions) {
				selected[idx] = true
			}
		}
	}

	results := make([]map[string]any, 0, len(selected))
	var errs []string
	for i, act := range batch.Actions {
		if !selected[i] {
			continue
		}
		res, err := s.executeProposedAction(ctx, uid, act)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", act.Type, err))
			continue
		}
		results = append(results, res)
	}
	if len(results) > 0 {
		s.RollupCurrentMonth(ctx, uid)
	}
	return map[string]any{
		"ok":       len(errs) == 0,
		"executed": len(results),
		"results":  results,
		"errors":   errs,
	}, nil
}

func (s *Server) executeProposedAction(ctx context.Context, uid string, act llm.ProposedAction) (map[string]any, error) {
	switch act.Type {
	case "create_subscription", "create_subscription_and_bill", "add_bill":
		if act.Entry == nil {
			return nil, fmt.Errorf("missing entry payload")
		}
		e := *act.Entry
		e.Action = act.Type
		if e.MatchedSubscriptionID == "" && act.TargetID != "" {
			e.MatchedSubscriptionID = act.TargetID
		}
		return s.executeParsedEntry(ctx, uid, e)

	case "update_subscription":
		if act.TargetID == "" {
			return nil, fmt.Errorf("missing target_id")
		}
		if act.UpdateSub == nil {
			if act.Entry != nil {
				e := *act.Entry
				e.Action = "update_subscription"
				e.MatchedSubscriptionID = act.TargetID
				return s.executeParsedEntry(ctx, uid, e)
			}
			return nil, fmt.Errorf("missing update_sub payload")
		}
		sub, err := s.Store.GetSubscription(ctx, uid, act.TargetID)
		if err != nil || sub == nil {
			return nil, fmt.Errorf("subscription not found")
		}
		u := act.UpdateSub
		if u.Name != nil && strings.TrimSpace(*u.Name) != "" {
			sub.Name = strings.TrimSpace(*u.Name)
		}
		if u.Vendor != nil {
			sub.Vendor = strings.TrimSpace(*u.Vendor)
		}
		if u.Status != nil && (*u.Status == "active" || *u.Status == "paused" || *u.Status == "retired") {
			sub.Status = *u.Status
		}
		if u.AutoRenew != nil {
			sub.AutoRenew = *u.AutoRenew
		}
		if u.Amount != nil {
			if !isFiniteNonNeg(*u.Amount) {
				return nil, fmt.Errorf("amount must be a non-negative finite number")
			}
			sub.Amount = *u.Amount
		}
		if u.Currency != nil {
			cur := strings.ToUpper(strings.TrimSpace(*u.Currency))
			if cur == "RTB" {
				return nil, fmt.Errorf("subscription currency must be a fiat currency (RTB is display-only)")
			}
			if !isValidCurrencyCode(cur) {
				return nil, fmt.Errorf("invalid subscription currency: %s", cur)
			}
			sub.Currency = cur
		}
		if u.BillingCycle != nil && strings.TrimSpace(*u.BillingCycle) != "" {
			sub.BillingCycle = strings.TrimSpace(*u.BillingCycle)
		}
		if u.CustomCycleMonths != nil && *u.CustomCycleMonths > 0 {
			sub.CustomCycleMonths = *u.CustomCycleMonths
		}
		if u.NextRenewalDate != nil && strings.TrimSpace(*u.NextRenewalDate) != "" {
			sub.NextRenewalDate = strings.TrimSpace(*u.NextRenewalDate)
		}
		if len(u.AddTags) > 0 || len(u.RemoveTags) > 0 {
			sub.Tags = mergeTags(sub.Tags, u.AddTags, u.RemoveTags)
		}
		if err := s.Store.UpdateSubscription(ctx, sub); err != nil {
			return nil, err
		}
		return map[string]any{"type": act.Type, "subscription": sub}, nil

	case "renew_subscription":
		if act.TargetID == "" || act.RenewSub == nil {
			return nil, fmt.Errorf("missing target_id or renew_sub payload")
		}
		sub, err := s.Store.GetSubscription(ctx, uid, act.TargetID)
		if err != nil || sub == nil {
			return nil, fmt.Errorf("subscription not found")
		}
		r := act.RenewSub
		if !isFiniteNonNeg(r.PaidAmount) || !isFiniteNonNeg(r.ListAmount) || !isFiniteNonNeg(r.DiscountAmount) {
			return nil, fmt.Errorf("renewal amounts must be non-negative finite numbers")
		}
		paid := r.PaidAmount
		listAmt := r.ListAmount
		if listAmt <= 0 {
			listAmt = paid + r.DiscountAmount
		}
		disc := r.DiscountAmount
		if disc <= 0 && listAmt > paid {
			disc = round2(listAmt - paid)
		}
		paidDate := strings.TrimSpace(r.PaidDate)
		if paidDate == "" {
			paidDate = time.Now().UTC().Format("2006-01-02")
		}
		baseCur, fxRate, baseAmt, fxSrc := s.resolveBillFX(ctx, uid, paid, sub.Currency, "", nil, nil, nil)
		bill := &db.Bill{
			UserID:         uid,
			SubscriptionID: sub.ID,
			Title:          sub.Name,
			Vendor:         sub.Vendor,
			Category:       sub.Category,
			PaidDate:       paidDate,
			ListAmount:     round2(listAmt),
			DiscountAmount: round2(disc),
			PaidAmount:     round2(paid),
			Currency:       sub.Currency,
			BaseAmount:     baseAmt,
			BaseCurrency:   baseCur,
			FXRate:         fxRate,
			FXSource:       fxSrc,
			PromoNote:      strings.TrimSpace(r.PromoNote),
		}
		if err := s.Store.CreateBill(ctx, bill); err != nil {
			return nil, err
		}
		if nextDate, err := renewal.AdvanceDateString(sub.NextRenewalDate, sub.BillingCycle, sub.CustomCycleMonths); err == nil {
			sub.NextRenewalDate = nextDate
		}
		if r.UpdateDefaultAmount && paid > 0 {
			sub.Amount = round2(paid)
		}
		if err := s.Store.UpdateSubscription(ctx, sub); err != nil {
			return nil, err
		}
		return map[string]any{"type": act.Type, "subscription": sub, "bill": bill}, nil

	case "update_budget":
		if act.UpdateBudget == nil || !isFiniteNonNeg(act.UpdateBudget.MonthlyBudget) {
			return nil, fmt.Errorf("invalid monthly_budget")
		}
		if err := s.Store.SetUserSetting(ctx, uid, "monthly_budget", fmt.Sprintf("%.2f", act.UpdateBudget.MonthlyBudget), false); err != nil {
			return nil, err
		}
		cur := strings.ToUpper(strings.TrimSpace(act.UpdateBudget.MonthlyBudgetCurrency))
		if cur != "" && isValidCurrencyCode(cur) {
			_ = s.Store.SetUserSetting(ctx, uid, "monthly_budget_currency", cur, false)
		}
		return map[string]any{"type": act.Type, "monthly_budget": act.UpdateBudget.MonthlyBudget, "currency": cur}, nil

	case "update_alert_rule":
		if act.UpdateAlertRule == nil {
			return nil, fmt.Errorf("missing update_alert_rule payload")
		}
		rt := strings.ToLower(strings.TrimSpace(act.UpdateAlertRule.RuleType))
		if !validAlertRuleTypes[rt] {
			return nil, fmt.Errorf("invalid alert rule_type %q", rt)
		}
		rules, _ := s.Store.ListAlertRules(ctx, uid)
		enabled := true
		th := "{}"
		for _, r := range rules {
			if r.RuleType == rt {
				enabled = r.Enabled
				th = r.ThresholdJSON
				break
			}
		}
		if act.UpdateAlertRule.Enabled != nil {
			enabled = *act.UpdateAlertRule.Enabled
		}
		if nextTh := strings.TrimSpace(act.UpdateAlertRule.ThresholdJSON); nextTh != "" {
			if err := validateAlertThresholdJSON(rt, nextTh); err != nil {
				return nil, err
			}
			th = nextTh
		}
		if err := s.Store.UpsertAlertRule(ctx, uid, rt, enabled, th); err != nil {
			return nil, err
		}
		return map[string]any{"type": act.Type, "rule_type": rt, "enabled": enabled, "threshold_json": th}, nil

	default:
		return nil, fmt.Errorf("unsupported action type %q", act.Type)
	}
}

func (s *Server) savePendingActionBatchToDrafts(ctx context.Context, uid, actionID string) ([]db.EntryDraft, error) {
	batch, ok := s.popPendingActionBatch(uid, actionID)
	if !ok {
		return nil, fmt.Errorf("pending action not found or expired")
	}
	src := batch.Source
	if !validDraftSources[src] {
		src = "ai_console"
	}
	var saved []db.EntryDraft
	for _, act := range batch.Actions {
		switch act.Type {
		case "create_subscription", "create_subscription_and_bill", "add_bill":
			if act.Entry == nil {
				continue
			}
			e := *act.Entry
			e.Action = act.Type
			dr, err := s.stageDraftFromParsed(ctx, uid, src, e, act.Summary)
			if err != nil {
				return nil, err
			}
			saved = append(saved, *dr)
		case "update_subscription":
			sub, _ := s.Store.GetSubscription(ctx, uid, act.TargetID)
			if sub == nil {
				continue
			}
			p := llm.ParsedSubscription{
				Action:                "update_subscription",
				MatchedSubscriptionID: sub.ID,
				Name:                  sub.Name,
				Vendor:                sub.Vendor,
				Category:              sub.Category,
				Currency:              sub.Currency,
				Amount:                sub.Amount,
				BillingCycle:          sub.BillingCycle,
				CustomCycleMonths:     sub.CustomCycleMonths,
				NextRenewalDate:       sub.NextRenewalDate,
				AutoRenew:             sub.AutoRenew,
				Status:                sub.Status,
				Tags:                  sub.Tags,
			}
			if u := act.UpdateSub; u != nil {
				if u.Name != nil && strings.TrimSpace(*u.Name) != "" {
					p.Name = strings.TrimSpace(*u.Name)
				}
				if u.Vendor != nil {
					p.Vendor = strings.TrimSpace(*u.Vendor)
				}
				if u.Status != nil {
					p.Status = *u.Status
				}
				if u.AutoRenew != nil {
					p.AutoRenew = *u.AutoRenew
				}
				if u.Amount != nil && isFiniteNonNeg(*u.Amount) {
					p.Amount = *u.Amount
				}
				if u.Currency != nil {
					if cur := strings.ToUpper(strings.TrimSpace(*u.Currency)); cur != "RTB" && isValidCurrencyCode(cur) {
						p.Currency = cur
					}
				}
				if u.BillingCycle != nil {
					p.BillingCycle = *u.BillingCycle
				}
				if u.NextRenewalDate != nil {
					p.NextRenewalDate = strings.TrimSpace(*u.NextRenewalDate)
				}
				if len(u.AddTags) > 0 || len(u.RemoveTags) > 0 {
					p.Tags = mergeTags(sub.Tags, u.AddTags, u.RemoveTags)
				}
			}
			dr, err := s.stageDraftFromParsed(ctx, uid, src, p, act.Summary)
			if err != nil {
				return nil, err
			}
			saved = append(saved, *dr)
		}
	}
	if len(saved) == 0 {
		return nil, fmt.Errorf("no draft-compatible actions in this batch")
	}
	return saved, nil
}

func (s *Server) cancelPendingActionBatch(uid, actionID string) bool {
	_, ok := s.popPendingActionBatch(uid, actionID)
	return ok
}

func (s *Server) handleLLMSuggestions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	isZh := strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang"))), "zh")
	now := time.Now().UTC()

	subs, _ := s.Store.ListSubscriptions(ctx, uid)
	bills, _ := s.Store.ListBills(ctx, uid, "")
	doms, _ := s.Store.ListDomainRecords(ctx, uid)
	budget := s.GetMonthlyBudget(ctx, uid)
	curMonthly := s.ComputeCurrentMonthlyTotal(ctx, uid)
	elecEst := s.ResolveElectricityEstimate(ctx, uid)
	tariff := s.GetElectricityTariff(ctx, uid)

	seenDomains := make(map[string]bool)
	activeSubs := make([]db.Subscription, 0, len(subs))
	upcoming30d := 0
	vpsCount := 0
	vendorSet := make(map[string]string) // lower -> display name

	for _, sub := range subs {
		if strings.EqualFold(sub.Category, "domain") {
			if le := strings.ToLower(strings.TrimSpace(sub.LinkedEntity)); le != "" {
				seenDomains[le] = true
			}
			if nm := strings.ToLower(strings.TrimSpace(sub.Name)); nm != "" {
				seenDomains[nm] = true
			}
		}
		if v := collector.NormalizeVendor(sub.Vendor); v != "" {
			if _, ok := vendorSet[strings.ToLower(v)]; !ok {
				vendorSet[strings.ToLower(v)] = v
			}
		}
		if sub.Status != "active" {
			continue
		}
		activeSubs = append(activeSubs, sub)
		cat := strings.ToLower(strings.TrimSpace(sub.Category))
		if cat == "vps" || cat == "cloud_fixed" || cat == "hardware" {
			vpsCount++
		}
		if d, ok := renewal.DaysUntil(sub.NextRenewalDate, now); ok && d >= -3 && d <= 30 && !renewal.IsSubPaidForDueDate(sub.ID, sub.NextRenewalDate, bills) {
			upcoming30d++
		}
	}

	sort.Slice(activeSubs, func(i, j int) bool {
		return strings.ToLower(activeSubs[i].Name) < strings.ToLower(activeSubs[j].Name)
	})
	entities := make([]assistantEntity, 0, min(len(activeSubs), 60)+50)
	for i, sub := range activeSubs {
		if i >= 60 {
			break
		}
		nm := strings.TrimSpace(sub.Name)
		if nm == "" {
			continue
		}
		detail := collector.NormalizeVendor(sub.Vendor)
		if detail == "" {
			detail = strings.TrimSpace(sub.Category)
		}
		entities = append(entities, assistantEntity{
			Kind:   "subscription",
			Name:   nm,
			Detail: detail,
		})
	}

	domList := make([]db.DomainRecord, 0, len(doms))
	for _, dom := range doms {
		reg := collector.NormalizeVendor(dom.Registrar)
		if reg != "" {
			if _, ok := vendorSet[strings.ToLower(reg)]; !ok {
				vendorSet[strings.ToLower(reg)] = reg
			}
		}
		dn := strings.TrimSpace(dom.Domain)
		if dn == "" {
			continue
		}
		if !seenDomains[strings.ToLower(dn)] {
			if d, ok := renewal.DaysUntil(dom.ExpiresAt, now); ok && d >= -3 && d <= 30 {
				upcoming30d++
			}
		}
		domList = append(domList, dom)
	}

	vendors := make([]string, 0, len(vendorSet))
	for _, v := range vendorSet {
		vendors = append(vendors, v)
	}
	sort.Slice(vendors, func(i, j int) bool { return strings.ToLower(vendors[i]) < strings.ToLower(vendors[j]) })
	for i, v := range vendors {
		if i >= 25 {
			break
		}
		entities = append(entities, assistantEntity{Kind: "vendor", Name: v})
	}

	sort.Slice(domList, func(i, j int) bool { return strings.ToLower(domList[i].Domain) < strings.ToLower(domList[j].Domain) })
	domSeen := make(map[string]bool)
	domAdded := 0
	for _, dom := range domList {
		dn := strings.TrimSpace(dom.Domain)
		dl := strings.ToLower(dn)
		if dn == "" || domSeen[dl] {
			continue
		}
		domSeen[dl] = true
		entities = append(entities, assistantEntity{
			Kind:   "domain",
			Name:   dn,
			Detail: collector.NormalizeVendor(dom.Registrar),
		})
		domAdded++
		if domAdded >= 25 {
			break
		}
	}

	starters := make([]string, 0, 4)
	starterSeen := make(map[string]bool, 4)
	addStarter := func(s string) {
		if s == "" || len(starters) >= 4 || starterSeen[s] {
			return
		}
		starterSeen[s] = true
		starters = append(starters, s)
	}

	if upcoming30d > 0 {
		if isZh {
			addStarter(fmt.Sprintf("未来 30 天有 %d 项即将到期，帮我排一下续费优先级", upcoming30d))
		} else {
			addStarter(fmt.Sprintf("%d items renew in the next 30 days — help me prioritize", upcoming30d))
		}
	}
	if budget > 0 && curMonthly/budget >= 0.8 {
		pct := (curMonthly / budget) * 100
		if isZh {
			addStarter(fmt.Sprintf("本月预算已用 %.0f%%，哪些项目拉高了支出？", pct))
		} else {
			addStarter(fmt.Sprintf("Monthly budget is %.0f%% used — what is driving spend?", pct))
		}
	}
	if vpsCount > 0 {
		if isZh {
			addStarter("有没有买了就在吃灰的低利用率 VPS？")
		} else {
			addStarter("Which VPS nodes are mostly gathering dust?")
		}
	}
	if elecEst.KWh > 0 || strings.EqualFold(tariff.Mode, "tiered") {
		if isZh {
			addStarter("看看机房电费当前阶梯和今年剩余额度")
		} else {
			addStarter("Check my electricity tier status and remaining headroom")
		}
	}
	if len(doms) > 0 {
		if isZh {
			addStarter("今年域名一共花了多少钱？哪些快到期了？")
		} else {
			addStarter("How much did I spend on domains this year and what expires soon?")
		}
	}

	defaults := []string{
		"Who are my top 5 vendors by spend?",
		"What renews in the next 30 days?",
		"Chart my spend trend over the last 6 months",
		"Help me log a new subscription or bill",
	}
	if isZh {
		defaults = []string{
			"支出最高的 5 个厂商是谁？",
			"未来 30 天有哪些即将到期或续费？",
			"画一张近 6 个月支出趋势图",
			"帮我记一笔新的订阅或账单",
		}
	}
	for _, d := range defaults {
		addStarter(d)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"starters": starters,
		"entities": entities,
	})
}

func (s *Server) handleLLMChat(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		SessionID string           `json:"session_id"`
		Message   string           `json:"message"`
		Images    []llm.ImageInput `json:"images"`
		ModeHint  string           `json:"mode_hint"`
		Lang      string           `json:"lang"`
		Reset     bool             `json:"reset"`
	}
	if err := readJSONLimit(w, r, &req, 20<<20); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if utf8.RuneCountInString(req.SessionID) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "session_id must be 128 characters or fewer"})
		return
	}
	if utf8.RuneCountInString(req.Message) > 2000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message must be 2000 characters or fewer"})
		return
	}
	if strings.TrimSpace(req.Message) == "" && len(req.Images) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message or screenshot is required"})
		return
	}
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	if !cfg.QAEnabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI ledger Q&A is disabled. Enable it in Settings -> AI Assistant."})
		return
	}
	if !cfg.EffectiveInsightsScopes().Any() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "select at least one analysis scope in Settings -> AI Assistant"})
		return
	}
	lang := "en"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Lang)), "zh") {
		lang = "zh"
	}
	if wantsSSE(r) {
		sse := startSSE(w)
		sCtx := attachLLMStream(ctx, sse, "answer", lang)
		resp, err := s.runAssistantTurn(sCtx, uid, strings.TrimSpace(req.SessionID), "ai_console", req.Message, req.Images, req.ModeHint, lang, req.Reset)
		if err != nil {
			sse.Error(err.Error())
			return
		}
		sse.Result(resp)
		return
	}
	resp, err := s.runAssistantTurn(ctx, uid, strings.TrimSpace(req.SessionID), "ai_console", req.Message, req.Images, req.ModeHint, lang, req.Reset)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLLMWhatIf(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	var req struct {
		Text   string           `json:"text"`
		Images []llm.ImageInput `json:"images"`
		Lang   string           `json:"lang"`
	}
	if err := readJSONLimit(w, r, &req, 20<<20); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if utf8.RuneCountInString(req.Text) > 2000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text must be 2000 characters or fewer"})
		return
	}
	if strings.TrimSpace(req.Text) == "" && len(req.Images) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text or screenshot is required"})
		return
	}
	lang := "en"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Lang)), "zh") {
		lang = "zh"
	}
	scopes := cfg.EffectiveInsightsScopes()
	if !scopes.Any() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "select at least one analysis scope in Settings -> AI Assistant"})
		return
	}
	now := time.Now().UTC()
	displayCur := s.GetDisplayCurrency(ctx, uid)
	qCtx := s.buildLedgerQAContext(ctx, uid, now, scopes)
	rtbPrice := s.FX.Convert(1, "RTB", displayCur)
	rep, err := llm.EvaluateWhatIf(ctx, nil, cfg, qCtx, rtbPrice, req.Text, req.Images, lang, now)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	s.enrichWhatIfReport(ctx, uid, displayCur, rep)
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleLLMAdaptAPI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	var req llm.APIAdaptRequest
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.SampleJSON) == "" && strings.TrimSpace(req.OpenAPISchema) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sample_json or openapi_schema is required"})
		return
	}
	if len(req.SampleJSON) > 64*1024 || len(req.OpenAPISchema) > 64*1024 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sample_json and openapi_schema must be 64 KB or fewer"})
		return
	}
	req.SampleJSON = redactInlineSecrets(req.SampleJSON, cfg.APIKey)
	req.OpenAPISchema = redactInlineSecrets(req.OpenAPISchema, cfg.APIKey)
	if wantsSSE(r) {
		sseLang := "zh"
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Lang)), "en") {
			sseLang = "en"
		} else if strings.TrimSpace(req.Lang) == "" && cfg.InsightsLang == "en" {
			sseLang = "en"
		}
		sse := startSSE(w)
		sse.Stage("thinking", sseStageLabel("thinking", sseLang))
		sCtx := attachLLMStream(ctx, sse, "", sseLang)
		res, err := llm.AdaptCustomAPI(sCtx, nil, cfg, req)
		if err != nil {
			sse.Error(err.Error())
			return
		}
		sse.Result(res)
		return
	}
	res, err := llm.AdaptCustomAPI(ctx, nil, cfg, req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConfirmAssistantAction(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	var req struct {
		SelectedIndexes []int `json:"selected_indexes"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := readJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeJSONDecodeError(w, err)
			return
		}
	}
	res, err := s.confirmPendingActionBatch(ctx, uid, id, req.SelectedIndexes)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDraftAssistantAction(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	drafts, err := s.savePendingActionBatchToDrafts(ctx, uid, id)
	if err != nil {
		status := http.StatusNotFound
		if strings.Contains(err.Error(), "no draft-compatible") {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	pendingCount, _ := s.Store.CountPendingEntryDrafts(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"drafts":        drafts,
		"pending_count": pendingCount,
	})
}

func (s *Server) handleCancelAssistantAction(w http.ResponseWriter, r *http.Request) {
	uid := auth.UserFromContext(r.Context()).ID
	id := chi.URLParam(r, "id")
	if !s.cancelPendingActionBatch(uid, id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "pending action not found or expired"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
