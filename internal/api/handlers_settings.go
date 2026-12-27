package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
	uid := auth.UserFromContext(ctx).ID
	baseCur := s.GetBaseCurrency(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency":          baseCur,
		"monthly_budget":         s.GetMonthlyBudget(ctx, uid),
		"redtea_unit_price_cny":  round2(s.FX.RedTeaPriceCNY()),
		"redtea_rate_to_usd":     round4(s.FX.EffectiveRateToUSD("RTB")),
		"redtea_unit_price_base": round4(s.FX.Convert(1, "RTB", baseCur)),
	})
}

func (s *Server) handleUpdateGeneralSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := auth.UserFromContext(ctx)
	uid := u.ID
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
		if err := s.Store.SetUserSetting(ctx, uid, "base_currency", cur, false); err != nil {
			writeInternalError(w, "save base_currency failed", err)
			return
		}
	}
	if req.MonthlyBudget != nil && *req.MonthlyBudget >= 0 {
		if err := s.Store.SetUserSetting(ctx, uid, "monthly_budget", fmt.Sprintf("%.2f", *req.MonthlyBudget), false); err != nil {
			writeInternalError(w, "save monthly_budget failed", err)
			return
		}
	}
	if req.RedTeaUnitPriceCNY != nil {
		if u.Role != "admin" {
			if math.Abs(*req.RedTeaUnitPriceCNY-s.FX.RedTeaPriceCNY()) > 1e-6 {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin access required to update redtea_unit_price_cny"})
				return
			}
		} else if *req.RedTeaUnitPriceCNY > 0 {
			if err := s.FX.SetRedTeaPriceCNY(ctx, *req.RedTeaUnitPriceCNY); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
		}
	}
	s.RollupCurrentMonth(ctx, uid)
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
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		Currency       string   `json:"currency"`
		ManualOverride *float64 `json:"manual_override"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if err := s.FX.SetOverride(ctx, req.Currency, req.ManualOverride); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	s.handleListRates(w, r)
}

func (s *Server) handleGetPrometheusSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetPrometheusConfig(ctx, uid)
	cfg.Password = crypto.MaskSecret(cfg.Password)
	cfg.BearerToken = crypto.MaskSecret(cfg.BearerToken)
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdatePrometheusSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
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
	existing := s.GetPrometheusConfig(ctx, uid)
	secMap := crypto.MergeSecrets(map[string]string{
		"password":     existing.Password,
		"bearer_token": existing.BearerToken,
	}, map[string]string{
		"password":     req.Password,
		"bearer_token": req.BearerToken,
	})
	req.Password = ""
	req.BearerToken = ""
	b, err := json.Marshal(req)
	if err != nil {
		writeInternalError(w, "marshal prometheus_config failed", err)
		return
	}
	if err := s.Store.SetUserSetting(ctx, uid, "prometheus_config", string(b), false); err != nil {
		writeInternalError(w, "save prometheus_config failed", err)
		return
	}
	enc, err := s.Cipher.EncryptMap(secMap)
	if err != nil {
		writeInternalError(w, "encrypt prometheus_secrets failed", err)
		return
	}
	if err := s.Store.SetUserSetting(ctx, uid, "prometheus_secrets", enc, true); err != nil {
		writeInternalError(w, "save prometheus_secrets failed", err)
		return
	}
	s.handleGetPrometheusSettings(w, r)
}

func (s *Server) handleTestPrometheusSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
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
	existing := s.GetPrometheusConfig(ctx, uid)
	reusePW := (req.Password == "" || crypto.IsMasked(req.Password)) && existing.Password != ""
	reuseTok := (req.BearerToken == "" || crypto.IsMasked(req.BearerToken)) && existing.BearerToken != ""
	if (reusePW || reuseTok) && strings.TrimSpace(req.URL) != "" && !sameURLOrigin(existing.URL, req.URL) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "cannot send stored secrets to a different host"})
		return
	}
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
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	writeJSON(w, http.StatusOK, s.GetPowerSourceConfig(ctx, uid))
}

func (s *Server) handleUpdatePowerSourceSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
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
	b, err := json.Marshal(req)
	if err != nil {
		writeInternalError(w, "marshal power_source_config failed", err)
		return
	}
	if err := s.Store.SetUserSetting(ctx, uid, "power_source_config", string(b), false); err != nil {
		writeInternalError(w, "save power_source_config failed", err)
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	s.handleGetPowerSourceSettings(w, r)
}

func (s *Server) handleTestPowerSourceSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		PromQLExpr string `json:"promql_expr"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := readJSON(w, r, &req); err != nil {
			writeJSONDecodeError(w, err)
			return
		}
	}
	promCfg := s.GetPrometheusConfig(ctx, uid)
	if !promCfg.Enabled || strings.TrimSpace(promCfg.URL) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "prometheus connection is not enabled or URL is empty"})
		return
	}
	expr := strings.TrimSpace(req.PromQLExpr)
	if expr == "" {
		expr = s.GetPowerSourceConfig(ctx, uid).PromQLExpr
	}
	start := time.Now()
	val, found, err := promcol.NewClient(promCfg).QueryScalarOptional(ctx, expr)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "latency_ms": latency, "error": err.Error()})
		return
	}
	baseCur := s.GetBaseCurrency(ctx, uid)
	estCost := 0.0
	if found && val > 0 {
		tariff := s.GetElectricityTariff(ctx, uid)
		priorYTD, _ := s.ResolvePriorYTDKWh(ctx, uid, val, tariff, time.Now().UTC())
		costNative, _ := promcol.CalculateElectricityCostWithOffset(val, priorYTD, tariff)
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
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	writeJSON(w, http.StatusOK, s.GetTrafficSourceConfig(ctx, uid))
}

func (s *Server) handleUpdateTrafficSourceSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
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
	b, err := json.Marshal(req)
	if err != nil {
		writeInternalError(w, "marshal traffic_source_config failed", err)
		return
	}
	if err := s.Store.SetUserSetting(ctx, uid, "traffic_source_config", string(b), false); err != nil {
		writeInternalError(w, "save traffic_source_config failed", err)
		return
	}
	s.handleGetTrafficSourceSettings(w, r)
}

func (s *Server) handleGetElectricitySettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	writeJSON(w, http.StatusOK, s.GetElectricityTariff(ctx, uid))
}

func (s *Server) handleUpdateElectricitySettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var t promcol.ElectricityTariff
	if err := readJSON(w, r, &t); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if t.Mode != "flat" && t.Mode != "tiered" {
		t.Mode = "tiered"
	}
	if strings.EqualFold(t.TierCycle, "annual") {
		t.TierCycle = "annual"
		if t.YTDBaseKWh < 0 {
			t.YTDBaseKWh = 0
		}
		if t.YTDBaseKWh > 0 {
			if t.YTDBaseYear <= 0 {
				t.YTDBaseYear = time.Now().UTC().Year()
			}
			if t.YTDBaseMonth < 0 {
				t.YTDBaseMonth = 0
			} else if t.YTDBaseMonth > 12 {
				t.YTDBaseMonth = 12
			}
		} else {
			t.YTDBaseYear = 0
			t.YTDBaseMonth = 0
		}
	} else {
		t.TierCycle = "monthly"
		if t.YTDBaseKWh < 0 {
			t.YTDBaseKWh = 0
		}
	}
	if t.Currency == "" {
		t.Currency = s.GetBaseCurrency(ctx, uid)
	}
	b, err := json.Marshal(t)
	if err != nil {
		writeInternalError(w, "marshal electricity_tariff failed", err)
		return
	}
	if err := s.Store.SetUserSetting(ctx, uid, "electricity_tariff", string(b), false); err != nil {
		writeInternalError(w, "save electricity_tariff failed", err)
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	s.handleGetElectricitySettings(w, r)
}

func (s *Server) handleGetLLMSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	cfg := s.GetLLMConfig(ctx, uid)
	cfg.APIKey = crypto.MaskSecret(cfg.APIKey)
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdateLLMSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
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
		if _, err := s.resolveLLMSourceKey(ctx, uid, req.SourceID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	apiKey := strings.TrimSpace(req.APIKey)
	req.APIKey = ""
	b, err := json.Marshal(req)
	if err != nil {
		writeInternalError(w, "marshal llm_config failed", err)
		return
	}
	if err := s.Store.SetUserSetting(ctx, uid, "llm_config", string(b), false); err != nil {
		writeInternalError(w, "save llm_config failed", err)
		return
	}
	if req.SourceID == "" && apiKey != "" && !crypto.IsMasked(apiKey) {
		enc, err := s.Cipher.EncryptString(apiKey)
		if err != nil {
			writeInternalError(w, "encrypt llm_api_key failed", err)
			return
		}
		if err := s.Store.SetUserSetting(ctx, uid, "llm_api_key", enc, true); err != nil {
			writeInternalError(w, "save llm_api_key failed", err)
			return
		}
	}
	s.handleGetLLMSettings(w, r)
}

func (s *Server) handleTestLLMSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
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
		key, err := s.resolveLLMSourceKey(ctx, uid, req.SourceID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		req.APIKey = key
	} else if req.APIKey == "" || crypto.IsMasked(req.APIKey) {
		existing := s.GetLLMConfig(ctx, uid)
		if strings.TrimSpace(existing.SourceID) == "" {
			if existing.APIKey != "" && strings.TrimSpace(req.BaseURL) != "" && !sameURLOrigin(existing.BaseURL, req.BaseURL) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "cannot send stored secrets to a different host"})
				return
			}
			req.APIKey = existing.APIKey
		}
	}
	parsed, err := llm.ParseSmartEntry(ctx, nil, req, "Test VPS 10 USD monthly renew 2027-01-15", nil, nil, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	var sample *llm.ParsedSubscription
	if len(parsed.Items) > 0 {
		sample = &parsed.Items[0]
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sample": sample})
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
			if errors.Is(err, auth.ErrInvalidConfig) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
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
