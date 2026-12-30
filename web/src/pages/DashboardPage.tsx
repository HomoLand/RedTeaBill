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
import { api, fmtMoney, fmtRedTeaCompound, getRedTeaUnitScale, toRedTeaBottles } from '../lib/api'
import { Lang, createTranslator } from '../i18n'
import { PageKey, SettingsSection, InfraSection } from '../components/Layout'
import { FluentBadge, type ToastFn } from '../components/FluentUI'
import { KpiCard } from '../components/PagePrimitives'
import { AttentionBanner, type ExpiringItem } from './dashboard/AttentionBanner'
import { AnalyticsRow } from './dashboard/AnalyticsRow'
import { UsageSnapshotCard } from './dashboard/UsageSnapshotCard'
import { AccountsSnapshotCard } from './dashboard/AccountsSnapshotCard'
import { CostInsightsCard } from './dashboard/CostInsightsCard'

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
  const { t } = createTranslator(lang)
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
      onToast?.(e.message || t('dashboard.loadError'), 'error')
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
        newDate
          ? t('dashboard.renewSuccessWithDate', { name: item.name, date: newDate })
          : t('dashboard.renewSuccess', { name: item.name }),
        'success',
      )
      await load()
    } catch (e: any) {
      onToast?.(e.message || t('dashboard.renewFailed'), 'error')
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
      return { color: 'danger' as const, label: t('dashboard.budgetOver') }
    }
    if (budgetPct >= 70) {
      return { color: 'warning' as const, label: t('dashboard.budgetWarn') }
    }
    return { color: 'success' as const, label: t('dashboard.budgetChill') }
  })()

  const rtbAuto = cur === 'RTB' && getRedTeaUnitScale() === 'auto'
  const totalMonthlyNum = Number.isFinite(Number(k.total_monthly)) ? Number(k.total_monthly) : 0
  const totalRtbPromotes = Math.round(Math.abs(totalMonthlyNum) * 10) / 10 >= 24
  const totalRedTeaHint =
    cur === 'RTB'
      ? rtbAuto && totalRtbPromotes
        ? `${fmtRedTeaCompound(totalMonthlyNum, lang)} · ${t('dashboard.redTeaBottles', { count: Math.round(Math.abs(totalMonthlyNum)) })}`
        : t('dashboard.redTeaCases', { cases: (Math.abs(totalMonthlyNum) / 24).toFixed(1) })
      : t('dashboard.redTeaBottles', { count: toRedTeaBottles(totalMonthlyNum, redTeaPrice) })

  const remainPromotes = Math.round(Math.abs(budgetRemaining) * 10) / 10 >= 24
  const budgetRemainText =
    cur === 'RTB'
      ? rtbAuto && remainPromotes
        ? budgetRemaining >= 0
          ? t('dashboard.budgetLeftRtbAuto', {
              amount: fmtMoney(budgetRemaining, cur, lang),
              bottles: Math.round(Math.abs(budgetRemaining)),
            })
          : t('dashboard.budgetOverRtbAuto', {
              amount: fmtMoney(Math.abs(budgetRemaining), cur, lang),
              bottles: Math.round(Math.abs(budgetRemaining)),
            })
        : budgetRemaining >= 0
        ? t('dashboard.budgetLeftRtb', {
            amount: fmtMoney(budgetRemaining, cur, lang),
            cases: (Math.abs(budgetRemaining) / 24).toFixed(1),
          })
        : t('dashboard.budgetOverRtb', {
            amount: fmtMoney(Math.abs(budgetRemaining), cur, lang),
            cases: (Math.abs(budgetRemaining) / 24).toFixed(1),
          })
      : budgetRemaining >= 0
      ? t('dashboard.budgetLeft', {
          amount: fmtMoney(budgetRemaining, cur, lang),
          count: toRedTeaBottles(budgetRemaining, redTeaPrice),
        })
      : t('dashboard.budgetOverAmount', {
          amount: fmtMoney(Math.abs(budgetRemaining), cur, lang),
          count: toRedTeaBottles(budgetRemaining, redTeaPrice),
        })

  const fixedPlusPowerMonthly =
    typeof k.fixed_plus_power_monthly === 'number' && Number.isFinite(k.fixed_plus_power_monthly)
      ? k.fixed_plus_power_monthly
      : (Number(k.fixed_monthly) || 0) + (Number(k.electricity_30d_cost) || 0)
  const fixedPlusPowerAnnual =
    typeof k.fixed_plus_power_annual === 'number' && Number.isFinite(k.fixed_plus_power_annual)
      ? k.fixed_plus_power_annual
      : (Number(k.fixed_annual) || 0) + (Number(k.electricity_annual) || 0)

  return (
    <div className="space-y-3.5 sm:space-y-4">
      <AttentionBanner
        lang={lang}
        expiring={data.expiring_30d || []}
        highTrafficVps={Number(k.high_traffic_vps) || 0}
        renewingId={renewingId}
        onQuickRenew={quickRenew}
        onNavigate={onNavigate}
      />

      <div className="grid grid-cols-2 xl:grid-cols-4 gap-2.5 sm:gap-3.5 items-stretch">
        <KpiCard
          label={t('dashboard.kpiMonthlyTitle')}
          value={fmtMoney(k.total_monthly, cur, lang)}
          icon={Wallet}
          badge={
            budgetMood ? (
              <FluentBadge color={budgetMood.color} appearance="tint" className="!text-[9.5px] sm:!text-[10px] !px-1.5 !py-0">
                {budgetMood.label}
              </FluentBadge>
            ) : undefined
          }
          onClick={() => onNavigate('settings', 'billing')}
          title={t('dashboard.kpiMonthlyTooltip', { hint: totalRedTeaHint })}
          sub={
            <div className="space-y-1">
              {budget > 0 && (
                <div className="h-1 sm:h-1.5 w-full rounded-full bg-[var(--surface-2)] overflow-hidden">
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
                    className={`inline-flex items-center gap-0.5 font-medium whitespace-nowrap shrink-0 ${
                      k.mom_pct > 0 ? 'text-red-500' : 'text-emerald-600 dark:text-emerald-400'
                    }`}
                  >
                    {k.mom_pct > 0 ? (
                      <TrendingUp className="w-3 h-3" />
                    ) : (
                      <TrendingDown className="w-3 h-3" />
                    )}
                    {k.mom_pct > 0 ? '+' : ''}
                    {k.mom_pct}% {t('dashboard.momUnit')}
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
          label={t('dashboard.kpiPaidTitle')}
          value={fmtMoney(monthActualPaid, cur, lang)}
          icon={Receipt}
          iconBgClass="bg-emerald-500/12"
          iconClassName="text-emerald-600 dark:text-emerald-400"
          badge={
            <FluentBadge color="success" appearance="tint" className="!text-[9.5px] sm:!text-[10px] !px-1.5 !py-0">
              {t('dashboard.kpiPaidBadge')}
            </FluentBadge>
          }
          onClick={() => onNavigate('calendar')}
          title={t('dashboard.kpiPaidTooltip', {
            count:
              cur === 'RTB'
                ? Math.round(Math.abs(monthCashProjected))
                : toRedTeaBottles(monthCashProjected, redTeaPrice),
          })}
          sub={
            <span className="block line-clamp-2 sm:truncate">
              {t('dashboard.kpiPaidSub', {
                pending: fmtMoney(monthPendingEst, cur, lang),
                projected: fmtMoney(monthCashProjected, cur, lang),
              })}
            </span>
          }
        />

        <KpiCard
          label={t('dashboard.kpiFixedTitle')}
          value={fmtMoney(fixedPlusPowerMonthly, cur, lang)}
          icon={Layers}
          iconBgClass="bg-blue-500/12"
          iconClassName="text-blue-600 dark:text-blue-400"
          badge={
            <FluentBadge color="info" appearance="tint" className="!text-[9.5px] sm:!text-[10px] !px-1.5 !py-0">
              {t('dashboard.kpiFixedBadge', { count: k.active_subs || 0 })}
            </FluentBadge>
          }
          onClick={() => onNavigate('subscriptions')}
          title={t('dashboard.kpiFixedTooltip')}
          sub={
            <span className="block line-clamp-2 sm:truncate">
              {t('dashboard.kpiFixedSub', {
                annual: fmtMoney(fixedPlusPowerAnnual, cur, lang),
                power: fmtMoney(k.electricity_30d_cost, cur, lang),
                kwh: (Number(k.electricity_30d_kwh) || 0).toFixed(0),
              })}
            </span>
          }
        />

        <KpiCard
          label={t('dashboard.kpiBalanceTitle')}
          value={fmtMoney(totalWalletBal, cur, lang)}
          icon={Cloud}
          iconBgClass="bg-violet-500/12"
          iconClassName="text-violet-600 dark:text-violet-400"
          onClick={() => onNavigate('infra', 'cloud')}
          sub={
            <span className="block line-clamp-2 sm:truncate">
              {t('dashboard.kpiBalanceSub', {
                cloud: fmtMoney(cloudBal, cur, lang),
                ai: fmtMoney(aiBal, cur, lang),
                mtd: fmtMoney(k.cloud_mtd, cur, lang),
              })}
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
        domains={data.domains || []}
        onNavigate={onNavigate}
      />

      <CostInsightsCard
        lang={lang}
        refreshTick={refreshTick}
        onToast={onToast}
      />
    </div>
  )
}
