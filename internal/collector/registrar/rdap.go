package registrar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

var safeDomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$`)

// FallbackRDAPServers maps common TLDs to their authoritative RDAP servers.
var FallbackRDAPServers = map[string]string{
	"com": "https://rdap.verisign.com/com/v1",
	"net": "https://rdap.verisign.com/net/v1",
	"org": "https://rdap.publicinterestregistry.org/rdap",
	"io":  "https://rdap.identitydigital.services/rdap",
	"dev": "https://rdap.nic.google",
	"app": "https://rdap.nic.google",
	"me":  "https://rdap.identitydigital.services/rdap",
	"xyz": "https://rdap.centralnic.com/xyz",
	"cc":  "https://cc-rdap.verisign.com/cc/v1",
	"tv":  "https://rdap.nic.tv",
	"cn":  "https://rdap.cnnic.cn",
}

// RDAP implements zero-API-key RFC 7480 domain expiry and registrar lookups.
type RDAP struct {
	Client       *http.Client
	BootstrapURL string
	mu           sync.RWMutex
	tldServers   map[string]string
	loadedAt     time.Time
}

func NewRDAP() *RDAP {
	m := make(map[string]string, len(FallbackRDAPServers))
	for k, v := range FallbackRDAPServers {
		m[k] = v
	}
	return &RDAP{
		Client:       &http.Client{Timeout: 15 * time.Second},
		BootstrapURL: "https://data.iana.org/rdap/dns.json",
		tldServers:   m,
	}
}

func (r *RDAP) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "rdap",
		DisplayName: "RDAP",
		Category:    "rdap",
		Description: "Zero-key domain expiry & registrar lookup for any TLD",
		DescZh:      "免密钥查询任意注册商域名到期日与注册商",
		Capabilities: collector.ProviderCapabilities{
			SupportsDomains: true,
		},
		Fields: []collector.FieldSchema{
			{Key: "domains", Label: "Domains (comma or newline separated)", LabelZh: "域名列表（逗号或换行分隔）", Type: "textarea", Required: true, Placeholder: "example.com\nhomelab.dev", Section: "auth", FullWidth: true},
			{Key: "sync_subscriptions", Label: "Sync to Subscriptions", LabelZh: "自动同步到订阅计划", Type: "bool", Default: true, Help: "Creates domain subscription entries with expiry date (enter renewal price manually).", HelpZh: "自动同步域名为订阅记录并带入到期日（续费价格需手动补充）。", Section: "options", FullWidth: true},
		},
	}
}

func (r *RDAP) Collect(ctx context.Context, cfg map[string]any, _ map[string]string) (*collector.CollectResult, error) {
	rawList := collector.CfgString(cfg, "domains", "")
	domains := splitDomains(rawList)
	if len(domains) == 0 {
		return nil, fmt.Errorf("at least one domain is required")
	}
	var results []collector.DomainItem
	var warnings []string
	for _, d := range domains {
		item, err := r.Lookup(ctx, d)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", d, err))
			continue
		}
		results = append(results, *item)
	}
	if len(results) == 0 && len(warnings) > 0 {
		return nil, fmt.Errorf("all RDAP lookups failed: %s", strings.Join(warnings, "; "))
	}
	return &collector.CollectResult{
		Category: "rdap",
		Summary:  fmt.Sprintf("RDAP checked %d/%d domains", len(results), len(domains)),
		Domains:  results,
		Warnings: warnings,
	}, nil
}

// Lookup resolves a single domain via IANA RDAP bootstrap and parses RFC 7480 JSON.
func (r *RDAP) Lookup(ctx context.Context, domain string) (*collector.DomainItem, error) {
	d := strings.ToLower(strings.TrimSpace(domain))
	if !safeDomainRe.MatchString(d) {
		return nil, fmt.Errorf("invalid domain %q", domain)
	}
	parts := strings.Split(d, ".")
	tld := parts[len(parts)-1]
	server := r.serverForTLD(ctx, tld)
	if server == "" {
		server = "https://rdap.org"
	}
	if err := notify.ValidateHTTPURL(server); err != nil {
		return nil, fmt.Errorf("invalid rdap server %q: %w", server, err)
	}
	endpoint := strings.TrimRight(server, "/") + "/domain/" + url.PathEscape(d)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	resp, err := r.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, server)
	}
	return ParseRDAPJSON(d, raw)
}

// ParseRDAPJSON extracts expiration date, registrar name, and status codes.
func ParseRDAPJSON(domain string, raw []byte) (*collector.DomainItem, error) {
	var doc struct {
		LDHName string   `json:"ldhName"`
		Status  []string `json:"status"`
		Events  []struct {
			EventAction string `json:"eventAction"`
			EventDate   string `json:"eventDate"`
		} `json:"events"`
		Entities []struct {
			Roles      []string `json:"roles"`
			VCardArray []any    `json:"vcardArray"`
		} `json:"entities"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse rdap json: %w", err)
	}
	item := &collector.DomainItem{
		Domain: strings.ToLower(domain),
		Status: doc.Status,
	}
	for _, ev := range doc.Events {
		if strings.EqualFold(ev.EventAction, "expiration") {
			item.ExpiresAt = ev.EventDate
			break
		}
	}
	for _, ent := range doc.Entities {
		isReg := false
		for _, role := range ent.Roles {
			if strings.EqualFold(role, "registrar") {
				isReg = true
				break
			}
		}
		if !isReg {
			continue
		}
		if fn := extractVCardFN(ent.VCardArray); fn != "" {
			item.Registrar = fn
			break
		}
	}
	return item, nil
}

func extractVCardFN(vcard []any) string {
	if len(vcard) < 2 {
		return ""
	}
	props, ok := vcard[1].([]any)
	if !ok {
		return ""
	}
	for _, p := range props {
		arr, ok := p.([]any)
		if !ok || len(arr) < 4 {
			continue
		}
		if fmt.Sprint(arr[0]) == "fn" {
			return strings.TrimSpace(fmt.Sprint(arr[3]))
		}
	}
	return ""
}

func (r *RDAP) serverForTLD(ctx context.Context, tld string) string {
	r.mu.RLock()
	needLoad := time.Since(r.loadedAt) > 24*time.Hour
	srv := r.tldServers[tld]
	r.mu.RUnlock()

	if needLoad && r.BootstrapURL != "" {
		r.loadBootstrap(ctx)
		r.mu.RLock()
		srv = r.tldServers[tld]
		r.mu.RUnlock()
	}
	return srv
}

func (r *RDAP) loadBootstrap(ctx context.Context) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.BootstrapURL, nil)
	if err != nil {
		return
	}
	resp, err := r.httpClient().Do(req)
	if err != nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return
	}
	var bs struct {
		Services [][][]string `json:"services"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&bs) != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, svc := range bs.Services {
		if len(svc) < 2 || len(svc[1]) == 0 {
			continue
		}
		srvURL := strings.TrimSpace(svc[1][0])
		if err := notify.ValidateHTTPURL(srvURL); err != nil {
			continue
		}
		for _, tld := range svc[0] {
			r.tldServers[strings.ToLower(tld)] = srvURL
		}
	}
	r.loadedAt = time.Now()
}

func (r *RDAP) httpClient() *http.Client {
	if r.Client != nil {
		return r.Client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func splitDomains(raw string) []string {
	repl := strings.NewReplacer("\r\n", ",", "\n", ",", ";", ",", " ", ",")
	parts := strings.Split(repl.Replace(raw), ",")
	var out []string
	seen := map[string]bool{}
	for _, p := range parts {
		d := strings.ToLower(strings.TrimSpace(p))
		if d == "" || !safeDomainRe.MatchString(d) || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}
