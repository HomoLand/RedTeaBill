package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"sort"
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

const (
	maxCachedElectricityAge = 7 * 24 * time.Hour
	nodeResourcesSettingKey = "prometheus_node_resources"
)

// NodeResourceSnapshot caches Prometheus-sampled CPU/Mem/Disk percentages for one subscription.
type NodeResourceSnapshot struct {
	Node        string   `json:"node"`
	CPUAvg7dPct *float64 `json:"cpu_avg_7d_pct,omitempty"`
	MemAvg7dPct *float64 `json:"mem_avg_7d_pct,omitempty"`
	DiskUsedPct *float64 `json:"disk_used_pct,omitempty"`
	CPUCores    *float64 `json:"cpu_cores,omitempty"`
	MemTotalGB  *float64 `json:"mem_total_gb,omitempty"`
	DiskTotalGB *float64 `json:"disk_total_gb,omitempty"`
	Status      string   `json:"status"` // ok | partial | no_data | error
	SyncedAt    string   `json:"synced_at,omitempty"`
}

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
	DemoMode       bool

	syncMu             sync.Mutex
	running            map[string]bool
	emailRunning       map[string]bool
	promRunning        map[string]bool
	nodeResRunning     map[string]bool
	evalRunning        map[string]bool
	insightsRunning    map[string]bool
	insightsRetryAfter map[string]time.Time
	digestRunning      map[string]bool
	digestRetryAfter   map[string]time.Time

	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWg     sync.WaitGroup

	assistantMu       sync.Mutex
	assistantSessions map[string]*assistantSession
	pendingActions    map[string]*pendingActionBatch
	tgSuggestions     map[string]*tgPendingSuggestion

	tgBotMu sync.Mutex
	tgBots  map[string]*tgBotRunner

	elecMu    sync.RWMutex
	elecState map[string]*userElecState

	emailParser emailParseFunc
}

func NewServer(store *db.DB, cipher *crypto.Cipher, fx *currency.Service, authSvc *auth.Service, reg *collector.Registry, rdap *registrar.RDAP, baseCur string) *Server {
	bgCtx, bgCancel := context.WithCancel(context.Background())
	s := &Server{
		Store:              store,
		Cipher:             cipher,
		FX:                 fx,
		Auth:               authSvc,
		Registry:           reg,
		RDAP:               rdap,
		BaseCurDefault:     baseCur,
		StartedAt:          time.Now().UTC(),
		running:            map[string]bool{},
		emailRunning:       map[string]bool{},
		promRunning:        map[string]bool{},
		nodeResRunning:     map[string]bool{},
		evalRunning:        map[string]bool{},
		insightsRunning:    map[string]bool{},
		insightsRetryAfter: map[string]time.Time{},
		digestRunning:      map[string]bool{},
		digestRetryAfter:   map[string]time.Time{},
		bgCtx:              bgCtx,
		bgCancel:           bgCancel,
		assistantSessions:  map[string]*assistantSession{},
		pendingActions:     map[string]*pendingActionBatch{},
		tgSuggestions:      map[string]*tgPendingSuggestion{},
		tgBots:             map[string]*tgBotRunner{},
		elecState:          map[string]*userElecState{},
	}
	s.Notifier = &notify.Evaluator{
		Store:              store,
		Cipher:             cipher,
		FX:                 fx,
		BaseCurrency:       s.GetDisplayCurrency,
		AccountingCurrency: s.GetAccountingCurrency,
		Budget:             s.GetMonthlyBudget,
		TotalSpend:         s.ComputeCurrentMonthlyTotal,
		AttributeAlert:     s.attributeAlertForNotify,
		PowerTierForecast: func(ctx context.Context, userID string) *notify.PowerTierAlertInfo {
			tariff := s.GetElectricityTariff(ctx, userID)
			est := s.ResolveElectricityEstimate(ctx, userID)
			f := promcol.PredictAnnualTierJump(est.KWh, est.PriorYTDKWh, tariff, time.Now().UTC())
			if f == nil {
				return nil
			}
			return &notify.PowerTierAlertInfo{
				CurrentTier:         f.CurrentTier,
				YTDKWh:              f.YTDKWh,
				RemainingKWh:        f.RemainingKWh,
				DaysUntilJump:       f.DaysUntilJump,
				EstimatedJumpDate:   f.EstimatedJumpDate,
				WillJumpThisYear:    f.WillJumpThisYear,
				AlreadyMaxTier:      f.AlreadyMaxTier,
				DeltaPer100WMonthly: f.DeltaPer100WMonthly,
				Currency:            f.Currency,
			}
		},
	}
	return s
}

func (s *Server) attributeAlertForNotify(ctx context.Context, userID string, alert notify.AlertPayload) string {
	cfg := s.GetLLMConfig(ctx, userID)
	if !cfg.AlertAttributionEnabled || !cfg.IsReady() {
		return ""
	}
	scopes := cfg.EffectiveInsightsScopes()
	if !scopes.Any() {
		return ""
	}
	lang := cfg.InsightsLang
	if lang != "en" {
		lang = "zh"
	}
	now := time.Now().UTC()
	snap := s.buildInsightsSnapshotWithOptions(ctx, userID, now, scopes, false)
	diag, err := llm.GenerateAlertAttribution(ctx, nil, cfg, alert.RuleType, alert.Title, alert.Message, snap, lang, now)
	if err != nil || strings.TrimSpace(diag) == "" {
		return ""
	}
	if lang == "en" {
		return "AI Diagnosis:\n" + diag
	}
	return "AI 诊断：\n" + diag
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

// GetDisplayCurrency returns the user's preferred currency for dashboards, charts, and summaries (may include RTB).
func (s *Server) GetDisplayCurrency(ctx context.Context, userID string) string {
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "display_currency"); err == nil && ok && strings.TrimSpace(st.ValueText) != "" {
		return strings.ToUpper(strings.TrimSpace(st.ValueText))
	}
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "base_currency"); err == nil && ok && strings.TrimSpace(st.ValueText) != "" {
		return strings.ToUpper(strings.TrimSpace(st.ValueText))
	}
	if s.BaseCurDefault != "" {
		return strings.ToUpper(strings.TrimSpace(s.BaseCurDefault))
	}
	return "CNY"
}

// GetRedTeaUnitScale returns the user's preferred RTB unit scaling mode ("auto" or "bottle").
func (s *Server) GetRedTeaUnitScale(ctx context.Context, userID string) string {
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "redtea_unit_scale"); err == nil && ok {
		if strings.EqualFold(strings.TrimSpace(st.ValueText), "bottle") {
			return "bottle"
		}
	}
	return "auto"
}

// GetAccountingCurrency returns the user's fiat settlement/accounting currency (never RTB).
func (s *Server) GetAccountingCurrency(ctx context.Context, userID string) string {
	for _, key := range []string{"accounting_currency", "base_currency"} {
		if st, ok, err := s.Store.GetUserSetting(ctx, userID, key); err == nil && ok {
			if cur := strings.ToUpper(strings.TrimSpace(st.ValueText)); cur != "" && cur != "RTB" {
				return cur
			}
		}
	}
	if def := strings.ToUpper(strings.TrimSpace(s.BaseCurDefault)); def != "" && def != "RTB" {
		return def
	}
	return "CNY"
}

// GetMonthlyBudgetNative returns the configured monthly budget amount and its native currency.
func (s *Server) GetMonthlyBudgetNative(ctx context.Context, userID string) (float64, string) {
	amt := 0.0
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "monthly_budget"); err == nil && ok && st.ValueText != "" {
		var v float64
		if _, err := fmt.Sscanf(st.ValueText, "%f", &v); err == nil && v >= 0 {
			amt = v
		}
	}
	cur := s.GetAccountingCurrency(ctx, userID)
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "monthly_budget_currency"); err == nil && ok && strings.TrimSpace(st.ValueText) != "" {
		cur = strings.ToUpper(strings.TrimSpace(st.ValueText))
	}
	return amt, cur
}

// GetMonthlyBudgetIn returns the monthly budget converted into targetCur.
func (s *Server) GetMonthlyBudgetIn(ctx context.Context, userID, targetCur string) float64 {
	amt, cur := s.GetMonthlyBudgetNative(ctx, userID)
	if amt <= 0 {
		return 0
	}
	return s.FX.Convert(amt, cur, targetCur)
}

// GetMonthlyBudget returns the monthly budget converted into the user's display currency.
func (s *Server) GetMonthlyBudget(ctx context.Context, userID string) float64 {
	return s.GetMonthlyBudgetIn(ctx, userID, s.GetDisplayCurrency(ctx, userID))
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
	if strings.TrimSpace(cfg.NodeCPUExpr) == "" {
		cfg.NodeCPUExpr = promcol.DefaultNodeCPUExpr
	}
	if strings.TrimSpace(cfg.NodeMemExpr) == "" {
		cfg.NodeMemExpr = promcol.DefaultNodeMemExpr
	}
	if strings.TrimSpace(cfg.NodeDiskExpr) == "" {
		cfg.NodeDiskExpr = promcol.DefaultNodeDiskExpr
	}
	if strings.TrimSpace(cfg.NodeCPUCoresExpr) == "" {
		cfg.NodeCPUCoresExpr = promcol.DefaultNodeCPUCoresExpr
	}
	if strings.TrimSpace(cfg.NodeMemTotalExpr) == "" {
		cfg.NodeMemTotalExpr = promcol.DefaultNodeMemTotalExpr
	}
	if strings.TrimSpace(cfg.NodeDiskTotalExpr) == "" {
		cfg.NodeDiskTotalExpr = promcol.DefaultNodeDiskTotalExpr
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
	if cur := strings.ToUpper(strings.TrimSpace(t.Currency)); cur == "" || cur == "RTB" {
		t.Currency = s.GetAccountingCurrency(ctx, userID)
	} else {
		t.Currency = cur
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

func (s *Server) clearInsightsRetryBackoff(userID string) {
	s.syncMu.Lock()
	delete(s.insightsRetryAfter, userID)
	s.syncMu.Unlock()
}

func (s *Server) setInsightsRetryBackoff(userID string, until time.Time) {
	s.syncMu.Lock()
	s.insightsRetryAfter[userID] = until
	s.syncMu.Unlock()
}

func (s *Server) clearDigestRetryBackoff(userID string) {
	s.syncMu.Lock()
	delete(s.digestRetryAfter, userID)
	s.syncMu.Unlock()
}

func (s *Server) setDigestRetryBackoff(userID string, until time.Time) {
	s.syncMu.Lock()
	s.digestRetryAfter[userID] = until
	s.syncMu.Unlock()
}

func (s *Server) GetLLMConfig(ctx context.Context, userID string) llm.Config {
	cfg := llm.DefaultConfig()
	if st, ok, err := s.Store.GetUserSetting(ctx, userID, "llm_config"); err == nil && ok && st.ValueText != "" {
		_ = json.Unmarshal([]byte(st.ValueText), &cfg)
	}
	if cfg.StreamEnabled == nil {
		t := true
		cfg.StreamEnabled = &t
	}
	cfg.InsightsSchedule = llm.NormalizeInsightsSchedule(cfg.InsightsSchedule)
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.InsightsLang)), "en") {
		cfg.InsightsLang = "en"
	} else {
		cfg.InsightsLang = "zh"
	}
	if cfg.InsightsScopes == nil {
		def := llm.DefaultInsightsScopes()
		cfg.InsightsScopes = &def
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

func (s *Server) loadNodeResourceSnapshots(ctx context.Context, userID string) map[string]NodeResourceSnapshot {
	st, ok, err := s.Store.GetUserSetting(ctx, userID, nodeResourcesSettingKey)
	if err != nil || !ok || strings.TrimSpace(st.ValueText) == "" {
		return map[string]NodeResourceSnapshot{}
	}
	var out map[string]NodeResourceSnapshot
	if err := json.Unmarshal([]byte(st.ValueText), &out); err != nil || out == nil {
		return map[string]NodeResourceSnapshot{}
	}
	return out
}

func (s *Server) saveNodeResourceSnapshots(ctx context.Context, userID string, snaps map[string]NodeResourceSnapshot) {
	if snaps == nil {
		snaps = map[string]NodeResourceSnapshot{}
	}
	b, err := json.Marshal(snaps)
	if err != nil {
		return
	}
	_ = s.Store.SetUserSetting(ctx, userID, nodeResourcesSettingKey, string(b), false)
}

// WaitBackground cancels and waits for tracked background tasks started via triggerNodeResourceSync.
func (s *Server) WaitBackground() {
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.bgWg.Wait()
}

func (s *Server) triggerNodeResourceSync(userID string, timeout time.Duration) {
	if userID == "" {
		return
	}
	s.syncMu.Lock()
	if s.nodeResRunning[userID] {
		s.syncMu.Unlock()
		return
	}
	s.nodeResRunning[userID] = true
	baseCtx := s.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	s.bgWg.Add(1)
	s.syncMu.Unlock()
	go func() {
		defer s.bgWg.Done()
		defer func() {
			s.syncMu.Lock()
			delete(s.nodeResRunning, userID)
			s.syncMu.Unlock()
		}()
		bgCtx, cancel := context.WithTimeout(baseCtx, timeout)
		defer cancel()
		s.SyncPrometheusNodeResources(bgCtx, userID, nil)
	}()
}

// SyncPrometheusNodeResources queries Prometheus on demand for 7d avg CPU, 7d avg Memory, Disk
// usage, and optional hardware capacity across active VPS/cloud_fixed/hardware subscriptions.
// Pass 1 prioritizes subscriptions with an explicit PrometheusNode; Pass 2 fills fallback
// LinkedEntity matches up to 100 unique nodes. Existing good snapshots for the same node are
// preserved (up to 24h) when a refresh encounters a transient error, timeout, or empty scrape.
func (s *Server) SyncPrometheusNodeResources(ctx context.Context, userID string, subs []db.Subscription) map[string]NodeResourceSnapshot {
	promCfg := s.GetPrometheusConfig(ctx, userID)
	if !promCfg.Enabled || strings.TrimSpace(promCfg.URL) == "" {
		return nil
	}
	if subs == nil {
		subs, _ = s.Store.ListSubscriptions(ctx, userID)
	}
	prev := s.loadNodeResourceSnapshots(ctx, userID)
	subToNode := make(map[string]string)
	uniqueNodes := make([]string, 0)
	seenNode := make(map[string]bool)
	const maxUniqueNodes = 100

	collectSub := func(sub db.Subscription, explicitOnly bool) {
		if sub.Status != "active" {
			return
		}
		cat := strings.ToLower(strings.TrimSpace(sub.Category))
		if cat != "vps" && cat != "cloud_fixed" && cat != "hardware" {
			return
		}
		hasExplicit := strings.TrimSpace(sub.PrometheusNode) != ""
		if explicitOnly && !hasExplicit {
			return
		}
		if !explicitOnly && hasExplicit {
			return
		}
		node := strings.TrimSpace(sub.EffectivePrometheusNode())
		if node == "" {
			return
		}
		if !seenNode[node] {
			if len(uniqueNodes) >= maxUniqueNodes {
				return
			}
			seenNode[node] = true
			uniqueNodes = append(uniqueNodes, node)
		}
		subToNode[sub.ID] = node
	}
	// Pass 1: explicit PrometheusNode always takes priority
	for _, sub := range subs {
		collectSub(sub, true)
	}
	// Pass 2: fallback LinkedEntity
	for _, sub := range subs {
		collectSub(sub, false)
	}

	if len(uniqueNodes) == 0 {
		s.saveNodeResourceSnapshots(ctx, userID, map[string]NodeResourceSnapshot{})
		return map[string]NodeResourceSnapshot{}
	}
	qCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cli := promcol.NewClient(promCfg)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	byNode := make(map[string]NodeResourceSnapshot, len(uniqueNodes))
	var mu sync.Mutex
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, node := range uniqueNodes {
		n := node
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-qCtx.Done():
				mu.Lock()
				byNode[n] = NodeResourceSnapshot{Node: n, Status: "error", SyncedAt: nowStr}
				mu.Unlock()
				return
			}
			defer func() { <-sem }()
			nCtx, nCancel := context.WithTimeout(qCtx, 10*time.Second)
			res := cli.QueryNodeResourcesWithConfig(nCtx, n, promCfg)
			nCancel()
			mu.Lock()
			byNode[n] = NodeResourceSnapshot{
				Node:        n,
				CPUAvg7dPct: res.CPUAvg7dPct,
				MemAvg7dPct: res.MemAvg7dPct,
				DiskUsedPct: res.DiskUsedPct,
				CPUCores:    res.CPUCores,
				MemTotalGB:  res.MemTotalGB,
				DiskTotalGB: res.DiskTotalGB,
				Status:      res.Status(),
				SyncedAt:    nowStr,
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil
	}
	now := time.Now().UTC()
	const maxCachedNodeResAge = 24 * time.Hour
	canPreserve := func(p NodeResourceSnapshot, node string) bool {
		if !strings.EqualFold(strings.TrimSpace(p.Node), node) {
			return false
		}
		if p.CPUAvg7dPct == nil && p.MemAvg7dPct == nil && p.DiskUsedPct == nil {
			return false
		}
		if t, err := time.Parse(time.RFC3339, p.SyncedAt); err == nil {
			return now.Sub(t) <= maxCachedNodeResAge
		}
		return false
	}
	out := make(map[string]NodeResourceSnapshot, len(subToNode))
	for subID, node := range subToNode {
		if snap, ok := byNode[node]; ok {
			if snap.Status == "error" || snap.Status == "no_data" {
				if p, hasPrev := prev[subID]; hasPrev && canPreserve(p, node) {
					out[subID] = p
					continue
				}
			}
			out[subID] = snap
		} else if p, hasPrev := prev[subID]; hasPrev && canPreserve(p, node) {
			out[subID] = p
		} else {
			out[subID] = NodeResourceSnapshot{Node: node, Status: "error", SyncedAt: nowStr}
		}
	}
	s.saveNodeResourceSnapshots(ctx, userID, out)
	return out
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

func hasCurrentMonthElectricityBill(bills []db.Bill, curMonth string) bool {
	for _, b := range bills {
		if strings.EqualFold(strings.TrimSpace(b.Category), "electricity") && strings.HasPrefix(strings.TrimSpace(b.PaidDate), curMonth) {
			return true
		}
	}
	return false
}

// avgRecentElectricityBills averages up to the 3 most recent prior months of electricity bills
// so manual/prometheus modes can project power spend even before the current month's bill arrives.
func (s *Server) avgRecentElectricityBills(ctx context.Context, userID string, now time.Time, baseCur string, tariff promcol.ElectricityTariff) (float64, float64, []promcol.TierUsage, float64, string, bool) {
	curMonth := now.Format("2006-01")
	bills, err := s.Store.ListBills(ctx, userID, "")
	if err != nil {
		return 0, 0, nil, 0, "", false
	}
	type monthSum struct {
		kwh  float64
		cost float64
	}
	byMonth := map[string]*monthSum{}
	for _, b := range bills {
		if !strings.EqualFold(strings.TrimSpace(b.Category), "electricity") || len(strings.TrimSpace(b.PaidDate)) < 7 {
			continue
		}
		ym := strings.TrimSpace(b.PaidDate)[:7]
		if ym >= curMonth {
			continue
		}
		paidBase, _ := s.billBaseAmounts(ctx, b, baseCur)
		kwh := b.UsageKWh
		if !isFiniteNonNeg(kwh) {
			kwh = 0
		}
		if paidBase <= 0 && kwh <= 0 {
			continue
		}
		ms := byMonth[ym]
		if ms == nil {
			ms = &monthSum{}
			byMonth[ym] = ms
		}
		ms.kwh += kwh
		ms.cost += paidBase
	}
	if len(byMonth) == 0 {
		return 0, 0, nil, 0, "", false
	}
	months := make([]string, 0, len(byMonth))
	for ym := range byMonth {
		months = append(months, ym)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(months)))
	if len(months) > 3 {
		months = months[:3]
	}
	var sumKWh, sumCost float64
	var kwhMonths, costMonths int
	for _, ym := range months {
		ms := byMonth[ym]
		if ms.kwh > 0 {
			sumKWh += ms.kwh
			kwhMonths++
		}
		if ms.cost > 0 {
			sumCost += ms.cost
			costMonths++
		}
	}
	if kwhMonths == 0 && costMonths == 0 {
		return 0, 0, nil, 0, "", false
	}
	var avgKWh, avgCost float64
	if kwhMonths > 0 {
		avgKWh = round2(sumKWh / float64(kwhMonths))
	}
	if costMonths > 0 {
		avgCost = round2(sumCost / float64(costMonths))
	}
	priorYTD, priorSrc := s.ResolvePriorYTDKWh(ctx, userID, avgKWh, tariff, now)
	var bd []promcol.TierUsage
	if avgKWh > 0 {
		costNative, tierBD := promcol.CalculateElectricityCostWithOffset(avgKWh, priorYTD, tariff)
		bd = tierBD
		if costNative > 0 {
			avgCost = s.FX.Convert(costNative, tariff.Currency, baseCur)
		}
	}
	return avgKWh, avgCost, bd, priorYTD, priorSrc, true
}

// EstimateAnnualElectricityCostIn projects 12 months of electricity cost in targetCur.
// For annual-tiered tariffs with known kWh usage, it evaluates a full calendar year from zero YTD
// instead of naively multiplying a Tier-3 month by 12.
func (s *Server) EstimateAnnualElectricityCostIn(ctx context.Context, userID string, est ElectricityEstimate, targetCur string) float64 {
	kwh, cost := est.KWh, est.Cost
	if !isFiniteNonNeg(kwh) {
		kwh = 0
	}
	if !isFiniteNonNeg(cost) {
		cost = 0
	}
	if kwh <= 0 && cost <= 0 {
		return 0
	}
	baseCur := strings.ToUpper(strings.TrimSpace(targetCur))
	if baseCur == "" {
		baseCur = s.GetDisplayCurrency(ctx, userID)
	}
	tariff := s.GetElectricityTariff(ctx, userID)
	if kwh > 0 && strings.EqualFold(tariff.Mode, "tiered") && strings.EqualFold(tariff.TierCycle, "annual") && len(tariff.Tiers) > 0 {
		annualNative, _ := promcol.CalculateElectricityCostWithOffset(kwh*12, 0, tariff)
		if conv := s.FX.Convert(annualNative, tariff.Currency, baseCur); isFiniteNonNeg(conv) {
			return conv
		}
		return 0
	}
	if out := cost * 12; isFiniteNonNeg(out) {
		return out
	}
	return 0
}

func (s *Server) ResolveElectricityEstimate(ctx context.Context, userID string) ElectricityEstimate {
	return s.ResolveElectricityEstimateIn(ctx, userID, s.GetDisplayCurrency(ctx, userID))
}

func (s *Server) ResolveElectricityEstimateIn(ctx context.Context, userID, targetCur string) ElectricityEstimate {
	tariff := s.GetElectricityTariff(ctx, userID)
	baseCur := strings.ToUpper(strings.TrimSpace(targetCur))
	if baseCur == "" {
		baseCur = s.GetDisplayCurrency(ctx, userID)
	}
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
		if hKWh, hCost, bd, priorYTD, priorSrc, ok := s.avgRecentElectricityBills(ctx, userID, now, baseCur, tariff); ok {
			return ElectricityEstimate{
				KWh:            hKWh,
				Cost:           hCost,
				Source:         "bill_history",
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

	// 5. Recent historical electricity bills average (when no live/cache/current-month bill/static fallback applies)
	if hKWh, hCost, bd, priorYTD, priorSrc, ok := s.avgRecentElectricityBills(ctx, userID, now, baseCur, tariff); ok {
		return ElectricityEstimate{
			KWh:            hKWh,
			Cost:           hCost,
			Source:         "bill_history",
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

func (s *Server) GetElectricityStatsIn(ctx context.Context, userID, targetCur string) (float64, float64) {
	est := s.ResolveElectricityEstimateIn(ctx, userID, targetCur)
	return est.KWh, est.Cost
}

func (s *Server) GetElectricityStats(ctx context.Context, userID string) (float64, float64) {
	return s.GetElectricityStatsIn(ctx, userID, s.GetDisplayCurrency(ctx, userID))
}

func (s *Server) ComputeCurrentMonthlyTotal(ctx context.Context, userID string) float64 {
	fixed, cloud, elec, oneOff := s.computeBreakdown(ctx, userID)
	return fixed + cloud + elec + oneOff
}

func (s *Server) computeBreakdown(ctx context.Context, userID string) (fixed, cloud, elec, oneOff float64) {
	return s.computeBreakdownIn(ctx, userID, s.GetDisplayCurrency(ctx, userID))
}

func (s *Server) computeBreakdownIn(ctx context.Context, userID, targetCur string) (fixed, cloud, elec, oneOff float64) {
	baseCur := strings.ToUpper(strings.TrimSpace(targetCur))
	if baseCur == "" {
		baseCur = s.GetDisplayCurrency(ctx, userID)
	}
	now := time.Now().UTC()
	subs, _ := s.Store.ListSubscriptions(ctx, userID)
	allBills, _ := s.Store.ListBills(ctx, userID, "")
	activeBills := renewal.ResolveActiveBillsListBySub(subs, allBills, now)
	subByID := make(map[string]db.Subscription, len(subs))
	for _, sub := range subs {
		subByID[sub.ID] = sub
		if sub.Status != "active" {
			continue
		}
		mAmt, _ := s.effectiveSubMonthlyAmount(ctx, sub, activeBills, baseCur)
		fixed += mAmt
	}
	for _, b := range allBills {
		if isOneOffMonthlyBill(b, subByID, now) {
			oneOff += s.oneOffBillMonthlyAmount(ctx, b, baseCur)
		}
	}
	syncedBySource := s.syncedCloudMonthlyBySource(ctx, subs, activeBills, baseCur)
	if snaps, err := s.Store.ListLatestCloudSnapshots(ctx, userID); err == nil {
		for _, cs := range snaps {
			mBase := s.FX.Convert(cs.MTDSpend, cs.Currency, baseCur)
			cloud += s.effectiveCloudSnapshotMTD(cs, mBase, syncedBySource)
		}
	}
	elecEst := s.ResolveElectricityEstimateIn(ctx, userID, baseCur)
	return fixed, cloud, elecEst.Cost, oneOff
}

func (s *Server) syncedCloudMonthlyBySource(ctx context.Context, subs []db.Subscription, activeBills map[string][]db.Bill, baseCur string) map[string]float64 {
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
		mAmt, _ := s.effectiveSubMonthlyAmount(ctx, sub, activeBills, baseCur)
		out[parts[1]] += mAmt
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

func (s *Server) sourceSiteMap(ctx context.Context, userID string) map[string]string {
	out := map[string]string{}
	if sources, err := s.Store.ListDataSources(ctx, userID); err == nil {
		for _, ds := range sources {
			if site := strings.ToLower(strings.TrimSpace(collector.CfgString(collector.ParseJSONConfig(ds.ConfigJSON), "site", ""))); site != "" {
				out[ds.ID] = site
			}
		}
	}
	return out
}

func (s *Server) enrichCloudSnapshots(ctx context.Context, userID string, snaps []db.CloudSnapshot) {
	if len(snaps) == 0 {
		return
	}
	names := s.sourceNameMap(ctx, userID)
	sites := s.sourceSiteMap(ctx, userID)
	for i := range snaps {
		if nm := names[snaps[i].SourceID]; nm != "" {
			snaps[i].AccountName = nm
		}
		if site := sites[snaps[i].SourceID]; site != "" {
			snaps[i].Site = site
		} else if snaps[i].ExtraJSON != "" {
			var extra map[string]any
			if json.Unmarshal([]byte(snaps[i].ExtraJSON), &extra) == nil {
				if site, ok := extra["site"].(string); ok {
					snaps[i].Site = strings.ToLower(strings.TrimSpace(site))
				}
			}
		}
	}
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

// resolveBillFX locks settlement exchange rate and accounting-currency amount for a bill.
func (s *Server) resolveBillFX(ctx context.Context, userID string, paidAmt float64, cur, reqBaseCur string, reqFXRate, reqBaseAmt *float64, existing *db.Bill) (baseCur string, fxRate, baseAmt float64, fxSource string) {
	cur = strings.ToUpper(strings.TrimSpace(cur))
	baseCur = strings.ToUpper(strings.TrimSpace(reqBaseCur))
	if baseCur == "" || baseCur == "RTB" {
		if existing != nil && strings.TrimSpace(existing.BaseCurrency) != "" && strings.ToUpper(strings.TrimSpace(existing.BaseCurrency)) != "RTB" && strings.EqualFold(existing.Currency, cur) {
			baseCur = strings.ToUpper(strings.TrimSpace(existing.BaseCurrency))
		} else {
			baseCur = s.GetAccountingCurrency(ctx, userID)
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

// billDisplayFXRate returns the effective FX rate from b.Currency to targetBaseCur
// consistent with billBaseAmounts(ctx, b, targetBaseCur). Returns 0 when currencies match.
func (s *Server) billDisplayFXRate(b db.Bill, targetBaseCur string, paidBase float64) float64 {
	cur := strings.ToUpper(strings.TrimSpace(b.Currency))
	target := strings.ToUpper(strings.TrimSpace(targetBaseCur))
	if cur == "" || target == "" || cur == target {
		return 0
	}
	if strings.EqualFold(b.BaseCurrency, target) {
		if isFiniteNonNeg(b.FXRate) && b.FXRate > 0 {
			return roundRate(b.FXRate)
		}
		if b.PaidAmount > 0 && paidBase > 0 {
			if r := paidBase / b.PaidAmount; isFiniteNonNeg(r) && r > 0 {
				return roundRate(r)
			}
		}
		return roundRate(s.FX.Convert(1, cur, target))
	}
	acctCur := strings.ToUpper(strings.TrimSpace(b.BaseCurrency))
	if acctCur != "" && acctCur != "RTB" && isFiniteNonNeg(b.FXRate) && b.FXRate > 0 {
		acctToTarget := s.FX.Convert(1, acctCur, target)
		if isFiniteNonNeg(acctToTarget) && acctToTarget > 0 {
			if r := b.FXRate * acctToTarget; isFiniteNonNeg(r) && r > 0 {
				return roundRate(r)
			}
		}
	}
	if b.PaidAmount > 0 && paidBase > 0 {
		if r := paidBase / b.PaidAmount; isFiniteNonNeg(r) && r > 0 {
			return roundRate(r)
		}
	}
	return roundRate(s.FX.Convert(1, cur, target))
}

func validateBillPeriodRange(start, end string) bool {
	ps := strings.TrimSpace(start)
	pe := strings.TrimSpace(end)
	if len(ps) < 10 || len(pe) < 10 {
		return true
	}
	return ps[:10] <= pe[:10]
}

// accumulateOneOffBills sums monthly-amortized active one-off/floating bills in targetCur
// and optionally updates category and vendor totals.
func (s *Server) accumulateOneOffBills(ctx context.Context, allBills []db.Bill, subByID map[string]db.Subscription, now time.Time, targetCur string, byCategory, byVendor map[string]float64) float64 {
	var total float64
	for _, b := range allBills {
		if !isOneOffMonthlyBill(b, subByID, now) {
			continue
		}
		mAmt := s.oneOffBillMonthlyAmount(ctx, b, targetCur)
		total += mAmt
		if mAmt > 0 && (byCategory != nil || byVendor != nil) {
			if byCategory != nil {
				cat := strings.TrimSpace(b.Category)
				if cat == "" {
					cat = "other"
				}
				byCategory[cat] += mAmt
			}
			if byVendor != nil {
				vendor := collector.NormalizeVendor(b.Vendor)
				if vendor == "" {
					vendor = strings.TrimSpace(b.Title)
				}
				if vendor != "" {
					byVendor[vendor] += mAmt
				}
			}
		}
	}
	return total
}

// effectiveSubMonthlyAmount returns the amortized monthly spend for a fixed subscription,
// summing all bills covering the current cycle (e.g. initial charge + mid-cycle proration/upgrade).
// Zero-amount floating subscriptions return 0 so their bills are counted cleanly in the one-off bucket.
func (s *Server) effectiveSubMonthlyAmount(ctx context.Context, sub db.Subscription, activeBills map[string][]db.Bill, baseCur string) (float64, bool) {
	if sub.Amount <= 0 {
		return 0, false
	}
	if list := activeBills[sub.ID]; len(list) > 0 {
		var total float64
		matched := false
		for _, b := range list {
			if b.PaidAmount > 0 || b.DiscountAmount > 0 || b.ListAmount > 0 || b.BaseAmount > 0 {
				paidBase, _ := s.billBaseAmounts(ctx, b, baseCur)
				if paidBase >= 0 {
					total += renewal.BillMonthlyAmortized(b, &sub, paidBase)
					matched = true
				}
			}
		}
		if matched {
			return total, true
		}
	}
	return renewal.MonthlyAmortized(s.FX.Convert(sub.Amount, sub.Currency, baseCur), sub.BillingCycle, sub.CustomCycleMonths), false
}

// isOneOffMonthlyBill reports whether bill b belongs to now's monthly spend as an ad-hoc/floating expense:
// non-electricity bills with no active fixed-amount subscription (standalone, missing/inactive, or amount <= 0).
func isOneOffMonthlyBill(b db.Bill, subByID map[string]db.Subscription, now time.Time) bool {
	if strings.EqualFold(strings.TrimSpace(b.Category), "electricity") {
		return false
	}
	if !renewal.IsOneOffBillActiveForDate(b, now) {
		return false
	}
	subID := strings.TrimSpace(b.SubscriptionID)
	if subID == "" {
		return true
	}
	sub, ok := subByID[subID]
	if !ok || sub.Status != "active" || sub.Amount <= 0 {
		return true
	}
	return false
}

func (s *Server) oneOffBillMonthlyAmount(ctx context.Context, b db.Bill, targetCur string) float64 {
	paidBase, _ := s.billBaseAmounts(ctx, b, targetCur)
	return renewal.BillMonthlyAmortized(b, nil, paidBase)
}

func (s *Server) RollupCurrentMonth(ctx context.Context, userID string) {
	acctCur := s.GetAccountingCurrency(ctx, userID)
	fixed, cloud, elec, oneOff := s.computeBreakdownIn(ctx, userID, acctCur)
	month := time.Now().UTC().Format("2006-01")
	_ = s.Store.UpsertMonthlySpend(ctx, &db.MonthlySpendHistory{
		UserID:            userID,
		Month:             month,
		Currency:          acctCur,
		FixedAmount:       round2(fixed),
		CloudAmount:       round2(cloud),
		ElectricityAmount: round2(elec),
		OneOffAmount:      round2(oneOff),
		TotalAmount:       round2(fixed + cloud + elec + oneOff),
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
			baseCur = s.GetAccountingCurrency(ctx, userID)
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
				node := sub.EffectivePrometheusNode()
				if sub.Status != "active" || sub.Category != "vps" || node == "" {
					continue
				}
				pStart, pEnd, win := promcol.BillingCycleWindow(sub.TrafficResetDay, now)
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
	// 3. Node CPU / Memory / Disk snapshots (always refreshed when Prometheus is enabled)
	s.SyncPrometheusNodeResources(ctx, userID, nil)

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
		defer s.stopAllTelegramBots()
		var wg sync.WaitGroup
		defer wg.Wait()

		// Start opt-in Telegram polling bots (skipped in DEMO_MODE)
		s.reconcileTelegramBots(ctx)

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

				s.reconcileTelegramBots(ctx)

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

					llmCfg := s.GetLLMConfig(ctx, uid)

					// Poll enabled IMAP billing inboxes when due (skip in demo mode or without LLM ready)
					if !s.DemoMode && llmCfg.IsReady() {
						if inboxes, err := s.Store.ListEmailInboxes(ctx, uid); err == nil {
							for _, in := range inboxes {
								if !in.Enabled {
									continue
								}
								due := in.LastSyncAt == ""
								if !due {
									if last, err := time.Parse(time.RFC3339, in.LastSyncAt); err == nil {
										interval := time.Duration(in.SyncIntervalMinutes) * time.Minute
										if interval < 5*time.Minute {
											interval = 5 * time.Minute
										}
										due = utc.Sub(last) >= interval
									} else {
										due = true
									}
								}
								if !due {
									continue
								}
								inID := in.ID
								s.syncMu.Lock()
								inBusy := s.emailRunning[inID]
								if !inBusy {
									s.emailRunning[inID] = true
								}
								s.syncMu.Unlock()
								if !inBusy {
									wg.Add(1)
									go func() {
										defer wg.Done()
										defer func() {
											s.syncMu.Lock()
											delete(s.emailRunning, inID)
											s.syncMu.Unlock()
										}()
										mCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
										defer cancel()
										if _, err := s.SyncEmailInbox(mCtx, uid, inID); err != nil {
											slog.Warn("email inbox sync failed", "user_id", uid, "inbox_id", inID, "err", err)
										}
									}()
								}
							}
						}
					}

					// Refresh scheduled AI cost & utilization insights (daily/weekly/monthly, deduped per period)
					if s.isInsightsDue(ctx, uid, llmCfg, utc) {
						s.syncMu.Lock()
						inBusy := s.insightsRunning[uid]
						if !inBusy {
							s.insightsRunning[uid] = true
						}
						s.syncMu.Unlock()
						if !inBusy {
							wg.Add(1)
							go func() {
								defer wg.Done()
								defer func() {
									s.syncMu.Lock()
									delete(s.insightsRunning, uid)
									s.syncMu.Unlock()
								}()
								iCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
								defer cancel()
								if _, err := s.RunScheduledCostInsights(iCtx, uid, llmCfg, utc); err != nil {
									slog.Warn("scheduled ai cost insights failed", "user_id", uid, "err", err)
								}
							}()
						}
					}

					// Send scheduled AI periodic digest (monthly day 1-3 or weekly Mon-Tue, deduped per period)
					if llmCfg.DigestEnabled && llmCfg.IsReady() && llmCfg.EffectiveInsightsScopes().Any() && s.isDigestDue(ctx, uid, llmCfg.DigestSchedule, utc) {
						s.syncMu.Lock()
						dgBusy := s.digestRunning[uid]
						if !dgBusy {
							s.digestRunning[uid] = true
						}
						s.syncMu.Unlock()
						if !dgBusy {
							wg.Add(1)
							go func() {
								defer wg.Done()
								defer func() {
									s.syncMu.Lock()
									delete(s.digestRunning, uid)
									s.syncMu.Unlock()
								}()
								dCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
								defer cancel()
								if _, _, err := s.SendAIDigest(dCtx, uid, utc, false); err != nil {
									slog.Warn("scheduled ai digest failed", "user_id", uid, "err", err)
								}
							}()
						}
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
