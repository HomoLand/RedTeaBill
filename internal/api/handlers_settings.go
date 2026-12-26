package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	promcol "github.com/HomoLand/RedTeaBill/internal/collector/prometheus"
	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

func (s *Server) handleGetGeneralSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	baseCur := s.GetBaseCurrency(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency":          baseCur,
		"monthly_budget":         s.GetMonthlyBudget(ctx),
		"redtea_unit_price_cny":  round2(s.FX.RedTeaPriceCNY()),
		"redtea_rate_to_usd":     round4(s.FX.EffectiveRateToUSD("RTB")),
		"redtea_unit_price_base": round4(s.FX.Convert(1, "RTB", baseCur)),
	})
}

func (s *Server) handleUpdateGeneralSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		BaseCurrency       string   `json:"base_currency"`
		MonthlyBudget      *float64 `json:"monthly_budget"`
		RedTeaUnitPriceCNY *float64 `json:"redtea_unit_price_cny"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if cur := strings.ToUpper(strings.TrimSpace(req.BaseCurrency)); cur != "" {
		_ = s.Store.SetSetting(ctx, "base_currency", cur, false)
	}
	if req.MonthlyBudget != nil && *req.MonthlyBudget >= 0 {
		_ = s.Store.SetSetting(ctx, "monthly_budget", fmt.Sprintf("%.2f", *req.MonthlyBudget), false)
	}
	if req.RedTeaUnitPriceCNY != nil && *req.RedTeaUnitPriceCNY > 0 {
		if err := s.FX.SetRedTeaPriceCNY(ctx, *req.RedTeaUnitPriceCNY); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	s.RollupCurrentMonth(ctx)
	s.handleGetGeneralSettings(w, r)
}

func (s *Server) handleListRates(w http.ResponseWriter, r *http.Request) {
	rates, err := s.FX.List(r.Context())
	if err != nil {
		writeInternalError(w, "list fx rates failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rates})
}

func (s *Server) handleSyncRates(w http.ResponseWriter, r *http.Request) {
	if err := s.FX.SyncRates(r.Context()); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	s.handleListRates(w, r)
}

func (s *Server) handleOverrideRate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Currency       string   `json:"currency"`
		ManualOverride *float64 `json:"manual_override"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if err := s.FX.SetOverride(r.Context(), req.Currency, req.ManualOverride); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.RollupCurrentMonth(r.Context())
	s.handleListRates(w, r)
}

func (s *Server) handleGetPrometheusSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetPrometheusConfig(r.Context())
	cfg.Password = crypto.MaskSecret(cfg.Password)
	cfg.BearerToken = crypto.MaskSecret(cfg.BearerToken)
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdatePrometheusSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req promcol.Config
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.URL) != "" {
		if err := notify.ValidateHTTPURL(req.URL); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid prometheus url: " + err.Error()})
			return
		}
	}
	existing := s.GetPrometheusConfig(ctx)
	secMap := crypto.MergeSecrets(map[string]string{
		"password":     existing.Password,
		"bearer_token": existing.BearerToken,
	}, map[string]string{
		"password":     req.Password,
		"bearer_token": req.BearerToken,
	})
	req.Password = ""
	req.BearerToken = ""
	b, _ := json.Marshal(req)
	_ = s.Store.SetSetting(ctx, "prometheus_config", string(b), false)
	if enc, err := s.Cipher.EncryptMap(secMap); err == nil {
		_ = s.Store.SetSetting(ctx, "prometheus_secrets", enc, true)
	}
	s.handleGetPrometheusSettings(w, r)
}

func (s *Server) handleTestPrometheusSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req promcol.Config
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.URL) != "" {
		if err := notify.ValidateHTTPURL(req.URL); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid prometheus url: " + err.Error()})
			return
		}
	}
	existing := s.GetPrometheusConfig(ctx)
	if req.Password == "" || crypto.IsMasked(req.Password) {
		req.Password = existing.Password
	}
	if req.BearerToken == "" || crypto.IsMasked(req.BearerToken) {
		req.BearerToken = existing.BearerToken
	}
	start := time.Now()
	_, err := promcol.NewClient(req).QueryScalar(ctx, "vector(1)")
	latency := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "latency_ms": latency, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "latency_ms": latency})
}

func (s *Server) handleGetPowerSourceSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.GetPowerSourceConfig(r.Context()))
}

func (s *Server) handleUpdatePowerSourceSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req promcol.PowerSourceConfig
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	switch req.Mode {
	case "prometheus_fallback", "prometheus", "static", "manual":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid power source mode"})
		return
	}
	if req.StaticWatts < 0 {
		req.StaticWatts = 0
	}
	if strings.TrimSpace(req.PromQLExpr) == "" {
		req.PromQLExpr = promcol.DefaultPowerSourceConfig().PromQLExpr
	}
	b, _ := json.Marshal(req)
	_ = s.Store.SetSetting(ctx, "power_source_config", string(b), false)
	s.RollupCurrentMonth(ctx)
	s.handleGetPowerSourceSettings(w, r)
}

func (s *Server) handleTestPowerSourceSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		PromQLExpr string `json:"promql_expr"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := readJSON(w, r, &req); err != nil {
			writeJSONDecodeError(w, err)
			return
		}
	}
	promCfg := s.GetPrometheusConfig(ctx)
	if !promCfg.Enabled || strings.TrimSpace(promCfg.URL) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "prometheus connection is not enabled or URL is empty"})
		return
	}
	expr := strings.TrimSpace(req.PromQLExpr)
	if expr == "" {
		expr = s.GetPowerSourceConfig(ctx).PromQLExpr
	}
	start := time.Now()
	val, found, err := promcol.NewClient(promCfg).QueryScalarOptional(ctx, expr)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "latency_ms": latency, "error": err.Error()})
		return
	}
	baseCur := s.GetBaseCurrency(ctx)
	estCost := 0.0
	if found && val > 0 {
		tariff := s.GetElectricityTariff(ctx)
		costNative, _ := promcol.CalculateElectricityCost(val, tariff)
		estCost = round2(s.FX.Convert(costNative, tariff.Currency, baseCur))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"latency_ms":     latency,
		"has_sample":     found,
		"sample_kwh":     round2(val),
		"estimated_cost": estCost,
		"currency":       baseCur,
	})
}

func (s *Server) handleGetTrafficSourceSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.GetTrafficSourceConfig(r.Context()))
}

func (s *Server) handleUpdateTrafficSourceSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req promcol.TrafficSourceConfig
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	switch req.Mode {
	case "provider_first", "prometheus_only", "provider_only":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid traffic source mode"})
		return
	}
	def := promcol.DefaultTrafficSourceConfig()
	if strings.TrimSpace(req.VPSTXExpr) == "" {
		req.VPSTXExpr = def.VPSTXExpr
	}
	if strings.TrimSpace(req.VPSRXExpr) == "" {
		req.VPSRXExpr = def.VPSRXExpr
	}
	b, _ := json.Marshal(req)
	_ = s.Store.SetSetting(ctx, "traffic_source_config", string(b), false)
	s.handleGetTrafficSourceSettings(w, r)
}

func (s *Server) handleGetElectricitySettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.GetElectricityTariff(r.Context()))
}

func (s *Server) handleUpdateElectricitySettings(w http.ResponseWriter, r *http.Request) {
	var t promcol.ElectricityTariff
	if err := readJSON(w, r, &t); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if t.Mode != "flat" && t.Mode != "tiered" {
		t.Mode = "tiered"
	}
	if t.Currency == "" {
		t.Currency = s.GetBaseCurrency(r.Context())
	}
	b, _ := json.Marshal(t)
	_ = s.Store.SetSetting(r.Context(), "electricity_tariff", string(b), false)
	s.RollupCurrentMonth(r.Context())
	s.handleGetElectricitySettings(w, r)
}

func (s *Server) handleGetLLMSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetLLMConfig(r.Context())
	cfg.APIKey = crypto.MaskSecret(cfg.APIKey)
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdateLLMSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req llm.Config
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.BaseURL) != "" {
		if err := notify.ValidateHTTPURL(req.BaseURL); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid llm base_url: " + err.Error()})
			return
		}
	}
	req.SourceID = strings.TrimSpace(req.SourceID)
	if req.SourceID != "" {
		if _, err := s.resolveLLMSourceKey(ctx, req.SourceID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	apiKey := strings.TrimSpace(req.APIKey)
	req.APIKey = ""
	b, _ := json.Marshal(req)
	_ = s.Store.SetSetting(ctx, "llm_config", string(b), false)
	if req.SourceID == "" && apiKey != "" && !crypto.IsMasked(apiKey) {
		if enc, err := s.Cipher.EncryptString(apiKey); err == nil {
			_ = s.Store.SetSetting(ctx, "llm_api_key", enc, true)
		}
	}
	s.handleGetLLMSettings(w, r)
}

func (s *Server) handleTestLLMSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req llm.Config
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.BaseURL) != "" {
		if err := notify.ValidateHTTPURL(req.BaseURL); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid llm base_url: " + err.Error()})
			return
		}
	}
	req.SourceID = strings.TrimSpace(req.SourceID)
	if req.SourceID != "" {
		key, err := s.resolveLLMSourceKey(ctx, req.SourceID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		req.APIKey = key
	} else if req.APIKey == "" || crypto.IsMasked(req.APIKey) {
		existing := s.GetLLMConfig(ctx)
		if strings.TrimSpace(existing.SourceID) == "" {
			req.APIKey = existing.APIKey
		}
	}
	parsed, err := llm.ParseSmartEntry(ctx, nil, req, "Test VPS 10 USD monthly renew 2027-01-15", nil, nil, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sample": parsed})
}

func (s *Server) handleGetAuthSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sso := s.Auth.GetSSOConfig(ctx)
	sso.OIDCSecret = crypto.MaskSecret(sso.OIDCSecret)
	met := s.Auth.GetMetricsAuthConfig(ctx)
	met.BearerToken = crypto.MaskSecret(met.BearerToken)
	writeJSON(w, http.StatusOK, map[string]any{
		"sso":     sso,
		"metrics": met,
	})
}

func (s *Server) handleUpdateAuthSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		SSO     *auth.SSOConfig         `json:"sso"`
		Metrics *auth.MetricsAuthConfig `json:"metrics"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.SSO != nil {
		if err := s.Auth.SaveSSOConfig(ctx, *req.SSO); err != nil {
			writeInternalError(w, "save sso settings failed", err)
			return
		}
	}
	if req.Metrics != nil {
		if err := s.Auth.SaveMetricsAuthConfig(ctx, req.Metrics.Mode, req.Metrics.BearerToken); err != nil {
			writeInternalError(w, "save metrics auth settings failed", err)
			return
		}
	}
	s.handleGetAuthSettings(w, r)
}
