package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/HomoLand/RedTeaBill/internal/llm"
)

func wantsSSE(r *http.Request) bool {
	if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
		return true
	}
	return r.URL.Query().Get("stream") == "1"
}

type sseWriter struct {
	mu     sync.Mutex
	w      http.ResponseWriter
	rc     *http.ResponseController
	closed bool
}

func startSSE(w http.ResponseWriter) *sseWriter {
	sw := &sseWriter{
		w:  w,
		rc: http.NewResponseController(w),
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-store, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = sw.rc.Flush()
	return sw
}

func (s *sseWriter) send(event string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if _, err := s.w.Write([]byte("event: " + event + "\ndata: " + string(b) + "\n\n")); err != nil {
		s.closed = true
		return
	}
	_ = s.rc.Flush()
}

func (s *sseWriter) Stage(stage, label string) {
	s.send("stage", map[string]string{"stage": stage, "label": label})
}

func (s *sseWriter) Thought(delta string) {
	if delta == "" {
		return
	}
	s.send("thought", map[string]string{"delta": delta})
}

func (s *sseWriter) AnswerDelta(delta string) {
	if delta == "" {
		return
	}
	s.send("answer_delta", map[string]string{"delta": delta})
}

func (s *sseWriter) Progress(chars int) {
	s.send("progress", map[string]int{"chars": chars})
}

func (s *sseWriter) Partial(field string, appendElem bool, raw json.RawMessage) {
	if field == "" || len(raw) == 0 {
		return
	}
	s.send("partial", struct {
		Field  string          `json:"field"`
		Append bool            `json:"append,omitempty"`
		Value  json.RawMessage `json:"value"`
	}{
		Field:  field,
		Append: appendElem,
		Value:  raw,
	})
}

func (s *sseWriter) Result(payload any) {
	s.send("result", payload)
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

func (s *sseWriter) Error(msg string) {
	s.send("error", map[string]string{"error": msg})
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

func sseStageLabel(stage, lang string) string {
	isZh := strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh")
	switch stage {
	case "collecting":
		if isZh {
			return "整理账本数据…"
		}
		return "Gathering ledger context…"
	case "fetching":
		if isZh {
			return "抓取优惠链接…"
		}
		return "Fetching offer links…"
	case "thinking":
		if isZh {
			return "模型思考中…"
		}
		return "Thinking…"
	case "generating":
		if isZh {
			return "生成结果中…"
		}
		return "Generating…"
	default:
		if isZh {
			return "处理中…"
		}
		return "Processing…"
	}
}

type sseCtxKey struct{}
type stageReporter func(stage, label string)
type stageReporterKey struct{}

func withSSEWriter(ctx context.Context, sse *sseWriter) context.Context {
	if sse == nil {
		return ctx
	}
	return context.WithValue(ctx, sseCtxKey{}, sse)
}

func sseWriterFromContext(ctx context.Context) *sseWriter {
	if ctx == nil {
		return nil
	}
	sw, _ := ctx.Value(sseCtxKey{}).(*sseWriter)
	return sw
}

func withStageReporter(ctx context.Context, fn stageReporter) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, stageReporterKey{}, fn)
}

func reportStage(ctx context.Context, stage, lang string) {
	if ctx == nil {
		return
	}
	label := sseStageLabel(stage, lang)
	if sse := sseWriterFromContext(ctx); sse != nil {
		sse.Stage(stage, label)
		return
	}
	if fn, _ := ctx.Value(stageReporterKey{}).(stageReporter); fn != nil {
		fn(stage, label)
	}
}

// attachLLMStream wires an upstream llm.StreamObserver onto ctx that forwards reasoning deltas,
// stage transitions, throttled progress counts, and unescaped prose from a single top-level JSON string field.
func attachLLMStream(ctx context.Context, sse *sseWriter, streamField, lang string) context.Context {
	if sse == nil {
		return ctx
	}
	ctx = withSSEWriter(ctx, sse)
	var (
		mu              sync.Mutex
		curStage        string
		totalChars      int
		lastProgChars   int
		lastProgAt      time.Time
		fieldStreamer   *jsonStringFieldStreamer
		partialStreamer *jsonPartialStreamer
	)
	if streamField != "" {
		fieldStreamer = newJSONStringFieldStreamer(streamField, func(delta string) {
			sse.AnswerDelta(delta)
		})
	}
	partialStreamer = newJSONPartialStreamer(streamField, func(field string, appendElem bool, raw json.RawMessage) {
		sse.Partial(field, appendElem, raw)
	})
	setStage := func(st string) {
		if curStage == st {
			return
		}
		curStage = st
		sse.Stage(st, sseStageLabel(st, lang))
	}
	obs := func(ev llm.StreamEvent) {
		mu.Lock()
		defer mu.Unlock()
		switch ev.Kind {
		case "thought":
			setStage("thinking")
			sse.Thought(ev.Delta)
		case "text":
			setStage("generating")
			totalChars += utf8.RuneCountInString(ev.Delta)
			if fieldStreamer != nil {
				fieldStreamer.Feed(ev.Delta)
			}
			if partialStreamer != nil {
				partialStreamer.Feed(ev.Delta)
			}
			now := time.Now()
			if totalChars-lastProgChars >= 120 || now.Sub(lastProgAt) >= 250*time.Millisecond {
				lastProgChars = totalChars
				lastProgAt = now
				sse.Progress(totalChars)
			}
		}
	}
	return llm.WithStreamObserver(ctx, obs)
}

// jsonStringFieldStreamer incrementally extracts and unescapes the value of a top-level
// JSON string field (depth == 1 inside the root object) across arbitrarily chunked text deltas.
type jsonStringFieldStreamer struct {
	targetKey string
	onDelta   func(string)

	state       int
	depth       int
	expectKey   bool
	hasColon    bool
	keyBuf      strings.Builder
	keyTooLong  bool
	escapeNext  bool
	unicodeMode bool
	unicodeBuf  strings.Builder
	highSurr    rune
	hasHighSurr bool
	done        bool
	outBuf      strings.Builder
}

const (
	jfsIdle = iota
	jfsInKey
	jfsAfterKey
	jfsInTargetVal
	jfsInOtherStr
)

func newJSONStringFieldStreamer(targetKey string, onDelta func(string)) *jsonStringFieldStreamer {
	return &jsonStringFieldStreamer{
		targetKey: targetKey,
		onDelta:   onDelta,
	}
}

func (j *jsonStringFieldStreamer) flushOut() {
	if j.outBuf.Len() == 0 {
		return
	}
	s := j.outBuf.String()
	j.outBuf.Reset()
	if j.onDelta != nil {
		j.onDelta(s)
	}
}

func (j *jsonStringFieldStreamer) emitRune(r rune) {
	if j.hasHighSurr {
		j.outBuf.WriteRune(utf8.RuneError)
		j.hasHighSurr = false
	}
	j.outBuf.WriteRune(r)
}

func (j *jsonStringFieldStreamer) feedByte(c byte) {
	if j.done {
		return
	}
	switch j.state {
	case jfsIdle:
		switch c {
		case '{':
			j.depth++
			if j.depth == 1 {
				j.expectKey = true
			}
		case '}':
			if j.depth > 0 {
				j.depth--
			}
			if j.depth == 0 {
				j.expectKey = false
			}
		case ',':
			if j.depth == 1 {
				j.expectKey = true
			}
		case ':':
			if j.depth == 1 {
				j.expectKey = false
			}
		case '"':
			if j.depth == 1 && j.expectKey {
				j.keyBuf.Reset()
				j.keyTooLong = false
				j.escapeNext = false
				j.state = jfsInKey
			} else if j.depth >= 1 {
				j.escapeNext = false
				j.state = jfsInOtherStr
			}
		}

	case jfsInKey:
		if j.escapeNext {
			if !j.keyTooLong && j.keyBuf.Len() <= len(j.targetKey) {
				j.keyBuf.WriteByte(c)
			} else {
				j.keyTooLong = true
			}
			j.escapeNext = false
			return
		}
		if c == '\\' {
			j.escapeNext = true
			return
		}
		if c == '"' {
			j.expectKey = false
			if !j.keyTooLong && j.keyBuf.String() == j.targetKey {
				j.hasColon = false
				j.state = jfsAfterKey
			} else {
				j.state = jfsIdle
			}
			return
		}
		if !j.keyTooLong && j.keyBuf.Len() <= len(j.targetKey) {
			j.keyBuf.WriteByte(c)
		} else {
			j.keyTooLong = true
		}

	case jfsAfterKey:
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			return
		}
		if c == ':' && !j.hasColon {
			j.hasColon = true
			return
		}
		if j.hasColon && c == '"' {
			j.escapeNext = false
			j.unicodeMode = false
			j.unicodeBuf.Reset()
			j.hasHighSurr = false
			j.state = jfsInTargetVal
			return
		}
		if c == '{' {
			j.depth++
		} else if c == '}' && j.depth > 0 {
			j.depth--
		} else if c == ',' && j.depth == 1 {
			j.expectKey = true
		}
		j.state = jfsIdle

	case jfsInTargetVal:
		if j.unicodeMode {
			j.unicodeBuf.WriteByte(c)
			if j.unicodeBuf.Len() == 4 {
				hexStr := j.unicodeBuf.String()
				j.unicodeBuf.Reset()
				j.unicodeMode = false
				val, err := strconv.ParseUint(hexStr, 16, 16)
				if err != nil {
					j.emitRune(utf8.RuneError)
					return
				}
				r := rune(val)
				if r >= 0xD800 && r <= 0xDBFF {
					if j.hasHighSurr {
						j.outBuf.WriteRune(utf8.RuneError)
					}
					j.highSurr = r
					j.hasHighSurr = true
					return
				}
				if r >= 0xDC00 && r <= 0xDFFF && j.hasHighSurr {
					j.outBuf.WriteRune(utf16.DecodeRune(j.highSurr, r))
					j.hasHighSurr = false
					return
				}
				j.emitRune(r)
			}
			return
		}
		if j.escapeNext {
			j.escapeNext = false
			switch c {
			case '"':
				j.emitRune('"')
			case '\\':
				j.emitRune('\\')
			case '/':
				j.emitRune('/')
			case 'b':
				j.emitRune('\b')
			case 'f':
				j.emitRune('\f')
			case 'n':
				j.emitRune('\n')
			case 'r':
				j.emitRune('\r')
			case 't':
				j.emitRune('\t')
			case 'u':
				j.unicodeMode = true
				j.unicodeBuf.Reset()
			default:
				j.emitRune(rune(c))
			}
			return
		}
		if c == '\\' {
			j.escapeNext = true
			return
		}
		if c == '"' {
			if j.hasHighSurr {
				j.outBuf.WriteRune(utf8.RuneError)
				j.hasHighSurr = false
			}
			j.flushOut()
			j.done = true
			j.state = jfsIdle
			return
		}
		if j.hasHighSurr {
			j.outBuf.WriteRune(utf8.RuneError)
			j.hasHighSurr = false
		}
		j.outBuf.WriteByte(c)

	case jfsInOtherStr:
		if j.escapeNext {
			j.escapeNext = false
			return
		}
		if c == '\\' {
			j.escapeNext = true
			return
		}
		if c == '"' {
			j.state = jfsIdle
		}
	}
}

func (j *jsonStringFieldStreamer) Feed(chunk string) {
	if j.done || chunk == "" {
		return
	}
	for i := 0; i < len(chunk); i++ {
		j.feedByte(chunk[i])
	}
	// Do not flush incomplete multi-byte UTF-8 trailing sequences.
	s := j.outBuf.String()
	if s == "" {
		return
	}
	validEnd := len(s)
	for validEnd > 0 && !utf8.ValidString(s[:validEnd]) {
		validEnd--
	}
	if validEnd > 0 {
		j.outBuf.Reset()
		if validEnd < len(s) {
			j.outBuf.WriteString(s[validEnd:])
		}
		if j.onDelta != nil {
			j.onDelta(s[:validEnd])
		}
	}
}

const (
	maxPartialValueBytes = 128 << 10
	maxPartialDepth      = 64
	maxPartialKeyBytes   = 64
	maxPartialEvents     = 128
)

const (
	jpOutside = iota
	jpExpectKey
	jpInKey
	jpExpectColon
	jpExpectVal
	jpInStrVal
	jpInPrimVal
	jpInObjVal
	jpInArrVal
	jpAfterVal
)

const (
	jpElemNone = iota
	jpElemStr
	jpElemNested
	jpElemPrim
)

// jsonPartialStreamer incrementally emits completed top-level JSON fields and individual
// top-level array elements from arbitrarily chunked LLM output so UI cards appear live.
type jsonPartialStreamer struct {
	skipField string
	onPartial func(field string, appendElem bool, raw json.RawMessage)

	phase        int
	stack        []byte
	inStr        bool
	esc          bool
	keyBuf       strings.Builder
	keyTooLong   bool
	curKey       string
	curSkip      bool
	valBuf       []byte
	overflow     bool
	primSawWS    bool
	elemKind     int
	emittedAny   bool
	sawValidSkip bool
	emittedCount int
	done         bool
}

func newJSONPartialStreamer(skipField string, onPartial func(field string, appendElem bool, raw json.RawMessage)) *jsonPartialStreamer {
	return &jsonPartialStreamer{
		skipField: skipField,
		onPartial: onPartial,
		phase:     jpOutside,
	}
}

func (p *jsonPartialStreamer) writeVal(c byte) {
	if p.curSkip || p.overflow {
		return
	}
	if len(p.valBuf) >= maxPartialValueBytes {
		p.overflow = true
		p.valBuf = nil
		return
	}
	p.valBuf = append(p.valBuf, c)
}

func (p *jsonPartialStreamer) emitVal(appendElem bool, trim bool) {
	if p.curSkip {
		p.sawValidSkip = true
		p.valBuf = nil
		p.overflow = false
		return
	}
	if p.overflow || p.curKey == "" {
		p.valBuf = nil
		p.overflow = false
		return
	}
	if p.emittedCount >= maxPartialEvents {
		p.valBuf = nil
		p.overflow = false
		p.done = true
		return
	}
	raw := p.valBuf
	p.valBuf = nil
	p.overflow = false
	if trim {
		raw = []byte(strings.TrimSpace(string(raw)))
	}
	if len(raw) == 0 || !json.Valid(raw) {
		return
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)
	p.emittedAny = true
	p.emittedCount++
	if p.onPartial != nil {
		p.onPartial(p.curKey, appendElem, cp)
	}
}

func (p *jsonPartialStreamer) resetToOutside() {
	p.phase = jpOutside
	p.stack = p.stack[:0]
	p.inStr = false
	p.esc = false
	p.keyBuf.Reset()
	p.keyTooLong = false
	p.curKey = ""
	p.curSkip = false
	p.valBuf = nil
	p.overflow = false
	p.primSawWS = false
	p.elemKind = jpElemNone
}

func (p *jsonPartialStreamer) resetOrRestart(c byte) {
	p.resetToOutside()
	if c == '{' {
		p.stack = append(p.stack[:0], '{')
		p.phase = jpExpectKey
		p.emittedAny = false
		p.sawValidSkip = false
	}
}

func (p *jsonPartialStreamer) finishRoot() {
	if !p.emittedAny && !p.sawValidSkip {
		p.resetToOutside()
		return
	}
	p.done = true
	p.resetToOutside()
}

func (p *jsonPartialStreamer) Feed(chunk string) {
	if p.done || chunk == "" {
		return
	}
	for i := 0; i < len(chunk); i++ {
		if p.done {
			return
		}
		p.feedByte(chunk[i])
	}
}

func isJSONWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func matchingOpener(closer byte) byte {
	if closer == '}' {
		return '{'
	}
	return '['
}

func isJSONPrimByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '+' || c == '-' || c == 'E'
}

func (p *jsonPartialStreamer) feedByte(c byte) {
	switch p.phase {
	case jpOutside:
		if c == '{' {
			p.stack = append(p.stack[:0], '{')
			p.phase = jpExpectKey
			p.emittedAny = false
			p.sawValidSkip = false
			p.overflow = false
			p.valBuf = nil
		}

	case jpExpectKey:
		if isJSONWS(c) || c == ',' {
			return
		}
		if c == '}' {
			p.finishRoot()
			return
		}
		if c == '"' {
			p.keyBuf.Reset()
			p.keyBuf.WriteByte('"')
			p.keyTooLong = false
			p.inStr = true
			p.esc = false
			p.phase = jpInKey
			return
		}
		// Stray non-JSON object in leading prose (keep c if it opens a new candidate root).
		p.resetOrRestart(c)

	case jpInKey:
		if p.esc {
			if !p.keyTooLong && p.keyBuf.Len() < maxPartialKeyBytes {
				p.keyBuf.WriteByte(c)
			} else {
				p.keyTooLong = true
			}
			p.esc = false
			return
		}
		if c == '\\' {
			if !p.keyTooLong && p.keyBuf.Len() < maxPartialKeyBytes {
				p.keyBuf.WriteByte(c)
			} else {
				p.keyTooLong = true
			}
			p.esc = true
			return
		}
		if c == '"' {
			p.inStr = false
			if p.keyTooLong {
				p.curKey = ""
				p.curSkip = true
			} else {
				p.keyBuf.WriteByte('"')
				var decoded string
				if err := json.Unmarshal([]byte(p.keyBuf.String()), &decoded); err != nil || decoded == "" {
					p.curKey = ""
					p.curSkip = true
				} else {
					p.curKey = decoded
					p.curSkip = p.skipField != "" && p.curKey == p.skipField
				}
			}
			p.phase = jpExpectColon
			return
		}
		if !p.keyTooLong && p.keyBuf.Len() < maxPartialKeyBytes {
			p.keyBuf.WriteByte(c)
		} else {
			p.keyTooLong = true
		}

	case jpExpectColon:
		if isJSONWS(c) {
			return
		}
		if c == ':' {
			p.phase = jpExpectVal
			return
		}
		p.resetOrRestart(c)

	case jpExpectVal:
		if isJSONWS(c) {
			return
		}
		p.valBuf = p.valBuf[:0]
		p.overflow = false
		p.primSawWS = false
		switch c {
		case '"':
			p.inStr = true
			p.esc = false
			p.writeVal(c)
			p.phase = jpInStrVal
		case '{':
			if len(p.stack) >= maxPartialDepth {
				p.done = true
				return
			}
			p.stack = append(p.stack, '{')
			p.writeVal(c)
			p.phase = jpInObjVal
		case '[':
			if len(p.stack) >= maxPartialDepth {
				p.done = true
				return
			}
			p.stack = append(p.stack, '[')
			p.elemKind = jpElemNone
			p.phase = jpInArrVal
		case '}':
			p.finishRoot()
		default:
			if !isJSONPrimByte(c) {
				p.resetOrRestart(c)
				return
			}
			p.writeVal(c)
			p.phase = jpInPrimVal
		}

	case jpInStrVal:
		p.writeVal(c)
		if p.esc {
			p.esc = false
			return
		}
		if c == '\\' {
			p.esc = true
			return
		}
		if c == '"' {
			p.inStr = false
			p.emitVal(false, false)
			p.phase = jpAfterVal
		}

	case jpInPrimVal:
		if c == ',' {
			if p.curSkip {
				p.sawValidSkip = true
			} else {
				p.emitVal(false, true)
			}
			p.primSawWS = false
			p.phase = jpExpectKey
			return
		}
		if c == '}' {
			if p.curSkip {
				p.sawValidSkip = true
			} else {
				p.emitVal(false, true)
			}
			p.finishRoot()
			return
		}
		if isJSONWS(c) {
			p.primSawWS = true
			return
		}
		if p.primSawWS || !isJSONPrimByte(c) {
			p.resetOrRestart(c)
			return
		}
		p.writeVal(c)

	case jpInObjVal:
		p.writeVal(c)
		if p.inStr {
			if p.esc {
				p.esc = false
				return
			}
			if c == '\\' {
				p.esc = true
				return
			}
			if c == '"' {
				p.inStr = false
			}
			return
		}
		switch c {
		case '"':
			p.inStr = true
			p.esc = false
		case '{', '[':
			if len(p.stack) >= maxPartialDepth {
				p.done = true
				return
			}
			p.stack = append(p.stack, c)
		case '}', ']':
			if len(p.stack) <= 1 || p.stack[len(p.stack)-1] != matchingOpener(c) {
				p.done = true
				p.resetToOutside()
				return
			}
			p.stack = p.stack[:len(p.stack)-1]
			if len(p.stack) == 1 {
				p.emitVal(false, false)
				p.phase = jpAfterVal
			}
		}

	case jpInArrVal:
		if p.elemKind == jpElemNone {
			if isJSONWS(c) || c == ',' {
				return
			}
			if c == ']' {
				if len(p.stack) <= 1 || p.stack[len(p.stack)-1] != '[' {
					p.done = true
					p.resetToOutside()
					return
				}
				p.stack = p.stack[:len(p.stack)-1]
				p.phase = jpAfterVal
				return
			}
			p.valBuf = p.valBuf[:0]
			p.overflow = false
			p.primSawWS = false
			switch c {
			case '"':
				p.elemKind = jpElemStr
				p.inStr = true
				p.esc = false
				p.writeVal(c)
			case '{', '[':
				if len(p.stack) >= maxPartialDepth {
					p.done = true
					return
				}
				p.stack = append(p.stack, c)
				p.elemKind = jpElemNested
				p.writeVal(c)
			default:
				p.elemKind = jpElemPrim
				p.writeVal(c)
			}
			return
		}

		switch p.elemKind {
		case jpElemStr:
			p.writeVal(c)
			if p.esc {
				p.esc = false
				return
			}
			if c == '\\' {
				p.esc = true
				return
			}
			if c == '"' {
				p.inStr = false
				p.emitVal(true, false)
				p.elemKind = jpElemNone
			}

		case jpElemNested:
			p.writeVal(c)
			if p.inStr {
				if p.esc {
					p.esc = false
					return
				}
				if c == '\\' {
					p.esc = true
					return
				}
				if c == '"' {
					p.inStr = false
				}
				return
			}
			switch c {
			case '"':
				p.inStr = true
				p.esc = false
			case '{', '[':
				if len(p.stack) >= maxPartialDepth {
					p.done = true
					return
				}
				p.stack = append(p.stack, c)
			case '}', ']':
				if len(p.stack) <= 2 || p.stack[len(p.stack)-1] != matchingOpener(c) {
					p.done = true
					p.resetToOutside()
					return
				}
				p.stack = p.stack[:len(p.stack)-1]
				if len(p.stack) == 2 {
					p.emitVal(true, false)
					p.elemKind = jpElemNone
				}
			}

		case jpElemPrim:
			if c == ',' || isJSONWS(c) {
				p.emitVal(true, true)
				p.elemKind = jpElemNone
				return
			}
			if c == ']' {
				p.emitVal(true, true)
				p.elemKind = jpElemNone
				if len(p.stack) <= 1 || p.stack[len(p.stack)-1] != '[' {
					p.done = true
					p.resetToOutside()
					return
				}
				p.stack = p.stack[:len(p.stack)-1]
				p.phase = jpAfterVal
				return
			}
			p.writeVal(c)
		}

	case jpAfterVal:
		if isJSONWS(c) {
			return
		}
		if c == ',' {
			p.phase = jpExpectKey
			return
		}
		if c == '}' {
			p.finishRoot()
			return
		}
		p.resetOrRestart(c)
	}
}
