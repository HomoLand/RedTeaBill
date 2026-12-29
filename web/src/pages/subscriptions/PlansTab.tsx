import React, { useMemo, useState } from 'react'
import {
  Plus,
  Sparkles,
  Download,
  Upload,
  RefreshCw,
  Pencil,
  Trash2,
  History,
  Search,
  X,
  PackageOpen,
  Coffee,
  Wallet,
  CalendarClock,
  Layers,
} from 'lucide-react'
import { fmtMoney, fmtCurrencyUnit } from '../../lib/api'
import { formatVendor } from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
import { FluentBadge, FluentSelect, EmptyState } from '../../components/FluentUI'
import { KpiCard, SegmentedControl } from '../../components/PagePrimitives'
import {
  CATEGORIES,
  type SubscriptionItem,
  type StatusFilter,
  type SortField,
} from './types'

interface PlansTabProps {
  lang: Lang
  items: SubscriptionItem[]
  baseCur: string
  loading: boolean
  showSmartEntry?: boolean
  cat?: string
  onCatChange?: (c: string) => void
  q?: string
  onQChange?: (q: string) => void
  onCreate: () => void
  onOpenLLM: () => void
  onOpenImport: () => void
  onRenew: (it: SubscriptionItem) => void
  onViewBills: (it: SubscriptionItem) => void
  onEdit: (it: SubscriptionItem) => void
  onDelete: (it: SubscriptionItem) => void
}

export const PlansTab: React.FC<PlansTabProps> = ({
  lang,
  items,
  baseCur,
  loading,
  showSmartEntry = false,
  cat: controlledCat,
  onCatChange,
  q: controlledQ,
  onQChange,
  onCreate,
  onOpenLLM,
  onOpenImport,
  onRenew,
  onViewBills,
  onEdit,
  onDelete,
}) => {
  const { t } = createTranslator(lang)
  const [innerCat, setInnerCat] = useState<string>('all')
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all')
  const [innerQ, setInnerQ] = useState('')
  const [sortBy, setSortBy] = useState<SortField>('date')
  const cat = controlledCat ?? innerCat
  const setCat = onCatChange ?? setInnerCat
  const q = controlledQ ?? innerQ
  const setQ = onQChange ?? setInnerQ

  const plansSummary = useMemo(() => {
    let activeMonthly = 0
    let expiring30d = 0
    let urgent7d = 0
    let autoRenewCount = 0
    let activeCount = 0
    let pausedCount = 0
    let retiredCount = 0
    for (const it of items) {
      if (it.status === 'active') {
        activeCount++
        activeMonthly += Number(it.monthly_base_cost) || 0
        if (it.auto_renew) autoRenewCount++
        if (it.days_until !== null && it.days_until !== undefined && it.days_until <= 30) {
          expiring30d++
          if (it.days_until <= 7) urgent7d++
        }
      } else if (it.status === 'paused') {
        pausedCount++
      } else if (it.status === 'retired') {
        retiredCount++
      }
    }
    return {
      activeMonthly: Math.round(activeMonthly * 100) / 100,
      activeAnnual: Math.round(activeMonthly * 12 * 100) / 100,
      expiring30d,
      urgent7d,
      autoRenewCount,
      counts: { all: items.length, active: activeCount, paused: pausedCount, retired: retiredCount },
    }
  }, [items])

  const statusScoped = useMemo(
    () => (statusFilter === 'all' ? items : items.filter((it) => it.status === statusFilter)),
    [items, statusFilter],
  )

  const categoryCounts = useMemo(() => {
    const map: Record<string, number> = { all: statusScoped.length }
    for (const it of statusScoped) {
      map[it.category] = (map[it.category] || 0) + 1
    }
    return map
  }, [statusScoped])

  const filtered = useMemo(() => {
    const kw = q.trim().toLowerCase()
    const list = statusScoped.filter((it) => {
      if (cat !== 'all' && it.category !== cat) return false
      if (!kw) return true
      const hay = [
        it.name,
        it.vendor,
        formatVendor(it.vendor, lang),
        it.linked_entity,
        it.notes,
        it.category,
        t(`cat_${it.category}`),
        ...(Array.isArray(it.tags) ? it.tags : []),
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
      return hay.includes(kw)
    })
    return list.sort((a, b) => {
      if (sortBy === 'amount') return (b.monthly_base_cost || 0) - (a.monthly_base_cost || 0)
      if (sortBy === 'name') return String(a.name).localeCompare(String(b.name))
      return String(a.next_renewal_date || '9999-12-31').localeCompare(
        String(b.next_renewal_date || '9999-12-31'),
      )
    })
  }, [statusScoped, cat, q, sortBy, lang])

  const subtotalMonthly = useMemo(
    () => filtered.reduce((acc, it) => acc + (Number(it.monthly_base_cost) || 0), 0),
    [filtered],
  )
  const subtotalAnnual = useMemo(
    () => filtered.reduce((acc, it) => acc + (Number(it.annual_base_cost) || 0), 0),
    [filtered],
  )

  const resetFilters = () => {
    setCat('all')
    setStatusFilter('all')
    setQ('')
  }

  const renderNonActiveStatus = (status: string) => {
    if (status === 'paused') {
      return (
        <FluentBadge color="warning" appearance="tint">
          {t('subs.plans.statusPaused')}
        </FluentBadge>
      )
    }
    return (
      <FluentBadge color="neutral" appearance="tint">
        {t('subs.plans.statusRetired')}
      </FluentBadge>
    )
  }

  return (
    <div className="space-y-3.5 sm:space-y-4">
      {/* Row 1: 3 Summary KPI Cards (compact 1+2 grid on mobile) */}
      <div className="grid grid-cols-2 sm:grid-cols-3 gap-2.5 sm:gap-3.5 items-stretch">
        <KpiCard
          className="col-span-2 sm:col-span-1"
          label={t('subs.plans.kpiMonthly')}
          value={fmtMoney(plansSummary.activeMonthly, baseCur, lang)}
          icon={Wallet}
          sub={`${t('annualEst')}: ${fmtMoney(plansSummary.activeAnnual, baseCur, lang)}`}
        />
        <KpiCard
          label={t('subs.plans.kpiExpiring')}
          value={plansSummary.expiring30d}
          icon={CalendarClock}
          iconBgClass={plansSummary.urgent7d > 0 ? 'bg-red-500/12' : 'bg-amber-500/12'}
          iconClassName={
            plansSummary.urgent7d > 0
              ? 'text-red-600 dark:text-red-400'
              : 'text-amber-600 dark:text-amber-400'
          }
          valueClassName={plansSummary.urgent7d > 0 ? 'text-red-500' : 'text-[var(--text)]'}
          sub={
            plansSummary.urgent7d > 0
              ? t('subs.plans.kpiUrgentSub', { count: plansSummary.urgent7d })
              : t('subs.plans.kpiNoUrgent')
          }
        />
        <KpiCard
          label={t('subs.plans.kpiActive')}
          value={plansSummary.counts.active}
          icon={Layers}
          iconBgClass="bg-blue-500/12"
          iconClassName="text-blue-600 dark:text-blue-400"
          sub={t('subs.plans.kpiActiveSub', {
            total: items.length,
            auto: plansSummary.autoRenewCount,
          })}
        />
      </div>

      {/* Row 2: Action Toolbar (flush edge-to-edge on mobile) */}
      <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 sm:gap-3">
        <div
          className={`gap-2 sm:flex sm:w-auto ${
            showSmartEntry ? 'grid grid-cols-2' : 'grid grid-cols-1'
          }`}
        >
          <button
            type="button"
            onClick={onCreate}
            className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs whitespace-nowrap rounded-md justify-center"
          >
            <Plus className="w-3.5 h-3.5 shrink-0" />
            <span>{t('addSub')}</span>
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
        <div className="grid grid-cols-4 gap-1.5 sm:flex sm:w-auto sm:items-center">
          <button
            type="button"
            onClick={onOpenImport}
            className="btn-secondary !h-8 !min-h-0 !py-0 !px-1.5 sm:!px-2.5 text-xs whitespace-nowrap rounded-md justify-center"
          >
            <Upload className="w-3.5 h-3.5 shrink-0" />
            <span className="truncate">{t('importBtn')}</span>
          </button>
          <a
            href="/api/v1/subscriptions/export?format=json"
            className="btn-secondary !h-8 !min-h-0 !py-0 !px-1.5 sm:!px-2.5 text-xs whitespace-nowrap rounded-md justify-center"
          >
            <Download className="w-3.5 h-3.5 shrink-0" />
            <span>JSON</span>
          </a>
          <a
            href="/api/v1/subscriptions/export?format=csv"
            className="btn-secondary !h-8 !min-h-0 !py-0 !px-1.5 sm:!px-2.5 text-xs whitespace-nowrap rounded-md justify-center"
          >
            <Download className="w-3.5 h-3.5 shrink-0" />
            <span>CSV</span>
          </a>
          <a
            href="/api/v1/backup/export"
            className="btn-secondary !h-8 !min-h-0 !py-0 !px-1.5 sm:!px-2.5 text-xs whitespace-nowrap rounded-md justify-center"
          >
            <Download className="w-3.5 h-3.5 shrink-0" />
            <span className="truncate">{t('backupBtn')}</span>
          </a>
        </div>
      </div>

      {/* Row 3: Filter & Subtotal Card */}
      <div className="card p-3 sm:p-3.5 space-y-2.5">
        <div className="flex items-center gap-1.5 overflow-x-auto no-scrollbar pb-0.5 sm:flex-wrap sm:overflow-visible sm:pb-0">
          {CATEGORIES.map((c) => {
            const active = cat === c
            const count = categoryCounts[c] || 0
            return (
              <button
                key={c}
                type="button"
                onClick={() => setCat(c)}
                className={`inline-flex items-center gap-1 h-7 px-2.5 rounded-md text-xs font-medium transition-colors cursor-pointer whitespace-nowrap shrink-0 ${
                  active
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-text)] border border-[var(--accent-subtle-border)]'
                    : 'bg-[var(--surface-2)]/70 text-[var(--text-muted)] border border-transparent hover:text-[var(--text)] hover:bg-[var(--surface-2)]'
                }`}
              >
                <span>{c === 'all' ? t('catAll') : t(`cat_${c}`)}</span>
                <span className="text-[10px] opacity-75 tabular-nums">{count}</span>
              </button>
            )
          })}
        </div>

        <div className="flex flex-wrap sm:flex-nowrap items-center gap-2">
          <div className="relative flex-1 min-w-[140px]">
            <Search className="w-3.5 h-3.5 absolute left-2.5 top-1/2 -translate-y-1/2 text-[var(--text-muted)] pointer-events-none" />
            <input
              className="input !h-8 !min-h-0 !pl-8 !pr-7 text-xs"
              placeholder={t('subs.plans.searchPlaceholder')}
              value={q}
              onChange={(e) => setQ(e.target.value)}
            />
            {q && (
              <button
                type="button"
                onClick={() => setQ('')}
                className="p-0.5 rounded-md absolute right-2 top-1/2 -translate-y-1/2 text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-2)] cursor-pointer"
                aria-label={t('subs.plans.clearSearch')}
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </div>

          <FluentSelect
            value={sortBy}
            onChange={setSortBy}
            size="sm"
            className="w-[116px] sm:w-[128px] shrink-0 sm:order-3"
            options={[
              { value: 'date', label: t('subs.plans.sortDate') },
              { value: 'amount', label: t('subs.plans.sortAmount') },
              { value: 'name', label: t('subs.plans.sortName') },
            ]}
          />

          <SegmentedControl
            value={statusFilter}
            onChange={setStatusFilter}
            className="!h-8 w-full [&>button]:flex-1 [&>button]:min-w-0 [&>button]:justify-center [&>button]:px-1.5 sm:w-auto sm:[&>button]:flex-none sm:[&>button]:px-2.5 shrink-0 sm:order-2"
            items={[
              { value: 'all', label: t('subs.plans.statusAll'), count: plansSummary.counts.all },
              { value: 'active', label: t('subs.plans.statusActive'), count: plansSummary.counts.active },
              { value: 'paused', label: t('subs.plans.statusPaused'), count: plansSummary.counts.paused },
              { value: 'retired', label: t('subs.plans.statusRetired'), count: plansSummary.counts.retired },
            ]}
          />
        </div>

        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 pt-2 border-t border-[var(--border)]/70 text-xs">
          <div className="flex flex-wrap items-center gap-2 text-[var(--text-muted)]">
            <span className="whitespace-nowrap">
              {t('subs.plans.showing')}{' '}
              <strong className="text-[var(--text)] tabular-nums">{filtered.length}</strong>{' '}
              {t('subs.plans.itemsUnit')}
            </span>
            {(cat !== 'all' || statusFilter !== 'all' || q.trim()) && (
              <button
                type="button"
                onClick={resetFilters}
                className="text-[var(--accent)] hover:underline cursor-pointer whitespace-nowrap"
              >
                {t('subs.plans.clearFilters')}
              </button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-x-3.5 gap-y-0.5 tabular-nums">
            <div className="whitespace-nowrap">
              <span className="text-[var(--text-muted)] mr-1">
                {t('subs.plans.subtotalMonthly')}:
              </span>
              <span className="font-bold text-[var(--accent)]">
                {fmtMoney(subtotalMonthly, baseCur, lang)}
              </span>
            </div>
            <div className="whitespace-nowrap">
              <span className="text-[var(--text-muted)] mr-1">
                {t('subs.plans.subtotalAnnual')}:
              </span>
              <span className="font-bold text-[var(--text)]">
                {fmtMoney(subtotalAnnual, baseCur, lang)}
              </span>
            </div>
          </div>
        </div>
      </div>

      {/* Row 4: Standalone Table Card (Desktop table + Mobile card list) */}
      <div className="card overflow-hidden">
        <div className="sm:hidden divide-y divide-[var(--border)]">
          {loading && items.length === 0 ? (
            <div className="px-4 py-10 text-center text-xs text-[var(--text-muted)]">
              <div className="inline-flex items-center gap-2">
                <RefreshCw className="w-3.5 h-3.5 animate-spin text-[var(--accent)]" />
                <span>{t('loading')}</span>
              </div>
            </div>
          ) : filtered.length === 0 ? (
            <div className="px-3.5 py-8">
              <EmptyState
                icon={items.length === 0 ? Coffee : PackageOpen}
                title={
                  items.length === 0
                    ? t('subs.plans.emptyTitle')
                    : t('subs.plans.noMatchTitle')
                }
                description={
                  items.length === 0
                    ? t('subs.plans.emptyDesc')
                    : t('subs.plans.noMatchDesc')
                }
                action={
                  items.length === 0 ? (
                    <button type="button" onClick={onCreate} className="btn-primary text-xs h-8">
                      <Plus className="w-3.5 h-3.5" /> {t('addSub')}
                    </button>
                  ) : (
                    <button type="button" onClick={resetFilters} className="btn-secondary text-xs h-8">
                      {t('subs.plans.clearFilters')}
                    </button>
                  )
                }
              />
            </div>
          ) : (
            filtered.map((it) => {
              const urgent = it.days_until !== null && it.days_until <= 7
              const warn = it.days_until !== null && it.days_until > 7 && it.days_until <= 30
              return (
                <div
                  key={`m-${it.id}`}
                  className={`p-3 space-y-1.5 ${it.status === 'retired' ? 'opacity-65' : ''}`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-1 min-w-0">
                        <span className="font-semibold text-[13px] text-[var(--text)] truncate max-w-full">
                          {it.name}
                        </span>
                        {it.external_ref && (
                          <FluentBadge color="info" appearance="tint" className="!text-[10px] !px-1.5 !py-0 shrink-0">
                            {t('subs.plans.syncedBadge')}
                          </FluentBadge>
                        )}
                        {it.status !== 'active' && renderNonActiveStatus(it.status)}
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--text-muted)]">
                        <FluentBadge color="info" appearance="tint" className="!text-[10px] !px-1.5 !py-0">
                          {t(`cat_${it.category}`)}
                        </FluentBadge>
                        {it.vendor && <span className="truncate">{formatVendor(it.vendor, lang)}</span>}
                      </div>
                    </div>
                    <div className="text-right tabular-nums shrink-0">
                      <div className="font-bold text-[13px] text-[var(--text)]">
                        {fmtMoney(it.amount, it.currency, lang)}
                      </div>
                      <div className="text-[10.5px] text-[var(--text-muted)]">
                        {t(`cyc_${it.billing_cycle}`)}
                        {it.billing_cycle === 'custom' ? ` (${it.custom_cycle_months}m)` : ''}
                      </div>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-1.5 text-[11px] tabular-nums">
                    <div className="text-[var(--text-muted)]">
                      {t('subs.plans.colMonthly', { unit: fmtCurrencyUnit(baseCur, lang) })}:{' '}
                      <span className="font-semibold text-[var(--text)]">
                        {fmtMoney(it.monthly_base_cost, baseCur, lang)}
                      </span>
                    </div>
                    <div className="flex items-center gap-1.5">
                      <span className="text-[var(--text-secondary)]">
                        {it.next_renewal_date || '—'}
                      </span>
                      {it.days_until !== null && (
                        <FluentBadge
                          color={urgent ? 'danger' : warn ? 'warning' : 'neutral'}
                          appearance={urgent || warn ? 'tint' : 'outline'}
                          className="!text-[10px] !px-1.5 !py-0 whitespace-nowrap"
                        >
                          {it.days_until < 0
                            ? `${Math.abs(it.days_until)}d ${t('overdueDays')}`
                            : it.days_until === 0
                            ? t('dueToday')
                            : `${it.days_until} ${t('daysLeft')}`}
                        </FluentBadge>
                      )}
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2 pt-1.5 border-t border-[var(--border)]/60">
                    <div className="flex flex-wrap items-center gap-1.5 max-w-full text-[10.5px] text-[var(--text-muted)]">
                      {it.auto_renew && (
                        <FluentBadge color="success" appearance="outline" className="!text-[10px] !px-1.5 !py-0 shrink-0 whitespace-nowrap">
                          {t('subs.plans.autoRenewShort')}
                        </FluentBadge>
                      )}
                      {Array.isArray(it.tags) &&
                        it.tags.slice(0, 2).map((tag) => (
                          <span key={tag} className="truncate max-w-[120px]">
                            #{tag}
                          </span>
                        ))}
                    </div>
                    <div className="inline-flex items-center gap-1 shrink-0 ml-auto">
                      <button
                        type="button"
                        onClick={() => onRenew(it)}
                        className="!h-7 !min-h-0 px-2.5 rounded-md bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[11px] font-medium hover:bg-emerald-500/25 cursor-pointer inline-flex items-center justify-center gap-1 whitespace-nowrap"
                        title={t('renew')}
                      >
                        <RefreshCw className="w-3 h-3" />
                        <span>{t('subs.plans.renewShort')}</span>
                      </button>
                      <button
                        type="button"
                        onClick={() => onViewBills(it)}
                        className="!h-7 !min-h-0 w-7 !p-0 inline-flex items-center justify-center rounded-md hover:bg-[var(--surface-2)] text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer"
                        title={t('subs.plans.viewBills')}
                        aria-label={t('subs.plans.viewBills')}
                      >
                        <History className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => onEdit(it)}
                        className="!h-7 !min-h-0 w-7 !p-0 inline-flex items-center justify-center rounded-md hover:bg-[var(--surface-2)] text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer"
                        title={t('edit')}
                        aria-label={t('edit')}
                      >
                        <Pencil className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => onDelete(it)}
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
          <table className="w-full min-w-[860px] text-sm">
            <thead className="bg-[var(--surface-2)]/80 text-xs text-[var(--text-muted)]">
              <tr>
                <th className="text-left px-3.5 py-2 font-medium whitespace-nowrap">
                  {t('subs.plans.colAsset')}
                </th>
                <th className="text-left px-3 py-2 font-medium whitespace-nowrap">
                  {t('subs.plans.colCategory')}
                </th>
                <th className="text-right px-3 py-2 font-medium whitespace-nowrap">
                  {t('subs.plans.colAmount')}
                </th>
                <th className="text-right px-3 py-2 font-medium whitespace-nowrap">
                  {t('subs.plans.colMonthly', { unit: fmtCurrencyUnit(baseCur, lang) })}
                </th>
                <th className="text-left px-3 py-2 font-medium whitespace-nowrap">
                  {t('subs.plans.colNextRenewal')}
                </th>
                <th className="text-left px-3 py-2 font-medium whitespace-nowrap">
                  {t('subs.plans.colEntity')}
                </th>
                <th className="text-right px-3.5 py-2 font-medium whitespace-nowrap">
                  {t('subs.plans.colActions')}
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--border)]">
              {loading && items.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-4 py-12 text-center text-xs text-[var(--text-muted)]">
                    <div className="inline-flex items-center gap-2">
                      <RefreshCw className="w-3.5 h-3.5 animate-spin text-[var(--accent)]" />
                      <span>{t('loading')}</span>
                    </div>
                  </td>
                </tr>
              ) : filtered.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-4 py-8">
                    <EmptyState
                      icon={items.length === 0 ? Coffee : PackageOpen}
                      title={
                        items.length === 0
                          ? t('subs.plans.emptyTitle')
                          : t('subs.plans.noMatchTitle')
                      }
                      description={
                        items.length === 0
                          ? t('subs.plans.emptyDesc')
                          : t('subs.plans.noMatchDesc')
                      }
                      action={
                        items.length === 0 ? (
                          <button type="button" onClick={onCreate} className="btn-primary text-xs h-8">
                            <Plus className="w-3.5 h-3.5" /> {t('addSub')}
                          </button>
                        ) : (
                          <button type="button" onClick={resetFilters} className="btn-secondary text-xs h-8">
                            {t('subs.plans.clearFilters')}
                          </button>
                        )
                      }
                    />
                  </td>
                </tr>
              ) : (
                filtered.map((it) => {
                  const urgent = it.days_until !== null && it.days_until <= 7
                  const warn = it.days_until !== null && it.days_until > 7 && it.days_until <= 30
                  const metaLine = [
                    formatVendor(it.vendor, lang),
                    Array.isArray(it.tags) && it.tags.length > 0
                      ? it.tags.map((tag) => `#${tag}`).join(' ')
                      : '',
                  ]
                    .filter(Boolean)
                    .join(' · ')
                  return (
                    <tr
                      key={it.id}
                      className={`hover:bg-[var(--surface-2)]/50 transition-colors ${
                        it.status === 'retired' ? 'opacity-65' : ''
                      }`}
                    >
                      <td className="px-3.5 py-2 min-w-[200px] max-w-[280px]">
                        <div className="flex items-center gap-1.5 min-w-0">
                          <span
                            className="font-semibold text-[13px] text-[var(--text)] truncate"
                            title={it.name}
                          >
                            {it.name}
                          </span>
                          {it.external_ref && (
                            <FluentBadge
                              color="info"
                              appearance="tint"
                              className="!text-[10px] !px-1.5 !py-0 shrink-0 whitespace-nowrap"
                            >
                              {t('subs.plans.syncedBadge')}
                            </FluentBadge>
                          )}
                          {it.status !== 'active' && (
                            <span className="shrink-0 whitespace-nowrap">
                              {renderNonActiveStatus(it.status)}
                            </span>
                          )}
                        </div>
                        {metaLine && (
                          <div
                            className="text-[11.5px] text-[var(--text-muted)] truncate mt-0.5"
                            title={metaLine}
                          >
                            {metaLine}
                          </div>
                        )}
                      </td>
                      <td className="px-3 py-2 whitespace-nowrap">
                        <FluentBadge color="info" appearance="tint" className="whitespace-nowrap">
                          {t(`cat_${it.category}`)}
                        </FluentBadge>
                      </td>
                      <td className="px-3 py-2 text-right whitespace-nowrap tabular-nums">
                        <div className="font-semibold text-[13px] text-[var(--text)]">
                          {fmtMoney(it.amount, it.currency, lang)}
                        </div>
                        <div className="text-[11px] text-[var(--text-muted)]">
                          {t(`cyc_${it.billing_cycle}`)}
                          {it.billing_cycle === 'custom' ? ` (${it.custom_cycle_months}m)` : ''}
                          {it.auto_renew && (
                            <span className="text-emerald-600 dark:text-emerald-400">
                              {' '}· {t('subs.plans.autoRenewShort')}
                            </span>
                          )}
                        </div>
                      </td>
                      <td className="px-3 py-2 text-right whitespace-nowrap tabular-nums">
                        <span
                          className="font-semibold text-[13px] text-[var(--text)]"
                          title={
                            it.fx_locked ? t('subs.plans.fxLockedHint') : t('subs.plans.fxLiveHint')
                          }
                        >
                          {fmtMoney(it.monthly_base_cost, baseCur, lang)}
                        </span>
                      </td>
                      <td className="px-3 py-2 whitespace-nowrap tabular-nums">
                        <div className="flex items-center gap-1.5 whitespace-nowrap">
                          <span className="font-medium text-xs text-[var(--text)]">
                            {it.next_renewal_date || '—'}
                          </span>
                          {it.days_until !== null && (
                            <FluentBadge
                              color={urgent ? 'danger' : warn ? 'warning' : 'neutral'}
                              appearance={urgent || warn ? 'tint' : 'outline'}
                              className="!text-[10px] !px-1.5 !py-0 whitespace-nowrap"
                            >
                              {it.days_until < 0
                                ? `${Math.abs(it.days_until)}d ${t('overdueDays')}`
                                : it.days_until === 0
                                ? t('dueToday')
                                : `${it.days_until} ${t('daysLeft')}`}
                            </FluentBadge>
                          )}
                        </div>
                      </td>
                      <td className="px-3 py-2 whitespace-nowrap max-w-[160px]">
                        {it.linked_entity ? (
                          <>
                            <div
                              className="font-mono text-[11.5px] text-[var(--text-secondary)] truncate"
                              title={it.linked_entity}
                            >
                              {it.linked_entity}
                            </div>
                            {it.traffic_quota_gb > 0 && (
                              <div className="text-[11px] text-[var(--text-muted)] tabular-nums">
                                {it.traffic_quota_gb} GB ·{' '}
                                {t('subs.plans.resetDayShort', { day: it.traffic_reset_day })}
                              </div>
                            )}
                          </>
                        ) : (
                          <span className="text-xs text-[var(--text-muted)]">—</span>
                        )}
                      </td>
                      <td className="px-3.5 py-2 text-right whitespace-nowrap">
                        <div className="inline-flex items-center gap-1">
                          <button
                            type="button"
                            onClick={() => onRenew(it)}
                            className="!h-7 !min-h-0 px-2.5 rounded-md bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[11px] font-medium hover:bg-emerald-500/25 cursor-pointer inline-flex items-center justify-center gap-1 transition-colors"
                            title={t('renew')}
                          >
                            <RefreshCw className="w-3 h-3" />
                            <span>{t('subs.plans.renewShort')}</span>
                          </button>
                          <button
                            type="button"
                            onClick={() => onViewBills(it)}
                            className="!h-7 !min-h-0 w-7 !p-0 inline-flex items-center justify-center rounded-md hover:bg-[var(--surface-2)] text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer transition-colors"
                            title={t('subs.plans.viewBills')}
                          >
                            <History className="w-3.5 h-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => onEdit(it)}
                            className="!h-7 !min-h-0 w-7 !p-0 inline-flex items-center justify-center rounded-md hover:bg-[var(--surface-2)] text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer transition-colors"
                            title={t('edit')}
                          >
                            <Pencil className="w-3.5 h-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => onDelete(it)}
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
