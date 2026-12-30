import React from 'react'
import { Cloud, RefreshCw, Settings2 } from 'lucide-react'
import { FluentBadge, EmptyState } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import type { InfraSection, PageKey, SettingsSection } from '../../components/Layout'
import { fmtDateTime, fmtMoney, safeJsonParse } from '../../lib/api'
import {
  extractSourceSite,
  formatProviderBadge,
  isDuplicateProviderBadge,
  isPostPaidCloud,
  type ProviderMetaInfo,
} from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'

interface CloudAccountsTabProps {
  lang: Lang
  cloudAccounts: any[]
  providerMap?: Record<string, ProviderMetaInfo>
  burnRates?: Record<string, any>
  busy: boolean
  onSync: () => void
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
}

export const CloudAccountsTab: React.FC<CloudAccountsTabProps> = ({
  lang,
  cloudAccounts,
  providerMap,
  burnRates = {},
  busy,
  onSync,
  onNavigate,
}) => {
  const { t } = createTranslator(lang)

  return (
    <SectionCard
      icon={Cloud}
      title={t('infra.cloud.title')}
      action={
        <>
          <button
            type="button"
            onClick={() => onNavigate('settings', 'sources')}
            title={t('infra.cloud.manageSources')}
            aria-label={t('infra.cloud.manageSources')}
            className="btn-secondary !h-8 !w-8 sm:!w-auto !min-h-0 !p-0 sm:!px-3 text-xs shrink-0 justify-center whitespace-nowrap"
          >
            <Settings2 className="w-3.5 h-3.5" />
            <span className="hidden sm:inline">{t('infra.cloud.manageSources')}</span>
          </button>
          <button
            type="button"
            onClick={onSync}
            disabled={busy}
            className="btn-secondary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs shrink-0 whitespace-nowrap"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
            <span>{t('infra.cloud.syncBtn')}</span>
          </button>
        </>
      }
    >
      {cloudAccounts.length === 0 ? (
        <EmptyState
          icon={Cloud}
          title={t('infra.cloud.emptyTitle')}
          description={t('infra.cloud.emptyDesc')}
          action={
            <button
              type="button"
              onClick={() => onNavigate('settings', 'sources')}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
            >
              {t('infra.cloud.connectAction')}
            </button>
          }
        />
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3 sm:gap-4 items-stretch">
          {cloudAccounts.map((acc: any) => {
            const cur = acc.currency || 'USD'
            const balance = Number(acc.balance) || 0
            const cash = Number(acc.cash_balance) || 0
            const credit = Number(acc.credit_balance) || 0
            const creditsApplied = Number(acc.credits_applied) || 0
            const mtd = Number(acc.mtd_spend) || 0
            const isPostPaidZero = isPostPaidCloud(acc.provider, providerMap) && balance <= 0
            const showCashCreditSplit = cash > 0 && credit > 0

            const rawServices = safeJsonParse<any[]>(acc.services_json, [])
            const topServices = (Array.isArray(rawServices) ? rawServices : [])
              .filter((s) => s && Number(s.amount) > 0)
              .sort((a, b) => Number(b.amount) - Number(a.amount))
              .slice(0, 3)

            const totalGB = Number(acc.traffic_total_gb) || 0
            const remGB = Math.max(0, Number(acc.traffic_remaining_gb) || 0)
            const hasTraffic = totalGB > 0
            const usedGB = Math.max(0, totalGB - remGB)
            const pctUsed = hasTraffic ? Math.min(100, (usedGB / totalGB) * 100) : 0
            const providerBadge = formatProviderBadge(
              acc.provider,
              lang,
              providerMap,
              extractSourceSite(acc)
            )
            const showProviderBadge = Boolean(
              providerBadge && !isDuplicateProviderBadge(acc.account_name, providerBadge)
            )

            return (
              <div
                key={acc.id || `${acc.source_id}-${acc.account_name}`}
                className="h-full rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 sm:p-4 flex flex-col gap-2.5 min-w-0"
              >
                {/* Header */}
                <div className="flex items-start justify-between gap-2 min-h-[38px]">
                  <div className="min-w-0">
                    <div className="font-semibold text-sm text-[var(--text)] truncate">
                      {acc.account_name}
                    </div>
                    <div className="text-[11px] text-[var(--text-muted)] tabular-nums mt-0.5 truncate">
                      {acc.synced_at
                        ? t('infra.cloud.syncedAt', { time: fmtDateTime(acc.synced_at) })
                        : t('infra.cloud.pending')}
                    </div>
                  </div>
                  {showProviderBadge && (
                    <FluentBadge
                      appearance="tint"
                      color="info"
                      className="text-[10px] shrink-0"
                    >
                      {providerBadge}
                    </FluentBadge>
                  )}
                </div>

                {(() => {
                  const br = burnRates?.[`cloud:${acc.source_id}`]
                  const ratio = Number(br?.spike_ratio)
                  const runway = Number(br?.runway_hours)
                  const hasSpike = Boolean(br?.is_spike && Number.isFinite(ratio))
                  const hasRunway = Number.isFinite(runway) && runway > 0 && runway < 72
                  if (!hasSpike && !hasRunway) return null
                  return (
                    <div className="flex flex-wrap items-center gap-1.5">
                      {hasSpike && (
                        <FluentBadge appearance="tint" color="danger" className="!text-[10px] tabular-nums">
                          {t('infra.burn.spikeBadge', { ratio: ratio.toFixed(1) })}
                        </FluentBadge>
                      )}
                      {hasRunway && (
                        <FluentBadge appearance="tint" color="danger" className="!text-[10px] tabular-nums">
                          {t('infra.burn.runwayShort', { hours: Math.round(runway) })}
                        </FluentBadge>
                      )}
                    </div>
                  )
                })()}

                {/* Metrics Block */}
                <div className="grid grid-cols-2 gap-2 pt-2.5 border-t border-[var(--border)]/70">
                  <div className="min-w-0 space-y-0.5">
                    <div className="text-[11px] leading-4 text-[var(--text-muted)]">
                      {t('infra.cloud.balance')}
                    </div>
                    {isPostPaidZero ? (
                      <div className="text-sm sm:text-base leading-6 font-semibold text-[var(--text-muted)] tabular-nums">
                        —
                      </div>
                    ) : (
                      <div className="text-sm sm:text-base leading-6 font-bold text-emerald-600 dark:text-emerald-400 tabular-nums truncate">
                        {fmtMoney(balance, cur, lang)}
                      </div>
                    )}
                    {showCashCreditSplit ? (
                      <div
                        className="h-4 text-[10.5px] leading-4 tabular-nums truncate text-[var(--text-muted)]"
                        title={t('infra.cloud.cashAndCreditsTitle', {
                          cash: fmtMoney(cash, cur, lang),
                          credit: fmtMoney(credit, cur, lang),
                        })}
                      >
                        {t('infra.cloud.cashPrefix')}
                        {fmtMoney(cash, cur, lang)} ·{' '}
                        <span className="text-amber-600 dark:text-amber-400">
                          {t('infra.cloud.creditsPrefix')}
                          {fmtMoney(credit, cur, lang)}
                        </span>
                      </div>
                    ) : credit > 0 ? (
                      <div
                        className="h-4 text-[10.5px] leading-4 tabular-nums truncate text-amber-600 dark:text-amber-400"
                        title={t('infra.cloud.creditsTitle', {
                          credit: fmtMoney(credit, cur, lang),
                        })}
                      >
                        {t('infra.cloud.creditsPrefix')}
                        {fmtMoney(credit, cur, lang)}
                      </div>
                    ) : (
                      <div className="h-4 text-[10.5px] leading-4 tabular-nums truncate">
                        {'\u00A0'}
                      </div>
                    )}
                  </div>
                  <div className="min-w-0 space-y-0.5 text-right">
                    <div className="text-[11px] leading-4 text-[var(--text-muted)]">
                      {t('infra.cloud.mtdSpend')}
                    </div>
                    <div className="text-sm sm:text-base leading-6 font-bold text-[var(--text)] tabular-nums truncate">
                      {fmtMoney(mtd, cur, lang)}
                    </div>
                    {creditsApplied > 0 ? (
                      <div
                        className="h-4 text-[10.5px] leading-4 tabular-nums truncate text-emerald-600 dark:text-emerald-400"
                        title={t('infra.cloud.creditsUsed', {
                          amount: fmtMoney(creditsApplied, cur, lang),
                        })}
                      >
                        {t('infra.cloud.creditsUsedPrefix')}
                        {fmtMoney(creditsApplied, cur, lang)}
                      </div>
                    ) : (
                      <div className="h-4 text-[10.5px] leading-4 tabular-nums truncate">
                        {'\u00A0'}
                      </div>
                    )}
                  </div>
                </div>

                {/* Top 3 Services Breakdown */}
                {topServices.length > 0 && (
                  <div className="pt-2 border-t border-[var(--border)]/50 space-y-1 text-[11px]">
                    <div className="text-[10.5px] font-medium text-[var(--text-muted)] mb-1">
                      {t('infra.cloud.topServices')}
                    </div>
                    {topServices.map((s, idx) => (
                      <div
                        key={`${s.service}-${idx}`}
                        className="flex items-center justify-between gap-2 tabular-nums"
                      >
                        <span className="text-[var(--text-secondary)] truncate">
                          {s.service}
                        </span>
                        <span className="font-medium text-[var(--text)] shrink-0">
                          {fmtMoney(Number(s.amount) || 0, s.currency || cur, lang)}
                        </span>
                      </div>
                    ))}
                  </div>
                )}

                {/* Traffic Package Quota */}
                {hasTraffic && (
                  <div className="space-y-1 mt-auto pt-2">
                    <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 text-[11px] text-[var(--text-muted)] tabular-nums">
                      <span>{t('infra.cloud.trafficRemaining')}</span>
                      <span>
                        {remGB.toFixed(0)} / {totalGB.toFixed(0)} GB
                      </span>
                    </div>
                    <div className="h-1.5 rounded-full bg-[var(--surface-2)] overflow-hidden border border-[var(--border)]">
                      <div
                        className={`h-full rounded-full transition-all duration-500 ${
                          pctUsed >= 85
                            ? 'bg-gradient-to-r from-red-500 to-rose-400'
                            : pctUsed >= 60
                              ? 'bg-gradient-to-r from-amber-500 to-yellow-400'
                              : 'bg-gradient-to-r from-emerald-500 to-teal-400'
                        }`}
                        style={{ width: `${pctUsed}%` }}
                      />
                    </div>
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
