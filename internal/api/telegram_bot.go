package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/notify"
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

func tgAPICall(ctx context.Context, cli *http.Client, apiBase, botToken, method string, payload map[string]any) {
	if cli == nil {
		cli = &http.Client{Timeout: 10 * time.Second}
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/bot%s/%s", apiBase, botToken, method), bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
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

	// 1. Callback query (confirm / draft / cancel buttons)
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
			"text":              reply,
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

	switch strings.ToLower(text) {
	case "/start", "/help":
		help := "RedTeaBill AI Assistant\nSend natural language or receipt screenshots directly:\n- Ask spend, renewals, traffic, electricity tiers\n- Paste offers to evaluate before buying\n- Record receipts or modify subscriptions (requires confirmation)\n/reset - Start a new conversation"
		if isZh {
			help = "红茶账单 AI 助手已就绪\n直接发自然语言或账单截图即可：\n- 查账、续费、VPS 流量、电费阶梯\n- 丢商品文案/截图做买前推演\n- 记账或修改订阅（会先给出确认按钮）\n/reset - 开启新对话"
		}
		tgAPICall(ctx, cli, apiBase, botToken, "sendMessage", map[string]any{
			"chat_id": msg.Chat.ID,
			"text":    help,
		})
		return
	case "/reset":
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
	modeHint := "auto"
	llmCfg := s.GetLLMConfig(ctx, userID)
	allowedDomains := llmCfg.EffectiveOfferAllowedDomains()
	offerURLs := llm.ExtractAllowlistedURLs(text, entityURLs, allowedDomains)
	var offerPages []llm.FetchedOfferPage
	if len(offerURLs) > 0 {
		offerPages = llm.FetchOfferPages(ctx, nil, offerURLs, allowedDomains)
	}
	if ctxBlock := llm.FormatOfferPagesContext(forwardOrigin, offerPages); ctxBlock != "" {
		text = strings.TrimSpace(text + "\n\n" + ctxBlock)
		if forwardOrigin != "" || len(offerPages) > 0 {
			modeHint = "what_if"
		}
	}

	turn, err := s.runAssistantTurn(ctx, userID, sessionKey, "telegram", text, images, modeHint, lang, false)
	if err != nil {
		tgAPICall(ctx, cli, apiBase, botToken, "sendMessage", map[string]any{
			"chat_id": msg.Chat.ID,
			"text":    "Error: " + sanitizeTGError(err, botToken).Error(),
		})
		return
	}

	var sb strings.Builder
	sb.WriteString(turn.Answer)
	if turn.WhatIf != nil {
		gradeTag := ""
		if turn.WhatIf.DealGrade != "" {
			gradeTag = " · " + strings.ToUpper(turn.WhatIf.DealGrade)
		}
		sb.WriteString(fmt.Sprintf("\n\n[%s%s] %s\n", strings.ToUpper(turn.WhatIf.Verdict), gradeTag, turn.WhatIf.Headline))
		bi := turn.WhatIf.BudgetImpact
		if bi.MonthlyBudget > 0 {
			sb.WriteString(fmt.Sprintf("Budget: %.2f -> %.2f / %.2f %s (%.1f%% -> %.1f%%)",
				bi.CurrentMonthly, bi.AfterMonthly, bi.MonthlyBudget, turn.WhatIf.Currency, bi.CurrentPct, bi.AfterPct))
		}
		if turn.WhatIf.Candidate.AnnualRTB > 0 {
			sb.WriteString(fmt.Sprintf("\n≈ %.1f RTB / yr", turn.WhatIf.Candidate.AnnualRTB))
		}
		if ti := turn.WhatIf.TradeInPlan; ti != nil && (len(ti.ReplaceTargets) > 0 || ti.Summary != "") {
			sb.WriteString("\n🔄 ")
			if len(ti.ReplaceTargets) > 0 {
				sb.WriteString(strings.Join(ti.ReplaceTargets, ", ") + ": ")
			}
			sb.WriteString(ti.Summary)
		}
	}
	payload := map[string]any{
		"chat_id": msg.Chat.ID,
		"text":    sb.String(),
	}
	if turn.ActionID != "" && len(turn.ProposedActions) > 0 {
		sb.WriteString("\n\n")
		for _, act := range turn.ProposedActions {
			sb.WriteString("• ")
			if act.Summary != "" {
				sb.WriteString(act.Summary)
			} else {
				sb.WriteString(act.Type + " " + act.TargetName)
			}
			sb.WriteString("\n")
		}
		payload["text"] = sb.String()
		confirmLbl, draftLbl, cancelLbl := "✅ Confirm", "📥 Save Draft", "❌ Cancel"
		if isZh {
			confirmLbl, draftLbl, cancelLbl = "✅ 确认执行", "📥 存入草稿", "❌ 取消"
		}
		row := []map[string]string{
			{"text": confirmLbl, "callback_data": "act:confirm:" + turn.ActionID},
			{"text": draftLbl, "callback_data": "act:draft:" + turn.ActionID},
			{"text": cancelLbl, "callback_data": "act:cancel:" + turn.ActionID},
		}
		payload["reply_markup"] = map[string]any{"inline_keyboard": [][]map[string]string{row}}
	}
	tgAPICall(ctx, cli, apiBase, botToken, "sendMessage", payload)
}
