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

// RenewalBillFact carries strictly non-secret historical payment facts for one subscription.
type RenewalBillFact struct {
	PaidDate       string  `json:"paid_date"`
	PeriodStart    string  `json:"period_start,omitempty"`
	PeriodEnd      string  `json:"period_end,omitempty"`
	ListAmount     float64 `json:"list_amount"`
	DiscountAmount float64 `json:"discount_amount"`
	PaidAmount     float64 `json:"paid_amount"`
	Currency       string  `json:"currency"`
	BaseAmount     float64 `json:"base_amount,omitempty"`
	BaseCurrency   string  `json:"base_currency,omitempty"`
	PromoNote      string  `json:"promo_note,omitempty"`
}

// RenewalVPSUsage summarizes optional VPS traffic and Prometheus node telemetry.
type RenewalVPSUsage struct {
	TrafficCollected  bool     `json:"traffic_collected"`
	UsedGB            float64  `json:"used_gb"`
	QuotaGB           float64  `json:"quota_gb"`
	PercentUsed       float64  `json:"percent_used"`
	TrafficMode       string   `json:"traffic_mode,omitempty"`
	Provider          string   `json:"provider,omitempty"`
	Source            string   `json:"source,omitempty"`
	PeriodStart       string   `json:"period_start,omitempty"`
	PeriodEnd         string   `json:"period_end,omitempty"`
	ResetDay          int      `json:"reset_day,omitempty"`
	TrafficSyncedAt   string   `json:"traffic_synced_at,omitempty"`
	ResourcesStatus   string   `json:"resources_status,omitempty"`
	ResourcesSyncedAt string   `json:"resources_synced_at,omitempty"`
	CPUAvg7dPct       *float64 `json:"cpu_avg_7d_pct,omitempty"`
	MemAvg7dPct       *float64 `json:"mem_avg_7d_pct,omitempty"`
	DiskUsedPct       *float64 `json:"disk_used_pct,omitempty"`
	CPUCores          *float64 `json:"cpu_cores,omitempty"`
	MemTotalGB        *float64 `json:"mem_total_gb,omitempty"`
	DiskTotalGB       *float64 `json:"disk_total_gb,omitempty"`
}

// RenewalNodeResources carries cached Prometheus CPU/Mem/Disk metrics for non-VPS compute/hardware subscriptions.
type RenewalNodeResources struct {
	ResourcesStatus string   `json:"resources_status,omitempty"`
	CPUAvg7dPct     *float64 `json:"cpu_avg_7d_pct,omitempty"`
	MemAvg7dPct     *float64 `json:"mem_avg_7d_pct,omitempty"`
	DiskUsedPct     *float64 `json:"disk_used_pct,omitempty"`
	CPUCores        *float64 `json:"cpu_cores,omitempty"`
	MemTotalGB      *float64 `json:"mem_total_gb,omitempty"`
	DiskTotalGB     *float64 `json:"disk_total_gb,omitempty"`
	SyncedAt        string   `json:"synced_at,omitempty"`
}

// RenewalDomainInfo carries non-secret registrar/RDAP status for a domain subscription.
type RenewalDomainInfo struct {
	Domain     string   `json:"domain"`
	Registrar  string   `json:"registrar,omitempty"`
	ExpiresAt  string   `json:"expires_at"`
	SourceType string   `json:"source_type,omitempty"`
	Status     []string `json:"status,omitempty"`
	AutoRenew  bool     `json:"auto_renew"`
}

// RenewalPeerItem summarizes another active subscription in the same category for redundancy checks.
type RenewalPeerItem struct {
	Name         string   `json:"name"`
	Vendor       string   `json:"vendor,omitempty"`
	BillingCycle string   `json:"billing_cycle"`
	MonthlyCost  float64  `json:"monthly_cost"`
	AutoRenew    bool     `json:"auto_renew"`
	Tags         []string `json:"tags,omitempty"`
}

// RenewalDossier is the sanitized single-subscription context sent for a renewal decision check.
type RenewalDossier struct {
	AsOfDate            string                `json:"as_of_date"`
	Currency            string                `json:"currency"`
	NativeCurrency      string                `json:"native_currency,omitempty"`
	Name                string                `json:"name"`
	Vendor              string                `json:"vendor,omitempty"`
	Category            string                `json:"category"`
	BillingType         string                `json:"billing_type,omitempty"`
	BillingCycle        string                `json:"billing_cycle"`
	CustomCycleMonths   int                   `json:"custom_cycle_months,omitempty"`
	Status              string                `json:"status,omitempty"`
	Amount              float64               `json:"amount"`
	MonthlyCost         float64               `json:"monthly_cost"`
	AnnualCost          float64               `json:"annual_cost"`
	NextRenewalDate     string                `json:"next_renewal_date,omitempty"`
	DaysUntilRenewal    *int                  `json:"days_until_renewal,omitempty"`
	AutoRenew           bool                  `json:"auto_renew"`
	Tags                []string              `json:"tags,omitempty"`
	TrafficQuotaGB      float64               `json:"traffic_quota_gb,omitempty"`
	TrafficResetDay     int                   `json:"traffic_reset_day,omitempty"`
	TrafficMode         string                `json:"traffic_mode,omitempty"`
	MonthlyBudget       float64               `json:"monthly_budget,omitempty"`
	CurrentMonthlyTotal float64               `json:"current_monthly_total,omitempty"`
	RecentBills         []RenewalBillFact     `json:"recent_bills,omitempty"`
	VPSUsage            *RenewalVPSUsage      `json:"vps_usage,omitempty"`
	NodeResources       *RenewalNodeResources `json:"node_resources,omitempty"`
	DomainInfo          *RenewalDomainInfo    `json:"domain_info,omitempty"`
	PeerCountSameCat    int                   `json:"peer_count_same_category,omitempty"`
	PeersSameCat        []RenewalPeerItem     `json:"peers_same_category,omitempty"`
}

// RenewalAdvice is a structured keep/downgrade/cancel/review recommendation for one subscription.
type RenewalAdvice struct {
	Verdict               string   `json:"verdict"` // renew | downgrade | cancel | review
	Headline              string   `json:"headline"`
	Summary               string   `json:"summary"`
	Reasons               []string `json:"reasons,omitempty"`
	SuggestedAction       string   `json:"suggested_action"`
	EstimatedAnnualSaving float64  `json:"estimated_annual_saving"`
	Currency              string   `json:"currency"`
	Model                 string   `json:"model"`
}

var renewalAdviceSchemaKeys = []string{"verdict", "headline", "summary"}

var validRenewalVerdicts = map[string]bool{
	"renew":     true,
	"downgrade": true,
	"cancel":    true,
	"review":    true,
}

// GenerateRenewalAdvice evaluates a single subscription before renewal using billing history
// and optional VPS/Prometheus utilization telemetry.
func GenerateRenewalAdvice(ctx context.Context, client *http.Client, cfg Config, dossier RenewalDossier, lang string, now time.Time) (*RenewalAdvice, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	if dossier.AsOfDate == "" {
		dossier.AsOfDate = now.UTC().Format("2006-01-02")
	}
	if strings.TrimSpace(dossier.Currency) == "" {
		dossier.Currency = "CNY"
	}
	langDirective := "Write headline, summary, reasons, and suggested_action in concise, practical English."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		langDirective = "请用简洁、务实的中文撰写 headline、summary、reasons 和 suggested_action。"
	}

	sysPrompt := "You are a sharp personal & homelab FinOps renewal advisor. " +
		"Evaluate this single subscription ahead of renewal using its pricing, recent payment discounts, and optional VPS/compute telemetry.\n" +
		"Strict rules:\n" +
		"- ONLY cite numbers and facts present in the JSON dossier; never invent omitted CPU/Mem/Disk metrics or historical prices.\n" +
		"- amount is in native_currency (if present); monthly_cost, annual_cost, monthly_budget, current_monthly_total, and estimated_annual_saving are in currency.\n" +
		"- When vps_usage.traffic_collected is false, traffic telemetry was NOT collected — NEVER treat used_gb: 0 or percent_used: 0 as idle.\n" +
		"- Consider tags, peers_same_category (for redundancy/overlap), vps_usage billing cycle window (period_start/period_end), node_resources (including capacity specs cpu_cores / mem_total_gb / disk_total_gb when present to judge price-performance), and domain_info (registrar/EPP status) when present.\n" +
		"- If recent_bills show a steep discount/promo compared to the upcoming regular amount, explicitly warn about the effective price jump.\n" +
		"- Choose verdict from: renew (justified & healthy), downgrade (active but oversized/overpaying), cancel (clearly idle or redundant), review (insufficient telemetry or price jump needing manual confirmation).\n" +
		"- estimated_annual_saving MUST be in " + dossier.Currency + " (numeric, >= 0, conservative; 0 for renew).\n" +
		"- Keep reasons to at most 4 crisp bullet strings.\n" +
		"- " + langDirective + "\n" +
		"- Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"verdict":"renew|downgrade|cancel|review","headline":"...","summary":"...","reasons":["..."],"suggested_action":"...","estimated_annual_saving":0}`

	dossierJSON, err := json.Marshal(dossier)
	if err != nil {
		return nil, fmt.Errorf("marshal renewal dossier: %w", err)
	}
	rawText, err := completeText(ctx, client, cfg, sysPrompt, string(dossierJSON), nil)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayloadWithKeys(rawText, renewalAdviceSchemaKeys)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Verdict               string   `json:"verdict"`
		Headline              string   `json:"headline"`
		Summary               string   `json:"summary"`
		Reasons               []string `json:"reasons"`
		SuggestedAction       string   `json:"suggested_action"`
		EstimatedAnnualSaving float64  `json:"estimated_annual_saving"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("decode renewal advice: %w", err)
	}
	headline := strings.TrimSpace(parsed.Headline)
	summary := strings.TrimSpace(parsed.Summary)
	if headline == "" && summary == "" {
		return nil, fmt.Errorf("LLM returned empty renewal advice")
	}
	verdict := strings.ToLower(strings.TrimSpace(parsed.Verdict))
	if !validRenewalVerdicts[verdict] {
		verdict = "review"
	}
	reasons := make([]string, 0, len(parsed.Reasons))
	for _, r := range parsed.Reasons {
		if t := strings.TrimSpace(r); t != "" && len(reasons) < 4 {
			reasons = append(reasons, t)
		}
	}
	saving := parsed.EstimatedAnnualSaving
	if math.IsNaN(saving) || math.IsInf(saving, 0) || saving < 0 {
		saving = 0
	}
	return &RenewalAdvice{
		Verdict:               verdict,
		Headline:              headline,
		Summary:               summary,
		Reasons:               reasons,
		SuggestedAction:       strings.TrimSpace(parsed.SuggestedAction),
		EstimatedAnnualSaving: round2(saving),
		Currency:              dossier.Currency,
		Model:                 effectiveModelName(cfg),
	}, nil
}
