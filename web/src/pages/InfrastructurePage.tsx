import React, { useEffect, useState } from 'react'
import { Zap, Cpu, Globe, Server, Cloud } from 'lucide-react'
import { api, safeJsonParse } from '../lib/api'
import { Lang, translate } from '../i18n/dict'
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
  onChanged: () => void
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
  onQuickAddBill?: (category: string) => void
  onToast?: ToastFn
}> = ({
  lang,
  refreshTick,
  activeTab,
  onTabChange,
  onChanged,
  onNavigate,
  onQuickAddBill,
  onToast,
}) => {
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [internalTab, setInternalTab] = useState<InfraSection>('cloud')
  const tab = activeTab ?? internalTab
  const setTab = (next: InfraSection) => {
    if (onTabChange) onTabChange(next)
    else setInternalTab(next)
  }
  const [data, setData] = useState<any>(null)
  const [rates, setRates] = useState<any[]>([])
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
      const [overviewRes, ratesRes, rulesRes] = await Promise.allSettled([
        api('/api/v1/infrastructure/overview'),
        api('/api/v1/currency/rates'),
        api('/api/v1/alerts/rules'),
      ])
      if (overviewRes.status === 'rejected') {
        throw overviewRes.reason
      }
      setData(overviewRes.value)
      if (ratesRes.status === 'fulfilled') {
        setRates(ratesRes.value?.items || [])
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
      const msg =
        e?.message || (zh ? '加载用量与资源数据失败' : 'Failed to load usage & quota data')
      setLoadError(msg)
      notify(msg, 'error')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    load()
  }, [refreshTick])

  const syncRDAP = async () => {
    setBusy(true)
    try {
      await api('/api/v1/domains/rdap-sync', { method: 'POST' })
      await load()
      notify(zh ? 'RDAP 域名到期巡检完成' : 'RDAP sync completed', 'success')
    } catch (e: any) {
      notify(e.message || (zh ? 'RDAP 巡检失败' : 'RDAP sync failed'), 'error')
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
      notify(zh ? 'Prometheus 指标已同步' : 'Prometheus metrics synced', 'success')
    } catch (e: any) {
      notify(
        e.message || (zh ? 'Prometheus 同步失败' : 'Prometheus sync failed'),
        'error'
      )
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
    <div className="space-y-5">
      <FluentPivot items={pivotItems} activeKey={tab} onChange={setTab} />

      {loadError && (
        <FluentInfoBar
          intent="error"
          title={zh ? '加载用量与资源数据失败' : 'Failed to load usage & quota data'}
          message={loadError}
          action={
            <button
              type="button"
              onClick={load}
              className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-xs shrink-0"
            >
              {zh ? '重试' : 'Retry'}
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
              onNavigate={onNavigate}
            />
          )}
          {tab === 'ai' && (
            <AICreditsTab
              lang={lang}
              aiCredits={aiCredits}
              baseCurrency={cur}
              rates={rates}
              lowBalanceEnabled={lowRule.enabled}
              lowBalanceThreshold={lowRule.threshold}
              onNavigate={onNavigate}
            />
          )}
          {tab === 'vps' && (
            <VPSTrafficTab
              lang={lang}
              vpsList={vpsList}
              trafficSource={data?.traffic_source}
              busy={busy}
              onSyncProm={syncProm}
              onNavigate={onNavigate}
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
              busy={busy}
              onSyncRDAP={syncRDAP}
            />
          )}
        </>
      )}
    </div>
  )
}
