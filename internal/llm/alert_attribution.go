package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// GenerateAlertAttribution creates a concise 2-3 line root-cause and stop-loss summary
// attached to outgoing alert notifications. Returns plain text capped at 400 runes.
func GenerateAlertAttribution(ctx context.Context, client *http.Client, cfg Config, ruleType, title, message string, snap InsightsSnapshot, lang string, now time.Time) (string, error) {
	if !cfg.IsReady() {
		return "", fmt.Errorf("AI assistant is not configured")
	}
	if snap.AsOfDate == "" {
		snap.AsOfDate = now.UTC().Format("2006-01-02")
	}
	if strings.TrimSpace(snap.DisplayCurrency) == "" {
		snap.DisplayCurrency = "CNY"
	}

	langDirective := "Reply in crisp plain-text English (2-3 short lines, max 300 chars, no Markdown headings or HTML)."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		langDirective = "请用简洁纯文本中文回复（2-3 行短句，不超过 220 字，不要使用 Markdown 标题或 HTML 标签）。"
	}

	sysPrompt := "You are a FinOps alert triage assistant for RedTeaBill. " +
		"Given a triggered alert and a sanitized telemetry snapshot, explain the likely root cause, " +
		"relevant trend or projected impact (e.g. electricity tier threshold, cloud service spike, traffic pace), " +
		"and one concrete stop-loss action.\n" +
		"Strict rules:\n" +
		"- ONLY cite numbers and names present in the alert or JSON snapshot; never invent figures.\n" +
		"- When traffic_collected=false, never interpret used_gb=0 as zero traffic.\n" +
		"- When usage_only=true (AI) or balance_supported=false (cloud), never treat 0 balance as low balance.\n" +
		"- " + langDirective

	snapJSON, err := json.Marshal(snap)
	if err != nil {
		return "", err
	}
	userText := fmt.Sprintf("Alert Rule: %s\nTitle: %s\nMessage: %s\n\nTelemetry Snapshot (%s, as of %s):\n%s",
		ruleType, title, message, snap.DisplayCurrency, snap.AsOfDate, string(snapJSON))

	rawText, err := completeText(ctx, client, cfg, sysPrompt, userText, nil)
	if err != nil {
		return "", err
	}
	clean := strings.TrimSpace(stripThinkBlocks(rawText))
	if strings.HasPrefix(clean, jsonFence) {
		body := strings.TrimPrefix(clean, jsonFence)
		if nl := strings.IndexByte(body, '\n'); nl >= 0 {
			firstLine := strings.TrimSpace(body[:nl])
			if !strings.Contains(firstLine, " ") && len(firstLine) <= 16 {
				body = body[nl+1:]
			}
		}
		clean = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(body), jsonFence))
	}
	if clean == "" {
		return "", nil
	}
	runes := []rune(clean)
	if len(runes) > 400 {
		clean = strings.TrimSpace(string(runes[:400])) + "…"
	}
	return clean, nil
}
