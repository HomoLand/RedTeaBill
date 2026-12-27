package vpspanel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
)

// VirtFusion collects per-server monthly traffic usage and quota from a VirtFusion panel.
type VirtFusion struct {
	Client *http.Client
}

func NewVirtFusion() *VirtFusion {
	return &VirtFusion{Client: &http.Client{Timeout: 20 * time.Second}}
}

func (v *VirtFusion) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "virtfusion",
		DisplayName: "VirtFusion",
		Category:    "vps_panel",
		Description: "Per-server monthly traffic usage & quota · Optional VPS sync",
		DescZh:      "按实例拉取月流量消耗与配额 · 可选自动同步 VPS 列表",
		Fields: []collector.FieldSchema{
			{Key: "panel_url", Label: "Panel URL", LabelZh: "面板地址", Type: "text", Required: true, Placeholder: "https://control.example.com", Section: "auth", FullWidth: true},
			{Key: "api_token", Label: "API Token", LabelZh: "API Token", Type: "password", Required: true, Secret: true, Section: "auth", FullWidth: true},
			{Key: "sync_instances", Label: "Sync VPS Instances", LabelZh: "自动同步 VPS 列表", Type: "bool", Default: false, Help: "Creates placeholder VPS subscriptions with traffic quota (enter price manually).", HelpZh: "自动创建占位 VPS 订阅记录并带入流量配额（价格需手动补充）。", Section: "options"},
			{Key: "traffic_mode", Label: "Traffic Counting Mode", LabelZh: "流量统计口径", Type: "select", Default: "auto", Section: "options", FullWidth: true, Options: []collector.Option{
				{Value: "auto", Label: "Auto (Panel Reported)", LabelZh: "自动识别（默认面板统计）"},
				{Value: "both", Label: "Both (TX+RX)", LabelZh: "双向 (TX+RX)"},
				{Value: "tx", Label: "Outbound Only (TX)", LabelZh: "仅出站 (TX)"},
				{Value: "rx", Label: "Inbound Only (RX)", LabelZh: "仅入站 (RX)"},
				{Value: "max", Label: "Max Single-Side (TX/RX)", LabelZh: "单边最大值 (MAX)"},
			}},
			{Key: "api_mode", Label: "API Mode", LabelZh: "API 模式", Type: "select", Default: "enduser", Section: "advanced", FullWidth: true, Options: []collector.Option{
				{Value: "enduser", Label: "End-User (/api)", LabelZh: "普通用户 (/api)"},
				{Value: "admin", Label: "Admin (/api/v1)", LabelZh: "管理员 (/api/v1)"},
			}},
			{Key: "user_id", Label: "User ID (Optional)", LabelZh: "用户 ID（可选）", Type: "text", Help: "Admin token filter: queries /api/v1/servers/user/{id}.", HelpZh: "管理员 Token 可指定用户 ID 仅拉取该用户的实例。", Section: "advanced"},
			{Key: "vendor_label", Label: "Vendor Label (Optional)", LabelZh: "商家名称（可选）", Type: "text", Placeholder: "Crunchbits", Help: "Optional; defaults to the data source name.", HelpZh: "可选；留空默认使用数据源名称。", Section: "advanced"},
		},
	}
}

func (v *VirtFusion) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	rawURL := collector.CfgString(cfg, "panel_url", "")
	token := stripBearer(secrets["api_token"])
	if rawURL == "" || token == "" {
		return nil, fmt.Errorf("virtfusion panel_url and api_token are required")
	}
	base, err := normalizePanelBase(rawURL, "/account/api/v1", "/api/v1", "/api")
	if err != nil {
		return nil, fmt.Errorf("virtfusion panel_url: %w", err)
	}
	userID := collector.CfgString(cfg, "user_id", "")
	vendor := collector.CfgString(cfg, "vendor_label", "")
	syncInst := collector.CfgBool(cfg, "sync_instances", false)
	modeOverride := strings.ToLower(collector.CfgString(cfg, "traffic_mode", "auto"))

	apiMode := strings.ToLower(collector.CfgString(cfg, "api_mode", ""))
	if apiMode == "" {
		if userID != "" {
			apiMode = "admin"
		} else {
			apiMode = "enduser"
		}
	}

	var servers []vfServer
	var warnings []string
	var traffic []collector.TrafficQuotaItem
	var subs []collector.SyncedSubscription

	if apiMode == "admin" {
		listPath := "/api/v1/servers"
		if userID != "" {
			listPath = "/api/v1/servers/user/" + url.PathEscape(userID)
		}
		listRaw, err := v.get(ctx, base+listPath, token)
		if err != nil {
			return nil, fmt.Errorf("virtfusion list servers: %w", err)
		}
		servers, _, err = parseVFServers(listRaw)
		if err != nil {
			return nil, fmt.Errorf("virtfusion parse servers: %w", err)
		}
		if len(servers) > 100 {
			servers = servers[:100]
		}
		for _, s := range servers {
			usedGB, quotaGB, rxGB, txGB, pStart, pEnd, tMode := 0.0, 0.0, 0.0, 0.0, "", "", ""
			tRaw, err := v.get(ctx, base+"/api/v1/servers/"+url.PathEscape(s.id)+"/traffic", token)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("traffic(%s): %s", s.name, redactSecret(err.Error(), token)))
			} else {
				u, q, rx, tx, ps, pe, tm, _ := parseVFTraffic(tRaw)
				usedGB, quotaGB, rxGB, txGB, pStart, pEnd, tMode = u, q, rx, tx, ps, pe, tm
			}
			usedGB, tMode = applyPanelTrafficMode(usedGB, rxGB, txGB, tMode, modeOverride)
			traffic = append(traffic, collector.TrafficQuotaItem{
				ServerID:    s.id,
				ServerName:  s.name,
				Hostname:    s.hostname,
				UsedGB:      round2(usedGB),
				QuotaGB:     round2(quotaGB),
				TrafficMode: tMode,
				PeriodStart: pStart,
				PeriodEnd:   pEnd,
			})
			if syncInst {
				subs = append(subs, buildVFSub(s, vendor, quotaGB, pStart))
			}
		}
	} else {
		// End-User API mode (/api/server)
		nextURL := base + "/api/server"
		baseParsed, _ := url.Parse(base)
		for page := 0; page < 10 && nextURL != "" && len(servers) < 100; page++ {
			listRaw, err := v.get(ctx, nextURL, token)
			if err != nil {
				return nil, fmt.Errorf("virtfusion list servers: %w", err)
			}
			pageServers, rawNext, err := parseVFServers(listRaw)
			if err != nil {
				return nil, fmt.Errorf("virtfusion parse servers: %w", err)
			}
			servers = append(servers, pageServers...)
			nextURL = resolveSameHostNext(baseParsed, rawNext)
		}
		if len(servers) > 100 {
			servers = servers[:100]
		}
		for _, s := range servers {
			var usedGB, quotaGB, rxGB, txGB float64
			var pStart, pEnd, tMode string
			var found bool
			if hasVFStateTraffic(s.raw) {
				usedGB, quotaGB, rxGB, txGB, pStart, pEnd, tMode, found = parseVFTrafficMap(s.raw)
			} else {
				dRaw, err := v.get(ctx, base+"/api/server/"+url.PathEscape(s.id)+"?state=true", token)
				if err != nil {
					warnings = append(warnings, fmt.Sprintf("server(%s): %s", s.name, redactSecret(err.Error(), token)))
				} else {
					var env struct {
						Data map[string]any `json:"data"`
					}
					if json.Unmarshal(dRaw, &env) == nil && env.Data != nil {
						if s.hostname == "" {
							s.hostname = firstStr(env.Data, "hostname")
						}
						if s.name == "" || s.name == "server-"+s.id {
							if n := firstStr(env.Data, "name", "hostname"); n != "" {
								s.name = n
							}
						}
						usedGB, quotaGB, rxGB, txGB, pStart, pEnd, tMode, found = parseVFTrafficMap(env.Data)
					}
				}
			}
			if !found {
				tRaw, err := v.get(ctx, base+"/api/server/"+url.PathEscape(s.id)+"/traffic", token)
				if err != nil {
					if !strings.Contains(err.Error(), "HTTP 404") {
						warnings = append(warnings, fmt.Sprintf("traffic(%s): %s", s.name, redactSecret(err.Error(), token)))
					}
				} else {
					u, q, rx, tx, ps, pe, tm, _ := parseVFTraffic(tRaw)
					usedGB, quotaGB, rxGB, txGB, pStart, pEnd, tMode = u, q, rx, tx, ps, pe, tm
				}
			}
			usedGB, tMode = applyPanelTrafficMode(usedGB, rxGB, txGB, tMode, modeOverride)
			traffic = append(traffic, collector.TrafficQuotaItem{
				ServerID:    s.id,
				ServerName:  s.name,
				Hostname:    s.hostname,
				UsedGB:      round2(usedGB),
				QuotaGB:     round2(quotaGB),
				TrafficMode: tMode,
				PeriodStart: pStart,
				PeriodEnd:   pEnd,
			})
			if syncInst {
				subs = append(subs, buildVFSub(s, vendor, quotaGB, pStart))
			}
		}
	}

	return &collector.CollectResult{
		Category:      "vps_panel",
		Summary:       fmt.Sprintf("VirtFusion: %d servers traffic synced", len(traffic)),
		Traffic:       traffic,
		Subscriptions: subs,
		Warnings:      warnings,
	}, nil
}

func parseResetDay(periodStart string) int {
	s := strings.TrimSpace(periodStart)
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			d := t.Day()
			if d >= 1 && d <= 31 {
				return d
			}
		}
	}
	return 0
}

func buildVFSub(s vfServer, vendor string, quotaGB float64, periodStart string) collector.SyncedSubscription {
	linked := s.hostname
	if linked == "" {
		linked = s.id
	}
	return collector.SyncedSubscription{
		ExternalKey:     "vf:" + s.id,
		Name:            s.name,
		Category:        "vps",
		Vendor:          vendor,
		Currency:        "USD",
		BillingCycle:    "",
		LinkedEntity:    linked,
		TrafficQuotaGB:  round2(quotaGB),
		TrafficResetDay: parseResetDay(periodStart),
	}
}

type vfServer struct {
	id       string
	name     string
	hostname string
	raw      map[string]any
}

func parseVFServers(raw []byte) ([]vfServer, string, error) {
	var env struct {
		Data        any `json:"data"`
		Links       any `json:"links"`
		NextPageURL any `json:"next_page_url"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, "", err
	}
	var items []any
	next := extractNextURL(env.Links, env.NextPageURL)
	switch d := env.Data.(type) {
	case []any:
		items = d
	case map[string]any:
		if arr, ok := d["data"].([]any); ok {
			items = arr
		}
		if next == "" {
			next = extractNextURL(d["links"], d["next_page_url"])
		}
	}
	var out []vfServer
	for _, el := range items {
		m, ok := el.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(fmt.Sprint(m["id"]))
		if id == "" || id == "<nil>" {
			continue
		}
		name := firstStr(m, "name", "hostname")
		if name == "" {
			name = "server-" + id
		}
		hostname := firstStr(m, "hostname")
		out = append(out, vfServer{id: id, name: name, hostname: hostname, raw: m})
	}
	return out, next, nil
}

func extractNextURL(links any, nextPageURL any) string {
	if s, ok := nextPageURL.(string); ok {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			return trimmed
		}
	}
	switch x := links.(type) {
	case map[string]any:
		return firstStr(x, "next")
	case []any:
		for _, el := range x {
			m, ok := el.(map[string]any)
			if !ok {
				continue
			}
			if strings.Contains(strings.ToLower(firstStr(m, "label")), "next") {
				if u := firstStr(m, "url"); u != "" {
					return u
				}
			}
		}
	}
	return ""
}

func parseVFTraffic(raw []byte) (usedGB, quotaGB, rxGB, txGB float64, periodStart, periodEnd, trafficMode string, found bool) {
	var env map[string]any
	if json.Unmarshal(raw, &env) != nil || env == nil {
		return 0, 0, 0, 0, "", "", "", false
	}
	return parseVFTrafficMap(env)
}

func applyPanelTrafficMode(panelUsedGB, rxGB, txGB float64, inferredMode, modeOverride string) (float64, string) {
	switch strings.ToLower(strings.TrimSpace(modeOverride)) {
	case "", "auto":
		return panelUsedGB, inferredMode
	case "max":
		if rxGB > 0 || txGB > 0 {
			return math.Max(rxGB, txGB), "max"
		}
		return panelUsedGB, "max"
	case "tx":
		if txGB > 0 {
			return txGB, "tx"
		}
		return panelUsedGB, "tx"
	case "rx":
		if rxGB > 0 {
			return rxGB, "rx"
		}
		return panelUsedGB, "rx"
	case "both":
		if rxGB > 0 || txGB > 0 {
			return rxGB + txGB, "both"
		}
		return panelUsedGB, "both"
	default:
		return panelUsedGB, inferredMode
	}
}

func inferTrafficDirection(total, rx, tx float64) string {
	if total <= 0 || (rx <= 0 && tx <= 0) {
		return ""
	}
	tol := math.Max(1024, total*0.02)
	if rx > 0 && tx > 0 && math.Abs(total-(rx+tx)) <= tol {
		return "both"
	}
	if tx > 0 && math.Abs(total-tx) <= tol {
		return "tx"
	}
	if rx > 0 && math.Abs(total-rx) <= tol {
		return "rx"
	}
	return ""
}

func hasVFStateTraffic(root map[string]any) bool {
	if root == nil {
		return false
	}
	data := root
	if d, ok := root["data"].(map[string]any); ok && d != nil {
		data = d
	}
	if state, ok := data["state"].(map[string]any); ok {
		if netMap, ok := state["network"].(map[string]any); ok {
			if primary, ok := netMap["primary"].(map[string]any); ok {
				if tr, ok := primary["traffic"].(map[string]any); ok && tr != nil {
					return true
				}
			}
		}
	}
	return false
}

func parseVFSizeGB(v any, bytesPerGB float64) (gb float64, unlimited bool, ok bool) {
	if v == nil {
		return 0, false, false
	}
	if s, isStr := v.(string); isStr {
		norm := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, ",", "")))
		if norm == "" || norm == "null" {
			return 0, false, false
		}
		if strings.Contains(norm, "unlimited") || strings.Contains(norm, "unmetered") {
			return 0, true, true
		}
		fields := strings.Fields(norm)
		if len(fields) == 0 {
			return 0, false, false
		}
		numPart := fields[0]
		unit := ""
		if len(fields) >= 2 {
			unit = fields[1]
		} else {
			for _, suf := range []string{"tib", "gib", "mib", "kib", "tb", "gb", "mb", "kb", "b"} {
				if strings.HasSuffix(numPart, suf) {
					unit = suf
					numPart = strings.TrimSpace(strings.TrimSuffix(numPart, suf))
					break
				}
			}
		}
		val, err := strconv.ParseFloat(numPart, 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
			return 0, false, false
		}
		switch unit {
		case "tb", "tib":
			return val * 1000.0, false, true
		case "gb", "gib":
			return val, false, true
		case "mb", "mib":
			return val / 1000.0, false, true
		case "kb", "kib":
			return val / 1e6, false, true
		case "b":
			return val / bytesPerGB, false, true
		default:
			return vfValToGB(val, bytesPerGB), false, true
		}
	}
	if f, hasF := flexFloat(v); hasF {
		return vfValToGB(f, bytesPerGB), false, true
	}
	return 0, false, false
}

func parseVFTrafficMap(root map[string]any) (usedGB, quotaGB, rxGB, txGB float64, periodStart, periodEnd, trafficMode string, found bool) {
	if root == nil {
		return 0, 0, 0, 0, "", "", "", false
	}
	data := root
	if d, ok := root["data"].(map[string]any); ok && d != nil {
		data = d
	}

	bytesPerGB := 1e9
	if bpg, ok := flexFloat(data["trafficBytesPerGb"]); ok && bpg > 0 {
		bytesPerGB = bpg
	}

	// 1. Live End-User `?state=true` format:
	//    data.state.network.primary.traffic.{total, rx, tx}
	//    data.network.primary.limit ("3000 GB", "1.5 TB", "Unlimited", etc.)
	//    data.currentMonthlyPeriod.{start, end}
	hasUsed := false
	hasQuota := false
	unlimited := false

	if state, ok := data["state"].(map[string]any); ok {
		if netMap, ok := state["network"].(map[string]any); ok {
			if primary, ok := netMap["primary"].(map[string]any); ok {
				if tr, ok := primary["traffic"].(map[string]any); ok && tr != nil {
					hasUsed = true
					found = true
					rx, _ := flexFloat(tr["rx"])
					tx, _ := flexFloat(tr["tx"])
					rxGB = vfValToGB(rx, bytesPerGB)
					txGB = vfValToGB(tx, bytesPerGB)
					if tot, ok := flexFloat(tr["total"]); ok {
						usedGB = vfValToGB(tot, bytesPerGB)
						if tot > 0 && (rx > 0 || tx > 0) {
							trafficMode = inferTrafficDirection(tot, rx, tx)
						}
					} else {
						usedGB = vfValToGB(rx+tx, bytesPerGB)
					}
				}
			}
		}
	}
	if trafficMode == "" {
		if tr, ok := data["traffic"].(map[string]any); ok && tr != nil {
			if pub, ok := tr["public"].(map[string]any); ok && pub != nil {
				if cm, ok := flexFloat(pub["countMethod"]); ok {
					switch int(cm) {
					case 1:
						trafficMode = "both"
					case 2:
						trafficMode = "tx"
					case 3:
						trafficMode = "rx"
					case 4:
						trafficMode = "max"
					}
				}
			}
		}
	}
	if netMap, ok := data["network"].(map[string]any); ok {
		if primary, ok := netMap["primary"].(map[string]any); ok {
			if qGB, isUnl, ok := parseVFSizeGB(primary["limit"], bytesPerGB); ok {
				hasQuota = true
				found = true
				unlimited = isUnl
				if isUnl {
					quotaGB = 0
				} else {
					quotaGB = qGB
				}
			}
		}
	}
	if cmp, ok := data["currentMonthlyPeriod"].(map[string]any); ok && cmp != nil {
		periodStart = shortDate(firstStr(cmp, "start", "periodStart", "period_start"))
		periodEnd = shortDate(firstStr(cmp, "end", "periodEnd", "period_end"))
	}

	// 2. Fallback: traffic.public.currentPeriod / traffic.currentPeriod / flat traffic / Admin API
	var obj map[string]any
	if tr, ok := data["traffic"].(map[string]any); ok && tr != nil {
		if bpg, ok := flexFloat(tr["trafficBytesPerGb"]); ok && bpg > 0 {
			bytesPerGB = bpg
		}
		if pub, ok := tr["public"].(map[string]any); ok && pub != nil {
			if bpg, ok := flexFloat(pub["trafficBytesPerGb"]); ok && bpg > 0 {
				bytesPerGB = bpg
			}
			if cp, ok := pub["currentPeriod"].(map[string]any); ok && cp != nil {
				obj = cp
			} else {
				obj = pub
			}
		} else if cp, ok := tr["currentPeriod"].(map[string]any); ok && cp != nil {
			obj = cp
		} else {
			obj = tr
		}
	} else {
		obj = data
	}

	if bpg, ok := flexFloat(obj["trafficBytesPerGb"]); ok && bpg > 0 {
		bytesPerGB = bpg
	}

	if !hasUsed {
		if uGB, ok := flexFloat(obj["used_gb"]); ok {
			usedGB = uGB
			found = true
		} else if u, ok := firstFlexFloat(obj, "used", "usage", "current"); ok {
			usedGB = vfValToGB(u, bytesPerGB)
			found = true
		} else {
			rx, hasRX := firstFlexFloat(obj, "rx", "inbound")
			tx, hasTX := firstFlexFloat(obj, "tx", "outbound")
			if hasRX || hasTX {
				rxGB = vfValToGB(rx, bytesPerGB)
				txGB = vfValToGB(tx, bytesPerGB)
				usedGB = vfValToGB(rx+tx, bytesPerGB)
				found = true
			}
		}
		if rxGB == 0 && txGB == 0 {
			if rx, hasRX := firstFlexFloat(obj, "rx", "inbound"); hasRX {
				rxGB = vfValToGB(rx, bytesPerGB)
			}
			if tx, hasTX := firstFlexFloat(obj, "tx", "outbound"); hasTX {
				txGB = vfValToGB(tx, bytesPerGB)
			}
		}
	}

	if !unlimited {
		if b, ok := obj["unlimited"].(bool); ok {
			unlimited = b
			hasQuota = true
			found = true
		} else if tr, ok := data["traffic"].(map[string]any); ok && tr != nil {
			if b, ok := tr["unlimited"].(bool); ok {
				unlimited = b
				hasQuota = true
				found = true
			}
		}
	}

	if !hasQuota && !unlimited {
		if qGB, ok := firstFlexFloat(obj, "quota_gb", "limit_gb"); ok {
			quotaGB = qGB
			found = true
		} else if lim, ok := firstFlexFloat(obj, "limit", "allowed", "allowance"); ok {
			quotaGB = vfValToGB(lim, bytesPerGB)
			found = true
		} else if q, ok := lookupNestedTrafficQuota(data); ok && q > 0 {
			quotaGB = vfValToGB(q, bytesPerGB)
			found = true
		}
	}

	if periodStart == "" {
		periodStart = shortDate(firstStr(obj, "periodStart", "period_start", "start"))
	}
	if periodEnd == "" {
		periodEnd = shortDate(firstStr(obj, "periodEnd", "period_end", "end"))
	}
	return usedGB, quotaGB, rxGB, txGB, periodStart, periodEnd, trafficMode, found
}

func lookupNestedTrafficQuota(data map[string]any) (float64, bool) {
	if settings, ok := data["settings"].(map[string]any); ok {
		if res, ok := settings["resources"].(map[string]any); ok {
			if v, ok := flexFloat(res["traffic"]); ok {
				return v, true
			}
		}
	}
	if res, ok := data["resources"].(map[string]any); ok {
		if v, ok := flexFloat(res["traffic"]); ok {
			return v, true
		}
	}
	return 0, false
}

func vfValToGB(val, bytesPerGB float64) float64 {
	if val <= 0 {
		return 0
	}
	if bytesPerGB <= 0 {
		bytesPerGB = 1e9
	}
	if val >= 1e6 {
		return val / bytesPerGB
	}
	return val
}

func firstFlexFloat(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := flexFloat(m[k]); ok {
			return v, true
		}
	}
	return 0, false
}

func stripBearer(tok string) string {
	s := strings.TrimSpace(tok)
	if len(s) >= 7 && strings.EqualFold(s[:7], "bearer ") {
		s = strings.TrimSpace(s[7:])
	}
	return s
}

func resolveSameHostNext(base *url.URL, rawNext string) string {
	rawNext = strings.TrimSpace(rawNext)
	if rawNext == "" || base == nil {
		return ""
	}
	u, err := url.Parse(rawNext)
	if err != nil {
		return ""
	}
	resolved := base.ResolveReference(u)
	if !strings.EqualFold(resolved.Scheme, base.Scheme) || !strings.EqualFold(resolved.Host, base.Host) {
		return ""
	}
	return resolved.String()
}

func (v *VirtFusion) get(ctx context.Context, rawURL, token string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	cli := v.Client
	if cli == nil {
		cli = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", redactSecret(err.Error(), token))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, redactSecret(truncate(string(raw), 240), token))
	}
	return raw, nil
}

func normalizePanelBase(raw string, stripSuffixes ...string) (string, error) {
	s := strings.TrimSpace(raw)
	if strings.ContainsAny(s, "\r\n") {
		return "", fmt.Errorf("URL must not contain control characters")
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("URL must use http or https with a non-empty host")
	}
	base := strings.TrimRight(s, "/")
	for _, suffix := range stripSuffixes {
		if suffix != "" && strings.HasSuffix(strings.ToLower(base), strings.ToLower(suffix)) {
			base = strings.TrimRight(base[:len(base)-len(suffix)], "/")
		}
	}
	return base, nil
}

func flexFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case json.Number:
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case string:
		s := strings.TrimSpace(strings.ReplaceAll(x, ",", ""))
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

func shortDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		if _, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return s[:10]
		}
	}
	return ""
}

func redactSecret(msg string, secrets ...string) string {
	out := msg
	for _, s := range secrets {
		if s != "" {
			out = strings.ReplaceAll(out, s, "***")
			out = strings.ReplaceAll(out, url.QueryEscape(s), "***")
		}
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
