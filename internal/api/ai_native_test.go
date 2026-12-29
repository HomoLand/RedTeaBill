package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

func setupTwoUsersWithAI(t *testing.T, llmHandler func(turn int, body string) string) (*Server, http.Handler, *http.Cookie, string, *http.Cookie, string) {
	t.Helper()
	srv, handler := newTestServer(t)

	// Setup admin user (u1)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	adminCookie := w.Result().Cookies()[0]

	// Create personal API token for admin
	createToken := func(cookie *http.Cookie, name string) string {
		t.Helper()
		rw := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens", bytes.NewBufferString(`{"name":"`+name+`"}`))
		req.AddCookie(cookie)
		handler.ServeHTTP(rw, req)
		if rw.Code != http.StatusCreated {
			t.Fatalf("create token failed: %d %s", rw.Code, rw.Body.String())
		}
		var tokResp struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(rw.Body.Bytes(), &tokResp)
		return tokResp.Token
	}
	adminToken := createToken(adminCookie, "mcp-admin")

	// Create second user (u2) and log in
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users", bytes.NewBufferString(`{"username":"bob","email":"bob@example.com","password":"password123","role":"user","enabled":true}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bob failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"bob","password":"password123"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("login bob failed: %d %s", w.Code, w.Body.String())
	}
	bobCookie := w.Result().Cookies()[0]
	bobToken := createToken(bobCookie, "mcp-bob")

	// Mock LLM server (thread-safe)
	var mu sync.Mutex
	turn := 0
	mockLLM := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		raw, _ := json.Marshal(payload)
		mu.Lock()
		cur := turn
		turn++
		mu.Unlock()
		reply := llmHandler(cur, string(raw))
		rw.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(rw).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": reply}},
			},
		})
	}))
	t.Cleanup(mockLLM.Close)

	// Configure LLM for admin
	llmCfg := map[string]any{
		"enabled":                   true,
		"provider":                  "openai",
		"base_url":                  mockLLM.URL + "/v1",
		"model":                     "gpt-4o-mini",
		"api_key":                   "sk-test-secret-123456",
		"supports_vision":           true,
		"qa_enabled":                true,
		"smart_entry_enabled":       true,
		"alert_attribution_enabled": true,
	}
	b, _ := json.Marshal(llmCfg)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewReader(b))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save llm settings failed: %d %s", w.Code, w.Body.String())
	}

	return srv, handler, adminCookie, adminToken, bobCookie, bobToken
}

func TestMCPAuthToolsAndIsolation(t *testing.T) {
	_, handler, adminCookie, adminToken, _, bobToken := setupTwoUsersWithAI(t, func(_ int, _ string) string { return "{}" })

	// 1. Session cookie must be rejected on /api/v1/mcp
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when using cookie on /api/v1/mcp, got %d %s", w.Code, w.Body.String())
	}

	callMCP := func(tok, body string) map[string]any {
		t.Helper()
		rw := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		handler.ServeHTTP(rw, r)
		if rw.Code != http.StatusOK {
			t.Fatalf("mcp call failed %d: %s", rw.Code, rw.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rw.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode mcp resp: %v body=%s", err, rw.Body.String())
		}
		return out
	}

	initRes := callMCP(adminToken, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if initRes["result"] == nil {
		t.Fatalf("missing initialize result: %#v", initRes)
	}
	listRes := callMCP(adminToken, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := listRes["result"].(map[string]any)["tools"].([]any)
	if len(tools) < 8 {
		t.Fatalf("expected >=8 MCP tools, got %d", len(tools))
	}
	ov := callMCP(adminToken, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_overview","arguments":{}}}`)
	if ov["error"] != nil {
		t.Fatalf("get_overview failed: %#v", ov)
	}
	dr := callMCP(adminToken, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"create_draft_entry","arguments":{"name":"MCP Draft VPS","amount":15,"currency":"USD","category":"vps"}}}`)
	if dr["error"] != nil {
		t.Fatalf("create_draft_entry failed: %#v", dr)
	}
	sub := callMCP(adminToken, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"create_subscription","arguments":{"name":"MCP Direct Sub","amount":10,"currency":"USD","category":"saas"}}}`)
	if sub["error"] != nil {
		t.Fatalf("create_subscription failed: %#v", sub)
	}

	// Cross-user isolation: bob must not see admin's subscription or draft
	bobSubs := callMCP(bobToken, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_subscriptions","arguments":{}}}`)
	rawBobSubs, _ := json.Marshal(bobSubs)
	if strings.Contains(string(rawBobSubs), "MCP Direct Sub") {
		t.Fatalf("cross-user MCP leak in list_subscriptions: %s", string(rawBobSubs))
	}
	bobDrafts := callMCP(bobToken, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"list_drafts","arguments":{}}}`)
	rawBobDrafts, _ := json.Marshal(bobDrafts)
	if strings.Contains(string(rawBobDrafts), "MCP Draft VPS") {
		t.Fatalf("cross-user MCP leak in list_drafts: %s", string(rawBobDrafts))
	}
}

func TestDraftsAndBulkImportFlow(t *testing.T) {
	_, handler, adminCookie, _, bobCookie, _ := setupTwoUsersWithAI(t, func(_ int, _ string) string {
		return "```json\n{\"summary\":\"1 imported\",\"items\":[{\"action\":\"create_subscription\",\"name\":\"Imported Sub\",\"category\":\"saas\",\"vendor\":\"Fastmail\",\"currency\":\"USD\",\"amount\":5,\"billing_cycle\":\"monthly\"}]}\n```"
	})

	// Bulk import saved to drafts
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/llm/import-parse", bytes.NewBufferString(`{"content":"Fastmail,$5/mo","filename":"notes.md","save_to_drafts":true}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("import-parse failed: %d %s", w.Code, w.Body.String())
	}
	var impResp struct {
		Drafts       []db.EntryDraft `json:"drafts"`
		PendingCount int             `json:"pending_count"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &impResp)
	if len(impResp.Drafts) != 1 || impResp.PendingCount != 1 {
		t.Fatalf("unexpected import drafts: %#v", impResp)
	}
	draftID := impResp.Drafts[0].ID

	// Cross-user apply must fail (404)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/drafts/"+draftID+"/apply", bytes.NewBufferString(`{}`))
	req.AddCookie(bobCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 cross-user apply draft, got %d", w.Code)
	}

	// Owner applies via batch
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/drafts/apply-batch", bytes.NewBufferString(`{"ids":["`+draftID+`"]}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"applied":1`) {
		t.Fatalf("apply-batch failed: %d %s", w.Code, w.Body.String())
	}
}

func TestAssistantChatWhatIfMutateAndConfirm(t *testing.T) {
	_, handler, adminCookie, _, bobCookie, _ := setupTwoUsersWithAI(t, func(turn int, body string) string {
		switch turn {
		case 0:
			return "```json\n{\"intent\":\"what_if\",\"answer\":\"Checking budget\",\"what_if\":{\"verdict\":\"caution\",\"headline\":\"Fits tightly\",\"summary\":\"Adds 12/mo\",\"candidate\":{\"name\":\"RackNerd\",\"category\":\"vps\",\"vendor\":\"RackNerd\",\"amount\":12,\"currency\":\"CNY\",\"billing_cycle\":\"monthly\"},\"pros\":[\"Low cost\"],\"cons\":[\"Overlap\"]}}\n```"
		case 1:
			return "```json\n{\"intent\":\"mutate\",\"answer\":\"Ready to add sub\",\"proposed_actions\":[{\"type\":\"create_subscription\",\"summary\":\"Add Test Sub\",\"entry\":{\"action\":\"create_subscription\",\"name\":\"Chat Sub\",\"category\":\"saas\",\"vendor\":\"Acme\",\"currency\":\"USD\",\"amount\":9,\"billing_cycle\":\"monthly\"}}]}\n```"
		case 2:
			return "```json\n{\"intent\":\"mutate\",\"answer\":\"Draftable sub\",\"proposed_actions\":[{\"type\":\"create_subscription\",\"summary\":\"Add Draft Sub\",\"entry\":{\"action\":\"create_subscription\",\"name\":\"Drafted Chat Sub\",\"category\":\"saas\",\"vendor\":\"Acme\",\"currency\":\"USD\",\"amount\":6,\"billing_cycle\":\"monthly\"}}]}\n```"
		case 3:
			return "```json\n{\"intent\":\"mutate\",\"answer\":\"Cancelable sub\",\"proposed_actions\":[{\"type\":\"create_subscription\",\"summary\":\"Add Cancel Sub\",\"entry\":{\"action\":\"create_subscription\",\"name\":\"Canceled Chat Sub\",\"category\":\"saas\",\"vendor\":\"Acme\",\"currency\":\"USD\",\"amount\":4,\"billing_cycle\":\"monthly\"}}]}\n```"
		default:
			return "```json\n{\"intent\":\"qa\",\"answer\":\"Done\",\"key_metrics\":[{\"label\":\"Total\",\"value\":\"0\"}]}\n```"
		}
	})

	// Set monthly budget for exact Go math check
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/general", bytes.NewBufferString(`{"base_currency":"CNY","monthly_budget":100,"monthly_budget_currency":"CNY"}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)

	// Turn 1: What-If
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/chat", bytes.NewBufferString(`{"session_id":"s1","message":"Should I buy RackNerd 12 CNY/mo?","lang":"en"}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"after_pct":12`) {
		t.Fatalf("what-if exact math mismatch: %d %s", w.Code, w.Body.String())
	}

	propose := func(msg string) string {
		t.Helper()
		rw := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/llm/chat", bytes.NewBufferString(`{"session_id":"s1","message":"`+msg+`","lang":"en"}`))
		r.AddCookie(adminCookie)
		handler.ServeHTTP(rw, r)
		if rw.Code != http.StatusOK {
			t.Fatalf("chat mutate failed: %d %s", rw.Code, rw.Body.String())
		}
		var chatResp struct {
			ActionID string `json:"action_id"`
		}
		_ = json.Unmarshal(rw.Body.Bytes(), &chatResp)
		if chatResp.ActionID == "" {
			t.Fatalf("expected action_id, got %s", rw.Body.String())
		}
		return chatResp.ActionID
	}

	// Turn 2: confirm flow (cross-user 404, owner ok, replay 404)
	actionID := propose("Add Chat Sub $9/mo")
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/actions/"+actionID+"/confirm", bytes.NewBufferString(`{}`))
	req.AddCookie(bobCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 cross-user confirm, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/actions/"+actionID+"/confirm", bytes.NewBufferString(`{}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"executed":1`) {
		t.Fatalf("confirm failed: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/actions/"+actionID+"/confirm", bytes.NewBufferString(`{}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on replay confirm, got %d", w.Code)
	}

	// Turn 3: save to draft flow
	draftActID := propose("Stage Draft Sub $6/mo")
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/actions/"+draftActID+"/draft", bytes.NewBufferString(`{}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"pending_count":1`) {
		t.Fatalf("draft action failed: %d %s", w.Code, w.Body.String())
	}

	// Turn 4: cancel flow
	cancelActID := propose("Cancel Sub $4/mo")
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/actions/"+cancelActID+"/cancel", bytes.NewBufferString(`{}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("cancel action failed: %d %s", w.Code, w.Body.String())
	}
	// Cancel replay must fail (404)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/llm/actions/"+cancelActID+"/cancel", bytes.NewBufferString(`{}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on replay cancel, got %d", w.Code)
	}
}

func TestLLMAdaptAPISecretRedaction(t *testing.T) {
	_, handler, adminCookie, _, _, _ := setupTwoUsersWithAI(t, func(_ int, _ string) string {
		return "```json\n{\"endpoint_url\":\"https://api.example.com/quota\",\"auth_header\":\"Authorization\",\"auth_prefix\":\"Bearer \",\"balance_path\":\"data.remain_quota\",\"usage_path\":\"data.used_quota\",\"currency\":\"USD\",\"scale_divisor\":500000,\"usage_only\":false,\"explanation\":\"OneAPI adapter\",\"warnings\":[]}\n```"
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/llm/adapt-api", bytes.NewBufferString(`{"sample_json":"{\"data\":{\"remain_quota\":2500000,\"used_quota\":500000}}","lang":"en"}`))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("adapt-api failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-test-secret-123456") {
		t.Fatalf("adapt-api leaked API key: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"scale_divisor":500000`) {
		t.Fatalf("unexpected adapt-api response: %s", w.Body.String())
	}
}

func TestAlertAttributionOnceAndFailOpen(t *testing.T) {
	srv, _ := newTestServer(t)
	ctx := context.Background()
	u := &db.User{Username: "u1", Role: "admin", AuthProvider: "local", Enabled: true}
	_ = srv.Store.CreateUser(ctx, u)
	_ = srv.Store.UpsertAlertRule(ctx, u.ID, "monthly_budget_exceeded", true, `{"percent":80}`)

	var sentCount atomic.Int32
	var lastMsg atomic.Value
	whSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var p map[string]any
		_ = json.NewDecoder(r.Body).Decode(&p)
		sentCount.Add(1)
		if m, ok := p["message"].(string); ok {
			lastMsg.Store(m)
		}
		rw.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	ch := &db.NotificationChannel{
		UserID: u.ID, Name: "Mock", Type: "webhook", Enabled: true,
		ConfigJSON: `{"url":"` + whSrv.URL + `"}`,
	}
	_ = srv.Store.CreateNotificationChannel(ctx, ch)

	var attrCalls atomic.Int32
	ev := &notify.Evaluator{
		Store:        srv.Store,
		Cipher:       srv.Cipher,
		FX:           srv.FX,
		HTTPClient:   whSrv.Client(),
		BaseCurrency: func(context.Context, string) string { return "CNY" },
		Budget:       func(context.Context, string) float64 { return 100 },
		TotalSpend:   func(context.Context, string) float64 { return 95 },
		AttributeAlert: func(_ context.Context, _ string, _ notify.AlertPayload) string {
			attrCalls.Add(1)
			return "AI Diagnosis: VPS spend accounts for 95% of budget."
		},
	}

	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	sent, err := ev.Evaluate(ctx, u.ID, now)
	if err != nil || sent != 1 || sentCount.Load() != 1 {
		t.Fatalf("expected 1 alert sent, got sent=%d hits=%d err=%v", sent, sentCount.Load(), err)
	}
	if attrCalls.Load() != 1 {
		t.Fatalf("expected AttributeAlert called once, got %d", attrCalls.Load())
	}
	if msg, _ := lastMsg.Load().(string); !strings.Contains(msg, "AI Diagnosis:") {
		t.Fatalf("expected attribution appended to message, got %q", msg)
	}

	// Dedup rerun should NOT re-invoke AttributeAlert
	sentDup, err := ev.Evaluate(ctx, u.ID, now.Add(time.Hour))
	if err != nil || sentDup != 0 || attrCalls.Load() != 1 {
		t.Fatalf("expected dedup to skip AttributeAlert, sent=%d calls=%d err=%v", sentDup, attrCalls.Load(), err)
	}
}

func TestTelegramBotAllowlistAndDialogue(t *testing.T) {
	srv, _, _, _, _, _ := setupTwoUsersWithAI(t, func(turn int, _ string) string {
		if turn == 0 {
			return "```json\n{\"intent\":\"qa\",\"answer\":\"TG Answer OK\"}\n```"
		}
		return "```json\n{\"intent\":\"mutate\",\"answer\":\"Add TG Sub\",\"proposed_actions\":[{\"type\":\"create_subscription\",\"summary\":\"Add TG Sub\",\"entry\":{\"action\":\"create_subscription\",\"name\":\"TG Sub\",\"category\":\"saas\",\"currency\":\"USD\",\"amount\":7,\"billing_cycle\":\"monthly\"}}]}\n```"
	})
	users, _ := srv.Store.ListEnabledUsers(context.Background())
	uid := users[0].ID

	var mu sync.Mutex
	var tgCalls []string
	var lastCallbackData string
	tgSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		b, _ := json.Marshal(body)
		mu.Lock()
		tgCalls = append(tgCalls, r.URL.Path+":"+string(b))
		if strings.Contains(string(b), "act:confirm:") {
			idx := strings.Index(string(b), "act:confirm:")
			rest := string(b)[idx:]
			if end := strings.Index(rest, `"`); end > 0 {
				lastCallbackData = rest[:end]
			}
		}
		mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer tgSrv.Close()

	allowed := map[string]bool{"1001": true}
	ctx := context.Background()

	// Blocked chat ID must be ignored
	srv.handleTelegramUpdate(ctx, uid, tgSrv.Client(), tgSrv.URL, "tok", allowed, tgUpdate{
		Message: &tgMessage{Chat: tgChat{ID: 9999}, Text: "hi"},
	}, "en")
	mu.Lock()
	if len(tgCalls) != 0 {
		mu.Unlock()
		t.Fatalf("expected blocked chat ignored, got %v", tgCalls)
	}
	mu.Unlock()

	// Allowed QA message
	srv.handleTelegramUpdate(ctx, uid, tgSrv.Client(), tgSrv.URL, "tok", allowed, tgUpdate{
		Message: &tgMessage{Chat: tgChat{ID: 1001}, Text: "How much did I spend?"},
	}, "en")
	mu.Lock()
	joined := strings.Join(tgCalls, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "TG Answer OK") {
		t.Fatalf("expected QA reply sent to TG, got %s", joined)
	}

	// Mutation proposal -> inline confirm button -> creates subscription
	srv.handleTelegramUpdate(ctx, uid, tgSrv.Client(), tgSrv.URL, "tok", allowed, tgUpdate{
		Message: &tgMessage{Chat: tgChat{ID: 1001}, Text: "Add TG Sub $7/mo"},
	}, "en")
	mu.Lock()
	cbData := lastCallbackData
	mu.Unlock()
	if !strings.HasPrefix(cbData, "act:confirm:") {
		t.Fatalf("expected act:confirm callback button in TG reply, got %q", cbData)
	}
	srv.handleTelegramUpdate(ctx, uid, tgSrv.Client(), tgSrv.URL, "tok", allowed, tgUpdate{
		CallbackQuery: &tgCallbackQuery{
			ID:   "cb-1",
			Data: cbData,
			Message: &tgMessage{
				MessageID: 42,
				Chat:      tgChat{ID: 1001},
			},
		},
	}, "en")
	subs, err := srv.Store.ListSubscriptions(ctx, uid)
	if err != nil {
		t.Fatalf("list subs: %v", err)
	}
	found := false
	for _, s := range subs {
		if s.Name == "TG Sub" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected TG Sub created after confirm callback, got %+v", subs)
	}

	// /reset clears history cleanly
	srv.handleTelegramUpdate(ctx, uid, tgSrv.Client(), tgSrv.URL, "tok", allowed, tgUpdate{
		Message: &tgMessage{Chat: tgChat{ID: 1001}, Text: "/reset"},
	}, "en")
}

func TestNodeResourcesPriorityCapAndCapacity(t *testing.T) {
	srv, handler := newTestServer(t)
	ctx := context.Background()

	// Setup admin
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"password123","base_currency":"CNY"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("setup admin failed: %d %s", w.Code, w.Body.String())
	}
	adminCookie := w.Result().Cookies()[0]
	users, _ := srv.Store.ListEnabledUsers(ctx)
	uid := users[0].ID

	// Mock Prometheus (thread-safe)
	var mu sync.Mutex
	queriedNodes := map[string]int{}
	promSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		mu.Lock()
		if strings.Contains(q, "hoh.ap-east-1.edge") {
			queriedNodes["hoh.ap-east-1.edge"]++
		}
		mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		if strings.Contains(q, "hoh.ap-east-1.edge") {
			switch {
			case strings.Contains(q, "node_cpu_cores"):
				_, _ = rw.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"4"]}]}}`))
			case strings.Contains(q, "node_mem_total"):
				_, _ = rw.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"8.0"]}]}}`))
			case strings.Contains(q, "node_disk_total"):
				_, _ = rw.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"2048.0"]}]}}`))
			case strings.Contains(q, "node_cpu_pct"):
				_, _ = rw.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"63.6"]}]}}`))
			case strings.Contains(q, "node_mem_pct"):
				_, _ = rw.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"62.77"]}]}}`))
			case strings.Contains(q, "node_disk_pct"):
				_, _ = rw.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[1700000000,"71.26"]}]}}`))
			default:
				_, _ = rw.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
			}
			return
		}
		_, _ = rw.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	}))
	defer promSrv.Close()

	// Save Prometheus settings directly so we don't rely on background goroutine timing
	cfgJSON, _ := json.Marshal(map[string]any{
		"enabled":              true,
		"url":                  promSrv.URL,
		"auth_type":            "none",
		"node_cpu_expr":        `node_cpu_pct{instance=~"{{node}}.*"}`,
		"node_mem_expr":        `node_mem_pct{instance=~"{{node}}.*"}`,
		"node_disk_expr":       `node_disk_pct{instance=~"{{node}}.*"}`,
		"node_cpu_cores_expr":  `node_cpu_cores{instance=~"{{node}}.*"}`,
		"node_mem_total_expr":  `node_mem_total{instance=~"{{node}}.*"}`,
		"node_disk_total_expr": `node_disk_total{instance=~"{{node}}.*"}`,
	})
	_ = srv.Store.SetUserSetting(ctx, uid, "prometheus_config", string(cfgJSON), false)

	// Seed 35 cloud_fixed subs with ONLY LinkedEntity (no explicit PrometheusNode) that sort BEFORE our VPS
	for i := 0; i < 35; i++ {
		_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
			UserID:          uid,
			Name:            "Cloud Box",
			Category:        "cloud_fixed",
			Currency:        "CNY",
			Amount:          10,
			BillingCycle:    "monthly",
			NextRenewalDate: "2026-12-30",
			Status:          "active",
			LinkedEntity:    "cloud-id-" + string(rune('a'+(i%26))) + string(rune('0'+(i%10))),
		})
	}
	// Target VPS with explicit PrometheusNode sorting AFTER the 35 cloud_fixed subs
	target := &db.Subscription{
		UserID:          uid,
		Name:            "HKG Master Storage",
		Category:        "vps",
		Vendor:          "HostHatch",
		Currency:        "USD",
		Amount:          20,
		BillingCycle:    "monthly",
		NextRenewalDate: "2027-06-01",
		Status:          "active",
		PrometheusNode:  "hoh.ap-east-1.edge",
		TrafficQuotaGB:  20480,
		TrafficResetDay: 1,
		TrafficMode:     "both",
	}
	if err := srv.Store.CreateSubscription(ctx, target); err != nil {
		t.Fatalf("create target sub: %v", err)
	}

	snaps := srv.SyncPrometheusNodeResources(ctx, uid, nil)
	snap, ok := snaps[target.ID]
	if !ok || snap.Status != "ok" {
		t.Fatalf("expected target node synced with ok status past 35 cloud_fixed subs, got %#v (ok=%v)", snap, ok)
	}
	if snap.CPUCores == nil || *snap.CPUCores != 4 || snap.MemTotalGB == nil || *snap.MemTotalGB != 8 || snap.DiskTotalGB == nil || *snap.DiskTotalGB != 2048 {
		t.Fatalf("unexpected node capacity snapshot: %#v", snap)
	}

	// Verify /api/v1/infrastructure/overview returns cpu_cores / mem_total_gb / disk_total_gb
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/infrastructure/overview", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("infra overview failed: %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{`"cpu_avg_7d_pct":63.6`, `"cpu_cores":4`, `"mem_total_gb":8`, `"disk_total_gb":2048`} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %s in infra overview response, got %s", want, body)
		}
	}

	// Verify cached good snapshot is preserved when a subsequent refresh returns empty
	mu.Lock()
	_ = queriedNodes
	mu.Unlock()
	emptyCfgJSON, _ := json.Marshal(map[string]any{
		"enabled":              true,
		"url":                  promSrv.URL,
		"auth_type":            "none",
		"node_cpu_expr":        `empty_metric{instance=~"{{node}}.*"}`,
		"node_mem_expr":        `empty_metric{instance=~"{{node}}.*"}`,
		"node_disk_expr":       `empty_metric{instance=~"{{node}}.*"}`,
		"node_cpu_cores_expr":  `empty_metric{instance=~"{{node}}.*"}`,
		"node_mem_total_expr":  `empty_metric{instance=~"{{node}}.*"}`,
		"node_disk_total_expr": `empty_metric{instance=~"{{node}}.*"}`,
	})
	_ = srv.Store.SetUserSetting(ctx, uid, "prometheus_config", string(emptyCfgJSON), false)
	snaps2 := srv.SyncPrometheusNodeResources(ctx, uid, nil)
	if preserved, ok := snaps2[target.ID]; !ok || preserved.CPUAvg7dPct == nil || *preserved.CPUAvg7dPct != 63.6 {
		t.Fatalf("expected previous good snapshot preserved on empty refresh, got %#v (ok=%v)", preserved, ok)
	}
}

func TestAINativeSecurityHardening(t *testing.T) {
	srv, handler, adminCookie, adminToken, _, _ := setupTwoUsersWithAI(t, func(_ int, _ string) string {
		return "```json\n{\"intent\":\"qa\",\"answer\":\"ok\"}\n```"
	})
	ctx := context.Background()
	u, _ := srv.Store.GetUserByUsername(ctx, "admin")

	// 1. /api/v1/mcp rejects PUT with 405 and returns MCP error on invalid list args
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for PUT /api/v1/mcp, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"create_subscription","arguments":{"name":"BadRTB","amount":10,"currency":"RTB"}}}`))
	req.Header.Set("Authorization", "Bearer "+adminToken)
	handler.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `"isError":true`) || !strings.Contains(w.Body.String(), "RTB") {
		t.Fatalf("expected MCP create_subscription to reject RTB, got %s", w.Body.String())
	}

	// 2. Telegram downloadTGPhoto rejects traversal file_path, rejects non-image bytes, and redacts token on errors
	badPathSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "getFile") {
			_, _ = rw.Write([]byte(`{"ok":true,"result":{"file_path":"../../etc/passwd"}}`))
			return
		}
		http.NotFound(rw, r)
	}))
	defer badPathSrv.Close()
	if _, err := downloadTGPhoto(ctx, badPathSrv.Client(), badPathSrv.URL, "secret-tg-tok", "file1"); err == nil || strings.Contains(err.Error(), "secret-tg-tok") {
		t.Fatalf("expected traversal file_path rejected without leaking token, got %v", err)
	}
	nonImgSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "getFile") {
			rw.Header().Set("Content-Type", "application/json")
			_, _ = rw.Write([]byte(`{"ok":true,"result":{"file_path":"photos/a.jpg"}}`))
			return
		}
		rw.Header().Set("Content-Type", "text/html")
		_, _ = rw.Write([]byte(`<html>not an image</html>`))
	}))
	defer nonImgSrv.Close()
	if _, err := downloadTGPhoto(ctx, nonImgSrv.Client(), nonImgSrv.URL, "secret-tg-tok", "file2"); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("expected non-image photo rejected, got %v", err)
	}
	if _, err := downloadTGPhoto(ctx, &http.Client{Timeout: time.Second}, "http://127.0.0.1:1", "secret-tg-tok", "file3"); err == nil || strings.Contains(err.Error(), "secret-tg-tok") {
		t.Fatalf("expected network error to redact bot token, got %v", err)
	}

	// 3. Drafts: reject applied->pending revert, >100 batch, >64KB import, negative amounts & RTB
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.AddCookie(adminCookie)
		handler.ServeHTTP(rr, r)
		return rr
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/import-parse", `{"content":"`+strings.Repeat("x", 64*1024+1)+`"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on >64KB import-parse, got %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(http.MethodPost, "/api/v1/drafts/apply-batch", `{"ids":[`+strings.TrimSuffix(strings.Repeat(`"a",`, 101), ",")+`]}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on >100 apply-batch, got %d %s", rr.Code, rr.Body.String())
	}
	appliedDr := &db.EntryDraft{UserID: u.ID, Source: "manual", Status: "applied", Title: "Done", Action: "create_subscription", PayloadJSON: `{"name":"Done","amount":5,"currency":"USD"}`}
	_ = srv.Store.CreateEntryDraft(ctx, appliedDr)
	if rr := doReq(http.MethodPut, "/api/v1/drafts/"+appliedDr.ID, `{"status":"pending"}`); rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 reverting applied draft to pending, got %d %s", rr.Code, rr.Body.String())
	}
	if _, err := srv.executeParsedEntry(ctx, u.ID, llm.ParsedSubscription{Action: "add_bill", Name: "Neg", Currency: "USD", PaidAmount: -1}); err == nil {
		t.Fatalf("expected negative bill amount rejected")
	}

	// 4. Assistant endpoints: input bounds, malformed confirm JSON, RTB currency & invalid alert threshold rejected
	if rr := doReq(http.MethodPost, "/api/v1/llm/what-if", `{"text":"`+strings.Repeat("w", 2001)+`"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on >2000 rune what-if text, got %d", rr.Code)
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/adapt-api", `{"sample_json":"`+strings.Repeat("s", 64*1024+1)+`"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on >64KB adapt-api sample_json, got %d", rr.Code)
	}
	if rr := doReq(http.MethodPost, "/api/v1/llm/actions/act_none/confirm", `{bad json`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on malformed confirm JSON, got %d", rr.Code)
	}
	if _, err := srv.executeProposedAction(ctx, u.ID, llm.ProposedAction{
		Type:            "update_alert_rule",
		UpdateAlertRule: &llm.AlertRuleMutationPatch{RuleType: "cloud_low_balance", ThresholdJSON: `{"min_balance":10,"currency":"RTB"}`},
	}); err == nil {
		t.Fatalf("expected executeProposedAction update_alert_rule to reject RTB currency")
	}
	sub := &db.Subscription{UserID: u.ID, Name: "Target", Category: "vps", Currency: "USD", Amount: 10, BillingCycle: "monthly", Status: "active"}
	_ = srv.Store.CreateSubscription(ctx, sub)
	rtb := "RTB"
	if _, err := srv.executeProposedAction(ctx, u.ID, llm.ProposedAction{
		Type:      "update_subscription",
		TargetID:  sub.ID,
		UpdateSub: &llm.SubMutationPatch{Currency: &rtb},
	}); err == nil {
		t.Fatalf("expected executeProposedAction update_subscription to reject RTB currency")
	}
}

func TestTelegramBotDrivenByLLMConfig(t *testing.T) {
	srv, handler, adminCookie, _, _, _ := setupTwoUsersWithAI(t, func(_ int, _ string) string { return "{}" })
	t.Cleanup(srv.stopAllTelegramBots)
	ctx := context.Background()
	users, _ := srv.Store.ListEnabledUsers(ctx)
	uid := users[0].ID

	// Mock Telegram getUpdates endpoint (thread-safe)
	tgSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"ok":true,"result":[]}`))
	}))
	defer tgSrv.Close()

	// Create a Telegram channel with alert-push DISABLED (enabled: false)
	secEnc, _ := srv.Cipher.EncryptMap(map[string]string{"bot_token": "123456:mocktoken"})
	ch := &db.NotificationChannel{
		UserID:     uid,
		Name:       "TG Alerts Off",
		Type:       "telegram",
		Enabled:    false,
		ConfigJSON: `{"chat_id":"1001","api_base":"` + tgSrv.URL + `"}`,
		SecretsEnc: secEnc,
	}
	if err := srv.Store.CreateNotificationChannel(ctx, ch); err != nil {
		t.Fatalf("create tg channel: %v", err)
	}

	// Enable Telegram AI Bot in LLM settings (even though ch.Enabled == false)
	curLLM := srv.GetLLMConfig(ctx, uid)
	llmCfg := map[string]any{
		"enabled":                   true,
		"provider":                  "openai",
		"base_url":                  curLLM.BaseURL,
		"model":                     "gpt-4o-mini",
		"api_key":                   "****",
		"qa_enabled":                true,
		"telegram_bot_enabled":      true,
		"telegram_channel_id":       ch.ID,
		"telegram_allowed_chat_ids": "1001, 2002",
	}
	b, _ := json.Marshal(llmCfg)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewReader(b))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save llm settings failed: %d %s", w.Code, w.Body.String())
	}

	// Confirm bot runner started despite alert-push ch.Enabled == false
	srv.tgBotMu.Lock()
	_, running := srv.tgBots[ch.ID]
	srv.tgBotMu.Unlock()
	if !running {
		t.Fatalf("expected telegram bot running when enabled in LLM settings even with channel push disabled")
	}

	// Check parseAllowedTGChats prefers override list and falls back to channel chat_id
	allowed := parseAllowedTGChats("1001, 2002", map[string]any{"chat_id": "9999"})
	if !allowed["1001"] || !allowed["2002"] || allowed["9999"] {
		t.Fatalf("unexpected override allowlist: %#v", allowed)
	}
	fallback := parseAllowedTGChats("", map[string]any{"chat_id": "9999"})
	if !fallback["9999"] {
		t.Fatalf("expected fallback to channel chat_id, got %#v", fallback)
	}

	// Disable Telegram AI Bot in LLM settings -> bot stops immediately
	llmCfg["telegram_bot_enabled"] = false
	b, _ = json.Marshal(llmCfg)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewReader(b))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("disable tg bot failed: %d %s", w.Code, w.Body.String())
	}
	srv.tgBotMu.Lock()
	_, stillRunning := srv.tgBots[ch.ID]
	srv.tgBotMu.Unlock()
	if stillRunning {
		t.Fatalf("expected telegram bot stopped when disabled in LLM settings")
	}
}

func TestTelegramBotStreamingAndSuggestions(t *testing.T) {
	origInterval := tgStreamEditInterval
	tgStreamEditInterval = 15 * time.Millisecond
	t.Cleanup(func() { tgStreamEditInterval = origInterval })

	srv, handler, adminCookie, _, _, _ := setupTwoUsersWithAI(t, func(_ int, _ string) string { return "{}" })
	ctx := context.Background()
	u, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if u == nil {
		t.Fatal("missing admin user")
	}

	// Mock upstream OpenAI SSE server emitting reasoning_content + answer + suggestions
	var llmMu sync.Mutex
	var llmBodies []string
	sseLLM := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		raw, _ := json.Marshal(payload)
		llmMu.Lock()
		llmBodies = append(llmBodies, string(raw))
		turn := len(llmBodies)
		llmMu.Unlock()

		rw.Header().Set("Content-Type", "text/event-stream")
		if turn == 1 {
			_, _ = rw.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Checking ledger totals...\"}}]}\n\n"))
			time.Sleep(35 * time.Millisecond)
			_, _ = rw.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"intent\\\":\\\"qa\\\",\\\"answer\\\":\\\"Spend is 120 CNY\\\",\\\"suggestions\\\":[\\\"Check idle VPS\\\",\\\"Show top vendors\\\"]}\"}}]}\n\n"))
		} else {
			_, _ = rw.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"intent\\\":\\\"qa\\\",\\\"answer\\\":\\\"Follow-up OK\\\"}\"}}]}\n\n"))
		}
		_, _ = rw.Write([]byte("data: [DONE]\n\n"))
	}))
	defer sseLLM.Close()

	// Point admin's LLM config at the SSE mock
	llmCfg := map[string]any{
		"enabled":    true,
		"provider":   "openai",
		"base_url":   sseLLM.URL + "/v1",
		"model":      "deepseek-reasoner",
		"api_key":    "sk-test-stream-tg",
		"qa_enabled": true,
	}
	b, _ := json.Marshal(llmCfg)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/llm", bytes.NewReader(b))
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update llm cfg failed: %d %s", w.Code, w.Body.String())
	}

	// Mock Telegram Bot API returning message_id: 77 on sendMessage
	var tgMu sync.Mutex
	var tgCalls []string
	var lastSugCallback string
	tgSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		tgMu.Lock()
		tgCalls = append(tgCalls, r.URL.Path+":"+string(raw))
		if strings.Contains(string(raw), "sug:") && lastSugCallback == "" {
			idx := strings.Index(string(raw), "sug:")
			rest := string(raw)[idx:]
			if end := strings.Index(rest, `"`); end > 0 {
				lastSugCallback = rest[:end]
			}
		}
		tgMu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			_, _ = rw.Write([]byte(`{"ok":true,"result":{"message_id":77}}`))
			return
		}
		_, _ = rw.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer tgSrv.Close()

	allowed := map[string]bool{"1001": true}
	// 1. Regular message triggers typing, placeholder send, final edit with <blockquote expandable> + sug buttons
	srv.handleTelegramUpdate(ctx, u.ID, tgSrv.Client(), tgSrv.URL, "tok", allowed, tgUpdate{
		Message: &tgMessage{Chat: tgChat{ID: 1001}, Text: "What is my spend?"},
	}, "en")

	tgMu.Lock()
	joined := strings.Join(tgCalls, "\n")
	sugCB := lastSugCallback
	tgMu.Unlock()

	for _, want := range []string{"/sendChatAction", `"action":"typing"`, "/sendMessage", "/editMessageText", `"message_id":77`, "blockquote expandable", "Spend is 120 CNY", "Check idle VPS", "sug:"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in TG stream calls, got:\n%s", want, joined)
		}
	}
	if !strings.HasPrefix(sugCB, "sug:") {
		t.Fatalf("expected sug: callback data, got %q", sugCB)
	}

	// 2. Unauthorized chat trying to invoke sug callback must be ignored
	tgMu.Lock()
	prevCalls := len(tgCalls)
	tgMu.Unlock()
	srv.handleTelegramUpdate(ctx, u.ID, tgSrv.Client(), tgSrv.URL, "tok", allowed, tgUpdate{
		CallbackQuery: &tgCallbackQuery{
			ID:      "cb-unauth",
			Data:    sugCB,
			Message: &tgMessage{MessageID: 77, Chat: tgChat{ID: 9999}},
		},
	}, "en")
	tgMu.Lock()
	if len(tgCalls) != prevCalls {
		tgMu.Unlock()
		t.Fatalf("expected unauthorized sug callback ignored, got new calls: %v", tgCalls[prevCalls:])
	}
	tgMu.Unlock()

	// 3. Authorized chat invoking sug callback answers query, clears markup, and runs follow-up prompt
	srv.handleTelegramUpdate(ctx, u.ID, tgSrv.Client(), tgSrv.URL, "tok", allowed, tgUpdate{
		CallbackQuery: &tgCallbackQuery{
			ID:      "cb-sug",
			Data:    sugCB,
			Message: &tgMessage{MessageID: 77, Chat: tgChat{ID: 1001}},
		},
	}, "en")
	tgMu.Lock()
	joinedAfter := strings.Join(tgCalls[prevCalls:], "\n")
	tgMu.Unlock()
	for _, want := range []string{"/answerCallbackQuery", "/editMessageReplyMarkup", "Follow-up OK"} {
		if !strings.Contains(joinedAfter, want) {
			t.Fatalf("expected %q after sug callback, got:\n%s", want, joinedAfter)
		}
	}
	llmMu.Lock()
	if len(llmBodies) < 2 || !strings.Contains(llmBodies[1], "Check idle VPS") {
		llmMu.Unlock()
		t.Fatalf("expected follow-up LLM turn to contain 'Check idle VPS', got %v", llmBodies)
	}
	llmMu.Unlock()

	// 4. Slash command with @bot suffix (/due@redteabot) executes cleanly
	llmMu.Lock()
	prevLLM := len(llmBodies)
	llmMu.Unlock()
	srv.handleTelegramUpdate(ctx, u.ID, tgSrv.Client(), tgSrv.URL, "tok", allowed, tgUpdate{
		Message: &tgMessage{Chat: tgChat{ID: 1001}, Text: "/due@redteabot"},
	}, "en")
	llmMu.Lock()
	if len(llmBodies) != prevLLM+1 || !strings.Contains(llmBodies[len(llmBodies)-1], "30 days") {
		llmMu.Unlock()
		t.Fatalf("expected /due@redteabot to trigger 30-day renewal prompt, got %v", llmBodies)
	}
	llmMu.Unlock()
}

func TestAssistantSuggestionsEndpoint(t *testing.T) {
	srv, handler, adminCookie, _, bobCookie, _ := setupTwoUsersWithAI(t, func(_ int, _ string) string { return "{}" })
	ctx := context.Background()
	admin, _ := srv.Store.GetUserByUsername(ctx, "admin")
	if admin == nil {
		t.Fatal("missing admin")
	}

	dueSoon := time.Now().UTC().AddDate(0, 0, 5).Format("2006-01-02")
	_ = srv.Store.CreateSubscription(ctx, &db.Subscription{
		UserID:          admin.ID,
		Name:            "Admin Secret VPS",
		Vendor:          "Hetzner",
		Category:        "vps",
		Currency:        "EUR",
		Amount:          5,
		BillingCycle:    "monthly",
		NextRenewalDate: dueSoon,
		Status:          "active",
	})
	_ = srv.Store.UpsertDomainRecord(ctx, &db.DomainRecord{
		UserID:    admin.ID,
		Domain:    "admin-only.example",
		Registrar: "Cloudflare",
		ExpiresAt: dueSoon,
	})

	// zh starters & entities
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/llm/suggestions?lang=zh", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("suggestions zh failed: %d %s", w.Code, w.Body.String())
	}
	var zhResp struct {
		Starters []string          `json:"starters"`
		Entities []assistantEntity `json:"entities"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &zhResp); err != nil {
		t.Fatalf("decode zh suggestions: %v", err)
	}
	if len(zhResp.Starters) != 4 {
		t.Fatalf("expected 4 zh starters, got %d: %#v", len(zhResp.Starters), zhResp.Starters)
	}
	if !strings.Contains(w.Body.String(), "Admin Secret VPS") || !strings.Contains(w.Body.String(), `"name":"hetzner"`) || !strings.Contains(w.Body.String(), `"name":"cloudflare"`) || !strings.Contains(w.Body.String(), "admin-only.example") {
		t.Fatalf("expected subscription, vendor, and domain in entities, got %s", w.Body.String())
	}

	// en starters
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/llm/suggestions?lang=en", nil)
	req.AddCookie(adminCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("suggestions en failed: %d %s", w.Code, w.Body.String())
	}
	var enResp struct {
		Starters []string `json:"starters"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &enResp)
	if len(enResp.Starters) != 4 || !strings.Contains(enResp.Starters[0], "30 days") {
		t.Fatalf("expected localized upcoming-renewal starter first in en, got %#v", enResp.Starters)
	}

	// Cross-user isolation: bob must not see admin's assets
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/llm/suggestions?lang=en", nil)
	req.AddCookie(bobCookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("bob suggestions failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "Admin Secret VPS") || strings.Contains(w.Body.String(), "admin-only.example") {
		t.Fatalf("cross-user leak in suggestions endpoint: %s", w.Body.String())
	}
}

func TestMarkdownToTelegramHTML(t *testing.T) {
	md := strings.Join([]string{
		"## 未来 30 天到期",
		"",
		"| 到期日 | 项目 | 记录金额 | 自动续费 |",
		"| --- | --- | --- | --- |",
		"| 2026-12-31 | Claude Pro | 20 USD/月 | 是 |",
		"| 2027-01-02 | GreenCloud Tokyo JP | 25 USD/年 | 否 |",
		"",
		"| 指标 | 值 |",
		"| --- | --- |",
		"| node_cpu_pct | `42%` |",
		"",
		"---",
		"- **重点**: 检查 *vps_traffic_high* 与 ~~旧套餐~~",
		"1. 打开 [官方文档](https://example.com/docs)",
		"2. 忽略 [恶意](javascript:alert(1)) 与 <script>alert(1)</script>",
		"> 引用说明",
		"```go",
		"x := a < b && c > d",
		"```",
	}, "\n")

	got := markdownToTelegramHTML(md)
	for _, want := range []string{
		"<b>未来 30 天到期</b>",
		"<b>到期日 · 项目 · 记录金额 · 自动续费</b>",
		"• <b>2026-12-31</b> · Claude Pro · 20 USD/月 · 是",
		"• <b>node_cpu_pct</b>: <code>42%</code>",
		"────────",
		"• <b>重点</b>: 检查 <i>vps_traffic_high</i> 与 <s>旧套餐</s>",
		`1. 打开 <a href="https://example.com/docs">官方文档</a>`,
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		"<blockquote>引用说明</blockquote>",
		`<pre><code class="language-go">x := a &lt; b &amp;&amp; c &gt; d</code></pre>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in Telegram HTML, got:\n%s", want, got)
		}
	}
	for _, forbid := range []string{"<script>", `href="javascript:`, "<i>cpu", "<i>traffic"} {
		if strings.Contains(got, forbid) {
			t.Fatalf("unexpected unsafe/mangled token %q in Telegram HTML:\n%s", forbid, got)
		}
	}

	// Ensure formatTGFinalMessage still produces HTML even when thought is empty.
	turn := &assistantTurnResponse{
		AssistantTurnResult: &llm.AssistantTurnResult{
			Answer: "**Summary**\n\n| A | B |\n|---|---|\n| 1 | 2 |",
		},
	}
	htmlText, plainText := formatTGFinalMessage(turn, "", 0, "", false)
	if !strings.Contains(htmlText, "<b>Summary</b>") || !strings.Contains(htmlText, "• <b>1</b>: 2") {
		t.Fatalf("expected formatted HTML without thought, got html=%q plain=%q", htmlText, plainText)
	}
	if strings.Contains(htmlText, "blockquote expandable") {
		t.Fatalf("did not expect reasoning blockquote when thought is empty: %q", htmlText)
	}
}
