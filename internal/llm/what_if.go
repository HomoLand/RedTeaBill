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

// WhatIfCandidate describes the prospective purchase parsed from user text/screenshot.
type WhatIfCandidate struct {
	Name              string  `json:"name"`
	Category          string  `json:"category"`
	Vendor            string  `json:"vendor,omitempty"`
	Amount            float64 `json:"amount"`
	Currency          string  `json:"currency"`
	BillingCycle      string  `json:"billing_cycle"`
	CustomCycleMonths int     `json:"custom_cycle_months,omitempty"`
	MonthlyDisplay    float64 `json:"monthly_display"`
	AnnualDisplay     float64 `json:"annual_display"`
	AnnualRTB         float64 `json:"annual_rtb,omitempty"`
}

// WhatIfBudgetImpact holds exact Go-computed budget delta after adding the candidate.
type WhatIfBudgetImpact struct {
	CurrentMonthly   float64 `json:"current_monthly"`
	AfterMonthly     float64 `json:"after_monthly"`
	MonthlyBudget    float64 `json:"monthly_budget"`
	CurrentPct       float64 `json:"current_pct"`
	AfterPct         float64 `json:"after_pct"`
	DeltaPct         float64 `json:"delta_pct"`
	WillExceedBudget bool    `json:"will_exceed_budget"`
}

// WhatIfAssetRef points to an existing overlapping or replaceable subscription/VPS.
type WhatIfAssetRef struct {
	Name            string  `json:"name"`
	Category        string  `json:"category,omitempty"`
	Vendor          string  `json:"vendor,omitempty"`
	MonthlyDisplay  float64 `json:"monthly_display,omitempty"`
	NetMonthlyDelta float64 `json:"net_monthly_delta,omitempty"`
	Reason          string  `json:"reason"`
}

// WhatIfReport is a structured buy-before-purchase decision report.
type WhatIfReport struct {
	Verdict               string             `json:"verdict"` // buy | caution | skip | replace
	Headline              string             `json:"headline"`
	Summary               string             `json:"summary"`
	Candidate             WhatIfCandidate    `json:"candidate"`
	BudgetImpact          WhatIfBudgetImpact `json:"budget_impact"`
	OverlappingAssets     []WhatIfAssetRef   `json:"overlapping_assets,omitempty"`
	ReplaceableCandidates []WhatIfAssetRef   `json:"replaceable_candidates,omitempty"`
	Pros                  []string           `json:"pros,omitempty"`
	Cons                  []string           `json:"cons,omitempty"`
	SuggestedAction       string             `json:"suggested_action,omitempty"`
	Currency              string             `json:"currency"`
	Model                 string             `json:"model"`
	GeneratedAt           string             `json:"generated_at"`
}

var whatIfSchemaKeys = []string{"verdict", "candidate", "headline"}

var validWhatIfVerdicts = map[string]bool{
	"buy":     true,
	"caution": true,
	"skip":    true,
	"replace": true,
}

// EvaluateWhatIf simulates buying a prospective VPS, domain, or subscription against the caller's ledger.
func EvaluateWhatIf(ctx context.Context, client *http.Client, cfg Config, qCtx LedgerQAContext, rtbPriceDisplay float64, text string, images []ImageInput, lang string, now time.Time) (*WhatIfReport, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" && len(images) == 0 {
		return nil, fmt.Errorf("candidate description or screenshot is required")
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

	langDirective := "Write headline, summary, reasons, pros, cons, and suggested_action in concise, practical English."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		langDirective = "请使用简洁、务实的中文撰写 headline、summary、reason、pros、cons 和 suggested_action。"
	}

	sysPrompt := "You are a sharp homelab & personal FinOps purchase advisor (\"buy before you regret\").\n" +
		"Evaluate the prospective purchase described in user text/screenshot against the user's current ledger JSON.\n" +
		"Strict rules:\n" +
		"- Extract candidate pricing faithfully (name, category in [vps,domain,cloud_fixed,ai_member,telecom,saas,media,hardware,other], vendor, amount, currency ISO 4217, billing_cycle in [monthly,quarterly,semiannual,annual,biennial,triennial,custom], custom_cycle_months).\n" +
		"- Note: the backend will recompute exact monthly_display, annual_display, annual_rtb (black tea bottles), and budget_impact deterministically.\n" +
		"- Identify overlapping existing assets (same category/vendor/region/purpose) and replaceable low-utilization candidates (NEVER flag traffic_collected=false as idle).\n" +
		"- Choose verdict from: buy (clear value & fits budget), caution (marginal overlap or tight budget), skip (clearly redundant or poor value), replace (buy only if retiring an existing asset).\n" +
		"- Keep pros, cons, overlapping_assets, and replaceable_candidates to at most 4 concise items each.\n" +
		"- " + langDirective + "\n" +
		"- Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"verdict":"buy|caution|skip|replace","headline":"...","summary":"...","candidate":{"name":"...","category":"vps","vendor":"...","amount":25,"currency":"USD","billing_cycle":"annual","custom_cycle_months":12},"overlapping_assets":[{"name":"...","category":"vps","vendor":"...","monthly_display":0,"reason":"..."}],"replaceable_candidates":[{"name":"...","category":"vps","vendor":"...","monthly_display":0,"reason":"..."}],"pros":["..."],"cons":["..."],"suggested_action":"..."}`

	ctxJSON, _ := json.Marshal(qCtx)
	if trimmed == "" {
		trimmed = "Evaluate the offer shown in the attached screenshot."
	}
	userText := fmt.Sprintf("Candidate:\n%s\n\nDisplay currency: %s (1 RTB ≈ %.4f %s)\nLedger context (as of %s):\n%s",
		trimmed, qCtx.DisplayCurrency, rtbPriceDisplay, qCtx.DisplayCurrency, qCtx.AsOfDate, string(ctxJSON))

	rawText, err := completeText(ctx, client, cfg, sysPrompt, userText, images)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayloadWithKeys(rawText, whatIfSchemaKeys)
	if err != nil {
		return nil, err
	}

	var parsed WhatIfReport
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("decode what-if report: %w", err)
	}
	normalizeWhatIfReport(&parsed, qCtx.DisplayCurrency, effectiveModelName(cfg), now)
	return &parsed, nil
}

func normalizeWhatIfReport(r *WhatIfReport, displayCur, model string, now time.Time) {
	r.Verdict = strings.ToLower(strings.TrimSpace(r.Verdict))
	if !validWhatIfVerdicts[r.Verdict] {
		r.Verdict = "caution"
	}
	r.Headline = strings.TrimSpace(r.Headline)
	r.Summary = strings.TrimSpace(r.Summary)
	r.SuggestedAction = strings.TrimSpace(r.SuggestedAction)
	r.Candidate.Name = strings.TrimSpace(r.Candidate.Name)
	r.Candidate.Vendor = strings.TrimSpace(r.Candidate.Vendor)
	r.Candidate.Category = normalizeCategory(r.Candidate.Category)
	r.Candidate.Currency = strings.ToUpper(strings.TrimSpace(r.Candidate.Currency))
	if len(r.Candidate.Currency) < 3 || len(r.Candidate.Currency) > 6 {
		r.Candidate.Currency = displayCur
	}
	r.Candidate.BillingCycle = normalizeCycle(r.Candidate.BillingCycle)
	if math.IsNaN(r.Candidate.Amount) || math.IsInf(r.Candidate.Amount, 0) || r.Candidate.Amount < 0 {
		r.Candidate.Amount = 0
	}
	if r.Candidate.CustomCycleMonths <= 0 {
		r.Candidate.CustomCycleMonths = 1
	}
	r.OverlappingAssets = capAssetRefs(r.OverlappingAssets, 4)
	r.ReplaceableCandidates = capAssetRefs(r.ReplaceableCandidates, 4)
	r.Pros = capStrings(r.Pros, 4)
	r.Cons = capStrings(r.Cons, 4)
	r.Currency = displayCur
	r.Model = model
	r.GeneratedAt = now.UTC().Format(time.RFC3339)
}

func capAssetRefs(in []WhatIfAssetRef, max int) []WhatIfAssetRef {
	if len(in) == 0 {
		return nil
	}
	out := make([]WhatIfAssetRef, 0, min(len(in), max))
	for _, it := range in {
		nm := strings.TrimSpace(it.Name)
		if nm == "" {
			continue
		}
		out = append(out, WhatIfAssetRef{
			Name:            nm,
			Category:        strings.TrimSpace(it.Category),
			Vendor:          strings.TrimSpace(it.Vendor),
			MonthlyDisplay:  round2(it.MonthlyDisplay),
			NetMonthlyDelta: round2(it.NetMonthlyDelta),
			Reason:          strings.TrimSpace(it.Reason),
		})
		if len(out) >= max {
			break
		}
	}
	return out
}

func capStrings(in []string, max int) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(in), max))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
			if len(out) >= max {
				break
			}
		}
	}
	return out
}

func normalizeCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "vps", "domain", "cloud_fixed", "ai_member", "telecom", "saas", "media", "hardware", "electricity", "other":
		return strings.ToLower(strings.TrimSpace(cat))
	default:
		return "other"
	}
}

func normalizeCycle(c string) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "monthly", "quarterly", "semiannual", "annual", "biennial", "triennial", "custom":
		return strings.ToLower(strings.TrimSpace(c))
	case "yearly":
		return "annual"
	default:
		return "monthly"
	}
}
