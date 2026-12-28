package aliyun

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

var aliyunRegionRe = regexp.MustCompile(`^[a-zA-Z0-9-]+$`)

type Collector struct {
	Client         *http.Client
	Endpoint       string // overridable for tests
	DomainEndpoint string // overridable for tests
	SWASEndpoint   string // overridable for tests
	ECSEndpoint    string // overridable for tests
}

func New() *Collector {
	return &Collector{Client: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Collector) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:      "aliyun",
		DisplayName:   "Alibaba Cloud",
		DisplayNameZh: "阿里云 (Alibaba Cloud)",
		Category:      "cloud",
		Description:   "Balance, vouchers & spend · SWAS/ECS traffic, domains & instances",
		DescZh:        "余额、代金券与月账单 · 支持轻量/ECS 流量、域名与实例同步",
		Capabilities: collector.ProviderCapabilities{
			HasBalance:            true,
			HasTraffic:            true,
			SupportsDomains:       true,
			DefaultDomainCurrency: "CNY",
		},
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
			{Key: "enable_swas", Label: "Include SWAS Traffic & Names", LabelZh: "查询轻量应用服务器流量与名称", Type: "bool", Default: true, Section: "options"},
			{Key: "swas_regions", Label: "SWAS Regions (CSV, auto-detect if empty)", LabelZh: "轻量服务器地域（逗号分隔，留空自动发现）", Type: "text", Default: "", Placeholder: "cn-hangzhou,cn-hongkong,ap-southeast-1", Section: "options", DependsOn: "enable_swas", FullWidth: true},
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
		Code    string `json:"Code"`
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
	if !balResp.Success && (balResp.Message != "" || balResp.Code != "") {
		return nil, fmt.Errorf("aliyun QueryAccountBalance failed (%s): %s", balResp.Code, balResp.Message)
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
	} else {
		warnings = append(warnings, "bill_overview: "+err.Error())
	}

	// 3. Optional Resource Package / CDT remaining traffic
	pkgNameByID := map[string]string{}
	if collector.CfgBool(cfg, "include_traffic_packages", true) {
		type aliyunPkgInst struct {
			InstanceID      string `json:"InstanceId"`
			PackageType     string `json:"PackageType"`
			Remark          string `json:"Remark"`
			Status          string `json:"Status"`
			ExpiryTime      string `json:"ExpiryTime"`
			TotalAmount     string `json:"TotalAmount"`
			RemainingAmount string `json:"RemainingAmount"`
			TotalAmountUnit string `json:"TotalAmountUnit"`
		}
		for page := 1; page <= 5; page++ {
			pkgRaw, err := c.callRPC(ctx, endpoint, ak, sk, "QueryResourcePackageInstances", map[string]string{
				"PageNum":  strconv.Itoa(page),
				"PageSize": "50",
			}, now)
			if err != nil {
				if page == 1 {
					warnings = append(warnings, "resource_packages: "+err.Error())
				}
				break
			}
			var pkgResp struct {
				Data struct {
					TotalCount int             `json:"TotalCount"`
					Instance   []aliyunPkgInst `json:"Instance"`
					Instances  struct {
						Instance []aliyunPkgInst `json:"Instance"`
					} `json:"Instances"`
				} `json:"Data"`
			}
			if json.Unmarshal(pkgRaw, &pkgResp) != nil {
				break
			}
			items := pkgResp.Data.Instances.Instance
			if len(items) == 0 {
				items = pkgResp.Data.Instance
			}
			for _, inst := range items {
				if id := strings.TrimSpace(inst.InstanceID); id != "" {
					if remark := strings.TrimSpace(inst.Remark); remark != "" {
						pkgNameByID[id] = remark
					}
				}
				if strings.EqualFold(strings.TrimSpace(inst.Status), "Expired") {
					continue
				}
				if collector.IsExpiredBeyondGrace(inst.ExpiryTime, now, 0) {
					continue
				}
				if !isAliyunTrafficPackage(inst.PackageType, inst.Remark) {
					continue
				}
				unit := strings.ToUpper(strings.TrimSpace(inst.TotalAmountUnit))
				tot, _ := strconv.ParseFloat(inst.TotalAmount, 64)
				rem, _ := strconv.ParseFloat(inst.RemainingAmount, 64)
				switch unit {
				case "TB":
					tot *= 1024
					rem *= 1024
				case "MB", "MIB":
					tot /= 1024
					rem /= 1024
				case "GB", "GIB":
				default:
					continue
				}
				res.TrafficTotalGB += tot
				res.TrafficRemainingGB += rem
			}
			if len(items) < 50 || (pkgResp.Data.TotalCount > 0 && page*50 >= pkgResp.Data.TotalCount) {
				break
			}
		}
	}

	// 4. Optional Domain List Sync
	syncDomains := collector.CfgBool(cfg, "sync_domains", true)
	if syncDomains {
		domEndpoint := c.DomainEndpoint
		if domEndpoint == "" {
			domEndpoint = "https://domain.aliyuncs.com/"
		}
		for page := 1; page <= 10; page++ {
			domRaw, err := c.callRPCVersion(ctx, domEndpoint, "2018-01-29", ak, sk, "QueryDomainList", map[string]string{
				"PageNum":  strconv.Itoa(page),
				"PageSize": "50",
			}, now)
			if err != nil {
				if page == 1 {
					warnings = append(warnings, "domains: "+err.Error())
				}
				break
			}
			var domResp struct {
				TotalItemNum int `json:"TotalItemNum"`
				Data         struct {
					Domain []struct {
						DomainName     string `json:"DomainName"`
						ExpirationDate string `json:"ExpirationDate"`
					} `json:"Domain"`
				} `json:"Data"`
			}
			if json.Unmarshal(domRaw, &domResp) != nil {
				break
			}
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
					Registrar: "aliyun",
					ExpiresAt: exp,
				})
			}
			if len(domResp.Data.Domain) < 50 || (domResp.TotalItemNum > 0 && page*50 >= domResp.TotalItemNum) {
				break
			}
		}
	}

	// 5. Optional Subscription Instances Sync + Enrichment
	instSubIdx := map[string]int{}
	instCreateTime := map[string]string{}
	ecsRegionIDs := map[string][]string{}
	swasRegionSet := map[string]bool{}
	if collector.CfgBool(cfg, "sync_instances", true) {
		for page := 1; page <= 5; page++ {
			instRaw, err := c.callRPC(ctx, endpoint, ak, sk, "QueryAvailableInstances", map[string]string{
				"SubscriptionType": "Subscription",
				"PageNum":          strconv.Itoa(page),
				"PageSize":         "100",
			}, now)
			if err != nil {
				if page == 1 {
					warnings = append(warnings, "instances: "+err.Error())
				}
				break
			}
			var instResp struct {
				Data struct {
					TotalCount   int `json:"TotalCount"`
					InstanceList []struct {
						InstanceID          string `json:"InstanceID"`
						ProductCode         string `json:"ProductCode"`
						ProductType         string `json:"ProductType"`
						Region              string `json:"Region"`
						Status              string `json:"Status"`
						SubStatus           string `json:"SubStatus"`
						CreateTime          string `json:"CreateTime"`
						EndTime             string `json:"EndTime"`
						RenewStatus         string `json:"RenewStatus"`
						RenewalDuration     int    `json:"RenewalDuration"`
						RenewalDurationUnit string `json:"RenewalDurationUnit"`
					} `json:"InstanceList"`
				} `json:"Data"`
			}
			if json.Unmarshal(instRaw, &instResp) != nil {
				break
			}
			for _, inst := range instResp.Data.InstanceList {
				id := strings.TrimSpace(inst.InstanceID)
				if id == "" {
					continue
				}
				if collector.IsTerminalInstanceStatus(inst.Status) ||
					collector.IsTerminalInstanceStatus(inst.SubStatus) ||
					collector.IsExpiredBeyondGrace(inst.EndTime, now, 30) {
					continue
				}
				cat := classifyAliyunCategory(inst.ProductCode, inst.ProductType, id)
				if cat == "domain" && syncDomains {
					continue
				}
				expDate := ""
				if len(inst.EndTime) >= 10 {
					expDate = inst.EndTime[:10]
				}
				if inst.CreateTime != "" {
					instCreateTime[id] = inst.CreateTime
				}
				name := pkgNameByID[id]
				if name == "" {
					if label := friendlyAliyunProduct(inst.ProductCode, inst.ProductType); label != "" {
						name = fmt.Sprintf("%s (%s)", label, id)
					} else {
						name = id
					}
				}
				reg := strings.TrimSpace(inst.Region)
				code := strings.ToLower(strings.TrimSpace(inst.ProductCode))
				ptype := strings.ToLower(strings.TrimSpace(inst.ProductType))
				if reg != "" {
					if code == "ecs" || ptype == "ecs" || strings.HasPrefix(strings.ToLower(id), "i-") {
						ecsRegionIDs[reg] = append(ecsRegionIDs[reg], id)
					}
					if code == "swas" || code == "ace_eweb" || ptype == "swas" || strings.Contains(ptype, "ace_eweb") {
						swasRegionSet[reg] = true
					}
				}
				instSubIdx[id] = len(syncedSubs)
				syncedSubs = append(syncedSubs, collector.SyncedSubscription{
					ExternalKey:     "inst:" + id,
					Name:            name,
					Category:        cat,
					Vendor:          "aliyun",
					Currency:        res.Currency,
					BillingCycle:    mapAliyunCycle(inst.RenewalDuration, inst.RenewalDurationUnit),
					NextRenewalDate: expDate,
					AutoRenew:       strings.EqualFold(inst.RenewStatus, "AutoRenewal"),
					LinkedEntity:    id,
				})
			}
			if len(instResp.Data.InstanceList) < 100 || (instResp.Data.TotalCount > 0 && page*100 >= instResp.Data.TotalCount) {
				break
			}
		}
	}

	// 5b. Graceful BSS DescribeInstanceBill enrichment (NickName / ProductName / PretaxAmount)
	bssNames := map[string]string{}
	if len(syncedSubs) > 0 {
		ibRaw, err := c.callRPC(ctx, endpoint, ak, sk, "DescribeInstanceBill", map[string]string{
			"BillingCycle": now.Format("2006-01"),
			"MaxResults":   "300",
		}, now)
		if err == nil {
			var ibResp struct {
				Data struct {
					Items []struct {
						InstanceID        string  `json:"InstanceID"`
						NickName          string  `json:"NickName"`
						ProductName       string  `json:"ProductName"`
						SubscriptionType  string  `json:"SubscriptionType"`
						PretaxAmount      float64 `json:"PretaxAmount"`
						PretaxGrossAmount float64 `json:"PretaxGrossAmount"`
						Currency          string  `json:"Currency"`
					} `json:"Items"`
				} `json:"Data"`
			}
			if json.Unmarshal(ibRaw, &ibResp) == nil {
				billAmtByID := map[string]float64{}
				for _, it := range ibResp.Data.Items {
					id := strings.TrimSpace(it.InstanceID)
					if id == "" {
						continue
					}
					if nick := strings.TrimSpace(it.NickName); nick != "" && !strings.EqualFold(nick, id) {
						if bssNames[id] == "" {
							bssNames[id] = nick
						}
					}
					if it.SubscriptionType != "" && !strings.EqualFold(it.SubscriptionType, "Subscription") {
						continue
					}
					amt := it.PretaxAmount
					if amt <= 0 {
						amt = it.PretaxGrossAmount
					}
					if amt > 0 {
						billAmtByID[id] += amt
					}
				}
				for id, amt := range billAmtByID {
					if idx, ok := instSubIdx[id]; ok && syncedSubs[idx].Amount == 0 && amt > 0 {
						syncedSubs[idx].Amount = collector.Round2(amt)
					}
				}
			}
		} else {
			warnings = append(warnings, "instance_bill: "+err.Error())
		}
	}

	// 5c. Graceful ECS DescribeInstances name enrichment
	ecsNames := map[string]string{}
	if len(ecsRegionIDs) > 0 {
		regs := make([]string, 0, len(ecsRegionIDs))
		for reg := range ecsRegionIDs {
			regs = append(regs, reg)
		}
		sort.Strings(regs)
		for _, reg := range regs {
			if !aliyunRegionRe.MatchString(reg) {
				warnings = append(warnings, "ecs("+reg+"): invalid region")
				continue
			}
			ecsEP := c.ECSEndpoint
			if ecsEP == "" {
				ecsEP = fmt.Sprintf("https://ecs.%s.aliyuncs.com/", reg)
			}
			allIDs := ecsRegionIDs[reg]
			for start := 0; start < len(allIDs); start += 100 {
				end := start + 100
				if end > len(allIDs) {
					end = len(allIDs)
				}
				idsJSON, _ := json.Marshal(allIDs[start:end])
				ecsRaw, err := c.callRPCVersion(ctx, ecsEP, "2014-05-26", ak, sk, "DescribeInstances", map[string]string{
					"RegionId":    reg,
					"InstanceIds": string(idsJSON),
					"PageSize":    "100",
				}, now)
				if err != nil {
					warnings = append(warnings, "ecs("+reg+"): "+err.Error())
					break
				}
				var ecsResp struct {
					Instances struct {
						Instance []struct {
							InstanceID   string `json:"InstanceId"`
							InstanceName string `json:"InstanceName"`
							HostName     string `json:"HostName"`
						} `json:"Instance"`
					} `json:"Instances"`
				}
				if json.Unmarshal(ecsRaw, &ecsResp) == nil {
					for _, inst := range ecsResp.Instances.Instance {
						id := strings.TrimSpace(inst.InstanceID)
						if id == "" {
							continue
						}
						n := strings.TrimSpace(inst.InstanceName)
						if n == "" {
							n = strings.TrimSpace(inst.HostName)
						}
						if n != "" {
							ecsNames[id] = n
						}
					}
				}
			}
		}
	}

	// 5d. Graceful SWAS ListInstances + ListInstancesTrafficPackages (2020-06-01)
	swasNames := map[string]string{}
	var traffic []collector.TrafficQuotaItem
	enableSWAS := collector.CfgBool(cfg, "enable_swas", true)
	skipTrafficReplace := !enableSWAS
	if enableSWAS {
		for _, r := range strings.Split(collector.CfgString(cfg, "swas_regions", ""), ",") {
			if r = strings.TrimSpace(r); r != "" {
				swasRegionSet[r] = true
			}
		}
		swasRegions := make([]string, 0, len(swasRegionSet))
		for reg := range swasRegionSet {
			swasRegions = append(swasRegions, reg)
		}
		sort.Strings(swasRegions)

		const gib = 1024.0 * 1024.0 * 1024.0
		seenSWAS := map[string]bool{}
		swasSuccessRegions := 0
		for _, reg := range swasRegions {
			if !aliyunRegionRe.MatchString(reg) {
				warnings = append(warnings, "swas("+reg+"): invalid region")
				continue
			}
			swasEP := c.SWASEndpoint
			if swasEP == "" {
				swasEP = fmt.Sprintf("https://swas.%s.aliyuncs.com/", reg)
			}
			listRaw, err := c.callRPCVersion(ctx, swasEP, "2020-06-01", ak, sk, "ListInstances", map[string]string{
				"RegionId": reg,
				"PageSize": "100",
			}, now)
			if err != nil {
				warnings = append(warnings, "swas("+reg+"): "+err.Error())
				continue
			}
			var listResp struct {
				Instances []struct {
					InstanceID   string `json:"InstanceId"`
					InstanceName string `json:"InstanceName"`
					RegionID     string `json:"RegionId"`
					CreationTime string `json:"CreationTime"`
					ExpiredTime  string `json:"ExpiredTime"`
					Status       string `json:"Status"`
					ResourceSpec struct {
						CPU       float64 `json:"Cpu"`
						Memory    float64 `json:"Memory"`
						DiskSize  float64 `json:"DiskSize"`
						Bandwidth float64 `json:"Bandwidth"`
						Flow      float64 `json:"Flow"`
					} `json:"ResourceSpec"`
				} `json:"Instances"`
			}
			if err := json.Unmarshal(listRaw, &listResp); err != nil {
				warnings = append(warnings, "swas("+reg+"): "+err.Error())
				continue
			}
			swasSuccessRegions++

			ids := make([]string, 0, len(listResp.Instances))
			for _, inst := range listResp.Instances {
				if id := strings.TrimSpace(inst.InstanceID); id != "" && !seenSWAS[id] {
					ids = append(ids, id)
				}
			}
			usageByID := map[string]float64{}
			if len(ids) > 0 {
				idsJSON, _ := json.Marshal(ids)
				tpRaw, err := c.callRPCVersion(ctx, swasEP, "2020-06-01", ak, sk, "ListInstancesTrafficPackages", map[string]string{
					"RegionId":    reg,
					"InstanceIds": string(idsJSON),
				}, now)
				if err != nil {
					warnings = append(warnings, "swas_traffic("+reg+"): "+err.Error())
				} else {
					var tpResp struct {
						InstanceTrafficPackageUsages []struct {
							InstanceID      string  `json:"InstanceId"`
							TrafficUsed     float64 `json:"TrafficUsed"`
							TrafficOverflow float64 `json:"TrafficOverflow"`
						} `json:"InstanceTrafficPackageUsages"`
					}
					if json.Unmarshal(tpRaw, &tpResp) == nil {
						for _, u := range tpResp.InstanceTrafficPackageUsages {
							if id := strings.TrimSpace(u.InstanceID); id != "" {
								usageByID[id] = (u.TrafficUsed + u.TrafficOverflow) / gib
							}
						}
					}
				}
			}

			for _, inst := range listResp.Instances {
				id := strings.TrimSpace(inst.InstanceID)
				if id == "" || seenSWAS[id] {
					continue
				}
				seenSWAS[id] = true
				if collector.IsTerminalInstanceStatus(inst.Status) || collector.IsExpiredBeyondGrace(inst.ExpiredTime, now, 30) {
					continue
				}
				if n := strings.TrimSpace(inst.InstanceName); n != "" {
					swasNames[id] = n
				}
				created := inst.CreationTime
				if created == "" {
					created = instCreateTime[id]
				}
				resetDay := parseAliyunDay(created)
				if resetDay == 0 {
					resetDay = 1
				}
				pStartT, pEndT := renewal.MonthlyCycleWindow(resetDay, now)
				pStart := pStartT.Format("2006-01-02")
				pEnd := pEndT.Format("2006-01-02")
				expDate := ""
				if len(inst.ExpiredTime) >= 10 {
					expDate = inst.ExpiredTime[:10]
				}
				quotaGB := inst.ResourceSpec.Flow
				usedGB := collector.Round2(usageByID[id])
				displayName := swasNames[id]
				if displayName == "" {
					displayName = bssNames[id]
				}
				if displayName == "" {
					displayName = id
				}
				traffic = append(traffic, collector.TrafficQuotaItem{
					ServerID:    id,
					ServerName:  displayName,
					UsedGB:      usedGB,
					QuotaGB:     collector.Round2(quotaGB), // 0 means unlimited / bandwidth-billed
					TrafficMode: "both",
					PeriodStart: pStart,
					PeriodEnd:   pEnd,
				})
				if quotaGB > 0 {
					res.TrafficTotalGB += quotaGB
					res.TrafficRemainingGB += math.Max(0, quotaGB-usedGB)
				}
				if idx, ok := instSubIdx[id]; ok {
					syncedSubs[idx].Category = "vps"
					if quotaGB > 0 {
						syncedSubs[idx].TrafficQuotaGB = collector.Round2(quotaGB)
					}
					if resetDay > 0 {
						syncedSubs[idx].TrafficResetDay = resetDay
					}
					if syncedSubs[idx].NextRenewalDate == "" && expDate != "" {
						syncedSubs[idx].NextRenewalDate = expDate
					}
				} else if collector.CfgBool(cfg, "sync_instances", true) {
					name := swasNames[id]
					if name == "" {
						name = fmt.Sprintf("SWAS (%s)", id)
					}
					instSubIdx[id] = len(syncedSubs)
					syncedSubs = append(syncedSubs, collector.SyncedSubscription{
						ExternalKey:     "inst:" + id,
						Name:            name,
						Category:        "vps",
						Vendor:          "aliyun",
						Currency:        res.Currency,
						NextRenewalDate: expDate,
						LinkedEntity:    id,
						TrafficQuotaGB:  collector.Round2(quotaGB),
						TrafficResetDay: resetDay,
					})
				}
			}
		}
		if len(swasRegions) > 0 && swasSuccessRegions == 0 {
			skipTrafficReplace = true
		}
	}

	// Apply display name priority: SWAS/ECS InstanceName -> BSS NickName -> package Remark -> existing fallback
	for i := range syncedSubs {
		id := syncedSubs[i].LinkedEntity
		switch {
		case swasNames[id] != "":
			syncedSubs[i].Name = swasNames[id]
		case ecsNames[id] != "":
			syncedSubs[i].Name = ecsNames[id]
		case bssNames[id] != "":
			syncedSubs[i].Name = bssNames[id]
		case pkgNameByID[id] != "":
			syncedSubs[i].Name = pkgNameByID[id]
		}
	}

	return &collector.CollectResult{
		Category:           "cloud",
		Summary:            fmt.Sprintf("Aliyun balance %.2f %s, MTD %.2f %s", res.Balance, res.Currency, res.MTDSpend, res.Currency),
		Cloud:              res,
		Domains:            domains,
		Subscriptions:      syncedSubs,
		Traffic:            traffic,
		SkipTrafficReplace: skipTrafficReplace,
		Warnings:           warnings,
	}, nil
}

func isAliyunTrafficPackage(pkgType, remark string) bool {
	s := strings.ToLower(pkgType + " " + remark)
	for _, kw := range []string{"traffic", "flow", "cdt", "cdn", "transfer", "bandwidth", "流量", "带宽"} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func parseAliyunDay(raw string) int {
	s := strings.TrimSpace(raw)
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			if d := t.Day(); d >= 1 && d <= 31 {
				return d
			}
		}
	}
	return 0
}

func mapAliyunCycle(duration int, unit string) string {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "y", "year":
		switch duration {
		case 1:
			return "annual"
		case 2:
			return "biennial"
		case 3:
			return "triennial"
		}
	case "m", "month":
		switch duration {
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

func classifyAliyunCategory(productCode, productType, instanceID string) string {
	code := strings.ToLower(strings.TrimSpace(productCode))
	ptype := strings.ToLower(strings.TrimSpace(productType))
	id := strings.ToLower(strings.TrimSpace(instanceID))
	switch {
	case code == "ecs" || code == "swas" || code == "ace_eweb" || code == "ens" || code == "eci" ||
		ptype == "ecs" || ptype == "swas" || strings.Contains(ptype, "ace_eweb") || strings.HasPrefix(id, "i-"):
		return "vps"
	case strings.Contains(code, "domain") || strings.Contains(ptype, "domain"):
		return "domain"
	case strings.HasPrefix(code, "mpapi") || strings.Contains(code, "market"):
		return "saas"
	default:
		return "cloud_fixed"
	}
}

func friendlyAliyunProduct(productCode, productType string) string {
	code := strings.ToLower(strings.TrimSpace(productCode))
	switch code {
	case "ace_eweb", "swas":
		return "SWAS"
	case "ecs":
		return "ECS"
	case "rds":
		return "RDS"
	case "redis", "kvstore":
		return "Redis"
	case "oss":
		return "OSS"
	case "cdn":
		return "CDN"
	case "slb", "alb", "nlb":
		return "SLB"
	case "domain":
		return "Domain"
	case "dns", "alidns":
		return "DNS"
	case "":
		return strings.ToUpper(strings.TrimSpace(productType))
	default:
		return strings.ToUpper(strings.TrimSpace(productCode))
	}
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
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), ak, sk))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), ak, sk), 300))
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
