package registrar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
)

// --- Spaceship ---

type Spaceship struct {
	Client  *http.Client
	BaseURL string
}

func NewSpaceship() *Spaceship {
	return &Spaceship{Client: &http.Client{Timeout: 20 * time.Second}, BaseURL: "https://spaceship.dev"}
}

func (s *Spaceship) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "spaceship",
		DisplayName: "Spaceship",
		Category:    "registrar",
		Description: "Syncs domain list, auto-renew status & expiry dates",
		DescZh:      "自动同步域名列表、续费状态与到期日",
		Capabilities: collector.ProviderCapabilities{
			SupportsDomains:       true,
			DomainAutoRenew:       true,
			DefaultDomainCurrency: "USD",
		},
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "api_secret", Label: "API Secret", LabelZh: "API Secret", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "sync_subscriptions", Label: "Sync to Subscriptions", LabelZh: "自动同步到订阅计划", Type: "bool", Default: true, Help: "Creates domain subscription entries with expiry & auto-renew (enter renewal price manually).", HelpZh: "自动同步域名为订阅记录并带入到期日与自动续费状态（续费价格需手动补充）。", Section: "options", FullWidth: true},
		},
	}
}

func (s *Spaceship) Collect(ctx context.Context, _ map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	key := strings.TrimSpace(secrets["api_key"])
	sec := strings.TrimSpace(secrets["api_secret"])
	if key == "" || sec == "" {
		return nil, fmt.Errorf("spaceship api_key and api_secret are required")
	}
	var domains []collector.DomainItem
	const pageSize = 100
	for page := 0; page < 10; page++ {
		u := fmt.Sprintf("%s/api/v1/domains?take=%d&skip=%d", strings.TrimRight(s.BaseURL, "/"), pageSize, page*pageSize)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-API-Key", key)
		req.Header.Set("X-API-Secret", sec)
		resp, err := s.httpClient().Do(req)
		if err != nil {
			return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), key, sec))
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("spaceship HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), key, sec), 300))
		}
		var parsed struct {
			Total int `json:"total"`
			Items []struct {
				Name            string `json:"name"`
				ExpirationDate  string `json:"expirationDate"`
				AutoRenew       bool   `json:"autoRenew"`
				LifecycleStatus string `json:"lifecycleStatus"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, err
		}
		if len(parsed.Items) == 0 {
			break
		}
		for _, it := range parsed.Items {
			domains = append(domains, collector.DomainItem{
				Domain:    strings.ToLower(it.Name),
				Registrar: "spaceship",
				ExpiresAt: it.ExpirationDate,
				AutoRenew: it.AutoRenew,
				Status:    nonEmptySlice(it.LifecycleStatus),
			})
		}
		if len(parsed.Items) < pageSize || (parsed.Total > 0 && len(domains) >= parsed.Total) {
			break
		}
	}
	return &collector.CollectResult{
		Category: "registrar",
		Summary:  fmt.Sprintf("Spaceship: %d domains", len(domains)),
		Domains:  domains,
	}, nil
}

func (s *Spaceship) httpClient() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// --- Dynadot ---

type Dynadot struct {
	Client  *http.Client
	BaseURL string
}

func NewDynadot() *Dynadot {
	return &Dynadot{Client: &http.Client{Timeout: 20 * time.Second}, BaseURL: "https://api.dynadot.com"}
}

func (d *Dynadot) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "dynadot",
		DisplayName: "Dynadot",
		Category:    "registrar",
		Description: "Syncs domain list & expiration timestamps",
		DescZh:      "自动同步域名列表与到期时间",
		Capabilities: collector.ProviderCapabilities{
			SupportsDomains:       true,
			DomainAutoRenew:       true,
			DefaultDomainCurrency: "USD",
		},
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
			{Key: "sync_subscriptions", Label: "Sync to Subscriptions", LabelZh: "自动同步到订阅计划", Type: "bool", Default: true, Help: "Creates domain subscription entries with expiry & auto-renew (enter renewal price manually).", HelpZh: "自动同步域名为订阅记录并带入到期日与自动续费状态（续费价格需手动补充）。", Section: "options", FullWidth: true},
		},
	}
}

func (d *Dynadot) Collect(ctx context.Context, _ map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	key := strings.TrimSpace(secrets["api_key"])
	if key == "" {
		return nil, fmt.Errorf("dynadot api_key is required")
	}
	u := strings.TrimRight(d.BaseURL, "/") + "/api3.json?key=" + url.QueryEscape(key) + "&command=list_domain"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), key))
	}
	resp, err := d.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), key))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("dynadot HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), key), 300))
	}
	var parsed struct {
		ListDomainInfoResponse struct {
			ResponseCode string `json:"ResponseCode"`
			Error        string `json:"Error"`
			MainDomains  []struct {
				Name       string `json:"Name"`
				Expiration any    `json:"Expiration"`
				RenewOption string `json:"RenewOption"`
			} `json:"MainDomains"`
		} `json:"ListDomainInfoResponse"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if parsed.ListDomainInfoResponse.Error != "" {
		return nil, fmt.Errorf("dynadot error: %s", collector.Truncate(collector.RedactSecrets(parsed.ListDomainInfoResponse.Error, key), 300))
	}
	var domains []collector.DomainItem
	for _, it := range parsed.ListDomainInfoResponse.MainDomains {
		exp := parseDynadotExpiry(it.Expiration)
		domains = append(domains, collector.DomainItem{
			Domain:    strings.ToLower(it.Name),
			Registrar: "dynadot",
			ExpiresAt: exp,
			AutoRenew: strings.Contains(strings.ToLower(it.RenewOption), "auto"),
		})
	}
	return &collector.CollectResult{
		Category: "registrar",
		Summary:  fmt.Sprintf("Dynadot: %d domains", len(domains)),
		Domains:  domains,
	}, nil
}

func parseDynadotExpiry(v any) string {
	switch x := v.(type) {
	case float64:
		if x > 1e12 {
			return time.UnixMilli(int64(x)).UTC().Format(time.RFC3339)
		}
		if x > 0 {
			return time.Unix(int64(x), 0).UTC().Format(time.RFC3339)
		}
	case string:
		return x
	}
	return ""
}

func (d *Dynadot) httpClient() *http.Client {
	if d.Client != nil {
		return d.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// --- Sav ---

type Sav struct {
	Client  *http.Client
	BaseURL string
}

func NewSav() *Sav {
	return &Sav{Client: &http.Client{Timeout: 20 * time.Second}, BaseURL: "https://domain.api.sav.com"}
}

func (s *Sav) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "sav",
		DisplayName: "Sav",
		Category:    "registrar",
		Description: "Syncs active domains, expiry, auto-renew & TLD renewal pricing",
		DescZh:      "自动同步在用域名、到期日、自动续费状态及 TLD 续费价",
		Capabilities: collector.ProviderCapabilities{
			SupportsDomains:       true,
			DomainAutoRenew:       true,
			DefaultDomainCurrency: "USD",
		},
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Help: "Generate your API key and add this server's public IP under Sav Settings → API Access (Allowed IPs; an empty allow-list blocks access).", HelpZh: "在 Sav 后台「Settings → API Access」自助生成 API Key，并将出口 IP 加入 Allowed IPs 白名单（白名单为空会拦截请求）。", Section: "auth", FullWidth: true},
			{Key: "sync_subscriptions", Label: "Sync to Subscriptions", LabelZh: "自动同步到订阅计划", Type: "bool", Default: true, Help: "Creates annual domain subscriptions with expiry, auto-renew, and TLD retail renewal price (USD).", HelpZh: "自动同步域名为年付订阅记录，带入到期日、自动续费状态及 TLD 续费价（USD）。", Section: "options", FullWidth: true},
		},
	}
}

func (s *Sav) Collect(ctx context.Context, _ map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	key := strings.TrimSpace(secrets["api_key"])
	if key == "" {
		return nil, fmt.Errorf("sav api_key is required")
	}
	rawActive, err := s.savGet(ctx, "get_active_domains_in_account", key)
	if err != nil {
		return nil, err
	}
	var active struct {
		DomainCount int `json:"domain_count"`
		Domains     []struct {
			DomainID         string `json:"domain_id"`
			DomainName       string `json:"domain_name"`
			TLD              string `json:"tld"`
			InternalStatus   string `json:"internal_status"`
			AutoRenewEnabled string `json:"auto_renew_enabled"`
			DateExpiration   string `json:"date_expiration"`
		} `json:"domains"`
	}
	if err := json.Unmarshal(rawActive, &active); err != nil {
		return nil, fmt.Errorf("parse sav active domains: %w", err)
	}

	var warnings []string
	pricing := map[string]float64{}
	if len(active.Domains) > 0 {
		rawPrice, err := s.savGet(ctx, "get_domain_pricing", key)
		if err != nil {
			warnings = append(warnings, "pricing: "+err.Error())
		} else {
			var priceMap map[string]struct {
				RenewalRetailAmountUSD *string `json:"renewal_retail_amount_usd"`
			}
			if err := json.Unmarshal(rawPrice, &priceMap); err != nil {
				warnings = append(warnings, "pricing: "+err.Error())
			} else {
				for tld, entry := range priceMap {
					if entry.RenewalRetailAmountUSD == nil {
						continue
					}
					if p, err := strconv.ParseFloat(strings.TrimSpace(*entry.RenewalRetailAmountUSD), 64); err == nil && p > 0 {
						pricing[strings.ToLower(strings.TrimSpace(tld))] = p
					}
				}
			}
		}
	}

	domains := make([]collector.DomainItem, 0, len(active.Domains))
	for _, it := range active.Domains {
		name := strings.ToLower(strings.TrimSpace(it.DomainName))
		if name == "" {
			continue
		}
		exp := ""
		if sec, err := strconv.ParseInt(strings.TrimSpace(it.DateExpiration), 10, 64); err == nil && sec > 0 {
			exp = time.Unix(sec, 0).UTC().Format(time.RFC3339)
		}
		tld := strings.ToLower(strings.TrimSpace(it.TLD))
		if tld == "" {
			if idx := strings.LastIndexByte(name, '.'); idx >= 0 && idx+1 < len(name) {
				tld = name[idx+1:]
			}
		}
		var renewalPrice float64
		var renewalCur string
		if p, ok := pricing[tld]; ok && p > 0 {
			renewalPrice = p
			renewalCur = "USD"
		}
		domains = append(domains, collector.DomainItem{
			Domain:          name,
			Registrar:       "sav",
			ExpiresAt:       exp,
			AutoRenew:       strings.TrimSpace(it.AutoRenewEnabled) == "1",
			Status:          nonEmptySlice(it.InternalStatus),
			RenewalPrice:    renewalPrice,
			RenewalCurrency: renewalCur,
		})
	}
	return &collector.CollectResult{
		Category: "registrar",
		Summary:  fmt.Sprintf("Sav: %d domains", len(domains)),
		Domains:  domains,
		Warnings: warnings,
	}, nil
}

func (s *Sav) savGet(ctx context.Context, endpoint, apiKey string) (json.RawMessage, error) {
	base := strings.TrimRight(s.BaseURL, "/")
	if base == "" {
		base = "https://domain.api.sav.com"
	}
	u := base + "/domains_api_v1/" + strings.TrimLeft(endpoint, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), apiKey))
	}
	req.Header.Set("APIKEY", apiKey)
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), apiKey))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))

	var env struct {
		AuthSuccess    bool            `json:"auth_success"`
		RequestSuccess bool            `json:"request_success"`
		ErrorMessage   string          `json:"error_message"`
		Response       json.RawMessage `json:"response"`
	}
	decodeErr := json.Unmarshal(raw, &env)
	msg := strings.TrimSpace(env.ErrorMessage)
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	msg = collector.Truncate(collector.RedactSecrets(msg, apiKey), 300)

	if resp.StatusCode == http.StatusTooManyRequests {
		if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
			return nil, fmt.Errorf("sav HTTP 429 (retry after %ss): %s", ra, msg)
		}
		return nil, fmt.Errorf("sav HTTP 429: %s", msg)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("sav HTTP %d: %s", resp.StatusCode, msg)
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("parse sav response: %s", collector.RedactSecrets(decodeErr.Error(), apiKey))
	}
	if !env.AuthSuccess || !env.RequestSuccess {
		return nil, fmt.Errorf("sav error: %s", msg)
	}
	return env.Response, nil
}

func (s *Sav) httpClient() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func nonEmptySlice(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return []string{s}
}
