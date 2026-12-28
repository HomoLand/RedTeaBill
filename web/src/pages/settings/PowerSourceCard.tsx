import React, { useMemo, useState } from 'react'
import { Zap } from 'lucide-react'
import { FluentInfoBar } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, fmtMoney } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import { calcLocalTariff } from './ElectricityTariffCard'
import type { ElectricityTariff, NotifyFn, PowerSourceSettings } from './types'

interface PowerSourceCardProps {
  lang: Lang
  cur: string
  promEnabled: boolean
  tariff: ElectricityTariff | null
  powerCfg: PowerSourceSettings
  setPowerCfg: React.Dispatch<React.SetStateAction<PowerSourceSettings>>
  onChanged: () => void
  notify: NotifyFn
}

export const PowerSourceCard: React.FC<PowerSourceCardProps> = ({
  lang,
  cur,
  promEnabled,
  tariff,
  powerCfg,
  setPowerCfg,
  onChanged,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [saving, setSaving] = useState(false)

  const mode = powerCfg.mode || 'prometheus_fallback'
  const usesProm = mode === 'prometheus' || mode === 'prometheus_fallback'
  const usesStatic = mode === 'prometheus_fallback' || mode === 'static'

  const staticWatts = Math.max(0, Number(powerCfg.static_watts) || 0)
  const staticKWh = staticWatts * 0.72
  const powerCur =
    tariff?.currency && tariff.currency !== 'RTB'
      ? tariff.currency
      : cur && cur !== 'RTB'
        ? cur
        : 'CNY'
  const staticPriorYTD =
    tariff?.tier_cycle === 'annual' ? Math.max(0, Number(tariff?.ytd_base_kwh) || 0) : 0
  const staticPreview = useMemo(
    () => calcLocalTariff(staticKWh, tariff, lang, staticPriorYTD),
    [staticKWh, tariff, lang, staticPriorYTD]
  )

  const modeOptions = [
    {
      value: 'prometheus_fallback',
      title: t('settings.power.modePromFallbackTitle'),
      desc: t('settings.power.modePromFallbackDesc'),
    },
    {
      value: 'prometheus',
      title: t('settings.power.modePromTitle'),
      desc: t('settings.power.modePromDesc'),
    },
    {
      value: 'static',
      title: t('settings.power.modeStaticTitle'),
      desc: t('settings.power.modeStaticDesc'),
    },
    {
      value: 'manual',
      title: t('settings.power.modeManualTitle'),
      desc: t('settings.power.modeManualDesc'),
    },
  ]

  const savePowerSource = async () => {
    setSaving(true)
    try {
      const res = await api('/api/v1/settings/power-source', {
        method: 'PUT',
        body: JSON.stringify({
          ...powerCfg,
          static_watts: Math.max(0, Number(powerCfg.static_watts) || 0),
        }),
      })
      if (res) setPowerCfg(res)
      try {
        await api('/api/v1/prometheus/sync', { method: 'POST' })
      } catch {
        // Best-effort refresh when external Prometheus is disabled or unreachable
      }
      onChanged()
      notify(t('settings.power.saved'), 'success')
    } catch (e: any) {
      notify(e.message || t('settings.power.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <SectionCard
      icon={Zap}
      title={t('settings.power.title')}
      subtitle={t('settings.power.subtitle')}
      bodyClassName="space-y-4 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
        {modeOptions.map((opt) => {
          const active = mode === opt.value
          return (
            <button
              key={opt.value}
              type="button"
              onClick={() => setPowerCfg({ ...powerCfg, mode: opt.value })}
              className={`text-left rounded-xl border px-3 py-2.5 sm:px-3.5 sm:py-3 transition-colors cursor-pointer min-w-0 ${
                active
                  ? 'border-[var(--accent)]/50 bg-[var(--accent-soft)]/20'
                  : 'border-[var(--border)] bg-[var(--surface-2)]/35 hover:bg-[var(--surface-2)]/60'
              }`}
            >
              <div className="text-[12.5px] font-semibold text-[var(--text)] leading-snug">
                {opt.title}
              </div>
              <div className="text-[11px] text-[var(--text-muted)] mt-1 leading-snug">
                {opt.desc}
              </div>
            </button>
          )
        })}
      </div>

      {usesProm && !promEnabled && (
        <FluentInfoBar
          intent="info"
          title={t('settings.power.promDisabledTitle')}
          message={t('settings.power.promDisabledMsg')}
        />
      )}

      {usesStatic && (
        <div className="space-y-2 pt-2 border-t border-[var(--border)]">
          <FormField
            label={
              mode === 'static'
                ? t('settings.power.staticLabel')
                : t('settings.power.fallbackLabel')
            }
            hint={
              mode === 'static'
                ? t('settings.power.staticHint')
                : t('settings.power.fallbackHint')
            }
          >
            <div className="relative max-w-full sm:max-w-[200px]">
              <input
                className="input !h-9 !min-h-0 tabular-nums pr-8"
                type="number"
                min="0"
                step="1"
                placeholder="0"
                value={powerCfg.static_watts ?? ''}
                onChange={(e) =>
                  setPowerCfg({
                    ...powerCfg,
                    static_watts: Math.max(0, Number(e.target.value) || 0),
                  })
                }
              />
              <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-[11px] font-medium text-[var(--text-muted)]">
                W
              </span>
            </div>
          </FormField>
          {staticWatts > 0 && (
            <div className="text-[11px] text-[var(--text-muted)] tabular-nums">
              {t('settings.power.previewPrefix')}
              <span className="font-medium text-[var(--text)]">
                {staticKWh.toFixed(1)} kWh/30d
              </span>{' '}
              · ≈{' '}
              <span className="font-semibold text-amber-600 dark:text-amber-400">
                {fmtMoney(staticPreview.total, powerCur, lang)}
              </span>
            </div>
          )}
        </div>
      )}

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)] min-w-[160px] flex-1">
          {t('settings.power.footerHint')}
        </span>
        <button
          type="button"
          onClick={savePowerSource}
          disabled={saving}
          className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs shrink-0 ml-auto"
        >
          {saving ? t('loading') : t('save')}
        </button>
      </div>
    </SectionCard>
  )
}
