package azure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

type Collector struct {
	Client       *http.Client
	LoginBaseURL string
	ARMBaseURL   string
}

func New() *Collector {
	return &Collector{Client: &http.Client{Timeout: 25 * time.Second}}
}

func (c *Collector) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "azure",
		DisplayName: "Azure",
		Category:    "cloud",
		Description: "Free Cost Management monthly spend · Global & China (21Vianet)",
		DescZh:      "免费 Cost Management 月度账单 · 支持国际站与中国区（世纪互联）",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: false,
		},
		Fields: []collector.FieldSchema{
			{Key: "tenant_id", Label: "Tenant ID", LabelZh: "租户 ID (Tenant ID)", Type: "text", Required: true, Section: "auth"},
			{Key: "subscription_id", Label: "Subscription ID", LabelZh: "订阅 ID (Subscription ID)", Type: "text", Required: true, Section: "auth"},
			{Key: "client_id", Label: "Client ID", LabelZh: "应用客户端 ID (Client ID)", Type: "text", Required: true, Section: "auth"},
			{Key: "client_secret", Label: "Client Secret", LabelZh: "客户端密钥 (Client Secret)", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "site", Label: "Site", LabelZh: "站点", Type: "select", Default: "global", Section: "auth", FullWidth: true, Options: []collector.Option{
				{Value: "global", Label: "Global (USD)", LabelZh: "国际站 (USD)"},
				{Value: "cn", Label: "China · 21Vianet (CNY)", LabelZh: "中国区 · 世纪互联 (CNY)"},
			}},
		},
	}
}

func (c *Collector) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	tenantID := collector.CfgString(cfg, "tenant_id", "")
	subID := collector.CfgString(cfg, "subscription_id", "")
	clientID := collector.CfgString(cfg, "client_id", "")
	clientSecret := strings.TrimSpace(secrets["client_secret"])
	if tenantID == "" || subID == "" || clientID == "" || clientSecret == "" {
		return nil, fmt.Errorf("azure tenant_id, subscription_id, client_id, and client_secret are required")
	}

	site := strings.ToLower(collector.CfgString(cfg, "site", "global"))
	if site != "cn" {
		site = "global"
	}
	isCN := site == "cn"

	loginBase := c.LoginBaseURL
	if loginBase == "" {
		if isCN {
			loginBase = "https://login.partner.microsoftonline.cn"
		} else {
			loginBase = "https://login.microsoftonline.com"
		}
	}
	armBase := c.ARMBaseURL
	if armBase == "" {
		if isCN {
			armBase = "https://management.chinacloudapi.cn"
		} else {
			armBase = "https://management.azure.com"
		}
	}
	scope := "https://management.azure.com/.default"
	if isCN {
		scope = "https://management.chinacloudapi.cn/.default"
	}

	token, err := c.fetchToken(ctx, strings.TrimRight(loginBase, "/"), tenantID, clientID, clientSecret, scope)
	if err != nil {
		return nil, fmt.Errorf("azure oauth2 token: %w", err)
	}

	queryURL := fmt.Sprintf("%s/subscriptions/%s/providers/Microsoft.CostManagement/query?api-version=2023-11-01",
		strings.TrimRight(armBase, "/"), url.PathEscape(subID))
	body, _ := json.Marshal(map[string]any{
		"type":      "ActualCost",
		"timeframe": "MonthToDate",
		"dataset": map[string]any{
			"granularity": "None",
			"aggregation": map[string]any{
				"totalCost": map[string]string{"name": "Cost", "function": "Sum"},
			},
			"grouping": []map[string]string{
				{"type": "Dimension", "name": "ServiceName"},
			},
		},
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, queryURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), token, clientSecret))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("azure cost query HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), token, clientSecret), 300))
	}

	var parsed struct {
		Properties struct {
			Columns []struct {
				Name string `json:"name"`
			} `json:"columns"`
			Rows [][]any `json:"rows"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}

	costIdx, svcIdx, curIdx := 0, 1, 2
	for i, col := range parsed.Properties.Columns {
		switch strings.ToLower(col.Name) {
		case "cost", "pretaxcost":
			costIdx = i
		case "servicename":
			svcIdx = i
		case "currency":
			curIdx = i
		}
	}

	var total float64
	currency := "USD"
	if isCN {
		currency = "CNY"
	}
	var services []db.CloudServiceCost
	for _, row := range parsed.Properties.Rows {
		if len(row) <= costIdx {
			continue
		}
		amt, _ := row[costIdx].(float64)
		svc := "Unknown"
		if svcIdx < len(row) {
			svc = fmt.Sprint(row[svcIdx])
		}
		cur := currency
		if curIdx < len(row) {
			if s, ok := row[curIdx].(string); ok && s != "" {
				cur = s
				currency = s
			}
		}
		total += amt
		if amt > 0 {
			services = append(services, db.CloudServiceCost{Service: svc, Amount: amt, Currency: cur})
		}
	}
	sort.Slice(services, func(i, j int) bool { return services[i].Amount > services[j].Amount })

	return &collector.CollectResult{
		Category: "cloud",
		Summary:  fmt.Sprintf("Azure (%s) MTD %.2f %s (%d services)", site, total, currency, len(services)),
		Cloud: &collector.CloudResult{
			MTDSpend: total,
			Currency: currency,
			Services: services,
			Extra:    map[string]any{"site": site},
		},
	}, nil
}

func (c *Collector) fetchToken(ctx context.Context, base, tenant, clientID, clientSecret, scope string) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("scope", scope)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/%s/oauth2/v2.0/token", base, url.PathEscape(tenant)), strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("%s", collector.RedactSecrets(err.Error(), clientSecret))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), clientSecret), 300))
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(raw, &tok); err != nil || tok.AccessToken == "" {
		return "", fmt.Errorf("missing access_token")
	}
	return tok.AccessToken, nil
}

func (c *Collector) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 25 * time.Second}
}
