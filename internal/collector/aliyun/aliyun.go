package aliyun

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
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
)

type Collector struct {
	Client         *http.Client
	Endpoint       string // overridable for tests
	DomainEndpoint string // overridable for tests
}

func New() *Collector {
	return &Collector{Client: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Collector) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "aliyun",
		DisplayName:   "Alibaba Cloud",
		DisplayNameZh: "阿里云 (Alibaba Cloud)",
		Category:    "cloud",
		Description: "Balance, vouchers & spend · Traffic, domains & instances",
		DescZh:      "余额、代金券与月账单 · 支持流量包、域名与实例同步",
		Fields: []collector.FieldSchema{
			{Key: "access_key_id", Label: "AccessKey ID", LabelZh: "AccessKey ID", Type: "password", Required: true, Secret: true, Placeholder: "LTAI5t...", Section: "auth"},
			{Key: "access_key_secret", Label: "AccessKey Secret", LabelZh: "AccessKey Secret", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "site", Label: "Site", LabelZh: "站点", Type: "select", Default: "cn", Section: "auth", FullWidth: true, Options: []collector.Option{
				{Value: "cn", Label: "China (CNY)", LabelZh: "国内站 (CNY)"},
				{Value: "intl", Label: "International (USD)", LabelZh: "国际站 (USD)"},
			}},
			{Key: "include_credits", Label: "Include Cash Coupons / Vouchers", LabelZh: "包含代金券 / 现金券", Type: "bool", Default: true, Section: "options"},
			{Key: "include_traffic_packages", Label: "Include Traffic Packages / CDT", LabelZh: "查询流量包 / CDT 余量", Type: "bool", Default: true, Section: "options"},
			{Key: "sync_domains", Label: "Sync Domains (Expiry & Plans)", LabelZh: "自动同步域名（到期与订阅）", Type: "bool", Default: true, Section: "options"},
			{Key: "sync_instances", Label: "Sync Subscription Instances", LabelZh: "自动同步包年包月实例", Type: "bool", Default: true, Section: "options"},
		},
	}
}

func (c *Collector) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	ak := strings.TrimSpace(secrets["access_key_id"])
	sk := strings.TrimSpace(secrets["access_key_secret"])
	if ak == "" || sk == "" {
		return nil, fmt.Errorf("aliyun access_key_id and access_key_secret are required")
	}
	site := strings.ToLower(collector.CfgString(cfg, "site", "cn"))
	endpoint := c.Endpoint
	if endpoint == "" {
		if site == "intl" {
			endpoint = "https://business.ap-southeast-1.aliyuncs.com/"
		} else {
			endpoint = "https://business.aliyuncs.com/"
		}
	}

	now := time.Now().UTC()
	res := &collector.CloudResult{
		Currency: "CNY",
		Extra:    map[string]any{"site": site},
	}
	if site == "intl" {
		res.Currency = "USD"
	}

	// 1. Account Balance
	balRaw, err := c.callRPC(ctx, endpoint, ak, sk, "QueryAccountBalance", nil, now)
	if err != nil {
		return nil, fmt.Errorf("aliyun QueryAccountBalance: %w", err)
	}
	var balResp struct {
		Success bool   `json:"Success"`
		Message string `json:"Message"`
		Data    struct {
			AvailableAmount     string `json:"AvailableAmount"`
			AvailableCashAmount string `json:"AvailableCashAmount"`
			Currency            string `json:"Currency"`
		} `json:"Data"`
	}
	if err := json.Unmarshal(balRaw, &balResp); err != nil {
		return nil, err
	}
	if balResp.Data.Currency != "" {
		res.Currency = balResp.Data.Currency
	}
	cashStr := strings.ReplaceAll(balResp.Data.AvailableCashAmount, ",", "")
	amtStr := strings.ReplaceAll(balResp.Data.AvailableAmount, ",", "")
	if cashStr != "" {
		res.CashBalance, _ = strconv.ParseFloat(cashStr, 64)
	} else {
		res.CashBalance, _ = strconv.ParseFloat(amtStr, 64)
	}
	res.Balance = res.CashBalance
	var warnings []string
	var syncedSubs []collector.SyncedSubscription
	var domains []collector.DomainItem

	// 1b. Optional Cash Coupons / Vouchers
	if collector.CfgBool(cfg, "include_credits", true) {
		couponRaw, err := c.callRPC(ctx, endpoint, ak, sk, "QueryCashCoupons", map[string]string{
			"EffectiveOrNot": "true",
		}, now)
		if err == nil {
			var couponResp struct {
				Data struct {
					CashCoupon []struct {
						Balance string `json:"Balance"`
					} `json:"CashCoupon"`
				} `json:"Data"`
			}
			if json.Unmarshal(couponRaw, &couponResp) == nil {
				for _, cp := range couponResp.Data.CashCoupon {
					v, _ := strconv.ParseFloat(strings.ReplaceAll(cp.Balance, ",", ""), 64)
					if v > 0 {
						res.CreditBalance += v
					}
				}
				res.Balance = res.CashBalance + res.CreditBalance
			}
		} else {
			warnings = append(warnings, "cash_coupons: "+err.Error())
		}
	}

	// 2. Monthly Bill Overview
	billRaw, err := c.callRPC(ctx, endpoint, ak, sk, "QueryBillOverview", map[string]string{
		"BillingCycle": now.Format("2006-01"),
	}, now)
	if err == nil {
		var billResp struct {
			Data struct {
				Items struct {
					Item []struct {
						ProductName           string  `json:"ProductName"`
						ProductCode           string  `json:"ProductCode"`
						PretaxAmount          float64 `json:"PretaxAmount"`
						DeductedByCashCoupons float64 `json:"DeductedByCashCoupons"`
						DeductedByCoupons     float64 `json:"DeductedByCoupons"`
						Currency              string  `json:"Currency"`
					} `json:"Item"`
				} `json:"Items"`
			} `json:"Data"`
		}
		if json.Unmarshal(billRaw, &billResp) == nil {
			bySvc := map[string]float64{}
			var total, applied float64
			for _, it := range billResp.Data.Items.Item {
				total += it.PretaxAmount
				applied += it.DeductedByCashCoupons + it.DeductedByCoupons
				name := it.ProductName
				if name == "" {
					name = it.ProductCode
				}
				if name != "" {
					bySvc[name] += it.PretaxAmount
				}
			}
			res.MTDSpend = total
			res.CreditsApplied = applied
			for k, v := range bySvc {
				if v > 0 {
					res.Services = append(res.Services, db.CloudServiceCost{Service: k, Amount: v, Currency: res.Currency})
				}
			}
			sort.Slice(res.Services, func(i, j int) bool { return res.Services[i].Amount > res.Services[j].Amount })
		}
	}

	// 3. Optional Resource Package / CDT remaining traffic
	if collector.CfgBool(cfg, "include_traffic_packages", true) {
		pkgRaw, err := c.callRPC(ctx, endpoint, ak, sk, "QueryResourcePackageInstances", map[string]string{
			"PageNum":  "1",
			"PageSize": "50",
		}, now)
		if err == nil {
			var pkgResp struct {
				Data struct {
					Instances struct {
						Instance []struct {
							PackageType     string `json:"PackageType"`
							TotalAmount     string `json:"TotalAmount"`
							RemainingAmount string `json:"RemainingAmount"`
							TotalAmountUnit string `json:"TotalAmountUnit"`
						} `json:"Instance"`
					} `json:"Instances"`
				} `json:"Data"`
			}
			if json.Unmarshal(pkgRaw, &pkgResp) == nil {
				for _, inst := range pkgResp.Data.Instances.Instance {
					unit := strings.ToUpper(inst.TotalAmountUnit)
					tot, _ := strconv.ParseFloat(inst.TotalAmount, 64)
					rem, _ := strconv.ParseFloat(inst.RemainingAmount, 64)
					if unit == "TB" {
						tot *= 1024
						rem *= 1024
					} else if unit == "MB" {
						tot /= 1024
						rem /= 1024
					} else if unit != "GB" {
						continue
					}
					res.TrafficTotalGB += tot
					res.TrafficRemainingGB += rem
				}
			}
		}
	}

	// 4. Optional Domain List Sync
	if collector.CfgBool(cfg, "sync_domains", true) {
		domEndpoint := c.DomainEndpoint
		if domEndpoint == "" {
			domEndpoint = "https://domain.aliyuncs.com/"
		}
		domRaw, err := c.callRPCVersion(ctx, domEndpoint, "2018-01-29", ak, sk, "QueryDomainList", map[string]string{
			"PageNum":  "1",
			"PageSize": "50",
		}, now)
		if err == nil {
			var domResp struct {
				Data struct {
					Domain []struct {
						DomainName     string `json:"DomainName"`
						ExpirationDate string `json:"ExpirationDate"`
					} `json:"Domain"`
				} `json:"Data"`
			}
			if json.Unmarshal(domRaw, &domResp) == nil {
				for _, d := range domResp.Data.Domain {
					if d.DomainName == "" {
						continue
					}
					exp := d.ExpirationDate
					if len(exp) >= 10 && !strings.Contains(exp, "T") {
						exp = exp[:10] + "T00:00:00Z"
					}
					domains = append(domains, collector.DomainItem{
						Domain:    strings.ToLower(d.DomainName),
						Registrar: "Alibaba Cloud",
						ExpiresAt: exp,
					})
				}
			}
		} else {
			warnings = append(warnings, "domains: "+err.Error())
		}
	}

	// 5. Optional Subscription Instances Sync
	if collector.CfgBool(cfg, "sync_instances", true) {
		instRaw, err := c.callRPC(ctx, endpoint, ak, sk, "QueryAvailableInstances", map[string]string{
			"SubscriptionType": "Subscription",
			"PageNum":          "1",
			"PageSize":         "100",
		}, now)
		if err == nil {
			var instResp struct {
				Data struct {
					InstanceList []struct {
						InstanceID  string `json:"InstanceID"`
						ProductCode string `json:"ProductCode"`
						ProductType string `json:"ProductType"`
						EndTime     string `json:"EndTime"`
						RenewStatus string `json:"RenewStatus"`
					} `json:"InstanceList"`
				} `json:"Data"`
			}
			if json.Unmarshal(instRaw, &instResp) == nil {
				for _, inst := range instResp.Data.InstanceList {
					if inst.InstanceID == "" {
						continue
					}
					expDate := ""
					if len(inst.EndTime) >= 10 {
						expDate = inst.EndTime[:10]
					}
					name := inst.InstanceID
					if inst.ProductCode != "" {
						name = fmt.Sprintf("%s (%s)", strings.ToUpper(inst.ProductCode), inst.InstanceID)
					}
					syncedSubs = append(syncedSubs, collector.SyncedSubscription{
						ExternalKey:     "inst:" + inst.InstanceID,
						Name:            name,
						Category:        "cloud_fixed",
						Vendor:          "aliyun",
						Currency:        res.Currency,
						BillingCycle:    "",
						NextRenewalDate: expDate,
						AutoRenew:       strings.EqualFold(inst.RenewStatus, "AutoRenewal"),
						LinkedEntity:    inst.InstanceID,
					})
				}
			}
		} else {
			warnings = append(warnings, "instances: "+err.Error())
		}
	}

	return &collector.CollectResult{
		Category:      "cloud",
		Summary:       fmt.Sprintf("Aliyun balance %.2f %s, MTD %.2f %s", res.Balance, res.Currency, res.MTDSpend, res.Currency),
		Cloud:         res,
		Domains:       domains,
		Subscriptions: syncedSubs,
		Warnings:      warnings,
	}, nil
}

func (c *Collector) callRPC(ctx context.Context, endpoint, ak, sk, action string, extra map[string]string, now time.Time) ([]byte, error) {
	return c.callRPCVersion(ctx, endpoint, "2017-12-14", ak, sk, action, extra, now)
}

func (c *Collector) callRPCVersion(ctx context.Context, endpoint, version, ak, sk, action string, extra map[string]string, now time.Time) ([]byte, error) {
	params := map[string]string{
		"Format":           "JSON",
		"Version":          version,
		"AccessKeyId":      ak,
		"SignatureMethod":  "HMAC-SHA1",
		"Timestamp":        now.UTC().Format("2006-01-02T15:04:05Z"),
		"SignatureVersion": "1.0",
		"SignatureNonce":   uuid.NewString(),
		"Action":           action,
	}
	for k, v := range extra {
		params[k] = v
	}
	sig := SignRPC(http.MethodGet, params, sk)
	params["Signature"] = sig

	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var qs []string
	for _, k := range keys {
		qs = append(qs, percentEncode(k)+"="+percentEncode(params[k]))
	}
	fullURL := strings.TrimRight(endpoint, "/") + "/?" + strings.Join(qs, "&")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(raw))
	}
	return raw, nil
}

// SignRPC signs Aliyun RPC OpenAPI parameters using HMAC-SHA1 and RFC 3986 percent encoding.
func SignRPC(method string, params map[string]string, accessKeySecret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "Signature" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, percentEncode(k)+"="+percentEncode(params[k]))
	}
	canonicalQuery := strings.Join(parts, "&")
	stringToSign := method + "&" + percentEncode("/") + "&" + percentEncode(canonicalQuery)
	mac := hmac.New(sha1.New, []byte(accessKeySecret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func percentEncode(s string) string {
	e := url.QueryEscape(s)
	e = strings.ReplaceAll(e, "+", "%20")
	e = strings.ReplaceAll(e, "*", "%2A")
	e = strings.ReplaceAll(e, "%7E", "~")
	return e
}

func (c *Collector) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}
