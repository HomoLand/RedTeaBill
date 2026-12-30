import React, { useEffect, useMemo, useRef, useState } from 'react'
import { ChevronLeft, ChevronRight, RefreshCw, Coffee, CalendarDays, Sparkles, Loader2 } from 'lucide-react'
import { api, fmtFXRate, fmtMoney, localDateISO } from '../lib/api'
import { formatVendor } from '../lib/providers'
import { Lang, createTranslator } from '../i18n'
import { Modal } from '../components/Modal'
import { FluentInfoBar, FluentBadge, type ToastFn } from '../components/FluentUI'
import { SegmentedControl } from '../components/PagePrimitives'
import { ForecastView } from './calendar/ForecastView'
import { WrappedModal } from '../components/WrappedModal'

interface CalendarPageProps {
  lang: Lang
  aiEnabled?: boolean
  aiRenewalEnabled?: boolean
  refreshTick: number
  onChanged: () => void
  onToast?: ToastFn
}

export const CalendarPage: React.FC<CalendarPageProps> = ({
  lang,
  aiEnabled,
  aiRenewalEnabled,
  refreshTick,
  onChanged,
  onToast,
}) => {
  const { t, tList } = createTranslator(lang)
  const now = new Date()
  const [year, setYear] = useState(now.getFullYear())
  const [month, setMonth] = useState(now.getMonth() + 1)
  const [data, setData] = useState<any>(null)
  const [loading, setLoading] = useState(true)
  const [selectedDay, setSelectedDay] = useState<{ date: string; events: any[] } | null>(null)
  const [viewMode, setViewMode] = useState<'calendar' | 'forecast'>('calendar')
  const [wrappedOpen, setWrappedOpen] = useState(false)
  const [renewingId, setRenewingId] = useState<string | null>(null)
  const [adviceMap, setAdviceMap] = useState<Record<string, any>>({})
  const [adviceLoadingIds, setAdviceLoadingIds] = useState<Record<string, boolean>>({})
  const reqIdRef = useRef(0)
  const adviceGenRef = useRef(0)

  useEffect(() => {
    adviceGenRef.current++
    setAdviceMap({})
    setAdviceLoadingIds({})
  }, [lang])

  const checkRenewalAdvice = async (subId: string) => {
    if (adviceLoadingIds[subId]) return
    const gen = adviceGenRef.current
    setAdviceLoadingIds((prev) => ({ ...prev, [subId]: true }))
    try {
      const res = await api<any>('/api/v1/llm/renewal-advice', {
        method: 'POST',
        body: JSON.stringify({ subscription_id: subId, lang }),
      })
      if (gen !== adviceGenRef.current) return
      setAdviceMap((prev) => ({ ...prev, [subId]: res }))
    } catch (e: any) {
      if (gen !== adviceGenRef.current) return
      onToast?.(e.message || t('subs.renew.adviceFailed'), 'error')
    } finally {
      if (gen === adviceGenRef.current) {
        setAdviceLoadingIds((prev) => {
          const next = { ...prev }
          delete next[subId]
          return next
        })
      }
    }
  }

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
      onToast?.(e.message || t('calendar.loadError'), 'error')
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

  const { eventsByDate, paidByDate, spendByDate, monthTimeline } = useMemo(() => {
    const byDate: Record<string, any[]> = {}
    const paidMap: Record<string, any[]> = {}
    const sums: Record<string, number> = {}
    const timeline: any[] = []
    for (const ev of events) {
      if (!byDate[ev.date]) byDate[ev.date] = []
      byDate[ev.date].push(ev)
      const val = Number(ev.base_amount) || 0
      if (val > 0) sums[ev.date] = (sums[ev.date] || 0) + val
      timeline.push({ ...ev, _paid: false })
    }
    for (const pe of paidEvents) {
      if (!paidMap[pe.date]) paidMap[pe.date] = []
      paidMap[pe.date].push(pe)
      const val = Number(pe.base_amount) || 0
      if (val > 0) sums[pe.date] = (sums[pe.date] || 0) + val
      timeline.push({ ...pe, _paid: true })
    }
    timeline.sort((a, b) => {
      const d = String(a.date || '').localeCompare(String(b.date || ''))
      if (d !== 0) return d
      if (a._paid !== b._paid) return a._paid ? -1 : 1
      return String(a.title || '').localeCompare(String(b.title || ''))
    })
    return { eventsByDate: byDate, paidByDate: paidMap, spendByDate: sums, monthTimeline: timeline }
  }, [events, paidEvents])

  const firstDay = new Date(year, month - 1, 1)
  const startOffset = (firstDay.getDay() + 6) % 7
  const daysInMonth = new Date(year, month, 0).getDate()

  const cells: (number | null)[] = []
  for (let i = 0; i < startOffset; i++) cells.push(null)
  for (let d = 1; d <= daysInMonth; d++) cells.push(d)
  while (cells.length % 7 !== 0) cells.push(null)

  const todayStr = localDateISO()
  const weekdays = tList('calendar.weekdays')
  const quietTitles = tList('calendar.quietMonthTitles')
  const ym = `${year}-${String(month).padStart(2, '0')}`

  const renewFromCalendar = async (ev: any) => {
    setRenewingId(ev.id)
    try {
      const res = await api<any>(`/api/v1/subscriptions/${ev.id}/renew`, {
        method: 'POST',
        body: '{}',
      })
      const newDate = res?.subscription?.next_renewal_date || t('calendar.renewUpdated')
      setAdviceMap((prev) => {
        if (!(ev.id in prev)) return prev
        const next = { ...prev }
        delete next[ev.id]
        return next
      })
      onToast?.(t('calendar.renewSuccess', { title: ev.title, date: newDate }), 'success')
      const updated = await load()
      onChanged()
      if (selectedDay) {
        const remaining = (updated?.events || []).filter((item: any) => item.date === selectedDay.date)
        const remainingPaid = (updated?.paid_events || []).filter((item: any) => item.date === selectedDay.date)
        if (remaining.length === 0 && remainingPaid.length === 0) setSelectedDay(null)
        else setSelectedDay({ date: selectedDay.date, events: [...remainingPaid.map((p: any) => ({ ...p, _paid: true })), ...remaining] })
      }
    } catch (e: any) {
      onToast?.(e.message || t('calendar.renewFailed'), 'error')
    } finally {
      setRenewingId(null)
    }
  }

  const handleDayClick = (ds: string, evs: any[]) => {
    if (evs.length > 0) {
      setSelectedDay({ date: ds, events: evs })
    } else {
      onToast?.(t('calendar.quietDay', { date: ds }), 'info')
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

  const eventDotClass = (ev: any) => {
    if (ev._paid) return 'bg-emerald-500'
    if (ev.kind === 'domain') return 'bg-violet-500'
    if (ev.days_until <= 7) return 'bg-red-500'
    if (ev.auto_renew) return 'bg-cyan-500'
    return 'bg-blue-500'
  }

  return (
    <div className="space-y-3.5 sm:space-y-4">
      <div className="flex items-center justify-between gap-2">
        <SegmentedControl
          size="md"
          value={viewMode}
          onChange={setViewMode}
          items={[
            { value: 'calendar' as const, label: t('forecast.tabCalendar') },
            { value: 'forecast' as const, label: t('forecast.tabForecast') },
          ]}
        />
        <button
          type="button"
          onClick={() => setWrappedOpen(true)}
          className="btn-secondary !h-8 !min-h-0 !py-0 !px-2.5 text-xs shrink-0 whitespace-nowrap"
        >
          <Coffee className="w-3.5 h-3.5 text-[var(--accent)]" />
          <span>{t('wrapped.triggerBtn')}</span>
        </button>
      </div>

      <WrappedModal
        lang={lang}
        open={wrappedOpen}
        aiEnabled={aiEnabled}
        initialYear={year}
        initialMonth={month}
        onClose={() => setWrappedOpen(false)}
        onToast={onToast}
      />

      {viewMode === 'forecast' ? (
        <ForecastView lang={lang} refreshTick={refreshTick} onToast={onToast} />
      ) : (
        <>
      <div className="card p-3.5 sm:p-5 space-y-3">
        <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2.5 sm:gap-3">
          {/* Bilaterally anchored month nav on mobile, inline cluster on desktop */}
          <div className="flex items-center justify-between sm:justify-start gap-2 w-full sm:w-auto">
            <div className="flex items-center gap-1 sm:gap-1.5 shrink-0">
              <button
                onClick={() => shift(-1)}
                className="btn-secondary !h-8 !w-8 !min-h-0 !p-0"
                aria-label={t('calendar.prevMonth')}
              >
                <ChevronLeft className="w-4 h-4" />
              </button>
              <div className="h-8 inline-flex items-center gap-1 sm:gap-1.5 text-sm sm:text-[15px] font-semibold tabular-nums min-w-[82px] sm:min-w-[112px] justify-center whitespace-nowrap">
                <CalendarDays className="w-3.5 h-3.5 sm:w-4 sm:h-4 text-[var(--accent)] shrink-0" />
                <span>{ym}</span>
              </div>
              <button
                onClick={() => shift(1)}
                className="btn-secondary !h-8 !w-8 !min-h-0 !p-0"
                aria-label={t('calendar.nextMonth')}
              >
                <ChevronRight className="w-4 h-4" />
              </button>
            </div>
            <div className="flex items-center gap-1 sm:gap-1.5 shrink-0">
              <button onClick={goToday} className="btn-secondary !h-8 !min-h-0 !py-0 text-xs !px-2 sm:!px-2.5 whitespace-nowrap">
                {t('calendar.today')}
              </button>
              <FluentBadge color="neutral" appearance="tint" className="!h-8 !py-0 !px-1.5 sm:!px-2 !text-[10.5px] sm:!text-[11px] tabular-nums shrink-0">
                {events.length > 0 && paidEvents.length > 0
                  ? t('calendar.paidDueCount', { paid: paidEvents.length, due: events.length })
                  : t('calendar.eventCount', { count: events.length + paidEvents.length })}
              </FluentBadge>
            </div>
          </div>

          <div className="grid grid-cols-3 gap-2 w-full sm:w-auto sm:flex sm:items-center sm:gap-4 text-left sm:text-right tabular-nums">
            <div className="min-w-0 rounded-lg bg-[var(--surface-subtle)] border border-[var(--border)]/70 px-2.5 py-1.5 sm:bg-transparent sm:border-0 sm:p-0">
              <div className="text-[10px] leading-tight text-[var(--text-muted)] truncate">
                {t('calendar.paidLocked')}
              </div>
              <div className="text-xs sm:text-sm font-bold text-emerald-600 dark:text-emerald-400 truncate mt-0.5 sm:mt-0">
                {fmtMoney(paidTotal, baseCur, lang)}
              </div>
            </div>
            <div className="min-w-0 rounded-lg bg-[var(--surface-subtle)] border border-[var(--border)]/70 px-2.5 py-1.5 sm:bg-transparent sm:border-0 sm:p-0">
              <div className="text-[10px] leading-tight text-[var(--text-muted)] truncate">
                {t('calendar.pendingLive')}
              </div>
              <div className="text-xs sm:text-sm font-bold text-amber-600 dark:text-amber-400 truncate mt-0.5 sm:mt-0">
                {fmtMoney(pendingTotal, baseCur, lang)}
              </div>
            </div>
            <div className="min-w-0 rounded-lg bg-[var(--surface-subtle)] border border-[var(--border)]/70 px-2.5 py-1.5 sm:bg-transparent sm:border-0 sm:p-0 sm:pl-3.5 sm:border-l sm:border-[var(--border)] sm:rounded-none">
              <div className="text-[10px] leading-tight text-[var(--text-muted)] truncate">
                {t('calendar.monthTotal')}
              </div>
              <div className="text-xs sm:text-[15px] font-bold text-[var(--accent)] truncate mt-0.5 sm:mt-0">
                {fmtMoney(monthTotal, baseCur, lang)}
              </div>
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between sm:justify-start gap-x-3 gap-y-1 border-t border-[var(--border)] pt-2.5 text-[10.5px] sm:text-xs text-[var(--text-muted)]">
          <span className="inline-flex items-center gap-1 whitespace-nowrap">
            <span className="w-2 h-2 sm:w-2.5 sm:h-2.5 rounded-sm bg-emerald-500/80 shrink-0" />
            <span>{t('calendar.legendPaid')}</span>
          </span>
          <span className="inline-flex items-center gap-1 whitespace-nowrap">
            <span className="w-2 h-2 sm:w-2.5 sm:h-2.5 rounded-sm bg-red-500/70 shrink-0" />
            <span>{t('calendar.legendUrgent')}</span>
          </span>
          <span className="inline-flex items-center gap-1 whitespace-nowrap">
            <span className="w-2 h-2 sm:w-2.5 sm:h-2.5 rounded-sm bg-blue-500/70 shrink-0" />
            <span>{t('calendar.legendManual')}</span>
          </span>
          <span className="inline-flex items-center gap-1 whitespace-nowrap">
            <span className="w-2 h-2 sm:w-2.5 sm:h-2.5 rounded-sm bg-cyan-500/70 shrink-0" />
            <span>{t('calendar.legendAuto')}</span>
          </span>
          <span className="inline-flex items-center gap-1 whitespace-nowrap">
            <span className="w-2 h-2 sm:w-2.5 sm:h-2.5 rounded-sm bg-violet-500/70 shrink-0" />
            <span>{t('calendar.legendDomain')}</span>
          </span>
        </div>
      </div>

      {!loading && events.length === 0 && paidEvents.length === 0 && (
        <FluentInfoBar
          intent="success"
          title={quietTitles[(year * 12 + month) % quietTitles.length]}
        />
      )}

      <div className="card overflow-hidden">
        {/* Compact mobile 7-column dot grid */}
        <div className="sm:hidden">
          <div className="grid grid-cols-7 border-b border-[var(--border)] bg-[var(--surface-2)]/80 text-[10px] font-semibold text-[var(--text-muted)]">
            {weekdays.map((w) => (
              <div key={w} className="py-1.5 text-center truncate px-0.5">
                {w}
              </div>
            ))}
          </div>
          <div className="grid grid-cols-7 divide-x divide-y divide-[var(--border)]">
            {cells.map((day, idx) => {
              if (day === null) {
                return <div key={`m-empty-${idx}`} className="min-h-[42px] bg-[var(--surface-2)]/25" />
              }
              const ds = `${ym}-${String(day).padStart(2, '0')}`
              const evs = eventsByDate[ds] || []
              const pEvs = paidByDate[ds] || []
              const combinedEvs = [...pEvs.map((p: any) => ({ ...p, _paid: true })), ...evs]
              const isToday = ds === todayStr
              return (
                <button
                  key={`m-${ds}`}
                  type="button"
                  onClick={() => handleDayClick(ds, combinedEvs)}
                  className={`min-h-[42px] p-1 flex flex-col items-center justify-between gap-0.5 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--accent)]/50 ${
                    isToday
                      ? 'bg-[var(--accent-soft)]/55'
                      : combinedEvs.length > 0
                        ? 'bg-[var(--surface-2)]/25 active:bg-[var(--surface-2)]/60'
                        : 'active:bg-[var(--surface-2)]/60'
                  }`}
                >
                  <span
                    className={`inline-flex items-center justify-center min-w-[20px] h-[20px] px-1 rounded-md text-[11px] font-semibold tabular-nums leading-none ${
                      isToday ? 'bg-[var(--accent)] text-white' : 'text-[var(--text-muted)]'
                    }`}
                  >
                    {day}
                  </span>
                  <div className="flex items-center justify-center gap-0.5 min-h-[10px]">
                    {combinedEvs.slice(0, 3).map((ev, eIdx) => (
                      <span
                        key={`${ev._paid ? 'p' : ev.kind}-${ev.id}-${eIdx}`}
                        className={`w-1.5 h-1.5 rounded-full shrink-0 ${eventDotClass(ev)}`}
                      />
                    ))}
                    {combinedEvs.length > 3 && (
                      <span className="text-[8px] font-bold leading-none text-[var(--text-muted)]">
                        +{combinedEvs.length - 3}
                      </span>
                    )}
                  </div>
                </button>
              )
            })}
          </div>
        </div>

        {/* Full desktop 7-column grid */}
        <div className="hidden sm:block overflow-x-auto">
          <div className="min-w-[640px]">
            <div className="grid grid-cols-7 border-b border-[var(--border)] bg-[var(--surface-2)]/80 text-xs font-semibold text-[var(--text-muted)]">
              {weekdays.map((w) => (
                <div key={w} className="py-2 text-center">
                  {w}
                </div>
              ))}
            </div>
            <div className="grid grid-cols-7 divide-x divide-y divide-[var(--border)]">
              {cells.map((day, idx) => {
                if (day === null) {
                  return <div key={idx} className="min-h-[92px] lg:min-h-[96px] bg-[var(--surface-2)]/25" />
                }
                const ds = `${ym}-${String(day).padStart(2, '0')}`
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
                    className={`min-w-0 min-h-[92px] lg:min-h-[96px] p-1.5 text-left align-top flex flex-col gap-1 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--accent)]/50 ${
                      combinedEvs.length > 0
                        ? 'hover:bg-[var(--surface-2)]/70'
                        : 'hover:bg-[var(--surface-2)]/35'
                    } ${isToday ? 'bg-[var(--accent-soft)]/55' : ''}`}
                  >
                    <div className="flex items-start justify-between gap-1 w-full min-w-0">
                      <span
                        className={`inline-flex items-center justify-center shrink-0 min-w-[22px] h-[22px] px-1 rounded-md text-xs font-semibold tabular-nums ${
                          isToday
                            ? 'bg-[var(--accent)] text-white'
                            : 'text-[var(--text-muted)]'
                        }`}
                      >
                        {day}
                      </span>
                      {daySum > 0 && (
                        <span
                          title={fmtMoney(daySum, baseCur, lang)}
                          className="min-w-0 px-1.5 py-0.5 rounded-md bg-[var(--surface)] border border-[var(--border)] text-[10px] font-bold tabular-nums text-[var(--accent)] leading-none truncate whitespace-nowrap"
                        >
                          {fmtMoney(daySum, baseCur, lang)}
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
                            {t('calendar.moreCount', { count: combinedEvs.length - 3 })}
                          </div>
                        )}
                      </div>
                    ) : (
                      isToday && (
                        <div className="mt-auto text-[10px] text-[var(--text-muted)] opacity-70 inline-flex items-center gap-1">
                          <Coffee className="w-3 h-3" />
                          <span>{t('calendar.todayQuiet')}</span>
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

      {/* Mobile chronological event list */}
      {monthTimeline.length > 0 && (
        <div className="sm:hidden card overflow-hidden divide-y divide-[var(--border)]">
          {monthTimeline.map((ev, idx) => {
            const ds = ev.date
            const dayCombined = [
              ...(paidByDate[ds] || []).map((p: any) => ({ ...p, _paid: true })),
              ...(eventsByDate[ds] || []),
            ]
            const urgent = !ev._paid && ev.days_until <= 7
            return (
              <button
                key={`tl-${ev._paid ? 'paid' : ev.kind}-${ev.id}-${idx}`}
                type="button"
                onClick={() => setSelectedDay({ date: ds, events: dayCombined })}
                className="w-full px-3 py-2 flex items-center justify-between gap-2.5 text-left active:bg-[var(--surface-2)]/60 transition-colors cursor-pointer"
              >
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex items-center gap-1.5 min-w-0">
                    <span className={`w-2 h-2 rounded-full shrink-0 ${eventDotClass(ev)}`} />
                    <span className="text-[11px] text-[var(--text-muted)] tabular-nums shrink-0">
                      {ds.slice(5)}
                    </span>
                    <span className="text-xs font-semibold text-[var(--text)] truncate">
                      {ev.title}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 pl-3.5">
                    {ev._paid ? (
                      <FluentBadge color="success" appearance="tint" className="!text-[10px] !px-1.5 !py-0">
                        {t('calendar.badgePaid')}
                      </FluentBadge>
                    ) : (
                      <FluentBadge
                        color={ev.kind === 'domain' ? 'violet' : urgent ? 'danger' : 'info'}
                        appearance="tint"
                        className="!text-[10px] !px-1.5 !py-0"
                      >
                        {ev.kind === 'domain' ? t('calendar.badgeDomain') : t(`cat_${ev.category}`)}
                      </FluentBadge>
                    )}
                    {!ev._paid && ev.days_until !== undefined && (
                      <span
                        className={`text-[10px] tabular-nums font-medium ${
                          urgent ? 'text-red-500' : 'text-[var(--text-muted)]'
                        }`}
                      >
                        {ev.days_until < 0
                          ? `${Math.abs(ev.days_until)}d ${t('overdueDays')}`
                          : ev.days_until === 0
                          ? t('dueToday')
                          : `${ev.days_until} ${t('daysLeft')}`}
                      </span>
                    )}
                  </div>
                </div>
                <div className="text-right tabular-nums shrink-0">
                  {ev._paid ? (
                    <div className="text-xs font-bold text-emerald-600 dark:text-emerald-400">
                      {fmtMoney(ev.paid_amount, ev.currency, lang)}
                    </div>
                  ) : ev.amount > 0 ? (
                    <div className="text-xs font-bold text-[var(--text)]">
                      {fmtMoney(ev.amount, ev.currency, lang)}
                    </div>
                  ) : null}
                </div>
              </button>
            )
          })}
        </div>
      )}

      <Modal
        open={!!selectedDay}
        onClose={() => setSelectedDay(null)}
        title={t('calendar.modalTitle', { date: selectedDay?.date || '' })}
        subtitle={
          selectedDay
            ? `${t('calendar.modalSubtitleCount', { count: selectedDay.events.length })}${
                selectedDayTotal > 0
                  ? ` · ${t('calendar.modalSubtitleTotal', {
                      amount: fmtMoney(selectedDayTotal, baseCur, lang),
                    })}`
                  : ''
              }`
            : undefined
        }
        maxWidth="max-w-lg"
      >
        <div className="space-y-2">
          {(selectedDay?.events || []).map((ev) => {
            if (ev._paid) {
              const evCur = String(ev.currency || '').toUpperCase()
              const dispCur = String(baseCur || '').toUpperCase()
              const showConversion = Boolean(
                evCur && dispCur && evCur !== dispCur && Number(ev.base_amount) > 0
              )
              const showFxSource = Boolean(
                showConversion && (ev.fx_source === 'manual' || ev.fx_source === 'auto')
              )
              return (
                <div
                  key={`paid-${ev.id}`}
                  className="flex flex-wrap sm:flex-nowrap items-center justify-between gap-2.5 border border-emerald-500/30 bg-emerald-500/6 rounded-lg p-2.5 sm:p-3"
                >
                  <div className="min-w-[140px] sm:min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-semibold text-sm truncate">{ev.title}</span>
                      <FluentBadge color="success" appearance="tint" className="!text-[10px]">
                        {t('calendar.badgePaid')}
                      </FluentBadge>
                      {ev.promo_note && (
                        <FluentBadge color="warning" appearance="tint" className="!text-[10px]">
                          {ev.promo_note}
                        </FluentBadge>
                      )}
                    </div>
                    {(ev.vendor || showFxSource) && (
                      <div className="text-xs text-[var(--text-muted)] flex flex-wrap items-center gap-1.5">
                        {ev.vendor && <span>{formatVendor(ev.vendor, lang)}</span>}
                        {ev.vendor && showFxSource && <span>·</span>}
                        {showFxSource && (
                          <span>
                            {ev.fx_source === 'manual'
                              ? t('calendar.fxManual')
                              : t('calendar.fxAuto')}
                          </span>
                        )}
                      </div>
                    )}
                  </div>
                  <div className="text-right tabular-nums shrink-0 ml-auto">
                    <div className="text-xs font-bold text-emerald-700 dark:text-emerald-300">
                      {fmtMoney(ev.paid_amount, ev.currency, lang)}
                    </div>
                    {showConversion && (
                      <div className="text-[10px] text-[var(--text-muted)]">
                        ≈ {fmtMoney(ev.base_amount, baseCur, lang)}
                        {dispCur !== 'RTB' && Number(ev.paid_amount) > 0 && fmtFXRate(ev.fx_rate)
                          ? ` @${fmtFXRate(ev.fx_rate)}`
                          : ''}
                      </div>
                    )}
                  </div>
                </div>
              )
            }
            const urgent = ev.days_until <= 7
            const adv = adviceMap[ev.id]
            const advColor =
              adv?.verdict === 'renew'
                ? 'success'
                : adv?.verdict === 'downgrade'
                  ? 'warning'
                  : adv?.verdict === 'cancel'
                    ? 'danger'
                    : 'info'
            const advLabel =
              adv?.verdict === 'renew'
                ? t('subs.renew.verdictRenew')
                : adv?.verdict === 'downgrade'
                  ? t('subs.renew.verdictDowngrade')
                  : adv?.verdict === 'cancel'
                    ? t('subs.renew.verdictCancel')
                    : t('subs.renew.verdictReview')
            return (
              <div
                key={`${ev.kind}-${ev.id}`}
                className="border border-[var(--border)] bg-[var(--surface-2)]/35 rounded-lg p-2.5 sm:p-3 space-y-2"
              >
                <div className="flex flex-wrap sm:flex-nowrap items-center justify-between gap-3">
                  <div className="min-w-[140px] sm:min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-semibold text-sm truncate">{ev.title}</span>
                      <FluentBadge
                        color={ev.kind === 'domain' ? 'violet' : urgent ? 'danger' : 'info'}
                        appearance="tint"
                        className="!text-[10px]"
                      >
                        {ev.kind === 'domain' ? t('calendar.badgeDomain') : t(`cat_${ev.category}`)}
                      </FluentBadge>
                      {ev.auto_renew && (
                        <FluentBadge color="success" appearance="outline" className="!text-[10px]">
                          {t('calendar.badgeAuto')}
                        </FluentBadge>
                      )}
                    </div>
                    <div className="text-xs text-[var(--text-muted)] flex flex-wrap items-center gap-1.5">
                      {ev.kind === 'subscription' && <span>{t(`cyc_${ev.billing_cycle}`)}</span>}
                      {ev.vendor && (
                        <>
                          {ev.kind === 'subscription' && <span>·</span>}
                          <span>{formatVendor(ev.vendor, lang)}</span>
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

                  <div className="flex items-center gap-2 shrink-0 ml-auto">
                    {ev.amount > 0 && (
                      <div className="text-right tabular-nums">
                        <div className="text-xs font-bold">{fmtMoney(ev.amount, ev.currency, lang)}</div>
                        {ev.currency &&
                          ev.currency.toUpperCase() !== baseCur.toUpperCase() &&
                          ev.base_amount > 0 && (
                          <div className="text-[10px] text-[var(--text-muted)]">
                            ≈ {fmtMoney(ev.base_amount, baseCur, lang)}
                          </div>
                        )}
                      </div>
                    )}
                    {ev.kind === 'subscription' && aiRenewalEnabled && (
                      <button
                        type="button"
                        onClick={() => void checkRenewalAdvice(ev.id)}
                        disabled={Boolean(adviceLoadingIds[ev.id])}
                        className="btn-secondary !h-7 !w-7 !min-h-0 !p-0 justify-center shrink-0"
                        title={t('subs.renew.adviceBtn')}
                        aria-label={t('subs.renew.adviceBtn')}
                      >
                        {adviceLoadingIds[ev.id] ? (
                          <Loader2 className="w-3.5 h-3.5 animate-spin text-violet-500" />
                        ) : (
                          <Sparkles className="w-3.5 h-3.5 text-violet-500" />
                        )}
                      </button>
                    )}
                    {ev.kind === 'subscription' && (
                      <button
                        onClick={() => renewFromCalendar(ev)}
                        disabled={renewingId === ev.id}
                        className="btn-primary !h-7 !min-h-0 !py-0 px-2.5 text-xs whitespace-nowrap shrink-0"
                      >
                        <RefreshCw
                          className={`w-3.5 h-3.5 ${renewingId === ev.id ? 'animate-spin' : ''}`}
                        />
                        <span>{t('calendar.renewBtn')}</span>
                      </button>
                    )}
                  </div>
                </div>
                {adv && (
                  <div className="pt-2 border-t border-[var(--border)]/60 text-[11px] space-y-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <FluentBadge color={advColor} appearance="tint" className="!text-[10px]">
                        {advLabel}
                      </FluentBadge>
                      <span className="font-semibold text-[var(--text)]">{adv.headline}</span>
                    </div>
                    <div className="text-[var(--text-secondary)] leading-snug">{adv.summary}</div>
                  </div>
                )}
              </div>
            )
          })}
        </div>
      </Modal>
        </>
      )}
    </div>
  )
}
