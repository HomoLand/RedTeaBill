package metrics

import (
	"context"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/HomoLand/RedTeaBill/internal/currency"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

// Provider supplies current summary metrics computed from DB & FX state.
type Provider struct {
	Store       *db.DB
	FX          *currency.Service
	BaseCur     func(context.Context) string
	MonthlyBudg func(context.Context) float64
	ElecKWh30d  func(context.Context) float64
	ElecCost30d func(context.Context) float64
}

// Collector implements prometheus.Collector exposing strictly low-cardinality metrics.
type Collector struct {
	p *Provider

	monthlyTotalCost   *prometheus.Desc
	monthlyBudget      *prometheus.Desc
	subMonthlyCost     *prometheus.Desc
	subCount           *prometheus.Desc
	subDaysUntil       *prometheus.Desc
	elecKWh30d         *prometheus.Desc
	elecCost30d        *prometheus.Desc
	vpsTrafficUsed     *prometheus.Desc
	vpsTrafficQuota    *prometheus.Desc
	vpsTrafficRatio    *prometheus.Desc
	cloudBalance       *prometheus.Desc
	cloudCreditBalance *prometheus.Desc
	cloudMTDSpend      *prometheus.Desc
	cloudSyncSuccess   *prometheus.Desc
	cloudLastSyncTS    *prometheus.Desc
	domainDaysExpiry   *prometheus.Desc
	aiCreditBalance    *prometheus.Desc
}

func NewCollector(p *Provider) *Collector {
	return &Collector{
		p: p,
		monthlyTotalCost: prometheus.NewDesc(
			"finops_monthly_total_cost", "Total all-in monthly spend in base currency.", []string{"currency"}, nil),
		monthlyBudget: prometheus.NewDesc(
			"finops_monthly_budget", "Configured monthly budget in base currency.", []string{"currency"}, nil),
		subMonthlyCost: prometheus.NewDesc(
			"finops_subscription_monthly_cost", "Normalized monthly amortized subscription cost by category.", []string{"category", "currency"}, nil),
		subCount: prometheus.NewDesc(
			"finops_subscription_count", "Active subscription count by category.", []string{"category"}, nil),
		subDaysUntil: prometheus.NewDesc(
			"finops_subscription_days_until_renewal", "Days remaining until next renewal.", []string{"name", "category", "vendor"}, nil),
		elecKWh30d: prometheus.NewDesc(
			"finops_electricity_kwh_30d", "Homelab 30-day energy consumption in kWh.", nil, nil),
		elecCost30d: prometheus.NewDesc(
			"finops_electricity_cost_30d", "Homelab 30-day electricity cost in base currency.", []string{"currency"}, nil),
		vpsTrafficUsed: prometheus.NewDesc(
			"finops_vps_traffic_used_bytes", "VPS billing cycle traffic used in bytes.", []string{"node"}, nil),
		vpsTrafficQuota: prometheus.NewDesc(
			"finops_vps_traffic_quota_bytes", "VPS monthly traffic quota in bytes.", []string{"node"}, nil),
		vpsTrafficRatio: prometheus.NewDesc(
			"finops_vps_traffic_usage_ratio", "VPS traffic usage ratio (0-1+).", []string{"node"}, nil),
		cloudBalance: prometheus.NewDesc(
			"cloud_account_balance", "Available cloud account balance in native currency.", []string{"provider", "account", "currency"}, nil),
		cloudCreditBalance: prometheus.NewDesc(
			"cloud_credit_balance", "Available cloud voucher or promotional credit balance in native currency.", []string{"provider", "account", "currency"}, nil),
		cloudMTDSpend: prometheus.NewDesc(
			"cloud_mtd_spend", "Cloud account month-to-date spend in native currency.", []string{"provider", "account", "currency"}, nil),
		cloudSyncSuccess: prometheus.NewDesc(
			"cloud_source_sync_success", "1 if last data source sync succeeded, 0 otherwise.", []string{"provider", "account", "category"}, nil),
		cloudLastSyncTS: prometheus.NewDesc(
			"cloud_source_last_sync_timestamp_seconds", "Unix timestamp of last sync attempt.", []string{"provider", "account", "category"}, nil),
		domainDaysExpiry: prometheus.NewDesc(
			"domain_days_until_expiry", "Days until domain expiration.", []string{"domain", "registrar"}, nil),
		aiCreditBalance: prometheus.NewDesc(
			"ai_credit_balance", "Remaining AI API credit balance in native currency.", []string{"provider", "account", "currency"}, nil),
	}
}

func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.monthlyTotalCost
	ch <- c.monthlyBudget
	ch <- c.subMonthlyCost
	ch <- c.subCount
	ch <- c.subDaysUntil
	ch <- c.elecKWh30d
	ch <- c.elecCost30d
	ch <- c.vpsTrafficUsed
	ch <- c.vpsTrafficQuota
	ch <- c.vpsTrafficRatio
	ch <- c.cloudBalance
	ch <- c.cloudCreditBalance
	ch <- c.cloudMTDSpend
	ch <- c.cloudSyncSuccess
	ch <- c.cloudLastSyncTS
	ch <- c.domainDaysExpiry
	ch <- c.aiCreditBalance
}

func emitUniqueMetric(ch chan<- prometheus.Metric, seen map[string]bool, desc *prometheus.Desc, val float64, labels ...string) {
	key := strings.Join(labels, "\x00")
	if seen[key] {
		return
	}
	seen[key] = true
	if m, err := prometheus.NewConstMetric(desc, prometheus.GaugeValue, val, labels...); err == nil {
		ch <- m
	}
}

func (c *Collector) effectiveSubBaseAmount(sub db.Subscription, activeBills map[string]db.Bill, baseCur string) float64 {
	if b, ok := activeBills[sub.ID]; ok {
		var paidBase float64
		if strings.EqualFold(b.BaseCurrency, baseCur) {
			paidBase = b.BaseAmount
		} else {
			paidBase = c.p.FX.Convert(b.BaseAmount, b.BaseCurrency, baseCur)
		}
		if paidBase > 0 {
			return paidBase
		}
	}
	return c.p.FX.Convert(sub.Amount, sub.Currency, baseCur)
}

func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now().UTC()
	today := now.Format("2006-01-02")

	baseCur := "CNY"
	if c.p.BaseCur != nil {
		baseCur = c.p.BaseCur(ctx)
	}
	budget := 0.0
	if c.p.MonthlyBudg != nil {
		budget = c.p.MonthlyBudg(ctx)
	}
	emitUniqueMetric(ch, map[string]bool{}, c.monthlyBudget, budget, baseCur)

	activeBills := map[string]db.Bill{}
	if bills, err := c.p.Store.ListBills(ctx, ""); err == nil {
		for _, b := range bills {
			if b.SubscriptionID == "" || b.PeriodStart == "" || b.PeriodEnd == "" {
				continue
			}
			if _, exists := activeBills[b.SubscriptionID]; exists {
				continue
			}
			if b.PeriodStart <= today && today < b.PeriodEnd {
				activeBills[b.SubscriptionID] = b
			}
		}
	}

	// Subscriptions
	fixedTotal := 0.0
	byCatCost := map[string]float64{}
	byCatCount := map[string]float64{}
	seenSubDays := map[string]bool{}
	if subs, err := c.p.Store.ListSubscriptions(ctx); err == nil {
		for _, s := range subs {
			if s.Status != "active" {
				continue
			}
			mCost := renewal.MonthlyAmortized(c.effectiveSubBaseAmount(s, activeBills, baseCur), s.BillingCycle, s.CustomCycleMonths)
			fixedTotal += mCost
			byCatCost[s.Category] += mCost
			byCatCount[s.Category]++
			if days, ok := renewal.DaysUntil(s.NextRenewalDate, now); ok {
				emitUniqueMetric(ch, seenSubDays, c.subDaysUntil, float64(days), s.Name, s.Category, s.Vendor)
			}
		}
	}
	for cat, v := range byCatCost {
		emitUniqueMetric(ch, map[string]bool{}, c.subMonthlyCost, v, cat, baseCur)
	}
	for cat, n := range byCatCount {
		emitUniqueMetric(ch, map[string]bool{}, c.subCount, n, cat)
	}

	// Cloud snapshots
	cloudMTDTotal := 0.0
	seenCloudBal := map[string]bool{}
	seenCloudCred := map[string]bool{}
	seenCloudMTD := map[string]bool{}
	if snaps, err := c.p.Store.ListLatestCloudSnapshots(ctx); err == nil {
		for _, s := range snaps {
			emitUniqueMetric(ch, seenCloudBal, c.cloudBalance, s.Balance, s.Provider, s.AccountName, s.Currency)
			emitUniqueMetric(ch, seenCloudCred, c.cloudCreditBalance, s.CreditBalance, s.Provider, s.AccountName, s.Currency)
			emitUniqueMetric(ch, seenCloudMTD, c.cloudMTDSpend, s.MTDSpend, s.Provider, s.AccountName, s.Currency)
			cloudMTDTotal += c.p.FX.Convert(s.MTDSpend, s.Currency, baseCur)
		}
	}

	// Data source sync health
	seenSyncOK := map[string]bool{}
	seenSyncTS := map[string]bool{}
	if sources, err := c.p.Store.ListDataSources(ctx); err == nil {
		for _, ds := range sources {
			okVal := 0.0
			if ds.LastStatus == "ok" {
				okVal = 1.0
			}
			emitUniqueMetric(ch, seenSyncOK, c.cloudSyncSuccess, okVal, ds.Provider, ds.Name, ds.Category)
			if t, err := time.Parse(time.RFC3339, ds.LastSyncAt); err == nil {
				emitUniqueMetric(ch, seenSyncTS, c.cloudLastSyncTS, float64(t.Unix()), ds.Provider, ds.Name, ds.Category)
			}
		}
	}

	// Electricity
	elecKWh := 0.0
	elecCost := 0.0
	if c.p.ElecKWh30d != nil {
		elecKWh = c.p.ElecKWh30d(ctx)
	}
	if c.p.ElecCost30d != nil {
		elecCost = c.p.ElecCost30d(ctx)
	}
	emitUniqueMetric(ch, map[string]bool{}, c.elecKWh30d, elecKWh)
	emitUniqueMetric(ch, map[string]bool{}, c.elecCost30d, elecCost, baseCur)

	emitUniqueMetric(ch, map[string]bool{}, c.monthlyTotalCost, fixedTotal+cloudMTDTotal+elecCost, baseCur)

	// VPS Traffic (panel snapshots first, then Prometheus snapshots — deduplicated by node label)
	const gb = 1024.0 * 1024.0 * 1024.0
	seenVPS := map[string]bool{}
	if panelSnaps, err := c.p.Store.ListPanelTrafficSnapshots(ctx); err == nil {
		for _, pt := range panelSnaps {
			node := strings.TrimSpace(pt.Hostname)
			if node == "" {
				node = strings.TrimSpace(pt.ServerName)
			}
			if node == "" || seenVPS[node] {
				continue
			}
			seenVPS[node] = true
			if m, err := prometheus.NewConstMetric(c.vpsTrafficUsed, prometheus.GaugeValue, pt.UsedGB*gb, node); err == nil {
				ch <- m
			}
			if m, err := prometheus.NewConstMetric(c.vpsTrafficQuota, prometheus.GaugeValue, pt.QuotaGB*gb, node); err == nil {
				ch <- m
			}
			if m, err := prometheus.NewConstMetric(c.vpsTrafficRatio, prometheus.GaugeValue, pt.PercentUsed/100.0, node); err == nil {
				ch <- m
			}
		}
	}
	if snaps, err := c.p.Store.ListLatestVPSTrafficSnapshots(ctx); err == nil {
		for _, v := range snaps {
			node := strings.TrimSpace(v.NodeName)
			if node == "" || seenVPS[node] {
				continue
			}
			seenVPS[node] = true
			if m, err := prometheus.NewConstMetric(c.vpsTrafficUsed, prometheus.GaugeValue, v.UsedGB*gb, node); err == nil {
				ch <- m
			}
			if m, err := prometheus.NewConstMetric(c.vpsTrafficQuota, prometheus.GaugeValue, v.QuotaGB*gb, node); err == nil {
				ch <- m
			}
			if m, err := prometheus.NewConstMetric(c.vpsTrafficRatio, prometheus.GaugeValue, v.PercentUsed/100.0, node); err == nil {
				ch <- m
			}
		}
	}

	// Domains
	seenDom := map[string]bool{}
	if doms, err := c.p.Store.ListDomainRecords(ctx); err == nil {
		for _, dom := range doms {
			if days, ok := renewal.DaysUntil(dom.ExpiresAt, now); ok {
				emitUniqueMetric(ch, seenDom, c.domainDaysExpiry, float64(days), dom.Domain, dom.Registrar)
			}
		}
	}

	// AI Credits
	seenAI := map[string]bool{}
	if aiSnaps, err := c.p.Store.ListLatestAICreditSnapshots(ctx); err == nil {
		for _, s := range aiSnaps {
			emitUniqueMetric(ch, seenAI, c.aiCreditBalance, s.RemainingBalance, s.Provider, s.AccountName, s.Currency)
		}
	}
}
