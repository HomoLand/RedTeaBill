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
	"math"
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

const (
	defaultBillingEndpoint     = "https://acct-global.ctapi.ctyun.cn"
	legacyWrongBillingEndpoint = "https://ctbilling-global.ctapi.ctyun.cn"
	defaultECSEndpoint         = "https://ctecs-global.ctapi.ctyun.cn"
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
		Provider:      "ctyun",
		DisplayName:   "CTYun",
		DisplayNameZh: "天翼云 (CTYun)",
		Category:      "cloud",
		Description:   "Monthly spend, coupons & service breakdown · Optional ECS expiry sync",
		DescZh:        "月度账单、代金券抵扣与分服务明细 · 可选同步云主机到期",
		Capabilities: collector.ProviderCapabilities{
			HasBalance: false,
		},
		Fields: []collector.FieldSchema{
			{Key: "access_key", Label: "Access Key (AK)", LabelZh: "Access Key (AK)", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "secret_key", Label: "Secret Key (SK)", LabelZh: "Secret Key (SK)", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "sync_instances", Label: "Sync ECS Expiring Instances", LabelZh: "自动同步云主机到期", Type: "bool", Default: true, Section: "options"},
			{Key: "region_ids", Label: "ECS Region IDs (CSV, Optional)", LabelZh: "云主机地域 ID（逗号分隔，可选）", Type: "text", Placeholder: "bb9fdb42056f11eda1610242ac110002", Section: "options", DependsOn: "sync_instances", FullWidth: true},
			{Key: "billing_endpoint", Label: "Billing Endpoint", LabelZh: "账单 API Endpoint", Type: "text", Default: defaultBillingEndpoint, Section: "advanced", FullWidth: true},
			{Key: "contract_id", Label: "Contract ID (Optional)", LabelZh: "合同号（可选）", Type: "text", Section: "advanced", FullWidth: true},
		},
	}
}

func normalizeBillingEndpoint(raw string) string {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" || strings.EqualFold(s, legacyWrongBillingEndpoint) {
		return defaultBillingEndpoint
	}
	return s
}

func (c *Collector) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	ak := strings.TrimSpace(secrets["access_key"])
	sk := strings.TrimSpace(secrets["secret_key"])
	if ak == "" || sk == "" {
		return nil, fmt.Errorf("ctyun access_key and secret_key are required")
	}

	billingBase := normalizeBillingEndpoint(collector.CfgString(cfg, "billing_endpoint", defaultBillingEndpoint))
	if err := notify.ValidateHTTPURL(billingBase); err != nil {
		return nil, fmt.Errorf("invalid ctyun billing_endpoint: %w", err)
	}
	contractID := collector.CfgString(cfg, "contract_id", "")
	syncInstances := collector.CfgBool(cfg, "sync_instances", true)
	regionCSV := collector.CfgString(cfg, "region_ids", "")
	now := time.Now().UTC()
	cycle := now.In(cstZone).Format("200601")

	res := &collector.CloudResult{
		Currency: "CNY",
		Extra: map[string]any{
			"balance_supported": false,
			"billing_cycle":     cycle,
		},
	}
	var syncedSubs []collector.SyncedSubscription

	// 1. Monthly Billing (2026-07-01 unified API in yuan, fallback to 2022-03-08 APIs in fen)
	// Note: CTYun OpenAPI (eop.ctyun.cn) does not expose a public account balance or voucher balance API.
	mtdSpend, creditsApplied, services, apiVersion, warnings, err := c.collectBilling(ctx, billingBase, cycle, contractID, ak, sk, now)
	if err != nil {
		return nil, fmt.Errorf("ctyun billing: %w", err)
	}
	res.MTDSpend = mtdSpend
	res.CreditsApplied = creditsApplied
	res.Services = services
	res.Extra["billing_api"] = apiVersion

	// 2. Optional ECS Instance Expiry Sync (official /v4/ecs/list-instances + /v4/ecs/get-auto-renew-config)
	if syncInstances && regionCSV != "" {
		ecsBase := strings.TrimRight(c.ECSEndpoint, "/")
		if ecsBase == "" {
			ecsBase = defaultECSEndpoint
		}
		ecsURL := joinURL(ecsBase, "/v4/ecs/list-instances")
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
			items, err := parseECSInstances(raw, res.Currency, now)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("ecs(%s): %v", regionID, err))
				continue
			}
			for i := range items {
				c.enrichECSAutoRenew(ctx, ecsBase, regionID, &items[i], ak, sk, now)
			}
			syncedSubs = append(syncedSubs, items...)
		}
	}

	return &collector.CollectResult{
		Category:      "cloud",
		Summary:       fmt.Sprintf("CTYun MTD %.2f %s (coupons %.2f), %d instances", res.MTDSpend, res.Currency, res.CreditsApplied, len(syncedSubs)),
		Cloud:         res,
		Subscriptions: syncedSubs,
		Warnings:      warnings,
	}, nil
}

func (c *Collector) collectBilling(ctx context.Context, billingBase, cycle, contractID, ak, sk string, now time.Time) (float64, float64, []db.CloudServiceCost, string, []string, error) {
	bySvc := map[string]float64{}
	var warnings []string

	// Primary: 2026-07-01 unified API (/acct/acct-openapi/queryProductCycleBill, amounts in yuan).
	mtdSpend, creditsApplied, apiVersion, fallback, err := c.collectUnifiedBilling(ctx, billingBase, cycle, contractID, ak, sk, now, bySvc)
	if err != nil && !fallback {
		return 0, 0, nil, "", warnings, err
	}
	if fallback {
		mtdSpend, creditsApplied, apiVersion, warnings, err = c.collectLegacyV2022Billing(ctx, billingBase, cycle, contractID, ak, sk, now, bySvc)
		if err != nil {
			return 0, 0, nil, "", warnings, err
		}
	}

	if mtdSpend < 0 {
		mtdSpend = 0
	}
	if creditsApplied < 0 {
		creditsApplied = 0
	}
	mtdSpend = round2(mtdSpend)
	creditsApplied = round2(creditsApplied)

	var services []db.CloudServiceCost
	for svc, amt := range bySvc {
		r := round2(amt)
		if r > 0 {
			services = append(services, db.CloudServiceCost{Service: svc, Amount: r, Currency: "CNY"})
		}
	}
	sort.Slice(services, func(i, j int) bool { return services[i].Amount > services[j].Amount })
	return mtdSpend, creditsApplied, services, apiVersion, warnings, nil
}

func (c *Collector) collectUnifiedBilling(ctx context.Context, billingBase, cycle, contractID, ak, sk string, now time.Time, bySvc map[string]float64) (float64, float64, string, bool, error) {
	const pageSize = 100
	const maxPages = 10
	endpoint := joinURL(billingBase, "/acct/acct-openapi/queryProductCycleBill")

	var totalSpend, totalCoupon float64
	for page := 1; page <= maxPages; page++ {
		bodyMap := map[string]any{
			"billingCycleId": cycle,
			"pageNo":         page,
			"pageSize":       pageSize,
		}
		if contractID != "" {
			bodyMap["contractId"] = contractID
		}
		payload, _ := json.Marshal(bodyMap)
		raw, err := c.signedRequest(ctx, http.MethodPost, endpoint, payload, ak, sk, now)
		if err != nil {
			if page == 1 && shouldFallbackLegacyBilling(err) {
				return 0, 0, "", true, err
			}
			return 0, 0, "", false, err
		}
		rows, totalCount, err := unwrapBillingPage(raw)
		if err != nil {
			if page == 1 && shouldFallbackLegacyBilling(err) {
				return 0, 0, "", true, err
			}
			return 0, 0, "", false, err
		}
		spend, coupon, _ := accumulateBillingRows(rows, 1.0, bySvc)
		totalSpend += spend
		totalCoupon += coupon
		if len(rows) < pageSize || (totalCount > 0 && page*pageSize >= totalCount) {
			break
		}
	}
	return totalSpend, totalCoupon, "queryProductCycleBill", false, nil
}

func (c *Collector) collectLegacyV2022Billing(ctx context.Context, billingBase, cycle, contractID, ak, sk string, now time.Time, bySvc map[string]float64) (float64, float64, string, []string, error) {
	var warnings []string
	// 1. Summary by bill type (amounts in fen -> divide by 100).
	sumBody := map[string]any{"billingCycleId": cycle}
	if contractID != "" {
		sumBody["contractId"] = contractID
	}
	sumPayload, _ := json.Marshal(sumBody)
	sumRaw, err := c.signedRequest(ctx, http.MethodPost, joinURL(billingBase, "/monthly_bill_summary_billType"), sumPayload, ak, sk, now)
	if err != nil {
		return 0, 0, "", warnings, err
	}
	sumObj, err := unwrapReturnObj(sumRaw)
	if err != nil {
		return 0, 0, "", warnings, err
	}
	summarySpend, ok := firstFloat(sumObj, "totalAmount")
	if !ok {
		summarySpend, _ = firstFloat(sumObj, "totalCashAmount")
	}
	summarySpend *= 0.01
	summaryCoupon, _ := firstFloat(sumObj, "totalCouponAmount")
	summaryCoupon *= 0.01

	// 2. Gracefully fetch on-demand and subscription product breakdowns (amounts in fen -> divide by 100).
	var detailSpend, detailCoupon float64
	var detailRows int

	onDemandBody := map[string]any{
		"billingCycleId": cycle,
		"pageNo":         1,
		"pageSize":       100,
		"hasTotal":       false,
	}
	if contractID != "" {
		onDemandBody["contractId"] = contractID
	}
	odPayload, _ := json.Marshal(onDemandBody)
	if odRaw, err := c.signedRequest(ctx, http.MethodPost, joinURL(billingBase, "/qryOnDemandBillDetail_Prod_CycleId"), odPayload, ak, sk, now); err == nil {
		if rows, _, err := unwrapBillingPage(odRaw); err == nil {
			s, cp, n := accumulateBillingRows(rows, 0.01, bySvc)
			detailSpend += s
			detailCoupon += cp
			detailRows += n
		} else {
			warnings = append(warnings, "ondemand_bill: "+err.Error())
		}
	} else {
		warnings = append(warnings, "ondemand_bill: "+err.Error())
	}

	cycleBody := map[string]any{
		"billingCycleId": cycle,
		"pageNo":         1,
		"pageSize":       100,
	}
	if contractID != "" {
		cycleBody["contractId"] = contractID
	}
	cyPayload, _ := json.Marshal(cycleBody)
	if cyRaw, err := c.signedRequest(ctx, http.MethodPost, joinURL(billingBase, "/qryCycleBillDetail_Prod_CycleId"), cyPayload, ak, sk, now); err == nil {
		if rows, _, err := unwrapBillingPage(cyRaw); err == nil {
			s, cp, n := accumulateBillingRows(rows, 0.01, bySvc)
			detailSpend += s
			detailCoupon += cp
			detailRows += n
		} else {
			warnings = append(warnings, "cycle_bill: "+err.Error())
		}
	} else {
		warnings = append(warnings, "cycle_bill: "+err.Error())
	}

	finalSpend := summarySpend
	finalCoupon := summaryCoupon
	if detailRows > 0 {
		if detailSpend != 0 || summarySpend == 0 {
			finalSpend = detailSpend
		}
		if detailCoupon != 0 || summaryCoupon == 0 {
			finalCoupon = detailCoupon
		}
	}
	return finalSpend, finalCoupon, "v2022-03-08", warnings, nil
}

func shouldFallbackLegacyBilling(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "http 404") ||
		strings.Contains(s, "ctapi_10000") ||
		strings.Contains(s, "api not found") ||
		strings.Contains(s, "ctyun status 900")
}

func accumulateBillingRows(rows []any, scale float64, bySvc map[string]float64) (float64, float64, int) {
	var totalSpend, totalCoupon float64
	count := 0
	for _, el := range rows {
		m, ok := el.(map[string]any)
		if !ok {
			continue
		}
		count++
		payable, hasPayable := firstFloat(m, "payableAmount")
		cashAmt, _ := firstFloat(m, "amount")
		couponAmt, _ := firstFloat(m, "coupon")
		rowSpend := cashAmt
		if hasPayable && payable != 0 {
			rowSpend = payable
		}
		rowSpend *= scale
		couponAmt *= scale
		totalSpend += rowSpend
		if couponAmt > 0 {
			totalCoupon += couponAmt
		}
		if name := firstString(m, "productName", "productCode", "resourceType"); name != "" {
			bySvc[name] += rowSpend
		}
	}
	return totalSpend, totalCoupon, count
}

func unwrapBillingPage(raw []byte) ([]any, int, error) {
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, 0, err
	}
	if code, ok := env["statusCode"]; ok {
		if f, err := toFloat(code); err == nil && f != 800 && f != 200 && f != 0 {
			msg := firstString(env, "msg", "message", "description", "errorMessage")
			return nil, 0, fmt.Errorf("ctyun status %.0f: %s", f, msg)
		}
	}
	var container map[string]any
	if ro, ok := env["returnObj"].(map[string]any); ok {
		container = ro
	} else if rs, ok := env["result"].(map[string]any); ok {
		container = rs
	} else if arr, ok := env["result"].([]any); ok {
		return arr, len(arr), nil
	} else {
		return nil, 0, nil
	}
	var rows []any
	if arr, ok := container["result"].([]any); ok {
		rows = arr
	}
	totalCount := 0
	if tc, ok := firstFloat(container, "totalCount"); ok {
		totalCount = int(tc)
	}
	return rows, totalCount, nil
}

func (c *Collector) enrichECSAutoRenew(ctx context.Context, ecsBase, regionID string, sub *collector.SyncedSubscription, ak, sk string, now time.Time) {
	q := url.Values{}
	q.Set("regionID", regionID)
	q.Set("instanceID", sub.LinkedEntity)
	arURL := joinURL(ecsBase, "/v4/ecs/get-auto-renew-config") + "?" + q.Encode()
	raw, err := c.signedRequest(ctx, http.MethodGet, arURL, nil, ak, sk, now)
	if err != nil {
		return
	}
	obj, err := unwrapReturnObj(raw)
	if err != nil {
		return
	}
	if st, ok := firstFloat(obj, "autoRenewStatus"); ok {
		sub.AutoRenew = int(st) == 1
	}
	if cycle := mapCTYunAutoRenewCycle(firstString(obj, "autoRenewCycleType"), firstInt(obj, "autoRenewCycleCount")); cycle != "" {
		sub.BillingCycle = cycle
	}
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
	if method == http.MethodPost || len(body) > 0 {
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
			msg := firstString(env, "msg", "message", "description", "errorMessage")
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

func parseECSInstances(raw []byte, currency string, now time.Time) ([]collector.SyncedSubscription, error) {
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
		if onDemand, ok := m["onDemand"].(bool); ok && onDemand {
			continue
		}
		if collector.IsTerminalInstanceStatus(firstString(m, "instanceStatus", "status")) {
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
		if expDate == "" || collector.IsExpiredBeyondGrace(expDate, now, 30) {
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
			Category:        "vps",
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

func mapCTYunAutoRenewCycle(cycleType string, count int) string {
	switch strings.ToUpper(strings.TrimSpace(cycleType)) {
	case "YEAR":
		switch count {
		case 1:
			return "annual"
		case 2:
			return "biennial"
		case 3:
			return "triennial"
		}
	case "MONTH":
		switch count {
		case 1:
			return "monthly"
		case 3:
			return "quarterly"
		case 6:
			return "semiannual"
		case 12:
			return "annual"
		case 24:
			return "biennial"
		case 36:
			return "triennial"
		}
	}
	return ""
}

func firstInt(m map[string]any, keys ...string) int {
	if f, ok := firstFloat(m, keys...); ok {
		return int(f)
	}
	return 0
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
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
