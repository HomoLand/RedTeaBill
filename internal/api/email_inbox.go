package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/email"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

var reNonAlphaNum = regexp.MustCompile(`[^a-z0-9]+`)

type emailParseFunc func(
	ctx context.Context,
	cfg llm.Config,
	from, subject, body, receivedAt string,
	existing []llm.ExistingSubscription,
	recentThreads []llm.EmailThreadHint,
	lang string,
	now time.Time,
) (*llm.EmailBillResult, error)

type emailIngestOutcome struct {
	Skipped bool             `json:"skipped"`
	Message *db.EmailMessage `json:"message,omitempty"`
	DraftID string           `json:"draft_id,omitempty"`
}

func maskEmailInbox(in db.EmailInbox, cipher *crypto.Cipher) db.EmailInbox {
	if in.SecretsEnc != "" && cipher != nil {
		if m, err := cipher.DecryptMap(in.SecretsEnc); err == nil {
			if pw := m["password"]; pw != "" {
				in.MaskedPassword = crypto.MaskSecret(pw)
			}
		}
	}
	in.SecretsEnc = ""
	return in
}

func normalizeKeySlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "#")
	s = reNonAlphaNum.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func buildEmailInvoiceKey(vendor, invoiceNumber string, amount float64, currency, refDate string) string {
	vk := normalizeKeySlug(collector.NormalizeVendor(vendor))
	if vk == "" {
		vk = "unknown"
	}
	if inv := normalizeKeySlug(invoiceNumber); inv != "" {
		return vk + ":" + inv
	}
	cur := strings.ToLower(strings.TrimSpace(currency))
	if cur == "" {
		cur = "usd"
	}
	ym := ""
	if len(refDate) >= 7 {
		ym = refDate[:7]
	}
	return fmt.Sprintf("%s:%s:%.2f:%s", vk, cur, amount, ym)
}

func parseDateSafe(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t, true
		}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func isDuplicateEmailErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint failed") ||
		strings.Contains(msg, "duplicate key value") ||
		strings.Contains(msg, "23505")
}

func (s *Server) sendEmailRenewalNotice(ctx context.Context, uid string, msg *db.EmailMessage, lang string, now time.Time) bool {
	channels, err := s.Store.ListNotificationChannels(ctx, uid)
	if err != nil {
		return false
	}
	dedupDate := now.UTC().Format("2006-01-02")
	entityKey := "email:" + msg.InvoiceKey
	isZh := strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh")

	vendor := collector.NormalizeVendor(msg.Vendor)
	if vendor == "" {
		vendor = msg.FromAddr
	}
	var title, body string
	if isZh {
		title = fmt.Sprintf("续费/待付款提醒：%s", vendor)
		parts := []string{}
		if msg.Amount > 0 {
			parts = append(parts, fmt.Sprintf("金额 %.2f %s", msg.Amount, msg.Currency))
		}
		if msg.DueDate != "" {
			parts = append(parts, "到期 "+msg.DueDate)
		}
		if msg.InvoiceNumber != "" {
			parts = append(parts, "账单 #"+msg.InvoiceNumber)
		}
		if msg.Summary != "" {
			parts = append(parts, msg.Summary)
		} else if msg.Subject != "" {
			parts = append(parts, msg.Subject)
		}
		body = strings.Join(parts, " · ")
	} else {
		title = fmt.Sprintf("Renewal / Payment Due: %s", vendor)
		parts := []string{}
		if msg.Amount > 0 {
			parts = append(parts, fmt.Sprintf("%.2f %s", msg.Amount, msg.Currency))
		}
		if msg.DueDate != "" {
			parts = append(parts, "due "+msg.DueDate)
		}
		if msg.InvoiceNumber != "" {
			parts = append(parts, "invoice #"+msg.InvoiceNumber)
		}
		if msg.Summary != "" {
			parts = append(parts, msg.Summary)
		} else if msg.Subject != "" {
			parts = append(parts, msg.Subject)
		}
		body = strings.Join(parts, " · ")
	}

	alert := notify.AlertPayload{
		RuleType:  "email_renewal_notice",
		EntityKey: entityKey,
		Severity:  "warning",
		Title:     title,
		Message:   body,
		Timestamp: now.UTC().Format(time.RFC3339),
	}

	sentAny := false
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		if dup, err := s.Store.HasAlertLogToday(ctx, uid, alert.RuleType, alert.EntityKey, dedupDate, ch.ID); err != nil || dup {
			continue
		}
		secrets, _ := s.Cipher.DecryptMap(ch.SecretsEnc)
		var httpCli *http.Client
		if s.Notifier != nil {
			httpCli = s.Notifier.HTTPClient
		}
		notifier, err := notify.BuildNotifier(ch, secrets, httpCli)
		if err != nil {
			continue
		}
		status := "sent"
		errTxt := ""
		if sendErr := notifier.Send(ctx, alert); sendErr != nil {
			status = "failed"
			errTxt = sendErr.Error()
		} else {
			sentAny = true
		}
		_ = s.Store.InsertAlertLog(ctx, &db.AlertLog{
			UserID:    uid,
			RuleType:  alert.RuleType,
			EntityKey: alert.EntityKey,
			DedupDate: dedupDate,
			Severity:  alert.Severity,
			Title:     alert.Title,
			Message:   alert.Message,
			ChannelID: ch.ID,
			Status:    status,
			ErrorText: errTxt,
		})
	}
	return sentAny
}

func (s *Server) enrichPendingEmailDraft(ctx context.Context, uid, draftID string, parsed *llm.EmailBillResult, appendNote string) {
	if strings.TrimSpace(draftID) == "" {
		return
	}
	dr, err := s.Store.GetEntryDraft(ctx, uid, draftID)
	if err != nil || dr == nil || dr.Status != "pending" {
		return
	}
	var p llm.ParsedSubscription
	if err := json.Unmarshal([]byte(dr.PayloadJSON), &p); err != nil {
		return
	}
	if parsed != nil {
		if parsed.PeriodStart != "" && p.PeriodStart == "" {
			p.PeriodStart = parsed.PeriodStart
		}
		if parsed.PeriodEnd != "" {
			p.PeriodEnd = parsed.PeriodEnd
			if p.NextRenewalDate == "" {
				p.NextRenewalDate = parsed.PeriodEnd
			}
		}
		if parsed.PaidDate != "" && p.PaidDate == "" {
			p.PaidDate = parsed.PaidDate
		}
		if parsed.Entry != nil && parsed.Entry.NextRenewalDate != "" && p.NextRenewalDate == "" {
			p.NextRenewalDate = parsed.Entry.NextRenewalDate
		}
	}
	if b, err := json.Marshal(p); err == nil {
		dr.PayloadJSON = string(b)
	}
	if appendNote != "" && !strings.Contains(dr.Note, appendNote) {
		if strings.TrimSpace(dr.Note) == "" {
			dr.Note = appendNote
		} else {
			dr.Note = dr.Note + " | " + appendNote
		}
	}
	_ = s.Store.UpdateEntryDraft(ctx, dr)
}

func (s *Server) buildEntryFromEmail(ctx context.Context, uid string, parsed *llm.EmailBillResult, raw email.RawMessage) llm.ParsedSubscription {
	var p llm.ParsedSubscription
	if parsed.Entry != nil {
		p = *parsed.Entry
	}
	if strings.TrimSpace(p.Action) == "" {
		if strings.TrimSpace(p.MatchedSubscriptionID) != "" {
			p.Action = "add_bill"
		} else {
			p.Action = "create_subscription_and_bill"
		}
	}
	if strings.TrimSpace(p.Name) == "" {
		if parsed.Vendor != "" {
			p.Name = parsed.Vendor
		} else {
			p.Name = raw.Subject
		}
	}
	if strings.TrimSpace(p.Vendor) == "" {
		p.Vendor = collector.NormalizeVendor(parsed.Vendor)
	}
	if strings.TrimSpace(p.Currency) == "" {
		if parsed.Currency != "" {
			p.Currency = parsed.Currency
		} else {
			p.Currency = s.GetAccountingCurrency(ctx, uid)
		}
	}
	if p.PaidAmount <= 0 && parsed.Amount > 0 {
		p.PaidAmount = parsed.Amount
	}
	if p.Amount <= 0 && parsed.Amount > 0 {
		p.Amount = parsed.Amount
	}
	if strings.TrimSpace(p.PaidDate) == "" {
		if parsed.PaidDate != "" {
			p.PaidDate = parsed.PaidDate
		} else if !raw.Date.IsZero() {
			p.PaidDate = raw.Date.UTC().Format("2006-01-02")
		}
	}
	if strings.TrimSpace(p.PeriodStart) == "" {
		p.PeriodStart = parsed.PeriodStart
	}
	if strings.TrimSpace(p.PeriodEnd) == "" {
		p.PeriodEnd = parsed.PeriodEnd
	}
	llm.NormalizeParsedItem(&p)
	return p
}

func (s *Server) ingestBillingEmail(
	ctx context.Context,
	uid, inboxID, senderFilter string,
	raw email.RawMessage,
	llmCfg llm.Config,
	lang string,
	now time.Time,
) (emailIngestOutcome, error) {
	if raw.MessageID == "" {
		raw.MessageID = email.FallbackMessageID(raw.From, raw.Subject, raw.Date.Format(time.RFC3339), raw.RawExcerpt)
	}
	exists, err := s.Store.HasEmailMessage(ctx, uid, inboxID, raw.MessageID)
	if err != nil {
		return emailIngestOutcome{}, err
	}
	if exists {
		return emailIngestOutcome{Skipped: true}, nil
	}

	receivedAt := raw.Date.UTC().Format(time.RFC3339)
	if raw.Date.IsZero() {
		receivedAt = now.UTC().Format(time.RFC3339)
	}

	if !email.IsLikelyBillingEmail(raw.From, raw.Subject, raw.TextBody, senderFilter) {
		msg := &db.EmailMessage{
			UserID:      uid,
			InboxID:     inboxID,
			MessageID:   raw.MessageID,
			IMAPUID:     raw.UID,
			FromAddr:    raw.From,
			Subject:     raw.Subject,
			ReceivedAt:  receivedAt,
			Stage:       "irrelevant",
			MergeStatus: "filtered",
			RawExcerpt:  raw.RawExcerpt,
		}
		if err := s.Store.InsertEmailMessage(ctx, msg); err != nil {
			return emailIngestOutcome{}, err
		}
		return emailIngestOutcome{Message: msg}, nil
	}

	if !llmCfg.IsReady() && s.emailParser == nil {
		return emailIngestOutcome{}, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}

	existingSubs := s.buildExistingSubscriptionsForLLM(ctx, uid)
	recentRows, _ := s.Store.ListRecentInvoiceThreads(ctx, uid, now.AddDate(0, 0, -45).Format(time.RFC3339), 30)
	hints := make([]llm.EmailThreadHint, 0, len(recentRows))
	for _, r := range recentRows {
		hints = append(hints, llm.EmailThreadHint{
			InvoiceKey:    r.InvoiceKey,
			Stage:         r.Stage,
			Vendor:        r.Vendor,
			InvoiceNumber: r.InvoiceNumber,
			Amount:        r.Amount,
			Currency:      r.Currency,
			DueDate:       r.DueDate,
			PaidDate:      r.PaidDate,
			DraftID:       r.DraftID,
			Summary:       r.Summary,
		})
	}

	safeBody := redactInlineSecrets(raw.TextBody, llmCfg.APIKey)
	safeSubject := redactInlineSecrets(raw.Subject, llmCfg.APIKey)
	var parsed *llm.EmailBillResult
	if s.emailParser != nil {
		parsed, err = s.emailParser(ctx, llmCfg, raw.From, safeSubject, safeBody, receivedAt, existingSubs, hints, lang, now)
	} else {
		parsed, err = llm.ParseBillingEmail(ctx, nil, llmCfg, raw.From, safeSubject, safeBody, receivedAt, existingSubs, hints, lang, now)
	}
	if err != nil {
		return emailIngestOutcome{}, err
	}

	if parsed.Stage == "irrelevant" {
		msg := &db.EmailMessage{
			UserID:      uid,
			InboxID:     inboxID,
			MessageID:   raw.MessageID,
			IMAPUID:     raw.UID,
			FromAddr:    raw.From,
			Subject:     raw.Subject,
			ReceivedAt:  receivedAt,
			Stage:       "irrelevant",
			MergeStatus: "ignored",
			Summary:     parsed.Summary,
			RawExcerpt:  raw.RawExcerpt,
		}
		if err := s.Store.InsertEmailMessage(ctx, msg); err != nil {
			return emailIngestOutcome{}, err
		}
		return emailIngestOutcome{Message: msg}, nil
	}

	vendor := collector.NormalizeVendor(parsed.Vendor)
	cur := strings.ToUpper(strings.TrimSpace(parsed.Currency))
	if cur == "" || cur == "RTB" || !isValidCurrencyCode(cur) {
		cur = s.GetAccountingCurrency(ctx, uid)
	}
	if !isFiniteNonNeg(parsed.Amount) {
		parsed.Amount = 0
	}
	refDate := parsed.PaidDate
	if refDate == "" {
		refDate = parsed.DueDate
	}
	if refDate == "" {
		refDate = receivedAt[:10]
	}

	// Resolve invoice thread key: (1) LLM matched_thread_key, (2) exact computed key, (3) vendor+currency+amount±14d window
	invoiceKey := ""
	var thread []db.EmailMessage
	if mk := strings.TrimSpace(parsed.MatchedThreadKey); mk != "" {
		if rows, err := s.Store.FindEmailMessagesByInvoiceKey(ctx, uid, mk); err == nil && len(rows) > 0 {
			invoiceKey = mk
			thread = rows
		}
	}
	computedKey := buildEmailInvoiceKey(vendor, parsed.InvoiceNumber, parsed.Amount, cur, refDate)
	if invoiceKey == "" {
		if rows, err := s.Store.FindEmailMessagesByInvoiceKey(ctx, uid, computedKey); err == nil && len(rows) > 0 {
			invoiceKey = computedKey
			thread = rows
		}
	}
	if invoiceKey == "" && vendor != "" && parsed.Amount > 0 {
		refTime, okRef := parseDateSafe(refDate)
		tol := math.Max(0.05, parsed.Amount*0.01)
		for _, cand := range recentRows {
			if cand.InvoiceKey == "" || !collector.IsSameVendor(cand.Vendor, vendor) {
				continue
			}
			if !strings.EqualFold(cand.Currency, cur) {
				continue
			}
			if math.Abs(cand.Amount-parsed.Amount) > tol {
				continue
			}
			cDate := cand.PaidDate
			if cDate == "" {
				cDate = cand.DueDate
			}
			if cDate == "" && len(cand.ReceivedAt) >= 10 {
				cDate = cand.ReceivedAt[:10]
			}
			if cTime, okC := parseDateSafe(cDate); okRef && okC {
				days := math.Abs(refTime.Sub(cTime).Hours() / 24.0)
				if days <= 14 {
					invoiceKey = cand.InvoiceKey
					thread, _ = s.Store.FindEmailMessagesByInvoiceKey(ctx, uid, invoiceKey)
					break
				}
			}
		}
	}
	if invoiceKey == "" {
		invoiceKey = computedKey
	}

	var existingDraftID string
	hasNotice := false
	hasPaidOrConfirmed := false
	for _, tm := range thread {
		if tm.Stage == "notice" {
			hasNotice = true
		}
		if tm.Stage == "paid" || tm.Stage == "confirmed" {
			hasPaidOrConfirmed = true
		}
		if tm.DraftID != "" && existingDraftID == "" {
			existingDraftID = tm.DraftID
		}
	}

	matchedSubID := ""
	if parsed.Entry != nil {
		matchedSubID = strings.TrimSpace(parsed.Entry.MatchedSubscriptionID)
	}

	msg := &db.EmailMessage{
		UserID:                uid,
		InboxID:               inboxID,
		MessageID:             raw.MessageID,
		IMAPUID:               raw.UID,
		FromAddr:              raw.From,
		Subject:               raw.Subject,
		ReceivedAt:            receivedAt,
		Stage:                 parsed.Stage,
		InvoiceKey:            invoiceKey,
		InvoiceNumber:         parsed.InvoiceNumber,
		Vendor:                vendor,
		Amount:                round2(parsed.Amount),
		Currency:              cur,
		DueDate:               parsed.DueDate,
		PaidDate:              parsed.PaidDate,
		MatchedSubscriptionID: matchedSubID,
		Summary:               parsed.Summary,
		RawExcerpt:            raw.RawExcerpt,
	}

	switch parsed.Stage {
	case "notice":
		if hasPaidOrConfirmed || existingDraftID != "" {
			msg.MergeStatus = "merged_into_paid"
			msg.DraftID = existingDraftID
		} else {
			msg.MergeStatus = "awaiting_payment"
			if s.sendEmailRenewalNotice(ctx, uid, msg, lang, now) {
				msg.NoticeNotified = true
			}
		}
		if err := s.Store.InsertEmailMessage(ctx, msg); err != nil {
			return emailIngestOutcome{}, err
		}
		return emailIngestOutcome{Message: msg, DraftID: msg.DraftID}, nil

	case "paid":
		var createdDraftID string
		if existingDraftID != "" {
			note := "Duplicate payment receipt merged"
			if parsed.InvoiceNumber != "" {
				note = fmt.Sprintf("Merged receipt #%s", parsed.InvoiceNumber)
			}
			s.enrichPendingEmailDraft(ctx, uid, existingDraftID, parsed, note)
			msg.DraftID = existingDraftID
			msg.MergeStatus = "merged_duplicate"
		} else {
			entry := s.buildEntryFromEmail(ctx, uid, parsed, raw)
			note := raw.Subject
			if parsed.InvoiceNumber != "" {
				note = fmt.Sprintf("#%s · %s", parsed.InvoiceNumber, raw.Subject)
			}
			dr, err := s.stageDraftFromParsed(ctx, uid, "email", entry, note)
			if err != nil {
				return emailIngestOutcome{}, err
			}
			createdDraftID = dr.ID
			msg.DraftID = dr.ID
			if hasNotice {
				msg.MergeStatus = "merged_from_notice"
			} else {
				msg.MergeStatus = "draft_created"
			}
		}
		if err := s.Store.InsertEmailMessage(ctx, msg); err != nil {
			if createdDraftID != "" {
				_, _ = s.Store.DeleteEntryDraft(ctx, uid, createdDraftID)
			}
			if isDuplicateEmailErr(err) {
				return emailIngestOutcome{Skipped: true}, nil
			}
			return emailIngestOutcome{}, err
		}
		if createdDraftID != "" && hasNotice {
			for i := range thread {
				if thread[i].Stage == "notice" && thread[i].DraftID == "" {
					thread[i].DraftID = createdDraftID
					thread[i].MergeStatus = "merged_into_paid"
					_ = s.Store.UpdateEmailMessage(ctx, &thread[i])
				}
			}
		}
		return emailIngestOutcome{Message: msg, DraftID: msg.DraftID}, nil

	default: // confirmed
		var createdDraftID string
		if existingDraftID != "" {
			note := "Confirmed by email"
			if parsed.PeriodEnd != "" {
				note = fmt.Sprintf("Confirmed through %s", parsed.PeriodEnd)
			}
			s.enrichPendingEmailDraft(ctx, uid, existingDraftID, parsed, note)
			msg.DraftID = existingDraftID
			msg.MergeStatus = "enriched_existing"
		} else {
			entry := s.buildEntryFromEmail(ctx, uid, parsed, raw)
			note := "Confirmed: " + raw.Subject
			if parsed.InvoiceNumber != "" {
				note = fmt.Sprintf("#%s · Confirmed", parsed.InvoiceNumber)
			}
			dr, err := s.stageDraftFromParsed(ctx, uid, "email", entry, note)
			if err != nil {
				return emailIngestOutcome{}, err
			}
			createdDraftID = dr.ID
			msg.DraftID = dr.ID
			msg.MergeStatus = "draft_created"
		}
		if err := s.Store.InsertEmailMessage(ctx, msg); err != nil {
			if createdDraftID != "" {
				_, _ = s.Store.DeleteEntryDraft(ctx, uid, createdDraftID)
			}
			if isDuplicateEmailErr(err) {
				return emailIngestOutcome{Skipped: true}, nil
			}
			return emailIngestOutcome{}, err
		}
		if createdDraftID != "" {
			for i := range thread {
				if thread[i].Stage == "notice" && thread[i].DraftID == "" {
					thread[i].DraftID = createdDraftID
					thread[i].MergeStatus = "merged_into_paid"
					_ = s.Store.UpdateEmailMessage(ctx, &thread[i])
				}
			}
		}
		return emailIngestOutcome{Message: msg, DraftID: msg.DraftID}, nil
	}
}

func (s *Server) SyncEmailInbox(ctx context.Context, uid, inboxID string) (map[string]any, error) {
	in, err := s.Store.GetEmailInbox(ctx, uid, inboxID)
	if err != nil {
		return nil, err
	}
	if in == nil {
		return nil, fmt.Errorf("email inbox not found")
	}
	secrets, decErr := s.Cipher.DecryptMap(in.SecretsEnc)
	if decErr != nil {
		_ = s.Store.UpdateEmailInboxSyncState(ctx, uid, in.ID, in.LastUID, time.Now().UTC().Format(time.RFC3339), "error", "failed to decrypt IMAP credentials")
		return nil, fmt.Errorf("failed to decrypt IMAP credentials")
	}
	imapPassword := secrets["password"]
	cfg := email.IMAPConfig{
		Host:         in.Host,
		Port:         in.Port,
		UseTLS:       in.UseTLS,
		StartTLS:     in.StartTLS,
		Username:     in.Username,
		Password:     imapPassword,
		Folder:       in.Folder,
		LookbackDays: in.LookbackDays,
		LastUID:      in.LastUID,
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	msgs, maxUID, err := email.FetchMessages(ctx, cfg)
	if err != nil {
		safeErr := redactInlineSecrets(err.Error(), imapPassword)
		_ = s.Store.UpdateEmailInboxSyncState(ctx, uid, in.ID, in.LastUID, nowStr, "error", safeErr)
		return nil, fmt.Errorf("%s", safeErr)
	}

	llmCfg := s.GetLLMConfig(ctx, uid)
	lang := llmCfg.InsightsLang
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "en") {
		lang = "zh"
	}

	var fetched, processed, draftsCreated, noticesSent, skipped int
	fetched = len(msgs)
	var firstErr error
	for _, m := range msgs {
		out, iErr := s.ingestBillingEmail(ctx, uid, in.ID, in.SenderFilter, m, llmCfg, lang, now)
		if iErr != nil {
			if firstErr == nil {
				firstErr = iErr
			}
			continue
		}
		if out.Skipped {
			skipped++
			continue
		}
		processed++
		if out.Message != nil {
			if out.Message.MergeStatus == "draft_created" || out.Message.MergeStatus == "merged_from_notice" {
				draftsCreated++
			}
			if out.Message.NoticeNotified {
				noticesSent++
			}
		}
	}

	status := "ok"
	errMsg := ""
	saveUID := maxUID
	if firstErr != nil {
		status = "error"
		errMsg = redactInlineSecrets(firstErr.Error(), imapPassword, llmCfg.APIKey)
		saveUID = in.LastUID // keep old UID so failed messages can be retried
	}
	_ = s.Store.UpdateEmailInboxSyncState(ctx, uid, in.ID, saveUID, nowStr, status, errMsg)
	return map[string]any{
		"ok":             firstErr == nil,
		"fetched":        fetched,
		"processed":      processed,
		"skipped":        skipped,
		"drafts_created": draftsCreated,
		"notices_sent":   noticesSent,
		"last_uid":       saveUID,
		"error":          errMsg,
	}, firstErr
}

// --- HTTP Handlers ---

type emailInboxPayload struct {
	InboxID             string `json:"inbox_id"`
	Name                string `json:"name"`
	Host                string `json:"host"`
	Port                int    `json:"port"`
	UseTLS              *bool  `json:"use_tls"`
	StartTLS            *bool  `json:"starttls"`
	Username            string `json:"username"`
	Password            string `json:"password"`
	Folder              string  `json:"folder"`
	SenderFilter        *string `json:"sender_filter"`
	LookbackDays        int     `json:"lookback_days"`
	SyncIntervalMinutes int     `json:"sync_interval_minutes"`
	Enabled             *bool   `json:"enabled"`
}

func (s *Server) handleListEmailInboxes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	items, err := s.Store.ListEmailInboxes(ctx, uid)
	if err != nil {
		writeInternalError(w, "list email inboxes failed", err)
		return
	}
	out := make([]db.EmailInbox, 0, len(items))
	for _, it := range items {
		out = append(out, maskEmailInbox(it, s.Cipher))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":        out,
		"inbound_path": "/api/v1/email/inbound",
	})
}

func (s *Server) handleCreateEmailInbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req emailInboxPayload
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	port := req.Port
	if port <= 0 {
		port = 993
	}
	if err := email.ValidateIMAPHost(req.Host, port); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Username) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "IMAP username is required"})
		return
	}
	senderFilter := ""
	if req.SenderFilter != nil {
		senderFilter = strings.TrimSpace(*req.SenderFilter)
	}
	if strings.ContainsAny(req.Username, "\r\n") || strings.ContainsAny(req.Password, "\r\n") || strings.ContainsAny(req.Folder, "\r\n") || strings.ContainsAny(senderFilter, "\r\n") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid control characters in IMAP configuration"})
		return
	}
	if len([]rune(req.Name)) > 120 || len([]rune(senderFilter)) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name or sender_filter is too long"})
		return
	}
	useTLS := true
	if req.UseTLS != nil {
		useTLS = *req.UseTLS
	}
	startTLS := false
	if req.StartTLS != nil {
		startTLS = *req.StartTLS
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	secEnc, err := s.Cipher.EncryptMap(map[string]string{"password": req.Password})
	if err != nil {
		writeInternalError(w, "encrypt email password failed", err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(req.Username)
	}
	interval := req.SyncIntervalMinutes
	if interval < 5 {
		interval = 30
	} else if interval > 1440 {
		interval = 1440
	}
	lookback := req.LookbackDays
	if lookback <= 0 || lookback > 90 {
		lookback = 7
	}
	in := &db.EmailInbox{
		UserID:              uid,
		Name:                name,
		Host:                strings.TrimSpace(req.Host),
		Port:                port,
		UseTLS:              useTLS,
		StartTLS:            startTLS,
		Username:            strings.TrimSpace(req.Username),
		SecretsEnc:          secEnc,
		Folder:              strings.TrimSpace(req.Folder),
		SenderFilter:        senderFilter,
		LookbackDays:        lookback,
		SyncIntervalMinutes: interval,
		Enabled:             enabled,
	}
	if err := s.Store.CreateEmailInbox(ctx, in); err != nil {
		writeInternalError(w, "create email inbox failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, maskEmailInbox(*in, s.Cipher))
}

func (s *Server) handleUpdateEmailInbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	existing, err := s.Store.GetEmailInbox(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get email inbox failed", err)
		return
	}
	if existing == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "email inbox not found"})
		return
	}
	var req emailInboxPayload
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		existing.Name = strings.TrimSpace(req.Name)
	}
	if strings.TrimSpace(req.Host) != "" {
		existing.Host = strings.TrimSpace(req.Host)
	}
	if req.Port > 0 {
		existing.Port = req.Port
	}
	if err := email.ValidateIMAPHost(existing.Host, existing.Port); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Username) != "" {
		existing.Username = strings.TrimSpace(req.Username)
	}
	if req.UseTLS != nil {
		existing.UseTLS = *req.UseTLS
	}
	if req.StartTLS != nil {
		existing.StartTLS = *req.StartTLS
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}
	if req.Folder != "" {
		existing.Folder = strings.TrimSpace(req.Folder)
	}
	if req.SenderFilter != nil {
		sf := strings.TrimSpace(*req.SenderFilter)
		if strings.ContainsAny(sf, "\r\n") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid control characters in IMAP configuration"})
			return
		}
		if len([]rune(sf)) > 500 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name or sender_filter is too long"})
			return
		}
		existing.SenderFilter = sf
	}
	if strings.ContainsAny(existing.Username, "\r\n") || strings.ContainsAny(req.Password, "\r\n") || strings.ContainsAny(existing.Folder, "\r\n") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid control characters in IMAP configuration"})
		return
	}
	if len([]rune(existing.Name)) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name or sender_filter is too long"})
		return
	}
	if req.LookbackDays > 0 && req.LookbackDays <= 90 {
		existing.LookbackDays = req.LookbackDays
	}
	if req.SyncIntervalMinutes >= 5 {
		if req.SyncIntervalMinutes > 1440 {
			existing.SyncIntervalMinutes = 1440
		} else {
			existing.SyncIntervalMinutes = req.SyncIntervalMinutes
		}
	}
	if strings.TrimSpace(req.Password) != "" {
		cur, _ := s.Cipher.DecryptMap(existing.SecretsEnc)
		merged := crypto.MergeSecrets(cur, map[string]string{"password": req.Password})
		enc, err := s.Cipher.EncryptMap(merged)
		if err != nil {
			writeInternalError(w, "encrypt email password failed", err)
			return
		}
		existing.SecretsEnc = enc
	}
	if err := s.Store.UpdateEmailInbox(ctx, existing); err != nil {
		writeInternalError(w, "update email inbox failed", err)
		return
	}
	writeJSON(w, http.StatusOK, maskEmailInbox(*existing, s.Cipher))
}

func (s *Server) handleDeleteEmailInbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	ok, err := s.Store.DeleteEmailInbox(ctx, uid, chi.URLParam(r, "id"))
	if err != nil {
		writeInternalError(w, "delete email inbox failed", err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "email inbox not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTestEmailInboxAdHoc(w http.ResponseWriter, r *http.Request) {
	var req emailInboxPayload
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	useTLS := true
	if req.UseTLS != nil {
		useTLS = *req.UseTLS
	}
	startTLS := false
	if req.StartTLS != nil {
		startTLS = *req.StartTLS
	}
	port := req.Port
	if port <= 0 {
		port = 993
	}
	if err := email.ValidateIMAPHost(req.Host, port); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.ContainsAny(req.Username, "\r\n") || strings.ContainsAny(req.Password, "\r\n") || strings.ContainsAny(req.Folder, "\r\n") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid control characters in IMAP configuration"})
		return
	}
	password := req.Password
	if (strings.TrimSpace(password) == "" || crypto.IsMasked(password)) && strings.TrimSpace(req.InboxID) != "" {
		ctx := r.Context()
		uid := auth.UserFromContext(ctx).ID
		existing, err := s.Store.GetEmailInbox(ctx, uid, strings.TrimSpace(req.InboxID))
		if err != nil {
			writeInternalError(w, "get email inbox failed", err)
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "email inbox not found"})
			return
		}
		if !strings.EqualFold(strings.TrimSpace(req.Host), existing.Host) || strings.TrimSpace(req.Username) != existing.Username {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password is required when changing IMAP host or username"})
			return
		}
		secrets, err := s.Cipher.DecryptMap(existing.SecretsEnc)
		if err != nil {
			writeInternalError(w, "decrypt email password failed", err)
			return
		}
		password = secrets["password"]
	}
	cfg := email.IMAPConfig{
		Host:     req.Host,
		Port:     port,
		UseTLS:   useTLS,
		StartTLS: startTLS,
		Username: req.Username,
		Password: password,
		Folder:   req.Folder,
	}
	tCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cnt, err := email.TestConnection(tCtx, cfg)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": redactInlineSecrets(err.Error(), cfg.Password)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message_count": cnt})
}

func (s *Server) handleTestEmailInboxByID(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	in, err := s.Store.GetEmailInbox(ctx, uid, chi.URLParam(r, "id"))
	if err != nil {
		writeInternalError(w, "get email inbox failed", err)
		return
	}
	if in == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "email inbox not found"})
		return
	}
	secrets, _ := s.Cipher.DecryptMap(in.SecretsEnc)
	cfg := email.IMAPConfig{
		Host:     in.Host,
		Port:     in.Port,
		UseTLS:   in.UseTLS,
		StartTLS: in.StartTLS,
		Username: in.Username,
		Password: secrets["password"],
		Folder:   in.Folder,
	}
	tCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cnt, err := email.TestConnection(tCtx, cfg)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": redactInlineSecrets(err.Error(), cfg.Password)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message_count": cnt})
}

func (s *Server) handleSyncEmailInbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	if in, err := s.Store.GetEmailInbox(ctx, uid, id); err != nil {
		writeInternalError(w, "get email inbox failed", err)
		return
	} else if in == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "email inbox not found"})
		return
	}
	s.syncMu.Lock()
	if s.emailRunning[id] {
		s.syncMu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "email inbox sync already in progress"})
		return
	}
	s.emailRunning[id] = true
	s.syncMu.Unlock()
	defer func() {
		s.syncMu.Lock()
		delete(s.emailRunning, id)
		s.syncMu.Unlock()
	}()
	res, err := s.SyncEmailInbox(ctx, uid, id)
	if err != nil {
		if res != nil {
			writeJSON(w, http.StatusBadGateway, res)
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListEmailMessages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	items, err := s.Store.ListEmailMessages(ctx, uid, 50)
	if err != nil {
		writeInternalError(w, "list email messages failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleStageEmailMessageDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	msg, err := s.Store.GetEmailMessage(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get email message failed", err)
		return
	}
	if msg == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "email message not found"})
		return
	}
	if msg.DraftID != "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "draft already exists for this message"})
		return
	}
	paidDate := msg.PaidDate
	if paidDate == "" {
		paidDate = msg.DueDate
	}
	if paidDate == "" {
		paidDate = time.Now().UTC().Format("2006-01-02")
	}
	cur := firstNonEmpty(msg.Currency, s.GetAccountingCurrency(ctx, uid))
	if strings.EqualFold(cur, "RTB") || !isValidCurrencyCode(strings.ToUpper(cur)) {
		cur = s.GetAccountingCurrency(ctx, uid)
	}
	entry := llm.ParsedSubscription{
		Action:                "add_bill",
		MatchedSubscriptionID: msg.MatchedSubscriptionID,
		Name:                  firstNonEmpty(msg.Vendor, msg.Subject),
		Vendor:                msg.Vendor,
		Category:              "other",
		Currency:              cur,
		Amount:                msg.Amount,
		PaidAmount:            msg.Amount,
		PaidDate:              paidDate,
	}
	if entry.MatchedSubscriptionID == "" {
		entry.Action = "create_subscription_and_bill"
	}
	note := msg.Subject
	if msg.InvoiceNumber != "" {
		note = fmt.Sprintf("#%s · %s", msg.InvoiceNumber, msg.Subject)
	}
	dr, err := s.stageDraftFromParsed(ctx, uid, "email", entry, note)
	if err != nil {
		writeInternalError(w, "stage email draft failed", err)
		return
	}
	msg.DraftID = dr.ID
	msg.MergeStatus = "draft_created"
	_ = s.Store.UpdateEmailMessage(ctx, msg)
	writeJSON(w, http.StatusCreated, map[string]any{"draft": dr, "message": msg})
}

func (s *Server) handleEmailInboundWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		From      string `json:"from"`
		Subject   string `json:"subject"`
		Text      string `json:"text"`
		HTML      string `json:"html"`
		Raw       string `json:"raw"`
		MessageID string `json:"message_id"`
		Date      string `json:"date"`
		Lang      string `json:"lang"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if len(req.Raw) > 256*1024 || len(req.HTML) > 256*1024 || len(req.Text) > 256*1024 {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "email payload exceeds 256 KB"})
		return
	}
	if len([]rune(req.From)) > 500 || len([]rune(req.Subject)) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "from or subject is too long"})
		return
	}

	var rm email.RawMessage
	if strings.TrimSpace(req.Raw) != "" {
		parsed, err := email.ParseRawEmail([]byte(req.Raw))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid raw RFC 5322 email: " + err.Error()})
			return
		}
		rm = parsed
	} else {
		body := strings.TrimSpace(req.Text)
		if body == "" && strings.TrimSpace(req.HTML) != "" {
			body = email.StripHTML(req.HTML)
		}
		if strings.TrimSpace(req.Subject) == "" && body == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "subject, text, html, or raw is required"})
			return
		}
		var dt time.Time
		if strings.TrimSpace(req.Date) != "" {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(req.Date)); err == nil {
				dt = t.UTC()
			} else if t, ok := parseDateSafe(req.Date); ok {
				dt = t.UTC()
			}
		}
		if dt.IsZero() {
			dt = time.Now().UTC()
		}
		excerpt := strings.ReplaceAll(body, "\n", " ")
		if len([]rune(excerpt)) > 240 {
			excerpt = string([]rune(excerpt)[:240])
		}
		mid := strings.TrimSpace(req.MessageID)
		if mid == "" {
			mid = email.FallbackMessageID(req.From, req.Subject, req.Date, excerpt)
		}
		rm = email.RawMessage{
			MessageID:  mid,
			From:       strings.TrimSpace(req.From),
			Subject:    strings.TrimSpace(req.Subject),
			Date:       dt,
			TextBody:   body,
			RawExcerpt: excerpt,
		}
	}

	llmCfg := s.GetLLMConfig(ctx, uid)
	lang := req.Lang
	if strings.TrimSpace(lang) == "" {
		lang = llmCfg.InsightsLang
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "en") {
		lang = "zh"
	}

	out, err := s.ingestBillingEmail(ctx, uid, "webhook", "", rm, llmCfg, lang, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
