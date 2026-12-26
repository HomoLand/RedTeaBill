import React, { useEffect, useMemo, useRef, useState } from 'react'
import { ChevronLeft, ChevronRight, RefreshCw, Coffee, CalendarDays } from 'lucide-react'
import { api, fmtMoney, localDateISO } from '../lib/api'
import { Lang, translate } from '../i18n/dict'
import { Modal } from '../components/Modal'
import { FluentInfoBar, FluentBadge, type ToastFn } from '../components/FluentUI'

interface CalendarPageProps {
  lang: Lang
  refreshTick: number
  onChanged: () => void
  onToast?: ToastFn
}

const QUIET_MONTH_TITLES_ZH = [
  '本月暂无扣款，钱包平安无事',
  '这个月风平浪静，省下的钱够囤一箱红茶',
  '本月零续费日，安心喝口冰红茶',
  '压力马斯内，这个月没有任何账单到期',
]

const QUIET_MONTH_TITLES_EN = [
  'Quiet month ahead — your wallet is safe',
  'Smooth sailing — enough saved for a case of iced black tea',
  'Zero renewals due this month — sip in peace',
  'All clear — no bills expiring this month',
]

export const CalendarPage: React.FC<CalendarPageProps> = ({
  lang,
  refreshTick,
  onChanged,
  onToast,
}) => {
  const t = (k: string) => translate(lang, k)
  const now = new Date()
  const [year, setYear] = useState(now.getFullYear())
  const [month, setMonth] = useState(now.getMonth() + 1)
  const [data, setData] = useState<any>(null)
  const [loading, setLoading] = useState(true)
  const [selectedDay, setSelectedDay] = useState<{ date: string; events: any[] } | null>(null)
  const [renewingId, setRenewingId] = useState<string | null>(null)
  const reqIdRef = useRef(0)

  const load = async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await api(`/api/v1/dashboard/calendar?year=${year}&month=${month}`)
      if (reqId !== reqIdRef.current) return null
      setData(res)
      return res
    } catch (e: any) {
      if (reqId !== reqIdRef.current) return null
      onToast?.(e.message || (lang === 'zh' ? '日历加载失败' : 'Failed to load calendar'), 'error')
      return null
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }

  useEffect(() => {
    load()
  }, [year, month, refreshTick])

  const shift = (delta: number) => {
    let m = month + delta
    let y = year
    if (m < 1) {
      m = 12
      y--
    }
    if (m > 12) {
      m = 1
      y++
    }
    setYear(y)
    setMonth(m)
  }

  const goToday = () => {
    const d = new Date()
    setYear(d.getFullYear())
    setMonth(d.getMonth() + 1)
  }

  const events: any[] = data?.events || []
  const paidEvents: any[] = data?.paid_events || []
  const baseCur: string = data?.base_currency || 'CNY'
  const paidTotal: number = Number(data?.paid_total) || 0
  const pendingTotal: number = Number(data?.pending_total) || 0
  const monthTotal: number =
    typeof data?.month_total === 'number'
      ? data.month_total
      : Math.round((paidTotal + pendingTotal) * 100) / 100

  const { eventsByDate, paidByDate, spendByDate } = useMemo(() => {
    const byDate: Record<string, any[]> = {}
    const paidMap: Record<string, any[]> = {}
    const sums: Record<string, number> = {}
    for (const ev of events) {
      if (!byDate[ev.date]) byDate[ev.date] = []
      byDate[ev.date].push(ev)
      const val = Number(ev.base_amount) || 0
      if (val > 0) sums[ev.date] = (sums[ev.date] || 0) + val
    }
    for (const pe of paidEvents) {
      if (!paidMap[pe.date]) paidMap[pe.date] = []
      paidMap[pe.date].push(pe)
      const val = Number(pe.base_amount) || 0
      if (val > 0) sums[pe.date] = (sums[pe.date] || 0) + val
    }
    return { eventsByDate: byDate, paidByDate: paidMap, spendByDate: sums }
  }, [events, paidEvents])

  const firstDay = new Date(year, month - 1, 1)
  // Mon=0 .. Sun=6
  const startOffset = (firstDay.getDay() + 6) % 7
  const daysInMonth = new Date(year, month, 0).getDate()

  const cells: (number | null)[] = []
  for (let i = 0; i < startOffset; i++) cells.push(null)
  for (let d = 1; d <= daysInMonth; d++) cells.push(d)
  while (cells.length % 7 !== 0) cells.push(null)

  const todayStr = localDateISO()
  const weekdays =
    lang === 'zh'
      ? ['一', '二', '三', '四', '五', '六', '日']
      : ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']

  const renewFromCalendar = async (ev: any) => {
    setRenewingId(ev.id)
    try {
      const res = await api<any>(`/api/v1/subscriptions/${ev.id}/renew`, {
        method: 'POST',
        body: '{}',
      })
      const newDate = res?.subscription?.next_renewal_date || ''
      onToast?.(
        lang === 'zh'
          ? `「${ev.title}」续费成功，下次续费日：${newDate || '已更新'}`
          : `Renewed "${ev.title}" → ${newDate || 'updated'}`,
        'success',
      )
      const updated = await load()
      onChanged()
      if (selectedDay) {
        const remaining = (updated?.events || []).filter((item: any) => item.date === selectedDay.date)
        const remainingPaid = (updated?.paid_events || []).filter((item: any) => item.date === selectedDay.date)
        if (remaining.length === 0 && remainingPaid.length === 0) setSelectedDay(null)
        else setSelectedDay({ date: selectedDay.date, events: [...remainingPaid.map((p: any) => ({ ...p, _paid: true })), ...remaining] })
      }
    } catch (e: any) {
      onToast?.(e.message || (lang === 'zh' ? '续费失败' : 'Renewal failed'), 'error')
    } finally {
      setRenewingId(null)
    }
  }

  const handleDayClick = (ds: string, evs: any[]) => {
    if (evs.length > 0) {
      setSelectedDay({ date: ds, events: evs })
    } else {
      onToast?.(
        lang === 'zh'
          ? `${ds} 暂无到期或扣款项`
          : `${ds} is quiet — enjoy your black tea`,
        'info',
      )
    }
  }

  const selectedDayTotal = useMemo(() => {
    if (!selectedDay) return 0
    return selectedDay.events.reduce((acc, ev) => acc + (Number(ev.base_amount) || 0), 0)
  }, [selectedDay])

  const eventChipClass = (ev: any) => {
    if (ev.kind === 'domain') {
      return 'bg-violet-500/15 text-violet-700 dark:text-violet-300 border border-violet-500/20'
    }
    if (ev.days_until <= 7) {
      return 'bg-red-500/15 text-red-700 dark:text-red-300 border border-red-500/25'
    }
    if (ev.auto_renew) {
      return 'bg-cyan-500/15 text-cyan-700 dark:text-cyan-300 border border-cyan-500/25'
    }
    return 'bg-blue-500/15 text-blue-700 dark:text-blue-300 border border-blue-500/20'
  }

  return (
    <div className="space-y-4">
      {/* Calendar Toolbar + Unified Legend Footer */}
      <div className="card p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <button
              onClick={() => shift(-1)}
              className="btn-secondary h-9 w-9 !p-0"
              aria-label="Previous month"
            >
              <ChevronLeft className="w-4 h-4" />
            </button>
            <div className="h-9 inline-flex items-center gap-2 text-base font-semibold tabular-nums min-w-[126px] justify-center">
              <CalendarDays className="w-4 h-4 text-[var(--accent)]" />
              <span>
                {year}-{String(month).padStart(2, '0')}
              </span>
            </div>
            <button
              onClick={() => shift(1)}
              className="btn-secondary h-9 w-9 !p-0"
              aria-label="Next month"
            >
              <ChevronRight className="w-4 h-4" />
            </button>
            <button onClick={goToday} className="btn-secondary h-9 text-xs !px-3">
              {lang === 'zh' ? '本月' : 'Today'}
            </button>
            <FluentBadge color="neutral" appearance="tint">
              {events.length > 0 && paidEvents.length > 0
                ? lang === 'zh'
                  ? `已付 ${paidEvents.length} · 待付 ${events.length}`
                  : `${paidEvents.length} paid · ${events.length} due`
                : `${events.length + paidEvents.length} ${lang === 'zh' ? '项' : 'events'}`}
            </FluentBadge>
          </div>

          <div className="flex flex-wrap items-center gap-4 text-right tabular-nums">
            <div>
              <div className="text-[10px] text-[var(--text-muted)]">
                {lang === 'zh' ? '已实付（锁定）' : 'Paid (Locked)'}
              </div>
              <div className="text-sm font-bold text-emerald-600 dark:text-emerald-400">
                {fmtMoney(paidTotal, baseCur)}
              </div>
            </div>
            <div>
              <div className="text-[10px] text-[var(--text-muted)]">
                {lang === 'zh' ? '待付预估（实时）' : 'Pending (Live)'}
              </div>
              <div className="text-sm font-bold text-amber-600 dark:text-amber-400">
                {fmtMoney(pendingTotal, baseCur)}
              </div>
            </div>
            <div className="pl-3 border-l border-[var(--border)]">
              <div className="text-[10px] text-[var(--text-muted)]">
                {lang === 'zh' ? '本月预计' : 'Month Total'}
              </div>
              <div className="text-base font-bold text-[var(--accent)]">
                {fmtMoney(monthTotal, baseCur)}
              </div>
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--border)] pt-3 text-xs text-[var(--text-muted)]">
          <div className="flex flex-wrap items-center gap-3">
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2.5 h-2.5 rounded-sm bg-emerald-500/80" />
              <span>{lang === 'zh' ? '已实付（锁定汇率）' : 'Paid (Locked FX)'}</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2.5 h-2.5 rounded-sm bg-red-500/70" />
              <span>{lang === 'zh' ? '7日内紧急 / 已逾期' : 'Urgent (≤7d)'}</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2.5 h-2.5 rounded-sm bg-blue-500/70" />
              <span>{lang === 'zh' ? '手动续费订阅' : 'Manual renewal'}</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2.5 h-2.5 rounded-sm bg-cyan-500/70" />
              <span>{lang === 'zh' ? '自动续费订阅' : 'Auto-renew'}</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2.5 h-2.5 rounded-sm bg-violet-500/70" />
              <span>{lang === 'zh' ? '域名到期' : 'Domain expiry'}</span>
            </span>
          </div>
          <span className="text-[11px] opacity-80">
            {lang === 'zh' ? '点击日期查看明细或快捷续费' : 'Click any day to inspect or renew'}
          </span>
        </div>
      </div>

      {/* Quiet Month Witty Banner */}
      {!loading && events.length === 0 && paidEvents.length === 0 && (
        <FluentInfoBar
          intent="success"
          title={
            lang === 'zh'
              ? QUIET_MONTH_TITLES_ZH[(year * 12 + month) % QUIET_MONTH_TITLES_ZH.length]
              : QUIET_MONTH_TITLES_EN[(year * 12 + month) % QUIET_MONTH_TITLES_EN.length]
          }
          message={
            lang === 'zh'
              ? `${year}-${String(month).padStart(2, '0')} 没有任何到期的订阅或域名，钱包获得了宝贵的喘息时间。`
              : `No renewals or domain expiries scheduled for ${year}-${String(month).padStart(2, '0')}.`
          }
        />
      )}

      {/* Calendar Grid */}
      <div className="card overflow-hidden">
        <div className="overflow-x-auto">
          <div className="min-w-[640px]">
            <div className="grid grid-cols-7 border-b border-[var(--border)] bg-[var(--surface-2)]/80 text-xs font-semibold text-[var(--text-muted)]">
              {weekdays.map((w) => (
                <div key={w} className="py-2.5 text-center">
                  {w}
                </div>
              ))}
            </div>
            <div className="grid grid-cols-7 divide-x divide-y divide-[var(--border)]">
          {cells.map((day, idx) => {
            if (day === null) {
              return <div key={idx} className="min-h-[104px] bg-[var(--surface-2)]/25" />
            }
            const ds = `${year}-${String(month).padStart(2, '0')}-${String(day).padStart(2, '0')}`
            const evs = eventsByDate[ds] || []
            const pEvs = paidByDate[ds] || []
            const combinedEvs = [...pEvs.map((p: any) => ({ ...p, _paid: true })), ...evs]
            const daySum = spendByDate[ds] || 0
            const isToday = ds === todayStr
            return (
              <button
                key={ds}
                type="button"
                onClick={() => handleDayClick(ds, combinedEvs)}
                className={`min-h-[104px] p-2 text-left align-top flex flex-col gap-1.5 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--accent)]/50 ${
                  combinedEvs.length > 0
                    ? 'hover:bg-[var(--surface-2)]/70'
                    : 'hover:bg-[var(--surface-2)]/35'
                } ${isToday ? 'bg-[var(--accent-soft)]/55' : ''}`}
              >
                <div className="flex items-start justify-between gap-1 w-full">
                  <span
                    className={`inline-flex items-center justify-center min-w-[22px] h-[22px] px-1 rounded-md text-xs font-semibold tabular-nums ${
                      isToday
                        ? 'bg-[var(--accent)] text-white'
                        : 'text-[var(--text-muted)]'
                    }`}
                  >
                    {day}
                  </span>
                  {daySum > 0 && (
                    <span className="px-1.5 py-0.5 rounded-md bg-[var(--surface)] border border-[var(--border)] text-[10px] font-bold tabular-nums text-[var(--accent)] leading-none truncate max-w-[104px] whitespace-nowrap">
                      {fmtMoney(daySum, baseCur)}
                    </span>
                  )}
                </div>

                {combinedEvs.length > 0 ? (
                  <div className="space-y-1 w-full">
                    {combinedEvs.slice(0, 3).map((ev) =>
                      ev._paid ? (
                        <div
                          key={`paid-${ev.id}`}
                          className="px-1.5 py-0.5 rounded text-[10px] font-medium truncate bg-emerald-500/18 text-emerald-700 dark:text-emerald-300 border border-emerald-500/30"
                        >
                          {`✓ ${ev.title}`}
                        </div>
                      ) : (
                        <div
                          key={`${ev.kind}-${ev.id}`}
                          className={`px-1.5 py-0.5 rounded text-[10px] font-medium truncate ${eventChipClass(ev)}`}
                        >
                          {ev.title}
                        </div>
                      ),
                    )}
                    {combinedEvs.length > 3 && (
                      <div className="text-[10px] text-[var(--text-muted)] px-1 font-medium">
                        +{combinedEvs.length - 3} {lang === 'zh' ? '项' : 'more'}
                      </div>
                    )}
                  </div>
                ) : (
                  isToday && (
                    <div className="mt-auto text-[10px] text-[var(--text-muted)] opacity-70 inline-flex items-center gap-1">
                      <Coffee className="w-3 h-3" />
                      <span>{lang === 'zh' ? '今日安好' : 'Quiet'}</span>
                    </div>
                  )
                )}
              </button>
            )
          })}
            </div>
          </div>
        </div>
      </div>

      {/* Day Detail Modal */}
      <Modal
        open={!!selectedDay}
        onClose={() => setSelectedDay(null)}
        title={`${selectedDay?.date || ''} · ${lang === 'zh' ? '到期与续费明细' : 'Renewals & Expiries'}`}
        subtitle={
          selectedDay
            ? `${selectedDay.events.length} ${lang === 'zh' ? '项' : 'items'}${
                selectedDayTotal > 0
                  ? ` · ${lang === 'zh' ? '当日合计' : 'Day subtotal'} ${fmtMoney(
                      selectedDayTotal,
                      baseCur,
                    )}`
                  : ''
              }`
            : undefined
        }
        maxWidth="max-w-lg"
      >
        <div className="space-y-2.5">
          {(selectedDay?.events || []).map((ev) => {
            if (ev._paid) {
              return (
                <div
                  key={`paid-${ev.id}`}
                  className="flex flex-wrap sm:flex-nowrap items-center justify-between gap-3 border border-emerald-500/30 bg-emerald-500/6 rounded-xl p-3.5"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-semibold text-sm truncate">{ev.title}</span>
                      <FluentBadge color="success" appearance="tint" className="!text-[10px]">
                        {lang === 'zh' ? '已实付' : 'Paid'}
                      </FluentBadge>
                      {ev.promo_note && (
                        <FluentBadge color="warning" appearance="tint" className="!text-[10px]">
                          {ev.promo_note}
                        </FluentBadge>
                      )}
                    </div>
                    <div className="text-xs text-[var(--text-muted)] flex flex-wrap items-center gap-1.5">
                      {ev.vendor && <span>{ev.vendor}</span>}
                      {ev.vendor && <span>·</span>}
                      <span>
                        {ev.fx_source === 'manual'
                          ? lang === 'zh' ? '手动锁定入账汇率' : 'Manual locked FX'
                          : lang === 'zh' ? '付款时锁定汇率' : 'Locked FX at payment'}
                      </span>
                    </div>
                  </div>
                  <div className="text-right tabular-nums shrink-0 ml-auto">
                    <div className="text-xs font-bold text-emerald-700 dark:text-emerald-300">
                      {fmtMoney(ev.paid_amount, ev.currency)}
                    </div>
                    {ev.currency && ev.currency !== baseCur && Number(ev.base_amount) > 0 && (
                      <div className="text-[10px] text-[var(--text-muted)]">
                        ≈ {fmtMoney(ev.base_amount, baseCur)}
                        {Number(ev.fx_rate) > 0 ? ` @${Number(ev.fx_rate).toFixed(2)}` : ''}
                      </div>
                    )}
                  </div>
                </div>
              )
            }
            const urgent = ev.days_until <= 7
            return (
              <div
                key={`${ev.kind}-${ev.id}`}
                className="flex flex-wrap sm:flex-nowrap items-center justify-between gap-3 border border-[var(--border)] bg-[var(--surface-2)]/35 rounded-xl p-3.5"
              >
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-semibold text-sm truncate">{ev.title}</span>
                    <FluentBadge
                      color={ev.kind === 'domain' ? 'violet' : urgent ? 'danger' : 'info'}
                      appearance="tint"
                      className="!text-[10px]"
                    >
                      {ev.kind === 'domain'
                        ? lang === 'zh' ? '域名到期' : 'Domain'
                        : t(`cat_${ev.category}`)}
                    </FluentBadge>
                    {ev.auto_renew && (
                      <FluentBadge color="success" appearance="outline" className="!text-[10px]">
                        {lang === 'zh' ? '自动续' : 'Auto'}
                      </FluentBadge>
                    )}
                  </div>
                  <div className="text-xs text-[var(--text-muted)] flex flex-wrap items-center gap-1.5">
                    {ev.kind === 'subscription' && <span>{t(`cyc_${ev.billing_cycle}`)}</span>}
                    {ev.vendor && (
                      <>
                        {ev.kind === 'subscription' && <span>·</span>}
                        <span>{ev.vendor}</span>
                      </>
                    )}
                    <span>·</span>
                    <span
                      className={`tabular-nums font-medium ${
                        urgent ? 'text-red-500' : 'text-[var(--text-muted)]'
                      }`}
                    >
                      {ev.days_until < 0
                        ? `${Math.abs(ev.days_until)}d ${t('overdueDays')}`
                        : ev.days_until === 0
                        ? t('dueToday')
                        : `${ev.days_until} ${t('daysLeft')}`}
                    </span>
                  </div>
                </div>

                <div className="flex items-center gap-2.5 shrink-0 ml-auto">
                  {ev.amount > 0 && (
                    <div className="text-right tabular-nums">
                      <div className="text-xs font-bold">{fmtMoney(ev.amount, ev.currency)}</div>
                      {ev.currency && ev.currency !== baseCur && ev.base_amount > 0 && (
                        <div className="text-[10px] text-[var(--text-muted)]">
                          ≈ {fmtMoney(ev.base_amount, baseCur)}
                        </div>
                      )}
                    </div>
                  )}
                  {ev.kind === 'subscription' && (
                    <button
                      onClick={() => renewFromCalendar(ev)}
                      disabled={renewingId === ev.id}
                      className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs"
                    >
                      <RefreshCw
                        className={`w-3 h-3 ${renewingId === ev.id ? 'animate-spin' : ''}`}
                      />
                      <span>{lang === 'zh' ? '续费' : t('renew')}</span>
                    </button>
                  )}
                </div>
              </div>
            )
          })}
        </div>
      </Modal>
    </div>
  )
}
