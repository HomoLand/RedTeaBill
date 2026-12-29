package email

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

const (
	maxBodyRunes    = 6000
	maxExcerptRunes = 240
)

// RawMessage holds the sanitized, decoded headers and body extracted from an email.
type RawMessage struct {
	UID        uint32
	MessageID  string
	From       string
	Subject    string
	Date       time.Time
	TextBody   string
	RawExcerpt string
}

var (
	reScriptStyle = regexp.MustCompile(`(?is)<(script|style|head)[^>]*>.*?</(script|style|head)>`)
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reBlockTag    = regexp.MustCompile(`(?i)</?(br|p|div|tr|li|h[1-6]|table|section|article|blockquote)[^>]*>`)
	reAnyTag      = regexp.MustCompile(`<[^>]+>`)
	reMultiSpace  = regexp.MustCompile(`[ \t\f\r]+`)
	reMultiNewln  = regexp.MustCompile(`\n{3,}`)

	rfc2047Decoder = mime.WordDecoder{
		CharsetReader: charsetReader,
	}

	billingKeywords = []string{
		"invoice", "receipt", "payment", "paid", "renew", "renewal", "subscription",
		"billing", "order confirmed", "order confirmation", "transaction", "statement",
		"amount due", "past due", "due date", "auto-pay", "autopay", "charged", "charge",
		"your bill", "service renewed", "domain renewal", "hosting",
		"账单", "发票", "续费", "付款", "已支付", "支付成功", "扣款", "订阅", "订单",
		"确认函", "收据", "到期", "欠费", "电费", "充值", "余额", "续期",
	}

	bounceIndicators = []string{
		"mailer-daemon@", "postmaster@", "delivery status notification", "undeliverable",
		"mail delivery failed", "returned mail",
	}
)

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	dec := lookupEncoding(charset)
	if dec == nil {
		return input, nil
	}
	return dec.NewDecoder().Reader(input), nil
}

func lookupEncoding(charset string) encoding.Encoding {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "", "utf-8", "utf8", "us-ascii", "ascii":
		return nil
	case "gbk", "gb2312", "cp936", "x-gbk":
		return simplifiedchinese.GBK
	case "gb18030":
		return simplifiedchinese.GB18030
	case "big5", "big-5", "cp950":
		return traditionalchinese.Big5
	case "iso-8859-1", "latin1", "latin-1", "windows-1252", "cp1252":
		return charmap.Windows1252
	default:
		return nil
	}
}

func decodeHeaderValue(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	dec, err := rfc2047Decoder.DecodeHeader(v)
	if err != nil {
		return v
	}
	return strings.TrimSpace(dec)
}

func decodeCharsetBytes(b []byte, charset string) string {
	enc := lookupEncoding(charset)
	if enc == nil {
		return string(b)
	}
	out, err := enc.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(out)
}

func decodeTransferEncoding(body []byte, cte string) []byte {
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "quoted-printable":
		out, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
		if err == nil {
			return out
		}
	case "base64":
		cleaned := bytes.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, body)
		out, err := base64.StdEncoding.DecodeString(string(cleaned))
		if err == nil {
			return out
		}
	}
	return body
}

// StripHTML converts HTML email markup into compact, readable plain text.
func StripHTML(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	s := reScriptStyle.ReplaceAllString(raw, " ")
	s = reHTMLComment.ReplaceAllString(s, " ")
	s = reBlockTag.ReplaceAllString(s, "\n")
	s = reAnyTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, ln := range lines {
		t := strings.TrimSpace(reMultiSpace.ReplaceAllString(ln, " "))
		if t != "" {
			cleaned = append(cleaned, t)
		}
	}
	out := strings.Join(cleaned, "\n")
	return strings.TrimSpace(reMultiNewln.ReplaceAllString(out, "\n\n"))
}

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max]))
}

func extractParts(contentType, cte string, body []byte, plainParts, htmlParts *[]string, depth int) {
	if depth > 6 {
		return
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "text/plain; charset=utf-8"
	}
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = "text/plain"
		params = map[string]string{}
	}
	mediaType = strings.ToLower(mediaType)

	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return
		}
		mr := multipart.NewReader(bytes.NewReader(body), boundary)
		for {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			disp := strings.ToLower(part.Header.Get("Content-Disposition"))
			if strings.HasPrefix(disp, "attachment") {
				_ = part.Close()
				continue
			}
			pBytes, err := io.ReadAll(io.LimitReader(part, 512<<10))
			_ = part.Close()
			if err != nil {
				continue
			}
			extractParts(part.Header.Get("Content-Type"), part.Header.Get("Content-Transfer-Encoding"), pBytes, plainParts, htmlParts, depth+1)
		}
		return
	}

	decoded := decodeTransferEncoding(body, cte)
	text := decodeCharsetBytes(decoded, params["charset"])
	switch mediaType {
	case "text/plain":
		if t := strings.TrimSpace(text); t != "" {
			*plainParts = append(*plainParts, t)
		}
	case "text/html":
		if t := StripHTML(text); t != "" {
			*htmlParts = append(*htmlParts, t)
		}
	}
}

// FallbackMessageID produces a deterministic synthetic Message-ID when absent from headers.
func FallbackMessageID(from, subject, dateStr, excerpt string) string {
	h := sha256.Sum256([]byte(from + "|" + subject + "|" + dateStr + "|" + excerpt))
	return "<rtb-" + hex.EncodeToString(h[:12]) + "@local>"
}

// ParseRawEmail parses an RFC 5322 / MIME email into sanitized plain text and metadata.
func ParseRawEmail(raw []byte) (RawMessage, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return RawMessage{}, err
	}
	from := decodeHeaderValue(msg.Header.Get("From"))
	subject := decodeHeaderValue(msg.Header.Get("Subject"))
	messageID := strings.TrimSpace(msg.Header.Get("Message-ID"))
	dateStr := strings.TrimSpace(msg.Header.Get("Date"))
	var parsedDate time.Time
	if dateStr != "" {
		if d, err := mail.ParseDate(dateStr); err == nil {
			parsedDate = d.UTC()
		}
	}
	if parsedDate.IsZero() {
		parsedDate = time.Now().UTC()
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(msg.Body, 512<<10))
	if err != nil {
		return RawMessage{}, err
	}

	var plainParts, htmlParts []string
	extractParts(msg.Header.Get("Content-Type"), msg.Header.Get("Content-Transfer-Encoding"), bodyBytes, &plainParts, &htmlParts, 0)

	var body string
	if len(plainParts) > 0 {
		body = strings.Join(plainParts, "\n\n")
	} else if len(htmlParts) > 0 {
		body = strings.Join(htmlParts, "\n\n")
	}
	body = truncateRunes(reMultiNewln.ReplaceAllString(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n"), maxBodyRunes)
	excerpt := truncateRunes(strings.ReplaceAll(body, "\n", " "), maxExcerptRunes)
	if messageID == "" {
		messageID = FallbackMessageID(from, subject, dateStr, excerpt)
	}

	return RawMessage{
		MessageID:  messageID,
		From:       truncateRunes(from, 200),
		Subject:    truncateRunes(subject, 300),
		Date:       parsedDate,
		TextBody:   body,
		RawExcerpt: excerpt,
	}, nil
}

// IsLikelyBillingEmail performs fast deterministic filtering before invoking the LLM.
func IsLikelyBillingEmail(from, subject, body, senderFilter string) bool {
	fromLow := strings.ToLower(strings.TrimSpace(from))
	subjLow := strings.ToLower(strings.TrimSpace(subject))
	bodyLow := strings.ToLower(truncateRunes(body, 1500))

	for _, b := range bounceIndicators {
		if strings.Contains(fromLow, b) || strings.Contains(subjLow, b) {
			return false
		}
	}

	filterRaw := strings.TrimSpace(senderFilter)
	if filterRaw != "" {
		for _, tok := range strings.Split(filterRaw, ",") {
			p := strings.ToLower(strings.TrimSpace(tok))
			if p != "" && strings.Contains(fromLow, p) {
				return true
			}
		}
	}

	combined := subjLow + " " + bodyLow
	for _, kw := range billingKeywords {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}
