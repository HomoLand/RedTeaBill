package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

func (s *Server) maskChannel(c db.NotificationChannel) db.NotificationChannel {
	if c.SecretsEnc != "" {
		if m, err := s.Cipher.DecryptMap(c.SecretsEnc); err == nil {
			c.MaskedSecrets = crypto.MaskMap(m)
		}
	}
	if c.MaskedSecrets == nil {
		c.MaskedSecrets = map[string]string{}
	}
	c.SecretsEnc = ""
	return c
}

type channelPayload struct {
	Name    string            `json:"name"`
	Type    string            `json:"type"` // telegram | webhook
	Enabled *bool             `json:"enabled"`
	Config  map[string]any    `json:"config"`
	Secrets map[string]string `json:"secrets"`
}

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	items, err := s.Store.ListNotificationChannels(ctx, uid)
	if err != nil {
		writeInternalError(w, "list notification channels failed", err)
		return
	}
	out := make([]db.NotificationChannel, 0, len(items))
	for _, it := range items {
		out = append(out, s.maskChannel(it))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req channelPayload
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	req.Type = strings.ToLower(strings.TrimSpace(req.Type))
	if req.Type != "telegram" && req.Type != "webhook" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported channel type"})
		return
	}
	if req.Type == "webhook" {
		if rawURL, ok := req.Config["url"].(string); ok && strings.TrimSpace(rawURL) != "" {
			if err := notify.ValidateHTTPURL(rawURL); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid webhook url: " + err.Error()})
				return
			}
		}
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	cfgBytes, _ := json.Marshal(req.Config)
	if len(cfgBytes) == 0 || string(cfgBytes) == "null" {
		cfgBytes = []byte("{}")
	}
	secEnc, err := s.Cipher.EncryptMap(req.Secrets)
	if err != nil {
		writeInternalError(w, "encrypt channel secrets failed", err)
		return
	}
	ch := &db.NotificationChannel{
		UserID:     uid,
		Name:       strings.TrimSpace(req.Name),
		Type:       req.Type,
		Enabled:    enabled,
		ConfigJSON: string(cfgBytes),
		SecretsEnc: secEnc,
	}
	if ch.Name == "" {
		ch.Name = strings.ToUpper(req.Type)
	}
	if err := s.Store.CreateNotificationChannel(ctx, ch); err != nil {
		writeInternalError(w, "create notification channel failed", err)
		return
	}
	if ch.Type == "telegram" && !s.DemoMode && s.bgCtx != nil {
		s.reconcileTelegramBots(s.bgCtx)
	}
	writeJSON(w, http.StatusCreated, s.maskChannel(*ch))
}

func (s *Server) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	existing, err := s.Store.GetNotificationChannel(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get notification channel failed", err)
		return
	}
	if existing == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
		return
	}
	var req channelPayload
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		existing.Name = strings.TrimSpace(req.Name)
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}
	if req.Config != nil {
		if existing.Type == "webhook" {
			if rawURL, ok := req.Config["url"].(string); ok && strings.TrimSpace(rawURL) != "" {
				if err := notify.ValidateHTTPURL(rawURL); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid webhook url: " + err.Error()})
					return
				}
			}
		}
		cfgBytes, _ := json.Marshal(req.Config)
		existing.ConfigJSON = string(cfgBytes)
	}
	if req.Secrets != nil {
		cur, _ := s.Cipher.DecryptMap(existing.SecretsEnc)
		merged := crypto.MergeSecrets(cur, req.Secrets)
		enc, err := s.Cipher.EncryptMap(merged)
		if err != nil {
			writeInternalError(w, "encrypt channel secrets failed", err)
			return
		}
		existing.SecretsEnc = enc
	}
	if err := s.Store.UpdateNotificationChannel(ctx, existing); err != nil {
		writeInternalError(w, "update notification channel failed", err)
		return
	}
	if existing.Type == "telegram" && !s.DemoMode && s.bgCtx != nil {
		s.reconcileTelegramBots(s.bgCtx)
	}
	writeJSON(w, http.StatusOK, s.maskChannel(*existing))
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	deleted, err := s.Store.DeleteNotificationChannel(ctx, uid, chi.URLParam(r, "id"))
	if err != nil {
		writeInternalError(w, "delete notification channel failed", err)
		return
	}
	if !deleted {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
		return
	}
	if !s.DemoMode && s.bgCtx != nil {
		s.reconcileTelegramBots(s.bgCtx)
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleTestChannelByID(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	ch, err := s.Store.GetNotificationChannel(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get notification channel failed", err)
		return
	}
	if ch == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
		return
	}
	secrets, _ := s.Cipher.DecryptMap(ch.SecretsEnc)
	notifier, err := notify.BuildNotifier(*ch, secrets, nil)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	err = notifier.Send(ctx, notify.AlertPayload{
		RuleType:  "test",
		EntityKey: "test",
		Severity:  "info",
		Title:     "RedTeaBill Test Notification",
		Message:   "If you see this message, your notification channel works correctly!",
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		_ = s.Store.UpdateNotificationChannelTest(ctx, uid, id, "error", err.Error())
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = s.Store.UpdateNotificationChannelTest(ctx, uid, id, "ok", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTestChannelAdHoc(w http.ResponseWriter, r *http.Request) {
	var req channelPayload
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	cfgBytes, _ := json.Marshal(req.Config)
	notifier, err := notify.BuildNotifier(db.NotificationChannel{
		Type:       strings.ToLower(strings.TrimSpace(req.Type)),
		ConfigJSON: string(cfgBytes),
	}, req.Secrets, nil)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	err = notifier.Send(r.Context(), notify.AlertPayload{
		RuleType:  "test",
		EntityKey: "test",
		Severity:  "info",
		Title:     "RedTeaBill Test Notification",
		Message:   "Connection test successful.",
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListAlertRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	rules, err := s.Store.ListAlertRules(ctx, uid)
	if err != nil {
		writeInternalError(w, "list alert rules failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rules})
}

var validAlertRuleTypes = map[string]bool{
	"expiry_reminder":         true,
	"cloud_low_balance":       true,
	"ai_low_balance":          true,
	"monthly_budget_exceeded": true,
	"sync_failure":            true,
	"vps_traffic_high":        true,
	"spend_velocity_spike":    true,
	"power_tier_jump":         true,
}

func validateAlertThresholdJSON(ruleType, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return fmt.Errorf("threshold_json must be a valid JSON object")
	}
	checkNonNegNum := func(key string) error {
		v, ok := obj[key]
		if !ok || v == nil {
			return nil
		}
		f, ok := v.(float64)
		if !ok || !isFiniteNonNeg(f) {
			return fmt.Errorf("%s must be a non-negative finite number", key)
		}
		return nil
	}
	if err := checkNonNegNum("min_balance"); err != nil {
		return err
	}
	if err := checkNonNegNum("percent"); err != nil {
		return err
	}
	if rawDays, ok := obj["days"]; ok && rawDays != nil {
		arr, ok := rawDays.([]any)
		if !ok {
			return fmt.Errorf("days must be an array of non-negative numbers")
		}
		for _, el := range arr {
			f, ok := el.(float64)
			if !ok || !isFiniteNonNeg(f) {
				return fmt.Errorf("days elements must be non-negative finite numbers")
			}
		}
	}
	if rawFail, ok := obj["consecutive_failures"]; ok && rawFail != nil {
		f, ok := rawFail.(float64)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 1 {
			return fmt.Errorf("consecutive_failures must be a finite number >= 1")
		}
	}
	if ruleType == "cloud_low_balance" || ruleType == "ai_low_balance" || ruleType == "spend_velocity_spike" {
		if rawCur, ok := obj["currency"]; ok && rawCur != nil {
			curStr, ok := rawCur.(string)
			if !ok {
				return fmt.Errorf("currency must be a string")
			}
			cur := strings.ToUpper(strings.TrimSpace(curStr))
			if cur == "RTB" {
				return fmt.Errorf("alert threshold currency must be a fiat currency (RTB is display-only)")
			}
			if cur != "" && !isValidCurrencyCode(cur) {
				return fmt.Errorf("invalid alert threshold currency: %s", cur)
			}
		}
	}
	if ruleType == "spend_velocity_spike" {
		if rawMult, ok := obj["multiplier"]; ok && rawMult != nil {
			f, ok := rawMult.(float64)
			if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 1.5 {
				return fmt.Errorf("multiplier must be a finite number >= 1.5")
			}
		}
		if err := checkNonNegNum("min_daily_amount"); err != nil {
			return err
		}
	}
	if ruleType == "power_tier_jump" {
		if rawDays, ok := obj["days_before"]; ok && rawDays != nil {
			f, ok := rawDays.(float64)
			if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 1 {
				return fmt.Errorf("days_before must be a finite number >= 1")
			}
		}
	}
	return nil
}

func (s *Server) handleUpdateAlertRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		Rules []struct {
			RuleType      string `json:"rule_type"`
			Enabled       bool   `json:"enabled"`
			ThresholdJSON string `json:"threshold_json"`
		} `json:"rules"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	for _, rule := range req.Rules {
		rt := strings.TrimSpace(rule.RuleType)
		if !validAlertRuleTypes[rt] {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported rule_type: " + rt})
			return
		}
		if err := validateAlertThresholdJSON(rt, rule.ThresholdJSON); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	for _, rule := range req.Rules {
		rt := strings.TrimSpace(rule.RuleType)
		if err := s.Store.UpsertAlertRule(ctx, uid, rt, rule.Enabled, rule.ThresholdJSON); err != nil {
			writeInternalError(w, "update alert rule failed", err)
			return
		}
	}
	rules, _ := s.Store.ListAlertRules(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{"items": rules})
}

func (s *Server) handleEvaluateAlerts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	sent, err := s.Notifier.Evaluate(ctx, uid, time.Now().UTC())
	if err != nil {
		writeInternalError(w, "evaluate alerts failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": sent})
}

func (s *Server) handleListAlertLogs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	logs, err := s.Store.ListAlertLogs(ctx, uid, 100)
	if err != nil {
		writeInternalError(w, "list alert logs failed", err)
		return
	}
	if logs == nil {
		logs = []db.AlertLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": logs})
}
