package api

import (
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

var (
	reWrappedYear  = regexp.MustCompile(`^\d{4}$`)
	reWrappedMonth = regexp.MustCompile(`^\d{4}-\d{2}$`)
)

type wrappedNameValue struct {
	Name         string  `json:"name"`
	RedactedName string  `json:"redacted_name,omitempty"`
	Value        float64 `json:"value"`
}

type wrappedNodeHighlight struct {
	Name         string  `json:"name"`
	RedactedName string  `json:"redacted_name"`
	UtilPct      float64 `json:"util_pct"`
	MonthlyCost  float64 `json:"monthly_cost"`
}

type wrappedReport struct {
	Period          string                `json:"period"`
	Mode            string                `json:"mode"` // year | month
	Currency        string                `json:"currency"`
	TotalPaid       float64               `json:"total_paid"`
	TotalRTB        float64               `json:"total_rtb"`
	TotalCases      float64               `json:"total_cases"`
	DiscountSaved   float64               `json:"discount_saved"`
	BillCount       int                   `json:"bill_count"`
	ActiveSubsCount int                   `json:"active_subs_count"`
	DomainsCount    int                   `json:"domains_count"`
	PowerKWh        float64               `json:"power_kwh"`
	PowerCost       float64               `json:"power_cost"`
	PowerRTB        float64               `json:"power_rtb"`
	PeakMonth       string                `json:"peak_month,omitempty"`
	PeakMonthAmount float64               `json:"peak_month_amount,omitempty"`
	TopCategories   []wrappedNameValue    `json:"top_categories"`
	TopVendors      []wrappedNameValue    `json:"top_vendors"`
	BestValueNode   *wrappedNodeHighlight `json:"best_value_node,omitempty"`
	IdlestNode      *wrappedNodeHighlight `json:"idlest_node,omitempty"`
	PersonaTitle    string                `json:"persona_title"`
	PersonaTagline  string                `json:"persona_tagline"`
	Highlights      []string              `json:"highlights"`
}

func (s *Server) buildWrappedReport(r *http.Request, period string, lang string) wrappedReport {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	now := time.Now().UTC()
	isZh := !strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "en")

	period = strings.TrimSpace(period)
	mode := "year"
	switch {
	case reWrappedMonth.MatchString(period):
		mode = "month"
	case reWrappedYear.MatchString(period):
		mode = "year"
	default:
		period = now.Format("2006")
		mode = "year"
	}

	displayCur := s.GetDisplayCurrency(ctx, uid)
	rtbPrice := s.FX.Convert(1, "RTB", displayCur)

	allBills, _ := s.Store.ListBills(ctx, uid, "")
	subs, _ := s.Store.ListSubscriptions(ctx, uid)
	doms, _ := s.Store.ListDomainRecords(ctx, uid)

	activeSubs := 0
	for _, sub := range subs {
		if sub.Status == "active" {
			activeSubs++
		}
	}

	var totalPaid, discountSaved, powerKWh, powerCost float64
	var billCount int
	byCat := map[string]float64{}
	byVendor := map[string]float64{}
	byMonth := map[string]float64{}

	for _, b := range allBills {
		if !strings.HasPrefix(b.PaidDate, period) {
			continue
		}
		paidBase, discBase := s.billBaseAmounts(ctx, b, displayCur)
		totalPaid += paidBase
		discountSaved += discBase
		billCount++

		cat := b.Category
		if cat == "" {
			cat = "other"
		}
		byCat[cat] += paidBase
		v := collector.NormalizeVendor(b.Vendor)
		if v == "" {
			v = b.Title
		}
		if v != "" {
			byVendor[v] += paidBase
		}
		if len(b.PaidDate) >= 7 {
			byMonth[b.PaidDate[:7]] += paidBase
		}
		if strings.EqualFold(b.Category, "electricity") {
			powerKWh += b.UsageKWh
			powerCost += paidBase
		}
	}

	var peakMonth string
	var peakAmt float64
	if mode == "year" {
		for m, amt := range byMonth {
			if amt > peakAmt {
				peakAmt = amt
				peakMonth = m
			}
		}
	}

	toSorted := func(m map[string]float64, redactPrefix string) []wrappedNameValue {
		list := make([]wrappedNameValue, 0, len(m))
		for k, v := range m {
			list = append(list, wrappedNameValue{Name: k, Value: round2(v)})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Value > list[j].Value })
		if len(list) > 5 {
			list = list[:5]
		}
		for i := range list {
			if redactPrefix != "" {
				list[i].RedactedName = redactPrefix + string(rune('A'+i))
			} else {
				list[i].RedactedName = list[i].Name
			}
		}
		return list
	}
	topCats := toSorted(byCat, "")
	topVendors := toSorted(byVendor, "Vendor ")

	vpsList, _ := s.buildVPSTrafficViews(ctx, uid, now)
	eff := s.buildVPSEfficiencySummary(ctx, uid, displayCur, vpsList, now)
	var bestNode, idlestNode *wrappedNodeHighlight
	var collected []renewal.VPSEfficiencyItem
	for _, it := range eff.Items {
		if it.EffectiveUtilPct != nil {
			collected = append(collected, it)
		}
	}
	if len(collected) > 0 {
		first := collected[0]
		bestNode = &wrappedNodeHighlight{
			Name:         first.Name,
			RedactedName: "Node #1",
			UtilPct:      *first.EffectiveUtilPct,
			MonthlyCost:  first.MonthlyCost,
		}
		if len(collected) > 1 {
			last := collected[len(collected)-1]
			idlestNode = &wrappedNodeHighlight{
				Name:         last.Name,
				RedactedName: fmt.Sprintf("Node #%d", len(collected)),
				UtilPct:      *last.EffectiveUtilPct,
				MonthlyCost:  last.MonthlyCost,
			}
		}
	}

	totalPaid = round2(totalPaid)
	discountSaved = round2(discountSaved)
	powerKWh = round2(powerKWh)
	powerCost = round2(powerCost)
	totalRTB, totalCases, powerRTB := 0.0, 0.0, 0.0
	if rtbPrice > 0 {
		totalRTB = math.Round((totalPaid/rtbPrice)*10) / 10
		totalCases = math.Round((totalRTB/24.0)*10) / 10
		powerRTB = math.Round((powerCost/rtbPrice)*10) / 10
	}

	// Deterministic persona fallback (works with AI disabled)
	var personaTitle, personaTagline string
	var highlights []string
	switch {
	case discountSaved >= totalPaid*0.18 && discountSaved > 50:
		if isZh {
			personaTitle = "黑五炼金术士"
			personaTagline = "专挑骨折价上车的精算大师"
		} else {
			personaTitle = "Deal Alchemist"
			personaTagline = "Turns promo codes into pure black tea"
		}
	case powerCost >= totalPaid*0.2 && powerKWh > 150:
		if isZh {
			personaTitle = "机房供暖大户"
			personaTagline = "冬天在家不用开暖气的折腾党"
		} else {
			personaTitle = "Rack Heater Pro"
			personaTagline = "Keeping the homelab warm year-round"
		}
	case eff.IdleCount >= 2:
		if isZh {
			personaTitle = "赛博囤机仓鼠"
			personaTagline = "买时真香，回头发现两台在吃灰"
		} else {
			personaTitle = "Cloud Hamster"
			personaTagline = "Never met a VPS promo it could resist"
		}
	default:
		if isZh {
			personaTitle = "理性红茶管家"
			personaTagline = "账目清清楚楚，喝茶安安心心"
		} else {
			personaTitle = "Steady Sipper"
			personaTagline = "Balanced ledger, chilled black tea"
		}
	}

	if isZh {
		if totalCases >= 1 {
			highlights = append(highlights, "本期实付折合 "+formatNum1(totalRTB)+" 瓶红茶（约 "+formatNum1(totalCases)+" 箱）")
		}
		if discountSaved > 0 {
			highlights = append(highlights, "累计薅回优惠 "+formatNum2(discountSaved)+" "+displayCur)
		}
		if peakMonth != "" {
			highlights = append(highlights, "开销最高峰落在 "+peakMonth+"（"+formatNum2(peakAmt)+" "+displayCur+"）")
		}
	} else {
		if totalCases >= 1 {
			highlights = append(highlights, "Total spend equals "+formatNum1(totalRTB)+" black teas (~"+formatNum1(totalCases)+" cases)")
		}
		if discountSaved > 0 {
			highlights = append(highlights, "Saved "+formatNum2(discountSaved)+" "+displayCur+" in promo discounts")
		}
		if peakMonth != "" {
			highlights = append(highlights, "Peak cashflow month: "+peakMonth+" ("+formatNum2(peakAmt)+" "+displayCur+")")
		}
	}

	return wrappedReport{
		Period:          period,
		Mode:            mode,
		Currency:        displayCur,
		TotalPaid:       totalPaid,
		TotalRTB:        totalRTB,
		TotalCases:      totalCases,
		DiscountSaved:   discountSaved,
		BillCount:       billCount,
		ActiveSubsCount: activeSubs,
		DomainsCount:    len(doms),
		PowerKWh:        powerKWh,
		PowerCost:       powerCost,
		PowerRTB:        powerRTB,
		PeakMonth:       peakMonth,
		PeakMonthAmount: round2(peakAmt),
		TopCategories:   topCats,
		TopVendors:      topVendors,
		BestValueNode:   bestNode,
		IdlestNode:      idlestNode,
		PersonaTitle:    personaTitle,
		PersonaTagline:  personaTagline,
		Highlights:      highlights,
	}
}

func formatNum1(v float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 1, 64), "0"), ".")
}

func formatNum2(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func (s *Server) handleGetWrappedReport(w http.ResponseWriter, r *http.Request) {
	period := r.URL.Query().Get("period")
	lang := r.URL.Query().Get("lang")
	rep := s.buildWrappedReport(r, period, lang)
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleGenerateWrappedCommentary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserFromContext(ctx).ID
	var req struct {
		Period string `json:"period"`
		Lang   string `json:"lang"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	cfg := s.GetLLMConfig(ctx, uid)
	if !cfg.IsReady() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "AI assistant is not configured. Enable it in Settings -> AI Assistant."})
		return
	}
	rep := s.buildWrappedReport(r, req.Period, req.Lang)
	stats := llm.WrappedStatsInput{
		Period:          rep.Period,
		Mode:            rep.Mode,
		Currency:        rep.Currency,
		TotalPaid:       rep.TotalPaid,
		TotalRTB:        rep.TotalRTB,
		TotalCases:      rep.TotalCases,
		DiscountSaved:   rep.DiscountSaved,
		BillCount:       rep.BillCount,
		ActiveSubsCount: rep.ActiveSubsCount,
		DomainsCount:    rep.DomainsCount,
		PowerKWh:        rep.PowerKWh,
		PowerCost:       rep.PowerCost,
		PeakMonth:       rep.PeakMonth,
		PeakMonthAmount: rep.PeakMonthAmount,
	}
	for _, c := range rep.TopCategories {
		stats.TopCategories = append(stats.TopCategories, struct {
			Name  string  `json:"name"`
			Value float64 `json:"value"`
		}{Name: c.Name, Value: c.Value})
	}
	if rep.BestValueNode != nil {
		v := rep.BestValueNode.UtilPct
		stats.BestNodeUtilPct = &v
	}
	if rep.IdlestNode != nil {
		v := rep.IdlestNode.UtilPct
		stats.IdlestNodeUtil = &v
	}
	lang := req.Lang
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		lang = "en"
	}
	if wantsSSE(r) {
		sse := startSSE(w)
		sse.Stage("thinking", sseStageLabel("thinking", lang))
		sCtx := attachLLMStream(ctx, sse, "", lang)
		com, err := llm.GenerateWrappedCommentary(sCtx, nil, cfg, stats, lang)
		if err != nil {
			sse.Error(err.Error())
			return
		}
		sse.Result(com)
		return
	}
	com, err := llm.GenerateWrappedCommentary(ctx, nil, cfg, stats, lang)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, com)
}
