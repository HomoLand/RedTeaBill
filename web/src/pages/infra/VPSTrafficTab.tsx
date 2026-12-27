import React from 'react'
import { Server, RefreshCw, AlertTriangle, Settings2 } from 'lucide-react'
import { FluentBadge, EmptyState } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import type { PageKey, SettingsSection } from '../../components/Layout'
import { fmtDateTime } from '../../lib/api'
import {
  formatProviderBadge,
  formatVendor,
  isMultiVendorPanel,
  type ProviderMetaInfo,
} from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'

interface VPSTrafficTabProps {
  lang: Lang
  vpsList: any[]
  providerMap?: Record<string, ProviderMetaInfo>
  trafficSource?: any
  busy: boolean
  onSync: () => void
  onNavigate: (p: PageKey, subTab?: SettingsSection) => void
}

export const VPSTrafficTab: React.FC<VPSTrafficTabProps> = ({
  lang,
  vpsList,
  providerMap,
  trafficSource,
  busy,
  onSync,
  onNavigate,
}) => {
  const { t } = createTranslator(lang)
  const strategyMode = String(trafficSource?.mode || 'provider_first')

  const localizeTrafficDirection = (mode: string): string => {
    const m = String(mode || '').toLowerCase()
    if (m === 'both') return t('infra.vps.dirBoth')
    if (m === 'tx') return t('infra.vps.dirTx')
    if (m === 'rx') return t('infra.vps.dirRx')
    if (m === 'max') return t('infra.vps.dirMax')
    return ''
  }

  const strategyLabel =
    strategyMode === 'prometheus_only'
      ? t('infra.vps.strategyPromOnly')
      : strategyMode === 'provider_only'
        ? t('infra.vps.strategyProviderOnly')
        : t('infra.vps.strategyProviderFirst')

  return (
    <SectionCard
      icon={Server}
      title={t('infra.vps.title')}
      subtitle={
        <span className="inline-flex flex-wrap items-center gap-2">
          <span>{t('infra.vps.subtitle')}</span>
          <FluentBadge appearance="tint" color="brand">
            {strategyLabel}
          </FluentBadge>
        </span>
      }
      action={
        <>
          <button
            type="button"
            onClick={() => onNavigate('settings', 'sources')}
            className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
          >
            <Settings2 className="w-3.5 h-3.5" />
            <span>{t('infra.vps.collection')}</span>
          </button>
          <button
            type="button"
            onClick={onSync}
            disabled={busy}
            className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
            <span>{t('infra.vps.syncBtn')}</span>
          </button>
        </>
      }
    >
      {vpsList.length === 0 ? (
        <EmptyState
          icon={Server}
          title={t('infra.vps.emptyTitle')}
          description={t('infra.vps.emptyDesc')}
        />
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
          {vpsList.map((v: any) => {
            const unlimited = Number(v.quota_gb) <= 0
            const high = !unlimited && v.percent_used >= 85
            const mid = !unlimited && !high && v.percent_used >= 60
            const isProm = v.source === 'prometheus'
            const isPanel = !isProm && isMultiVendorPanel(v.provider, providerMap)
            const isSharedPack = String(v.subscription_id || '').startsWith('cloud:')

            const badgeKey = isProm ? 'prometheus' : v.provider
            const sourceBadgeLabel =
              formatProviderBadge(badgeKey, lang, providerMap) ||
              (isProm ? 'Prometheus' : t('infra.vps.providerApi'))
            const sourceBadgeColor = isProm
              ? ('violet' as const)
              : isPanel
                ? ('success' as const)
                : ('info' as const)

            const dir = localizeTrafficDirection(v.traffic_mode)
            const used = Number(v.used_gb || 0)
            const rawVendorLabel = formatVendor(v.vendor, lang)
            const distinctVendorLabel =
              rawVendorLabel && rawVendorLabel !== sourceBadgeLabel ? rawVendorLabel : ''
            const subtitleText = isSharedPack
              ? [distinctVendorLabel, t('infra.vps.sharedPack')].filter(Boolean).join(' · ')
              : distinctVendorLabel

            return (
              <div
                key={v.subscription_id}
                className={`rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-3.5 sm:p-4 space-y-3 min-w-0 ${
                  high ? 'border-red-500/50 shadow-sm shadow-red-500/10' : ''
                }`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1.5 sm:gap-2">
                      <span className="font-semibold text-sm truncate max-w-full">
                        {v.name}
                      </span>
                      <FluentBadge appearance="tint" color={sourceBadgeColor}>
                        {sourceBadgeLabel}
                      </FluentBadge>
                      {high && (
                        <FluentBadge appearance="filled" color="danger">
                          <span className="inline-flex items-center gap-1">
                            <AlertTriangle className="w-3 h-3" />
                            {t('infra.vps.nearLimit')}
                          </span>
                        </FluentBadge>
                      )}
                      {mid && (
                        <FluentBadge appearance="tint" color="warning">
                          {t('infra.vps.moderate')}
                        </FluentBadge>
                      )}
                    </div>
                    <div className="text-xs text-[var(--text-muted)] mt-0.5 truncate">
                      {subtitleText || '\u00A0'}
                    </div>
                  </div>
                  {unlimited ? (
                    <span className="text-xs font-medium text-[var(--text-muted)] shrink-0 pt-0.5 whitespace-nowrap">
                      {t('infra.vps.unlimited')}
                    </span>
                  ) : (
                    <span
                      className={`text-sm sm:text-base font-bold tabular-nums shrink-0 ${
                        high
                          ? 'text-red-500'
                          : mid
                            ? 'text-amber-600 dark:text-amber-400'
                            : 'text-emerald-600 dark:text-emerald-400'
                      }`}
                    >
                      {v.percent_used.toFixed(1)}%
                    </span>
                  )}
                </div>
                <div className="h-2.5 rounded-full bg-[var(--surface-2)] overflow-hidden p-[1px] border border-[var(--border)]">
                  {unlimited ? (
                    <div className="h-full w-full rounded-full bg-[var(--border-strong)]/35" />
                  ) : (
                    <div
                      className={`h-full rounded-full transition-all duration-500 ${
                        high
                          ? 'bg-gradient-to-r from-red-500 to-rose-400'
                          : mid
                            ? 'bg-gradient-to-r from-amber-500 to-yellow-400'
                            : 'bg-gradient-to-r from-emerald-500 to-teal-400'
                      }`}
                      style={{ width: `${Math.min(v.percent_used, 100)}%` }}
                    />
                  )}
                </div>
                <div className="flex flex-wrap justify-between gap-x-2 gap-y-1 text-[11px] sm:text-xs text-[var(--text-muted)] tabular-nums">
                  <span>
                    {unlimited
                      ? `${t('infra.vps.usedUnlimited', { used: used.toFixed(1) })}${dir ? ` · ${dir}` : ''}`
                      : `${used.toFixed(1)} / ${v.quota_gb} GB${dir ? ` · ${dir}` : ''}`}
                  </span>
                  <span
                    title={
                      v.synced_at
                        ? t('infra.vps.syncedAt', { date: fmtDateTime(v.synced_at) })
                        : undefined
                    }
                  >
                    {v.period_start && v.period_end
                      ? t('infra.vps.cycleRange', {
                          start: v.period_start,
                          end: v.period_end,
                        })
                      : t('infra.vps.syncedAt', {
                          date: v.synced_at ? String(v.synced_at).slice(0, 10) : '-',
                        })}
                  </span>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </SectionCard>
  )
}
