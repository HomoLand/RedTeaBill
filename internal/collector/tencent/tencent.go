package tencent

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

type Collector struct {
	Client             *http.Client
	BillingEndpoint    string
	LighthouseEndpoint string
	DomainEndpoint     string
}

func New() *Collector {
	return &Collector{Client: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Collector) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "tencent",
		DisplayName:   "Tencent Cloud",
		DisplayNameZh: "腾讯云 (Tencent Cloud)",
		Category:    "cloud",
		Description: "Balance, vouchers & spend · Lighthouse, domains & instances",
		DescZh:      "余额、代金券与月账单 · 支持轻量流量、域名与实例同步",
		Capabilities: collector.ProviderCapabilities{
			HasBalance:            true,
			HasTraffic:            true,
			SupportsDomains:       true,
			DomainAutoRenew:       true,
			DefaultDomainCurrency: "CNY",
		},
		Fields: []collector.FieldSchema{
			{Key: "secret_id", Label: "SecretId", LabelZh: "SecretId", Type: "password", Required: true, Secret: true, Placeholder: "AKID...", Section: "auth"},
			{Key: "secret_key", Label: "SecretKey", LabelZh: "SecretKey", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "include_credits", Label: "Include Vouchers", LabelZh: "包含代金券", Type: "bool", Default: true, Section: "options"},
			{Key: "sync_domains", Label: "Sync Domains (Expiry & Plans)", LabelZh: "自动同步域名（到期与订阅）", Type: "bool", Default: true, Section: "options"},
			{Key: "sync_instances", Label: "Sync Expiring Instances", LabelZh: "自动同步包年包月实例", Type: "bool", Default: true, Section: "options"},
			{Key: "enable_lighthouse", Label: "Include Lighthouse Traffic Packages", LabelZh: "查询轻量应用服务器流量包", Type: "bool", Default: true, Section: "options"},
			{Key: "lighthouse_regions", Label: "Lighthouse Regions (CSV, auto-detect if empty)", LabelZh: "轻量服务器地域（逗号分隔，留空自动发现）", Type: "text", Default: "", Placeholder: "ap-shanghai,ap-hongkong,ap-singapore", Section: "options", DependsOn: "enable_lighthouse", FullWidth: true},
		},
	}
}

func (c *Collector) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	sid := strings.TrimSpace(secrets["secret_id"])
	skey := strings.TrimSpace(secrets["secret_key"])
	if sid == "" || skey == "" {
		return nil, fmt.Errorf("tencent secret_id and secret_key are required")
	}

	now := time.Now().UTC()
	billingURL := c.BillingEndpoint
	if billingURL == "" {
		billingURL = "https://billing.tencentcloudapi.com/"
	}

	res := &collector.CloudResult{
		Currency: "CNY",
		Extra:    map[string]any{},
	}

	// 1. Account Balance (in fen -> CNY)
	balRaw, err := c.callTC3(ctx, billingURL, "billing", "2018-07-09", "DescribeAccountBalance", "", sid, skey, "{}", now)
	if err != nil {
		return nil, fmt.Errorf("tencent DescribeAccountBalance: %w", err)
	}
	var balResp struct {
		Response struct {
			Balance          float64 `json:"Balance"`
			RealBalance      float64 `json:"RealBalance"`
			AvailableBalance float64 `json:"AvailableBalance"`
			Error            *struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
		} `json:"Response"`
	}
	if err := json.Unmarshal(balRaw, &balResp); err != nil {
		return nil, err
	}
	if balResp.Response.Error != nil {
		return nil, fmt.Errorf("tencent API %s: %s", balResp.Response.Error.Code, balResp.Response.Error.Message)
	}
	fen := balResp.Response.RealBalance
	if fen == 0 {
		fen = balResp.Response.Balance
	}
	if fen == 0 {
		fen = balResp.Response.AvailableBalance
	}
	res.CashBalance = fen / 100.0
	res.Balance = res.CashBalance
	var warnings []string
	var domains []collector.DomainItem
	var syncedSubs []collector.SyncedSubscription

	// 1b. Optional Unused Vouchers
	if collector.CfgBool(cfg, "include_credits", true) {
		vBody := `{"Limit":100,"Offset":0,"Status":"unUsed"}`
		if vRaw, err := c.callTC3(ctx, billingURL, "billing", "2018-07-09", "DescribeVoucherInfo", "", sid, skey, vBody, now); err == nil {
			var vResp struct {
				Response struct {
					Unit         string `json:"Unit"`
					VoucherInfos []struct {
						Balance float64 `json:"Balance"`
						Unit    string  `json:"Unit"`
					} `json:"VoucherInfos"`
				} `json:"Response"`
			}
			if json.Unmarshal(vRaw, &vResp) == nil {
				for _, v := range vResp.Response.VoucherInfos {
					unit := v.Unit
					if unit == "" {
						unit = vResp.Response.Unit
					}
					res.CreditBalance += scaleVoucherUnit(v.Balance, unit)
				}
				res.Balance = res.CashBalance + res.CreditBalance
			}
		} else {
			warnings = append(warnings, "vouchers: "+err.Error())
		}
	}

	// 2. Monthly Bill Summary By Product
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	monthEnd := now.Format("2006-01-02")
	billBody, _ := json.Marshal(map[string]any{
		"BeginTime": monthStart,
		"EndTime":   monthEnd,
	})
	if billRaw, err := c.callTC3(ctx, billingURL, "billing", "2018-07-09", "DescribeBillSummaryByProduct", "", sid, skey, string(billBody), now); err == nil {
		var billResp struct {
			Response struct {
				SummaryTotal struct {
					RealTotalCost    string `json:"RealTotalCost"`
					TotalCost        string `json:"TotalCost"`
					VoucherPayAmount string `json:"VoucherPayAmount"`
				} `json:"SummaryTotal"`
				SummaryOverview []struct {
					BusinessCodeName string `json:"BusinessCodeName"`
					RealTotalCost    string `json:"RealTotalCost"`
					TotalCost        string `json:"TotalCost"`
					VoucherPayAmount string `json:"VoucherPayAmount"`
				} `json:"SummaryOverview"`
			} `json:"Response"`
		}
		if json.Unmarshal(billRaw, &billResp) == nil {
			var total, voucherUsed float64
			for _, ov := range billResp.Response.SummaryOverview {
				var v, vp float64
				if _, err := fmt.Sscanf(ov.RealTotalCost, "%f", &v); err != nil || v == 0 {
					_, _ = fmt.Sscanf(ov.TotalCost, "%f", &v)
				}
				_, _ = fmt.Sscanf(ov.VoucherPayAmount, "%f", &vp)
				voucherUsed += vp
				if v > 0 {
					total += v
					res.Services = append(res.Services, db.CloudServiceCost{
						Service:  ov.BusinessCodeName,
						Amount:   v,
						Currency: "CNY",
					})
				}
			}
			if total == 0 {
				_, _ = fmt.Sscanf(billResp.Response.SummaryTotal.RealTotalCost, "%f", &total)
			}
			if voucherUsed == 0 {
				_, _ = fmt.Sscanf(billResp.Response.SummaryTotal.VoucherPayAmount, "%f", &voucherUsed)
			}
			res.MTDSpend = total
			res.CreditsApplied = voucherUsed
			sort.Slice(res.Services, func(i, j int) bool { return res.Services[i].Amount > res.Services[j].Amount })
		}
	}

	// 3. Optional Renew Instances Sync (run before Lighthouse traffic so names & regions can be attached)
	syncDomains := collector.CfgBool(cfg, "sync_domains", true)
	instNameByID := map[string]string{}
	instSubIdx := map[string]int{}
	lhRegionSet := map[string]bool{}
	if collector.CfgBool(cfg, "sync_instances", true) {
		if rRaw, err := c.callTC3(ctx, billingURL, "billing", "2018-07-09", "DescribeRenewInstances", "", sid, skey, `{"MaxResults":100}`, now); err == nil {
			var rResp struct {
				Response struct {
					InstanceList []struct {
						InstanceId      string  `json:"InstanceId"`
						InstanceName    string  `json:"InstanceName"`
						ProductCode     string  `json:"ProductCode"`
						SubProductCode  string  `json:"SubProductCode"`
						ProductName     string  `json:"ProductName"`
						RegionCode      string  `json:"RegionCode"`
						Status          string  `json:"Status"`
						ExpireTime      string  `json:"ExpireTime"`
						RenewFlag       string  `json:"RenewFlag"`
						Fee             float64 `json:"Fee"`
						TimeSpan        int     `json:"TimeSpan"`
						TimeUnit        string  `json:"TimeUnit"`
						RenewPeriod     int     `json:"RenewPeriod"`
						RenewPeriodUnit string  `json:"RenewPeriodUnit"`
					} `json:"InstanceList"`
				} `json:"Response"`
			}
			if json.Unmarshal(rRaw, &rResp) == nil {
				for _, inst := range rResp.Response.InstanceList {
					if inst.InstanceId == "" {
						continue
					}
					if collector.IsTerminalInstanceStatus(inst.Status) || collector.IsExpiredBeyondGrace(inst.ExpireTime, now, 30) {
						continue
					}
					cat := classifyTencentCategory(inst.ProductCode, inst.SubProductCode, inst.ProductName, inst.InstanceId)
					if cat == "domain" && syncDomains {
						continue
					}
					name := inst.InstanceName
					if name == "" {
						name = inst.ProductName
					}
					if name == "" {
						name = inst.InstanceId
					}
					instNameByID[inst.InstanceId] = name
					if reg := strings.TrimSpace(inst.RegionCode); reg != "" && isTencentLighthouse(inst.ProductCode, inst.SubProductCode, inst.ProductName, inst.InstanceId) {
						lhRegionSet[reg] = true
					}
					expDate := ""
					if len(inst.ExpireTime) >= 10 {
						expDate = inst.ExpireTime[:10]
					}
					cycleSpan := inst.RenewPeriod
					cycleUnit := inst.RenewPeriodUnit
					if cycleSpan <= 0 || strings.TrimSpace(cycleUnit) == "" {
						cycleSpan = inst.TimeSpan
						cycleUnit = inst.TimeUnit
					}
					instSubIdx[inst.InstanceId] = len(syncedSubs)
					syncedSubs = append(syncedSubs, collector.SyncedSubscription{
						ExternalKey:     "inst:" + inst.InstanceId,
						Name:            name,
						Category:        cat,
						Vendor:          "tencent",
						Currency:        "CNY",
						Amount:          inst.Fee,
						BillingCycle:    mapTencentCycle(cycleSpan, cycleUnit),
						NextRenewalDate: expDate,
						AutoRenew:       strings.EqualFold(inst.RenewFlag, "NOTIFY_AND_AUTO_RENEW"),
						LinkedEntity:    inst.InstanceId,
					})
				}
			}
		} else {
			warnings = append(warnings, "instances: "+err.Error())
		}
	}

	// 4. Optional Lighthouse Traffic Packages (account rollup + per-instance TrafficQuotaItem)
	var traffic []collector.TrafficQuotaItem
	enableLH := collector.CfgBool(cfg, "enable_lighthouse", true)
	skipTrafficReplace := !enableLH
	if enableLH {
		lhURL := c.LighthouseEndpoint
		if lhURL == "" {
			lhURL = "https://lighthouse.tencentcloudapi.com/"
		}
		for _, r := range strings.Split(collector.CfgString(cfg, "lighthouse_regions", ""), ",") {
			if r = strings.TrimSpace(r); r != "" {
				lhRegionSet[r] = true
			}
		}
		regions := make([]string, 0, len(lhRegionSet))
		for r := range lhRegionSet {
			regions = append(regions, r)
		}
		sort.Strings(regions)

		const gib = 1024.0 * 1024.0 * 1024.0
		seenRegion := map[string]bool{}
		seenInst := map[string]bool{}
		lhSuccessRegions := 0
		for _, reg := range regions {
			regKey := strings.ToLower(reg)
			if seenRegion[regKey] {
				continue
			}
			seenRegion[regKey] = true
			lhRaw, err := c.callTC3(ctx, lhURL, "lighthouse", "2020-03-24", "DescribeInstancesTrafficPackages", reg, sid, skey, `{"Limit":100}`, now)
			if err != nil {
				warnings = append(warnings, "lighthouse("+reg+"): "+err.Error())
				continue
			}
			var lhResp struct {
				Response struct {
					InstanceTrafficPackageSet []struct {
						InstanceId        string `json:"InstanceId"`
						TrafficPackageSet []struct {
							TrafficPackageTotal     float64 `json:"TrafficPackageTotal"`
							TrafficPackageRemaining float64 `json:"TrafficPackageRemaining"`
							TrafficUsed             float64 `json:"TrafficUsed"`
							StartTime               string  `json:"StartTime"`
							EndTime                 string  `json:"EndTime"`
						} `json:"TrafficPackageSet"`
					} `json:"InstanceTrafficPackageSet"`
				} `json:"Response"`
			}
			if err := json.Unmarshal(lhRaw, &lhResp); err != nil {
				warnings = append(warnings, "lighthouse("+reg+"): "+err.Error())
				continue
			}
			lhSuccessRegions++
			for _, inst := range lhResp.Response.InstanceTrafficPackageSet {
				instID := strings.TrimSpace(inst.InstanceId)
				if instID != "" {
					if seenInst[instID] {
						continue
					}
					seenInst[instID] = true
				}
				var instTotal, instUsed float64
				var pStart, pEnd string
				for _, tp := range inst.TrafficPackageSet {
					res.TrafficTotalGB += tp.TrafficPackageTotal / gib
					res.TrafficRemainingGB += tp.TrafficPackageRemaining / gib
					instTotal += tp.TrafficPackageTotal / gib
					if tp.TrafficUsed > 0 {
						instUsed += tp.TrafficUsed / gib
					} else {
						instUsed += math.Max(0, tp.TrafficPackageTotal-tp.TrafficPackageRemaining) / gib
					}
					if pStart == "" && len(tp.StartTime) >= 10 {
						pStart = tp.StartTime[:10]
					}
					if pEnd == "" && len(tp.EndTime) >= 10 {
						pEnd = tp.EndTime[:10]
					}
				}
				if instID != "" && instTotal > 0 {
					sName := instNameByID[instID]
					if sName == "" {
						sName = instID
					}
					roundedQuota := math.Round(instTotal*100) / 100
					traffic = append(traffic, collector.TrafficQuotaItem{
						ServerID:    instID,
						ServerName:  sName,
						UsedGB:      math.Round(instUsed*100) / 100,
						QuotaGB:     roundedQuota,
						TrafficMode: "both",
						PeriodStart: pStart,
						PeriodEnd:   pEnd,
					})
					if idx, ok := instSubIdx[instID]; ok {
						syncedSubs[idx].Category = "vps"
						syncedSubs[idx].TrafficQuotaGB = roundedQuota
						if rd := parseResetDay(pStart); rd > 0 {
							syncedSubs[idx].TrafficResetDay = rd
						}
					}
				}
			}
		}
		if len(seenRegion) > 0 && lhSuccessRegions == 0 {
			skipTrafficReplace = true
		}
	}

	// 5. Optional Domain List Sync
	if syncDomains {
		domURL := c.DomainEndpoint
		if domURL == "" {
			domURL = "https://domain.tencentcloudapi.com/"
		}
		if domRaw, err := c.callTC3(ctx, domURL, "domain", "2018-08-08", "DescribeDomainNameList", "", sid, skey, `{"Limit":100,"Offset":0}`, now); err == nil {
			var domResp struct {
				Response struct {
					DomainSet []struct {
						DomainName     string `json:"DomainName"`
						ExpirationDate string `json:"ExpirationDate"`
						AutoRenewFlag  int    `json:"AutoRenewFlag"`
					} `json:"DomainSet"`
				} `json:"Response"`
			}
			if json.Unmarshal(domRaw, &domResp) == nil {
				for _, d := range domResp.Response.DomainSet {
					if d.DomainName == "" {
						continue
					}
					exp := d.ExpirationDate
					if len(exp) >= 10 && !strings.Contains(exp, "T") {
						exp = exp[:10] + "T00:00:00Z"
					}
					domains = append(domains, collector.DomainItem{
						Domain:    strings.ToLower(d.DomainName),
						Registrar: "tencent",
						ExpiresAt: exp,
						AutoRenew: d.AutoRenewFlag == 1,
					})
				}
			}
		} else {
			warnings = append(warnings, "domains: "+err.Error())
		}
	}

	return &collector.CollectResult{
		Category:           "cloud",
		Summary:            fmt.Sprintf("Tencent balance %.2f CNY, MTD %.2f CNY", res.Balance, res.MTDSpend),
		Cloud:              res,
		Domains:            domains,
		Subscriptions:      syncedSubs,
		Traffic:            traffic,
		SkipTrafficReplace: skipTrafficReplace,
		Warnings:           warnings,
	}, nil
}

func parseResetDay(periodStart string) int {
	s := strings.TrimSpace(periodStart)
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			if d := t.Day(); d >= 1 && d <= 31 {
				return d
			}
		}
	}
	return 0
}

func isTencentLighthouse(productCode, subProductCode, productName, instanceID string) bool {
	code := strings.ToLower(strings.TrimSpace(productCode))
	sub := strings.ToLower(strings.TrimSpace(subProductCode))
	name := strings.ToLower(strings.TrimSpace(productName))
	id := strings.ToLower(strings.TrimSpace(instanceID))
	return strings.Contains(code, "lighthouse") ||
		strings.Contains(sub, "lighthouse") ||
		strings.HasPrefix(id, "lhins-") ||
		strings.Contains(name, "轻量")
}

func classifyTencentCategory(productCode, subProductCode, productName, instanceID string) string {
	code := strings.ToLower(strings.TrimSpace(productCode))
	sub := strings.ToLower(strings.TrimSpace(subProductCode))
	name := strings.ToLower(strings.TrimSpace(productName))
	id := strings.ToLower(strings.TrimSpace(instanceID))
	switch {
	case isTencentLighthouse(code, sub, name, id) ||
		code == "p_cvm" || code == "cvm" || sub == "p_cvm" || sub == "cvm" ||
		strings.HasPrefix(id, "ins-") || strings.Contains(name, "云服务器"):
		return "vps"
	case code == "p_domain" || strings.Contains(code, "domain") || strings.Contains(code, "dnspod") ||
		strings.Contains(sub, "domain") || strings.Contains(sub, "dnspod") || strings.Contains(name, "域名"):
		return "domain"
	default:
		return "cloud_fixed"
	}
}

func mapTencentCycle(span int, unit string) string {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "y":
		switch span {
		case 1:
			return "annual"
		case 2:
			return "biennial"
		case 3:
			return "triennial"
		}
	case "m":
		switch span {
		case 1:
			return "monthly"
		case 3:
			return "quarterly"
		case 6:
			return "semiannual"
		case 12:
			return "annual"
		}
	}
	return ""
}

func scaleVoucherUnit(val float64, unit string) float64 {
	u := strings.ToLower(strings.TrimSpace(unit))
	switch u {
	case "分", "fen", "cent", "cents":
		return val / 100.0
	case "厘", "li":
		return val / 1000.0
	default:
		return val
	}
}

func (c *Collector) callTC3(ctx context.Context, endpoint, service, version, action, region, secretID, secretKey, payload string, now time.Time) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", version)
	if region != "" {
		req.Header.Set("X-TC-Region", region)
	}
	SignTC3(req, []byte(payload), service, secretID, secretKey, now)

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

// SignTC3 signs a Tencent Cloud v3 API request using TC3-HMAC-SHA256.
func SignTC3(req *http.Request, payload []byte, service, secretID, secretKey string, now time.Time) string {
	timestamp := now.UTC().Unix()
	date := now.UTC().Format("2006-01-02")
	host := req.URL.Host
	contentType := "application/json; charset=utf-8"

	req.Header.Set("Host", host)
	req.Header.Set("X-TC-Timestamp", fmt.Sprintf("%d", timestamp))

	hashedPayload := sha256Hex(payload)
	canonicalHeaders := fmt.Sprintf("content-type:%s\nhost:%s\n", contentType, host)
	signedHeaders := "content-type;host"
	canonicalRequest := strings.Join([]string{
		http.MethodPost,
		"/",
		"",
		canonicalHeaders,
		signedHeaders,
		hashedPayload,
	}, "\n")

	credentialScope := fmt.Sprintf("%s/%s/tc3_request", date, service)
	stringToSign := strings.Join([]string{
		"TC3-HMAC-SHA256",
		fmt.Sprintf("%d", timestamp),
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	secretDate := hmacSHA256([]byte("TC3"+secretKey), date)
	secretService := hmacSHA256(secretDate, service)
	secretSigning := hmacSHA256(secretService, "tc3_request")
	signature := hex.EncodeToString(hmacSHA256(secretSigning, stringToSign))

	auth := fmt.Sprintf("TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		secretID, credentialScope, signedHeaders, signature)
	req.Header.Set("Authorization", auth)
	return signature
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

func (c *Collector) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}
