import React, { useState } from 'react'
import { Database } from 'lucide-react'
import { FluentToggle, FluentSelect, FluentInfoBar } from '../../components/FluentUI'
import { SectionCard, FormField, SegmentedControl } from '../../components/PagePrimitives'
import { api, fmtMoney } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import type {
  NotifyFn,
  PowerSourceSettings,
  PrometheusSettings,
  TrafficSourceSettings,
} from './types'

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

interface PrometheusTabProps {
  lang: Lang
  cur: string
  prom: PrometheusSettings
  setProm: React.Dispatch<React.SetStateAction<PrometheusSettings>>
  powerCfg: PowerSourceSettings
  setPowerCfg: React.Dispatch<React.SetStateAction<PowerSourceSettings>>
  trafficCfg: TrafficSourceSettings
  setTrafficCfg: React.Dispatch<React.SetStateAction<TrafficSourceSettings>>
  onChanged?: () => void
  notify: NotifyFn
}

export const PrometheusTab: React.FC<PrometheusTabProps> = ({
  lang,
  cur,
  prom,
  setProm,
  powerCfg,
  setPowerCfg,
  trafficCfg,
  setTrafficCfg,
  onChanged,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [promTest, setPromTest] = useState<any>(null)
  const [testingProm, setTestingProm] = useState(false)
  const [promqlTab, setPromqlTab] = useState<'power' | 'traffic' | 'node'>('power')
  const [testingPower, setTestingPower] = useState(false)
  const [powerTestRes, setPowerTestRes] = useState<any>(null)
  const [saving, setSaving] = useState(false)

  const saveProm = async () => {
    setSaving(true)
    try {
      const [promRes, powerRes, trafficRes] = await Promise.all([
        api('/api/v1/settings/prometheus', {
          method: 'PUT',
          body: JSON.stringify(prom),
        }),
        api('/api/v1/settings/power-source', {
          method: 'PUT',
          body: JSON.stringify({
            ...powerCfg,
            mode: powerCfg.mode || 'prometheus_fallback',
            static_watts: Math.max(0, Number(powerCfg.static_watts) || 0),
          }),
        }),
        api('/api/v1/settings/traffic-source', {
          method: 'PUT',
          body: JSON.stringify({
            ...trafficCfg,
            mode: trafficCfg.mode || 'provider_first',
          }),
        }),
      ])
      if (promRes) setProm(promRes)
      if (powerRes) setPowerCfg(powerRes)
      if (trafficRes) setTrafficCfg(trafficRes)
      notify(t('settings.prom.saved'), 'success')
      onChanged?.()
    } catch (e: any) {
      notify(e.message || t('settings.prom.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  const testProm = async () => {
    setTestingProm(true)
    setPromTest(null)
    try {
      const res = await api('/api/v1/settings/prometheus/test', {
        method: 'POST',
        body: JSON.stringify(prom),
      })
      setPromTest(res)
      notify(
        res.ok
          ? t('settings.prom.testOkToast', { ms: res.latency_ms })
          : res.error || t('settings.prom.testFailed'),
        res.ok ? 'success' : 'error'
      )
    } catch (e: any) {
      setPromTest({ ok: false, error: e.message })
      notify(e.message || t('settings.prom.testReqFailed'), 'error')
    } finally {
      setTestingProm(false)
    }
  }

  const testPowerPromQL = async () => {
    setTestingPower(true)
    setPowerTestRes(null)
    try {
      const res = await api('/api/v1/settings/power-source/test', {
        method: 'POST',
        body: JSON.stringify({ promql_expr: powerCfg.promql_expr }),
      })
      setPowerTestRes(res)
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
      setPowerTestRes({ ok: false, error: e.message })
      notify(e.message || t('settings.power.testReqFailed'), 'error')
    } finally {
      setTestingPower(false)
    }
  }

  return (
    <SectionCard
      icon={Database}
      title={t('settings.prom.title')}
      subtitle={t('settings.prom.subtitle')}
      action={
        <FluentToggle
          id="prom-enabled"
          checked={!!prom.enabled}
          onChange={(checked) => setProm({ ...prom, enabled: checked })}
          label={prom.enabled ? t('enabled') : t('settings.prom.disabled')}
        />
      }
      bodyClassName="space-y-5 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <FormField label={t('settings.prom.url')}>
          <input
            className="input !h-9 !min-h-0"
            placeholder="http://prometheus.monitoring.svc:9090"
            value={prom.url}
            onChange={(e) => setProm({ ...prom, url: e.target.value })}
          />
        </FormField>
        <FormField label={t('settings.prom.authType')}>
          <FluentSelect
            value={prom.auth_type || 'none'}
            onChange={(val) => setProm({ ...prom, auth_type: val })}
            options={[
              { value: 'none', label: t('settings.prom.authNone') },
              { value: 'basic', label: t('settings.prom.authBasic') },
              { value: 'bearer', label: t('settings.prom.authBearer') },
            ]}
          />
        </FormField>
        {prom.auth_type === 'basic' && (
          <>
            <FormField label={t('settings.prom.username')}>
              <input
                className="input !h-9 !min-h-0"
                placeholder={t('settings.prom.username')}
                value={prom.username}
                onChange={(e) => setProm({ ...prom, username: e.target.value })}
              />
            </FormField>
            <FormField label={t('settings.prom.password')}>
              <input
                className="input !h-9 !min-h-0"
                type="password"
                placeholder={t('settings.prom.passwordKeep')}
                value={prom.password}
                onChange={(e) => setProm({ ...prom, password: e.target.value })}
              />
            </FormField>
          </>
        )}
        {prom.auth_type === 'bearer' && (
          <FormField className="sm:col-span-2" label={t('settings.prom.bearerToken')}>
            <input
              className="input !h-9 !min-h-0 font-mono"
              type="password"
              placeholder={t('settings.prom.tokenKeep')}
              value={prom.bearer_token}
              onChange={(e) => setProm({ ...prom, bearer_token: e.target.value })}
            />
          </FormField>
        )}
      </div>

      {promTest && (
        <FluentInfoBar
          intent={promTest.ok ? 'success' : 'error'}
          title={
            promTest.ok
              ? t('settings.prom.testOkTitle', { ms: promTest.latency_ms })
              : t('settings.prom.testFailedTitle')
          }
          message={promTest.ok ? t('settings.prom.testOkMsg') : promTest.error}
        />
      )}

      {/* Unified PromQL Expressions */}
      <div className="pt-4 border-t border-[var(--border)] space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          <span className="text-[12px] font-semibold text-[var(--text)]">
            {t('settings.prom.promqlTitle')}
          </span>
          <SegmentedControl
            value={promqlTab}
            onChange={setPromqlTab}
            items={[
              { value: 'power', label: t('settings.prom.tabPower') },
              { value: 'traffic', label: t('settings.prom.tabTraffic') },
              { value: 'node', label: t('settings.prom.tabNode') },
            ]}
          />
        </div>

        {promqlTab === 'power' && (
          <div className="space-y-3">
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
                  onClick={testPowerPromQL}
                  disabled={testingPower}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                >
                  {testingPower ? t('testing') : t('settings.power.testBtn')}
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
                    setPowerTestRes(null)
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

            {powerTestRes && (
              <FluentInfoBar
                intent={
                  powerTestRes.ok
                    ? powerTestRes.has_sample === false
                      ? 'warning'
                      : 'success'
                    : 'error'
                }
                title={
                  powerTestRes.ok
                    ? powerTestRes.has_sample === false
                      ? t('settings.power.testNoSamplesTitle', {
                          ms: powerTestRes.latency_ms,
                        })
                      : t('settings.power.testOkTitle', {
                          ms: powerTestRes.latency_ms,
                        })
                    : t('settings.power.testFailedTitle')
                }
                message={
                  powerTestRes.ok
                    ? powerTestRes.has_sample === false
                      ? t('settings.power.testNoSamplesMsg')
                      : t('settings.power.testOkMsg', {
                          kwh: Number(powerTestRes.sample_kwh || 0).toFixed(2),
                          cost: fmtMoney(
                            powerTestRes.estimated_cost || 0,
                            powerTestRes.currency || cur,
                            lang
                          ),
                        })
                    : powerTestRes.error
                }
              />
            )}
          </div>
        )}

        {promqlTab === 'traffic' && (
          <div className="space-y-3">
            <p className="text-[11px] text-[var(--text-muted)] leading-relaxed">
              {t('settings.prom.trafficPromqlHint')}
            </p>
            <FormField label={t('settings.traffic.txLabel')}>
              <input
                className="input !h-9 !min-h-0 font-mono text-[11px]"
                value={trafficCfg.vps_tx_expr}
                onChange={(e) =>
                  setTrafficCfg({ ...trafficCfg, vps_tx_expr: e.target.value })
                }
              />
            </FormField>
            <FormField label={t('settings.traffic.rxLabel')}>
              <input
                className="input !h-9 !min-h-0 font-mono text-[11px]"
                value={trafficCfg.vps_rx_expr}
                onChange={(e) =>
                  setTrafficCfg({ ...trafficCfg, vps_rx_expr: e.target.value })
                }
              />
            </FormField>
          </div>
        )}

        {promqlTab === 'node' && (
          <div className="space-y-3">
            <p className="text-[11px] text-[var(--text-muted)] leading-relaxed">
              {t('settings.prom.nodeMetricsHint')}
            </p>
            <FormField label={t('settings.prom.nodeCpuLabel')}>
              <input
                className="input !h-9 !min-h-0 font-mono text-[11px]"
                value={prom.node_cpu_expr || ''}
                onChange={(e) => setProm({ ...prom, node_cpu_expr: e.target.value })}
              />
            </FormField>
            <FormField label={t('settings.prom.nodeMemLabel')}>
              <input
                className="input !h-9 !min-h-0 font-mono text-[11px]"
                value={prom.node_mem_expr || ''}
                onChange={(e) => setProm({ ...prom, node_mem_expr: e.target.value })}
              />
            </FormField>
            <FormField label={t('settings.prom.nodeDiskLabel')}>
              <input
                className="input !h-9 !min-h-0 font-mono text-[11px]"
                value={prom.node_disk_expr || ''}
                onChange={(e) => setProm({ ...prom, node_disk_expr: e.target.value })}
              />
            </FormField>
          </div>
        )}
      </div>

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)] min-w-[160px] flex-1">
          {t('settings.prom.footerHint')}
        </span>
        <div className="flex flex-wrap items-center gap-2 shrink-0 ml-auto">
          <button
            type="button"
            onClick={testProm}
            disabled={testingProm}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            {testingProm ? t('testing') : t('testConn')}
          </button>
          <button
            type="button"
            onClick={saveProm}
            disabled={saving}
            className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs"
          >
            {saving ? t('loading') : t('save')}
          </button>
        </div>
      </div>
    </SectionCard>
  )
}
