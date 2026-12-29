package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

var (
	tgStreamEditInterval = 900 * time.Millisecond
	tgTypingInterval     = 4500 * time.Millisecond
)

type tgBotRunner struct {
	fingerprint string
	cancel      context.CancelFunc
}

type tgUpdate struct {
	UpdateID      int64            `json:"update_id"`
	Message       *tgMessage       `json:"message,omitempty"`
	CallbackQuery *tgCallbackQuery `json:"callback_query,omitempty"`
}

type tgMessage struct {
	MessageID       int64             `json:"message_id"`
	Chat            tgChat            `json:"chat"`
	Text            string            `json:"text"`
	Caption         string            `json:"caption"`
	Photo           []tgPhotoSz       `json:"photo,omitempty"`
	Entities        []tgMessageEntity `json:"entities,omitempty"`
	CaptionEntities []tgMessageEntity `json:"caption_entities,omitempty"`
	ForwardOrigin   *tgForwardOrigin  `json:"forward_origin,omitempty"`
	ForwardFromChat *tgChatInfo       `json:"forward_from_chat,omitempty"`
}

type tgMessageEntity struct {
	Type   string `json:"type"`
	URL    string `json:"url,omitempty"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
}

type tgChatInfo struct {
	Title    string `json:"title,omitempty"`
	Username string `json:"username,omitempty"`
}

type tgForwardOrigin struct {
	Type           string      `json:"type"`
	SenderUserName string      `json:"sender_user_name,omitempty"`
	Chat           *tgChatInfo `json:"chat,omitempty"`
}

type tgChat struct {
	ID int64 `json:"id"`
}

type tgPhotoSz struct {
	FileID   string `json:"file_id"`
	FileSize int64  `json:"file_size"`
}

type tgCallbackQuery struct {
	ID      string     `json:"id"`
	Data    string     `json:"data"`
	Message *tgMessage `json:"message,omitempty"`
}

func parseAllowedTGChats(overrideList string, cfg map[string]any) map[string]bool {
	out := map[string]bool{}
	rawList := strings.TrimSpace(overrideList)
	if rawList != "" {
		for _, part := range strings.Split(rawList, ",") {
			id := strings.TrimSpace(part)
			if id != "" {
				out[id] = true
			}
		}
	}
	if len(out) == 0 {
		if v, ok := cfg["chat_id"]; ok && v != nil {
			if id := strings.TrimSpace(fmt.Sprint(v)); id != "" {
				out[id] = true
			}
		}
	}
	return out
}

func selectTelegramChannelForBot(chs []db.NotificationChannel, preferredID string) *db.NotificationChannel {
	preferredID = strings.TrimSpace(preferredID)
	if preferredID != "" {
		for i := range chs {
			if chs[i].ID == preferredID && strings.EqualFold(chs[i].Type, "telegram") {
				return &chs[i]
			}
		}
		return nil
	}
	var fallback *db.NotificationChannel
	for i := range chs {
		if !strings.EqualFold(chs[i].Type, "telegram") {
			continue
		}
		if chs[i].Enabled {
			return &chs[i]
		}
		if fallback == nil {
			fallback = &chs[i]
		}
	}
	return fallback
}

func (s *Server) stopAllTelegramBots() {
	s.tgBotMu.Lock()
	defer s.tgBotMu.Unlock()
	for id, r := range s.tgBots {
		r.cancel()
		delete(s.tgBots, id)
	}
}

func (s *Server) reconcileTelegramBots(ctx context.Context) {
	if s.DemoMode {
		return
	}
	users, err := s.Store.ListEnabledUsers(ctx)
	if err != nil {
		return
	}
	desired := map[string]struct {
		userID      string
		apiBase     string
		botToken    string
		allowed     map[string]bool
		fingerprint string
		lang        string
	}{}
	for _, u := range users {
		llmCfg := s.GetLLMConfig(ctx, u.ID)
		if !llmCfg.IsReady() || !llmCfg.TelegramBotEnabled {
			continue
		}
		chs, err := s.Store.ListNotificationChannels(ctx, u.ID)
		if err != nil {
			continue
		}
		ch := selectTelegramChannelForBot(chs, llmCfg.TelegramChannelID)
		if ch == nil {
			continue
		}
		var cfg map[string]any
		if strings.TrimSpace(ch.ConfigJSON) != "" {
			_ = json.Unmarshal([]byte(ch.ConfigJSON), &cfg)
		}
		allowed := parseAllowedTGChats(llmCfg.TelegramAllowedChatIDs, cfg)
		if len(allowed) == 0 {
			continue
		}
		secrets, err := s.Cipher.DecryptMap(ch.SecretsEnc)
		if err != nil {
			continue
		}
		token := strings.TrimSpace(secrets["bot_token"])
		if token == "" || strings.ContainsAny(token, "/?#\\\r\n") {
			continue
		}
		apiBase := "https://api.telegram.org"
		if v, ok := cfg["api_base"].(string); ok && strings.TrimSpace(v) != "" {
			apiBase = strings.TrimRight(strings.TrimSpace(v), "/")
			if notify.ValidateHTTPURL(apiBase) != nil {
				continue
			}
		}
		lang := llmCfg.InsightsLang
		if lang != "en" {
			lang = "zh"
		}
		fp := fmt.Sprintf("%s|%s|%v|%s", apiBase, token, allowed, lang)
		desired[ch.ID] = struct {
			userID      string
			apiBase     string
			botToken    string
			allowed     map[string]bool
			fingerprint string
			lang        string
		}{
			userID:      u.ID,
			apiBase:     apiBase,
			botToken:    token,
			allowed:     allowed,
			fingerprint: fp,
			lang:        lang,
		}
	}

	s.tgBotMu.Lock()
	defer s.tgBotMu.Unlock()
	if s.tgBots == nil {
		s.tgBots = map[string]*tgBotRunner{}
	}
	for id, runner := range s.tgBots {
		want, ok := desired[id]
		if !ok || want.fingerprint != runner.fingerprint {
			runner.cancel()
			delete(s.tgBots, id)
		}
	}
	for id, want := range desired {
		if _, exists := s.tgBots[id]; exists {
			continue
		}
		botCtx, cancel := context.WithCancel(ctx)
		s.tgBots[id] = &tgBotRunner{fingerprint: want.fingerprint, cancel: cancel}
		go s.runTelegramPoller(botCtx, want.userID, want.apiBase, want.botToken, want.allowed, want.lang)
	}
}

func (s *Server) runTelegramPoller(ctx context.Context, userID, apiBase, botToken string, allowed map[string]bool, lang string) {
	cli := &http.Client{Timeout: 40 * time.Second}
	go func() {
		cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		registerTelegramCommands(cmdCtx, cli, apiBase, botToken, lang)
	}()
	var offset int64
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		urlStr := fmt.Sprintf(`%s/bot%s/getUpdates?offset=%d&timeout=25&allowed_updates=%%5B%%22message%%22,%%22callback_query%%22%%5D`, apiBase, botToken, offset)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		resp, err := cli.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("telegram getUpdates failed", "user_id", userID, "err", strings.ReplaceAll(err.Error(), botToken, "***"))
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		var out struct {
			OK     bool       `json:"ok"`
			Result []tgUpdate `json:"result"`
		}
		if json.Unmarshal(raw, &out) != nil || !out.OK {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		for _, upd := range out.Result {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			s.handleTelegramUpdate(ctx, userID, cli, apiBase, botToken, allowed, upd, lang)
		}
	}
}

func tgAPICallResp(ctx context.Context, cli *http.Client, apiBase, botToken, method string, payload map[string]any) (bool, json.RawMessage, int) {
	if cli == nil {
		cli = &http.Client{Timeout: 10 * time.Second}
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/bot%s/%s", apiBase, botToken, method), bytes.NewReader(b))
	if err != nil {
		return false, nil, 0
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.Do(req)
	if err != nil {
		return false, nil, 0
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	var parsed struct {
		OK         bool            `json:"ok"`
		Result     json.RawMessage `json:"result"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return false, nil, 0
	}
	return parsed.OK, parsed.Result, parsed.Parameters.RetryAfter
}

func tgAPICall(ctx context.Context, cli *http.Client, apiBase, botToken, method string, payload map[string]any) {
	_, _, _ = tgAPICallResp(ctx, cli, apiBase, botToken, method, payload)
}

func tgSendMessage(ctx context.Context, cli *http.Client, apiBase, botToken string, payload map[string]any) (int64, bool) {
	ok, result, _ := tgAPICallResp(ctx, cli, apiBase, botToken, "sendMessage", payload)
	if !ok {
		return 0, false
	}
	var msg struct {
		MessageID int64 `json:"message_id"`
	}
	if json.Unmarshal(result, &msg) == nil && msg.MessageID > 0 {
		return msg.MessageID, true
	}
	return 0, true
}

func registerTelegramCommands(ctx context.Context, cli *http.Client, apiBase, botToken, lang string) {
	isZh := !strings.HasPrefix(strings.ToLower(lang), "en")
	cmds := []map[string]string{
		{"command": "summary", "description": "Monthly spend & budget summary"},
		{"command": "due", "description": "Upcoming renewals in 30 days"},
		{"command": "idle", "description": "Idle VPS & cost optimization"},
		{"command": "reset", "description": "Start a new conversation"},
		{"command": "help", "description": "Show usage guide"},
	}
	if isZh {
		cmds = []map[string]string{
			{"command": "summary", "description": "本月支出与预算概览"},
			{"command": "due", "description": "未来 30 天续费优先级"},
			{"command": "idle", "description": "排查低利用率 VPS"},
			{"command": "reset", "description": "开启新对话"},
			{"command": "help", "description": "使用说明"},
		}
	}
	tgAPICall(ctx, cli, apiBase, botToken, "setMyCommands", map[string]any{"commands": cmds})
}

func tgClampRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

func tgUTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func tgClampUTF16(s string, maxUTF16 int) string {
	if maxUTF16 <= 0 {
		return ""
	}
	used := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if used+w > maxUTF16 {
			return s[:i]
		}
		used += w
	}
	return s
}

func tgTailRunes(s string, max int) (string, bool) {
	if max <= 0 {
		return "", len(s) > 0
	}
	r := []rune(s)
	if len(r) > max {
		return string(r[len(r)-max:]), true
	}
	return s, false
}

const tgMaxThoughtBytes = 8192

type tgStreamSink struct {
	mu              sync.Mutex
	ctx             context.Context
	flushCancel     context.CancelFunc
	cli             *http.Client
	apiBase         string
	botToken        string
	chatID          int64
	msgID           int64
	isZh            bool
	echoPrompt      string
	startedAt       time.Time
	stage           string
	thought         strings.Builder
	thoughtEndedAt  time.Time
	answer          strings.Builder
	totalChars      int
	lastRendered    string
	nextEditAllowed time.Time
	dirty           bool
	stopCh          chan struct{}
	doneCh          chan struct{}
	stopped         bool
	fieldStreamer   *jsonStringFieldStreamer
}

func newTGStreamSink(ctx context.Context, cli *http.Client, apiBase, botToken string, chatID int64, echoPrompt, initialStage, lang string) *tgStreamSink {
	isZh := !strings.HasPrefix(strings.ToLower(lang), "en")
	if initialStage == "" {
		initialStage = "collecting"
	}
	flushCtx, flushCancel := context.WithCancel(ctx)
	s := &tgStreamSink{
		ctx:         flushCtx,
		flushCancel: flushCancel,
		cli:         cli,
		apiBase:     apiBase,
		botToken:    botToken,
		chatID:      chatID,
		isZh:        isZh,
		echoPrompt:  tgClampRunes(strings.TrimSpace(echoPrompt), 100),
		startedAt:   time.Now(),
		stage:       initialStage,
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
	s.fieldStreamer = newJSONStringFieldStreamer("answer", func(delta string) {
		s.answer.WriteString(delta)
	})

	tgAPICall(ctx, cli, apiBase, botToken, "sendChatAction", map[string]any{
		"chat_id": chatID,
		"action":  "typing",
	})
	placeholder := s.renderPreviewLocked()
	msgID, _ := tgSendMessage(ctx, cli, apiBase, botToken, map[string]any{
		"chat_id": chatID,
		"text":    placeholder,
	})
	s.msgID = msgID
	s.lastRendered = placeholder

	go s.runFlusher()
	return s
}

func (s *tgStreamSink) runFlusher() {
	defer close(s.doneCh)
	editInterval := tgStreamEditInterval
	if editInterval <= 0 {
		editInterval = 900 * time.Millisecond
	}
	typingInterval := tgTypingInterval
	if typingInterval <= 0 {
		typingInterval = 4500 * time.Millisecond
	}
	editTicker := time.NewTicker(editInterval)
	defer editTicker.Stop()
	typingTicker := time.NewTicker(typingInterval)
	defer typingTicker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-s.ctx.Done():
			return
		case <-typingTicker.C:
			tgAPICall(s.ctx, s.cli, s.apiBase, s.botToken, "sendChatAction", map[string]any{
				"chat_id": s.chatID,
				"action":  "typing",
			})
		case <-editTicker.C:
			s.flushOnce()
		}
	}
}

func (s *tgStreamSink) flushOnce() {
	s.mu.Lock()
	if s.msgID <= 0 || !s.dirty || time.Now().Before(s.nextEditAllowed) {
		s.mu.Unlock()
		return
	}
	text := s.renderPreviewLocked()
	if text == "" || text == s.lastRendered {
		s.dirty = false
		s.mu.Unlock()
		return
	}
	s.dirty = false
	msgID := s.msgID
	s.mu.Unlock()

	ok, _, retryAfter := tgAPICallResp(s.ctx, s.cli, s.apiBase, s.botToken, "editMessageText", map[string]any{
		"chat_id":    s.chatID,
		"message_id": msgID,
		"text":       text,
	})
	s.mu.Lock()
	if ok {
		s.lastRendered = text
	} else if retryAfter > 0 {
		s.nextEditAllowed = time.Now().Add(time.Duration(retryAfter) * time.Second)
		s.dirty = true
	}
	s.mu.Unlock()
}

func (s *tgStreamSink) SetStage(stage string) {
	s.mu.Lock()
	if s.stage != stage {
		s.stage = stage
		s.dirty = true
	}
	s.mu.Unlock()
}

func (s *tgStreamSink) Attach(ctx context.Context, _ string) context.Context {
	ctx = withStageReporter(ctx, func(stage, _ string) {
		s.SetStage(stage)
	})
	obs := func(ev llm.StreamEvent) {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch ev.Kind {
		case "thought":
			s.stage = "thinking"
			if s.thought.Len() < tgMaxThoughtBytes {
				remain := tgMaxThoughtBytes - s.thought.Len()
				d := ev.Delta
				if len(d) > remain {
					// Keep valid UTF-8 prefix.
					d = d[:remain]
					for len(d) > 0 && !utf8.ValidString(d) {
						d = d[:len(d)-1]
					}
				}
				s.thought.WriteString(d)
			}
			s.dirty = true
		case "text":
			if s.thought.Len() > 0 && s.thoughtEndedAt.IsZero() {
				s.thoughtEndedAt = time.Now()
			}
			s.stage = "generating"
			s.totalChars += utf8.RuneCountInString(ev.Delta)
			if s.fieldStreamer != nil {
				s.fieldStreamer.Feed(ev.Delta)
			}
			s.dirty = true
		}
	}
	return llm.WithStreamObserver(ctx, obs)
}

func (s *tgStreamSink) renderPreviewLocked() string {
	var sb strings.Builder
	if s.echoPrompt != "" {
		sb.WriteString("💬 ")
		sb.WriteString(s.echoPrompt)
		sb.WriteString("\n\n")
	}
	elapsed := time.Since(s.startedAt).Seconds()
	if elapsed < 0.1 {
		elapsed = 0.1
	}
	switch s.stage {
	case "fetching":
		if s.isZh {
			sb.WriteString("🔍 抓取优惠链接…")
		} else {
			sb.WriteString("🔍 Fetching offer links…")
		}
	case "thinking":
		if s.thought.Len() > 0 {
			if s.isZh {
				fmt.Fprintf(&sb, "💭 思考中 (%.1fs)\n", elapsed)
			} else {
				fmt.Fprintf(&sb, "💭 Thinking (%.1fs)\n", elapsed)
			}
			tail, trunc := tgTailRunes(strings.TrimSpace(s.thought.String()), 320)
			if trunc {
				sb.WriteString("…")
			}
			sb.WriteString(tail)
		} else if s.isZh {
			fmt.Fprintf(&sb, "💭 模型思考中… (%.1fs)", elapsed)
		} else {
			fmt.Fprintf(&sb, "💭 Thinking… (%.1fs)", elapsed)
		}
	case "generating":
		if s.answer.Len() > 0 {
			if s.thought.Len() > 0 {
				thSec := elapsed
				if !s.thoughtEndedAt.IsZero() {
					thSec = s.thoughtEndedAt.Sub(s.startedAt).Seconds()
				}
				if thSec < 0.1 {
					thSec = 0.1
				}
				if s.isZh {
					fmt.Fprintf(&sb, "💭 已思考 %.1fs\n\n", thSec)
				} else {
					fmt.Fprintf(&sb, "💭 Thought %.1fs\n\n", thSec)
				}
			}
			sb.WriteString(tgClampUTF16(s.answer.String(), 3400))
			sb.WriteString(" ▍")
		} else if s.isZh {
			fmt.Fprintf(&sb, "✍️ 生成结果中… (%.1fs · %d 字)", elapsed, s.totalChars)
		} else {
			fmt.Fprintf(&sb, "✍️ Generating… (%.1fs · %d chars)", elapsed, s.totalChars)
		}
	default:
		if s.isZh {
			sb.WriteString("⏳ 整理账本数据…")
		} else {
			sb.WriteString("⏳ Gathering ledger context…")
		}
	}
	return sb.String()
}

func (s *tgStreamSink) Stop() (int64, string, float64) {
	s.mu.Lock()
	already := s.stopped
	s.stopped = true
	s.mu.Unlock()
	if !already {
		if s.flushCancel != nil {
			s.flushCancel()
		}
		close(s.stopCh)
	}
	<-s.doneCh

	s.mu.Lock()
	defer s.mu.Unlock()
	th := s.thought.String()
	var sec float64
	if strings.TrimSpace(th) != "" {
		if !s.thoughtEndedAt.IsZero() {
			sec = s.thoughtEndedAt.Sub(s.startedAt).Seconds()
		} else {
			sec = time.Since(s.startedAt).Seconds()
		}
		if sec < 0.1 {
			sec = 0.1
		}
	}
	return s.msgID, th, sec
}

func formatTGFinalMessage(turn *assistantTurnResponse, thought string, thoughtSec float64, echoPrompt string, isZh bool) (string, string) {
	var extraPlain strings.Builder
	var extraHTML strings.Builder
	if turn.WhatIf != nil {
		gradeTag := ""
		if turn.WhatIf.DealGrade != "" {
			gradeTag = " · " + strings.ToUpper(turn.WhatIf.DealGrade)
		}
		headerPlain := fmt.Sprintf("[%s%s] %s", strings.ToUpper(turn.WhatIf.Verdict), gradeTag, turn.WhatIf.Headline)
		extraPlain.WriteString("\n\n" + headerPlain + "\n")
		extraHTML.WriteString("\n\n<b>" + html.EscapeString(headerPlain) + "</b>\n")
		bi := turn.WhatIf.BudgetImpact
		if bi.MonthlyBudget > 0 {
			line := fmt.Sprintf("Budget: %.2f -> %.2f / %.2f %s (%.1f%% -> %.1f%%)",
				bi.CurrentMonthly, bi.AfterMonthly, bi.MonthlyBudget, turn.WhatIf.Currency, bi.CurrentPct, bi.AfterPct)
			extraPlain.WriteString(line)
			extraHTML.WriteString(html.EscapeString(line))
		}
		if turn.WhatIf.Candidate.AnnualRTB > 0 {
			line := fmt.Sprintf("\n≈ %.1f RTB / yr", turn.WhatIf.Candidate.AnnualRTB)
			extraPlain.WriteString(line)
			extraHTML.WriteString(html.EscapeString(line))
		}
		if ti := turn.WhatIf.TradeInPlan; ti != nil && (len(ti.ReplaceTargets) > 0 || ti.Summary != "") {
			var tLine strings.Builder
			tLine.WriteString("\n🔄 ")
			if len(ti.ReplaceTargets) > 0 {
				tLine.WriteString(strings.Join(ti.ReplaceTargets, ", ") + ": ")
			}
			tLine.WriteString(ti.Summary)
			extraPlain.WriteString(tLine.String())
			extraHTML.WriteString(html.EscapeString(tLine.String()))
		}
	}
	if turn.ActionID != "" && len(turn.ProposedActions) > 0 {
		extraPlain.WriteString("\n\n")
		extraHTML.WriteString("\n\n")
		for _, act := range turn.ProposedActions {
			item := act.Summary
			if item == "" {
				item = act.Type + " " + act.TargetName
			}
			line := "• " + item + "\n"
			extraPlain.WriteString(line)
			extraHTML.WriteString(html.EscapeString(line))
		}
	}

	echoPrefix := ""
	if trimmedEcho := strings.TrimSpace(echoPrompt); trimmedEcho != "" {
		echoPrefix = "💬 " + tgClampRunes(trimmedEcho, 100) + "\n\n"
	}
	extraPlainStr := extraPlain.String()
	extraHTMLStr := extraHTML.String()

	fullPlain := tgClampUTF16(echoPrefix+turn.Answer+extraPlainStr, 3900)

	// Clamp raw Markdown answer BEFORE converting to Telegram HTML so tags are never sliced mid-tag.
	answerBudget := 3600 - tgUTF16Len(echoPrefix) - tgUTF16Len(extraPlainStr)
	if answerBudget < 200 {
		answerBudget = 200
	}
	rawAnswer := turn.Answer
	if tgUTF16Len(rawAnswer) > answerBudget {
		rawAnswer = tgClampUTF16(rawAnswer, answerBudget) + "…"
	}
	answerHTML := markdownToTelegramHTML(rawAnswer)

	var hb strings.Builder
	if echoPrefix != "" {
		hb.WriteString(html.EscapeString(echoPrefix))
	}
	if trimmedThought := strings.TrimSpace(thought); trimmedThought != "" {
		thBudget := 3950 - tgUTF16Len(fullPlain) - 30
		if thBudget > 900 {
			thBudget = 900
		}
		if thBudget >= 80 {
			thSnippet := trimmedThought
			if tgUTF16Len(thSnippet) > thBudget {
				thSnippet = tgClampUTF16(thSnippet, thBudget) + "…"
			}
			header := fmt.Sprintf("💭 Reasoning (%.1fs)", thoughtSec)
			if isZh {
				header = fmt.Sprintf("💭 思考过程 (%.1fs)", thoughtSec)
			}
			hb.WriteString("<blockquote expandable>")
			hb.WriteString(html.EscapeString(header))
			hb.WriteByte('\n')
			hb.WriteString(html.EscapeString(thSnippet))
			hb.WriteString("</blockquote>\n\n")
		}
	}
	hb.WriteString(answerHTML)
	hb.WriteString(extraHTMLStr)
	return hb.String(), fullPlain
}

func finalizeTGMessage(ctx context.Context, cli *http.Client, apiBase, botToken string, chatID, msgID int64, htmlText, plainText string, replyMarkup map[string]any) {
	tryCall := func(method string, text string, useHTML bool) bool {
		payload := map[string]any{
			"chat_id": chatID,
			"text":    text,
		}
		if method == "editMessageText" {
			payload["message_id"] = msgID
		}
		if useHTML {
			payload["parse_mode"] = "HTML"
		}
		if replyMarkup != nil {
			payload["reply_markup"] = replyMarkup
		}
		ok, _, _ := tgAPICallResp(ctx, cli, apiBase, botToken, method, payload)
		return ok
	}

	if msgID > 0 {
		if htmlText != "" && tryCall("editMessageText", htmlText, true) {
			return
		}
		if tryCall("editMessageText", plainText, false) {
			return
		}
	}
	if htmlText != "" && tryCall("sendMessage", htmlText, true) {
		return
	}
	_ = tryCall("sendMessage", plainText, false)
}

func (s *Server) executeTelegramTurn(
	ctx context.Context,
	userID string,
	cli *http.Client,
	apiBase, botToken string,
	chatIDInt int64,
	sessionKey, text string,
	images []llm.ImageInput,
	modeHint, lang, forwardOrigin string,
	offerURLs []string,
	allowedDomains []string,
	echoPrompt string,
) {
	isZh := !strings.HasPrefix(strings.ToLower(lang), "en")
	turnCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()

	initialStage := "collecting"
	if len(offerURLs) > 0 {
		initialStage = "fetching"
	}
	stream := newTGStreamSink(turnCtx, cli, apiBase, botToken, chatIDInt, echoPrompt, initialStage, lang)

	var offerPages []llm.FetchedOfferPage
	if len(offerURLs) > 0 {
		stream.SetStage("fetching")
		offerPages = llm.FetchOfferPages(turnCtx, nil, offerURLs, allowedDomains)
	}
	if ctxBlock := llm.FormatOfferPagesContext(forwardOrigin, offerPages); ctxBlock != "" {
		text = strings.TrimSpace(text + "\n\n" + ctxBlock)
		if forwardOrigin != "" || len(offerPages) > 0 {
			modeHint = "what_if"
		}
	}

	turn, err := s.runAssistantTurn(stream.Attach(turnCtx, lang), userID, sessionKey, "telegram", text, images, modeHint, lang, false)
	msgID, thought, thoughtSec := stream.Stop()
	if err != nil {
		errText := "Error: " + sanitizeTGError(err, botToken).Error()
		if strings.TrimSpace(echoPrompt) != "" {
			errText = "💬 " + tgClampRunes(strings.TrimSpace(echoPrompt), 100) + "\n\n" + errText
		}
		finalizeTGMessage(turnCtx, cli, apiBase, botToken, chatIDInt, msgID, "", errText, nil)
		return
	}

	htmlText, plainText := formatTGFinalMessage(turn, thought, thoughtSec, echoPrompt, isZh)
	var replyMarkup map[string]any
	if turn.ActionID != "" && len(turn.ProposedActions) > 0 {
		confirmLbl, draftLbl, cancelLbl := "✅ Confirm", "📥 Save Draft", "❌ Cancel"
		if isZh {
			confirmLbl, draftLbl, cancelLbl = "✅ 确认执行", "📥 存入草稿", "❌ 取消"
		}
		row := []map[string]string{
			{"text": confirmLbl, "callback_data": "act:confirm:" + turn.ActionID},
			{"text": draftLbl, "callback_data": "act:draft:" + turn.ActionID},
			{"text": cancelLbl, "callback_data": "act:cancel:" + turn.ActionID},
		}
		replyMarkup = map[string]any{"inline_keyboard": [][]map[string]string{row}}
	} else if len(turn.Suggestions) > 0 {
		stored := s.storeTGSuggestions(userID, fmt.Sprintf("%d", chatIDInt), turn.Suggestions)
		if len(stored) > 0 {
			rows := make([][]map[string]string, 0, len(stored))
			for _, item := range stored {
				rows = append(rows, []map[string]string{
					{"text": "💡 " + tgClampRunes(item.Prompt, 32), "callback_data": "sug:" + item.ID},
				})
			}
			replyMarkup = map[string]any{"inline_keyboard": rows}
		}
	}
	finalizeTGMessage(turnCtx, cli, apiBase, botToken, chatIDInt, msgID, htmlText, plainText, replyMarkup)
}

func sanitizeTGError(err error, botToken string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if botToken != "" {
		msg = strings.ReplaceAll(msg, botToken, "***")
	}
	return fmt.Errorf("%s", msg)
}

func isSafeTGFilePath(fp string) bool {
	if fp == "" || strings.HasPrefix(fp, "/") || strings.Contains(fp, "..") || strings.ContainsAny(fp, "\\?#\r\n") {
		return false
	}
	for i := 0; i < len(fp); i++ {
		if fp[i] < 0x20 || fp[i] == 0x7f {
			return false
		}
	}
	return true
}

func downloadTGPhoto(ctx context.Context, cli *http.Client, apiBase, botToken, fileID string) (*llm.ImageInput, error) {
	if cli == nil {
		cli = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/bot%s/getFile?file_id=%s", apiBase, botToken, url.QueryEscape(fileID)), nil)
	if err != nil {
		return nil, sanitizeTGError(err, botToken)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, sanitizeTGError(err, botToken)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("telegram getFile HTTP %d", resp.StatusCode)
	}
	var meta struct {
		OK     bool `json:"ok"`
		Result struct {
			FilePath string `json:"file_path"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil || !meta.OK {
		return nil, fmt.Errorf("telegram getFile failed")
	}
	fp := strings.TrimSpace(meta.Result.FilePath)
	if !isSafeTGFilePath(fp) {
		return nil, fmt.Errorf("telegram getFile returned invalid file path")
	}
	fReq, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/file/bot%s/%s", apiBase, botToken, fp), nil)
	if err != nil {
		return nil, sanitizeTGError(err, botToken)
	}
	fResp, err := cli.Do(fReq)
	if err != nil {
		return nil, sanitizeTGError(err, botToken)
	}
	defer func() { _ = fResp.Body.Close() }()
	if fResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("telegram photo HTTP %d", fResp.StatusCode)
	}
	const maxPhotoBytes = 5 << 20
	imgBytes, err := io.ReadAll(io.LimitReader(fResp.Body, maxPhotoBytes+1))
	if err != nil || len(imgBytes) == 0 {
		return nil, fmt.Errorf("telegram photo download failed")
	}
	if len(imgBytes) > maxPhotoBytes {
		return nil, fmt.Errorf("telegram photo exceeds 5 MiB limit")
	}
	mime := http.DetectContentType(imgBytes)
	if semi := strings.IndexByte(mime, ';'); semi >= 0 {
		mime = strings.TrimSpace(mime[:semi])
	}
	if mime != "image/jpeg" && mime != "image/png" && mime != "image/webp" && mime != "image/gif" {
		return nil, fmt.Errorf("unsupported telegram photo type: %s", mime)
	}
	return &llm.ImageInput{
		MIMEType: mime,
		Data:     base64.StdEncoding.EncodeToString(imgBytes),
	}, nil
}

func (s *Server) handleTelegramUpdate(ctx context.Context, userID string, cli *http.Client, apiBase, botToken string, allowed map[string]bool, upd tgUpdate, lang string) {
	isZh := !strings.HasPrefix(strings.ToLower(lang), "en")

	// 1. Callback query (follow-up suggestion buttons & confirm / draft / cancel buttons)
	if cq := upd.CallbackQuery; cq != nil {
		chatID := ""
		var msgID int64
		if cq.Message != nil {
			chatID = fmt.Sprintf("%d", cq.Message.Chat.ID)
			msgID = cq.Message.MessageID
		}
		if !allowed[chatID] {
			return
		}
		if strings.HasPrefix(cq.Data, "sug:") {
			sugID := strings.TrimPrefix(cq.Data, "sug:")
			prompt, ok := s.popTGSuggestion(userID, chatID, sugID)
			if !ok {
				expired := "Suggestion expired, send a message directly"
				if isZh {
					expired = "建议已过期，请直接发消息"
				}
				tgAPICall(ctx, cli, apiBase, botToken, "answerCallbackQuery", map[string]any{
					"callback_query_id": cq.ID,
					"text":              expired,
				})
				return
			}
			tgAPICall(ctx, cli, apiBase, botToken, "answerCallbackQuery", map[string]any{
				"callback_query_id": cq.ID,
				"text":              tgClampRunes(prompt, 60),
			})
			if msgID > 0 {
				tgAPICall(ctx, cli, apiBase, botToken, "editMessageReplyMarkup", map[string]any{
					"chat_id":      cq.Message.Chat.ID,
					"message_id":   msgID,
					"reply_markup": map[string]any{"inline_keyboard": []any{}},
				})
			}
			s.executeTelegramTurn(ctx, userID, cli, apiBase, botToken, cq.Message.Chat.ID, "tg:"+chatID, prompt, nil, "auto", lang, "", nil, nil, prompt)
			return
		}
		parts := strings.SplitN(cq.Data, ":", 3)
		if len(parts) != 3 || parts[0] != "act" {
			return
		}
		op, actID := parts[1], parts[2]
		var reply string
		switch op {
		case "confirm":
			res, err := s.confirmPendingActionBatch(ctx, userID, actID, nil)
			if err != nil {
				if isZh {
					reply = "操作已过期或不存在"
				} else {
					reply = "Action expired or not found"
				}
			} else if isZh {
				reply = fmt.Sprintf("✅ 已执行 %v 项操作", res["executed"])
			} else {
				reply = fmt.Sprintf("✅ Executed %v action(s)", res["executed"])
			}
		case "draft":
			drafts, err := s.savePendingActionBatchToDrafts(ctx, userID, actID)
			if err != nil {
				if isZh {
					reply = "无法存入草稿：" + err.Error()
				} else {
					reply = "Could not save draft: " + err.Error()
				}
			} else if isZh {
				reply = fmt.Sprintf("📥 已存入 %d 条草稿，可在网页端「订阅 → 草稿箱」审核入账", len(drafts))
			} else {
				reply = fmt.Sprintf("📥 Saved %d draft(s) to Subscriptions → Drafts", len(drafts))
			}
		case "cancel":
			if s.cancelPendingActionBatch(userID, actID) {
				if isZh {
					reply = "❌ 已取消该操作"
				} else {
					reply = "❌ Action canceled"
				}
			} else {
				if isZh {
					reply = "操作已过期"
				} else {
					reply = "Action expired"
				}
			}
		default:
			return
		}
		tgAPICall(ctx, cli, apiBase, botToken, "answerCallbackQuery", map[string]any{
			"callback_query_id": cq.ID,
			"text":              tgClampRunes(reply, 190),
		})
		if msgID > 0 {
			tgAPICall(ctx, cli, apiBase, botToken, "editMessageText", map[string]any{
				"chat_id":    cq.Message.Chat.ID,
				"message_id": msgID,
				"text":       reply,
			})
		}
		return
	}

	// 2. Incoming text/photo message
	msg := upd.Message
	if msg == nil {
		return
	}
	chatID := fmt.Sprintf("%d", msg.Chat.ID)
	if !allowed[chatID] {
		return
	}
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		text = strings.TrimSpace(msg.Caption)
	}
	sessionKey := "tg:" + chatID

	// Parse slash command (stripping optional @botusername suffix).
	cmd := ""
	if strings.HasPrefix(text, "/") {
		fields := strings.Fields(text)
		if len(fields) > 0 {
			cmd = strings.ToLower(fields[0])
			if at := strings.IndexByte(cmd, '@'); at > 0 {
				cmd = cmd[:at]
			}
		}
	}

	switch cmd {
	case "/start", "/help":
		help := "RedTeaBill AI Assistant\nSend natural language or receipt screenshots directly:\n- Ask spend, renewals, traffic, electricity tiers\n- Paste offers to evaluate before buying\n- Record receipts or modify subscriptions (requires confirmation)\n/summary - Monthly spend & budget summary\n/due - Upcoming renewals in 30 days\n/idle - Idle VPS & cost optimization\n/reset - Start a new conversation"
		if isZh {
			help = "红茶账单 AI 助手已就绪\n直接发自然语言或账单截图即可：\n- 查账、续费、VPS 流量、电费阶梯\n- 丢商品文案/截图做买前推演\n- 记账或修改订阅（会先给出确认按钮）\n/summary - 本月支出与预算概览\n/due - 未来 30 天续费优先级\n/idle - 排查低利用率 VPS\n/reset - 开启新对话"
		}
		tgAPICall(ctx, cli, apiBase, botToken, "sendMessage", map[string]any{
			"chat_id": msg.Chat.ID,
			"text":    help,
		})
		return
	case "/reset", "/new":
		s.clearAssistantHistory(userID, sessionKey)
		done := "Conversation reset."
		if isZh {
			done = "已重置对话上下文。"
		}
		tgAPICall(ctx, cli, apiBase, botToken, "sendMessage", map[string]any{
			"chat_id": msg.Chat.ID,
			"text":    done,
		})
		return
	case "/summary":
		prompt := "Summarize my spend and budget status this month."
		if isZh {
			prompt = "帮我汇总本月支出和预算水位"
		}
		s.executeTelegramTurn(ctx, userID, cli, apiBase, botToken, msg.Chat.ID, sessionKey, prompt, nil, "qa", lang, "", nil, nil, "")
		return
	case "/due":
		prompt := "What renews in the next 30 days? Prioritize them for me."
		if isZh {
			prompt = "未来 30 天有哪些即将到期或续费？帮我排一下优先级"
		}
		s.executeTelegramTurn(ctx, userID, cli, apiBase, botToken, msg.Chat.ID, sessionKey, prompt, nil, "qa", lang, "", nil, nil, "")
		return
	case "/idle":
		prompt := "Which VPS nodes have low utilization and might be worth retiring or consolidating?"
		if isZh {
			prompt = "有没有买了就在吃灰的低利用率 VPS？"
		}
		s.executeTelegramTurn(ctx, userID, cli, apiBase, botToken, msg.Chat.ID, sessionKey, prompt, nil, "qa", lang, "", nil, nil, "")
		return
	}

	var images []llm.ImageInput
	if len(msg.Photo) > 0 {
		largest := msg.Photo[len(msg.Photo)-1]
		if largest.FileSize <= 5<<20 {
			if img, err := downloadTGPhoto(ctx, cli, apiBase, botToken, largest.FileID); err == nil {
				images = append(images, *img)
			} else {
				slog.Warn("telegram photo download skipped", "user_id", userID, "err", sanitizeTGError(err, botToken).Error())
			}
		}
	}
	if text == "" && len(images) == 0 {
		return
	}

	// Extract forwarded origin and safely fetch allowlisted offer URLs (e.g. LowEndTalk / NodeSeek)
	var forwardOrigin string
	if msg.ForwardOrigin != nil {
		if msg.ForwardOrigin.Chat != nil && strings.TrimSpace(msg.ForwardOrigin.Chat.Title) != "" {
			forwardOrigin = msg.ForwardOrigin.Chat.Title
		} else if strings.TrimSpace(msg.ForwardOrigin.SenderUserName) != "" {
			forwardOrigin = msg.ForwardOrigin.SenderUserName
		}
	} else if msg.ForwardFromChat != nil && strings.TrimSpace(msg.ForwardFromChat.Title) != "" {
		forwardOrigin = msg.ForwardFromChat.Title
	}
	var entityURLs []string
	for _, ent := range msg.Entities {
		if ent.Type == "text_link" && strings.TrimSpace(ent.URL) != "" {
			entityURLs = append(entityURLs, ent.URL)
		}
	}
	for _, ent := range msg.CaptionEntities {
		if ent.Type == "text_link" && strings.TrimSpace(ent.URL) != "" {
			entityURLs = append(entityURLs, ent.URL)
		}
	}
	llmCfg := s.GetLLMConfig(ctx, userID)
	allowedDomains := llmCfg.EffectiveOfferAllowedDomains()
	offerURLs := llm.ExtractAllowlistedURLs(text, entityURLs, allowedDomains)

	s.executeTelegramTurn(ctx, userID, cli, apiBase, botToken, msg.Chat.ID, sessionKey, text, images, "auto", lang, forwardOrigin, offerURLs, allowedDomains, "")
}
