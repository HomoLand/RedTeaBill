package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	promcol "github.com/HomoLand/RedTeaBill/internal/collector/prometheus"
	"github.com/HomoLand/RedTeaBill/internal/collector/registrar"
	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/currency"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/notify"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

const maxCachedElectricityAge = 7 * 24 * time.Hour

// ElectricityEstimate describes the resolved 30-day electricity usage & cost along with provenance.
type ElectricityEstimate struct {
	KWh            float64             `json:"kwh_30d"`
	Cost           float64             `json:"cost_30d"`
	Source         string              `json:"source"` // live | cached | bill | static | static_fallback | none
	PriorYTDKWh    float64             `json:"prior_ytd_kwh,omitempty"`
	PriorYTDSource string              `json:"prior_ytd_source,omitempty"` // prometheus_ytd | baseline | bills | baseline_and_bills | none
	SyncedAt       string              `json:"synced_at,omitempty"`
	LastError      string              `json:"last_error,omitempty"`
	StaleReason    string              `json:"stale_reason,omitempty"` // "" | "no_data" | "query_error"
	Breakdown      []promcol.TierUsage `json:"breakdown,omitempty"`
}

type userElecState struct {
	lastKWh     float64
	lastAt      string
	lastYTDKWh  float64
	lastYTDAt   string
	lastErr     string
	staleReason string
}

// Server wires together DB, cipher, FX, collectors, auth, notifier, and scheduler.
type Server struct {
	Store          *db.DB
	Cipher         *crypto.Cipher
	FX             *currency.Service
	Auth           *auth.Service
	Registry       *collector.Registry
	RDAP           *registrar.RDAP
	Notifier       *notify.Evaluator
	BaseCurDefault string
	StartedAt      time.Time

	syncMu      sync.Mutex
	running     map[string]bool
	promRunning map[string]bool
	evalRunning map[string]bool

	elecMu    sync.RWMutex
	elecState map[string]*userElecState
}

func NewServer(store *db.DB, cipher *crypto.Cipher, fx *currency.Service, authSvc *auth.Service, reg *collector.Registry, rdap *registrar.RDAP, baseCur string) *Server {
	s := &Server{
		Store:          store,
		Cipher:         cipher,
		FX:             fx,
		Auth:           authSvc,
		Registry:       reg,
		RDAP:           rdap,
		BaseCurDefault: baseCur,
		StartedAt:      time.Now().UTC(),
		running:        map[string]bool{},
		promRunning:    map[string]bool{},
		evalRunning:    map[string]bool{},
		elecState:      map[string]*userElecState{},
	}
	s.Notifier = &notify.Evaluator{
		Store:        store,
		Cipher:       cipher,
		FX:           fx,
		BaseCurrency: s.GetBaseCurrency,
		Budget:       s.GetMonthlyBudget,
		TotalSpend:   s.ComputeCurrentMonthlyTotal,
	}
	return s
}

func (s *Server) clearUserElecState(userID string) {
	s.elecMu.Lock()
	delete(s.elecState, userID)
	s.elecMu.Unlock()
}

func (s *Server) getUserElecSnapshot(userID string) userElecState {
	s.elecMu.RLock()
	st := s.elecState[userID]
	var cp userElecState
	if st != nil {
		cp = *st
	}
	s.elecMu.RUnlock()
	return cp
}

func (s *Server) setUserElecState(userID string, fn func(*userElecState)) {
	s.elecMu.Lock()
	st := s.elecState[userID]
	if st == nil {
		st = &userElecState{}
		s.elecState[userID] = st
	}
	fn(st)
	s.elecMu.Unlock()
}

func (s *Server) GetBaseCurrency(ctx context.Context, userID string) string {
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "base_currency"); err == nil && ok && strings.TrimSpace(st.ValueText) != "" {
		return strings.ToUpper(strings.TrimSpace(st.ValueText))
	}
	if s.BaseCurDefault != "" {
		return s.BaseCurDefault
	}
	return "CNY"
}

func (s *Server) GetMonthlyBudget(ctx context.Context, userID string) float64 {
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "monthly_budget"); err == nil && ok && st.ValueText != "" {
		var v float64
		if _, err := fmt.Sscanf(st.ValueText, "%f", &v); err == nil && v >= 0 {
			return v
		}
	}
	return 0
}

func (s *Server) GetPrometheusConfig(ctx context.Context, userID string) promcol.Config {
	cfg := promcol.DefaultConfig()
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "prometheus_config"); err == nil && ok && st.ValueText != "" {
		_ = json.Unmarshal([]byte(st.ValueText), &cfg)
	}
	if sec, ok, err := s.Store.GetUserSetting(ctx, userID, "prometheus_secrets"); err == nil && ok && sec.ValueText != "" {
		if m, err := s.Cipher.DecryptMap(sec.ValueText); err == nil {
			if p := m["password"]; p != "" {
				cfg.Password = p
			}
			if b := m["bearer_token"]; b != "" {
				cfg.BearerToken = b
			}
		}
	}
	return cfg
}

func (s *Server) GetPowerSourceConfig(ctx context.Context, userID string) promcol.PowerSourceConfig {
	def := promcol.DefaultPowerSourceConfig()
	cfg := def
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "power_source_config"); err == nil && ok && st.ValueText != "" {
		_ = json.Unmarshal([]byte(st.ValueText), &cfg)
	}
	switch cfg.Mode {
	case "prometheus_fallback", "prometheus", "static", "manual":
	default:
		cfg.Mode = def.Mode
	}
	if cfg.StaticWatts < 0 {
		cfg.StaticWatts = 0
	}
	if strings.TrimSpace(cfg.PromQLExpr) == "" {
		cfg.PromQLExpr = def.PromQLExpr
	}
	return cfg
}

func (s *Server) GetTrafficSourceConfig(ctx context.Context, userID string) promcol.TrafficSourceConfig {
	def := promcol.DefaultTrafficSourceConfig()
	cfg := def
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "traffic_source_config"); err == nil && ok && st.ValueText != "" {
		_ = json.Unmarshal([]byte(st.ValueText), &cfg)
	}
	switch cfg.Mode {
	case "provider_first", "prometheus_only", "provider_only":
	default:
		cfg.Mode = def.Mode
	}
	if strings.TrimSpace(cfg.VPSTXExpr) == "" {
		cfg.VPSTXExpr = def.VPSTXExpr
	}
	if strings.TrimSpace(cfg.VPSRXExpr) == "" {
		cfg.VPSRXExpr = def.VPSRXExpr
	}
	return cfg
}

func (s *Server) GetElectricityTariff(ctx context.Context, userID string) promcol.ElectricityTariff {
	t := promcol.DefaultTariff()
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "electricity_tariff"); err == nil && ok && st.ValueText != "" {
		_ = json.Unmarshal([]byte(st.ValueText), &t)
	}
	if t.Currency == "" {
		t.Currency = s.GetBaseCurrency(ctx, userID)
	}
	if !strings.EqualFold(t.TierCycle, "annual") {
		t.TierCycle = "monthly"
	} else {
		t.TierCycle = "annual"
	}
	return t
}

func (s *Server) resolveLLMSourceKey(ctx context.Context, userID, sourceID string) (string, error) {
	id := strings.TrimSpace(sourceID)
	ds, err := s.Store.GetDataSource(ctx, userID, id)
	if err != nil {
		return "", err
	}
	if ds == nil {
		return "", fmt.Errorf("referenced model provider source not found")
	}
	if !strings.EqualFold(ds.Category, "ai") {
		return "", fmt.Errorf("only model provider (ai) data sources can be reused for LLM")
	}
	secrets, err := s.Cipher.DecryptMap(ds.SecretsEnc)
	if err != nil {
		return "", fmt.Errorf("decrypt referenced source credentials: %w", err)
	}
	apiKey := strings.TrimSpace(secrets["api_key"])
	if apiKey == "" {
		if caps := s.providerCaps(ds.Provider); caps.LLMPreset != nil && caps.LLMPreset.KeyIncompatible && strings.TrimSpace(secrets["admin_api_key"]) != "" {
			return "", fmt.Errorf("OpenAI source only has admin_api_key configured; please add a standard api_key (sk-proj-...) for Smart Entry reuse")
		}
		return "", fmt.Errorf("referenced model provider source has no api_key configured")
	}
	return apiKey, nil
}

func (s *Server) GetLLMConfig(ctx context.Context, userID string) llm.Config {
	cfg := llm.DefaultConfig()
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "llm_config"); err == nil && ok && st.ValueText != "" {
		_ = json.Unmarshal([]byte(st.ValueText), &cfg)
	}
	if strings.TrimSpace(cfg.SourceID) != "" {
		if key, err := s.resolveLLMSourceKey(ctx, userID, cfg.SourceID); err == nil {
			cfg.APIKey = key
		} else {
			cfg.APIKey = ""
		}
		return cfg
	}
	if sec, ok, err := s.Store.GetUserSetting(ctx, userID, "llm_api_key"); err == nil && ok && sec.ValueText != "" {
		if plain, err := s.Cipher.DecryptString(sec.ValueText); err == nil {
			cfg.APIKey = plain
		}
	}
	return cfg
}

func (s *Server) loadLastGoodElectricityPayload(ctx context.Context, userID string) (kwh float64, syncedAt string, ytdKWh float64, ytdAt string) {
	st, ok, err := s.Store.GetUserSetting(ctx, userID, "last_good_electricity")
	if err != nil || !ok || strings.TrimSpace(st.ValueText) == "" {
		return 0, "", 0, ""
	}
	var payload struct {
		KWh      float64 `json:"kwh"`
		SyncedAt string  `json:"synced_at"`
		YTDKWh   float64 `json:"ytd_kwh"`
		YTDAt    string  `json:"ytd_at"`
	}
	if err := json.Unmarshal([]byte(st.ValueText), &payload); err != nil {
		return 0, "", 0, ""
	}
	return payload.KWh, payload.SyncedAt, payload.YTDKWh, payload.YTDAt
}

func (s *Server) loadLastGoodElectricity(ctx context.Context, userID string) (float64, string) {
	kwh, at, _, _ := s.loadLastGoodElectricityPayload(ctx, userID)
	return kwh, at
}

func (s *Server) saveLastGoodElectricity(ctx context.Context, userID string, kwh float64, syncedAt string, ytdKWh float64, ytdAt string) {
	if kwh <= 0 || syncedAt == "" || ytdKWh <= 0 || ytdAt == "" {
		prevKWh, prevAt, prevYTD, prevYTDAt := s.loadLastGoodElectricityPayload(ctx, userID)
		if kwh <= 0 || syncedAt == "" {
			kwh, syncedAt = prevKWh, prevAt
		}
		if ytdKWh <= 0 || ytdAt == "" {
			ytdKWh, ytdAt = prevYTD, prevYTDAt
		}
	}
	b, err := json.Marshal(map[string]any{
		"kwh":       kwh,
		"synced_at": syncedAt,
		"ytd_kwh":   ytdKWh,
		"ytd_at":    ytdAt,
	})
	if err != nil {
		return
	}
	_ = s.Store.SetUserSetting(ctx, userID, "last_good_electricity", string(b), false)
}

// ResolvePriorYTDKWh resolves cumulative kWh consumed earlier in the current calendar year
// for annual cumulative tiered electricity tariffs. Returns (0, "") for non-annual/flat tariffs.
func (s *Server) ResolvePriorYTDKWh(ctx context.Context, userID string, periodKWh float64, tariff promcol.ElectricityTariff, now time.Time) (float64, string) {
	if !strings.EqualFold(tariff.Mode, "tiered") || !strings.EqualFold(tariff.TierCycle, "annual") {
		return 0, ""
	}
	promCfg := s.GetPrometheusConfig(ctx, userID)
	powerCfg := s.GetPowerSourceConfig(ctx, userID)

	// 1. Live or cached Prometheus YTD sample (subtract current period to get prior offset)
	if strings.TrimSpace(powerCfg.YTDPromQLExpr) != "" && (powerCfg.Mode == "prometheus" || powerCfg.Mode == "prometheus_fallback") {
		st := s.getUserElecSnapshot(userID)
		ytdKWh, ytdAt := st.lastYTDKWh, st.lastYTDAt
		if ytdKWh <= 0 && promCfg.Enabled && strings.TrimSpace(promCfg.URL) != "" {
			_, _, ytdKWh, ytdAt = s.loadLastGoodElectricityPayload(ctx, userID)
		}
		if ytdKWh > 0 && ytdAt != "" {
			if t, err := time.Parse(time.RFC3339, ytdAt); err == nil && now.Sub(t) <= maxCachedElectricityAge && t.Year() == now.Year() {
				prior := math.Max(0, ytdKWh-math.Max(0, periodKWh))
				return prior, "prometheus_ytd"
			}
		}
	}

	// 2. Manual baseline + recorded electricity bills strictly before current month in same calendar year
	base := 0.0
	afterMonth := 0
	if tariff.YTDBaseKWh > 0 && (tariff.YTDBaseYear == 0 || tariff.YTDBaseYear == now.Year()) {
		base = tariff.YTDBaseKWh
		afterMonth = tariff.YTDBaseMonth
		if afterMonth < 0 {
			afterMonth = 0
		} else if afterMonth > 12 {
			afterMonth = 12
		}
	}

	billsKWh := 0.0
	if bills, err := s.Store.ListBills(ctx, userID, ""); err == nil {
		curYear := now.Year()
		curMonth := int(now.Month())
		for _, b := range bills {
			if !strings.EqualFold(b.Category, "electricity") || b.UsageKWh <= 0 || len(b.PaidDate) < 7 {
				continue
			}
			bt, err := time.Parse("2006-01", b.PaidDate[:7])
			if err != nil || bt.Year() != curYear {
				continue
			}
			bm := int(bt.Month())
			if bm > afterMonth && bm < curMonth {
				billsKWh += b.UsageKWh
			}
		}
	}

	switch {
	case base > 0 && billsKWh > 0:
		return base + billsKWh, "baseline_and_bills"
	case base > 0:
		return base, "baseline"
	case billsKWh > 0:
		return billsKWh, "bills"
	default:
		return 0, "none"
	}
}

func (s *Server) sumCurrentMonthElectricityBills(ctx context.Context, userID string, now time.Time, baseCur string, tariff promcol.ElectricityTariff) (float64, float64, []promcol.TierUsage, float64, string, bool) {
	month := now.Format("2006-01")
	bills, err := s.Store.ListBills(ctx, userID, "")
	if err != nil {
		return 0, 0, nil, 0, "", false
	}
	var mKWh, mCost float64
	for _, b := range bills {
		if strings.EqualFold(b.Category, "electricity") && strings.HasPrefix(b.PaidDate, month) {
			paidBase, _ := s.billBaseAmounts(ctx, b, baseCur)
			mKWh += b.UsageKWh
			mCost += paidBase
		}
	}
	if mCost <= 0 && mKWh <= 0 {
		return 0, 0, nil, 0, "", false
	}
	priorYTD, priorSrc := s.ResolvePriorYTDKWh(ctx, userID, mKWh, tariff, now)
	var bd []promcol.TierUsage
	if mKWh > 0 {
		_, bd = promcol.CalculateElectricityCostWithOffset(mKWh, priorYTD, tariff)
	}
	return mKWh, mCost, bd, priorYTD, priorSrc, true
}

func (s *Server) ResolveElectricityEstimate(ctx context.Context, userID string) ElectricityEstimate {
	tariff := s.GetElectricityTariff(ctx, userID)
	baseCur := s.GetBaseCurrency(ctx, userID)
	promCfg := s.GetPrometheusConfig(ctx, userID)
	powerCfg := s.GetPowerSourceConfig(ctx, userID)
	now := time.Now().UTC()

	calcBase := func(kwh float64) (float64, []promcol.TierUsage, float64, string) {
		priorYTD, priorSrc := s.ResolvePriorYTDKWh(ctx, userID, kwh, tariff, now)
		costNative, bd := promcol.CalculateElectricityCostWithOffset(kwh, priorYTD, tariff)
		return s.FX.Convert(costNative, tariff.Currency, baseCur), bd, priorYTD, priorSrc
	}

	if powerCfg.Mode == "static" {
		if powerCfg.StaticWatts > 0 {
			kwh := promcol.FallbackKWh30d(powerCfg.StaticWatts)
			cost, bd, priorYTD, priorSrc := calcBase(kwh)
			return ElectricityEstimate{
				KWh:            kwh,
				Cost:           cost,
				Source:         "static",
				PriorYTDKWh:    priorYTD,
				PriorYTDSource: priorSrc,
				Breakdown:      bd,
			}
		}
		return ElectricityEstimate{Source: "none"}
	}

	if powerCfg.Mode == "manual" {
		if mKWh, mCost, bd, priorYTD, priorSrc, ok := s.sumCurrentMonthElectricityBills(ctx, userID, now, baseCur, tariff); ok {
			return ElectricityEstimate{
				KWh:            mKWh,
				Cost:           mCost,
				Source:         "bill",
				PriorYTDKWh:    priorYTD,
				PriorYTDSource: priorSrc,
				Breakdown:      bd,
			}
		}
		return ElectricityEstimate{Source: "none"}
	}

	st := s.getUserElecSnapshot(userID)
	memKWh := st.lastKWh
	memAt := st.lastAt
	memErr := st.lastErr
	memStale := st.staleReason

	// 1. Live Prometheus sample
	if memKWh > 0 && memStale == "" && memErr == "" {
		cost, bd, priorYTD, priorSrc := calcBase(memKWh)
		return ElectricityEstimate{
			KWh:            memKWh,
			Cost:           cost,
			Source:         "live",
			PriorYTDKWh:    priorYTD,
			PriorYTDSource: priorSrc,
			SyncedAt:       memAt,
			Breakdown:      bd,
		}
	}

	// 2. Last-known-good cached Prometheus reading (memory or persisted)
	candKWh, candAt := memKWh, memAt
	if candKWh <= 0 && promCfg.Enabled && strings.TrimSpace(promCfg.URL) != "" {
		candKWh, candAt = s.loadLastGoodElectricity(ctx, userID)
	}
	if candKWh > 0 && candAt != "" {
		if t, err := time.Parse(time.RFC3339, candAt); err == nil && now.Sub(t) <= maxCachedElectricityAge {
			reason := memStale
			if reason == "" {
				if memErr != "" {
					reason = "query_error"
				} else {
					reason = "no_data"
				}
			}
			cost, bd, priorYTD, priorSrc := calcBase(candKWh)
			return ElectricityEstimate{
				KWh:            candKWh,
				Cost:           cost,
				Source:         "cached",
				PriorYTDKWh:    priorYTD,
				PriorYTDSource: priorSrc,
				SyncedAt:       candAt,
				LastError:      memErr,
				StaleReason:    reason,
				Breakdown:      bd,
			}
		}
	}

	// 3. Current-month unified electricity bills
	if mKWh, mCost, bd, priorYTD, priorSrc, ok := s.sumCurrentMonthElectricityBills(ctx, userID, now, baseCur, tariff); ok {
		return ElectricityEstimate{
			KWh:            mKWh,
			Cost:           mCost,
			Source:         "bill",
			PriorYTDKWh:    priorYTD,
			PriorYTDSource: priorSrc,
			SyncedAt:       memAt,
			LastError:      memErr,
			StaleReason:    memStale,
			Breakdown:      bd,
		}
	}

	// 4. Static fallback wattage estimate (prometheus_fallback mode only)
	if powerCfg.Mode == "prometheus_fallback" && powerCfg.StaticWatts > 0 {
		fbKWh := promcol.FallbackKWh30d(powerCfg.StaticWatts)
		cost, bd, priorYTD, priorSrc := calcBase(fbKWh)
		return ElectricityEstimate{
			KWh:            fbKWh,
			Cost:           cost,
			Source:         "static_fallback",
			PriorYTDKWh:    priorYTD,
			PriorYTDSource: priorSrc,
			SyncedAt:       memAt,
			LastError:      memErr,
			StaleReason:    memStale,
			Breakdown:      bd,
		}
	}

	return ElectricityEstimate{
		Source:      "none",
		SyncedAt:    memAt,
		LastError:   memErr,
		StaleReason: memStale,
	}
}

func (s *Server) GetElectricityStats(ctx context.Context, userID string) (float64, float64) {
	est := s.ResolveElectricityEstimate(ctx, userID)
	return est.KWh, est.Cost
}

func (s *Server) ComputeCurrentMonthlyTotal(ctx context.Context, userID string) float64 {
	fixed, cloud, elec := s.computeBreakdown(ctx, userID)
	return fixed + cloud + elec
}

func (s *Server) computeBreakdown(ctx context.Context, userID string) (fixed, cloud, elec float64) {
	baseCur := s.GetBaseCurrency(ctx, userID)
	activeBills := s.activeBillsBySub(ctx, userID, time.Now().UTC())
	subs, _ := s.Store.ListSubscriptions(ctx, userID)
	for _, sub := range subs {
		if sub.Status != "active" {
			continue
		}
		baseAmt, _ := s.effectiveSubBaseAmount(ctx, sub, activeBills, baseCur)
		fixed += renewal.MonthlyAmortized(baseAmt, sub.BillingCycle, sub.CustomCycleMonths)
	}
	syncedBySource := s.syncedCloudMonthlyBySource(ctx, subs, activeBills, baseCur)
	if snaps, err := s.Store.ListLatestCloudSnapshots(ctx, userID); err == nil {
		for _, cs := range snaps {
			mBase := s.FX.Convert(cs.MTDSpend, cs.Currency, baseCur)
			cloud += s.effectiveCloudSnapshotMTD(cs, mBase, syncedBySource)
		}
	}
	_, elec = s.GetElectricityStats(ctx, userID)
	return fixed, cloud, elec
}

func (s *Server) syncedCloudMonthlyBySource(ctx context.Context, subs []db.Subscription, activeBills map[string]db.Bill, baseCur string) map[string]float64 {
	out := map[string]float64{}
	for _, sub := range subs {
		if sub.Status != "active" {
			continue
		}
		ref := strings.TrimSpace(sub.ExternalRef)
		if !strings.HasPrefix(ref, "source:") {
			continue
		}
		parts := strings.SplitN(ref, ":", 3)
		if len(parts) < 3 || parts[1] == "" {
			continue
		}
		baseAmt, _ := s.effectiveSubBaseAmount(ctx, sub, activeBills, baseCur)
		out[parts[1]] += renewal.MonthlyAmortized(baseAmt, sub.BillingCycle, sub.CustomCycleMonths)
	}
	return out
}

func (s *Server) providerCaps(provider string) collector.ProviderCapabilities {
	if s.Registry == nil {
		return collector.ProviderCapabilities{}
	}
	if col, ok := s.Registry.Get(provider); ok {
		return col.Meta().Capabilities
	}
	return collector.ProviderCapabilities{}
}

func (s *Server) sourceNameMap(ctx context.Context, userID string) map[string]string {
	out := map[string]string{}
	if sources, err := s.Store.ListDataSources(ctx, userID); err == nil {
		for _, ds := range sources {
			if name := strings.TrimSpace(ds.Name); name != "" {
				out[ds.ID] = name
			}
		}
	}
	return out
}

func (s *Server) effectiveCloudSnapshotMTD(cs db.CloudSnapshot, mBase float64, syncedBySource map[string]float64) float64 {
	if s.providerCaps(cs.Provider).MTDDedupsSyncedSubs {
		return math.Max(0, mBase-syncedBySource[cs.SourceID])
	}
	return mBase
}

func (s *Server) domainSourceHasAutoRenew(provider string) bool {
	return s.providerCaps(provider).DomainAutoRenew
}

func (s *Server) defaultDomainCurrency(provider, registrar, baseCur string) string {
	if cur := strings.ToUpper(strings.TrimSpace(s.providerCaps(provider).DefaultDomainCurrency)); cur != "" {
		return cur
	}
	norm := collector.NormalizeVendor(registrar)
	if norm == "aliyun" || norm == "tencent" {
		return "CNY"
	}
	if norm != "" {
		if cur := strings.ToUpper(strings.TrimSpace(s.providerCaps(norm).DefaultDomainCurrency)); cur != "" {
			return cur
		}
	}
	r := strings.ToLower(strings.TrimSpace(registrar))
	for _, kw := range []string{"dnspod", "alibaba", "aliyun", "hichina", "tencent", "west.cn", "xinnet"} {
		if strings.Contains(r, kw) {
			return "CNY"
		}
	}
	if bc := strings.ToUpper(strings.TrimSpace(baseCur)); bc != "" {
		return bc
	}
	return "USD"
}

func normalizeDomainExpiryDate(raw string) string {
	dt, err := renewal.ParseDate(raw)
	if err != nil {
		return ""
	}
	return dt.Format("2006-01-02")
}

// resolveBillFX locks settlement exchange rate and base-currency amount for a bill.
func (s *Server) resolveBillFX(ctx context.Context, userID string, paidAmt float64, cur, reqBaseCur string, reqFXRate, reqBaseAmt *float64, existing *db.Bill) (baseCur string, fxRate, baseAmt float64, fxSource string) {
	cur = strings.ToUpper(strings.TrimSpace(cur))
	baseCur = strings.ToUpper(strings.TrimSpace(reqBaseCur))
	if baseCur == "" {
		if existing != nil && strings.TrimSpace(existing.BaseCurrency) != "" && strings.EqualFold(existing.Currency, cur) {
			baseCur = strings.ToUpper(strings.TrimSpace(existing.BaseCurrency))
		} else {
			baseCur = s.GetBaseCurrency(ctx, userID)
		}
	}
	if strings.EqualFold(cur, baseCur) {
		return baseCur, 1.0, round2(paidAmt), "auto"
	}
	if reqBaseAmt != nil && *reqBaseAmt > 0 {
		baseAmt = round2(*reqBaseAmt)
		if reqFXRate != nil && *reqFXRate > 0 {
			fxRate = roundRate(*reqFXRate)
		} else if paidAmt > 0 {
			fxRate = roundRate(baseAmt / paidAmt)
		}
		return baseCur, fxRate, baseAmt, "manual"
	}
	if reqFXRate != nil && *reqFXRate > 0 {
		fxRate = roundRate(*reqFXRate)
		baseAmt = round2(paidAmt * fxRate)
		return baseCur, fxRate, baseAmt, "manual"
	}
	if existing != nil && existing.FXRate > 0 && strings.EqualFold(existing.Currency, cur) && strings.EqualFold(existing.BaseCurrency, baseCur) {
		src := existing.FXSource
		if src == "" {
			src = "auto"
		}
		return baseCur, existing.FXRate, round2(paidAmt * existing.FXRate), src
	}
	fxRate = roundRate(s.FX.Convert(1, cur, baseCur))
	baseAmt = round2(s.FX.Convert(paidAmt, cur, baseCur))
	return baseCur, fxRate, baseAmt, "auto"
}

// billBaseAmounts returns locked settlement amounts converted only if the global base currency changed.
func (s *Server) billBaseAmounts(_ context.Context, b db.Bill, targetBaseCur string) (paidBase, discBase float64) {
	if strings.EqualFold(b.BaseCurrency, targetBaseCur) {
		paidBase = round2(b.BaseAmount)
		if b.FXRate > 0 {
			discBase = round2(b.DiscountAmount * b.FXRate)
		} else {
			discBase = round2(s.FX.Convert(b.DiscountAmount, b.Currency, targetBaseCur))
		}
		return paidBase, discBase
	}
	paidBase = round2(s.FX.Convert(b.BaseAmount, b.BaseCurrency, targetBaseCur))
	if b.FXRate > 0 {
		discBase = round2(s.FX.Convert(b.DiscountAmount*b.FXRate, b.BaseCurrency, targetBaseCur))
	} else {
		discBase = round2(s.FX.Convert(b.DiscountAmount, b.Currency, targetBaseCur))
	}
	return paidBase, discBase
}

// activeBillsBySub returns the most recent bill covering today's service period per subscription.
func (s *Server) activeBillsBySub(ctx context.Context, userID string, now time.Time) map[string]db.Bill {
	today := now.UTC().Format("2006-01-02")
	out := map[string]db.Bill{}
	bills, err := s.Store.ListBills(ctx, userID, "")
	if err != nil {
		return out
	}
	for _, b := range bills {
		if b.SubscriptionID == "" || b.PeriodStart == "" || b.PeriodEnd == "" {
			continue
		}
		if _, exists := out[b.SubscriptionID]; exists {
			continue
		}
		if b.PeriodStart <= today && today < b.PeriodEnd {
			out[b.SubscriptionID] = b
		}
	}
	return out
}

func (s *Server) effectiveSubBaseAmount(ctx context.Context, sub db.Subscription, activeBills map[string]db.Bill, baseCur string) (float64, bool) {
	if b, ok := activeBills[sub.ID]; ok {
		if paidBase, _ := s.billBaseAmounts(ctx, b, baseCur); paidBase > 0 {
			return paidBase, true
		}
	}
	return s.FX.Convert(sub.Amount, sub.Currency, baseCur), false
}

func (s *Server) RollupCurrentMonth(ctx context.Context, userID string) {
	fixed, cloud, elec := s.computeBreakdown(ctx, userID)
	baseCur := s.GetBaseCurrency(ctx, userID)
	month := time.Now().UTC().Format("2006-01")
	_ = s.Store.UpsertMonthlySpend(ctx, &db.MonthlySpendHistory{
		UserID:            userID,
		Month:             month,
		Currency:          baseCur,
		FixedAmount:       round2(fixed),
		CloudAmount:       round2(cloud),
		ElectricityAmount: round2(elec),
		TotalAmount:       round2(fixed + cloud + elec),
	})
}

// SyncDataSource executes a single data source collector and persists its snapshot.
func (s *Server) SyncDataSource(ctx context.Context, userID, sourceID string) (*collector.CollectResult, error) {
	ds, err := s.Store.GetDataSource(ctx, userID, sourceID)
	if err != nil || ds == nil {
		return nil, fmt.Errorf("data source not found")
	}
	runKey := userID + ":" + sourceID
	s.syncMu.Lock()
	if s.running[runKey] {
		s.syncMu.Unlock()
		return nil, fmt.Errorf("sync already in progress")
	}
	s.running[runKey] = true
	s.syncMu.Unlock()
	defer func() {
		s.syncMu.Lock()
		delete(s.running, runKey)
		s.syncMu.Unlock()
	}()
	col, ok := s.Registry.Get(ds.Provider)
	if !ok {
		return nil, fmt.Errorf("unknown provider %q", ds.Provider)
	}
	caps := col.Meta().Capabilities
	secrets, err := s.Cipher.DecryptMap(ds.SecretsEnc)
	if err != nil {
		_ = s.Store.UpdateDataSourceSyncResult(ctx, userID, ds.ID, "error", "decrypt secrets: "+err.Error(), ds.ConsecutiveFailures+1)
		return nil, err
	}
	cfg := collector.ParseJSONConfig(ds.ConfigJSON)
	res, err := col.Collect(ctx, cfg, secrets)
	if err != nil {
		_ = s.Store.UpdateDataSourceSyncResult(ctx, userID, ds.ID, "error", err.Error(), ds.ConsecutiveFailures+1)
		return nil, err
	}

	now := db.NowRFC3339()
	if res.Cloud != nil {
		svcJSON, _ := json.Marshal(res.Cloud.Services)
		extraJSON, _ := json.Marshal(res.Cloud.Extra)
		if err := s.Store.InsertCloudSnapshot(ctx, &db.CloudSnapshot{
			UserID:             userID,
			SourceID:           ds.ID,
			Provider:           ds.Provider,
			AccountName:        ds.Name,
			Balance:            res.Cloud.Balance,
			CashBalance:        res.Cloud.CashBalance,
			CreditBalance:      res.Cloud.CreditBalance,
			CreditsApplied:     res.Cloud.CreditsApplied,
			MTDSpend:           res.Cloud.MTDSpend,
			Currency:           res.Cloud.Currency,
			ServicesJSON:       string(svcJSON),
			TrafficRemainingGB: res.Cloud.TrafficRemainingGB,
			TrafficTotalGB:     res.Cloud.TrafficTotalGB,
			ExtraJSON:          string(extraJSON),
			SyncedAt:           now,
		}); err != nil {
			slog.Warn("insert cloud snapshot failed", "source_id", ds.ID, "err", err)
		}
	}
	if len(res.Subscriptions) > 0 {
		for _, item := range res.Subscriptions {
			extKey := strings.TrimSpace(item.ExternalKey)
			if extKey == "" {
				continue
			}
			cat := item.Category
			if cat == "" {
				cat = "cloud_fixed"
			}
			var vendor string
			if caps.IsMultiVendorPanel {
				vendor = strings.TrimSpace(ds.Name)
				if vendor == "" {
					vendor = ds.Provider
				}
			} else {
				vendor = collector.NormalizeVendor(item.Vendor)
				if vendor == "" {
					vendor = ds.Provider
				}
			}
			cur := item.Currency
			if cur == "" {
				cur = "USD"
			}
			cycle := strings.TrimSpace(item.BillingCycle)
			if err := s.Store.UpsertSyncedSubscription(ctx, &db.Subscription{
				UserID:          userID,
				Name:            item.Name,
				Category:        cat,
				Vendor:          vendor,
				BillingType:     "fixed",
				Currency:        cur,
				Amount:          item.Amount,
				BillingCycle:    cycle,
				NextRenewalDate: item.NextRenewalDate,
				AutoRenew:       item.AutoRenew,
				Status:          "active",
				LinkedEntity:    item.LinkedEntity,
				TrafficQuotaGB:  item.TrafficQuotaGB,
				TrafficResetDay: item.TrafficResetDay,
				Notes:           item.Notes,
				ExternalRef:     fmt.Sprintf("source:%s:%s", ds.ID, extKey),
			}); err != nil {
				slog.Warn("upsert synced subscription failed", "source_id", ds.ID, "external_key", extKey, "err", err)
			}
		}
	}
	if (caps.HasTraffic || len(res.Traffic) > 0) && !res.SkipTrafficReplace {
		panelAccount := ds.Provider
		if caps.IsMultiVendorPanel {
			if nm := strings.TrimSpace(ds.Name); nm != "" {
				panelAccount = nm
			}
		}
		items := make([]db.PanelTrafficSnapshot, 0, len(res.Traffic))
		for _, tr := range res.Traffic {
			pct := 0.0
			if tr.QuotaGB > 0 {
				pct = round2((tr.UsedGB / tr.QuotaGB) * 100.0)
			}
			items = append(items, db.PanelTrafficSnapshot{
				UserID:      userID,
				SourceID:    ds.ID,
				Provider:    ds.Provider,
				AccountName: panelAccount,
				ServerID:    tr.ServerID,
				ServerName:  tr.ServerName,
				Hostname:    tr.Hostname,
				UsedGB:      round2(tr.UsedGB),
				QuotaGB:     round2(tr.QuotaGB),
				PercentUsed: pct,
				TrafficMode: tr.TrafficMode,
				PeriodStart: tr.PeriodStart,
				PeriodEnd:   tr.PeriodEnd,
				SyncedAt:    now,
			})
		}
		if err := s.Store.ReplacePanelTrafficSnapshots(ctx, userID, ds.ID, items); err != nil {
			slog.Warn("replace panel traffic snapshots failed", "source_id", ds.ID, "err", err)
		}
	}
	if len(res.Domains) > 0 {
		syncSubs := collector.CfgBool(cfg, "sync_subscriptions", true)
		hasAR := s.domainSourceHasAutoRenew(ds.Provider)
		isRDAP := strings.EqualFold(ds.Category, "rdap")
		baseCur := ""
		if syncSubs {
			baseCur = s.GetBaseCurrency(ctx, userID)
		}
		for _, dom := range res.Domains {
			domName := strings.ToLower(strings.TrimSpace(dom.Domain))
			registrar := collector.NormalizeVendor(dom.Registrar)
			if registrar == "" && !isRDAP {
				registrar = ds.Provider
			}
			stJSON, _ := json.Marshal(dom.Status)
			if err := s.Store.UpsertDomainRecord(ctx, &db.DomainRecord{
				UserID:     userID,
				SourceID:   ds.ID,
				Domain:     domName,
				Registrar:  registrar,
				ExpiresAt:  dom.ExpiresAt,
				AutoRenew:  dom.AutoRenew,
				StatusJSON: string(stJSON),
				SourceType: ds.Provider,
				SyncedAt:   now,
			}); err != nil {
				slog.Warn("upsert domain record failed", "source_id", ds.ID, "domain", domName, "err", err)
			}
			if !syncSubs || domName == "" {
				continue
			}
			vendor := registrar
			if vendor == "" {
				vendor = ds.Provider
			}
			cur := strings.ToUpper(strings.TrimSpace(dom.RenewalCurrency))
			if cur == "" {
				cur = s.defaultDomainCurrency(ds.Provider, vendor, baseCur)
			}
			if err := s.Store.UpsertSyncedDomainSubscription(ctx, &db.Subscription{
				UserID:          userID,
				Name:            domName,
				Category:        "domain",
				Vendor:          vendor,
				BillingType:     "fixed",
				Currency:        cur,
				Amount:          dom.RenewalPrice,
				BillingCycle:    "annual",
				NextRenewalDate: normalizeDomainExpiryDate(dom.ExpiresAt),
				AutoRenew:       dom.AutoRenew,
				LinkedEntity:    domName,
			}, hasAR); err != nil {
				slog.Warn("upsert synced domain subscription failed", "source_id", ds.ID, "domain", domName, "err", err)
			}
		}
	}
	if res.AI != nil {
		extraJSON, _ := json.Marshal(res.AI.Extra)
		if err := s.Store.InsertAICreditSnapshot(ctx, &db.AICreditSnapshot{
			UserID:           userID,
			SourceID:         ds.ID,
			Provider:         ds.Provider,
			AccountName:      ds.Name,
			RemainingBalance: res.AI.RemainingBalance,
			TotalUsage:       res.AI.TotalUsage,
			Currency:         res.AI.Currency,
			ExtraJSON:        string(extraJSON),
			SyncedAt:         now,
		}); err != nil {
			slog.Warn("insert ai credit snapshot failed", "source_id", ds.ID, "err", err)
		}
	}

	status := "ok"
	warnMsg := ""
	if len(res.Warnings) > 0 {
		warnMsg = strings.Join(res.Warnings, "; ")
	}
	if err := s.Store.UpdateDataSourceSyncResult(ctx, userID, ds.ID, status, warnMsg, 0); err != nil {
		slog.Warn("update data source sync result failed", "source_id", ds.ID, "err", err)
	}
	s.RollupCurrentMonth(ctx, userID)
	return res, nil
}

func (s *Server) pollPrometheusElectricity(ctx context.Context, userID string, cli *promcol.Client, expr string, now time.Time) {
	kwh, found, err := cli.QueryScalarOptional(ctx, expr)
	var persistAt string
	s.setUserElecState(userID, func(st *userElecState) {
		switch {
		case err != nil:
			st.lastErr = err.Error()
			st.staleReason = "query_error"
		case !found || kwh <= 0:
			st.lastErr = ""
			st.staleReason = "no_data"
		default:
			persistAt = now.Format(time.RFC3339)
			st.lastKWh = kwh
			st.lastAt = persistAt
			st.lastErr = ""
			st.staleReason = ""
		}
	})
	if persistAt != "" {
		s.saveLastGoodElectricity(ctx, userID, kwh, persistAt, 0, "")
	}
}

func (s *Server) pollPrometheusElectricityYTD(ctx context.Context, userID string, cli *promcol.Client, expr string, now time.Time) {
	ytd, found, err := cli.QueryScalarOptional(ctx, expr)
	if err != nil || !found || ytd <= 0 {
		return
	}
	ts := now.Format(time.RFC3339)
	s.setUserElecState(userID, func(st *userElecState) {
		st.lastYTDKWh = ytd
		st.lastYTDAt = ts
	})
	s.saveLastGoodElectricity(ctx, userID, 0, "", ytd, ts)
}

// SyncPrometheus polls external Prometheus for homelab electricity & VPS traffic quotas for one user.
func (s *Server) SyncPrometheus(ctx context.Context, userID string) error {
	cfg := s.GetPrometheusConfig(ctx, userID)
	if !cfg.Enabled || strings.TrimSpace(cfg.URL) == "" {
		return nil
	}
	cli := promcol.NewClient(cfg)
	powerCfg := s.GetPowerSourceConfig(ctx, userID)
	trafficCfg := s.GetTrafficSourceConfig(ctx, userID)
	now := time.Now().UTC()

	// 1. Homelab electricity (30d + optional YTD cumulative)
	if (powerCfg.Mode == "prometheus" || powerCfg.Mode == "prometheus_fallback") && strings.TrimSpace(powerCfg.PromQLExpr) != "" {
		s.pollPrometheusElectricity(ctx, userID, cli, powerCfg.PromQLExpr, now)
	}
	if (powerCfg.Mode == "prometheus" || powerCfg.Mode == "prometheus_fallback") && strings.TrimSpace(powerCfg.YTDPromQLExpr) != "" {
		s.pollPrometheusElectricityYTD(ctx, userID, cli, powerCfg.YTDPromQLExpr, now)
	}

	// 2. Small-vendor VPS monthly traffic quotas
	if trafficCfg.Mode != "provider_only" {
		subs, err := s.Store.ListSubscriptions(ctx, userID)
		if err == nil {
			for _, sub := range subs {
				if sub.Status != "active" || sub.Category != "vps" || sub.TrafficQuotaGB <= 0 || strings.TrimSpace(sub.LinkedEntity) == "" {
					continue
				}
				pStart, pEnd, win := promcol.BillingCycleWindow(sub.TrafficResetDay, now)
				node := strings.TrimSpace(sub.LinkedEntity)
				var txBytes, rxBytes float64
				mode := strings.ToLower(sub.TrafficMode)
				needTX := mode != "rx"
				needRX := mode != "tx"
				if needTX && strings.TrimSpace(trafficCfg.VPSTXExpr) != "" {
					v, found, err := cli.QueryScalarOptional(ctx, promcol.RenderVPSTrafficExpr(trafficCfg.VPSTXExpr, node, win))
					if err != nil || !found {
						continue
					}
					txBytes = v
				}
				if needRX && strings.TrimSpace(trafficCfg.VPSRXExpr) != "" {
					v, found, err := cli.QueryScalarOptional(ctx, promcol.RenderVPSTrafficExpr(trafficCfg.VPSRXExpr, node, win))
					if err != nil || !found {
						continue
					}
					rxBytes = v
				}
				var usedBytes float64
				switch mode {
				case "tx":
					usedBytes = txBytes
				case "rx":
					usedBytes = rxBytes
				case "max":
					usedBytes = math.Max(txBytes, rxBytes)
				default:
					usedBytes = txBytes + rxBytes
				}
				usedGB := usedBytes / (1024 * 1024 * 1024)
				pct := 0.0
				if sub.TrafficQuotaGB > 0 {
					pct = (usedGB / sub.TrafficQuotaGB) * 100.0
				}
				_ = s.Store.InsertVPSTrafficSnapshot(ctx, &db.VPSTrafficSnapshot{
					UserID:         userID,
					SubscriptionID: sub.ID,
					NodeName:       node,
					UsedGB:         round2(usedGB),
					QuotaGB:        sub.TrafficQuotaGB,
					PercentUsed:    round2(pct),
					PeriodStart:    pStart.Format("2006-01-02"),
					PeriodEnd:      pEnd.Format("2006-01-02"),
					SyncedAt:       now.Format(time.RFC3339),
				})
			}
		}
	}
	s.RollupCurrentMonth(ctx, userID)
	return nil
}

// SyncRDAPDomains runs zero-key RDAP checks for one user's known domains & domain-category subscriptions.
func (s *Server) SyncRDAPDomains(ctx context.Context, userID string) (int, []string) {
	seen := map[string]bool{}
	var domains []string
	if doms, err := s.Store.ListDomainRecords(ctx, userID); err == nil {
		for _, d := range doms {
			name := strings.ToLower(strings.TrimSpace(d.Domain))
			if name != "" && strings.Contains(name, ".") && !seen[name] {
				seen[name] = true
				domains = append(domains, name)
			}
		}
	}
	if subs, err := s.Store.ListSubscriptions(ctx, userID); err == nil {
		for _, sub := range subs {
			if sub.Status != "active" || sub.Category != "domain" {
				continue
			}
			cand := strings.ToLower(strings.TrimSpace(sub.LinkedEntity))
			if cand == "" {
				cand = strings.ToLower(strings.TrimSpace(sub.Name))
			}
			if cand != "" && strings.Contains(cand, ".") && !strings.Contains(cand, " ") && !seen[cand] {
				seen[cand] = true
				domains = append(domains, cand)
			}
		}
	}
	checked := 0
	var warnings []string
	for _, d := range domains {
		item, err := s.RDAP.Lookup(ctx, d)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", d, err))
			continue
		}
		stJSON, _ := json.Marshal(item.Status)
		_ = s.Store.UpsertDomainRecord(ctx, &db.DomainRecord{
			UserID:     userID,
			Domain:     item.Domain,
			Registrar:  collector.NormalizeVendor(item.Registrar),
			ExpiresAt:  item.ExpiresAt,
			StatusJSON: string(stJSON),
			SourceType: "rdap",
			SyncedAt:   db.NowRFC3339(),
		})
		if expDate := normalizeDomainExpiryDate(item.ExpiresAt); expDate != "" {
			if err := s.Store.RefreshDomainSubscriptionExpiry(ctx, userID, item.Domain, expDate); err != nil {
				slog.Warn("refresh domain subscription expiry failed", "domain", item.Domain, "err", err)
			}
		}
		checked++
	}
	return checked, warnings
}

// StartScheduler runs periodic background syncs until ctx is canceled and returns a channel closed once all in-flight jobs finish.
func (s *Server) StartScheduler(ctx context.Context, tickSeconds int) <-chan struct{} {
	if tickSeconds < 10 {
		tickSeconds = 60
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		defer wg.Wait()

		// Initial async FX & monthly rollup for every enabled user (bounded timeout).
		fxCtx, fxCancel := context.WithTimeout(ctx, 15*time.Second)
		_ = s.FX.SyncRates(fxCtx)
		fxCancel()
		if users, err := s.Store.ListEnabledUsers(ctx); err == nil {
			for _, u := range users {
				s.RollupCurrentMonth(ctx, u.ID)
			}
		}

		ticker := time.NewTicker(time.Duration(tickSeconds) * time.Second)
		defer ticker.Stop()
		lastFXDay := time.Now().UTC().Format("2006-01-02")
		lastPromAt := time.Time{}

		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				utc := now.UTC()
				today := utc.Format("2006-01-02")

				users, err := s.Store.ListEnabledUsers(ctx)
				if err != nil {
					slog.Warn("list enabled users failed in scheduler", "err", err)
					continue
				}

				// Daily FX, session/snapshot/alert retention cleanup & RDAP check
				if today != lastFXDay {
					lastFXDay = today
					cutoff := utc.AddDate(0, 0, -90).Format(time.RFC3339)
					if err := s.Store.PruneExpiredSessions(ctx); err != nil {
						slog.Warn("prune expired sessions failed", "err", err)
					}
					if err := s.Store.PruneOldSnapshots(ctx, cutoff); err != nil {
						slog.Warn("prune old snapshots failed", "err", err)
					}
					if err := s.Store.PruneOldAlertLogs(ctx, cutoff); err != nil {
						slog.Warn("prune old alert logs failed", "err", err)
					}
					fxCtx, fxCancel := context.WithTimeout(ctx, 15*time.Second)
					if err := s.FX.SyncRates(fxCtx); err != nil {
						slog.Warn("scheduled fx sync failed", "err", err)
					}
					fxCancel()
					for _, u := range users {
						uid := u.ID
						wg.Add(1)
						go func() {
							defer wg.Done()
							rCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
							defer cancel()
							_, _ = s.SyncRDAPDomains(rCtx, uid)
						}()
					}
				}

				pollProm := utc.Sub(lastPromAt) >= 5*time.Minute
				if pollProm {
					lastPromAt = utc
				}

				for _, u := range users {
					uid := u.ID
					// Poll enabled data sources whose interval elapsed
					if sources, err := s.Store.ListDataSources(ctx, uid); err == nil {
						for _, ds := range sources {
							if !ds.Enabled {
								continue
							}
							due := ds.LastSyncAt == ""
							if !due {
								if last, err := time.Parse(time.RFC3339, ds.LastSyncAt); err == nil {
									interval := time.Duration(ds.SyncIntervalMinutes) * time.Minute
									if interval < time.Minute {
										interval = time.Minute
									}
									due = utc.Sub(last) >= interval
								} else {
									due = true
								}
							}
							if due {
								id := ds.ID
								wg.Add(1)
								go func() {
									defer wg.Done()
									sCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
									defer cancel()
									if _, err := s.SyncDataSource(sCtx, uid, id); err != nil {
										slog.Warn("data source sync failed", "user_id", uid, "source_id", id, "err", err)
									}
								}()
							}
						}
					}

					// Poll Prometheus every 5 minutes when enabled (async, per-user guarded & bounded)
					if pollProm {
						s.syncMu.Lock()
						busy := s.promRunning[uid]
						if !busy {
							s.promRunning[uid] = true
						}
						s.syncMu.Unlock()
						if !busy {
							wg.Add(1)
							go func() {
								defer wg.Done()
								defer func() {
									s.syncMu.Lock()
									delete(s.promRunning, uid)
									s.syncMu.Unlock()
								}()
								pCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
								defer cancel()
								if err := s.SyncPrometheus(pCtx, uid); err != nil {
									slog.Warn("prometheus sync failed", "user_id", uid, "err", err)
								}
							}()
						}
					}

					// Evaluate alert rules with daily dedup (async, per-user guarded & bounded)
					s.syncMu.Lock()
					evalBusy := s.evalRunning[uid]
					if !evalBusy {
						s.evalRunning[uid] = true
					}
					s.syncMu.Unlock()
					if !evalBusy {
						wg.Add(1)
						go func() {
							defer wg.Done()
							defer func() {
								s.syncMu.Lock()
								delete(s.evalRunning, uid)
								s.syncMu.Unlock()
							}()
							eCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
							defer cancel()
							if _, err := s.Notifier.Evaluate(eCtx, uid, utc); err != nil {
								slog.Warn("alert evaluation failed", "user_id", uid, "err", err)
							}
						}()
					}
				}
			}
		}
	}()
	return done
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func roundRate(v float64) float64 {
	if v == 0 {
		return 0
	}
	if math.Abs(v) < 0.001 {
		return math.Round(v*1e8) / 1e8
	}
	return math.Round(v*1e6) / 1e6
}
