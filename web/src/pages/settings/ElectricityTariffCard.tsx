import React, { useMemo, useState } from 'react'
import { Plus, Trash2, Calculator, SlidersHorizontal } from 'lucide-react'
import { FluentBadge, FluentSelect } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, fmtMoney } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import type { ElectricityTariff, NotifyFn } from './types'

type TierCalcRow = { label: string; kwh: number; rate: number; amount: number }

export function calcLocalTariff(
  kwh: number,
  tariff: ElectricityTariff | null | undefined,
  lang: Lang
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
  let remaining = kwh
  let prevCap = 0
  let total = 0
  const rows: TierCalcRow[] = []
  for (let idx = 0; idx < tiers.length; idx++) {
    if (remaining <= 0) break
    const tier = tiers[idx]
    const upTo = Number(tier.up_to_kwh) || 0
    const rate = Math.max(0, Number(tier.rate) || 0)
    let slice: number
    let label: string
    if (upTo <= 0 || upTo <= prevCap) {
      slice = remaining
      label = t('settings.tariff.tierGt', { n: idx + 1, cap: prevCap.toFixed(0) })
    } else {
      const band = upTo - prevCap
      slice = Math.min(remaining, band)
      label = t('settings.tariff.tierRange', {
        n: idx + 1,
        from: prevCap.toFixed(0),
        to: upTo.toFixed(0),
      })
      prevCap = upTo
    }
    const amount = slice * rate
    total += amount
    remaining -= slice
    rows.push({ label, kwh: slice, rate, amount })
  }
  if (remaining > 0 && tiers.length > 0) {
    const lastRate = Math.max(0, Number(tiers[tiers.length - 1].rate) || 0)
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
  const [simKWh, setSimKWh] = useState('320')
  const [saving, setSaving] = useState(false)

  const simResult = useMemo(
    () => calcLocalTariff(Number(simKWh), tariff, lang),
    [simKWh, tariff, lang]
  )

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
      subtitle={t('settings.tariff.subtitle')}
      action={
        <FluentSelect
          size="sm"
          className="w-36 max-w-full shrink-0"
          value={tariff.mode || 'tiered'}
          onChange={(val) => setTariff({ ...tariff, mode: val })}
          options={[
            { value: 'tiered', label: t('settings.tariff.modeTiered') },
            { value: 'flat', label: t('settings.tariff.modeFlat') },
          ]}
        />
      }
      bodyClassName="text-xs"
    >
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-5">
        <div className="space-y-3">
          {tariff.mode === 'flat' ? (
            <FormField label={t('settings.tariff.flatRateField', { cur })}>
              <input
                className="input !h-9 !min-h-0 tabular-nums"
                type="number"
                step="0.01"
                min="0"
                value={tariff.flat_rate}
                onChange={(e) =>
                  setTariff({ ...tariff, flat_rate: Number(e.target.value) })
                }
              />
            </FormField>
          ) : (
            <div className="space-y-2">
              <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] gap-2 text-[11px] text-[var(--text-muted)] px-0.5">
                <span className="truncate">{t('settings.tariff.colUpTo')}</span>
                <span className="truncate">{t('settings.tariff.colRate', { cur })}</span>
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
                    step="1"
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
                    step="0.01"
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
          )}
          <div className="flex flex-wrap items-center gap-2 pt-1">
            {tariff.mode !== 'flat' && (
              <button
                type="button"
                onClick={() =>
                  setTariff({
                    ...tariff,
                    tiers: [...(tariff.tiers || []), { up_to_kwh: 0, rate: 0.8 }],
                  })
                }
                className="btn-secondary !h-9 !min-h-0 !py-0 px-3 text-xs"
              >
                <Plus className="w-3.5 h-3.5" /> {t('settings.tariff.addTier')}
              </button>
            )}
            <button
              type="button"
              onClick={saveTariff}
              disabled={saving}
              className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs"
            >
              {saving ? t('loading') : t('save')}
            </button>
          </div>
        </div>

        {/* Live Interactive Calculator */}
        <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/50 p-3 sm:p-4 space-y-3 min-w-0">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 text-xs font-semibold min-w-[140px] sm:min-w-0">
              <Calculator className="w-4 h-4 text-[var(--accent)] shrink-0" />
              <span className="truncate">{t('settings.tariff.calcTitle')}</span>
            </div>
            <FluentBadge appearance="tint" color="brand" className="shrink-0">
              {t('settings.tariff.calcLive')}
            </FluentBadge>
          </div>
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
                      {fmtMoney(r.amount, cur, lang)}
                    </strong>
                  </span>
                </div>
              ))
            )}
          </div>
          <div className="flex items-center justify-between pt-2 border-t border-[var(--border)] text-xs tabular-nums">
            <span className="text-[var(--text-muted)]">
              {t('settings.tariff.calcTotal')}
            </span>
            <span className="text-base font-bold text-amber-600 dark:text-amber-400">
              {fmtMoney(simResult.total, cur, lang)}
            </span>
          </div>
        </div>
      </div>
    </SectionCard>
  )
}
