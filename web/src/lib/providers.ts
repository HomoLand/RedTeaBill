import { translate, type Lang } from '../i18n'

export interface LLMPresetMeta {
  protocol?: string
  base_url?: string
  default_model?: string
  supports_vision?: boolean
  key_incompatible?: boolean
}

export interface ProviderCapabilities {
  has_balance?: boolean
  has_traffic?: boolean
  supports_domains?: boolean
  domain_auto_renew?: boolean
  default_domain_currency?: string
  mtd_dedups_synced_subs?: boolean
  is_multi_vendor_panel?: boolean
  llm_preset?: LLMPresetMeta
}

export interface ProviderMetaInfo {
  provider: string
  display_name: string
  display_name_zh?: string
  category: string
  description: string
  description_zh: string
  capabilities?: ProviderCapabilities
  fields?: any[]
}

export type BadgeColor =
  | 'brand'
  | 'success'
  | 'warning'
  | 'danger'
  | 'neutral'
  | 'violet'
  | 'info'

const VENDOR_I18N_KEY: Record<string, string> = {
  aliyun: 'vendor.aliyun',
  tencent: 'vendor.tencent',
  huawei: 'vendor.huawei',
  ctyun: 'vendor.ctyun',
  aws: 'vendor.aws',
  gcp: 'vendor.gcp',
  azure: 'vendor.azure',
  cloudflare: 'vendor.cloudflare',
  digitalocean: 'vendor.digitalocean',
  vultr: 'vendor.vultr',
  linode: 'vendor.linode',
  hetzner: 'vendor.hetzner',
  virtfusion: 'vendor.virtfusion',
  virtualizor: 'vendor.virtualizor',
  spaceship: 'vendor.spaceship',
  dynadot: 'vendor.dynadot',
  sav: 'vendor.sav',
  rdap: 'vendor.rdap',
  openai: 'vendor.openai',
  openrouter: 'vendor.openrouter',
  deepseek: 'vendor.deepseek',
  siliconflow: 'vendor.siliconflow',
  moonshot: 'vendor.moonshot',
  custom_ai: 'vendor.custom_ai',
  prometheus: 'vendor.prometheus',
  homelab_power: 'vendor.homelabPower',
}

const FALLBACK_POSTPAID_CLOUDS = new Set([
  'aws',
  'gcp',
  'azure',
  'hetzner',
  'cloudflare',
  'ctyun',
])

const FALLBACK_MULTI_VENDOR_PANELS = new Set(['virtfusion', 'virtualizor'])

const CORPORATE_SUFFIXES = [
  ', inc',
  ' inc',
  ', llc',
  ' llc',
  ', ltd',
  ' ltd',
  ' limited',
  ' co., ltd',
  ' pte. ltd',
  ' gmbh',
  ' computing',
  ' (china)',
  ' registrar',
]

let cachedAliases: Record<string, string> | null = null

function getExactAliases(): Record<string, string> {
  if (cachedAliases) return cachedAliases
  cachedAliases = {
    // Cloud & VPS panels (exact 1:1 parity with internal/db/vendor.go)
    aliyun: 'aliyun',
    alibaba: 'aliyun',
    'alibaba cloud': 'aliyun',
    'alibaba cloud inc': 'aliyun',
    'alibaba cloud inc.': 'aliyun',
    hichina: 'aliyun',
    '\u4e07\u7f51': 'aliyun',
    [translate('zh', 'vendor.aliyun').toLowerCase()]: 'aliyun',

    tencent: 'tencent',
    'tencent cloud': 'tencent',
    dnspod: 'tencent',
    [translate('zh', 'vendor.tencent').toLowerCase()]: 'tencent',

    huawei: 'huawei',
    'huawei cloud': 'huawei',
    [translate('zh', 'vendor.huawei').toLowerCase()]: 'huawei',

    ctyun: 'ctyun',
    'china telecom cloud': 'ctyun',
    [translate('zh', 'vendor.ctyun').toLowerCase()]: 'ctyun',

    aws: 'aws',
    'aws china': 'aws',
    'aws cn': 'aws',
    awscn: 'aws',
    'aws \u4e2d\u56fd': 'aws',
    amazon: 'aws',
    'amazon web services': 'aws',
    'amazon registrar': 'aws',
    'aws route 53': 'aws',
    'route 53': 'aws',
    route53: 'aws',

    gcp: 'gcp',
    'google cloud': 'gcp',
    'google cloud platform': 'gcp',

    azure: 'azure',
    'azure china': 'azure',
    'azure \u4e16\u7eaa\u4e92\u8054': 'azure',
    '\u4e16\u7eaa\u4e92\u8054': 'azure',
    '21vianet': 'azure',
    'microsoft azure': 'azure',

    cloudflare: 'cloudflare',
    'cloudflare registrar': 'cloudflare',

    digitalocean: 'digitalocean',
    'digital ocean': 'digitalocean',
    vultr: 'vultr',

    linode: 'linode',
    'akamai / linode': 'linode',
    'linode / akamai': 'linode',

    hetzner: 'hetzner',
    'hetzner cloud': 'hetzner',
    'hetzner online': 'hetzner',

    virtfusion: 'virtfusion',
    virtualizor: 'virtualizor',

    // Registrars
    spaceship: 'spaceship',
    dynadot: 'dynadot',
    sav: 'sav',
    'sav.com': 'sav',
    rdap: 'rdap',

    // AI platforms
    openai: 'openai',
    openrouter: 'openrouter',
    deepseek: 'deepseek',
    siliconflow: 'siliconflow',
    [translate('zh', 'vendor.siliconflow').toLowerCase()]: 'siliconflow',
    moonshot: 'moonshot',
    'moonshot / kimi': 'moonshot',
    kimi: 'moonshot',
    custom_ai: 'custom_ai',

    // Internal synthetic vendor & UI badge-only telemetry source
    'homelab power': 'homelab_power',
    homelab_power: 'homelab_power',
    [translate('zh', 'vendor.homelabPower').toLowerCase()]: 'homelab_power',
    prometheus: 'prometheus',
  }
  return cachedAliases
}

/**
 * Mirrors backend `db.NormalizeVendor` (`internal/db/vendor.go`) so canonical provider/registrar slugs
 * and known RDAP/localized aliases collapse to one key while custom vendors remain verbatim (trimmed).
 */
export function normalizeVendorKey(raw?: string | null): string {
  const trimmed = String(raw || '').trim()
  if (!trimmed) return ''
  const lower = trimmed.toLowerCase()
  const aliases = getExactAliases()

  const exact = aliases[lower]
  if (exact) return exact

  // Strip common corporate / registrar suffixes for RDAP & LLM alias matching.
  let cleaned = lower.replace(/\.+$/, '')
  for (const suffix of CORPORATE_SUFFIXES) {
    if (cleaned.endsWith(suffix)) {
      cleaned = cleaned.slice(0, -suffix.length).trim()
    }
  }
  const cleanedMatch = aliases[cleaned]
  if (cleanedMatch) return cleanedMatch

  // Conservative prefix checks (never match arbitrary substrings like "saving" -> "sav").
  const zhAliyun = translate('zh', 'vendor.aliyun').toLowerCase()
  const zhTencent = translate('zh', 'vendor.tencent').toLowerCase()
  const zhHuawei = translate('zh', 'vendor.huawei').toLowerCase()
  const zhCtyun = translate('zh', 'vendor.ctyun').toLowerCase()
  const zhSiliconFlow = translate('zh', 'vendor.siliconflow').toLowerCase()

  if (lower.startsWith('alibaba cloud') || lower.startsWith('hichina') || lower.startsWith(zhAliyun)) {
    return 'aliyun'
  }
  if (lower.startsWith('tencent cloud') || lower.startsWith('dnspod') || lower.startsWith(zhTencent)) {
    return 'tencent'
  }
  if (lower.startsWith('huawei cloud') || lower.startsWith(zhHuawei)) {
    return 'huawei'
  }
  if (lower.startsWith('ctyun') || lower.startsWith(zhCtyun)) {
    return 'ctyun'
  }
  if (
    lower.startsWith('amazon registrar') ||
    lower.startsWith('amazon web services') ||
    lower.startsWith('aws route 53')
  ) {
    return 'aws'
  }
  if (lower.startsWith('google cloud')) {
    return 'gcp'
  }
  if (lower.startsWith('microsoft azure')) {
    return 'azure'
  }
  if (lower.startsWith('cloudflare,') || lower.startsWith('cloudflare ')) {
    return 'cloudflare'
  }
  if (lower.startsWith('spaceship,') || lower.startsWith('spaceship ')) {
    return 'spaceship'
  }
  if (lower.startsWith('dynadot,') || lower.startsWith('dynadot ')) {
    return 'dynadot'
  }
  if (lower.startsWith('sav.com')) {
    return 'sav'
  }
  if (lower.startsWith('siliconflow') || lower.startsWith(zhSiliconFlow)) {
    return 'siliconflow'
  }
  if (lower.startsWith('moonshot')) {
    return 'moonshot'
  }

  return trimmed
}

export function formatVendor(vendor?: string | null, lang: Lang = 'zh'): string {
  const trimmed = String(vendor || '').trim()
  if (!trimmed) return ''
  const key = normalizeVendorKey(trimmed)
  const i18nKey = VENDOR_I18N_KEY[key]
  if (i18nKey) return translate(lang, i18nKey)
  return trimmed
}

export function extractSourceSite(
  raw?: { site?: string | null; extra_json?: string | null; config_json?: string | null } | null,
): string {
  if (!raw) return ''
  const direct = String(raw.site || '').trim().toLowerCase()
  if (direct) return direct
  for (const field of [raw.extra_json, raw.config_json]) {
    if (!field) continue
    try {
      const parsed = JSON.parse(field)
      const val = String(parsed?.site || '').trim().toLowerCase()
      if (val) return val
    } catch {
      // ignore malformed json
    }
  }
  return ''
}

export function formatProviderBadge(
  provider?: string | null,
  lang: Lang = 'zh',
  providerMap?: Record<string, ProviderMetaInfo>,
  site?: string | null,
): string {
  const trimmed = String(provider || '').trim()
  if (!trimmed) return ''
  const key = normalizeVendorKey(trimmed)
  const normSite = String(site || '').trim().toLowerCase()

  // Fixed English brand for CN-headquartered clouds when configured on the international site
  if ((key === 'aliyun' || key === 'tencent' || key === 'huawei') && normSite === 'intl') {
    const i18nKey = VENDOR_I18N_KEY[key]
    if (i18nKey) return translate('en', i18nKey)
  }
  // Distinguish China-operated partitions for AWS and Azure (21Vianet)
  if (key === 'aws' && normSite === 'cn') {
    return translate(lang, 'vendor.aws_cn')
  }
  if (key === 'azure' && normSite === 'cn') {
    return translate(lang, 'vendor.azure_cn')
  }

  const meta = providerMap?.[key] || providerMap?.[trimmed.toLowerCase()]
  if (meta) {
    if (lang === 'zh' && meta.display_name_zh) return meta.display_name_zh
    if (meta.display_name) return meta.display_name
  }
  return formatVendor(key, lang)
}

export function isSameVendor(a?: string | null, b?: string | null): boolean {
  const na = normalizeVendorKey(a)
  const nb = normalizeVendorKey(b)
  return na !== '' && na.toLowerCase() === nb.toLowerCase()
}

export function isDuplicateProviderBadge(
  displayName?: string | null,
  badgeLabel?: string | null,
): boolean {
  const a = String(displayName || '').trim().toLowerCase()
  const b = String(badgeLabel || '').trim().toLowerCase()
  return a !== '' && b !== '' && a === b
}

export function getProviderCategoryBadgeColor(category?: string | null): BadgeColor {
  switch (String(category || '').toLowerCase()) {
    case 'cloud':
      return 'info'
    case 'vps_panel':
      return 'success'
    case 'domain':
    case 'registrar':
    case 'edge':
    case 'dns':
    case 'prometheus':
      return 'violet'
    case 'ai':
    case 'ai_credit':
    case 'llm':
      return 'brand'
    case 'electricity':
    case 'power':
      return 'warning'
    default:
      return 'neutral'
  }
}

export function isPostPaidCloud(
  provider?: string | null,
  providerMap?: Record<string, ProviderMetaInfo>,
): boolean {
  const key = normalizeVendorKey(provider)
  if (!key) return false
  const meta = providerMap?.[key]
  if (meta?.capabilities?.has_balance !== undefined) {
    return !meta.capabilities.has_balance
  }
  return FALLBACK_POSTPAID_CLOUDS.has(key)
}

export function isMultiVendorPanel(
  provider?: string | null,
  providerMap?: Record<string, ProviderMetaInfo>,
): boolean {
  const key = normalizeVendorKey(provider)
  if (!key) return false
  const meta = providerMap?.[key]
  if (meta?.capabilities?.is_multi_vendor_panel !== undefined) {
    return Boolean(meta.capabilities.is_multi_vendor_panel)
  }
  return FALLBACK_MULTI_VENDOR_PANELS.has(key)
}
