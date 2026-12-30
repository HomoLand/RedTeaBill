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
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

type tcError struct {
	Code    string `json:"Code"`
	Message string `json:"Message"`
}

type lhInstance struct {
	InstanceId    string `json:"InstanceId"`
	InstanceName  string `json:"InstanceName"`
	InstanceState string `json:"InstanceState"`
	BundleId      string `json:"BundleId"`
	CreatedTime   string `json:"CreatedTime"`
	ExpiredTime   string `json:"ExpiredTime"`
	RenewFlag     string `json:"RenewFlag"`
}

type lhTrafficPkg struct {
	TrafficPackageTotal     float64 `json:"TrafficPackageTotal"`
	TrafficPackageRemaining float64 `json:"TrafficPackageRemaining"`
	TrafficUsed             float64 `json:"TrafficUsed"`
	StartTime               string  `json:"StartTime"`
	EndTime                 string  `json:"EndTime"`
}

type lhInstanceTraffic struct {
	InstanceId        string         `json:"InstanceId"`
	TrafficPackageSet []lhTrafficPkg `json:"TrafficPackageSet"`
}

var tencentRegionRe = regexp.MustCompile(`^[a-zA-Z0-9-]+$`)

func isValidTencentRegion(reg string) bool {
	r := strings.TrimSpace(reg)
	return r != "" && !strings.EqualFold(r, "ap-others") && tencentRegionRe.MatchString(r)
}

func isLighthouseTerminalState(state string) bool {
	s := strings.ToLower(strings.TrimSpace(state))
	if collector.IsTerminalInstanceStatus(s) {
		return true
	}
	switch s {
	case "shutdown", "terminating", "launch_failed":
		return true
	default:
		return false
	}
}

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
		DisplayNameZh: "腾讯云",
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
			{Key: "site", Label: "Site", LabelZh: "站点", Type: "select", Default: "cn", Section: "auth", FullWidth: true, Options: []collector.Option{
				{Value: "cn", Label: "China (CNY)", LabelZh: "国内站 (CNY)"},
				{Value: "intl", Label: "International (USD)", LabelZh: "国际站 (USD)"},
			}},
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

	site := strings.ToLower(collector.CfgString(cfg, "site", "cn"))
	if site != "intl" {
		site = "cn"
	}
	res := &collector.CloudResult{
		Currency: "CNY",
		Extra:    map[string]any{"site": site},
	}
	if site == "intl" {
		res.Currency = "USD"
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

	// 1b. Optional Unused Vouchers (paginated)
	if collector.CfgBool(cfg, "include_credits", true) {
		const vLimit = 100
		for page := 0; page < 5; page++ {
			offset := page * vLimit
			vBody := fmt.Sprintf(`{"Limit":%d,"Offset":%d,"Status":"unUsed"}`, vLimit, offset)
			vRaw, err := c.callTC3(ctx, billingURL, "billing", "2018-07-09", "DescribeVoucherInfo", "", sid, skey, vBody, now)
			if err != nil {
				if page == 0 {
					warnings = append(warnings, "vouchers: "+err.Error())
				}
				break
			}
			var vResp struct {
				Response struct {
					TotalCount   int    `json:"TotalCount"`
					Unit         string `json:"Unit"`
					VoucherInfos []struct {
						Balance float64 `json:"Balance"`
						Unit    string  `json:"Unit"`
					} `json:"VoucherInfos"`
				} `json:"Response"`
			}
			if json.Unmarshal(vRaw, &vResp) != nil {
				break
			}
			for _, v := range vResp.Response.VoucherInfos {
				unit := v.Unit
				if unit == "" {
					unit = vResp.Response.Unit
				}
				res.CreditBalance += scaleVoucherUnit(v.Balance, unit)
			}
			if len(vResp.Response.VoucherInfos) < vLimit || (vResp.Response.TotalCount > 0 && offset+len(vResp.Response.VoucherInfos) >= vResp.Response.TotalCount) {
				break
			}
		}
		res.Balance = res.CashBalance + res.CreditBalance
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
						Currency: res.Currency,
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
	} else {
		warnings = append(warnings, "bill_summary: "+err.Error())
	}

	// 3. Optional Renew Instances Sync (run before Lighthouse traffic so names & regions can be attached)
	syncDomains := collector.CfgBool(cfg, "sync_domains", true)
	syncInstances := collector.CfgBool(cfg, "sync_instances", true)
	instNameByID := map[string]string{}
	instSubIdx := map[string]int{}
	knownRegions := map[string]bool{}
	if syncInstances {
		nextToken := ""
		for page := 0; page < 5; page++ {
			payload := `{"MaxResults":100}`
			if nextToken != "" {
				b, _ := json.Marshal(map[string]any{"MaxResults": 100, "NextToken": nextToken})
				payload = string(b)
			}
			rRaw, err := c.callTC3(ctx, billingURL, "billing", "2018-07-09", "DescribeRenewInstances", "", sid, skey, payload, now)
			if err != nil {
				warnings = append(warnings, "instances: "+err.Error())
				break
			}
			if len(bytes.TrimSpace(rRaw)) == 0 {
				break
			}
			var rResp struct {
				Response struct {
					NextToken    string   `json:"NextToken"`
					Error        *tcError `json:"Error"`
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
			if err := json.Unmarshal(rRaw, &rResp); err != nil {
				warnings = append(warnings, "instances: "+err.Error())
				break
			}
			if rResp.Response.Error != nil {
				warnings = append(warnings, fmt.Sprintf("instances: %s: %s", rResp.Response.Error.Code, rResp.Response.Error.Message))
				break
			}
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
				if reg := strings.TrimSpace(inst.RegionCode); isValidTencentRegion(reg) && isTencentLighthouse(inst.ProductCode, inst.SubProductCode, inst.ProductName, inst.InstanceId) {
					knownRegions[reg] = true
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
					Currency:        res.Currency,
					Amount:          inst.Fee,
					BillingCycle:    mapTencentCycle(cycleSpan, cycleUnit),
					NextRenewalDate: expDate,
					AutoRenew:       strings.EqualFold(inst.RenewFlag, "NOTIFY_AND_AUTO_RENEW"),
					LinkedEntity:    inst.InstanceId,
				})
			}
			nt := strings.TrimSpace(rResp.Response.NextToken)
			if nt == "" || len(rResp.Response.InstanceList) == 0 {
				break
			}
			nextToken = nt
		}
	}

	// 4. Optional Lighthouse Instances + Traffic Packages (supports unlimited-traffic / 锐驰型 plans)
	var traffic []collector.TrafficQuotaItem
	enableLH := collector.CfgBool(cfg, "enable_lighthouse", true)
	skipTrafficReplace := !enableLH
	if enableLH {
		lhURL := c.LighthouseEndpoint
		if lhURL == "" {
			lhURL = "https://lighthouse.tencentcloudapi.com/"
		}
		explicitRegions := false
		for _, r := range strings.Split(collector.CfgString(cfg, "lighthouse_regions", ""), ",") {
			if r = strings.TrimSpace(r); r != "" {
				if !isValidTencentRegion(r) {
					warnings = append(warnings, "lighthouse("+r+"): invalid region")
					continue
				}
				explicitRegions = true
				knownRegions[r] = true
			}
		}
		scanRegionSet := map[string]string{} // lowercase -> original
		knownRegionLower := map[string]bool{}
		for r := range knownRegions {
			key := strings.ToLower(strings.TrimSpace(r))
			if key != "" {
				knownRegionLower[key] = true
				if _, ok := scanRegionSet[key]; !ok {
					scanRegionSet[key] = strings.TrimSpace(r)
				}
			}
		}
		if !explicitRegions {
			regRaw, err := c.callTC3(ctx, lhURL, "lighthouse", "2020-03-24", "DescribeRegions", "", sid, skey, "{}", now)
			if err != nil {
				if len(scanRegionSet) == 0 {
					warnings = append(warnings, "lighthouse_regions: "+err.Error())
				}
			} else if len(bytes.TrimSpace(regRaw)) > 0 {
				var regResp struct {
					Response struct {
						Error     *tcError `json:"Error"`
						RegionSet []struct {
							Region      string `json:"Region"`
							RegionState string `json:"RegionState"`
						} `json:"RegionSet"`
					} `json:"Response"`
				}
				if err := json.Unmarshal(regRaw, &regResp); err != nil {
					if len(scanRegionSet) == 0 {
						warnings = append(warnings, "lighthouse_regions: "+err.Error())
					}
				} else if regResp.Response.Error != nil {
					if len(scanRegionSet) == 0 {
						warnings = append(warnings, fmt.Sprintf("lighthouse_regions: %s: %s", regResp.Response.Error.Code, regResp.Response.Error.Message))
					}
				} else {
					for _, ri := range regResp.Response.RegionSet {
						reg := strings.TrimSpace(ri.Region)
						if !isValidTencentRegion(reg) {
							continue
						}
						if ri.RegionState != "" && !strings.EqualFold(ri.RegionState, "AVAILABLE") {
							continue
						}
						key := strings.ToLower(reg)
						if _, ok := scanRegionSet[key]; !ok {
							scanRegionSet[key] = reg
						}
					}
				}
			}
		}

		regions := make([]string, 0, len(scanRegionSet))
		for _, r := range scanRegionSet {
			regions = append(regions, r)
		}
		sort.Strings(regions)

		type regionScanResult struct {
			region      string
			instances   []lhInstance
			instOK      bool
			instErr     error
			trafficSets []lhInstanceTraffic
			tpOK        bool
			tpErr       error
		}
		regionResults := make([]regionScanResult, len(regions))
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		for i, reg := range regions {
			wg.Add(1)
			go func(idx int, region string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				rr := regionScanResult{region: region}
				isKnown := knownRegionLower[strings.ToLower(region)]

				// 4a. Query DescribeInstances so unlimited-traffic (锐驰型) instances without traffic packages are discovered
				for page := 0; page < 5; page++ {
					offset := page * 100
					payload := fmt.Sprintf(`{"Limit":100,"Offset":%d}`, offset)
					instRaw, err := c.callTC3(ctx, lhURL, "lighthouse", "2020-03-24", "DescribeInstances", region, sid, skey, payload, now)
					if err != nil {
						rr.instOK = false
						rr.instErr = err
						break
					}
					if len(bytes.TrimSpace(instRaw)) == 0 {
						// Minimal mocks without a DescribeInstances handler fall back quietly to traffic packages.
						rr.instOK = false
						break
					}
					var instResp struct {
						Response struct {
							TotalCount  int          `json:"TotalCount"`
							Error       *tcError     `json:"Error"`
							InstanceSet []lhInstance `json:"InstanceSet"`
						} `json:"Response"`
					}
					if err := json.Unmarshal(instRaw, &instResp); err != nil {
						rr.instOK = false
						rr.instErr = err
						break
					}
					if instResp.Response.Error != nil {
						rr.instOK = false
						rr.instErr = fmt.Errorf("tencent API %s: %s", instResp.Response.Error.Code, instResp.Response.Error.Message)
						break
					}
					rr.instOK = true
					for _, inst := range instResp.Response.InstanceSet {
						if strings.TrimSpace(inst.InstanceId) == "" {
							continue
						}
						if isLighthouseTerminalState(inst.InstanceState) || collector.IsExpiredBeyondGrace(inst.ExpiredTime, now, 30) {
							continue
						}
						rr.instances = append(rr.instances, inst)
					}
					if len(instResp.Response.InstanceSet) == 0 {
						break
					}
					if instResp.Response.TotalCount > 0 {
						if offset+len(instResp.Response.InstanceSet) >= instResp.Response.TotalCount {
							break
						}
					} else if len(instResp.Response.InstanceSet) < 100 {
						break
					}
				}

				// 4b. Skip empty regions discovered solely via DescribeRegions to minimize API calls
				if len(rr.instances) > 0 || !rr.instOK || isKnown {
					for page := 0; page < 5; page++ {
						offset := page * 100
						payload := `{"Limit":100}`
						if offset > 0 {
							payload = fmt.Sprintf(`{"Limit":100,"Offset":%d}`, offset)
						}
						lhRaw, err := c.callTC3(ctx, lhURL, "lighthouse", "2020-03-24", "DescribeInstancesTrafficPackages", region, sid, skey, payload, now)
						if err != nil {
							rr.tpOK = false
							rr.tpErr = err
							break
						}
						var lhResp struct {
							Response struct {
								TotalCount                int                 `json:"TotalCount"`
								Error                     *tcError            `json:"Error"`
								InstanceTrafficPackageSet []lhInstanceTraffic `json:"InstanceTrafficPackageSet"`
							} `json:"Response"`
						}
						if err := json.Unmarshal(lhRaw, &lhResp); err != nil {
							rr.tpOK = false
							rr.tpErr = err
							break
						}
						if lhResp.Response.Error != nil {
							rr.tpOK = false
							rr.tpErr = fmt.Errorf("tencent API %s: %s", lhResp.Response.Error.Code, lhResp.Response.Error.Message)
							break
						}
						rr.tpOK = true
						rr.trafficSets = append(rr.trafficSets, lhResp.Response.InstanceTrafficPackageSet...)
						if len(lhResp.Response.InstanceTrafficPackageSet) == 0 {
							break
						}
						if lhResp.Response.TotalCount > 0 {
							if offset+len(lhResp.Response.InstanceTrafficPackageSet) >= lhResp.Response.TotalCount {
								break
							}
						} else if len(lhResp.Response.InstanceTrafficPackageSet) < 100 {
							break
						}
					}
				}

				regionResults[idx] = rr
			}(i, reg)
		}
		wg.Wait()

		const gib = 1024.0 * 1024.0 * 1024.0
		aggregatePackages := func(pkgs []lhTrafficPkg) (instTotal, instUsed float64, pStart, pEnd string) {
			for _, tp := range pkgs {
				if tp.TrafficPackageTotal > 0 {
					res.TrafficTotalGB += tp.TrafficPackageTotal / gib
					instTotal += tp.TrafficPackageTotal / gib
				}
				if tp.TrafficPackageRemaining > 0 {
					res.TrafficRemainingGB += tp.TrafficPackageRemaining / gib
				}
				if tp.TrafficUsed > 0 {
					instUsed += tp.TrafficUsed / gib
				} else if tp.TrafficPackageTotal > 0 {
					instUsed += math.Max(0, tp.TrafficPackageTotal-tp.TrafficPackageRemaining) / gib
				}
				if pStart == "" && len(tp.StartTime) >= 10 {
					pStart = tp.StartTime[:10]
				}
				if pEnd == "" && len(tp.EndTime) >= 10 {
					pEnd = tp.EndTime[:10]
				}
			}
			return instTotal, instUsed, pStart, pEnd
		}

		seenInst := map[string]bool{}
		lhSuccessRegions := 0
		lhFailedRegions := 0
		for _, r := range regionResults {
			if r.tpErr != nil {
				warnings = append(warnings, "lighthouse("+r.region+"): "+r.tpErr.Error())
			} else if r.instErr != nil {
				warnings = append(warnings, "lighthouse_instances("+r.region+"): "+r.instErr.Error())
			}
			if r.tpOK || (r.instOK && len(r.instances) > 0) {
				lhSuccessRegions++
			} else if r.tpErr != nil || r.instErr != nil {
				lhFailedRegions++
			}

			tpByInst := map[string][]lhTrafficPkg{}
			tpOrder := make([]string, 0, len(r.trafficSets))
			for _, ts := range r.trafficSets {
				id := strings.TrimSpace(ts.InstanceId)
				if id == "" {
					continue
				}
				if _, exists := tpByInst[id]; !exists {
					tpOrder = append(tpOrder, id)
				}
				tpByInst[id] = append(tpByInst[id], ts.TrafficPackageSet...)
			}

			// First pass: every active instance from DescribeInstances (includes 锐驰型 / unlimited plans omitted from TrafficPackages)
			for _, inst := range r.instances {
				instID := strings.TrimSpace(inst.InstanceId)
				if instID == "" || seenInst[instID] {
					continue
				}
				seenInst[instID] = true

				instTotal, instUsed, pStart, pEnd := aggregatePackages(tpByInst[instID])
				resetDay := parseResetDay(pStart)
				if resetDay == 0 {
					resetDay = parseResetDay(inst.CreatedTime)
				}
				if resetDay == 0 {
					resetDay = 1
				}
				if pStart == "" || pEnd == "" {
					ps, pe := renewal.MonthlyCycleWindow(resetDay, now)
					if pStart == "" {
						pStart = ps.Format("2006-01-02")
					}
					if pEnd == "" {
						pEnd = pe.Format("2006-01-02")
					}
				}
				displayName := strings.TrimSpace(instNameByID[instID])
				if displayName == "" || strings.EqualFold(displayName, instID) {
					if n := strings.TrimSpace(inst.InstanceName); n != "" {
						displayName = n
					}
				}
				if displayName == "" {
					displayName = instID
				}
				roundedQuota := collector.Round2(instTotal)
				traffic = append(traffic, collector.TrafficQuotaItem{
					ServerID:    instID,
					ServerName:  displayName,
					UsedGB:      collector.Round2(instUsed),
					QuotaGB:     roundedQuota, // 0 means unlimited / bandwidth-billed (e.g. 锐驰型)
					TrafficMode: "both",
					PeriodStart: pStart,
					PeriodEnd:   pEnd,
				})
				expDate := ""
				if len(inst.ExpiredTime) >= 10 {
					expDate = inst.ExpiredTime[:10]
				}
				if idx, ok := instSubIdx[instID]; ok {
					syncedSubs[idx].Category = "vps"
					if (strings.TrimSpace(syncedSubs[idx].Name) == "" || strings.EqualFold(strings.TrimSpace(syncedSubs[idx].Name), instID)) && displayName != "" {
						syncedSubs[idx].Name = displayName
					}
					if roundedQuota > 0 {
						syncedSubs[idx].TrafficQuotaGB = roundedQuota
					}
					if resetDay > 0 {
						syncedSubs[idx].TrafficResetDay = resetDay
					}
					if syncedSubs[idx].NextRenewalDate == "" && expDate != "" {
						syncedSubs[idx].NextRenewalDate = expDate
					}
				} else if syncInstances {
					instSubIdx[instID] = len(syncedSubs)
					syncedSubs = append(syncedSubs, collector.SyncedSubscription{
						ExternalKey:     "inst:" + instID,
						Name:            displayName,
						Category:        "vps",
						Vendor:          "tencent",
						Currency:        res.Currency,
						NextRenewalDate: expDate,
						AutoRenew:       strings.EqualFold(inst.RenewFlag, "NOTIFY_AND_AUTO_RENEW"),
						LinkedEntity:    instID,
						TrafficQuotaGB:  roundedQuota,
						TrafficResetDay: resetDay,
					})
				}
			}

			// Second pass: instances returned by DescribeInstancesTrafficPackages not seen in DescribeInstances
			for _, instID := range tpOrder {
				if seenInst[instID] {
					continue
				}
				seenInst[instID] = true

				instTotal, instUsed, pStart, pEnd := aggregatePackages(tpByInst[instID])
				sName := strings.TrimSpace(instNameByID[instID])
				if sName == "" {
					sName = instID
				}
				roundedQuota := collector.Round2(instTotal)
				traffic = append(traffic, collector.TrafficQuotaItem{
					ServerID:    instID,
					ServerName:  sName,
					UsedGB:      collector.Round2(instUsed),
					QuotaGB:     roundedQuota, // 0 means unlimited / bandwidth-billed
					TrafficMode: "both",
					PeriodStart: pStart,
					PeriodEnd:   pEnd,
				})
				if idx, ok := instSubIdx[instID]; ok {
					syncedSubs[idx].Category = "vps"
					if roundedQuota > 0 {
						syncedSubs[idx].TrafficQuotaGB = roundedQuota
					}
					if rd := parseResetDay(pStart); rd > 0 {
						syncedSubs[idx].TrafficResetDay = rd
					}
				}
			}
		}
		if lhSuccessRegions == 0 && lhFailedRegions > 0 {
			skipTrafficReplace = true
		}
	}

	// 5. Optional Domain List Sync (paginated)
	if syncDomains {
		domURL := c.DomainEndpoint
		if domURL == "" {
			domURL = "https://domain.tencentcloudapi.com/"
		}
		const dLimit = 100
		for page := 0; page < 5; page++ {
			offset := page * dLimit
			dBody := fmt.Sprintf(`{"Limit":%d,"Offset":%d}`, dLimit, offset)
			domRaw, err := c.callTC3(ctx, domURL, "domain", "2018-08-08", "DescribeDomainNameList", "", sid, skey, dBody, now)
			if err != nil {
				if page == 0 {
					warnings = append(warnings, "domains: "+err.Error())
				}
				break
			}
			var domResp struct {
				Response struct {
					AllCount  int      `json:"AllCount"`
					Error     *tcError `json:"Error"`
					DomainSet []struct {
						DomainName     string `json:"DomainName"`
						ExpirationDate string `json:"ExpirationDate"`
						AutoRenewFlag  int    `json:"AutoRenewFlag"`
					} `json:"DomainSet"`
				} `json:"Response"`
			}
			if json.Unmarshal(domRaw, &domResp) != nil {
				break
			}
			if domResp.Response.Error != nil {
				if page == 0 {
					warnings = append(warnings, fmt.Sprintf("domains: %s: %s", domResp.Response.Error.Code, domResp.Response.Error.Message))
				}
				break
			}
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
			if len(domResp.Response.DomainSet) < dLimit || (domResp.Response.AllCount > 0 && offset+len(domResp.Response.DomainSet) >= domResp.Response.AllCount) {
				break
			}
		}
	}

	return &collector.CollectResult{
		Category:           "cloud",
		Summary:            fmt.Sprintf("Tencent (%s) balance %.2f %s, MTD %.2f %s", site, res.Balance, res.Currency, res.MTDSpend, res.Currency),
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
		strings.Contains(name, "轻量") ||
		strings.Contains(name, "锐驰")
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
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), secretID, secretKey))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, collector.Truncate(collector.RedactSecrets(string(raw), secretID, secretKey), 300))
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
