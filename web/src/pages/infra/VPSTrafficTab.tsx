import React, { useState } from 'react'
import { Server, RefreshCw, AlertTriangle, Settings2, Sparkles } from 'lucide-react'
import { FluentBadge, EmptyState, type ToastFn } from '../../components/FluentUI'
import { SectionCard, SegmentedControl } from '../../components/PagePrimitives'
import type { PageKey, SettingsSection } from '../../components/Layout'
import { fmtDateTime, fmtMoney } from '../../lib/api'
import {
  formatProviderBadge,
  formatVendor,
  isDuplicateProviderBadge,
  isMultiVendorPanel,
  type ProviderMetaInfo,
} from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
import { ConsolidationModal } from './ConsolidationModal'

interface VPSTrafficTabProps {
  lang: Lang
  vpsList: any[]
  providerMap?: Record<string, ProviderMetaInfo>
  vpsEfficiency?: any
  baseCurrency?: string
  aiEnabled?: boolean
  busy: boolean
  onSync: () => void
  onNavigate: (p: PageKey, subTab?: SettingsSection) => void
  onToast?: ToastFn
}

export const VPSTrafficTab: React.FC<VPSTrafficTabProps> = ({
  lang,
  vpsList,
  providerMap,
  vpsEfficiency,
  baseCurrency = 'CNY',
  aiEnabled = false,
  busy,
  onSync,
  onNavigate,
  onToast,
}) => {
  const { t } = createTranslator(lang)
  const [viewMode, setViewMode] = useState<'cards' | 'ladder'>('cards')
  const [consolidateOpen, setConsolidateOpen] = useState(false)
  const effItems: any[] = Array.isArray(vpsEfficiency?.items) ? vpsEfficiency.items : []
  const idleCount = Number(vpsEfficiency?.idle_count || 0)
  const idleMonthlyCost = Number(vpsEfficiency?.idle_monthly_cost || 0)

  const tierMeta = (tier: string): { color: 'success' | 'info' | 'warning' | 'neutral'; label: string } => {
    switch (tier) {
      case 'workhorse':
        return { color: 'success', label: t('infra.vps.tierWorkhorse') }
      case 'balanced':
        return { color: 'info', label: t('infra.vps.tierBalanced') }
      case 'idle':
        return { color: 'warning', label: t('infra.vps.tierIdle') }
      default:
        return { color: 'neutral', label: t('infra.vps.tierUncollected') }
    }
  }

  const localizeTrafficDirection = (mode: string): string => {
    const m = String(mode || '').toLowerCase()
    if (m === 'both') return t('infra.vps.dirBoth')
    if (m === 'tx') return t('infra.vps.dirTx')
    if (m === 'rx') return t('infra.vps.dirRx')
    if (m === 'max') return t('infra.vps.dirMax')
    return ''
  }

  return (
    <SectionCard
      icon={Server}
      title={t('infra.vps.title')}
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
      {vpsList.length === 0 ? (
        <EmptyState
          icon={Server}
          title={t('infra.vps.emptyTitle')}
          description={t('infra.vps.emptyDesc')}
        />
      ) : (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <SegmentedControl
              size="sm"
              value={viewMode}
              onChange={setViewMode}
              items={[
                { value: 'cards' as const, label: t('infra.vps.viewCards') },
                { value: 'ladder' as const, label: t('infra.vps.viewLadder') },
              ]}
            />
            <div className="flex flex-wrap items-center gap-2 min-w-0 ml-auto">
              {idleCount > 0 && (
                <FluentBadge color="warning" appearance="tint" className="!h-7 !py-0 !px-2 text-[11px] tabular-nums">
                  {t('infra.vps.ladderSummary', {
                    idle: idleCount,
                    cost: fmtMoney(idleMonthlyCost, baseCurrency, lang),
                  })}
                </FluentBadge>
              )}
              {aiEnabled && vpsList.length >= 2 && (
                <button
                  type="button"
                  onClick={() => setConsolidateOpen(true)}
                  className="btn-secondary !h-7 !min-h-0 !py-0 px-2.5 text-xs whitespace-nowrap shrink-0 inline-flex items-center gap-1.5"
                >
                  <Sparkles className="w-3.5 h-3.5 text-violet-500" />
                  <span>{t('infra.vps.consolidateBtn')}</span>
                </button>
              )}
            </div>
          </div>

          {viewMode === 'ladder' ? (
            <>
              {/* Mobile ladder cards */}
              <div className="md:hidden space-y-2">
                {effItems.map((it: any) => {
                  const tm = tierMeta(it.tier)
                  const hasUtil = typeof it.effective_util_pct === 'number' && Number.isFinite(it.effective_util_pct)
                  const hasMult = typeof it.effective_cost_multiplier === 'number' && Number.isFinite(it.effective_cost_multiplier)
                  const vendorLabel = it.vendor ? formatVendor(it.vendor, lang) : ''
                  return (
                    <div
                      key={it.subscription_id || it.name}
                      className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 space-y-1.5 text-xs"
                    >
                      <div className="flex items-start justify-between gap-2 min-w-0">
                        <div className="flex items-start gap-2 min-w-0">
                          <span className="font-mono text-[11px] text-[var(--text-muted)] tabular-nums w-5 shrink-0 pt-0.5">
                            {it.rank > 0 ? `#${it.rank}` : '—'}
                          </span>
                          <div className="min-w-0">
                            <div className="font-semibold text-[var(--text)] truncate">{it.name}</div>
                            {vendorLabel && !isDuplicateProviderBadge(it.name, vendorLabel) && (
                              <div className="text-[10.5px] text-[var(--text-muted)] truncate">{vendorLabel}</div>
                            )}
                          </div>
                        </div>
                        <FluentBadge color={tm.color} appearance="tint" className="!text-[10px] shrink-0">
                          {tm.label}
                        </FluentBadge>
                      </div>
                      <div className="grid grid-cols-3 gap-2 pt-1.5 border-t border-[var(--border)]/50 text-[11px] tabular-nums">
                        <div>
                          <div className="text-[10px] text-[var(--text-muted)]">{t('infra.vps.colUtil')}</div>
                          <div className="font-semibold">{hasUtil ? `${it.effective_util_pct.toFixed(1)}%` : '—'}</div>
                        </div>
                        <div className="text-center">
                          <div className="text-[10px] text-[var(--text-muted)]">{t('infra.vps.colCost')}</div>
                          <div className="font-semibold">{fmtMoney(it.monthly_cost || 0, it.currency || baseCurrency, lang)}</div>
                        </div>
                        <div className="text-right">
                          <div className="text-[10px] text-[var(--text-muted)]">{t('infra.vps.colMult')}</div>
                          <div className="font-semibold">{hasMult ? `${it.effective_cost_multiplier.toFixed(1)}×` : '—'}</div>
                        </div>
                      </div>
                    </div>
                  )
                })}
              </div>

              {/* Desktop ladder table */}
              <div className="hidden md:block overflow-x-auto">
                <table className="w-full text-xs">
                  <thead>
                    <tr className="border-b border-[var(--border)] text-[var(--text-muted)] text-left">
                      <th className="py-2 pr-3 font-medium w-10">{t('infra.vps.colRank')}</th>
                      <th className="py-2 pr-3 font-medium">{t('infra.vps.colNode')}</th>
                      <th className="py-2 pr-3 font-medium">{t('infra.vps.colTier')}</th>
                      <th className="py-2 pr-3 font-medium text-right">{t('infra.vps.colUtil')}</th>
                      <th className="py-2 pr-3 font-medium text-right">{t('infra.vps.colCost')}</th>
                      <th className="py-2 font-medium text-right">{t('infra.vps.colMult')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {effItems.map((it: any) => {
                      const tm = tierMeta(it.tier)
                      const hasUtil = typeof it.effective_util_pct === 'number' && Number.isFinite(it.effective_util_pct)
                      const hasMult = typeof it.effective_cost_multiplier === 'number' && Number.isFinite(it.effective_cost_multiplier)
                      const vendorLabel = it.vendor ? formatVendor(it.vendor, lang) : ''
                      return (
                        <tr
                          key={it.subscription_id || it.name}
                          className="border-b border-[var(--border)]/50 last:border-0 hover:bg-[var(--surface-hover)]/40"
                        >
                          <td className="py-2.5 pr-3 font-mono tabular-nums text-[var(--text-muted)]">
                            {it.rank > 0 ? `#${it.rank}` : '—'}
                          </td>
                          <td className="py-2.5 pr-3">
                            <div className="font-medium text-[var(--text)]">{it.name}</div>
                            {vendorLabel && !isDuplicateProviderBadge(it.name, vendorLabel) && (
                              <div className="text-[10.5px] text-[var(--text-muted)]">{vendorLabel}</div>
                            )}
                          </td>
                          <td className="py-2.5 pr-3">
                            <FluentBadge color={tm.color} appearance="tint" className="!text-[10.5px]">
                              {tm.label}
                            </FluentBadge>
                          </td>
                          <td className="py-2.5 pr-3 text-right tabular-nums font-semibold">
                            {hasUtil ? `${it.effective_util_pct.toFixed(1)}%` : '—'}
                          </td>
                          <td className="py-2.5 pr-3 text-right tabular-nums">
                            {fmtMoney(it.monthly_cost || 0, it.currency || baseCurrency, lang)}
                          </td>
                          <td className="py-2.5 text-right tabular-nums font-semibold">
                            {hasMult ? `${it.effective_cost_multiplier.toFixed(1)}×` : '—'}
                          </td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>
            </>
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
            const showSourceBadge = Boolean(
              sourceBadgeLabel && !isDuplicateProviderBadge(v.name, sourceBadgeLabel)
            )
            const sourceBadgeColor = isProm
              ? ('violet' as const)
              : isPanel
                ? ('success' as const)
                : ('info' as const)

            const dir = localizeTrafficDirection(v.traffic_mode)
            const used = Number(v.used_gb || 0)
            const rawVendorLabel = formatVendor(v.vendor, lang)
            const distinctVendorLabel =
              rawVendorLabel &&
              !isDuplicateProviderBadge(rawVendorLabel, sourceBadgeLabel) &&
              !isDuplicateProviderBadge(v.name, rawVendorLabel)
                ? rawVendorLabel
                : ''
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
                      {showSourceBadge && (
                        <FluentBadge appearance="tint" color={sourceBadgeColor}>
                          {sourceBadgeLabel}
                        </FluentBadge>
                      )}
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
        </div>
      )}
      <ConsolidationModal
        lang={lang}
        open={consolidateOpen}
        onClose={() => setConsolidateOpen(false)}
        onToast={onToast}
      />
    </SectionCard>
  )
}
