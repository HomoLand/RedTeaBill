import React, { useMemo, useState } from 'react'
import {
  ResponsiveContainer,
  AreaChart,
  Area,
  PieChart,
  Pie,
  Cell,
  Tooltip,
  XAxis,
  YAxis,
  CartesianGrid,
  ReferenceLine,
} from 'recharts'
import { TrendingUp, PieChart as PieChartIcon, Coffee } from 'lucide-react'
import { fmtMoney, getRedTeaAxisScale } from '../../lib/api'
import { formatVendor, normalizeVendorKey } from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
import { EmptyState } from '../../components/FluentUI'
import { SegmentedControl } from '../../components/PagePrimitives'

const FIXED_COLOR = '#E0534A'
const CLOUD_COLOR = '#4F8BFF'
const ELEC_COLOR = '#F0A83A'
const ONEOFF_COLOR = '#9B7BFF'

function formatAxisValue(v: number): string {
  if (!Number.isFinite(v)) return '0'
  const abs = Math.abs(v)
  if (abs >= 1000) {
    return `${Number((v / 1000).toFixed(1))}k`
  }
  if (abs < 10 && Math.abs(v - Math.round(v)) > 1e-6) {
    return String(Number(v.toFixed(2)))
  }
  return String(Number(v.toFixed(1)))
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

interface BudgetRefLabelProps {
  viewBox?: { x?: number; y?: number; width?: number; height?: number }
  budget: number
  divisor?: number
}

const BudgetRefLabel: React.FC<BudgetRefLabelProps> = ({ viewBox, budget, divisor = 1 }) => {
  const x = Number(viewBox?.x) || 0
  const y = Number(viewBox?.y) || 0
  const width = Number(viewBox?.width) || 0
  const valText = formatAxisValue(budget / divisor)
  const pillWidth = Math.max(36, valText.length * 6.8 + 12)
  const pillHeight = 18
  const pillX = Math.max(x + 4, x + width - pillWidth - 4)
  const pillY = Math.max(2, y - pillHeight - 3)
  return (
    <g className="pointer-events-none">
      <rect
        x={pillX}
        y={pillY}
        width={pillWidth}
        height={pillHeight}
        rx={4}
        fill="var(--surface-solid)"
        stroke="rgba(224,83,74,0.45)"
        strokeWidth={1}
      />
      <text
        x={pillX + pillWidth / 2}
        y={pillY + pillHeight / 2 + 3.5}
        textAnchor="middle"
        fill="#E0534A"
        fontSize={10.5}
        fontWeight={600}
        style={{ fontVariantNumeric: 'tabular-nums' }}
      >
        {valText}
      </text>
    </g>
  )
}

const PALETTE = [
  '#E0534A',
  '#4F8BFF',
  '#2EB88A',
  '#F0A83A',
  '#9B7BFF',
  '#E879A9',
  '#38BDF8',
  '#94A3B8',
]

interface TrendPoint {
  month: string
  fixed_amount: number
  cloud_amount: number
  electricity_amount: number
  one_off_amount: number
  total_amount: number
  prev_total: number | null
}

interface TrendTooltipProps {
  active?: boolean
  payload?: Array<{ payload?: TrendPoint }>
  currency: string
  lang: Lang
}

const TrendTooltip: React.FC<TrendTooltipProps> = ({ active, payload, currency, lang }) => {
  const { t } = createTranslator(lang)
  if (!active || !payload || payload.length === 0) return null
  const pt = payload[0]?.payload
  if (!pt) return null

  const momPct =
    pt.prev_total !== null && pt.prev_total > 0
      ? ((pt.total_amount - pt.prev_total) / pt.prev_total) * 100
      : null

  const rows = [
    { label: t('dashboard.analytics.fixed'), color: FIXED_COLOR, value: pt.fixed_amount },
    { label: t('dashboard.analytics.cloud'), color: CLOUD_COLOR, value: pt.cloud_amount },
    { label: t('dashboard.analytics.power'), color: ELEC_COLOR, value: pt.electricity_amount },
    ...(pt.one_off_amount > 0
      ? [{ label: t('dashboard.analytics.oneOff'), color: ONEOFF_COLOR, value: pt.one_off_amount }]
      : []),
  ]

  return (
    <div
      style={{
        backgroundColor: 'var(--surface-dialog)',
        backdropFilter: 'blur(20px)',
        WebkitBackdropFilter: 'blur(20px)',
        border: '1px solid var(--border-strong)',
        boxShadow: 'var(--shadow-16)',
      }}
      className="rounded-xl px-3 sm:px-3.5 py-2 sm:py-2.5 min-w-[168px] sm:min-w-[190px] max-w-[calc(100vw-48px)] text-xs"
    >
      <div className="flex items-center justify-between gap-3">
        <span className="text-[11px] font-medium text-[var(--text-muted)] tabular-nums">
          {pt.month}
        </span>
        {momPct !== null && (
          <span
            className={`text-[10.5px] font-semibold tabular-nums ${
              momPct > 0.05
                ? 'text-red-500'
                : momPct < -0.05
                ? 'text-emerald-600 dark:text-emerald-400'
                : 'text-[var(--text-muted)]'
            }`}
          >
            {momPct > 0 ? '+' : ''}
            {momPct.toFixed(1)}% {t('dashboard.momUnit')}
          </span>
        )}
      </div>

      <div className="text-[15px] font-bold text-[var(--text)] tabular-nums mt-0.5">
        {fmtMoney(pt.total_amount, currency, lang)}
      </div>

      <div className="mt-2 pt-2 border-t border-[var(--border)]/70 space-y-1">
        {rows.map((r) => (
          <div key={r.label} className="flex items-center justify-between gap-3 text-[11px]">
            <div className="flex items-center gap-1.5 min-w-0 text-[var(--text-secondary)]">
              <span
                className="w-2 h-2 rounded-full shrink-0"
                style={{ backgroundColor: r.color }}
              />
              <span className="truncate">{r.label}</span>
            </div>
            <span className="font-medium text-[var(--text)] tabular-nums shrink-0">
              {fmtMoney(r.value, currency, lang)}
            </span>
          </div>
        ))}
      </div>
    </div>
  )
}

interface AnalyticsRowProps {
  lang: Lang
  currency: string
  budget: number
  budgetPct: number
  history: any[]
  categoryShare: any[]
  topVendors: any[]
}

export const AnalyticsRow: React.FC<AnalyticsRowProps> = ({
  lang,
  currency,
  budget,
  history,
  categoryShare,
  topVendors,
}) => {
  const { t } = createTranslator(lang)
  const [trendMode, setTrendMode] = useState<'area' | 'stacked'>('area')
  const [breakdownTab, setBreakdownTab] = useState<'category' | 'vendor'>('category')
  const [activeCatIdx, setActiveCatIdx] = useState<number | null>(null)

  const trendData = useMemo<TrendPoint[]>(() => {
    return history.map((h: any, idx: number) => {
      const fixed = Number(h.fixed_amount) || 0
      const cloud = Number(h.cloud_amount) || 0
      const elec = Number(h.electricity_amount) || 0
      const oneOff = Number(h.one_off_amount) || 0
      const total = Number(h.total_amount) || fixed + cloud + elec + oneOff
      const prevRaw = idx > 0 ? history[idx - 1] : null
      const prevTotal = prevRaw
        ? Number(prevRaw.total_amount) ||
          (Number(prevRaw.fixed_amount) || 0) +
            (Number(prevRaw.cloud_amount) || 0) +
            (Number(prevRaw.electricity_amount) || 0) +
            (Number(prevRaw.one_off_amount) || 0)
        : null
      return {
        month: String(h.month || ''),
        fixed_amount: fixed,
        cloud_amount: cloud,
        electricity_amount: elec,
        one_off_amount: oneOff,
        total_amount: total,
        prev_total: prevTotal,
      }
    })
  }, [history])
  const hasOneOff = useMemo(() => trendData.some((pt) => pt.one_off_amount > 0), [trendData])

  const catData = useMemo(
    () =>
      categoryShare.map((c: any) => {
        const label = t(`cat_${c.name}`)
        return { ...c, name: label, label, value: Number(c.value) || 0 }
      }),
    [categoryShare, lang],
  )

  const vendorData = useMemo(() => {
    const merged = new Map<string, { name: string; value: number }>()
    for (const v of topVendors) {
      const val = Number(v.value) || 0
      const canonical = normalizeVendorKey(v.name)
      const bucketKey = canonical.toLowerCase() || '__unknown__'
      const displayName = formatVendor(canonical || v.name, lang)
      const prev = merged.get(bucketKey)
      if (prev) {
        prev.value += val
      } else {
        merged.set(bucketKey, { name: displayName, value: val })
      }
    }
    return [...merged.values()]
      .sort((a, b) => b.value - a.value)
      .slice(0, 10)
  }, [topVendors, lang])

  const catTotal = useMemo(() => catData.reduce((sum, c) => sum + c.value, 0), [catData])
  const vendorTotal = useMemo(() => vendorData.reduce((sum, v) => sum + v.value, 0), [vendorData])
  const maxVendorVal = useMemo(() => vendorData.reduce((m, v) => Math.max(m, v.value), 0), [vendorData])

  const maxTrendValue = trendData.reduce(
    (m, pt) =>
      Math.max(
        m,
        pt.total_amount,
        pt.fixed_amount + pt.cloud_amount + pt.electricity_amount + pt.one_off_amount,
      ),
    0,
  )
  const rawMax = Math.max(maxTrendValue, budget > 0 ? budget : 0)
  const axisScale = getRedTeaAxisScale(rawMax, currency, lang)
  const yMax = computeNiceYMax(rawMax, axisScale.divisor)
  const yTicks = [0, yMax * 0.25, yMax * 0.5, yMax * 0.75, yMax]

  const activeCat =
    activeCatIdx !== null && activeCatIdx >= 0 && activeCatIdx < catData.length
      ? catData[activeCatIdx]
      : null
  const activeCatColor = activeCatIdx !== null ? PALETTE[activeCatIdx % PALETTE.length] : FIXED_COLOR
  const activeCatPct =
    activeCat && catTotal > 0 ? Math.round((activeCat.value / catTotal) * 1000) / 10 : 0

  return (
    <div className="grid grid-cols-1 md:grid-cols-12 gap-3.5 sm:gap-4 items-stretch">
      <div className="md:col-span-7 min-w-0 card p-3.5 sm:p-5 h-full flex flex-col">
        <div className="pb-3 mb-3 border-b border-[var(--border)] flex items-center justify-between gap-2 min-w-0">
          <div className="flex items-center gap-2 min-w-0 flex-1">
            <TrendingUp className="w-4 h-4 text-[var(--accent)] shrink-0" />
            <h3 className="text-sm font-semibold whitespace-nowrap truncate">{t('chartTrend')}</h3>
          </div>
          <div className="flex items-center gap-2 shrink-0">
            <SegmentedControl
              size="sm"
              value={trendMode}
              onChange={setTrendMode}
              items={[
                { value: 'area', label: t('dashboard.analytics.trendModeArea') },
                { value: 'stacked', label: t('dashboard.analytics.trendModeStacked') },
              ]}
            />
          </div>
        </div>

        {trendData.length === 0 ? (
          <div className="flex-1 min-h-[220px] sm:min-h-[300px] flex">
            <EmptyState icon={Coffee} title={t('noData')} className="flex-1" />
          </div>
        ) : (
          <div className="flex-1 h-[235px] min-h-[235px] sm:h-[300px] sm:min-h-[300px] flex flex-col">
            <div className="h-5 mb-1 flex items-center justify-between gap-2 text-[11px] text-[var(--text-muted)] shrink-0">
              <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 min-w-0">
                {trendMode === 'area' ? (
                  <span className="inline-flex items-center gap-1.5">
                    <span
                      className="w-2 h-2 rounded-full shrink-0"
                      style={{ backgroundColor: FIXED_COLOR }}
                    />
                    <span>{t('dashboard.analytics.monthlyTotal')}</span>
                  </span>
                ) : (
                  <>
                    <span className="inline-flex items-center gap-1.5">
                      <span
                        className="w-2 h-2 rounded-full shrink-0"
                        style={{ backgroundColor: FIXED_COLOR }}
                      />
                      <span>{t('dashboard.analytics.fixed')}</span>
                    </span>
                    <span className="inline-flex items-center gap-1.5">
                      <span
                        className="w-2 h-2 rounded-full shrink-0"
                        style={{ backgroundColor: CLOUD_COLOR }}
                      />
                      <span>{t('dashboard.analytics.cloud')}</span>
                    </span>
                    <span className="inline-flex items-center gap-1.5">
                      <span
                        className="w-2 h-2 rounded-full shrink-0"
                        style={{ backgroundColor: ELEC_COLOR }}
                      />
                      <span>{t('dashboard.analytics.power')}</span>
                    </span>
                    {hasOneOff && (
                      <span className="inline-flex items-center gap-1.5">
                        <span
                          className="w-2 h-2 rounded-full shrink-0"
                          style={{ backgroundColor: ONEOFF_COLOR }}
                        />
                        <span>{t('dashboard.analytics.oneOff')}</span>
                      </span>
                    )}
                  </>
                )}
              </div>
              <span className="tabular-nums shrink-0">{axisScale.unit}</span>
            </div>

            <div className="flex-1 min-h-0">
              <ResponsiveContainer width="100%" height="100%">
                <AreaChart
                  key={trendMode}
                  data={trendData}
                  margin={{ top: 18, right: 8, left: 2, bottom: 0 }}
                >
                  <defs>
                    <linearGradient id="rtb-total-grad" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="0%" stopColor={FIXED_COLOR} stopOpacity={0.32} />
                      <stop offset="100%" stopColor={FIXED_COLOR} stopOpacity={0.01} />
                    </linearGradient>
                    <linearGradient id="rtb-fixed-grad" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="0%" stopColor={FIXED_COLOR} stopOpacity={0.4} />
                      <stop offset="100%" stopColor={FIXED_COLOR} stopOpacity={0.05} />
                    </linearGradient>
                    <linearGradient id="rtb-cloud-grad" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="0%" stopColor={CLOUD_COLOR} stopOpacity={0.4} />
                      <stop offset="100%" stopColor={CLOUD_COLOR} stopOpacity={0.05} />
                    </linearGradient>
                    <linearGradient id="rtb-elec-grad" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="0%" stopColor={ELEC_COLOR} stopOpacity={0.4} />
                      <stop offset="100%" stopColor={ELEC_COLOR} stopOpacity={0.05} />
                    </linearGradient>
                    <linearGradient id="rtb-oneoff-grad" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="0%" stopColor={ONEOFF_COLOR} stopOpacity={0.4} />
                      <stop offset="100%" stopColor={ONEOFF_COLOR} stopOpacity={0.05} />
                    </linearGradient>
                  </defs>

                  <CartesianGrid
                    vertical={false}
                    stroke="var(--border)"
                    strokeDasharray="3 4"
                    strokeOpacity={0.5}
                  />
                  <XAxis
                    dataKey="month"
                    axisLine={false}
                    tickLine={false}
                    tickMargin={8}
                    tickFormatter={(m) => (String(m).length >= 7 ? String(m).slice(2) : String(m))}
                    tick={{ fontSize: 11, fill: 'var(--text-muted)' }}
                  />
                  <YAxis
                    width={46}
                    domain={[0, yMax]}
                    ticks={yTicks}
                    axisLine={false}
                    tickLine={false}
                    tick={{ fontSize: 11, fill: 'var(--text-muted)' }}
                    tickFormatter={(v) => formatAxisValue(Number(v) / axisScale.divisor)}
                  />
                  <Tooltip
                    cursor={{ stroke: 'var(--border-strong)', strokeWidth: 1, strokeDasharray: '3 3' }}
                    content={<TrendTooltip currency={currency} lang={lang} />}
                  />
                  {budget > 0 && (
                    <ReferenceLine
                      y={budget}
                      stroke="#E0534A"
                      strokeDasharray="4 4"
                      strokeOpacity={0.75}
                      label={<BudgetRefLabel budget={budget} divisor={axisScale.divisor} />}
                    />
                  )}

                  {trendMode === 'area' && (
                    <Area
                      type="monotone"
                      dataKey="total_amount"
                      stroke={FIXED_COLOR}
                      strokeWidth={2.5}
                      fill="url(#rtb-total-grad)"
                      dot={false}
                      activeDot={{
                        r: 5,
                        fill: FIXED_COLOR,
                        stroke: 'var(--surface-solid)',
                        strokeWidth: 2.5,
                      }}
                    />
                  )}
                  {trendMode === 'stacked' && (
                    <Area
                      type="monotone"
                      dataKey="fixed_amount"
                      stackId="spend"
                      stroke={FIXED_COLOR}
                      strokeWidth={1.75}
                      fill="url(#rtb-fixed-grad)"
                      dot={false}
                      activeDot={{
                        r: 4,
                        fill: FIXED_COLOR,
                        stroke: 'var(--surface-solid)',
                        strokeWidth: 2,
                      }}
                    />
                  )}
                  {trendMode === 'stacked' && (
                    <Area
                      type="monotone"
                      dataKey="cloud_amount"
                      stackId="spend"
                      stroke={CLOUD_COLOR}
                      strokeWidth={1.75}
                      fill="url(#rtb-cloud-grad)"
                      dot={false}
                      activeDot={{
                        r: 4,
                        fill: CLOUD_COLOR,
                        stroke: 'var(--surface-solid)',
                        strokeWidth: 2,
                      }}
                    />
                  )}
                  {trendMode === 'stacked' && (
                    <Area
                      type="monotone"
                      dataKey="electricity_amount"
                      stackId="spend"
                      stroke={ELEC_COLOR}
                      strokeWidth={1.75}
                      fill="url(#rtb-elec-grad)"
                      dot={false}
                      activeDot={{
                        r: 4,
                        fill: ELEC_COLOR,
                        stroke: 'var(--surface-solid)',
                        strokeWidth: 2,
                      }}
                    />
                  )}
                  {trendMode === 'stacked' && hasOneOff && (
                    <Area
                      type="monotone"
                      dataKey="one_off_amount"
                      stackId="spend"
                      stroke={ONEOFF_COLOR}
                      strokeWidth={1.75}
                      fill="url(#rtb-oneoff-grad)"
                      dot={false}
                      activeDot={{
                        r: 4,
                        fill: ONEOFF_COLOR,
                        stroke: 'var(--surface-solid)',
                        strokeWidth: 2,
                      }}
                    />
                  )}
                </AreaChart>
              </ResponsiveContainer>
            </div>
          </div>
        )}
      </div>

      <div className="md:col-span-5 min-w-0 card p-3.5 sm:p-5 h-full flex flex-col">
        <div className="pb-3 mb-3 border-b border-[var(--border)] flex items-center justify-between gap-2 min-w-0">
          <div className="flex items-center gap-2 min-w-0 flex-1">
            <PieChartIcon className="w-4 h-4 text-[var(--accent)] shrink-0" />
            <h3 className="text-sm font-semibold whitespace-nowrap truncate">{t('dashboard.analytics.breakdownTitle')}</h3>
          </div>
          <div className="shrink-0">
            <SegmentedControl
              size="sm"
              value={breakdownTab}
              onChange={(tab) => {
                setBreakdownTab(tab)
                setActiveCatIdx(null)
              }}
              items={[
                { value: 'category', label: t('dashboard.analytics.byCategory') },
                { value: 'vendor', label: t('dashboard.analytics.byVendor') },
              ]}
            />
          </div>
        </div>

        {breakdownTab === 'category' ? (
          catData.length === 0 ? (
            <div className="flex-1 min-h-[220px] sm:min-h-[300px] flex">
              <EmptyState
                icon={Coffee}
                title={t('noData')}
                className="flex-1"
              />
            </div>
          ) : (
            <div className="flex-1 sm:h-[300px] flex flex-col gap-2.5">
              <div className="relative h-[152px] sm:h-[156px] shrink-0">
                <ResponsiveContainer width="100%" height={152}>
                  <PieChart>
                    <Pie
                      data={catData}
                      dataKey="value"
                      nameKey="label"
                      innerRadius={50}
                      outerRadius={70}
                      paddingAngle={3}
                      cornerRadius={6}
                      stroke="none"
                      onMouseEnter={(_, i) => setActiveCatIdx(i)}
                      onMouseLeave={() => setActiveCatIdx(null)}
                    >
                      {catData.map((_: any, i: number) => (
                        <Cell
                          key={i}
                          fill={PALETTE[i % PALETTE.length]}
                          fillOpacity={activeCatIdx === null || activeCatIdx === i ? 1 : 0.26}
                          style={{ transition: 'fill-opacity 180ms ease', outline: 'none' }}
                        />
                      ))}
                    </Pie>
                  </PieChart>
                </ResponsiveContainer>

                <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center text-center px-6">
                  {activeCat ? (
                    <>
                      <span
                        className="text-[10px] font-medium truncate max-w-[96px] leading-tight"
                        style={{ color: activeCatColor }}
                      >
                        {activeCat.label}
                      </span>
                      <span className="text-[15px] font-bold text-[var(--text)] tabular-nums leading-tight mt-0.5">
                        {activeCatPct.toFixed(1)}%
                      </span>
                      <span className="text-[10.5px] text-[var(--text-muted)] tabular-nums truncate max-w-[100px] leading-tight mt-0.5">
                        {fmtMoney(activeCat.value, currency, lang)}
                      </span>
                    </>
                  ) : (
                    <>
                      <span className="text-[10px] text-[var(--text-muted)] leading-tight">
                        {t('dashboard.analytics.centerTotal')}
                      </span>
                      <span className="text-[14px] font-bold text-[var(--text)] tabular-nums truncate max-w-[100px] leading-tight mt-0.5">
                        {fmtMoney(catTotal, currency, lang)}
                      </span>
                    </>
                  )}
                </div>
              </div>

              <div className="flex-1 overflow-y-auto max-h-[156px] sm:max-h-[136px] pr-1 space-y-0.5">
                {catData.map((c: any, i: number) => {
                  const pct = catTotal > 0 ? Math.round((c.value / catTotal) * 1000) / 10 : 0
                  const color = PALETTE[i % PALETTE.length]
                  const isActive = activeCatIdx === i
                  return (
                    <div
                      key={c.name}
                      onMouseEnter={() => setActiveCatIdx(i)}
                      onMouseLeave={() => setActiveCatIdx(null)}
                      className={`relative overflow-hidden rounded-md px-2 py-1 flex items-center justify-between gap-2 text-xs transition-opacity duration-150 cursor-default ${
                        activeCatIdx !== null && !isActive ? 'opacity-55' : 'opacity-100'
                      }`}
                    >
                      <span
                        aria-hidden="true"
                        className="pointer-events-none absolute inset-y-0 left-0 rounded-md transition-all duration-200"
                        style={{
                          width: `${Math.max(2, pct)}%`,
                          backgroundColor: color,
                          opacity: isActive ? 0.18 : 0.08,
                        }}
                      />
                      <div className="relative z-10 flex items-center gap-2 min-w-0">
                        <span
                          className="w-2.5 h-2.5 rounded-full shrink-0"
                          style={{ backgroundColor: color }}
                        />
                        <span className="truncate text-[var(--text)] font-medium" title={c.label}>
                          {c.label}
                        </span>
                      </div>
                      <div className="relative z-10 flex items-center gap-1.5 sm:gap-2.5 shrink-0 tabular-nums">
                        <span className="text-[11px] text-[var(--text-muted)] w-9 sm:w-10 text-right">
                          {pct.toFixed(1)}%
                        </span>
                        <span className="font-semibold text-[var(--text)] min-w-[56px] sm:min-w-[72px] text-right">
                          {fmtMoney(c.value, currency, lang)}
                        </span>
                      </div>
                    </div>
                  )
                })}
              </div>
            </div>
          )
        ) : vendorData.length === 0 ? (
          <div className="flex-1 min-h-[220px] sm:min-h-[300px] flex">
            <EmptyState
              icon={Coffee}
              title={t('noData')}
              className="flex-1"
            />
          </div>
        ) : (
          <div className="max-h-[260px] sm:h-[300px] sm:max-h-none overflow-y-auto pr-1 space-y-1.5">
            {vendorData.map((v: any, idx: number) => {
              const pct = vendorTotal > 0 ? Math.round((v.value / vendorTotal) * 1000) / 10 : 0
              const barWidth = maxVendorVal > 0 ? Math.max(4, (v.value / maxVendorVal) * 100) : 0
              const isTop3 = idx < 3
              const rankStr = String(idx + 1).padStart(2, '0')
              return (
                <div key={`${v.name}-${idx}`} className="space-y-1">
                  <div className="flex items-center justify-between gap-2 text-xs">
                    <div className="flex items-center gap-2 min-w-0">
                      <span
                        className={`font-mono text-[10.5px] tabular-nums shrink-0 w-5 ${
                          isTop3
                            ? 'font-bold text-[var(--accent)]'
                            : 'font-medium text-[var(--text-muted)]'
                        }`}
                      >
                        {rankStr}
                      </span>
                      <span className="font-medium text-[var(--text)] truncate" title={v.name}>
                        {v.name}
                      </span>
                    </div>
                    <div className="flex items-center gap-2 shrink-0 tabular-nums">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {pct.toFixed(1)}%
                      </span>
                      <span className="font-semibold text-[var(--text)]">
                        {fmtMoney(v.value, currency, lang)}
                      </span>
                    </div>
                  </div>
                  <div className="pl-7">
                    <div className="h-1.5 w-full rounded-full bg-[var(--surface-2)] overflow-hidden">
                      <div
                        className="h-full rounded-full transition-all duration-300"
                        style={{
                          width: `${barWidth}%`,
                          background: 'linear-gradient(90deg, #E0534A, #F08A5D)',
                        }}
                      />
                    </div>
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </div>
    </div>
  )
}
