package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// WrappedStatsInput carries strictly sanitized aggregate figures for AI Wrapped commentary.
type WrappedStatsInput struct {
	Period          string  `json:"period"`
	Mode            string  `json:"mode"` // year | month
	Currency        string  `json:"currency"`
	TotalPaid       float64 `json:"total_paid"`
	TotalRTB        float64 `json:"total_rtb"`
	TotalCases      float64 `json:"total_cases"`
	DiscountSaved   float64 `json:"discount_saved"`
	BillCount       int     `json:"bill_count"`
	ActiveSubsCount int     `json:"active_subs_count"`
	DomainsCount    int     `json:"domains_count"`
	PowerKWh        float64 `json:"power_kwh"`
	PowerCost       float64 `json:"power_cost"`
	PeakMonth       string  `json:"peak_month,omitempty"`
	PeakMonthAmount float64 `json:"peak_month_amount,omitempty"`
	TopCategories   []struct {
		Name  string  `json:"name"`
		Value float64 `json:"value"`
	} `json:"top_categories,omitempty"`
	BestNodeUtilPct *float64 `json:"best_node_util_pct,omitempty"`
	IdlestNodeUtil  *float64 `json:"idlest_node_util_pct,omitempty"`
}

// WrappedCommentary is the AI-generated persona title, tagline, and roasts for a Wrapped report.
type WrappedCommentary struct {
	PersonaTitle   string   `json:"persona_title"`
	PersonaTagline string   `json:"persona_tagline"`
	Roasts         []string `json:"roasts"`
	Model          string   `json:"model"`
}

var wrappedSchemaKeys = []string{"persona_title", "roasts"}

// GenerateWrappedCommentary generates a playful, sanitized homelab spending persona and 3 short roasts.
func GenerateWrappedCommentary(
	ctx context.Context,
	client *http.Client,
	cfg Config,
	stats WrappedStatsInput,
	lang string,
) (*WrappedCommentary, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	langDirective := "Write persona_title (2-4 words), persona_tagline (<= 14 words), and exactly 3 punchy roasts in English with light homo iced black tea humor."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		langDirective = "请用中文撰写幽默、克制、带点 Homo 红茶梗的 persona_title（4-10 字）、persona_tagline（16 字以内）和 3 句简短锐评 roasts。"
	}
	sysPrompt := "You are the witty narrator for RedTeaBill's annual/monthly Wrapped spending card. " +
		"Only reference exact numbers present in the sanitized JSON stats. Never invent hostnames or domains. " +
		langDirective + "\n" +
		"Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"persona_title":"...","persona_tagline":"...","roasts":["...","...","..."]}`

	statsJSON, err := json.Marshal(stats)
	if err != nil {
		return nil, fmt.Errorf("marshal wrapped stats: %w", err)
	}
	rawText, err := completeText(ctx, client, cfg, sysPrompt, string(statsJSON), nil)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayloadWithKeys(rawText, wrappedSchemaKeys)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		PersonaTitle   string   `json:"persona_title"`
		PersonaTagline string   `json:"persona_tagline"`
		Roasts         []string `json:"roasts"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("decode wrapped commentary: %w", err)
	}
	title := strings.TrimSpace(parsed.PersonaTitle)
	if title == "" {
		return nil, fmt.Errorf("LLM returned empty persona_title")
	}
	return &WrappedCommentary{
		PersonaTitle:   title,
		PersonaTagline: strings.TrimSpace(parsed.PersonaTagline),
		Roasts:         capStrings(parsed.Roasts, 3),
		Model:          effectiveModelName(cfg),
	}, nil
}
