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

func TestJSONStringFieldStreamer(t *testing.T) {
	var out strings.Builder
	jfs := newJSONStringFieldStreamer("answer", func(d string) {
		out.WriteString(d)
	})
	raw := "```json\n" + `{"nested":{"answer":"IGNORE"},"intent":"qa","answer":"Line1\nLine2 \u4e2d\u6587 \ud83d\ude00 \"ok\"","model":"x"}` + "\n```"
	// Feed 1 byte at a time to stress-test UTF-8, escape, and surrogate boundary handling.
	for i := 0; i < len(raw); i++ {
		jfs.Feed(raw[i : i+1])
	}
	want := "Line1\nLine2 中文 😀 \"ok\""
	if out.String() != want {
		t.Fatalf("unexpected streamed field value: got %q want %q", out.String(), want)
	}
}

func TestJSONPartialStreamer(t *testing.T) {
	type evt struct {
		field string
		app   bool
		raw   string
	}
	var evts []evt
	ps := newJSONPartialStreamer("answer", func(field string, appendElem bool, raw json.RawMessage) {
		evts = append(evts, evt{field: field, app: appendElem, raw: string(raw)})
	})
	raw := "Preamble {not json}\n```json\n" +
		`{"intent":"qa","answer":"escaped \"}\" {nested} ok","health_score":86,"key_metrics":[{"label":"A","value":"1"},{"label":"B","value":"2"}],"highlights":["h1","h2"],"recommendations":[{"id":"r1","title":"Cut idle"},{"id":"r2","title":"Downgrade"}],"visual":{"type":"bar","data":[{"label":"X","value":10}]}}` +
		"\n```"
	// Feed 1 byte at a time to stress-test boundaries.
	for i := 0; i < len(raw); i++ {
		ps.Feed(raw[i : i+1])
	}
	want := []evt{
		{field: "intent", app: false, raw: `"qa"`},
		{field: "health_score", app: false, raw: `86`},
		{field: "key_metrics", app: true, raw: `{"label":"A","value":"1"}`},
		{field: "key_metrics", app: true, raw: `{"label":"B","value":"2"}`},
		{field: "highlights", app: true, raw: `"h1"`},
		{field: "highlights", app: true, raw: `"h2"`},
		{field: "recommendations", app: true, raw: `{"id":"r1","title":"Cut idle"}`},
		{field: "recommendations", app: true, raw: `{"id":"r2","title":"Downgrade"}`},
		{field: "visual", app: false, raw: `{"type":"bar","data":[{"label":"X","value":10}]}`},
	}
	if len(evts) != len(want) {
		t.Fatalf("unexpected partial event count: got %d (%+v), want %d", len(evts), evts, len(want))
	}
	for i := range want {
		if evts[i] != want[i] {
			t.Fatalf("partial event %d mismatch: got %+v, want %+v", i, evts[i], want[i])
		}
	}

	// Regression 1: Unclosed preamble '{' before real root object + unicode-escaped key.
	evts = nil
	psPre := newJSONPartialStreamer("summary", func(field string, appendElem bool, raw json.RawMessage) {
		evts = append(evts, evt{field: field, app: appendElem, raw: string(raw)})
	})
	psPre.Feed(`Note {unclosed {"\u0069ntent":"qa","items":[{"goal":"power_30d","expr":"sum(x)"}]}`)
	if len(evts) != 2 || evts[0].field != "intent" || evts[0].raw != `"qa"` || evts[1].field != "items" || !evts[1].app {
		t.Fatalf("preamble recovery/escaped key failed: %+v", evts)
	}

	// Regression 2: Bracket mismatch aborts cleanly without emitting malformed outer object.
	evts = nil
	psBad := newJSONPartialStreamer("", func(field string, appendElem bool, raw json.RawMessage) {
		evts = append(evts, evt{field: field, app: appendElem, raw: string(raw)})
	})
	psBad.Feed(`{"a":{"x":[1,2}},"b":"should-not-emit"}`)
	if len(evts) != 0 || !psBad.done {
		t.Fatalf("expected clean abort on bracket mismatch, got done=%v evts=%+v", psBad.done, evts)
	}

	// Regression 3: Skipped field with invalid primitive in preamble does not lock done=true.
	evts = nil
	psSkip := newJSONPartialStreamer("answer", func(field string, appendElem bool, raw json.RawMessage) {
		evts = append(evts, evt{field: field, app: appendElem, raw: string(raw)})
	})
	psSkip.Feed(`{"answer": broken {"intent":"qa"}`)
	if len(evts) != 1 || evts[0].field != "intent" {
		t.Fatalf("expected recovery after malformed skipped primitive, got %+v", evts)
	}

	// Regression 4: Runaway array is bounded by maxPartialEvents.
	var count int
	psCap := newJSONPartialStreamer("", func(string, bool, json.RawMessage) {
		count++
	})
	var arr strings.Builder
	arr.WriteString(`{"items":[`)
	for i := 0; i < maxPartialEvents+20; i++ {
		if i > 0 {
			arr.WriteByte(',')
		}
		arr.WriteString(`"x"`)
	}
	arr.WriteString(`]}`)
	psCap.Feed(arr.String())
	if count != maxPartialEvents || !psCap.done {
		t.Fatalf("expected capped %d partial events with done=true, got count=%d done=%v", maxPartialEvents, count, psCap.done)
	}
}

func TestLLMChatSSEStreaming(t *testing.T) {
	srv, handler, cookie := setupFinOpsAdmin(t)
	ctx := t.Context()
	u, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if u == nil {
		t.Fatal("missing admin user")
	}

	// Mock upstream OpenAI SSE server emitting reasoning_content + JSON answer deltas.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Analyzing ledger...\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"intent\\\":\\\"qa\\\",\\\"answer\\\":\\\"Hello \"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"world!\\\"}\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer upstream.Close()

	llmCfgJSON := `{"enabled":true,"provider":"openai","base_url":"` + upstream.URL + `","model":"deepseek-reasoner","qa_enabled":true}`
	_ = srv.Store.SetUserSetting(ctx, u.ID, "llm_config", llmCfgJSON, false)
	keyEnc, _ := srv.Cipher.EncryptString("sk-test-stream")
	_ = srv.Store.SetUserSetting(ctx, u.ID, "llm_api_key", keyEnc, true)

	ts := httptest.NewServer(handler)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/llm/chat", strings.NewReader(`{"message":"hi","lang":"en"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("SSE request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected SSE response: status=%d ct=%s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	bodyBytes := new(bytes.Buffer)
	_, _ = bodyBytes.ReadFrom(resp.Body)
	body := bodyBytes.String()
	for _, want := range []string{"event: stage", "event: thought", "Analyzing ledger...", "event: partial", `"field":"intent"`, "event: answer_delta", "Hello ", "world!", "event: result"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in SSE stream:\n%s", want, body)
		}
	}

	// Verify stream_enabled=false persists across PUT/GET and suppresses upstream stream=true.
	var sawUpstreamStream bool
	nonStreamUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if v, ok := payload["stream"].(bool); ok && v {
			sawUpstreamStream = true
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"intent\":\"qa\",\"answer\":\"Non-stream ok\"}"}}]}`))
	}))
	defer nonStreamUp.Close()

	putBody := `{"enabled":true,"provider":"openai","base_url":"` + nonStreamUp.URL + `","model":"gpt-4o-mini","api_key":"sk-test-nonstream","stream_enabled":false,"qa_enabled":true}`
	pw := httptest.NewRecorder()
	pr := httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", strings.NewReader(putBody))
	pr.AddCookie(cookie)
	handler.ServeHTTP(pw, pr)
	if pw.Code != http.StatusOK || !strings.Contains(pw.Body.String(), `"stream_enabled":false`) {
		t.Fatalf("expected stream_enabled=false persisted on PUT, got %d %s", pw.Code, pw.Body.String())
	}
	gw := httptest.NewRecorder()
	gr := httptest.NewRequest(http.MethodGet, "/api/v1/settings/llm", nil)
	gr.AddCookie(cookie)
	handler.ServeHTTP(gw, gr)
	if gw.Code != http.StatusOK || !strings.Contains(gw.Body.String(), `"stream_enabled":false`) {
		t.Fatalf("expected stream_enabled=false returned on GET, got %d %s", gw.Code, gw.Body.String())
	}

	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/llm/chat", strings.NewReader(`{"message":"hi","lang":"en"}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Accept", "text/event-stream")
	req2.AddCookie(cookie)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("non-stream SSE request failed: %v", err)
	}
	defer func() { _ = resp2.Body.Close() }()
	buf2 := new(bytes.Buffer)
	_, _ = buf2.ReadFrom(resp2.Body)
	if sawUpstreamStream || !strings.Contains(buf2.String(), "event: stage") || !strings.Contains(buf2.String(), "Non-stream ok") || !strings.Contains(buf2.String(), "event: result") {
		t.Fatalf("unexpected non-stream chat result: sawUpstreamStream=%v body=%s", sawUpstreamStream, buf2.String())
	}

	// Verify handleLLMChat returns HTTP 400 (NOT 200 SSE) when qa_enabled=false
	_ = srv.Store.SetUserSetting(ctx, u.ID, "llm_config", `{"enabled":true,"provider":"openai","base_url":"`+nonStreamUp.URL+`","model":"gpt-4o-mini","qa_enabled":false}`, false)
	badChatReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/llm/chat", strings.NewReader(`{"message":"hi","lang":"en"}`))
	badChatReq.Header.Set("Content-Type", "application/json")
	badChatReq.Header.Set("Accept", "text/event-stream")
	badChatReq.AddCookie(cookie)
	badChatResp, err := http.DefaultClient.Do(badChatReq)
	if err != nil {
		t.Fatalf("disabled chat SSE request failed: %v", err)
	}
	_ = badChatResp.Body.Close()
	if badChatResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 before SSE when qa_enabled=false, got %d", badChatResp.StatusCode)
	}

	// Verify routeScopedTimeoutMiddleware only grants stream timeout to POST SSE routes
	var sawDeadline time.Duration
	mw := routeScopedTimeoutMiddleware(60*time.Second, 150*time.Second)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dl, _ := r.Context().Deadline()
		sawDeadline = time.Until(dl)
		w.WriteHeader(http.StatusOK)
	}))
	mw.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions?stream=1", nil))
	if sawDeadline > 65*time.Second {
		t.Fatalf("expected non-SSE route capped at 60s even with ?stream=1, got %v", sawDeadline)
	}
	sseReq := httptest.NewRequest(http.MethodPost, "/api/v1/llm/chat", nil)
	sseReq.Header.Set("Accept", "text/event-stream")
	mw.ServeHTTP(httptest.NewRecorder(), sseReq)
	if sawDeadline < 100*time.Second {
		t.Fatalf("expected POST SSE route to receive 150s timeout, got %v", sawDeadline)
	}
}
