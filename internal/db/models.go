package db

import "strings"

// User represents a local or SSO user.
type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	Email        string `json:"email"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
	AuthProvider string `json:"auth_provider"`
	Enabled      bool   `json:"enabled"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// APIToken represents a personal API token (hash never exposed).
type APIToken struct {
	ID          string `json:"id"`
	UserID      string `json:"user_id"`
	Name        string `json:"name"`
	TokenPrefix string `json:"token_prefix"`
	TokenHash   string `json:"-"`
	LastUsedAt  string `json:"last_used_at"`
	ExpiresAt   string `json:"expires_at"`
	RevokedAt   string `json:"revoked_at"`
	CreatedAt   string `json:"created_at"`
}

// Setting is a generic key-value configuration record.
type Setting struct {
	Key       string `json:"key"`
	ValueText string `json:"value_text"`
	IsSecret  bool   `json:"is_secret"`
	UpdatedAt string `json:"updated_at"`
}

// ExchangeRate stores currency conversion relative to USD.
type ExchangeRate struct {
	Currency       string   `json:"currency"`
	RateToUSD      float64  `json:"rate_to_usd"`
	ManualOverride *float64 `json:"manual_override,omitempty"`
	IsOverride     bool     `json:"is_override"`
	UpdatedAt      string   `json:"updated_at"`
}

// DataSource stores a configured cloud/CDN/registrar/AI connector.
type DataSource struct {
	ID                  string            `json:"id"`
	UserID              string            `json:"-"`
	Name                string            `json:"name"`
	Provider            string            `json:"provider"`
	Category            string            `json:"category"` // cloud | vps_panel | registrar | rdap | ai
	Enabled             bool              `json:"enabled"`
	SyncIntervalMinutes int               `json:"sync_interval_minutes"`
	ConfigJSON          string            `json:"config_json"`
	SecretsEnc          string            `json:"-"`
	MaskedSecrets       map[string]string `json:"masked_secrets,omitempty"`
	LastSyncAt          string            `json:"last_sync_at"`
	LastStatus          string            `json:"last_status"`
	LastError           string            `json:"last_error"`
	ConsecutiveFailures int               `json:"consecutive_failures"`
	CreatedAt           string            `json:"created_at"`
	UpdatedAt           string            `json:"updated_at"`
}

// CloudServiceCost holds a per-service MTD cost item.
type CloudServiceCost struct {
	Service  string  `json:"service"`
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

// CloudSnapshot stores one billing/balance sync snapshot for a cloud account.
type CloudSnapshot struct {
	ID                 string  `json:"id"`
	UserID             string  `json:"-"`
	SourceID           string  `json:"source_id"`
	Provider           string  `json:"provider"`
	AccountName        string  `json:"account_name"`
	Site               string  `json:"site,omitempty"`
	Balance            float64 `json:"balance"`
	CashBalance        float64 `json:"cash_balance"`
	CreditBalance      float64 `json:"credit_balance"`
	CreditsApplied     float64 `json:"credits_applied"`
	MTDSpend           float64 `json:"mtd_spend"`
	Currency           string  `json:"currency"`
	ServicesJSON       string  `json:"services_json"`
	TrafficRemainingGB float64 `json:"traffic_remaining_gb"`
	TrafficTotalGB     float64 `json:"traffic_total_gb"`
	ExtraJSON          string  `json:"extra_json"`
	SyncedAt           string  `json:"synced_at"`
}

// DomainRecord stores unified registrar & RDAP domain expiry records.
type DomainRecord struct {
	ID         string `json:"id"`
	UserID     string `json:"-"`
	SourceID   string `json:"source_id"`
	Domain     string `json:"domain"`
	Registrar  string `json:"registrar"`
	ExpiresAt  string `json:"expires_at"`
	AutoRenew  bool   `json:"auto_renew"`
	StatusJSON string `json:"status_json"`
	SourceType string `json:"source_type"` // cloudflare | spaceship | dynadot | sav | rdap
	SyncedAt   string `json:"synced_at"`
}

// AICreditSnapshot stores an AI API platform credit/balance snapshot.
type AICreditSnapshot struct {
	ID               string  `json:"id"`
	UserID           string  `json:"-"`
	SourceID         string  `json:"source_id"`
	Provider         string  `json:"provider"`
	AccountName      string  `json:"account_name"`
	RemainingBalance float64 `json:"remaining_balance"`
	TotalUsage       float64 `json:"total_usage"`
	Currency         string  `json:"currency"`
	ExtraJSON        string  `json:"extra_json"`
	SyncedAt         string  `json:"synced_at"`
}

// Subscription models a fixed/recurring/asset entry.
type Subscription struct {
	ID                string   `json:"id"`
	UserID            string   `json:"-"`
	Name              string   `json:"name"`
	Category          string   `json:"category"` // vps | domain | cloud_fixed | ai_member | telecom | saas | media | hardware | other
	Vendor            string   `json:"vendor"`
	BillingType       string   `json:"billing_type"` // fixed | usage | prepaid | metered
	Currency          string   `json:"currency"`
	Amount            float64  `json:"amount"`
	BillingCycle      string   `json:"billing_cycle"` // monthly | quarterly | semiannual | annual | biennial | triennial | custom
	CustomCycleMonths int      `json:"custom_cycle_months"`
	NextRenewalDate   string   `json:"next_renewal_date"` // YYYY-MM-DD
	AutoRenew         bool     `json:"auto_renew"`
	Status            string   `json:"status"` // active | paused | retired
	LinkedEntity      string   `json:"linked_entity"`
	PrometheusNode    string   `json:"prometheus_node"`
	TrafficQuotaGB    float64  `json:"traffic_quota_gb"`
	TrafficResetDay   int      `json:"traffic_reset_day"`
	TrafficMode       string   `json:"traffic_mode"` // both | tx | rx | max
	Tags              []string `json:"tags"`
	TagsJSON          string   `json:"-"`
	Notes             string   `json:"notes"`
	ExternalRef       string   `json:"external_ref,omitempty"`
	CreatedAt         string   `json:"created_at"`
	UpdatedAt         string   `json:"updated_at"`
}

// EffectivePrometheusNode returns the Prometheus {{node}} identifier for this subscription,
// preferring the dedicated PrometheusNode and falling back to LinkedEntity when unset.
func (s Subscription) EffectivePrometheusNode() string {
	if n := strings.TrimSpace(s.PrometheusNode); n != "" {
		return n
	}
	return strings.TrimSpace(s.LinkedEntity)
}

// Bill records an actual payment (subscription renewal or standalone one-off expense).
type Bill struct {
	ID             string  `json:"id"`
	UserID         string  `json:"-"`
	SubscriptionID string  `json:"subscription_id"`
	Title          string  `json:"title"`
	Vendor         string  `json:"vendor"`
	Category       string  `json:"category"`
	PaidDate       string  `json:"paid_date"`
	PeriodStart    string  `json:"period_start"`
	PeriodEnd      string  `json:"period_end"`
	ListAmount     float64 `json:"list_amount"`
	DiscountAmount float64 `json:"discount_amount"`
	PaidAmount     float64 `json:"paid_amount"`
	Currency       string  `json:"currency"`
	BaseAmount     float64 `json:"base_amount"`
	BaseCurrency   string  `json:"base_currency"`
	FXRate         float64 `json:"fx_rate"`
	FXSource       string  `json:"fx_source"` // auto | manual
	PromoNote      string  `json:"promo_note"`
	Notes          string  `json:"notes"`
	UsageKWh       float64 `json:"usage_kwh,omitempty"`
	CreatedAt      string  `json:"created_at"`
}

// VPSTrafficSnapshot stores Prometheus-collected node traffic vs quota.
type VPSTrafficSnapshot struct {
	ID             string  `json:"id"`
	UserID         string  `json:"-"`
	SubscriptionID string  `json:"subscription_id"`
	NodeName       string  `json:"node_name"`
	UsedGB         float64 `json:"used_gb"`
	QuotaGB        float64 `json:"quota_gb"`
	PercentUsed    float64 `json:"percent_used"`
	PeriodStart    string  `json:"period_start"`
	PeriodEnd      string  `json:"period_end"`
	SyncedAt       string  `json:"synced_at"`
}

// PanelTrafficSnapshot stores per-server traffic usage & quota synced from a VPS panel (VirtFusion/Virtualizor).
type PanelTrafficSnapshot struct {
	ID          string  `json:"id"`
	UserID      string  `json:"-"`
	SourceID    string  `json:"source_id"`
	Provider    string  `json:"provider"`
	AccountName string  `json:"account_name"`
	ServerID    string  `json:"server_id"`
	ServerName  string  `json:"server_name"`
	Hostname    string  `json:"hostname"`
	UsedGB      float64 `json:"used_gb"`
	QuotaGB     float64 `json:"quota_gb"`
	PercentUsed float64 `json:"percent_used"`
	TrafficMode string  `json:"traffic_mode"`
	PeriodStart string  `json:"period_start"`
	PeriodEnd   string  `json:"period_end"`
	SyncedAt    string  `json:"synced_at"`
}

// MonthlySpendHistory stores aggregated monthly spend for trend charts.
type MonthlySpendHistory struct {
	UserID            string  `json:"-"`
	Month             string  `json:"month"` // YYYY-MM
	Currency          string  `json:"currency"`
	FixedAmount       float64 `json:"fixed_amount"`
	CloudAmount       float64 `json:"cloud_amount"`
	ElectricityAmount float64 `json:"electricity_amount"`
	OneOffAmount      float64 `json:"one_off_amount"`
	TotalAmount       float64 `json:"total_amount"`
	UpdatedAt         string  `json:"updated_at"`
}

// NotificationChannel stores a Telegram/Webhook notification endpoint.
type NotificationChannel struct {
	ID             string            `json:"id"`
	UserID         string            `json:"-"`
	Name           string            `json:"name"`
	Type           string            `json:"type"` // telegram | webhook
	Enabled        bool              `json:"enabled"`
	ConfigJSON     string            `json:"config_json"`
	SecretsEnc     string            `json:"-"`
	MaskedSecrets  map[string]string `json:"masked_secrets,omitempty"`
	LastTestAt     string            `json:"last_test_at"`
	LastTestStatus string            `json:"last_test_status"`
	LastTestError  string            `json:"last_test_error"`
	CreatedAt      string            `json:"created_at"`
	UpdatedAt      string            `json:"updated_at"`
}

// AlertRule defines an alert rule toggle and JSON threshold config.
type AlertRule struct {
	ID            string `json:"id"`
	UserID        string `json:"-"`
	RuleType      string `json:"rule_type"`
	Enabled       bool   `json:"enabled"`
	ThresholdJSON string `json:"threshold_json"`
	UpdatedAt     string `json:"updated_at"`
}

// AlertLog records dispatched alerts with daily dedup keys.
type AlertLog struct {
	ID        string `json:"id"`
	UserID    string `json:"-"`
	RuleType  string `json:"rule_type"`
	EntityKey string `json:"entity_key"`
	DedupDate string `json:"dedup_date"`
	Severity  string `json:"severity"`
	Title     string `json:"title"`
	Message   string `json:"message"`
	ChannelID string `json:"channel_id"`
	Status    string `json:"status"` // sent | failed
	ErrorText string `json:"error_text"`
	CreatedAt string `json:"created_at"`
}

// EntryDraft stores a staged subscription/bill/update draft awaiting user review and apply.
type EntryDraft struct {
	ID          string `json:"id"`
	UserID      string `json:"-"`
	Source      string `json:"source"` // manual | smart_entry | import | ai_console | telegram | mcp
	Status      string `json:"status"` // pending | applied | discarded
	Title       string `json:"title"`
	Action      string `json:"action"` // create_subscription | create_subscription_and_bill | add_bill | update_subscription
	PayloadJSON string `json:"payload_json"`
	Note        string `json:"note"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// EmailInbox stores an IMAP mailbox configuration for automated billing email ingestion.
type EmailInbox struct {
	ID                  string `json:"id"`
	UserID              string `json:"-"`
	Name                string `json:"name"`
	Host                string `json:"host"`
	Port                int    `json:"port"`
	UseTLS              bool   `json:"use_tls"`
	StartTLS            bool   `json:"starttls"`
	Username            string `json:"username"`
	SecretsEnc          string `json:"-"`
	MaskedPassword      string `json:"masked_password,omitempty"`
	Folder              string `json:"folder"`
	SenderFilter        string `json:"sender_filter"`
	LookbackDays        int    `json:"lookback_days"`
	SyncIntervalMinutes int    `json:"sync_interval_minutes"`
	Enabled             bool   `json:"enabled"`
	LastUID             uint32 `json:"last_uid"`
	LastSyncAt          string `json:"last_sync_at"`
	LastStatus          string `json:"last_status"`
	LastError           string `json:"last_error"`
	CreatedAt           string `json:"created_at"`
	UpdatedAt           string `json:"updated_at"`
}

// EmailMessage stores a parsed billing email and its Notice -> Paid -> Confirmed merge state.
type EmailMessage struct {
	ID                    string  `json:"id"`
	UserID                string  `json:"-"`
	InboxID               string  `json:"inbox_id"`
	MessageID             string  `json:"message_id"`
	IMAPUID               uint32  `json:"imap_uid"`
	FromAddr              string  `json:"from_addr"`
	Subject               string  `json:"subject"`
	ReceivedAt            string  `json:"received_at"`
	Stage                 string  `json:"stage"`        // notice | paid | confirmed | irrelevant
	MergeStatus           string  `json:"merge_status"` // awaiting_payment | merged_into_paid | merged_from_notice | draft_created | merged_duplicate | enriched_existing | filtered | ignored
	InvoiceKey            string  `json:"invoice_key"`
	InvoiceNumber         string  `json:"invoice_number"`
	Vendor                string  `json:"vendor"`
	Amount                float64 `json:"amount"`
	Currency              string  `json:"currency"`
	DueDate               string  `json:"due_date"`
	PaidDate              string  `json:"paid_date"`
	MatchedSubscriptionID string  `json:"matched_subscription_id"`
	DraftID               string  `json:"draft_id"`
	NoticeNotified        bool    `json:"notice_notified"`
	Summary               string  `json:"summary"`
	RawExcerpt            string  `json:"raw_excerpt"`
	CreatedAt             string  `json:"created_at"`
	UpdatedAt             string  `json:"updated_at"`
}
