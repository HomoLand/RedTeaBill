import React, { useEffect, useState } from 'react'
import {
  ResponsiveContainer,
  BarChart,
  Bar,
  XAxis,
  YAxis,
  Tooltip,
  CartesianGrid,
  ReferenceLine,
  Cell,
} from 'recharts'
import { TrendingUp, PiggyBank, Flame, TicketPercent, Coffee } from 'lucide-react'
import { api, fmtMoney, getRedTeaAxisScale } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import { KpiCard } from '../../components/PagePrimitives'
import { FluentBadge, EmptyState, type ToastFn } from '../../components/FluentUI'

interface ForecastItem {
  kind: string
  id: string
  name: string
  category?: string
  due_date: string
  amount: number
  currency?: string
  cycle?: string
}

interface ForecastMonth {
  month: string
  fixed_subs: number
  domains: number
  power_est: number
  cloud_est: number
  total: number
  exceeds_budget: boolean
  is_peak: boolean
  items?: ForecastItem[]
}

interface ExpiringCredit {
  source_id: string
  provider: string
  account: string
  balance: number
  currency: string
  expires_at: string
  days_until: number
}

interface CashflowForecast {
  currency: string
  monthly_budget: number
  total_12m: number
  avg_monthly: number
  non_monthly_annual_total: number
  sinking_fund_monthly: number
  peak_month?: string
  peak_amount: number
  peak_count: number
  months: ForecastMonth[]
  expiring_credits?: ExpiringCredit[]
}

function fmtAxisTick(val: number): string {
  if (!Number.isFinite(val)) return '0'
  const abs = Math.abs(val)
  if (abs >= 1000) {
    return `${Number((val / 1000).toFixed(1))}k`
  }
  if (abs < 10 && Math.abs(val - Math.round(val)) > 1e-6) {
    return String(Number(val.toFixed(2)))
  }
  return String(Number(val.toFixed(1)))
}

function computeNiceYMax(rawMax: number, divisor: number): number {
  const d = divisor > 0 ? divisor : 1
  const scaledTarget = (Math.max(rawMax, 0) / d) * 1.18
  if (scaledTarget <= 0) return 100 * d
  const rawStep = scaledTarget / 4
  const mag = Math.pow(10, Math.floor(Math.log10(rawStep)))
  const norm = rawStep / mag
  const niceNorm = norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 2.5 ? 2.5 : norm <= 5 ? 5 : 10
  return niceNorm * mag * 4 * d
}

const BudgetRefLabel = (props: any) => {
  const { viewBox, label } = props
  if (!viewBox || typeof viewBox.x !== 'number' || typeof viewBox.y !== 'number') return null
  const text = String(label || '')
  const w = Math.max(36, text.length * 6.8 + 12)
  const h = 18
  const px = Math.max(viewBox.x + 4, viewBox.x + (viewBox.width || 0) - w - 4)
  const py = Math.max(2, viewBox.y - h - 3)
  return (
    <g className="pointer-events-none">
      <rect
        x={px}
        y={py}
        width={w}
        height={h}
        rx={4}
        fill="var(--surface-solid)"
        stroke="var(--accent)"
        strokeOpacity={0.65}
        strokeWidth={1}
      />
      <text
        x={px + w / 2}
        y={py + 12.5}
        textAnchor="middle"
        fill="var(--accent)"
        fontSize={10}
        fontWeight={600}
        style={{ fontVariantNumeric: 'tabular-nums' }}
      >
        {text}
      </text>
    </g>
  )
}

export const ForecastView: React.FC<{
  lang: Lang
  refreshTick: number
  onToast?: ToastFn
}> = ({ lang, refreshTick, onToast }) => {
  const { t } = createTranslator(lang)
  const [data, setData] = useState<CashflowForecast | null>(null)
  const [loading, setLoading] = useState(true)
  const [selectedMonth, setSelectedMonth] = useState<string>('')

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    api<CashflowForecast>('/api/v1/dashboard/forecast')
      .then((res) => {
        if (cancelled) return
        setData(res)
        setSelectedMonth((prev) => {
          if (prev && res.months?.some((m) => m.month === prev)) return prev
          if (res.peak_month) return res.peak_month
          return res.months?.[0]?.month || ''
        })
      })
      .catch((e: any) => {
        if (!cancelled) onToast?.(e.message || t('forecast.loadError'), 'error')
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [refreshTick])

  if (loading && !data) {
    return (
      <div className="card p-10 text-center text-xs text-[var(--text-muted)]">
        {t('loading')}
      </div>
    )
  }
  if (!data) return null

  const cur = data.currency || 'CNY'
  const months = Array.isArray(data.months) ? data.months : []
  const chartData = months.map((m) => ({
    ...m,
    shortLabel: m.month.slice(2),
  }))
  const maxBarTotal = chartData.reduce((mx, m) => Math.max(mx, Number(m.total) || 0), 0)
  const rawMax = Math.max(maxBarTotal, Number(data.monthly_budget) > 0 ? Number(data.monthly_budget) : 0)
  const axisScale = getRedTeaAxisScale(rawMax, cur, lang)
  const yMax = computeNiceYMax(rawMax, axisScale.divisor)
  const yTicks = [0, yMax * 0.25, yMax * 0.5, yMax * 0.75, yMax]
  const activeMonth = months.find((m) => m.month === selectedMonth) || months[0]
  const peakItems = (activeMonth?.items || []).filter((it) => it.amount > 0 || it.kind === 'domain')
  const expiringCredits = Array.isArray(data.expiring_credits) ? data.expiring_credits : []

  return (
    <div className="space-y-3.5 sm:space-y-4">
      {/* KPI Strip: 1+2 mobile, 3-col desktop */}
      <div className="grid grid-cols-2 sm:grid-cols-3 gap-2.5 sm:gap-3.5 items-stretch">
        <div className="col-span-2 sm:col-span-1">
          <KpiCard
            icon={TrendingUp}
            label={t('forecast.kpiTotal12m')}
            value={fmtMoney(data.total_12m, cur, lang)}
            sub={t('forecast.kpiAvgSub', { amount: fmtMoney(data.avg_monthly, cur, lang) })}
          />
        </div>
        <KpiCard
          icon={PiggyBank}
          label={t('forecast.kpiSinkingFund')}
          value={fmtMoney(data.sinking_fund_monthly, cur, lang)}
          sub={t('forecast.kpiSinkingSub', { amount: fmtMoney(data.non_monthly_annual_total, cur, lang) })}
        />
        <KpiCard
          icon={Flame}
          label={t('forecast.kpiPeak')}
          value={data.peak_month || '—'}
          badge={
            data.peak_count > 0 ? (
              <FluentBadge color="warning" appearance="tint" className="!text-[10px] tabular-nums">
                {t('forecast.peakCount', { count: data.peak_count })}
              </FluentBadge>
            ) : undefined
          }
          sub={data.peak_amount > 0 ? fmtMoney(data.peak_amount, cur, lang) : '—'}
        />
      </div>

      {/* 12-Month Stacked Bar Chart */}
      <div className="card p-3.5 sm:p-5 space-y-3">
        <div className="pb-3 border-b border-[var(--border)] flex items-center justify-between gap-2 min-w-0">
          <div className="flex items-center gap-2 min-w-0">
            <TrendingUp className="w-4 h-4 text-[var(--accent)] shrink-0" />
            <h3 className="text-sm font-semibold whitespace-nowrap truncate">
              {t('forecast.chartTitle')}
            </h3>
          </div>
          <span className="text-[11px] font-mono text-[var(--text-muted)] shrink-0">{axisScale.unit}</span>
        </div>

        {chartData.length === 0 ? (
          <EmptyState icon={Coffee} title={t('noData')} />
        ) : (
          <>
            <div className="h-[240px] sm:h-[290px] w-full">
              <ResponsiveContainer width="100%" height="100%">
                <BarChart
                  data={chartData}
                  margin={{ top: 18, right: 8, left: 0, bottom: 2 }}
                  className="cursor-pointer"
                  onClick={(state: any) => {
                    const label = state?.activePayload?.[0]?.payload?.month
                    if (label) setSelectedMonth(label)
                  }}
                >
                  <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
                  <XAxis
                    dataKey="shortLabel"
                    tick={{ fill: 'var(--text-muted)', fontSize: 11 }}
                    axisLine={false}
                    tickLine={false}
                  />
                  <YAxis
                    width={46}
                    domain={[0, yMax]}
                    ticks={yTicks}
                    tickFormatter={(v) => fmtAxisTick(Number(v) / axisScale.divisor)}
                    tick={{ fill: 'var(--text-muted)', fontSize: 11 }}
                    axisLine={false}
                    tickLine={false}
                  />
                  <Tooltip
                    cursor={{ fill: 'var(--surface-hover)', opacity: 0.45 }}
                    contentStyle={{
                      backgroundColor: 'var(--surface-dialog)',
                      borderColor: 'var(--border-strong)',
                      borderRadius: 10,
                      fontSize: 12,
                      color: 'var(--text)',
                    }}
                    labelStyle={{ color: 'var(--text-muted)', marginBottom: 2 }}
                    itemStyle={{ color: 'var(--text)' }}
                    formatter={(value: any, name: any) => [fmtMoney(Number(value) || 0, cur, lang), String(name)]}
                    labelFormatter={(label: any, payload: any) => payload?.[0]?.payload?.month || label}
                  />
                  {data.monthly_budget > 0 && (
                    <ReferenceLine
                      y={data.monthly_budget}
                      stroke="var(--accent)"
                      strokeDasharray="4 4"
                      label={<BudgetRefLabel label={fmtAxisTick(data.monthly_budget / axisScale.divisor)} />}
                    />
                  )}
                  <Bar dataKey="fixed_subs" name={t('forecast.seriesFixed')} stackId="a" fill="#c42b1c" radius={[0, 0, 0, 0]}>
                    {chartData.map((entry) => (
                      <Cell
                        key={entry.month}
                        fill={entry.is_peak ? '#dc2626' : '#c42b1c'}
                        fillOpacity={selectedMonth && entry.month !== selectedMonth ? 0.55 : 0.92}
                      />
                    ))}
                  </Bar>
                  <Bar dataKey="domains" name={t('forecast.seriesDomains')} stackId="a" fill="#8b5cf6" />
                  <Bar dataKey="power_est" name={t('forecast.seriesPower')} stackId="a" fill="#f59e0b" />
                  <Bar dataKey="cloud_est" name={t('forecast.seriesCloud')} stackId="a" fill="#0ea5e9" radius={[4, 4, 0, 0]} />
                </BarChart>
              </ResponsiveContainer>
            </div>

            <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[11px] text-[var(--text-muted)]">
              <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
                <span className="w-2.5 h-2.5 rounded-sm bg-[#c42b1c]" />
                {t('forecast.seriesFixed')}
              </span>
              <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
                <span className="w-2.5 h-2.5 rounded-sm bg-[#8b5cf6]" />
                {t('forecast.seriesDomains')}
              </span>
              <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
                <span className="w-2.5 h-2.5 rounded-sm bg-[#f59e0b]" />
                {t('forecast.seriesPower')}
              </span>
              <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
                <span className="w-2.5 h-2.5 rounded-sm bg-[#0ea5e9]" />
                {t('forecast.seriesCloud')}
              </span>
            </div>
          </>
        )}
      </div>

      {/* Selected month details + Expiring credits */}
      {(activeMonth || expiringCredits.length > 0) && (
        <div className={`grid grid-cols-1 ${activeMonth && expiringCredits.length > 0 ? 'lg:grid-cols-2' : ''} gap-3.5 sm:gap-4 items-stretch`}>
          {activeMonth && (
            <div className="card p-3.5 sm:p-5 space-y-3 h-full">
              <div className="pb-2.5 border-b border-[var(--border)] flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 min-w-0">
                  <span className="text-sm font-semibold tabular-nums">{activeMonth.month}</span>
                  {activeMonth.exceeds_budget && (
                    <FluentBadge color="danger" appearance="tint" className="!text-[10px]">
                      {t('forecast.overBudget')}
                    </FluentBadge>
                  )}
                </div>
                <span className="text-sm font-bold tabular-nums text-[var(--text)]">
                  {fmtMoney(activeMonth.total, cur, lang)}
                </span>
              </div>

              {peakItems.length === 0 ? (
                <div className="text-xs text-[var(--text-muted)] py-2">{t('forecast.noItems')}</div>
              ) : (
                <div className="space-y-1.5 max-h-[260px] overflow-y-auto pr-1">
                  {peakItems.map((it, idx) => (
                    <div
                      key={`${it.kind}-${it.id}-${idx}`}
                      className="flex items-center justify-between gap-2 px-2.5 py-2 rounded-lg bg-[var(--surface-2)]/45 border border-[var(--border)]/70 text-xs"
                    >
                      <div className="min-w-0">
                        <div className="font-medium text-[var(--text)] truncate">{it.name}</div>
                        <div className="text-[10.5px] text-[var(--text-muted)] tabular-nums">
                          {it.due_date}
                        </div>
                      </div>
                      <span className="font-semibold tabular-nums shrink-0 text-[var(--text)]">
                        {it.amount > 0 ? fmtMoney(it.amount, cur, lang) : '—'}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          {expiringCredits.length > 0 && (
            <div className="card p-3.5 sm:p-5 space-y-3 h-full">
              <div className="pb-2.5 border-b border-[var(--border)] flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 min-w-0">
                  <TicketPercent className="w-4 h-4 text-amber-500 shrink-0" />
                  <h3 className="text-sm font-semibold whitespace-nowrap truncate">
                    {t('forecast.expiringCreditsTitle')}
                  </h3>
                </div>
                <FluentBadge color="warning" appearance="tint" className="tabular-nums !text-[10.5px]">
                  {expiringCredits.length}
                </FluentBadge>
              </div>
              <div className="space-y-1.5">
                {expiringCredits.map((ec) => (
                  <div
                    key={`${ec.source_id}-${ec.expires_at}`}
                    className="flex items-center justify-between gap-2 px-2.5 py-2 rounded-lg bg-[var(--surface-2)]/45 border border-[var(--border)]/70 text-xs"
                  >
                    <div className="min-w-0">
                      <div className="font-medium text-[var(--text)] truncate">{ec.account}</div>
                      <div className="text-[10.5px] text-[var(--text-muted)] tabular-nums">
                        {t('forecast.creditExpires', { date: ec.expires_at, days: ec.days_until })}
                      </div>
                    </div>
                    <span className="font-semibold tabular-nums text-amber-600 dark:text-amber-400 shrink-0">
                      {fmtMoney(ec.balance, ec.currency || cur, lang)}
                    </span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
