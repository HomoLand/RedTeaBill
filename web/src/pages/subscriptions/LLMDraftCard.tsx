import React from 'react'
import {
  CheckCircle2,
  AlertCircle,
  ChevronDown,
  ChevronUp,
  ArrowRight,
  ExternalLink,
} from 'lucide-react'
import { fmtMoney } from '../../lib/api'
import { formatVendor } from '../../lib/providers'
import { getCurrencyOptions } from '../../lib/currencies'
import { Lang, createTranslator } from '../../i18n'
import { FluentBadge, FluentSelect, FluentToggle } from '../../components/FluentUI'
import { FormField } from '../../components/PagePrimitives'
import {
  BILL_CATEGORIES,
  CYCLES,
  computeBillAmountsOnEdit,
  type LLMAction,
  type LLMDraftItem,
  type SubscriptionItem,
} from './types'
import { computeSubDiffs } from './llmDraftUtils'

interface LLMDraftCardProps {
  lang: Lang
  draft: LLMDraftItem
  existingSubs: SubscriptionItem[]
  saving: boolean
  onChange: (patch: Partial<LLMDraftItem>) => void
  onOpenFullForm?: () => void
}

const ACTION_BADGE_COLOR: Record<LLMAction, 'violet' | 'success' | 'info' | 'warning'> = {
  create_subscription: 'violet',
  create_subscription_and_bill: 'success',
  add_bill: 'info',
  update_subscription: 'warning',
}

const DIFF_LABEL_KEY: Record<string, string> = {
  amount: 'subs.llm.diff.amount',
  billing_cycle: 'subs.llm.diff.cycle',
  next_renewal_date: 'subs.llm.diff.nextRenewal',
  auto_renew: 'subs.llm.diff.autoRenew',
  status: 'subs.llm.diff.status',
  vendor: 'subs.llm.diff.vendor',
  category: 'subs.llm.diff.category',
  traffic_quota_gb: 'subs.llm.diff.traffic',
}

export const LLMDraftCard: React.FC<LLMDraftCardProps> = ({
  lang,
  draft,
  existingSubs,
  saving,
  onChange,
  onOpenFullForm,
}) => {
  const { t } = createTranslator(lang)
  const linked =
    draft.matchedSubId !== 'standalone'
      ? existingSubs.find((s) => s.id === draft.matchedSubId) || null
      : null
  const isSaved = draft.execStatus === 'saved'
  const isErr = draft.execStatus === 'error'
  const actionLabel = t(`subs.llm.badge.${draft.action}`)
  const actionColor = ACTION_BADGE_COLOR[draft.action]

  const hasSubFields =
    draft.action === 'create_subscription' ||
    draft.action === 'create_subscription_and_bill' ||
    draft.action === 'update_subscription'
  const hasBillFields =
    draft.action === 'create_subscription_and_bill' || draft.action === 'add_bill'

  const diffs =
    draft.action === 'update_subscription' && linked
      ? computeSubDiffs(draft, linked, lang, t)
      : []

  const cur = draft.currency || linked?.currency || 'CNY'
  const primaryAmount = hasBillFields && draft.action === 'add_bill'
    ? fmtMoney(Number(draft.paidAmount || draft.amount) || 0, cur, lang)
    : fmtMoney(Number(draft.amount) || 0, cur, lang)
  const cycleText = draft.billingCycle ? t(`cyc_${draft.billingCycle}`) : ''
  const rightMeta =
    draft.action === 'add_bill'
      ? t('subs.llm.summaryPaidShort', { amount: primaryAmount })
      : cycleText
        ? `${primaryAmount} / ${cycleText}`
        : primaryAmount

  const handleBillAmountChange = (field: 'list' | 'discount' | 'paid', val: string) => {
    const res = computeBillAmountsOnEdit(field, val, {
      list: draft.listAmount,
      discount: draft.discountAmount,
      paid: draft.paidAmount,
    })
    onChange({
      listAmount: res.list,
      discountAmount: res.discount,
      paidAmount: res.paid,
    })
  }

  const availableActions: LLMAction[] = existingSubs.length > 0
    ? ['create_subscription', 'create_subscription_and_bill', 'add_bill', 'update_subscription']
    : ['create_subscription', 'create_subscription_and_bill', 'add_bill']

  const handleActionSwitch = (next: LLMAction) => {
    const patch: Partial<LLMDraftItem> = { action: next, execError: undefined }
    if (next === 'update_subscription' && draft.matchedSubId === 'standalone' && existingSubs.length > 0) {
      patch.matchedSubId = existingSubs[0].id
    }
    if (next === 'create_subscription' || next === 'create_subscription_and_bill') {
      patch.advanceRenewal = false
      patch.updateDefault = false
    }
    if (next === 'add_bill' && draft.matchedSubId !== 'standalone') {
      patch.advanceRenewal = true
    }
    onChange(patch)
  }

  return (
    <div
      className={`rounded-xl border transition-colors ${
        isSaved
          ? 'border-emerald-500/35 bg-emerald-500/[0.04]'
          : isErr
            ? 'border-red-500/45 bg-red-500/[0.04]'
            : draft.selected
              ? 'border-[var(--border-strong)] bg-[var(--surface-2)]/40'
              : 'border-[var(--border)] bg-[var(--surface-2)]/20 opacity-75'
      }`}
    >
      {/* Header Row */}
      <div className="flex items-start justify-between gap-2 px-3 py-2.5">
        <div className="flex items-start gap-2.5 min-w-0 flex-1">
          <div className="pt-0.5 shrink-0">
            {isSaved ? (
              <CheckCircle2 className="w-4 h-4 text-emerald-500" />
            ) : isErr ? (
              <AlertCircle className="w-4 h-4 text-red-500" />
            ) : (
              <input
                type="checkbox"
                checked={draft.selected}
                disabled={saving}
                onChange={(e) => onChange({ selected: e.target.checked })}
                aria-label={draft.name || t('subs.llm.untitled')}
                className="w-4 h-4 rounded accent-[var(--accent)] cursor-pointer disabled:cursor-not-allowed"
              />
            )}
          </div>

          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5 min-w-0">
              <span className="font-semibold text-[13px] text-[var(--text)] truncate">
                {draft.name || linked?.name || t('subs.llm.untitled')}
              </span>
              {draft.vendor && (
                <span className="text-[11px] text-[var(--text-muted)] truncate">
                  · {formatVendor(draft.vendor, lang)}
                </span>
              )}
              <FluentBadge color={actionColor} appearance="tint" className="!text-[10px] shrink-0">
                {actionLabel}
              </FluentBadge>
              {isSaved && (
                <FluentBadge color="success" appearance="outline" className="!text-[10px] shrink-0">
                  {t('subs.llm.statusSaved')}
                </FluentBadge>
              )}
            </div>

            <div className="mt-1 sm:hidden text-[11px] font-semibold tabular-nums text-[var(--text)]">
              {rightMeta}
            </div>
            {/* Compact Summary Strip */}
            <div className="mt-1.5 space-y-1 text-[11px] text-[var(--text-muted)] tabular-nums">
              {draft.action === 'create_subscription' && (
                <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                  <span>{t(`cat_${draft.category || 'other'}`)}</span>
                  {draft.nextRenewalDate && (
                    <span>· {t('subs.llm.summaryNextRenewal', { date: draft.nextRenewalDate })}</span>
                  )}
                  {draft.category === 'vps' && Number(draft.trafficQuotaGb) > 0 && (
                    <span>
                      · {draft.trafficQuotaGb} GB
                      {draft.trafficResetDay ? ` / ${draft.trafficResetDay}d` : ''}
                    </span>
                  )}
                  <span>
                    · {draft.autoRenew ? t('subs.llm.autoRenew') : t('subs.llm.manualRenew')}
                  </span>
                </div>
              )}

              {draft.action === 'create_subscription_and_bill' && (
                <>
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                    <span className="font-medium text-[var(--text-secondary)]">
                      {t('subs.llm.lineSub')}
                    </span>
                    <span>
                      {fmtMoney(Number(draft.amount) || 0, cur, lang)} / {cycleText}
                    </span>
                    {draft.nextRenewalDate && (
                      <span>· {t('subs.llm.summaryNextRenewal', { date: draft.nextRenewalDate })}</span>
                    )}
                    <span>
                      · {draft.autoRenew ? t('subs.llm.autoRenew') : t('subs.llm.manualRenew')}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                    <span className="font-medium text-[var(--text-secondary)]">
                      {t('subs.llm.lineBill')}
                    </span>
                    <span className="text-emerald-600 dark:text-emerald-400 font-medium">
                      {fmtMoney(Number(draft.paidAmount || draft.amount) || 0, cur, lang)}
                    </span>
                    {Number(draft.discountAmount) > 0 && (
                      <span>
                        ({t('subs.llm.summaryDiscount', {
                          amount: fmtMoney(Number(draft.discountAmount), cur, lang),
                        })}
                        {draft.promoNote ? ` · ${draft.promoNote}` : ''})
                      </span>
                    )}
                    {draft.paidDate && <span>· {draft.paidDate}</span>}
                  </div>
                </>
              )}

              {draft.action === 'add_bill' && (
                <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                  <span>
                    {linked
                      ? t('subs.llm.linkedToSub', { name: linked.name })
                      : t('bills.modal.standaloneOption')}
                  </span>
                  {Number(draft.discountAmount) > 0 && (
                    <span>
                      · {t('subs.llm.summaryDiscount', {
                        amount: fmtMoney(Number(draft.discountAmount), cur, lang),
                      })}
                      {draft.promoNote ? ` (${draft.promoNote})` : ''}
                    </span>
                  )}
                  {draft.paidDate && <span>· {draft.paidDate}</span>}
                  {linked && draft.advanceRenewal && (
                    <FluentBadge color="info" appearance="outline" className="!text-[9.5px]">
                      {t('subs.llm.advanceBadge')}
                    </FluentBadge>
                  )}
                </div>
              )}

              {draft.action === 'update_subscription' && (
                <div className="flex flex-wrap items-center gap-1.5">
                  {linked ? (
                    <span>{t('subs.llm.linkedToSub', { name: linked.name })}</span>
                  ) : (
                    <span className="text-amber-600 dark:text-amber-400">
                      {t('subs.llm.selectExistingHint')}
                    </span>
                  )}
                  {linked && diffs.length === 0 && (
                    <FluentBadge color="neutral" appearance="tint" className="!text-[9.5px]">
                      {t('subs.llm.unchangedBadge')}
                    </FluentBadge>
                  )}
                  {diffs.map((d) => (
                    <FluentBadge
                      key={d.key}
                      color="warning"
                      appearance="tint"
                      className="!text-[9.5px] tabular-nums"
                    >
                      <span className="inline-flex items-center gap-1">
                        <span>{t(DIFF_LABEL_KEY[d.key])}</span>
                        <span className="opacity-75 line-through">{d.from}</span>
                        <ArrowRight className="w-2.5 h-2.5 shrink-0" />
                        <span className="font-semibold">{d.to}</span>
                      </span>
                    </FluentBadge>
                  ))}
                </div>
              )}
            </div>
          </div>
        </div>

        <div className="flex items-center gap-2 shrink-0">
          <span className="text-xs font-semibold tabular-nums text-[var(--text)] whitespace-nowrap hidden sm:inline">
            {rightMeta}
          </span>
          {!isSaved && (
            <button
              type="button"
              onClick={() => onChange({ expanded: !draft.expanded })}
              className="btn-subtle !h-7 !w-7 !p-0 shrink-0"
              aria-label={draft.expanded ? t('subs.llm.collapse') : t('subs.llm.expand')}
              title={draft.expanded ? t('subs.llm.collapse') : t('subs.llm.expand')}
            >
              {draft.expanded ? (
                <ChevronUp className="w-4 h-4" />
              ) : (
                <ChevronDown className="w-4 h-4" />
              )}
            </button>
          )}
        </div>
      </div>

      {/* Inline Execution Error */}
      {isErr && draft.execError && (
        <div className="mx-3.5 mb-3 rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-[11px] text-red-600 dark:text-red-300 break-all">
          {draft.execError}
        </div>
      )}

      {/* Expanded Inline Editor */}
      {draft.expanded && !isSaved && (
        <div className="px-3 pb-3 pt-2.5 border-t border-[var(--border)]/70 space-y-2.5 text-xs">
          {/* Action Switcher */}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1 max-w-full overflow-x-auto no-scrollbar sm:flex-wrap sm:overflow-visible p-0.5 rounded-lg border border-[var(--border)] bg-[var(--surface)]/70">
              {availableActions.map((act) => {
                const active = draft.action === act
                return (
                  <button
                    key={act}
                    type="button"
                    disabled={saving}
                    onClick={() => handleActionSwitch(act)}
                    className={`px-2 py-1 rounded-md text-[11px] font-medium transition-colors cursor-pointer whitespace-nowrap shrink-0 ${
                      active
                        ? 'bg-[var(--surface-active)] text-[var(--text)] shadow-xs'
                        : 'text-[var(--text-muted)] hover:text-[var(--text)]'
                    }`}
                  >
                    {t(`subs.llm.badge.${act}`)}
                  </button>
                )
              })}
            </div>

            {onOpenFullForm && (draft.action === 'create_subscription' || draft.action === 'add_bill') && (
              <button
                type="button"
                disabled={saving}
                onClick={onOpenFullForm}
                className="inline-flex items-center gap-1 text-[11px] text-[var(--accent)] hover:underline cursor-pointer"
              >
                <span>{t('subs.llm.openFullForm')}</span>
                <ExternalLink className="w-3 h-3" />
              </button>
            )}
          </div>

          {/* Linked Subscription Selector for add_bill / update_subscription */}
          {(draft.action === 'add_bill' || draft.action === 'update_subscription') && (
            <div className="space-y-2">
              <FormField label={t('bills.modal.linkedSub')}>
                <FluentSelect
                  size="sm"
                  disabled={saving}
                  value={draft.matchedSubId}
                  onChange={(val) =>
                    onChange({
                      matchedSubId: val,
                      ...(val === 'standalone'
                        ? { advanceRenewal: false, updateDefault: false }
                        : draft.action === 'add_bill'
                          ? { advanceRenewal: true }
                          : {}),
                    })
                  }
                  options={[
                    ...(draft.action === 'add_bill'
                      ? [{ value: 'standalone', label: t('bills.modal.standaloneOption') }]
                      : []),
                    ...existingSubs.map((it) => ({ value: it.id, label: it.name })),
                  ]}
                />
              </FormField>

              {draft.action === 'add_bill' && draft.matchedSubId !== 'standalone' && (
                <div className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/70 px-3 py-2 flex flex-wrap items-center gap-x-5 gap-y-2">
                  <FluentToggle
                    id={`adv-${draft.localId}`}
                    checked={draft.advanceRenewal}
                    onChange={(checked) => onChange({ advanceRenewal: checked })}
                    label={t('subs.llm.advanceRenewal')}
                  />
                  <FluentToggle
                    id={`upd-def-${draft.localId}`}
                    checked={draft.updateDefault}
                    onChange={(checked) => onChange({ updateDefault: checked })}
                    label={t('subs.llm.updateDefault')}
                  />
                </div>
              )}
            </div>
          )}

          {/* Common Core Fields */}
          <div className={`grid grid-cols-2 ${draft.action === 'update_subscription' ? 'lg:grid-cols-3' : 'lg:grid-cols-4'} gap-2 sm:gap-2.5`}>
            {draft.action !== 'update_subscription' && (
              <FormField className="col-span-2 lg:col-span-1" label={t('subs.llm.preview.name')}>
                <input
                  type="text"
                  className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs"
                  value={draft.name}
                  disabled={saving}
                  onChange={(e) => onChange({ name: e.target.value })}
                />
              </FormField>
            )}
            <FormField label={t('subs.llm.preview.vendor')}>
              <input
                type="text"
                className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs"
                value={draft.vendor}
                disabled={saving}
                onChange={(e) => onChange({ vendor: e.target.value })}
              />
            </FormField>
            <FormField label={t('subs.llm.preview.category')}>
              <FluentSelect
                size="sm"
                disabled={saving}
                value={draft.category}
                onChange={(val) => onChange({ category: val })}
                options={BILL_CATEGORIES.filter((c) => c !== 'all').map((c) => ({
                  value: c,
                  label: t(`cat_${c}`),
                }))}
              />
            </FormField>
            <FormField label={t('subs.llm.preview.currency')}>
              <FluentSelect
                size="sm"
                disabled={saving}
                value={(draft.currency || 'CNY').toUpperCase()}
                onChange={(val) => onChange({ currency: val })}
                options={getCurrencyOptions(lang, false, draft.currency)}
              />
            </FormField>
          </div>

          {/* Subscription Fields */}
          {hasSubFields && (
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/55 p-2.5 space-y-2">
              <div className="text-[10.5px] font-semibold text-[var(--text-secondary)]">
                {t('subs.llm.sectionSub')}
              </div>
              <div className="grid grid-cols-2 lg:grid-cols-4 gap-2 sm:gap-2.5">
                <FormField label={t('subs.llm.preview.amount')}>
                  <input
                    type="number"
                    step="any"
                    min="0"
                    className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                    value={draft.amount}
                    disabled={saving}
                    onChange={(e) => onChange({ amount: e.target.value })}
                  />
                </FormField>
                <FormField label={t('subs.llm.preview.cycle')}>
                  <FluentSelect
                    size="sm"
                    disabled={saving}
                    value={draft.billingCycle}
                    onChange={(val) => onChange({ billingCycle: val })}
                    options={CYCLES.map((c) => ({ value: c, label: t(`cyc_${c}`) }))}
                  />
                </FormField>
                <FormField label={t('subs.llm.preview.nextRenewal')}>
                  <input
                    type="date"
                    className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                    value={draft.nextRenewalDate}
                    disabled={saving}
                    onChange={(e) => onChange({ nextRenewalDate: e.target.value })}
                  />
                </FormField>
                <FormField label={t('subs.llm.preview.status')}>
                  <FluentSelect
                    size="sm"
                    disabled={saving}
                    value={draft.status || 'active'}
                    onChange={(val) => onChange({ status: val })}
                    options={[
                      { value: 'active', label: t('subs.plans.statusActive') },
                      { value: 'paused', label: t('subs.plans.statusPaused') },
                      { value: 'retired', label: t('subs.plans.statusRetired') },
                    ]}
                  />
                </FormField>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                <FluentToggle
                  id={`ar-${draft.localId}`}
                  checked={draft.autoRenew}
                  onChange={(checked) => onChange({ autoRenew: checked })}
                  label={t('subs.llm.autoRenew')}
                />
                {draft.billingCycle === 'custom' && (
                  <div className="flex items-center gap-1.5">
                    <span className="text-[11px] text-[var(--text-muted)]">
                      {t('subs.llm.customMonths')}
                    </span>
                    <input
                      type="number"
                      min="1"
                      className="input !h-7 !py-0 !w-16 text-xs tabular-nums"
                      value={draft.customCycleMonths}
                      disabled={saving}
                      onChange={(e) => onChange({ customCycleMonths: e.target.value })}
                    />
                  </div>
                )}
              </div>
              {draft.category === 'vps' && (
                <div className="grid grid-cols-2 lg:grid-cols-4 gap-2 sm:gap-2.5 pt-2 border-t border-[var(--border)]/60">
                  <FormField label={t('subs.modal.trafficQuota')}>
                    <input
                      type="number"
                      step="any"
                      min="0"
                      className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                      placeholder={t('subs.modal.trafficQuotaPlaceholder')}
                      value={draft.trafficQuotaGb}
                      disabled={saving}
                      onChange={(e) => onChange({ trafficQuotaGb: e.target.value })}
                    />
                  </FormField>
                  <FormField label={t('subs.modal.resetDay')}>
                    <input
                      type="number"
                      min="1"
                      max="31"
                      className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                      value={draft.trafficResetDay}
                      disabled={saving}
                      onChange={(e) => onChange({ trafficResetDay: e.target.value })}
                    />
                  </FormField>
                  <FormField label={t('subs.modal.direction')}>
                    <FluentSelect
                      size="sm"
                      disabled={saving}
                      value={draft.trafficMode || 'both'}
                      onChange={(val) => onChange({ trafficMode: val })}
                      options={[
                        { value: 'both', label: t('subs.modal.dirBoth') },
                        { value: 'tx', label: t('subs.modal.dirTx') },
                        { value: 'rx', label: t('subs.modal.dirRx') },
                        { value: 'max', label: t('subs.modal.dirMax') },
                      ]}
                    />
                  </FormField>
                  <FormField label={t('subs.modal.promNode')}>
                    <input
                      type="text"
                      className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs"
                      placeholder="jp-tyo-01"
                      value={draft.prometheusNode}
                      disabled={saving}
                      onChange={(e) => onChange({ prometheusNode: e.target.value })}
                    />
                  </FormField>
                </div>
              )}
            </div>
          )}

          {/* Bill Fields */}
          {hasBillFields && (
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/55 p-2.5 space-y-2">
              <div className="text-[10.5px] font-semibold text-[var(--text-secondary)]">
                {t('subs.llm.sectionBill')}
              </div>
              <div className="grid grid-cols-2 lg:grid-cols-4 gap-2 sm:gap-2.5">
                <FormField label={t('bills.modal.listAmount')}>
                  <input
                    type="number"
                    step="any"
                    min="0"
                    className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                    value={draft.listAmount}
                    disabled={saving}
                    onChange={(e) => handleBillAmountChange('list', e.target.value)}
                  />
                </FormField>
                <FormField label={t('bills.modal.discount')}>
                  <input
                    type="number"
                    step="any"
                    min="0"
                    className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                    value={draft.discountAmount}
                    disabled={saving}
                    onChange={(e) => handleBillAmountChange('discount', e.target.value)}
                  />
                </FormField>
                <FormField label={t('bills.modal.paidAmount')}>
                  <input
                    type="number"
                    step="any"
                    min="0"
                    className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                    value={draft.paidAmount}
                    disabled={saving}
                    onChange={(e) => handleBillAmountChange('paid', e.target.value)}
                  />
                </FormField>
                <FormField label={t('bills.modal.paidDate')}>
                  <input
                    type="date"
                    className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                    value={draft.paidDate}
                    disabled={saving}
                    onChange={(e) => onChange({ paidDate: e.target.value })}
                  />
                </FormField>
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                <FormField label={t('bills.colNotes')}>
                  <input
                    type="text"
                    className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs"
                    value={draft.promoNote}
                    disabled={saving}
                    placeholder={t('subs.renew.promoPh')}
                    onChange={(e) => onChange({ promoNote: e.target.value })}
                  />
                </FormField>
                {draft.category === 'electricity' ? (
                  <FormField label={t('subs.llm.preview.usage')}>
                    <input
                      type="number"
                      step="any"
                      min="0"
                      className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                      value={draft.usageKWh}
                      disabled={saving}
                      onChange={(e) => onChange({ usageKWh: e.target.value })}
                    />
                  </FormField>
                ) : (
                  <FormField label={t('bills.modal.notes')}>
                    <input
                      type="text"
                      className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs"
                      value={draft.notes}
                      disabled={saving}
                      onChange={(e) => onChange({ notes: e.target.value })}
                    />
                  </FormField>
                )}
              </div>
              {draft.category === 'electricity' && (
                <div className="pt-2 border-t border-[var(--border)]/60 space-y-2">
                  <FluentToggle
                    id={`elec-ytd-${draft.localId}`}
                    checked={draft.syncElecYtd}
                    onChange={(checked) => onChange({ syncElecYtd: checked })}
                    label={t('subs.llm.syncElecYtdLabel')}
                  />
                  {draft.syncElecYtd && (
                    <div className="grid grid-cols-2 sm:grid-cols-3 gap-2">
                      <FormField className="col-span-2 sm:col-span-1" label={t('subs.llm.ytdKwhLabel')}>
                        <input
                          type="number"
                          step="any"
                          min="0"
                          className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                          value={draft.ytdCumulativeKWh}
                          disabled={saving}
                          onChange={(e) => onChange({ ytdCumulativeKWh: e.target.value })}
                        />
                      </FormField>
                      <FormField label={t('subs.llm.ytdYearLabel')}>
                        <input
                          type="number"
                          min="2000"
                          max="2100"
                          className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                          value={draft.ytdYear}
                          disabled={saving}
                          onChange={(e) => onChange({ ytdYear: e.target.value })}
                        />
                      </FormField>
                      <FormField label={t('subs.llm.ytdMonthLabel')}>
                        <input
                          type="number"
                          min="1"
                          max="12"
                          className="input !h-8 !min-h-0 !py-1 !px-2.5 text-xs tabular-nums"
                          value={draft.ytdMonth}
                          disabled={saving}
                          onChange={(e) => onChange({ ytdMonth: e.target.value })}
                        />
                      </FormField>
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          {draft.matchReason && (
            <div className="text-[11px] text-[var(--text-muted)]">
              {t('subs.llm.matchReasonPrefix')}
              {draft.matchReason}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
