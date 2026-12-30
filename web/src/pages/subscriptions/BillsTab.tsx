import React, { useMemo, useState } from 'react'
import {
  Plus,
  Sparkles,
  RefreshCw,
  Pencil,
  Trash2,
  Search,
  X,
  Wallet,
  Tag,
  Receipt,
} from 'lucide-react'
import { fmtFXRate, fmtMoney, getRedTeaUnitScale, localMonthISO, toRedTeaBottles } from '../../lib/api'
import { formatVendor } from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
import { FluentBadge, FluentSelect, EmptyState } from '../../components/FluentUI'
import { KpiCard } from '../../components/PagePrimitives'
import { BILL_CATEGORIES, type SubscriptionItem, type BillItem, type BillsSummary } from './types'

interface BillsTabProps {
  lang: Lang
  items: SubscriptionItem[]
  bills: BillItem[]
  summary: BillsSummary
  baseCur: string
  redTeaPrice: number
  loading: boolean
  showSmartEntry?: boolean
  getLiveRate?: (fromCur: string, toCur: string) => number
  subFilter: string
  onSubFilterChange: (v: string) => void
  categoryFilter?: string
  onCategoryFilterChange?: (v: string) => void
  query?: string
  onQueryChange?: (v: string) => void
  onCreateBill: (presetSubId?: string) => void
  onOpenLLM: () => void
  onEditBill: (b: BillItem) => void
  onDeleteBill: (b: BillItem) => void
}

export const BillsTab: React.FC<BillsTabProps> = ({
  lang,
  items,
  bills,
  summary,
  baseCur,
  redTeaPrice,
  loading,
  showSmartEntry = false,
  getLiveRate,
  subFilter,
  onSubFilterChange,
  categoryFilter: controlledCategory,
  onCategoryFilterChange,
  query: controlledQuery,
  onQueryChange,
  onCreateBill,
  onOpenLLM,
  onEditBill,
  onDeleteBill,
}) => {
  const { t } = createTranslator(lang)
  const [innerCategory, setInnerCategory] = useState('all')
  const [monthFilter, setMonthFilter] = useState('')
  const [innerQuery, setInnerQuery] = useState('')
  const categoryFilter = controlledCategory ?? innerCategory
  const setCategoryFilter = onCategoryFilterChange ?? setInnerCategory
  const query = controlledQuery ?? innerQuery
  const setQuery = onQueryChange ?? setInnerQuery

  const categoryFilterOptions = useMemo(
    () =>
      BILL_CATEGORIES.map((c) => ({
        value: c,
        label: c === 'all' ? t('bills.allCategories') : t(`cat_${c}`),
      })),
    [lang],
  )

  const monthFilterOptions = useMemo(() => {
    const months = new Set<string>()
    months.add(localMonthISO())
    for (const b of bills) {
      const m = String(b.paid_date || '').slice(0, 7)
      if (/^\d{4}-\d{2}$/.test(m)) months.add(m)
    }
    return [
      { value: '', label: t('bills.allMonths') },
      ...[...months].sort((a, b) => b.localeCompare(a)).map((m) => ({ value: m, label: m })),
    ]
  }, [bills, lang])

  const filteredBills = useMemo(() => {
    const kw = query.trim().toLowerCase()
    return bills.filter((b) => {
      if (subFilter === 'standalone' && b.subscription_id) return false
      if (subFilter !== 'all' && subFilter !== 'standalone' && b.subscription_id !== subFilter) {
        return false
      }
      if (categoryFilter !== 'all' && b.category !== categoryFilter) return false
      if (monthFilter && !String(b.paid_date || '').startsWith(monthFilter)) return false
      if (!kw) return true
      const hay = [
        b.title,
        b.vendor,
        formatVendor(b.vendor, lang),
        b.category,
        t(`cat_${b.category}`),
        b.promo_note,
        b.notes,
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
      return hay.includes(kw)
    })
  }, [bills, subFilter, categoryFilter, monthFilter, query, lang])

  const filteredSubtotal = useMemo(
    () =>
      Math.round(
        filteredBills.reduce((acc, b) => {
          const base = Number(b.base_amount) || 0
          if (base <= 0) return acc
          const rowBaseCur = String(b.base_currency || baseCur).toUpperCase()
          const targetCur = baseCur.toUpperCase()
          if (rowBaseCur === targetCur) return acc + base
          const rate = getLiveRate ? getLiveRate(rowBaseCur, targetCur) : 0
          return acc + (rate > 0 ? base * rate : base)
        }, 0) * 100,
      ) / 100,
    [filteredBills, baseCur, getLiveRate],
  )

  const filteredDiscount = useMemo(
    () =>
      Math.round(
        filteredBills.reduce((acc, b) => {
          const disc = Number(b.discount_amount) || 0
          if (disc <= 0) return acc
          const rowBaseCur = String(b.base_currency || baseCur).toUpperCase()
          const targetCur = baseCur.toUpperCase()
          const fx = Number(b.fx_rate) || 0
          const paid = Number(b.paid_amount) || 0
          const base = Number(b.base_amount) || 0
          const discInRowBase = fx > 0 ? disc * fx : paid > 0 && base > 0 ? disc * (base / paid) : disc
          if (rowBaseCur === targetCur) return acc + discInRowBase
          const rate = getLiveRate ? getLiveRate(rowBaseCur, targetCur) : 0
          return acc + (rate > 0 ? discInRowBase * rate : discInRowBase)
        }, 0) * 100,
      ) / 100,
    [filteredBills, baseCur, getLiveRate],
  )

  const filteredSubName = useMemo(() => {
    if (subFilter === 'all' || subFilter === 'standalone') return ''
    return items.find((it) => it.id === subFilter)?.name || ''
  }, [subFilter, items])

  const hasFilter =
    subFilter !== 'all' || categoryFilter !== 'all' || Boolean(monthFilter) || Boolean(query.trim())

  const clearFilters = () => {
    onSubFilterChange('all')
    setCategoryFilter('all')
    setMonthFilter('')
    setQuery('')
  }

  return (
    <div className="space-y-3.5 sm:space-y-4">
      {/* Row 1: 3 Summary KPI Cards (compact 1+2 grid on mobile) */}
      <div className="grid grid-cols-2 sm:grid-cols-3 gap-2.5 sm:gap-3.5 items-stretch">
        <KpiCard
          className="col-span-2 sm:col-span-1"
          label={t('bills.kpiMonthPaid')}
          value={fmtMoney(summary.month_paid, baseCur, lang)}
          icon={Wallet}
          title={
            baseCur === 'RTB'
              ? t('bills.kpiRtbCaseHint')
              : t('bills.kpiRtbPriceHint', { price: fmtMoney(redTeaPrice, baseCur, lang) })
          }
          sub={
            <span>
              {baseCur === 'RTB'
                ? getRedTeaUnitScale() === 'auto' && Math.round(Math.abs(summary.month_paid) * 10) / 10 >= 24
                  ? t('bills.kpiBottlesEq', { count: Math.round(Math.abs(summary.month_paid)) })
                  : t('bills.kpiCasesEq', { cases: (summary.month_paid / 24).toFixed(1) })
                : t('bills.kpiBottlesEq', { count: toRedTeaBottles(summary.month_paid, redTeaPrice) })}
              {summary.month_pending_estimate > 0 && (
                <span>
                  {' '}·{' '}
                  {t('bills.kpiPending', {
                    amount: fmtMoney(summary.month_pending_estimate, baseCur, lang),
                  })}
                </span>
              )}
            </span>
          }
        />

        <KpiCard
          label={t('bills.kpiSaved')}
          value={fmtMoney(summary.total_discount, baseCur, lang)}
          icon={Tag}
          iconBgClass="bg-emerald-500/12"
          iconClassName="text-emerald-600 dark:text-emerald-400"
          valueClassName="text-emerald-600 dark:text-emerald-400"
          sub={
            summary.total_discount > 0
              ? baseCur === 'RTB'
                ? getRedTeaUnitScale() === 'auto' && Math.round(Math.abs(summary.total_discount) * 10) / 10 >= 24
                  ? t('bills.kpiSavedBottles', { count: Math.round(Math.abs(summary.total_discount)) })
                  : t('bills.kpiSavedCases', { cases: (summary.total_discount / 24).toFixed(1) })
                : t('bills.kpiSavedBottles', {
                    count: toRedTeaBottles(summary.total_discount, redTeaPrice),
                  })
              : t('bills.kpiNoDiscounts')
          }
        />

        <KpiCard
          label={t('bills.kpiCount')}
          value={summary.count}
          icon={Receipt}
          iconBgClass="bg-blue-500/12"
          iconClassName="text-blue-600 dark:text-blue-400"
          sub={t('bills.kpiTotalPaid', { amount: fmtMoney(summary.total_paid, baseCur, lang) })}
        />
      </div>

      <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 sm:gap-3">
        <div
          className={`gap-2 sm:flex sm:w-auto ${
            showSmartEntry ? 'grid grid-cols-2' : 'grid grid-cols-1'
          }`}
        >
          <button
            type="button"
            onClick={() => onCreateBill(subFilter !== 'all' && subFilter !== 'standalone' ? subFilter : '')}
            className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs whitespace-nowrap rounded-md justify-center"
          >
            <Plus className="w-3.5 h-3.5 shrink-0" />
            <span>{t('bills.addBtn')}</span>
          </button>
          {showSmartEntry && (
            <button
              type="button"
              onClick={onOpenLLM}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs whitespace-nowrap rounded-md justify-center !border-violet-500/40 !text-violet-600 dark:!text-violet-400 hover:!bg-violet-500/10"
            >
              <Sparkles className="w-3.5 h-3.5 shrink-0" />
              <span>{t('llmEntry')}</span>
            </button>
          )}
        </div>
      </div>

      <div className="card p-3 sm:p-3.5 space-y-2.5">
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative w-full sm:flex-1 sm:min-w-[180px]">
            <Search className="w-3.5 h-3.5 absolute left-2.5 top-1/2 -translate-y-1/2 text-[var(--text-muted)] pointer-events-none" />
            <input
              className="input !h-8 !min-h-0 !pl-8 !pr-7 text-xs"
              placeholder={t('bills.searchPlaceholder')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery('')}
                className="p-0.5 rounded-md absolute right-2 top-1/2 -translate-y-1/2 text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-2)] cursor-pointer"
                aria-label={t('bills.clearSearch')}
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </div>

          <FluentSelect
            value={subFilter}
            onChange={onSubFilterChange}
            size="sm"
            className="w-full sm:w-[172px] shrink-0"
            options={[
              { value: 'all', label: t('bills.allBills') },
              { value: 'standalone', label: t('bills.standaloneOnly') },
              ...items.map((it) => ({ value: it.id, label: it.name })),
            ]}
          />

          <div className="grid grid-cols-2 gap-2 w-full sm:flex sm:w-auto sm:shrink-0">
            <FluentSelect
              value={categoryFilter}
              onChange={setCategoryFilter}
              size="sm"
              className="w-full sm:w-[136px] shrink-0"
              options={categoryFilterOptions}
            />

            <FluentSelect
              value={monthFilter}
              onChange={setMonthFilter}
              size="sm"
              className="w-full sm:w-[136px] shrink-0"
              options={monthFilterOptions}
            />
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 pt-2 border-t border-[var(--border)]/70 text-xs">
          <div className="flex flex-wrap items-center gap-2 text-[var(--text-muted)]">
            <span className="whitespace-nowrap">
              {t('bills.showing')}{' '}
              <strong className="text-[var(--text)] tabular-nums">{filteredBills.length}</strong>{' '}
              {t('bills.unit')}
            </span>
            {filteredSubName && (
              <FluentBadge color="brand" appearance="tint" className="whitespace-nowrap">
                <span>{filteredSubName}</span>
                <button
                  type="button"
                  onClick={() => onSubFilterChange('all')}
                  className="ml-1 hover:opacity-75 cursor-pointer"
                  aria-label={t('bills.clearSubFilter')}
                >
                  <X className="w-3 h-3" />
                </button>
              </FluentBadge>
            )}
            {hasFilter && (
              <button
                type="button"
                onClick={clearFilters}
                className="text-[var(--accent)] hover:underline cursor-pointer whitespace-nowrap"
              >
                {t('bills.clearFilters')}
              </button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-x-3.5 gap-y-0.5 tabular-nums">
            <div className="whitespace-nowrap">
              <span className="text-[var(--text-muted)] mr-1">
                {t('bills.paidSubtotal')}:
              </span>
              <span className="font-bold text-[var(--accent)]">
                {fmtMoney(filteredSubtotal, baseCur, lang)}
              </span>
            </div>
            {filteredDiscount > 0 && (
              <div className="whitespace-nowrap">
                <span className="text-[var(--text-muted)] mr-1">
                  {t('bills.discountSubtotal')}:
                </span>
                <span className="font-bold text-emerald-600 dark:text-emerald-400">
                  -{fmtMoney(filteredDiscount, baseCur, lang)}
                </span>
              </div>
            )}
          </div>
        </div>
      </div>

      <div className="card overflow-hidden">
        <div className="sm:hidden divide-y divide-[var(--border)]">
          {loading && bills.length === 0 ? (
            <div className="px-4 py-10 text-center text-xs text-[var(--text-muted)]">
              <RefreshCw className="w-3.5 h-3.5 animate-spin inline mr-2 text-[var(--accent)]" />
              {t('loading')}
            </div>
          ) : filteredBills.length === 0 ? (
            <div className="px-3.5 py-8">
              <EmptyState
                icon={Receipt}
                title={t('bills.emptyTitle')}
                description={t('bills.emptyDesc')}
                action={
                  <button type="button" onClick={() => onCreateBill()} className="btn-primary text-xs h-8">
                    <Plus className="w-3.5 h-3.5" />
                    <span>{t('bills.addBtn')}</span>
                  </button>
                }
              />
            </div>
          ) : (
            filteredBills.map((b) => {
              const hasDisc = Number(b.discount_amount) > 0
              const paidDate = b.paid_date || b.created_at?.slice(0, 10) || '—'
              return (
                <div key={`m-${b.id}`} className="p-3 space-y-1.5">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-1 min-w-0">
                        <span className="font-semibold text-[13px] text-[var(--text)] truncate max-w-full">
                          {b.title}
                        </span>
                        <FluentBadge
                          color={b.subscription_id ? 'info' : 'violet'}
                          appearance="tint"
                          className="!text-[10px] !px-1.5 !py-0 shrink-0"
                        >
                          {b.subscription_id ? t('bills.badgeSub') : t('bills.badgeOneOff')}
                        </FluentBadge>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--text-muted)] tabular-nums">
                        <span>{paidDate}</span>
                        {b.category && (
                          <FluentBadge color="neutral" appearance="tint" className="!text-[10px] !px-1.5 !py-0">
                            {t(`cat_${b.category}`)}
                          </FluentBadge>
                        )}
                        {b.vendor && <span className="truncate">{formatVendor(b.vendor, lang)}</span>}
                      </div>
                    </div>
                    <div className="text-right tabular-nums shrink-0">
                      <div className="font-bold text-[13px] text-[var(--text)]">
                        {fmtMoney(b.paid_amount, b.currency, lang)}
                      </div>
                      {hasDisc && (
                        <div className="text-[10px] text-emerald-600 dark:text-emerald-400">
                          -{fmtMoney(b.discount_amount, b.currency, lang)}
                        </div>
                      )}
                      {b.currency &&
                        b.currency.toUpperCase() !== (b.base_currency || baseCur).toUpperCase() &&
                        Number(b.base_amount) > 0 && (
                          <div className="text-[10px] text-[var(--text-muted)]">
                            ≈ {fmtMoney(b.base_amount, b.base_currency || baseCur, lang)}
                          </div>
                        )}
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2 pt-1.5 border-t border-[var(--border)]/60">
                    <div className="flex flex-wrap items-center gap-1.5 min-w-[120px] max-w-full flex-1">
                      {b.usage_kwh && b.usage_kwh > 0 ? (
                        <span className="shrink-0 px-1.5 py-0 rounded text-[10px] font-medium tabular-nums bg-amber-500/12 text-amber-700 dark:text-amber-300 border border-amber-500/20">
                          {Number(b.usage_kwh).toFixed(1)} kWh
                        </span>
                      ) : null}
                      {b.promo_note && (
                        <FluentBadge color="warning" appearance="tint" className="!text-[10px] shrink-0 whitespace-nowrap">
                          <Tag className="w-2.5 h-2.5" />
                          <span>{b.promo_note}</span>
                        </FluentBadge>
                      )}
                      {b.notes && (
                        <span className="text-[11px] text-[var(--text-muted)] truncate">
                          {b.notes}
                        </span>
                      )}
                    </div>
                    <div className="inline-flex items-center gap-1 shrink-0 ml-auto">
                      <button
                        type="button"
                        onClick={() => onEditBill(b)}
                        className="!h-7 !min-h-0 w-7 !p-0 inline-flex items-center justify-center rounded-md hover:bg-[var(--surface-2)] text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer"
                        title={t('edit')}
                        aria-label={t('edit')}
                      >
                        <Pencil className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => onDeleteBill(b)}
                        className="!h-7 !min-h-0 w-7 !p-0 inline-flex items-center justify-center rounded-md hover:bg-red-500/15 text-red-500 cursor-pointer"
                        title={t('delete')}
                        aria-label={t('delete')}
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  </div>
                </div>
              )
            })
          )}
        </div>

        <div className="hidden sm:block overflow-x-auto">
          <table className="w-full min-w-[800px] text-sm">
            <thead className="bg-[var(--surface-2)]/80 text-xs text-[var(--text-muted)]">
              <tr>
                <th className="text-left px-3.5 py-2 font-medium whitespace-nowrap">{t('bills.colPaidDate')}</th>
                <th className="text-left px-3 py-2 font-medium whitespace-nowrap">{t('bills.colTitle')}</th>
                <th className="text-left px-3 py-2 font-medium whitespace-nowrap">{t('bills.colPeriod')}</th>
                <th className="text-right px-3 py-2 font-medium whitespace-nowrap">{t('bills.colListDiscount')}</th>
                <th className="text-right px-3 py-2 font-medium whitespace-nowrap">{t('bills.colPaid')}</th>
                <th className="text-left px-3 py-2 font-medium whitespace-nowrap">{t('bills.colNotes')}</th>
                <th className="text-right px-3.5 py-2 font-medium whitespace-nowrap">{t('bills.colActions')}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--border)]">
              {loading && bills.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-4 py-10 text-center text-xs text-[var(--text-muted)]">
                    <RefreshCw className="w-3.5 h-3.5 animate-spin inline mr-2 text-[var(--accent)]" />
                    {t('loading')}
                  </td>
                </tr>
              ) : filteredBills.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-4 py-8">
                    <EmptyState
                      icon={Receipt}
                      title={t('bills.emptyTitle')}
                      description={t('bills.emptyDesc')}
                      action={
                        <button type="button" onClick={() => onCreateBill()} className="btn-primary text-xs h-8">
                          <Plus className="w-3.5 h-3.5" />
                          <span>{t('bills.addBtn')}</span>
                        </button>
                      }
                    />
                  </td>
                </tr>
              ) : (
                filteredBills.map((b) => {
                  const hasDisc = Number(b.discount_amount) > 0
                  const billMeta = [
                    formatVendor(b.vendor, lang),
                    b.category ? t(`cat_${b.category}`) : '',
                  ]
                    .filter(Boolean)
                    .join(' · ')
                  return (
                    <tr key={b.id} className="hover:bg-[var(--surface-2)]/45 transition-colors">
                      <td className="px-3.5 py-2 text-xs tabular-nums whitespace-nowrap font-medium">
                        {b.paid_date || b.created_at?.slice(0, 10) || '—'}
                      </td>
                      <td className="px-3 py-2 min-w-[180px] max-w-[230px]">
                        <div className="flex items-center gap-1.5 min-w-0">
                          <span
                            className="font-semibold text-[13px] text-[var(--text)] truncate"
                            title={b.title}
                          >
                            {b.title}
                          </span>
                          <FluentBadge
                            color={b.subscription_id ? 'info' : 'violet'}
                            appearance="tint"
                            className="!text-[10px] !px-1.5 !py-0 shrink-0 whitespace-nowrap"
                          >
                            {b.subscription_id ? t('bills.badgeSub') : t('bills.badgeOneOff')}
                          </FluentBadge>
                        </div>
                        {(billMeta || (b.usage_kwh && b.usage_kwh > 0)) && (
                          <div className="flex items-center gap-1.5 min-w-0 mt-0.5">
                            {billMeta && (
                              <span
                                className="text-[11.5px] text-[var(--text-muted)] truncate"
                                title={billMeta}
                              >
                                {billMeta}
                              </span>
                            )}
                            {b.usage_kwh && b.usage_kwh > 0 ? (
                              <span className="shrink-0 px-1.5 py-0 rounded text-[10px] font-medium tabular-nums bg-amber-500/12 text-amber-700 dark:text-amber-300 border border-amber-500/20">
                                {Number(b.usage_kwh).toFixed(1)} kWh
                              </span>
                            ) : null}
                          </div>
                        )}
                      </td>
                      <td className="px-3 py-2 text-[11.5px] tabular-nums text-[var(--text-muted)] whitespace-nowrap">
                        {b.period_start && b.period_end
                          ? `${b.period_start} → ${b.period_end}`
                          : b.period_start || b.period_end || '—'}
                      </td>
                      <td className="px-3 py-2 text-right text-xs tabular-nums whitespace-nowrap">
                        {hasDisc ? (
                          <div className="inline-flex flex-col items-end gap-0.5">
                            <span className="line-through text-[var(--text-muted)] text-[11px]">
                              {fmtMoney(b.list_amount, b.currency, lang)}
                            </span>
                            <FluentBadge color="success" appearance="tint" className="!text-[10px] !px-1.5 !py-0 whitespace-nowrap">
                              -{fmtMoney(b.discount_amount, b.currency, lang)}
                            </FluentBadge>
                          </div>
                        ) : (
                          <span className="text-[var(--text-muted)]">—</span>
                        )}
                      </td>
                      <td className="px-3 py-2 text-right text-xs tabular-nums whitespace-nowrap">
                        <div className="font-bold text-[13px]">{fmtMoney(b.paid_amount, b.currency, lang)}</div>
                        {b.currency &&
                          b.currency.toUpperCase() !== (b.base_currency || baseCur).toUpperCase() &&
                          Number(b.base_amount) > 0 && (
                            <div
                              className="text-[10px] text-[var(--text-muted)]"
                              title={
                                b.fx_source === 'manual'
                                  ? t('bills.fxManualHint')
                                  : t('bills.fxAutoHint')
                              }
                            >
                              ≈ {fmtMoney(b.base_amount, b.base_currency || baseCur, lang)}
                            {Number(b.fx_rate) > 0 ? ` @${fmtFXRate(b.fx_rate)}` : ''}
                          </div>
                        )}
                      </td>
                      <td className="px-3 py-2 text-xs max-w-[185px]">
                        <div className="flex items-center gap-1.5 min-w-0">
                          {b.promo_note && (
                            <FluentBadge color="warning" appearance="tint" className="!text-[10px] shrink-0 whitespace-nowrap">
                              <Tag className="w-2.5 h-2.5" />
                              <span>{b.promo_note}</span>
                            </FluentBadge>
                          )}
                          {b.notes && (
                            <span className="text-[var(--text-muted)] truncate" title={b.notes}>
                              {b.notes}
                            </span>
                          )}
                          {!b.promo_note && !b.notes && (
                            <span className="text-[var(--text-muted)]">—</span>
                          )}
                        </div>
                      </td>
                      <td className="px-3.5 py-2 text-right whitespace-nowrap">
                        <div className="inline-flex items-center gap-1">
                          <button
                            type="button"
                            onClick={() => onEditBill(b)}
                            className="!h-7 !min-h-0 w-7 !p-0 inline-flex items-center justify-center rounded-md hover:bg-[var(--surface-2)] text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer transition-colors"
                            title={t('edit')}
                          >
                            <Pencil className="w-3.5 h-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => onDeleteBill(b)}
                            className="!h-7 !min-h-0 w-7 !p-0 inline-flex items-center justify-center rounded-md hover:bg-red-500/15 text-red-500 cursor-pointer transition-colors"
                            title={t('delete')}
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </div>
                      </td>
                    </tr>
                  )
                })
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}
