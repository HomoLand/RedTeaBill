import React, { useEffect, useMemo, useRef, useState } from 'react'
import { Shield, Sparkles, Coins, Cloud, Bell } from 'lucide-react'
import { api, setRedTeaUnitScale } from '../lib/api'
import { Lang, createTranslator } from '../i18n'
import { FluentPivot, FluentInfoBar, type ToastFn } from '../components/FluentUI'
import type { SettingsSection } from '../components/Layout'
import { GeneralTab } from './settings/GeneralTab'
import { FXTab } from './settings/FXTab'
import { ElectricityTariffCard } from './settings/ElectricityTariffCard'
import { SourcesTab } from './settings/SourcesTab'
import { EmailInboxesCard } from './settings/EmailInboxesCard'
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
  ProviderMetaInfo,
  TelegramChannelOption,
  TrafficSourceSettings,
  UserItem,
} from './settings/types'

export const SettingsPage: React.FC<{
  lang: Lang
  currentUser: {
    id: string
    username: string
    email?: string
    role: string
    auth_provider?: string
    has_password?: boolean
  } | null
  hasPassword?: boolean
  activeSection: SettingsSection
  onSectionChange: (section: SettingsSection) => void
  refreshTick: number
  onChanged: () => void
  onToast?: ToastFn
}> = ({
  lang,
  currentUser,
  hasPassword = true,
  activeSection,
  onSectionChange,
  refreshTick,
  onChanged,
  onToast,
}) => {
  const { t } = createTranslator(lang)
  const isAdmin = currentUser?.role === 'admin'
  const reqIdRef = useRef(0)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [hydrated, setHydrated] = useState(false)

  const [general, setGeneral] = useState<GeneralSettings>({
    base_currency: 'CNY',
    display_currency: 'CNY',
    accounting_currency: 'CNY',
    monthly_budget: 0,
    monthly_budget_currency: 'CNY',
    redtea_unit_price_cny: 4,
    redtea_rate_to_usd: 1.8125,
    redtea_unit_scale: 'auto',
  })
  const [rates, setRates] = useState<FXRateItem[]>([])
  const [sources, setSources] = useState<AISourceOption[]>([])
  const [providers, setProviders] = useState<ProviderMetaInfo[]>([])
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
    stream_enabled: true,
    supports_vision: true,
    smart_entry_enabled: true,
    insights_enabled: false,
    digest_enabled: false,
    digest_schedule: 'monthly',
    digest_lang: 'zh',
    renewal_advice_enabled: true,
    promql_assist_enabled: true,
    qa_enabled: true,
    insights_scopes: {
      subscriptions: true,
      vps: true,
      cloud: true,
      ai: true,
      electricity: true,
    },
    source_id: '',
  })
  const [authCfg, setAuthCfg] = useState<AuthSettings>({
    sso: { mode: 'disabled', auto_register: false },
    metrics: { mode: 'none', bearer_token: '' },
  })
  const [users, setUsers] = useState<UserItem[]>([])
  const [tokens, setTokens] = useState<APITokenItem[]>([])
  const [channels, setChannels] = useState<TelegramChannelOption[]>([])

  const notify = (
    text: string,
    variant: 'info' | 'success' | 'warning' | 'error' = 'info'
  ) => {
    onToast?.(text, variant)
  }

  const loadAll = async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    setLoadError('')
    try {
      const [g, r, s, pv, p, pw, tr, el, l, tok, ch, a, u] = await Promise.all([
        api('/api/v1/settings/general'),
        api('/api/v1/currency/rates'),
        api('/api/v1/sources'),
        api('/api/v1/sources/providers'),
        api('/api/v1/settings/prometheus'),
        api('/api/v1/settings/power-source'),
        api('/api/v1/settings/traffic-source'),
        api('/api/v1/settings/electricity'),
        api('/api/v1/settings/llm'),
        api('/api/v1/tokens'),
        api('/api/v1/notifications/channels'),
        isAdmin ? api('/api/v1/settings/auth') : Promise.resolve(null),
        isAdmin ? api('/api/v1/users') : Promise.resolve(null),
      ])
      if (reqId !== reqIdRef.current) return
      setGeneral(g)
      if (g?.redtea_unit_scale) setRedTeaUnitScale(g.redtea_unit_scale)
      setRates(r.items || [])
      setSources(s.items || [])
      setProviders(pv?.providers || [])
      setProm(p)
      if (pw) setPowerCfg(pw)
      if (tr) setTrafficCfg(tr)
      setTariff(el || null)
      setLlmCfg(l)
      setTokens(tok.items || [])
      setChannels(ch?.items || [])
      if (isAdmin && a) {
        setAuthCfg(a)
      } else if (!isAdmin) {
        setAuthCfg({
          sso: { mode: 'disabled', auto_register: false },
          metrics: { mode: 'none', bearer_token: '' },
        })
      }
      if (isAdmin && u) {
        setUsers(u.items || [])
      } else if (!isAdmin) {
        setUsers([])
      }
      setHydrated(true)
    } catch (e: any) {
      if (reqId !== reqIdRef.current) return
      const msg = e.message || t('settings.loadFailed')
      setLoadError(msg)
      notify(msg, 'error')
    } finally {
      if (reqId === reqIdRef.current) {
        setLoading(false)
      }
    }
  }

  useEffect(() => {
    loadAll()
  }, [refreshTick, isAdmin])

  const aiSources = useMemo(
    () => sources.filter((s) => String(s.category || '').toLowerCase() === 'ai'),
    [sources]
  )

  const telegramChannels = useMemo(
    () => channels.filter((c) => String(c.type || '').toLowerCase() === 'telegram'),
    [channels]
  )

  const providerMap = useMemo(() => {
    const map: Record<string, ProviderMetaInfo> = {}
    for (const p of providers) {
      if (p?.provider) map[String(p.provider).toLowerCase()] = p
    }
    return map
  }, [providers])

  const hasLLMKey = Boolean(
    String(llmCfg.api_key || '').trim() ||
      (llmCfg.source_id &&
        sources.find((s) => s.id === llmCfg.source_id)?.masked_secrets?.api_key)
  )

  const tabs = [
    { key: 'billing' as const, label: t('settings.tab.billing'), icon: Coins },
    {
      key: 'sources' as const,
      label: t('settings.tab.sources'),
      icon: Cloud,
      count: sources.length,
    },
    { key: 'alerts' as const, label: t('settings.tab.alerts'), icon: Bell },
    { key: 'llm' as const, label: t('settings.tab.llm'), icon: Sparkles },
    { key: 'auth' as const, label: t('settings.tab.auth'), icon: Shield },
  ]

  return (
    <div className="space-y-3.5 sm:space-y-4">
      <FluentPivot
        items={tabs}
        activeKey={activeSection}
        onChange={onSectionChange}
      />

      {loadError && (
        <FluentInfoBar
          intent="error"
          title={t('settings.loadFailed')}
          message={loadError}
          action={
            <button
              type="button"
              onClick={loadAll}
              className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-xs shrink-0"
            >
              {t('common.retry')}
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
            <div className="space-y-3.5 sm:space-y-4">
              <GeneralTab
                lang={lang}
                isAdmin={isAdmin}
                general={general}
                rates={rates}
                setGeneral={setGeneral}
                onSaved={async () => {
                  await loadAll()
                  onChanged()
                }}
                notify={notify}
              />
              <FXTab
                lang={lang}
                isAdmin={isAdmin}
                rates={rates}
                setRates={setRates}
                onChanged={onChanged}
                notify={notify}
              />
              {tariff && (
                <ElectricityTariffCard
                  lang={lang}
                  cur={general.accounting_currency || 'CNY'}
                  tariff={tariff}
                  setTariff={setTariff}
                  onChanged={onChanged}
                  notify={notify}
                />
              )}
            </div>
          )}

          {activeSection === 'sources' && (
            <div className="space-y-3.5 sm:space-y-4">
              <SourcesTab
                lang={lang}
                refreshTick={refreshTick}
                onChanged={onChanged}
                onToast={onToast}
                onSourcesLoaded={setSources}
              />
              <EmailInboxesCard
                lang={lang}
                aiReady={Boolean(llmCfg.enabled && hasLLMKey)}
                refreshTick={refreshTick}
                onChanged={onChanged}
                notify={notify}
              />
              <PrometheusTab
                lang={lang}
                cur={tariff?.currency || general.accounting_currency || 'CNY'}
                prom={prom}
                setProm={setProm}
                powerCfg={powerCfg}
                setPowerCfg={setPowerCfg}
                trafficCfg={trafficCfg}
                setTrafficCfg={setTrafficCfg}
                aiPromqlEnabled={Boolean(
                  llmCfg.enabled && hasLLMKey && llmCfg.promql_assist_enabled !== false
                )}
                onChanged={onChanged}
                notify={notify}
              />
              <PowerSourceCard
                lang={lang}
                cur={tariff?.currency || general.accounting_currency || 'CNY'}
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

          {activeSection === 'alerts' && (
            <AlertsTab
              lang={lang}
              accountingCurrency={general.accounting_currency || 'CNY'}
              onToast={onToast}
            />
          )}

          {activeSection === 'llm' && (
            <LLMTab
              lang={lang}
              llmCfg={llmCfg}
              setLlmCfg={setLlmCfg}
              aiSources={aiSources}
              telegramChannels={telegramChannels}
              providerMap={providerMap}
              onGoAlerts={() => onSectionChange('alerts')}
              onChanged={onChanged}
              notify={notify}
            />
          )}

          {activeSection === 'auth' && (
            <SecurityTab
              lang={lang}
              isAdmin={isAdmin}
              authProvider={currentUser?.auth_provider}
              hasPassword={hasPassword}
              currentUserId={currentUser?.id || ''}
              users={users}
              setUsers={setUsers}
              authCfg={authCfg}
              setAuthCfg={setAuthCfg}
              tokens={tokens}
              setTokens={setTokens}
              onPasswordUpdated={onChanged}
              notify={notify}
            />
          )}
        </>
      )}
    </div>
  )
}
