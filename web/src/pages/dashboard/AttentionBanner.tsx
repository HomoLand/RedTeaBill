import React, { useState } from 'react'
import {
  AlertTriangle,
  CalendarClock,
  RefreshCw,
  ChevronDown,
  ChevronUp,
  ChevronRight,
} from 'lucide-react'
import { fmtMoney } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import { PageKey, SettingsSection, InfraSection } from '../../components/Layout'
import { FluentInfoBar, FluentBadge } from '../../components/FluentUI'

export interface ExpiringItem {
  kind: 'subscription' | 'domain'
  id: string
  name: string
  vendor?: string
  category?: string
  date: string
  days_until: number
  amount: number
  currency: string
  auto_renew?: boolean
  can_quick_renew?: boolean
}

interface AttentionBannerProps {
  lang: Lang
  expiring: ExpiringItem[]
  highTrafficVps: number
  renewingId: string | null
  onQuickRenew: (item: ExpiringItem) => void
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
}

export const AttentionBanner: React.FC<AttentionBannerProps> = ({
  lang,
  expiring,
  highTrafficVps,
  renewingId,
  onQuickRenew,
  onNavigate,
}) => {
  const { t } = createTranslator(lang)
  const [showAllExpiring, setShowAllExpiring] = useState(false)

  if (expiring.length === 0 && highTrafficVps <= 0) return null

  const urgentCount = expiring.filter((item) => item.days_until <= 7).length
  const hasUrgent = urgentCount > 0
  const visibleExpiring = showAllExpiring ? expiring : expiring.slice(0, 3)

  const bannerTitle = (() => {
    const parts: string[] = []
    if (expiring.length > 0) {
      parts.push(
        urgentCount > 0
          ? t('dashboard.attention.expiringUrgent', {
              count: expiring.length,
              urgent: urgentCount,
            })
          : t('dashboard.attention.expiring', { count: expiring.length }),
      )
    }
    if (highTrafficVps > 0 && expiring.length === 0) {
      parts.push(t('dashboard.attention.highTrafficTitle', { count: highTrafficVps }))
    }
    return parts.join(' · ')
  })()

  const hasBothActions = highTrafficVps > 0 && expiring.length > 0
  const gridColsClass =
    visibleExpiring.length === 1
      ? 'grid-cols-1'
      : visibleExpiring.length === 2 || visibleExpiring.length === 4
        ? 'grid-cols-1 md:grid-cols-2'
        : 'grid-cols-1 md:grid-cols-3'

  return (
    <FluentInfoBar
      intent={hasUrgent || highTrafficVps > 0 ? 'error' : 'warning'}
      title={bannerTitle}
      action={
        <div className="flex items-center gap-2 shrink-0">
          {highTrafficVps > 0 && (
            <button
              type="button"
              onClick={() => onNavigate('infra', 'vps')}
              className={`${
                expiring.length > 0 ? 'hidden sm:inline-flex' : 'inline-flex'
              } items-center gap-1.5 h-7 px-2.5 rounded-md text-[11px] font-semibold bg-red-500/15 text-red-700 dark:text-red-300 border border-red-500/30 hover:bg-red-500/25 transition-colors cursor-pointer whitespace-nowrap tabular-nums shrink-0`}
            >
              <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
              <span>{t('dashboard.attention.highTrafficBtn', { count: highTrafficVps })}</span>
            </button>
          )}
          {expiring.length > 0 && (
            <button
              type="button"
              onClick={() => onNavigate('calendar')}
              className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-md text-[11px] font-medium bg-[var(--surface)] border border-[var(--border)] hover:border-[var(--accent)]/50 hover:text-[var(--accent)] transition-colors cursor-pointer whitespace-nowrap shrink-0"
            >
              <CalendarClock className="w-3.5 h-3.5 shrink-0" />
              <span>{t('dashboard.attention.calendarLink')}</span>
            </button>
          )}
        </div>
      }
      message={
        expiring.length > 0 ? (
          <div className="space-y-1.5">
            {hasBothActions && (
              <button
                type="button"
                onClick={() => onNavigate('infra', 'vps')}
                className="sm:hidden w-full flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg text-xs font-semibold bg-red-500/12 text-red-700 dark:text-red-300 border border-red-500/30 hover:bg-red-500/20 transition-colors cursor-pointer tabular-nums"
              >
                <span className="inline-flex items-center gap-1.5 min-w-0 truncate">
                  <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
                  <span className="truncate">{t('dashboard.attention.highTrafficBtn', { count: highTrafficVps })}</span>
                </span>
                <ChevronRight className="w-3.5 h-3.5 shrink-0 opacity-80" />
              </button>
            )}
            <div className={`grid ${gridColsClass} gap-2`}>
              {visibleExpiring.map((item) => {
                const urgent = item.days_until <= 7
                return (
                  <div
                    key={`${item.kind}-${item.id}`}
                    className={`flex items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 sm:px-3 sm:py-2 text-xs border transition-colors ${
                      urgent
                        ? 'bg-red-500/8 border-red-500/30 text-[var(--text)]'
                        : 'bg-[var(--surface)] border-[var(--border)] text-[var(--text)]'
                    }`}
                  >
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <div className="flex items-center gap-1.5 min-w-0">
                        <span className="font-semibold truncate" title={item.name}>
                          {item.name}
                        </span>
                        <FluentBadge
                          color={urgent ? 'danger' : 'warning'}
                          appearance="tint"
                          className="shrink-0 !text-[10px] !px-1.5 !py-0 tabular-nums"
                        >
                          {item.days_until < 0
                            ? `${Math.abs(item.days_until)}d ${t('overdueDays')}`
                            : item.days_until === 0
                            ? t('dueToday')
                            : `${item.days_until}${t('daysLeft')}`}
                        </FluentBadge>
                      </div>
                      <div className="text-[11px] text-[var(--text-muted)] tabular-nums flex items-center gap-1.5 truncate">
                        <span className="shrink-0">{item.date}</span>
                        {item.amount > 0 && (
                          <>
                            <span>·</span>
                            <span className="font-medium text-[var(--text)] truncate">
                              {fmtMoney(item.amount, item.currency, lang)}
                            </span>
                          </>
                        )}
                      </div>
                    </div>
                    {item.can_quick_renew && (
                      <button
                        type="button"
                        onClick={() => onQuickRenew(item)}
                        disabled={renewingId === item.id}
                        className="shrink-0 inline-flex items-center gap-1 h-7 px-2.5 rounded-md bg-[var(--accent)] text-white text-[11px] font-medium hover:opacity-90 active:scale-[0.98] transition cursor-pointer disabled:opacity-50 whitespace-nowrap"
                      >
                        <RefreshCw
                          className={`w-3.5 h-3.5 ${renewingId === item.id ? 'animate-spin' : ''}`}
                        />
                        <span>
                          {renewingId === item.id ? '...' : t('dashboard.attention.renew')}
                        </span>
                      </button>
                    )}
                  </div>
                )
              })}
            </div>
            {expiring.length > 3 && (
              <div className="flex justify-end">
                <button
                  type="button"
                  onClick={() => setShowAllExpiring((v) => !v)}
                  className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer"
                >
                  {showAllExpiring ? (
                    <>
                      <ChevronUp className="w-3.5 h-3.5" />
                      <span>{t('dashboard.attention.collapse')}</span>
                    </>
                  ) : (
                    <>
                      <ChevronDown className="w-3.5 h-3.5" />
                      <span>
                        {t('dashboard.attention.showMore', { count: expiring.length - 3 })}
                      </span>
                    </>
                  )}
                </button>
              </div>
            )}
          </div>
        ) : undefined
      }
    />
  )
}
