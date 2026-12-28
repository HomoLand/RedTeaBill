package huawei

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
)

type Collector struct {
	Client   *http.Client
	Endpoint string
}

func New() *Collector {
	return &Collector{Client: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Collector) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "huawei",
		DisplayName:   "Huawei Cloud",
		DisplayNameZh: "华为云 (Huawei Cloud)",
		Category:    "cloud",
		Description: "Balance, vouchers & spend · CN/Intl sites & instances",
		DescZh:      "余额、代金券与月账单 · 支持国内/国际站与实例同步",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: true,
		},
		Fields: []collector.FieldSchema{
			{Key: "access_key", Label: "Access Key (AK)", LabelZh: "Access Key (AK)", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "secret_key", Label: "Secret Key (SK)", LabelZh: "Secret Key (SK)", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "site", Label: "Site", LabelZh: "站点", Type: "select", Default: "cn", Section: "auth", FullWidth: true, Options: []collector.Option{
				{Value: "cn", Label: "China (CNY)", LabelZh: "国内站 (CNY)"},
				{Value: "intl", Label: "International (USD)", LabelZh: "国际站 (USD)"},
			}},
			{Key: "include_credits", Label: "Include Coupons / Credits", LabelZh: "包含代金券 / 赠金", Type: "bool", Default: true, Section: "options"},
			{Key: "sync_instances", Label: "Sync Yearly/Monthly Resources", LabelZh: "自动同步包年包月资源", Type: "bool", Default: true, Section: "options"},
		},
	}
}

func (c *Collector) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	ak := strings.TrimSpace(secrets["access_key"])
	sk := strings.TrimSpace(secrets["secret_key"])
	if ak == "" || sk == "" {
		return nil, fmt.Errorf("huawei access_key and secret_key are required")
	}
	site := strings.ToLower(collector.CfgString(cfg, "site", "cn"))
	base := c.Endpoint
	if base == "" {
		if site == "intl" {
			base = "https://bss-intl.myhuaweicloud.com"
		} else {
			base = "https://bss.myhuaweicloud.com"
		}
	}
	base = strings.TrimRight(base, "/")
	now := time.Now().UTC()

	res := &collector.CloudResult{
		Currency: "CNY",
		Extra:    map[string]any{"site": site},
	}
	if site == "intl" {
		res.Currency = "USD"
	}

	// 1. Account balances
	balRaw, err := c.signedGet(ctx, base+"/v2/accounts/customer-accounts/balances", ak, sk, now)
	if err != nil {
		return nil, fmt.Errorf("huawei balances: %w", err)
	}
	var balResp struct {
		AccountBalances []struct {
			AccountType int     `json:"account_type"`
			Amount      float64 `json:"amount"`
			Currency    string  `json:"currency"`
		} `json:"account_balances"`
		Currency string `json:"currency"`
	}
	if err := json.Unmarshal(balRaw, &balResp); err != nil {
		return nil, err
	}
	if balResp.Currency != "" {
		res.Currency = balResp.Currency
	}
	includeCredits := collector.CfgBool(cfg, "include_credits", true)
	var warnings []string
	var syncedSubs []collector.SyncedSubscription

	for _, b := range balResp.AccountBalances {
		if b.Currency != "" {
			res.Currency = b.Currency
		}
		switch b.AccountType {
		case 1:
			res.CashBalance += b.Amount
		case 5:
			if includeCredits {
				res.CreditBalance += b.Amount
			}
		default:
			if len(balResp.AccountBalances) == 1 {
				res.CashBalance += b.Amount
			}
		}
	}

	// 1b. Optional Active Coupons
	if includeCredits {
		if cpRaw, err := c.signedGet(ctx, base+"/v2/promotions/benefits/coupons?status=1", ak, sk, now); err == nil {
			var cpResp struct {
				UserCoupons []struct {
					Balance float64 `json:"balance"`
				} `json:"user_coupons"`
				QuotaList []struct {
					Balance float64 `json:"balance"`
				} `json:"quota_list"`
			}
			if json.Unmarshal(cpRaw, &cpResp) == nil {
				for _, cp := range cpResp.UserCoupons {
					if cp.Balance > 0 {
						res.CreditBalance += cp.Balance
					}
				}
				for _, q := range cpResp.QuotaList {
					if q.Balance > 0 {
						res.CreditBalance += q.Balance
					}
				}
			}
		} else {
			warnings = append(warnings, "coupons: "+err.Error())
		}
	}
	res.Balance = res.CashBalance + res.CreditBalance

	// 2. Monthly bill summary
	cycle := now.Format("2006-01")
	billURL := fmt.Sprintf("%s/v2/bills/customer-bills/monthly-sum?bill_cycle=%s", base, cycle)
	if billRaw, err := c.signedGet(ctx, billURL, ak, sk, now); err == nil {
		var billResp struct {
			ConsumeAmount float64 `json:"consume_amount"`
			Currency      string  `json:"currency"`
		}
		if json.Unmarshal(billRaw, &billResp) == nil {
			res.MTDSpend = billResp.ConsumeAmount
			if billResp.Currency != "" {
				res.Currency = billResp.Currency
			}
		}
	} else {
		warnings = append(warnings, "monthly_bill: "+err.Error())
	}

	// 3. Optional Subscription Resources Sync
	if collector.CfgBool(cfg, "sync_instances", true) {
		const pageSize = 100
		for page := 0; page < 5; page++ {
			offset := page * pageSize
			body := []byte(fmt.Sprintf(`{"offset":%d,"limit":%d}`, offset, pageSize))
			instRaw, err := c.signedPost(ctx, base+"/v2/orders/subscriptions/resources/query", body, ak, sk, now)
			if err != nil {
				if page == 0 {
					warnings = append(warnings, "instances: "+err.Error())
				}
				break
			}
			var instResp struct {
				TotalCount int `json:"total_count"`
				Data       []struct {
					ResourceID      string `json:"resource_id"`
					ResourceName    string `json:"resource_name"`
					ServiceTypeCode string `json:"service_type_code"`
					ServiceTypeName string `json:"service_type_name"`
					Status          int    `json:"status"`
					ExpiredTime     string `json:"expired_time"`
				} `json:"data"`
			}
			if json.Unmarshal(instRaw, &instResp) != nil {
				break
			}
			for _, d := range instResp.Data {
				if d.ResourceID == "" {
					continue
				}
				if d.Status == 6 || collector.IsExpiredBeyondGrace(d.ExpiredTime, now, 30) {
					continue
				}
				name := d.ResourceName
				if name == "" {
					name = d.ServiceTypeName
				}
				if name == "" {
					name = d.ResourceID
				}
				expDate := ""
				if len(d.ExpiredTime) >= 10 {
					expDate = d.ExpiredTime[:10]
				}
				syncedSubs = append(syncedSubs, collector.SyncedSubscription{
					ExternalKey:     "res:" + d.ResourceID,
					Name:            name,
					Category:        classifyHuaweiCategory(d.ServiceTypeCode, d.ServiceTypeName),
					Vendor:          "huawei",
					Currency:        res.Currency,
					BillingCycle:    "",
					NextRenewalDate: expDate,
					LinkedEntity:    d.ResourceID,
				})
			}
			if len(instResp.Data) < pageSize || (instResp.TotalCount > 0 && offset+len(instResp.Data) >= instResp.TotalCount) {
				break
			}
		}
	}

	return &collector.CollectResult{
		Category:      "cloud",
		Summary:       fmt.Sprintf("Huawei (%s) balance %.2f %s, MTD %.2f %s", site, res.Balance, res.Currency, res.MTDSpend, res.Currency),
		Cloud:         res,
		Subscriptions: syncedSubs,
		Warnings:      warnings,
	}, nil
}

func classifyHuaweiCategory(serviceTypeCode, serviceTypeName string) string {
	code := strings.ToLower(strings.TrimSpace(serviceTypeCode))
	name := strings.ToLower(strings.TrimSpace(serviceTypeName))
	for _, kw := range []string{"ec2", "ecs", "hecs", "flexus", "bms", "云服务器", "云耀"} {
		if strings.Contains(code, kw) || strings.Contains(name, kw) {
			return "vps"
		}
	}
	return "cloud_fixed"
}

func (c *Collector) signedGet(ctx context.Context, rawURL, ak, sk string, now time.Time) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	SignSDKHMAC(req, nil, ak, sk, now)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), ak, sk))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), ak, sk), 300))
	}
	return raw, nil
}

func (c *Collector) signedPost(ctx context.Context, rawURL string, body []byte, ak, sk string, now time.Time) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	SignSDKHMAC(req, body, ak, sk, now)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), ak, sk))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), ak, sk), 300))
	}
	return raw, nil
}

// SignSDKHMAC signs a Huawei Cloud API request using SDK-HMAC-SHA256.
func SignSDKHMAC(req *http.Request, body []byte, ak, sk string, now time.Time) string {
	xDate := now.UTC().Format("20060102T150405Z")
	req.Header.Set("X-Sdk-Date", xDate)
	req.Header.Set("Host", req.URL.Host)

	if body == nil {
		body = []byte{}
	}
	uri := req.URL.EscapedPath()
	if uri == "" {
		uri = "/"
	}
	if !strings.HasSuffix(uri, "/") {
		uri += "/"
	}

	q := req.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var qParts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			qParts = append(qParts, url.QueryEscape(k)+"="+url.QueryEscape(v))
		}
	}

	canonHeaders := fmt.Sprintf("host:%s\nx-sdk-date:%s\n", req.URL.Host, xDate)
	signedHeaders := "host;x-sdk-date"
	payloadHash := sha256Hex(body)

	canonicalReq := strings.Join([]string{
		req.Method,
		uri,
		strings.Join(qParts, "&"),
		canonHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	stringToSign := "SDK-HMAC-SHA256\n" + xDate + "\n" + sha256Hex([]byte(canonicalReq))
	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(stringToSign))
	sig := hex.EncodeToString(mac.Sum(nil))

	req.Header.Set("Authorization", fmt.Sprintf("SDK-HMAC-SHA256 Access=%s, SignedHeaders=%s, Signature=%s", ak, signedHeaders, sig))
	return sig
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (c *Collector) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}
