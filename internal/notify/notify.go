package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"text/template"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/currency"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

// AlertPayload is the normalized notification payload passed to every notifier channel.
type AlertPayload struct {
	RuleType  string `json:"rule_type"`
	EntityKey string `json:"entity_key"`
	Severity  string `json:"severity"` // info | warning | critical
	Title     string `json:"title"`
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
}

// ValidateHTTPURL requires an http/https URL with a non-empty host and no CRLF control characters.
// Private/homelab IP ranges are intentionally allowed.
func ValidateHTTPURL(raw string) error {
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

func redactToken(err error, token string) error {
	if err == nil || len(token) < 4 {
		return err
	}
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), token, "***"))
}

func redactHeaderValues(msg string, headers map[string]string) string {
	out := msg
	for _, v := range headers {
		if len(v) >= 4 {
			out = strings.ReplaceAll(out, v, "***")
		}
	}
	return out
}

// Channel defines the extensible notification backend interface (Telegram, Webhook, Feishu, Bark, Email).
type Channel interface {
	Type() string
	Send(ctx context.Context, payload AlertPayload) error
}

// TelegramNotifier sends HTML-formatted alerts via Telegram Bot API.
type TelegramNotifier struct {
	Client   *http.Client
	APIBase  string
	BotToken string
	ChatID   string
	ThreadID string
}

func (t *TelegramNotifier) Type() string { return "telegram" }

func (t *TelegramNotifier) Send(ctx context.Context, p AlertPayload) error {
	if strings.TrimSpace(t.BotToken) == "" || strings.TrimSpace(t.ChatID) == "" {
		return fmt.Errorf("telegram bot_token and chat_id are required")
	}
	if strings.ContainsAny(t.BotToken, "/?#\\\r\n") {
		return fmt.Errorf("invalid telegram bot_token")
	}
	base := strings.TrimRight(t.APIBase, "/")
	if base == "" {
		base = "https://api.telegram.org"
	} else if err := ValidateHTTPURL(base); err != nil {
		return fmt.Errorf("invalid telegram api_base: %w", err)
	}
	icon := "ℹ️"
	if p.Severity == "warning" {
		icon = "⚠️"
	} else if p.Severity == "critical" {
		icon = "🚨"
	}
	text := fmt.Sprintf("%s <b>%s</b>\n%s", icon, html.EscapeString(p.Title), html.EscapeString(p.Message))
	bodyMap := map[string]any{
		"chat_id":    t.ChatID,
		"text":       text,
		"parse_mode": "HTML",
	}
	if strings.TrimSpace(t.ThreadID) != "" {
		bodyMap["message_thread_id"] = t.ThreadID
	}
	b, _ := json.Marshal(bodyMap)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/bot%s/sendMessage", base, t.BotToken), bytes.NewReader(b))
	if err != nil {
		return redactToken(err, t.BotToken)
	}
	req.Header.Set("Content-Type", "application/json")
	cli := t.Client
	if cli == nil {
		cli = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return redactToken(err, t.BotToken)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		return redactToken(fmt.Errorf("telegram HTTP %d: %s", resp.StatusCode, string(raw)), t.BotToken)
	}
	return nil
}

// WebhookNotifier sends customizable JSON webhooks with optional headers & template.
type WebhookNotifier struct {
	Client   *http.Client
	URL      string
	Method   string
	Headers  map[string]string
	Template string
}

func (w *WebhookNotifier) Type() string { return "webhook" }

func (w *WebhookNotifier) Send(ctx context.Context, p AlertPayload) error {
	if strings.TrimSpace(w.URL) == "" {
		return fmt.Errorf("webhook url is required")
	}
	if err := ValidateHTTPURL(w.URL); err != nil {
		return fmt.Errorf("invalid webhook url: %w", err)
	}
	method := strings.ToUpper(strings.TrimSpace(w.Method))
	if method == "" {
		method = http.MethodPost
	}
	if method != http.MethodPost && method != http.MethodPut && method != http.MethodPatch {
		return fmt.Errorf("webhook method must be POST, PUT, or PATCH")
	}
	var payloadBytes []byte
	if strings.TrimSpace(w.Template) != "" {
		tpl, err := template.New("wh").Parse(w.Template)
		if err != nil {
			return fmt.Errorf("invalid webhook template: %w", err)
		}
		var buf bytes.Buffer
		if err := tpl.Execute(&buf, p); err != nil {
			return fmt.Errorf("render webhook template: %w", err)
		}
		payloadBytes = buf.Bytes()
	} else {
		payloadBytes, _ = json.Marshal(p)
	}
	req, err := http.NewRequestWithContext(ctx, method, w.URL, bytes.NewReader(payloadBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range w.Headers {
		if strings.ContainsAny(k, "\r\n") || strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("invalid webhook header control characters")
		}
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	cli := w.Client
	if cli == nil {
		cli = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("webhook HTTP %d: %s", resp.StatusCode, redactHeaderValues(string(raw), w.Headers))
	}
	return nil
}

// BuildNotifier constructs a Channel implementation from DB config and decrypted secrets.
func BuildNotifier(ch db.NotificationChannel, secrets map[string]string, client *http.Client) (Channel, error) {
	cfg := map[string]any{}
	if strings.TrimSpace(ch.ConfigJSON) != "" {
		_ = json.Unmarshal([]byte(ch.ConfigJSON), &cfg)
	}
	str := func(k string) string {
		if v, ok := cfg[k]; ok && v != nil {
			return strings.TrimSpace(fmt.Sprint(v))
		}
		return ""
	}
	switch strings.ToLower(ch.Type) {
	case "telegram":
		return &TelegramNotifier{
			Client:   client,
			APIBase:  str("api_base"),
			BotToken: secrets["bot_token"],
			ChatID:   str("chat_id"),
			ThreadID: str("thread_id"),
		}, nil
	case "webhook":
		hdrs := map[string]string{}
		if rawHdr, ok := cfg["headers"].(map[string]any); ok {
			for k, v := range rawHdr {
				hdrs[k] = fmt.Sprint(v)
			}
		}
		if secHdr := strings.TrimSpace(secrets["auth_header_value"]); secHdr != "" {
			hdrName := str("auth_header_name")
			if hdrName == "" {
				hdrName = "Authorization"
			}
			hdrs[hdrName] = secHdr
		}
		return &WebhookNotifier{
			Client:   client,
			URL:      str("url"),
			Method:   str("method"),
			Headers:  hdrs,
			Template: str("template"),
		}, nil
	default:
		return nil, fmt.Errorf("unsupported notification channel type: %s", ch.Type)
	}
}

// PowerTierAlertInfo carries the subset of annual electricity tier-jump forecast needed by alert evaluation.
type PowerTierAlertInfo struct {
	CurrentTier         int
	YTDKWh              float64
	RemainingKWh        float64
	DaysUntilJump       int
	EstimatedJumpDate   string
	WillJumpThisYear    bool
	AlreadyMaxTier      bool
	DeltaPer100WMonthly float64
	Currency            string
}

// Evaluator evaluates all alert rules against DB state with per-day deduplication.
type Evaluator struct {
	Store              *db.DB
	Cipher             *crypto.Cipher
	FX                 *currency.Service
	HTTPClient         *http.Client
	BaseCurrency       func(ctx context.Context, userID string) string
	AccountingCurrency func(ctx context.Context, userID string) string
	Budget             func(ctx context.Context, userID string) float64
	TotalSpend         func(ctx context.Context, userID string) float64
	AttributeAlert     func(ctx context.Context, userID string, alert AlertPayload) string
	PowerTierForecast  func(ctx context.Context, userID string) *PowerTierAlertInfo
}

func (e *Evaluator) Evaluate(ctx context.Context, userID string, now time.Time) (int, error) {
	rules, err := e.Store.ListAlertRules(ctx, userID)
	if err != nil {
		return 0, err
	}
	ruleMap := map[string]db.AlertRule{}
	for _, r := range rules {
		ruleMap[r.RuleType] = r
	}

	baseCur := "CNY"
	if e.BaseCurrency != nil {
		baseCur = e.BaseCurrency(ctx, userID)
	}
	acctCur := baseCur
	if e.AccountingCurrency != nil {
		if ac := strings.ToUpper(strings.TrimSpace(e.AccountingCurrency(ctx, userID))); ac != "" {
			acctCur = ac
		}
	}
	if strings.EqualFold(acctCur, "RTB") {
		acctCur = "CNY"
	}
	sources, sourcesErr := e.Store.ListDataSources(ctx, userID)
	sourceNames := map[string]string{}
	if sourcesErr == nil {
		for _, ds := range sources {
			if nm := strings.TrimSpace(ds.Name); nm != "" {
				sourceNames[ds.ID] = nm
			}
		}
	}
	var alerts []AlertPayload
	ts := now.UTC().Format(time.RFC3339)

	// 1. Expiry reminders (subscriptions & domains)
	if r, ok := ruleMap["expiry_reminder"]; ok && r.Enabled {
		daysList := parseDaysThreshold(r.ThresholdJSON, []int{30, 7, 1})
		maxDay := 0
		for _, d := range daysList {
			if d > maxDay {
				maxDay = d
			}
		}
		seenDomains := map[string]bool{}
		if subs, err := e.Store.ListSubscriptions(ctx, userID); err == nil {
			for _, s := range subs {
				if strings.EqualFold(s.Category, "domain") && (s.Status != "active" || strings.TrimSpace(s.NextRenewalDate) != "") {
					if le := strings.ToLower(strings.TrimSpace(s.LinkedEntity)); le != "" {
						seenDomains[le] = true
					}
					if nm := strings.ToLower(strings.TrimSpace(s.Name)); nm != "" {
						seenDomains[nm] = true
					}
				}
				if s.Status != "active" || s.NextRenewalDate == "" {
					continue
				}
				left, ok := renewal.DaysUntil(s.NextRenewalDate, now)
				if !ok || left < 0 || left > maxDay {
					continue
				}
				if matchedDay := matchReminderBucket(left, daysList); matchedDay >= 0 {
					sev := "warning"
					if left <= 7 {
						sev = "critical"
					}
					alerts = append(alerts, AlertPayload{
						RuleType:  "expiry_reminder",
						EntityKey: fmt.Sprintf("sub:%s:d%d", s.ID, matchedDay),
						Severity:  sev,
						Title:     fmt.Sprintf("Subscription expiring in %d day(s): %s", left, s.Name),
						Message:   fmt.Sprintf("%s (%s) renews on %s for %.2f %s", s.Name, s.Vendor, s.NextRenewalDate, s.Amount, s.Currency),
						Timestamp: ts,
					})
				}
			}
		}
		if doms, err := e.Store.ListDomainRecords(ctx, userID); err == nil {
			for _, dom := range doms {
				if dom.ExpiresAt == "" || seenDomains[strings.ToLower(strings.TrimSpace(dom.Domain))] {
					continue
				}
				left, ok := renewal.DaysUntil(dom.ExpiresAt, now)
				if !ok || left < 0 || left > maxDay {
					continue
				}
				if matchedDay := matchReminderBucket(left, daysList); matchedDay >= 0 {
					sev := "warning"
					if left <= 7 {
						sev = "critical"
					}
					alerts = append(alerts, AlertPayload{
						RuleType:  "expiry_reminder",
						EntityKey: fmt.Sprintf("domain:%s:d%d", dom.Domain, matchedDay),
						Severity:  sev,
						Title:     fmt.Sprintf("Domain expiring in %d day(s): %s", left, dom.Domain),
						Message:   fmt.Sprintf("Domain %s (Registrar: %s) expires on %s", dom.Domain, dom.Registrar, dom.ExpiresAt[:minLen(10, len(dom.ExpiresAt))]),
						Timestamp: ts,
					})
				}
			}
		}
	}

	// 2. Cloud low balance
	if r, ok := ruleMap["cloud_low_balance"]; ok && r.Enabled {
		minBal := parseFloatField(r.ThresholdJSON, "min_balance", 100)
		threshCur := strings.ToUpper(strings.TrimSpace(parseStringField(r.ThresholdJSON, "currency", acctCur)))
		if threshCur == "" || threshCur == "RTB" {
			threshCur = acctCur
		}
		if snaps, err := e.Store.ListLatestCloudSnapshots(ctx, userID); err == nil {
			for _, s := range snaps {
				if e.FX == nil && !strings.EqualFold(s.Currency, threshCur) {
					continue
				}
				balThresh := s.Balance
				if e.FX != nil {
					balThresh = e.FX.Convert(s.Balance, s.Currency, threshCur)
				}
				if s.Balance > 0 && balThresh < minBal {
					acctName := s.AccountName
					if nm := sourceNames[s.SourceID]; nm != "" {
						acctName = nm
					}
					alerts = append(alerts, AlertPayload{
						RuleType:  "cloud_low_balance",
						EntityKey: "cloud:" + s.SourceID,
						Severity:  "warning",
						Title:     fmt.Sprintf("Low cloud balance: %s", acctName),
						Message:   fmt.Sprintf("%s (%s) balance is %.2f %s (≈ %.2f %s < %.2f %s)", acctName, s.Provider, s.Balance, s.Currency, balThresh, threshCur, minBal, threshCur),
						Timestamp: ts,
					})
				}
			}
		}
	}

	// 3. AI low balance (skip usage_only post-paid accounts such as OpenAI org costs without prepaid budget)
	if r, ok := ruleMap["ai_low_balance"]; ok && r.Enabled {
		minBal := parseFloatField(r.ThresholdJSON, "min_balance", 30)
		threshCur := strings.ToUpper(strings.TrimSpace(parseStringField(r.ThresholdJSON, "currency", acctCur)))
		if threshCur == "" || threshCur == "RTB" {
			threshCur = acctCur
		}
		if snaps, err := e.Store.ListLatestAICreditSnapshots(ctx, userID); err == nil {
			for _, s := range snaps {
				if isUsageOnlyExtra(s.ExtraJSON) {
					continue
				}
				if e.FX == nil && !strings.EqualFold(s.Currency, threshCur) {
					continue
				}
				balThresh := s.RemainingBalance
				if e.FX != nil {
					balThresh = e.FX.Convert(s.RemainingBalance, s.Currency, threshCur)
				}
				if balThresh < minBal {
					acctName := s.AccountName
					if nm := sourceNames[s.SourceID]; nm != "" {
						acctName = nm
					}
					alerts = append(alerts, AlertPayload{
						RuleType:  "ai_low_balance",
						EntityKey: "ai:" + s.SourceID,
						Severity:  "warning",
						Title:     fmt.Sprintf("Low AI credit balance: %s", acctName),
						Message:   fmt.Sprintf("%s (%s) balance is %.2f %s (≈ %.2f %s < %.2f %s)", acctName, s.Provider, s.RemainingBalance, s.Currency, balThresh, threshCur, minBal, threshCur),
						Timestamp: ts,
					})
				}
			}
		}
	}

	// 4. Monthly budget exceeded
	if r, ok := ruleMap["monthly_budget_exceeded"]; ok && r.Enabled && e.Budget != nil && e.TotalSpend != nil {
		pct := parseFloatField(r.ThresholdJSON, "percent", 100)
		budget := e.Budget(ctx, userID)
		total := e.TotalSpend(ctx, userID)
		if budget > 0 && total >= budget*pct/100.0 {
			alerts = append(alerts, AlertPayload{
				RuleType:  "monthly_budget_exceeded",
				EntityKey: "budget:" + now.UTC().Format("2006-01"),
				Severity:  "critical",
				Title:     "Monthly FinOps budget exceeded",
				Message:   fmt.Sprintf("Current spend %.2f %s reached %.1f%% of monthly budget %.2f %s", total, baseCur, (total/budget)*100, budget, baseCur),
				Timestamp: ts,
			})
		}
	}

	// 5. Data source consecutive sync failures
	if r, ok := ruleMap["sync_failure"]; ok && r.Enabled {
		limit := int(parseFloatField(r.ThresholdJSON, "consecutive_failures", 3))
		if limit < 1 {
			limit = 1
		}
		if sourcesErr == nil {
			for _, ds := range sources {
				if ds.Enabled && ds.ConsecutiveFailures >= limit {
					alerts = append(alerts, AlertPayload{
						RuleType:  "sync_failure",
						EntityKey: "source:" + ds.ID,
						Severity:  "critical",
						Title:     fmt.Sprintf("Data source sync failing: %s", ds.Name),
						Message:   fmt.Sprintf("%s (%s) failed %d times in a row: %s", ds.Name, ds.Provider, ds.ConsecutiveFailures, ds.LastError),
						Timestamp: ts,
					})
				}
			}
		}
	}

	// 6. VPS monthly traffic high (panel snapshots take precedence over Prometheus snapshots for the same subscription)
	if r, ok := ruleMap["vps_traffic_high"]; ok && r.Enabled {
		thresh := parseFloatField(r.ThresholdJSON, "percent", 85)
		seenPanelSubIDs := map[string]bool{}
		if panelSnaps, err := e.Store.ListPanelTrafficSnapshots(ctx, userID); err == nil {
			subs, _ := e.Store.ListSubscriptions(ctx, userID)
			for _, pt := range panelSnaps {
				if pt.QuotaGB <= 0 && pt.UsedGB <= 0 {
					continue
				}
				matchedSub := db.MatchPanelSubscription(pt, subs)
				if matchedSub != nil {
					seenPanelSubIDs[matchedSub.ID] = true
				}
				if pt.QuotaGB > 0 && pt.PercentUsed >= thresh {
					displayName, displayVendor, _ := db.ResolvePanelDisplay(pt, matchedSub)
					alerts = append(alerts, AlertPayload{
						RuleType:  "vps_traffic_high",
						EntityKey: "panel:" + pt.SourceID + ":" + pt.ServerID,
						Severity:  "warning",
						Title:     fmt.Sprintf("VPS traffic high: %s (%.1f%%)", displayName, pt.PercentUsed),
						Message:   fmt.Sprintf("Server %s (%s) used %.2f / %.2f GB (%.1f%% >= %.0f%%)", displayName, displayVendor, pt.UsedGB, pt.QuotaGB, pt.PercentUsed, thresh),
						Timestamp: ts,
					})
				}
			}
		}
		if snaps, err := e.Store.ListLatestVPSTrafficSnapshots(ctx, userID); err == nil {
			for _, v := range snaps {
				if seenPanelSubIDs[v.SubscriptionID] {
					continue
				}
				if v.QuotaGB > 0 && v.PercentUsed >= thresh {
					alerts = append(alerts, AlertPayload{
						RuleType:  "vps_traffic_high",
						EntityKey: "vps:" + v.SubscriptionID,
						Severity:  "warning",
						Title:     fmt.Sprintf("VPS traffic high: %s (%.1f%%)", v.NodeName, v.PercentUsed),
						Message:   fmt.Sprintf("Node %s used %.2f / %.2f GB (%.1f%% >= %.0f%%)", v.NodeName, v.UsedGB, v.QuotaGB, v.PercentUsed, thresh),
						Timestamp: ts,
					})
				}
			}
		}
	}

	// 7. Spend velocity (burn rate) spike across cloud & AI snapshots
	if r, ok := ruleMap["spend_velocity_spike"]; ok && r.Enabled {
		mult := parseFloatField(r.ThresholdJSON, "multiplier", 3.0)
		minDaily := parseFloatField(r.ThresholdJSON, "min_daily_amount", 5.0)
		threshCur := strings.ToUpper(strings.TrimSpace(parseStringField(r.ThresholdJSON, "currency", "USD")))
		if threshCur == "" || threshCur == "RTB" {
			threshCur = "USD"
		}
		cutoff := now.UTC().Add(-14 * 24 * time.Hour).Format(time.RFC3339)

		if cloudHist, err := e.Store.ListCloudSnapshotsSince(ctx, userID, cutoff); err == nil {
			bySrc := map[string][]db.CloudSnapshot{}
			for _, s := range cloudHist {
				bySrc[s.SourceID] = append(bySrc[s.SourceID], s)
			}
			for srcID, list := range bySrc {
				pts := make([]renewal.SpendPoint, 0, len(list))
				for _, s := range list {
					tParsed, err := time.Parse(time.RFC3339, s.SyncedAt)
					if err != nil {
						continue
					}
					pts = append(pts, renewal.SpendPoint{
						Timestamp:        tParsed,
						CumulativeSpend:  s.MTDSpend,
						RemainingBalance: s.Balance,
					})
				}
				last := list[len(list)-1]
				minDailyNative := minDaily
				if e.FX != nil && !strings.EqualFold(last.Currency, threshCur) {
					minDailyNative = e.FX.Convert(minDaily, threshCur, last.Currency)
				}
				br := renewal.EvaluateBurnRate(pts, mult, minDailyNative, now)
				if br.IsSpike {
					acctName := last.AccountName
					if nm := sourceNames[srcID]; nm != "" {
						acctName = nm
					}
					runwayMsg := ""
					if br.RunwayHours > 0 {
						runwayMsg = fmt.Sprintf(", est. runway %.0fh", br.RunwayHours)
					}
					alerts = append(alerts, AlertPayload{
						RuleType:  "spend_velocity_spike",
						EntityKey: "cloud:" + srcID,
						Severity:  "critical",
						Title:     fmt.Sprintf("Spend spike: %s (%.1fx)", acctName, br.SpikeRatio),
						Message:   fmt.Sprintf("%s 24h burn rate %.2f %s/day vs %.2f %s/day baseline (%.1fx%s)", acctName, br.DailyRate24h, last.Currency, br.BaselineDailyRate, last.Currency, br.SpikeRatio, runwayMsg),
						Timestamp: ts,
					})
				}
			}
		}

		if aiHist, err := e.Store.ListAICreditSnapshotsSince(ctx, userID, cutoff); err == nil {
			bySrc := map[string][]db.AICreditSnapshot{}
			for _, s := range aiHist {
				bySrc[s.SourceID] = append(bySrc[s.SourceID], s)
			}
			for srcID, list := range bySrc {
				pts := make([]renewal.SpendPoint, 0, len(list))
				for _, s := range list {
					tParsed, err := time.Parse(time.RFC3339, s.SyncedAt)
					if err != nil {
						continue
					}
					pts = append(pts, renewal.SpendPoint{
						Timestamp:        tParsed,
						CumulativeSpend:  s.TotalUsage,
						RemainingBalance: s.RemainingBalance,
					})
				}
				last := list[len(list)-1]
				minDailyNative := minDaily
				if e.FX != nil && !strings.EqualFold(last.Currency, threshCur) {
					minDailyNative = e.FX.Convert(minDaily, threshCur, last.Currency)
				}
				br := renewal.EvaluateBurnRate(pts, mult, minDailyNative, now)
				if br.IsSpike {
					acctName := last.AccountName
					if nm := sourceNames[srcID]; nm != "" {
						acctName = nm
					}
					runwayMsg := ""
					if br.RunwayHours > 0 {
						runwayMsg = fmt.Sprintf(", est. runway %.0fh", br.RunwayHours)
					}
					alerts = append(alerts, AlertPayload{
						RuleType:  "spend_velocity_spike",
						EntityKey: "ai:" + srcID,
						Severity:  "critical",
						Title:     fmt.Sprintf("AI spend spike: %s (%.1fx)", acctName, br.SpikeRatio),
						Message:   fmt.Sprintf("%s 24h burn rate %.2f %s/day vs %.2f %s/day baseline (%.1fx%s)", acctName, br.DailyRate24h, last.Currency, br.BaselineDailyRate, last.Currency, br.SpikeRatio, runwayMsg),
						Timestamp: ts,
					})
				}
			}
		}
	}

	// 8. Annual tiered electricity jump-tier prediction
	if r, ok := ruleMap["power_tier_jump"]; ok && r.Enabled && e.PowerTierForecast != nil {
		daysBefore := int(parseFloatField(r.ThresholdJSON, "days_before", 14))
		if daysBefore < 1 {
			daysBefore = 14
		}
		if f := e.PowerTierForecast(ctx, userID); f != nil && !f.AlreadyMaxTier && f.WillJumpThisYear && f.DaysUntilJump <= daysBefore {
			alerts = append(alerts, AlertPayload{
				RuleType:  "power_tier_jump",
				EntityKey: fmt.Sprintf("power:tier:%d", f.CurrentTier+1),
				Severity:  "warning",
				Title:     fmt.Sprintf("Power tier jump in %d day(s) → Tier %d", f.DaysUntilJump, f.CurrentTier+1),
				Message:   fmt.Sprintf("YTD %.0f kWh, %.0f kWh remaining until %s (est. +%.2f %s/mo per 100W)", f.YTDKWh, f.RemainingKWh, f.EstimatedJumpDate, f.DeltaPer100WMonthly, f.Currency),
				Timestamp: ts,
			})
		}
	}

	if len(alerts) == 0 {
		return 0, nil
	}

	channels, err := e.Store.ListNotificationChannels(ctx, userID)
	if err != nil {
		return 0, err
	}
	type preparedChannel struct {
		ch       db.NotificationChannel
		notifier Channel
	}
	prepared := make([]preparedChannel, 0, len(channels))
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		secrets, decErr := e.Cipher.DecryptMap(ch.SecretsEnc)
		if decErr != nil {
			slog.Warn("decrypt notification channel secrets failed", "user_id", userID, "channel_id", ch.ID, "err", decErr)
			continue
		}
		notifier, err := BuildNotifier(ch, secrets, e.HTTPClient)
		if err != nil {
			slog.Warn("build notification channel failed", "user_id", userID, "channel_id", ch.ID, "err", err)
			continue
		}
		prepared = append(prepared, preparedChannel{ch: ch, notifier: notifier})
	}
	if len(prepared) == 0 {
		return 0, nil
	}

	dedupDate := now.UTC().Format("2006-01-02")
	sentCount := 0

	for _, alert := range alerts {
		var targets []preparedChannel
		for _, pc := range prepared {
			dup, err := e.Store.HasAlertLogToday(ctx, userID, alert.RuleType, alert.EntityKey, dedupDate, pc.ch.ID)
			if err != nil || dup {
				continue
			}
			targets = append(targets, pc)
		}
		if len(targets) == 0 {
			continue
		}
		if e.AttributeAlert != nil && alert.RuleType != "sync_failure" {
			attrCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			diag := strings.TrimSpace(e.AttributeAlert(attrCtx, userID, alert))
			cancel()
			if diag != "" {
				alert.Message = alert.Message + "\n\n" + diag
			}
		}
		for _, pc := range targets {
			sendErr := pc.notifier.Send(ctx, alert)
			status := "sent"
			errTxt := ""
			if sendErr != nil {
				status = "failed"
				errTxt = sendErr.Error()
			} else {
				sentCount++
			}
			_ = e.Store.InsertAlertLog(ctx, &db.AlertLog{
				UserID:    userID,
				RuleType:  alert.RuleType,
				EntityKey: alert.EntityKey,
				DedupDate: dedupDate,
				Severity:  alert.Severity,
				Title:     alert.Title,
				Message:   alert.Message,
				ChannelID: pc.ch.ID,
				Status:    status,
				ErrorText: errTxt,
			})
		}
	}
	return sentCount, nil
}

func parseDaysThreshold(raw string, def []int) []int {
	var obj struct {
		Days []int `json:"days"`
	}
	if json.Unmarshal([]byte(raw), &obj) == nil && len(obj.Days) > 0 {
		return obj.Days
	}
	return def
}

func matchReminderBucket(daysLeft int, buckets []int) int {
	best := -1
	for _, b := range buckets {
		if daysLeft <= b {
			if best == -1 || b < best {
				best = b
			}
		}
	}
	return best
}

func parseFloatField(raw, key string, def float64) float64 {
	m := map[string]any{}
	if json.Unmarshal([]byte(raw), &m) == nil {
		if v, ok := m[key].(float64); ok {
			return v
		}
	}
	return def
}

func parseStringField(raw, key, def string) string {
	m := map[string]any{}
	if json.Unmarshal([]byte(raw), &m) == nil {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return def
}

func isUsageOnlyExtra(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	var obj struct {
		UsageOnly bool `json:"usage_only"`
	}
	if json.Unmarshal([]byte(raw), &obj) == nil {
		return obj.UsageOnly
	}
	return false
}

func minLen(a, b int) int {
	if a < b {
		return a
	}
	return b
}
