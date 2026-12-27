import { getIntlLocale, translate, type Lang } from '../i18n'

export class APIError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

export async function api<T = any>(path: string, opts: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = {
    'X-Requested-With': 'fetch',
    ...(opts.headers as Record<string, string> || {}),
  }
  if (opts.body && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json'
  }
  const res = await fetch(path, {
    credentials: 'include',
    ...opts,
    headers,
  })
  if (res.status === 204) return undefined as T
  const text = await res.text()
  let data: any = null
  try {
    data = text ? JSON.parse(text) : null
  } catch {
    data = text
  }
  if (!res.ok) {
    const msg = (data && typeof data === 'object' && data.error) ? data.error : `HTTP ${res.status}`
    throw new APIError(res.status, msg)
  }
  return data as T
}

export function fmtMoney(
  val: number | undefined | null,
  currency = 'CNY',
  lang: Lang = 'zh',
): string {
  const num = Number.isFinite(val as number) ? (val as number) : 0
  const locale = getIntlLocale(lang)
  if (currency.toUpperCase() === 'RTB') {
    return `${num.toLocaleString(locale, {
      minimumFractionDigits: 1,
      maximumFractionDigits: 1,
    })} ${translate(lang, 'currency.rtbUnit')}`
  }
  try {
    return new Intl.NumberFormat(locale, {
      style: 'currency',
      currency: currency.toUpperCase(),
      minimumFractionDigits: 2,
      maximumFractionDigits: 2,
    }).format(num)
  } catch {
    return `${currency.toUpperCase()} ${num.toFixed(2)}`
  }
}

export function fmtBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  let v = bytes
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

export function localDateISO(d: Date = new Date()): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

export function localMonthISO(d: Date = new Date()): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}`
}

export function formatCloudVendor(vendor?: string, lang: Lang = 'zh'): string {
  const key = String(vendor || '').toLowerCase()
  if (key === 'aliyun') return translate(lang, 'vendor.aliyun')
  if (key === 'tencent') return translate(lang, 'vendor.tencent')
  if (key === 'huawei') return translate(lang, 'vendor.huawei')
  if (key === 'ctyun') return translate(lang, 'vendor.ctyun')
  if (key === 'aws') return translate(lang, 'vendor.aws')
  if (key === 'gcp') return translate(lang, 'vendor.gcp')
  if (key === 'azure') return 'Azure'
  if (key === 'cloudflare') return 'Cloudflare'
  if (key === 'digitalocean') return 'DigitalOcean'
  if (key === 'vultr') return 'Vultr'
  if (key === 'linode') return 'Linode'
  if (key === 'hetzner') return 'Hetzner'
  if (key === 'virtfusion') return 'VirtFusion'
  if (key === 'virtualizor') return 'Virtualizor'
  return vendor || ''
}

export function safeJsonParse<T>(raw: string | undefined | null, fallback: T): T {
  if (!raw) return fallback
  try {
    return JSON.parse(raw) as T
  } catch {
    return fallback
  }
}

export function toRedTeaBottles(amount: number, unitPrice?: number): number {
  const unit = unitPrice && unitPrice > 0 ? unitPrice : 4
  return Math.max(0, Math.round(Math.abs(amount || 0) / unit))
}

export function fmtDateTime(iso?: string | null): string {
  if (!iso) return ''
  const raw = String(iso).trim()
  if (!raw) return ''
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function fmtCurrencyUnit(currency?: string | null, lang: Lang = 'zh'): string {
  const code = (currency || 'CNY').toUpperCase()
  if (code === 'RTB') return translate(lang, 'currency.rtbUnit')
  return code
}
