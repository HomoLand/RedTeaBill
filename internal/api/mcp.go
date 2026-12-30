package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/buildinfo"
	"github.com/HomoLand/RedTeaBill/internal/db"
	"github.com/HomoLand/RedTeaBill/internal/llm"
	"github.com/HomoLand/RedTeaBill/internal/renewal"
)

type jsonRPCReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func writeRPCResult(w http.ResponseWriter, id any, result any) {
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeRPCError(w http.ResponseWriter, id any, code int, msg string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": msg},
	})
}

func mcpToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "get_overview",
			"description": "Get RedTeaBill monthly spend overview, budget, electricity estimate, and breakdown in display currency.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			"annotations": map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "list_subscriptions",
			"description": "List subscriptions with optional category or status filter.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"category": map[string]any{"type": "string"},
					"status":   map[string]any{"type": "string"},
				},
			},
			"annotations": map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "list_upcoming_renewals",
			"description": "List upcoming subscription renewals and domain expiries within N days (default 30).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"days": map[string]any{"type": "integer", "default": 30},
				},
			},
			"annotations": map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "list_bills",
			"description": "List recorded actual payment bills (optionally filtered by category or subscription_id).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"subscription_id": map[string]any{"type": "string"},
					"category":        map[string]any{"type": "string"},
					"limit":           map[string]any{"type": "integer", "default": 50},
				},
			},
			"annotations": map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "get_infrastructure",
			"description": "Get cloud account balances, AI credits, VPS monthly traffic & node resources, electricity stats, and domains.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			"annotations": map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "list_drafts",
			"description": "List staged entry drafts awaiting human review.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"status": map[string]any{"type": "string", "default": "pending"},
				},
			},
			"annotations": map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "create_draft_entry",
			"description": "Stage a subscription or bill draft for user review in Subscriptions -> Drafts (preferred safe write path).",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"name"},
				"properties": map[string]any{
					"action":            map[string]any{"type": "string", "enum": []string{"create_subscription", "create_subscription_and_bill", "add_bill", "update_subscription"}},
					"name":              map[string]any{"type": "string"},
					"category":          map[string]any{"type": "string"},
					"vendor":            map[string]any{"type": "string"},
					"currency":          map[string]any{"type": "string"},
					"amount":            map[string]any{"type": "number"},
					"paid_amount":       map[string]any{"type": "number"},
					"paid_date":         map[string]any{"type": "string"},
					"billing_cycle":     map[string]any{"type": "string"},
					"next_renewal_date": map[string]any{"type": "string"},
					"note":              map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "create_subscription",
			"description": "Create a new subscription directly in the user's ledger.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"name", "amount"},
				"properties": map[string]any{
					"name":              map[string]any{"type": "string"},
					"category":          map[string]any{"type": "string"},
					"vendor":            map[string]any{"type": "string"},
					"currency":          map[string]any{"type": "string"},
					"amount":            map[string]any{"type": "number"},
					"billing_cycle":     map[string]any{"type": "string"},
					"next_renewal_date": map[string]any{"type": "string"},
					"auto_renew":        map[string]any{"type": "boolean"},
					"traffic_quota_gb":  map[string]any{"type": "number"},
					"traffic_reset_day": map[string]any{"type": "integer"},
					"traffic_mode":      map[string]any{"type": "string"},
					"tags":              map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
		{
			"name":        "create_bill",
			"description": "Record a confirmed payment bill in the user's ledger.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"title", "paid_amount"},
				"properties": map[string]any{
					"subscription_id": map[string]any{"type": "string"},
					"title":           map[string]any{"type": "string"},
					"vendor":          map[string]any{"type": "string"},
					"category":        map[string]any{"type": "string"},
					"currency":        map[string]any{"type": "string"},
					"paid_amount":     map[string]any{"type": "number"},
					"list_amount":     map[string]any{"type": "number"},
					"discount_amount": map[string]any{"type": "number"},
					"paid_date":       map[string]any{"type": "string"},
					"promo_note":      map[string]any{"type": "string"},
					"usage_kwh":       map[string]any{"type": "number"},
				},
			},
		},
		{
			"name":        "update_subscription",
			"description": "Update fields on an existing subscription by id.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id":                map[string]any{"type": "string"},
					"name":              map[string]any{"type": "string"},
					"vendor":            map[string]any{"type": "string"},
					"status":            map[string]any{"type": "string", "enum": []string{"active", "paused", "retired"}},
					"amount":            map[string]any{"type": "number"},
					"currency":          map[string]any{"type": "string"},
					"billing_cycle":     map[string]any{"type": "string"},
					"next_renewal_date": map[string]any{"type": "string"},
					"auto_renew":        map[string]any{"type": "boolean"},
					"tags":              map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
	}
}

func (s *Server) callMCPTool(ctx context.Context, uid, name string, rawArgs json.RawMessage) (any, error) {
	now := time.Now().UTC()
	displayCur := s.GetDisplayCurrency(ctx, uid)
	acctCur := s.GetAccountingCurrency(ctx, uid)

	switch name {
	case "get_overview":
		fixed, cloud, elec, oneOff := s.computeBreakdownIn(ctx, uid, displayCur)
		budget := s.GetMonthlyBudget(ctx, uid)
		est := s.ResolveElectricityEstimateIn(ctx, uid, displayCur)
		elecAnnual := s.EstimateAnnualElectricityCostIn(ctx, uid, est, displayCur)
		return map[string]any{
			"display_currency":        displayCur,
			"accounting_currency":     acctCur,
			"total_monthly":           round2(fixed + cloud + elec + oneOff),
			"fixed_monthly":           round2(fixed),
			"one_off_monthly":         round2(oneOff),
			"cloud_mtd":               round2(cloud),
			"electricity_30d":         round2(elec),
			"electricity_annual":      round2(elecAnnual),
			"fixed_plus_power_annual": round2(fixed*12 + elecAnnual),
			"electricity_kwh_30d":     round2(est.KWh),
			"electricity_source":      est.Source,
			"monthly_budget":          round2(budget),
		}, nil

	case "list_subscriptions":
		var args struct {
			Category string `json:"category"`
			Status   string `json:"status"`
		}
		if len(rawArgs) > 0 && strings.TrimSpace(string(rawArgs)) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return nil, fmt.Errorf("invalid arguments: %w", err)
			}
		}
		subs, err := s.Store.ListSubscriptions(ctx, uid)
		if err != nil {
			return nil, err
		}
		out := make([]db.Subscription, 0, len(subs))
		for _, sub := range subs {
			if args.Category != "" && !strings.EqualFold(sub.Category, args.Category) {
				continue
			}
			if args.Status != "" && !strings.EqualFold(sub.Status, args.Status) {
				continue
			}
			out = append(out, sub)
		}
		return map[string]any{"items": out, "count": len(out)}, nil

	case "list_upcoming_renewals":
		var args struct {
			Days int `json:"days"`
		}
		if len(rawArgs) > 0 && strings.TrimSpace(string(rawArgs)) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return nil, fmt.Errorf("invalid arguments: %w", err)
			}
		}
		if args.Days <= 0 {
			args.Days = 30
		} else if args.Days > 3650 {
			args.Days = 3650
		}
		subs, _ := s.Store.ListSubscriptions(ctx, uid)
		doms, _ := s.Store.ListDomainRecords(ctx, uid)
		seen := map[string]bool{}
		var items []map[string]any
		for _, sub := range subs {
			if strings.EqualFold(sub.Category, "domain") {
				seen[strings.ToLower(strings.TrimSpace(sub.LinkedEntity))] = true
				seen[strings.ToLower(strings.TrimSpace(sub.Name))] = true
			}
			if sub.Status != "active" {
				continue
			}
			if d, ok := renewal.DaysUntil(sub.NextRenewalDate, now); ok && d >= -3 && d <= args.Days {
				items = append(items, map[string]any{
					"kind": "subscription", "id": sub.ID, "name": sub.Name, "category": sub.Category,
					"vendor": sub.Vendor, "date": sub.NextRenewalDate, "days_until": d,
					"amount": sub.Amount, "currency": sub.Currency, "auto_renew": sub.AutoRenew,
				})
			}
		}
		for _, dom := range doms {
			if seen[strings.ToLower(strings.TrimSpace(dom.Domain))] {
				continue
			}
			if d, ok := renewal.DaysUntil(dom.ExpiresAt, now); ok && d >= -3 && d <= args.Days {
				items = append(items, map[string]any{
					"kind": "domain", "id": dom.ID, "name": dom.Domain, "category": "domain",
					"vendor": dom.Registrar, "date": dom.ExpiresAt, "days_until": d, "auto_renew": dom.AutoRenew,
				})
			}
		}
		return map[string]any{"items": items, "count": len(items), "days": args.Days}, nil

	case "list_bills":
		var args struct {
			SubscriptionID string `json:"subscription_id"`
			Category       string `json:"category"`
			Limit          int    `json:"limit"`
		}
		if len(rawArgs) > 0 && strings.TrimSpace(string(rawArgs)) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return nil, fmt.Errorf("invalid arguments: %w", err)
			}
		}
		if args.Limit <= 0 || args.Limit > 200 {
			args.Limit = 50
		}
		bills, err := s.Store.ListBills(ctx, uid, args.SubscriptionID)
		if err != nil {
			return nil, err
		}
		out := make([]db.Bill, 0, minInt(len(bills), args.Limit))
		for _, b := range bills {
			if args.Category != "" && !strings.EqualFold(b.Category, args.Category) {
				continue
			}
			out = append(out, b)
			if len(out) >= args.Limit {
				break
			}
		}
		return map[string]any{"items": out, "count": len(out)}, nil

	case "get_infrastructure":
		sourceNames := s.sourceNameMap(ctx, uid)
		allBills, _ := s.Store.ListBills(ctx, uid, "")
		subs, _ := s.Store.ListSubscriptions(ctx, uid)
		activeBills := renewal.ResolveActiveBillsListBySub(subs, allBills, now)
		clouds, _, _ := s.buildInsightCloudItems(ctx, uid, displayCur, subs, activeBills, sourceNames)
		ais := s.buildInsightAIItems(ctx, uid, displayCur, sourceNames)
		elec, _ := s.buildInsightPowerSummary(ctx, uid, now, displayCur, allBills)
		vps, _ := s.buildVPSTrafficViews(ctx, uid, now)
		doms, _ := s.Store.ListDomainRecords(ctx, uid)
		return map[string]any{
			"display_currency": displayCur,
			"cloud_accounts":   clouds,
			"ai_accounts":      ais,
			"vps_traffic":      vps,
			"electricity":      elec,
			"domains":          doms,
		}, nil

	case "list_drafts":
		var args struct {
			Status string `json:"status"`
		}
		if len(rawArgs) > 0 && strings.TrimSpace(string(rawArgs)) != "null" {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return nil, fmt.Errorf("invalid arguments: %w", err)
			}
		}
		st := args.Status
		if st == "" {
			st = "pending"
		}
		if st == "all" {
			st = ""
		}
		items, err := s.Store.ListEntryDrafts(ctx, uid, st)
		if err != nil {
			return nil, err
		}
		return map[string]any{"items": items, "count": len(items)}, nil

	case "create_draft_entry":
		var args struct {
			llm.ParsedSubscription
			Note string `json:"note"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if strings.TrimSpace(args.Name) == "" {
			return nil, fmt.Errorf("name is required")
		}
		dr, err := s.stageDraftFromParsed(ctx, uid, "mcp", args.ParsedSubscription, args.Note)
		if err != nil {
			return nil, err
		}
		return dr, nil

	case "create_subscription":
		var args llm.ParsedSubscription
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		args.Action = "create_subscription"
		res, err := s.executeParsedEntry(ctx, uid, args)
		if err != nil {
			return nil, err
		}
		s.RollupCurrentMonth(ctx, uid)
		return res, nil

	case "create_bill":
		var args struct {
			SubscriptionID string  `json:"subscription_id"`
			Title          string  `json:"title"`
			Vendor         string  `json:"vendor"`
			Category       string  `json:"category"`
			Currency       string  `json:"currency"`
			PaidAmount     float64 `json:"paid_amount"`
			ListAmount     float64 `json:"list_amount"`
			DiscountAmount float64 `json:"discount_amount"`
			PaidDate       string  `json:"paid_date"`
			PromoNote      string  `json:"promo_note"`
			UsageKWh       float64 `json:"usage_kwh"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if strings.TrimSpace(args.Title) == "" {
			return nil, fmt.Errorf("title is required")
		}
		p := llm.ParsedSubscription{
			Action:                "add_bill",
			MatchedSubscriptionID: args.SubscriptionID,
			Name:                  args.Title,
			Vendor:                args.Vendor,
			Category:              args.Category,
			Currency:              args.Currency,
			Amount:                args.PaidAmount,
			PaidAmount:            args.PaidAmount,
			ListAmount:            args.ListAmount,
			DiscountAmount:        args.DiscountAmount,
			PaidDate:              args.PaidDate,
			PromoNote:             args.PromoNote,
			UsageKWh:              args.UsageKWh,
		}
		res, err := s.executeParsedEntry(ctx, uid, p)
		if err != nil {
			return nil, err
		}
		s.RollupCurrentMonth(ctx, uid)
		return res, nil

	case "update_subscription":
		var args struct {
			ID string `json:"id"`
			llm.SubMutationPatch
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if strings.TrimSpace(args.ID) == "" {
			return nil, fmt.Errorf("id is required")
		}
		res, err := s.executeProposedAction(ctx, uid, llm.ProposedAction{
			Type:      "update_subscription",
			TargetID:  args.ID,
			UpdateSub: &args.SubMutationPatch,
		})
		if err != nil {
			return nil, err
		}
		s.RollupCurrentMonth(ctx, uid)
		return res, nil

	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if auth.AuthViaFromContext(r.Context()) != "api_token" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="mcp"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "personal API token required"})
		return
	}
	u := auth.UserFromContext(r.Context())
	if u == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="mcp"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	switch r.Method {
	case http.MethodPost:
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		w.Header().Set("Allow", "POST, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req jsonRPCReq
	if err := readJSONLimit(w, r, &req, 1<<20); err != nil {
		writeRPCError(w, nil, -32700, "Parse error")
		return
	}
	switch req.Method {
	case "initialize":
		writeRPCResult(w, req.ID, map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "redteabill", "version": buildinfo.Current().Version},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "ping":
		writeRPCResult(w, req.ID, map[string]any{})
	case "tools/list":
		writeRPCResult(w, req.ID, map[string]any{"tools": mcpToolDefinitions()})
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
			writeRPCError(w, req.ID, -32602, "Invalid params")
			return
		}
		out, err := s.callMCPTool(r.Context(), u.ID, params.Name, params.Arguments)
		if err != nil {
			writeRPCResult(w, req.ID, map[string]any{
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
				"isError": true,
			})
			return
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		writeRPCResult(w, req.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(b)}},
			"isError": false,
		})
	default:
		writeRPCError(w, req.ID, -32601, "Method not found: "+req.Method)
	}
}
