package api

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
	promcol "github.com/HomoLand/RedTeaBill/internal/collector/prometheus"
)

type vpsTrafficView struct {
	SubscriptionID    string   `json:"subscription_id"`
	Name              string   `json:"name"`
	Vendor            string   `json:"vendor"`
	NodeName          string   `json:"node_name"`
	QuotaGB           float64  `json:"quota_gb"`
	ResetDay          int      `json:"reset_day"`
	TrafficMode       string   `json:"traffic_mode"`
	UsedGB            float64  `json:"used_gb"`
	PercentUsed       float64  `json:"percent_used"`
	TrafficCollected  bool     `json:"traffic_collected"`
	PeriodStart       string   `json:"period_start"`
	PeriodEnd         string   `json:"period_end"`
	SyncedAt          string   `json:"synced_at"`
	Source            string   `json:"source"`             // provider | prometheus
	Provider          string   `json:"provider,omitempty"` // aliyun | tencent | virtfusion | virtualizor | prometheus
	CPUAvg7dPct       *float64 `json:"cpu_avg_7d_pct,omitempty"`
	MemAvg7dPct       *float64 `json:"mem_avg_7d_pct,omitempty"`
	DiskUsedPct       *float64 `json:"disk_used_pct,omitempty"`
	CPUCores          *float64 `json:"cpu_cores,omitempty"`
	MemTotalGB        *float64 `json:"mem_total_gb,omitempty"`
	DiskTotalGB       *float64 `json:"disk_total_gb,omitempty"`
	ResourcesStatus   string   `json:"resources_status,omitempty"` // ok | partial | no_data | error | unlinked | disabled
	ResourcesSyncedAt string   `json:"resources_synced_at,omitempty"`
}

func (s *Server) buildVPSTrafficViews(ctx context.Context, userID string, now time.Time) ([]vpsTrafficView, promcol.TrafficSourceConfig) {
	vpsSnaps, _ := s.Store.ListLatestVPSTrafficSnapshots(ctx, userID)
	subs, _ := s.Store.ListSubscriptions(ctx, userID)
	trafficCfg := s.GetTrafficSourceConfig(ctx, userID)
	promCfg := s.GetPrometheusConfig(ctx, userID)
	promEnabled := promCfg.Enabled && strings.TrimSpace(promCfg.URL) != ""
	nodeResSnaps := s.loadNodeResourceSnapshots(ctx, userID)
	nodeResByName := make(map[string]NodeResourceSnapshot, len(nodeResSnaps))
	for _, snap := range nodeResSnaps {
		key := strings.ToLower(strings.TrimSpace(snap.Node))
		if key == "" {
			continue
		}
		if existing, ok := nodeResByName[key]; !ok ||
			((existing.CPUAvg7dPct == nil && existing.MemAvg7dPct == nil && existing.DiskUsedPct == nil) &&
				(snap.CPUAvg7dPct != nil || snap.MemAvg7dPct != nil || snap.DiskUsedPct != nil)) {
			nodeResByName[key] = snap
		}
	}

	attachResources := func(item *vpsTrafficView, linkedSub *db.Subscription) {
		if !promEnabled {
			item.ResourcesStatus = "disabled"
			return
		}
		var rs NodeResourceSnapshot
		var hasRS bool
		if linkedSub != nil {
			rs, hasRS = nodeResSnaps[linkedSub.ID]
			if (!hasRS || (rs.CPUAvg7dPct == nil && rs.MemAvg7dPct == nil && rs.DiskUsedPct == nil)) && strings.TrimSpace(linkedSub.EffectivePrometheusNode()) != "" {
				if byName, ok := nodeResByName[strings.ToLower(strings.TrimSpace(linkedSub.EffectivePrometheusNode()))]; ok {
					rs = byName
					hasRS = true
				}
			}
		}
		if hasRS && (rs.CPUAvg7dPct != nil || rs.MemAvg7dPct != nil || rs.DiskUsedPct != nil) {
			item.CPUAvg7dPct = rs.CPUAvg7dPct
			item.MemAvg7dPct = rs.MemAvg7dPct
			item.DiskUsedPct = rs.DiskUsedPct
			item.CPUCores = rs.CPUCores
			item.MemTotalGB = rs.MemTotalGB
			item.DiskTotalGB = rs.DiskTotalGB
			item.ResourcesStatus = rs.Status
			item.ResourcesSyncedAt = rs.SyncedAt
			return
		}
		if linkedSub == nil || strings.TrimSpace(linkedSub.EffectivePrometheusNode()) == "" {
			item.ResourcesStatus = "unlinked"
			return
		}
		if hasRS {
			if rs.Status == "error" || rs.Status == "no_data" {
				item.ResourcesStatus = rs.Status
			} else {
				item.ResourcesStatus = "no_data"
			}
			item.ResourcesSyncedAt = rs.SyncedAt
			return
		}
		item.ResourcesStatus = "no_data"
	}
	sourceTrafficModeByID := map[string]string{}
	sourceNames := map[string]string{}
	if sources, err := s.Store.ListDataSources(ctx, userID); err == nil {
		for _, ds := range sources {
			if nm := strings.TrimSpace(ds.Name); nm != "" {
				sourceNames[ds.ID] = nm
			}
			cfg := collector.ParseJSONConfig(ds.ConfigJSON)
			tm := strings.ToLower(strings.TrimSpace(collector.CfgString(cfg, "traffic_mode", "")))
			if tm == "both" || tm == "tx" || tm == "rx" || tm == "max" {
				sourceTrafficModeByID[ds.ID] = tm
			}
		}
	}

	snapBySub := map[string]db.VPSTrafficSnapshot{}
	for _, vs := range vpsSnaps {
		snapBySub[vs.SubscriptionID] = vs
	}
	var vpsList []vpsTrafficView
	cloudSharedSourceIDs := map[string]bool{}
	panelSourceIDs := map[string]bool{}
	matchedSubIDs := map[string]bool{}
	panelIDs := map[string]bool{}
	if trafficCfg.Mode == "provider_first" || trafficCfg.Mode == "provider_only" {
		if panelSnaps, err := s.Store.ListPanelTrafficSnapshots(ctx, userID); err == nil {
			for _, pt := range panelSnaps {
				if s.providerCaps(pt.Provider).IsMultiVendorPanel {
					if nm := sourceNames[pt.SourceID]; nm != "" {
						pt.AccountName = nm
					}
				}
				panelSourceIDs[pt.SourceID] = true
				matchedSub := db.MatchPanelSubscription(pt, subs)
				if trafficCfg.Mode == "provider_first" && pt.QuotaGB <= 0 && pt.UsedGB <= 0 && matchedSub != nil {
					if snap, hasSnap := snapBySub[matchedSub.ID]; hasSnap && snap.UsedGB > 0 {
						continue
					}
				}
				for _, raw := range []string{pt.Hostname, pt.ServerName} {
					if key := strings.ToLower(strings.TrimSpace(raw)); key != "" {
						panelIDs[key] = true
					}
				}
				if matchedSub != nil {
					matchedSubIDs[matchedSub.ID] = true
				}
				name, vendor, nodeName := db.ResolvePanelDisplay(pt, matchedSub)
				trafficMode := strings.ToLower(strings.TrimSpace(pt.TrafficMode))
				if trafficMode == "" {
					trafficMode = sourceTrafficModeByID[pt.SourceID]
				}
				if trafficMode == "" && matchedSub != nil {
					trafficMode = strings.ToLower(strings.TrimSpace(matchedSub.TrafficMode))
				}
				resetDay := 1
				if matchedSub != nil && matchedSub.TrafficResetDay >= 1 && matchedSub.TrafficResetDay <= 31 {
					resetDay = matchedSub.TrafficResetDay
				}
				periodStart, periodEnd := strings.TrimSpace(pt.PeriodStart), strings.TrimSpace(pt.PeriodEnd)
				if periodStart == "" || periodEnd == "" {
					ps, pe := renewal.MonthlyCycleWindow(resetDay, now)
					if periodStart == "" {
						periodStart = ps.Format("2006-01-02")
					}
					if periodEnd == "" {
						periodEnd = pe.Format("2006-01-02")
					}
				}
				item := vpsTrafficView{
					SubscriptionID:   "panel:" + pt.ID,
					Name:             name,
					Vendor:           vendor,
					NodeName:         nodeName,
					QuotaGB:          pt.QuotaGB,
					ResetDay:         resetDay,
					UsedGB:           pt.UsedGB,
					PercentUsed:      pt.PercentUsed,
					TrafficCollected: pt.QuotaGB > 0 || pt.UsedGB > 0,
					PeriodStart:      periodStart,
					PeriodEnd:        periodEnd,
					TrafficMode:      trafficMode,
					SyncedAt:         pt.SyncedAt,
					Source:           "provider",
					Provider:         pt.Provider,
				}
				attachResources(&item, matchedSub)
				vpsList = append(vpsList, item)
			}
		}
		if cloudSnaps, err := s.Store.ListLatestCloudSnapshots(ctx, userID); err == nil {
			for _, cs := range cloudSnaps {
				if cs.TrafficTotalGB <= 0 || panelSourceIDs[cs.SourceID] {
					continue
				}
				used := math.Max(0, cs.TrafficTotalGB-cs.TrafficRemainingGB)
				pct := round2((used / cs.TrafficTotalGB) * 100.0)
				cloudSharedSourceIDs[cs.SourceID] = true
				name := cs.AccountName
				if nm := sourceNames[cs.SourceID]; nm != "" {
					name = nm
				}
				vpsList = append(vpsList, vpsTrafficView{
					SubscriptionID:   "cloud:" + cs.SourceID,
					Name:             name,
					Vendor:           cs.Provider,
					QuotaGB:          cs.TrafficTotalGB,
					UsedGB:           round2(used),
					PercentUsed:      pct,
					TrafficCollected: true,
					TrafficMode:      "",
					SyncedAt:         cs.SyncedAt,
					Source:           "provider",
					Provider:         cs.Provider,
				})
			}
		}
	}
	if trafficCfg.Mode == "provider_first" || trafficCfg.Mode == "prometheus_only" {
		for i := range subs {
			sub := subs[i]
			if sub.Status != "active" || sub.Category != "vps" {
				continue
			}
			snap, hasSnap := snapBySub[sub.ID]
			rs, hasRS := nodeResSnaps[sub.ID]
			hasNodeRes := promEnabled && hasRS && (rs.CPUAvg7dPct != nil || rs.MemAvg7dPct != nil || rs.DiskUsedPct != nil)
			if sub.TrafficQuotaGB <= 0 && !hasSnap && strings.TrimSpace(sub.PrometheusNode) == "" && !hasNodeRes {
				continue
			}
			if trafficCfg.Mode == "provider_first" {
				if matchedSubIDs[sub.ID] {
					continue
				}
				if strings.HasPrefix(sub.ExternalRef, "source:") {
					rest := strings.TrimPrefix(sub.ExternalRef, "source:")
					srcID := rest
					if idx := strings.IndexByte(rest, ':'); idx >= 0 {
						srcID = rest[:idx]
					}
					if cloudSharedSourceIDs[srcID] {
						continue
					}
				}
				if le := strings.ToLower(strings.TrimSpace(sub.LinkedEntity)); le != "" && panelIDs[le] {
					continue
				}
				if pn := strings.ToLower(strings.TrimSpace(sub.PrometheusNode)); pn != "" && panelIDs[pn] {
					continue
				}
				if nm := strings.ToLower(strings.TrimSpace(sub.Name)); nm != "" && panelIDs[nm] {
					continue
				}
			}
			ps, pe := renewal.MonthlyCycleWindow(sub.TrafficResetDay, now)
			item := vpsTrafficView{
				SubscriptionID:   sub.ID,
				Name:             sub.Name,
				Vendor:           sub.Vendor,
				NodeName:         sub.EffectivePrometheusNode(),
				QuotaGB:          sub.TrafficQuotaGB,
				ResetDay:         sub.TrafficResetDay,
				TrafficMode:      sub.TrafficMode,
				TrafficCollected: hasSnap,
				PeriodStart:      ps.Format("2006-01-02"),
				PeriodEnd:        pe.Format("2006-01-02"),
				Source:           "prometheus",
				Provider:         "prometheus",
			}
			if hasSnap {
				item.UsedGB = snap.UsedGB
				item.PercentUsed = snap.PercentUsed
				item.SyncedAt = snap.SyncedAt
			}
			attachResources(&item, &subs[i])
			vpsList = append(vpsList, item)
		}
	}
	sort.Slice(vpsList, func(i, j int) bool {
		if vpsList[i].PercentUsed != vpsList[j].PercentUsed {
			return vpsList[i].PercentUsed > vpsList[j].PercentUsed
		}
		if vpsList[i].UsedGB != vpsList[j].UsedGB {
			return vpsList[i].UsedGB > vpsList[j].UsedGB
		}
		if vpsList[i].TrafficCollected != vpsList[j].TrafficCollected {
			return vpsList[i].TrafficCollected
		}
		return strings.ToLower(vpsList[i].Name) < strings.ToLower(vpsList[j].Name)
	})
	if vpsList == nil {
		vpsList = []vpsTrafficView{}
	}
	return vpsList, trafficCfg
}

func (s *Server) handleInfrastructureOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	baseCur := s.GetDisplayCurrency(ctx, uid)
	cloudSnaps, _ := s.Store.ListLatestCloudSnapshots(ctx, uid)
	doms, _ := s.Store.ListDomainRecords(ctx, uid)
	aiSnaps, _ := s.Store.ListLatestAICreditSnapshots(ctx, uid)
	sourceNames := s.sourceNameMap(ctx, uid)
	for i := range cloudSnaps {
		if nm := sourceNames[cloudSnaps[i].SourceID]; nm != "" {
			cloudSnaps[i].AccountName = nm
		}
	}
	for i := range aiSnaps {
		if nm := sourceNames[aiSnaps[i].SourceID]; nm != "" {
			aiSnaps[i].AccountName = nm
		}
	}
	allBills, _ := s.Store.ListBills(ctx, uid, "")
	elecBills := []db.Bill{}
	for _, b := range allBills {
		if strings.EqualFold(b.Category, "electricity") {
			elecBills = append(elecBills, b)
		}
	}

	now := time.Now().UTC()
	type domView struct {
		db.DomainRecord
		DaysUntil *int     `json:"days_until"`
		Status    []string `json:"status"`
	}
	domViews := make([]domView, 0, len(doms))
	for _, d := range doms {
		var st []string
		_ = json.Unmarshal([]byte(d.StatusJSON), &st)
		if st == nil {
			st = []string{}
		}
		var du *int
		if days, ok := renewal.DaysUntil(d.ExpiresAt, now); ok {
			du = &days
		}
		domViews = append(domViews, domView{DomainRecord: d, DaysUntil: du, Status: st})
	}

	powerCfg := s.GetPowerSourceConfig(ctx, uid)
	vpsList, trafficCfg := s.buildVPSTrafficViews(ctx, uid, now)

	tariff := s.GetElectricityTariff(ctx, uid)
	est := s.ResolveElectricityEstimateIn(ctx, uid, baseCur)
	costNative := est.Cost
	if !strings.EqualFold(tariff.Currency, baseCur) && est.Source != "bill" && est.KWh > 0 {
		costNative, _ = promcol.CalculateElectricityCostWithOffset(est.KWh, est.PriorYTDKWh, tariff)
	} else if !strings.EqualFold(tariff.Currency, baseCur) && est.Source == "bill" {
		costNative = s.FX.Convert(est.Cost, baseCur, tariff.Currency)
	}
	elecInfo := map[string]any{
		"kwh_30d":          round2(est.KWh),
		"cost_30d":         round2(est.Cost),
		"cost_30d_native":  round2(costNative),
		"source":           est.Source,
		"prior_ytd_kwh":    round2(est.PriorYTDKWh),
		"prior_ytd_source": est.PriorYTDSource,
		"stale_reason":     est.StaleReason,
		"synced_at":        est.SyncedAt,
		"last_error":       est.LastError,
		"breakdown":        est.Breakdown,
		"currency":         baseCur,
		"tariff_currency":  tariff.Currency,
		"tariff":           tariff,
		"power_source":     powerCfg,
	}

	if cloudSnaps == nil {
		cloudSnaps = []db.CloudSnapshot{}
	}
	if aiSnaps == nil {
		aiSnaps = []db.AICreditSnapshot{}
	}
	promCfg := s.GetPrometheusConfig(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency":      baseCur,
		"cloud_accounts":     cloudSnaps,
		"domains":            domViews,
		"ai_credits":         aiSnaps,
		"electricity":        elecInfo,
		"electricity_bills":  elecBills,
		"vps_traffic":        vpsList,
		"traffic_source":     trafficCfg,
		"prometheus_enabled": promCfg.Enabled && promCfg.URL != "",
	})
}

func (s *Server) handleRDAPSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	checked, warnings := s.SyncRDAPDomains(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{"checked": checked, "warnings": warnings})
}

func (s *Server) handlePrometheusSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	if err := s.SyncPrometheus(ctx, uid); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	est := s.ResolveElectricityEstimate(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           est.LastError == "",
		"kwh_30d":      round2(est.KWh),
		"cost_30d":     round2(est.Cost),
		"source":       est.Source,
		"stale_reason": est.StaleReason,
		"error":        est.LastError,
	})
}
