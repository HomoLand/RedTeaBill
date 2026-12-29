package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// ValidPromQLGoals enumerates the supported PromQL generation targets.
var ValidPromQLGoals = map[string]bool{
	"power_30d":       true,
	"power_ytd":       true,
	"vps_tx":          true,
	"vps_rx":          true,
	"node_cpu":        true,
	"node_mem":        true,
	"node_disk":       true,
	"node_cpu_cores":  true,
	"node_mem_total":  true,
	"node_disk_total": true,
}

// PromQLAssistRequest supplies optional goal ("auto" or empty lets the model infer it),
// context tab tie-breaker, natural-language intent, optional current expressions/error,
// and strictly non-secret Prometheus metric names.
type PromQLAssistRequest struct {
	Goal             string            `json:"goal,omitempty"`
	ContextTab       string            `json:"context_tab,omitempty"`
	Description      string            `json:"description"`
	CurrentExpr      string            `json:"current_expr,omitempty"`
	CurrentExprs     map[string]string `json:"current_exprs,omitempty"`
	LastError        string            `json:"last_error,omitempty"`
	AvailableMetrics []string          `json:"available_metrics,omitempty"`
	PowerMode        string            `json:"power_mode,omitempty"`
	TariffTierCycle  string            `json:"tariff_tier_cycle,omitempty"`
	TrafficMode      string            `json:"traffic_mode,omitempty"`
	Lang             string            `json:"lang"`
}

// PromQLAssistItem represents a single generated PromQL expression for one goal.
type PromQLAssistItem struct {
	Goal           string   `json:"goal"`
	Expr           string   `json:"expr"`
	Explanation    string   `json:"explanation"`
	MatchedMetrics []string `json:"matched_metrics,omitempty"`
	Notes          string   `json:"notes,omitempty"`
}

// PromQLAssistResult holds an optional summary and one or more generated PromQL items.
type PromQLAssistResult struct {
	Summary string             `json:"summary,omitempty"`
	Items   []PromQLAssistItem `json:"items"`
	Model   string             `json:"model"`
}

var promqlSchemaKeys = []string{"items", "expr", "explanation"}

var promqlGoalOrder = []string{
	"power_30d",
	"power_ytd",
	"vps_tx",
	"vps_rx",
	"node_cpu",
	"node_mem",
	"node_disk",
	"node_cpu_cores",
	"node_mem_total",
	"node_disk_total",
}

func defaultGoalForTab(tab string) string {
	switch strings.ToLower(strings.TrimSpace(tab)) {
	case "traffic":
		return "vps_tx"
	case "node":
		return "node_cpu"
	default:
		return "power_30d"
	}
}

func promqlGoalDirective(goal string) string {
	switch goal {
	case "power_30d":
		return "Goal: power_30d — return a single scalar/instant vector representing total 30-day electricity energy consumption in kWh. For cumulative energy counters (e.g. *_kwh), use sum(increase(<metric>[30d])). For instantaneous power gauges in Watts (e.g. *_power_w / *_w), integrate via sum(avg_over_time(<metric>[30d])) * 720 / 1000."
	case "power_ytd":
		return "Goal: power_ytd — return a single scalar/instant vector representing annual cumulative electricity consumption in kWh for the current calendar year (e.g. sum(max_over_time(<ytd_kwh_metric>[365d])) or sum(increase(<energy_kwh_metric>[365d])) depending on the metric semantics)."
	case "vps_tx":
		return "Goal: vps_tx — MUST preserve BOTH placeholders {{node}} and {{window}} (for example instance=~\"{{node}}.*\" and [{{window}}]). Return cumulative transmitted (outbound) bytes as a single scalar/instant vector, excluding lo/docker/veth virtual interfaces when appropriate."
	case "vps_rx":
		return "Goal: vps_rx — MUST preserve BOTH placeholders {{node}} and {{window}} (for example instance=~\"{{node}}.*\" and [{{window}}]). Return cumulative received (inbound) bytes as a single scalar/instant vector, excluding lo/docker/veth virtual interfaces when appropriate."
	case "node_cpu":
		return "Goal: node_cpu — MUST preserve placeholder {{node}}. Return 7-day average CPU utilization percentage (0..100), e.g. 100 * (1 - avg(rate(node_cpu_seconds_total{instance=~\"{{node}}.*\",mode=\"idle\"}[7d])))."
	case "node_mem":
		return "Goal: node_mem — MUST preserve placeholder {{node}}. Return 7-day average memory utilization percentage (0..100)."
	case "node_disk":
		return "Goal: node_disk — MUST preserve placeholder {{node}}. Return current disk utilization percentage (0..100), excluding virtual filesystems such as tmpfs/overlay/squashfs and pseudo mounts."
	case "node_cpu_cores":
		return "Goal: node_cpu_cores — MUST preserve placeholder {{node}}. Return total vCPU core count as a positive numeric value."
	case "node_mem_total":
		return "Goal: node_mem_total — MUST preserve placeholder {{node}}. Return total RAM capacity in GB (bytes / 1073741824)."
	case "node_disk_total":
		return "Goal: node_disk_total — MUST preserve placeholder {{node}}. Return total usable disk capacity in GB (bytes / 1073741824), excluding tmpfs/overlay/squashfs and pseudo mounts."
	default:
		return "Return a valid Prometheus instant-query PromQL expression returning a single numeric value."
	}
}

func HasAnyPromQLExpr(single string, multi map[string]string) bool {
	if strings.TrimSpace(single) != "" {
		return true
	}
	for _, v := range multi {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// GeneratePromQLAssist crafts or troubleshoots a PromQL expression using discovered metric names.
func GeneratePromQLAssist(ctx context.Context, client *http.Client, cfg Config, req PromQLAssistRequest) (*PromQLAssistResult, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	rawGoal := strings.ToLower(strings.TrimSpace(req.Goal))
	isAuto := rawGoal == "" || rawGoal == "auto"
	if !isAuto && !ValidPromQLGoals[rawGoal] {
		return nil, fmt.Errorf("invalid PromQL goal %q", req.Goal)
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" && strings.TrimSpace(req.LastError) == "" && !HasAnyPromQLExpr(req.CurrentExpr, req.CurrentExprs) {
		return nil, fmt.Errorf("description or current expression/error is required")
	}

	langDirective := "Write summary, explanation, and notes in concise English."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Lang)), "zh") {
		langDirective = "请使用简洁的中文撰写 summary、explanation 和 notes。"
	}

	metrics := req.AvailableMetrics
	if len(metrics) > 80 {
		metrics = metrics[:80]
	}

	var goalBlock string
	if isAuto {
		var sb strings.Builder
		sb.WriteString("Automatically infer ALL relevant target \"goal\" entries requested by the user (use context_tab only as a tie-breaker when the description is ambiguous).\n")
		sb.WriteString("Return 1 or more items in \"items\" (at most 1 item per goal, up to 10 total). Examples:\n")
		sb.WriteString("- Broad VPS collection / monitoring -> vps_tx, vps_rx, node_cpu, node_mem, node_disk (plus node_cpu_cores, node_mem_total, node_disk_total when specs/capacity are requested)\n")
		sb.WriteString("- VPS traffic only -> vps_tx, vps_rx\n")
		sb.WriteString("- Node resources only -> node_cpu, node_mem, node_disk\n")
		sb.WriteString("- Node capacity / specs -> node_cpu_cores, node_mem_total, node_disk_total\n")
		sb.WriteString("- Electricity / power -> power_30d (and power_ytd if annual/YTD cumulative is relevant)\n")
		sb.WriteString("- Single specific metric or troubleshooting -> 1 item\n")
		sb.WriteString("Allowed goal values and rules:\n")
		for _, g := range promqlGoalOrder {
			sb.WriteString("- ")
			sb.WriteString(promqlGoalDirective(g))
			sb.WriteString("\n")
		}
		goalBlock = sb.String()
	} else {
		goalBlock = promqlGoalDirective(rawGoal) + "\nReturn exactly 1 item in \"items\" with goal \"" + rawGoal + "\".\n"
	}

	sysPrompt := "You are a Prometheus PromQL expert helping a homelab user configure RedTeaBill.\n" +
		goalBlock +
		"Strict rules:\n" +
		"- Return valid PromQL expressions, each returning a single numeric scalar/vector series (no comments, no markdown fences inside expr).\n" +
		"- Prefer metric names from available_metrics when provided; if none match cleanly, still propose the best standard expression and note the assumption in notes.\n" +
		"- Treat current_exprs (if present) as a reference for the user's exporter conventions, metric prefixes, label names/selectors (e.g. job, instance, host, device, mountpoint), and filter patterns so newly generated expressions stay consistent with already-written ones.\n" +
		"- When tariff_tier_cycle is \"annual\", electricity PromQL requests may benefit from generating both power_30d and power_ytd.\n" +
		"- If last_error and current_expr/current_exprs are supplied, diagnose and fix the relevant expression(s).\n" +
		"- Never wrap placeholders {{node}} or {{window}} incorrectly.\n" +
		"- " + langDirective + "\n" +
		"- Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"summary":"...","items":[{"goal":"power_30d|power_ytd|vps_tx|vps_rx|node_cpu|node_mem|node_disk|node_cpu_cores|node_mem_total|node_disk_total","expr":"...","explanation":"...","matched_metrics":["..."],"notes":"..."}]}`

	inputMap := map[string]any{
		"description":       desc,
		"last_error":        strings.TrimSpace(req.LastError),
		"available_metrics": metrics,
	}
	if !isAuto {
		inputMap["goal"] = rawGoal
	}
	if tab := strings.ToLower(strings.TrimSpace(req.ContextTab)); tab != "" {
		inputMap["context_tab"] = tab
	}
	if pm := strings.ToLower(strings.TrimSpace(req.PowerMode)); pm != "" {
		inputMap["power_mode"] = pm
	}
	if tc := strings.ToLower(strings.TrimSpace(req.TariffTierCycle)); tc != "" {
		inputMap["tariff_tier_cycle"] = tc
	}
	if tm := strings.ToLower(strings.TrimSpace(req.TrafficMode)); tm != "" {
		inputMap["traffic_mode"] = tm
	}
	if ce := strings.TrimSpace(req.CurrentExpr); ce != "" {
		inputMap["current_expr"] = ce
	}
	if len(req.CurrentExprs) > 0 {
		clean := make(map[string]string, len(req.CurrentExprs))
		for k, v := range req.CurrentExprs {
			key := strings.ToLower(strings.TrimSpace(k))
			if ValidPromQLGoals[key] {
				if val := strings.TrimSpace(v); val != "" {
					clean[key] = val
				}
			}
		}
		if len(clean) > 0 {
			inputMap["current_exprs"] = clean
		}
	}

	payloadIn, _ := json.Marshal(inputMap)
	rawText, err := completeText(ctx, client, cfg, sysPrompt, string(payloadIn), nil)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayloadWithKeys(rawText, promqlSchemaKeys)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Summary        string             `json:"summary"`
		Items          []PromQLAssistItem `json:"items"`
		Goal           string             `json:"goal"`
		Expr           string             `json:"expr"`
		Explanation    string             `json:"explanation"`
		MatchedMetrics []string           `json:"matched_metrics"`
		Notes          string             `json:"notes"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("decode PromQL assist response: %w", err)
	}

	rawItems := parsed.Items
	if len(rawItems) == 0 && strings.TrimSpace(parsed.Expr) != "" {
		rawItems = []PromQLAssistItem{{
			Goal:           parsed.Goal,
			Expr:           parsed.Expr,
			Explanation:    parsed.Explanation,
			MatchedMetrics: parsed.MatchedMetrics,
			Notes:          parsed.Notes,
		}}
	}

	items := make([]PromQLAssistItem, 0, len(rawItems))
	seenGoal := map[string]bool{}
	for _, it := range rawItems {
		expr := strings.TrimSpace(it.Expr)
		if expr == "" {
			continue
		}
		resolvedGoal := rawGoal
		if isAuto {
			resolvedGoal = strings.ToLower(strings.TrimSpace(it.Goal))
			if !ValidPromQLGoals[resolvedGoal] {
				if len(rawItems) == 1 {
					resolvedGoal = defaultGoalForTab(req.ContextTab)
				} else {
					continue
				}
			}
		}
		if seenGoal[resolvedGoal] {
			continue
		}
		seenGoal[resolvedGoal] = true
		matched := make([]string, 0, len(it.MatchedMetrics))
		for _, m := range it.MatchedMetrics {
			if t := strings.TrimSpace(m); t != "" && len(matched) < 8 {
				matched = append(matched, t)
			}
		}
		items = append(items, PromQLAssistItem{
			Goal:           resolvedGoal,
			Expr:           expr,
			Explanation:    strings.TrimSpace(it.Explanation),
			MatchedMetrics: matched,
			Notes:          strings.TrimSpace(it.Notes),
		})
		if !isAuto || len(items) >= 7 {
			break
		}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("LLM returned an empty PromQL expression")
	}
	return &PromQLAssistResult{
		Summary: strings.TrimSpace(parsed.Summary),
		Items:   items,
		Model:   effectiveModelName(cfg),
	}, nil
}
