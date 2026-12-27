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

const PROMQL_PRESETS = [
  {
    key: 'kwh' as const,
    labelKey: 'settings.power.presetKwh' as const,
    expr: 'sum(increase(ha_sensor_energy_kwh[30d]))',
  },
  {
    key: 'watts' as const,
    labelKey: 'settings.power.presetWatts' as const,
    expr: 'sum(avg_over_time(ha_sensor_power_w[30d])) * 720 / 1000',
  },
]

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
  const [testing, setTesting] = useState(false)
  const [saving, setSaving] = useState(false)
  const [testRes, setTestRes] = useState<any>(null)

  const mode = powerCfg.mode || 'prometheus_fallback'
  const usesProm = mode === 'prometheus' || mode === 'prometheus_fallback'
  const usesStatic = mode === 'prometheus_fallback' || mode === 'static'

  const staticWatts = Math.max(0, Number(powerCfg.static_watts) || 0)
  const staticKWh = staticWatts * 0.72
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

  const testPromQL = async () => {
    setTesting(true)
    setTestRes(null)
    try {
      const res = await api('/api/v1/settings/power-source/test', {
        method: 'POST',
        body: JSON.stringify({ promql_expr: powerCfg.promql_expr }),
      })
      setTestRes(res)
      if (res.ok && res.has_sample === false) {
        notify(t('settings.power.testNoSamplesToast', { ms: res.latency_ms }), 'warning')
      } else if (res.ok) {
        notify(
          t('settings.power.testSampleOkToast', {
            kwh: Number(res.sample_kwh || 0).toFixed(2),
          }),
          'success'
        )
      } else {
        notify(res.error || t('settings.power.testFailed'), 'error')
      }
    } catch (e: any) {
      setTestRes({ ok: false, error: e.message })
      notify(e.message || t('settings.power.testReqFailed'), 'error')
    } finally {
      setTesting(false)
    }
  }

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
              onClick={() => {
                setPowerCfg({ ...powerCfg, mode: opt.value })
                setTestRes(null)
              }}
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

      {usesProm && (
        <div className="space-y-3 pt-2 border-t border-[var(--border)]">
          {!promEnabled && (
            <FluentInfoBar
              intent="info"
              title={t('settings.power.promDisabledTitle')}
              message={t('settings.power.promDisabledMsg')}
            />
          )}
          <FormField
            label={t('settings.power.exprLabel')}
            hint={t('settings.power.exprHint')}
          >
            <div className="flex flex-col sm:flex-row gap-2">
              <input
                className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                value={powerCfg.promql_expr}
                onChange={(e) =>
                  setPowerCfg({ ...powerCfg, promql_expr: e.target.value })
                }
              />
              <button
                type="button"
                onClick={testPromQL}
                disabled={testing}
                className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
              >
                {testing ? t('testing') : t('settings.power.testBtn')}
              </button>
            </div>
          </FormField>

          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-[11px] text-[var(--text-muted)] mr-1">
              {t('settings.power.presetsLabel')}
            </span>
            {PROMQL_PRESETS.map((p) => (
              <button
                key={p.key}
                type="button"
                onClick={() => {
                  setPowerCfg({ ...powerCfg, promql_expr: p.expr })
                  setTestRes(null)
                }}
                className="px-2.5 py-1 rounded-full text-[11px] border border-[var(--border)] bg-[var(--surface-2)]/50 hover:border-[var(--accent)]/50 hover:text-[var(--accent)] transition-colors cursor-pointer"
              >
                {t(p.labelKey)}
              </button>
            ))}
          </div>

          <FormField
            label={t('settings.power.ytdExprLabel')}
            hint={t('settings.power.ytdExprHint')}
          >
            <input
              className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px]"
              value={powerCfg.ytd_promql_expr || ''}
              placeholder={t('settings.power.ytdExprPlaceholder')}
              onChange={(e) =>
                setPowerCfg({ ...powerCfg, ytd_promql_expr: e.target.value })
              }
            />
          </FormField>

          {testRes && (
            <FluentInfoBar
              intent={
                testRes.ok
                  ? testRes.has_sample === false
                    ? 'warning'
                    : 'success'
                  : 'error'
              }
              title={
                testRes.ok
                  ? testRes.has_sample === false
                    ? t('settings.power.testNoSamplesTitle', { ms: testRes.latency_ms })
                    : t('settings.power.testOkTitle', { ms: testRes.latency_ms })
                  : t('settings.power.testFailedTitle')
              }
              message={
                testRes.ok
                  ? testRes.has_sample === false
                    ? t('settings.power.testNoSamplesMsg')
                    : t('settings.power.testOkMsg', {
                        kwh: Number(testRes.sample_kwh || 0).toFixed(2),
                        cost: fmtMoney(
                          testRes.estimated_cost || 0,
                          testRes.currency || cur,
                          lang
                        ),
                      })
                  : testRes.error
              }
            />
          )}
        </div>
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
                {fmtMoney(staticPreview.total, cur, lang)}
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
