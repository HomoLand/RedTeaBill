import { fmtMoney } from '../../lib/api'
import { formatVendor, isSameVendor } from '../../lib/providers'
import type { Lang } from '../../i18n'
import {
  createEmptySubForm,
  round2,
  todayISO,
  type BillFormState,
  type LLMAction,
  type LLMDraftItem,
  type LLMParseItem,
  type LLMParseResponse,
  type SubFormState,
  type SubscriptionItem,
} from './types'

export interface SubFieldDiff {
  key: 'amount' | 'billing_cycle' | 'next_renewal_date' | 'auto_renew' | 'status' | 'vendor' | 'category' | 'traffic_quota_gb'
  from: string
  to: string
}

export function normalizeKey(s: string): string {
  return String(s || '')
    .toLowerCase()
    .replace(/[^a-z0-9\u4e00-\u9fff]+/g, '')
}

function numOrZero(v: unknown): number {
  const n = Number(v)
  return Number.isFinite(n) && n > 0 ? n : 0
}

function resolveAction(raw: LLMParseItem): LLMAction {
  if (
    raw.action === 'create_subscription' ||
    raw.action === 'create_subscription_and_bill' ||
    raw.action === 'add_bill' ||
    raw.action === 'update_subscription'
  ) {
    return raw.action
  }
  return 'create_subscription'
}

const SUB_STATUS_I18N_KEY: Record<string, string> = {
  active: 'subs.plans.statusActive',
  paused: 'subs.plans.statusPaused',
  retired: 'subs.plans.statusRetired',
}

export function computeSubDiffs(
  draft: LLMDraftItem,
  existing: SubscriptionItem,
  lang: Lang,
  t: (key: string, params?: Record<string, any>) => string,
): SubFieldDiff[] {
  const diffs: SubFieldDiff[] = []

  const nextCur = (draft.currency || existing.currency || 'CNY').toUpperCase()
  const prevCur = (existing.currency || 'CNY').toUpperCase()
  const nextAmt = Number(draft.amount)
  const prevAmt = Number(existing.amount) || 0
  if (
    Number.isFinite(nextAmt) &&
    nextAmt > 0 &&
    (nextCur !== prevCur || Math.abs(nextAmt - prevAmt) > 0.009)
  ) {
    diffs.push({
      key: 'amount',
      from: fmtMoney(prevAmt, prevCur, lang),
      to: fmtMoney(nextAmt, nextCur, lang),
    })
  }

  const nextCycle = draft.billingCycle || existing.billing_cycle
  if (nextCycle && nextCycle !== existing.billing_cycle) {
    diffs.push({
      key: 'billing_cycle',
      from: t(`cyc_${existing.billing_cycle}`),
      to: t(`cyc_${nextCycle}`),
    })
  }

  const nextDate = draft.nextRenewalDate.trim()
  const prevDate = (existing.next_renewal_date || '').trim()
  if (nextDate && nextDate !== prevDate) {
    diffs.push({
      key: 'next_renewal_date',
      from: prevDate || '—',
      to: nextDate,
    })
  }

  if (draft.autoRenew !== Boolean(existing.auto_renew)) {
    diffs.push({
      key: 'auto_renew',
      from: existing.auto_renew ? t('subs.llm.autoRenew') : t('subs.llm.manualRenew'),
      to: draft.autoRenew ? t('subs.llm.autoRenew') : t('subs.llm.manualRenew'),
    })
  }

  const nextStatus = draft.status.trim()
  const prevStatus = (existing.status || 'active').trim()
  if (nextStatus && nextStatus !== prevStatus) {
    diffs.push({
      key: 'status',
      from: SUB_STATUS_I18N_KEY[prevStatus] ? t(SUB_STATUS_I18N_KEY[prevStatus]) : prevStatus,
      to: SUB_STATUS_I18N_KEY[nextStatus] ? t(SUB_STATUS_I18N_KEY[nextStatus]) : nextStatus,
    })
  }

  const nextVendor = draft.vendor.trim()
  const prevVendor = (existing.vendor || '').trim()
  if (nextVendor && !isSameVendor(prevVendor, nextVendor)) {
    diffs.push({
      key: 'vendor',
      from: prevVendor ? formatVendor(prevVendor, lang) : '—',
      to: formatVendor(nextVendor, lang),
    })
  }

  const nextCat = draft.category.trim()
  const prevCat = (existing.category || '').trim()
  if (nextCat && nextCat !== prevCat && nextCat !== 'other') {
    diffs.push({
      key: 'category',
      from: prevCat ? t(`cat_${prevCat}`) : '—',
      to: t(`cat_${nextCat}`),
    })
  }

  if (draft.category === 'vps' && draft.trafficQuotaGb.trim() !== '') {
    const nextQuota = Math.max(0, Number(draft.trafficQuotaGb) || 0)
    const prevQuota = Number(existing.traffic_quota_gb) || 0
    if (Math.abs(nextQuota - prevQuota) > 0.01) {
      diffs.push({
        key: 'traffic_quota_gb',
        from: prevQuota > 0 ? `${prevQuota} GB` : '0',
        to: nextQuota > 0 ? `${nextQuota} GB` : '0',
      })
    }
  }

  return diffs
}

export function buildDraftItems(
  res: LLMParseResponse,
  existing: SubscriptionItem[],
  baseCur: string,
  lang: Lang,
  t: (key: string, params?: Record<string, any>) => string,
): LLMDraftItem[] {
  const rawItems = Array.isArray(res?.items) ? res.items : []
  const single = rawItems.length === 1
  const byId = new Map(existing.map((it) => [it.id, it]))

  return rawItems.map((raw, idx) => {
    const action = resolveAction(raw)
    const matchedSubId = raw.matched_subscription_id || 'standalone'
    const linked =
      matchedSubId !== 'standalone' ? byId.get(matchedSubId) || null : null

    const rawList = numOrZero(raw.list_amount)
    const rawPaid = numOrZero(raw.paid_amount)
    const rawAmt = numOrZero(raw.amount)
    const rawDisc = numOrZero(raw.discount_amount)

    const recurringAmt =
      rawAmt > 0
        ? rawAmt
        : rawList > 0
          ? rawList
          : rawPaid > 0
            ? rawPaid
            : linked && Number(linked.amount) > 0
              ? Number(linked.amount)
              : 0

    const listAmt =
      rawList > 0
        ? rawList
        : action === 'add_bill' && linked && Number(linked.amount) > 0
          ? Number(linked.amount)
          : rawPaid > 0
            ? rawPaid
            : rawAmt > 0
              ? rawAmt
              : 0

    const paidAmt =
      rawPaid > 0
        ? rawPaid
        : rawDisc > 0 && listAmt > 0
          ? Math.max(0, round2(listAmt - rawDisc))
          : rawAmt > 0
            ? rawAmt
            : Math.max(0, round2(listAmt - rawDisc))

    const discAmt =
      rawDisc > 0 ? rawDisc : listAmt > paidAmt ? round2(listAmt - paidAmt) : 0

    const draft: LLMDraftItem = {
      localId: `llm-item-${idx}-${Date.now()}`,
      raw,
      selected: true,
      expanded: single,
      action,
      matchedSubId,
      matchReason: String(raw.match_reason || '').trim(),
      advanceRenewal:
        typeof raw.advance_renewal === 'boolean'
          ? raw.advance_renewal
          : action === 'add_bill' && matchedSubId !== 'standalone',
      updateDefault: Boolean(raw.update_default_amount),
      name: String(raw.name || linked?.name || '').trim(),
      vendor: String(raw.vendor || linked?.vendor || '').trim(),
      category: raw.category || linked?.category || 'other',
      billingType: raw.billing_type || linked?.billing_type || 'fixed',
      currency: String(raw.currency || linked?.currency || baseCur || 'CNY').toUpperCase(),
      amount: recurringAmt > 0 ? String(round2(recurringAmt)) : '',
      billingCycle: raw.billing_cycle || linked?.billing_cycle || 'monthly',
      customCycleMonths: String(Number(raw.custom_cycle_months) > 0 ? Number(raw.custom_cycle_months) : linked?.custom_cycle_months || 1),
      nextRenewalDate: String(raw.next_renewal_date || (action === 'update_subscription' ? linked?.next_renewal_date || '' : '')).trim(),
      autoRenew:
        typeof raw.auto_renew === 'boolean'
          ? raw.auto_renew
          : linked
            ? Boolean(linked.auto_renew)
            : false,
      status: String(raw.status || (action === 'update_subscription' ? linked?.status || '' : 'active')).trim(),
      linkedEntity: String(raw.linked_entity || '').trim(),
      prometheusNode: String(raw.prometheus_node || (action === 'update_subscription' ? linked?.prometheus_node || '' : '')).trim(),
      trafficQuotaGb: numOrZero(raw.traffic_quota_gb) > 0
        ? String(numOrZero(raw.traffic_quota_gb))
        : action === 'update_subscription' && numOrZero(linked?.traffic_quota_gb) > 0
          ? String(numOrZero(linked?.traffic_quota_gb))
          : '',
      trafficResetDay: String(
        Number(raw.traffic_reset_day) >= 1 && Number(raw.traffic_reset_day) <= 31
          ? Number(raw.traffic_reset_day)
          : action === 'update_subscription' && Number(linked?.traffic_reset_day) >= 1
            ? Number(linked?.traffic_reset_day)
            : 1,
      ),
      trafficMode: raw.traffic_mode || (action === 'update_subscription' ? linked?.traffic_mode || 'both' : 'both'),
      tagsText: Array.isArray(raw.tags) ? raw.tags.join(', ') : '',
      listAmount: listAmt > 0 ? String(round2(listAmt)) : '',
      discountAmount: discAmt > 0 ? String(round2(discAmt)) : '0',
      paidAmount: paidAmt > 0 ? String(round2(paidAmt)) : '',
      paidDate: String(raw.paid_date || (action === 'add_bill' || action === 'create_subscription_and_bill' ? todayISO() : '')).trim(),
      periodStart: String(raw.period_start || '').trim(),
      periodEnd: String(raw.period_end || '').trim(),
      promoNote: String(raw.promo_note || '').trim(),
      usageKWh: numOrZero(raw.usage_kwh) > 0 ? String(numOrZero(raw.usage_kwh)) : '',
      ytdCumulativeKWh: numOrZero(raw.ytd_cumulative_kwh) > 0 ? String(numOrZero(raw.ytd_cumulative_kwh)) : '',
      ytdYear:
        Number(raw.ytd_year) >= 2000 && Number(raw.ytd_year) <= 2100
          ? String(Math.trunc(Number(raw.ytd_year)))
          : String(new Date().getFullYear()),
      ytdMonth:
        Number(raw.ytd_month) >= 1 && Number(raw.ytd_month) <= 12
          ? String(Math.trunc(Number(raw.ytd_month)))
          : String(new Date().getMonth() + 1),
      syncElecYtd: numOrZero(raw.ytd_cumulative_kwh) > 0,
      notes: String(raw.notes || '').trim(),
      execStatus: 'idle',
    }

    if (action === 'update_subscription' && linked) {
      const diffs = computeSubDiffs(draft, linked, lang, t)
      if (diffs.length === 0) {
        draft.selected = false
      }
    }

    return draft
  })
}

export function buildSubCreatePayload(draft: LLMDraftItem) {
  const defaults = createEmptySubForm()
  const tags = draft.tagsText
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
  const payload = {
    ...defaults,
    name: draft.name.trim(),
    vendor: draft.vendor.trim(),
    category: draft.category || 'other',
    billing_type: draft.billingType || 'fixed',
    currency: (draft.currency || 'CNY').toUpperCase(),
    amount: Math.max(0, Number(draft.amount) || 0),
    billing_cycle: draft.billingCycle || 'monthly',
    custom_cycle_months: Math.max(1, Number(draft.customCycleMonths) || 1),
    next_renewal_date: draft.nextRenewalDate.trim(),
    auto_renew: draft.autoRenew,
    status: draft.status || 'active',
    linked_entity: draft.linkedEntity.trim(),
    prometheus_node: draft.prometheusNode.trim(),
    traffic_quota_gb: Math.max(0, Number(draft.trafficQuotaGb) || 0),
    traffic_reset_day: Math.min(31, Math.max(1, Number(draft.trafficResetDay) || 1)),
    traffic_mode: draft.trafficMode || 'both',
    tags,
    notes: draft.notes.trim(),
  }
  delete (payload as any).tagsText
  return payload
}

export function buildSubUpdatePayload(draft: LLMDraftItem, existing: SubscriptionItem) {
  const nextAmt = Number(draft.amount)
  return {
    name: existing.name,
    vendor: draft.vendor.trim() || existing.vendor,
    category: draft.category || existing.category,
    billing_type: existing.billing_type || 'fixed',
    currency: (draft.currency || existing.currency || 'CNY').toUpperCase(),
    amount: Number.isFinite(nextAmt) && nextAmt > 0 ? round2(nextAmt) : existing.amount,
    billing_cycle: draft.billingCycle || existing.billing_cycle,
    custom_cycle_months:
      draft.billingCycle === 'custom'
        ? Math.max(1, Number(draft.customCycleMonths) || existing.custom_cycle_months || 1)
        : existing.custom_cycle_months || 1,
    next_renewal_date: draft.nextRenewalDate.trim() || existing.next_renewal_date,
    auto_renew: draft.autoRenew,
    status: draft.status || existing.status || 'active',
    // Preserve existing linked_entity / tags / notes, update VPS traffic when provided
    linked_entity: existing.linked_entity || '',
    prometheus_node: draft.prometheusNode.trim() || existing.prometheus_node || '',
    traffic_quota_gb:
      draft.category === 'vps' && draft.trafficQuotaGb.trim() !== ''
        ? Math.max(0, Number(draft.trafficQuotaGb) || 0)
        : Number(existing.traffic_quota_gb) || 0,
    traffic_reset_day:
      draft.category === 'vps' && Number(draft.trafficResetDay) >= 1
        ? Math.min(31, Math.max(1, Number(draft.trafficResetDay) || 1))
        : Number(existing.traffic_reset_day) || 1,
    traffic_mode:
      draft.category === 'vps' && draft.trafficMode
        ? draft.trafficMode
        : existing.traffic_mode || 'both',
    tags: Array.isArray(existing.tags) ? existing.tags : [],
    notes: existing.notes || '',
    external_ref: existing.external_ref || '',
  }
}

export function buildBillPayload(
  draft: LLMDraftItem,
  existing: SubscriptionItem[],
  overrideSubId?: string,
) {
  const effectiveSubId =
    overrideSubId !== undefined
      ? overrideSubId
      : draft.matchedSubId !== 'standalone'
        ? draft.matchedSubId
        : ''
  const linked = effectiveSubId
    ? existing.find((it) => it.id === effectiveSubId) || null
    : null

  const listRaw = numOrZero(draft.listAmount)
  const paidRaw = numOrZero(draft.paidAmount)
  const discRaw = numOrZero(draft.discountAmount)
  const listAmt =
    listRaw > 0
      ? listRaw
      : linked && Number(linked.amount) > 0
        ? Number(linked.amount)
        : paidRaw > 0
          ? paidRaw
          : numOrZero(draft.amount)
  const paidExplicit = String(draft.paidAmount ?? '').trim() !== ''
  const paidAmt = paidExplicit
    ? paidRaw
    : discRaw > 0 && listAmt > 0
      ? Math.max(0, round2(listAmt - discRaw))
      : numOrZero(draft.amount) > 0
        ? numOrZero(draft.amount)
        : Math.max(0, round2(listAmt - discRaw))
  const discAmt =
    discRaw > 0 ? discRaw : listAmt > paidAmt ? round2(listAmt - paidAmt) : 0

  return {
    subscription_id: effectiveSubId,
    title: (draft.name || linked?.name || '').trim(),
    vendor: (draft.vendor || linked?.vendor || '').trim(),
    category: draft.category || linked?.category || 'other',
    currency: (draft.currency || linked?.currency || 'CNY').toUpperCase(),
    list_amount: round2(listAmt),
    discount_amount: round2(discAmt),
    paid_amount: round2(paidAmt),
    usage_kwh: numOrZero(draft.usageKWh),
    paid_date: draft.paidDate.trim() || todayISO(),
    period_start: draft.periodStart.trim(),
    period_end: draft.periodEnd.trim(),
    promo_note: draft.promoNote.trim(),
    notes: draft.notes.trim(),
  }
}

export function draftToSubFormPreset(draft: LLMDraftItem): Partial<SubFormState> {
  return {
    name: draft.name,
    vendor: draft.vendor,
    category: draft.category,
    billing_type: draft.billingType,
    currency: draft.currency,
    amount: draft.amount,
    billing_cycle: draft.billingCycle,
    custom_cycle_months: draft.customCycleMonths,
    next_renewal_date: draft.nextRenewalDate,
    auto_renew: draft.autoRenew,
    status: draft.status || 'active',
    linked_entity: draft.linkedEntity,
    prometheus_node: draft.prometheusNode,
    traffic_quota_gb: draft.trafficQuotaGb,
    traffic_reset_day: draft.trafficResetDay,
    traffic_mode: draft.trafficMode,
    tagsText: draft.tagsText,
    notes: draft.notes,
  }
}

export function draftToBillFormPreset(
  draft: LLMDraftItem,
  existing: SubscriptionItem[],
): BillFormState {
  const b = buildBillPayload(draft, existing)
  return {
    subscription_id: b.subscription_id,
    title: b.title,
    vendor: b.vendor,
    category: b.category,
    currency: b.currency,
    list_amount: String(b.list_amount),
    discount_amount: String(b.discount_amount),
    paid_amount: String(b.paid_amount),
    usage_kwh: b.usage_kwh > 0 ? String(b.usage_kwh) : '',
    paid_date: b.paid_date,
    period_start: b.period_start,
    period_end: b.period_end,
    promo_note: b.promo_note,
    notes: b.notes,
  }
}
