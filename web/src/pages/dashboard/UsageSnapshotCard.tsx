import React from 'react'
import { Server, Zap, AlertTriangle, ArrowUpRight } from 'lucide-react'
import { fmtMoney } from '../../lib/api'
import { formatVendor, formatProviderBadge, isMultiVendorPanel } from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
import { PageKey, SettingsSection, InfraSection } from '../../components/Layout'
import { FluentBadge, EmptyState } from '../../components/FluentUI'

interface UsageSnapshotCardProps {
  lang: Lang
  currency: string
  vpsTraffic: any[]
  electricityKWh: number
  electricityCost: number
  electricitySource?: string
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
}

export const UsageSnapshotCard: React.FC<UsageSnapshotCardProps> = ({
  lang,
  currency,
  vpsTraffic,
  electricityKWh,
  electricityCost,
  electricitySource,
  onNavigate,
}) => {
  const { t } = createTranslator(lang)
  const urgentCount = vpsTraffic.filter(
    (v) => Number(v?.quota_gb) > 0 && Number(v?.percent_used) >= 85,
  ).length
  const visible = vpsTraffic.slice(0, 4)

  const getSourceBadge = (v: any): {
    label: string
    color: 'success' | 'info' | 'violet'
  } => {
    const isProm = String(v?.source || '').toLowerCase() === 'prometheus' || String(v?.provider || '').toLowerCase() === 'prometheus'
    if (isProm) return { label: formatProviderBadge('prometheus', lang), color: 'violet' }
    if (isMultiVendorPanel(v?.provider)) {
      return { label: formatProviderBadge(v?.provider, lang), color: 'success' }
    }
    return {
      label: formatProviderBadge(v?.provider, lang) || t('dashboard.usage.providerApi'),
      color: 'info',
    }
  }

  const powerTitle = (() => {
    if (electricitySource === 'cached') return t('dashboard.usage.powerTitleCached')
    if (electricitySource === 'static' || electricitySource === 'static_fallback') {
      return t('dashboard.usage.powerTitleStatic')
    }
    if (electricitySource === 'bill') return t('dashboard.usage.powerTitleBill')
    return t('dashboard.usage.powerTitleDefault')
  })()

  return (
    <div className="card p-3.5 sm:p-5 space-y-3.5 sm:space-y-4">
      <div className="pb-3 sm:pb-3.5 border-b border-[var(--border)] flex flex-wrap items-center justify-between gap-2.5 sm:gap-3">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="flex items-center gap-2">
            <Server className="w-4 h-4 text-[var(--accent)] shrink-0" />
            <h3 className="text-sm font-semibold">{t('dashboard.usage.title')}</h3>
          </div>
          <FluentBadge color="neutral" appearance="tint" className="tabular-nums !text-[10.5px]">
            {vpsTraffic.length}
          </FluentBadge>
          {urgentCount > 0 && (
            <FluentBadge color="danger" appearance="tint" className="!text-[10px]">
              <span className="inline-flex items-center gap-1">
                <AlertTriangle className="w-3 h-3" />
                {t('dashboard.usage.urgent', { count: urgentCount })}
              </span>
            </FluentBadge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2.5">
          <button
            type="button"
            onClick={() => onNavigate('infra', 'power')}
            title={powerTitle}
            className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-md border border-[var(--border)] bg-[var(--surface-2)]/50 text-[11px] font-medium text-[var(--text-secondary)] hover:border-amber-500/45 hover:text-amber-600 dark:hover:text-amber-400 transition-colors cursor-pointer tabular-nums"
          >
            <Zap className="w-3 h-3 text-amber-500 shrink-0" />
            <span>
              {Number(electricityKWh || 0).toFixed(0)} kWh · {fmtMoney(electricityCost, currency, lang)}
            </span>
          </button>

          <button
            type="button"
            onClick={() => onNavigate('infra', 'vps')}
            className="inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] hover:underline cursor-pointer tabular-nums"
          >
            {t('dashboard.usage.viewAll', { count: vpsTraffic.length })}
          </button>
        </div>
      </div>

      {visible.length === 0 ? (
        <EmptyState
          icon={Server}
          title={t('dashboard.usage.emptyTitle')}
          description={t('dashboard.usage.emptyDesc')}
          action={
            <button
              type="button"
              onClick={() => onNavigate('settings', 'sources')}
              className="btn-secondary text-xs h-8 inline-flex items-center gap-1"
            >
              <span>{t('dashboard.usage.configureBtn')}</span>
              <ArrowUpRight className="w-3.5 h-3.5" />
            </button>
          }
        />
      ) : (
        <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-2.5 sm:gap-3 items-stretch">
          {visible.map((v: any, idx: number) => {
            const quota = Number(v.quota_gb) || 0
            const used = Number(v.used_gb) || 0
            const pct = Number(v.percent_used) || 0
            const unlimited = quota <= 0
            const high = !unlimited && pct >= 85
            const mid = !unlimited && !high && pct >= 60
            const badge = getSourceBadge(v)
            const isSharedPack = String(v?.subscription_id || '').startsWith('cloud:')
            const formattedVendor = formatVendor(v?.vendor, lang)
            const distinctVendor =
              formattedVendor && formattedVendor.toLowerCase() !== badge.label.toLowerCase()
                ? formattedVendor
                : ''
            const subText = isSharedPack
              ? [distinctVendor, t('dashboard.usage.sharedPack')].filter(Boolean).join(' · ')
              : distinctVendor

            return (
              <div
                key={v.subscription_id || `${v.name}-${idx}`}
                className={`h-full rounded-xl border bg-[var(--surface-2)]/35 p-3.5 flex flex-col gap-2.5 transition-colors ${
                  high
                    ? 'border-red-500/45 hover:border-red-500/65'
                    : 'border-[var(--border)] hover:border-[var(--accent)]/35'
                }`}
              >
                <div className="flex items-start justify-between gap-2 min-h-[34px]">
                  <div className="min-w-0">
                    <div className="font-semibold text-xs truncate" title={v.name}>
                      {v.name}
                    </div>
                    {subText && (
                      <div
                        className="text-[10px] text-[var(--text-muted)] truncate mt-0.5"
                        title={subText}
                      >
                        {subText}
                      </div>
                    )}
                  </div>
                  <FluentBadge color={badge.color} appearance="tint" className="shrink-0 !text-[10px]">
                    {badge.label}
                  </FluentBadge>
                </div>

                <div className="pt-2.5 border-t border-[var(--border)]/70 space-y-1.5">
                  <div className="flex items-center justify-between gap-2 text-[11px] tabular-nums">
                    <span className="text-[var(--text-secondary)] truncate">
                      {unlimited
                        ? `${used.toFixed(1)} GB`
                        : `${used.toFixed(1)} / ${quota.toFixed(0)} GB`}
                    </span>
                    {unlimited ? (
                      <span className="text-[10.5px] font-medium text-[var(--text-muted)] shrink-0">
                        {t('dashboard.usage.unlimited')}
                      </span>
                    ) : (
                      <span
                        className={`font-semibold shrink-0 ${
                          high
                            ? 'text-red-500'
                            : mid
                              ? 'text-amber-600 dark:text-amber-400'
                              : 'text-emerald-600 dark:text-emerald-400'
                        }`}
                      >
                        {pct.toFixed(1)}%
                      </span>
                    )}
                  </div>

                  <div className="h-1.5 rounded-full bg-[var(--surface)] overflow-hidden">
                    {unlimited ? (
                      <div className="h-full w-full rounded-full bg-[var(--border-strong)]/40" />
                    ) : (
                      <div
                        className={`h-full rounded-full transition-all duration-300 ${
                          high
                            ? 'bg-gradient-to-r from-red-500 to-rose-400'
                            : mid
                              ? 'bg-gradient-to-r from-amber-500 to-yellow-400'
                              : 'bg-gradient-to-r from-emerald-500 to-teal-400'
                        }`}
                        style={{ width: `${Math.min(Math.max(pct, 0), 100)}%` }}
                      />
                    )}
                  </div>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}
