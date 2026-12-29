package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ChatMessage stores one turn in a bounded multi-turn assistant conversation.
type ChatMessage struct {
	Role    string `json:"role"` // user | assistant
	Content string `json:"content"`
}

// AssistantRuleFact exposes current alert rules (non-secret) to the conversational assistant.
type AssistantRuleFact struct {
	RuleType      string `json:"rule_type"`
	Enabled       bool   `json:"enabled"`
	ThresholdJSON string `json:"threshold_json"`
}

// ActionDiff represents one Before -> After field preview rendered for human confirmation.
type ActionDiff struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// SubMutationPatch describes optional updates to an existing subscription.
type SubMutationPatch struct {
	Name              *string  `json:"name,omitempty"`
	Vendor            *string  `json:"vendor,omitempty"`
	Status            *string  `json:"status,omitempty"` // active | paused | retired
	AutoRenew         *bool    `json:"auto_renew,omitempty"`
	Amount            *float64 `json:"amount,omitempty"`
	Currency          *string  `json:"currency,omitempty"`
	BillingCycle      *string  `json:"billing_cycle,omitempty"`
	CustomCycleMonths *int     `json:"custom_cycle_months,omitempty"`
	NextRenewalDate   *string  `json:"next_renewal_date,omitempty"`
	AddTags           []string `json:"add_tags,omitempty"`
	RemoveTags        []string `json:"remove_tags,omitempty"`
}

// RenewMutationPatch describes a subscription renewal execution.
type RenewMutationPatch struct {
	PaidAmount          float64 `json:"paid_amount"`
	ListAmount          float64 `json:"list_amount,omitempty"`
	DiscountAmount      float64 `json:"discount_amount,omitempty"`
	PaidDate            string  `json:"paid_date,omitempty"`
	PromoNote           string  `json:"promo_note,omitempty"`
	UpdateDefaultAmount bool    `json:"update_default_amount,omitempty"`
}

// BudgetMutationPatch describes a monthly budget update.
type BudgetMutationPatch struct {
	MonthlyBudget         float64 `json:"monthly_budget"`
	MonthlyBudgetCurrency string  `json:"monthly_budget_currency,omitempty"`
}

// AlertRuleMutationPatch describes an alert rule toggle/threshold update.
type AlertRuleMutationPatch struct {
	RuleType      string `json:"rule_type"`
	Enabled       *bool  `json:"enabled,omitempty"`
	ThresholdJSON string `json:"threshold_json,omitempty"`
}

// ProposedAction is a structured write operation awaiting explicit user confirmation.
type ProposedAction struct {
	Type            string                  `json:"type"` // create_subscription | create_subscription_and_bill | add_bill | update_subscription | renew_subscription | update_budget | update_alert_rule
	Summary         string                  `json:"summary"`
	TargetID        string                  `json:"target_id,omitempty"`
	TargetName      string                  `json:"target_name,omitempty"`
	Diffs           []ActionDiff            `json:"diffs,omitempty"`
	Entry           *ParsedSubscription     `json:"entry,omitempty"`
	UpdateSub       *SubMutationPatch       `json:"update_sub,omitempty"`
	RenewSub        *RenewMutationPatch     `json:"renew_sub,omitempty"`
	UpdateBudget    *BudgetMutationPatch    `json:"update_budget,omitempty"`
	UpdateAlertRule *AlertRuleMutationPatch `json:"update_alert_rule,omitempty"`
}

// AssistantTurnResult is the unified response powering both Web AI Console and Telegram Bot.
type AssistantTurnResult struct {
	Intent          string           `json:"intent"` // qa | what_if | entry | mutate
	Answer          string           `json:"answer"`
	KeyMetrics      []QAMetric       `json:"key_metrics,omitempty"`
	MatchedItems    []QAMatchedItem  `json:"matched_items,omitempty"`
	SuggestedNav    *QANavHint       `json:"suggested_nav,omitempty"`
	Visual          *QAVisual        `json:"visual,omitempty"`
	WhatIf          *WhatIfReport    `json:"what_if,omitempty"`
	ProposedActions []ProposedAction `json:"proposed_actions,omitempty"`
	Suggestions     []string         `json:"suggestions,omitempty"`
	Model           string           `json:"model"`
	GeneratedAt     string           `json:"generated_at"`
}

var validProposedActionTypes = map[string]bool{
	"create_subscription":          true,
	"create_subscription_and_bill": true,
	"add_bill":                     true,
	"update_subscription":          true,
	"renew_subscription":           true,
	"update_budget":                true,
	"update_alert_rule":            true,
}

var assistantSchemaKeys = []string{"intent", "answer"}

// RunAssistantTurn classifies user intent, handles multi-turn dialogue, and returns read answers,
// What-If purchase evaluations, or structured ProposedActions requiring human confirmation.
func RunAssistantTurn(
	ctx context.Context,
	client *http.Client,
	cfg Config,
	qCtx LedgerQAContext,
	rtbPriceDisplay float64,
	existing []ExistingSubscription,
	rules []AssistantRuleFact,
	history []ChatMessage,
	message string,
	images []ImageInput,
	modeHint string,
	lang string,
	now time.Time,
) (*AssistantTurnResult, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	msg := strings.TrimSpace(message)
	if msg == "" && len(images) == 0 {
		return nil, fmt.Errorf("message or screenshot is required")
	}
	if len(images) > 0 {
		if !cfg.SupportsVision {
			return nil, fmt.Errorf("screenshot vision is disabled; enable it in Settings -> AI Assistant")
		}
		var err error
		images, err = validateImages(images)
		if err != nil {
			return nil, err
		}
	}
	if qCtx.AsOfDate == "" {
		qCtx.AsOfDate = now.UTC().Format("2006-01-02")
	}
	if strings.TrimSpace(qCtx.DisplayCurrency) == "" {
		qCtx.DisplayCurrency = "CNY"
	}

	langDirective := "Respond in concise, practical English."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		langDirective = "请使用简洁、务实的中文回答。"
	}

	hint := strings.ToLower(strings.TrimSpace(modeHint))
	hintRule := "Automatically classify the user's intent from [qa, what_if, entry, mutate]."
	switch hint {
	case "what_if":
		hintRule = "The user explicitly selected What-If purchase evaluation mode: prefer intent \"what_if\" and populate the \"what_if\" object."
	case "qa":
		hintRule = "The user explicitly selected Q&A mode: prefer intent \"qa\" and do not emit proposed_actions unless explicitly asked to modify data."
	}

	sysPrompt := "You are RedTeaBill's unified AI assistant supporting natural-language multi-turn conversation (used in Web Console and Telegram Bot).\n" +
		hintRule + "\n" +
		"Intents:\n" +
		"- \"qa\": questions about spend, renewals, bills, domains, VPS traffic/CPU/Mem/Disk, cloud/AI balances, electricity tiers/history.\n" +
		"- \"what_if\": user asks whether to buy/subscribe/keep a prospective offer (\"值不值\", \"买不买\", promo post/screenshot). Populate \"what_if\".\n" +
		"- \"entry\": user shares a receipt, payment confirmation, electricity bill, or new subscription to record. Put items in \"proposed_actions\" using create_subscription, create_subscription_and_bill, or add_bill (with \"entry\").\n" +
		"- \"mutate\": user asks to update/pause/retire/renew an existing subscription, add/remove tags, update monthly budget, or toggle/adjust an alert rule. Put items in \"proposed_actions\" using update_subscription, renew_subscription, update_budget, or update_alert_rule.\n" +
		"Strict safety rules:\n" +
		"- You NEVER execute mutations directly. Whenever you emit proposed_actions, briefly explain what will change and tell the user to confirm or save to drafts.\n" +
		"- ONLY cite exact numbers, names, and IDs from the provided JSON context. Never invent IDs or omitted metrics.\n" +
		"- When traffic_collected=false, never interpret used_gb=0 as zero traffic. When usage_only=true or balance_supported=false, never interpret 0 balance as low balance.\n" +
		"- Allowed alert rule_type values: expiry_reminder, cloud_low_balance, ai_low_balance, monthly_budget_exceeded, sync_failure, vps_traffic_high, spend_velocity_spike, power_tier_jump.\n" +
		"- Optionally include \"visual\" (type: bar|line|pie|table, max 12 points/rows) ONLY when comparing vendors/nodes/categories or trends helps clarity.\n" +
		"- For what_if, assign deal_grade (gem|good|meh|pass), peer_comparisons (max 4), and trade_in_plan when retiring an idle node makes sense.\n" +
		"- Allowed suggested_nav pages: dashboard, subscriptions (sub_tab: plans|bills|drafts), calendar, infra (sub_tab: cloud|ai|vps|power|domains), settings (sub_tab: billing|sources|alerts|llm|auth).\n" +
		"- Include \"suggestions\": 2 to 3 short, concrete, actionable follow-up prompts in the same language (<=24 Chinese chars or <=50 English chars each) tailored to what you just answered; never repeat the user's current message.\n" +
		"- " + langDirective + "\n" +
		"- Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"intent":"qa|what_if|entry|mutate","answer":"...","suggestions":["...","..."],"key_metrics":[{"label":"...","value":"..."}],"matched_items":[{"name":"...","detail":"...","amount":"..."}],"suggested_nav":{"page":"subscriptions","sub_tab":"plans","category":"","query":"","label":"..."},"visual":{"type":"bar","title":"...","unit":"CNY","series_name":"...","data":[{"label":"VendorA","value":120}]},"what_if":{"verdict":"buy|caution|skip|replace","deal_grade":"gem|good|meh|pass","headline":"...","summary":"...","candidate":{"name":"...","category":"vps","vendor":"...","amount":25,"currency":"USD","billing_cycle":"annual","custom_cycle_months":12},"overlapping_assets":[{"name":"...","reason":"..."}],"replaceable_candidates":[{"name":"...","reason":"..."}],"peer_comparisons":[{"name":"...","vendor":"...","specs":"2C2G 1T","monthly_cost":0,"util_pct":35,"note":"..."}],"trade_in_plan":{"replace_targets":["..."],"net_monthly_delta":-10,"net_annual_rtb":-30,"latest_cancel_date":"YYYY-MM-DD","summary":"..."},"pros":["..."],"cons":["..."],"suggested_action":"..."},"proposed_actions":[{"type":"update_subscription","summary":"...","target_id":"<exact existing id>","target_name":"...","update_sub":{"status":"paused","auto_renew":false,"add_tags":["tag"]}},{"type":"create_subscription","summary":"...","entry":{"action":"create_subscription","name":"...","category":"vps","vendor":"...","currency":"USD","amount":25,"billing_cycle":"annual","next_renewal_date":"2027-01-15","auto_renew":false,"traffic_quota_gb":1000,"traffic_reset_day":1,"traffic_mode":"both"}},{"type":"renew_subscription","summary":"...","target_id":"<exact existing id>","target_name":"...","renew_sub":{"paid_amount":20,"list_amount":25,"discount_amount":5,"paid_date":"2026-12-29","promo_note":""}},{"type":"update_budget","summary":"...","update_budget":{"monthly_budget":1000,"monthly_budget_currency":"CNY"}},{"type":"update_alert_rule","summary":"...","update_alert_rule":{"rule_type":"vps_traffic_high","enabled":true,"threshold_json":"{\"percent\":80}"}}]}`

	cappedSubs := existing
	if len(cappedSubs) > 100 {
		cappedSubs = cappedSubs[:100]
	}
	cappedHist := history
	if len(cappedHist) > 10 {
		cappedHist = cappedHist[len(cappedHist)-10:]
	}

	var sb strings.Builder
	if len(cappedHist) > 0 {
		sb.WriteString("Recent conversation:\n")
		for _, m := range cappedHist {
			role := "User"
			if m.Role == "assistant" {
				role = "Assistant"
			}
			sb.WriteString(role)
			sb.WriteString(": ")
			c := strings.TrimSpace(m.Content)
			if len([]rune(c)) > 600 {
				c = string([]rune(c)[:600]) + "…"
			}
			sb.WriteString(c)
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}
	if msg == "" {
		msg = "Please analyze the attached screenshot."
	}
	sb.WriteString("Current user message:\n")
	sb.WriteString(msg)
	sb.WriteString("\n\nDisplay currency: ")
	sb.WriteString(qCtx.DisplayCurrency)
	if rtbPriceDisplay > 0 {
		fmt.Fprintf(&sb, " (1 RTB ≈ %.4f %s)", rtbPriceDisplay, qCtx.DisplayCurrency)
	}
	sb.WriteString("\nToday (UTC): ")
	sb.WriteString(qCtx.AsOfDate)
	ctxJSON, _ := json.Marshal(qCtx)
	sb.WriteString("\nLedger context:\n")
	sb.Write(ctxJSON)
	if len(cappedSubs) > 0 {
		subsJSON, _ := json.Marshal(cappedSubs)
		sb.WriteString("\nExisting subscriptions (for target_id matching):\n")
		sb.Write(subsJSON)
	}
	if len(rules) > 0 {
		rulesJSON, _ := json.Marshal(rules)
		sb.WriteString("\nAlert rules:\n")
		sb.Write(rulesJSON)
	}

	rawText, err := completeText(ctx, client, cfg, sysPrompt, sb.String(), images)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayloadWithKeys(rawText, assistantSchemaKeys)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Intent          string           `json:"intent"`
		Answer          string           `json:"answer"`
		KeyMetrics      []QAMetric       `json:"key_metrics"`
		MatchedItems    []QAMatchedItem  `json:"matched_items"`
		SuggestedNav    *QANavHint       `json:"suggested_nav"`
		Visual          *QAVisual        `json:"visual"`
		WhatIf          *WhatIfReport    `json:"what_if"`
		ProposedActions []ProposedAction `json:"proposed_actions"`
		Suggestions     []string         `json:"suggestions"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("decode assistant response: %w", err)
	}

	intent := strings.ToLower(strings.TrimSpace(parsed.Intent))
	switch intent {
	case "qa", "what_if", "entry", "mutate":
	default:
		switch {
		case parsed.WhatIf != nil:
			intent = "what_if"
		case len(parsed.ProposedActions) > 0:
			intent = "mutate"
		default:
			intent = "qa"
		}
	}

	answer := strings.TrimSpace(parsed.Answer)
	if answer == "" && parsed.WhatIf != nil {
		answer = strings.TrimSpace(parsed.WhatIf.Summary)
	}
	if answer == "" {
		return nil, fmt.Errorf("LLM returned an empty assistant answer")
	}

	metrics := make([]QAMetric, 0, len(parsed.KeyMetrics))
	for _, m := range parsed.KeyMetrics {
		lbl, val := strings.TrimSpace(m.Label), strings.TrimSpace(m.Value)
		if lbl != "" && val != "" && len(metrics) < 4 {
			metrics = append(metrics, QAMetric{Label: lbl, Value: val})
		}
	}
	matched := make([]QAMatchedItem, 0, len(parsed.MatchedItems))
	for _, it := range parsed.MatchedItems {
		nm := strings.TrimSpace(it.Name)
		if nm != "" && len(matched) < 8 {
			matched = append(matched, QAMatchedItem{
				Name:   nm,
				Detail: strings.TrimSpace(it.Detail),
				Amount: strings.TrimSpace(it.Amount),
			})
		}
	}

	var nav *QANavHint
	if parsed.SuggestedNav != nil {
		page := strings.ToLower(strings.TrimSpace(parsed.SuggestedNav.Page))
		subTab := strings.ToLower(strings.TrimSpace(parsed.SuggestedNav.SubTab))
		if allowedQAPages[page] {
			if subTab != "" {
				valid := false
				if page == "subscriptions" && subTab == "drafts" {
					valid = true
				} else if validTabs, ok := allowedQASubTabs[page]; ok && validTabs[subTab] {
					valid = true
				}
				if !valid {
					subTab = ""
				}
			}
			lbl := strings.TrimSpace(parsed.SuggestedNav.Label)
			if lbl == "" {
				lbl = page
			}
			nav = &QANavHint{
				Page:     page,
				SubTab:   subTab,
				Category: clampRunes(strings.ToLower(strings.TrimSpace(parsed.SuggestedNav.Category)), 40),
				Query:    clampRunes(strings.TrimSpace(parsed.SuggestedNav.Query), 120),
				Label:    clampRunes(lbl, 80),
			}
		}
	}

	modelName := effectiveModelName(cfg)
	var whatIf *WhatIfReport
	if parsed.WhatIf != nil && strings.TrimSpace(parsed.WhatIf.Candidate.Name) != "" {
		cp := *parsed.WhatIf
		normalizeWhatIfReport(&cp, qCtx.DisplayCurrency, modelName, now)
		whatIf = &cp
	}

	actions := make([]ProposedAction, 0, len(parsed.ProposedActions))
	multiActions := len(parsed.ProposedActions) > 1
	for _, act := range parsed.ProposedActions {
		t := strings.ToLower(strings.TrimSpace(act.Type))
		if !validProposedActionTypes[t] {
			continue
		}
		act.Type = t
		act.Summary = strings.TrimSpace(act.Summary)
		act.TargetID = strings.TrimSpace(act.TargetID)
		act.TargetName = strings.TrimSpace(act.TargetName)
		if act.Entry != nil {
			cp := *act.Entry
			if cp.Action == "" {
				cp.Action = t
			}
			meta := parsedItemMeta{
				rawAction:    cp.Action,
				rawMatchedID: cp.MatchedSubscriptionID,
			}
			matchText, contextText := msg, msg
			if multiActions {
				matchText = ""
				contextText = strings.TrimSpace(cp.Name + " " + cp.Notes + " " + cp.PromoNote)
			}
			reconcileItem(&cp, meta, existing, matchText, contextText, now)
			normalizeParsed(&cp)
			act.Entry = &cp
			if act.TargetID == "" && cp.MatchedSubscriptionID != "" {
				act.TargetID = cp.MatchedSubscriptionID
			}
		}
		if act.RenewSub != nil && act.RenewSub.PaidDate == "" {
			act.RenewSub.PaidDate = now.UTC().Format("2006-01-02")
		}
		if act.UpdateAlertRule != nil {
			act.UpdateAlertRule.RuleType = strings.ToLower(strings.TrimSpace(act.UpdateAlertRule.RuleType))
		}
		actions = append(actions, act)
		if len(actions) >= 10 {
			break
		}
	}

	return &AssistantTurnResult{
		Intent:          intent,
		Answer:          answer,
		KeyMetrics:      metrics,
		MatchedItems:    matched,
		SuggestedNav:    nav,
		Visual:          normalizeQAVisual(parsed.Visual),
		WhatIf:          whatIf,
		ProposedActions: actions,
		Suggestions:     normalizeAssistantSuggestions(parsed.Suggestions, msg),
		Model:           modelName,
		GeneratedAt:     now.UTC().Format(time.RFC3339),
	}, nil
}

func normalizeAssistantSuggestions(raw []string, userMsg string) []string {
	if len(raw) == 0 {
		return nil
	}
	userLower := strings.ToLower(strings.TrimSpace(userMsg))
	seen := make(map[string]bool, 3)
	out := make([]string, 0, 3)
	for _, item := range raw {
		s := strings.ReplaceAll(item, "\r", " ")
		s = strings.ReplaceAll(s, "\n", " ")
		s = strings.TrimSpace(s)
		// Strip common bullet or numbered list prefixes.
		for _, pfx := range []string{"- ", "• ", "* "} {
			if strings.HasPrefix(s, pfx) {
				s = strings.TrimSpace(strings.TrimPrefix(s, pfx))
				break
			}
		}
		if len(s) >= 2 && s[0] >= '0' && s[0] <= '9' {
			rest := s[1:]
			for _, sep := range []string{". ", ") ", "、"} {
				if strings.HasPrefix(rest, sep) {
					s = strings.TrimSpace(strings.TrimPrefix(rest, sep))
					break
				}
			}
		}
		s = clampRunes(s, 60)
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		low := strings.ToLower(s)
		if userLower != "" && low == userLower {
			continue
		}
		if seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, s)
		if len(out) >= 3 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func clampRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}
