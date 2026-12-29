package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// EmailThreadHint provides sanitized context of recent billing email threads so the LLM
// can link Notice -> Paid -> Confirmed emails belonging to the same invoice.
type EmailThreadHint struct {
	InvoiceKey    string  `json:"invoice_key"`
	Stage         string  `json:"stage"`
	Vendor        string  `json:"vendor,omitempty"`
	InvoiceNumber string  `json:"invoice_number,omitempty"`
	Amount        float64 `json:"amount,omitempty"`
	Currency      string  `json:"currency,omitempty"`
	DueDate       string  `json:"due_date,omitempty"`
	PaidDate      string  `json:"paid_date,omitempty"`
	DraftID       string  `json:"draft_id,omitempty"`
	Summary       string  `json:"summary,omitempty"`
}

// EmailBillResult holds the structured classification and optional normalized ledger entry
// extracted from a billing email.
type EmailBillResult struct {
	Stage            string              `json:"stage"` // notice | paid | confirmed | irrelevant
	Vendor           string              `json:"vendor,omitempty"`
	InvoiceNumber    string              `json:"invoice_number,omitempty"`
	Amount           float64             `json:"amount,omitempty"`
	Currency         string              `json:"currency,omitempty"`
	DueDate          string              `json:"due_date,omitempty"`
	PaidDate         string              `json:"paid_date,omitempty"`
	PeriodStart      string              `json:"period_start,omitempty"`
	PeriodEnd        string              `json:"period_end,omitempty"`
	MatchedThreadKey string              `json:"matched_thread_key,omitempty"`
	Summary          string              `json:"summary,omitempty"`
	Entry            *ParsedSubscription `json:"entry,omitempty"`
	Model            string              `json:"model"`
}

var (
	emailBillSchemaKeys = []string{"stage"}
	reDateISO           = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	validEmailStages    = map[string]bool{
		"notice":     true,
		"paid":       true,
		"confirmed":  true,
		"irrelevant": true,
	}
)

func cleanISODate(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 10 && reDateISO.MatchString(s[:10]) {
		return s[:10]
	}
	return ""
}

// ParseBillingEmail classifies a billing email into notice/paid/confirmed/irrelevant,
// links it against recent invoice threads, and extracts a normalized entry when applicable.
func ParseBillingEmail(
	ctx context.Context,
	client *http.Client,
	cfg Config,
	from, subject, body, receivedAt string,
	existing []ExistingSubscription,
	recentThreads []EmailThreadHint,
	lang string,
	now time.Time,
) (*EmailBillResult, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	langDirective := "Write summary in concise English (<= 24 words)."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		langDirective = "请用简洁中文撰写 summary（30 字以内）。"
	}

	sysPrompt := "You are the RedTeaBill billing email parser and lifecycle classifier.\n" +
		"Classify each email into exactly one stage:\n" +
		"- notice: upcoming renewal, unpaid invoice, payment due reminder, or order awaiting payment.\n" +
		"- paid: payment receipt, charge confirmation, invoice marked paid.\n" +
		"- confirmed: service renewed, order completed, domain renewed, delivery/activation confirmation after payment.\n" +
		"- irrelevant: marketing, newsletters, OTP/login alerts, security notices, or non-billing mail.\n" +
		"Rules:\n" +
		"- If the email belongs to the same invoice/order as an item in recent_threads, set matched_thread_key to that exact invoice_key.\n" +
		"- If it matches an existing subscription in existing_subscriptions, set entry.matched_subscription_id.\n" +
		"- For notice, paid, or confirmed, populate entry with action=add_bill (when renewing/paying an existing sub) or create_subscription_and_bill (when clearly a brand-new subscription), plus vendor, amount, currency (ISO 4217), paid_date/period_start/period_end/next_renewal_date.\n" +
		"- For irrelevant, omit entry.\n" +
		"- " + langDirective + "\n" +
		"- Wrap your response in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"stage":"notice|paid|confirmed|irrelevant","vendor":"...","invoice_number":"...","amount":0,"currency":"USD","due_date":"YYYY-MM-DD","paid_date":"YYYY-MM-DD","period_start":"YYYY-MM-DD","period_end":"YYYY-MM-DD","matched_thread_key":"","summary":"...","entry":{"action":"add_bill","matched_subscription_id":"","name":"...","category":"vps","vendor":"...","currency":"USD","amount":0,"paid_amount":0,"paid_date":"YYYY-MM-DD","period_start":"","period_end":"","billing_cycle":"annual","next_renewal_date":"","advance_renewal":true}}`

	payloadObj := map[string]any{
		"as_of_date":             now.UTC().Format("2006-01-02"),
		"email": map[string]string{
			"from":        strings.TrimSpace(from),
			"subject":     strings.TrimSpace(subject),
			"received_at": strings.TrimSpace(receivedAt),
			"body":        strings.TrimSpace(body),
		},
		"existing_subscriptions": existing,
		"recent_threads":         recentThreads,
	}
	userBytes, err := json.Marshal(payloadObj)
	if err != nil {
		return nil, fmt.Errorf("marshal email parse context: %w", err)
	}

	rawText, err := completeText(ctx, client, cfg, sysPrompt, string(userBytes), nil)
	if err != nil {
		return nil, err
	}
	jsonBytes, err := extractJSONPayloadWithKeys(rawText, emailBillSchemaKeys)
	if err != nil {
		return nil, err
	}
	var parsed EmailBillResult
	if err := json.Unmarshal(jsonBytes, &parsed); err != nil {
		return nil, fmt.Errorf("decode email bill result: %w", err)
	}

	parsed.Stage = strings.ToLower(strings.TrimSpace(parsed.Stage))
	if !validEmailStages[parsed.Stage] {
		parsed.Stage = "irrelevant"
	}
	parsed.Vendor = strings.TrimSpace(parsed.Vendor)
	parsed.InvoiceNumber = strings.TrimSpace(parsed.InvoiceNumber)
	parsed.Currency = strings.ToUpper(strings.TrimSpace(parsed.Currency))
	if math.IsNaN(parsed.Amount) || math.IsInf(parsed.Amount, 0) || parsed.Amount < 0 {
		parsed.Amount = 0
	}
	parsed.DueDate = cleanISODate(parsed.DueDate)
	parsed.PaidDate = cleanISODate(parsed.PaidDate)
	parsed.PeriodStart = cleanISODate(parsed.PeriodStart)
	parsed.PeriodEnd = cleanISODate(parsed.PeriodEnd)
	parsed.MatchedThreadKey = strings.TrimSpace(parsed.MatchedThreadKey)
	parsed.Summary = strings.TrimSpace(parsed.Summary)
	parsed.Model = effectiveModelName(cfg)

	if parsed.Stage == "irrelevant" {
		parsed.Entry = nil
		return &parsed, nil
	}
	if parsed.Entry != nil {
		if parsed.Entry.Vendor == "" && parsed.Vendor != "" {
			parsed.Entry.Vendor = parsed.Vendor
		}
		if parsed.Entry.Currency == "" && parsed.Currency != "" {
			parsed.Entry.Currency = parsed.Currency
		}
		if parsed.Entry.PaidAmount <= 0 && parsed.Amount > 0 {
			parsed.Entry.PaidAmount = parsed.Amount
		}
		if parsed.Entry.Amount <= 0 && parsed.Amount > 0 {
			parsed.Entry.Amount = parsed.Amount
		}
		if parsed.Entry.PaidDate == "" && parsed.PaidDate != "" {
			parsed.Entry.PaidDate = parsed.PaidDate
		}
		if parsed.Entry.PeriodStart == "" && parsed.PeriodStart != "" {
			parsed.Entry.PeriodStart = parsed.PeriodStart
		}
		if parsed.Entry.PeriodEnd == "" && parsed.PeriodEnd != "" {
			parsed.Entry.PeriodEnd = parsed.PeriodEnd
		}
		NormalizeParsedItem(parsed.Entry)
		if parsed.Vendor == "" {
			parsed.Vendor = parsed.Entry.Vendor
		}
		if parsed.Currency == "" {
			parsed.Currency = parsed.Entry.Currency
		}
		if parsed.Amount <= 0 {
			if parsed.Entry.PaidAmount > 0 {
				parsed.Amount = parsed.Entry.PaidAmount
			} else {
				parsed.Amount = parsed.Entry.Amount
			}
		}
	}
	return &parsed, nil
}
