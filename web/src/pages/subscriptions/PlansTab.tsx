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
import { Lang, translate } from '../../i18n/dict'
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
  onCreate,
  onOpenLLM,
  onOpenImport,
  onRenew,
  onViewBills,
  onEdit,
  onDelete,
}) => {
  const t = (k: string) => translate(lang, k)
  const [cat, setCat] = useState<string>('all')
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all')
  const [q, setQ] = useState('')
  const [sortBy, setSortBy] = useState<SortField>('date')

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
          {lang === 'zh' ? '暂停' : 'Paused'}
        </FluentBadge>
      )
    }
    return (
      <FluentBadge color="neutral" appearance="tint">
        {lang === 'zh' ? '已停用' : 'Retired'}
      </FluentBadge>
    )
  }

  return (
    <div className="space-y-4">
      {/* Row 1: 3 Summary KPI Cards */}
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-4 items-stretch">
        <KpiCard
          label={lang === 'zh' ? '固定月均摊' : 'Fixed Monthly'}
          value={fmtMoney(plansSummary.activeMonthly, baseCur)}
          icon={Wallet}
          sub={`${t('annualEst')}: ${fmtMoney(plansSummary.activeAnnual, baseCur)}`}
        />
        <KpiCard
          label={lang === 'zh' ? '30 天内到期' : 'Expiring in 30d'}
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
              ? lang === 'zh'
                ? `其中 ${plansSummary.urgent7d} 项 7 天内紧急`
                : `${plansSummary.urgent7d} urgent (≤7d)`
              : lang === 'zh'
              ? '暂无 7 天内紧急项'
              : 'No urgent renewals (≤7d)'
          }
        />
        <KpiCard
          label={lang === 'zh' ? '在用订阅数' : 'Active Plans'}
          value={plansSummary.counts.active}
          icon={Layers}
          iconBgClass="bg-blue-500/12"
          iconClassName="text-blue-600 dark:text-blue-400"
          sub={
            lang === 'zh'
              ? `共 ${items.length} 项 · 自动续 ${plansSummary.autoRenewCount} 项`
              : `${items.length} total · ${plansSummary.autoRenewCount} auto-renew`
          }
        />
      </div>

      {/* Row 2: Action Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <button type="button" onClick={onCreate} className="btn-primary h-9 text-xs">
            <Plus className="w-4 h-4" />
            <span>{t('addSub')}</span>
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
        <div className="flex flex-wrap items-center gap-2">
          <button type="button" onClick={onOpenImport} className="btn-secondary h-9 text-xs">
            <Upload className="w-3.5 h-3.5" /> {t('importBtn')}
          </button>
          <a href="/api/v1/subscriptions/export?format=json" className="btn-secondary h-9 text-xs">
            <Download className="w-3.5 h-3.5" /> JSON
          </a>
          <a href="/api/v1/subscriptions/export?format=csv" className="btn-secondary h-9 text-xs">
            <Download className="w-3.5 h-3.5" /> CSV
          </a>
          <a href="/api/v1/backup/export" className="btn-secondary h-9 text-xs">
            <Download className="w-3.5 h-3.5" /> {t('backupBtn')}
          </a>
        </div>
      </div>

      {/* Row 3: Filter & Subtotal Card */}
      <div className="card p-4 space-y-3">
        <div className="flex flex-wrap items-center gap-1.5">
          {CATEGORIES.map((c) => {
            const active = cat === c
            const count = categoryCounts[c] || 0
            return (
              <button
                key={c}
                type="button"
                onClick={() => setCat(c)}
                className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-xs font-medium transition-colors cursor-pointer ${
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

        <div className="flex flex-wrap items-center gap-2.5">
          <div className="relative flex-1 min-w-[220px]">
            <Search className="w-4 h-4 absolute left-3 top-1/2 -translate-y-1/2 text-[var(--text-muted)] pointer-events-none" />
            <input
              className="input h-9 !pl-9 !pr-8"
              placeholder={lang === 'zh' ? '输入即搜：名称、厂商、节点、备注或标签...' : t('search')}
              value={q}
              onChange={(e) => setQ(e.target.value)}
            />
            {q && (
              <button
                type="button"
                onClick={() => setQ('')}
                className="p-1 rounded-md absolute right-2 top-1/2 -translate-y-1/2 text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-2)] cursor-pointer"
                aria-label="Clear search"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </div>

          <SegmentedControl
            value={statusFilter}
            onChange={setStatusFilter}
            className="shrink-0"
            items={[
              { value: 'all', label: lang === 'zh' ? '全部' : 'All', count: plansSummary.counts.all },
              { value: 'active', label: lang === 'zh' ? '在用' : 'Active', count: plansSummary.counts.active },
              { value: 'paused', label: lang === 'zh' ? '暂停' : 'Paused', count: plansSummary.counts.paused },
              { value: 'retired', label: lang === 'zh' ? '已停用' : 'Retired', count: plansSummary.counts.retired },
            ]}
          />

          <FluentSelect
            value={sortBy}
            onChange={setSortBy}
            size="md"
            className="w-[168px] shrink-0"
            options={[
              { value: 'date', label: lang === 'zh' ? '按下次续费日排序' : 'Sort: Renewal Date' },
              { value: 'amount', label: lang === 'zh' ? '按月均摊金额排序' : 'Sort: Monthly Cost' },
              { value: 'name', label: lang === 'zh' ? '按名称排序' : 'Sort: Name' },
            ]}
          />
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 pt-2.5 border-t border-[var(--border)]/70 text-xs">
          <div className="flex flex-wrap items-center gap-2 text-[var(--text-muted)]">
            <span>
              {lang === 'zh' ? '当前筛选命中' : 'Showing'}{' '}
              <strong className="text-[var(--text)] tabular-nums">{filtered.length}</strong>{' '}
              {lang === 'zh' ? '项' : 'items'}
            </span>
            {(cat !== 'all' || statusFilter !== 'all' || q.trim()) && (
              <button
                type="button"
                onClick={resetFilters}
                className="text-[var(--accent)] hover:underline cursor-pointer"
              >
                {lang === 'zh' ? '重置筛选' : 'Clear filters'}
              </button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-4 tabular-nums">
            <div>
              <span className="text-[var(--text-muted)] mr-1.5">
                {lang === 'zh' ? '月均摊小计' : 'Mo. Subtotal'}:
              </span>
              <span className="font-bold text-[var(--accent)]">
                {fmtMoney(subtotalMonthly, baseCur)}
              </span>
            </div>
            <div>
              <span className="text-[var(--text-muted)] mr-1.5">
                {lang === 'zh' ? '年化小计' : 'Annual Subtotal'}:
              </span>
              <span className="font-bold text-[var(--text)]">
                {fmtMoney(subtotalAnnual, baseCur)}
              </span>
            </div>
          </div>
        </div>
      </div>

      {/* Row 4: Standalone Table Card */}
      <div className="card overflow-hidden">
        <div className="overflow-x-auto">
          <table className="w-full min-w-[920px] text-sm">
            <thead className="bg-[var(--surface-2)]/80 text-xs text-[var(--text-muted)]">
              <tr>
                <th className="text-left px-4 py-2.5 font-medium whitespace-nowrap">
                  {lang === 'zh' ? '资产 / 厂商' : 'Asset / Vendor'}
                </th>
                <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">
                  {lang === 'zh' ? '分类' : 'Category'}
                </th>
                <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">
                  {lang === 'zh' ? '周期金额' : 'Cycle Amount'}
                </th>
                <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">
                  {lang === 'zh'
                    ? `月均摊 (${fmtCurrencyUnit(baseCur, lang)})`
                    : `Mo. (${fmtCurrencyUnit(baseCur, lang)})`}
                </th>
                <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">
                  {lang === 'zh' ? '下次续费' : 'Next Renewal'}
                </th>
                <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">
                  {lang === 'zh' ? '关联实体' : 'Entity'}
                </th>
                <th className="text-right px-4 py-2.5 font-medium whitespace-nowrap">
                  {lang === 'zh' ? '操作' : 'Actions'}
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
                          ? lang === 'zh' ? '暂无订阅记录' : 'No subscriptions yet'
                          : lang === 'zh' ? '没有符合当前筛选的资产' : 'No matching items'
                      }
                      description={
                        items.length === 0
                          ? lang === 'zh'
                            ? '点击左上角新增 VPS、域名或 AI 会员，或使用 AI 智能录入'
                            : 'Add your first VPS, domain, or AI plan to get started'
                          : lang === 'zh'
                          ? '换个关键词或清空筛选条件试试看'
                          : 'Try adjusting your search or filter'
                      }
                      action={
                        items.length === 0 ? (
                          <button type="button" onClick={onCreate} className="btn-primary text-xs h-8">
                            <Plus className="w-3.5 h-3.5" /> {t('addSub')}
                          </button>
                        ) : (
                          <button type="button" onClick={resetFilters} className="btn-secondary text-xs h-8">
                            {lang === 'zh' ? '重置筛选' : 'Clear filters'}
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
                    it.vendor,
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
                      <td className="px-4 py-2.5 min-w-[210px] max-w-[280px]">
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
                              {lang === 'zh' ? '云同步' : 'Synced'}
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
                      <td className="px-3 py-2.5 whitespace-nowrap">
                        <FluentBadge color="info" appearance="tint" className="whitespace-nowrap">
                          {t(`cat_${it.category}`)}
                        </FluentBadge>
                      </td>
                      <td className="px-3 py-2.5 text-right whitespace-nowrap tabular-nums">
                        <div className="font-semibold text-[13px] text-[var(--text)]">
                          {fmtMoney(it.amount, it.currency)}
                        </div>
                        <div className="text-[11px] text-[var(--text-muted)] mt-0.5">
                          {t(`cyc_${it.billing_cycle}`)}
                          {it.billing_cycle === 'custom' ? ` (${it.custom_cycle_months}m)` : ''}
                          {it.auto_renew && (
                            <span className="text-emerald-600 dark:text-emerald-400">
                              {' '}· {lang === 'zh' ? '自动续' : 'Auto'}
                            </span>
                          )}
                        </div>
                      </td>
                      <td className="px-3 py-2.5 text-right whitespace-nowrap tabular-nums">
                        <span
                          className="font-semibold text-[13px] text-[var(--text)]"
                          title={
                            it.fx_locked
                              ? lang === 'zh'
                                ? '当前周期已实付锁定汇率'
                                : 'Active cycle uses locked settlement FX'
                              : lang === 'zh'
                              ? '按当前实时汇率预估'
                              : 'Estimated at live FX'
                          }
                        >
                          {fmtMoney(it.monthly_base_cost, baseCur)}
                        </span>
                      </td>
                      <td className="px-3 py-2.5 whitespace-nowrap tabular-nums">
                        <div className="font-medium text-xs text-[var(--text)] whitespace-nowrap">
                          {it.next_renewal_date || '—'}
                        </div>
                        {it.days_until !== null && (
                          <div className="mt-1">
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
                          </div>
                        )}
                      </td>
                      <td className="px-3 py-2.5 whitespace-nowrap max-w-[160px]">
                        {it.linked_entity ? (
                          <>
                            <div
                              className="font-mono text-[11.5px] text-[var(--text-secondary)] truncate"
                              title={it.linked_entity}
                            >
                              {it.linked_entity}
                            </div>
                            {it.traffic_quota_gb > 0 && (
                              <div className="text-[11px] text-[var(--text-muted)] tabular-nums mt-0.5">
                                {it.traffic_quota_gb} GB ·{' '}
                                {lang === 'zh' ? `${it.traffic_reset_day}日重置` : `r${it.traffic_reset_day}`}
                              </div>
                            )}
                          </>
                        ) : (
                          <span className="text-xs text-[var(--text-muted)]">—</span>
                        )}
                      </td>
                      <td className="px-4 py-2.5 text-right whitespace-nowrap">
                        <div className="inline-flex items-center gap-1">
                          <button
                            type="button"
                            onClick={() => onRenew(it)}
                            className="!h-7 !min-h-0 px-2.5 rounded-md bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[11px] font-medium hover:bg-emerald-500/25 cursor-pointer inline-flex items-center justify-center gap-1 transition-colors"
                            title={t('renew')}
                          >
                            <RefreshCw className="w-3 h-3" />
                            <span>{lang === 'zh' ? '续费' : t('renew')}</span>
                          </button>
                          <button
                            type="button"
                            onClick={() => onViewBills(it)}
                            className="!h-7 !min-h-0 w-7 !p-0 inline-flex items-center justify-center rounded-md hover:bg-[var(--surface-2)] text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer transition-colors"
                            title={lang === 'zh' ? '查看实付账单' : 'View Bills'}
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
