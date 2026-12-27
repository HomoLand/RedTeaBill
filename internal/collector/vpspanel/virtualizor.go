package vpspanel

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

// Virtualizor collects per-VPS bandwidth usage and quota via the Virtualizor Enduser API.
type Virtualizor struct {
	Client *http.Client
}

func NewVirtualizor() *Virtualizor {
	return &Virtualizor{}
}

func (v *Virtualizor) Meta() collector.ProviderMeta {
	return collector.ProviderMeta{
		Provider:    "virtualizor",
		DisplayName: "Virtualizor",
		Category:    "vps_panel",
		Description: "Per-VPS bandwidth usage & quota via Enduser API · Optional sync",
		DescZh:      "通过 Enduser API 拉取各 VPS 流量消耗与配额 · 可选同步实例",
		Fields: []collector.FieldSchema{
			{Key: "panel_url", Label: "Panel URL", LabelZh: "面板地址", Type: "text", Required: true, Placeholder: "https://panel.example.com:4083", Section: "auth", FullWidth: true},
			{Key: "api_key", Label: "API Key", LabelZh: "API Key", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "api_pass", Label: "API Password", LabelZh: "API Password", Type: "password", Required: true, Secret: true, Section: "auth"},
			{Key: "sync_instances", Label: "Sync VPS Instances", LabelZh: "自动同步 VPS 列表", Type: "bool", Default: false, Help: "Creates placeholder VPS subscriptions with traffic quota (enter price manually).", HelpZh: "自动创建占位 VPS 订阅记录并带入流量配额（价格需手动补充）。", Section: "options"},
			{Key: "traffic_mode", Label: "Traffic Counting Mode", LabelZh: "流量统计口径", Type: "select", Default: "auto", Section: "options", FullWidth: true, Options: []collector.Option{
				{Value: "auto", Label: "Auto (Panel Reported)", LabelZh: "自动识别（默认面板统计）"},
				{Value: "both", Label: "Both (TX+RX)", LabelZh: "双向 (TX+RX)"},
				{Value: "tx", Label: "Outbound Only (TX)", LabelZh: "仅出站 (TX)"},
				{Value: "rx", Label: "Inbound Only (RX)", LabelZh: "仅入站 (RX)"},
				{Value: "max", Label: "Max Single-Side (TX/RX)", LabelZh: "单边最大值 (MAX)"},
			}},
			{Key: "insecure_skip_verify", Label: "Skip TLS Verification", LabelZh: "跳过 TLS 证书校验", Type: "bool", Default: false, Help: "Enable only for self-signed panel certificates.", HelpZh: "仅在面板使用自签证书时开启。", Section: "advanced"},
			{Key: "vendor_label", Label: "Vendor Label (Optional)", LabelZh: "商家名称（可选）", Type: "text", Placeholder: "MyVPSHost", Help: "Optional; defaults to the data source name.", HelpZh: "可选；留空默认使用数据源名称。", Section: "advanced"},
		},
	}
}

func (v *Virtualizor) Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*collector.CollectResult, error) {
	rawURL := collector.CfgString(cfg, "panel_url", "")
	apiKey := strings.TrimSpace(secrets["api_key"])
	apiPass := strings.TrimSpace(secrets["api_pass"])
	if rawURL == "" || apiKey == "" || apiPass == "" {
		return nil, fmt.Errorf("virtualizor panel_url, api_key, and api_pass are required")
	}
	base, err := normalizePanelBase(rawURL, "/index.php")
	if err != nil {
		return nil, fmt.Errorf("virtualizor panel_url: %w", err)
	}
	vendor := collector.CfgString(cfg, "vendor_label", "")
	syncInst := collector.CfgBool(cfg, "sync_instances", false)
	skipTLS := collector.CfgBool(cfg, "insecure_skip_verify", false)
	modeOverride := strings.ToLower(collector.CfgString(cfg, "traffic_mode", "auto"))

	cli := v.Client
	if cli == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		if skipTLS {
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		}
		cli = &http.Client{Timeout: 20 * time.Second, Transport: tr}
	}

	listURL := fmt.Sprintf("%s/index.php?act=listvs&api=json&apikey=%s&apipass=%s",
		base, url.QueryEscape(apiKey), url.QueryEscape(apiPass))
	listRaw, err := vzGet(ctx, cli, listURL, apiKey, apiPass)
	if err != nil {
		return nil, fmt.Errorf("virtualizor listvs: %w", err)
	}
	servers, err := parseVZServers(listRaw)
	if err != nil {
		return nil, fmt.Errorf("virtualizor listvs parse: %s", redactSecret(err.Error(), apiKey, apiPass))
	}
	if len(servers) > 100 {
		servers = servers[:100]
	}

	var traffic []collector.TrafficQuotaItem
	var subs []collector.SyncedSubscription
	var warnings []string

	for _, s := range servers {
		usedGB, quotaGB := s.usedGB, s.quotaGB
		var inGB, outGB float64
		trafficMode := ""
		periodStart, periodEnd := s.periodStart, s.periodEnd
		resetDay := s.resetDay
		bwURL := fmt.Sprintf("%s/index.php?act=bandwidth&svs=%s&api=json&apikey=%s&apipass=%s",
			base, url.QueryEscape(s.id), url.QueryEscape(apiKey), url.QueryEscape(apiPass))
		bwRaw, err := vzGet(ctx, cli, bwURL, apiKey, apiPass)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("bandwidth(%s): %s", s.name, redactSecret(err.Error(), apiKey, apiPass)))
		} else if bwi, ok := parseVZBandwidth(bwRaw); ok {
			usedGB = bwi.usedGB
			quotaGB = bwi.quotaGB
			inGB = bwi.inGB
			outGB = bwi.outGB
			trafficMode = bwi.trafficMode
			if bwi.periodStart != "" {
				periodStart = bwi.periodStart
			}
			if bwi.periodEnd != "" {
				periodEnd = bwi.periodEnd
			}
			if bwi.resetDay >= 1 && bwi.resetDay <= 31 {
				resetDay = bwi.resetDay
			}
		}
		usedGB, trafficMode = applyPanelTrafficMode(usedGB, inGB, outGB, trafficMode, modeOverride)
		if (periodStart == "" || periodEnd == "") && resetDay >= 1 && resetDay <= 31 {
			ps, pe := renewal.MonthlyCycleWindow(resetDay, time.Now().UTC())
			if periodStart == "" {
				periodStart = ps.Format("2006-01-02")
			}
			if periodEnd == "" {
				periodEnd = pe.Format("2006-01-02")
			}
		}
		traffic = append(traffic, collector.TrafficQuotaItem{
			ServerID:    s.id,
			ServerName:  s.name,
			Hostname:    s.hostname,
			UsedGB:      round2(usedGB),
			QuotaGB:     round2(quotaGB),
			TrafficMode: trafficMode,
			PeriodStart: periodStart,
			PeriodEnd:   periodEnd,
		})
		if syncInst {
			linked := s.hostname
			if linked == "" {
				linked = s.id
			}
			subResetDay := 1
			if resetDay >= 1 && resetDay <= 31 {
				subResetDay = resetDay
			} else if rd := parseResetDay(periodStart); rd > 0 {
				subResetDay = rd
			}
			subs = append(subs, collector.SyncedSubscription{
				ExternalKey:     "vz:" + s.id,
				Name:            s.name,
				Category:        "vps",
				Vendor:          vendor,
				Currency:        "USD",
				BillingCycle:    "",
				LinkedEntity:    linked,
				TrafficQuotaGB:  round2(quotaGB),
				TrafficResetDay: subResetDay,
			})
		}
	}

	return &collector.CollectResult{
		Category:      "vps_panel",
		Summary:       fmt.Sprintf("Virtualizor: %d servers traffic synced", len(traffic)),
		Traffic:       traffic,
		Subscriptions: subs,
		Warnings:      warnings,
	}, nil
}

type vzServer struct {
	id          string
	name        string
	hostname    string
	usedGB      float64
	quotaGB     float64
	periodStart string
	periodEnd   string
	resetDay    int
}

type vzBandwidthInfo struct {
	usedGB      float64
	quotaGB     float64
	inGB        float64
	outGB       float64
	trafficMode string
	periodStart string
	periodEnd   string
	resetDay    int
}

func checkVZError(raw []byte) error {
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if ev, ok := env["error"]; ok && ev != nil {
		switch x := ev.(type) {
		case []any:
			if len(x) > 0 {
				return fmt.Errorf("API error: %v", x)
			}
		case map[string]any:
			if len(x) > 0 {
				return fmt.Errorf("API error: %v", x)
			}
		case string:
			if strings.TrimSpace(x) != "" {
				return fmt.Errorf("API error: %s", x)
			}
		}
	}
	return nil
}

func parseVZServers(raw []byte) ([]vzServer, error) {
	if err := checkVZError(raw); err != nil {
		return nil, err
	}
	var env struct {
		VS any `json:"vs"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	vsMap, ok := env.VS.(map[string]any)
	if !ok || len(vsMap) == 0 {
		// Virtualizor returns "vs": [] when empty
		return nil, nil
	}
	keys := make([]string, 0, len(vsMap))
	for k := range vsMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var out []vzServer
	for _, k := range keys {
		m, ok := vsMap[k].(map[string]any)
		if !ok {
			continue
		}
		id := firstStr(m, "vpsid")
		if id == "" {
			id = k
		}
		hostname := firstStr(m, "hostname")
		name := hostname
		if name == "" {
			name = firstStr(m, "vps_name", "name")
		}
		if name == "" {
			name = "vps-" + id
		}
		usedGB, _ := flexFloat(m["used_bandwidth"])
		quotaGB, _ := flexFloat(m["bandwidth"])
		ps, pe, rd := parseVZPeriodFields(m)
		out = append(out, vzServer{
			id:          id,
			name:        name,
			hostname:    hostname,
			usedGB:      usedGB,
			quotaGB:     quotaGB,
			periodStart: ps,
			periodEnd:   pe,
			resetDay:    rd,
		})
	}
	return out, nil
}

func parseVZPeriodFields(m map[string]any) (periodStart, periodEnd string, resetDay int) {
	periodStart = normalizeVZDate(firstStr(m, "period_start", "periodStart"))
	periodEnd = normalizeVZDate(firstStr(m, "period_end", "periodEnd"))
	for _, key := range []string{"band_reset", "bandwidth_reset", "breset", "reset_day"} {
		if v, ok := flexFloat(m[key]); ok {
			d := int(v)
			if d >= 1 && d <= 31 {
				resetDay = d
				break
			}
		}
	}
	return periodStart, periodEnd, resetDay
}

func normalizeVZDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return ""
}

func sumVZSeries(v any) (float64, bool) {
	switch x := v.(type) {
	case map[string]any:
		var sum float64
		found := false
		for _, val := range x {
			if f, ok := flexFloat(val); ok {
				sum += f
				found = true
			}
		}
		return sum, found
	case []any:
		var sum float64
		found := false
		for _, val := range x {
			if f, ok := flexFloat(val); ok {
				sum += f
				found = true
			}
		}
		return sum, found
	}
	return 0, false
}

func parseVZBandwidth(raw []byte) (vzBandwidthInfo, bool) {
	if err := checkVZError(raw); err != nil {
		return vzBandwidthInfo{}, false
	}
	var env map[string]any
	if json.Unmarshal(raw, &env) != nil {
		return vzBandwidthInfo{}, false
	}
	bwObj, isMap := env["bandwidth"].(map[string]any)
	if !isMap || bwObj == nil {
		bwObj = env
	}
	var info vzBandwidthInfo
	var ok bool
	var rawTotal float64
	if u, hasU := flexFloat(bwObj["used_gb"]); hasU {
		info.usedGB = u
		rawTotal = u
		ok = true
	} else if uMB, hasMB := flexFloat(bwObj["used"]); hasMB {
		info.usedGB = uMB / 1024.0
		rawTotal = uMB
		ok = true
	}
	if q, hasQ := flexFloat(bwObj["limit_gb"]); hasQ {
		info.quotaGB = q
		ok = true
	} else if qMB, hasMB := flexFloat(bwObj["limit"]); hasMB {
		info.quotaGB = qMB / 1024.0
		ok = true
	}
	var inRaw, outRaw float64
	if inMap, okIn := bwObj["in"].(map[string]any); okIn {
		if v, has := flexFloat(inMap["used_gb"]); has {
			info.inGB = v
			inRaw = v
		} else if v, has := flexFloat(inMap["used"]); has {
			info.inGB = v / 1024.0
			inRaw = v
		} else if sumMB, has := sumVZSeries(inMap); has {
			info.inGB = sumMB / 1024.0
			inRaw = sumMB
		}
	} else if sumMB, has := sumVZSeries(bwObj["in"]); has {
		info.inGB = sumMB / 1024.0
		inRaw = sumMB
	} else if v, has := flexFloat(bwObj["in_gb"]); has {
		info.inGB = v
		inRaw = v
	} else if v, has := flexFloat(bwObj["used_in_gb"]); has {
		info.inGB = v
		inRaw = v
	}
	if outMap, okOut := bwObj["out"].(map[string]any); okOut {
		if v, has := flexFloat(outMap["used_gb"]); has {
			info.outGB = v
			outRaw = v
		} else if v, has := flexFloat(outMap["used"]); has {
			info.outGB = v / 1024.0
			outRaw = v
		} else if sumMB, has := sumVZSeries(outMap); has {
			info.outGB = sumMB / 1024.0
			outRaw = sumMB
		}
	} else if sumMB, has := sumVZSeries(bwObj["out"]); has {
		info.outGB = sumMB / 1024.0
		outRaw = sumMB
	} else if v, has := flexFloat(bwObj["out_gb"]); has {
		info.outGB = v
		outRaw = v
	} else if v, has := flexFloat(bwObj["used_out_gb"]); has {
		info.outGB = v
		outRaw = v
	}
	if rawTotal > 0 && (inRaw > 0 || outRaw > 0) {
		info.trafficMode = inferTrafficDirection(rawTotal, inRaw, outRaw)
	}
	ps, pe, rd := parseVZPeriodFields(bwObj)
	if ps == "" && pe == "" && rd == 0 {
		ps, pe, rd = parseVZPeriodFields(env)
	}
	info.periodStart = ps
	info.periodEnd = pe
	info.resetDay = rd
	return info, ok
}

func vzGet(ctx context.Context, cli *http.Client, rawURL, apiKey, apiPass string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%s", redactSecret(err.Error(), apiKey, apiPass))
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", redactSecret(err.Error(), apiKey, apiPass))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, redactSecret(truncate(string(raw), 240), apiKey, apiPass))
	}
	return raw, nil
}
