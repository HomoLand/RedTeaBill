package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"
)

const (
	maxImages     = 4
	maxImageBytes = 5 << 20 // 5 MiB per decoded image
)

var allowedImageMIMEs = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/webp": true,
	"image/gif":  true,
}

// ImageInput carries a single screenshot attachment encoded as base64.
type ImageInput struct {
	MIMEType string `json:"mime_type"`
	Data     string `json:"data"`
}

// Config holds web-configurable LLM provider settings for smart subscription entry.
type Config struct {
	Enabled        bool   `json:"enabled"`
	Provider       string `json:"provider"` // openai | gemini
	BaseURL        string `json:"base_url"`
	Model          string `json:"model"`
	APIKey         string `json:"api_key,omitempty"`
	SourceID       string `json:"source_id,omitempty"`
	SupportsVision bool   `json:"supports_vision"`
}

func DefaultConfig() Config {
	return Config{
		Provider:       "openai",
		BaseURL:        "https://api.openai.com/v1",
		Model:          "gpt-4o-mini",
		SupportsVision: true,
	}
}

// ExistingSubscription carries strictly non-secret metadata for LLM match & routing.
type ExistingSubscription struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Vendor          string  `json:"vendor,omitempty"`
	Category        string  `json:"category,omitempty"`
	Currency        string  `json:"currency,omitempty"`
	Amount          float64 `json:"amount,omitempty"`
	BillingCycle    string  `json:"billing_cycle,omitempty"`
	NextRenewalDate string  `json:"next_renewal_date,omitempty"`
	LinkedEntity    string  `json:"linked_entity,omitempty"`
}

// ParsedSubscription represents the structured output parsed from the LLM's JSON response.
// When matched against an existing subscription, Action is set to "add_bill".
type ParsedSubscription struct {
	Action                string                `json:"action"` // create_subscription | add_bill
	MatchedSubscriptionID string                `json:"matched_subscription_id,omitempty"`
	MatchedSubscription   *ExistingSubscription `json:"matched_subscription,omitempty"`
	MatchReason           string                `json:"match_reason,omitempty"`
	Name                  string                `json:"name"`
	Category              string                `json:"category"` // vps | domain | cloud_fixed | ai_member | telecom | saas | media | hardware | other
	Vendor                string                `json:"vendor"`
	BillingType           string                `json:"billing_type"` // fixed | usage | prepaid | metered
	Currency              string                `json:"currency"`
	Amount                float64               `json:"amount"`
	BillingCycle          string                `json:"billing_cycle"` // monthly | quarterly | semiannual | annual | biennial | triennial | custom
	CustomCycleMonths     int                   `json:"custom_cycle_months"`
	NextRenewalDate       string                `json:"next_renewal_date"` // YYYY-MM-DD
	AutoRenew             bool                  `json:"auto_renew"`
	LinkedEntity          string                `json:"linked_entity"`
	TrafficQuotaGB        float64               `json:"traffic_quota_gb"`
	TrafficResetDay       int                   `json:"traffic_reset_day"`
	Tags                  []string              `json:"tags"`
	Notes                 string                `json:"notes"`
	PaidDate              string                `json:"paid_date,omitempty"`
	ListAmount            float64               `json:"list_amount,omitempty"`
	DiscountAmount        float64               `json:"discount_amount,omitempty"`
	PaidAmount            float64               `json:"paid_amount,omitempty"`
	PromoNote             string                `json:"promo_note,omitempty"`
	PeriodStart           string                `json:"period_start,omitempty"`
	PeriodEnd             string                `json:"period_end,omitempty"`
	AdvanceRenewal        bool                  `json:"advance_renewal"`
	UpdateDefaultAmount   bool                  `json:"update_default_amount"`
	UsageKWh              float64               `json:"usage_kwh,omitempty"`
}

const jsonFence = "```"

func jsonFormatPrompt() string {
	return "Output format:\n" +
		"Wrap your final structured result inside a " + jsonFence + "json ... " + jsonFence + " fenced code block at the end of your response.\n" +
		"Brief reasoning or analysis before the final " + jsonFence + "json ... " + jsonFence + " block is allowed if needed, but the final block itself must contain ONLY one valid JSON object with no comments or placeholders.\n\n" +
		`JSON fields:
- "action" (string): "create_subscription" or "add_bill". Use "add_bill" when the input matches an existing subscription; otherwise use "create_subscription".
- "matched_subscription_id" (string): exact id of the matched existing subscription, or "" if none matches.
- "match_reason" (string): brief explanation of why this matched an existing subscription.
- "name" (string, REQUIRED): short descriptive asset, subscription, or bill name.
- "category" (string, REQUIRED): one of "vps", "domain", "cloud_fixed", "ai_member", "telecom", "saas", "media", "hardware", "electricity", "other".
- "vendor" (string): provider or vendor name.
- "billing_type" (string): one of "fixed", "usage", "prepaid", "metered".
- "currency" (string, REQUIRED): ISO 4217 currency code e.g. "USD", "CNY", "EUR", "HKD", "JPY".
- "amount" (number, REQUIRED): numeric billing cycle amount or paid amount.
- "billing_cycle" (string, REQUIRED): one of "monthly", "quarterly", "semiannual", "annual", "biennial", "triennial", "custom".
- "custom_cycle_months" (integer): number of months when billing_cycle is "custom".
- "next_renewal_date" (string): next renewal or expiry date in "YYYY-MM-DD".
- "auto_renew" (boolean): whether auto-renew is enabled.
- "linked_entity" (string): node hostname, domain name, or SIM number.
- "traffic_quota_gb" (number): monthly VPS traffic cap in GB if mentioned.
- "traffic_reset_day" (integer): monthly traffic reset day (1-31).
- "tags" (array of strings): optional short tags.
- "notes" (string): optional concise notes.
- "paid_date" (string): actual payment date in "YYYY-MM-DD" if mentioned.
- "list_amount" (number): original/list price before discounts.
- "discount_amount" (number): discount or coupon deduction amount.
- "paid_amount" (number): actual amount paid.
- "promo_note" (string): promo code or discount description e.g. "BF20".
- "period_start" (string): service period start date in "YYYY-MM-DD".
- "period_end" (string): service period end date in "YYYY-MM-DD".
- "advance_renewal" (boolean): true if this payment is a renewal that should advance next_renewal_date; false for one-off add-on charges. Omit if unknown unless clearly specified.
- "update_default_amount" (boolean): true only if the user explicitly says the subscription's regular/default price permanently changed.
- "usage_kwh" (number): electricity consumption in kWh when category is "electricity".

Rules:
- Use JSON numbers (not quoted strings) for numeric/integer fields.
- Use JSON booleans (true/false) for boolean fields.
- Omit unknown optional fields instead of guessing or outputting null.

Examples:
Example 1 (new subscription):
` + jsonFence + "json\n" +
		`{"action":"create_subscription","matched_subscription_id":"","name":"GreenCloud JP","category":"vps","vendor":"greencloudvps","billing_type":"fixed","currency":"USD","amount":25,"billing_cycle":"annual","next_renewal_date":"2027-01-15","auto_renew":false,"traffic_quota_gb":1000,"traffic_reset_day":15}` + "\n" + jsonFence + "\n\n" +
		"Example 2 (bill matched to an existing subscription):\n" +
		jsonFence + "json\n" +
		`{"action":"add_bill","matched_subscription_id":"sub-123","match_reason":"Matches GreenCloud JP","name":"GreenCloud JP","category":"vps","vendor":"greencloudvps","currency":"USD","amount":20,"list_amount":25,"discount_amount":5,"paid_amount":20,"promo_note":"BF20","paid_date":"2026-12-26","billing_cycle":"annual","advance_renewal":true}` + "\n" + jsonFence
}

func validateImages(images []ImageInput) ([]ImageInput, error) {
	if len(images) == 0 {
		return nil, nil
	}
	if len(images) > maxImages {
		return nil, fmt.Errorf("at most %d screenshots are allowed per request", maxImages)
	}
	out := make([]ImageInput, 0, len(images))
	for i, img := range images {
		declared := strings.ToLower(strings.TrimSpace(img.MIMEType))
		if semi := strings.IndexByte(declared, ';'); semi >= 0 {
			declared = strings.TrimSpace(declared[:semi])
		}
		if declared != "" && !allowedImageMIMEs[declared] {
			return nil, fmt.Errorf("image %d: unsupported MIME type %q (allowed: png, jpeg, webp, gif)", i+1, declared)
		}
		rawB64 := strings.TrimSpace(img.Data)
		if strings.HasPrefix(strings.ToLower(rawB64), "data:") {
			idx := strings.Index(rawB64, ";base64,")
			if idx < 0 {
				return nil, fmt.Errorf("image %d: invalid data URL prefix", i+1)
			}
			prefixMIME := strings.ToLower(strings.TrimSpace(rawB64[5:idx]))
			if !allowedImageMIMEs[prefixMIME] {
				return nil, fmt.Errorf("image %d: unsupported data URL MIME type %q", i+1, prefixMIME)
			}
			rawB64 = strings.TrimSpace(rawB64[idx+len(";base64,"):])
		}
		if rawB64 == "" {
			return nil, fmt.Errorf("image %d: empty image data", i+1)
		}
		decoded, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return nil, fmt.Errorf("image %d: invalid base64 data", i+1)
		}
		if len(decoded) == 0 {
			return nil, fmt.Errorf("image %d: empty image payload", i+1)
		}
		if len(decoded) > maxImageBytes {
			return nil, fmt.Errorf("image %d: decoded size exceeds 5 MiB limit", i+1)
		}
		detected := strings.ToLower(strings.TrimSpace(http.DetectContentType(decoded)))
		if semi := strings.IndexByte(detected, ';'); semi >= 0 {
			detected = strings.TrimSpace(detected[:semi])
		}
		if !allowedImageMIMEs[detected] {
			return nil, fmt.Errorf("image %d: unsupported image content %q (allowed: png, jpeg, webp, gif)", i+1, detected)
		}
		out = append(out, ImageInput{
			MIMEType: detected,
			Data:     rawB64,
		})
	}
	return out, nil
}

// ParseSmartEntry invokes OpenAI-compatible or Gemini REST APIs using prompt-guided JSON output,
// comparing user text and/or billing screenshots against existing subscriptions to route
// between add_bill and create_subscription.
func ParseSmartEntry(ctx context.Context, client *http.Client, cfg Config, rawText string, images []ImageInput, existing []ExistingSubscription, now time.Time) (*ParsedSubscription, error) {
	if strings.TrimSpace(rawText) == "" && len(images) == 0 {
		return nil, fmt.Errorf("input text or screenshot is required")
	}
	if len(images) > 0 && !cfg.SupportsVision {
		return nil, fmt.Errorf("vision (multimodal) is disabled for the current LLM model; enable it in Settings -> LLM")
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, fmt.Errorf("LLM API key is not configured")
	}
	cleanImages, err := validateImages(images)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{Timeout: 55 * time.Second}
	}

	capped := existing
	if len(capped) > 100 {
		capped = capped[:100]
	}
	sysPrompt := fmt.Sprintf(
		"You are a FinOps data entry assistant. Today is %s. Extract billing/subscription details from the user's message and output the final result as a single JSON object inside a %sjson ... %s code block.",
		now.UTC().Format("2006-01-02"), jsonFence, jsonFence,
	)
	if len(cleanImages) > 0 {
		sysPrompt += " Carefully read all attached billing, receipt, invoice, or order screenshots (vendor, service name, currency, list/original price, discount/coupon, paid amount, billing cycle, payment date, and next renewal date) and combine them with any user text (prioritizing explicit user clarifications)."
	}
	sysPrompt += "\n\n" + jsonFormatPrompt()
	if len(capped) > 0 {
		subsJSON, _ := json.Marshal(capped)
		sysPrompt += fmt.Sprintf(
			"\n\nExisting subscriptions (JSON, non-secret metadata): %s\nRouting rules:\n- If the user's message clearly refers to one of the existing subscriptions (same service, domain, VPS node, or plan), set action=\"add_bill\", set matched_subscription_id to its exact id, explain match_reason briefly, fill paid_amount/list_amount/discount_amount/promo_note/paid_date, and set advance_renewal=true if it is a renewal payment (false for one-off add-on charges).\n- Do NOT match unrelated services just because they share generic words like Pro, Plus, VPS, Cloud, Plan, AI, API, Domain, Monthly, or Annual (for example, Cursor Pro must NOT match Claude Pro).\n- If it does not match any existing subscription, set action=\"create_subscription\" and matched_subscription_id=\"\".",
			string(subsJSON),
		)
	}

	var parsed *ParsedSubscription
	var explicitAdvance *bool
	if strings.EqualFold(cfg.Provider, "gemini") {
		parsed, explicitAdvance, err = callGemini(ctx, client, cfg, sysPrompt, rawText, cleanImages)
	} else {
		parsed, explicitAdvance, err = callOpenAI(ctx, client, cfg, sysPrompt, rawText, cleanImages)
	}
	if err != nil {
		return nil, err
	}
	ReconcileSubscriptionMatch(parsed, existing, rawText, now, explicitAdvance)
	normalizeParsed(parsed)
	return parsed, nil
}

func callOpenAI(ctx context.Context, client *http.Client, cfg Config, sysPrompt, rawText string, images []ImageInput) (*ParsedSubscription, *bool, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "gpt-4o-mini"
	}
	if strings.HasSuffix(base, "/responses") {
		return callOpenAIResponses(ctx, client, base, cfg.APIKey, model, sysPrompt, rawText, images)
	}
	endpoint := base + "/chat/completions"
	if strings.HasSuffix(base, "/chat/completions") {
		endpoint = base
	}
	var userContent any = rawText
	if len(images) > 0 {
		userPrompt := strings.TrimSpace(rawText)
		if userPrompt == "" {
			userPrompt = "Extract billing or subscription details from the attached screenshot(s)."
		}
		parts := make([]map[string]any, 0, len(images)+1)
		parts = append(parts, map[string]any{"type": "text", "text": userPrompt})
		for _, img := range images {
			parts = append(parts, map[string]any{
				"type": "image_url",
				"image_url": map[string]any{
					"url":    "data:" + img.MIMEType + ";base64," + img.Data,
					"detail": "high",
				},
			})
		}
		userContent = parts
	}
	body, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]any{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": userContent},
		},
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		if (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound) && shouldFallbackToResponsesAPI(raw) {
			respEndpoint := strings.TrimSuffix(endpoint, "/chat/completions") + "/responses"
			return callOpenAIResponses(ctx, client, respEndpoint, cfg.APIKey, model, sysPrompt, rawText, images)
		}
		return nil, nil, fmt.Errorf("openai API HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, nil, fmt.Errorf("decode openai response: %w", err)
	}
	if len(out.Choices) == 0 {
		return nil, nil, fmt.Errorf("LLM did not return message content")
	}
	text := extractOpenAIMessageText(out.Choices[0].Message.Content)
	if strings.TrimSpace(text) == "" {
		return nil, nil, fmt.Errorf("LLM did not return message content")
	}
	return decodeParsedText(text)
}

func shouldFallbackToResponsesAPI(errBody []byte) bool {
	lower := strings.ToLower(string(errBody))
	return strings.Contains(lower, "/responses") || strings.Contains(lower, "v1/responses")
}

func extractOpenAIMessageText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(trimmed, &parts); err == nil {
		var b strings.Builder
		for _, p := range parts {
			if p.Text == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return ""
}

func callOpenAIResponses(ctx context.Context, client *http.Client, endpoint, apiKey, model, sysPrompt, rawText string, images []ImageInput) (*ParsedSubscription, *bool, error) {
	var input any = rawText
	if len(images) > 0 {
		userPrompt := strings.TrimSpace(rawText)
		if userPrompt == "" {
			userPrompt = "Extract billing or subscription details from the attached screenshot(s)."
		}
		parts := make([]map[string]any, 0, len(images)+1)
		parts = append(parts, map[string]any{"type": "input_text", "text": userPrompt})
		for _, img := range images {
			parts = append(parts, map[string]any{
				"type":      "input_image",
				"image_url": "data:" + img.MIMEType + ";base64," + img.Data,
				"detail":    "high",
			})
		}
		input = []map[string]any{
			{"role": "user", "content": parts},
		}
	}
	body, _ := json.Marshal(map[string]any{
		"model":        model,
		"instructions": sysPrompt,
		"input":        input,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, nil, fmt.Errorf("openai responses API HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var out struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, nil, fmt.Errorf("decode openai responses output: %w", err)
	}
	var b strings.Builder
	for _, item := range out.Output {
		if item.Type != "message" {
			continue
		}
		for _, part := range item.Content {
			if (part.Type == "output_text" || part.Type == "text") && part.Text != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(part.Text)
			}
		}
	}
	if b.Len() == 0 {
		for _, item := range out.Output {
			if item.Type == "message" {
				continue
			}
			for _, part := range item.Content {
				if (part.Type == "output_text" || part.Type == "text") && part.Text != "" {
					if b.Len() > 0 {
						b.WriteByte('\n')
					}
					b.WriteString(part.Text)
				}
			}
		}
	}
	text := b.String()
	if strings.TrimSpace(text) == "" {
		text = out.OutputText
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil, fmt.Errorf("LLM did not return message content")
	}
	return decodeParsedText(text)
}

func callGemini(ctx context.Context, client *http.Client, cfg Config, sysPrompt, rawText string, images []ImageInput) (*ParsedSubscription, *bool, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "gemini-2.0-flash"
	}
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", base, model)
	userPrompt := strings.TrimSpace(rawText)
	if userPrompt == "" && len(images) > 0 {
		userPrompt = "Extract billing or subscription details from the attached screenshot(s)."
	}
	parts := make([]map[string]any, 0, len(images)+1)
	parts = append(parts, map[string]any{"text": userPrompt})
	for _, img := range images {
		parts = append(parts, map[string]any{
			"inlineData": map[string]any{
				"mimeType": img.MIMEType,
				"data":     img.Data,
			},
		})
	}
	body, _ := json.Marshal(map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": sysPrompt}},
		},
		"contents": []map[string]any{
			{"role": "user", "parts": parts},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", cfg.APIKey)
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, nil, fmt.Errorf("gemini API HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, nil, fmt.Errorf("decode gemini response: %w", err)
	}
	for _, cand := range out.Candidates {
		var b strings.Builder
		for _, part := range cand.Content.Parts {
			if !part.Thought && strings.TrimSpace(part.Text) != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(part.Text)
			}
		}
		if b.Len() > 0 {
			return decodeParsedText(b.String())
		}
	}
	return nil, nil, fmt.Errorf("gemini did not return text content")
}

func decodeParsedText(content string) (*ParsedSubscription, *bool, error) {
	raw, err := extractJSONObject(content)
	if err != nil {
		return nil, nil, err
	}
	return decodeParsedJSON(raw)
}

func decodeParsedJSON(raw []byte) (*ParsedSubscription, *bool, error) {
	var parsed ParsedSubscription
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, nil, fmt.Errorf("decode LLM JSON output: %w", err)
	}
	var probe struct {
		AdvanceRenewal *bool `json:"advance_renewal"`
	}
	_ = json.Unmarshal(raw, &probe)
	return &parsed, probe.AdvanceRenewal, nil
}

var knownSchemaKeys = []string{
	"name", "category", "currency", "amount", "billing_cycle",
	"action", "paid_amount", "matched_subscription_id",
}

func extractJSONObject(raw string) ([]byte, error) {
	s := strings.TrimPrefix(raw, "\uFEFF")
	s = stripThinkBlocks(s)
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("LLM returned empty content")
	}
	if strings.HasPrefix(s, "{") && json.Valid([]byte(s)) {
		return []byte(s), nil
	}

	// Scan all markdown fenced code blocks (including inline or trailing unclosed fences)
	// and prefer the last valid JSON object matching known schema keys.
	var fencedCandidates []string
	pos := 0
	for {
		openIdx := strings.Index(s[pos:], jsonFence)
		if openIdx < 0 {
			break
		}
		openIdx += pos
		bodyStart := openIdx + len(jsonFence)
		closeRel := strings.Index(s[bodyStart:], jsonFence)
		var block string
		unclosed := closeRel < 0
		if unclosed {
			block = s[bodyStart:]
		} else {
			block = s[bodyStart : bodyStart+closeRel]
			pos = bodyStart + closeRel + len(jsonFence)
		}
		if nl := strings.IndexByte(block, '\n'); nl >= 0 {
			firstLine := strings.TrimSpace(block[:nl])
			if !strings.HasPrefix(firstLine, "{") {
				block = block[nl+1:]
			}
		}
		cand := strings.TrimSpace(block)
		if strings.HasPrefix(cand, "{") && json.Valid([]byte(cand)) {
			fencedCandidates = append(fencedCandidates, cand)
		} else {
			fencedCandidates = append(fencedCandidates, findJSONObjects(cand)...)
		}
		if unclosed {
			break
		}
	}
	if len(fencedCandidates) > 0 {
		for i := len(fencedCandidates) - 1; i >= 0; i-- {
			if hasKnownSchemaKey(fencedCandidates[i]) {
				return []byte(fencedCandidates[i]), nil
			}
		}
	}

	// String-and-escape-aware balanced {...} scan.
	candidates := findJSONObjects(s)
	for i := len(candidates) - 1; i >= 0; i-- {
		if hasKnownSchemaKey(candidates[i]) {
			return []byte(candidates[i]), nil
		}
	}
	if len(fencedCandidates) > 0 {
		return []byte(fencedCandidates[len(fencedCandidates)-1]), nil
	}
	if len(candidates) == 0 {
		preview := s
		if len([]rune(preview)) > 200 {
			preview = string([]rune(preview)[:200]) + "..."
		}
		return nil, fmt.Errorf("LLM did not return a valid JSON object (preview: %q)", preview)
	}
	return []byte(candidates[len(candidates)-1]), nil
}

func stripThinkBlocks(s string) string {
	for _, tag := range []struct{ open, close string }{
		{"<think>", "</think>"},
		{"<thinking>", "</thinking>"},
		{"<thought>", "</thought>"},
		{"<reasoning>", "</reasoning>"},
	} {
		for {
			start := indexFoldASCII(s, tag.open)
			if start < 0 {
				break
			}
			afterOpen := start + len(tag.open)
			endRel := indexFoldASCII(s[afterOpen:], tag.close)
			if endRel < 0 {
				// If valid schema JSON already appears before the unclosed reasoning tag, drop the trailing fragment.
				if before := strings.TrimSpace(s[:start]); before != "" {
					if hasSchemaCandidate(before) {
						s = before
					}
				}
				break
			}
			end := afterOpen + endRel + len(tag.close)
			s = s[:start] + s[end:]
		}
	}
	return s
}

func hasSchemaCandidate(s string) bool {
	for _, c := range findJSONObjects(s) {
		if hasKnownSchemaKey(c) {
			return true
		}
	}
	return false
}

func indexFoldASCII(s, substr string) int {
	n := len(substr)
	if n == 0 {
		return 0
	}
	if len(s) < n {
		return -1
	}
	for i := 0; i <= len(s)-n; i++ {
		matched := true
		for j := 0; j < n; j++ {
			a := s[i+j]
			b := substr[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

func findJSONObjects(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		if s[i] != '{' {
			i++
			continue
		}
		start := i
		depth := 0
		inString := false
		escaped := false
		foundEnd := -1
		for j := start; j < len(s); j++ {
			c := s[j]
			if inString {
				if escaped {
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
					continue
				}
				if c == '"' {
					inString = false
				}
				continue
			}
			switch c {
			case '"':
				inString = true
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					foundEnd = j + 1
				}
			}
			if foundEnd >= 0 {
				break
			}
		}
		if foundEnd < 0 {
			// Unclosed '{' in prose: advance past it so a later valid JSON object can still be found.
			i = start + 1
			continue
		}
		cand := s[start:foundEnd]
		if json.Valid([]byte(cand)) {
			out = append(out, cand)
			i = foundEnd
		} else {
			i = start + 1
		}
	}
	return out
}

func hasKnownSchemaKey(raw string) bool {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return false
	}
	for _, k := range knownSchemaKeys {
		if _, ok := obj[k]; ok {
			return true
		}
	}
	return false
}

var genericPlanWords = map[string]bool{
	"pro": true, "plus": true, "max": true, "mini": true, "plan": true,
	"vps": true, "cloud": true, "member": true, "ai": true, "api": true,
	"server": true, "edge": true, "node": true, "domain": true,
	"monthly": true, "annual": true, "yearly": true, "basic": true,
	"standard": true, "premium": true, "starter": true, "lite": true,
}

// ReconcileSubscriptionMatch validates LLM match output and runs conservative deterministic fallback matching.
func ReconcileSubscriptionMatch(p *ParsedSubscription, existing []ExistingSubscription, rawText string, now time.Time, explicitAdvance ...*bool) {
	byID := make(map[string]ExistingSubscription, len(existing))
	for _, e := range existing {
		if strings.TrimSpace(e.ID) != "" {
			byID[e.ID] = e
		}
	}

	var matched *ExistingSubscription
	if id := strings.TrimSpace(p.MatchedSubscriptionID); id != "" {
		if e, ok := byID[id]; ok {
			copyE := e
			matched = &copyE
		} else {
			p.MatchedSubscriptionID = ""
		}
	}

	// Deterministic fallback match when LLM omitted/missed matched_subscription_id.
	if matched == nil && len(existing) > 0 {
		if e, reason := findDeterministicMatch(p, existing, rawText); e != nil {
			copyE := *e
			matched = &copyE
			if strings.TrimSpace(p.MatchReason) == "" {
				p.MatchReason = reason
			}
		}
	}

	today := now.UTC().Format("2006-01-02")
	var advOverride *bool
	if len(explicitAdvance) > 0 {
		advOverride = explicitAdvance[0]
	}

	if matched != nil {
		p.Action = "add_bill"
		p.MatchedSubscriptionID = matched.ID
		p.MatchedSubscription = matched
		if strings.TrimSpace(p.Name) == "" {
			p.Name = matched.Name
		}
		if strings.TrimSpace(p.Vendor) == "" {
			p.Vendor = matched.Vendor
		}
		if strings.TrimSpace(p.Category) == "" {
			p.Category = matched.Category
		}
		if strings.TrimSpace(p.Currency) == "" {
			p.Currency = matched.Currency
		}
		if p.BillingCycle == "" {
			p.BillingCycle = matched.BillingCycle
		}
		if p.ListAmount <= 0 {
			p.ListAmount = matched.Amount
		}
		if p.PaidAmount <= 0 && p.Amount > 0 {
			p.PaidAmount = p.Amount
		}
		if p.PaidAmount <= 0 && p.ListAmount > 0 && p.DiscountAmount > 0 {
			p.PaidAmount = math.Max(0, round2(p.ListAmount-p.DiscountAmount))
		}
		if p.PaidAmount <= 0 {
			p.PaidAmount = matched.Amount
		}
		if p.Amount <= 0 {
			p.Amount = p.PaidAmount
		}
		if p.DiscountAmount <= 0 && p.ListAmount > p.PaidAmount {
			p.DiscountAmount = round2(p.ListAmount - p.PaidAmount)
		}
		if strings.TrimSpace(p.PaidDate) == "" {
			p.PaidDate = today
		}
		if advOverride != nil {
			p.AdvanceRenewal = *advOverride
		} else {
			p.AdvanceRenewal = !looksNonRenewal(rawText)
		}
		return
	}

	if strings.EqualFold(p.Category, "electricity") {
		p.Action = "add_bill"
	} else {
		p.Action = "create_subscription"
	}
	p.MatchedSubscriptionID = ""
	p.MatchedSubscription = nil
	if p.PaidAmount <= 0 && p.Amount > 0 {
		p.PaidAmount = p.Amount
	}
	if p.ListAmount <= 0 && p.Amount > 0 {
		p.ListAmount = p.Amount
	}
	if p.Amount <= 0 && p.PaidAmount > 0 {
		p.Amount = p.PaidAmount
	}
	if p.DiscountAmount <= 0 && p.ListAmount > p.PaidAmount {
		p.DiscountAmount = round2(p.ListAmount - p.PaidAmount)
	}
	if strings.TrimSpace(p.PaidDate) == "" {
		p.PaidDate = today
	}
}

func findDeterministicMatch(p *ParsedSubscription, existing []ExistingSubscription, rawText string) (*ExistingSubscription, string) {
	rawLower := strings.ToLower(rawText)
	parsedEntity := strings.ToLower(strings.TrimSpace(p.LinkedEntity))
	parsedNameNorm := normalizeMatchKey(p.Name)

	// 1. Exact case-insensitive linked_entity match (in parsed.LinkedEntity or rawText)
	for i := range existing {
		le := strings.ToLower(strings.TrimSpace(existing[i].LinkedEntity))
		if le == "" {
			continue
		}
		if parsedEntity != "" && parsedEntity == le {
			return &existing[i], fmt.Sprintf("Matched linked entity %s", existing[i].LinkedEntity)
		}
		if len(le) >= 4 && containsTokenPhrase(rawLower, le) {
			return &existing[i], fmt.Sprintf("Matched linked entity %s", existing[i].LinkedEntity)
		}
	}

	// 2. Exact normalized subscription name match
	for i := range existing {
		nameNorm := normalizeMatchKey(existing[i].Name)
		if nameNorm == "" {
			continue
		}
		if parsedNameNorm != "" && parsedNameNorm == nameNorm {
			return &existing[i], fmt.Sprintf("Exact name match: %s", existing[i].Name)
		}
		if len(nameNorm) >= 5 && containsTokenPhrase(rawLower, strings.ToLower(strings.TrimSpace(existing[i].Name))) {
			return &existing[i], fmt.Sprintf("Exact name match: %s", existing[i].Name)
		}
	}

	// 3. Strong vendor + distinctive (non-generic) name token match
	hayTokens := distinctiveTokens(p.Name + " " + p.Vendor + " " + rawText)
	for i := range existing {
		vendorTokens := distinctiveTokens(existing[i].Vendor)
		nameTokens := distinctiveTokens(existing[i].Name)
		if len(vendorTokens) == 0 || len(nameTokens) == 0 {
			continue
		}
		vendorMatched := false
		for _, vt := range vendorTokens {
			if tokenPresent(vt, hayTokens) {
				vendorMatched = true
				break
			}
		}
		if !vendorMatched {
			continue
		}
		for _, nt := range nameTokens {
			if containsSlice(vendorTokens, nt) {
				continue
			}
			if tokenPresent(nt, hayTokens) {
				return &existing[i], fmt.Sprintf("Matched vendor and name (%s)", existing[i].Name)
			}
		}
	}
	return nil, ""
}

func normalizeMatchKey(s string) string {
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func distinctiveTokens(s string) []string {
	var out []string
	seen := map[string]bool{}
	var cur strings.Builder
	flush := func() {
		tok := cur.String()
		cur.Reset()
		if tok == "" || genericPlanWords[tok] || len([]rune(tok)) < 2 || seen[tok] {
			return
		}
		seen[tok] = true
		out = append(out, tok)
	}
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func tokenPresent(target string, haystack []string) bool {
	for _, h := range haystack {
		if h == target {
			return true
		}
		if len(h) >= 5 && len(target) >= 5 && (strings.HasPrefix(target, h) || strings.HasPrefix(h, target)) {
			return true
		}
	}
	return false
}

func containsSlice(ss []string, target string) bool {
	for _, s := range ss {
		if s == target {
			return true
		}
	}
	return false
}

func containsTokenPhrase(hayLower, phraseLower string) bool {
	idx := 0
	for {
		pos := strings.Index(hayLower[idx:], phraseLower)
		if pos < 0 {
			return false
		}
		start := idx + pos
		end := start + len(phraseLower)
		leftOK := start == 0 || !isWordRune(rune(hayLower[start-1]))
		rightOK := end == len(hayLower) || !isWordRune(rune(hayLower[end]))
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}

func looksNonRenewal(rawText string) bool {
	l := strings.ToLower(rawText)
	for _, kw := range []string{"不顺延", "不续费", "一次性", "one-off", "non-renewal", "add-on", "addon", "额外流量包"} {
		if strings.Contains(l, kw) {
			return true
		}
	}
	return false
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func normalizeParsed(p *ParsedSubscription) {
	if p.Action != "add_bill" {
		p.Action = "create_subscription"
	}
	p.Currency = strings.ToUpper(strings.TrimSpace(p.Currency))
	if p.Currency == "" {
		p.Currency = "CNY"
	}
	if p.BillingType == "" {
		p.BillingType = "fixed"
	}
	if p.BillingCycle == "" {
		p.BillingCycle = "monthly"
	}
	if p.Category == "" {
		p.Category = "other"
	}
	if p.CustomCycleMonths <= 0 {
		p.CustomCycleMonths = 1
	}
	if p.TrafficResetDay < 1 || p.TrafficResetDay > 31 {
		p.TrafficResetDay = 1
	}
	if p.Tags == nil {
		p.Tags = []string{}
	}
}
