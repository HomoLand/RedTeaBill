package ctyun

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

var cstZone = time.FixedZone("CST", 8*3600)

type Collector struct {
	Client      *http.Client
	ECSEndpoint string // overridable for tests
}

func New() *Collector {
	return &Collector{Client: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Collector) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "ctyun",
		DisplayName:   "CTYun",
		DisplayNameZh: "天翼云 (CTYun)",
		Category:    "cloud",
		Description: "Balance, vouchers & spend · Optional ECS expiry sync",
		DescZh:      "余额、代金券与月账单 · 可选同步云主机到期",
		Fields: []collector.FieldSchema{
			{Key: "access_key", Label: "Access Key (AK)", LabelZh: "Access Key (AK)", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "secret_key", Label: "Secret Key (SK)", LabelZh: "Secret Key (SK)", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "include_credits", Label: "Include Vouchers / Credits", LabelZh: "包含代金券 / 赠金", Type: "bool", Default: true, Section: "options"},
			{Key: "sync_instances", Label: "Sync ECS Expiring Instances", LabelZh: "自动同步云主机到期", Type: "bool", Default: true, Section: "options"},
			{Key: "region_ids", Label: "ECS Region IDs (CSV, Optional)", LabelZh: "云主机地域 ID（逗号分隔，可选）", Type: "text", Placeholder: "bb9fdb42056f11eda1610242ac110002", Section: "options", DependsOn: "sync_instances", FullWidth: true},
			{Key: "billing_endpoint", Label: "Billing Endpoint", LabelZh: "账单 API Endpoint", Type: "text", Default: "https://ctbilling-global.ctapi.ctyun.cn", Section: "advanced", FullWidth: true},
			{Key: "balance_path", Label: "Balance API Path", LabelZh: "余额接口路径", Type: "text", Default: "/v4/billing/query-account-balance", Section: "advanced"},
			{Key: "bill_path", Label: "Bill Summary API Path", LabelZh: "月账单接口路径", Type: "text", Default: "/v4/billing/query-bill-summary", Section: "advanced"},
		},
	}
}

func (c *Collector) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	ak := strings.TrimSpace(secrets["access_key"])
	sk := strings.TrimSpace(secrets["secret_key"])
	if ak == "" || sk == "" {
		return nil, fmt.Errorf("ctyun access_key and secret_key are required")
	}

	billingBase := strings.TrimRight(collector.CfgString(cfg, "billing_endpoint", "https://ctbilling-global.ctapi.ctyun.cn"), "/")
	if err := notify.ValidateHTTPURL(billingBase); err != nil {
		return nil, fmt.Errorf("invalid ctyun billing_endpoint: %w", err)
	}
	balancePath := collector.CfgString(cfg, "balance_path", "/v4/billing/query-account-balance")
	billPath := collector.CfgString(cfg, "bill_path", "/v4/billing/query-bill-summary")
	includeCredits := collector.CfgBool(cfg, "include_credits", true)
	syncInstances := collector.CfgBool(cfg, "sync_instances", true)
	regionCSV := collector.CfgString(cfg, "region_ids", "")
	now := time.Now().UTC()

	res := &collector.CloudResult{
		Currency: "CNY",
		Extra:    map[string]any{},
	}
	var warnings []string
	var syncedSubs []collector.SyncedSubscription

	// 1. Account Balance (required)
	balURL := joinURL(billingBase, balancePath)
	balRaw, err := c.signedRequest(ctx, http.MethodGet, balURL, nil, ak, sk, now)
	if err != nil {
		return nil, fmt.Errorf("ctyun balance: %w", err)
	}
	balObj, err := unwrapReturnObj(balRaw)
	if err != nil {
		return nil, fmt.Errorf("ctyun balance parse: %w", err)
	}
	if cur := firstString(balObj, "currency", "currencyCode"); cur != "" {
		res.Currency = strings.ToUpper(cur)
	}
	cash, hasCash := firstFloat(balObj, "cashBalance", "availableCashBalance", "cashAmount")
	credit, _ := firstFloat(balObj, "voucherBalance", "couponBalance", "creditBalance", "giftBalance", "availableCouponAmount", "voucherAmount")
	totalBal, hasTotal := firstFloat(balObj, "availableBalance", "totalBalance", "balance", "amount", "availableAmount")

	if hasCash {
		res.CashBalance = cash
	} else if hasTotal && credit > 0 && totalBal >= credit {
		res.CashBalance = totalBal - credit
	} else if hasTotal {
		res.CashBalance = totalBal
	}
	if includeCredits {
		res.CreditBalance = credit
		res.Balance = res.CashBalance + res.CreditBalance
	} else {
		res.Balance = res.CashBalance
	}
	if !hasCash && credit == 0 && hasTotal {
		res.Balance = totalBal
	}

	// 2. Monthly Bill Summary (optional, graceful warn)
	cycle := now.In(cstZone).Format("200601")
	billURL := joinURL(billingBase, billPath) + "?billCycle=" + url.QueryEscape(cycle)
	if billRaw, err := c.signedRequest(ctx, http.MethodGet, billURL, nil, ak, sk, now); err == nil {
		if billObj, err := unwrapReturnObj(billRaw); err == nil {
			if amt, ok := firstFloat(billObj, "cashAmount", "payableAmount", "mtdSpend", "actualAmount", "realAmount", "totalAmount", "billAmount", "amount"); ok {
				res.MTDSpend = amt
			}
			if applied, ok := firstFloat(billObj, "voucherAmount", "couponAmount", "creditsApplied", "voucherDeduct", "deductAmount", "cashCouponAmount"); ok {
				res.CreditsApplied = applied
			}
			if cur := firstString(billObj, "currency", "currencyCode"); cur != "" {
				res.Currency = strings.ToUpper(cur)
			}
			res.Services = extractServices(billObj, res.Currency)
			sort.Slice(res.Services, func(i, j int) bool { return res.Services[i].Amount > res.Services[j].Amount })
		} else {
			warnings = append(warnings, "bill_summary: "+err.Error())
		}
	} else {
		warnings = append(warnings, "bill_summary: "+err.Error())
	}

	// 3. Optional ECS Instance Expiry Sync
	if syncInstances && regionCSV != "" {
		ecsBase := c.ECSEndpoint
		if ecsBase == "" {
			ecsBase = "https://ctecs-global.ctapi.ctyun.cn"
		}
		ecsURL := joinURL(strings.TrimRight(ecsBase, "/"), "/v4/ecs/list")
		for _, regionID := range strings.Split(regionCSV, ",") {
			regionID = strings.TrimSpace(regionID)
			if regionID == "" {
				continue
			}
			payload, _ := json.Marshal(map[string]any{
				"regionID": regionID,
				"pageNo":   1,
				"pageSize": 50,
			})
			raw, err := c.signedRequest(ctx, http.MethodPost, ecsURL, payload, ak, sk, now)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("ecs(%s): %v", regionID, err))
				continue
			}
			items, err := parseECSInstances(raw, res.Currency)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("ecs(%s): %v", regionID, err))
				continue
			}
			syncedSubs = append(syncedSubs, items...)
		}
	}

	return &collector.CollectResult{
		Category:      "cloud",
		Summary:       fmt.Sprintf("CTYun balance %.2f %s (cash %.2f, voucher %.2f), MTD %.2f %s, %d instances", res.Balance, res.Currency, res.CashBalance, res.CreditBalance, res.MTDSpend, res.Currency, len(syncedSubs)),
		Cloud:         res,
		Subscriptions: syncedSubs,
		Warnings:      warnings,
	}, nil
}

// SignEOP signs a CTYun EOP OpenAPI request using HMAC-SHA256 key chaining.
func SignEOP(req *http.Request, body []byte, ak, sk, requestID string, now time.Time) string {
	if requestID == "" {
		requestID = uuid.NewString()
	}
	eopDate := now.In(cstZone).Format("20060102T150405Z")
	req.Header.Set("ctyun-eop-request-id", requestID)
	req.Header.Set("eop-date", eopDate)

	canonicalHeaders := fmt.Sprintf("ctyun-eop-request-id:%s\neop-date:%s\n", requestID, eopDate)
	canonicalQuery := canonicalRFC3986Query(req.URL.Query())
	bodyHash := sha256Hex(body)
	canonicalString := canonicalHeaders + "\n" + canonicalQuery + "\n" + bodyHash

	ktime := hmacSHA256([]byte(sk), eopDate)
	kAk := hmacSHA256(ktime, ak)
	kdate := hmacSHA256(kAk, eopDate[:8])
	signature := base64.StdEncoding.EncodeToString(hmacSHA256(kdate, canonicalString))

	auth := fmt.Sprintf("%s Headers=ctyun-eop-request-id;eop-date Signature=%s", ak, signature)
	req.Header.Set("Eop-Authorization", auth)
	return signature
}

func (c *Collector) signedRequest(ctx context.Context, method, rawURL string, body []byte, ak, sk string, now time.Time) ([]byte, error) {
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return nil, err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	}
	SignEOP(req, body, ak, sk, uuid.NewString(), now)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return raw, nil
}

func unwrapReturnObj(raw []byte) (map[string]any, error) {
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if code, ok := env["statusCode"]; ok {
		if f, err := toFloat(code); err == nil && f != 800 && f != 200 && f != 0 {
			msg := firstString(env, "message", "description", "errorMessage")
			return nil, fmt.Errorf("ctyun status %.0f: %s", f, msg)
		}
	}
	if ro, ok := env["returnObj"].(map[string]any); ok {
		return ro, nil
	}
	if data, ok := env["data"].(map[string]any); ok {
		return data, nil
	}
	return env, nil
}

func extractServices(obj map[string]any, currency string) []db.CloudServiceCost {
	for _, listKey := range []string{"items", "details", "productBills", "results", "list"} {
		arr, ok := obj[listKey].([]any)
		if !ok {
			continue
		}
		var out []db.CloudServiceCost
		for _, el := range arr {
			m, ok := el.(map[string]any)
			if !ok {
				continue
			}
			name := firstString(m, "productName", "serviceName", "prodName", "name", "productCode")
			amt, ok := firstFloat(m, "cashAmount", "payableAmount", "actualAmount", "amount", "totalAmount")
			if name != "" && ok && amt > 0 {
				out = append(out, db.CloudServiceCost{Service: name, Amount: amt, Currency: currency})
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func parseECSInstances(raw []byte, currency string) ([]collector.SyncedSubscription, error) {
	ro, err := unwrapReturnObj(raw)
	if err != nil {
		return nil, err
	}
	var list []any
	for _, k := range []string{"results", "instances", "servers", "list"} {
		if arr, ok := ro[k].([]any); ok {
			list = arr
			break
		}
	}
	var out []collector.SyncedSubscription
	for _, el := range list {
		m, ok := el.(map[string]any)
		if !ok {
			continue
		}
		id := firstString(m, "instanceID", "instanceId", "id")
		if id == "" {
			continue
		}
		name := firstString(m, "displayName", "instanceName", "name")
		if name == "" {
			name = id
		}
		expDate := normalizeExpiryDate(m["expiredTime"])
		if expDate == "" {
			expDate = normalizeExpiryDate(m["expireTime"])
		}
		if expDate == "" {
			continue
		}
		amt, _ := firstFloat(m, "price", "monthlyPrice", "amount")
		autoRenew := false
		if v, ok := m["autoRenew"].(bool); ok {
			autoRenew = v
		}
		cycle := mapCTYunCycle(firstString(m, "cycleType", "billingCycle"))
		out = append(out, collector.SyncedSubscription{
			ExternalKey:     "ecs:" + id,
			Name:            name,
			Category:        "cloud_fixed",
			Vendor:          "ctyun",
			Currency:        currency,
			Amount:          amt,
			BillingCycle:    cycle,
			NextRenewalDate: expDate,
			AutoRenew:       autoRenew,
			LinkedEntity:    id,
		})
	}
	return out, nil
}

func mapCTYunCycle(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "month", "monthly", "1m", "m":
		return "monthly"
	case "quarter", "quarterly", "3m":
		return "quarterly"
	case "half_year", "halfyear", "semiannual", "6m":
		return "semiannual"
	case "year", "yearly", "annual", "1y", "12m", "y":
		return "annual"
	case "2y", "biennial":
		return "biennial"
	case "3y", "triennial":
		return "triennial"
	default:
		return ""
	}
}

func normalizeExpiryDate(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case float64:
		if x <= 0 {
			return ""
		}
		if x > 1e12 {
			return time.UnixMilli(int64(x)).UTC().Format("2006-01-02")
		}
		return time.Unix(int64(x), 0).UTC().Format("2006-01-02")
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return ""
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UTC().Format("2006-01-02")
		}
		if t, err := time.Parse("2006-01-02 15:04:05", s); err == nil {
			return t.Format("2006-01-02")
		}
		if len(s) >= 10 {
			if _, err := time.Parse("2006-01-02", s[:10]); err == nil {
				return s[:10]
			}
		}
	}
	return ""
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

func firstFloat(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if f, err := toFloat(v); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

func toFloat(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case string:
		s := strings.ReplaceAll(strings.TrimSpace(x), ",", "")
		if s == "" {
			return 0, fmt.Errorf("empty")
		}
		return strconv.ParseFloat(s, 64)
	default:
		return 0, fmt.Errorf("unsupported type %T", v)
	}
}

func canonicalRFC3986Query(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, percentEncode(k)+"="+percentEncode(v))
		}
	}
	return strings.Join(parts, "&")
}

func percentEncode(s string) string {
	e := url.QueryEscape(s)
	e = strings.ReplaceAll(e, "+", "%20")
	e = strings.ReplaceAll(e, "*", "%2A")
	e = strings.ReplaceAll(e, "%7E", "~")
	return e
}

func joinURL(base, path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func (c *Collector) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}
