package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

// ConsolidationMove represents a proposed workload migration from idle source nodes onto a target node.
type ConsolidationMove struct {
	SourceNodes       []string `json:"source_nodes"`
	TargetNode        string   `json:"target_node"`
	Rationale         string   `json:"rationale"`
	MonthlySaving     float64  `json:"monthly_saving"`
	SafeHeadroom      bool     `json:"safe_headroom"`
	ProjectedCPU      *float64 `json:"projected_cpu_pct,omitempty"`
	ProjectedMem      *float64 `json:"projected_mem_pct,omitempty"`
	ProjectedDisk     *float64 `json:"projected_disk_pct,omitempty"`
	ProjectedTraffic  *float64 `json:"projected_traffic_pct,omitempty"`
	LatestCancelDate  string   `json:"latest_cancel_date,omitempty"`
}

// ConsolidationPlan summarizes an AI-proposed, backend-verified VPS consolidation plan.
type ConsolidationPlan struct {
	Summary               string              `json:"summary"`
	Moves                 []ConsolidationMove `json:"moves"`
	EstimatedAnnualSaving float64             `json:"estimated_annual_saving"`
	EstimatedAnnualRTB    float64             `json:"estimated_annual_rtb,omitempty"`
	Currency              string              `json:"currency"`
	Model                 string              `json:"model"`
}

var consolidationSchemaKeys = []string{"summary", "moves"}

// AnalyzeConsolidation asks the LLM for safe VPS consolidation moves and deterministically
// recomputes savings and headroom bounds from the real VPS efficiency summary.
func AnalyzeConsolidation(
	ctx context.Context,
	client *http.Client,
	cfg Config,
	summary renewal.VPSEfficiencySummary,
	currency string,
	rtbUnitPrice float64,
	lang string,
) (*ConsolidationPlan, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	if len(summary.Items) < 2 {
		return nil, fmt.Errorf("at least 2 VPS nodes are required for consolidation analysis")
	}
	if strings.TrimSpace(currency) == "" {
		currency = "CNY"
	}
	langDirective := "Write summary and rationale in concise, practical English."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		langDirective = "请用简洁、务实的中文撰写 summary 和 rationale。"
	}

	sysPrompt := "You are a homelab FinOps infrastructure consolidation planner. " +
		"Given the VPS efficiency ladder JSON (tier: workhorse|balanced|idle|uncollected), propose safe workload consolidation moves from idle/underutilized source nodes onto balanced/workhorse nodes that have enough headroom.\n" +
		"Strict rules:\n" +
		"- ONLY use exact node names from items[].name.\n" +
		"- NEVER recommend cancelling or treating uncollected nodes as idle unless explicitly justified.\n" +
		"- Do NOT combine two nodes if the combined CPU, memory, disk, or traffic would exceed 75% on the target.\n" +
		"- Return 0 to 4 practical moves; if no safe consolidation exists, return moves: [].\n" +
		"- " + langDirective + "\n" +
		"- Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"summary":"...","moves":[{"source_nodes":["nodeA"],"target_node":"nodeB","rationale":"...","latest_cancel_date":"YYYY-MM-DD"}]}`

	sanitizeOpt := func(p *float64) *float64 {
		if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
			return nil
		}
		v := *p
		return &v
	}
	sanitizeVal := func(v float64) float64 {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0
		}
		return v
	}
	cleanSummary := summary
	cleanSummary.IdleMonthlyCost = sanitizeVal(summary.IdleMonthlyCost)
	cleanSummary.IdleMonthlyRTB = sanitizeVal(summary.IdleMonthlyRTB)
	cleanSummary.Items = make([]renewal.VPSEfficiencyItem, len(summary.Items))
	for i, it := range summary.Items {
		it.MonthlyCost = sanitizeVal(it.MonthlyCost)
		it.MonthlyRTB = sanitizeVal(it.MonthlyRTB)
		it.QuotaGB = sanitizeVal(it.QuotaGB)
		it.PercentUsed = sanitizeVal(it.PercentUsed)
		it.SpecPoints = sanitizeVal(it.SpecPoints)
		it.ValueIndex = sanitizeVal(it.ValueIndex)
		it.CPUCores = sanitizeOpt(it.CPUCores)
		it.MemTotalGB = sanitizeOpt(it.MemTotalGB)
		it.DiskTotalGB = sanitizeOpt(it.DiskTotalGB)
		it.CPUAvg7dPct = sanitizeOpt(it.CPUAvg7dPct)
		it.MemAvg7dPct = sanitizeOpt(it.MemAvg7dPct)
		it.DiskUsedPct = sanitizeOpt(it.DiskUsedPct)
		it.EffectiveUtilPct = sanitizeOpt(it.EffectiveUtilPct)
		it.EffectiveCostMultiplier = sanitizeOpt(it.EffectiveCostMultiplier)
		cleanSummary.Items[i] = it
	}

	payloadJSON, err := json.Marshal(cleanSummary)
	if err != nil {
		return nil, fmt.Errorf("marshal efficiency summary: %w", err)
	}
	rawText, err := completeText(ctx, client, cfg, sysPrompt, string(payloadJSON), nil)
	if err != nil {
		return nil, err
	}
	extracted, err := extractJSONPayloadWithKeys(rawText, consolidationSchemaKeys)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Summary string `json:"summary"`
		Moves   []struct {
			SourceNodes      []string `json:"source_nodes"`
			TargetNode       string   `json:"target_node"`
			Rationale        string   `json:"rationale"`
			LatestCancelDate string   `json:"latest_cancel_date"`
		} `json:"moves"`
	}
	if err := json.Unmarshal(extracted, &parsed); err != nil {
		return nil, fmt.Errorf("decode consolidation plan: %w", err)
	}

	byName := make(map[string]renewal.VPSEfficiencyItem, len(summary.Items))
	for _, it := range summary.Items {
		byName[strings.ToLower(strings.TrimSpace(it.Name))] = it
	}

	usedSources := map[string]bool{}
	moves := make([]ConsolidationMove, 0, len(parsed.Moves))
	var monthlySavingTotal float64

	for _, pm := range parsed.Moves {
		if len(moves) >= 4 {
			break
		}
		targetKey := strings.ToLower(strings.TrimSpace(pm.TargetNode))
		target, ok := byName[targetKey]
		if !ok {
			continue
		}
		validSources := make([]renewal.VPSEfficiencyItem, 0, len(pm.SourceNodes))
		validNames := make([]string, 0, len(pm.SourceNodes))
		for _, sn := range pm.SourceNodes {
			sk := strings.ToLower(strings.TrimSpace(sn))
			if sk == "" || sk == targetKey || usedSources[sk] {
				continue
			}
			src, exists := byName[sk]
			if !exists {
				continue
			}
			usedSources[sk] = true
			validSources = append(validSources, src)
			validNames = append(validNames, src.Name)
		}
		if len(validSources) == 0 {
			continue
		}

		// Deterministically compute projected savings & headroom
		var moveSaving float64
		var projCPU, projMem, projDisk, projTraffic *float64
		safe := true

		sumOpt := func(base *float64, getter func(renewal.VPSEfficiencyItem) *float64) *float64 {
			if base == nil || math.IsNaN(*base) || math.IsInf(*base, 0) {
				return nil
			}
			total := *base
			for _, s := range validSources {
				if v := getter(s); v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) {
					total += *v
				}
			}
			r := math.Round(total*10) / 10
			if r > 75.0 {
				safe = false
			}
			return &r
		}

		projCPU = sumOpt(target.CPUAvg7dPct, func(i renewal.VPSEfficiencyItem) *float64 { return i.CPUAvg7dPct })
		projMem = sumOpt(target.MemAvg7dPct, func(i renewal.VPSEfficiencyItem) *float64 { return i.MemAvg7dPct })
		projDisk = sumOpt(target.DiskUsedPct, func(i renewal.VPSEfficiencyItem) *float64 { return i.DiskUsedPct })

		if target.TrafficCollected && target.QuotaGB > 0 && !math.IsNaN(target.QuotaGB) && !math.IsInf(target.QuotaGB, 0) &&
			!math.IsNaN(target.PercentUsed) && !math.IsInf(target.PercentUsed, 0) {
			tSum := target.PercentUsed
			for _, s := range validSources {
				if s.TrafficCollected && s.QuotaGB > 0 && !math.IsNaN(s.QuotaGB) && !math.IsInf(s.QuotaGB, 0) &&
					!math.IsNaN(s.PercentUsed) && !math.IsInf(s.PercentUsed, 0) {
					tSum += s.PercentUsed * (s.QuotaGB / target.QuotaGB)
				}
			}
			r := math.Round(tSum*10) / 10
			projTraffic = &r
			if r > 75.0 {
				safe = false
			}
		}

		for _, s := range validSources {
			if !math.IsNaN(s.MonthlyCost) && !math.IsInf(s.MonthlyCost, 0) && s.MonthlyCost > 0 {
				moveSaving += s.MonthlyCost
			}
		}
		moveSaving = round2(moveSaving)
		monthlySavingTotal += moveSaving

		moves = append(moves, ConsolidationMove{
			SourceNodes:      validNames,
			TargetNode:       target.Name,
			Rationale:        strings.TrimSpace(pm.Rationale),
			MonthlySaving:    moveSaving,
			SafeHeadroom:     safe,
			ProjectedCPU:     projCPU,
			ProjectedMem:     projMem,
			ProjectedDisk:    projDisk,
			ProjectedTraffic: projTraffic,
			LatestCancelDate: cleanISODate(pm.LatestCancelDate),
		})
	}

	annualSaving := round2(monthlySavingTotal * 12)
	annualRTB := 0.0
	if !math.IsNaN(rtbUnitPrice) && !math.IsInf(rtbUnitPrice, 0) && rtbUnitPrice > 0 && annualSaving > 0 {
		annualRTB = math.Round((annualSaving/rtbUnitPrice)*10) / 10
	}

	return &ConsolidationPlan{
		Summary:               strings.TrimSpace(parsed.Summary),
		Moves:                 moves,
		EstimatedAnnualSaving: annualSaving,
		EstimatedAnnualRTB:    annualRTB,
		Currency:              currency,
		Model:                 effectiveModelName(cfg),
	}, nil
}
