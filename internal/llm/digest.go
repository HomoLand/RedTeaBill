package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// DigestReport is a compact periodic summary suitable for Telegram or Webhook push delivery.
type DigestReport struct {
	Title       string `json:"title"`
	Body        string `json:"body"`
	Severity    string `json:"severity"` // info | warning
	PeriodKey   string `json:"period_key"`
	Schedule    string `json:"schedule"` // monthly | weekly
	GeneratedAt string `json:"generated_at"`
	Model       string `json:"model"`
	Language    string `json:"language"`
}

var digestSchemaKeys = []string{"title", "body"}

// GenerateDigest summarizes a sanitized FinOps snapshot into a mobile-friendly push digest.
func GenerateDigest(ctx context.Context, client *http.Client, cfg Config, snap InsightsSnapshot, schedule, periodKey, lang string, now time.Time) (*DigestReport, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	normSchedule := "monthly"
	if strings.EqualFold(strings.TrimSpace(schedule), "weekly") {
		normSchedule = "weekly"
	}
	normLang := "en"
	langDirective := "Write title and body in crisp, readable English suitable for a mobile push message (under 180 words)."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		normLang = "zh"
		langDirective = "请用简洁、适合手机推送阅读的中文撰写 title 和 body（不超过 350 字，合理分段并使用短要点）。"
	}
	if snap.AsOfDate == "" {
		snap.AsOfDate = now.UTC().Format("2006-01-02")
	}
	if strings.TrimSpace(snap.DisplayCurrency) == "" {
		snap.DisplayCurrency = "CNY"
	}

	periodLabel := normSchedule
	if normLang == "zh" {
		if normSchedule == "weekly" {
			periodLabel = "周报"
		} else {
			periodLabel = "月报"
		}
	}

	sysPrompt := "You are a personal & homelab FinOps digest writer for RedTeaBill. " +
		"Summarize the provided JSON telemetry snapshot into a crisp " + periodLabel + " push notification covering: " +
		"(1) spend vs budget and MoM change (only if present), " +
		"(2) top spend drivers or anomalies, " +
		"(3) key upcoming renewals within 30 days (only if present), and " +
		"(4) idle/underutilized VPS alerts (considering period_start/period_end cycle progress; NEVER treat traffic_collected=false as zero traffic or idle; never invent omitted CPU/Mem/Disk metrics), and " +
		"(5) electricity tier threshold proximity & historical kWh trend if present. " +
		"Strict rules:\n" +
		"- ONLY cite numbers, names, and facts present in the JSON snapshot; never invent figures or mention excluded scopes.\n" +
		"- Never treat usage_only=true (AI) or balance_supported=false (cloud) as a zero/low balance.\n" +
		"- Plain text only inside body (no Markdown headings or HTML tags; short bullet lines starting with '- ' are fine).\n" +
		"- Set severity to 'warning' if budget is exceeded/near limit or high-priority idle/renewal risks exist; otherwise 'info'.\n" +
		"- " + langDirective + "\n" +
		"- Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"title":"...","body":"...","severity":"info|warning"}`

	snapJSON, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("marshal digest snapshot: %w", err)
	}
	userText := fmt.Sprintf("Schedule: %s (%s)\nSnapshot (%s, as of %s):\n%s", normSchedule, periodKey, snap.DisplayCurrency, snap.AsOfDate, string(snapJSON))

	rawText, err := completeText(ctx, client, cfg, sysPrompt, userText, nil)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayloadWithKeys(rawText, digestSchemaKeys)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Title    string `json:"title"`
		Body     string `json:"body"`
		Severity string `json:"severity"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("decode digest report: %w", err)
	}
	title := strings.TrimSpace(parsed.Title)
	body := strings.TrimSpace(parsed.Body)
	if title == "" || body == "" {
		return nil, fmt.Errorf("LLM returned an empty digest")
	}
	sev := strings.ToLower(strings.TrimSpace(parsed.Severity))
	if sev != "warning" {
		sev = "info"
	}
	modelName := effectiveModelName(cfg)
	return &DigestReport{
		Title:       title,
		Body:        body,
		Severity:    sev,
		PeriodKey:   periodKey,
		Schedule:    normSchedule,
		GeneratedAt: now.UTC().Format(time.RFC3339),
		Model:       modelName,
		Language:    normLang,
	}, nil
}

func effectiveModelName(cfg Config) string {
	m := strings.TrimSpace(cfg.Model)
	if m != "" {
		return m
	}
	if strings.EqualFold(cfg.Provider, "gemini") {
		return "gemini-2.0-flash"
	}
	return "gpt-4o-mini"
}
