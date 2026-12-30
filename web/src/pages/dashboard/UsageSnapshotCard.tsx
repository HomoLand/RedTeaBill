import React from 'react'
import { Server, Zap, AlertTriangle, ArrowUpRight, ChevronRight } from 'lucide-react'
import { fmtMoney } from '../../lib/api'
import {
  formatVendor,
  formatProviderBadge,
  isDuplicateProviderBadge,
  isMultiVendorPanel,
} from '../../lib/providers'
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
    (v) => v?.traffic_collected !== false && Number(v?.quota_gb) > 0 && Number(v?.percent_used) >= 85,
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
    if (electricitySource === 'bill_history') return t('dashboard.usage.powerTitleBillHistory')
    return t('dashboard.usage.powerTitleDefault')
  })()

  const urgentBadge = urgentCount > 0 ? (
    <FluentBadge color="danger" appearance="tint" className="!h-6 !py-0 !px-1.5 !text-[10.5px] tabular-nums shrink-0">
      <span className="inline-flex items-center gap-1">
        <AlertTriangle className="w-3 h-3 shrink-0" />
        {t('dashboard.usage.urgent', { count: urgentCount })}
      </span>
    </FluentBadge>
  ) : null

  const gridColsClass =
    visible.length === 1
      ? 'grid-cols-1'
      : visible.length === 2
        ? 'grid-cols-1 sm:grid-cols-2'
        : visible.length === 3
          ? 'grid-cols-1 sm:grid-cols-3'
          : 'grid-cols-1 sm:grid-cols-2 xl:grid-cols-4'

  return (
    <div className="card p-3.5 sm:p-5 space-y-3.5 sm:space-y-4">
      <div className="pb-3 border-b border-[var(--border)] flex items-center justify-between gap-2 min-w-0">
        <div className="flex items-center gap-2 min-w-0 flex-1">
          <Server className="w-4 h-4 text-[var(--accent)] shrink-0" />
          <h3 className="text-sm font-semibold whitespace-nowrap truncate">
            {t('dashboard.usage.title')}
          </h3>
          {urgentBadge}
        </div>

        <button
          type="button"
          onClick={() => onNavigate('infra', 'vps')}
          className="inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] hover:underline cursor-pointer tabular-nums whitespace-nowrap shrink-0"
        >
          {t('dashboard.usage.viewAll', { count: vpsTraffic.length })}
        </button>
      </div>

      {/* Option B: Full-width clickable electricity summary strip */}
      <button
        type="button"
        onClick={() => onNavigate('infra', 'power')}
        title={powerTitle}
        className="w-full flex items-center justify-between gap-2 px-3 py-2 rounded-lg border border-[var(--border)] bg-[var(--surface-subtle)] hover:border-[var(--border-strong)] hover:bg-[var(--surface-hover)] transition-colors cursor-pointer text-xs"
      >
        <span className="inline-flex items-center gap-2 min-w-0">
          <Zap className="w-3.5 h-3.5 text-amber-500 shrink-0" />
          <span className="font-medium text-[var(--text)] whitespace-nowrap">{t('tabPower')}</span>
          <span className="text-[var(--text-muted)] tabular-nums truncate">
            {Number(electricityKWh || 0).toFixed(0)} kWh
          </span>
        </span>
        <span className="inline-flex items-center gap-1 shrink-0 tabular-nums">
          <span className="font-semibold text-[var(--text)]">
            {fmtMoney(electricityCost, currency, lang)}
          </span>
          <ChevronRight className="w-3.5 h-3.5 text-[var(--text-muted)] shrink-0" />
        </span>
      </button>

      {visible.length === 0 ? (
        <EmptyState
          icon={Server}
          title={t('dashboard.usage.emptyTitle')}
          action={
            <button
              type="button"
              onClick={() => onNavigate('settings', 'sources')}
              className="btn-secondary text-xs !h-8 inline-flex items-center gap-1 whitespace-nowrap"
            >
              <span>{t('dashboard.usage.configureBtn')}</span>
              <ArrowUpRight className="w-3.5 h-3.5" />
            </button>
          }
        />
      ) : (
        <div className={`grid ${gridColsClass} gap-2.5 sm:gap-3 items-stretch`}>
          {visible.map((v: any, idx: number) => {
            const quota = Number(v.quota_gb) || 0
            const used = Number(v.used_gb) || 0
            const pct = Number(v.percent_used) || 0
            const unlimited = quota <= 0
            const trafficCollected = v.traffic_collected !== false
            const high = trafficCollected && !unlimited && pct >= 85
            const mid = trafficCollected && !unlimited && !high && pct >= 60
            const badge = getSourceBadge(v)
            const showSourceBadge = Boolean(
              badge.label && !isDuplicateProviderBadge(v.name, badge.label),
            )
            const isSharedPack = String(v?.subscription_id || '').startsWith('cloud:')
            const formattedVendor = formatVendor(v?.vendor, lang)
            const distinctVendor =
              formattedVendor &&
              !isDuplicateProviderBadge(formattedVendor, badge.label) &&
              !isDuplicateProviderBadge(v.name, formattedVendor)
                ? formattedVendor
                : ''
            const subText = isSharedPack
              ? [distinctVendor, t('dashboard.usage.sharedPack')].filter(Boolean).join(' · ')
              : distinctVendor
            const hasAnyRes =
              typeof v.cpu_avg_7d_pct === 'number' ||
              typeof v.mem_avg_7d_pct === 'number' ||
              typeof v.disk_used_pct === 'number'
            const resItems: { key: string; label: string; value: number | null | undefined }[] = [
              { key: 'cpu', label: t('dashboard.usage.resCpu'), value: v.cpu_avg_7d_pct },
              { key: 'mem', label: t('dashboard.usage.resMem'), value: v.mem_avg_7d_pct },
              { key: 'disk', label: t('dashboard.usage.resDisk'), value: v.disk_used_pct },
            ]

            return (
              <div
                key={v.subscription_id || `${v.name}-${idx}`}
                className={`h-full rounded-lg border bg-[var(--surface-2)]/35 p-3 flex flex-col gap-2 transition-colors ${
                  high
                    ? 'border-red-500/45 hover:border-red-500/65'
                    : 'border-[var(--border)] hover:border-[var(--accent)]/35'
                }`}
              >
                <div className="flex items-start justify-between gap-2">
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
                  {showSourceBadge && (
                    <FluentBadge color={badge.color} appearance="tint" className="shrink-0 !text-[10px]">
                      {badge.label}
                    </FluentBadge>
                  )}
                </div>

                <div className="pt-2 border-t border-[var(--border)]/70 space-y-1.5 mt-auto">
                  <div className="flex items-center justify-between gap-2 text-[11px] tabular-nums">
                    <span className="text-[var(--text-secondary)] truncate">
                      {!trafficCollected
                        ? quota > 0
                          ? t('dashboard.usage.quotaOnly', { quota: quota.toFixed(0) })
                          : t('dashboard.usage.unlimited')
                        : unlimited
                          ? `${used.toFixed(1)} GB`
                          : `${used.toFixed(1)} / ${quota.toFixed(0)} GB`}
                    </span>
                    {!trafficCollected ? (
                      <span className="text-[10.5px] font-medium text-[var(--text-muted)] shrink-0">
                        {t('dashboard.usage.notCollected')}
                      </span>
                    ) : unlimited ? (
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

                  {!trafficCollected ? (
                    <div className="h-1.5 rounded-full bg-[var(--surface)]/60 border border-dashed border-[var(--border-strong)]/50" />
                  ) : (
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
                  )}

                  {hasAnyRes && (
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 pt-1.5 border-t border-[var(--border)]/50 text-[10px] tabular-nums text-[var(--text-muted)]">
                      {resItems.map((r, rIdx) => {
                        const hasVal = typeof r.value === 'number' && Number.isFinite(r.value)
                        const val = hasVal ? Number(r.value) : 0
                        const cls = !hasVal
                          ? 'text-[var(--text-muted)]'
                          : val >= 85
                            ? 'text-red-500 font-semibold'
                            : val >= 65
                              ? 'text-amber-600 dark:text-amber-400 font-semibold'
                              : 'text-[var(--text-secondary)] font-medium'
                        return (
                          <span key={r.key} className="inline-flex items-center gap-0.5">
                            {rIdx > 0 && <span className="mr-1.5 opacity-40">·</span>}
                            <span>{r.label}</span>
                            <span className={cls}>{hasVal ? `${Math.round(val)}%` : '--'}</span>
                          </span>
                        )
                      })}
                    </div>
                  )}
                </div>
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}
