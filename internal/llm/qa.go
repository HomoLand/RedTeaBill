package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// QAMetric is a key pre-computed figure highlighted in an AI ledger answer.
type QAMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// QAMatchedItem is a concrete subscription, bill, domain, or VPS referenced by the answer.
type QAMatchedItem struct {
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
	Amount string `json:"amount,omitempty"`
}

// QANavHint links the user straight to the relevant page/section inside RedTeaBill.
type QANavHint struct {
	Page     string `json:"page"` // dashboard | subscriptions | calendar | infra | settings
	SubTab   string `json:"sub_tab,omitempty"`
	Category string `json:"category,omitempty"`
	Query    string `json:"query,omitempty"`
	Label    string `json:"label"`
}

// QAUpcomingItem is a scheduled renewal or domain expiry within the next 90 days.
type QAUpcomingItem struct {
	Name      string  `json:"name"`
	Kind      string  `json:"kind"` // subscription | domain
	Category  string  `json:"category"`
	Vendor    string  `json:"vendor,omitempty"`
	Date      string  `json:"date"`
	DaysUntil int     `json:"days_until"`
	Amount    float64 `json:"amount,omitempty"`
	Currency  string  `json:"currency,omitempty"`
	AutoRenew bool    `json:"auto_renew"`
}

// QASubItem is a sanitized subscription record for ledger Q&A.
type QASubItem struct {
	Name                  string   `json:"name"`
	Vendor                string   `json:"vendor,omitempty"`
	Category              string   `json:"category"`
	BillingType           string   `json:"billing_type,omitempty"`
	BillingCycle          string   `json:"billing_cycle"`
	CustomCycleMonths     int      `json:"custom_cycle_months,omitempty"`
	Amount                float64  `json:"amount"`
	Currency              string   `json:"currency"`
	MonthlyDisplay        float64  `json:"monthly_display"`
	RegularMonthlyDisplay float64  `json:"regular_monthly_display,omitempty"`
	DiscountedActive      bool     `json:"discounted_active,omitempty"`
	NextRenewalDate       string   `json:"next_renewal_date,omitempty"`
	Status                string   `json:"status"`
	AutoRenew             bool     `json:"auto_renew"`
	Tags                  []string `json:"tags,omitempty"`
	TrafficQuotaGB        float64  `json:"traffic_quota_gb,omitempty"`
	TrafficResetDay       int      `json:"traffic_reset_day,omitempty"`
	TrafficMode           string   `json:"traffic_mode,omitempty"`
}

// QABillItem is a sanitized recent bill record for ledger Q&A.
type QABillItem struct {
	Title          string  `json:"title"`
	Vendor         string  `json:"vendor,omitempty"`
	Category       string  `json:"category"`
	PaidDate       string  `json:"paid_date"`
	PeriodStart    string  `json:"period_start,omitempty"`
	PeriodEnd      string  `json:"period_end,omitempty"`
	ListAmount     float64 `json:"list_amount,omitempty"`
	PaidAmount     float64 `json:"paid_amount"`
	DiscountAmount float64 `json:"discount_amount,omitempty"`
	Currency       string  `json:"currency"`
	DisplayAmount  float64 `json:"display_amount"`
	PromoNote      string  `json:"promo_note,omitempty"`
	UsageKWh       float64 `json:"usage_kwh,omitempty"`
}

// QADomainItem is a sanitized domain expiry record for ledger Q&A.
type QADomainItem struct {
	Domain     string   `json:"domain"`
	Registrar  string   `json:"registrar,omitempty"`
	ExpiresAt  string   `json:"expires_at"`
	DaysUntil  *int     `json:"days_until,omitempty"`
	AutoRenew  bool     `json:"auto_renew"`
	SourceType string   `json:"source_type,omitempty"`
	Status     []string `json:"status,omitempty"`
	SyncedAt   string   `json:"synced_at,omitempty"`
}

// QAYearBillsSummary holds exact Go-computed annual totals for bills.
type QAYearBillsSummary struct {
	Year            int                `json:"year"`
	TotalPaid       float64            `json:"total_paid"`
	TotalDiscount   float64            `json:"total_discount"`
	BillCount       int                `json:"bill_count"`
	ByCategory      []InsightNameValue `json:"by_category,omitempty"`
	ByVendor        []InsightNameValue `json:"by_vendor,omitempty"`
	ByMonth         []InsightNameValue `json:"by_month,omitempty"`
}

// LedgerQAContext carries strictly sanitized, pre-aggregated exact totals for natural-language Q&A.
type LedgerQAContext struct {
	AsOfDate              string                `json:"as_of_date"`
	DisplayCurrency       string                `json:"display_currency"`
	AccountingCurrency    string                `json:"accounting_currency,omitempty"`
	IncludedScopes        []string              `json:"included_scopes,omitempty"`
	TotalMonthly          float64               `json:"total_monthly,omitempty"`
	FixedMonthly          float64               `json:"fixed_monthly,omitempty"`
	CloudMTD              float64               `json:"cloud_mtd,omitempty"`
	Electricity30dCost    float64               `json:"electricity_30d_cost,omitempty"`
	ElectricityAnnual     float64               `json:"electricity_annual,omitempty"`
	OneOffMonthly         float64               `json:"one_off_monthly,omitempty"`
	MonthlyBudget         float64               `json:"monthly_budget,omitempty"`
	MonthlyBudgetNative   float64               `json:"monthly_budget_native,omitempty"`
	MonthlyBudgetCurrency string                `json:"monthly_budget_currency,omitempty"`
	BudgetUsedPct         float64               `json:"budget_used_pct,omitempty"`
	MoMPct                float64               `json:"mom_pct,omitempty"`
	MonthActualPaid       float64               `json:"month_actual_paid,omitempty"`
	MonthPendingEstimate  float64               `json:"month_pending_estimate,omitempty"`
	TrafficSourceMode     string                `json:"traffic_source_mode,omitempty"`
	MonthlyHistory        []InsightHistoryPoint `json:"monthly_history,omitempty"`
	YTD                   *QAYearBillsSummary   `json:"ytd_bills,omitempty"`
	PrevYear              *QAYearBillsSummary   `json:"prev_year_bills,omitempty"`
	Upcoming90d           []QAUpcomingItem      `json:"upcoming_90d,omitempty"`
	Subscriptions         []QASubItem           `json:"subscriptions,omitempty"`
	RecentBills           []QABillItem          `json:"recent_bills,omitempty"`
	Domains               []QADomainItem        `json:"domains,omitempty"`
	VPSTraffic            []InsightVPSItem      `json:"vps_traffic,omitempty"`
	CloudAccounts         []InsightCloudItem    `json:"cloud_accounts,omitempty"`
	AIAccounts            []InsightAIItem       `json:"ai_accounts,omitempty"`
	Electricity           *InsightPowerSummary  `json:"electricity,omitempty"`
}

// QAVisualPoint represents one numeric data point inside an inline chart visual.
type QAVisualPoint struct {
	Label  string   `json:"label"`
	Value  float64  `json:"value"`
	Value2 *float64 `json:"value2,omitempty"`
}

// QAVisual represents an optional structured mini-chart or table rendered inside an assistant reply.
type QAVisual struct {
	Type        string          `json:"type"` // bar | line | pie | table
	Title       string          `json:"title,omitempty"`
	Unit        string          `json:"unit,omitempty"`
	SeriesName  string          `json:"series_name,omitempty"`
	Series2Name string          `json:"series2_name,omitempty"`
	Columns     []string        `json:"columns,omitempty"`
	Rows        [][]string      `json:"rows,omitempty"`
	Data        []QAVisualPoint `json:"data,omitempty"`
}

func normalizeQAVisual(v *QAVisual) *QAVisual {
	if v == nil {
		return nil
	}
	typ := strings.ToLower(strings.TrimSpace(v.Type))
	switch typ {
	case "bar", "line", "pie":
		out := make([]QAVisualPoint, 0, min(len(v.Data), 12))
		for _, pt := range v.Data {
			lbl := strings.TrimSpace(pt.Label)
			if lbl == "" || math.IsNaN(pt.Value) || math.IsInf(pt.Value, 0) {
				continue
			}
			var v2 *float64
			if pt.Value2 != nil && !math.IsNaN(*pt.Value2) && !math.IsInf(*pt.Value2, 0) {
				val := round2(*pt.Value2)
				v2 = &val
			}
			out = append(out, QAVisualPoint{
				Label:  lbl,
				Value:  round2(pt.Value),
				Value2: v2,
			})
			if len(out) >= 12 {
				break
			}
		}
		if len(out) == 0 {
			return nil
		}
		return &QAVisual{
			Type:        typ,
			Title:       strings.TrimSpace(v.Title),
			Unit:        strings.TrimSpace(v.Unit),
			SeriesName:  strings.TrimSpace(v.SeriesName),
			Series2Name: strings.TrimSpace(v.Series2Name),
			Data:        out,
		}
	case "table":
		cols := capStrings(v.Columns, 5)
		if len(cols) == 0 {
			return nil
		}
		rows := make([][]string, 0, min(len(v.Rows), 12))
		for _, r := range v.Rows {
			if len(r) == 0 {
				continue
			}
			row := make([]string, len(cols))
			for i := 0; i < len(cols) && i < len(r); i++ {
				row[i] = strings.TrimSpace(r[i])
			}
			rows = append(rows, row)
			if len(rows) >= 12 {
				break
			}
		}
		if len(rows) == 0 {
			return nil
		}
		return &QAVisual{
			Type:    "table",
			Title:   strings.TrimSpace(v.Title),
			Columns: cols,
			Rows:    rows,
		}
	default:
		return nil
	}
}

// LedgerQAResult is the structured answer returned by AI Ledger Q&A.
type LedgerQAResult struct {
	Answer       string          `json:"answer"`
	KeyMetrics   []QAMetric      `json:"key_metrics,omitempty"`
	MatchedItems []QAMatchedItem `json:"matched_items,omitempty"`
	SuggestedNav *QANavHint      `json:"suggested_nav,omitempty"`
	Visual       *QAVisual       `json:"visual,omitempty"`
	Model        string          `json:"model"`
	GeneratedAt  string          `json:"generated_at"`
}

var qaSchemaKeys = []string{"answer"}

var allowedQAPages = map[string]bool{
	"dashboard":     true,
	"subscriptions": true,
	"calendar":      true,
	"infra":         true,
	"settings":      true,
}

var allowedQASubTabs = map[string]map[string]bool{
	"subscriptions": {"plans": true, "bills": true},
	"infra":         {"cloud": true, "ai": true, "vps": true, "power": true, "domains": true},
	"settings":      {"billing": true, "sources": true, "alerts": true, "llm": true, "auth": true},
}

// AnswerLedgerQuestion answers a natural-language question strictly from pre-computed ledger facts.
func AnswerLedgerQuestion(ctx context.Context, client *http.Client, cfg Config, qCtx LedgerQAContext, question, lang string, now time.Time) (*LedgerQAResult, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	q := strings.TrimSpace(question)
	if q == "" {
		return nil, fmt.Errorf("question is required")
	}
	if qCtx.AsOfDate == "" {
		qCtx.AsOfDate = now.UTC().Format("2006-01-02")
	}
	if strings.TrimSpace(qCtx.DisplayCurrency) == "" {
		qCtx.DisplayCurrency = "CNY"
	}

	langDirective := "Respond in concise, accurate English."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		langDirective = "请使用简洁、准确的中文回答。"
	}

	sysPrompt := "You are the RedTeaBill ledger Q&A assistant. Answer the user's question STRICTLY using the exact pre-computed figures and items in the provided JSON context.\n" +
		"Strict rules:\n" +
		"- Prefer pre-aggregated totals (ytd_bills, prev_year_bills, by_category, by_vendor, by_month, monthly_history) instead of doing mental arithmetic over partial lists.\n" +
		"- Never invent amounts, resources, dates, or categories missing from the JSON. If the requested scope is excluded or data is unavailable, clearly state so.\n" +
		"- When answering electricity questions, use electricity tariff_mode, tier_cycle, tiers, current_breakdown, current_ytd_total_kwh, remaining_to_next_tier_kwh, next_tier_rate, and electricity.recent_bills/ytd_usage_kwh/prev_year_usage_kwh.\n" +
		"- Use cloud_accounts (top_services, credits_applied, balance_supported), ai_accounts (usage_only), and vps_traffic (period_start/period_end, monthly_cost, tags) accurately — never treat balance_supported=false or usage_only=true as zero balance.\n" +
		"- When vps_traffic has traffic_collected=false, never interpret used_gb=0 as zero traffic.\n" +
		"- Populate suggested_nav only when helpful using page in [dashboard, subscriptions, calendar, infra, settings] and valid sub_tab (subscriptions: plans|bills; infra: cloud|ai|vps|power|domains; settings: billing|sources|alerts|llm|auth).\n" +
		"- Keep key_metrics to at most 4 items and matched_items to at most 8 items.\n" +
		"- Optionally include \"visual\" (type: bar|line|pie|table, max 12 data points or rows) ONLY when comparing vendors/nodes/categories or showing a trend makes the answer much clearer.\n" +
		"- " + langDirective + "\n" +
		"- Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"answer":"...","key_metrics":[{"label":"...","value":"..."}],"matched_items":[{"name":"...","detail":"...","amount":"..."}],"suggested_nav":{"page":"subscriptions","sub_tab":"bills","category":"domain","query":"","label":"..."},"visual":{"type":"bar","title":"...","unit":"CNY","series_name":"...","data":[{"label":"VendorA","value":120}]}}`

	ctxJSON, err := json.Marshal(qCtx)
	if err != nil {
		return nil, fmt.Errorf("marshal QA context: %w", err)
	}
	userText := fmt.Sprintf("Question: %s\n\nLedger context (%s, as of %s):\n%s", q, qCtx.DisplayCurrency, qCtx.AsOfDate, string(ctxJSON))

	rawText, err := completeText(ctx, client, cfg, sysPrompt, userText, nil)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayloadWithKeys(rawText, qaSchemaKeys)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Answer       string          `json:"answer"`
		KeyMetrics   []QAMetric      `json:"key_metrics"`
		MatchedItems []QAMatchedItem `json:"matched_items"`
		SuggestedNav *QANavHint      `json:"suggested_nav"`
		Visual       *QAVisual       `json:"visual"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("decode QA response: %w", err)
	}
	answer := strings.TrimSpace(parsed.Answer)
	if answer == "" {
		return nil, fmt.Errorf("LLM returned an empty answer")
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
				if validTabs, ok := allowedQASubTabs[page]; !ok || !validTabs[subTab] {
					subTab = ""
				}
			}
			lbl := strings.TrimSpace(parsed.SuggestedNav.Label)
			if lbl == "" {
				lbl = page
			}
			cat := strings.ToLower(strings.TrimSpace(parsed.SuggestedNav.Category))
			if len([]rune(cat)) > 40 {
				cat = string([]rune(cat)[:40])
			}
			query := strings.TrimSpace(parsed.SuggestedNav.Query)
			if len([]rune(query)) > 120 {
				query = string([]rune(query)[:120])
			}
			if len([]rune(lbl)) > 80 {
				lbl = string([]rune(lbl)[:80])
			}
			nav = &QANavHint{
				Page:     page,
				SubTab:   subTab,
				Category: cat,
				Query:    query,
				Label:    lbl,
			}
		}
	}

	return &LedgerQAResult{
		Answer:       answer,
		KeyMetrics:   metrics,
		MatchedItems: matched,
		SuggestedNav: nav,
		Visual:       normalizeQAVisual(parsed.Visual),
		Model:        effectiveModelName(cfg),
		GeneratedAt:  now.UTC().Format(time.RFC3339),
	}, nil
}
