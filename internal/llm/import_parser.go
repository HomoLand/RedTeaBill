package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const maxImportStatementBytes = 64 * 1024

// ParseBulkStatement parses messy CSV, Markdown, Notion, Alipay/WeChat, or card statement text
// into normalized, deduplicated entry drafts ready for human review before persisting.
func ParseBulkStatement(ctx context.Context, client *http.Client, cfg Config, content, filename string, existing []ExistingSubscription, now time.Time) (*ParsedEntryResult, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return nil, fmt.Errorf("statement content is required")
	}
	if len(trimmed) > maxImportStatementBytes {
		return nil, fmt.Errorf("statement content exceeds 64 KB limit")
	}

	sysPrompt := "You are a bulk billing statement & subscription list parser for RedTeaBill. Today is " + now.UTC().Format("2006-01-02") + ".\n" +
		"The input may be a messy CSV export (Alipay, WeChat Pay, bank/credit card), Markdown table, Notion note, or plain-text list.\n" +
		"Additional bulk-import rules:\n" +
		"- Skip header rows, balance summaries, internal transfers, failed/canceled payments, and pure refunds unless clearly describing an expense discount.\n" +
		"- Deduplicate identical duplicate rows appearing twice.\n" +
		"- Distinguish recurring subscriptions (VPS, domain, AI membership, SaaS, media, telecom) from standalone one-off bills (electricity, hardware, one-time orders).\n" +
		"- Return at most 50 distinct entries inside \"items\".\n\n" +
		jsonFormatPrompt()

	if len(existing) > 0 {
		capped := existing
		if len(capped) > 100 {
			capped = capped[:100]
		}
		subsJSON, _ := json.Marshal(capped)
		sysPrompt += fmt.Sprintf(
			"\n\nExisting subscriptions (JSON, non-secret metadata): %s\nRouting rules:\n- Matched recurring payment -> \"add_bill\" with matched_subscription_id.\n- Matched overview without payment -> \"update_subscription\".\n- New recurring subscription with confirmed payment -> \"create_subscription_and_bill\".\n- New recurring subscription without confirmed payment -> \"create_subscription\".\n- Standalone/one-off/electricity bill -> \"add_bill\".",
			string(subsJSON),
		)
	}

	userText := trimmed
	if fn := strings.TrimSpace(filename); fn != "" {
		fn = strings.ReplaceAll(strings.ReplaceAll(fn, "\r", ""), "\n", "")
		fn = clampRunes(fn, 120)
		userText = fmt.Sprintf("File: %s\n\n%s", fn, trimmed)
	}

	rawText, err := completeText(ctx, client, cfg, sysPrompt, userText, nil)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayload(rawText)
	if err != nil {
		return nil, err
	}
	dec, err := decodeParsedJSON(payload)
	if err != nil {
		return nil, err
	}
	return reconcileAll(dec, existing, trimmed, now), nil
}
