package prometheus

import (
	"context"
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

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/notify"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

// Default node_exporter PromQL templates used by AI Cost & Utilization Insights.
const (
	DefaultNodeCPUExpr       = `100 * (1 - avg(rate(node_cpu_seconds_total{instance=~"{{node}}.*",mode="idle"}[7d])))`
	DefaultNodeMemExpr       = `100 * (1 - avg(avg_over_time(node_memory_MemAvailable_bytes{instance=~"{{node}}.*"}[7d])) / avg(avg_over_time(node_memory_MemTotal_bytes{instance=~"{{node}}.*"}[7d])))`
	DefaultNodeDiskExpr      = `100 * (1 - sum(node_filesystem_avail_bytes{instance=~"{{node}}.*",fstype!~"tmpfs|overlay|squashfs|ramfs|devtmpfs|autofs|fuse.*",mountpoint!~"/boot.*|/run.*|/dev.*|/sys.*|/proc.*"}) / sum(node_filesystem_size_bytes{instance=~"{{node}}.*",fstype!~"tmpfs|overlay|squashfs|ramfs|devtmpfs|autofs|fuse.*",mountpoint!~"/boot.*|/run.*|/dev.*|/sys.*|/proc.*"}))`
	DefaultNodeCPUCoresExpr  = `count(count by (cpu) (node_cpu_seconds_total{instance=~"{{node}}.*"}))`
	DefaultNodeMemTotalExpr  = `max(node_memory_MemTotal_bytes{instance=~"{{node}}.*"}) / 1073741824`
	DefaultNodeDiskTotalExpr = `sum(max by (device) (node_filesystem_size_bytes{instance=~"{{node}}.*",fstype!~"tmpfs|overlay|squashfs|ramfs|devtmpfs|autofs|fuse.*",mountpoint!~"/boot.*|/run.*|/dev.*|/sys.*|/proc.*"})) / 1073741824`
)

// Config holds external read-only Prometheus connection settings.
type Config struct {
	Enabled           bool   `json:"enabled"`
	URL               string `json:"url"`
	AuthType          string `json:"auth_type"` // none | basic | bearer
	Username          string `json:"username"`
	Password          string `json:"password,omitempty"`
	BearerToken       string `json:"bearer_token,omitempty"`
	NodeCPUExpr       string `json:"node_cpu_expr,omitempty"`
	NodeMemExpr       string `json:"node_mem_expr,omitempty"`
	NodeDiskExpr      string `json:"node_disk_expr,omitempty"`
	NodeCPUCoresExpr  string `json:"node_cpu_cores_expr,omitempty"`
	NodeMemTotalExpr  string `json:"node_mem_total_expr,omitempty"`
	NodeDiskTotalExpr string `json:"node_disk_total_expr,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		AuthType:          "none",
		NodeCPUExpr:       DefaultNodeCPUExpr,
		NodeMemExpr:       DefaultNodeMemExpr,
		NodeDiskExpr:      DefaultNodeDiskExpr,
		NodeCPUCoresExpr:  DefaultNodeCPUCoresExpr,
		NodeMemTotalExpr:  DefaultNodeMemTotalExpr,
		NodeDiskTotalExpr: DefaultNodeDiskTotalExpr,
	}
}

// NodeResourceUsage holds optional Prometheus-sampled compute utilization percentages (0..100)
// and optional node hardware capacities (vCPU / RAM GB / Disk GB).
// Nil fields indicate missing or unavailable metrics and must not be treated as 0% idle.
type NodeResourceUsage struct {
	CPUAvg7dPct *float64 `json:"cpu_avg_7d_pct,omitempty"`
	MemAvg7dPct *float64 `json:"mem_avg_7d_pct,omitempty"`
	DiskUsedPct *float64 `json:"disk_used_pct,omitempty"`
	CPUCores    *float64 `json:"cpu_cores,omitempty"`
	MemTotalGB  *float64 `json:"mem_total_gb,omitempty"`
	DiskTotalGB *float64 `json:"disk_total_gb,omitempty"`
	HadError    bool     `json:"-"`
}

func (u NodeResourceUsage) HasAny() bool {
	return u.CPUAvg7dPct != nil || u.MemAvg7dPct != nil || u.DiskUsedPct != nil
}

// Status reports collection completeness: ok | partial | error | no_data.
func (u NodeResourceUsage) Status() string {
	count := 0
	if u.CPUAvg7dPct != nil {
		count++
	}
	if u.MemAvg7dPct != nil {
		count++
	}
	if u.DiskUsedPct != nil {
		count++
	}
	switch {
	case count == 3:
		return "ok"
	case count > 0:
		return "partial"
	case u.HadError:
		return "error"
	default:
		return "no_data"
	}
}

func escapePromQLLabelValue(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

// RenderNodeExpr replaces the {{node}} placeholder in a node resource PromQL template.
func RenderNodeExpr(tpl, node string) string {
	return strings.ReplaceAll(tpl, "{{node}}", escapePromQLLabelValue(node))
}

// PowerSourceConfig configures how 30-day homelab electricity usage is collected.
type PowerSourceConfig struct {
	Mode          string  `json:"mode"` // prometheus_fallback | prometheus | static | manual
	PromQLExpr    string  `json:"promql_expr"`
	YTDPromQLExpr string  `json:"ytd_promql_expr,omitempty"` // optional annual cumulative kWh expression
	StaticWatts   float64 `json:"static_watts"`
}

func DefaultPowerSourceConfig() PowerSourceConfig {
	return PowerSourceConfig{
		Mode:        "prometheus_fallback",
		PromQLExpr:  `sum(increase(ha_sensor_energy_kwh[30d]))`,
		StaticWatts: 0,
	}
}

// TrafficSourceConfig configures how VPS monthly traffic quotas are collected.
type TrafficSourceConfig struct {
	Mode      string `json:"mode"` // provider_first | prometheus_only | provider_only
	VPSTXExpr string `json:"vps_tx_expr"`
	VPSRXExpr string `json:"vps_rx_expr"`
}

func DefaultTrafficSourceConfig() TrafficSourceConfig {
	return TrafficSourceConfig{
		Mode:      "provider_first",
		VPSTXExpr: `sum(increase(node_network_transmit_bytes_total{instance=~"{{node}}.*",device!~"lo|docker.*|veth.*"}[{{window}}]))`,
		VPSRXExpr: `sum(increase(node_network_receive_bytes_total{instance=~"{{node}}.*",device!~"lo|docker.*|veth.*"}[{{window}}]))`,
	}
}

// TariffTier represents one electricity tier bracket.
// UpToKWh == 0 means unbounded top tier.
type TariffTier struct {
	UpToKWh float64 `json:"up_to_kwh"`
	Rate    float64 `json:"rate"`
}

// ElectricityTariff configures flat or tiered (阶梯电价) calculation.
type ElectricityTariff struct {
	Mode         string       `json:"mode"`                     // flat | tiered
	TierCycle    string       `json:"tier_cycle,omitempty"`     // monthly | annual (default "monthly")
	Currency     string       `json:"currency"`
	FlatRate     float64      `json:"flat_rate"`
	Tiers        []TariffTier `json:"tiers"`
	YTDBaseKWh   float64      `json:"ytd_base_kwh,omitempty"`   // manual prior-YTD baseline kWh
	YTDBaseYear  int          `json:"ytd_base_year,omitempty"`  // calendar year this baseline applies to
	YTDBaseMonth int          `json:"ytd_base_month,omitempty"` // 0..12: last month covered by baseline
}

// FallbackKWh30d estimates 30-day energy consumption from a constant average wattage.
func FallbackKWh30d(watts float64) float64 {
	if watts <= 0 || math.IsNaN(watts) || math.IsInf(watts, 0) {
		return 0
	}
	return watts * 24.0 * 30.0 / 1000.0
}

type TierUsage struct {
	Label  string  `json:"label"`
	KWh    float64 `json:"kwh"`
	Rate   float64 `json:"rate"`
	Amount float64 `json:"amount"`
}

func DefaultTariff() ElectricityTariff {
	return ElectricityTariff{
		Mode:      "tiered",
		TierCycle: "monthly",
		Currency:  "CNY",
		FlatRate:  0.56,
		Tiers: []TariffTier{
			{UpToKWh: 220, Rate: 0.52},
			{UpToKWh: 400, Rate: 0.57},
			{UpToKWh: 0, Rate: 0.82},
		},
	}
}

// PowerTierForecast predicts when cumulative annual electricity usage crosses into the next tier.
type PowerTierForecast struct {
	CurrentTier         int     `json:"current_tier"`
	TotalTiers          int     `json:"total_tiers"`
	CurrentRate         float64 `json:"current_rate"`
	NextTierThresholdKWh float64 `json:"next_tier_threshold_kwh,omitempty"`
	NextTierRate        float64 `json:"next_tier_rate,omitempty"`
	YTDKWh              float64 `json:"ytd_kwh"`
	DailyKWh            float64 `json:"daily_kwh"`
	RemainingKWh        float64 `json:"remaining_kwh,omitempty"`
	DaysUntilJump       int     `json:"days_until_jump,omitempty"`
	EstimatedJumpDate   string  `json:"estimated_jump_date,omitempty"`
	WillJumpThisYear    bool    `json:"will_jump_this_year"`
	AlreadyMaxTier      bool    `json:"already_max_tier"`
	DeltaPer100WMonthly float64 `json:"delta_per_100w_monthly,omitempty"`
	Currency            string  `json:"currency"`
}

// PredictAnnualTierJump forecasts the date when annual cumulative tiered usage crosses into the next tier.
// Returns nil unless tariff is annual tiered with at least one tier and positive kwh30d.
func PredictAnnualTierJump(kwh30d, priorYTDKWh float64, t ElectricityTariff, now time.Time) *PowerTierForecast {
	if strings.ToLower(t.Mode) != "tiered" || !strings.EqualFold(t.TierCycle, "annual") || len(t.Tiers) == 0 {
		return nil
	}
	if kwh30d <= 0 || math.IsNaN(kwh30d) || math.IsInf(kwh30d, 0) {
		return nil
	}
	var bounded, unbounded []TariffTier
	for _, tier := range t.Tiers {
		if tier.UpToKWh > 0 && !math.IsInf(tier.UpToKWh, 0) {
			bounded = append(bounded, tier)
		} else {
			unbounded = append(unbounded, tier)
		}
	}
	sort.SliceStable(bounded, func(i, j int) bool {
		return bounded[i].UpToKWh < bounded[j].UpToKWh
	})
	var ordered []TariffTier
	prevCap := 0.0
	for _, tier := range bounded {
		if tier.UpToKWh <= prevCap {
			continue
		}
		prevCap = tier.UpToKWh
		ordered = append(ordered, tier)
	}
	if len(unbounded) > 0 {
		ordered = append(ordered, unbounded[0])
	}
	if len(ordered) == 0 {
		return nil
	}

	prior := priorYTDKWh
	if prior < 0 || math.IsNaN(prior) || math.IsInf(prior, 0) {
		prior = 0
	}
	ytd := prior + kwh30d
	daily := kwh30d / 30.0
	curIdx := len(ordered) - 1
	for i, tier := range ordered {
		if tier.UpToKWh <= 0 || ytd < tier.UpToKWh {
			curIdx = i
			break
		}
	}
	curRate := ordered[curIdx].Rate
	if math.IsNaN(curRate) || math.IsInf(curRate, 0) || curRate < 0 {
		curRate = 0
	}
	cur := strings.ToUpper(strings.TrimSpace(t.Currency))
	if cur == "" {
		cur = "CNY"
	}
	f := &PowerTierForecast{
		CurrentTier: curIdx + 1,
		TotalTiers:  len(ordered),
		CurrentRate: curRate,
		YTDKWh:      math.Round(ytd*100) / 100,
		DailyKWh:    math.Round(daily*100) / 100,
		Currency:    cur,
	}
	if curIdx >= len(ordered)-1 || ordered[curIdx].UpToKWh <= 0 {
		f.AlreadyMaxTier = true
		return f
	}
	nextThreshold := ordered[curIdx].UpToKWh
	nextRate := ordered[curIdx+1].Rate
	if math.IsNaN(nextRate) || math.IsInf(nextRate, 0) || nextRate < 0 {
		nextRate = 0
	}
	remaining := nextThreshold - ytd
	if remaining < 0 {
		remaining = 0
	}
	days := int(math.Ceil(remaining / daily))
	jumpDate := now.UTC().AddDate(0, 0, days)
	f.NextTierThresholdKWh = nextThreshold
	f.NextTierRate = nextRate
	f.RemainingKWh = math.Round(remaining*100) / 100
	f.DaysUntilJump = days
	f.EstimatedJumpDate = jumpDate.Format("2006-01-02")
	f.WillJumpThisYear = jumpDate.Year() == now.UTC().Year()
	f.DeltaPer100WMonthly = math.Round(72.0*(nextRate-curRate)*100) / 100
	return f
}

// CalculateElectricityCost computes flat or progressive tiered electricity cost (starting from 0 prior usage).
func CalculateElectricityCost(kwh float64, t ElectricityTariff) (float64, []TierUsage) {
	return CalculateElectricityCostWithOffset(kwh, 0, t)
}

// CalculateElectricityCostWithOffset computes flat or progressive tiered electricity cost.
// When t.TierCycle is "annual", priorKWh shifts the starting position within the cumulative annual tiers,
// equivalent to TieredTotal(priorKWh + kwh) - TieredTotal(priorKWh).
func CalculateElectricityCostWithOffset(kwh, priorKWh float64, t ElectricityTariff) (float64, []TierUsage) {
	if kwh <= 0 || math.IsNaN(kwh) || math.IsInf(kwh, 0) {
		return 0, nil
	}
	if strings.ToLower(t.Mode) != "tiered" || len(t.Tiers) == 0 {
		rate := t.FlatRate
		if rate < 0 {
			rate = 0
		}
		amt := kwh * rate
		return amt, []TierUsage{{Label: "Flat", KWh: kwh, Rate: rate, Amount: amt}}
	}

	var bounded, unbounded []TariffTier
	for _, tier := range t.Tiers {
		if tier.UpToKWh > 0 && !math.IsInf(tier.UpToKWh, 0) {
			bounded = append(bounded, tier)
		} else {
			unbounded = append(unbounded, tier)
		}
	}
	sort.SliceStable(bounded, func(i, j int) bool {
		return bounded[i].UpToKWh < bounded[j].UpToKWh
	})
	ordered := append(bounded, unbounded...)

	prior := 0.0
	if strings.EqualFold(t.TierCycle, "annual") && priorKWh > 0 && !math.IsNaN(priorKWh) && !math.IsInf(priorKWh, 0) {
		prior = priorKWh
	}

	pos := prior
	remaining := kwh
	prevCap := 0.0
	total := 0.0
	var breakdown []TierUsage
	for idx, tier := range ordered {
		if remaining <= 0 {
			break
		}
		rate := tier.Rate
		if rate < 0 {
			rate = 0
		}
		if tier.UpToKWh <= 0 {
			amt := remaining * rate
			total += amt
			breakdown = append(breakdown, TierUsage{
				Label:  fmt.Sprintf("Tier %d (>%.0f kWh)", idx+1, prevCap),
				KWh:    remaining,
				Rate:   rate,
				Amount: amt,
			})
			remaining = 0
			break
		}
		if tier.UpToKWh <= prevCap {
			continue
		}
		capKWh := tier.UpToKWh
		if pos >= capKWh {
			prevCap = capKWh
			continue
		}
		avail := capKWh - pos
		slice := math.Min(remaining, avail)
		amt := slice * rate
		total += amt
		remaining -= slice
		pos += slice
		breakdown = append(breakdown, TierUsage{
			Label:  fmt.Sprintf("Tier %d (%.0f–%.0f kWh)", idx+1, prevCap, capKWh),
			KWh:    slice,
			Rate:   rate,
			Amount: amt,
		})
		prevCap = capKWh
	}
	if remaining > 0 {
		lastRate := ordered[len(ordered)-1].Rate
		if lastRate < 0 {
			lastRate = 0
		}
		amt := remaining * lastRate
		total += amt
		breakdown = append(breakdown, TierUsage{
			Label:  fmt.Sprintf("Overflow (>%.0f kWh)", prevCap),
			KWh:    remaining,
			Rate:   lastRate,
			Amount: amt,
		})
	}
	return total, breakdown
}

// BillingCycleWindow returns (periodStart, periodEnd, promqlWindow) for a VPS traffic reset day.
func BillingCycleWindow(resetDay int, now time.Time) (time.Time, time.Time, string) {
	if resetDay < 1 || resetDay > 31 {
		resetDay = 1
	}
	utc := now.UTC()
	y, m := utc.Year(), utc.Month()
	clampedCur := minInt(resetDay, renewal.DaysInMonth(y, m))
	var start time.Time
	if utc.Day() >= clampedCur {
		start = time.Date(y, m, clampedCur, 0, 0, 0, 0, time.UTC)
	} else {
		prev := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
		clampedPrev := minInt(resetDay, renewal.DaysInMonth(prev.Year(), prev.Month()))
		start = time.Date(prev.Year(), prev.Month(), clampedPrev, 0, 0, 0, 0, time.UTC)
	}
	hours := int(math.Max(1, math.Ceil(utc.Sub(start).Hours())))
	return start, utc, fmt.Sprintf("%dh", hours)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// RenderVPSTrafficExpr replaces {{node}} and {{window}} placeholders in a PromQL template.
func RenderVPSTrafficExpr(tpl, node, window string) string {
	r := strings.NewReplacer("{{node}}", escapePromQLLabelValue(node), "{{window}}", window)
	return r.Replace(tpl)
}

// Client queries an external read-only Prometheus HTTP API.
type Client struct {
	Config     Config
	HTTPClient *http.Client
}

func NewClient(cfg Config) *Client {
	return &Client{
		Config:     cfg,
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
	}
}

// QueryScalar runs an instant PromQL query and returns the first scalar/vector numeric value.
func (c *Client) QueryScalar(ctx context.Context, expr string) (float64, error) {
	v, _, err := c.QueryScalarOptional(ctx, expr)
	return v, err
}

// QueryScalarOptional runs an instant PromQL query and distinguishes missing/invalid samples from query errors.
func (c *Client) QueryScalarOptional(ctx context.Context, expr string) (float64, bool, error) {
	base := strings.TrimRight(strings.TrimSpace(c.Config.URL), "/")
	if base == "" {
		return 0, false, fmt.Errorf("prometheus url is empty")
	}
	if err := notify.ValidateHTTPURL(base); err != nil {
		return 0, false, fmt.Errorf("invalid prometheus url: %w", err)
	}
	u := base + "/api/v1/query?query=" + url.QueryEscape(expr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, false, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), c.Config.Password, c.Config.BearerToken))
	}
	switch strings.ToLower(c.Config.AuthType) {
	case "basic":
		req.SetBasicAuth(c.Config.Username, c.Config.Password)
	case "bearer":
		if c.Config.BearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.Config.BearerToken)
		}
	}
	cli := c.HTTPClient
	if cli == nil {
		cli = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return 0, false, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), c.Config.Password, c.Config.BearerToken))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		msg := collector.Truncate(collector.RedactSecrets(string(raw), c.Config.Password, c.Config.BearerToken), 300)
		return 0, false, fmt.Errorf("prometheus HTTP %d: %s", resp.StatusCode, msg)
	}
	var parsed struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			ResultType string          `json:"resultType"`
			Result     json.RawMessage `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, false, fmt.Errorf("decode prometheus response: %w", err)
	}
	if parsed.Status != "success" {
		return 0, false, fmt.Errorf("prometheus query error: %s", collector.Truncate(collector.RedactSecrets(parsed.Error, c.Config.Password, c.Config.BearerToken), 300))
	}
	var valStr string
	switch strings.ToLower(strings.TrimSpace(parsed.Data.ResultType)) {
	case "scalar":
		var pair []any
		if err := json.Unmarshal(parsed.Data.Result, &pair); err != nil || len(pair) < 2 {
			return 0, false, nil
		}
		valStr = fmt.Sprint(pair[1])
	default:
		var vec []struct {
			Value []any `json:"value"`
		}
		if err := json.Unmarshal(parsed.Data.Result, &vec); err != nil || len(vec) == 0 || len(vec[0].Value) < 2 {
			return 0, false, nil
		}
		valStr = fmt.Sprint(vec[0].Value[1])
	}
	v, err := strconv.ParseFloat(valStr, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false, nil
	}
	return v, true, nil
}

func clampPct(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	if v < 0 {
		v = 0
	} else if v > 100 {
		v = 100
	}
	r := math.Round(v*100) / 100
	return &r
}

func clampPositive(v float64, decimals int) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return nil
	}
	pow := math.Pow(10, float64(decimals))
	r := math.Round(v*pow) / pow
	return &r
}

// ListMetricNames fetches sorted metric names from Prometheus via /api/v1/label/__name__/values.
func (c *Client) ListMetricNames(ctx context.Context) ([]string, error) {
	base := strings.TrimRight(strings.TrimSpace(c.Config.URL), "/")
	if base == "" {
		return nil, fmt.Errorf("prometheus url is empty")
	}
	if err := notify.ValidateHTTPURL(base); err != nil {
		return nil, fmt.Errorf("invalid prometheus url: %w", err)
	}
	u := base + "/api/v1/label/__name__/values"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), c.Config.Password, c.Config.BearerToken))
	}
	switch strings.ToLower(c.Config.AuthType) {
	case "basic":
		req.SetBasicAuth(c.Config.Username, c.Config.Password)
	case "bearer":
		if c.Config.BearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.Config.BearerToken)
		}
	}
	cli := c.HTTPClient
	if cli == nil {
		cli = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", collector.RedactSecrets(err.Error(), c.Config.Password, c.Config.BearerToken))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		msg := collector.Truncate(collector.RedactSecrets(string(raw), c.Config.Password, c.Config.BearerToken), 300)
		return nil, fmt.Errorf("prometheus HTTP %d: %s", resp.StatusCode, msg)
	}
	var parsed struct {
		Status string   `json:"status"`
		Error  string   `json:"error"`
		Data   []string `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode prometheus metrics: %w", err)
	}
	if parsed.Status != "success" {
		return nil, fmt.Errorf("prometheus metrics error: %s", collector.Truncate(collector.RedactSecrets(parsed.Error, c.Config.Password, c.Config.BearerToken), 300))
	}
	seen := make(map[string]bool, len(parsed.Data))
	out := make([]string, 0, len(parsed.Data))
	for _, name := range parsed.Data {
		n := strings.TrimSpace(name)
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

var promqlFilterStopwords = map[string]bool{
	"sum":           true,
	"avg":           true,
	"rate":          true,
	"increase":      true,
	"irate":         true,
	"avg_over_time": true,
	"max_over_time": true,
	"min_over_time": true,
	"by":            true,
	"without":       true,
	"instance":      true,
	"device":        true,
	"mode":          true,
	"fstype":        true,
	"mountpoint":    true,
	"node":          true,
	"window":        true,
	"promql":        true,
	"vps":           true,
	"total":         true,
	"bytes":         true,
	"seconds":       true,
	"in":            true,
	"on":            true,
	"of":            true,
	"to":            true,
	"is":            true,
	"at":            true,
	"as":            true,
	"or":            true,
	"an":            true,
	"no":            true,
	"my":            true,
	"if":            true,
	"it":            true,
	"for":           true,
	"the":           true,
	"and":           true,
	"not":           true,
	"use":           true,
	"get":           true,
	"per":           true,
	"all":           true,
	"max":           true,
	"min":           true,
}

// FilterRelevantMetrics ranks Prometheus metric names relevant to a goal and user description
// (including optional reference PromQL expressions), returning at most limit unique entries.
func FilterRelevantMetrics(all []string, goal, description string, limit int) []string {
	if limit <= 0 {
		limit = 60
	}
	if len(all) == 0 {
		return nil
	}
	var goalKeys []string
	switch strings.ToLower(strings.TrimSpace(goal)) {
	case "power_30d", "power_ytd":
		goalKeys = []string{"energy", "kwh", "power", "watt", "meter", "plug", "socket", "electric", "ha_sensor", "hass", "tasmota", "shelly", "mijia", "voltage", "current"}
	case "vps_tx":
		goalKeys = []string{"transmit", "tx", "egress", "network", "net", "bytes", "sent", "out"}
	case "vps_rx":
		goalKeys = []string{"receive", "rx", "ingress", "network", "net", "bytes", "recv", "in"}
	case "node_cpu":
		goalKeys = []string{"cpu", "load", "node_cpu", "processor"}
	case "node_mem":
		goalKeys = []string{"memory", "mem", "ram", "swap"}
	case "node_disk":
		goalKeys = []string{"filesystem", "disk", "fs_", "storage", "mount", "avail", "size"}
	default:
		goalKeys = []string{"transmit", "receive", "network", "cpu", "memory", "filesystem", "energy", "power", "kwh", "watt", "disk", "mem", "node_"}
	}
	var descTokens []string
	seenTok := map[string]bool{}
	var exporterPrefixes []string
	seenPrefix := map[string]bool{}
	for _, part := range strings.FieldsFunc(strings.ToLower(description), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_')
	}) {
		if len(part) < 2 || promqlFilterStopwords[part] || seenTok[part] {
			continue
		}
		seenTok[part] = true
		descTokens = append(descTokens, part)
		if idx := strings.IndexByte(part, '_'); idx > 0 {
			pfx := part[:idx]
			if len(pfx) >= 3 && pfx != "node" && !promqlFilterStopwords[pfx] && !seenPrefix[pfx] {
				seenPrefix[pfx] = true
				exporterPrefixes = append(exporterPrefixes, pfx+"_")
			}
		}
	}
	type scoredMetric struct {
		name  string
		score int
	}
	scored := make([]scoredMetric, 0, len(all))
	seenName := map[string]bool{}
	for _, raw := range all {
		name := strings.TrimSpace(raw)
		if name == "" || seenName[name] {
			continue
		}
		seenName[name] = true
		lower := strings.ToLower(name)
		score := 0
		for _, dt := range descTokens {
			if lower == dt {
				score += 20
			} else if strings.Contains(lower, dt) {
				score += 10
			}
		}
		for _, pfx := range exporterPrefixes {
			if strings.HasPrefix(lower, pfx) {
				score += 6
			}
		}
		for i, gk := range goalKeys {
			if strings.Contains(lower, gk) {
				score += 5 - minInt(i, 3)
			}
		}
		if score > 0 {
			scored = append(scored, scoredMetric{name: name, score: score})
		}
	}
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].name < scored[j].name
	})
	if len(scored) == 0 {
		out := make([]string, 0, minInt(limit, len(all)))
		seenFallback := make(map[string]bool, minInt(limit, len(all)))
		for _, raw := range all {
			n := strings.TrimSpace(raw)
			if n == "" || seenFallback[n] {
				continue
			}
			seenFallback[n] = true
			out = append(out, n)
			if len(out) >= limit {
				break
			}
		}
		return out
	}
	if len(scored) > limit {
		scored = scored[:limit]
	}
	out := make([]string, len(scored))
	for i, s := range scored {
		out[i] = s.name
	}
	return out
}

// QueryNodeResources samples 7d avg CPU, 7d avg Memory, and current Disk usage percentages
// for one node from Prometheus. Missing, invalid, or failed metrics remain nil.
func (c *Client) QueryNodeResources(ctx context.Context, node, cpuExpr, memExpr, diskExpr string) NodeResourceUsage {
	return c.QueryNodeResourcesWithConfig(ctx, node, Config{
		NodeCPUExpr:  cpuExpr,
		NodeMemExpr:  memExpr,
		NodeDiskExpr: diskExpr,
	})
}

// QueryNodeResourcesWithConfig samples utilization percentages plus optional hardware capacity
// specs (CPU cores, total RAM GB, total Disk GB). Missing or failed capacity queries never flip
// an otherwise healthy utilization Status() to error.
func (c *Client) QueryNodeResourcesWithConfig(ctx context.Context, node string, cfg Config) NodeResourceUsage {
	var out NodeResourceUsage
	n := strings.TrimSpace(node)
	if n == "" {
		return out
	}
	cpuExpr := strings.TrimSpace(cfg.NodeCPUExpr)
	if cpuExpr == "" {
		cpuExpr = DefaultNodeCPUExpr
	}
	memExpr := strings.TrimSpace(cfg.NodeMemExpr)
	if memExpr == "" {
		memExpr = DefaultNodeMemExpr
	}
	diskExpr := strings.TrimSpace(cfg.NodeDiskExpr)
	if diskExpr == "" {
		diskExpr = DefaultNodeDiskExpr
	}
	cpuCoresExpr := strings.TrimSpace(cfg.NodeCPUCoresExpr)
	if cpuCoresExpr == "" {
		cpuCoresExpr = DefaultNodeCPUCoresExpr
	}
	memTotalExpr := strings.TrimSpace(cfg.NodeMemTotalExpr)
	if memTotalExpr == "" {
		memTotalExpr = DefaultNodeMemTotalExpr
	}
	diskTotalExpr := strings.TrimSpace(cfg.NodeDiskTotalExpr)
	if diskTotalExpr == "" {
		diskTotalExpr = DefaultNodeDiskTotalExpr
	}

	if v, found, err := c.QueryScalarOptional(ctx, RenderNodeExpr(cpuExpr, n)); err != nil {
		out.HadError = true
	} else if found {
		out.CPUAvg7dPct = clampPct(v)
	}
	if v, found, err := c.QueryScalarOptional(ctx, RenderNodeExpr(memExpr, n)); err != nil {
		out.HadError = true
	} else if found {
		out.MemAvg7dPct = clampPct(v)
	}
	if v, found, err := c.QueryScalarOptional(ctx, RenderNodeExpr(diskExpr, n)); err != nil {
		out.HadError = true
	} else if found {
		out.DiskUsedPct = clampPct(v)
	}

	// Optional capacity specs (best-effort; do not affect utilization Status/HadError)
	if v, found, err := c.QueryScalarOptional(ctx, RenderNodeExpr(cpuCoresExpr, n)); err == nil && found {
		out.CPUCores = clampPositive(v, 1)
	}
	if v, found, err := c.QueryScalarOptional(ctx, RenderNodeExpr(memTotalExpr, n)); err == nil && found {
		out.MemTotalGB = clampPositive(v, 1)
	}
	if v, found, err := c.QueryScalarOptional(ctx, RenderNodeExpr(diskTotalExpr, n)); err == nil && found {
		out.DiskTotalGB = clampPositive(v, 1)
	}
	return out
}
