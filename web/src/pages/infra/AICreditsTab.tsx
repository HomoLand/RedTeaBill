import React from 'react'
import { Cpu, RefreshCw, Settings2 } from 'lucide-react'
import { FluentBadge, EmptyState } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import type { PageKey, SettingsSection } from '../../components/Layout'
import { fmtMoney, safeJsonParse } from '../../lib/api'
import {
  formatProviderBadge,
  isDuplicateProviderBadge,
  type ProviderMetaInfo,
} from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'

interface FXRateLite {
  currency: string
  rate_to_usd: number
}

function toBaseCurrency(
  amount: number,
  fromCur: string,
  baseCur: string,
  rates: FXRateLite[]
): number | null {
  const from = String(fromCur || '').toUpperCase()
  const base = String(baseCur || '').toUpperCase()
  if (!from || !base || from === base) return amount
  const rateMap = new Map<string, number>([['USD', 1]])
  for (const r of rates) {
    if (Number(r.rate_to_usd) > 0) {
      rateMap.set(String(r.currency || '').toUpperCase(), Number(r.rate_to_usd))
    }
  }
  const fromRate = rateMap.get(from)
  const baseRate = rateMap.get(base)
  if (!fromRate || !baseRate) return null
  return (amount / fromRate) * baseRate
}

interface AICreditsTabProps {
  lang: Lang
  aiCredits: any[]
  providerMap?: Record<string, ProviderMetaInfo>
  baseCurrency?: string
  rates?: FXRateLite[]
  lowBalanceEnabled?: boolean
  lowBalanceThreshold?: number
  burnRates?: Record<string, any>
  busy: boolean
  onSync: () => void
  onNavigate: (p: PageKey, subTab?: SettingsSection) => void
}

export const AICreditsTab: React.FC<AICreditsTabProps> = ({
  lang,
  aiCredits,
  providerMap,
  baseCurrency = 'CNY',
  rates = [],
  lowBalanceEnabled = true,
  lowBalanceThreshold = 30,
  burnRates = {},
  busy,
  onSync,
  onNavigate,
}) => {
  const { t } = createTranslator(lang)

  return (
    <SectionCard
      icon={Cpu}
      title={t('infra.ai.title')}
      action={
        <>
          <button
            type="button"
            onClick={() => onNavigate('settings', 'sources')}
            title={t('infra.ai.manageSources')}
            aria-label={t('infra.ai.manageSources')}
            className="btn-secondary !h-8 !w-8 sm:!w-auto !min-h-0 !p-0 sm:!px-3 text-xs shrink-0 justify-center whitespace-nowrap"
          >
            <Settings2 className="w-3.5 h-3.5" />
            <span className="hidden sm:inline">{t('infra.ai.manageSources')}</span>
          </button>
          <button
            type="button"
            onClick={onSync}
            disabled={busy}
            className="btn-secondary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs shrink-0 whitespace-nowrap"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
            <span>{t('infra.ai.syncBtn')}</span>
          </button>
        </>
      }
    >
      {aiCredits.length === 0 ? (
        <EmptyState
          icon={Cpu}
          title={t('infra.ai.emptyTitle')}
          description={t('infra.ai.emptyDesc')}
          action={
            <button
              type="button"
              onClick={() => onNavigate('settings', 'sources')}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
            >
              {t('infra.ai.connectAction')}
            </button>
          }
        />
      ) : (
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3 sm:gap-4 items-stretch">
          {aiCredits.map((a: any) => {
            const extra = safeJsonParse<Record<string, any>>(a.extra_json, {})
            const usageOnly = !!extra?.usage_only
            const balBase = toBaseCurrency(
              Number(a.remaining_balance) || 0,
              a.currency,
              baseCurrency,
              rates
            )
            const low =
              lowBalanceEnabled &&
              !usageOnly &&
              balBase !== null &&
              balBase < lowBalanceThreshold
            const providerBadge = formatProviderBadge(a.provider, lang, providerMap)
            const showProviderBadge = Boolean(
              providerBadge && !isDuplicateProviderBadge(a.account_name, providerBadge)
            )
            return (
              <div
                key={a.id}
                className={`h-full flex flex-col rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 sm:p-4 space-y-2 min-w-0 ${
                  low ? 'border-amber-500/40' : ''
                }`}
              >
                <div className="flex items-center justify-between gap-2 min-w-0 min-h-[24px]">
                  <span className="font-semibold text-sm truncate min-w-0">
                    {a.account_name}
                  </span>
                  {showProviderBadge && (
                    <FluentBadge
                      appearance="tint"
                      color="violet"
                      className="text-[10px] shrink-0"
                    >
                      {providerBadge}
                    </FluentBadge>
                  )}
                </div>
                {(() => {
                  const br = burnRates?.[`ai:${a.source_id}`]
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
                {usageOnly ? (
                  <div className="space-y-1">
                    <div className="flex flex-wrap items-center justify-between gap-1.5">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {t('infra.ai.mtdUsage')}
                      </span>
                      <FluentBadge appearance="tint" color="info">
                        {t('infra.ai.usageOnly')}
                      </FluentBadge>
                    </div>
                    <div className="text-xl sm:text-2xl font-bold tabular-nums truncate">
                      {fmtMoney(a.total_usage || 0, a.currency, lang)}
                    </div>
                  </div>
                ) : (
                  <div className="flex flex-wrap items-baseline justify-between gap-2">
                    <div className="text-xl sm:text-2xl font-bold tabular-nums shrink-0 max-w-full truncate">
                      {fmtMoney(a.remaining_balance, a.currency, lang)}
                    </div>
                    {low && (
                      <FluentBadge appearance="tint" color="warning" className="shrink-0">
                        {t('infra.ai.low')}
                      </FluentBadge>
                    )}
                  </div>
                )}
                <div className="text-xs text-[var(--text-muted)] flex flex-wrap justify-between gap-x-2 gap-y-1 tabular-nums mt-auto pt-2.5 border-t border-[var(--border)]">
                  <span>
                    {usageOnly
                      ? t('infra.ai.noPrepaidBudget')
                      : `${t('infra.ai.usedPrefix')}${fmtMoney(a.total_usage || 0, a.currency, lang)}`}
                  </span>
                  <span>{a.synced_at?.slice(0, 10)}</span>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </SectionCard>
  )
}
