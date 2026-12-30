import React, { useEffect, useMemo, useRef, useState } from 'react'
import {
  Plus,
  RefreshCw,
  Pencil,
  Trash2,
  Zap,
  ChevronDown,
  ChevronUp,
  Cloud,
  Server,
  Globe,
  Cpu,
  PlugZap,
  AlertTriangle,
} from 'lucide-react'
import { api, fmtDateTime, fmtMoney } from '../../lib/api'
import {
  extractSourceSite,
  formatProviderBadge,
  getProviderCategoryBadgeColor,
  isDuplicateProviderBadge,
  isMultiVendorPanel,
  type ProviderMetaInfo,
} from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
import { Modal } from '../../components/Modal'
import {
  FluentToggle,
  FluentPivot,
  FluentInfoBar,
  FluentBadge,
  FluentStepper,
  ConfirmDialog,
  EmptyState,
  type ToastFn,
} from '../../components/FluentUI'
import { SectionCard, SegmentedControl } from '../../components/PagePrimitives'
import { SourceWizardForm } from './SourceWizardForm'

type InlineTestState = {
  ok: boolean
  latency_ms?: number
  summary?: string
  preview?: any
  error?: string
  tested_at: string
}

function providerDisplayName(p: any, isZh: boolean): string {
  if (!p) return ''
  return isZh ? p.display_name_zh || p.display_name || '' : p.display_name || ''
}

function buildPreviewHighlights(preview: any, lang: Lang): string[] {
  if (!preview || typeof preview !== 'object') return []
  const { t } = createTranslator(lang)
  const items: string[] = []
  const cloud = preview.cloud
  if (cloud && typeof cloud === 'object') {
    const cur = cloud.currency || 'USD'
    if (Number(cloud.credit_balance) > 0) {
      items.push(
        t('settings.sources.hlCredits', {
          amount: fmtMoney(cloud.credit_balance, cur, lang),
        })
      )
    }
    if (Number(cloud.credits_applied) > 0) {
      items.push(
        t('settings.sources.hlCreditsApplied', {
          amount: fmtMoney(cloud.credits_applied, cur, lang),
        })
      )
    }
  }
  const domainsCount = Array.isArray(preview.domains) ? preview.domains.length : 0
  if (domainsCount > 0) {
    items.push(t('settings.sources.hlDomains', { count: domainsCount }))
  }
  const subsCount = Array.isArray(preview.subscriptions) ? preview.subscriptions.length : 0
  if (subsCount > 0) {
    items.push(t('settings.sources.hlSubs', { count: subsCount }))
  }
  const trafficCount = Array.isArray(preview.traffic) ? preview.traffic.length : 0
  if (trafficCount > 0) {
    items.push(t('settings.sources.hlTraffic', { count: trafficCount }))
  }
  return items
}

export const SourcesTab: React.FC<{
  lang: Lang
  refreshTick: number
  onChanged: () => void
  onToast?: ToastFn
  onSourcesLoaded?: (items: any[]) => void
}> = ({ lang, refreshTick, onChanged, onToast, onSourcesLoaded }) => {
  const { t, isZh, intlLocale } = createTranslator(lang)
  const [providers, setProviders] = useState<ProviderMetaInfo[]>([])
  const [sources, setSources] = useState<any[]>([])
  const providerMap = useMemo(() => {
    const map: Record<string, ProviderMetaInfo> = {}
    for (const p of providers) {
      if (p?.provider) map[String(p.provider).toLowerCase()] = p
    }
    return map
  }, [providers])
  const [loading, setLoading] = useState(true)
  const [hydrated, setHydrated] = useState(false)
  const reqIdRef = useRef(0)
  const providersLoadedRef = useRef(false)
  const sourcesRef = useRef<any[]>([])
  const autoNameRef = useRef('')
  const [syncingIds, setSyncingIds] = useState<Record<string, boolean>>({})
  const [testingCardIds, setTestingCardIds] = useState<Record<string, boolean>>({})
  const [togglingIds, setTogglingIds] = useState<Record<string, boolean>>({})
  const [cardTestResults, setCardTestResults] = useState<Record<string, InlineTestState>>({})
  const [expandedErr, setExpandedErr] = useState<string | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<any | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [srcCatFilter, setSrcCatFilter] = useState<'all' | 'cloud' | 'vps_panel' | 'edge' | 'ai'>('all')

  // Wizard modal state
  const [wizardOpen, setWizardOpen] = useState(false)
  const [catTab, setCatTab] = useState<'cloud' | 'vps_panel' | 'edge' | 'ai'>('cloud')
  const [editingSource, setEditingSource] = useState<any>(null)
  const [selectedProvider, setSelectedProvider] = useState<any>(null)
  const [name, setName] = useState('')
  const [intervalMin, setIntervalMin] = useState(60)
  const [enabled, setEnabled] = useState(true)
  const [cfgValues, setCfgValues] = useState<Record<string, any>>({})
  const [secValues, setSecValues] = useState<Record<string, string>>({})
  const [testing, setTesting] = useState(false)
  const [saving, setSaving] = useState(false)
  const [testResult, setTestResult] = useState<any>(null)

  const notify = (text: string, variant: 'info' | 'success' | 'warning' | 'error' = 'info') => {
    onToast?.(text, variant)
  }

  const applySources = (next: any[]) => {
    sourcesRef.current = next
    setSources(next)
    onSourcesLoaded?.(next)
  }

  const clearCardTransientState = (id: string) => {
    setCardTestResults((prev) => {
      if (!(id in prev)) return prev
      const next = { ...prev }
      delete next[id]
      return next
    })
    setExpandedErr((prev) => (prev === id ? null : prev))
  }

  const load = async (opts?: { silent?: boolean }) => {
    const reqId = ++reqIdRef.current
    const silent = Boolean(opts?.silent) || hydrated
    if (!silent) {
      setLoading(true)
    }
    try {
      let sRes: any
      if (!providersLoadedRef.current) {
        const [pRes, res] = await Promise.all([
          api('/api/v1/sources/providers'),
          api('/api/v1/sources'),
        ])
        if (reqId !== reqIdRef.current) return
        setProviders(pRes.providers || [])
        providersLoadedRef.current = true
        sRes = res
      } else {
        sRes = await api('/api/v1/sources')
        if (reqId !== reqIdRef.current) return
      }
      const items = sRes.items || []
      applySources(items)
      setHydrated(true)
    } catch (e: any) {
      if (reqId !== reqIdRef.current) return
      notify(e.message || t('settings.sources.loadFailed'), 'error')
    } finally {
      if (!silent && reqId === reqIdRef.current) {
        setLoading(false)
      }
    }
  }

  useEffect(() => {
    load({ silent: hydrated })
  }, [refreshTick])

  const openWizardNew = () => {
    setEditingSource(null)
    setSelectedProvider(null)
    setTestResult(null)
    setName('')
    setIntervalMin(60)
    setEnabled(true)
    setCfgValues({})
    setSecValues({})
    setWizardOpen(true)
  }

  const pickProvider = (p: any) => {
    const defCfg: Record<string, any> = {}
    const defSec: Record<string, string> = {}
    for (const f of p.fields || []) {
      if (f.secret) defSec[f.key] = ''
      else if (f.default !== undefined) defCfg[f.key] = f.default
    }
    const autoName = isMultiVendorPanel(p.provider, providerMap)
      ? ''
      : formatProviderBadge(p.provider, lang, providerMap, defCfg.site)
    autoNameRef.current = autoName
    setSelectedProvider(p)
    setName(autoName)
    setTestResult(null)
    setCfgValues(defCfg)
    setSecValues(defSec)
  }

  const openEdit = (src: any) => {
    const p = providers.find((x) => x.provider === src.provider)
    if (!p) {
      notify(
        t('settings.sources.providerNotFound', { provider: src.provider }),
        'warning'
      )
      return
    }
    autoNameRef.current = ''
    setEditingSource(src)
    setSelectedProvider(p)
    setName(src.name)
    setIntervalMin(src.sync_interval_minutes || 60)
    setEnabled(!!src.enabled)
    setTestResult(null)
    let parsedCfg: Record<string, any> = {}
    try {
      parsedCfg = JSON.parse(src.config_json || '{}')
    } catch {}
    for (const f of p.fields || []) {
      if (parsedCfg[f.key] === undefined && f.default !== undefined && !f.secret) {
        parsedCfg[f.key] = f.default
      }
    }
    setCfgValues(parsedCfg)
    const emptySec: Record<string, string> = {}
    for (const f of p.fields || []) {
      if (f.secret) emptySec[f.key] = ''
    }
    setSecValues(emptySec)
    setWizardOpen(true)
  }

  const runTest = async () => {
    if (!selectedProvider) return
    setTesting(true)
    setTestResult(null)
    try {
      const res = await api('/api/v1/sources/test', {
        method: 'POST',
        body: JSON.stringify({
          id: editingSource?.id || '',
          provider: selectedProvider.provider,
          config: cfgValues,
          secrets: secValues,
        }),
      })
      setTestResult(res)
      if (res.ok) {
        notify(
          t('settings.sources.testOkToast', { ms: res.latency_ms ?? '-' }),
          'success'
        )
      } else {
        notify(res.error || t('settings.sources.testFailed'), 'error')
      }
    } catch (e: any) {
      setTestResult({ ok: false, error: e.message })
      notify(e.message || t('settings.sources.testReqFailed'), 'error')
    } finally {
      setTesting(false)
    }
  }

  const testCard = async (src: any) => {
    if (testingCardIds[src.id]) return
    setTestingCardIds((prev) => ({ ...prev, [src.id]: true }))
    try {
      const res = await api('/api/v1/sources/test', {
        method: 'POST',
        body: JSON.stringify({ id: src.id }),
      })
      const state: InlineTestState = {
        ok: !!res.ok,
        latency_ms: res.latency_ms,
        summary: res.summary,
        preview: res.preview,
        error: res.error,
        tested_at: new Date().toLocaleTimeString(intlLocale),
      }
      setCardTestResults((prev) => ({ ...prev, [src.id]: state }))
      if (res.ok) {
        notify(
          t('settings.sources.cardOkToast', {
            name: src.name,
            ms: res.latency_ms ?? '-',
            extra: res.summary ? ` · ${res.summary}` : '',
          }),
          'success'
        )
      } else {
        notify(
          t('settings.sources.cardFailedToast', {
            name: src.name,
            err: res.error || t('settings.sources.unknownErr'),
          }),
          'error'
        )
      }
    } catch (e: any) {
      const state: InlineTestState = {
        ok: false,
        error: e.message,
        tested_at: new Date().toLocaleTimeString(intlLocale),
      }
      setCardTestResults((prev) => ({ ...prev, [src.id]: state }))
      notify(e.message || t('settings.sources.testFailed'), 'error')
    } finally {
      setTestingCardIds((prev) => {
        const next = { ...prev }
        delete next[src.id]
        return next
      })
    }
  }

  const saveSource = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!selectedProvider) return
    setSaving(true)
    try {
      const payload = {
        name,
        provider: selectedProvider.provider,
        enabled,
        sync_interval_minutes: Number(intervalMin) || 60,
        config: cfgValues,
        secrets: secValues,
      }
      if (editingSource) {
        await api(`/api/v1/sources/${editingSource.id}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        })
        clearCardTransientState(editingSource.id)
        notify(t('settings.sources.updatedToast', { name }), 'success')
      } else {
        await api('/api/v1/sources', { method: 'POST', body: JSON.stringify(payload) })
        notify(t('settings.sources.createdToast', { name }), 'success')
      }
      setWizardOpen(false)
      await load({ silent: true })
      onChanged()
    } catch (err: any) {
      notify(err.message || t('settings.sources.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  const syncOne = async (src: any) => {
    if (syncingIds[src.id]) return
    setSyncingIds((prev) => ({ ...prev, [src.id]: true }))
    try {
      await api(`/api/v1/sources/${src.id}/sync`, { method: 'POST' })
      notify(t('settings.sources.syncedToast', { name: src.name }), 'success')
    } catch (e: any) {
      notify(
        e.message || t('settings.sources.syncFailedToast', { name: src.name }),
        'error'
      )
    } finally {
      setSyncingIds((prev) => {
        const next = { ...prev }
        delete next[src.id]
        return next
      })
      await load({ silent: true })
      onChanged()
    }
  }

  const toggleEnabled = async (src: any, nextEnabled: boolean) => {
    if (togglingIds[src.id]) return
    const prevEnabled =
      sourcesRef.current.find((item) => item.id === src.id)?.enabled ?? !!src.enabled
    setTogglingIds((prev) => ({ ...prev, [src.id]: true }))
    applySources(
      sourcesRef.current.map((item) =>
        item.id === src.id ? { ...item, enabled: nextEnabled } : item
      )
    )
    try {
      const updated = await api(`/api/v1/sources/${src.id}`, {
        method: 'PUT',
        body: JSON.stringify({ enabled: nextEnabled }),
      })
      if (updated && updated.id) {
        applySources(
          sourcesRef.current.map((item) => (item.id === updated.id ? updated : item))
        )
      }
      notify(
        nextEnabled
          ? t('settings.sources.toggledOnToast', { name: src.name })
          : t('settings.sources.toggledOffToast', { name: src.name }),
        nextEnabled ? 'success' : 'info'
      )
    } catch (e: any) {
      applySources(
        sourcesRef.current.map((item) =>
          item.id === src.id ? { ...item, enabled: prevEnabled } : item
        )
      )
      notify(e.message || t('settings.sources.toggleFailed'), 'error')
    } finally {
      setTogglingIds((prev) => {
        const next = { ...prev }
        delete next[src.id]
        return next
      })
    }
  }

  const confirmDelete = async () => {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      const deletedId = deleteTarget.id
      await api(`/api/v1/sources/${deletedId}`, { method: 'DELETE' })
      clearCardTransientState(deletedId)
      notify(
        t('settings.sources.deletedToast', { name: deleteTarget.name }),
        'success'
      )
      setDeleteTarget(null)
      await load({ silent: true })
      onChanged()
    } catch (e: any) {
      notify(e.message || t('settings.sources.deleteFailed'), 'error')
    } finally {
      setDeleting(false)
    }
  }

  const cloudProviders = providers.filter((p) => p.category === 'cloud')
  const panelProviders = providers.filter((p) => p.category === 'vps_panel')
  const edgeProviders = providers.filter(
    (p) => p.category === 'registrar' || p.category === 'rdap'
  )
  const aiProviders = providers.filter((p) => p.category === 'ai')

  const filteredProviders =
    catTab === 'cloud'
      ? cloudProviders
      : catTab === 'vps_panel'
        ? panelProviders
        : catTab === 'edge'
          ? edgeProviders
          : aiProviders

  const wizardPivotItems = [
    { key: 'cloud' as const, label: t('settings.sources.groupCloud'), count: cloudProviders.length, icon: Cloud },
    { key: 'vps_panel' as const, label: t('settings.sources.groupPanel'), count: panelProviders.length, icon: Server },
    { key: 'edge' as const, label: t('settings.sources.groupEdge'), count: edgeProviders.length, icon: Globe },
    { key: 'ai' as const, label: t('settings.sources.groupAI'), count: aiProviders.length, icon: Cpu },
  ]

  const providerBadgeColor = (provider: string) => {
    const p = providerMap[String(provider || '').toLowerCase()]
    return getProviderCategoryBadgeColor(p?.category)
  }

  const enabledCount = sources.filter((s) => !!s.enabled).length
  const getSourceGroup = (src: any): 'cloud' | 'vps_panel' | 'edge' | 'ai' | 'other' => {
    const cat = String(
      src.category || providerMap[String(src.provider || '').toLowerCase()]?.category || ''
    ).toLowerCase()
    if (cat === 'ai') return 'ai'
    if (cat === 'vps_panel') return 'vps_panel'
    if (cat === 'registrar' || cat === 'rdap') return 'edge'
    if (cat === 'cloud') return 'cloud'
    return 'other'
  }
  const srcCounts = {
    all: sources.length,
    cloud: sources.filter((s) => getSourceGroup(s) === 'cloud').length,
    vps_panel: sources.filter((s) => getSourceGroup(s) === 'vps_panel').length,
    edge: sources.filter((s) => getSourceGroup(s) === 'edge').length,
    ai: sources.filter((s) => getSourceGroup(s) === 'ai').length,
  }
  const visibleSources =
    srcCatFilter === 'all' ? sources : sources.filter((s) => getSourceGroup(s) === srcCatFilter)
  const filterPills = [
    { key: 'all' as const, label: t('common.all'), count: srcCounts.all },
    { key: 'cloud' as const, label: t('settings.sources.groupCloud'), count: srcCounts.cloud },
    { key: 'vps_panel' as const, label: t('settings.sources.groupPanel'), count: srcCounts.vps_panel },
    { key: 'edge' as const, label: t('settings.sources.groupEdge'), count: srcCounts.edge },
    { key: 'ai' as const, label: t('settings.sources.groupAI'), count: srcCounts.ai },
  ]

  return (
    <>
      <SectionCard
        icon={Cloud}
        title={t('settings.sources.title')}
        subtitle={t('settings.sources.subtitle', {
          total: sources.length,
          enabled: enabledCount,
        })}
        action={
          <button
            type="button"
            onClick={openWizardNew}
            className="btn-primary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs shrink-0 whitespace-nowrap"
          >
            <Plus className="w-3.5 h-3.5" />
            <span>{t('settings.sources.connectBtn')}</span>
          </button>
        }
        bodyClassName="space-y-3.5 text-xs"
      >
        <FluentInfoBar
          intent="info"
          title={t('settings.sources.vaultTitle')}
          message={t('settings.sources.vaultMsg')}
          persistDismissKey="sources_vault_notice"
        />

        {!loading && sources.length > 0 && (
          <SegmentedControl
            className="w-full sm:w-auto"
            value={srcCatFilter}
            onChange={setSrcCatFilter}
            items={filterPills.map((p) => ({
              value: p.key,
              label: p.label,
              count: p.count,
            }))}
          />
        )}

        {loading ? (
          <div className="py-10 text-center text-xs text-[var(--text-muted)]">{t('loading')}</div>
        ) : sources.length === 0 ? (
          <EmptyState
            icon={PlugZap}
            title={t('settings.sources.emptyTitle')}
            description={t('settings.sources.emptyDesc')}
            action={
              <button type="button" onClick={openWizardNew} className="btn-primary text-xs">
                <Plus className="w-4 h-4" /> {t('connectSource')}
              </button>
            }
          />
        ) : visibleSources.length === 0 ? (
          <EmptyState
            icon={PlugZap}
            title={t('settings.sources.filterEmptyTitle')}
            description={t('settings.sources.filterEmptyDesc')}
            action={
              <button type="button" onClick={() => setSrcCatFilter('all')} className="btn-secondary text-xs">
                {t('settings.sources.showAll')}
              </button>
            }
          />
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 gap-3 sm:gap-3.5 items-stretch">
            {visibleSources.map((src) => {
              const isErr = src.last_status === 'error'
              const isOk = src.last_status === 'ok'
              const isEnabled = !!src.enabled
              const group = getSourceGroup(src)
              const GroupIcon =
                group === 'ai'
                  ? Cpu
                  : group === 'vps_panel'
                    ? Server
                    : group === 'edge'
                      ? Globe
                      : Cloud
              const groupIconClass =
                group === 'ai'
                  ? 'bg-violet-500/12 text-violet-600 dark:text-violet-400'
                  : group === 'vps_panel'
                    ? 'bg-emerald-500/12 text-emerald-600 dark:text-emerald-400'
                    : group === 'edge'
                      ? 'bg-amber-500/12 text-amber-600 dark:text-amber-400'
                      : 'bg-sky-500/12 text-sky-600 dark:text-sky-400'
              const inlineTest = cardTestResults[src.id]
              const statusDotClass = !isEnabled
                ? 'bg-[var(--text-muted)]/60'
                : isErr
                  ? 'bg-red-500'
                  : isOk
                    ? 'bg-emerald-500'
                    : 'bg-[var(--text-muted)]/70'
              const statusTextClass = !isEnabled
                ? 'text-[var(--text-muted)]'
                : isErr
                  ? 'text-red-600 dark:text-red-400'
                  : isOk
                    ? 'text-emerald-600 dark:text-emerald-400'
                    : 'text-[var(--text-muted)]'
              const statusLabel = !isEnabled
                ? t('settings.sources.statusPaused')
                : isErr
                  ? t('settings.sources.statusErr', {
                      count: src.consecutive_failures,
                    })
                  : isOk
                    ? t('settings.sources.statusOk')
                    : t('settings.sources.statusPending')
              const providerBadge = formatProviderBadge(
                src.provider,
                lang,
                providerMap,
                extractSourceSite(src)
              )
              const showProviderBadge = Boolean(
                providerBadge && !isDuplicateProviderBadge(src.name, providerBadge)
              )

              return (
                <div
                  key={src.id}
                  className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/30 p-3 xl:p-4 h-full flex flex-col gap-2.5 transition-shadow hover:shadow-sm"
                >
                  <div className="flex items-start justify-between gap-2.5">
                    <div
                      className={`flex items-start gap-2.5 min-w-0 transition-opacity ${
                        isEnabled ? '' : 'opacity-65'
                      }`}
                    >
                      <div
                        className={`w-8 h-8 rounded-lg flex items-center justify-center shrink-0 mt-0.5 ${groupIconClass}`}
                      >
                        <GroupIcon className="w-4 h-4" />
                      </div>
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 min-w-0">
                          <span className="font-semibold text-sm truncate max-w-full" title={src.name}>
                            {src.name}
                          </span>
                          {showProviderBadge && (
                            <FluentBadge
                              appearance="tint"
                              color={providerBadgeColor(src.provider)}
                              className="text-[10px] shrink-0"
                            >
                              {providerBadge}
                            </FluentBadge>
                          )}
                        </div>
                        <div className="flex flex-wrap items-center gap-x-1.5 text-[11px] text-[var(--text-muted)] tabular-nums mt-0.5">
                          <span>
                            {t('settings.sources.everyMin', { min: src.sync_interval_minutes })}
                          </span>
                          {src.last_sync_at && (
                            <span>· {fmtDateTime(src.last_sync_at)}</span>
                          )}
                        </div>
                      </div>
                    </div>
                    <div className="shrink-0 pt-0.5">
                      <FluentToggle
                        id={`src-en-${src.id}`}
                        checked={isEnabled}
                        disabled={!!togglingIds[src.id]}
                        onChange={(checked) => toggleEnabled(src, checked)}
                      />
                    </div>
                  </div>

                  {inlineTest && (
                    <FluentInfoBar
                      intent={inlineTest.ok ? 'success' : 'error'}
                      title={
                        inlineTest.ok
                          ? t('settings.sources.inlineOkTitle', {
                              ms:
                                inlineTest.latency_ms !== undefined
                                  ? ` · ${inlineTest.latency_ms} ms`
                                  : '',
                            })
                          : t('settings.sources.inlineFailTitle', {
                              time: inlineTest.tested_at,
                            })
                      }
                      message={
                        inlineTest.ok ? (
                          <div className="space-y-1.5 break-all">
                            <div>
                              {inlineTest.summary || t('settings.sources.inlineVerified')}
                            </div>
                            {buildPreviewHighlights(inlineTest.preview, lang).length > 0 && (
                              <div className="flex flex-wrap gap-1">
                                {buildPreviewHighlights(inlineTest.preview, lang).map((h, idx) => (
                                  <FluentBadge key={idx} appearance="tint" color="info">
                                    {h}
                                  </FluentBadge>
                                ))}
                              </div>
                            )}
                          </div>
                        ) : (
                          <span className="break-all">{inlineTest.error}</span>
                        )
                      }
                      onDismiss={() =>
                        setCardTestResults((prev) => {
                          const next = { ...prev }
                          delete next[src.id]
                          return next
                        })
                      }
                    />
                  )}

                  {src.last_error && expandedErr === src.id && (
                    <div className="text-[11px] font-mono bg-red-500/10 border border-red-500/20 text-red-600 dark:text-red-300 rounded-lg p-2.5 break-all">
                      {src.last_error}
                    </div>
                  )}

                  <div className="mt-auto pt-2.5 border-t border-[var(--border)]/70 flex flex-nowrap items-center justify-between gap-2 min-w-0">
                    <div className="flex items-center gap-1 min-w-0 flex-1">
                      {isErr && src.last_error ? (
                        <button
                          type="button"
                          onClick={() => setExpandedErr(expandedErr === src.id ? null : src.id)}
                          className={`inline-flex items-center gap-1.5 min-w-0 max-w-full text-xs font-medium cursor-pointer hover:underline ${statusTextClass}`}
                          title={t('settings.sources.viewLastErr')}
                        >
                          <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${statusDotClass}`} />
                          <span className="truncate">{statusLabel}</span>
                          {expandedErr === src.id ? (
                            <ChevronUp className="w-3 h-3 shrink-0" />
                          ) : (
                            <ChevronDown className="w-3 h-3 shrink-0" />
                          )}
                        </button>
                      ) : (
                        <span
                          className={`inline-flex items-center gap-1.5 min-w-0 max-w-full text-xs font-medium ${statusTextClass}`}
                          title={statusLabel}
                        >
                          <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${statusDotClass}`} />
                          <span className="truncate">{statusLabel}</span>
                        </span>
                      )}
                      {!isErr && src.last_error && (
                        <button
                          type="button"
                          onClick={() => setExpandedErr(expandedErr === src.id ? null : src.id)}
                          className="text-xs text-amber-600 dark:text-amber-400 inline-flex items-center gap-0.5 shrink-0 cursor-pointer hover:underline"
                          title={t('settings.sources.viewLastErr')}
                          aria-label={t('settings.sources.viewLastErr')}
                        >
                          <AlertTriangle className="w-3 h-3 shrink-0" />
                          {expandedErr === src.id ? (
                            <ChevronUp className="w-3 h-3 shrink-0" />
                          ) : (
                            <ChevronDown className="w-3 h-3 shrink-0" />
                          )}
                        </button>
                      )}
                    </div>

                    <div className="flex items-center gap-1 xl:gap-1.5 shrink-0">
                      <button
                        type="button"
                        onClick={() => testCard(src)}
                        disabled={!!testingCardIds[src.id]}
                        className="btn-secondary !h-7 !min-h-0 !py-0 !px-2 xl:!px-2.5 !gap-1 text-[11px] sm:text-xs whitespace-nowrap"
                        title={t('testConn')}
                      >
                        <Zap
                          className={`w-3.5 h-3.5 ${testingCardIds[src.id] ? 'animate-pulse text-amber-500' : ''}`}
                        />
                        <span>{testingCardIds[src.id] ? t('testing') : t('settings.sources.btnTest')}</span>
                      </button>
                      <button
                        type="button"
                        onClick={() => syncOne(src)}
                        disabled={!!syncingIds[src.id]}
                        className="btn-secondary !h-7 !min-h-0 !py-0 !px-2 xl:!px-2.5 !gap-1 text-[11px] sm:text-xs whitespace-nowrap"
                        title={t('manualSync')}
                      >
                        <RefreshCw
                          className={`w-3.5 h-3.5 ${syncingIds[src.id] ? 'animate-spin' : ''}`}
                        />
                        <span>{t('settings.sources.btnSync')}</span>
                      </button>
                      <button
                        type="button"
                        onClick={() => openEdit(src)}
                        className="btn-secondary !h-7 !w-7 !min-h-0 !p-0 justify-center"
                        title={t('edit')}
                        aria-label={t('edit')}
                      >
                        <Pencil className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => setDeleteTarget(src)}
                        className="btn-secondary !h-7 !w-7 !min-h-0 !p-0 justify-center text-red-600 dark:text-red-400 hover:!bg-red-500/10"
                        title={t('delete')}
                        aria-label={t('delete')}
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </SectionCard>

      {/* Connect / Edit Wizard Modal */}
      <Modal
        open={wizardOpen}
        onClose={() => {
          if (!saving) setWizardOpen(false)
        }}
        title={
          editingSource
            ? `${t('edit')} · ${editingSource.name}`
            : t('connectSource')
        }
        subtitle={
          editingSource && selectedProvider
            ? (() => {
                const provLabel = formatProviderBadge(
                  selectedProvider.provider,
                  lang,
                  providerMap,
                  cfgValues.site
                )
                return isDuplicateProviderBadge(editingSource.name, provLabel)
                  ? t('settings.sources.modalEditSubSimple')
                  : t('settings.sources.modalEditSub', { name: provLabel })
              })()
            : undefined
        }
        maxWidth={selectedProvider ? 'max-w-2xl' : 'max-w-3xl'}
        footer={
          selectedProvider ? (
            <div className="flex w-full flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                {!editingSource && (
                  <button
                    type="button"
                    onClick={() => setSelectedProvider(null)}
                    className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs"
                  >
                    {t('settings.sources.back')}
                  </button>
                )}
                <button
                  type="button"
                  onClick={runTest}
                  disabled={testing}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs"
                >
                  <Zap
                    className={`w-3.5 h-3.5 ${testing ? 'animate-pulse text-amber-500' : ''}`}
                  />
                  {testing ? t('testing') : t('testConn')}
                </button>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  onClick={() => setWizardOpen(false)}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs"
                >
                  {t('cancel')}
                </button>
                <button
                  type="submit"
                  form="source-wizard-form"
                  disabled={saving}
                  className="btn-primary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs"
                >
                  {saving ? t('loading') : t('save')}
                </button>
              </div>
            </div>
          ) : (
            <div className="flex w-full justify-end">
              <button
                type="button"
                onClick={() => setWizardOpen(false)}
                className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
              >
                {t('cancel')}
              </button>
            </div>
          )
        }
      >
        {!editingSource && (
          <FluentStepper
            className="mb-4"
            currentIndex={selectedProvider ? 1 : 0}
            steps={[
              { key: 'pick', label: t('settings.sources.stepPick') },
              { key: 'creds', label: t('settings.sources.stepCreds') },
            ]}
          />
        )}
        {!selectedProvider ? (
          <div className="space-y-4">
            <FluentPivot
              items={wizardPivotItems}
              activeKey={catTab}
              onChange={(k) => setCatTab(k)}
            />
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 items-stretch">
              {filteredProviders.map((p) => (
                <button
                  key={p.provider}
                  type="button"
                  onClick={() => pickProvider(p)}
                  className="text-left h-full flex flex-col justify-between border border-[var(--border)] rounded-lg p-3.5 bg-[var(--surface-2)]/40 hover:border-[var(--accent)] hover:bg-[var(--accent-soft)]/30 transition-all cursor-pointer group"
                >
                  <div className="font-semibold text-sm group-hover:text-[var(--accent)] transition-colors max-w-full break-words">
                    {providerDisplayName(p, isZh)}
                  </div>
                  <div className="text-xs text-[var(--text-muted)] mt-1.5 leading-relaxed">
                    {isZh ? p.description_zh || p.description : p.description}
                  </div>
                </button>
              ))}
            </div>
          </div>
        ) : (
          <SourceWizardForm
            lang={lang}
            provider={selectedProvider}
            providerMap={providerMap}
            editingSource={editingSource}
            name={name}
            onNameChange={setName}
            intervalMin={intervalMin}
            onIntervalChange={setIntervalMin}
            enabled={enabled}
            onEnabledChange={setEnabled}
            cfgValues={cfgValues}
            onCfgChange={(nextCfg) => {
              if (
                !editingSource &&
                selectedProvider &&
                !isMultiVendorPanel(selectedProvider.provider, providerMap) &&
                nextCfg.site !== cfgValues.site
              ) {
                const nextAuto = formatProviderBadge(
                  selectedProvider.provider,
                  lang,
                  providerMap,
                  nextCfg.site
                )
                if (!name.trim() || name === autoNameRef.current) {
                  setName(nextAuto)
                  autoNameRef.current = nextAuto
                }
              }
              setCfgValues(nextCfg)
            }}
            secValues={secValues}
            onSecChange={setSecValues}
            testResult={testResult}
            onSubmit={saveSource}
            previewHighlights={testResult?.ok ? buildPreviewHighlights(testResult.preview, lang) : []}
          />
        )}
      </Modal>

      <ConfirmDialog
        open={!!deleteTarget}
        title={t('settings.sources.deleteTitle')}
        message={t('settings.sources.deleteMsg', { name: deleteTarget?.name || '' })}
        confirmLabel={t('settings.sources.deleteConfirm')}
        cancelLabel={t('cancel')}
        danger
        busy={deleting}
        onConfirm={confirmDelete}
        onCancel={() => setDeleteTarget(null)}
      />
    </>
  )
}
