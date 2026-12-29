package renewal

import (
	"math"
	"sort"
)

// VPSEfficiencyInput holds cost, spec, and utilization data for one VPS node.
type VPSEfficiencyInput struct {
	SubscriptionID   string   `json:"subscription_id"`
	Name             string   `json:"name"`
	Vendor           string   `json:"vendor,omitempty"`
	MonthlyCost      float64  `json:"monthly_cost"`
	Currency         string   `json:"currency"`
	CPUCores         *float64 `json:"cpu_cores,omitempty"`
	MemTotalGB       *float64 `json:"mem_total_gb,omitempty"`
	DiskTotalGB      *float64 `json:"disk_total_gb,omitempty"`
	QuotaGB          float64  `json:"quota_gb"`
	TrafficCollected bool     `json:"traffic_collected"`
	PercentUsed      float64  `json:"percent_used"`
	CPUAvg7dPct      *float64 `json:"cpu_avg_7d_pct,omitempty"`
	MemAvg7dPct      *float64 `json:"mem_avg_7d_pct,omitempty"`
	DiskUsedPct      *float64 `json:"disk_used_pct,omitempty"`
	DaysUntilRenewal *int     `json:"days_until_renewal,omitempty"`
	AutoRenew        bool     `json:"auto_renew"`
}

// VPSEfficiencyItem represents one ranked entry in the VPS cost-efficiency ladder.
type VPSEfficiencyItem struct {
	Rank                    int      `json:"rank"`
	SubscriptionID          string   `json:"subscription_id"`
	Name                    string   `json:"name"`
	Vendor                  string   `json:"vendor,omitempty"`
	MonthlyCost             float64  `json:"monthly_cost"`
	MonthlyRTB              float64  `json:"monthly_rtb,omitempty"`
	Currency                string   `json:"currency"`
	CPUCores                *float64 `json:"cpu_cores,omitempty"`
	MemTotalGB              *float64 `json:"mem_total_gb,omitempty"`
	DiskTotalGB             *float64 `json:"disk_total_gb,omitempty"`
	QuotaGB                 float64  `json:"quota_gb"`
	TrafficCollected        bool     `json:"traffic_collected"`
	PercentUsed             float64  `json:"percent_used"`
	CPUAvg7dPct             *float64 `json:"cpu_avg_7d_pct,omitempty"`
	MemAvg7dPct             *float64 `json:"mem_avg_7d_pct,omitempty"`
	DiskUsedPct             *float64 `json:"disk_used_pct,omitempty"`
	SpecPoints              float64  `json:"spec_points,omitempty"`
	ValueIndex              float64  `json:"value_index,omitempty"`
	EffectiveUtilPct        *float64 `json:"effective_util_pct,omitempty"`
	EffectiveCostMultiplier *float64 `json:"effective_cost_multiplier,omitempty"`
	Tier                    string   `json:"tier"` // workhorse | balanced | idle | uncollected
	DaysUntilRenewal        *int     `json:"days_until_renewal,omitempty"`
	AutoRenew               bool     `json:"auto_renew"`
}

// VPSEfficiencySummary aggregates the VPS cost-efficiency ladder and idle spend totals.
type VPSEfficiencySummary struct {
	Items            []VPSEfficiencyItem `json:"items"`
	WorkhorseCount   int                 `json:"workhorse_count"`
	BalancedCount    int                 `json:"balanced_count"`
	IdleCount        int                 `json:"idle_count"`
	UncollectedCount int                 `json:"uncollected_count"`
	IdleMonthlyCost  float64             `json:"idle_monthly_cost"`
	IdleMonthlyRTB   float64             `json:"idle_monthly_rtb,omitempty"`
}

// ComputeVPSEfficiency ranks VPS nodes by effective utilization and cost efficiency,
// never penalizing uncollected nodes as idle.
func ComputeVPSEfficiency(inputs []VPSEfficiencyInput, rtbUnitPrice float64) VPSEfficiencySummary {
	items := make([]VPSEfficiencyItem, 0, len(inputs))
	var sum VPSEfficiencySummary

	if !isFinite(rtbUnitPrice) || rtbUnitPrice <= 0 {
		rtbUnitPrice = 0
	}
	for _, in := range inputs {
		monthlyCost := in.MonthlyCost
		if !isFinite(monthlyCost) || monthlyCost < 0 {
			monthlyCost = 0
		}
		pctUsed := in.PercentUsed
		if !isFinite(pctUsed) {
			pctUsed = 0
		}
		quotaGB := in.QuotaGB
		if !isFinite(quotaGB) || quotaGB < 0 {
			quotaGB = 0
		}
		it := VPSEfficiencyItem{
			SubscriptionID:   in.SubscriptionID,
			Name:             in.Name,
			Vendor:           in.Vendor,
			MonthlyCost:      roundForecast2(monthlyCost),
			Currency:         in.Currency,
			CPUCores:         in.CPUCores,
			MemTotalGB:       in.MemTotalGB,
			DiskTotalGB:      in.DiskTotalGB,
			QuotaGB:          quotaGB,
			TrafficCollected: in.TrafficCollected,
			PercentUsed:      math.Round(pctUsed*10) / 10,
			CPUAvg7dPct:      in.CPUAvg7dPct,
			MemAvg7dPct:      in.MemAvg7dPct,
			DiskUsedPct:      in.DiskUsedPct,
			DaysUntilRenewal: in.DaysUntilRenewal,
			AutoRenew:        in.AutoRenew,
		}
		if rtbUnitPrice > 0 && monthlyCost > 0 {
			it.MonthlyRTB = math.Round((monthlyCost/rtbUnitPrice)*10) / 10
		}

		// Normalized capacity spec points
		var specPts float64
		if in.CPUCores != nil && isFinite(*in.CPUCores) && *in.CPUCores > 0 {
			specPts += *in.CPUCores * 20.0
		}
		if in.MemTotalGB != nil && isFinite(*in.MemTotalGB) && *in.MemTotalGB > 0 {
			specPts += *in.MemTotalGB * 10.0
		}
		if in.DiskTotalGB != nil && isFinite(*in.DiskTotalGB) && *in.DiskTotalGB > 0 {
			specPts += *in.DiskTotalGB * 0.15
		}
		if quotaGB > 0 {
			specPts += math.Min(quotaGB, 50000) * 0.015
		}
		if specPts > 0 {
			it.SpecPoints = math.Round(specPts*10) / 10
			if monthlyCost > 0 {
				it.ValueIndex = math.Round((specPts/monthlyCost)*10) / 10
			}
		}

		// Effective utilization weighted across whichever metrics are actually present
		var weightedSum, weightTotal float64
		if in.CPUAvg7dPct != nil && isFinite(*in.CPUAvg7dPct) {
			weightedSum += clampPct(*in.CPUAvg7dPct) * 0.35
			weightTotal += 0.35
		}
		if in.MemAvg7dPct != nil && isFinite(*in.MemAvg7dPct) {
			weightedSum += clampPct(*in.MemAvg7dPct) * 0.30
			weightTotal += 0.30
		}
		if in.DiskUsedPct != nil && isFinite(*in.DiskUsedPct) {
			weightedSum += clampPct(*in.DiskUsedPct) * 0.15
			weightTotal += 0.15
		}
		if in.TrafficCollected && quotaGB > 0 && isFinite(in.PercentUsed) {
			weightedSum += clampPct(in.PercentUsed) * 0.20
			weightTotal += 0.20
		}

		if weightTotal <= 0 {
			it.Tier = "uncollected"
			sum.UncollectedCount++
		} else {
			eff := math.Round((weightedSum/weightTotal)*10) / 10
			it.EffectiveUtilPct = &eff
			denom := eff
			if denom < 5.0 {
				denom = 5.0
			}
			mult := math.Min(20.0, 100.0/denom)
			mult = math.Round(mult*10) / 10
			it.EffectiveCostMultiplier = &mult
			switch {
			case eff >= 55:
				it.Tier = "workhorse"
				sum.WorkhorseCount++
			case eff >= 20:
				it.Tier = "balanced"
				sum.BalancedCount++
			default:
				it.Tier = "idle"
				sum.IdleCount++
				sum.IdleMonthlyCost += monthlyCost
			}
		}

		items = append(items, it)
	}

	sort.SliceStable(items, func(i, j int) bool {
		ci := items[i].EffectiveUtilPct != nil
		cj := items[j].EffectiveUtilPct != nil
		if ci != cj {
			return ci
		}
		if !ci {
			return items[i].Name < items[j].Name
		}
		if *items[i].EffectiveUtilPct != *items[j].EffectiveUtilPct {
			return *items[i].EffectiveUtilPct > *items[j].EffectiveUtilPct
		}
		return items[i].Name < items[j].Name
	})

	rank := 1
	for i := range items {
		if items[i].EffectiveUtilPct != nil {
			items[i].Rank = rank
			rank++
		}
	}

	sum.Items = items
	sum.IdleMonthlyCost = roundForecast2(sum.IdleMonthlyCost)
	if rtbUnitPrice > 0 && sum.IdleMonthlyCost > 0 {
		sum.IdleMonthlyRTB = math.Round((sum.IdleMonthlyCost/rtbUnitPrice)*10) / 10
	}
	return sum
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
