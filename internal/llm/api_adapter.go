package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
)

// APIAdaptRequest provides a sample JSON response and/or OpenAPI schema for custom_ai adaptation.
type APIAdaptRequest struct {
	EndpointURL   string `json:"endpoint_url,omitempty"`
	SampleJSON    string `json:"sample_json,omitempty"`
	OpenAPISchema string `json:"openapi_schema,omitempty"`
	Hint          string `json:"hint,omitempty"`
	Lang          string `json:"lang,omitempty"`
}

// APIAdaptResult carries inferred custom_ai collector configuration fields.
type APIAdaptResult struct {
	EndpointURL  string   `json:"endpoint_url,omitempty"`
	AuthHeader   string   `json:"auth_header"`
	AuthPrefix   string   `json:"auth_prefix"`
	BalancePath  string   `json:"balance_path"`
	UsagePath    string   `json:"usage_path,omitempty"`
	Currency     string   `json:"currency"`
	ScaleDivisor float64  `json:"scale_divisor"`
	UsageOnly    bool     `json:"usage_only"`
	Explanation  string   `json:"explanation"`
	Warnings     []string `json:"warnings,omitempty"`
	Model        string   `json:"model"`
}

var apiAdaptSchemaKeys = []string{"balance_path", "usage_path", "auth_header", "scale_divisor"}

const (
	maxAdaptSampleBytes = 64 * 1024
	maxAdaptSchemaBytes = 128 * 1024
)

// AdaptCustomAPI infers custom_ai balance/usage dot-paths, auth headers, currency, and quota scale divisor
// from a sample JSON payload and/or OpenAPI 3.x / Swagger 2.0 schema (JSON or YAML).
func AdaptCustomAPI(ctx context.Context, client *http.Client, cfg Config, req APIAdaptRequest) (*APIAdaptResult, error) {
	if !cfg.IsReady() {
		return nil, fmt.Errorf("AI assistant is not configured; enable it in Settings -> AI Assistant")
	}
	sample := strings.TrimSpace(req.SampleJSON)
	schema := strings.TrimSpace(req.OpenAPISchema)
	if sample == "" && schema == "" {
		return nil, fmt.Errorf("sample_json or openapi_schema is required")
	}
	if len(sample) > maxAdaptSampleBytes {
		return nil, fmt.Errorf("sample_json exceeds 64 KB limit")
	}
	if len(schema) > maxAdaptSchemaBytes {
		return nil, fmt.Errorf("openapi_schema exceeds 128 KB limit")
	}
	hint := strings.TrimSpace(req.Hint)
	if len([]rune(hint)) > 1000 {
		hint = string([]rune(hint)[:1000])
	}

	langDirective := "Write explanation and warnings in concise English."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Lang)), "zh") {
		langDirective = "请使用简洁的中文撰写 explanation 和 warnings。"
	}

	sysPrompt := "You are an API integration expert helping configure RedTeaBill's custom_ai balance/usage collector.\n" +
		"Given an optional endpoint_url, sample JSON response, and/or OpenAPI/Swagger schema (JSON or YAML), infer the exact collector settings:\n" +
		"- endpoint_url: full HTTP(S) GET URL for balance or usage (combine OpenAPI server URL + best path if endpoint_url is empty; keep provided endpoint_url if given).\n" +
		"- auth_header: HTTP header name for the API key (default \"Authorization\").\n" +
		"- auth_prefix: prefix before the API key (e.g. \"Bearer \" including trailing space, or \"\" if raw key).\n" +
		"- balance_path: dot-separated JSON path to remaining balance/credits numeric value (e.g. \"data.balance\", \"data.remain_quota\", \"total_available\"). Empty string if usage-only.\n" +
		"- usage_path: dot-separated JSON path to cumulative/used amount numeric value (e.g. \"data.used_quota\", \"data.total_usage\"), or \"\" if absent.\n" +
		"- scale_divisor: numeric divisor applied to BOTH balance_path and usage_path to convert raw units to currency (default 1; e.g. OneAPI/NewAPI quota uses 500000; cents uses 100).\n" +
		"- currency: ISO 4217 uppercase code (default \"USD\").\n" +
		"- usage_only: true ONLY if the API exposes usage/spend with no remaining balance.\n" +
		"Strict rules:\n" +
		"- Never invent JSON keys not present in the provided sample or schema.\n" +
		"- Do not include any array index syntax unless impossible; prefer direct object dot-paths.\n" +
		"- " + langDirective + "\n" +
		"- Wrap your final answer in a single " + jsonFence + "json ... " + jsonFence + " block matching:\n" +
		`{"endpoint_url":"","auth_header":"Authorization","auth_prefix":"Bearer ","balance_path":"data.balance","usage_path":"","currency":"USD","scale_divisor":1,"usage_only":false,"explanation":"...","warnings":[]}`

	payloadIn, _ := json.Marshal(map[string]string{
		"endpoint_url":   strings.TrimSpace(req.EndpointURL),
		"sample_json":    sample,
		"openapi_schema": schema,
		"hint":           hint,
	})

	rawText, err := completeText(ctx, client, cfg, sysPrompt, string(payloadIn), nil)
	if err != nil {
		return nil, err
	}
	payload, err := extractJSONPayloadWithKeys(rawText, apiAdaptSchemaKeys)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		EndpointURL  string   `json:"endpoint_url"`
		AuthHeader   string   `json:"auth_header"`
		AuthPrefix   *string  `json:"auth_prefix"`
		BalancePath  string   `json:"balance_path"`
		UsagePath    string   `json:"usage_path"`
		Currency     string   `json:"currency"`
		ScaleDivisor float64  `json:"scale_divisor"`
		UsageOnly    bool     `json:"usage_only"`
		Explanation  string   `json:"explanation"`
		Warnings     []string `json:"warnings"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("decode API adapter response: %w", err)
	}

	authHdr := strings.TrimSpace(parsed.AuthHeader)
	if authHdr == "" || strings.ContainsAny(authHdr, "\r\n: \t") {
		authHdr = "Authorization"
	}
	authPrefix := ""
	if parsed.AuthPrefix != nil {
		authPrefix = strings.ReplaceAll(strings.ReplaceAll(*parsed.AuthPrefix, "\r", ""), "\n", "")
	} else if strings.EqualFold(authHdr, "Authorization") {
		authPrefix = "Bearer "
	}

	balPath := strings.TrimSpace(parsed.BalancePath)
	usagePath := strings.TrimSpace(parsed.UsagePath)
	usageOnly := parsed.UsageOnly
	if balPath == "" && usagePath != "" {
		usageOnly = true
	}

	divisor := parsed.ScaleDivisor
	if math.IsNaN(divisor) || math.IsInf(divisor, 0) || divisor <= 0 {
		divisor = 1
	}

	cur := strings.ToUpper(strings.TrimSpace(parsed.Currency))
	if len(cur) < 3 || len(cur) > 6 {
		cur = "USD"
	}

	var warnings []string
	for _, w := range parsed.Warnings {
		if t := strings.TrimSpace(w); t != "" && len(warnings) < 6 {
			warnings = append(warnings, t)
		}
	}

	endpoint := strings.TrimSpace(parsed.EndpointURL)
	if endpoint != "" {
		if err := validateHTTPURL(endpoint); err != nil {
			endpoint = ""
			warnings = append(warnings, "inferred endpoint_url was invalid and ignored")
		}
	}
	if endpoint == "" {
		endpoint = strings.TrimSpace(req.EndpointURL)
	}

	return &APIAdaptResult{
		EndpointURL:  endpoint,
		AuthHeader:   authHdr,
		AuthPrefix:   authPrefix,
		BalancePath:  balPath,
		UsagePath:    usagePath,
		Currency:     cur,
		ScaleDivisor: divisor,
		UsageOnly:    usageOnly,
		Explanation:  strings.TrimSpace(parsed.Explanation),
		Warnings:     warnings,
		Model:        effectiveModelName(cfg),
	}, nil
}
