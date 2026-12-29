import React, { useEffect, useState } from 'react'
import { Zap, Cpu, Globe, Server, Cloud } from 'lucide-react'
import { api, safeJsonParse } from '../lib/api'
import type { ProviderMetaInfo } from '../lib/providers'
import { Lang, createTranslator } from '../i18n'
import { FluentPivot, FluentInfoBar, type ToastFn } from '../components/FluentUI'
import type { InfraSection, PageKey, SettingsSection } from '../components/Layout'
import { CloudAccountsTab } from './infra/CloudAccountsTab'
import { DomainsTab } from './infra/DomainsTab'
import { AICreditsTab } from './infra/AICreditsTab'
import { ElectricityTab } from './infra/ElectricityTab'
import { VPSTrafficTab } from './infra/VPSTrafficTab'

export const InfrastructurePage: React.FC<{
  lang: Lang
  refreshTick: number
  activeTab?: InfraSection
  onTabChange?: (tab: InfraSection) => void
  aiEnabled?: boolean
  onChanged: () => void
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
  onQuickAddBill?: (category: string) => void
  onToast?: ToastFn
}> = ({
  lang,
  refreshTick,
  activeTab,
  onTabChange,
  aiEnabled = false,
  onChanged,
  onNavigate,
  onQuickAddBill,
  onToast,
}) => {
  const { t } = createTranslator(lang)
  const [internalTab, setInternalTab] = useState<InfraSection>('cloud')
  const tab = activeTab ?? internalTab
  const setTab = (next: InfraSection) => {
    if (onTabChange) onTabChange(next)
    else setInternalTab(next)
  }
  const [data, setData] = useState<any>(null)
  const [rates, setRates] = useState<any[]>([])
  const [providerMap, setProviderMap] = useState<Record<string, ProviderMetaInfo>>({})
  const [lowRule, setLowRule] = useState<{ enabled: boolean; threshold: number }>({
    enabled: true,
    threshold: 30,
  })
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [busy, setBusy] = useState(false)

  const notify = (
    text: string,
    variant: 'info' | 'success' | 'warning' | 'error' = 'info'
  ) => {
    onToast?.(text, variant)
  }

  const load = async () => {
    setLoading(true)
    setLoadError('')
    try {
      const [overviewRes, ratesRes, rulesRes, providersRes] = await Promise.allSettled([
        api('/api/v1/infrastructure/overview'),
        api('/api/v1/currency/rates'),
        api('/api/v1/alerts/rules'),
        api('/api/v1/sources/providers'),
      ])
      if (overviewRes.status === 'rejected') {
        throw overviewRes.reason
      }
      setData(overviewRes.value)
      if (ratesRes.status === 'fulfilled') {
        setRates(ratesRes.value?.items || [])
      }
      if (providersRes.status === 'fulfilled') {
        const map: Record<string, ProviderMetaInfo> = {}
        for (const p of providersRes.value?.providers || []) {
          if (p?.provider) map[String(p.provider).toLowerCase()] = p
        }
        setProviderMap(map)
      }
      if (rulesRes.status === 'fulfilled') {
        const aiRule = (rulesRes.value?.items || []).find(
          (r: any) => r.rule_type === 'ai_low_balance'
        )
        if (aiRule) {
          const parsed = safeJsonParse<Record<string, any>>(aiRule.threshold_json, {})
          setLowRule({
            enabled: !!aiRule.enabled,
            threshold:
              Number.isFinite(Number(parsed.min_balance)) && Number(parsed.min_balance) >= 0
                ? Number(parsed.min_balance)
                : 30,
          })
        }
      }
    } catch (e: any) {
      const msg = e?.message || t('infra.loadFailed')
      setLoadError(msg)
      notify(msg, 'error')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    load()
  }, [refreshTick])

  const syncScope = async (scope: 'cloud' | 'ai' | 'vps' | 'domains') => {
    setBusy(true)
    try {
      const res = await api<any>(`/api/v1/sources/sync-all?scope=${scope}`, {
        method: 'POST',
      })
      await load()
      onChanged()
      const okCount = Number(res?.ok_count) || 0
      const errCount = Number(res?.err_count) || 0
      const promSynced = Boolean(res?.prometheus_synced)
      const promErr = String(res?.prometheus_error || '').trim()
      const rdapChecked = Number(res?.rdap_checked) || 0
      const totalOk = okCount + (promSynced ? 1 : 0) + (scope === 'domains' && rdapChecked > 0 ? 1 : 0)
      const totalErr = errCount + (promErr ? 1 : 0)
      if (totalErr > 0) {
        notify(t('infra.syncPartial', { ok: totalOk, err: totalErr }), 'warning')
      } else if (totalOk === 0 && scope !== 'domains') {
        notify(t('infra.syncNone'), 'info')
      } else if (scope === 'domains' && rdapChecked > 0 && okCount === 0) {
        notify(t('infra.rdapDone'), 'success')
      } else {
        notify(t('infra.syncDone', { count: okCount + (promSynced ? 1 : 0) }), 'success')
      }
    } catch (e: any) {
      notify(e.message || t('infra.syncFailed'), 'error')
    } finally {
      setBusy(false)
    }
  }

  const syncProm = async () => {
    setBusy(true)
    try {
      await api('/api/v1/prometheus/sync', { method: 'POST' })
      await load()
      onChanged()
      notify(t('infra.promSynced'), 'success')
    } catch (e: any) {
      notify(e.message || t('infra.promSyncFailed'), 'error')
    } finally {
      setBusy(false)
    }
  }

  const cloudAccounts = data?.cloud_accounts || []
  const domains = data?.domains || []
  const aiCredits = data?.ai_credits || []
  const elec = data?.electricity || {}
  const bills = data?.electricity_bills || []
  const vpsList = data?.vps_traffic || []
  const cur = data?.base_currency || 'CNY'

  const pivotItems = [
    {
      key: 'cloud' as const,
      label: t('tabCloud'),
      icon: Cloud,
      count: cloudAccounts.length,
    },
    { key: 'ai' as const, label: t('tabAI'), icon: Cpu, count: aiCredits.length },
    { key: 'vps' as const, label: t('tabVPS'), icon: Server, count: vpsList.length },
    { key: 'power' as const, label: t('tabPower'), icon: Zap, count: bills.length },
    {
      key: 'domains' as const,
      label: t('tabDomains'),
      icon: Globe,
      count: domains.length,
    },
  ]

  return (
    <div className="space-y-3.5 sm:space-y-4">
      <FluentPivot items={pivotItems} activeKey={tab} onChange={setTab} />

      {loadError && (
        <FluentInfoBar
          intent="error"
          title={t('infra.loadFailed')}
          message={loadError}
          action={
            <button
              type="button"
              onClick={load}
              className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-xs shrink-0"
            >
              {t('common.retry')}
            </button>
          }
        />
      )}

      {loading && !data ? (
        <div className="card p-10 text-center text-xs text-[var(--text-muted)]">
          {t('loading')}
        </div>
      ) : (
        <>
          {tab === 'cloud' && (
            <CloudAccountsTab
              lang={lang}
              cloudAccounts={cloudAccounts}
              providerMap={providerMap}
              burnRates={data?.burn_rates || {}}
              busy={busy}
              onSync={() => syncScope('cloud')}
              onNavigate={onNavigate}
            />
          )}
          {tab === 'ai' && (
            <AICreditsTab
              lang={lang}
              aiCredits={aiCredits}
              providerMap={providerMap}
              baseCurrency={cur}
              rates={rates}
              lowBalanceEnabled={lowRule.enabled}
              lowBalanceThreshold={lowRule.threshold}
              burnRates={data?.burn_rates || {}}
              busy={busy}
              onSync={() => syncScope('ai')}
              onNavigate={onNavigate}
            />
          )}
          {tab === 'vps' && (
            <VPSTrafficTab
              lang={lang}
              vpsList={vpsList}
              providerMap={providerMap}
              vpsEfficiency={data?.vps_efficiency}
              baseCurrency={cur}
              aiEnabled={aiEnabled}
              busy={busy}
              onSync={() => syncScope('vps')}
              onNavigate={onNavigate}
              onToast={onToast}
            />
          )}
          {tab === 'power' && (
            <ElectricityTab
              lang={lang}
              cur={cur}
              prometheusEnabled={!!data?.prometheus_enabled}
              elec={elec}
              bills={bills}
              busy={busy}
              onSyncProm={syncProm}
              onNavigate={onNavigate}
              onQuickAddBill={onQuickAddBill}
            />
          )}
          {tab === 'domains' && (
            <DomainsTab
              lang={lang}
              domains={domains}
              providerMap={providerMap}
              busy={busy}
              onSync={() => syncScope('domains')}
            />
          )}
        </>
      )}
    </div>
  )
}
