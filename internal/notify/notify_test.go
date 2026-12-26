package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/currency"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

func TestAlertEvaluatorAndDailyDedup(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()
	k, _ := crypto.LoadOrCreateMasterKey("notify-test-key", t.TempDir())
	cipher, _ := crypto.NewCipher(k)
	fx := currency.NewService(store)

	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	secEnc, _ := cipher.EncryptMap(map[string]string{"bot_token": "tok123"})
	if err := store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		Name:       "TG",
		Type:       "telegram",
		Enabled:    true,
		ConfigJSON: `{"api_base":"` + srv.URL + `","chat_id":"12345"}`,
		SecretsEnc: secEnc,
	}); err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if err := store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		Name:       "WH",
		Type:       "webhook",
		Enabled:    true,
		ConfigJSON: `{"url":"` + srv.URL + `/hook"}`,
	}); err != nil {
		t.Fatalf("create webhook: %v", err)
	}

	// Expiring subscription in 5 days
	if err := store.CreateSubscription(ctx, &db.Subscription{
		Name:            "Test Domain Sub",
		Category:        "domain",
		Currency:        "USD",
		Amount:          10,
		BillingCycle:    "annual",
		NextRenewalDate: "2026-12-30",
		Status:          "active",
	}); err != nil {
		t.Fatalf("create sub: %v", err)
	}

	eval := &Evaluator{
		Store:        store,
		Cipher:       cipher,
		FX:           fx,
		HTTPClient:   srv.Client(),
		BaseCurrency: func(context.Context) string { return "CNY" },
		Budget:       func(context.Context) float64 { return 100 },
		TotalSpend:   func(context.Context) float64 { return 150 },
	}

	day1 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	sent1, err := eval.Evaluate(ctx, day1)
	if err != nil {
		t.Fatalf("eval day1: %v", err)
	}
	// 2 alerts (expiry + budget) * 2 channels = 4
	if sent1 != 4 || atomic.LoadInt32(&hits) != 4 {
		t.Fatalf("expected 4 sends, got sent=%d hits=%d", sent1, hits)
	}

	// Same day rerun -> dedup blocks all sends
	sentDup, err := eval.Evaluate(ctx, day1.Add(2*time.Hour))
	if err != nil || sentDup != 0 || atomic.LoadInt32(&hits) != 4 {
		t.Fatalf("expected dedup to block resends, sent=%d hits=%d err=%v", sentDup, hits, err)
	}

	// Next day -> allowed again
	sent2, err := eval.Evaluate(ctx, day1.Add(24*time.Hour))
	if err != nil || sent2 != 4 {
		t.Fatalf("expected 4 sends on next day, got %d err=%v", sent2, err)
	}
}

func TestTelegramTokenRedactionAndURLValidation(t *testing.T) {
	secretTok := "987654321:SUPERSECRET_BOT_TOKEN_XYZ"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream echo " + secretTok))
	}))
	defer srv.Close()

	tg := &TelegramNotifier{
		Client:   srv.Client(),
		APIBase:  srv.URL,
		BotToken: secretTok,
		ChatID:   "123",
	}
	err := tg.Send(context.Background(), AlertPayload{Title: "t", Message: "m"})
	if err == nil {
		t.Fatalf("expected error from 502 Telegram server")
	}
	if strings.Contains(err.Error(), secretTok) {
		t.Fatalf("telegram error leaked plaintext bot token: %v", err)
	}
	if !strings.Contains(err.Error(), "***") {
		t.Fatalf("expected redacted token marker *** in error: %v", err)
	}

	if err := ValidateHTTPURL("file:///etc/passwd"); err == nil {
		t.Fatalf("expected file:// URL to be rejected")
	}
	if err := ValidateHTTPURL("http://127.0.0.1:9090"); err != nil {
		t.Fatalf("expected homelab private IP URL to be allowed, got: %v", err)
	}
}

func TestAIUsageOnlySkippedAndPanelTrafficAlert(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "notify_panel.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()
	k, _ := crypto.LoadOrCreateMasterKey("notify-panel-key", t.TempDir())
	cipher, _ := crypto.NewCipher(k)
	fx := currency.NewService(store)

	var titles []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf [4096]byte
		n, _ := r.Body.Read(buf[:])
		titles = append(titles, string(buf[:n]))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_ = store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		Name: "WH", Type: "webhook", Enabled: true, ConfigJSON: `{"url":"` + srv.URL + `"}`,
	})
	// OpenAI usage_only snapshot with 0 balance MUST NOT trigger ai_low_balance
	_ = store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		SourceID: "oa1", Provider: "openai", AccountName: "OpenAI Org",
		RemainingBalance: 0, TotalUsage: 18.6, Currency: "USD", ExtraJSON: `{"usage_only":true}`,
	})
	// Panel VPS >= 85% MUST trigger vps_traffic_high
	_ = store.ReplacePanelTrafficSnapshots(ctx, "vf1", []db.PanelTrafficSnapshot{
		{SourceID: "vf1", Provider: "virtfusion", AccountName: "VF", ServerID: "101", ServerName: "hk-hot", UsedGB: 900, QuotaGB: 1000, PercentUsed: 90},
	})

	eval := &Evaluator{
		Store: store, Cipher: cipher, FX: fx, HTTPClient: srv.Client(),
		BaseCurrency: func(context.Context) string { return "CNY" },
	}
	sent, err := eval.Evaluate(ctx, time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if sent != 1 || len(titles) != 1 || !strings.Contains(titles[0], "hk-hot") || strings.Contains(titles[0], "OpenAI Org") {
		t.Fatalf("expected only 1 panel traffic alert (no OpenAI usage_only alert), sent=%d payloads=%v", sent, titles)
	}
}
