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

	u := &db.User{Username: "alice", Role: "admin", Enabled: true}
	if err := store.CreateUser(ctx, u); err != nil {
		t.Fatalf("create user: %v", err)
	}
	bob := &db.User{Username: "bob", Role: "user", Enabled: true}
	if err := store.CreateUser(ctx, bob); err != nil {
		t.Fatalf("create bob: %v", err)
	}

	secEnc, _ := cipher.EncryptMap(map[string]string{"bot_token": "tok123"})
	if err := store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		UserID:     u.ID,
		Name:       "TG",
		Type:       "telegram",
		Enabled:    true,
		ConfigJSON: `{"api_base":"` + srv.URL + `","chat_id":"12345"}`,
		SecretsEnc: secEnc,
	}); err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if err := store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		UserID:     u.ID,
		Name:       "WH",
		Type:       "webhook",
		Enabled:    true,
		ConfigJSON: `{"url":"` + srv.URL + `/hook"}`,
	}); err != nil {
		t.Fatalf("create webhook: %v", err)
	}

	// Expiring subscription in 5 days for alice
	if err := store.CreateSubscription(ctx, &db.Subscription{
		UserID:          u.ID,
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
		BaseCurrency: func(context.Context, string) string { return "CNY" },
		Budget:       func(context.Context, string) float64 { return 100 },
		TotalSpend:   func(context.Context, string) float64 { return 150 },
	}

	day1 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	// Evaluating bob must NOT send alice's alerts or use alice's channels
	sentBob, err := eval.Evaluate(ctx, bob.ID, day1)
	if err != nil || sentBob != 0 || atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("expected 0 sends for bob, got sent=%d hits=%d err=%v", sentBob, hits, err)
	}

	sent1, err := eval.Evaluate(ctx, u.ID, day1)
	if err != nil {
		t.Fatalf("eval day1: %v", err)
	}
	// 2 alerts (expiry + budget) * 2 channels = 4
	if sent1 != 4 || atomic.LoadInt32(&hits) != 4 {
		t.Fatalf("expected 4 sends, got sent=%d hits=%d", sent1, hits)
	}

	// Same day rerun -> dedup blocks all sends
	sentDup, err := eval.Evaluate(ctx, u.ID, day1.Add(2*time.Hour))
	if err != nil || sentDup != 0 || atomic.LoadInt32(&hits) != 4 {
		t.Fatalf("expected dedup to block resends, sent=%d hits=%d err=%v", sentDup, hits, err)
	}

	// Next day -> allowed again
	sent2, err := eval.Evaluate(ctx, u.ID, day1.Add(24*time.Hour))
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

	u := &db.User{Username: "owner", Role: "admin", Enabled: true}
	_ = store.CreateUser(ctx, u)

	_ = store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		UserID: u.ID, Name: "WH", Type: "webhook", Enabled: true, ConfigJSON: `{"url":"` + srv.URL + `"}`,
	})
	// OpenAI usage_only snapshot with 0 balance MUST NOT trigger ai_low_balance
	_ = store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: u.ID, SourceID: "oa1", Provider: "openai", AccountName: "OpenAI Org",
		RemainingBalance: 0, TotalUsage: 18.6, Currency: "USD", ExtraJSON: `{"usage_only":true}`,
	})
	// Panel VPS >= 85% MUST trigger vps_traffic_high
	_ = store.ReplacePanelTrafficSnapshots(ctx, u.ID, "vf1", []db.PanelTrafficSnapshot{
		{UserID: u.ID, SourceID: "vf1", Provider: "virtfusion", AccountName: "VF", ServerID: "101", ServerName: "hk-hot", UsedGB: 900, QuotaGB: 1000, PercentUsed: 90},
	})
	// Prometheus VPS snapshot with QuotaGB == 0 MUST NOT trigger vps_traffic_high
	_ = store.CreateSubscription(ctx, &db.Subscription{
		ID: "sub-zero-quota", UserID: u.ID, Name: "Unmetered", Category: "vps", Currency: "USD", Amount: 5, Status: "active",
	})
	_ = store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: u.ID, SubscriptionID: "sub-zero-quota", NodeName: "zero-quota-node",
		UsedGB: 95, QuotaGB: 0, PercentUsed: 95, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-26",
	})

	eval := &Evaluator{
		Store: store, Cipher: cipher, FX: fx, HTTPClient: srv.Client(),
		BaseCurrency: func(context.Context, string) string { return "CNY" },
	}
	sent, err := eval.Evaluate(ctx, u.ID, time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if sent != 1 || len(titles) != 1 || !strings.Contains(titles[0], "hk-hot") || strings.Contains(titles[0], "OpenAI Org") || strings.Contains(titles[0], "zero-quota-node") {
		t.Fatalf("expected only 1 panel traffic alert (no OpenAI usage_only or zero-quota alert), sent=%d payloads=%v", sent, titles)
	}
}

func TestPanelAndPrometheusTrafficAlertDedupAndRenamedDisplay(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "notify_dedup.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()
	k, _ := crypto.LoadOrCreateMasterKey("notify-dedup-key", t.TempDir())
	cipher, _ := crypto.NewCipher(k)
	fx := currency.NewService(store)

	var payloads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf [4096]byte
		n, _ := r.Body.Read(buf[:])
		payloads = append(payloads, string(buf[:n]))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	u := &db.User{Username: "owner", Role: "admin", Enabled: true}
	_ = store.CreateUser(ctx, u)
	_ = store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		UserID: u.ID, Name: "WH", Type: "webhook", Enabled: true, ConfigJSON: `{"url":"` + srv.URL + `"}`,
	})

	sub := &db.Subscription{
		UserID: u.ID, Name: "JP-Renamed-Sub", Category: "vps", Vendor: "Wawo JP",
		Currency: "USD", Amount: 10, Status: "active", LinkedEntity: "srv-uuid-99",
		ExternalRef: "source:vf-1:vf:srv-uuid-99",
	}
	_ = store.CreateSubscription(ctx, sub)
	_ = store.ReplacePanelTrafficSnapshots(ctx, u.ID, "vf-1", []db.PanelTrafficSnapshot{
		{UserID: u.ID, SourceID: "vf-1", Provider: "virtfusion", AccountName: "Wawo", ServerID: "srv-uuid-99", ServerName: "raw-server-name", UsedGB: 900, QuotaGB: 1000, PercentUsed: 90},
	})
	_ = store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: u.ID, SubscriptionID: sub.ID, NodeName: "prom-node-alias",
		UsedGB: 920, QuotaGB: 1000, PercentUsed: 92, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-26",
	})

	eval := &Evaluator{
		Store: store, Cipher: cipher, FX: fx, HTTPClient: srv.Client(),
		BaseCurrency: func(context.Context, string) string { return "CNY" },
	}
	sent, err := eval.Evaluate(ctx, u.ID, time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if sent != 1 || len(payloads) != 1 {
		t.Fatalf("expected exactly 1 deduped traffic alert, sent=%d payloads=%v", sent, payloads)
	}
	if !strings.Contains(payloads[0], "JP-Renamed-Sub") || !strings.Contains(payloads[0], "Wawo JP") || strings.Contains(payloads[0], "prom-node-alias") {
		t.Fatalf("expected panel alert with renamed sub name & vendor, got %s", payloads[0])
	}
}

func TestDomainExpiryAlertDeduplication(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "notify_dom.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()
	k, _ := crypto.LoadOrCreateMasterKey("notify-dom-key", t.TempDir())
	cipher, _ := crypto.NewCipher(k)
	fx := currency.NewService(store)

	var payloads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf [4096]byte
		n, _ := r.Body.Read(buf[:])
		payloads = append(payloads, string(buf[:n]))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	u := &db.User{Username: "owner", Role: "admin", Enabled: true}
	_ = store.CreateUser(ctx, u)
	_ = store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		UserID: u.ID, Name: "WH", Type: "webhook", Enabled: true, ConfigJSON: `{"url":"` + srv.URL + `"}`,
	})

	// Domain present in BOTH subscriptions (active) and domain_records -> MUST send only 1 alert
	_ = store.CreateSubscription(ctx, &db.Subscription{
		UserID: u.ID, Name: "dup.example", Category: "domain", Vendor: "Spaceship",
		Currency: "USD", Amount: 10, BillingCycle: "annual", NextRenewalDate: "2027-01-01",
		Status: "active", LinkedEntity: "dup.example", ExternalRef: "domain:dup.example",
	})
	_ = store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID: u.ID, Domain: "dup.example", Registrar: "Spaceship", ExpiresAt: "2027-01-01T00:00:00Z",
		SourceType: "spaceship",
	})
	// Domain retired in subscriptions while still in domain_records -> MUST send 0 alerts
	_ = store.CreateSubscription(ctx, &db.Subscription{
		UserID: u.ID, Name: "retired.example", Category: "domain", Vendor: "Spaceship",
		Currency: "USD", Amount: 10, BillingCycle: "annual", NextRenewalDate: "2027-01-01",
		Status: "retired", LinkedEntity: "retired.example", ExternalRef: "domain:retired.example",
	})
	_ = store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID: u.ID, Domain: "retired.example", Registrar: "Spaceship", ExpiresAt: "2027-01-01T00:00:00Z",
		SourceType: "spaceship",
	})

	eval := &Evaluator{
		Store: store, Cipher: cipher, FX: fx, HTTPClient: srv.Client(),
		BaseCurrency: func(context.Context, string) string { return "CNY" },
	}
	sent, err := eval.Evaluate(ctx, u.ID, time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if sent != 1 || len(payloads) != 1 {
		t.Fatalf("expected exactly 1 deduped domain alert (and 0 for retired), sent=%d payloads=%v", sent, payloads)
	}
	if !strings.Contains(payloads[0], "dup.example") || strings.Contains(payloads[0], "retired.example") {
		t.Fatalf("unexpected domain alert payload: %s", payloads[0])
	}
}

func TestAlertRenameRTBFallbackAndWebhookRedaction(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "notify_r1.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = store.Close() }()
	k, _ := crypto.LoadOrCreateMasterKey("notify-r1-key", t.TempDir())
	cipher, _ := crypto.NewCipher(k)
	fx := currency.NewService(store)

	var payloads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("bad Bearer WH_SECRET_999"))
			return
		}
		var buf [4096]byte
		n, _ := r.Body.Read(buf[:])
		payloads = append(payloads, string(buf[:n]))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Webhook error redacts secret header value
	wh := &WebhookNotifier{
		Client:  srv.Client(),
		URL:     srv.URL + "/fail",
		Headers: map[string]string{"Authorization": "Bearer WH_SECRET_999"},
	}
	if err := wh.Send(ctx, AlertPayload{Title: "t"}); err == nil || strings.Contains(err.Error(), "WH_SECRET_999") {
		t.Fatalf("expected redacted webhook error, got %v", err)
	}

	u := &db.User{Username: "owner", Role: "admin", Enabled: true}
	_ = store.CreateUser(ctx, u)
	_ = store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		UserID: u.ID, Name: "WH", Type: "webhook", Enabled: true, ConfigJSON: `{"url":"` + srv.URL + `"}`,
	})
	// RTB threshold currency must fall back to accounting currency (CNY)
	_ = store.UpsertAlertRule(ctx, u.ID, "cloud_low_balance", true, `{"min_balance":100,"currency":"RTB"}`)
	_ = store.UpsertAlertRule(ctx, u.ID, "ai_low_balance", true, `{"min_balance":50,"currency":"RTB"}`)

	cloudDS := &db.DataSource{UserID: u.ID, Name: "Ali-Renamed", Provider: "aliyun", Category: "cloud", Enabled: true}
	aiDS := &db.DataSource{UserID: u.ID, Name: "DS-Renamed", Provider: "deepseek", Category: "ai", Enabled: true}
	_ = store.CreateDataSource(ctx, cloudDS)
	_ = store.CreateDataSource(ctx, aiDS)
	_ = store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
		UserID: u.ID, SourceID: cloudDS.ID, Provider: "aliyun", AccountName: "Ali-Old",
		Balance: 50, Currency: "CNY",
	})
	_ = store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
		UserID: u.ID, SourceID: aiDS.ID, Provider: "deepseek", AccountName: "DS-Old",
		RemainingBalance: 20, Currency: "CNY",
	})

	// Uncollected panel row (0/0) must not suppress Prometheus alert for same sub
	sub := &db.Subscription{
		UserID: u.ID, Name: "Hot-VPS", Category: "vps", Vendor: "virtfusion",
		Currency: "USD", Amount: 10, Status: "active", ExternalRef: "source:vf-0:vf:s1",
	}
	_ = store.CreateSubscription(ctx, sub)
	_ = store.ReplacePanelTrafficSnapshots(ctx, u.ID, "vf-0", []db.PanelTrafficSnapshot{
		{UserID: u.ID, SourceID: "vf-0", Provider: "virtfusion", AccountName: "VF", ServerID: "s1", ServerName: "zero", UsedGB: 0, QuotaGB: 0, PercentUsed: 0},
	})
	_ = store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
		UserID: u.ID, SubscriptionID: sub.ID, NodeName: "hot-prom-node",
		UsedGB: 90, QuotaGB: 100, PercentUsed: 90, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31",
	})

	eval := &Evaluator{
		Store: store, Cipher: cipher, FX: fx, HTTPClient: srv.Client(),
		BaseCurrency:       func(context.Context, string) string { return "RTB" },
		AccountingCurrency: func(context.Context, string) string { return "CNY" },
	}
	sent, err := eval.Evaluate(ctx, u.ID, time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	joined := strings.Join(payloads, "\n")
	if sent != 3 || !strings.Contains(joined, "Ali-Renamed") || !strings.Contains(joined, "DS-Renamed") || !strings.Contains(joined, "hot-prom-node") {
		t.Fatalf("expected 3 alerts with renamed names and prom fallback, sent=%d payloads=%s", sent, joined)
	}
	if strings.Contains(joined, "Ali-Old") || strings.Contains(joined, "DS-Old") || strings.Contains(joined, " RTB") {
		t.Fatalf("unexpected stale name or RTB currency in alert payloads: %s", joined)
	}
}
