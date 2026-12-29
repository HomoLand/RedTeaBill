package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

const (
	maxStreamScanBytes = 2 << 20 // 2 MiB per SSE line
	maxStreamOutBytes  = 4 << 20 // 4 MiB total accumulated output
)

// StreamEvent represents an incremental model reasoning or content token emitted during streaming.
type StreamEvent struct {
	Kind  string // "thought" | "text"
	Delta string
}

// StreamObserver receives live streaming events from upstream LLM calls.
type StreamObserver func(ev StreamEvent)

type streamObserverCtxKey struct{}

// WithStreamObserver attaches a StreamObserver to ctx so completeText streams from the upstream LLM.
func WithStreamObserver(ctx context.Context, obs StreamObserver) context.Context {
	if obs == nil {
		return ctx
	}
	return context.WithValue(ctx, streamObserverCtxKey{}, obs)
}

// StreamObserverFromContext returns the StreamObserver attached to ctx, if any.
func StreamObserverFromContext(ctx context.Context) StreamObserver {
	if ctx == nil {
		return nil
	}
	obs, _ := ctx.Value(streamObserverCtxKey{}).(StreamObserver)
	return obs
}

// thinkTagSplitter separates inline <think>...</think> reasoning blocks from regular output text
// across arbitrarily chunked streaming deltas.
type thinkTagSplitter struct {
	inThink bool
	pending strings.Builder
	output  strings.Builder
	obs     StreamObserver
}

func newThinkTagSplitter(obs StreamObserver) *thinkTagSplitter {
	return &thinkTagSplitter{obs: obs}
}

func (s *thinkTagSplitter) emit(kind, delta string) {
	if delta == "" {
		return
	}
	if kind == "text" && s.output.Len() < maxStreamOutBytes {
		rem := maxStreamOutBytes - s.output.Len()
		if len(delta) > rem {
			for rem > 0 && !utf8.ValidString(delta[:rem]) {
				rem--
			}
			s.output.WriteString(delta[:rem])
		} else {
			s.output.WriteString(delta)
		}
	}
	if s.obs != nil {
		s.obs(StreamEvent{Kind: kind, Delta: delta})
	}
}

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// indexASCIICaseInsensitive finds the byte offset of an ASCII lowercase tag in data
// without changing byte lengths (unlike strings.ToLower on Unicode runes such as U+0130).
func indexASCIICaseInsensitive(data, tag string) int {
	n := len(tag)
	if n == 0 || len(data) < n {
		return -1
	}
	limit := len(data) - n
	for i := 0; i <= limit; i++ {
		if toLowerASCII(data[i]) != tag[0] {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			if toLowerASCII(data[i+j]) != tag[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func partialTagSuffixLen(data, tag string) int {
	maxCheck := len(tag) - 1
	if maxCheck > len(data) {
		maxCheck = len(data)
	}
	for k := maxCheck; k >= 1; k-- {
		start := len(data) - k
		match := true
		for j := 0; j < k; j++ {
			if toLowerASCII(data[start+j]) != tag[j] {
				match = false
				break
			}
		}
		if match {
			return k
		}
	}
	return 0
}

func (s *thinkTagSplitter) Feed(chunk string) {
	if chunk == "" {
		return
	}
	s.pending.WriteString(chunk)
	data := s.pending.String()
	s.pending.Reset()

	const openTag = "<think>"
	const closeTag = "</think>"

	for len(data) > 0 {
		if !s.inThink {
			if idx := indexASCIICaseInsensitive(data, openTag); idx >= 0 {
				if idx > 0 {
					s.emit("text", data[:idx])
				}
				data = data[idx+len(openTag):]
				s.inThink = true
				continue
			}
			if keep := partialTagSuffixLen(data, openTag); keep > 0 {
				if len(data) > keep {
					s.emit("text", data[:len(data)-keep])
				}
				s.pending.WriteString(data[len(data)-keep:])
				return
			}
			s.emit("text", data)
			return
		}
		// Currently inside <think>...</think>
		if idx := indexASCIICaseInsensitive(data, closeTag); idx >= 0 {
			if idx > 0 {
				s.emit("thought", data[:idx])
			}
			data = data[idx+len(closeTag):]
			s.inThink = false
			continue
		}
		if keep := partialTagSuffixLen(data, closeTag); keep > 0 {
			if len(data) > keep {
				s.emit("thought", data[:len(data)-keep])
			}
			s.pending.WriteString(data[len(data)-keep:])
			return
		}
		s.emit("thought", data)
		return
	}
}

func (s *thinkTagSplitter) Flush() {
	rem := s.pending.String()
	s.pending.Reset()
	if rem == "" {
		return
	}
	if s.inThink {
		s.emit("thought", rem)
	} else {
		s.emit("text", rem)
	}
}

func (s *thinkTagSplitter) Output() string {
	return s.output.String()
}

func isSSEContentType(resp *http.Response) bool {
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	return strings.Contains(ct, "text/event-stream")
}

func newSSEScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxStreamScanBytes)
	return sc
}

func shouldFallbackFromStream(statusCode int, errBody []byte, isGemini bool) bool {
	switch statusCode {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusNotImplemented:
	default:
		return false
	}
	if isGemini && (statusCode == http.StatusNotFound || statusCode == http.StatusNotImplemented) {
		return true
	}
	lower := strings.ToLower(string(errBody))
	if !strings.Contains(lower, "stream") {
		return false
	}
	for _, tok := range []string{
		"unsupported",
		"not support",
		"does not support",
		"not allowed",
		"must be false",
		"must be verified",
		"cannot be true",
		"invalid",
		"disabled",
	} {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

func callOpenAIStream(ctx context.Context, client *http.Client, cfg Config, sysPrompt, rawText string, images []ImageInput, obs StreamObserver) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	if err := validateHTTPURL(base); err != nil {
		return "", fmt.Errorf("invalid openai base_url: %w", err)
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "gpt-4o-mini"
	}
	if strings.HasSuffix(base, "/responses") {
		return callOpenAIResponsesStream(ctx, client, base, cfg.APIKey, model, sysPrompt, rawText, images, obs)
	}
	endpoint := base + "/chat/completions"
	if strings.HasSuffix(base, "/chat/completions") {
		endpoint = base
	}
	var userContent any = rawText
	if len(images) > 0 {
		userPrompt := strings.TrimSpace(rawText)
		if userPrompt == "" {
			userPrompt = "Extract billing or subscription details from the attached screenshot(s)."
		}
		parts := make([]map[string]any, 0, len(images)+1)
		parts = append(parts, map[string]any{"type": "text", "text": userPrompt})
		for _, img := range images {
			parts = append(parts, map[string]any{
				"type": "image_url",
				"image_url": map[string]any{
					"url":    "data:" + img.MIMEType + ";base64," + img.Data,
					"detail": "high",
				},
			})
		}
		userContent = parts
	}
	body, _ := json.Marshal(map[string]any{
		"model":  model,
		"stream": true,
		"messages": []map[string]any{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": userContent},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound) && shouldFallbackToResponsesAPI(raw) {
			respEndpoint := strings.TrimSuffix(endpoint, "/chat/completions") + "/responses"
			return callOpenAIResponsesStream(ctx, client, respEndpoint, cfg.APIKey, model, sysPrompt, rawText, images, obs)
		}
		if shouldFallbackFromStream(resp.StatusCode, raw, false) {
			return callOpenAIRaw(ctx, client, cfg, sysPrompt, rawText, images)
		}
		return "", fmt.Errorf("openai API HTTP %d: %s", resp.StatusCode, sanitizeErrBody(raw, cfg.APIKey))
	}

	splitter := newThinkTagSplitter(obs)
	if !isSSEContentType(resp) {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		var out struct {
			Choices []struct {
				Message struct {
					Content          json.RawMessage `json:"content"`
					ReasoningContent string          `json:"reasoning_content"`
					Reasoning        string          `json:"reasoning"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", fmt.Errorf("decode openai response: %w", err)
		}
		if len(out.Choices) == 0 {
			return "", fmt.Errorf("LLM did not return message content")
		}
		if r := out.Choices[0].Message.ReasoningContent; r != "" && obs != nil {
			obs(StreamEvent{Kind: "thought", Delta: r})
		} else if r := out.Choices[0].Message.Reasoning; r != "" && obs != nil {
			obs(StreamEvent{Kind: "thought", Delta: r})
		}
		text := extractOpenAIMessageText(out.Choices[0].Message.Content)
		splitter.Feed(text)
		splitter.Flush()
		final := splitter.Output()
		if strings.TrimSpace(final) == "" {
			return "", fmt.Errorf("LLM did not return message content")
		}
		return final, nil
	}

	sc := newSSEScanner(resp.Body)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				Delta struct {
					Content          json.RawMessage `json:"content"`
					ReasoningContent string          `json:"reasoning_content"`
					Reasoning        string          `json:"reasoning"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return "", fmt.Errorf("openai stream error: %s", sanitizeErrBody([]byte(chunk.Error.Message), cfg.APIKey))
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		d := chunk.Choices[0].Delta
		if d.ReasoningContent != "" && obs != nil {
			obs(StreamEvent{Kind: "thought", Delta: d.ReasoningContent})
		} else if d.Reasoning != "" && obs != nil {
			obs(StreamEvent{Kind: "thought", Delta: d.Reasoning})
		}
		if txt := extractOpenAIMessageText(d.Content); txt != "" {
			splitter.Feed(txt)
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return "", fmt.Errorf("read openai stream: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	splitter.Flush()
	final := splitter.Output()
	if strings.TrimSpace(final) == "" {
		return "", fmt.Errorf("LLM did not return message content")
	}
	return final, nil
}

func callOpenAIResponsesStream(ctx context.Context, client *http.Client, endpoint, apiKey, model, sysPrompt, rawText string, images []ImageInput, obs StreamObserver) (string, error) {
	var input any = rawText
	if len(images) > 0 {
		userPrompt := strings.TrimSpace(rawText)
		if userPrompt == "" {
			userPrompt = "Extract billing or subscription details from the attached screenshot(s)."
		}
		parts := make([]map[string]any, 0, len(images)+1)
		parts = append(parts, map[string]any{"type": "input_text", "text": userPrompt})
		for _, img := range images {
			parts = append(parts, map[string]any{
				"type":      "input_image",
				"image_url": "data:" + img.MIMEType + ";base64," + img.Data,
				"detail":    "high",
			})
		}
		input = []map[string]any{
			{"role": "user", "content": parts},
		}
	}
	body, _ := json.Marshal(map[string]any{
		"model":        model,
		"instructions": sysPrompt,
		"input":        input,
		"stream":       true,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if shouldFallbackFromStream(resp.StatusCode, raw, false) {
			return callOpenAIResponsesRaw(ctx, client, endpoint, apiKey, model, sysPrompt, rawText, images)
		}
		return "", fmt.Errorf("openai responses API HTTP %d: %s", resp.StatusCode, sanitizeErrBody(raw, apiKey))
	}

	splitter := newThinkTagSplitter(obs)
	if !isSSEContentType(resp) {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		var out struct {
			OutputText string `json:"output_text"`
			Output     []struct {
				Type    string `json:"type"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"output"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", fmt.Errorf("decode openai responses output: %w", err)
		}
		var b strings.Builder
		for _, item := range out.Output {
			if item.Type != "message" {
				continue
			}
			for _, part := range item.Content {
				if (part.Type == "output_text" || part.Type == "text") && part.Text != "" {
					if b.Len() > 0 {
						b.WriteByte('\n')
					}
					b.WriteString(part.Text)
				}
			}
		}
		text := b.String()
		if strings.TrimSpace(text) == "" {
			text = out.OutputText
		}
		splitter.Feed(text)
		splitter.Flush()
		final := splitter.Output()
		if strings.TrimSpace(final) == "" {
			return "", fmt.Errorf("LLM did not return message content")
		}
		return final, nil
	}

	sc := newSSEScanner(resp.Body)
	var completedText string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			if data == "[DONE]" {
				break
			}
			continue
		}
		var ev struct {
			Type     string `json:"type"`
			Delta    string `json:"delta"`
			Text     string `json:"text"`
			Response *struct {
				OutputText string `json:"output_text"`
				Error      *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"response"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		if ev.Type == "error" && ev.Error != nil && ev.Error.Message != "" {
			return "", fmt.Errorf("openai responses stream error: %s", sanitizeErrBody([]byte(ev.Error.Message), apiKey))
		}
		if ev.Type == "response.failed" {
			msg := "upstream response failed"
			if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
				msg = sanitizeErrBody([]byte(ev.Response.Error.Message), apiKey)
			} else if ev.Error != nil && ev.Error.Message != "" {
				msg = sanitizeErrBody([]byte(ev.Error.Message), apiKey)
			}
			return "", fmt.Errorf("openai responses stream error: %s", msg)
		}
		switch ev.Type {
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			d := ev.Delta
			if d == "" {
				d = ev.Text
			}
			if d != "" && obs != nil {
				obs(StreamEvent{Kind: "thought", Delta: d})
			}
		case "response.output_text.delta":
			if ev.Delta != "" {
				splitter.Feed(ev.Delta)
			}
		case "response.completed":
			if ev.Response != nil && ev.Response.OutputText != "" {
				completedText = ev.Response.OutputText
			}
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return "", fmt.Errorf("read openai responses stream: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	splitter.Flush()
	final := splitter.Output()
	if strings.TrimSpace(final) == "" && strings.TrimSpace(completedText) != "" {
		final = completedText
	}
	if strings.TrimSpace(final) == "" {
		return "", fmt.Errorf("LLM did not return message content")
	}
	return final, nil
}

func callGeminiStream(ctx context.Context, client *http.Client, cfg Config, sysPrompt, rawText string, images []ImageInput, obs StreamObserver) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	if err := validateHTTPURL(base); err != nil {
		return "", fmt.Errorf("invalid gemini base_url: %w", err)
	}
	model := strings.TrimSpace(cfg.Model)
	model = strings.TrimPrefix(model, "models/")
	if model == "" {
		model = "gemini-2.0-flash"
	}
	if strings.ContainsAny(model, "/?#\\\r\n") || strings.Contains(model, "..") {
		return "", fmt.Errorf("invalid gemini model name")
	}
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:streamGenerateContent?alt=sse", base, url.PathEscape(model))
	userPrompt := strings.TrimSpace(rawText)
	if userPrompt == "" && len(images) > 0 {
		userPrompt = "Extract billing or subscription details from the attached screenshot(s)."
	}
	parts := make([]map[string]any, 0, len(images)+1)
	parts = append(parts, map[string]any{"text": userPrompt})
	for _, img := range images {
		parts = append(parts, map[string]any{
			"inlineData": map[string]any{
				"mimeType": img.MIMEType,
				"data":     img.Data,
			},
		})
	}
	body, _ := json.Marshal(map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": sysPrompt}},
		},
		"contents": []map[string]any{
			{"role": "user", "parts": parts},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	req.Header.Set("x-goog-api-key", cfg.APIKey)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if shouldFallbackFromStream(resp.StatusCode, raw, true) {
			return callGeminiRaw(ctx, client, cfg, sysPrompt, rawText, images)
		}
		return "", fmt.Errorf("gemini API HTTP %d: %s", resp.StatusCode, sanitizeErrBody(raw, cfg.APIKey))
	}

	splitter := newThinkTagSplitter(obs)
	if !isSSEContentType(resp) {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		var out struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text    string `json:"text"`
						Thought bool   `json:"thought"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", fmt.Errorf("decode gemini response: %w", err)
		}
		for _, cand := range out.Candidates {
			for _, part := range cand.Content.Parts {
				if part.Text == "" {
					continue
				}
				if part.Thought {
					if obs != nil {
						obs(StreamEvent{Kind: "thought", Delta: part.Text})
					}
				} else {
					splitter.Feed(part.Text)
				}
			}
			splitter.Flush()
			if strings.TrimSpace(splitter.Output()) != "" {
				return splitter.Output(), nil
			}
		}
		return "", fmt.Errorf("LLM did not return message content")
	}

	sc := newSSEScanner(resp.Body)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text    string `json:"text"`
						Thought bool   `json:"thought"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return "", fmt.Errorf("gemini stream error: %s", sanitizeErrBody([]byte(chunk.Error.Message), cfg.APIKey))
		}
		if len(chunk.Candidates) == 0 {
			continue
		}
		for _, part := range chunk.Candidates[0].Content.Parts {
			if part.Text == "" {
				continue
			}
			if part.Thought {
				if obs != nil {
					obs(StreamEvent{Kind: "thought", Delta: part.Text})
				}
			} else {
				splitter.Feed(part.Text)
			}
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return "", fmt.Errorf("read gemini stream: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	splitter.Flush()
	final := splitter.Output()
	if strings.TrimSpace(final) == "" {
		return "", fmt.Errorf("LLM did not return message content")
	}
	return final, nil
}
