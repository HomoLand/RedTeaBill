import React, { useMemo, useState } from 'react'
import { Plus, Trash2, Calculator, SlidersHorizontal } from 'lucide-react'
import { FluentBadge, FluentSelect } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, fmtMoney } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
import type { ElectricityTariff, NotifyFn } from './types'

type TierCalcRow = { label: string; kwh: number; rate: number; amount: number }

export function calcLocalTariff(
  kwh: number,
  tariff: ElectricityTariff | null | undefined,
  zh: boolean
): { total: number; rows: TierCalcRow[] } {
  if (!Number.isFinite(kwh) || kwh <= 0 || !tariff) return { total: 0, rows: [] }
  const mode = String(tariff.mode || 'tiered').toLowerCase()
  const tiers = Array.isArray(tariff.tiers) ? tariff.tiers : []
  if (mode !== 'tiered' || tiers.length === 0) {
    const rate = Math.max(0, Number(tariff.flat_rate) || 0)
    const amt = kwh * rate
    return {
      total: amt,
      rows: [{ label: zh ? '单一电价' : 'Flat', kwh, rate, amount: amt }],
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
      label = zh
        ? `第 ${idx + 1} 档 (>${prevCap.toFixed(0)} kWh)`
        : `Tier ${idx + 1} (>${prevCap.toFixed(0)} kWh)`
    } else {
      const band = upTo - prevCap
      slice = Math.min(remaining, band)
      label = zh
        ? `第 ${idx + 1} 档 (${prevCap.toFixed(0)}–${upTo.toFixed(0)} kWh)`
        : `Tier ${idx + 1} (${prevCap.toFixed(0)}–${upTo.toFixed(0)} kWh)`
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
      label: zh
        ? `超出部分 (>${prevCap.toFixed(0)} kWh)`
        : `Overflow (>${prevCap.toFixed(0)} kWh)`,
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
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [simKWh, setSimKWh] = useState('320')
  const [saving, setSaving] = useState(false)

  const simResult = useMemo(
    () => calcLocalTariff(Number(simKWh), tariff, zh),
    [simKWh, tariff, zh]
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
      notify(
        zh ? '电价模型已保存并重算完成' : 'Tariff saved & recalculated',
        'success'
      )
    } catch (e: any) {
      notify(
        e.message || (zh ? '保存电价模型失败' : 'Failed to save tariff'),
        'error'
      )
    } finally {
      setSaving(false)
    }
  }

  return (
    <SectionCard
      icon={SlidersHorizontal}
      title={zh ? '电价模型（支持阶梯电价）' : 'Electricity Tariff (Flat / Tiered)'}
      subtitle={
        zh
          ? '支持单一电价与多档阶梯电价，可在右侧即时试算验证。'
          : 'Configure flat or tiered electricity rates with live local preview.'
      }
      action={
        <FluentSelect
          size="sm"
          className="w-36 shrink-0"
          value={tariff.mode || 'tiered'}
          onChange={(val) => setTariff({ ...tariff, mode: val })}
          options={[
            { value: 'tiered', label: zh ? '阶梯电价' : 'Tiered' },
            { value: 'flat', label: zh ? '单一电价' : 'Flat Rate' },
          ]}
        />
      }
      bodyClassName="text-xs"
    >
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-5">
        <div className="space-y-3">
          {tariff.mode === 'flat' ? (
            <FormField label={zh ? `单一电价 (${cur}/kWh)` : `Flat Rate (${cur}/kWh)`}>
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
              <div className="grid grid-cols-[1fr_1fr_auto] gap-2 text-[11px] text-[var(--text-muted)] px-0.5">
                <span>{zh ? '累计上限 kWh (0=无上限)' : 'Up to kWh (0=∞)'}</span>
                <span>{zh ? `单价 (${cur}/kWh)` : `Rate (${cur}/kWh)`}</span>
                <span className="w-9" />
              </div>
              {(tariff.tiers || []).map((tier, idx) => (
                <div
                  key={idx}
                  className="grid grid-cols-[1fr_1fr_auto] gap-2 items-center text-xs"
                >
                  <input
                    className="input !h-9 !min-h-0 tabular-nums"
                    type="number"
                    step="1"
                    min="0"
                    placeholder={zh ? '0 = 无上限' : '0 = unlimited'}
                    value={tier.up_to_kwh}
                    onChange={(e) => {
                      const next = [...tariff.tiers]
                      next[idx] = { ...tier, up_to_kwh: Number(e.target.value) }
                      setTariff({ ...tariff, tiers: next })
                    }}
                  />
                  <input
                    className="input !h-9 !min-h-0 tabular-nums"
                    type="number"
                    step="0.01"
                    min="0"
                    placeholder={zh ? '单价' : 'Rate'}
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
                    className="btn-secondary !h-9 !w-9 !min-h-0 !p-0 justify-center text-red-500 hover:!bg-red-500/10"
                    title={t('delete')}
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              ))}
            </div>
          )}
          <div className="flex items-center gap-2 pt-1">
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
                <Plus className="w-3.5 h-3.5" /> {zh ? '添加阶梯' : 'Add Tier'}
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
        <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/50 p-4 space-y-3">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 text-xs font-semibold">
              <Calculator className="w-4 h-4 text-[var(--accent)]" />
              <span>{zh ? '阶梯电价试算器' : 'Live Tariff Calculator'}</span>
            </div>
            <FluentBadge appearance="tint" color="brand">
              {zh ? '实时本地预览' : 'Live'}
            </FluentBadge>
          </div>
          <div className="flex items-center gap-2">
            <input
              className="input !h-9 !min-h-0 tabular-nums text-sm font-semibold"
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
                {zh
                  ? '输入大于 0 的电量即可实时预览各阶梯计费'
                  : 'Enter kWh > 0 to preview tier breakdown'}
              </div>
            ) : (
              simResult.rows.map((r, i) => (
                <div
                  key={i}
                  className="flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg bg-[var(--surface-solid)] border border-[var(--border)] tabular-nums"
                >
                  <span className="text-[var(--text-muted)]">{r.label}</span>
                  <span>
                    {r.kwh.toFixed(1)} × {r.rate.toFixed(2)} ={' '}
                    <strong className="text-[var(--text)]">
                      {fmtMoney(r.amount, cur)}
                    </strong>
                  </span>
                </div>
              ))
            )}
          </div>
          <div className="flex items-center justify-between pt-2 border-t border-[var(--border)] text-xs tabular-nums">
            <span className="text-[var(--text-muted)]">
              {zh ? '试算总电费（保存前即时验证）' : 'Simulated Total'}
            </span>
            <span className="text-base font-bold text-amber-600 dark:text-amber-400">
              {fmtMoney(simResult.total, cur)}
            </span>
          </div>
        </div>
      </div>
    </SectionCard>
  )
}
