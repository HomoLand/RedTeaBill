import { Server, Globe, Cpu, Wifi, HardDrive } from 'lucide-react'
import type { ComponentType } from 'react'
import { localDateISO } from '../../lib/api'

export const CATEGORIES = [
  'all',
  'vps',
  'domain',
  'cloud_fixed',
  'ai_member',
  'telecom',
  'saas',
  'media',
  'hardware',
  'other',
] as const

export const BILL_CATEGORIES = [...CATEGORIES, 'electricity'] as const

export const CYCLES = [
  'monthly',
  'quarterly',
  'semiannual',
  'annual',
  'biennial',
  'triennial',
  'custom',
] as const

export type StatusFilter = 'all' | 'active' | 'paused' | 'retired'
export type SortField = 'date' | 'amount' | 'name'

export interface SubscriptionItem {
  id: string
  name: string
  category: string
  vendor: string
  billing_type: string
  currency: string
  amount: number
  billing_cycle: string
  custom_cycle_months: number
  next_renewal_date: string
  auto_renew: boolean
  status: string
  linked_entity: string
  traffic_quota_gb: number
  traffic_reset_day: number
  traffic_mode: string
  tags: string[]
  notes: string
  external_ref?: string
  base_amount: number
  monthly_base_cost: number
  annual_base_cost: number
  days_until: number | null
  fx_locked?: boolean
}

export interface BillItem {
  id: string
  subscription_id: string
  title: string
  vendor: string
  category: string
  paid_date: string
  period_start: string
  period_end: string
  list_amount: number
  discount_amount: number
  paid_amount: number
  usage_kwh?: number
  currency: string
  base_currency: string
  fx_rate: number
  fx_source: string
  base_amount: number
  promo_note: string
  notes: string
  created_at: string
}

export interface BillsSummary {
  count: number
  total_paid: number
  total_discount: number
  month_paid: number
  month_discount: number
  month_pending_estimate: number
  month_projected_total: number
}

export const EMPTY_BILLS_SUMMARY: BillsSummary = {
  count: 0,
  total_paid: 0,
  total_discount: 0,
  month_paid: 0,
  month_discount: 0,
  month_pending_estimate: 0,
  month_projected_total: 0,
}

export interface SubFormState {
  name: string
  category: string
  vendor: string
  billing_type: string
  currency: string
  amount: string | number
  billing_cycle: string
  custom_cycle_months: string | number
  next_renewal_date: string
  auto_renew: boolean
  status: string
  linked_entity: string
  traffic_quota_gb: string | number
  traffic_reset_day: string | number
  traffic_mode: string
  tagsText: string
  notes: string
}

export interface BillFormState {
  subscription_id: string
  title: string
  vendor: string
  category: string
  currency: string
  list_amount: string
  discount_amount: string
  paid_amount: string
  usage_kwh: string
  paid_date: string
  period_start: string
  period_end: string
  promo_note: string
  notes: string
}

export interface RenewFormState {
  list_amount: string
  discount_amount: string
  paid_amount: string
  paid_date: string
  promo_note: string
  notes: string
  update_default_amount: boolean
}

export interface MatchedSubscription {
  id: string
  name: string
  vendor: string
  category: string
  currency: string
  amount: number
  billing_cycle: string
  next_renewal_date: string
  linked_entity: string
}

export interface LLMParseResult {
  action?: 'create_subscription' | 'add_bill'
  matched_subscription_id?: string
  matched_subscription?: MatchedSubscription
  match_reason?: string
  name?: string
  category?: string
  vendor?: string
  billing_type?: string
  currency?: string
  amount?: number
  billing_cycle?: string
  custom_cycle_months?: number
  next_renewal_date?: string
  auto_renew?: boolean
  linked_entity?: string
  traffic_quota_gb?: number
  traffic_reset_day?: number
  traffic_mode?: string
  tags?: string[]
  notes?: string
  paid_date?: string
  list_amount?: number
  discount_amount?: number
  paid_amount?: number
  usage_kwh?: number
  promo_note?: string
  period_start?: string
  period_end?: string
  advance_renewal?: boolean
  update_default_amount?: boolean
}

export interface QuickTemplate {
  key: string
  icon: ComponentType<{ className?: string }>
  labelZh: string
  labelEn: string
  preset: Partial<SubFormState>
}

export const TEMPLATES: QuickTemplate[] = [
  {
    key: 'vps',
    icon: Server,
    labelZh: 'VPS 节点',
    labelEn: 'VPS Node',
    preset: {
      category: 'vps',
      currency: 'USD',
      billing_cycle: 'annual',
      traffic_quota_gb: 1000,
      traffic_reset_day: 1,
      traffic_mode: 'both',
    },
  },
  {
    key: 'domain',
    icon: Globe,
    labelZh: '域名',
    labelEn: 'Domain',
    preset: { category: 'domain', currency: 'USD', billing_cycle: 'annual' },
  },
  {
    key: 'ai',
    icon: Cpu,
    labelZh: 'AI 会员',
    labelEn: 'AI Plan',
    preset: { category: 'ai_member', currency: 'USD', billing_cycle: 'monthly', auto_renew: true },
  },
  {
    key: 'telecom',
    icon: Wifi,
    labelZh: '宽带 / SIM',
    labelEn: 'Broadband / SIM',
    preset: { category: 'telecom', currency: 'CNY', billing_cycle: 'monthly', auto_renew: true },
  },
  {
    key: 'hw',
    icon: HardDrive,
    labelZh: '硬件摊销',
    labelEn: 'Hardware',
    preset: {
      category: 'hardware',
      currency: 'CNY',
      billing_cycle: 'custom',
      custom_cycle_months: 36,
      auto_renew: false,
    },
  },
]

export function todayISO(): string {
  return localDateISO()
}

export function round2(v: number): number {
  return Math.round(v * 100) / 100
}

export function round4(v: number): number {
  return Math.round(v * 10000) / 10000
}

export function createEmptySubForm(): SubFormState {
  return {
    name: '',
    category: 'vps',
    vendor: '',
    billing_type: 'fixed',
    currency: 'USD',
    amount: 0,
    billing_cycle: 'monthly',
    custom_cycle_months: 1,
    next_renewal_date: todayISO(),
    auto_renew: true,
    status: 'active',
    linked_entity: '',
    traffic_quota_gb: 0,
    traffic_reset_day: 1,
    traffic_mode: 'both',
    tagsText: '',
    notes: '',
  }
}

export function createEmptyBillForm(baseCur: string, linked?: SubscriptionItem | null): BillFormState {
  const amtNum = linked ? Number(linked.amount ?? 0) : 0
  const amt = String(amtNum)
  return {
    subscription_id: linked ? linked.id : '',
    title: linked ? linked.name : '',
    vendor: linked ? linked.vendor || '' : '',
    category: linked ? linked.category || 'other' : 'vps',
    currency: linked ? linked.currency || baseCur : baseCur,
    list_amount: amt,
    discount_amount: '0',
    paid_amount: amt,
    usage_kwh: '',
    paid_date: todayISO(),
    period_start: '',
    period_end: '',
    promo_note: '',
    notes: '',
  }
}

export function computeLiveRate(fxRates: any[], fromCur: string, toCur: string): number {
  const f = String(fromCur || '').toUpperCase()
  const tCur = String(toCur || '').toUpperCase()
  if (!f || !tCur || f === tCur) return 1
  const rateToUSD = (cur: string): number => {
    if (cur === 'USD') return 1
    const row = fxRates.find((r) => String(r.currency || '').toUpperCase() === cur)
    if (!row) return 0
    return row.is_override && Number(row.manual_override) > 0
      ? Number(row.manual_override)
      : Number(row.rate_to_usd) || 0
  }
  const rFrom = rateToUSD(f)
  const rTo = rateToUSD(tCur)
  if (rFrom <= 0 || rTo <= 0) return 0
  return round4(rTo / rFrom)
}
