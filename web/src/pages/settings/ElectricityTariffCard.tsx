import React, { useEffect, useMemo, useState } from 'react'
import { Plus, Trash2, Calculator, SlidersHorizontal } from 'lucide-react'
import { FluentBadge, FluentSelect } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, fmtMoney } from '../../lib/api'
import { getCurrencyOptions } from '../../lib/currencies'
import { Lang, createTranslator } from '../../i18n'
import type { ElectricityTariff, NotifyFn } from './types'

type TierCalcRow = { label: string; kwh: number; rate: number; amount: number }

export function calcLocalTariff(
  kwh: number,
  tariff: ElectricityTariff | null | undefined,
  lang: Lang,
  priorKWh = 0
): { total: number; rows: TierCalcRow[] } {
  if (!Number.isFinite(kwh) || kwh <= 0 || !tariff) return { total: 0, rows: [] }
  const { t } = createTranslator(lang)
  const mode = String(tariff.mode || 'tiered').toLowerCase()
  const tiers = Array.isArray(tariff.tiers) ? tariff.tiers : []
  if (mode !== 'tiered' || tiers.length === 0) {
    const rate = Math.max(0, Number(tariff.flat_rate) || 0)
    const amt = kwh * rate
    return {
      total: amt,
      rows: [{ label: t('settings.tariff.flatLabel'), kwh, rate, amount: amt }],
    }
  }

  const bounded = tiers
    .filter((tier) => (Number(tier.up_to_kwh) || 0) > 0)
    .sort((a, b) => (Number(a.up_to_kwh) || 0) - (Number(b.up_to_kwh) || 0))
  const unbounded = tiers.filter((tier) => (Number(tier.up_to_kwh) || 0) <= 0)
  const ordered = [...bounded, ...unbounded]

  const isAnnual = String(tariff.tier_cycle || 'monthly').toLowerCase() === 'annual'
  const prior = isAnnual && Number.isFinite(priorKWh) && priorKWh > 0 ? priorKWh : 0

  let pos = prior
  let remaining = kwh
  let prevCap = 0
  let total = 0
  const rows: TierCalcRow[] = []
  for (let idx = 0; idx < ordered.length; idx++) {
    if (remaining <= 0) break
    const tier = ordered[idx]
    const upTo = Number(tier.up_to_kwh) || 0
    const rate = Math.max(0, Number(tier.rate) || 0)
    if (upTo <= 0 || upTo <= prevCap) {
      const amount = remaining * rate
      total += amount
      rows.push({
        label: t('settings.tariff.tierGt', { n: idx + 1, cap: prevCap.toFixed(0) }),
        kwh: remaining,
        rate,
        amount,
      })
      remaining = 0
      break
    }
    if (pos >= upTo) {
      prevCap = upTo
      continue
    }
    const avail = upTo - pos
    const slice = Math.min(remaining, avail)
    const amount = slice * rate
    total += amount
    remaining -= slice
    pos += slice
    rows.push({
      label: t('settings.tariff.tierRange', {
        n: idx + 1,
        from: prevCap.toFixed(0),
        to: upTo.toFixed(0),
      }),
      kwh: slice,
      rate,
      amount,
    })
    prevCap = upTo
  }
  if (remaining > 0 && ordered.length > 0) {
    const lastRate = Math.max(0, Number(ordered[ordered.length - 1].rate) || 0)
    const amount = remaining * lastRate
    total += amount
    rows.push({
      label: t('settings.tariff.overflowGt', { cap: prevCap.toFixed(0) }),
      kwh: remaining,
      rate: lastRate,
      amount,
    })
  }
  return { total, rows }
}

interface ElectricityTariffCardProps {
  lang: Lang
  cur: string
  tariff: ElectricityTariff
  setTariff: React.Dispatch<React.SetStateAction<ElectricityTariff | null>>
  onChanged: () => void
  notify: NotifyFn
}

export const ElectricityTariffCard: React.FC<ElectricityTariffCardProps> = ({
  lang,
  cur,
  tariff,
  setTariff,
  onChanged,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const tariffCur =
    tariff.currency && tariff.currency !== 'RTB'
      ? tariff.currency
      : cur && cur !== 'RTB'
        ? cur
        : 'CNY'
  const isAnnual = String(tariff.tier_cycle || 'monthly').toLowerCase() === 'annual'
  const [simKWh, setSimKWh] = useState('320')
  const [simPriorKWh, setSimPriorKWh] = useState(() =>
    String(Math.max(0, Number(tariff.ytd_base_kwh) || 0))
  )
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    setSimPriorKWh(String(Math.max(0, Number(tariff.ytd_base_kwh) || 0)))
  }, [tariff.ytd_base_kwh])

  const parsedSimKWh = Math.max(0, Number(simKWh) || 0)
  const parsedSimPrior = isAnnual ? Math.max(0, Number(simPriorKWh) || 0) : 0

  const simResult = useMemo(
    () => calcLocalTariff(parsedSimKWh, tariff, lang, parsedSimPrior),
    [parsedSimKWh, tariff, lang, parsedSimPrior]
  )

  const monthOptions = useMemo(
    () => [
      { value: '0', label: t('settings.tariff.ytdBaseMonthStart') },
      ...Array.from({ length: 12 }, (_, i) => ({
        value: String(i + 1),
        label: t('settings.tariff.ytdBaseMonthItem', { m: i + 1 }),
      })),
    ],
    [t]
  )

  const handleCycleChange = (nextCycle: string) => {
    if (nextCycle === 'annual') {
      const now = new Date()
      const defaultMonth = now.getMonth() // 0..11 (last completed month)
      setTariff({
        ...tariff,
        tier_cycle: 'annual',
        ytd_base_year: tariff.ytd_base_year || now.getFullYear(),
        ytd_base_month:
          tariff.ytd_base_month && tariff.ytd_base_month > 0
            ? tariff.ytd_base_month
            : defaultMonth,
      })
    } else {
      setTariff({ ...tariff, tier_cycle: 'monthly' })
    }
  }

  const saveTariff = async () => {
    setSaving(true)
    try {
      const updated = await api('/api/v1/settings/electricity', {
        method: 'PUT',
        body: JSON.stringify(tariff),
      })
      if (updated) setTariff(updated)
      try {
        await api('/api/v1/prometheus/sync', { method: 'POST' })
      } catch {
        // Best-effort sync when external Prometheus is disabled or unreachable
      }
      onChanged()
      notify(t('settings.tariff.saved'), 'success')
    } catch (e: any) {
      notify(e.message || t('settings.tariff.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <SectionCard
      icon={SlidersHorizontal}
      title={t('settings.tariff.title')}
      action={
        <div className="flex flex-nowrap sm:flex-wrap items-center gap-1.5 sm:gap-2 shrink-0">
          <FluentSelect
            size="sm"
            className="w-28 sm:w-32 max-w-full"
            value={tariffCur}
            onChange={(val) => setTariff({ ...tariff, currency: val })}
            options={getCurrencyOptions(lang, false, tariffCur)}
          />
          <FluentSelect
            size="sm"
            className="w-28 sm:w-32 max-w-full"
            value={tariff.mode || 'tiered'}
            onChange={(val) => setTariff({ ...tariff, mode: val })}
            options={[
              { value: 'tiered', label: t('settings.tariff.modeTiered') },
              { value: 'flat', label: t('settings.tariff.modeFlat') },
            ]}
          />
        </div>
      }
      bodyClassName="text-xs"
    >
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-5">
        <div className="space-y-3">
          {tariff.mode === 'flat' ? (
            <FormField label={t('settings.tariff.flatRateField', { cur: tariffCur })}>
              <input
                className="input !h-9 !min-h-0 tabular-nums"
                type="number"
                step="any"
                min="0"
                value={tariff.flat_rate}
                onChange={(e) =>
                  setTariff({ ...tariff, flat_rate: Number(e.target.value) })
                }
              />
            </FormField>
          ) : (
            <div className="space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[11px] font-medium text-[var(--text-muted)]">
                  {t('settings.tariff.cycleLabel')}
                </span>
                <FluentSelect
                  size="sm"
                  className="w-44 max-w-full"
                  value={isAnnual ? 'annual' : 'monthly'}
                  onChange={handleCycleChange}
                  options={[
                    { value: 'monthly', label: t('settings.tariff.cycleMonthly') },
                    { value: 'annual', label: t('settings.tariff.cycleAnnual') },
                  ]}
                />
              </div>

              <div className="space-y-2">
                <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] gap-2 text-[11px] text-[var(--text-muted)] px-0.5">
                  <span className="truncate">
                    {isAnnual
                      ? t('settings.tariff.colUpToAnnual')
                      : t('settings.tariff.colUpToMonthly')}
                  </span>
                  <span className="truncate">{t('settings.tariff.colRate', { cur: tariffCur })}</span>
                  <span className="w-9" />
                </div>
                {(tariff.tiers || []).map((tier, idx) => (
                  <div
                    key={idx}
                    className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] gap-2 items-center text-xs"
                  >
                    <input
                      className="input !h-9 !min-h-0 min-w-0 tabular-nums"
                      type="number"
                      step="any"
                      min="0"
                      placeholder={t('settings.tariff.unlimitedPlaceholder')}
                      value={tier.up_to_kwh}
                      onChange={(e) => {
                        const next = [...tariff.tiers]
                        next[idx] = { ...tier, up_to_kwh: Number(e.target.value) }
                        setTariff({ ...tariff, tiers: next })
                      }}
                    />
                    <input
                      className="input !h-9 !min-h-0 min-w-0 tabular-nums"
                      type="number"
                      step="any"
                      min="0"
                      placeholder={t('settings.tariff.ratePlaceholder')}
                      value={tier.rate}
                      onChange={(e) => {
                        const next = [...tariff.tiers]
                        next[idx] = { ...tier, rate: Number(e.target.value) }
                        setTariff({ ...tariff, tiers: next })
                      }}
                    />
                    <button
                      type="button"
                      onClick={() =>
                        setTariff({
                          ...tariff,
                          tiers: tariff.tiers.filter((_, i) => i !== idx),
                        })
                      }
                      className="btn-secondary !h-9 !w-9 !min-h-0 !p-0 justify-center text-red-600 dark:text-red-400 hover:!bg-red-500/10"
                      title={t('delete')}
                      aria-label={t('delete')}
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
                  </div>
                ))}
              </div>

              {isAnnual && (
                <div className="pt-2 border-t border-[var(--border)]/70 space-y-2">
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                    <FormField label={t('settings.tariff.ytdBaseLabel')}>
                      <input
                        className="input !h-9 !min-h-0 tabular-nums"
                        type="number"
                        step="any"
                        min="0"
                        value={tariff.ytd_base_kwh ?? 0}
                        onChange={(e) =>
                          setTariff({
                            ...tariff,
                            ytd_base_kwh: Math.max(0, Number(e.target.value) || 0),
                            ytd_base_year: tariff.ytd_base_year || new Date().getFullYear(),
                          })
                        }
                      />
                    </FormField>
                    <FormField label={t('settings.tariff.ytdBaseMonthLabel')}>
                      <FluentSelect
                        value={String(tariff.ytd_base_month ?? 0)}
                        onChange={(val) =>
                          setTariff({
                            ...tariff,
                            ytd_base_month: Number(val) || 0,
                            ytd_base_year: tariff.ytd_base_year || new Date().getFullYear(),
                          })
                        }
                        options={monthOptions}
                      />
                    </FormField>
                  </div>
                  <div className="text-[11px] text-[var(--text-muted)] leading-snug">
                    {t('settings.tariff.ytdBaseHint')}
                  </div>
                </div>
              )}
            </div>
          )}
          <div
            className={`flex items-center gap-2 pt-2 ${
              tariff.mode !== 'flat' ? 'justify-between' : 'justify-end'
            }`}
          >
            {tariff.mode !== 'flat' && (
              <button
                type="button"
                onClick={() =>
                  setTariff({
                    ...tariff,
                    tiers: [...(tariff.tiers || []), { up_to_kwh: 0, rate: 0.8 }],
                  })
                }
                className="btn-secondary !h-9 !min-h-0 !py-0 px-3 text-xs shrink-0"
              >
                <Plus className="w-3.5 h-3.5" /> {t('settings.tariff.addTier')}
              </button>
            )}
            <button
              type="button"
              onClick={saveTariff}
              disabled={saving}
              className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs shrink-0"
            >
              {saving ? t('loading') : t('save')}
            </button>
          </div>
        </div>

        {/* Live Interactive Calculator */}
        <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/50 p-3 sm:p-3.5 space-y-2.5 min-w-0 flex flex-col">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 text-xs font-semibold min-w-[140px] sm:min-w-0">
              <Calculator className="w-4 h-4 text-[var(--accent)] shrink-0" />
              <span className="truncate">{t('settings.tariff.calcTitle')}</span>
            </div>
            <FluentBadge appearance="tint" color="brand" className="shrink-0">
              {t('settings.tariff.calcLive')}
            </FluentBadge>
          </div>
          {isAnnual && tariff.mode !== 'flat' ? (
            <div className="space-y-2">
              <div className="grid grid-cols-2 gap-2">
                <div className="space-y-1">
                  <div className="text-[11px] text-[var(--text-muted)]">
                    {t('settings.tariff.calcPriorLabel')}
                  </div>
                  <div className="flex items-center gap-1.5">
                    <input
                      className="input !h-9 !min-h-0 min-w-0 tabular-nums text-sm font-semibold"
                      type="number"
                      min="0"
                      step="1"
                      value={simPriorKWh}
                      onChange={(e) => setSimPriorKWh(e.target.value)}
                      placeholder="4500"
                    />
                    <span className="text-xs text-[var(--text-muted)] shrink-0">kWh</span>
                  </div>
                </div>
                <div className="space-y-1">
                  <div className="text-[11px] text-[var(--text-muted)]">
                    {t('settings.tariff.calcPeriodLabel')}
                  </div>
                  <div className="flex items-center gap-1.5">
                    <input
                      className="input !h-9 !min-h-0 min-w-0 tabular-nums text-sm font-semibold"
                      type="number"
                      min="0"
                      step="1"
                      value={simKWh}
                      onChange={(e) => setSimKWh(e.target.value)}
                      placeholder="320"
                    />
                    <span className="text-xs text-[var(--text-muted)] shrink-0">kWh</span>
                  </div>
                </div>
              </div>
              <div className="text-[11px] text-[var(--text-muted)] tabular-nums">
                {t('settings.tariff.calcRange', {
                  from: parsedSimPrior.toFixed(0),
                  to: (parsedSimPrior + parsedSimKWh).toFixed(0),
                })}
              </div>
            </div>
          ) : (
            <div className="flex items-center gap-2">
              <input
                className="input !h-9 !min-h-0 min-w-0 tabular-nums text-sm font-semibold"
                type="number"
                min="0"
                step="1"
                value={simKWh}
                onChange={(e) => setSimKWh(e.target.value)}
                placeholder="320"
              />
              <span className="text-xs text-[var(--text-muted)] shrink-0">kWh</span>
            </div>
          )}
          <div className="space-y-1.5 text-xs">
            {simResult.rows.length === 0 ? (
              <div className="text-[var(--text-muted)] text-[11px]">
                {t('settings.tariff.calcEmpty')}
              </div>
            ) : (
              simResult.rows.map((r, i) => (
                <div
                  key={i}
                  className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 px-2.5 py-1.5 rounded-lg bg-[var(--surface-solid)] border border-[var(--border)] tabular-nums"
                >
                  <span className="text-[var(--text-muted)]">{r.label}</span>
                  <span>
                    {r.kwh.toFixed(1)} × {r.rate.toFixed(2)} ={' '}
                    <strong className="text-[var(--text)]">
                      {fmtMoney(r.amount, tariffCur, lang)}
                    </strong>
                  </span>
                </div>
              ))
            )}
          </div>
          <div className="flex items-center justify-between pt-2 mt-auto border-t border-[var(--border)] text-xs tabular-nums">
            <span className="text-[var(--text-muted)]">
              {t('settings.tariff.calcTotal')}
            </span>
            <span className="text-base font-bold text-amber-600 dark:text-amber-400">
              {fmtMoney(simResult.total, tariffCur, lang)}
            </span>
          </div>
        </div>
      </div>
    </SectionCard>
  )
}
