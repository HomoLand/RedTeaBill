package cloudflare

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
	"github.com/HomoLand/RedTeaBill/internal/db"
)

type Collector struct {
	Client  *http.Client
	BaseURL string
}

func New() *Collector {
	return &Collector{
		Client:  &http.Client{Timeout: 25 * time.Second},
		BaseURL: "https://api.cloudflare.com/client/v4",
	}
}

func (c *Collector) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "cloudflare",
		DisplayName: "Cloudflare",
		Category:    "cloud",
		Description: "Paid plan subscriptions · Registrar domain expiry & plan sync",
		DescZh:      "付费套餐订阅账单 · 自动同步 Registrar 域名到期与订阅",
		Capabilities: collector.ProviderCapabilities{
			HasBalance:            false,
			SupportsDomains:       true,
			DomainAutoRenew:       true,
			DefaultDomainCurrency: "USD",
			MTDDedupsSyncedSubs:   true,
		},
		Fields: []collector.FieldSchema{
			{Key: "api_token", Label: "API Token", LabelZh: "API Token", Type: "password", Required: true, Secret: true, Help: "Grant Billing:Read, Zone:Read, and Registrar:Read.", HelpZh: "建议授予 Billing:Read、Zone:Read、Registrar:Read 只读权限；缺少可选权限会自动降级并提示。", Section: "auth"},
			{Key: "account_id", Label: "Account ID", LabelZh: "Account ID", Type: "text", Required: true, Section: "auth"},
		},
	}
}

type cfSubscription struct {
	ID               string  `json:"id"`
	State            string  `json:"state"`
	Price            float64 `json:"price"`
	Currency         string  `json:"currency"`
	Frequency        string  `json:"frequency"`
	CurrentPeriodEnd string  `json:"current_period_end"`
	RatePlan         struct {
		ID         string `json:"id"`
		PublicName string `json:"public_name"`
	} `json:"rate_plan"`
}

func (c *Collector) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	token := strings.TrimSpace(secrets["api_token"])
	accountID := collector.CfgString(cfg, "account_id", "")
	if token == "" {
		return nil, fmt.Errorf("cloudflare api_token is required")
	}
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = "https://api.cloudflare.com/client/v4"
	}

	cloud := &collector.CloudResult{
		Currency: "USD",
		Extra:    map[string]any{"account_id": accountID},
	}
	var domains []collector.DomainItem
	var syncedSubs []collector.SyncedSubscription
	var warnings []string
	seenSubID := map[string]bool{}

	recordSub := func(sub cfSubscription, labelPrefix string) {
		if sub.Price <= 0 {
			return
		}
		if sub.State != "" && !strings.EqualFold(sub.State, "Paid") && !strings.EqualFold(sub.State, "Active") {
			return
		}
		if sub.ID != "" {
			if seenSubID[sub.ID] {
				return
			}
			seenSubID[sub.ID] = true
		}
		cur := strings.ToUpper(strings.TrimSpace(sub.Currency))
		if cur == "" {
			cur = "USD"
		}
		cloud.Currency = cur
		name := strings.TrimSpace(sub.RatePlan.PublicName)
		if name == "" {
			name = strings.TrimSpace(sub.RatePlan.ID)
		}
		if name == "" {
			name = "Cloudflare Plan"
		}
		if labelPrefix != "" {
			name = labelPrefix + " · " + name
		}
		cycle := mapCFFrequency(sub.Frequency)
		monthly := sub.Price
		if cycle == "annual" {
			monthly = sub.Price / 12.0
		} else if cycle == "quarterly" {
			monthly = sub.Price / 3.0
		}
		cloud.MTDSpend += monthly
		cloud.Services = append(cloud.Services, db.CloudServiceCost{
			Service:  name,
			Amount:   monthly,
			Currency: cur,
		})
		extKey := sub.ID
		if extKey == "" {
			extKey = strings.ToLower(strings.ReplaceAll(name, " ", "-"))
		}
		nextDate := ""
		if len(sub.CurrentPeriodEnd) >= 10 {
			nextDate = sub.CurrentPeriodEnd[:10]
		}
		linked := strings.TrimSpace(labelPrefix)
		if linked == "" {
			linked = extKey
		}
		syncedSubs = append(syncedSubs, collector.SyncedSubscription{
			ExternalKey:     "sub:" + extKey,
			Name:            name,
			Category:        "cloud_fixed",
			Vendor:          "cloudflare",
			Currency:        cur,
			Amount:          sub.Price,
			BillingCycle:    cycle,
			NextRenewalDate: nextDate,
			AutoRenew:       true,
			LinkedEntity:    linked,
		})
	}

	// 1. Account subscriptions
	if accountID != "" {
		if raw, err := c.cfGet(ctx, fmt.Sprintf("%s/accounts/%s/subscriptions", base, url.PathEscape(accountID)), token); err == nil {
			var resp struct {
				Result []cfSubscription `json:"result"`
			}
			if json.Unmarshal(raw, &resp) == nil {
				for _, sub := range resp.Result {
					recordSub(sub, "")
				}
			}
		} else {
			warnings = append(warnings, "account_subscriptions: "+err.Error())
		}
	}

	// 2. Zones list + subscription for non-Free zones (paginated)
	for page := 1; page <= 10; page++ {
		zonesURL := fmt.Sprintf("%s/zones?per_page=50", base)
		if page > 1 {
			zonesURL = fmt.Sprintf("%s/zones?per_page=50&page=%d", base, page)
		}
		zonesRaw, err := c.cfGet(ctx, zonesURL, token)
		if err != nil {
			if page == 1 {
				return nil, fmt.Errorf("cloudflare list zones: %w", err)
			}
			warnings = append(warnings, "zones: "+err.Error())
			break
		}
		var zonesResp struct {
			Result []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Plan struct {
					Name string `json:"name"`
				} `json:"plan"`
			} `json:"result"`
			ResultInfo struct {
				TotalPages int `json:"total_pages"`
			} `json:"result_info"`
		}
		if err := json.Unmarshal(zonesRaw, &zonesResp); err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		for _, z := range zonesResp.Result {
			planName := strings.TrimSpace(z.Plan.Name)
			if planName == "" || strings.Contains(strings.ToLower(planName), "free") {
				continue
			}
			raw, err := c.cfGet(ctx, fmt.Sprintf("%s/zones/%s/subscription", base, url.PathEscape(z.ID)), token)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("zone_subscription(%s): %v", z.Name, err))
				continue
			}
			var subResp struct {
				Result cfSubscription `json:"result"`
			}
			if json.Unmarshal(raw, &subResp) == nil {
				recordSub(subResp.Result, z.Name)
			}
		}
		if len(zonesResp.Result) < 50 || (zonesResp.ResultInfo.TotalPages > 0 && page >= zonesResp.ResultInfo.TotalPages) {
			break
		}
	}

	// 3. Registrar domains (paginated)
	if accountID != "" {
		for page := 1; page <= 10; page++ {
			domURL := fmt.Sprintf("%s/accounts/%s/registrar/domains", base, url.PathEscape(accountID))
			if page > 1 {
				domURL = fmt.Sprintf("%s?page=%d", domURL, page)
			}
			raw, err := c.cfGet(ctx, domURL, token)
			if err != nil {
				if page == 1 {
					warnings = append(warnings, "registrar: "+err.Error())
				}
				break
			}
			var dr struct {
				Result []struct {
					Name      string `json:"name"`
					ExpiresAt string `json:"expires_at"`
					AutoRenew bool   `json:"auto_renew"`
				} `json:"result"`
				ResultInfo struct {
					TotalPages int `json:"total_pages"`
				} `json:"result_info"`
			}
			if json.Unmarshal(raw, &dr) != nil {
				break
			}
			for _, d := range dr.Result {
				domains = append(domains, collector.DomainItem{
					Domain:    strings.ToLower(d.Name),
					Registrar: "cloudflare",
					ExpiresAt: d.ExpiresAt,
					AutoRenew: d.AutoRenew,
				})
			}
			if dr.ResultInfo.TotalPages == 0 || page >= dr.ResultInfo.TotalPages || len(dr.Result) == 0 {
				break
			}
		}
	}

	return &collector.CollectResult{
		Category:      "cloud",
		Summary:       fmt.Sprintf("Cloudflare MTD %.2f %s, %d paid plans, %d domains", cloud.MTDSpend, cloud.Currency, len(syncedSubs), len(domains)),
		Cloud:         cloud,
		Domains:       domains,
		Subscriptions: syncedSubs,
		Warnings:      warnings,
	}, nil
}

func mapCFFrequency(freq string) string {
	switch strings.ToLower(strings.TrimSpace(freq)) {
	case "yearly", "annual", "annually":
		return "annual"
	case "quarterly":
		return "quarterly"
	default:
		return "monthly"
	}
}

func (c *Collector) cfGet(ctx context.Context, url, token string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), token))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), token), 300))
	}
	return raw, nil
}

func (c *Collector) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 25 * time.Second}
}
