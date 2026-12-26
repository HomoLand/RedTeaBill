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
import { fmtMoney, localMonthISO, toRedTeaBottles } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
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
  subFilter: string
  onSubFilterChange: (v: string) => void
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
  subFilter,
  onSubFilterChange,
  onCreateBill,
  onOpenLLM,
  onEditBill,
  onDeleteBill,
}) => {
  const t = (k: string) => translate(lang, k)
  const [categoryFilter, setCategoryFilter] = useState('all')
  const [monthFilter, setMonthFilter] = useState('')
  const [query, setQuery] = useState('')

  const categoryFilterOptions = useMemo(
    () =>
      BILL_CATEGORIES.map((c) => ({
        value: c,
        label: c === 'all' ? (lang === 'zh' ? '全部分类' : 'All Categories') : t(`cat_${c}`),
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
      { value: '', label: lang === 'zh' ? '全部月份' : 'All Months' },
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
      const hay = [b.title, b.vendor, b.category, t(`cat_${b.category}`), b.promo_note, b.notes]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
      return hay.includes(kw)
    })
  }, [bills, subFilter, categoryFilter, monthFilter, query, lang])

  const filteredSubtotal = useMemo(
    () =>
      Math.round(filteredBills.reduce((acc, b) => acc + (Number(b.base_amount) || 0), 0) * 100) /
      100,
    [filteredBills],
  )

  const filteredDiscount = useMemo(
    () =>
      Math.round(
        filteredBills.reduce((acc, b) => {
          const disc = Number(b.discount_amount) || 0
          if (disc <= 0) return acc
          const fx = Number(b.fx_rate) || 0
          if (fx > 0 && String(b.base_currency || '').toUpperCase() === baseCur.toUpperCase()) {
            return acc + disc * fx
          }
          const paid = Number(b.paid_amount) || 0
          const base = Number(b.base_amount) || 0
          return acc + (paid > 0 && base > 0 ? disc * (base / paid) : disc)
        }, 0) * 100,
      ) / 100,
    [filteredBills, baseCur],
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
    <div className="space-y-4">
      {/* Row 1: 3 Summary KPI Cards */}
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-4 items-stretch">
        <KpiCard
          label={lang === 'zh' ? '本月已实付（锁定）' : 'Paid This Month (Locked)'}
          value={fmtMoney(summary.month_paid, baseCur)}
          icon={Wallet}
          title={
            lang === 'zh'
              ? baseCur === 'RTB'
                ? '按 24 瓶/箱折算'
                : `按 1 瓶红茶 = ${fmtMoney(redTeaPrice, baseCur)} 折算`
              : baseCur === 'RTB'
              ? '24 bottles per case'
              : `1 black tea = ${fmtMoney(redTeaPrice, baseCur)}`
          }
          sub={
            <span>
              {baseCur === 'RTB'
                ? lang === 'zh'
                  ? `约合 ${(summary.month_paid / 24).toFixed(1)} 箱`
                  : `≈ ${(summary.month_paid / 24).toFixed(1)} cases`
                : lang === 'zh'
                ? `约合 ${toRedTeaBottles(summary.month_paid, redTeaPrice)} 瓶红茶`
                : `≈ ${toRedTeaBottles(summary.month_paid, redTeaPrice)} black teas`}
              {summary.month_pending_estimate > 0 && (
                <span>
                  {' '}·{' '}
                  {lang === 'zh'
                    ? `待付预估 ${fmtMoney(summary.month_pending_estimate, baseCur)}`
                    : `Pending ${fmtMoney(summary.month_pending_estimate, baseCur)}`}
                </span>
              )}
            </span>
          }
        />

        <KpiCard
          label={lang === 'zh' ? '累计优惠省下' : 'Total Saved'}
          value={fmtMoney(summary.total_discount, baseCur)}
          icon={Tag}
          iconBgClass="bg-emerald-500/12"
          iconClassName="text-emerald-600 dark:text-emerald-400"
          valueClassName="text-emerald-600 dark:text-emerald-400"
          sub={
            summary.total_discount > 0
              ? baseCur === 'RTB'
                ? lang === 'zh'
                  ? `省下约 ${(summary.total_discount / 24).toFixed(1)} 箱`
                  : `Saved ~${(summary.total_discount / 24).toFixed(1)} cases`
                : lang === 'zh'
                ? `省下约 ${toRedTeaBottles(summary.total_discount, redTeaPrice)} 瓶红茶`
                : `Saved ~${toRedTeaBottles(summary.total_discount, redTeaPrice)} black teas`
              : lang === 'zh'
              ? '暂无优惠抵扣记录'
              : 'No discounts recorded'
          }
        />

        <KpiCard
          label={lang === 'zh' ? '账单笔数' : 'Total Bills'}
          value={summary.count}
          icon={Receipt}
          iconBgClass="bg-blue-500/12"
          iconClassName="text-blue-600 dark:text-blue-400"
          sub={
            lang === 'zh'
              ? `累计实付 ${fmtMoney(summary.total_paid, baseCur)}`
              : `Total paid ${fmtMoney(summary.total_paid, baseCur)}`
          }
        />
      </div>

      {/* Row 2: Action Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => onCreateBill(subFilter !== 'all' && subFilter !== 'standalone' ? subFilter : '')}
            className="btn-primary h-9 text-xs"
          >
            <Plus className="w-4 h-4" />
            <span>{lang === 'zh' ? '记一笔账单' : 'Add Bill'}</span>
          </button>
          <button
            type="button"
            onClick={onOpenLLM}
            className="btn-secondary h-9 text-xs !border-violet-500/40 !text-violet-600 dark:!text-violet-400 hover:!bg-violet-500/10"
          >
            <Sparkles className="w-4 h-4" />
            <span>{lang === 'zh' ? 'AI 智能录入' : t('llmEntry')}</span>
          </button>
        </div>
        <span className="text-xs text-[var(--text-muted)]">
          {lang === 'zh'
            ? '独立记录每笔实付金额、优惠折扣、涨价或一次性支出，与订阅默认价解耦。'
            : 'Track actual payments, discounts, price changes, and standalone bills independently.'}
        </span>
      </div>

      {/* Row 3: Filter & Subtotal Card */}
      <div className="card p-4 space-y-3">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="relative flex-1 min-w-[200px]">
            <Search className="w-4 h-4 absolute left-3 top-1/2 -translate-y-1/2 text-[var(--text-muted)] pointer-events-none" />
            <input
              className="input h-9 !pl-9 !pr-8"
              placeholder={lang === 'zh' ? '搜索项目、厂商、优惠码或备注...' : 'Search title, vendor, promo, notes...'}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery('')}
                className="p-1 rounded-md absolute right-2 top-1/2 -translate-y-1/2 text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-2)] cursor-pointer"
                aria-label="Clear search"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </div>

          <FluentSelect
            value={subFilter}
            onChange={onSubFilterChange}
            size="md"
            className="w-[180px] shrink-0"
            options={[
              { value: 'all', label: lang === 'zh' ? '全部账单' : 'All Bills' },
              { value: 'standalone', label: lang === 'zh' ? '独立账单' : 'Standalone Only' },
              ...items.map((it) => ({ value: it.id, label: it.name })),
            ]}
          />

          <FluentSelect
            value={categoryFilter}
            onChange={setCategoryFilter}
            size="md"
            className="w-[144px] shrink-0"
            options={categoryFilterOptions}
          />

          <FluentSelect
            value={monthFilter}
            onChange={setMonthFilter}
            size="md"
            className="w-[144px] shrink-0"
            options={monthFilterOptions}
          />
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 pt-2.5 border-t border-[var(--border)]/70 text-xs">
          <div className="flex flex-wrap items-center gap-2 text-[var(--text-muted)]">
            <span>
              {lang === 'zh' ? '当前筛选命中' : 'Showing'}{' '}
              <strong className="text-[var(--text)] tabular-nums">{filteredBills.length}</strong>{' '}
              {lang === 'zh' ? '笔' : 'bills'}
            </span>
            {filteredSubName && (
              <FluentBadge color="brand" appearance="tint">
                <span>{filteredSubName}</span>
                <button
                  type="button"
                  onClick={() => onSubFilterChange('all')}
                  className="ml-1 hover:opacity-75 cursor-pointer"
                  aria-label="Clear subscription filter"
                >
                  <X className="w-3 h-3" />
                </button>
              </FluentBadge>
            )}
            {hasFilter && (
              <button
                type="button"
                onClick={clearFilters}
                className="text-[var(--accent)] hover:underline cursor-pointer"
              >
                {lang === 'zh' ? '重置筛选' : 'Clear filters'}
              </button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-4 tabular-nums">
            <div>
              <span className="text-[var(--text-muted)] mr-1.5">
                {lang === 'zh' ? '筛选实付小计' : 'Paid Subtotal'}:
              </span>
              <span className="font-bold text-[var(--accent)]">
                {fmtMoney(filteredSubtotal, baseCur)}
              </span>
            </div>
            {filteredDiscount > 0 && (
              <div>
                <span className="text-[var(--text-muted)] mr-1.5">
                  {lang === 'zh' ? '优惠小计' : 'Discount Subtotal'}:
                </span>
                <span className="font-bold text-emerald-600 dark:text-emerald-400">
                  -{fmtMoney(filteredDiscount, baseCur)}
                </span>
              </div>
            )}
          </div>
        </div>
      </div>

      {/* Row 4: Standalone Table Card */}
      <div className="card overflow-hidden">
        <div className="overflow-x-auto">
          <table className="w-full min-w-[840px] text-sm">
            <thead className="bg-[var(--surface-2)]/80 text-xs text-[var(--text-muted)]">
              <tr>
                <th className="text-left px-4 py-2.5 font-medium whitespace-nowrap">{lang === 'zh' ? '实付日期' : 'Paid Date'}</th>
                <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">{lang === 'zh' ? '项目 / 厂商' : 'Title / Vendor'}</th>
                <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">{lang === 'zh' ? '服务周期' : 'Period'}</th>
                <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">{lang === 'zh' ? '原价 / 优惠' : 'List / Discount'}</th>
                <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">{lang === 'zh' ? '实付金额' : 'Paid'}</th>
                <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">{lang === 'zh' ? '优惠 / 备注' : 'Promo / Notes'}</th>
                <th className="text-right px-4 py-2.5 font-medium whitespace-nowrap">{lang === 'zh' ? '操作' : 'Actions'}</th>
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
                      title={lang === 'zh' ? '暂无实付账单' : 'No bills yet'}
                      description={
                        lang === 'zh'
                          ? '续费订阅会自动生成实付账单，也可以左上角手动记一笔一次性支出。'
                          : 'Renewing a subscription logs a bill automatically, or add a standalone bill.'
                      }
                      action={
                        <button type="button" onClick={() => onCreateBill()} className="btn-primary text-xs h-8">
                          <Plus className="w-3.5 h-3.5" />
                          <span>{lang === 'zh' ? '记一笔账单' : 'Add Bill'}</span>
                        </button>
                      }
                    />
                  </td>
                </tr>
              ) : (
                filteredBills.map((b) => {
                  const hasDisc = Number(b.discount_amount) > 0
                  const billMeta = [b.vendor, b.category ? t(`cat_${b.category}`) : '']
                    .filter(Boolean)
                    .join(' · ')
                  return (
                    <tr key={b.id} className="hover:bg-[var(--surface-2)]/45 transition-colors">
                      <td className="px-4 py-2.5 text-xs tabular-nums whitespace-nowrap font-medium">
                        {b.paid_date || b.created_at?.slice(0, 10) || '—'}
                      </td>
                      <td className="px-3 py-2.5 min-w-[185px] max-w-[230px]">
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
                            {b.subscription_id
                              ? lang === 'zh' ? '订阅' : 'Sub'
                              : lang === 'zh' ? '独立' : 'One-off'}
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
                      <td className="px-3 py-2.5 text-[11.5px] tabular-nums text-[var(--text-muted)] whitespace-nowrap">
                        {b.period_start && b.period_end
                          ? `${b.period_start} → ${b.period_end}`
                          : b.period_start || b.period_end || '—'}
                      </td>
                      <td className="px-3 py-2.5 text-right text-xs tabular-nums whitespace-nowrap">
                        {hasDisc ? (
                          <div className="inline-flex flex-col items-end gap-0.5">
                            <span className="line-through text-[var(--text-muted)] text-[11px]">
                              {fmtMoney(b.list_amount, b.currency)}
                            </span>
                            <FluentBadge color="success" appearance="tint" className="!text-[10px] !px-1.5 !py-0 whitespace-nowrap">
                              -{fmtMoney(b.discount_amount, b.currency)}
                            </FluentBadge>
                          </div>
                        ) : (
                          <span className="text-[var(--text-muted)]">—</span>
                        )}
                      </td>
                      <td className="px-3 py-2.5 text-right text-xs tabular-nums whitespace-nowrap">
                        <div className="font-bold text-[13px]">{fmtMoney(b.paid_amount, b.currency)}</div>
                        {b.currency && b.currency !== baseCur && Number(b.base_amount) > 0 && (
                          <div
                            className="text-[10px] text-[var(--text-muted)] mt-0.5"
                            title={
                              b.fx_source === 'manual'
                                ? lang === 'zh' ? '手动锁定入账汇率' : 'Manually locked FX rate'
                                : lang === 'zh' ? '付款时锁定汇率' : 'Locked FX at payment'
                            }
                          >
                            ≈ {fmtMoney(b.base_amount, baseCur)}
                            {Number(b.fx_rate) > 0 ? ` @${Number(b.fx_rate).toFixed(2)}` : ''}
                          </div>
                        )}
                      </td>
                      <td className="px-3 py-2.5 text-xs max-w-[185px]">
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
                      <td className="px-4 py-2.5 text-right whitespace-nowrap">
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
