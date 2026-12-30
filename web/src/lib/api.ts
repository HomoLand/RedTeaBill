import { getIntlLocale, translate, type Lang } from '../i18n'
import { formatVendor } from './providers'

export { formatVendor }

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

export interface AIStreamCallbacks {
  onStage?: (stage: string, label: string) => void
  onThought?: (delta: string) => void
  onAnswerDelta?: (delta: string) => void
  onPartial?: (field: string, value: any, append: boolean) => void
  onProgress?: (chars: number) => void
}

export function isAbortError(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false
  return (err as { name?: string }).name === 'AbortError'
}

export async function apiStream<T = any>(
  path: string,
  opts: RequestInit = {},
  cbs: AIStreamCallbacks = {},
): Promise<T> {
  const headers: Record<string, string> = {
    'X-Requested-With': 'fetch',
    Accept: 'text/event-stream, application/json',
    ...((opts.headers as Record<string, string>) || {}),
  }
  if (opts.body && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json'
  }
  const res = await fetch(path, {
    credentials: 'include',
    ...opts,
    headers,
  })
  if (!res.ok) {
    const text = await res.text()
    let data: any = null
    try {
      data = text ? JSON.parse(text) : null
    } catch {
      data = text
    }
    const msg =
      data && typeof data === 'object' && data.error ? data.error : `HTTP ${res.status}`
    throw new APIError(res.status, msg)
  }

  const ct = (res.headers.get('Content-Type') || '').toLowerCase()
  if (!ct.includes('text/event-stream') || !res.body) {
    const data = await res.json()
    return data as T
  }

  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buf = ''
  let resolved = false
  let streamDone = false
  let resultPayload: T | undefined

  const handleBlock = (rawBlock: string) => {
    const block = rawBlock.trim()
    if (!block) return
    let eventName = 'message'
    const dataLines: string[] = []
    for (const line of block.split('\n')) {
      if (line.startsWith(':')) continue
      if (line.startsWith('event:')) {
        const v = line.slice(6)
        eventName = (v.startsWith(' ') ? v.slice(1) : v).trim()
      } else if (line.startsWith('data:')) {
        const v = line.slice(5)
        dataLines.push(v.startsWith(' ') ? v.slice(1) : v)
      }
    }
    const dataStr = dataLines.join('\n')
    if (!dataStr) return
    let parsed: any = null
    try {
      parsed = JSON.parse(dataStr)
    } catch {
      return
    }
    if (eventName === 'stage') {
      const stage = typeof parsed?.stage === 'string' ? parsed.stage : ''
      const label = typeof parsed?.label === 'string' ? parsed.label : ''
      cbs.onStage?.(stage, label)
    } else if (eventName === 'thought') {
      if (typeof parsed?.delta === 'string' && parsed.delta) cbs.onThought?.(parsed.delta)
    } else if (eventName === 'answer_delta') {
      if (typeof parsed?.delta === 'string' && parsed.delta) cbs.onAnswerDelta?.(parsed.delta)
    } else if (eventName === 'partial') {
      if (typeof parsed?.field === 'string' && parsed.field) {
        cbs.onPartial?.(parsed.field, parsed.value, Boolean(parsed.append))
      }
    } else if (eventName === 'progress') {
      if (typeof parsed?.chars === 'number' && Number.isFinite(parsed.chars)) cbs.onProgress?.(parsed.chars)
    } else if (eventName === 'error') {
      const errMsg = typeof parsed?.error === 'string' && parsed.error ? parsed.error : 'Stream error'
      throw new APIError(502, errMsg)
    } else if (eventName === 'result') {
      resolved = true
      resultPayload = parsed as T
    }
  }

  const appendNormalized = (chunk: string, flushCR = false) => {
    const combined = buf + chunk
    if (!flushCR && combined.endsWith('\r')) {
      buf = combined.slice(0, -1).replace(/\r\n/g, '\n').replace(/\r/g, '\n') + '\r'
    } else {
      buf = combined.replace(/\r\n/g, '\n').replace(/\r/g, '\n')
    }
  }

  try {
    for (;;) {
      const { value, done } = await reader.read()
      if (done) {
        streamDone = true
        break
      }
      appendNormalized(decoder.decode(value, { stream: true }))
      let sep = buf.indexOf('\n\n')
      while (sep >= 0) {
        const block = buf.slice(0, sep)
        buf = buf.slice(sep + 2)
        handleBlock(block)
        sep = buf.indexOf('\n\n')
      }
    }
    appendNormalized(decoder.decode(), true)
    let sep = buf.indexOf('\n\n')
    while (sep >= 0) {
      const block = buf.slice(0, sep)
      buf = buf.slice(sep + 2)
      handleBlock(block)
      sep = buf.indexOf('\n\n')
    }
    if (buf.trim()) {
      handleBlock(buf)
    }
  } finally {
    if (!streamDone) {
      await reader.cancel().catch(() => {})
    }
    try {
      reader.releaseLock()
    } catch {
      // ignore
    }
  }

  if (!resolved) {
    throw new APIError(502, 'Stream ended before result')
  }
  return resultPayload as T
}

const ZERO_DECIMAL_CURRENCIES = new Set(['VND', 'JPY', 'KRW', 'IDR'])

export type RedTeaUnitScale = 'auto' | 'bottle'
export const RTB_BOTTLES_PER_CASE = 24
export const RTB_BOTTLES_PER_TRUCK = 2400
export const RTB_BOTTLES_PER_CONTAINER = 48000

let currentRedTeaScale: RedTeaUnitScale = (() => {
  try {
    return typeof window !== 'undefined' && localStorage.getItem('rtb_unit_scale') === 'bottle'
      ? 'bottle'
      : 'auto'
  } catch {
    return 'auto'
  }
})()

const redTeaScaleListeners = new Set<() => void>()

export function subscribeRedTeaUnitScale(listener: () => void): () => void {
  redTeaScaleListeners.add(listener)
  return () => {
    redTeaScaleListeners.delete(listener)
  }
}

export function getRedTeaUnitScale(): RedTeaUnitScale {
  return currentRedTeaScale
}

export function setRedTeaUnitScale(scale?: string | null): void {
  const normalized: RedTeaUnitScale = scale === 'bottle' ? 'bottle' : 'auto'
  const changed = normalized !== currentRedTeaScale
  currentRedTeaScale = normalized
  try {
    if (typeof window !== 'undefined') {
      localStorage.setItem('rtb_unit_scale', normalized)
    }
  } catch {
    // ignore storage errors
  }
  if (changed) {
    redTeaScaleListeners.forEach((fn) => fn())
  }
}

export interface RedTeaScaledValue {
  value: number
  divisor: number
  unit: string
  shortUnit: string
  tier: 'bottle' | 'case' | 'truck' | 'container'
}

export function resolveRedTeaUnit(
  bottles: number,
  lang: Lang = 'zh',
  forceScale?: RedTeaUnitScale,
): RedTeaScaledValue {
  const num = Number.isFinite(bottles) ? bottles : 0
  const scale = forceScale ?? currentRedTeaScale
  const abs = Math.abs(num)
  if (scale === 'auto') {
    if (abs >= RTB_BOTTLES_PER_CONTAINER) {
      return {
        value: num / RTB_BOTTLES_PER_CONTAINER,
        divisor: RTB_BOTTLES_PER_CONTAINER,
        unit: translate(lang, 'currency.rtbContainerUnit'),
        shortUnit: translate(lang, 'currency.rtbContainerShort'),
        tier: 'container',
      }
    }
    if (abs >= RTB_BOTTLES_PER_TRUCK) {
      return {
        value: num / RTB_BOTTLES_PER_TRUCK,
        divisor: RTB_BOTTLES_PER_TRUCK,
        unit: translate(lang, 'currency.rtbTruckUnit'),
        shortUnit: translate(lang, 'currency.rtbTruckShort'),
        tier: 'truck',
      }
    }
    if (abs >= RTB_BOTTLES_PER_CASE) {
      return {
        value: num / RTB_BOTTLES_PER_CASE,
        divisor: RTB_BOTTLES_PER_CASE,
        unit: translate(lang, 'currency.rtbCaseUnit'),
        shortUnit: translate(lang, 'currency.rtbCaseShort'),
        tier: 'case',
      }
    }
  }
  return {
    value: num,
    divisor: 1,
    unit: translate(lang, 'currency.rtbUnit'),
    shortUnit: translate(lang, 'currency.rtbBottleShort'),
    tier: 'bottle',
  }
}

export function fmtRedTeaCompound(bottles: number, lang: Lang = 'zh'): string {
  const raw = Number.isFinite(bottles) ? bottles : 0
  let rem = Math.round(Math.abs(raw))
  const bottleShort = translate(lang, 'currency.rtbBottleShort')
  if (rem <= 0) return `0 ${bottleShort}`
  const sign = raw < 0 ? '-' : ''
  const containers = Math.floor(rem / RTB_BOTTLES_PER_CONTAINER)
  rem %= RTB_BOTTLES_PER_CONTAINER
  const trucks = Math.floor(rem / RTB_BOTTLES_PER_TRUCK)
  rem %= RTB_BOTTLES_PER_TRUCK
  const cases = Math.floor(rem / RTB_BOTTLES_PER_CASE)
  const btl = rem % RTB_BOTTLES_PER_CASE
  const parts: string[] = []
  if (containers > 0) parts.push(`${containers} ${translate(lang, 'currency.rtbContainerShort')}`)
  if (trucks > 0) parts.push(`${trucks} ${translate(lang, 'currency.rtbTruckShort')}`)
  if (cases > 0) parts.push(`${cases} ${translate(lang, 'currency.rtbCaseShort')}`)
  if (btl > 0 || parts.length === 0) parts.push(`${btl} ${bottleShort}`)
  return `${sign}${parts.join(' ')}`
}

export function getRedTeaAxisScale(
  maxVal: number,
  currency: string,
  lang: Lang = 'zh',
): { divisor: number; unit: string } {
  const code = (currency || 'CNY').toUpperCase()
  if (code === 'RTB' && currentRedTeaScale === 'auto') {
    const safeMax = Number.isFinite(maxVal) ? Math.max(0, maxVal) : 0
    const resolved = resolveRedTeaUnit(safeMax, lang, 'auto')
    return { divisor: resolved.divisor, unit: resolved.unit }
  }
  return { divisor: 1, unit: fmtCurrencyUnit(code, lang) }
}

function resolveRedTeaDisplay(num: number, lang: Lang): RedTeaScaledValue {
  const scaled = resolveRedTeaUnit(num, lang)
  if (currentRedTeaScale !== 'auto') return scaled
  const absRounded = Math.round(Math.abs(scaled.value) * 10) / 10
  if (scaled.tier === 'bottle' && absRounded >= RTB_BOTTLES_PER_CASE) {
    return {
      value: num / RTB_BOTTLES_PER_CASE,
      divisor: RTB_BOTTLES_PER_CASE,
      unit: translate(lang, 'currency.rtbCaseUnit'),
      shortUnit: translate(lang, 'currency.rtbCaseShort'),
      tier: 'case',
    }
  }
  if (scaled.tier === 'case' && absRounded >= RTB_BOTTLES_PER_TRUCK / RTB_BOTTLES_PER_CASE) {
    return {
      value: num / RTB_BOTTLES_PER_TRUCK,
      divisor: RTB_BOTTLES_PER_TRUCK,
      unit: translate(lang, 'currency.rtbTruckUnit'),
      shortUnit: translate(lang, 'currency.rtbTruckShort'),
      tier: 'truck',
    }
  }
  if (scaled.tier === 'truck' && absRounded >= RTB_BOTTLES_PER_CONTAINER / RTB_BOTTLES_PER_TRUCK) {
    return {
      value: num / RTB_BOTTLES_PER_CONTAINER,
      divisor: RTB_BOTTLES_PER_CONTAINER,
      unit: translate(lang, 'currency.rtbContainerUnit'),
      shortUnit: translate(lang, 'currency.rtbContainerShort'),
      tier: 'container',
    }
  }
  return scaled
}

export function fmtMoney(
  val: number | undefined | null,
  currency = 'CNY',
  lang: Lang = 'zh',
): string {
  let num = Number.isFinite(val as number) ? (val as number) : 0
  const locale = getIntlLocale(lang)
  const code = (currency || 'CNY').toUpperCase()
  if (code === 'RTB') {
    const scaled = resolveRedTeaDisplay(num, lang)
    const displayVal = Math.abs(scaled.value) < 0.05 ? 0 : scaled.value
    return `${displayVal.toLocaleString(locale, {
      minimumFractionDigits: 1,
      maximumFractionDigits: 1,
    })} ${scaled.unit}`
  }
  const digits =
    ZERO_DECIMAL_CURRENCIES.has(code) && Math.abs(num - Math.round(num)) < 1e-6 ? 0 : 2
  if (digits === 0 ? Math.abs(num) < 0.5 : Math.abs(num) < 0.005) {
    num = 0
  }
  try {
    return new Intl.NumberFormat(locale, {
      style: 'currency',
      currency: code,
      minimumFractionDigits: digits,
      maximumFractionDigits: digits,
    }).format(num)
  } catch {
    return `${code} ${num.toFixed(digits)}`
  }
}

export function fmtFXRate(rate: number | undefined | null): string {
  const n = Number(rate)
  if (!Number.isFinite(n) || n <= 0) return ''
  if (n >= 1) return n.toFixed(2)
  if (n >= 0.01) return n.toFixed(4).replace(/(\.\d{2,}?)0+$/, '$1')
  if (n >= 0.0001) return n.toFixed(6).replace(/0+$/, '').replace(/\.$/, '')
  if (n < 1e-8) return n.toExponential(2)
  return n.toFixed(8).replace(/0+$/, '').replace(/\.$/, '')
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
