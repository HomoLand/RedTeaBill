import React, { useMemo, useState } from 'react'
import { Zap } from 'lucide-react'
import { FluentInfoBar } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, fmtMoney } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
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
    key: 'kwh',
    zh: '累计电量 kWh',
    en: 'Cumulative kWh',
    expr: 'sum(increase(ha_sensor_energy_kwh[30d]))',
  },
  {
    key: 'watts',
    zh: '平均功率 W 折算',
    en: 'Avg Watts → kWh',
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
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [testing, setTesting] = useState(false)
  const [saving, setSaving] = useState(false)
  const [testRes, setTestRes] = useState<any>(null)

  const mode = powerCfg.mode || 'prometheus_fallback'
  const usesProm = mode === 'prometheus' || mode === 'prometheus_fallback'
  const usesStatic = mode === 'prometheus_fallback' || mode === 'static'

  const staticWatts = Math.max(0, Number(powerCfg.static_watts) || 0)
  const staticKWh = staticWatts * 0.72
  const staticPreview = useMemo(
    () => calcLocalTariff(staticKWh, tariff, zh),
    [staticKWh, tariff, zh]
  )

  const modeOptions = [
    {
      value: 'prometheus_fallback',
      title: zh ? 'Prometheus 优先 + 静态保底' : 'Prometheus + Static Fallback',
      desc: zh
        ? '实时读数 → 7天缓存 → 当月账单 → 静态保底功耗。'
        : 'Live → 7d cache → current-month bills → static wattage.',
    },
    {
      value: 'prometheus',
      title: zh ? '仅 Prometheus' : 'Prometheus Only',
      desc: zh
        ? '实时读数 → 7天缓存 → 当月账单（不使用静态保底）。'
        : 'Live → 7d cache → current-month bills (no static fallback).',
    },
    {
      value: 'static',
      title: zh ? '仅静态功耗估算' : 'Static Wattage Only',
      desc: zh
        ? '按固定功率 W × 720h 持续估算月度电费。'
        : 'Estimate monthly power continuously from W × 720h.',
    },
    {
      value: 'manual',
      title: zh ? '仅手动电费账单' : 'Manual Bills Only',
      desc: zh
        ? '仅汇总「实付账单」中当月录入的电费记录。'
        : 'Use only recorded electricity bills from the current month.',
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
        notify(
          zh
            ? `PromQL 查询成功，但暂无样本 (${res.latency_ms}ms)`
            : `PromQL OK, no samples (${res.latency_ms}ms)`,
          'warning'
        )
      } else if (res.ok) {
        notify(
          zh
            ? `PromQL 采样成功：${Number(res.sample_kwh || 0).toFixed(2)} kWh`
            : `Sample OK: ${Number(res.sample_kwh || 0).toFixed(2)} kWh`,
          'success'
        )
      } else {
        notify(res.error || (zh ? 'PromQL 测试失败' : 'PromQL test failed'), 'error')
      }
    } catch (e: any) {
      setTestRes({ ok: false, error: e.message })
      notify(e.message || (zh ? '测试请求失败' : 'Test failed'), 'error')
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
      notify(zh ? '机房电量采集策略已保存' : 'Power collection settings saved', 'success')
    } catch (e: any) {
      notify(
        e.message || (zh ? '保存电量采集策略失败' : 'Failed to save power settings'),
        'error'
      )
    } finally {
      setSaving(false)
    }
  }

  return (
    <SectionCard
      icon={Zap}
      title={zh ? '机房电量采集' : 'Homelab Power Collection'}
      subtitle={
        zh
          ? '独立选择电量来源策略，并与「计费与汇率」中的电价模型自动联动。'
          : 'Choose how homelab power usage is collected; pairs automatically with your tariff.'
      }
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
              className={`text-left rounded-xl border px-3.5 py-3 transition-colors cursor-pointer ${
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
              title={zh ? '尚未启用外部 Prometheus' : 'External Prometheus Disabled'}
              message={
                zh
                  ? '请在上方「外部只读 Prometheus」卡片开启连接后测试与同步电量 PromQL。'
                  : 'Enable the external Prometheus connection above to test and sync PromQL.'
              }
            />
          )}
          <FormField
            label={zh ? '电量 PromQL' : 'Power PromQL'}
            hint={
              zh
                ? '表达式需返回近 30 天累计耗电量（kWh）标量值。'
                : 'Expression should return a scalar 30-day cumulative usage (kWh).'
            }
          >
            <div className="flex flex-col sm:flex-row gap-2">
              <input
                className="input !h-9 !min-h-0 font-mono text-[11px] flex-1"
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
                {testing ? t('testing') : zh ? '测试 PromQL' : 'Test PromQL'}
              </button>
            </div>
          </FormField>

          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-[11px] text-[var(--text-muted)] mr-1">
              {zh ? '常用预设：' : 'Presets:'}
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
                {zh ? p.zh : p.en}
              </button>
            ))}
          </div>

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
                    ? zh
                      ? `PromQL 查询成功，但暂无样本 (${testRes.latency_ms} ms)`
                      : `Query OK, no samples (${testRes.latency_ms} ms)`
                    : zh
                      ? `采样成功 (${testRes.latency_ms} ms)`
                      : `Sample OK (${testRes.latency_ms} ms)`
                  : zh
                    ? 'PromQL 测试失败'
                    : 'PromQL Test Failed'
              }
              message={
                testRes.ok
                  ? testRes.has_sample === false
                    ? zh
                      ? '当前指标返回空结果，同步时将自动沿用上次有效读数或按当前策略回退。'
                      : 'Expression returned empty vector; sync will hold cached data or fall back per policy.'
                    : zh
                      ? `${Number(testRes.sample_kwh || 0).toFixed(2)} kWh/30d · 估算 ${fmtMoney(testRes.estimated_cost || 0, testRes.currency || cur)}`
                      : `${Number(testRes.sample_kwh || 0).toFixed(2)} kWh/30d · est. ${fmtMoney(testRes.estimated_cost || 0, testRes.currency || cur)}`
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
                ? zh
                  ? '静态功耗'
                  : 'Static Wattage'
                : zh
                  ? '保底功耗'
                  : 'Fallback Wattage'
            }
            hint={
              mode === 'static'
                ? zh
                  ? '按 W × 720h 估算月度电费；填 0 表示暂无数据。'
                  : 'Estimates monthly usage as W × 720h (0 leaves empty).'
                : zh
                  ? '当 Prometheus 无样本且当月无实付账单时，按 W × 720h 估算保底电费；填 0 关闭。'
                  : 'Used as W × 720h only when Prometheus has no data and no bill exists (0 disables).'
            }
          >
            <div className="relative max-w-[200px]">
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
              {zh ? '当前电价折算：' : 'Preview at active tariff: '}
              <span className="font-medium text-[var(--text)]">
                {staticKWh.toFixed(1)} kWh/30d
              </span>{' '}
              · ≈{' '}
              <span className="font-semibold text-amber-600 dark:text-amber-400">
                {fmtMoney(staticPreview.total, cur)}
              </span>
            </div>
          )}
        </div>
      )}

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)]">
          {zh
            ? '保存后将立即刷新月度汇总与电量估算来源。'
            : 'Saving immediately recalculates monthly rollups and active source.'}
        </span>
        <button
          type="button"
          onClick={savePowerSource}
          disabled={saving}
          className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs shrink-0"
        >
          {saving ? t('loading') : t('save')}
        </button>
      </div>
    </SectionCard>
  )
}
