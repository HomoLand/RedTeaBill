package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/notify"
)

func validateSourceConfigURLs(cfg map[string]any) error {
	for _, key := range []string{"endpoint_url", "base_url", "billing_endpoint", "panel_url"} {
		if raw, ok := cfg[key].(string); ok && strings.TrimSpace(raw) != "" {
			if err := notify.ValidateHTTPURL(raw); err != nil {
				return fmt.Errorf("invalid %s: %w", key, err)
			}
		}
	}
	return nil
}

func normalizedURLPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func sameURLOrigin(savedRaw, candRaw string) bool {
	saved := strings.TrimSpace(savedRaw)
	cand := strings.TrimSpace(candRaw)
	if cand == "" {
		return true
	}
	if saved == "" {
		return false
	}
	su, err1 := url.Parse(saved)
	cu, err2 := url.Parse(cand)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(su.Scheme, cu.Scheme) &&
		strings.EqualFold(su.Hostname(), cu.Hostname()) &&
		normalizedURLPort(su) == normalizedURLPort(cu)
}

func reusesStoredSecret(curSecrets, incoming map[string]string) bool {
	for k, v := range curSecrets {
		if strings.TrimSpace(v) == "" {
			continue
		}
		inc, ok := incoming[k]
		if !ok || strings.TrimSpace(inc) == "" || crypto.IsMasked(inc) {
			return true
		}
	}
	return false
}

func (s *Server) maskSource(ds db.DataSource) db.DataSource {
	if ds.SecretsEnc != "" {
		if plain, err := s.Cipher.DecryptMap(ds.SecretsEnc); err == nil {
			ds.MaskedSecrets = crypto.MaskMap(plain)
		}
	}
	if ds.MaskedSecrets == nil {
		ds.MaskedSecrets = map[string]string{}
	}
	ds.SecretsEnc = ""
	return ds
}

func (s *Server) handleListProviders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"providers": s.Registry.ListMeta()})
}

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	items, err := s.Store.ListDataSources(ctx, uid)
	if err != nil {
		writeInternalError(w, "list data sources failed", err)
		return
	}
	out := make([]db.DataSource, 0, len(items))
	for _, it := range items {
		out = append(out, s.maskSource(it))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleGetSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	ds, err := s.Store.GetDataSource(ctx, uid, chi.URLParam(r, "id"))
	if err != nil {
		writeInternalError(w, "get data source failed", err)
		return
	}
	if ds == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "data source not found"})
		return
	}
	writeJSON(w, http.StatusOK, s.maskSource(*ds))
}

type sourcePayload struct {
	Name                string            `json:"name"`
	Provider            string            `json:"provider"`
	Enabled             *bool             `json:"enabled"`
	SyncIntervalMinutes int               `json:"sync_interval_minutes"`
	Config              map[string]any    `json:"config"`
	Secrets             map[string]string `json:"secrets"`
}

func (s *Server) handleCreateSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req sourcePayload
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	req.Provider = strings.ToLower(strings.TrimSpace(req.Provider))
	col, ok := s.Registry.Get(req.Provider)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported provider"})
		return
	}
	if err := validateSourceConfigURLs(req.Config); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = col.Meta().DisplayName
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	cfgBytes, _ := json.Marshal(req.Config)
	if len(cfgBytes) == 0 || string(cfgBytes) == "null" {
		cfgBytes = []byte("{}")
	}
	secEnc, err := s.Cipher.EncryptMap(req.Secrets)
	if err != nil {
		writeInternalError(w, "encrypt source secrets failed", err)
		return
	}
	if req.SyncIntervalMinutes < 0 {
		req.SyncIntervalMinutes = 0
	}
	ds := &db.DataSource{
		UserID:              uid,
		Name:                name,
		Provider:            req.Provider,
		Category:            col.Meta().Category,
		Enabled:             enabled,
		SyncIntervalMinutes: req.SyncIntervalMinutes,
		ConfigJSON:          string(cfgBytes),
		SecretsEnc:          secEnc,
	}
	if err := s.Store.CreateDataSource(ctx, ds); err != nil {
		writeInternalError(w, "create data source failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, s.maskSource(*ds))
}

func (s *Server) handleUpdateSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	existing, err := s.Store.GetDataSource(ctx, uid, id)
	if err != nil {
		writeInternalError(w, "get data source failed", err)
		return
	}
	if existing == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "data source not found"})
		return
	}
	var req sourcePayload
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	oldName := existing.Name
	if strings.TrimSpace(req.Name) != "" {
		existing.Name = strings.TrimSpace(req.Name)
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}
	if req.SyncIntervalMinutes > 0 {
		existing.SyncIntervalMinutes = req.SyncIntervalMinutes
	}
	curSecrets, curDecErr := s.Cipher.DecryptMap(existing.SecretsEnc)
	if curDecErr != nil && req.Secrets != nil {
		slog.Warn("decrypt existing source secrets failed during update", "source_id", existing.ID, "err", curDecErr)
	}
	if req.Config != nil {
		if err := validateSourceConfigURLs(req.Config); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if reusesStoredSecret(curSecrets, req.Secrets) {
			savedCfg := collector.ParseJSONConfig(existing.ConfigJSON)
			for _, key := range []string{"endpoint_url", "base_url", "billing_endpoint", "panel_url"} {
				candURL, _ := req.Config[key].(string)
				savedURL, _ := savedCfg[key].(string)
				if strings.TrimSpace(candURL) != "" && !sameURLOrigin(savedURL, candURL) {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot send stored secrets to a different host"})
					return
				}
			}
		}
		cfgBytes, _ := json.Marshal(req.Config)
		existing.ConfigJSON = string(cfgBytes)
	}
	if req.Secrets != nil {
		merged := crypto.MergeSecrets(curSecrets, req.Secrets)
		enc, err := s.Cipher.EncryptMap(merged)
		if err != nil {
			writeInternalError(w, "encrypt source secrets failed", err)
			return
		}
		existing.SecretsEnc = enc
	}
	if err := s.Store.UpdateDataSource(ctx, existing); err != nil {
		writeInternalError(w, "update data source failed", err)
		return
	}
	if existing.Name != oldName {
		if err := s.Store.SyncDataSourceRename(ctx, uid, existing.ID, oldName, existing.Name, s.providerCaps(existing.Provider).IsMultiVendorPanel); err != nil {
			slog.Warn("sync data source rename failed", "source_id", existing.ID, "err", err)
		}
	}
	writeJSON(w, http.StatusOK, s.maskSource(*existing))
}

func (s *Server) handleDeleteSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	deleted, err := s.Store.DeleteDataSource(ctx, uid, chi.URLParam(r, "id"))
	if err != nil {
		writeInternalError(w, "delete data source failed", err)
		return
	}
	if !deleted {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "data source not found"})
		return
	}
	s.RollupCurrentMonth(ctx, uid)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleTestSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		ID       string            `json:"id"`
		Provider string            `json:"provider"`
		Config   map[string]any    `json:"config"`
		Secrets  map[string]string `json:"secrets"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	secrets := req.Secrets
	cfg := req.Config
	if req.ID != "" {
		existing, err := s.Store.GetDataSource(ctx, uid, req.ID)
		if err != nil {
			writeInternalError(w, "get data source failed", err)
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "data source not found"})
			return
		}
		if provider == "" {
			provider = existing.Provider
		}
		savedCfg := collector.ParseJSONConfig(existing.ConfigJSON)
		if cfg == nil {
			cfg = savedCfg
		}
		curSecrets, decErr := s.Cipher.DecryptMap(existing.SecretsEnc)
		if decErr != nil {
			slog.Warn("decrypt existing source secrets failed during test", "source_id", existing.ID, "err", decErr)
		}
		if reusesStoredSecret(curSecrets, secrets) {
			for _, key := range []string{"endpoint_url", "base_url", "billing_endpoint", "panel_url"} {
				candURL, _ := cfg[key].(string)
				savedURL, _ := savedCfg[key].(string)
				if strings.TrimSpace(candURL) != "" && !sameURLOrigin(savedURL, candURL) {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "cannot send stored secrets to a different host"})
					return
				}
			}
		}
		secrets = crypto.MergeSecrets(curSecrets, secrets)
	}
	if err := validateSourceConfigURLs(cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	col, ok := s.Registry.Get(provider)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported provider"})
		return
	}
	start := time.Now()
	res, err := col.Collect(ctx, cfg, secrets)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"latency_ms": latencyMs,
			"error":      err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"latency_ms": latencyMs,
		"summary":    res.Summary,
		"preview":    res,
	})
}

func (s *Server) handleSyncSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	id := chi.URLParam(r, "id")
	if ds, err := s.Store.GetDataSource(ctx, uid, id); err != nil {
		writeInternalError(w, "get data source failed", err)
		return
	} else if ds == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "data source not found"})
		return
	}
	res, err := s.SyncDataSource(ctx, uid, id)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (s *Server) handleSyncAllSources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID

	scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
	if scope == "" && r.Body != nil {
		var body struct {
			Scope string `json:"scope"`
		}
		if err := readJSON(w, r, &body); err == nil && strings.TrimSpace(body.Scope) != "" {
			scope = strings.ToLower(strings.TrimSpace(body.Scope))
		}
	}
	if scope == "" {
		scope = "all"
	}
	switch scope {
	case "all", "cloud", "ai", "vps", "domains":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid sync scope"})
		return
	}

	sources, err := s.Store.ListDataSources(ctx, uid)
	if err != nil {
		writeInternalError(w, "list data sources for sync-all failed", err)
		return
	}
	trafficMode := ""
	if scope == "vps" {
		trafficMode = s.GetTrafficSourceConfig(ctx, uid).Mode
	}

	var targets []db.DataSource
	for _, ds := range sources {
		if !ds.Enabled {
			continue
		}
		switch scope {
		case "all":
			targets = append(targets, ds)
		case "cloud":
			if ds.Category == "cloud" {
				targets = append(targets, ds)
			}
		case "ai":
			if ds.Category == "ai" {
				targets = append(targets, ds)
			}
		case "vps":
			if trafficMode == "provider_first" || trafficMode == "provider_only" {
				if s.providerCaps(ds.Provider).HasTraffic {
					targets = append(targets, ds)
				}
			}
		case "domains":
			if caps := s.providerCaps(ds.Provider); caps.SupportsDomains {
				if ds.Category == "registrar" || ds.Category == "rdap" ||
					collector.CfgBool(collector.ParseJSONConfig(ds.ConfigJSON), "sync_domains", true) {
					targets = append(targets, ds)
				}
			}
		}
	}

	results := map[string]any{}
	okCount, errCount := 0, 0
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)

	for _, ds := range targets {
		ds := ds
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			res, syncErr := s.SyncDataSource(ctx, uid, ds.ID)
			mu.Lock()
			defer mu.Unlock()
			resKey := ds.Name
			if _, exists := results[resKey]; exists {
				resKey = ds.Name + " (" + ds.ID + ")"
			}
			if syncErr != nil {
				results[resKey] = map[string]any{"ok": false, "error": syncErr.Error()}
				errCount++
			} else {
				results[resKey] = map[string]any{"ok": true, "summary": res.Summary}
				okCount++
			}
		}()
	}
	wg.Wait()

	promSynced := false
	promErr := ""
	shouldSyncProm := scope == "all" || scope == "vps"
	if shouldSyncProm {
		promCfg := s.GetPrometheusConfig(ctx, uid)
		if promCfg.Enabled && strings.TrimSpace(promCfg.URL) != "" {
			if err := s.SyncPrometheus(ctx, uid); err != nil {
				promErr = err.Error()
			} else {
				promSynced = true
			}
		}
	}

	rdapChecked := 0
	var warnings []string
	if scope == "domains" {
		rdapChecked, warnings = s.SyncRDAPDomains(ctx, uid)
	}

	s.RollupCurrentMonth(ctx, uid)
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scope":             scope,
		"ok_count":          okCount,
		"err_count":         errCount,
		"prometheus_synced": promSynced,
		"prometheus_error":  promErr,
		"rdap_checked":      rdapChecked,
		"warnings":          warnings,
		"results":           results,
	})
}
