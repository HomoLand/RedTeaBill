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

export function fmtMoney(val: number | undefined | null, currency = 'CNY'): string {
  const num = Number.isFinite(val as number) ? (val as number) : 0
  if (currency.toUpperCase() === 'RTB') {
    return `${num.toLocaleString('zh-CN', {
      minimumFractionDigits: 1,
      maximumFractionDigits: 1,
    })} 瓶红茶`
  }
  try {
    return new Intl.NumberFormat('zh-CN', {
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

export function formatCloudVendor(vendor?: string, zh = true): string {
  const key = String(vendor || '').toLowerCase()
  if (key === 'aliyun') return zh ? '阿里云' : 'Alibaba Cloud'
  if (key === 'tencent') return zh ? '腾讯云' : 'Tencent Cloud'
  if (key === 'huawei') return zh ? '华为云' : 'Huawei Cloud'
  if (key === 'ctyun') return zh ? '天翼云' : 'CTYun'
  if (key === 'aws') return 'AWS'
  if (key === 'gcp') return 'Google Cloud'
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

export function fmtCurrencyUnit(currency?: string | null, lang: 'zh' | 'en' = 'zh'): string {
  const code = (currency || 'CNY').toUpperCase()
  if (code === 'RTB') return lang === 'zh' ? '瓶红茶' : 'RTB'
  return code
}
