import React, { useState } from 'react'
import {
  AlertTriangle,
  CalendarClock,
  RefreshCw,
  ChevronDown,
  ChevronUp,
} from 'lucide-react'
import { fmtMoney } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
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
  const t = (k: string) => translate(lang, k)
  const [showAllExpiring, setShowAllExpiring] = useState(false)

  if (expiring.length === 0 && highTrafficVps <= 0) return null

  const hasUrgent = expiring.some((item) => item.days_until <= 7)
  const visibleExpiring = showAllExpiring ? expiring : expiring.slice(0, 3)

  const bannerTitle = (() => {
    const parts: string[] = []
    if (expiring.length > 0) {
      parts.push(
        lang === 'zh'
          ? `30 天内有 ${expiring.length} 项即将到期${hasUrgent ? '（含 7 天内紧急项）' : ''}`
          : `${expiring.length} asset${expiring.length > 1 ? 's' : ''} expiring in 30d`,
      )
    }
    if (highTrafficVps > 0 && expiring.length === 0) {
      parts.push(
        lang === 'zh'
          ? `${highTrafficVps} 台 VPS 月流量已达 ≥85%`
          : `${highTrafficVps} VPS traffic ≥85%`,
      )
    }
    return parts.join(' · ')
  })()

  return (
    <FluentInfoBar
      intent={hasUrgent || highTrafficVps > 0 ? 'error' : 'warning'}
      title={bannerTitle}
      action={
        <div className="flex flex-wrap items-center gap-2">
          {highTrafficVps > 0 && (
            <button
              type="button"
              onClick={() => onNavigate('infra', 'vps')}
              className="inline-flex items-center gap-1 h-7 px-2.5 rounded-md text-[11px] font-semibold bg-red-500/15 text-red-700 dark:text-red-300 border border-red-500/30 hover:bg-red-500/25 transition-colors cursor-pointer whitespace-nowrap"
            >
              <AlertTriangle className="w-3 h-3" />
              <span>
                {lang === 'zh'
                  ? `${highTrafficVps} 台 VPS 流量 ≥85%`
                  : `${highTrafficVps} VPS ≥85%`}
              </span>
            </button>
          )}
          {expiring.length > 0 && (
            <button
              type="button"
              onClick={() => onNavigate('calendar')}
              className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-md text-[11px] font-medium bg-[var(--surface)] border border-[var(--border)] hover:border-[var(--accent)]/50 hover:text-[var(--accent)] transition-colors cursor-pointer whitespace-nowrap"
            >
              <CalendarClock className="w-3 h-3" />
              <span>{lang === 'zh' ? '续费日历 →' : 'Calendar →'}</span>
            </button>
          )}
        </div>
      }
      message={
        expiring.length > 0 ? (
          <div className="mt-2.5 space-y-2">
            <div className="grid grid-cols-1 md:grid-cols-3 gap-2.5">
              {visibleExpiring.map((item) => {
                const urgent = item.days_until <= 7
                return (
                  <div
                    key={`${item.kind}-${item.id}`}
                    className={`flex items-center justify-between gap-2.5 rounded-lg px-3 py-2 text-xs border transition-colors ${
                      urgent
                        ? 'bg-red-500/8 border-red-500/30 text-[var(--text)]'
                        : 'bg-[var(--surface)] border-[var(--border)] text-[var(--text)]'
                    }`}
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex items-center gap-1.5 min-w-0">
                        <span className="font-semibold truncate" title={item.name}>
                          {item.name}
                        </span>
                        <FluentBadge
                          color={urgent ? 'danger' : 'warning'}
                          appearance="tint"
                          className="shrink-0 !text-[10px] !px-1.5 !py-0"
                        >
                          {item.days_until < 0
                            ? `${Math.abs(item.days_until)}d ${t('overdueDays')}`
                            : item.days_until === 0
                            ? t('dueToday')
                            : `${item.days_until}${t('daysLeft')}`}
                        </FluentBadge>
                      </div>
                      <div className="text-[11px] text-[var(--text-muted)] tabular-nums flex items-center gap-1.5">
                        <span>{item.date}</span>
                        {item.amount > 0 && (
                          <>
                            <span>·</span>
                            <span className="font-medium text-[var(--text)]">
                              {fmtMoney(item.amount, item.currency)}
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
                          className={`w-3 h-3 ${renewingId === item.id ? 'animate-spin' : ''}`}
                        />
                        <span>
                          {renewingId === item.id
                            ? '...'
                            : lang === 'zh'
                            ? '立即续费'
                            : 'Renew'}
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
                      <span>{lang === 'zh' ? '收起' : 'Collapse'}</span>
                    </>
                  ) : (
                    <>
                      <ChevronDown className="w-3.5 h-3.5" />
                      <span>
                        {lang === 'zh'
                          ? `展开其余 ${expiring.length - 3} 项`
                          : `Show ${expiring.length - 3} more`}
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
