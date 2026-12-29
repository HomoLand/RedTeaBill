package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

func setupFinOpsAdmin(t *testing.T) (*Server, http.Handler, *http.Cookie) {
	t.Helper()
	srv, handler := newTestServer(t)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	return srv, handler, w.Result().Cookies()[0]
}

func TestDashboardForecastEndpoint(t *testing.T) {
	srv, handler, cookie := setupFinOpsAdmin(t)
	ctx := t.Context()
	u, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if u == nil {
		t.Fatal("missing admin user")
	}
	now := time.Now().UTC()
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: u.ID, Name: "BF Server", Category: "vps", Status: "active",
		BillingType: "fixed", Currency: "CNY", Amount: 600, BillingCycle: "annual",
		NextRenewalDate: now.AddDate(0, 0, 5).Format("2006-01-02"),
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/forecast", nil)
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var fc renewal.CashflowForecast
	if err := json.Unmarshal(rr.Body.Bytes(), &fc); err != nil {
		t.Fatalf("decode forecast: %v", err)
	}
	if len(fc.Months) != 12 || fc.SinkingFundMonthly < 49.9 {
		t.Fatalf("unexpected forecast: months=%d sinking=%.2f", len(fc.Months), fc.SinkingFundMonthly)
	}
}

func TestInfraEfficiencyAndTierForecast(t *testing.T) {
	srv, handler, cookie := setupFinOpsAdmin(t)
	ctx := t.Context()
	u, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if u == nil {
		t.Fatal("missing admin user")
	}
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID: u.ID, Name: "Idle VPS", Category: "vps", Status: "active",
		BillingType: "fixed", Currency: "CNY", Amount: 40, BillingCycle: "monthly",
		TrafficQuotaGB: 1000,
	})
	_ = srv.Store.SetUserSetting(ctx, u.ID, "electricity_tariff", `{"mode":"tiered","tier_cycle":"annual","currency":"CNY","tiers":[{"up_to_kwh":1000,"rate":0.5},{"up_to_kwh":0,"rate":0.9}]}`, false)
	srv.setUserElecState(u.ID, func(st *userElecState) {
		st.lastKWh = 300
		st.lastAt = time.Now().UTC().Format(time.RFC3339)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var body struct {
		VPSEfficiency renewal.VPSEfficiencySummary `json:"vps_efficiency"`
		Electricity   struct {
			TierForecast map[string]any `json:"tier_forecast"`
		} `json:"electricity"`
		BurnRates map[string]renewal.BurnRateResult `json:"burn_rates"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode infra overview: %v", err)
	}
	if body.Electricity.TierForecast == nil || body.BurnRates == nil {
		t.Fatalf("expected tier_forecast and burn_rates populated, got %+v", body)
	}
}

func TestNewAlertRuleValidation(t *testing.T) {
	_, handler, cookie := setupFinOpsAdmin(t)

	badPayload := `{"rules":[{"rule_type":"spend_velocity_spike","enabled":true,"threshold_json":"{\"multiplier\":1.1,\"min_daily_amount\":5,\"currency\":\"USD\"}"}]}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/alerts/rules", bytes.NewBufferString(badPayload))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for multiplier < 1.5, got %d: %s", rr.Code, rr.Body.String())
	}

	goodPayload := `{"rules":[{"rule_type":"spend_velocity_spike","enabled":true,"threshold_json":"{\"multiplier\":3,\"min_daily_amount\":5,\"currency\":\"USD\"}"},{"rule_type":"power_tier_jump","enabled":true,"threshold_json":"{\"days_before\":14}"}]}`
	req2 := httptest.NewRequest(http.MethodPut, "/api/v1/alerts/rules", bytes.NewBufferString(goodPayload))
	req2.AddCookie(cookie)
	req2.Header.Set("Content-Type", "application/json")
	rr2 := httptest.NewRecorder()
	handler.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid rules, got %d: %s", rr2.Code, rr2.Body.String())
	}
}

func TestWrappedReportAndDraftDeleteBatch(t *testing.T) {
	srv, handler, cookie := setupFinOpsAdmin(t)
	ctx := t.Context()
	u, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if u == nil {
		t.Fatal("missing admin user")
	}
	year := time.Now().UTC().Format("2006")
	_ = srv.Store.CreateBill(ctx, &db.Bill{
		UserID: u.ID, Title: "Annual VPS", Vendor: "Hetzner", Category: "vps",
		PaidDate: year + "-03-10", ListAmount: 200, DiscountAmount: 60, PaidAmount: 140,
		Currency: "CNY", BaseCurrency: "CNY", FXRate: 1.0, BaseAmount: 140,
	})
	_ = srv.Store.CreateBill(ctx, &db.Bill{
		UserID: u.ID, Title: "Power", Vendor: "Grid", Category: "electricity",
		PaidDate: year + "-04-15", ListAmount: 120, PaidAmount: 120, UsageKWh: 200,
		Currency: "CNY", BaseCurrency: "CNY", FXRate: 1.0, BaseAmount: 120,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/reports/wrapped?period="+year+"&lang=zh", nil)
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var rep wrappedReport
	if err := json.Unmarshal(rr.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode wrapped: %v", err)
	}
	if rep.Mode != "year" || rep.TotalPaid < 259.9 || rep.DiscountSaved < 59.9 || rep.PowerKWh < 199.9 || rep.PersonaTitle == "" || len(rep.TopVendors) == 0 || rep.TopVendors[0].RedactedName == "" {
		t.Fatalf("unexpected wrapped report: %+v", rep)
	}
	if got := formatNum1(12.0); got != "12" {
		t.Fatalf("formatNum1(12.0) = %q, want 12", got)
	}
	if got := formatNum2(60.5); got != "60.50" {
		t.Fatalf("formatNum2(60.5) = %q, want 60.50", got)
	}

	// Batch delete drafts
	d1 := &db.EntryDraft{UserID: u.ID, Source: "manual", Status: "pending", Title: "Draft 1", Action: "create_subscription", PayloadJSON: `{}`}
	d2 := &db.EntryDraft{UserID: u.ID, Source: "manual", Status: "pending", Title: "Draft 2", Action: "create_subscription", PayloadJSON: `{}`}
	if err := srv.Store.CreateEntryDraft(ctx, d1); err != nil {
		t.Fatalf("create d1: %v", err)
	}
	if err := srv.Store.CreateEntryDraft(ctx, d2); err != nil {
		t.Fatalf("create d2: %v", err)
	}
	body, _ := json.Marshal(map[string]any{"ids": []string{d1.ID, d2.ID, "nonexistent-id"}})
	delReq := httptest.NewRequest(http.MethodPost, "/api/v1/drafts/delete-batch", bytes.NewReader(body))
	delReq.Header.Set("Content-Type", "application/json")
	delReq.AddCookie(cookie)
	delRR := httptest.NewRecorder()
	handler.ServeHTTP(delRR, delReq)
	if delRR.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", delRR.Code, delRR.Body.String())
	}
	var resp struct {
		Deleted      int `json:"deleted"`
		Failed       int `json:"failed"`
		PendingCount int `json:"pending_count"`
	}
	_ = json.Unmarshal(delRR.Body.Bytes(), &resp)
	if resp.Deleted != 2 || resp.Failed != 1 || resp.PendingCount != 0 {
		t.Fatalf("unexpected delete-batch response: %+v", resp)
	}
}

func TestEmailInboxCRUDValidationAndStateMachine(t *testing.T) {
	srv, handler, cookie := setupFinOpsAdmin(t)
	ctx := t.Context()
	u, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if u == nil {
		t.Fatal("missing admin user")
	}

	// 1. Ad-hoc test rejects CRLF injection and invalid host
	badTest := httptest.NewRequest(http.MethodPost, "/api/v1/email/inboxes/test", strings.NewReader(`{"host":"imap.qq.com","port":993,"username":"a\r\nb","password":"pw"}`))
	badTest.Header.Set("Content-Type", "application/json")
	badTest.AddCookie(cookie)
	badTestRR := httptest.NewRecorder()
	handler.ServeHTTP(badTestRR, badTest)
	if badTestRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on ad-hoc CRLF username, got %d: %s", badTestRR.Code, badTestRR.Body.String())
	}

	// 2. CRUD & secret masking
	body := `{"name":"QQ Mail","host":"imap.qq.com","port":993,"use_tls":true,"username":"me@qq.com","password":"super-secret-password","folder":"INBOX","sync_interval_minutes":15}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/email/inboxes", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated || strings.Contains(rr.Body.String(), "super-secret-password") {
		t.Fatalf("create inbox failed or leaked password: %d %s", rr.Code, rr.Body.String())
	}
	var created db.EmailInbox
	_ = json.Unmarshal(rr.Body.Bytes(), &created)
	if created.ID == "" || created.MaskedPassword == "" {
		t.Fatalf("unexpected created inbox: %+v", created)
	}

	updReq := httptest.NewRequest(http.MethodPut, "/api/v1/email/inboxes/"+created.ID, strings.NewReader(`{"name":"QQ Primary","sender_filter":"hetzner.com"}`))
	updReq.Header.Set("Content-Type", "application/json")
	updReq.AddCookie(cookie)
	updRR := httptest.NewRecorder()
	handler.ServeHTTP(updRR, updReq)
	if updRR.Code != http.StatusOK {
		t.Fatalf("update inbox failed: %d %s", updRR.Code, updRR.Body.String())
	}
	var updated db.EmailInbox
	_ = json.Unmarshal(updRR.Body.Bytes(), &updated)
	if updated.Name != "QQ Primary" || updated.MaskedPassword == "" || updated.SenderFilter != "hetzner.com" {
		t.Fatalf("expected name/sender_filter updated and masked password kept: %+v", updated)
	}

	// Partial PUT omitting sender_filter must preserve it; explicit "" clears it
	toggleReq := httptest.NewRequest(http.MethodPut, "/api/v1/email/inboxes/"+created.ID, strings.NewReader(`{"enabled":false}`))
	toggleReq.Header.Set("Content-Type", "application/json")
	toggleReq.AddCookie(cookie)
	toggleRR := httptest.NewRecorder()
	handler.ServeHTTP(toggleRR, toggleReq)
	if toggleRR.Code != http.StatusOK {
		t.Fatalf("toggle inbox failed: %d %s", toggleRR.Code, toggleRR.Body.String())
	}
	var toggled db.EmailInbox
	_ = json.Unmarshal(toggleRR.Body.Bytes(), &toggled)
	if toggled.Enabled || toggled.SenderFilter != "hetzner.com" {
		t.Fatalf("expected enabled=false and sender_filter preserved, got: %+v", toggled)
	}
	clearReq := httptest.NewRequest(http.MethodPut, "/api/v1/email/inboxes/"+created.ID, strings.NewReader(`{"sender_filter":""}`))
	clearReq.Header.Set("Content-Type", "application/json")
	clearReq.AddCookie(cookie)
	clearRR := httptest.NewRecorder()
	handler.ServeHTTP(clearRR, clearReq)
	var cleared db.EmailInbox
	_ = json.Unmarshal(clearRR.Body.Bytes(), &cleared)
	if clearRR.Code != http.StatusOK || cleared.SenderFilter != "" {
		t.Fatalf("expected explicit empty sender_filter to clear field, got %d %+v", clearRR.Code, cleared)
	}

	// Ad-hoc test with inbox_id rejects changing host or username with blank password
	diffHostReq := httptest.NewRequest(http.MethodPost, "/api/v1/email/inboxes/test", strings.NewReader(`{"inbox_id":"`+created.ID+`","host":"imap.evil.example","port":993,"username":"me@qq.com","password":""}`))
	diffHostReq.Header.Set("Content-Type", "application/json")
	diffHostReq.AddCookie(cookie)
	diffHostRR := httptest.NewRecorder()
	handler.ServeHTTP(diffHostRR, diffHostReq)
	if diffHostRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when changing host with blank password, got %d: %s", diffHostRR.Code, diffHostRR.Body.String())
	}

	// Manual sync returns 409 when inbox is already marked running
	srv.syncMu.Lock()
	srv.emailRunning[created.ID] = true
	srv.syncMu.Unlock()
	syncReq := httptest.NewRequest(http.MethodPost, "/api/v1/email/inboxes/"+created.ID+"/sync", nil)
	syncReq.AddCookie(cookie)
	syncRR := httptest.NewRecorder()
	handler.ServeHTTP(syncRR, syncReq)
	srv.syncMu.Lock()
	delete(srv.emailRunning, created.ID)
	srv.syncMu.Unlock()
	if syncRR.Code != http.StatusConflict {
		t.Fatalf("expected 409 on concurrent inbox sync, got %d: %s", syncRR.Code, syncRR.Body.String())
	}

	// Deleting inbox also cleans up associated email_messages
	_ = srv.Store.InsertEmailMessage(ctx, &db.EmailMessage{
		UserID: u.ID, InboxID: created.ID, MessageID: "<orphan-check@qq.com>",
		FromAddr: "billing@hetzner.com", Subject: "Orphan check", Stage: "irrelevant", MergeStatus: "filtered",
	})
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/email/inboxes/"+created.ID, nil)
	delReq.AddCookie(cookie)
	delRR := httptest.NewRecorder()
	handler.ServeHTTP(delRR, delReq)
	if delRR.Code != http.StatusOK {
		t.Fatalf("delete inbox failed: %d %s", delRR.Code, delRR.Body.String())
	}
	if has, _ := srv.Store.HasEmailMessage(ctx, u.ID, created.ID, "<orphan-check@qq.com>"); has {
		t.Fatal("expected email_messages deleted when inbox is deleted")
	}

	// 3. Notice -> Paid -> Confirmed -> Duplicate Paid state machine
	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()
	if err := srv.Store.CreateNotificationChannel(ctx, &db.NotificationChannel{
		UserID: u.ID, Name: "Mock Hook", Type: "webhook", Enabled: true,
		ConfigJSON: `{"url":"` + wh.URL + `"}`,
	}); err != nil {
		t.Fatalf("create mock channel: %v", err)
	}

	stageSeq := []llm.EmailBillResult{
		{
			Stage: "notice", Vendor: "Hetzner", InvoiceNumber: "INV-2026-555", Amount: 4.51, Currency: "EUR",
			DueDate: "2027-01-05", Summary: "Upcoming renewal",
		},
		{
			Stage: "paid", Vendor: "Hetzner", InvoiceNumber: "INV-2026-555", Amount: 4.51, Currency: "EUR",
			PaidDate: "2026-12-29", Summary: "Payment received",
			Entry: &llm.ParsedSubscription{
				Action: "create_subscription_and_bill", Name: "Hetzner Node", Category: "vps",
				Vendor: "Hetzner", Currency: "EUR", Amount: 4.51, PaidAmount: 4.51, PaidDate: "2026-12-29",
			},
		},
		{
			Stage: "confirmed", Vendor: "Hetzner", InvoiceNumber: "INV-2026-555", Amount: 4.51, Currency: "EUR",
			PeriodEnd: "2027-02-05", MatchedThreadKey: "hetzner:inv-2026-555", Summary: "Renewed through 2027-02-05",
		},
		{
			Stage: "paid", Vendor: "Hetzner", InvoiceNumber: "INV-2026-555", Amount: 4.51, Currency: "EUR",
			PaidDate: "2026-12-29", MatchedThreadKey: "hetzner:inv-2026-555", Summary: "Duplicate receipt",
		},
		{
			Stage: "confirmed", Vendor: "Spaceship", InvoiceNumber: "SP-9", Amount: 9.88, Currency: "RTB",
			PaidDate: "2026-12-29", Summary: "Domain renewed",
		},
	}
	idx := 0
	srv.emailParser = func(_ context.Context, _ llm.Config, _, _, _, _ string, _ []llm.ExistingSubscription, _ []llm.EmailThreadHint, _ string, _ time.Time) (*llm.EmailBillResult, error) {
		res := stageSeq[idx]
		idx++
		return &res, nil
	}

	postInbound := func(mid, subj string) emailIngestOutcome {
		payload, _ := json.Marshal(map[string]string{
			"from": "billing@hetzner.com", "subject": subj, "text": "Invoice INV-2026-555 EUR 4.51 renewal", "message_id": mid,
		})
		r := httptest.NewRequest(http.MethodPost, "/api/v1/email/inbound", bytes.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("inbound %s expected 200, got %d: %s", mid, w.Code, w.Body.String())
		}
		var out emailIngestOutcome
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode outcome: %v", err)
		}
		return out
	}

	r1 := postInbound("<m1@hz>", "Invoice INV-2026-555 due")
	if r1.Message.MergeStatus != "awaiting_payment" || !r1.Message.NoticeNotified || r1.DraftID != "" {
		t.Fatalf("unexpected notice outcome: %+v", r1.Message)
	}
	r2 := postInbound("<m2@hz>", "Payment received INV-2026-555")
	if r2.Message.MergeStatus != "merged_from_notice" || r2.DraftID == "" {
		t.Fatalf("unexpected paid outcome: %+v", r2.Message)
	}
	noticeAfter, _ := srv.Store.GetEmailMessage(ctx, u.ID, r1.Message.ID)
	if noticeAfter.MergeStatus != "merged_into_paid" || noticeAfter.DraftID != r2.DraftID {
		t.Fatalf("expected notice updated to merged_into_paid, got %+v", noticeAfter)
	}
	r3 := postInbound("<m3@hz>", "Service renewed INV-2026-555")
	if r3.Message.MergeStatus != "enriched_existing" || r3.DraftID != r2.DraftID {
		t.Fatalf("unexpected confirmed outcome: %+v", r3.Message)
	}
	dr, _ := srv.Store.GetEntryDraft(ctx, u.ID, r2.DraftID)
	if !strings.Contains(dr.PayloadJSON, "2027-02-05") || !strings.Contains(dr.Note, "Confirmed through 2027-02-05") {
		t.Fatalf("expected draft enriched with confirmed period_end, got payload=%s note=%s", dr.PayloadJSON, dr.Note)
	}
	r4 := postInbound("<m4@hz>", "Receipt copy INV-2026-555")
	if r4.Message.MergeStatus != "merged_duplicate" || r4.DraftID != r2.DraftID {
		t.Fatalf("unexpected duplicate paid outcome: %+v", r4.Message)
	}
	// Standalone confirmed sanitizes hallucinated RTB currency to fiat accounting currency
	r5 := postInbound("<sp9@spaceship.com>", "Order confirmed SP-9")
	if r5.Message.MergeStatus != "draft_created" || r5.Message.Currency == "RTB" {
		t.Fatalf("expected standalone confirmed draft with fiat currency, got %+v", r5.Message)
	}
	if cnt, _ := srv.Store.CountPendingEntryDrafts(ctx, u.ID); cnt != 2 {
		t.Fatalf("expected 2 total pending drafts, got %d", cnt)
	}
}
