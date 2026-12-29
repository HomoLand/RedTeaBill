import React from 'react'
import { Server, RefreshCw, AlertTriangle, Settings2, ChevronRight } from 'lucide-react'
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
      title={
        <span className="inline-flex items-center gap-2 min-w-0 max-w-full">
          <span className="truncate">{t('infra.vps.title')}</span>
          <FluentBadge
            appearance="tint"
            color="brand"
            className="hidden sm:inline-flex text-[10.5px] shrink-0"
          >
            {strategyLabel}
          </FluentBadge>
        </span>
      }
      action={
        <>
          <button
            type="button"
            onClick={() => onNavigate('settings', 'sources')}
            title={t('infra.vps.collection')}
            aria-label={t('infra.vps.collection')}
            className="btn-secondary !h-8 !w-8 sm:!w-auto !min-h-0 !p-0 sm:!px-3 text-xs shrink-0 justify-center whitespace-nowrap"
          >
            <Settings2 className="w-3.5 h-3.5" />
            <span className="hidden sm:inline">{t('infra.vps.collection')}</span>
          </button>
          <button
            type="button"
            onClick={onSync}
            disabled={busy}
            className="btn-secondary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs shrink-0 whitespace-nowrap"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
            <span>{t('infra.vps.syncBtn')}</span>
          </button>
        </>
      }
    >
      {vpsList.length > 0 && (
        <button
          type="button"
          onClick={() => onNavigate('settings', 'sources')}
          className="sm:hidden w-full h-7 px-2.5 mb-3 rounded-md border border-[var(--border)] bg-[var(--surface-2)]/45 hover:bg-[var(--surface-hover)] flex items-center justify-between gap-2 text-[11px] transition-colors cursor-pointer"
        >
          <span className="font-medium text-[var(--accent-text)] truncate min-w-0">
            {strategyLabel}
          </span>
          <span className="inline-flex items-center gap-0.5 text-[var(--text-muted)] shrink-0 whitespace-nowrap">
            <span>{t('infra.vps.collection')}</span>
            <ChevronRight className="w-3.5 h-3.5" />
          </span>
        </button>
      )}
      {vpsList.length === 0 ? (
        <EmptyState
          icon={Server}
          title={t('infra.vps.emptyTitle')}
          description={t('infra.vps.emptyDesc')}
        />
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 gap-3 sm:gap-4 items-stretch">
          {vpsList.map((v: any) => {
            const unlimited = Number(v.quota_gb) <= 0
            const trafficCollected = v.traffic_collected !== false
            const high = trafficCollected && !unlimited && v.percent_used >= 85
            const mid = trafficCollected && !unlimited && !high && v.percent_used >= 60
            const isProm = v.source === 'prometheus'
            const isPanel = !isProm && isMultiVendorPanel(v.provider, providerMap)
            const isSharedPack = String(v.subscription_id || '').startsWith('cloud:')
            const resStatus = String(v.resources_status || '')
            const showResources = !isSharedPack && resStatus !== '' && resStatus !== 'disabled'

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

            const resMetrics: { key: string; label: string; title: string; value: number | null | undefined }[] = [
              { key: 'cpu', label: t('infra.vps.resCpu'), title: `${t('infra.vps.resCpu')} (7d)`, value: v.cpu_avg_7d_pct },
              { key: 'mem', label: t('infra.vps.resMem'), title: `${t('infra.vps.resMem')} (7d)`, value: v.mem_avg_7d_pct },
              { key: 'disk', label: t('infra.vps.resDisk'), title: t('infra.vps.resDisk'), value: v.disk_used_pct },
            ]
            const fmtCapGB = (gb: number) =>
              gb >= 1024 ? `${(gb / 1024).toFixed(gb >= 10240 ? 0 : 1)} TB` : `${gb.toFixed(gb >= 100 ? 0 : 1)} GB`
            const capParts: string[] = []
            if (typeof v.cpu_cores === 'number' && Number.isFinite(v.cpu_cores) && v.cpu_cores > 0) {
              capParts.push(`${Number.isInteger(v.cpu_cores) ? v.cpu_cores : v.cpu_cores.toFixed(1)} vCPU`)
            }
            if (typeof v.mem_total_gb === 'number' && Number.isFinite(v.mem_total_gb) && v.mem_total_gb > 0) {
              capParts.push(fmtCapGB(v.mem_total_gb))
            }
            if (typeof v.disk_total_gb === 'number' && Number.isFinite(v.disk_total_gb) && v.disk_total_gb > 0) {
              capParts.push(fmtCapGB(v.disk_total_gb))
            }
            const specText = capParts.join(' · ')

            return (
              <div
                key={v.subscription_id}
                className={`h-full rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 sm:p-4 flex flex-col gap-2.5 min-w-0 ${
                  high ? 'border-red-500/50 shadow-sm shadow-red-500/10' : ''
                }`}
              >
                <div className="flex items-start justify-between gap-2 min-h-[42px]">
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
                  {!trafficCollected ? (
                    <span className="text-xs font-medium text-[var(--text-muted)] shrink-0 pt-0.5 whitespace-nowrap">
                      {t('infra.vps.notCollected')}
                    </span>
                  ) : unlimited ? (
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
                {!trafficCollected ? (
                  <div className="h-2.5 rounded-full bg-[var(--surface-2)]/60 border border-dashed border-[var(--border-strong)]/60" />
                ) : (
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
                )}
                <div className="flex flex-wrap justify-between gap-x-2 gap-y-1 text-[11px] sm:text-xs text-[var(--text-muted)] tabular-nums">
                  <span>
                    {!trafficCollected
                      ? `${
                          unlimited
                            ? t('infra.vps.trafficNotCollected')
                            : t('infra.vps.quotaNotCollected', { quota: v.quota_gb })
                        }${dir ? ` · ${dir}` : ''}`
                      : unlimited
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

                {showResources && (
                  <div className="pt-2.5 mt-auto border-t border-[var(--border)]/70">
                    {resStatus === 'unlinked' ? (
                      <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
                        <span>{t('infra.vps.resTitle')}</span>
                        <span className="truncate">{t('infra.vps.resUnlinked')}</span>
                      </div>
                    ) : (
                      <div className="space-y-1.5">
                        {(resStatus === 'no_data' || resStatus === 'error') && (
                          <div className="flex items-center justify-between gap-2 text-[10.5px]">
                            <span className="text-[var(--text-muted)]">{t('infra.vps.resTitle')}</span>
                            <span
                              className={
                                resStatus === 'error'
                                  ? 'text-red-500 font-medium'
                                  : 'text-[var(--text-muted)]'
                              }
                            >
                              {resStatus === 'error'
                                ? t('infra.vps.resError')
                                : t('infra.vps.notCollected')}
                            </span>
                          </div>
                        )}
                        {specText && (
                          <div className="flex items-center justify-between gap-2 text-[10.5px] text-[var(--text-muted)] tabular-nums">
                            <span className="shrink-0">{t('infra.vps.resSpec')}</span>
                            <span
                              className="font-medium text-[var(--text-secondary)] truncate"
                              title={specText}
                            >
                              {specText}
                            </span>
                          </div>
                        )}
                        <div className="grid grid-cols-3 gap-2">
                          {resMetrics.map((m) => {
                            const hasVal = typeof m.value === 'number' && Number.isFinite(m.value)
                            const val = hasVal ? Number(m.value) : 0
                            const rHigh = hasVal && val >= 85
                            const rMid = hasVal && !rHigh && val >= 65
                            return (
                              <div key={m.key} className="space-y-1 min-w-0" title={m.title}>
                                <div className="flex items-center justify-between gap-1 text-[10.5px] tabular-nums">
                                  <span className="text-[var(--text-muted)] shrink-0">
                                    {m.label}
                                  </span>
                                  <span
                                    className={
                                      !hasVal
                                        ? 'text-[var(--text-muted)] shrink-0'
                                        : rHigh
                                          ? 'text-red-500 font-semibold shrink-0'
                                          : rMid
                                            ? 'text-amber-600 dark:text-amber-400 font-semibold shrink-0'
                                            : 'text-[var(--text-secondary)] font-medium shrink-0'
                                    }
                                  >
                                    {hasVal ? `${val.toFixed(val >= 100 ? 0 : 1)}%` : '--'}
                                  </span>
                                </div>
                                {hasVal ? (
                                  <div className="h-1.5 rounded-full bg-[var(--surface-2)] overflow-hidden">
                                    <div
                                      className={`h-full rounded-full transition-all duration-300 ${
                                        rHigh
                                          ? 'bg-red-500'
                                          : rMid
                                            ? 'bg-amber-500'
                                            : 'bg-emerald-500'
                                      }`}
                                      style={{ width: `${Math.min(Math.max(val, 0), 100)}%` }}
                                    />
                                  </div>
                                ) : (
                                  <div className="h-1.5 rounded-full bg-[var(--surface-2)]/60 border border-dashed border-[var(--border-strong)]/50" />
                                )}
                              </div>
                            )
                          })}
                        </div>
                      </div>
                    )}
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </SectionCard>
  )
}
