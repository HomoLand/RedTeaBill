import React, { useEffect, useMemo, useState } from 'react'
import { Shield, Sparkles, Coins, Cloud, Bell } from 'lucide-react'
import { api } from '../lib/api'
import { Lang, translate } from '../i18n/dict'
import { FluentPivot, FluentInfoBar, type ToastFn } from '../components/FluentUI'
import type { SettingsSection } from '../components/Layout'
import { GeneralTab } from './settings/GeneralTab'
import { FXTab } from './settings/FXTab'
import { ElectricityTariffCard } from './settings/ElectricityTariffCard'
import { SourcesTab } from './settings/SourcesTab'
import { PrometheusTab } from './settings/PrometheusTab'
import { PowerSourceCard } from './settings/PowerSourceCard'
import { TrafficSourceCard } from './settings/TrafficSourceCard'
import { AlertsTab } from './settings/AlertsTab'
import { LLMTab } from './settings/LLMTab'
import { SecurityTab } from './settings/SecurityTab'
import type {
  AISourceOption,
  APITokenItem,
  AuthSettings,
  ElectricityTariff,
  FXRateItem,
  GeneralSettings,
  LLMSettings,
  PowerSourceSettings,
  PrometheusSettings,
  TrafficSourceSettings,
} from './settings/types'

export const SettingsPage: React.FC<{
  lang: Lang
  activeSection: SettingsSection
  onSectionChange: (section: SettingsSection) => void
  refreshTick: number
  onChanged: () => void
  onToast?: ToastFn
}> = ({ lang, activeSection, onSectionChange, refreshTick, onChanged, onToast }) => {
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [hydrated, setHydrated] = useState(false)

  const [general, setGeneral] = useState<GeneralSettings>({
    base_currency: 'CNY',
    monthly_budget: 0,
    redtea_unit_price_cny: 4,
    redtea_rate_to_usd: 1.8125,
  })
  const [rates, setRates] = useState<FXRateItem[]>([])
  const [sources, setSources] = useState<AISourceOption[]>([])
  const [prom, setProm] = useState<PrometheusSettings>({
    enabled: false,
    url: '',
    auth_type: 'none',
    username: '',
    password: '',
    bearer_token: '',
  })
  const [powerCfg, setPowerCfg] = useState<PowerSourceSettings>({
    mode: 'prometheus_fallback',
    promql_expr: 'sum(increase(ha_sensor_energy_kwh[30d]))',
    static_watts: 0,
  })
  const [trafficCfg, setTrafficCfg] = useState<TrafficSourceSettings>({
    mode: 'provider_first',
    vps_tx_expr: '',
    vps_rx_expr: '',
  })
  const [tariff, setTariff] = useState<ElectricityTariff | null>(null)
  const [llmCfg, setLlmCfg] = useState<LLMSettings>({
    enabled: false,
    provider: 'openai',
    base_url: 'https://api.openai.com/v1',
    model: 'gpt-4o-mini',
    api_key: '',
    supports_vision: true,
    source_id: '',
  })
  const [authCfg, setAuthCfg] = useState<AuthSettings>({
    sso: { mode: 'disabled' },
    metrics: { mode: 'none', bearer_token: '' },
  })
  const [tokens, setTokens] = useState<APITokenItem[]>([])

  const notify = (
    text: string,
    variant: 'info' | 'success' | 'warning' | 'error' = 'info'
  ) => {
    onToast?.(text, variant)
  }

  const loadAll = async () => {
    setLoading(true)
    setLoadError('')
    try {
      const [g, r, s, p, pw, tr, el, l, a, tok] = await Promise.all([
        api('/api/v1/settings/general'),
        api('/api/v1/currency/rates'),
        api('/api/v1/sources'),
        api('/api/v1/settings/prometheus'),
        api('/api/v1/settings/power-source'),
        api('/api/v1/settings/traffic-source'),
        api('/api/v1/settings/electricity'),
        api('/api/v1/settings/llm'),
        api('/api/v1/settings/auth'),
        api('/api/v1/tokens'),
      ])
      setGeneral(g)
      setRates(r.items || [])
      setSources(s.items || [])
      setProm(p)
      if (pw) setPowerCfg(pw)
      if (tr) setTrafficCfg(tr)
      setTariff(el || null)
      setLlmCfg(l)
      setAuthCfg(a)
      setTokens(tok.items || [])
      setHydrated(true)
    } catch (e: any) {
      const msg = e.message || (zh ? '加载设置失败' : 'Failed to load settings')
      setLoadError(msg)
      notify(msg, 'error')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    loadAll()
  }, [refreshTick])

  const aiSources = useMemo(
    () => sources.filter((s) => String(s.category || '').toLowerCase() === 'ai'),
    [sources]
  )

  const tabs = [
    { key: 'billing' as const, label: zh ? '计费与汇率' : 'Billing & FX', icon: Coins },
    {
      key: 'sources' as const,
      label: zh ? '数据源接入' : 'Data Sources',
      icon: Cloud,
      count: sources.length,
    },
    {
      key: 'alerts' as const,
      label: zh ? '通知与预警' : 'Alerts & Notify',
      icon: Bell,
    },
    {
      key: 'llm' as const,
      label: zh ? 'AI 智能录入' : 'AI Smart Entry',
      icon: Sparkles,
    },
    {
      key: 'auth' as const,
      label: zh ? '安全与接口' : 'Security & API',
      icon: Shield,
    },
  ]

  return (
    <div className="space-y-5">
      <FluentPivot
        items={tabs}
        activeKey={activeSection}
        onChange={onSectionChange}
      />

      {loadError && (
        <FluentInfoBar
          intent="error"
          title={zh ? '加载设置失败' : 'Failed to load settings'}
          message={loadError}
          action={
            <button
              type="button"
              onClick={loadAll}
              className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-xs shrink-0"
            >
              {zh ? '重试' : 'Retry'}
            </button>
          }
        />
      )}

      {loading && !hydrated ? (
        <div className="card p-10 text-center text-xs text-[var(--text-muted)]">
          {t('loading')}
        </div>
      ) : (
        <>
          {activeSection === 'billing' && (
            <div className="space-y-5">
              <GeneralTab
                lang={lang}
                general={general}
                setGeneral={setGeneral}
                onSaved={async () => {
                  await loadAll()
                  onChanged()
                }}
                notify={notify}
              />
              <FXTab
                lang={lang}
                rates={rates}
                setRates={setRates}
                onChanged={onChanged}
                notify={notify}
              />
              {tariff && (
                <ElectricityTariffCard
                  lang={lang}
                  cur={general.base_currency || 'CNY'}
                  tariff={tariff}
                  setTariff={setTariff}
                  onChanged={onChanged}
                  notify={notify}
                />
              )}
            </div>
          )}

          {activeSection === 'sources' && (
            <div className="space-y-5">
              <SourcesTab
                lang={lang}
                refreshTick={refreshTick}
                onChanged={onChanged}
                onToast={onToast}
                onSourcesLoaded={setSources}
              />
              <PrometheusTab lang={lang} prom={prom} setProm={setProm} notify={notify} />
              <PowerSourceCard
                lang={lang}
                cur={general.base_currency || 'CNY'}
                promEnabled={!!prom.enabled}
                tariff={tariff}
                powerCfg={powerCfg}
                setPowerCfg={setPowerCfg}
                onChanged={onChanged}
                notify={notify}
              />
              <TrafficSourceCard
                lang={lang}
                promEnabled={!!prom.enabled}
                trafficCfg={trafficCfg}
                setTrafficCfg={setTrafficCfg}
                onChanged={onChanged}
                notify={notify}
              />
            </div>
          )}

          {activeSection === 'alerts' && <AlertsTab lang={lang} onToast={onToast} />}

          {activeSection === 'llm' && (
            <LLMTab
              lang={lang}
              llmCfg={llmCfg}
              setLlmCfg={setLlmCfg}
              aiSources={aiSources}
              notify={notify}
            />
          )}

          {activeSection === 'auth' && (
            <SecurityTab
              lang={lang}
              authCfg={authCfg}
              setAuthCfg={setAuthCfg}
              tokens={tokens}
              setTokens={setTokens}
              notify={notify}
            />
          )}
        </>
      )}
    </div>
  )
}
