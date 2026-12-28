package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/db"
)

// FieldSchema describes a config or secret field for the dynamic Web UI wizard.
type FieldSchema struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	LabelZh     string   `json:"label_zh"`
	Type        string   `json:"type"` // text | password | textarea | select | bool | number
	Required    bool     `json:"required"`
	Secret      bool     `json:"secret"`
	Placeholder string   `json:"placeholder,omitempty"`
	Default     any      `json:"default,omitempty"`
	Options     []Option `json:"options,omitempty"`
	Help        string   `json:"help,omitempty"`
	HelpZh      string   `json:"help_zh,omitempty"`
	Section     string   `json:"section,omitempty"`    // "auth" | "options" | "advanced"
	DependsOn   string   `json:"depends_on,omitempty"` // parent field key; visible only when parent is truthy / >0
	FullWidth   bool     `json:"full_width,omitempty"` // span full width in 2-col form grid
}

type Option struct {
	Value   string `json:"value"`
	Label   string `json:"label"`
	LabelZh string `json:"label_zh"`
}

// LLMPreset describes Smart Entry LLM reuse defaults for an AI data source provider.
type LLMPreset struct {
	Protocol        string `json:"protocol,omitempty"`         // "openai" | "gemini"
	BaseURL         string `json:"base_url,omitempty"`
	DefaultModel    string `json:"default_model,omitempty"`
	SupportsVision  bool   `json:"supports_vision,omitempty"`
	KeyIncompatible bool   `json:"key_incompatible,omitempty"` // true for OpenAI org admin billing key != chat key
}

// ProviderCapabilities declares structured provider capabilities as the single source of truth
// for both backend sync logic and the Web UI.
type ProviderCapabilities struct {
	HasBalance            bool       `json:"has_balance,omitempty"`
	HasTraffic            bool       `json:"has_traffic,omitempty"`
	SupportsDomains       bool       `json:"supports_domains,omitempty"`
	DomainAutoRenew       bool       `json:"domain_auto_renew,omitempty"`
	DefaultDomainCurrency string     `json:"default_domain_currency,omitempty"`
	MTDDedupsSyncedSubs   bool       `json:"mtd_dedups_synced_subs,omitempty"`
	IsMultiVendorPanel    bool       `json:"is_multi_vendor_panel,omitempty"`
	LLMPreset             *LLMPreset `json:"llm_preset,omitempty"`
}

// ProviderMeta exposes metadata so the frontend renders the "+ Connect" wizard dynamically.
type ProviderMeta struct {
	Provider      string               `json:"provider"`
	DisplayName   string               `json:"display_name"`
	DisplayNameZh string               `json:"display_name_zh,omitempty"`
	Category      string               `json:"category"` // cloud | vps_panel | registrar | rdap | ai
	Description   string               `json:"description"`
	DescZh        string               `json:"description_zh"`
	Capabilities  ProviderCapabilities `json:"capabilities,omitempty"`
	Fields        []FieldSchema        `json:"fields"`
}

// CloudResult carries normalized billing & balance data for any cloud provider.
type CloudResult struct {
	Balance            float64               `json:"balance"`
	CashBalance        float64               `json:"cash_balance,omitempty"`
	CreditBalance      float64               `json:"credit_balance,omitempty"`
	CreditsApplied     float64               `json:"credits_applied,omitempty"`
	MTDSpend           float64               `json:"mtd_spend"`
	Currency           string                `json:"currency"`
	Services           []db.CloudServiceCost `json:"services,omitempty"`
	TrafficRemainingGB float64               `json:"traffic_remaining_gb,omitempty"`
	TrafficTotalGB     float64               `json:"traffic_total_gb,omitempty"`
	Extra              map[string]any        `json:"extra,omitempty"`
}

// SyncedSubscription carries a recurring resource or plan auto-synced from a cloud provider.
type SyncedSubscription struct {
	ExternalKey     string  `json:"external_key"`
	Name            string  `json:"name"`
	Category        string  `json:"category"`
	Vendor          string  `json:"vendor"`
	Currency        string  `json:"currency"`
	Amount          float64 `json:"amount"`
	BillingCycle    string  `json:"billing_cycle"`
	NextRenewalDate string  `json:"next_renewal_date"`
	AutoRenew       bool    `json:"auto_renew"`
	LinkedEntity    string  `json:"linked_entity,omitempty"`
	TrafficQuotaGB  float64 `json:"traffic_quota_gb,omitempty"`
	TrafficResetDay int     `json:"traffic_reset_day,omitempty"`
	Notes           string  `json:"notes,omitempty"`
}

// TrafficQuotaItem carries per-server monthly traffic usage & quota from a VPS control panel.
type TrafficQuotaItem struct {
	ServerID    string  `json:"server_id"`
	ServerName  string  `json:"server_name"`
	Hostname    string  `json:"hostname,omitempty"`
	UsedGB      float64 `json:"used_gb"`
	QuotaGB     float64 `json:"quota_gb"` // 0 means unlimited
	TrafficMode string  `json:"traffic_mode,omitempty"` // both | tx | rx | max | ""
	PeriodStart string  `json:"period_start,omitempty"`
	PeriodEnd   string  `json:"period_end,omitempty"`
}

// DomainItem carries registrar or RDAP domain expiry & renewal status.
type DomainItem struct {
	Domain          string   `json:"domain"`
	Registrar       string   `json:"registrar"`
	ExpiresAt       string   `json:"expires_at"`
	AutoRenew       bool     `json:"auto_renew"`
	Status          []string `json:"status,omitempty"`
	RenewalPrice    float64  `json:"renewal_price,omitempty"`
	RenewalCurrency string   `json:"renewal_currency,omitempty"`
}

// AICreditResult carries normalized AI platform balance/usage.
type AICreditResult struct {
	RemainingBalance float64        `json:"remaining_balance"`
	TotalUsage       float64        `json:"total_usage"`
	Currency         string         `json:"currency"`
	Extra            map[string]any `json:"extra,omitempty"`
}

// CollectResult is the unified output of any modular collector.
type CollectResult struct {
	Category           string               `json:"category"`
	Summary            string               `json:"summary"`
	Cloud              *CloudResult         `json:"cloud,omitempty"`
	Domains            []DomainItem         `json:"domains,omitempty"`
	Subscriptions      []SyncedSubscription `json:"subscriptions,omitempty"`
	Traffic            []TrafficQuotaItem   `json:"traffic,omitempty"`
	SkipTrafficReplace bool                 `json:"-"`
	AI                 *AICreditResult      `json:"ai,omitempty"`
	Warnings           []string             `json:"warnings,omitempty"`
}

// Collector defines the modular plugin interface.
type Collector interface {
	Meta() ProviderMeta
	Collect(ctx context.Context, cfg map[string]any, secrets map[string]string) (*CollectResult, error)
}

// Registry maps provider identifiers to their Collector implementations.
type Registry struct {
	mu         sync.RWMutex
	collectors map[string]Collector
	order      []string
}

func NewRegistry() *Registry {
	return &Registry{
		collectors: make(map[string]Collector),
	}
}

func (r *Registry) Register(c Collector) {
	r.mu.Lock()
	defer r.mu.Unlock()
	name := strings.ToLower(c.Meta().Provider)
	if _, exists := r.collectors[name]; !exists {
		r.order = append(r.order, name)
	}
	r.collectors[name] = c
}

func (r *Registry) Get(provider string) (Collector, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.collectors[strings.ToLower(strings.TrimSpace(provider))]
	return c, ok
}

func (r *Registry) ListMeta() []ProviderMeta {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ProviderMeta, 0, len(r.order))
	for _, k := range r.order {
		out = append(out, r.collectors[k].Meta())
	}
	return out
}

// Helper utilities for reading typed values from cfg/secrets maps.
func CfgString(cfg map[string]any, key, def string) string {
	if cfg == nil {
		return def
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return def
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "" {
		return def
	}
	return s
}

func CfgBool(cfg map[string]any, key string, def bool) bool {
	if cfg == nil {
		return def
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true") || x == "1" || strings.EqualFold(x, "yes")
	case float64:
		return x != 0
	default:
		return def
	}
}

func CfgFloat(cfg map[string]any, key string, def float64) float64 {
	if cfg == nil {
		return def
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f
		}
	}
	return def
}

func ParseJSONConfig(raw string) map[string]any {
	out := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// NormalizeVendor maps known provider, registrar, RDAP vCard, and localized display aliases
// to canonical lowercase provider slugs while preserving unknown custom vendor names verbatim (trimmed).
func NormalizeVendor(raw string) string {
	return db.NormalizeVendor(raw)
}

// IsSameVendor reports whether two vendor strings refer to the same canonical vendor (case-insensitive).
func IsSameVendor(a, b string) bool {
	return db.IsSameVendor(a, b)
}

// IsExpiredBeyondGrace reports whether raw represents a timestamp strictly older than
// now minus graceDays. Empty or unparseable timestamps return false.
func IsExpiredBeyondGrace(raw string, now time.Time, graceDays int) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	cutoff := now.UTC().AddDate(0, 0, -graceDays)
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Before(cutoff)
		}
	}
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t.UTC().Before(cutoff)
		}
	}
	return false
}

// IsTerminalInstanceStatus reports whether a cloud provider instance status indicates
// the resource has already been released, deleted, unsubscribed, closed, or isolated.
func IsTerminalInstanceStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "released", "deleted", "destroyed", "unsubscribed", "cancelled", "canceled", "closed", "terminated", "isolated":
		return true
	default:
		return false
	}
}

// Round2 rounds a float64 to 2 decimal places.
func Round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// Truncate trims s to at most n runes, appending "..." when truncated.
func Truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// RedactSecrets masks secrets of length >= 4 (raw and URL-escaped) with "***".
func RedactSecrets(msg string, secrets ...string) string {
	out := msg
	for _, s := range secrets {
		if len(s) < 4 {
			continue
		}
		out = strings.ReplaceAll(out, s, "***")
		out = strings.ReplaceAll(out, url.QueryEscape(s), "***")
	}
	return out
}
