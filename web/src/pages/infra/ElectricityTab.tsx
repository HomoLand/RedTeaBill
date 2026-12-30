import React from 'react'
import { RefreshCw, Plus, Zap, Receipt, Settings2 } from 'lucide-react'
import { FluentInfoBar, FluentBadge, EmptyState } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import type { PageKey, SettingsSection } from '../../components/Layout'
import { fmtDateTime, fmtMoney } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'

interface ElectricityTabProps {
  lang: Lang
  cur: string
  prometheusEnabled: boolean
  elec: any
  bills: any[]
  busy: boolean
  onSyncProm: () => void
  onNavigate: (p: PageKey, subTab?: SettingsSection) => void
  onQuickAddBill?: (category: string) => void
}

export const ElectricityTab: React.FC<ElectricityTabProps> = ({
  lang,
  cur,
  prometheusEnabled,
  elec,
  bills,
  busy,
  onSyncProm,
  onNavigate,
  onQuickAddBill,
}) => {
  const { t } = createTranslator(lang)

  const localizeBreakdownLabel = (raw: string): string => {
    if (!raw) return raw
    if (raw === 'Flat') return t('infra.power.flat')
    return raw
      .replace(/^Tier\s+(\d+)\s*/, (_, n) => t('infra.power.tier', { n }))
      .replace(/^Overflow\s*/, () => t('infra.power.overflow'))
  }

  const tariffCur = String(elec?.tariff_currency || elec?.tariff?.currency || cur)

  const summarizeTariff = (tariff: any): string => {
    if (!tariff) return ''
    const mode = String(tariff.mode || 'tiered').toLowerCase()
    if (mode === 'flat') {
      const rate = Number(tariff.flat_rate) || 0
      return t('infra.power.tariffFlat', { rate: rate.toFixed(2), cur: tariffCur })
    }
    const tierCount = Array.isArray(tariff.tiers) ? tariff.tiers.length : 0
    if (String(tariff.tier_cycle || 'monthly').toLowerCase() === 'annual') {
      return t('infra.power.tariffTieredAnnual', { count: tierCount })
    }
    return t('infra.power.tariffTieredMonthly', { count: tierCount })
  }

  const isAnnualTiered =
    String(elec?.tariff?.mode || 'tiered').toLowerCase() === 'tiered' &&
    String(elec?.tariff?.tier_cycle || 'monthly').toLowerCase() === 'annual'

  const priorYtdSourceLabel = (() => {
    switch (String(elec?.prior_ytd_source || '')) {
      case 'prometheus_ytd':
        return t('infra.power.priorSrcProm')
      case 'baseline':
        return t('infra.power.priorSrcBase')
      case 'bills':
        return t('infra.power.priorSrcBills')
      case 'baseline_and_bills':
        return t('infra.power.priorSrcMixed')
      default:
        return t('infra.power.priorSrcNone')
    }
  })()

  const tariffSummary = summarizeTariff(elec?.tariff)
  const powerMode = String(elec?.power_source?.mode || 'prometheus_fallback')
  const usesProm = powerMode === 'prometheus' || powerMode === 'prometheus_fallback'
  const staticWatts = Number(elec?.power_source?.static_watts || 0)

  const source = String(elec?.source || (elec?.kwh_30d > 0 ? 'live' : 'none'))
  const sourceBadge = (() => {
    switch (source) {
      case 'cached':
        return { color: 'warning' as const, label: t('infra.power.srcCached') }
      case 'bill':
        return { color: 'info' as const, label: t('infra.power.srcBill') }
      case 'static':
        return {
          color: 'info' as const,
          label: t('infra.power.srcStatic', { watts: staticWatts }),
        }
      case 'static_fallback':
        return {
          color: 'warning' as const,
          label: t('infra.power.srcFallback', { watts: staticWatts }),
        }
      default:
        return null
    }
  })()

  const showPromDisabledBanner = usesProm && !prometheusEnabled
  const showStaleBanner =
    usesProm && prometheusEnabled && (elec?.source === 'cached' || Boolean(elec?.stale_reason))

  const staleMessage = (() => {
    if (elec?.stale_reason === 'query_error') {
      const errText = elec?.last_error ? ` (${elec.last_error})` : ''
      if (elec?.source === 'cached' && elec?.synced_at) {
        return t('infra.power.staleQueryErrCached', {
          err: errText,
          time: fmtDateTime(elec.synced_at),
        })
      }
      return t('infra.power.staleQueryErrFallback', { err: errText })
    }
    if (elec?.source === 'cached' && elec?.synced_at) {
      return t('infra.power.staleNoDataCached', { time: fmtDateTime(elec.synced_at) })
    }
    return t('infra.power.staleNoDataFallback')
  })()

  return (
    <div className="space-y-3.5 sm:space-y-4">
      {/* Card 1: Prometheus 30d Estimate */}
      <SectionCard
        icon={Zap}
        title={t('infra.power.title')}
        subtitle={
          <span className="tabular-nums">
            {prometheusEnabled
              ? `${t('infra.power.syncedPrefix')}${
                  elec.synced_at
                    ? fmtDateTime(elec.synced_at)
                    : t('infra.power.pendingFirstSync')
                }`
              : t('infra.power.disabledSubtitle')}
          </span>
        }
        action={
          <>
            <button
              type="button"
              onClick={() => onNavigate('settings', 'billing')}
              title={t('infra.power.tariffSettings')}
              aria-label={t('infra.power.tariffSettings')}
              className="btn-secondary !h-8 !w-8 sm:!w-auto !min-h-0 !p-0 sm:!px-3 text-xs shrink-0 justify-center whitespace-nowrap"
            >
              <Settings2 className="w-3.5 h-3.5" />
              <span className="hidden sm:inline">{t('infra.power.tariffSettings')}</span>
            </button>
            <button
              type="button"
              onClick={onSyncProm}
              disabled={busy}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs shrink-0 whitespace-nowrap"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
              <span>{t('infra.power.syncProm')}</span>
            </button>
          </>
        }
      >
        <div className="space-y-4">
          {showPromDisabledBanner && (
            <FluentInfoBar
              intent="info"
              title={t('infra.power.promDisabledTitle')}
              message={t('infra.power.promDisabledMsg')}
              action={
                <button
                  type="button"
                  onClick={() => onNavigate('settings', 'sources')}
                  className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-xs shrink-0"
                >
                  {t('infra.power.configureProm')}
                </button>
              }
            />
          )}
          {showStaleBanner && (
            <FluentInfoBar
              intent="warning"
              title={
                elec?.source === 'cached'
                  ? t('infra.power.staleTitleCached')
                  : elec?.stale_reason === 'query_error'
                    ? t('infra.power.staleTitleQueryErr')
                    : t('infra.power.staleTitleNoData')
              }
              message={staleMessage}
            />
          )}
          {(tariffSummary || isAnnualTiered || sourceBadge) && (
            <div className="flex flex-wrap items-center gap-1.5 sm:gap-2 min-w-0 text-xs">
              {tariffSummary && (
                <FluentBadge appearance="tint" color="brand" className="h-6 px-2 text-[11px] tabular-nums">
                  {tariffSummary}
                </FluentBadge>
              )}
              {isAnnualTiered && (
                <FluentBadge appearance="tint" color="warning" className="h-6 px-2 text-[11px] tabular-nums">
                  {t('infra.power.priorYtdBadge', {
                    kwh: Number(elec?.prior_ytd_kwh || 0).toFixed(0),
                    src: priorYtdSourceLabel,
                  })}
                </FluentBadge>
              )}
              {sourceBadge && (
                <FluentBadge appearance="tint" color={sourceBadge.color} className="h-6 px-2 text-[11px] tabular-nums">
                  {sourceBadge.label}
                </FluentBadge>
              )}
            </div>
          )}
          {elec?.tier_forecast && !elec.tier_forecast.already_max_tier && (
            <div
              className={`w-full flex items-center gap-2 px-3 py-2 rounded-lg border text-xs tabular-nums ${
                elec.tier_forecast.will_jump_this_year
                  ? 'bg-amber-500/10 border-amber-500/30 text-amber-800 dark:text-amber-300'
                  : 'bg-[var(--surface-subtle)] border-[var(--border)] text-[var(--text-secondary)]'
              }`}
            >
              <Zap className="w-3.5 h-3.5 shrink-0 text-amber-500" />
              <span className="min-w-0">
                {elec.tier_forecast.will_jump_this_year && elec.tier_forecast.estimated_jump_date
                  ? t('infra.power.tierJumpThisYear', {
                      date: elec.tier_forecast.estimated_jump_date,
                      tier: Number(elec.tier_forecast.current_tier) + 1,
                      kwh: Number.isFinite(Number(elec.tier_forecast.remaining_kwh))
                        ? Number(elec.tier_forecast.remaining_kwh).toFixed(0)
                        : '0',
                      delta: fmtMoney(
                        Number.isFinite(Number(elec.tier_forecast.delta_per_100w_monthly))
                          ? Number(elec.tier_forecast.delta_per_100w_monthly)
                          : 0,
                        elec.tier_forecast.currency || tariffCur,
                        lang
                      ),
                    })
                  : t('infra.power.tierJumpNextYear', {
                      tier: Number(elec.tier_forecast.current_tier) || 1,
                      kwh: Number.isFinite(Number(elec.tier_forecast.remaining_kwh))
                        ? Number(elec.tier_forecast.remaining_kwh).toFixed(0)
                        : '0',
                    })}
              </span>
            </div>
          )}
          <div className="grid grid-cols-2 gap-2.5 sm:gap-4 items-stretch">
            <div className="rounded-lg bg-[var(--surface-2)] border border-[var(--border)] p-3 sm:p-3.5 min-w-0 flex flex-col justify-between">
              <div className="text-[11px] sm:text-xs text-[var(--text-muted)] truncate">
                {t('infra.power.usage30d')}
              </div>
              <div className="text-lg sm:text-2xl font-bold tabular-nums mt-0.5 truncate">
                {(elec.kwh_30d || 0).toFixed(2)} kWh
              </div>
            </div>
            <div className="rounded-lg bg-[var(--surface-2)] border border-[var(--border)] p-3 sm:p-3.5 min-w-0 flex flex-col justify-between">
              <div className="text-[11px] sm:text-xs text-[var(--text-muted)] truncate">
                {t('infra.power.cost30d')}
              </div>
              <div className="text-lg sm:text-2xl font-bold tabular-nums text-amber-600 dark:text-amber-400 mt-0.5 truncate">
                {fmtMoney(elec.cost_30d || 0, cur, lang)}
              </div>
              {tariffCur !== cur && Number(elec.cost_30d_native || 0) > 0 && (
                <div className="text-[11px] text-[var(--text-muted)] tabular-nums mt-0.5 truncate">
                  ≈ {fmtMoney(elec.cost_30d_native, tariffCur, lang)}
                </div>
              )}
            </div>
          </div>
          {Array.isArray(elec.breakdown) && elec.breakdown.length > 0 && (
            <div className="space-y-1 text-[11px] sm:text-xs">
              {elec.breakdown.map((b: any, i: number) => (
                <div
                  key={i}
                  className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 px-2.5 py-1.5 sm:px-3 rounded-lg bg-[var(--surface-2)]/60 tabular-nums"
                >
                  <span>{localizeBreakdownLabel(b.label)}</span>
                  <span className="text-[var(--text-secondary)]">
                    {b.kwh.toFixed(1)} kWh × {Number(b.rate).toFixed(2)} = {fmtMoney(b.amount, tariffCur, lang)}
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      </SectionCard>

      {/* Card 2: Read-Only Actual Electricity Bills Reconciliation */}
      <SectionCard
        icon={Receipt}
        title={t('infra.power.billsTitle')}
        action={
          onQuickAddBill ? (
            <button
              type="button"
              onClick={() => onQuickAddBill('electricity')}
              className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
            >
              <Plus className="w-3.5 h-3.5" />
              <span>{t('infra.power.addBill')}</span>
            </button>
          ) : undefined
        }
      >
        {bills.length === 0 ? (
          <EmptyState
            icon={Receipt}
            title={t('infra.power.billsEmptyTitle')}
            description={t('infra.power.billsEmptyDesc')}
            action={
              onQuickAddBill ? (
                <button
                  type="button"
                  onClick={() => onQuickAddBill('electricity')}
                  className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
                >
                  <Plus className="w-3.5 h-3.5" />
                  <span>{t('infra.power.addBill')}</span>
                </button>
              ) : undefined
            }
          />
        ) : (
          <div className="rounded-lg border border-[var(--border)] divide-y divide-[var(--border)] overflow-hidden">
            {bills.map((b: any) => {
              const billBaseCur = b.base_currency || cur
              const showBase =
                Boolean(b.currency) && b.currency.toUpperCase() !== billBaseCur.toUpperCase()
              return (
                <div
                  key={b.id}
                  className="px-3 py-2.5 sm:px-4 sm:py-3 flex flex-wrap items-start sm:items-center justify-between gap-x-3 gap-y-1 text-xs hover:bg-[var(--surface-2)]/30 transition-colors"
                >
                  <div className="min-w-[150px] sm:min-w-0 flex-1 flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span className="font-mono text-[11.5px] text-[var(--text-muted)] tabular-nums shrink-0">
                      {b.paid_date || '-'}
                    </span>
                    <span className="font-semibold text-[var(--text)] truncate max-w-full">
                      {b.title}
                    </span>
                    {Number(b.usage_kwh) > 0 && (
                      <FluentBadge
                        appearance="tint"
                        color="warning"
                        className="tabular-nums whitespace-nowrap"
                      >
                        {Number(b.usage_kwh).toFixed(1)} kWh
                      </FluentBadge>
                    )}
                    {b.notes && (
                      <span className="text-[var(--text-muted)] truncate max-w-full">
                        · {b.notes}
                      </span>
                    )}
                  </div>
                  <div className="text-right tabular-nums shrink-0 ml-auto sm:ml-0">
                    <div className="font-semibold text-[var(--text)]">
                      {fmtMoney(b.paid_amount, b.currency, lang)}
                    </div>
                    {showBase && (
                      <div className="text-[11px] text-[var(--text-muted)]">
                        ≈ {fmtMoney(b.base_amount, billBaseCur, lang)}
                      </div>
                    )}
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </SectionCard>
    </div>
  )
}
