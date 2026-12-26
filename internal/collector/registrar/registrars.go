package registrar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "api_secret", Label: "API Secret", LabelZh: "API Secret", Type: "password", Required: true, Secret: true, Section: "auth"},
		},
	}
}

func (s *Spaceship) Collect(ctx context.Context, _ map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	key := strings.TrimSpace(secrets["api_key"])
	sec := strings.TrimSpace(secrets["api_secret"])
	if key == "" || sec == "" {
		return nil, fmt.Errorf("spaceship api_key and api_secret are required")
	}
	u := strings.TrimRight(s.BaseURL, "/") + "/api/v1/domains?take=100&skip=0"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-API-Key", key)
	req.Header.Set("X-API-Secret", sec)
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("spaceship HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var parsed struct {
		Items []struct {
			Name           string `json:"name"`
			ExpirationDate string `json:"expirationDate"`
			AutoRenew      bool   `json:"autoRenew"`
			LifecycleStatus string `json:"lifecycleStatus"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	var domains []collector.DomainItem
	for _, it := range parsed.Items {
		domains = append(domains, collector.DomainItem{
			Domain:    strings.ToLower(it.Name),
			Registrar: "Spaceship",
			ExpiresAt: it.ExpirationDate,
			AutoRenew: it.AutoRenew,
			Status:    nonEmptySlice(it.LifecycleStatus),
		})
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
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
		},
	}
}

func redactKey(msg, key string) string {
	if key == "" {
		return msg
	}
	out := strings.ReplaceAll(msg, key, "***")
	return strings.ReplaceAll(out, url.QueryEscape(key), "***")
}

func (d *Dynadot) Collect(ctx context.Context, _ map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	key := strings.TrimSpace(secrets["api_key"])
	if key == "" {
		return nil, fmt.Errorf("dynadot api_key is required")
	}
	u := strings.TrimRight(d.BaseURL, "/") + "/api3.json?key=" + url.QueryEscape(key) + "&command=list_domain"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%s", redactKey(err.Error(), key))
	}
	resp, err := d.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", redactKey(err.Error(), key))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("dynadot HTTP %d: %s", resp.StatusCode, redactKey(string(raw), key))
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
		return nil, fmt.Errorf("dynadot error: %s", parsed.ListDomainInfoResponse.Error)
	}
	var domains []collector.DomainItem
	for _, it := range parsed.ListDomainInfoResponse.MainDomains {
		exp := parseDynadotExpiry(it.Expiration)
		domains = append(domains, collector.DomainItem{
			Domain:    strings.ToLower(it.Name),
			Registrar: "Dynadot",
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

func nonEmptySlice(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return []string{s}
}
