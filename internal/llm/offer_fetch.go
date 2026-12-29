package llm

import (
	"context"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxOfferURLs       = 2
	maxOfferBodyBytes  = 256 << 10 // 256 KiB
	maxOfferExcerptLen = 3000
	maxOfferRedirects  = 3
)

var (
	reURLInText  = regexp.MustCompile(`https?://[^\s<>"'\)\]]+`)
	reHTMLTitle  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reHTMLScript = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	reHTMLStyle  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	reHTMLTag    = regexp.MustCompile(`(?s)<[^>]+>`)
	reWhitespace = regexp.MustCompile(`\s+`)
)

// FetchedOfferPage holds sanitized text extracted from an allowlisted offer URL.
type FetchedOfferPage struct {
	URL     string `json:"url"`
	Title   string `json:"title,omitempty"`
	Excerpt string `json:"excerpt"`
}

func isAllowedOfferHost(host string, allowedDomains []string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if hp, _, err := net.SplitHostPort(h); err == nil {
		h = strings.ToLower(hp)
	}
	for _, d := range allowedDomains {
		dd := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "."))
		if dd == "" {
			continue
		}
		if h == dd || strings.HasSuffix(h, "."+dd) {
			return true
		}
	}
	return false
}

// ExtractAllowlistedURLs finds up to 2 unique HTTP(S) URLs matching allowedDomains from raw text and entity links.
func ExtractAllowlistedURLs(text string, entityURLs []string, allowedDomains []string) []string {
	if len(allowedDomains) == 0 {
		return nil
	}
	var candidates []string
	candidates = append(candidates, entityURLs...)
	for _, m := range reURLInText.FindAllString(text, -1) {
		cleaned := strings.TrimRight(m, ".,;:!?）】，。；：！？")
		candidates = append(candidates, cleaned)
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range candidates {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			continue
		}
		if !isAllowedOfferHost(u.Hostname(), allowedDomains) {
			continue
		}
		norm := u.String()
		if seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
		if len(out) >= maxOfferURLs {
			break
		}
	}
	return out
}

func isBlockedOfferIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		// Block 0.0.0.0/8, RFC 6598 CGNAT 100.64.0.0/10, benchmarking 198.18.0.0/15, reserved/broadcast 240.0.0.0/4.
		if v4[0] == 0 ||
			(v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127) ||
			(v4[0] == 198 && (v4[1] == 18 || v4[1] == 19)) ||
			v4[0] >= 240 {
			return true
		}
		return false
	}
	if v6 := ip.To16(); v6 != nil {
		// Block NAT64 well-known prefix 64:ff9b::/96 embedding a non-public IPv4 address.
		if v6[0] == 0x00 && v6[1] == 0x64 && v6[2] == 0xff && v6[3] == 0x9b &&
			v6[4] == 0 && v6[5] == 0 && v6[6] == 0 && v6[7] == 0 &&
			v6[8] == 0 && v6[9] == 0 && v6[10] == 0 && v6[11] == 0 {
			return isBlockedOfferIP(net.IP(v6[12:16]))
		}
		// Block NAT64 local-use prefix 64:ff9b:1::/48.
		if v6[0] == 0x00 && v6[1] == 0x64 && v6[2] == 0xff && v6[3] == 0x9b &&
			v6[4] == 0x00 && v6[5] == 0x01 {
			return true
		}
		// Block 6to4 (2002::/16) and Teredo (2001:0000::/32) tunneling prefixes.
		if v6[0] == 0x20 && v6[1] == 0x02 {
			return true
		}
		if v6[0] == 0x20 && v6[1] == 0x01 && v6[2] == 0x00 && v6[3] == 0x00 {
			return true
		}
	}
	return false
}

// ExtractHTMLText strips scripts, styles, and tags from raw HTML into compact readable text.
func ExtractHTMLText(rawHTML string) (title, text string) {
	if m := reHTMLTitle.FindStringSubmatch(rawHTML); len(m) >= 2 {
		title = strings.TrimSpace(reWhitespace.ReplaceAllString(html.UnescapeString(m[1]), " "))
	}
	s := reHTMLScript.ReplaceAllString(rawHTML, " ")
	s = reHTMLStyle.ReplaceAllString(s, " ")
	s = reHTMLTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.TrimSpace(reWhitespace.ReplaceAllString(s, " "))
	if utf8.RuneCountInString(s) > maxOfferExcerptLen {
		s = string([]rune(s)[:maxOfferExcerptLen]) + "…"
	}
	return title, s
}

func defaultSafeOfferClient(allowedDomains []string) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if isBlockedOfferIP(ip.IP) {
					return nil, fmt.Errorf("blocked non-public IP for %s", host)
				}
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP resolved for %s", host)
			}
			var lastErr error
			for _, ip := range ips {
				conn, dErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				if dErr == nil {
					return conn, nil
				}
				lastErr = dErr
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Timeout:   8 * time.Second,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxOfferRedirects {
				return fmt.Errorf("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("disallowed redirect scheme")
			}
			if req.URL.User != nil {
				return fmt.Errorf("disallowed redirect userinfo")
			}
			if !isAllowedOfferHost(req.URL.Hostname(), allowedDomains) {
				return fmt.Errorf("redirect host not in offer allowlist: %s", req.URL.Hostname())
			}
			return nil
		},
	}
}

// FetchOfferPages fetches up to 2 allowlisted offer URLs with strict public-IP SSRF protection.
func FetchOfferPages(ctx context.Context, client *http.Client, urls []string, allowedDomains []string) []FetchedOfferPage {
	return fetchOfferPagesWithGuard(ctx, client, urls, allowedDomains, true)
}

func fetchOfferPagesWithGuard(ctx context.Context, client *http.Client, urls []string, allowedDomains []string, strictSSRF bool) []FetchedOfferPage {
	if len(urls) == 0 || len(allowedDomains) == 0 {
		return nil
	}
	cli := client
	if cli == nil {
		cli = defaultSafeOfferClient(allowedDomains)
	}
	var pages []FetchedOfferPage
	for _, rawURL := range urls {
		if len(pages) >= maxOfferURLs {
			break
		}
		u, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || !isAllowedOfferHost(u.Hostname(), allowedDomains) {
			continue
		}
		if strictSSRF {
			if ip := net.ParseIP(u.Hostname()); ip != nil && isBlockedOfferIP(ip) {
				continue
			}
		}
		reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("User-Agent", "RedTeaBill-OfferPreview/1.0")
		req.Header.Set("Accept", "text/html,text/plain;q=0.9")
		resp, err := cli.Do(req)
		if err != nil {
			cancel()
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			body, rErr := io.ReadAll(io.LimitReader(resp.Body, maxOfferBodyBytes))
			_ = resp.Body.Close()
			cancel()
			if rErr == nil && len(body) > 0 {
				title, excerpt := ExtractHTMLText(string(body))
				if excerpt != "" {
					pages = append(pages, FetchedOfferPage{
						URL:     u.String(),
						Title:   title,
						Excerpt: excerpt,
					})
				}
			}
			continue
		}
		_ = resp.Body.Close()
		cancel()
	}
	return pages
}

// FormatOfferPagesContext builds a concise context block from forwarded origin and fetched offer pages.
func FormatOfferPagesContext(forwardOrigin string, pages []FetchedOfferPage) string {
	if strings.TrimSpace(forwardOrigin) == "" && len(pages) == 0 {
		return ""
	}
	var sb strings.Builder
	if strings.TrimSpace(forwardOrigin) != "" {
		fmt.Fprintf(&sb, "[Forwarded from: %s]\n", strings.TrimSpace(forwardOrigin))
	}
	for _, p := range pages {
		fmt.Fprintf(&sb, "\n[Fetched Offer Page: %s]\n", p.URL)
		if p.Title != "" {
			fmt.Fprintf(&sb, "Title: %s\n", p.Title)
		}
		sb.WriteString(p.Excerpt)
		sb.WriteByte('\n')
	}
	return strings.TrimSpace(sb.String())
}
