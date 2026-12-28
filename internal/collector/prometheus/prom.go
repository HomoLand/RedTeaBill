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

// Config holds external read-only Prometheus connection settings.
type Config struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	AuthType    string `json:"auth_type"` // none | basic | bearer
	Username    string `json:"username"`
	Password    string `json:"password,omitempty"`
	BearerToken string `json:"bearer_token,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		AuthType: "none",
	}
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
		if tier.UpToKWh > 0 {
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
	r := strings.NewReplacer("{{node}}", node, "{{window}}", window)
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
			ResultType string `json:"resultType"`
			Result     []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, false, fmt.Errorf("decode prometheus response: %w", err)
	}
	if parsed.Status != "success" {
		return 0, false, fmt.Errorf("prometheus query error: %s", parsed.Error)
	}
	if len(parsed.Data.Result) == 0 || len(parsed.Data.Result[0].Value) < 2 {
		return 0, false, nil
	}
	valStr := fmt.Sprint(parsed.Data.Result[0].Value[1])
	v, err := strconv.ParseFloat(valStr, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false, nil
	}
	return v, true, nil
}
