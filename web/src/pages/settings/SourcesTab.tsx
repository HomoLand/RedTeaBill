import React, { useEffect, useState } from 'react'
import {
  Plus,
  RefreshCw,
  Pencil,
  Trash2,
  CheckCircle2,
  XCircle,
  Clock,
  ShieldCheck,
  Zap,
  ChevronDown,
  ChevronUp,
  Cloud,
  Server,
  Globe,
  Cpu,
  PlugZap,
} from 'lucide-react'
import { api, fmtDateTime, fmtMoney } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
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

function buildPreviewHighlights(preview: any, zh: boolean): string[] {
  if (!preview || typeof preview !== 'object') return []
  const items: string[] = []
  const cloud = preview.cloud
  if (cloud && typeof cloud === 'object') {
    const cur = cloud.currency || 'USD'
    if (Number(cloud.credit_balance) > 0) {
      items.push(
        zh
          ? `赠金/代金券余额 ${fmtMoney(cloud.credit_balance, cur)}`
          : `Credits ${fmtMoney(cloud.credit_balance, cur)}`
      )
    }
    if (Number(cloud.credits_applied) > 0) {
      items.push(
        zh
          ? `赠金抵扣 ${fmtMoney(cloud.credits_applied, cur)}`
          : `Credits applied ${fmtMoney(cloud.credits_applied, cur)}`
      )
    }
  }
  const domainsCount = Array.isArray(preview.domains) ? preview.domains.length : 0
  if (domainsCount > 0) {
    items.push(zh ? `同步域名 ${domainsCount} 个` : `${domainsCount} domains`)
  }
  const subsCount = Array.isArray(preview.subscriptions) ? preview.subscriptions.length : 0
  if (subsCount > 0) {
    items.push(zh ? `同步实例/订阅 ${subsCount} 项` : `${subsCount} instances`)
  }
  const trafficCount = Array.isArray(preview.traffic) ? preview.traffic.length : 0
  if (trafficCount > 0) {
    items.push(zh ? `同步 VPS 流量 ${trafficCount} 台` : `${trafficCount} VPS traffic`)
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
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [providers, setProviders] = useState<any[]>([])
  const [sources, setSources] = useState<any[]>([])
  const [loading, setLoading] = useState(true)
  const [syncingId, setSyncingId] = useState<string | null>(null)
  const [testingCardId, setTestingCardId] = useState<string | null>(null)
  const [cardTestResults, setCardTestResults] = useState<Record<string, InlineTestState>>({})
  const [expandedErr, setExpandedErr] = useState<string | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<any | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [showVaultNotice, setShowVaultNotice] = useState(true)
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

  const load = async () => {
    setLoading(true)
    try {
      const [pRes, sRes] = await Promise.all([
        api('/api/v1/sources/providers'),
        api('/api/v1/sources'),
      ])
      const items = sRes.items || []
      setProviders(pRes.providers || [])
      setSources(items)
      onSourcesLoaded?.(items)
    } catch (e: any) {
      notify(e.message || (zh ? '加载数据源失败' : 'Failed to load sources'), 'error')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    load()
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
    setSelectedProvider(p)
    setName(p.display_name)
    setTestResult(null)
    const defCfg: Record<string, any> = {}
    const defSec: Record<string, string> = {}
    for (const f of p.fields || []) {
      if (f.secret) defSec[f.key] = ''
      else if (f.default !== undefined) defCfg[f.key] = f.default
    }
    setCfgValues(defCfg)
    setSecValues(defSec)
  }

  const openEdit = (src: any) => {
    const p = providers.find((x) => x.provider === src.provider)
    if (!p) {
      notify(
        zh ? `未找到平台定义：${src.provider}` : `Provider definition not found: ${src.provider}`,
        'warning'
      )
      return
    }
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
          zh ? `连接正常 (${res.latency_ms ?? '-'}ms)` : `Connection OK (${res.latency_ms ?? '-'}ms)`,
          'success'
        )
      } else {
        notify(res.error || (zh ? '连通性测试未通过' : 'Connection test failed'), 'error')
      }
    } catch (e: any) {
      setTestResult({ ok: false, error: e.message })
      notify(e.message || (zh ? '测试请求失败' : 'Test request failed'), 'error')
    } finally {
      setTesting(false)
    }
  }

  const testCard = async (src: any) => {
    setTestingCardId(src.id)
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
        tested_at: new Date().toLocaleTimeString(),
      }
      setCardTestResults((prev) => ({ ...prev, [src.id]: state }))
      if (res.ok) {
        notify(
          zh
            ? `「${src.name}」连通性正常 · ${res.latency_ms ?? '-'}ms${res.summary ? ` · ${res.summary}` : ''}`
            : `${src.name} connected (${res.latency_ms ?? '-'}ms)`,
          'success'
        )
      } else {
        notify(
          zh
            ? `「${src.name}」测试失败：${res.error || '未知错误'}`
            : `${src.name} failed: ${res.error || 'Unknown error'}`,
          'error'
        )
      }
    } catch (e: any) {
      const state: InlineTestState = {
        ok: false,
        error: e.message,
        tested_at: new Date().toLocaleTimeString(),
      }
      setCardTestResults((prev) => ({ ...prev, [src.id]: state }))
      notify(e.message || (zh ? '测试失败' : 'Test failed'), 'error')
    } finally {
      setTestingCardId(null)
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
        notify(zh ? `已更新「${name}」，配置已加密落盘` : `Updated ${name}`, 'success')
      } else {
        await api('/api/v1/sources', { method: 'POST', body: JSON.stringify(payload) })
        notify(zh ? `已接入「${name}」` : `Connected ${name}`, 'success')
      }
      setWizardOpen(false)
      await load()
      onChanged()
    } catch (err: any) {
      notify(err.message || (zh ? '保存失败' : 'Save failed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  const syncOne = async (src: any) => {
    setSyncingId(src.id)
    try {
      await api(`/api/v1/sources/${src.id}/sync`, { method: 'POST' })
      notify(zh ? `「${src.name}」同步完成` : `Synced ${src.name}`, 'success')
    } catch (e: any) {
      notify(
        e.message || (zh ? `「${src.name}」同步失败` : `Sync failed for ${src.name}`),
        'error'
      )
    } finally {
      setSyncingId(null)
      await load()
      onChanged()
    }
  }

  const toggleEnabled = async (src: any, nextEnabled: boolean) => {
    try {
      await api(`/api/v1/sources/${src.id}`, {
        method: 'PUT',
        body: JSON.stringify({ enabled: nextEnabled }),
      })
      notify(
        zh
          ? `「${src.name}」已${nextEnabled ? '启用' : '暂停同步'}`
          : `${src.name} ${nextEnabled ? 'enabled' : 'disabled'}`,
        nextEnabled ? 'success' : 'info'
      )
      await load()
    } catch (e: any) {
      notify(e.message || (zh ? '切换状态失败' : 'Failed to toggle source'), 'error')
    }
  }

  const confirmDelete = async () => {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      await api(`/api/v1/sources/${deleteTarget.id}`, { method: 'DELETE' })
      notify(zh ? `已移除「${deleteTarget.name}」及其快照` : `Deleted ${deleteTarget.name}`, 'success')
      setDeleteTarget(null)
      await load()
      onChanged()
    } catch (e: any) {
      notify(e.message || (zh ? '删除失败' : 'Delete failed'), 'error')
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
    { key: 'cloud' as const, label: zh ? '公有云' : 'Cloud', count: cloudProviders.length, icon: Cloud },
    { key: 'vps_panel' as const, label: zh ? 'VPS 面板' : 'VPS Panels', count: panelProviders.length, icon: Server },
    { key: 'edge' as const, label: zh ? '域名注册商' : 'Registrars & RDAP', count: edgeProviders.length, icon: Globe },
    { key: 'ai' as const, label: zh ? '模型厂商' : 'Model Providers', count: aiProviders.length, icon: Cpu },
  ]

  const providerBadgeColor = (provider: string) => {
    const p = providers.find((x) => x.provider === provider)
    if (p?.category === 'ai') return 'violet' as const
    if (p?.category === 'vps_panel') return 'success' as const
    if (p?.category === 'registrar' || p?.category === 'rdap') {
      return 'warning' as const
    }
    return 'info' as const
  }

  const enabledCount = sources.filter((s) => !!s.enabled).length
  const getSourceGroup = (src: any): 'cloud' | 'vps_panel' | 'edge' | 'ai' => {
    const cat = providers.find((x) => x.provider === src.provider)?.category
    if (cat === 'ai') return 'ai'
    if (cat === 'vps_panel') return 'vps_panel'
    if (cat === 'registrar' || cat === 'rdap') return 'edge'
    return 'cloud'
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
    { key: 'all' as const, label: zh ? '全部' : 'All', count: srcCounts.all },
    { key: 'cloud' as const, label: zh ? '公有云' : 'Cloud', count: srcCounts.cloud },
    { key: 'vps_panel' as const, label: zh ? 'VPS 面板' : 'VPS Panels', count: srcCounts.vps_panel },
    { key: 'edge' as const, label: zh ? '域名注册商' : 'Registrars & RDAP', count: srcCounts.edge },
    { key: 'ai' as const, label: zh ? '模型厂商' : 'Model Providers', count: srcCounts.ai },
  ]

  return (
    <>
      <SectionCard
        icon={Cloud}
        title={zh ? '云账号与数据源' : 'Data Sources'}
        subtitle={
          zh
            ? `已接入 ${sources.length} 个数据源 · 已启用 ${enabledCount} 个`
            : `${sources.length} connected · ${enabledCount} enabled`
        }
        action={
          <button
            type="button"
            onClick={openWizardNew}
            className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
          >
            <Plus className="w-3.5 h-3.5" />
            <span>{zh ? '接入云厂 / 数据源' : 'Connect Source'}</span>
          </button>
        }
        bodyClassName="space-y-4 text-xs"
      >
        {showVaultNotice && (
          <FluentInfoBar
            intent="info"
            title={zh ? 'AES-256-GCM 凭据保险箱' : 'AES-256-GCM Encrypted Credential Vault'}
            message={
              zh
                ? '所有 API Key / Secret 均在服务端以 AES-256-GCM 加密落盘，接口永不回传明文，仅展示脱敏尾号。'
                : 'All API keys and secrets are AES-256-GCM encrypted at rest; APIs never return plaintext and only display masked tails.'
            }
            onDismiss={() => setShowVaultNotice(false)}
          />
        )}

        {!loading && sources.length > 0 && (
          <SegmentedControl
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
            title={zh ? '尚未接入任何云账号或数据源' : 'No data sources connected yet'}
            description={
              zh
                ? '支持 AWS、GCP、阿里云、腾讯云、华为云、Azure、Cloudflare、Spaceship、Dynadot、RDAP、OpenRouter、DeepSeek 等，一键开启自动定时同步。'
                : 'Connect AWS, GCP, Aliyun, Tencent, Huawei, Azure, Cloudflare, Spaceship, Dynadot, RDAP, OpenRouter, DeepSeek, and more.'
            }
            action={
              <button type="button" onClick={openWizardNew} className="btn-primary text-xs">
                <Plus className="w-4 h-4" /> {t('connectSource')}
              </button>
            }
          />
        ) : visibleSources.length === 0 ? (
          <EmptyState
            icon={PlugZap}
            title={zh ? '当前分类下暂无数据源' : 'No data sources in this category'}
            description={
              zh
                ? '切换分类查看其他已接入账号，或立即接入新平台。'
                : 'Switch category or connect a new provider.'
            }
            action={
              <button type="button" onClick={() => setSrcCatFilter('all')} className="btn-secondary text-xs">
                {zh ? '查看全部' : 'Show All'}
              </button>
            }
          />
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
            {visibleSources.map((src) => {
              const isErr = src.last_status === 'error'
              const isOk = src.last_status === 'ok'
              const maskedList = Object.entries(src.masked_secrets || {})
              const inlineTest = cardTestResults[src.id]
              return (
                <div
                  key={src.id}
                  className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/30 p-4 h-full flex flex-col gap-3 transition-shadow hover:shadow-sm"
                >
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0 space-y-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-semibold text-sm truncate">{src.name}</span>
                        <FluentBadge
                          appearance="tint"
                          color={providerBadgeColor(src.provider)}
                          className="uppercase tracking-wide text-[10px]"
                        >
                          {src.provider}
                        </FluentBadge>
                      </div>
                      <div className="flex flex-wrap items-center gap-2 text-xs text-[var(--text-muted)] tabular-nums">
                        {isOk && (
                          <FluentBadge appearance="tint" color="success">
                            <span className="inline-flex items-center gap-1">
                              <CheckCircle2 className="w-3 h-3" /> {zh ? '同步正常' : 'OK'}
                            </span>
                          </FluentBadge>
                        )}
                        {isErr && (
                          <FluentBadge appearance="tint" color="danger">
                            <span className="inline-flex items-center gap-1">
                              <XCircle className="w-3 h-3" />{' '}
                              {zh
                                ? `异常 (${src.consecutive_failures})`
                                : `Error (${src.consecutive_failures})`}
                            </span>
                          </FluentBadge>
                        )}
                        {!isOk && !isErr && (
                          <FluentBadge appearance="tint" color="neutral">
                            <span className="inline-flex items-center gap-1">
                              <Clock className="w-3 h-3" /> {zh ? '待同步' : 'Pending'}
                            </span>
                          </FluentBadge>
                        )}
                        <span className="text-[11px]">
                          ·{' '}
                          {zh
                            ? `每 ${src.sync_interval_minutes} 分钟`
                            : `every ${src.sync_interval_minutes}m`}
                        </span>
                        {src.last_sync_at && (
                          <span className="text-[11px]">· {fmtDateTime(src.last_sync_at)}</span>
                        )}
                      </div>
                    </div>
                    <div className="shrink-0 pt-0.5">
                      <FluentToggle
                        id={`src-en-${src.id}`}
                        checked={!!src.enabled}
                        onChange={(checked) => toggleEnabled(src, checked)}
                      />
                    </div>
                  </div>

                  {maskedList.length > 0 && (
                    <div className="flex flex-wrap gap-1.5">
                      {maskedList.map(([k, v]) => (
                        <span
                          key={k}
                          className="inline-flex items-center gap-1 text-[10px] font-mono px-2 py-0.5 rounded-md bg-[var(--surface-solid)] text-[var(--text-muted)] border border-[var(--border)]"
                        >
                          <ShieldCheck className="w-3 h-3 text-emerald-500/80 shrink-0" />
                          <span>
                            {k}: {String(v)}
                          </span>
                        </span>
                      ))}
                    </div>
                  )}

                  {inlineTest && (
                    <FluentInfoBar
                      intent={inlineTest.ok ? 'success' : 'error'}
                      title={
                        inlineTest.ok
                          ? zh
                            ? `连通性正常${inlineTest.latency_ms !== undefined ? ` · ${inlineTest.latency_ms} ms` : ''}`
                            : `Connected${inlineTest.latency_ms !== undefined ? ` · ${inlineTest.latency_ms} ms` : ''}`
                          : zh
                            ? `测试未通过 · ${inlineTest.tested_at}`
                            : `Test failed · ${inlineTest.tested_at}`
                      }
                      message={
                        inlineTest.ok ? (
                          <div className="space-y-1.5 break-all">
                            <div>
                              {inlineTest.summary ||
                                (zh ? '鉴权与接口响应均正常' : 'Credentials verified')}
                            </div>
                            {buildPreviewHighlights(inlineTest.preview, zh).length > 0 && (
                              <div className="flex flex-wrap gap-1">
                                {buildPreviewHighlights(inlineTest.preview, zh).map((h, idx) => (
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

                  {src.last_error && (
                    <div>
                      <button
                        type="button"
                        onClick={() => setExpandedErr(expandedErr === src.id ? null : src.id)}
                        className="text-[11px] text-amber-600 dark:text-amber-400 inline-flex items-center gap-1 cursor-pointer hover:underline"
                      >
                        <span>{zh ? '查看最近同步错误详情' : 'View last sync error'}</span>
                        {expandedErr === src.id ? (
                          <ChevronUp className="w-3 h-3" />
                        ) : (
                          <ChevronDown className="w-3 h-3" />
                        )}
                      </button>
                      {expandedErr === src.id && (
                        <div className="mt-1.5 text-[11px] font-mono bg-red-500/10 border border-red-500/20 text-red-600 dark:text-red-300 rounded-lg p-2.5 break-all">
                          {src.last_error}
                        </div>
                      )}
                    </div>
                  )}

                  <div className="mt-auto flex flex-wrap items-center justify-end gap-1.5 pt-2.5 border-t border-[var(--border)]">
                    <button
                      type="button"
                      onClick={() => testCard(src)}
                      disabled={testingCardId === src.id}
                      className="btn-secondary !h-8 !min-h-0 !py-0 !px-2.5 text-xs"
                    >
                      <Zap
                        className={`w-3 h-3 ${testingCardId === src.id ? 'animate-pulse text-amber-500' : ''}`}
                      />
                      <span>{testingCardId === src.id ? t('testing') : t('testConn')}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => syncOne(src)}
                      disabled={syncingId === src.id}
                      className="btn-secondary !h-8 !min-h-0 !py-0 !px-2.5 text-xs"
                    >
                      <RefreshCw
                        className={`w-3 h-3 ${syncingId === src.id ? 'animate-spin' : ''}`}
                      />
                      <span>{t('manualSync')}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => openEdit(src)}
                      className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center"
                      title={t('edit')}
                    >
                      <Pencil className="w-3.5 h-3.5" />
                    </button>
                    <button
                      type="button"
                      onClick={() => setDeleteTarget(src)}
                      className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center text-red-500 hover:!bg-red-500/10"
                      title={t('delete')}
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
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
        onClose={() => setWizardOpen(false)}
        title={
          editingSource
            ? `${t('edit')} · ${selectedProvider?.display_name || ''}`
            : t('connectSource')
        }
        subtitle={
          !selectedProvider
            ? zh
              ? '选择要接入的公有云 / VPS 面板 / 域名注册商 / 模型厂商，密钥将自动加密保存'
              : 'Pick a cloud, VPS panel, registrar/RDAP, or model provider to connect'
            : zh
              ? `平台：${selectedProvider.display_name} · 修改密钥留空将保留原加密值`
              : `Provider: ${selectedProvider.display_name}`
        }
        maxWidth={selectedProvider ? 'max-w-2xl' : 'max-w-3xl'}
        footer={
          selectedProvider ? (
            <div className="flex w-full flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                {!editingSource && (
                  <button
                    type="button"
                    onClick={() => setSelectedProvider(null)}
                    className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
                  >
                    {zh ? '上一步' : 'Back'}
                  </button>
                )}
                <button
                  type="button"
                  onClick={runTest}
                  disabled={testing}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
                >
                  <Zap
                    className={`w-3.5 h-3.5 ${testing ? 'animate-pulse text-amber-500' : ''}`}
                  />
                  {testing ? t('testing') : t('testConn')}
                </button>
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setWizardOpen(false)}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
                >
                  {t('cancel')}
                </button>
                <button
                  type="submit"
                  form="source-wizard-form"
                  disabled={saving}
                  className="btn-primary !h-9 !min-h-0 !py-0 px-4 text-xs"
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
              { key: 'pick', label: zh ? '选择平台' : 'Choose Provider' },
              { key: 'creds', label: zh ? '填写凭据并测试' : 'Configure & Test' },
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
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              {filteredProviders.map((p) => (
                <button
                  key={p.provider}
                  type="button"
                  onClick={() => pickProvider(p)}
                  className="text-left h-full flex flex-col justify-between border border-[var(--border)] rounded-xl p-3.5 bg-[var(--surface-2)]/40 hover:border-[var(--accent)] hover:bg-[var(--accent-soft)]/30 transition-all cursor-pointer group"
                >
                  <div className="flex items-center justify-between gap-2 w-full">
                    <div className="font-semibold text-sm group-hover:text-[var(--accent)] transition-colors">
                      {p.display_name}
                    </div>
                    <FluentBadge
                      appearance="outline"
                      color={
                        p.category === 'ai'
                          ? 'violet'
                          : p.category === 'vps_panel'
                            ? 'success'
                            : p.category === 'cloud'
                              ? 'info'
                              : 'warning'
                      }
                      className="uppercase text-[9px] shrink-0"
                    >
                      {p.provider}
                    </FluentBadge>
                  </div>
                  <div className="text-xs text-[var(--text-muted)] mt-1.5 leading-relaxed">
                    {zh ? p.description_zh : p.description}
                  </div>
                </button>
              ))}
            </div>
          </div>
        ) : (
          <SourceWizardForm
            zh={zh}
            provider={selectedProvider}
            editingSource={editingSource}
            name={name}
            onNameChange={setName}
            intervalMin={intervalMin}
            onIntervalChange={setIntervalMin}
            enabled={enabled}
            onEnabledChange={setEnabled}
            cfgValues={cfgValues}
            onCfgChange={setCfgValues}
            secValues={secValues}
            onSecChange={setSecValues}
            testResult={testResult}
            onSubmit={saveSource}
            previewHighlights={testResult?.ok ? buildPreviewHighlights(testResult.preview, zh) : []}
          />
        )}
      </Modal>

      <ConfirmDialog
        open={!!deleteTarget}
        title={zh ? '删除数据源' : 'Delete Data Source'}
        message={
          zh
            ? `确认删除「${deleteTarget?.name || ''}」及其关联的历史同步快照吗？此操作无法撤销。`
            : `Delete "${deleteTarget?.name || ''}" and its synced snapshots? This cannot be undone.`
        }
        confirmLabel={zh ? '确认删除' : 'Delete'}
        cancelLabel={t('cancel')}
        danger
        busy={deleting}
        onConfirm={confirmDelete}
        onCancel={() => setDeleteTarget(null)}
      />
    </>
  )
}
