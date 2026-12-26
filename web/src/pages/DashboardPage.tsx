import React, { useEffect, useRef, useState } from 'react'
import {
  Wallet,
  Receipt,
  Layers,
  Cloud,
  TrendingUp,
  TrendingDown,
  RefreshCw,
} from 'lucide-react'
import { api, fmtMoney, toRedTeaBottles } from '../lib/api'
import { Lang, translate } from '../i18n/dict'
import { PageKey, SettingsSection, InfraSection } from '../components/Layout'
import { FluentBadge, type ToastFn } from '../components/FluentUI'
import { KpiCard } from '../components/PagePrimitives'
import { AttentionBanner, type ExpiringItem } from './dashboard/AttentionBanner'
import { AnalyticsRow } from './dashboard/AnalyticsRow'
import { UsageSnapshotCard } from './dashboard/UsageSnapshotCard'
import { AccountsSnapshotCard } from './dashboard/AccountsSnapshotCard'

interface DashboardPageProps {
  lang: Lang
  refreshTick: number
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
  onToast?: ToastFn
}

export const DashboardPage: React.FC<DashboardPageProps> = ({
  lang,
  refreshTick,
  onNavigate,
  onToast,
}) => {
  const t = (k: string) => translate(lang, k)
  const [data, setData] = useState<any>(null)
  const [loading, setLoading] = useState(true)
  const [renewingId, setRenewingId] = useState<string | null>(null)
  const reqIdRef = useRef(0)

  const load = async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await api('/api/v1/dashboard/overview')
      if (reqId !== reqIdRef.current) return
      setData(res)
    } catch (e: any) {
      if (reqId !== reqIdRef.current) return
      onToast?.(e.message || (lang === 'zh' ? '总览数据加载失败' : 'Failed to load overview'), 'error')
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }

  useEffect(() => {
    load()
  }, [refreshTick])

  const quickRenew = async (item: ExpiringItem) => {
    setRenewingId(item.id)
    try {
      const res = await api<any>(`/api/v1/subscriptions/${item.id}/renew`, {
        method: 'POST',
        body: '{}',
      })
      const newDate = res?.subscription?.next_renewal_date || ''
      onToast?.(
        lang === 'zh'
          ? `已续费「${item.name}」${newDate ? `至 ${newDate}` : ''}`
          : `Renewed "${item.name}"${newDate ? ` until ${newDate}` : ''}`,
        'success',
      )
      await load()
    } catch (e: any) {
      onToast?.(e.message || (lang === 'zh' ? '续费失败' : 'Renewal failed'), 'error')
    } finally {
      setRenewingId(null)
    }
  }

  if (loading && !data) {
    return (
      <div className="card p-10 text-center text-sm text-[var(--text-muted)]">
        <div className="inline-flex items-center gap-2">
          <RefreshCw className="w-4 h-4 animate-spin text-[var(--accent)]" />
          <span>{t('loading')}</span>
        </div>
      </div>
    )
  }
  if (!data) return null

  const cur = data.base_currency || 'CNY'
  const k = data.kpis || {}
  const redTeaPrice = Number(data.redtea_unit_price) || 4
  const budget = Number(data.monthly_budget) || 0
  const budgetPct = Number(data.budget_used_pct) || 0
  const budgetRemaining =
    typeof k.budget_remaining === 'number'
      ? k.budget_remaining
      : budget > 0
      ? Math.round((budget - (Number(k.total_monthly) || 0)) * 100) / 100
      : 0

  const monthActualPaid = Number(k.month_actual_paid) || 0
  const monthPendingEst = Number(k.month_pending_estimate) || 0
  const monthCashProjected =
    typeof k.month_cash_projected === 'number'
      ? k.month_cash_projected
      : Math.round((monthActualPaid + monthPendingEst) * 100) / 100

  const cloudBal = Number(k.cloud_balance) || 0
  const aiBal = Number(k.ai_balance) || 0
  const totalWalletBal = Math.round((cloudBal + aiBal) * 100) / 100

  const budgetMood = (() => {
    if (budget <= 0) return null
    if (budgetPct > 100) {
      return {
        color: 'danger' as const,
        label: lang === 'zh' ? '哼哼啊啊啊！超支了' : 'Over budget!',
      }
    }
    if (budgetPct >= 70) {
      return {
        color: 'warning' as const,
        label: lang === 'zh' ? '接近预算' : 'Near budget',
      }
    }
    return {
      color: 'success' as const,
      label: lang === 'zh' ? '压力马斯内' : 'On track',
    }
  })()

  const totalRedTeaHint =
    cur === 'RTB'
      ? lang === 'zh'
        ? `约合 ${(Number(k.total_monthly || 0) / 24).toFixed(1)} 箱（24 瓶/箱）`
        : `≈ ${(Number(k.total_monthly || 0) / 24).toFixed(1)} cases`
      : lang === 'zh'
      ? `约合 ${toRedTeaBottles(k.total_monthly, redTeaPrice)} 瓶红茶`
      : `≈ ${toRedTeaBottles(k.total_monthly, redTeaPrice)} black teas`

  const budgetRemainText =
    cur === 'RTB'
      ? budgetRemaining >= 0
        ? lang === 'zh'
          ? `结余 ${fmtMoney(budgetRemaining, cur)}（${(budgetRemaining / 24).toFixed(1)} 箱）`
          : `Left ${fmtMoney(budgetRemaining, cur)}`
        : lang === 'zh'
        ? `超支 ${fmtMoney(Math.abs(budgetRemaining), cur)}（${(Math.abs(budgetRemaining) / 24).toFixed(1)} 箱）`
        : `Over ${fmtMoney(Math.abs(budgetRemaining), cur)}`
      : budgetRemaining >= 0
      ? lang === 'zh'
        ? `结余 ${fmtMoney(budgetRemaining, cur)} · 还够 ${toRedTeaBottles(budgetRemaining, redTeaPrice)} 瓶红茶`
        : `Left ${fmtMoney(budgetRemaining, cur)} · ~${toRedTeaBottles(budgetRemaining, redTeaPrice)} black teas`
      : lang === 'zh'
      ? `超支 ${fmtMoney(Math.abs(budgetRemaining), cur)} · 约 ${toRedTeaBottles(budgetRemaining, redTeaPrice)} 瓶红茶`
      : `Over ${fmtMoney(Math.abs(budgetRemaining), cur)}`

  return (
    <div className="space-y-4">
      <AttentionBanner
        lang={lang}
        expiring={data.expiring_30d || []}
        highTrafficVps={Number(k.high_traffic_vps) || 0}
        renewingId={renewingId}
        onQuickRenew={quickRenew}
        onNavigate={onNavigate}
      />

      {/* 4 Hero KPI Cards */}
      <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-4 items-stretch">
        <KpiCard
          label={lang === 'zh' ? '本月总支出 & 预算' : 'Monthly Spend & Budget'}
          value={fmtMoney(k.total_monthly, cur)}
          icon={Wallet}
          badge={
            budgetMood ? (
              <FluentBadge color={budgetMood.color} appearance="tint" className="!text-[10px]">
                {budgetMood.label}
              </FluentBadge>
            ) : undefined
          }
          onClick={() => onNavigate('settings', 'billing')}
          title={
            lang === 'zh'
              ? `已付周期按结算汇率锁定，待付/未来项按实时汇率预估；${totalRedTeaHint}`
              : `Paid cycles use locked FX, upcoming use live FX; ${totalRedTeaHint}`
          }
          sub={
            <div className="space-y-1.5">
              {budget > 0 && (
                <div className="h-1.5 w-full rounded-full bg-[var(--surface-2)] overflow-hidden">
                  <div
                    className={`h-full rounded-full transition-all duration-500 ${
                      budgetPct > 100
                        ? 'bg-red-500'
                        : budgetPct >= 70
                        ? 'bg-amber-500'
                        : 'bg-[var(--accent)]'
                    }`}
                    style={{ width: `${Math.min(budgetPct, 100)}%` }}
                  />
                </div>
              )}
              <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                {k.mom_pct !== 0 && k.mom_pct !== undefined && (
                  <span
                    className={`inline-flex items-center gap-0.5 font-medium ${
                      k.mom_pct > 0 ? 'text-red-500' : 'text-emerald-600 dark:text-emerald-400'
                    }`}
                  >
                    {k.mom_pct > 0 ? (
                      <TrendingUp className="w-3 h-3" />
                    ) : (
                      <TrendingDown className="w-3 h-3" />
                    )}
                    {k.mom_pct > 0 ? '+' : ''}
                    {k.mom_pct}% MoM
                  </span>
                )}
                <span className={budget > 0 && budgetRemaining < 0 ? 'text-red-500 font-medium' : ''}>
                  {budget > 0 ? budgetRemainText : totalRedTeaHint}
                </span>
              </div>
            </div>
          }
        />

        <KpiCard
          label={lang === 'zh' ? '本月实付现金流' : 'Month Paid Cashflow'}
          value={fmtMoney(monthActualPaid, cur)}
          icon={Receipt}
          iconBgClass="bg-emerald-500/12"
          iconClassName="text-emerald-600 dark:text-emerald-400"
          badge={
            <FluentBadge color="success" appearance="tint" className="!text-[10px]">
              {lang === 'zh' ? '已付锁定' : 'Locked FX'}
            </FluentBadge>
          }
          onClick={() => onNavigate('calendar')}
          title={
            lang === 'zh'
              ? `本月预计现金流约合 ${toRedTeaBottles(monthCashProjected, redTeaPrice)} 瓶红茶`
              : `Projected cashflow ≈ ${toRedTeaBottles(monthCashProjected, redTeaPrice)} black teas`
          }
          sub={
            <span className="block truncate">
              {lang === 'zh'
                ? `待付预估 ${fmtMoney(monthPendingEst, cur)} · 本月预计 ${fmtMoney(monthCashProjected, cur)}`
                : `Pending ${fmtMoney(monthPendingEst, cur)} · Proj. ${fmtMoney(monthCashProjected, cur)}`}
            </span>
          }
        />

        <KpiCard
          label={lang === 'zh' ? '固定订阅 & 电费' : 'Fixed & Electricity'}
          value={fmtMoney(k.fixed_monthly, cur)}
          icon={Layers}
          iconBgClass="bg-blue-500/12"
          iconClassName="text-blue-600 dark:text-blue-400"
          badge={
            <FluentBadge color="info" appearance="tint" className="!text-[10px]">
              {k.active_subs || 0} {lang === 'zh' ? '项' : 'subs'}
            </FluentBadge>
          }
          onClick={() => onNavigate('subscriptions')}
          title={
            lang === 'zh'
              ? '当前周期已实付项目采用锁定结算汇率，其余周期按当前实时汇率折算。'
              : 'Paid active cycles use locked FX; unpaid cycles use live FX.'
          }
          sub={
            <span className="block truncate">
              {lang === 'zh'
                ? `年化 ${fmtMoney(k.fixed_annual, cur)} · 电费 ${fmtMoney(k.electricity_30d_cost, cur)} (${(k.electricity_30d_kwh || 0).toFixed(0)} kWh)`
                : `Yr. ${fmtMoney(k.fixed_annual, cur)} · Power ${fmtMoney(k.electricity_30d_cost, cur)} (${(k.electricity_30d_kwh || 0).toFixed(0)} kWh)`}
            </span>
          }
        />

        <KpiCard
          label={lang === 'zh' ? '多云 & 模型余额' : 'Cloud & Model Balance'}
          value={fmtMoney(totalWalletBal, cur)}
          icon={Cloud}
          iconBgClass="bg-violet-500/12"
          iconClassName="text-violet-600 dark:text-violet-400"
          onClick={() => onNavigate('infra', 'cloud')}
          sub={
            <span className="block truncate">
              {lang === 'zh'
                ? `云 ${fmtMoney(cloudBal, cur)} · 模型 ${fmtMoney(aiBal, cur)} · 云 MTD ${fmtMoney(k.cloud_mtd, cur)}`
                : `Cloud ${fmtMoney(cloudBal, cur)} · Model ${fmtMoney(aiBal, cur)} · MTD ${fmtMoney(k.cloud_mtd, cur)}`}
            </span>
          }
        />
      </div>

      <AnalyticsRow
        lang={lang}
        currency={cur}
        budget={budget}
        budgetPct={budgetPct}
        history={data.monthly_history || []}
        categoryShare={data.category_share || []}
        topVendors={data.top_vendors || []}
      />

      <UsageSnapshotCard
        lang={lang}
        currency={cur}
        vpsTraffic={data.vps_traffic || []}
        electricityKWh={Number(k.electricity_30d_kwh) || 0}
        electricityCost={Number(k.electricity_30d_cost) || 0}
        electricitySource={data.electricity_source}
        onNavigate={onNavigate}
      />

      <AccountsSnapshotCard
        lang={lang}
        cloudAccounts={data.cloud_accounts || []}
        aiAccounts={data.ai_accounts || []}
        domainsCount={Number(k.domains_count) || 0}
        onNavigate={onNavigate}
      />
    </div>
  )
}
