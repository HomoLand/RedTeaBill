package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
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
	displayCur := s.GetDisplayCurrency(ctx, uid)
	acctCur := s.GetAccountingCurrency(ctx, uid)
	budNative, budCur := s.GetMonthlyBudgetNative(ctx, uid)
	budDisplay := 0.0
	if budNative > 0 {
		budDisplay = round2(s.FX.Convert(budNative, budCur, displayCur))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency":           displayCur,
		"display_currency":        displayCur,
		"accounting_currency":     acctCur,
		"monthly_budget":          round2(budNative),
		"monthly_budget_currency": budCur,
		"monthly_budget_display":  budDisplay,
		"redtea_unit_price_cny":   round2(s.FX.RedTeaPriceCNY()),
		"redtea_rate_to_usd":      round4(s.FX.EffectiveRateToUSD("RTB")),
		"redtea_unit_price_base":  round4(s.FX.Convert(1, "RTB", displayCur)),
		"redtea_unit_scale":       s.GetRedTeaUnitScale(ctx, uid),
	})
}

func isValidCurrencyCode(code string) bool {
	if len(code) < 3 || len(code) > 6 {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < 'A' || code[i] > 'Z' {
			return false
		}
	}
	return true
}

func isFiniteNonNeg(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func defaultLLMBaseURL(provider string) string {
	if strings.EqualFold(strings.TrimSpace(provider), "gemini") {
		return "https://generativelanguage.googleapis.com"
	}
	return "https://api.openai.com/v1"
}

func (s *Server) handleUpdateGeneralSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := auth.UserFromContext(ctx)
	uid := u.ID
	var req struct {
		BaseCurrency          string   `json:"base_currency"`
		DisplayCurrency       string   `json:"display_currency"`
		AccountingCurrency    string   `json:"accounting_currency"`
		MonthlyBudget         *float64 `json:"monthly_budget"`
		MonthlyBudgetCurrency string   `json:"monthly_budget_currency"`
		RedTeaUnitPriceCNY    *float64 `json:"redtea_unit_price_cny"`
		RedTeaUnitScale       string   `json:"redtea_unit_scale"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	acctCur := strings.ToUpper(strings.TrimSpace(req.AccountingCurrency))
	if acctCur != "" {
		if acctCur == "RTB" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "accounting_currency must be a fiat currency (RTB is display-only)"})
			return
		}
		if !isValidCurrencyCode(acctCur) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid accounting_currency"})
			return
		}
	}
	dispCur := strings.ToUpper(strings.TrimSpace(req.DisplayCurrency))
	if dispCur == "" {
		dispCur = strings.ToUpper(strings.TrimSpace(req.BaseCurrency))
	}
	if dispCur != "" && !isValidCurrencyCode(dispCur) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid display_currency"})
		return
	}
	if req.MonthlyBudget != nil && !isFiniteNonNeg(*req.MonthlyBudget) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "monthly_budget must be a non-negative finite number"})
		return
	}
	budCur := strings.ToUpper(strings.TrimSpace(req.MonthlyBudgetCurrency))
	if budCur != "" && !isValidCurrencyCode(budCur) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid monthly_budget_currency"})
		return
	}
	rtbScale := strings.ToLower(strings.TrimSpace(req.RedTeaUnitScale))
	if rtbScale != "" && rtbScale != "auto" && rtbScale != "bottle" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "redtea_unit_scale must be 'auto' or 'bottle'"})
		return
	}
	if req.RedTeaUnitPriceCNY != nil {
		v := *req.RedTeaUnitPriceCNY
		if u.Role != "admin" {
			if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v-s.FX.RedTeaPriceCNY()) > 1e-6 {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin access required to update redtea_unit_price_cny"})
				return
			}
		} else if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "redtea_unit_price_cny must be a positive finite number"})
			return
		}
	}

	if acctCur != "" {
		if err := s.Store.SetUserSetting(ctx, uid, "accounting_currency", acctCur, false); err != nil {
			writeInternalError(w, "save accounting_currency failed", err)
			return
		}
	}
	if dispCur != "" {
		if _, ok, _ := s.Store.GetUserSetting(ctx, uid, "accounting_currency"); !ok {
			prevAcct := s.GetAccountingCurrency(ctx, uid)
			_ = s.Store.SetUserSetting(ctx, uid, "accounting_currency", prevAcct, false)
		}
		if err := s.Store.SetUserSetting(ctx, uid, "display_currency", dispCur, false); err != nil {
			writeInternalError(w, "save display_currency failed", err)
			return
		}
		if err := s.Store.SetUserSetting(ctx, uid, "base_currency", dispCur, false); err != nil {
			writeInternalError(w, "save base_currency failed", err)
			return
		}
	}
	if req.MonthlyBudget != nil {
		if err := s.Store.SetUserSetting(ctx, uid, "monthly_budget", fmt.Sprintf("%.2f", *req.MonthlyBudget), false); err != nil {
			writeInternalError(w, "save monthly_budget failed", err)
			return
		}
	}
	if budCur != "" {
		if err := s.Store.SetUserSetting(ctx, uid, "monthly_budget_currency", budCur, false); err != nil {
			writeInternalError(w, "save monthly_budget_currency failed", err)
			return
		}
	}
	if req.RedTeaUnitPriceCNY != nil && u.Role == "admin" {
		if err := s.FX.SetRedTeaPriceCNY(ctx, *req.RedTeaUnitPriceCNY); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	if rtbScale != "" {
		if err := s.Store.SetUserSetting(ctx, uid, "redtea_unit_scale", rtbScale, false); err != nil {
			writeInternalError(w, "save redtea_unit_scale failed", err)
			return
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
	req.AuthType = strings.ToLower(strings.TrimSpace(req.AuthType))
	switch req.AuthType {
	case "", "none", "basic", "bearer":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid prometheus auth_type"})
		return
	}
	if strings.TrimSpace(req.URL) != "" {
		if err := notify.ValidateHTTPURL(req.URL); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid prometheus url: " + err.Error()})
			return
		}
	}
	existing := s.GetPrometheusConfig(ctx, uid)
	hasNewPW := req.Password != "" && !crypto.IsMasked(req.Password)
	hasNewTok := req.BearerToken != "" && !crypto.IsMasked(req.BearerToken)
	checkPW := req.AuthType == "basic" || req.AuthType == ""
	checkTok := req.AuthType == "bearer" || req.AuthType == ""
	if req.AuthType == "none" && !hasNewPW && !hasNewTok {
		checkPW = false
		checkTok = false
	}
	reusePW := checkPW && !hasNewPW && existing.Password != ""
	reuseTok := checkTok && !hasNewTok && existing.BearerToken != ""
	if (reusePW || reuseTok) && strings.TrimSpace(req.URL) != "" && !sameURLOrigin(existing.URL, req.URL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot send stored secrets to a different host"})
		return
	}
	secMap := crypto.MergeSecrets(map[string]string{
		"password":     existing.Password,
		"bearer_token": existing.BearerToken,
	}, map[string]string{
		"password":     req.Password,
		"bearer_token": req.BearerToken,
	})
	if req.AuthType == "none" && !hasNewPW && !hasNewTok {
		secMap["password"] = ""
		secMap["bearer_token"] = ""
	} else if req.AuthType == "basic" && !hasNewTok {
		secMap["bearer_token"] = ""
	} else if req.AuthType == "bearer" && !hasNewPW {
		secMap["password"] = ""
	}
	if req.AuthType == "" {
		req.AuthType = "none"
	}
	req.Password = ""
	req.BearerToken = ""
	req.NodeCPUExpr = strings.TrimSpace(req.NodeCPUExpr)
	if req.NodeCPUExpr == "" {
		req.NodeCPUExpr = promcol.DefaultNodeCPUExpr
	}
	req.NodeMemExpr = strings.TrimSpace(req.NodeMemExpr)
	if req.NodeMemExpr == "" {
		req.NodeMemExpr = promcol.DefaultNodeMemExpr
	}
	req.NodeDiskExpr = strings.TrimSpace(req.NodeDiskExpr)
	if req.NodeDiskExpr == "" {
		req.NodeDiskExpr = promcol.DefaultNodeDiskExpr
	}
	req.NodeCPUCoresExpr = strings.TrimSpace(req.NodeCPUCoresExpr)
	if req.NodeCPUCoresExpr == "" {
		req.NodeCPUCoresExpr = promcol.DefaultNodeCPUCoresExpr
	}
	req.NodeMemTotalExpr = strings.TrimSpace(req.NodeMemTotalExpr)
	if req.NodeMemTotalExpr == "" {
		req.NodeMemTotalExpr = promcol.DefaultNodeMemTotalExpr
	}
	req.NodeDiskTotalExpr = strings.TrimSpace(req.NodeDiskTotalExpr)
	if req.NodeDiskTotalExpr == "" {
		req.NodeDiskTotalExpr = promcol.DefaultNodeDiskTotalExpr
	}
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
	if req.Enabled && strings.TrimSpace(req.URL) != "" {
		s.triggerNodeResourceSync(uid, 20*time.Second)
	}
	s.handleGetPrometheusSettings(w, r)
}

var promWindowRe = regexp.MustCompile(`^[1-9][0-9]*[smhdwy]$`)

func (s *Server) resolveTestPrometheusConfig(ctx context.Context, uid string, override *promcol.Config) (promcol.Config, int, string) {
	existing := s.GetPrometheusConfig(ctx, uid)
	if override == nil || strings.TrimSpace(override.URL) == "" {
		if !existing.Enabled || strings.TrimSpace(existing.URL) == "" {
			return existing, http.StatusOK, "prometheus connection is not enabled or URL is empty"
		}
		return existing, 0, ""
	}
	req := *override
	req.AuthType = strings.ToLower(strings.TrimSpace(req.AuthType))
	if err := notify.ValidateHTTPURL(req.URL); err != nil {
		return req, http.StatusBadRequest, "invalid prometheus url: " + err.Error()
	}
	hasNewPW := req.Password != "" && !crypto.IsMasked(req.Password)
	hasNewTok := req.BearerToken != "" && !crypto.IsMasked(req.BearerToken)
	checkPW := req.AuthType == "basic" || req.AuthType == ""
	checkTok := req.AuthType == "bearer" || req.AuthType == ""
	if req.AuthType == "none" && !hasNewPW && !hasNewTok {
		req.Password = ""
		req.BearerToken = ""
		return req, 0, ""
	}
	reusePW := checkPW && !hasNewPW && existing.Password != ""
	reuseTok := checkTok && !hasNewTok && existing.BearerToken != ""
	if (reusePW || reuseTok) && !sameURLOrigin(existing.URL, req.URL) {
		return req, http.StatusBadRequest, "cannot send stored secrets to a different host"
	}
	if checkPW && !hasNewPW {
		req.Password = existing.Password
	} else if !checkPW {
		req.Password = ""
	}
	if checkTok && !hasNewTok {
		req.BearerToken = existing.BearerToken
	} else if !checkTok {
		req.BearerToken = ""
	}
	return req, 0, ""
}

func (s *Server) handleTestPrometheusSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req promcol.Config
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "latency_ms": int64(0), "error": "prometheus url is empty"})
		return
	}
	cfg, status, errMsg := s.resolveTestPrometheusConfig(ctx, uid, &req)
	if errMsg != "" {
		writeJSON(w, status, map[string]any{"ok": false, "error": errMsg})
		return
	}
	start := time.Now()
	val, err := promcol.NewClient(cfg).QueryScalar(ctx, "vector(1)")
	latency := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "latency_ms": latency, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "latency_ms": latency, "value": val})
}

func (s *Server) handleTestPrometheusQuery(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		Goal       string          `json:"goal"`
		Expr       string          `json:"expr"`
		Node       string          `json:"node,omitempty"`
		Window     string          `json:"window,omitempty"`
		Prometheus *promcol.Config `json:"prometheus,omitempty"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	goal := strings.ToLower(strings.TrimSpace(req.Goal))
	if !llm.ValidPromQLGoals[goal] {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid PromQL goal"})
		return
	}
	promCfg, status, errMsg := s.resolveTestPrometheusConfig(ctx, uid, req.Prometheus)
	if errMsg != "" {
		writeJSON(w, status, map[string]any{"ok": false, "goal": goal, "error": errMsg})
		return
	}

	expr := strings.TrimSpace(req.Expr)
	if len(expr) > 2048 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "goal": goal, "error": "PromQL expression is too long"})
		return
	}
	if expr == "" {
		switch goal {
		case "power_30d":
			expr = strings.TrimSpace(s.GetPowerSourceConfig(ctx, uid).PromQLExpr)
		case "power_ytd":
			expr = strings.TrimSpace(s.GetPowerSourceConfig(ctx, uid).YTDPromQLExpr)
		case "vps_tx":
			expr = strings.TrimSpace(s.GetTrafficSourceConfig(ctx, uid).VPSTXExpr)
		case "vps_rx":
			expr = strings.TrimSpace(s.GetTrafficSourceConfig(ctx, uid).VPSRXExpr)
		case "node_cpu":
			expr = strings.TrimSpace(promCfg.NodeCPUExpr)
			if expr == "" {
				expr = promcol.DefaultNodeCPUExpr
			}
		case "node_mem":
			expr = strings.TrimSpace(promCfg.NodeMemExpr)
			if expr == "" {
				expr = promcol.DefaultNodeMemExpr
			}
		case "node_disk":
			expr = strings.TrimSpace(promCfg.NodeDiskExpr)
			if expr == "" {
				expr = promcol.DefaultNodeDiskExpr
			}
		case "node_cpu_cores":
			expr = strings.TrimSpace(promCfg.NodeCPUCoresExpr)
			if expr == "" {
				expr = promcol.DefaultNodeCPUCoresExpr
			}
		case "node_mem_total":
			expr = strings.TrimSpace(promCfg.NodeMemTotalExpr)
			if expr == "" {
				expr = promcol.DefaultNodeMemTotalExpr
			}
		case "node_disk_total":
			expr = strings.TrimSpace(promCfg.NodeDiskTotalExpr)
			if expr == "" {
				expr = promcol.DefaultNodeDiskTotalExpr
			}
		}
	}
	if expr == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "goal": goal, "error": "PromQL expression is empty"})
		return
	}

	node := strings.TrimSpace(req.Node)
	if len(node) > 256 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "goal": goal, "error": "node name is too long"})
		return
	}
	window := ""
	rendered := expr
	isNodeGoal := goal == "vps_tx" || goal == "vps_rx" ||
		goal == "node_cpu" || goal == "node_mem" || goal == "node_disk" ||
		goal == "node_cpu_cores" || goal == "node_mem_total" || goal == "node_disk_total"
	if isNodeGoal {
		if node == "" && strings.Contains(expr, "{{node}}") {
			if subs, err := s.Store.ListSubscriptions(ctx, uid); err == nil {
				for _, sub := range subs {
					if sub.Status != "active" {
						continue
					}
					cat := strings.ToLower(strings.TrimSpace(sub.Category))
					if cat != "vps" && cat != "cloud_fixed" && cat != "hardware" {
						continue
					}
					if n := strings.TrimSpace(sub.EffectivePrometheusNode()); n != "" {
						node = n
						break
					}
				}
			}
			if node == "" {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":    false,
					"goal":  goal,
					"error": "please specify a test node ({{node}}) or configure one on a VPS subscription",
				})
				return
			}
		}
		if goal == "vps_tx" || goal == "vps_rx" {
			window = strings.TrimSpace(req.Window)
			if window == "" {
				window = "30d"
			}
			if len(window) > 10 || !promWindowRe.MatchString(window) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "goal": goal, "error": "invalid test window duration"})
				return
			}
			rendered = promcol.RenderVPSTrafficExpr(expr, node, window)
		} else {
			rendered = promcol.RenderNodeExpr(expr, node)
		}
	}

	start := time.Now()
	val, found, err := promcol.NewClient(promCfg).QueryScalarOptional(ctx, rendered)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		resp := map[string]any{
			"ok":            false,
			"goal":          goal,
			"latency_ms":    latency,
			"rendered_expr": rendered,
			"error":         err.Error(),
		}
		if node != "" {
			resp["tested_node"] = node
		}
		if window != "" {
			resp["tested_window"] = window
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	resp := map[string]any{
		"ok":            true,
		"goal":          goal,
		"latency_ms":    latency,
		"has_sample":    found,
		"raw_value":     val,
		"rendered_expr": rendered,
	}
	if node != "" {
		resp["tested_node"] = node
	}
	if window != "" {
		resp["tested_window"] = window
	}
	switch goal {
	case "power_30d":
		baseCur := s.GetDisplayCurrency(ctx, uid)
		estCost := 0.0
		if found && val > 0 {
			tariff := s.GetElectricityTariff(ctx, uid)
			priorYTD, _ := s.ResolvePriorYTDKWh(ctx, uid, val, tariff, time.Now().UTC())
			costNative, _ := promcol.CalculateElectricityCostWithOffset(val, priorYTD, tariff)
			estCost = round2(s.FX.Convert(costNative, tariff.Currency, baseCur))
		}
		resp["unit"] = "kWh"
		resp["sample_kwh"] = round2(val)
		resp["estimated_cost"] = estCost
		resp["currency"] = baseCur
	case "power_ytd":
		resp["unit"] = "kWh"
		resp["sample_kwh"] = round2(val)
	case "vps_tx", "vps_rx":
		resp["unit"] = "bytes"
		resp["sample_gb"] = round4(val / (1024 * 1024 * 1024))
	case "node_cpu", "node_mem", "node_disk":
		resp["unit"] = "%"
		resp["sample_pct"] = round2(val)
	case "node_cpu_cores":
		resp["unit"] = "vCPU"
		resp["sample_cores"] = round2(val)
	case "node_mem_total", "node_disk_total":
		resp["unit"] = "GB"
		resp["sample_gb"] = round2(val)
	}
	writeJSON(w, http.StatusOK, resp)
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
	if !isFiniteNonNeg(req.StaticWatts) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "static_watts must be a non-negative finite number"})
		return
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
	baseCur := s.GetDisplayCurrency(ctx, uid)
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
	if !isFiniteNonNeg(t.FlatRate) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "flat_rate must be a non-negative finite number"})
		return
	}
	for i, tier := range t.Tiers {
		if !isFiniteNonNeg(tier.Rate) || !isFiniteNonNeg(tier.UpToKWh) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("tier %d rate and up_to_kwh must be non-negative finite numbers", i+1)})
			return
		}
	}
	if math.IsNaN(t.YTDBaseKWh) || math.IsInf(t.YTDBaseKWh, 0) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ytd_base_kwh must be a finite number"})
		return
	}
	t.Currency = strings.ToUpper(strings.TrimSpace(t.Currency))
	if t.Currency == "RTB" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "electricity tariff currency must be a fiat currency (RTB is display-only)"})
		return
	}
	if t.Currency != "" && !isValidCurrencyCode(t.Currency) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid electricity tariff currency"})
		return
	}
	if t.Currency == "" {
		t.Currency = s.GetAccountingCurrency(ctx, uid)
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
	req := llm.DefaultConfig()
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.StreamEnabled == nil {
		t := true
		req.StreamEnabled = &t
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
	req.TelegramChannelID = strings.TrimSpace(req.TelegramChannelID)
	req.TelegramAllowedChatIDs = strings.TrimSpace(req.TelegramAllowedChatIDs)
	req.OfferAllowedDomains = strings.Join(req.EffectiveOfferAllowedDomains(), ", ")
	if req.TelegramChannelID != "" {
		ch, err := s.Store.GetNotificationChannel(ctx, uid, req.TelegramChannelID)
		if err != nil {
			writeInternalError(w, "get telegram channel failed", err)
			return
		}
		if ch == nil || !strings.EqualFold(ch.Type, "telegram") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid telegram_channel_id"})
			return
		}
	}
	if req.InsightsScopes == nil {
		def := llm.DefaultInsightsScopes()
		req.InsightsScopes = &def
	}
	req.InsightsSchedule = llm.NormalizeInsightsSchedule(req.InsightsSchedule)
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.InsightsLang)), "en") {
		req.InsightsLang = "en"
	} else {
		req.InsightsLang = "zh"
	}
	if strings.EqualFold(strings.TrimSpace(req.DigestSchedule), "weekly") {
		req.DigestSchedule = "weekly"
	} else {
		req.DigestSchedule = "monthly"
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.DigestLang)), "en") {
		req.DigestLang = "en"
	} else {
		req.DigestLang = "zh"
	}
	if (req.InsightsEnabled || req.DigestEnabled || req.QAEnabled) && !req.EffectiveInsightsScopes().Any() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "select at least one analysis scope for AI cost insights, periodic digest, or ledger Q&A"})
		return
	}
	apiKey := strings.TrimSpace(req.APIKey)
	if req.SourceID == "" && (apiKey == "" || crypto.IsMasked(apiKey)) {
		existing := s.GetLLMConfig(ctx, uid)
		if strings.TrimSpace(existing.SourceID) == "" && existing.APIKey != "" {
			effExistingBase := strings.TrimSpace(existing.BaseURL)
			if effExistingBase == "" {
				effExistingBase = defaultLLMBaseURL(existing.Provider)
			}
			effReqBase := strings.TrimSpace(req.BaseURL)
			if effReqBase == "" {
				effReqBase = defaultLLMBaseURL(req.Provider)
			}
			if !sameURLOrigin(effExistingBase, effReqBase) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot send stored secrets to a different host"})
				return
			}
		}
	}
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
	s.clearInsightsRetryBackoff(uid)
	s.clearDigestRetryBackoff(uid)
	if !s.DemoMode && s.bgCtx != nil {
		s.reconcileTelegramBots(s.bgCtx)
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
	if req.StreamEnabled == nil {
		t := true
		req.StreamEnabled = &t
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
			effExistingBase := strings.TrimSpace(existing.BaseURL)
			if effExistingBase == "" {
				effExistingBase = defaultLLMBaseURL(existing.Provider)
			}
			effReqBase := strings.TrimSpace(req.BaseURL)
			if effReqBase == "" {
				effReqBase = defaultLLMBaseURL(req.Provider)
			}
			if existing.APIKey != "" && !sameURLOrigin(effExistingBase, effReqBase) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "cannot send stored secrets to a different host"})
				return
			}
			req.APIKey = existing.APIKey
		} else if crypto.IsMasked(req.APIKey) {
			req.APIKey = ""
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
