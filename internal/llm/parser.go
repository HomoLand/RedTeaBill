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
	"net/url"
	"strings"
	"time"
	"unicode"
)

const (
	maxImages     = 4
	maxImageBytes = 5 << 20 // 5 MiB per decoded image
	maxParsedItems = 50

	ActionCreateSubscription        = "create_subscription"
	ActionCreateSubscriptionAndBill = "create_subscription_and_bill"
	ActionAddBill                   = "add_bill"
	ActionUpdateSubscription        = "update_subscription"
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

// InsightsScopes controls which sanitized data domains are sent to the LLM for cost & utilization analysis.
type InsightsScopes struct {
	Subscriptions bool `json:"subscriptions"`
	VPS           bool `json:"vps"`
	Cloud         bool `json:"cloud"`
	AI            bool `json:"ai"`
	Electricity   bool `json:"electricity"`
}

func DefaultInsightsScopes() InsightsScopes {
	return InsightsScopes{
		Subscriptions: true,
		VPS:           true,
		Cloud:         true,
		AI:            true,
		Electricity:   true,
	}
}

func (s InsightsScopes) Any() bool {
	return s.Subscriptions || s.VPS || s.Cloud || s.AI || s.Electricity
}

func (s InsightsScopes) EnabledList() []string {
	var out []string
	if s.Subscriptions {
		out = append(out, "subscriptions")
	}
	if s.VPS {
		out = append(out, "vps")
	}
	if s.Cloud {
		out = append(out, "cloud")
	}
	if s.AI {
		out = append(out, "ai")
	}
	if s.Electricity {
		out = append(out, "electricity")
	}
	return out
}

// Config holds web-configurable LLM provider settings for AI features.
type Config struct {
	Enabled              bool            `json:"enabled"`
	Provider             string          `json:"provider"` // openai | gemini
	BaseURL              string          `json:"base_url"`
	Model                string          `json:"model"`
	APIKey               string          `json:"api_key,omitempty"`
	SourceID             string          `json:"source_id,omitempty"`
	StreamEnabled        *bool           `json:"stream_enabled,omitempty"`
	SupportsVision       bool            `json:"supports_vision"`
	SmartEntryEnabled    bool            `json:"smart_entry_enabled"`
	InsightsEnabled      bool            `json:"insights_enabled"`
	InsightsSchedule     string          `json:"insights_schedule,omitempty"` // manual | daily | weekly | monthly
	InsightsLang         string          `json:"insights_lang,omitempty"`     // zh | en
	InsightsScopes       *InsightsScopes `json:"insights_scopes,omitempty"`
	DigestEnabled        bool            `json:"digest_enabled"`
	DigestSchedule       string          `json:"digest_schedule,omitempty"` // monthly | weekly
	DigestLang           string          `json:"digest_lang,omitempty"`     // zh | en
	RenewalAdviceEnabled    bool            `json:"renewal_advice_enabled"`
	PromQLAssistEnabled     bool            `json:"promql_assist_enabled"`
	QAEnabled               bool            `json:"qa_enabled"`
	AlertAttributionEnabled bool            `json:"alert_attribution_enabled"`
	TelegramBotEnabled      bool            `json:"telegram_bot_enabled"`
	TelegramChannelID       string          `json:"telegram_channel_id,omitempty"`
	TelegramAllowedChatIDs  string          `json:"telegram_allowed_chat_ids,omitempty"`
	OfferAllowedDomains     string          `json:"offer_allowed_domains,omitempty"`
}

var defaultOfferAllowedDomains = []string{
	"lowendtalk.com",
	"lowendspirit.com",
	"nodeseek.com",
	"hostloc.com",
	"lowendbox.com",
}

// EffectiveOfferAllowedDomains returns normalized allowlisted hostnames for offer URL fetching.
func (c Config) EffectiveOfferAllowedDomains() []string {
	raw := strings.TrimSpace(c.OfferAllowedDomains)
	if raw == "" {
		out := make([]string, len(defaultOfferAllowedDomains))
		copy(out, defaultOfferAllowedDomains)
		return out
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		h := strings.ToLower(strings.TrimSpace(part))
		h = strings.TrimPrefix(h, ".")
		if h == "" || strings.ContainsAny(h, "/:@?# ") {
			continue
		}
		if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	if len(out) == 0 {
		out = make([]string, len(defaultOfferAllowedDomains))
		copy(out, defaultOfferAllowedDomains)
	}
	return out
}

func (c Config) IsReady() bool {
	return c.Enabled && strings.TrimSpace(c.APIKey) != ""
}

func (c Config) IsStreamEnabled() bool {
	return c.StreamEnabled == nil || *c.StreamEnabled
}

func (c Config) EffectiveInsightsScopes() InsightsScopes {
	if c.InsightsScopes == nil {
		return DefaultInsightsScopes()
	}
	return *c.InsightsScopes
}

// NormalizeInsightsSchedule normalizes the automatic refresh schedule for cost insights.
func NormalizeInsightsSchedule(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "daily":
		return "daily"
	case "weekly":
		return "weekly"
	case "monthly":
		return "monthly"
	default:
		return "manual"
	}
}

func DefaultConfig() Config {
	scopes := DefaultInsightsScopes()
	streamEnabled := true
	return Config{
		Provider:             "openai",
		BaseURL:              "https://api.openai.com/v1",
		Model:                "gpt-4o-mini",
		StreamEnabled:        &streamEnabled,
		SupportsVision:       true,
		SmartEntryEnabled:    true,
		InsightsEnabled:      false,
		InsightsSchedule:     "weekly",
		InsightsLang:         "zh",
		InsightsScopes:       &scopes,
		DigestEnabled:        false,
		DigestSchedule:       "monthly",
		DigestLang:           "zh",
		RenewalAdviceEnabled:    true,
		PromQLAssistEnabled:     true,
		QAEnabled:               true,
		AlertAttributionEnabled: true,
		TelegramBotEnabled:      false,
	}
}

// ExistingSubscription carries strictly non-secret metadata for LLM match & routing.
type ExistingSubscription struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Vendor            string   `json:"vendor,omitempty"`
	Category          string   `json:"category,omitempty"`
	Currency          string   `json:"currency,omitempty"`
	Amount            float64  `json:"amount,omitempty"`
	BillingCycle      string   `json:"billing_cycle,omitempty"`
	CustomCycleMonths int      `json:"custom_cycle_months,omitempty"`
	NextRenewalDate   string   `json:"next_renewal_date,omitempty"`
	AutoRenew         bool     `json:"auto_renew"`
	Status            string   `json:"status,omitempty"`
	LinkedEntity      string   `json:"linked_entity,omitempty"`
	Tags              []string `json:"tags,omitempty"`
	TrafficQuotaGB    float64  `json:"traffic_quota_gb,omitempty"`
	TrafficResetDay   int      `json:"traffic_reset_day,omitempty"`
	TrafficMode       string   `json:"traffic_mode,omitempty"`
}

// ParsedSubscription represents a single structured entry parsed from the LLM's JSON response.
type ParsedSubscription struct {
	Action                string                `json:"action"` // create_subscription | create_subscription_and_bill | add_bill | update_subscription
	MatchedSubscriptionID string                `json:"matched_subscription_id,omitempty"`
	MatchedSubscription   *ExistingSubscription `json:"matched_subscription,omitempty"`
	MatchReason           string                `json:"match_reason,omitempty"`
	Name                  string                `json:"name"`
	Category              string                `json:"category"` // vps | domain | cloud_fixed | ai_member | telecom | saas | media | hardware | electricity | other
	Vendor                string                `json:"vendor"`
	BillingType           string                `json:"billing_type"` // fixed | usage | prepaid | metered
	Currency              string                `json:"currency"`
	Amount                float64               `json:"amount"`
	BillingCycle          string                `json:"billing_cycle"` // monthly | quarterly | semiannual | annual | biennial | triennial | custom
	CustomCycleMonths     int                   `json:"custom_cycle_months"`
	NextRenewalDate       string                `json:"next_renewal_date"` // YYYY-MM-DD
	AutoRenew             bool                  `json:"auto_renew"`
	Status                string                `json:"status,omitempty"` // active | paused | retired
	LinkedEntity          string                `json:"linked_entity"`
	PrometheusNode        string                `json:"prometheus_node,omitempty"`
	TrafficQuotaGB        float64               `json:"traffic_quota_gb"`
	TrafficResetDay       int                   `json:"traffic_reset_day"`
	TrafficMode           string                `json:"traffic_mode,omitempty"`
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
	YTDCumulativeKWh      float64               `json:"ytd_cumulative_kwh,omitempty"`
	YTDYear               int                   `json:"ytd_year,omitempty"`
	YTDMonth              int                   `json:"ytd_month,omitempty"`
}

// ParsedEntryResult holds one or more recognized entries and an optional brief summary.
type ParsedEntryResult struct {
	Items   []ParsedSubscription `json:"items"`
	Summary string               `json:"summary,omitempty"`
}

type parsedItemMeta struct {
	rawAction         string
	rawMatchedID      string
	explicitAdvance   *bool
	explicitAutoRenew *bool
	hasPaymentFields  bool
}

type decodedResult struct {
	items   []ParsedSubscription
	metas   []parsedItemMeta
	summary string
}

const jsonFence = "```"

func jsonFormatPrompt() string {
	return "Output format:\n" +
		"Wrap your final structured result inside a " + jsonFence + "json ... " + jsonFence + " fenced code block at the end of your response.\n" +
		"Brief reasoning or analysis before the final " + jsonFence + "json ... " + jsonFence + " block is allowed if needed, but the final block itself must contain ONLY one valid JSON object with shape {\"summary\": \"...\", \"items\": [...]} and no comments or placeholders.\n" +
		"Extract EVERY distinct subscription and/or payment visible across the user text and all attached screenshots into \"items\" (do not drop entries when multiple appear).\n\n" +
		`Top-level JSON fields:
- "summary" (string): brief one-line summary of what was detected (e.g. "2 subscriptions from Google Play overview" or "1 new subscription with receipt payment").
- "items" (array of objects, REQUIRED): one entry per distinct subscription or payment.

Item JSON fields:
- "action" (string, REQUIRED): one of:
  - "create_subscription": NEW recurring subscription only (use when payment status is unknown/unconfirmed, e.g. a Google/Apple Subscriptions overview page).
  - "create_subscription_and_bill": NEW recurring subscription AND log its initial/current actual payment bill (use for a receipt/invoice like Google Play payment email/screenshot that shows BOTH recurring subscription plan/renewal AND confirmed payment info). Set "amount" to the regular recurring price, and "paid_amount"/"list_amount"/"discount_amount"/"paid_date" to the actual receipt payment.
  - "add_bill": log a confirmed actual payment bill (matched to an existing subscription with optional renewal advancement, or a standalone one-off/electricity bill).
  - "update_subscription": update an existing matched subscription's metadata (price, cycle, next renewal date, auto_renew, status) when the input is a subscription overview without confirmed payment. Do NOT use "add_bill" when payment is not confirmed!
- "matched_subscription_id" (string): exact id of the matched existing subscription, or "" if none matches.
- "match_reason" (string): brief explanation of why this matched an existing subscription.
- "name" (string, REQUIRED): short descriptive asset, subscription, or bill name.
- "category" (string, REQUIRED): one of "vps", "domain", "cloud_fixed", "ai_member", "telecom", "saas", "media", "hardware", "electricity", "other".
- "vendor" (string): provider or vendor name.
- "billing_type" (string): one of "fixed", "usage", "prepaid", "metered".
- "currency" (string, REQUIRED): ISO 4217 currency code e.g. "USD", "CNY", "EUR", "HKD", "JPY", "AUD", "VND", "GBP", "SGD".
- "amount" (number, REQUIRED): regular recurring billing cycle amount (or paid amount for standalone bills).
- "billing_cycle" (string, REQUIRED): one of "monthly", "quarterly", "semiannual", "annual", "biennial", "triennial", "custom".
- "custom_cycle_months" (integer): number of months when billing_cycle is "custom".
- "next_renewal_date" (string): next renewal or expiry date in "YYYY-MM-DD".
- "auto_renew" (boolean): whether auto-renew is enabled.
- "status" (string): one of "active", "paused", "retired" (omit if unknown).
- "linked_entity" (string): node hostname, domain name, or SIM number.
- "prometheus_node" (string): Prometheus instance/node label if explicitly mentioned.
- "traffic_quota_gb" (number): monthly VPS traffic cap in GB if mentioned (convert TB using 1 TB = 1024 GB; use 0 for unlimited traffic).
- "traffic_reset_day" (integer): monthly traffic reset day (1-31).
- "traffic_mode" (string): VPS traffic accounting direction: "both" (bidirectional/in+out), "tx" (outbound only), "rx" (inbound only), or "max" (single-direction max). Omit if unmentioned.
- "tags" (array of strings): optional short tags.
- "notes" (string): optional concise notes.
- "paid_date" (string): actual payment date in "YYYY-MM-DD" ONLY when payment is confirmed.
- "list_amount" (number): original/list price before discounts.
- "discount_amount" (number): discount or coupon deduction amount.
- "paid_amount" (number): actual amount paid (ONLY when payment is confirmed).
- "promo_note" (string): promo code or discount description e.g. "BF20".
- "period_start" (string): service period start date in "YYYY-MM-DD".
- "period_end" (string): service period end date in "YYYY-MM-DD".
- "advance_renewal" (boolean): true if an add_bill payment is a renewal that should advance next_renewal_date; false for one-off add-on charges. Omit if unknown unless clearly specified.
- "update_default_amount" (boolean): true only if the user explicitly says the subscription's regular/default price permanently changed.
- "usage_kwh" (number): current-period electricity consumption in kWh when category is "electricity".
- "ytd_cumulative_kwh" (number): annual cumulative electricity usage in kWh if shown on a State Grid / CSG / utility bill (e.g. "本年累计电量" / "YTD usage").
- "ytd_year" (integer): calendar year (YYYY) for ytd_cumulative_kwh if shown.
- "ytd_month" (integer): last covered month (1-12) for ytd_cumulative_kwh if shown.

Rules:
- Use JSON numbers (not quoted strings) for numeric/integer fields.
- Use JSON booleans (true/false) for boolean fields.
- Omit unknown optional fields instead of guessing or outputting null.
- When a screenshot lists multiple subscriptions with NO confirmed payment (e.g. "Active subscriptions" / "Renews on ..."), do NOT output paid_amount or paid_date; use "create_subscription" for new items and "update_subscription" for existing matches.

Examples:
Example 1 (multi-item subscription overview page, payment status unknown):
` + jsonFence + "json\n" +
		`{"summary":"2 subscriptions detected (payment unconfirmed)","items":[{"action":"create_subscription","matched_subscription_id":"","name":"Google One 2TB","category":"saas","vendor":"Google","billing_type":"fixed","currency":"USD","amount":9.99,"billing_cycle":"monthly","next_renewal_date":"2027-01-20","auto_renew":true,"status":"active"},{"action":"update_subscription","matched_subscription_id":"sub-yt","match_reason":"Matches YouTube Premium","name":"YouTube Premium","category":"media","vendor":"Google","currency":"USD","amount":13.99,"billing_cycle":"monthly","next_renewal_date":"2027-01-12","auto_renew":true,"status":"active"}]}` + "\n" + jsonFence + "\n\n" +
		"Example 2 (Google Play / app store receipt for a NEW recurring subscription):\n" +
		jsonFence + "json\n" +
		`{"summary":"New Spotify Duo receipt with intro discount","items":[{"action":"create_subscription_and_bill","matched_subscription_id":"","name":"Spotify Duo","category":"media","vendor":"Spotify","billing_type":"fixed","currency":"USD","amount":16.99,"billing_cycle":"monthly","next_renewal_date":"2027-01-27","auto_renew":true,"status":"active","list_amount":16.99,"discount_amount":5,"paid_amount":11.99,"promo_note":"Intro offer","paid_date":"2026-12-27"}]}` + "\n" + jsonFence + "\n\n" +
		"Example 3 (renewal payment matched to an existing subscription):\n" +
		jsonFence + "json\n" +
		`{"summary":"GreenCloud JP renewal payment","items":[{"action":"add_bill","matched_subscription_id":"sub-123","match_reason":"Matches GreenCloud JP","name":"GreenCloud JP","category":"vps","vendor":"greencloudvps","currency":"USD","amount":20,"list_amount":25,"discount_amount":5,"paid_amount":20,"promo_note":"BF20","paid_date":"2026-12-26","billing_cycle":"annual","advance_renewal":true}]}` + "\n" + jsonFence + "\n\n" +
		"Example 4 (new VPS with monthly traffic quota & direction):\n" +
		jsonFence + "json\n" +
		`{"summary":"New VPS with 2TB outbound traffic","items":[{"action":"create_subscription","name":"DMIT LAX Pro","category":"vps","vendor":"DMIT","billing_type":"fixed","currency":"USD","amount":36.9,"billing_cycle":"annual","next_renewal_date":"2027-12-15","auto_renew":false,"status":"active","traffic_quota_gb":2048,"traffic_reset_day":15,"traffic_mode":"tx"}]}` + "\n" + jsonFence + "\n\n" +
		"Example 5 (electricity bill with annual cumulative kWh):\n" +
		jsonFence + "json\n" +
		`{"summary":"December electricity bill with YTD total","items":[{"action":"add_bill","name":"2026-12 Home Electricity","category":"electricity","vendor":"State Grid","currency":"CNY","amount":268.5,"paid_amount":268.5,"list_amount":268.5,"paid_date":"2026-12-28","billing_cycle":"monthly","usage_kwh":420,"ytd_cumulative_kwh":4920,"ytd_year":2026,"ytd_month":12}]}` + "\n" + jsonFence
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
// comparing user text and/or billing screenshots against existing subscriptions to return one or
// more entries routed across create_subscription, create_subscription_and_bill, add_bill, and
// update_subscription.
func ParseSmartEntry(ctx context.Context, client *http.Client, cfg Config, rawText string, images []ImageInput, existing []ExistingSubscription, now time.Time) (*ParsedEntryResult, error) {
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
		"You are a FinOps data entry assistant. Today is %s. Extract ALL distinct billing/subscription entries from the user's message and output the final result as a single JSON object {\"summary\":\"...\",\"items\":[...]} inside a %sjson ... %s code block.",
		now.UTC().Format("2006-01-02"), jsonFence, jsonFence,
	)
	if len(cleanImages) > 0 {
		sysPrompt += " Carefully read all attached billing, receipt, invoice, order, or subscription-overview screenshots (vendor, service name, currency, list/original price, discount/coupon, paid amount, billing cycle, payment date, next renewal date, auto-renew, and status) and combine them with any user text (prioritizing explicit user clarifications)."
	}
	sysPrompt += "\n\n" + jsonFormatPrompt()
	if len(capped) > 0 {
		subsJSON, _ := json.Marshal(capped)
		sysPrompt += fmt.Sprintf(
			"\n\nExisting subscriptions (JSON, non-secret metadata): %s\nRouting rules:\n- For each item, decide whether it matches an existing subscription (same service, domain, VPS node, or plan).\n- Subscription overview with NO confirmed payment: matched -> \"update_subscription\" (do NOT set paid_amount/paid_date); unmatched -> \"create_subscription\".\n- Payment receipt / confirmed charge: matched -> \"add_bill\" (fill paid_amount/list_amount/discount_amount/promo_note/paid_date; set advance_renewal=true for renewals, false for one-off add-ons); unmatched recurring plan with BOTH subscription info and confirmed payment -> \"create_subscription_and_bill\"; unmatched one-off or electricity bill -> \"add_bill\".\n- Do NOT match unrelated services just because they share generic words like Pro, Plus, VPS, Cloud, Plan, AI, API, Domain, Monthly, or Annual (for example, Cursor Pro must NOT match Claude Pro).",
			string(subsJSON),
		)
	}

	text, err := completeText(ctx, client, cfg, sysPrompt, rawText, cleanImages)
	if err != nil {
		return nil, err
	}
	dec, err := decodeParsedText(text)
	if err != nil {
		return nil, err
	}
	return reconcileAll(dec, existing, rawText, now), nil
}

func completeText(ctx context.Context, client *http.Client, cfg Config, sysPrompt, rawText string, images []ImageInput) (string, error) {
	obs := StreamObserverFromContext(ctx)
	if client == nil {
		if obs != nil {
			client = &http.Client{Timeout: 120 * time.Second}
		} else {
			client = &http.Client{Timeout: 55 * time.Second}
		}
	}
	if obs != nil && cfg.IsStreamEnabled() {
		if strings.EqualFold(cfg.Provider, "gemini") {
			return callGeminiStream(ctx, client, cfg, sysPrompt, rawText, images, obs)
		}
		return callOpenAIStream(ctx, client, cfg, sysPrompt, rawText, images, obs)
	}
	if strings.EqualFold(cfg.Provider, "gemini") {
		return callGeminiRaw(ctx, client, cfg, sysPrompt, rawText, images)
	}
	return callOpenAIRaw(ctx, client, cfg, sysPrompt, rawText, images)
}

func callOpenAIRaw(ctx context.Context, client *http.Client, cfg Config, sysPrompt, rawText string, images []ImageInput) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	if err := validateHTTPURL(base); err != nil {
		return "", fmt.Errorf("invalid openai base_url: %w", err)
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "gpt-4o-mini"
	}
	if strings.HasSuffix(base, "/responses") {
		return callOpenAIResponsesRaw(ctx, client, base, cfg.APIKey, model, sysPrompt, rawText, images)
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
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		if (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound) && shouldFallbackToResponsesAPI(raw) {
			respEndpoint := strings.TrimSuffix(endpoint, "/chat/completions") + "/responses"
			return callOpenAIResponsesRaw(ctx, client, respEndpoint, cfg.APIKey, model, sysPrompt, rawText, images)
		}
		return "", fmt.Errorf("openai API HTTP %d: %s", resp.StatusCode, sanitizeErrBody(raw, cfg.APIKey))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content          json.RawMessage `json:"content"`
				ReasoningContent string          `json:"reasoning_content"`
				Reasoning        string          `json:"reasoning"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("decode openai response: %w", err)
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("LLM did not return message content")
	}
	msg := out.Choices[0].Message
	text := extractOpenAIMessageText(msg.Content)
	if obs := StreamObserverFromContext(ctx); obs != nil {
		if r := msg.ReasoningContent; r != "" {
			obs(StreamEvent{Kind: "thought", Delta: r})
		} else if r := msg.Reasoning; r != "" {
			obs(StreamEvent{Kind: "thought", Delta: r})
		}
		splitter := newThinkTagSplitter(func(ev StreamEvent) {
			if ev.Kind == "thought" {
				obs(ev)
			}
		})
		splitter.Feed(text)
		splitter.Flush()
		text = splitter.Output()
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("LLM did not return message content")
	}
	return text, nil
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

func callOpenAIResponsesRaw(ctx context.Context, client *http.Client, endpoint, apiKey, model, sysPrompt, rawText string, images []ImageInput) (string, error) {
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
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("openai responses API HTTP %d: %s", resp.StatusCode, sanitizeErrBody(raw, apiKey))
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
		return "", fmt.Errorf("decode openai responses output: %w", err)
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
		return "", fmt.Errorf("LLM did not return message content")
	}
	return text, nil
}

func callGeminiRaw(ctx context.Context, client *http.Client, cfg Config, sysPrompt, rawText string, images []ImageInput) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	if err := validateHTTPURL(base); err != nil {
		return "", fmt.Errorf("invalid gemini base_url: %w", err)
	}
	model := strings.TrimSpace(cfg.Model)
	model = strings.TrimPrefix(model, "models/")
	if model == "" {
		model = "gemini-2.0-flash"
	}
	if strings.ContainsAny(model, "/?#\\\r\n") || strings.Contains(model, "..") {
		return "", fmt.Errorf("invalid gemini model name")
	}
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", base, url.PathEscape(model))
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
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", cfg.APIKey)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("gemini API HTTP %d: %s", resp.StatusCode, sanitizeErrBody(raw, cfg.APIKey))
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
		return "", fmt.Errorf("decode gemini response: %w", err)
	}
	obs := StreamObserverFromContext(ctx)
	for _, cand := range out.Candidates {
		var b strings.Builder
		for _, part := range cand.Content.Parts {
			if part.Thought {
				if obs != nil && part.Text != "" {
					obs(StreamEvent{Kind: "thought", Delta: part.Text})
				}
				continue
			}
			if strings.TrimSpace(part.Text) != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(part.Text)
			}
		}
		if b.Len() > 0 {
			return b.String(), nil
		}
	}
	return "", fmt.Errorf("gemini did not return text content")
}

func decodeParsedText(content string) (*decodedResult, error) {
	raw, err := extractJSONPayload(content)
	if err != nil {
		return nil, err
	}
	return decodeParsedJSON(raw)
}

func decodeParsedJSON(raw []byte) (*decodedResult, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("LLM returned empty JSON payload")
	}

	var rawItems []json.RawMessage
	var summary string

	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &rawItems); err != nil {
			return nil, fmt.Errorf("decode LLM JSON array output: %w", err)
		}
	} else {
		var envelope struct {
			Summary string            `json:"summary"`
			Items   []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(trimmed, &envelope); err != nil {
			return nil, fmt.Errorf("decode LLM JSON output: %w", err)
		}
		if envelope.Items != nil {
			rawItems = envelope.Items
			summary = strings.TrimSpace(envelope.Summary)
		} else {
			rawItems = []json.RawMessage{trimmed}
		}
	}

	items := make([]ParsedSubscription, 0, len(rawItems))
	metas := make([]parsedItemMeta, 0, len(rawItems))
	for _, itemRaw := range rawItems {
		itemBytes := bytes.TrimSpace(itemRaw)
		if len(itemBytes) == 0 || bytes.Equal(itemBytes, []byte("null")) {
			continue
		}
		var parsed ParsedSubscription
		if err := json.Unmarshal(itemBytes, &parsed); err != nil {
			return nil, fmt.Errorf("decode LLM item JSON: %w", err)
		}
		if isEmptyParsedItem(parsed) {
			continue
		}
		var probe struct {
			AdvanceRenewal *bool `json:"advance_renewal"`
			AutoRenew      *bool `json:"auto_renew"`
		}
		_ = json.Unmarshal(itemBytes, &probe)

		rawAction := strings.ToLower(strings.TrimSpace(parsed.Action))
		rawMatchedID := strings.TrimSpace(parsed.MatchedSubscriptionID)
		hasPayment := strings.TrimSpace(parsed.PaidDate) != "" ||
			parsed.PaidAmount > 0 ||
			parsed.DiscountAmount > 0 ||
			strings.TrimSpace(parsed.PromoNote) != ""

		items = append(items, parsed)
		metas = append(metas, parsedItemMeta{
			rawAction:         rawAction,
			rawMatchedID:      rawMatchedID,
			explicitAdvance:   probe.AdvanceRenewal,
			explicitAutoRenew: probe.AutoRenew,
			hasPaymentFields:  hasPayment,
		})
		if len(items) >= maxParsedItems {
			break
		}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("LLM returned no recognizable subscription or bill items")
	}
	return &decodedResult{
		items:   items,
		metas:   metas,
		summary: summary,
	}, nil
}

func isEmptyParsedItem(p ParsedSubscription) bool {
	return strings.TrimSpace(p.Name) == "" &&
		strings.TrimSpace(p.Vendor) == "" &&
		strings.TrimSpace(p.MatchedSubscriptionID) == "" &&
		p.Amount <= 0 &&
		p.PaidAmount <= 0 &&
		p.ListAmount <= 0 &&
		p.UsageKWh <= 0 &&
		p.YTDCumulativeKWh <= 0
}

var knownSchemaKeys = []string{
	"items", "name", "category", "currency", "amount", "billing_cycle",
	"action", "paid_amount", "matched_subscription_id",
}

func validateHTTPURL(raw string) error {
	if strings.ContainsAny(raw, "\r\n") {
		return fmt.Errorf("URL must not contain control characters")
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("URL must use http or https with a non-empty host")
	}
	return nil
}

func sanitizeErrBody(raw []byte, secret string) string {
	msg := string(raw)
	if len(secret) >= 4 {
		msg = strings.ReplaceAll(msg, secret, "***")
		msg = strings.ReplaceAll(msg, url.QueryEscape(secret), "***")
	}
	r := []rune(msg)
	if len(r) > 300 {
		return string(r[:300]) + "..."
	}
	return msg
}

func extractJSONPayload(raw string) ([]byte, error) {
	return extractJSONPayloadWithKeys(raw, knownSchemaKeys)
}

func extractJSONPayloadWithKeys(raw string, keys []string) ([]byte, error) {
	s := strings.TrimPrefix(raw, "\uFEFF")
	s = stripThinkBlocks(s)
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("LLM returned empty content")
	}
	if (strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[")) && json.Valid([]byte(s)) {
		return []byte(s), nil
	}

	// Scan all markdown fenced code blocks (including inline or trailing unclosed fences)
	// and prefer the last valid JSON object/array matching the requested schema keys.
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
			if !strings.HasPrefix(firstLine, "{") && !strings.HasPrefix(firstLine, "[") {
				block = block[nl+1:]
			}
		}
		cand := strings.TrimSpace(block)
		if (strings.HasPrefix(cand, "{") || strings.HasPrefix(cand, "[")) && json.Valid([]byte(cand)) {
			fencedCandidates = append(fencedCandidates, cand)
		} else {
			fencedCandidates = append(fencedCandidates, findJSONPayloads(cand)...)
		}
		if unclosed {
			break
		}
	}
	if len(fencedCandidates) > 0 {
		for i := len(fencedCandidates) - 1; i >= 0; i-- {
			if hasAnyKey(fencedCandidates[i], keys) {
				return []byte(fencedCandidates[i]), nil
			}
		}
	}

	// String-and-escape-aware balanced {...} / [...] scan.
	candidates := findJSONPayloads(s)
	for i := len(candidates) - 1; i >= 0; i-- {
		if hasAnyKey(candidates[i], keys) {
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

func hasAnyKey(jsonStr string, keys []string) bool {
	if len(keys) == 0 {
		return hasKnownSchemaKey(jsonStr)
	}
	var obj map[string]any
	if json.Unmarshal([]byte(jsonStr), &obj) == nil {
		for _, k := range keys {
			if _, ok := obj[k]; ok {
				return true
			}
		}
		return false
	}
	return false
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
	for _, c := range findJSONPayloads(s) {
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

func findJSONPayloads(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		openChar := s[i]
		if openChar != '{' && openChar != '[' {
			i++
			continue
		}
		closeChar := byte('}')
		if openChar == '[' {
			closeChar = ']'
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
			case openChar:
				depth++
			case closeChar:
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
			// Unclosed '{' or '[' in prose: advance past it so a later valid JSON payload can still be found.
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
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "[") {
		var arr []json.RawMessage
		if err := json.Unmarshal([]byte(trimmed), &arr); err != nil || len(arr) == 0 {
			return false
		}
		for _, elem := range arr {
			if hasKnownSchemaKey(string(elem)) {
				return true
			}
		}
		return false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return false
	}
	if itemsRaw, ok := obj["items"]; ok {
		var arr []json.RawMessage
		if err := json.Unmarshal(itemsRaw, &arr); err == nil && len(arr) > 0 {
			return true
		}
	}
	for _, k := range knownSchemaKeys {
		if k == "items" {
			continue
		}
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

func reconcileAll(dec *decodedResult, existing []ExistingSubscription, rawText string, now time.Time) *ParsedEntryResult {
	multi := len(dec.items) > 1
	out := make([]ParsedSubscription, 0, len(dec.items))
	for i := range dec.items {
		p := dec.items[i]
		meta := dec.metas[i]
		// Prevent shared rawText from cross-matching unrelated items in multi-item responses.
		matchText := rawText
		contextText := rawText
		if multi {
			matchText = ""
			contextText = strings.TrimSpace(p.Name + " " + p.Notes + " " + p.PromoNote)
		}
		reconcileItem(&p, meta, existing, matchText, contextText, now)
		normalizeParsed(&p)
		out = append(out, p)
	}
	return &ParsedEntryResult{
		Items:   out,
		Summary: dec.summary,
	}
}

// ReconcileSubscriptionMatch validates LLM match output and runs conservative deterministic fallback matching.
func ReconcileSubscriptionMatch(p *ParsedSubscription, existing []ExistingSubscription, rawText string, now time.Time, explicitAdvance ...*bool) {
	var adv *bool
	if len(explicitAdvance) > 0 {
		adv = explicitAdvance[0]
	}
	meta := parsedItemMeta{
		rawAction:       strings.ToLower(strings.TrimSpace(p.Action)),
		rawMatchedID:    strings.TrimSpace(p.MatchedSubscriptionID),
		explicitAdvance: adv,
		hasPaymentFields: strings.TrimSpace(p.PaidDate) != "" ||
			p.PaidAmount > 0 ||
			p.DiscountAmount > 0 ||
			strings.TrimSpace(p.PromoNote) != "",
	}
	reconcileItem(p, meta, existing, rawText, rawText, now)
}

func reconcileItem(p *ParsedSubscription, meta parsedItemMeta, existing []ExistingSubscription, matchText, contextText string, now time.Time) {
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
		if e, reason := findDeterministicMatch(p, existing, matchText); e != nil {
			copyE := *e
			matched = &copyE
			if strings.TrimSpace(p.MatchReason) == "" {
				p.MatchReason = reason
			}
		}
	}

	today := now.UTC().Format("2006-01-02")
	itemText := strings.TrimSpace(contextText + " " + p.Notes + " " + p.PromoNote)

	if matched != nil {
		p.MatchedSubscriptionID = matched.ID
		p.MatchedSubscription = matched

		// Route between update_subscription (overview/unconfirmed) and add_bill (confirmed payment).
		switch {
		case meta.rawAction == ActionUpdateSubscription:
			p.Action = ActionUpdateSubscription
		case meta.rawAction == ActionCreateSubscription && !meta.hasPaymentFields && !looksLikePaymentText(itemText):
			p.Action = ActionUpdateSubscription
		default:
			p.Action = ActionAddBill
		}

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
		if strings.TrimSpace(p.BillingCycle) == "" {
			p.BillingCycle = matched.BillingCycle
		}

		if p.Action == ActionUpdateSubscription {
			if strings.TrimSpace(p.NextRenewalDate) == "" {
				p.NextRenewalDate = matched.NextRenewalDate
			}
			if p.Amount <= 0 {
				p.Amount = matched.Amount
			}
			if strings.TrimSpace(p.Status) == "" {
				p.Status = matched.Status
			}
			if meta.explicitAutoRenew == nil {
				p.AutoRenew = matched.AutoRenew
			}
			p.AdvanceRenewal = false
			return
		}

		// ActionAddBill on matched subscription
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
		if meta.explicitAdvance != nil {
			p.AdvanceRenewal = *meta.explicitAdvance
		} else {
			p.AdvanceRenewal = !looksNonRenewal(itemText)
		}
		return
	}

	// No existing subscription matched
	p.MatchedSubscriptionID = ""
	p.MatchedSubscription = nil

	if strings.EqualFold(p.Category, "electricity") {
		p.Action = ActionAddBill
	} else {
		switch meta.rawAction {
		case ActionCreateSubscriptionAndBill:
			p.Action = ActionCreateSubscriptionAndBill
		case ActionAddBill:
			if meta.rawMatchedID == "" {
				// Deliberate standalone one-off bill
				p.Action = ActionAddBill
			} else if meta.hasPaymentFields {
				p.Action = ActionCreateSubscriptionAndBill
			} else {
				p.Action = ActionCreateSubscription
			}
		case ActionUpdateSubscription:
			p.Action = ActionCreateSubscription
		default:
			p.Action = ActionCreateSubscription
		}
	}

	if p.Action == ActionCreateSubscriptionAndBill {
		if p.Amount <= 0 {
			if p.ListAmount > 0 {
				p.Amount = p.ListAmount
			} else if p.PaidAmount > 0 {
				p.Amount = p.PaidAmount
			}
		}
		if p.PaidAmount <= 0 && p.Amount > 0 {
			p.PaidAmount = p.Amount
		}
		if p.ListAmount <= 0 {
			if p.Amount > 0 {
				p.ListAmount = p.Amount
			} else if p.PaidAmount > 0 {
				p.ListAmount = p.PaidAmount
			}
		}
		if p.DiscountAmount <= 0 && p.ListAmount > p.PaidAmount {
			p.DiscountAmount = round2(p.ListAmount - p.PaidAmount)
		}
		if strings.TrimSpace(p.PaidDate) == "" {
			p.PaidDate = today
		}
		return
	}

	if p.Action == ActionAddBill {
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
		return
	}

	// ActionCreateSubscription (payment unconfirmed — do NOT fabricate PaidDate)
	if p.Amount <= 0 {
		if p.ListAmount > 0 {
			p.Amount = p.ListAmount
		} else if p.PaidAmount > 0 {
			p.Amount = p.PaidAmount
		}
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

func looksLikePaymentText(rawText string) bool {
	l := strings.ToLower(rawText)
	for _, kw := range []string{
		"paid", "payment", "receipt", "invoice", "order", "charged", "billed",
		"renewed", "transaction", "purchase", "subtotal", "total paid",
		"实付", "已付", "已扣款", "扣款", "付款", "账单", "发票", "续费了", "续费成功", "收据", "支付", "交易",
	} {
		if strings.Contains(l, kw) {
			return true
		}
	}
	return false
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// NormalizeParsedItem normalizes a ParsedSubscription using the shared parser rules.
func NormalizeParsedItem(p *ParsedSubscription) {
	if p == nil {
		return
	}
	normalizeParsed(p)
}

func normalizeParsed(p *ParsedSubscription) {
	switch p.Action {
	case ActionCreateSubscription, ActionCreateSubscriptionAndBill, ActionAddBill, ActionUpdateSubscription:
	default:
		p.Action = ActionCreateSubscription
	}
	switch strings.ToLower(strings.TrimSpace(p.Status)) {
	case "active":
		p.Status = "active"
	case "paused":
		p.Status = "paused"
	case "retired", "canceled", "cancelled", "expired":
		p.Status = "retired"
	default:
		p.Status = ""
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
	if p.TrafficQuotaGB < 0 || math.IsNaN(p.TrafficQuotaGB) || math.IsInf(p.TrafficQuotaGB, 0) {
		p.TrafficQuotaGB = 0
	}
	p.PrometheusNode = strings.TrimSpace(p.PrometheusNode)
	switch strings.ToLower(strings.TrimSpace(p.TrafficMode)) {
	case "both", "bidirectional", "in+out", "rx+tx", "total":
		p.TrafficMode = "both"
	case "tx", "out", "outbound", "egress":
		p.TrafficMode = "tx"
	case "rx", "in", "inbound", "ingress":
		p.TrafficMode = "rx"
	case "max", "max_direction", "single", "single_max":
		p.TrafficMode = "max"
	default:
		p.TrafficMode = ""
	}
	if p.UsageKWh < 0 || math.IsNaN(p.UsageKWh) || math.IsInf(p.UsageKWh, 0) {
		p.UsageKWh = 0
	}
	if p.YTDCumulativeKWh < 0 || math.IsNaN(p.YTDCumulativeKWh) || math.IsInf(p.YTDCumulativeKWh, 0) {
		p.YTDCumulativeKWh = 0
	}
	if p.YTDMonth < 0 || p.YTDMonth > 12 {
		p.YTDMonth = 0
	}
	if p.YTDCumulativeKWh > 0 && p.YTDYear <= 0 {
		refDate := strings.TrimSpace(p.PeriodEnd)
		if refDate == "" {
			refDate = strings.TrimSpace(p.PaidDate)
		}
		if len(refDate) >= 7 {
			if dt, err := time.Parse("2006-01", refDate[:7]); err == nil {
				p.YTDYear = dt.Year()
				if p.YTDMonth == 0 {
					p.YTDMonth = int(dt.Month())
				}
			}
		}
	}
	if p.Tags == nil {
		p.Tags = []string{}
	}
}
