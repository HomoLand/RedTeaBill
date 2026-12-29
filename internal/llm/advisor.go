package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

// InsightNameValue is a generic label/amount pair included in the advisor snapshot.
type InsightNameValue struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

// InsightHistoryPoint represents one month of spend normalized to the display currency.
type InsightHistoryPoint struct {
	Month             string  `json:"month"`
	FixedAmount       float64 `json:"fixed_amount"`
	CloudAmount       float64 `json:"cloud_amount"`
	ElectricityAmount float64 `json:"electricity_amount"`
	TotalAmount       float64 `json:"total_amount"`
}

// InsightVPSItem carries strictly non-secret VPS utilization & cost metadata for LLM analysis.
type InsightVPSItem struct {
	Name             string   `json:"name"`
	Vendor           string   `json:"vendor,omitempty"`
	MonthlyCost      float64  `json:"monthly_cost"`
	BillingCycle     string   `json:"billing_cycle,omitempty"`
	UsedGB           float64  `json:"used_gb"`
	QuotaGB          float64  `json:"quota_gb"` // 0 = unlimited
	PercentUsed      float64  `json:"percent_used"`
	TrafficCollected bool     `json:"traffic_collected"`
	TrafficMode      string   `json:"traffic_mode,omitempty"`
	Source           string   `json:"source,omitempty"`
	ResourcesStatus  string   `json:"resources_status,omitempty"`
	CostPerUsedGB    float64  `json:"cost_per_used_gb,omitempty"`
	LowUtilization   bool     `json:"low_utilization"`
	AutoRenew        bool     `json:"auto_renew"`
	DaysUntilRenewal *int     `json:"days_until_renewal,omitempty"`
	CPUAvg7dPct      *float64 `json:"cpu_avg_7d_pct,omitempty"`
	MemAvg7dPct      *float64 `json:"mem_avg_7d_pct,omitempty"`
	DiskUsedPct      *float64 `json:"disk_used_pct,omitempty"`
}

// InsightSubItem carries strictly non-secret subscription metadata for LLM analysis.
type InsightSubItem struct {
	Name             string   `json:"name"`
	Vendor           string   `json:"vendor,omitempty"`
	Category         string   `json:"category"`
	MonthlyCost      float64  `json:"monthly_cost"`
	AnnualCost       float64  `json:"annual_cost"`
	BillingCycle     string   `json:"billing_cycle"`
	Status           string   `json:"status"`
	AutoRenew        bool     `json:"auto_renew"`
	DaysUntilRenewal *int     `json:"days_until_renewal,omitempty"`
	DiscountedActive bool     `json:"discounted_active"`
	CPUAvg7dPct      *float64 `json:"cpu_avg_7d_pct,omitempty"`
	MemAvg7dPct      *float64 `json:"mem_avg_7d_pct,omitempty"`
	DiskUsedPct      *float64 `json:"disk_used_pct,omitempty"`
}

// InsightCloudItem summarizes a cloud account without credentials or raw IDs.
type InsightCloudItem struct {
	Provider      string             `json:"provider"`
	AccountName   string             `json:"account_name"`
	Currency      string             `json:"currency"`
	CashBalance   float64            `json:"cash_balance"`
	CreditBalance float64            `json:"credit_balance"`
	MTDSpend      float64            `json:"mtd_spend"`
	TopServices   []InsightNameValue `json:"top_services,omitempty"`
}

// InsightAIItem summarizes an AI API account without keys or raw IDs.
type InsightAIItem struct {
	Provider         string  `json:"provider"`
	AccountName      string  `json:"account_name"`
	Currency         string  `json:"currency"`
	RemainingBalance float64 `json:"remaining_balance"`
	TotalUsage       float64 `json:"total_usage"`
}

// InsightPowerSummary summarizes homelab electricity usage and tier proximity.
type InsightPowerSummary struct {
	KWh30d         float64 `json:"kwh_30d"`
	Cost30d        float64 `json:"cost_30d"`
	Source         string  `json:"source"`
	TariffMode     string  `json:"tariff_mode,omitempty"`
	TierCycle      string  `json:"tier_cycle,omitempty"`
	PriorYTDKWh    float64 `json:"prior_ytd_kwh,omitempty"`
	NextTierCapKWh float64 `json:"next_tier_cap_kwh,omitempty"`
}

// InsightRenewalItem summarizes an upcoming renewal event in the FinOps snapshot.
type InsightRenewalItem struct {
	Name      string  `json:"name"`
	Vendor    string  `json:"vendor,omitempty"`
	Category  string  `json:"category"`
	Date      string  `json:"date"`
	DaysUntil int     `json:"days_until"`
	Amount    float64 `json:"amount"`
	Currency  string  `json:"currency"`
	AutoRenew bool    `json:"auto_renew"`
}

// InsightsSnapshot contains strictly sanitized, non-secret FinOps metrics sent to the LLM.
type InsightsSnapshot struct {
	AsOfDate            string                `json:"as_of_date"`
	DisplayCurrency     string                `json:"display_currency"`
	IncludedScopes      []string              `json:"included_scopes,omitempty"`
	TotalMonthly        float64               `json:"total_monthly,omitempty"`
	FixedMonthly        float64               `json:"fixed_monthly,omitempty"`
	CloudMTD            float64               `json:"cloud_mtd,omitempty"`
	Electricity30dCost  float64               `json:"electricity_30d_cost,omitempty"`
	MonthlyBudget       float64               `json:"monthly_budget,omitempty"`
	BudgetUsedPct       float64               `json:"budget_used_pct,omitempty"`
	MoMPct              float64               `json:"mom_pct,omitempty"`
	CategoryShare       []InsightNameValue    `json:"category_share,omitempty"`
	TopVendors          []InsightNameValue    `json:"top_vendors,omitempty"`
	MonthlyHistory      []InsightHistoryPoint `json:"monthly_history,omitempty"`
	UpcomingRenewals    []InsightRenewalItem  `json:"upcoming_renewals,omitempty"`
	VPSTraffic          []InsightVPSItem      `json:"vps_traffic,omitempty"`
	Subscriptions       []InsightSubItem      `json:"subscriptions,omitempty"`
	CloudAccounts       []InsightCloudItem    `json:"cloud_accounts,omitempty"`
	AIAccounts          []InsightAIItem       `json:"ai_accounts,omitempty"`
	Electricity         *InsightPowerSummary  `json:"electricity,omitempty"`
	RecentDiscountSaved float64               `json:"recent_discount_saved,omitempty"`
}

// CostInsightItem is a single actionable recommendation returned by the LLM advisor.
type CostInsightItem struct {
	ID                     string   `json:"id"`
	Severity               string   `json:"severity"` // high | medium | low
	Category               string   `json:"category"` // low_utilization | renewal_optimization | redundancy | cost_anomaly | power_efficiency | credit_management
	Title                  string   `json:"title"`
	Summary                string   `json:"summary"`
	Evidence               string   `json:"evidence"`
	Action                 string   `json:"action"`
	EstimatedMonthlySaving float64  `json:"estimated_monthly_saving"`
	RelatedTargets         []string `json:"related_targets,omitempty"`
}

// CostInsightsReport is the normalized report persisted and rendered on the Dashboard.
type CostInsightsReport struct {
	Summary                string            `json:"summary"`
	HealthScore            int               `json:"health_score"` // 0-100
	PotentialMonthlySaving float64           `json:"potential_monthly_saving"`
	Currency               string            `json:"currency"`
	Highlights             []string          `json:"highlights,omitempty"`
	Recommendations        []CostInsightItem `json:"recommendations"`
	GeneratedAt            string            `json:"generated_at"`
	Model                  string            `json:"model"`
	Language               string            `json:"language"`
}

var insightSchemaKeys = []string{"recommendations", "health_score", "summary"}

var validInsightSeverities = map[string]bool{
	"high":   true,
	"medium": true,
	"low":    true,
}

var validInsightCategories = map[string]bool{
	"low_utilization":      true,
	"renewal_optimization": true,
	"redundancy":           true,
	"cost_anomaly":         true,
	"power_efficiency":     true,
	"credit_management":    true,
}

func insightSeverityRank(s string) int {
	switch s {
	case "high":
		return 0
	case "medium":
		return 1
	default:
		return 2
	}
}

// GenerateCostInsights analyzes a sanitized FinOps snapshot with the configured LLM and returns
// structured low-utilization and cost-optimization recommendations.
func GenerateCostInsights(ctx context.Context, client *http.Client, cfg Config, snap InsightsSnapshot, lang string, now time.Time) (*CostInsightsReport, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is disabled or missing API key; configure it in Settings -> AI Assistant")
	}
	normLang := "en"
	langDirective := "Write all natural-language text (summary, highlights, title, summary, evidence, action) in concise, practical English."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		normLang = "zh"
		langDirective = "请使用简洁、务实的中文撰写所有自然语言字段（summary、highlights、title、evidence、action）。"
	}

	if snap.AsOfDate == "" {
		snap.AsOfDate = now.UTC().Format("2006-01-02")
	}
	if strings.TrimSpace(snap.DisplayCurrency) == "" {
		snap.DisplayCurrency = "CNY"
	}

	scopeSet := map[string]bool{}
	for _, sc := range snap.IncludedScopes {
		scopeSet[strings.ToLower(strings.TrimSpace(sc))] = true
	}
	allScopes := len(scopeSet) == 0
	var focusParts []string
	if allScopes || scopeSet["vps"] {
		focusParts = append(focusParts, "low-utilization or idle VPS/compute nodes (combine network traffic used/quota/percent_used with Prometheus 7d average cpu_avg_7d_pct, 7d average mem_avg_7d_pct, and disk_used_pct when present — do NOT mark a low-traffic compute/DB/homelab node as idle if CPU, memory, or disk utilization is healthy; do NOT mark a high-traffic proxy/relay node as idle solely because CPU/RAM is low, though oversized compute/RAM tiers may be noted; flag truly idle nodes with low traffic AND low CPU/Mem/Disk for downsizing or consolidation, and warn on tight capacity such as Disk >= 85% or Mem >= 85% instead of advising downgrades)")
	}
	if allScopes || scopeSet["subscriptions"] {
		focusParts = append(focusParts, "redundant or overlapping subscriptions/services, upcoming renewals, auto-renew risks, billing-cycle savings opportunities, and spend trend vs history")
	}
	if allScopes || scopeSet["cloud"] {
		focusParts = append(focusParts, "cloud account cash/credit balances, idle vouchers, top services, and MTD spend anomalies")
	}
	if allScopes || scopeSet["ai"] {
		focusParts = append(focusParts, "AI model provider remaining credit balances and cumulative usage")
	}
	if allScopes || scopeSet["electricity"] {
		focusParts = append(focusParts, "homelab electricity efficiency and tiered-tariff threshold proximity")
	}
	var numberedFocus strings.Builder
	for i, part := range focusParts {
		if i > 0 {
			numberedFocus.WriteString(", ")
		}
		fmt.Fprintf(&numberedFocus, "(%d) %s", i+1, part)
	}
	scopeRule := ""
	if !allScopes {
		scopeRule = "- ONLY analyze the scopes present in included_scopes; do not mention, speculate on, or ask about excluded categories.\n"
	}
	vpsTrafficRule := ""
	if allScopes || scopeSet["vps"] {
		vpsTrafficRule = "- For VPS entries, when traffic_collected is false, traffic telemetry was NOT collected — NEVER interpret used_gb: 0 or percent_used: 0 as zero traffic or an idle node.\n"
	}

	sysPrompt := "You are a sharp personal & homelab FinOps cost optimization advisor. " +
		"Analyze the provided JSON telemetry snapshot and produce actionable recommendations covering: " +
		numberedFocus.String() + ". " +
		"Strict rules:\n" +
		scopeRule +
		vpsTrafficRule +
		"- ONLY cite numbers, names, and facts present in the JSON snapshot; never invent resources, prices, or omitted CPU/Mem/Disk metrics.\n" +
		"- All estimated_monthly_saving and potential_monthly_saving amounts MUST be expressed in " + snap.DisplayCurrency + " (numeric, >= 0, conservative).\n" +
		"- " + langDirective + "\n" +
		"- Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block containing ONLY one JSON object matching:\n" +
		`{"summary":"...","health_score":82,"potential_monthly_saving":0,"highlights":["..."],"recommendations":[{"severity":"high|medium|low","category":"low_utilization|renewal_optimization|redundancy|cost_anomaly|power_efficiency|credit_management","title":"...","summary":"...","evidence":"...","action":"...","estimated_monthly_saving":0,"related_targets":["..."]}]}`

	snapJSON, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("marshal insights snapshot: %w", err)
	}
	userText := "FinOps snapshot (" + snap.DisplayCurrency + ", as of " + snap.AsOfDate + "):\n" + string(snapJSON)

	rawText, err := completeText(ctx, client, cfg, sysPrompt, userText, nil)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayloadWithKeys(rawText, insightSchemaKeys)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Summary                string            `json:"summary"`
		HealthScore            float64           `json:"health_score"`
		PotentialMonthlySaving float64           `json:"potential_monthly_saving"`
		Highlights             []string          `json:"highlights"`
		Recommendations        []CostInsightItem `json:"recommendations"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("decode insights report: %w", err)
	}

	score := int(math.Round(parsed.HealthScore))
	if math.IsNaN(parsed.HealthScore) || math.IsInf(parsed.HealthScore, 0) {
		score = 0
	}
	if score < 0 {
		score = 0
	} else if score > 100 {
		score = 100
	}

	highlights := make([]string, 0, len(parsed.Highlights))
	for _, h := range parsed.Highlights {
		if t := strings.TrimSpace(h); t != "" && len(highlights) < 5 {
			highlights = append(highlights, t)
		}
	}

	recs := make([]CostInsightItem, 0, len(parsed.Recommendations))
	var sumSaving float64
	for _, item := range parsed.Recommendations {
		item.Title = strings.TrimSpace(item.Title)
		item.Summary = strings.TrimSpace(item.Summary)
		item.Evidence = strings.TrimSpace(item.Evidence)
		item.Action = strings.TrimSpace(item.Action)
		if item.Title == "" && item.Summary == "" && item.Action == "" {
			continue
		}
		item.Severity = strings.ToLower(strings.TrimSpace(item.Severity))
		if !validInsightSeverities[item.Severity] {
			item.Severity = "medium"
		}
		item.Category = strings.ToLower(strings.TrimSpace(item.Category))
		if !validInsightCategories[item.Category] {
			item.Category = "cost_anomaly"
		}
		if math.IsNaN(item.EstimatedMonthlySaving) || math.IsInf(item.EstimatedMonthlySaving, 0) || item.EstimatedMonthlySaving < 0 {
			item.EstimatedMonthlySaving = 0
		} else {
			item.EstimatedMonthlySaving = round2(item.EstimatedMonthlySaving)
		}
		sumSaving += item.EstimatedMonthlySaving

		targets := make([]string, 0, len(item.RelatedTargets))
		for _, rt := range item.RelatedTargets {
			if t := strings.TrimSpace(rt); t != "" && len(targets) < 6 {
				targets = append(targets, t)
			}
		}
		item.RelatedTargets = targets
		recs = append(recs, item)
	}

	sort.SliceStable(recs, func(i, j int) bool {
		ri, rj := insightSeverityRank(recs[i].Severity), insightSeverityRank(recs[j].Severity)
		if ri != rj {
			return ri < rj
		}
		return recs[i].EstimatedMonthlySaving > recs[j].EstimatedMonthlySaving
	})
	if len(recs) > 10 {
		recs = recs[:10]
	}
	for i := range recs {
		recs[i].ID = fmt.Sprintf("rec-%d", i+1)
	}

	potential := parsed.PotentialMonthlySaving
	if math.IsNaN(potential) || math.IsInf(potential, 0) || potential < 0 {
		potential = 0
	}
	if potential == 0 && sumSaving > 0 {
		potential = sumSaving
	}

	return &CostInsightsReport{
		Summary:                strings.TrimSpace(parsed.Summary),
		HealthScore:            score,
		PotentialMonthlySaving: round2(potential),
		Currency:               snap.DisplayCurrency,
		Highlights:             highlights,
		Recommendations:        recs,
		GeneratedAt:            now.UTC().Format(time.RFC3339),
		Model:                  effectiveModelName(cfg),
		Language:               normLang,
	}, nil
}
