package renewal

import (
	"math"
	"sort"
	"time"
)

// SpendPoint represents one timestamped cumulative spend / balance observation.
type SpendPoint struct {
	Timestamp        time.Time
	CumulativeSpend  float64
	RemainingBalance float64
}

// BurnRateResult captures 24h vs baseline spend velocity and estimated balance runway.
type BurnRateResult struct {
	DailyRate24h      float64 `json:"daily_rate_24h"`
	BaselineDailyRate float64 `json:"baseline_daily_rate"`
	SpikeRatio        float64 `json:"spike_ratio"`
	IsSpike           bool    `json:"is_spike"`
	RunwayHours       float64 `json:"runway_hours"`
	SampleDays        float64 `json:"sample_days"`
	Currency          string  `json:"currency,omitempty"`
}

// EvaluateBurnRate detects spend velocity spikes over the past 24h compared to the prior 13d baseline.
// Handles month-boundary cumulative spend resets gracefully.
func EvaluateBurnRate(points []SpendPoint, multiplier, minDailyNative float64, now time.Time) BurnRateResult {
	if !isFinite(multiplier) || multiplier <= 0 {
		multiplier = 3.0
	}
	if !isFinite(minDailyNative) || minDailyNative < 0 {
		minDailyNative = 0
	}
	if len(points) < 2 {
		return BurnRateResult{}
	}

	sorted := make([]SpendPoint, len(points))
	copy(sorted, points)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Timestamp.Before(sorted[j].Timestamp)
	})

	nowUTC := now.UTC()
	cutoff24h := nowUTC.Add(-24 * time.Hour)
	cutoff14d := nowUTC.Add(-14 * 24 * time.Hour)

	var spend24h, spendBase float64
	var baseDurationHours float64

	for i := 1; i < len(sorted); i++ {
		prev := sorted[i-1]
		curr := sorted[i]
		dtHours := curr.Timestamp.Sub(prev.Timestamp).Hours()
		if dtHours <= 0 {
			continue
		}
		if curr.Timestamp.Before(cutoff14d) || prev.Timestamp.After(nowUTC) {
			continue
		}
		if !isFinite(prev.CumulativeSpend) || !isFinite(curr.CumulativeSpend) {
			continue
		}
		delta := curr.CumulativeSpend - prev.CumulativeSpend
		if delta < 0 {
			// Month-boundary reset: cumulative counter rolled over to new month
			if curr.Timestamp.Month() != prev.Timestamp.Month() || curr.Timestamp.Year() != prev.Timestamp.Year() {
				delta = curr.CumulativeSpend
			} else {
				delta = 0
			}
		}
		if delta < 0 || !isFinite(delta) {
			delta = 0
		}

		// Split interval proportionally across cutoff24h if it straddles the boundary
		start := prev.Timestamp
		end := curr.Timestamp
		if start.Before(cutoff14d) {
			ratio := end.Sub(cutoff14d).Hours() / dtHours
			if ratio < 0 {
				ratio = 0
			}
			delta *= ratio
			start = cutoff14d
			dtHours = end.Sub(start).Hours()
			if dtHours <= 0 {
				continue
			}
		}
		if !end.Before(cutoff24h) && !start.Before(cutoff24h) {
			spend24h += delta
		} else if end.Before(cutoff24h) || end.Equal(cutoff24h) {
			spendBase += delta
			baseDurationHours += dtHours
		} else {
			// Straddles cutoff24h
			inBase := cutoff24h.Sub(start).Hours()
			inRecent := end.Sub(cutoff24h).Hours()
			total := inBase + inRecent
			if total > 0 {
				spendBase += delta * (inBase / total)
				baseDurationHours += inBase
				spend24h += delta * (inRecent / total)
			}
		}
	}

	sampleDays := baseDurationHours / 24.0
	dailyBase := 0.0
	if sampleDays > 0 {
		dailyBase = spendBase / sampleDays
	}
	daily24h := spend24h

	latestBal := sorted[len(sorted)-1].RemainingBalance
	runway := 0.0
	if isFinite(latestBal) && latestBal > 0 && daily24h > 0 {
		runway = latestBal / (daily24h / 24.0)
	}

	spikeRatio := 0.0
	if dailyBase > 0 {
		spikeRatio = daily24h / dailyBase
	}
	isSpike := sampleDays >= 2.0 && dailyBase > 0 && daily24h >= minDailyNative && spikeRatio >= multiplier

	return BurnRateResult{
		DailyRate24h:      math.Round(daily24h*100) / 100,
		BaselineDailyRate: math.Round(dailyBase*100) / 100,
		SpikeRatio:        math.Round(spikeRatio*10) / 10,
		IsSpike:           isSpike,
		RunwayHours:       math.Round(runway*10) / 10,
		SampleDays:        math.Round(sampleDays*10) / 10,
	}
}
