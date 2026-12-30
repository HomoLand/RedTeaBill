package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

// --- OpenAI ---

type OpenAI struct {
	Client  *http.Client
	BaseURL string
}

func NewOpenAI() *OpenAI {
	return &OpenAI{Client: &http.Client{Timeout: 20 * time.Second}, BaseURL: "https://api.openai.com"}
}

func (o *OpenAI) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "openai", DisplayName: "OpenAI", Category: "ai",
		Description: "Monthly org spend (USD) · Optional budget & Smart Entry key",
		DescZh:      "当月组织消耗（USD） · 可选预付预算与智能录入复用",
		Capabilities: collector.ProviderCapabilities{
			LLMPreset: &collector.LLMPreset{
				Protocol:        "openai",
				BaseURL:         "https://api.openai.com/v1",
				DefaultModel:    "gpt-4o-mini",
				SupportsVision:  true,
				KeyIncompatible: true,
			},
		},
		Fields: []collector.FieldSchema{
			{Key: "admin_api_key", Label: "Admin API Key", LabelZh: "Admin API Key", Type: "password", Required: true, Secret: true, Placeholder: "sk-admin-...", Help: "Required for /v1/organization/costs billing read.", HelpZh: "用于读取 /v1/organization/costs 账单消耗。", Section: "auth", FullWidth: true},
			{Key: "credit_budget", Label: "Prepaid Credit Budget (USD, Optional)", LabelZh: "预充额度预算 (USD，可选)", Type: "number", Default: 0, Help: "If > 0, remaining balance = budget - MTD cost.", HelpZh: "大于 0 时自动计算剩余预算；为 0 时仅展示本月用量。", Section: "options"},
			{Key: "api_key", Label: "Standard API Key (Optional, for Smart Entry)", LabelZh: "标准 API Key（可选，用于 AI 智能录入复用）", Type: "password", Secret: true, Placeholder: "sk-proj-...", Section: "options"},
			{Key: "base_url", Label: "Base URL", LabelZh: "接口 Base URL", Type: "text", Default: "https://api.openai.com", Section: "advanced", FullWidth: true},
		},
	}
}

func (o *OpenAI) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	adminKey := strings.TrimSpace(secrets["admin_api_key"])
	if adminKey == "" {
		return nil, fmt.Errorf("openai admin_api_key is required")
	}
	base := strings.TrimRight(collector.CfgString(cfg, "base_url", o.BaseURL), "/")
	if base == "" {
		base = "https://api.openai.com"
	}
	if err := notify.ValidateHTTPURL(base); err != nil {
		return nil, fmt.Errorf("invalid openai base_url: %w", err)
	}
	budget := collector.CfgFloat(cfg, "credit_budget", 0)
	if math.IsNaN(budget) || math.IsInf(budget, 0) {
		budget = 0
	}
	now := time.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Unix()

	var mtdCost float64
	page := ""
	for i := 0; i < 10; i++ {
		q := url.Values{}
		q.Set("start_time", strconv.FormatInt(monthStart, 10))
		q.Set("bucket_width", "1d")
		q.Set("limit", "31")
		if page != "" {
			q.Set("page", page)
		}
		endpoint := base + "/v1/organization/costs?" + q.Encode()
		raw, err := authGet(ctx, o.Client, endpoint, "Authorization", "Bearer "+adminKey, adminKey)
		if err != nil {
			return nil, fmt.Errorf("openai organization costs: %w", err)
		}
		var resp struct {
			Data []struct {
				Results []struct {
					Amount struct {
						Value    float64 `json:"value"`
						Currency string  `json:"currency"`
					} `json:"amount"`
				} `json:"results"`
			} `json:"data"`
			HasMore  bool   `json:"has_more"`
			NextPage string `json:"next_page"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, err
		}
		for _, bucket := range resp.Data {
			for _, item := range bucket.Results {
				mtdCost += item.Amount.Value
			}
		}
		if !resp.HasMore || resp.NextPage == "" || resp.NextPage == page {
			break
		}
		page = resp.NextPage
	}

	mtdCost = math.Round(mtdCost*10000) / 10000
	rem := 0.0
	if budget > 0 {
		rem = math.Max(0, math.Round((budget-mtdCost)*10000)/10000)
	}
	return &collector.CollectResult{
		Category: "ai",
		Summary:  fmt.Sprintf("OpenAI MTD %.2f USD", mtdCost),
		AI: &collector.AICreditResult{
			RemainingBalance: rem,
			TotalUsage:       mtdCost,
			Currency:         "USD",
			Extra: map[string]any{
				"usage_only":    budget <= 0,
				"mtd_cost":      mtdCost,
				"credit_budget": budget,
			},
		},
	}, nil
}

// --- OpenRouter ---

type OpenRouter struct {
	Client  *http.Client
	BaseURL string
}

func NewOpenRouter() *OpenRouter {
	return &OpenRouter{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://openrouter.ai"}
}

func (o *OpenRouter) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "openrouter", DisplayName: "OpenRouter", Category: "ai",
		Description: "Remaining credits & cumulative usage (USD)",
		DescZh:      "剩余额度与累计消耗（USD）",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: true,
			LLMPreset: &collector.LLMPreset{
				Protocol:       "openai",
				BaseURL:        "https://openrouter.ai/api/v1",
				DefaultModel:   "openai/gpt-4o-mini",
				SupportsVision: true,
			},
		},
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
		},
	}
}

func (o *OpenRouter) Collect(ctx context.Context, _ map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	key := strings.TrimSpace(secrets["api_key"])
	if key == "" {
		return nil, fmt.Errorf("openrouter api_key is required")
	}
	raw, err := authGet(ctx, o.Client, strings.TrimRight(o.BaseURL, "/")+"/api/v1/credits", "Authorization", "Bearer "+key, key)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			TotalCredits float64 `json:"total_credits"`
			TotalUsage   float64 `json:"total_usage"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	rem := math.Round((resp.Data.TotalCredits-resp.Data.TotalUsage)*10000) / 10000
	return &collector.CollectResult{
		Category: "ai",
		Summary:  fmt.Sprintf("OpenRouter balance %.2f USD (used %.2f)", rem, resp.Data.TotalUsage),
		AI: &collector.AICreditResult{
			RemainingBalance: rem,
			TotalUsage:       resp.Data.TotalUsage,
			Currency:         "USD",
			Extra:            map[string]any{"total_credits": resp.Data.TotalCredits},
		},
	}, nil
}

// --- DeepSeek ---

type DeepSeek struct {
	Client  *http.Client
	BaseURL string
}

func NewDeepSeek() *DeepSeek {
	return &DeepSeek{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://api.deepseek.com"}
}

func (d *DeepSeek) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "deepseek", DisplayName: "DeepSeek", Category: "ai",
		Description: "API account balance",
		DescZh:      "API 账户可用余额",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: true,
			LLMPreset: &collector.LLMPreset{
				Protocol:       "openai",
				BaseURL:        "https://api.deepseek.com/v1",
				DefaultModel:   "deepseek-chat",
				SupportsVision: false,
			},
		},
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
		},
	}
}

func (d *DeepSeek) Collect(ctx context.Context, _ map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	key := strings.TrimSpace(secrets["api_key"])
	if key == "" {
		return nil, fmt.Errorf("deepseek api_key is required")
	}
	raw, err := authGet(ctx, d.Client, strings.TrimRight(d.BaseURL, "/")+"/user/balance", "Authorization", "Bearer "+key, key)
	if err != nil {
		return nil, err
	}
	var resp struct {
		IsAvailable  bool `json:"is_available"`
		BalanceInfos []struct {
			Currency     string `json:"currency"`
			TotalBalance string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	currency := "CNY"
	var total float64
	if len(resp.BalanceInfos) > 0 {
		bi := resp.BalanceInfos[0]
		if bi.Currency != "" {
			currency = bi.Currency
		}
		total, _ = strconv.ParseFloat(bi.TotalBalance, 64)
	}
	return &collector.CollectResult{
		Category: "ai",
		Summary:  fmt.Sprintf("DeepSeek balance %.2f %s", total, currency),
		AI: &collector.AICreditResult{
			RemainingBalance: total,
			Currency:         currency,
			Extra:            map[string]any{"is_available": resp.IsAvailable},
		},
	}, nil
}

// --- SiliconFlow ---

type SiliconFlow struct {
	Client  *http.Client
	BaseURL string
}

func NewSiliconFlow() *SiliconFlow {
	return &SiliconFlow{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://api.siliconflow.cn"}
}

func (s *SiliconFlow) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "siliconflow", DisplayName: "SiliconFlow", DisplayNameZh: "硅基流动", Category: "ai",
		Description: "API account balance (CNY)",
		DescZh:      "API 账户可用余额（CNY）",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: true,
			LLMPreset: &collector.LLMPreset{
				Protocol:       "openai",
				BaseURL:        "https://api.siliconflow.cn/v1",
				DefaultModel:   "Qwen/Qwen2.5-7B-Instruct",
				SupportsVision: false,
			},
		},
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
		},
	}
}

func (s *SiliconFlow) Collect(ctx context.Context, _ map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	key := strings.TrimSpace(secrets["api_key"])
	if key == "" {
		return nil, fmt.Errorf("siliconflow api_key is required")
	}
	raw, err := authGet(ctx, s.Client, strings.TrimRight(s.BaseURL, "/")+"/v1/user/info", "Authorization", "Bearer "+key, key)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			TotalBalance  string `json:"totalBalance"`
			Balance       string `json:"balance"`
			ChargeBalance string `json:"chargeBalance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	valStr := resp.Data.TotalBalance
	if valStr == "" {
		valStr = resp.Data.Balance
	}
	bal, _ := strconv.ParseFloat(valStr, 64)
	return &collector.CollectResult{
		Category: "ai",
		Summary:  fmt.Sprintf("SiliconFlow balance %.2f CNY", bal),
		AI:       &collector.AICreditResult{RemainingBalance: bal, Currency: "CNY"},
	}, nil
}

// --- Moonshot (Kimi) ---

type Moonshot struct {
	Client  *http.Client
	BaseURL string
}

func NewMoonshot() *Moonshot {
	return &Moonshot{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://api.moonshot.cn"}
}

func (m *Moonshot) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "moonshot", DisplayName: "Moonshot / Kimi", Category: "ai",
		Description: "Available cash & voucher balance (CNY)",
		DescZh:      "现金与代金券可用余额（CNY）",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: true,
			LLMPreset: &collector.LLMPreset{
				Protocol:       "openai",
				BaseURL:        "https://api.moonshot.cn/v1",
				DefaultModel:   "moonshot-v1-8k",
				SupportsVision: false,
			},
		},
		Fields: []collector.FieldSchema{
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
		},
	}
}

func (m *Moonshot) Collect(ctx context.Context, _ map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	key := strings.TrimSpace(secrets["api_key"])
	if key == "" {
		return nil, fmt.Errorf("moonshot api_key is required")
	}
	raw, err := authGet(ctx, m.Client, strings.TrimRight(m.BaseURL, "/")+"/v1/users/me/balance", "Authorization", "Bearer "+key, key)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			AvailableBalance float64 `json:"available_balance"`
			VoucherBalance   float64 `json:"voucher_balance"`
			CashBalance      float64 `json:"cash_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return &collector.CollectResult{
		Category: "ai",
		Summary:  fmt.Sprintf("Moonshot balance %.2f CNY", resp.Data.AvailableBalance),
		AI: &collector.AICreditResult{
			RemainingBalance: resp.Data.AvailableBalance,
			Currency:         "CNY",
			Extra:            map[string]any{"voucher": resp.Data.VoucherBalance, "cash": resp.Data.CashBalance},
		},
	}, nil
}

// --- Custom AI Platform (extensible) ---

type CustomAI struct {
	Client *http.Client
}

func NewCustomAI() *CustomAI {
	return &CustomAI{Client: &http.Client{Timeout: 15 * time.Second}}
}

func (c *CustomAI) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider: "custom_ai", DisplayName: "Custom AI", DisplayNameZh: "自定义模型", Category: "ai",
		Description: "Custom balance URL, auth header & JSON dot-path",
		DescZh:      "自定义余额 URL、鉴权头与 JSON 字段路径",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: true,
		},
		Fields: []collector.FieldSchema{
			{Key: "endpoint_url", Label: "Balance API URL", LabelZh: "余额接口 URL", Type: "text", Required: true, Placeholder: "https://api.example.com/v1/balance", Section: "auth"},
			{Key: "api_key", Label: "API Key / Token", LabelZh: "API Key / Token", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "balance_path", Label: "Balance JSON Path", LabelZh: "余额 JSON 路径", Type: "text", Default: "data.balance", Placeholder: "data.available_balance", Section: "options"},
			{Key: "usage_path", Label: "Usage JSON Path", LabelZh: "已用 JSON 路径", Type: "text", Placeholder: "data.used_quota", Section: "options"},
			{Key: "scale_divisor", Label: "Quota Scale Divisor", LabelZh: "换算除数", Type: "number", Default: 1, Placeholder: "500000", Section: "options"},
			{Key: "usage_only", Label: "Usage Only (No Balance)", LabelZh: "仅上报用量（无余额）", Type: "bool", Default: false, Section: "options"},
			{Key: "currency", Label: "Currency", LabelZh: "币种", Type: "text", Default: "USD", Section: "options"},
			{Key: "auth_header", Label: "Auth Header Name", LabelZh: "鉴权 Header 名称", Type: "text", Default: "Authorization", Section: "advanced"},
			{Key: "auth_prefix", Label: "Auth Value Prefix", LabelZh: "鉴权值前缀", Type: "text", Default: "Bearer ", Section: "advanced"},
		},
	}
}

func (c *CustomAI) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	urlStr := collector.CfgString(cfg, "endpoint_url", "")
	hdr := collector.CfgString(cfg, "auth_header", "Authorization")
	if strings.ContainsAny(hdr, "\r\n: \t") {
		return nil, fmt.Errorf("invalid custom_ai auth_header")
	}
	prefix := ""
	if rawPrefix, exists := cfg["auth_prefix"]; exists && rawPrefix != nil {
		prefix = fmt.Sprint(rawPrefix)
	} else if strings.EqualFold(hdr, "Authorization") {
		prefix = "Bearer "
	}
	if strings.ContainsAny(prefix, "\r\n") {
		return nil, fmt.Errorf("invalid custom_ai auth_prefix")
	}
	usageOnly := collector.CfgBool(cfg, "usage_only", false)
	path := strings.TrimSpace(collector.CfgString(cfg, "balance_path", "data.balance"))
	if rawBalPath, hasExplicit := cfg["balance_path"]; hasExplicit {
		if rawBalPath == nil || strings.TrimSpace(fmt.Sprint(rawBalPath)) == "" {
			path = ""
		}
	} else if usageOnly {
		path = ""
	}
	usagePath := strings.TrimSpace(collector.CfgString(cfg, "usage_path", ""))
	divisor := collector.CfgFloat(cfg, "scale_divisor", 1)
	if math.IsNaN(divisor) || math.IsInf(divisor, 0) || divisor <= 0 {
		divisor = 1
	}
	if path == "" && usagePath == "" {
		return nil, fmt.Errorf("custom_ai balance_path or usage_path is required")
	}
	cur := strings.ToUpper(collector.CfgString(cfg, "currency", "USD"))
	key := strings.TrimSpace(secrets["api_key"])
	if urlStr == "" || key == "" {
		return nil, fmt.Errorf("endpoint_url and api_key are required")
	}
	if strings.ContainsAny(key, "\r\n") {
		return nil, fmt.Errorf("invalid custom_ai api_key")
	}
	if err := notify.ValidateHTTPURL(urlStr); err != nil {
		return nil, fmt.Errorf("invalid custom_ai endpoint_url: %w", err)
	}
	raw, err := authGet(ctx, c.Client, urlStr, hdr, prefix+key, key)
	if err != nil {
		return nil, err
	}
	var obj any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	var balVal, usageVal float64
	if path != "" {
		v, err := extractDotPath(obj, path)
		if err != nil {
			if !usageOnly {
				return nil, err
			}
		} else {
			balVal = v / divisor
		}
	}
	if usagePath != "" {
		v, err := extractDotPath(obj, usagePath)
		if err != nil {
			return nil, err
		}
		usageVal = v / divisor
	}
	aiRes := &collector.AICreditResult{
		RemainingBalance: balVal,
		TotalUsage:       usageVal,
		Currency:         cur,
	}
	summary := fmt.Sprintf("Custom AI balance %.2f %s", balVal, cur)
	if usageOnly {
		aiRes.Extra = map[string]any{"usage_only": true}
		summary = fmt.Sprintf("Custom AI usage %.2f %s", usageVal, cur)
	}
	return &collector.CollectResult{
		Category: "ai",
		Summary:  summary,
		AI:       aiRes,
	}, nil
}

func extractDotPath(root any, path string) (float64, error) {
	cur := root
	for _, seg := range strings.Split(path, ".") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return 0, fmt.Errorf("path %q segment %q not an object", path, seg)
		}
		next, ok := m[seg]
		if !ok {
			return 0, fmt.Errorf("path %q segment %q missing", path, seg)
		}
		cur = next
	}
	switch v := cur.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("value at %q is not finite", path)
		}
		return v, nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, err
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, fmt.Errorf("value at %q is not finite", path)
		}
		return f, nil
	default:
		return 0, fmt.Errorf("value at %q is not numeric: %v", path, cur)
	}
}

func authGet(ctx context.Context, client *http.Client, targetURL, hdrName, hdrVal, secret string) ([]byte, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), secret, hdrVal))
	}
	if hdrName != "" && hdrVal != "" {
		req.Header.Set(hdrName, hdrVal)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), secret, hdrVal))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), secret, hdrVal), 300))
	}
	return raw, nil
}
