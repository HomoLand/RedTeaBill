package metrics

import (
	"context"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/HomoLand/RedTeaBill/internal/currency"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

// SystemProvider supplies instance-level telemetry dependencies for GET /metrics.
type SystemProvider struct {
	Store     *db.DB
	Version   string
	StartedAt time.Time
}

// SystemCollector implements prometheus.Collector exposing strictly system-level,
// bounded-cardinality telemetry with zero tenant PII or financial data.
type SystemCollector struct {
	p *SystemProvider

	buildInfo          *prometheus.Desc
	startTimeSeconds   *prometheus.Desc
	uptimeSeconds      *prometheus.Desc
	dbUp               *prometheus.Desc
	usersTotal         *prometheus.Desc
	usersByRole        *prometheus.Desc
	activeSessions     *prometheus.Desc
	apiTokensActive    *prometheus.Desc
	dataSourcesTotal   *prometheus.Desc
	dataSourcesBySync  *prometheus.Desc
	fxRatesTotal       *prometheus.Desc
	fxLastSyncTS       *prometheus.Desc
}

func NewSystemCollector(p *SystemProvider) *SystemCollector {
	return &SystemCollector{
		p: p,
		buildInfo: prometheus.NewDesc(
			"redteabill_build_info", "RedTeaBill instance build and database driver info.", []string{"version", "db_driver"}, nil),
		startTimeSeconds: prometheus.NewDesc(
			"redteabill_start_time_seconds", "Unix timestamp when the RedTeaBill server started.", nil, nil),
		uptimeSeconds: prometheus.NewDesc(
			"redteabill_uptime_seconds", "Seconds since the RedTeaBill server started.", nil, nil),
		dbUp: prometheus.NewDesc(
			"redteabill_db_up", "1 if the backing database responds to ping, 0 otherwise.", nil, nil),
		usersTotal: prometheus.NewDesc(
			"redteabill_users_total", "Total registered users by status.", []string{"status"}, nil),
		usersByRole: prometheus.NewDesc(
			"redteabill_users_by_role", "Total registered users by role.", []string{"role"}, nil),
		activeSessions: prometheus.NewDesc(
			"redteabill_active_sessions", "Count of non-expired active login sessions.", nil, nil),
		apiTokensActive: prometheus.NewDesc(
			"redteabill_api_tokens_active", "Count of non-revoked, non-expired personal API tokens.", nil, nil),
		dataSourcesTotal: prometheus.NewDesc(
			"redteabill_data_sources_total", "Total configured data sources across all users by status.", []string{"status"}, nil),
		dataSourcesBySync: prometheus.NewDesc(
			"redteabill_data_sources_by_sync_status", "Enabled data sources across all users by last sync status.", []string{"status"}, nil),
		fxRatesTotal: prometheus.NewDesc(
			"redteabill_fx_rates_total", "Number of cached FX currency rates.", nil, nil),
		fxLastSyncTS: prometheus.NewDesc(
			"redteabill_fx_last_sync_timestamp_seconds", "Unix timestamp of the latest FX rate update.", nil, nil),
	}
}

func (c *SystemCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.buildInfo
	ch <- c.startTimeSeconds
	ch <- c.uptimeSeconds
	ch <- c.dbUp
	ch <- c.usersTotal
	ch <- c.usersByRole
	ch <- c.activeSessions
	ch <- c.apiTokensActive
	ch <- c.dataSourcesTotal
	ch <- c.dataSourcesBySync
	ch <- c.fxRatesTotal
	ch <- c.fxLastSyncTS
}

func (c *SystemCollector) Collect(ch chan<- prometheus.Metric) {
	if c.p == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	version := c.p.Version
	if version == "" {
		version = "unknown"
	}
	driver := "unknown"
	if c.p.Store != nil && c.p.Store.Driver != "" {
		driver = c.p.Store.Driver
	}
	if m, err := prometheus.NewConstMetric(c.buildInfo, prometheus.GaugeValue, 1, version, driver); err == nil {
		ch <- m
	}

	startedAt := c.p.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	if m, err := prometheus.NewConstMetric(c.startTimeSeconds, prometheus.GaugeValue, float64(startedAt.Unix())); err == nil {
		ch <- m
	}
	if m, err := prometheus.NewConstMetric(c.uptimeSeconds, prometheus.GaugeValue, math.Max(0, time.Since(startedAt).Seconds())); err == nil {
		ch <- m
	}

	dbUpVal := 0.0
	if c.p.Store != nil && c.p.Store.SQL != nil && c.p.Store.SQL.PingContext(ctx) == nil {
		dbUpVal = 1.0
	}
	if m, err := prometheus.NewConstMetric(c.dbUp, prometheus.GaugeValue, dbUpVal); err == nil {
		ch <- m
	}

	if dbUpVal == 0 || c.p.Store == nil {
		return
	}
	st, err := c.p.Store.GetSystemMetricsStats(ctx)
	if err != nil {
		slog.Warn("system metrics stats query failed", "err", err)
		return
	}
	emitGauge := func(desc *prometheus.Desc, val float64, labels ...string) {
		if m, err := prometheus.NewConstMetric(desc, prometheus.GaugeValue, val, labels...); err == nil {
			ch <- m
		}
	}
	emitGauge(c.usersTotal, float64(st.UsersEnabled), "enabled")
	emitGauge(c.usersTotal, float64(st.UsersDisabled), "disabled")
	emitGauge(c.usersByRole, float64(st.UsersAdmin), "admin")
	emitGauge(c.usersByRole, float64(st.UsersStandard), "user")
	emitGauge(c.activeSessions, float64(st.ActiveSessions))
	emitGauge(c.apiTokensActive, float64(st.ActiveAPITokens))
	emitGauge(c.dataSourcesTotal, float64(st.DataSourcesEnabled), "enabled")
	emitGauge(c.dataSourcesTotal, float64(st.DataSourcesDisabled), "disabled")
	emitGauge(c.dataSourcesBySync, float64(st.SourcesSyncOK), "ok")
	emitGauge(c.dataSourcesBySync, float64(st.SourcesSyncError), "error")
	emitGauge(c.dataSourcesBySync, float64(st.SourcesSyncPending), "pending")
	emitGauge(c.fxRatesTotal, float64(st.FXRatesCount))
	if st.FXLastUpdatedAt != "" {
		if t, err := time.Parse(time.RFC3339, st.FXLastUpdatedAt); err == nil {
			emitGauge(c.fxLastSyncTS, float64(t.Unix()))
		}
	}
}

// UserProvider supplies per-user FinOps dependencies for GET /api/v1/metrics.
type UserProvider struct {
	Store             *db.DB
	FX                *currency.Service
	BaseCur           func(context.Context, string) string
	MonthlyBudg       func(context.Context, string) float64
	ElecStats         func(context.Context, string) (float64, float64)
	ProviderMTDDedups func(provider string) bool
}

// UserCollector implements prometheus.Collector exposing strictly low-cardinality
// billing and quota metrics scoped to a single authenticated user.
type UserCollector struct {
	ctx    context.Context
	p      *UserProvider
	userID string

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

func NewUserCollector(ctx context.Context, p *UserProvider, userID string) *UserCollector {
	if ctx == nil {
		ctx = context.Background()
	}
	return &UserCollector{
		ctx:    ctx,
		p:      p,
		userID: userID,
		monthlyTotalCost: prometheus.NewDesc(
			"finops_monthly_total_cost", "Total all-in monthly spend in fiat accounting currency.", []string{"currency"}, nil),
		monthlyBudget: prometheus.NewDesc(
			"finops_monthly_budget", "Configured monthly budget in fiat accounting currency.", []string{"currency"}, nil),
		subMonthlyCost: prometheus.NewDesc(
			"finops_subscription_monthly_cost", "Normalized monthly amortized subscription cost by category.", []string{"category", "currency"}, nil),
		subCount: prometheus.NewDesc(
			"finops_subscription_count", "Active subscription count by category.", []string{"category"}, nil),
		subDaysUntil: prometheus.NewDesc(
			"finops_subscription_days_until_renewal", "Days remaining until next renewal.", []string{"name", "category", "vendor"}, nil),
		elecKWh30d: prometheus.NewDesc(
			"finops_electricity_kwh_30d", "Homelab 30-day energy consumption in kWh.", nil, nil),
		elecCost30d: prometheus.NewDesc(
			"finops_electricity_cost_30d", "Homelab 30-day electricity cost in fiat accounting currency.", []string{"currency"}, nil),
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

func (c *UserCollector) Describe(ch chan<- *prometheus.Desc) {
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

func normalizeFiatCurrency(cur, fallback string) string {
	c := strings.ToUpper(strings.TrimSpace(cur))
	if c != "" && c != "RTB" {
		return c
	}
	fb := strings.ToUpper(strings.TrimSpace(fallback))
	if fb != "" && fb != "RTB" {
		return fb
	}
	return "CNY"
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

func isFiniteMetric(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func (c *UserCollector) billBaseAmount(b db.Bill, baseCur string) float64 {
	if !isFiniteMetric(b.BaseAmount) {
		return 0
	}
	if strings.EqualFold(b.BaseCurrency, baseCur) {
		return b.BaseAmount
	}
	if c.p.FX != nil {
		v := c.p.FX.Convert(b.BaseAmount, b.BaseCurrency, baseCur)
		if isFiniteMetric(v) {
			return v
		}
	}
	return 0
}

func (c *UserCollector) effectiveSubMonthlyAmount(sub db.Subscription, activeBills map[string][]db.Bill, baseCur string) float64 {
	if !isFiniteMetric(sub.Amount) || sub.Amount <= 0 {
		return 0
	}
	if list := activeBills[sub.ID]; len(list) > 0 {
		var total float64
		matched := false
		for _, b := range list {
			if b.PaidAmount > 0 || b.DiscountAmount > 0 || b.ListAmount > 0 || b.BaseAmount > 0 {
				paidBase := c.billBaseAmount(b, baseCur)
				if paidBase >= 0 {
					total += renewal.BillMonthlyAmortized(b, &sub, paidBase)
					matched = true
				}
			}
		}
		if matched {
			return total
		}
	}
	var subBase float64
	if strings.EqualFold(sub.Currency, baseCur) {
		subBase = sub.Amount
	} else if c.p.FX != nil {
		subBase = c.p.FX.Convert(sub.Amount, sub.Currency, baseCur)
	}
	if !isFiniteMetric(subBase) {
		return 0
	}
	return renewal.MonthlyAmortized(subBase, sub.BillingCycle, sub.CustomCycleMonths)
}

func (c *UserCollector) Collect(ch chan<- prometheus.Metric) {
	uid := c.userID
	if c.p == nil || c.p.Store == nil || uid == "" {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return
	}
	now := time.Now().UTC()

	baseCur := "CNY"
	if c.p.BaseCur != nil {
		baseCur = normalizeFiatCurrency(c.p.BaseCur(ctx, uid), "CNY")
	}
	budget := 0.0
	if c.p.MonthlyBudg != nil {
		budget = c.p.MonthlyBudg(ctx, uid)
	}
	if ctx.Err() != nil {
		return
	}
	emitUniqueMetric(ch, map[string]bool{}, c.monthlyBudget, budget, baseCur)

	subs, _ := c.p.Store.ListSubscriptions(ctx, uid)
	if ctx.Err() != nil {
		return
	}
	bills, _ := c.p.Store.ListBills(ctx, uid, "")
	if ctx.Err() != nil {
		return
	}
	activeBills := renewal.ResolveActiveBillsListBySub(subs, bills, now)
	subByID := make(map[string]db.Subscription, len(subs))
	for _, s := range subs {
		subByID[s.ID] = s
	}

	// Subscriptions
	fixedTotal := 0.0
	syncedBySource := map[string]float64{}
	byCatCost := map[string]float64{}
	byCatCount := map[string]float64{}
	seenSubDays := map[string]bool{}
	for _, s := range subs {
		if s.Status != "active" {
			continue
		}
		mCost := c.effectiveSubMonthlyAmount(s, activeBills, baseCur)
		fixedTotal += mCost
		byCatCost[s.Category] += mCost
		byCatCount[s.Category]++
		if ref := strings.TrimSpace(s.ExternalRef); strings.HasPrefix(ref, "source:") {
			parts := strings.SplitN(ref, ":", 3)
			if len(parts) >= 3 && parts[1] != "" {
				syncedBySource[parts[1]] += mCost
			}
		}
		if days, ok := renewal.DaysUntil(s.NextRenewalDate, now); ok {
			emitUniqueMetric(ch, seenSubDays, c.subDaysUntil, float64(days), s.Name, s.Category, s.Vendor)
		}
	}
	if ctx.Err() != nil {
		return
	}
	for cat, v := range byCatCost {
		emitUniqueMetric(ch, map[string]bool{}, c.subMonthlyCost, v, cat, baseCur)
	}
	for cat, n := range byCatCount {
		emitUniqueMetric(ch, map[string]bool{}, c.subCount, n, cat)
	}

	// Data sources (fetched before cloud/AI snapshots so renamed display names apply consistently)
	sources, sourcesErr := c.p.Store.ListDataSources(ctx, uid)
	if ctx.Err() != nil {
		return
	}
	sourceNames := map[string]string{}
	if sourcesErr == nil {
		for _, ds := range sources {
			if nm := strings.TrimSpace(ds.Name); nm != "" {
				sourceNames[ds.ID] = nm
			}
		}
	}

	// Cloud snapshots
	cloudMTDTotal := 0.0
	seenCloudBal := map[string]bool{}
	seenCloudCred := map[string]bool{}
	seenCloudMTD := map[string]bool{}
	if snaps, err := c.p.Store.ListLatestCloudSnapshots(ctx, uid); err == nil {
		for _, s := range snaps {
			cur := normalizeFiatCurrency(s.Currency, baseCur)
			acctName := s.AccountName
			if nm := sourceNames[s.SourceID]; nm != "" {
				acctName = nm
			}
			bal, cred, mtd := s.Balance, s.CreditBalance, s.MTDSpend
			if strings.EqualFold(strings.TrimSpace(s.Currency), "RTB") {
				if c.p.FX != nil {
					bal = c.p.FX.Convert(bal, "RTB", baseCur)
					cred = c.p.FX.Convert(cred, "RTB", baseCur)
					mtd = c.p.FX.Convert(mtd, "RTB", baseCur)
				} else {
					bal, cred, mtd = 0, 0, 0
				}
			}
			emitUniqueMetric(ch, seenCloudBal, c.cloudBalance, bal, s.Provider, acctName, cur)
			emitUniqueMetric(ch, seenCloudCred, c.cloudCreditBalance, cred, s.Provider, acctName, cur)
			emitUniqueMetric(ch, seenCloudMTD, c.cloudMTDSpend, mtd, s.Provider, acctName, cur)
			mBase := 0.0
			if strings.EqualFold(cur, baseCur) {
				mBase = mtd
			} else if c.p.FX != nil {
				mBase = c.p.FX.Convert(mtd, cur, baseCur)
			}
			if c.p.ProviderMTDDedups != nil && c.p.ProviderMTDDedups(s.Provider) {
				mBase = math.Max(0, mBase-syncedBySource[s.SourceID])
			}
			cloudMTDTotal += mBase
		}
	}
	if ctx.Err() != nil {
		return
	}

	// Data source sync health
	seenSyncOK := map[string]bool{}
	seenSyncTS := map[string]bool{}
	if sourcesErr == nil {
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
	if ctx.Err() != nil {
		return
	}

	// Electricity
	elecKWh := 0.0
	elecCost := 0.0
	if c.p.ElecStats != nil {
		elecKWh, elecCost = c.p.ElecStats(ctx, uid)
	}
	if ctx.Err() != nil {
		return
	}
	emitUniqueMetric(ch, map[string]bool{}, c.elecKWh30d, elecKWh)
	emitUniqueMetric(ch, map[string]bool{}, c.elecCost30d, elecCost, baseCur)

	oneOffTotal := 0.0
	for _, b := range bills {
		if strings.EqualFold(strings.TrimSpace(b.Category), "electricity") {
			continue
		}
		if !renewal.IsOneOffBillActiveForDate(b, now) {
			continue
		}
		subID := strings.TrimSpace(b.SubscriptionID)
		if subID != "" {
			if sub, ok := subByID[subID]; ok && sub.Status == "active" && sub.Amount > 0 {
				continue
			}
		}
		paidBase := c.billBaseAmount(b, baseCur)
		if paidBase > 0 {
			oneOffTotal += renewal.BillMonthlyAmortized(b, nil, paidBase)
		}
	}

	grandTotal := fixedTotal + cloudMTDTotal + elecCost + oneOffTotal
	if !isFiniteMetric(grandTotal) {
		grandTotal = 0
	}
	emitUniqueMetric(ch, map[string]bool{}, c.monthlyTotalCost, grandTotal, baseCur)

	// VPS Traffic (panel snapshots first, then Prometheus snapshots — deduplicated by matched sub / node label)
	const gb = 1024.0 * 1024.0 * 1024.0
	seenVPS := map[string]bool{}
	seenPanelSubIDs := map[string]bool{}
	if panelSnaps, err := c.p.Store.ListPanelTrafficSnapshots(ctx, uid); err == nil {
		for _, pt := range panelSnaps {
			if pt.QuotaGB <= 0 && pt.UsedGB <= 0 {
				continue
			}
			matchedSub := db.MatchPanelSubscription(pt, subs)
			if matchedSub != nil {
				seenPanelSubIDs[matchedSub.ID] = true
			}
			node := ""
			if matchedSub != nil && strings.TrimSpace(matchedSub.Name) != "" {
				node = strings.TrimSpace(matchedSub.Name)
			}
			if node == "" {
				node = strings.TrimSpace(pt.Hostname)
			}
			if node == "" {
				node = strings.TrimSpace(pt.ServerName)
			}
			if node == "" {
				node = strings.TrimSpace(pt.ServerID)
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
	if ctx.Err() != nil {
		return
	}
	if snaps, err := c.p.Store.ListLatestVPSTrafficSnapshots(ctx, uid); err == nil {
		for _, v := range snaps {
			if seenPanelSubIDs[v.SubscriptionID] {
				continue
			}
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
	if ctx.Err() != nil {
		return
	}

	// Domains
	seenDom := map[string]bool{}
	if doms, err := c.p.Store.ListDomainRecords(ctx, uid); err == nil {
		for _, dom := range doms {
			if days, ok := renewal.DaysUntil(dom.ExpiresAt, now); ok {
				emitUniqueMetric(ch, seenDom, c.domainDaysExpiry, float64(days), dom.Domain, dom.Registrar)
			}
		}
	}
	if ctx.Err() != nil {
		return
	}

	// AI Credits
	seenAI := map[string]bool{}
	if aiSnaps, err := c.p.Store.ListLatestAICreditSnapshots(ctx, uid); err == nil {
		for _, s := range aiSnaps {
			cur := normalizeFiatCurrency(s.Currency, baseCur)
			acctName := s.AccountName
			if nm := sourceNames[s.SourceID]; nm != "" {
				acctName = nm
			}
			bal := s.RemainingBalance
			if strings.EqualFold(strings.TrimSpace(s.Currency), "RTB") {
				if c.p.FX != nil {
					bal = c.p.FX.Convert(bal, "RTB", baseCur)
				} else {
					bal = 0
				}
			}
			emitUniqueMetric(ch, seenAI, c.aiCreditBalance, bal, s.Provider, acctName, cur)
		}
	}
}
