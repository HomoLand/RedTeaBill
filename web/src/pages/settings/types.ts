import type { ToastFn } from '../../components/FluentUI'
export type { ProviderMetaInfo, ProviderCapabilities, LLMPresetMeta } from '../../lib/providers'

export type NotifyFn = (
  text: string,
  variant?: 'info' | 'success' | 'warning' | 'error'
) => void

export interface GeneralSettings {
  base_currency: string
  display_currency?: string
  accounting_currency?: string
  monthly_budget: number
  monthly_budget_currency?: string
  monthly_budget_display?: number
  redtea_unit_price_cny?: number
  redtea_rate_to_usd?: number
  redtea_unit_price_base?: number
  redtea_unit_scale?: 'auto' | 'bottle'
}

export interface FXRateItem {
  currency: string
  rate_to_usd: number
  manual_override?: number | null
  is_override: boolean
}

export interface PrometheusSettings {
  enabled: boolean
  url: string
  auth_type: 'none' | 'basic' | 'bearer' | string
  username: string
  password: string
  bearer_token: string
  node_cpu_expr?: string
  node_mem_expr?: string
  node_disk_expr?: string
  node_cpu_cores_expr?: string
  node_mem_total_expr?: string
  node_disk_total_expr?: string
}

export interface PowerSourceSettings {
  mode: 'prometheus_fallback' | 'prometheus' | 'static' | 'manual' | string
  promql_expr: string
  ytd_promql_expr?: string
  static_watts: number
}

export interface TrafficSourceSettings {
  mode: 'provider_first' | 'prometheus_only' | 'provider_only' | string
  vps_tx_expr: string
  vps_rx_expr: string
}

export interface ElectricityTariffTier {
  up_to_kwh: number
  rate: number
}

export interface ElectricityTariff {
  mode: 'flat' | 'tiered' | string
  tier_cycle?: 'monthly' | 'annual' | string
  flat_rate: number
  tiers: ElectricityTariffTier[]
  currency?: string
  ytd_base_kwh?: number
  ytd_base_year?: number
  ytd_base_month?: number
}

export interface LLMInsightsScopes {
  subscriptions: boolean
  vps: boolean
  cloud: boolean
  ai: boolean
  electricity: boolean
}

export interface LLMSettings {
  enabled: boolean
  provider: 'openai' | 'gemini' | string
  base_url: string
  model: string
  api_key: string
  stream_enabled?: boolean
  supports_vision: boolean
  smart_entry_enabled?: boolean
  insights_enabled?: boolean
  insights_schedule?: 'manual' | 'daily' | 'weekly' | 'monthly' | string
  insights_lang?: 'zh' | 'en' | string
  insights_scopes?: LLMInsightsScopes
  digest_enabled?: boolean
  digest_schedule?: 'monthly' | 'weekly' | string
  digest_lang?: 'zh' | 'en' | string
  renewal_advice_enabled?: boolean
  promql_assist_enabled?: boolean
  qa_enabled?: boolean
  alert_attribution_enabled?: boolean
  telegram_bot_enabled?: boolean
  telegram_channel_id?: string
  telegram_allowed_chat_ids?: string
  offer_allowed_domains?: string
  source_id?: string
}

export interface TelegramChannelOption {
  id: string
  name: string
  type: string
  enabled: boolean
  config_json?: string
}

export interface AISourceOption {
  id: string
  name: string
  provider: string
  category?: string
  config_json?: string
  masked_secrets?: Record<string, string>
}

export interface SSOSettings {
  mode: 'disabled' | 'header' | 'oidc' | string
  auto_register?: boolean
  header_user?: string
  header_email?: string
  trusted_proxies?: string
  display_name?: string
  oidc_issuer?: string
  oidc_client_id?: string
  oidc_client_secret?: string
  oidc_redirect_url?: string
  oidc_scopes?: string
}

export interface UserItem {
  id: string
  username: string
  email: string
  role: 'admin' | 'user' | string
  auth_provider: 'local' | 'oidc' | 'sso_header' | string
  enabled: boolean
  has_password: boolean
  created_at: string
  updated_at: string
}

export interface MetricsAuthSettings {
  mode: 'none' | 'bearer' | string
  bearer_token?: string
}

export interface AuthSettings {
  sso: SSOSettings
  metrics: MetricsAuthSettings
}

export interface APITokenItem {
  id: string
  name: string
  token_prefix: string
  revoked_at?: string | null
  created_at?: string
}

export interface EmailInboxItem {
  id: string
  name: string
  host: string
  port: number
  use_tls: boolean
  starttls: boolean
  username: string
  masked_password?: string
  folder: string
  sender_filter: string
  lookback_days: number
  sync_interval_minutes: number
  enabled: boolean
  last_uid: number
  last_sync_at: string
  last_status: string
  last_error: string
  created_at: string
  updated_at: string
}

export interface EmailMessageItem {
  id: string
  inbox_id: string
  message_id: string
  imap_uid: number
  from_addr: string
  subject: string
  received_at: string
  stage: 'notice' | 'paid' | 'confirmed' | 'irrelevant' | string
  merge_status: string
  invoice_key: string
  invoice_number: string
  vendor: string
  amount: number
  currency: string
  due_date: string
  paid_date: string
  matched_subscription_id: string
  draft_id: string
  notice_notified: boolean
  summary: string
  raw_excerpt: string
  created_at: string
}
