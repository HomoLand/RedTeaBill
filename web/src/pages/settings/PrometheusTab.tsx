import React, { useEffect, useRef, useState } from 'react'
import { Database, Sparkles, Loader2, ChevronDown, ChevronUp } from 'lucide-react'
import { FluentToggle, FluentSelect, FluentInfoBar, FluentBadge } from '../../components/FluentUI'
import { SectionCard, FormField, SegmentedControl } from '../../components/PagePrimitives'
import { AIStreamStatus } from '../../components/AIStreamStatus'
import { api, apiStream, fmtMoney, isAbortError } from '../../lib/api'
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

interface PromQLAssistItem {
  goal: string
  expr: string
  explanation?: string
  matched_metrics?: string[]
  notes?: string
}

interface PromQLAssistResult {
  summary?: string
  items: PromQLAssistItem[]
  model?: string
}

interface PromQueryTestResult {
  ok: boolean
  goal?: string
  latency_ms?: number
  has_sample?: boolean
  raw_value?: number
  unit?: string
  sample_kwh?: number
  estimated_cost?: number
  currency?: string
  sample_gb?: number
  sample_pct?: number
  sample_cores?: number
  tested_node?: string
  tested_window?: string
  rendered_expr?: string
  error?: string
}

function formatBytesValue(bytes: number): string {
  if (!Number.isFinite(bytes)) return '—'
  const abs = Math.abs(bytes)
  if (abs === 0) return '0 B'
  const sign = bytes < 0 ? '-' : ''
  if (abs >= 1024 * 1024 * 1024) return `${sign}${(abs / (1024 * 1024 * 1024)).toFixed(2)} GB`
  if (abs >= 1024 * 1024) return `${sign}${(abs / (1024 * 1024)).toFixed(2)} MB`
  if (abs >= 1024) return `${sign}${(abs / 1024).toFixed(2)} KB`
  return `${sign}${abs.toFixed(0)} B`
}

interface PrometheusTabProps {
  lang: Lang
  cur: string
  prom: PrometheusSettings
  setProm: React.Dispatch<React.SetStateAction<PrometheusSettings>>
  powerCfg: PowerSourceSettings
  setPowerCfg: React.Dispatch<React.SetStateAction<PowerSourceSettings>>
  trafficCfg: TrafficSourceSettings
  setTrafficCfg: React.Dispatch<React.SetStateAction<TrafficSourceSettings>>
  aiPromqlEnabled?: boolean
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
  aiPromqlEnabled,
  onChanged,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [promTest, setPromTest] = useState<any>(null)
  const [testingProm, setTestingProm] = useState(false)
  const [promqlTab, setPromqlTab] = useState<'power' | 'traffic' | 'node'>('power')
  const [capacityOpen, setCapacityOpen] = useState(false)
  const [testingGoal, setTestingGoal] = useState<Record<string, boolean>>({})
  const [goalTestRes, setGoalTestRes] = useState<Record<string, PromQueryTestResult | null>>({})
  const [knownNodes, setKnownNodes] = useState<{ node: string; name: string }[]>([])
  const [testNode, setTestNode] = useState('')
  const [testWindow, setTestWindow] = useState<'24h' | '7d' | '30d'>('30d')
  const [saving, setSaving] = useState(false)
  const [aiOpen, setAiOpen] = useState(false)
  const [aiDesc, setAiDesc] = useState('')
  const [aiBusy, setAiBusy] = useState(false)
  const [aiResult, setAiResult] = useState<PromQLAssistResult | null>(null)
  const [streamResult, setStreamResult] = useState<{ summary: string; items: PromQLAssistItem[] } | null>(null)
  const [aiStream, setAiStream] = useState<{
    stage: string
    stageLabel: string
    thought: string
    chars: number
    startedAt: number
  } | null>(null)
  const aiAbortRef = useRef<AbortController | null>(null)
  const aiReqIdRef = useRef(0)
  const goalReqIdRef = useRef<Record<string, number>>({})
  const promTestReqIdRef = useRef(0)

  useEffect(() => {
    return () => {
      aiReqIdRef.current += 1
      aiAbortRef.current?.abort()
      aiAbortRef.current = null
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    api<any[]>('/api/v1/subscriptions')
      .then((subs) => {
        if (cancelled || !Array.isArray(subs)) return
        const seen = new Set<string>()
        const list: { node: string; name: string }[] = []
        for (const s of subs) {
          if (s?.status !== 'active') continue
          const cat = String(s?.category || '').toLowerCase()
          if (cat !== 'vps' && cat !== 'cloud_fixed' && cat !== 'hardware') continue
          const node = String(s?.prometheus_node || s?.linked_entity || '').trim()
          if (!node || seen.has(node)) continue
          seen.add(node)
          list.push({ node, name: String(s?.name || node) })
        }
        setKnownNodes(list)
        if (list.length > 0) {
          setTestNode((prev) => prev || list[0].node)
        }
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [])

  const switchPromqlTab = (tab: 'power' | 'traffic' | 'node') => {
    setPromqlTab(tab)
  }

  const tabForGoal = (goal: string): 'power' | 'traffic' | 'node' => {
    if (goal === 'vps_tx' || goal === 'vps_rx') return 'traffic'
    if (
      goal === 'node_cpu' ||
      goal === 'node_mem' ||
      goal === 'node_disk' ||
      goal === 'node_cpu_cores' ||
      goal === 'node_mem_total' ||
      goal === 'node_disk_total'
    )
      return 'node'
    return 'power'
  }

  const aiGoalLabel = (goal: string): string => {
    switch (goal) {
      case 'power_ytd':
        return t('settings.prom.aiGoalPowerYtd')
      case 'vps_tx':
        return t('settings.prom.aiGoalVpsTx')
      case 'vps_rx':
        return t('settings.prom.aiGoalVpsRx')
      case 'node_cpu':
        return t('settings.prom.aiGoalNodeCpu')
      case 'node_mem':
        return t('settings.prom.aiGoalNodeMem')
      case 'node_disk':
        return t('settings.prom.aiGoalNodeDisk')
      case 'node_cpu_cores':
        return t('settings.prom.aiGoalNodeCpuCores')
      case 'node_mem_total':
        return t('settings.prom.aiGoalNodeMemTotal')
      case 'node_disk_total':
        return t('settings.prom.aiGoalNodeDiskTotal')
      default:
        return t('settings.prom.aiGoalPower30d')
    }
  }

  const clearGoalTest = (goal: string) => {
    goalReqIdRef.current[goal] = (goalReqIdRef.current[goal] || 0) + 1
    setTestingGoal((prev) => (prev[goal] ? { ...prev, [goal]: false } : prev))
    setGoalTestRes((prev) => (prev[goal] ? { ...prev, [goal]: null } : prev))
  }

  const getExprForGoal = (goal: string): string => {
    switch (goal) {
      case 'power_30d':
        return powerCfg.promql_expr || ''
      case 'power_ytd':
        return powerCfg.ytd_promql_expr || ''
      case 'vps_tx':
        return trafficCfg.vps_tx_expr || ''
      case 'vps_rx':
        return trafficCfg.vps_rx_expr || ''
      case 'node_cpu':
        return prom.node_cpu_expr || ''
      case 'node_mem':
        return prom.node_mem_expr || ''
      case 'node_disk':
        return prom.node_disk_expr || ''
      case 'node_cpu_cores':
        return prom.node_cpu_cores_expr || ''
      case 'node_mem_total':
        return prom.node_mem_total_expr || ''
      case 'node_disk_total':
        return prom.node_disk_total_expr || ''
      default:
        return ''
    }
  }

  const applyExprOnly = (goal: string, expr: string) => {
    switch (goal) {
      case 'power_30d':
        setPowerCfg((prev) => ({ ...prev, promql_expr: expr }))
        break
      case 'power_ytd':
        setPowerCfg((prev) => ({ ...prev, ytd_promql_expr: expr }))
        break
      case 'vps_tx':
        setTrafficCfg((prev) => ({ ...prev, vps_tx_expr: expr }))
        break
      case 'vps_rx':
        setTrafficCfg((prev) => ({ ...prev, vps_rx_expr: expr }))
        break
      case 'node_cpu':
        setProm((prev) => ({ ...prev, node_cpu_expr: expr }))
        break
      case 'node_mem':
        setProm((prev) => ({ ...prev, node_mem_expr: expr }))
        break
      case 'node_disk':
        setProm((prev) => ({ ...prev, node_disk_expr: expr }))
        break
      case 'node_cpu_cores':
        setProm((prev) => ({ ...prev, node_cpu_cores_expr: expr }))
        setCapacityOpen(true)
        break
      case 'node_mem_total':
        setProm((prev) => ({ ...prev, node_mem_total_expr: expr }))
        setCapacityOpen(true)
        break
      case 'node_disk_total':
        setProm((prev) => ({ ...prev, node_disk_total_expr: expr }))
        setCapacityOpen(true)
        break
    }
    clearGoalTest(goal)
  }

  const applyExprForGoal = (goal: string, expr: string) => {
    applyExprOnly(goal, expr)
    setPromqlTab(tabForGoal(goal))
  }

  const applyAllExprs = (items: PromQLAssistItem[]) => {
    if (items.length === 0) return
    items.forEach((it) => applyExprOnly(it.goal, it.expr))
    if (!items.some((it) => tabForGoal(it.goal) === promqlTab)) {
      setPromqlTab(tabForGoal(items[0].goal))
    }
    notify(t('settings.prom.aiAppliedAllToast', { count: items.length }), 'success')
  }

  const currentTabError = (): string => {
    const goals =
      promqlTab === 'power'
        ? ['power_30d', 'power_ytd']
        : promqlTab === 'traffic'
          ? ['vps_tx', 'vps_rx']
          : ['node_cpu', 'node_mem', 'node_disk', 'node_cpu_cores', 'node_mem_total', 'node_disk_total']
    for (const g of goals) {
      const r = goalTestRes[g]
      if (r && !r.ok && r.error) return r.error
    }
    return ''
  }

  const runPromQLAssist = async (e?: React.FormEvent) => {
    e?.preventDefault()
    if (aiBusy) return
    const reqId = ++aiReqIdRef.current
    const controller = new AbortController()
    aiAbortRef.current = controller
    const startedAt = Date.now()
    let thoughtAcc = ''
    let summaryAcc = ''
    setAiBusy(true)
    setAiResult(null)
    setStreamResult(null)
    setAiStream({
      stage: 'thinking',
      stageLabel: t('common.aiStream.stage.thinking'),
      thought: '',
      chars: 0,
      startedAt,
    })
    try {
      const res = await apiStream<PromQLAssistResult>(
        '/api/v1/llm/promql-assist',
        {
          method: 'POST',
          body: JSON.stringify({
            goal: 'auto',
            context_tab: promqlTab,
            description: aiDesc,
            current_exprs: {
              power_30d: powerCfg.promql_expr || '',
              power_ytd: powerCfg.ytd_promql_expr || '',
              vps_tx: trafficCfg.vps_tx_expr || '',
              vps_rx: trafficCfg.vps_rx_expr || '',
              node_cpu: prom.node_cpu_expr || '',
              node_mem: prom.node_mem_expr || '',
              node_disk: prom.node_disk_expr || '',
              node_cpu_cores: prom.node_cpu_cores_expr || '',
              node_mem_total: prom.node_mem_total_expr || '',
              node_disk_total: prom.node_disk_total_expr || '',
            },
            last_error: currentTabError(),
            lang,
          }),
          signal: controller.signal,
        },
        {
          onStage: (stage, label) => {
            if (reqId !== aiReqIdRef.current || aiAbortRef.current !== controller) return
            setAiStream((prev) => (prev ? { ...prev, stage, stageLabel: label } : prev))
          },
          onThought: (delta) => {
            if (reqId !== aiReqIdRef.current || aiAbortRef.current !== controller) return
            thoughtAcc += delta
            setAiStream((prev) => (prev ? { ...prev, thought: thoughtAcc } : prev))
          },
          onAnswerDelta: (delta) => {
            if (reqId !== aiReqIdRef.current || aiAbortRef.current !== controller) return
            summaryAcc += delta
            setStreamResult((prev) => ({ summary: summaryAcc, items: prev?.items || [] }))
          },
          onPartial: (field, value, append) => {
            if (reqId !== aiReqIdRef.current || aiAbortRef.current !== controller) return
            if (
              field === 'items' &&
              append &&
              value &&
              typeof value === 'object' &&
              !Array.isArray(value)
            ) {
              const raw = value as Record<string, unknown>
              const goal = typeof raw.goal === 'string' ? raw.goal.trim() : ''
              const expr = typeof raw.expr === 'string' ? raw.expr.trim() : ''
              if (!goal || !expr) return
              const safeItem: PromQLAssistItem = {
                goal,
                expr,
                explanation: typeof raw.explanation === 'string' ? raw.explanation : undefined,
                notes: typeof raw.notes === 'string' ? raw.notes : undefined,
                matched_metrics: Array.isArray(raw.matched_metrics)
                  ? raw.matched_metrics
                      .filter((m): m is string => typeof m === 'string' && m.trim().length > 0)
                      .slice(0, 8)
                  : undefined,
              }
              setStreamResult((prev) => {
                const cur = prev?.items || []
                if (cur.length >= 10) return prev
                return { summary: prev?.summary || summaryAcc, items: [...cur, safeItem] }
              })
            }
          },
          onProgress: (chars) => {
            if (reqId !== aiReqIdRef.current || aiAbortRef.current !== controller) return
            setAiStream((prev) => (prev ? { ...prev, chars } : prev))
          },
        }
      )
      if (reqId !== aiReqIdRef.current || aiAbortRef.current !== controller) return
      setAiResult(res)
    } catch (e: any) {
      if (reqId !== aiReqIdRef.current || aiAbortRef.current !== controller || isAbortError(e)) return
      notify(e.message || t('settings.prom.aiFailed'), 'error')
    } finally {
      if (reqId === aiReqIdRef.current && aiAbortRef.current === controller) {
        aiAbortRef.current = null
        setAiStream(null)
        setStreamResult(null)
        setAiBusy(false)
      }
    }
  }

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
    if (testingProm) return
    const reqId = ++promTestReqIdRef.current
    setTestingProm(true)
    setPromTest(null)
    try {
      const res = await api('/api/v1/settings/prometheus/test', {
        method: 'POST',
        body: JSON.stringify(prom),
      })
      if (promTestReqIdRef.current !== reqId) return
      setPromTest(res)
      notify(
        res.ok
          ? t('settings.prom.testOkToast', { ms: res.latency_ms })
          : res.error || t('settings.prom.testFailed'),
        res.ok ? 'success' : 'error'
      )
    } catch (e: any) {
      if (promTestReqIdRef.current !== reqId) return
      setPromTest({ ok: false, error: e.message })
      notify(e.message || t('settings.prom.testReqFailed'), 'error')
    } finally {
      if (promTestReqIdRef.current === reqId) {
        setTestingProm(false)
      }
    }
  }

  const formatGoalSample = (goal: string, res: PromQueryTestResult): string => {
    if (goal === 'power_30d') {
      return t('settings.power.testOkMsg', {
        kwh: Number(res.sample_kwh ?? res.raw_value ?? 0).toFixed(2),
        cost: fmtMoney(res.estimated_cost || 0, res.currency || cur, lang),
      })
    }
    if (goal === 'power_ytd') {
      return t('settings.prom.queryOkKwh', {
        kwh: Number(res.sample_kwh ?? res.raw_value ?? 0).toFixed(2),
      })
    }
    if (goal === 'vps_tx' || goal === 'vps_rx') {
      const valStr = formatBytesValue(Number(res.raw_value || 0))
      const win = res.tested_window || testWindow
      return res.tested_node
        ? t('settings.prom.queryOkTraffic', { value: valStr, node: res.tested_node, window: win })
        : t('settings.prom.queryOkTrafficNoNode', { value: valStr, window: win })
    }
    if (goal === 'node_cpu_cores') {
      const c = Number(res.sample_cores ?? res.raw_value ?? 0)
      const coresStr = Number.isFinite(c) ? (Number.isInteger(c) ? String(c) : c.toFixed(1)) : '—'
      return res.tested_node
        ? t('settings.prom.queryOkCores', { cores: coresStr, node: res.tested_node })
        : t('settings.prom.queryOkCoresNoNode', { cores: coresStr })
    }
    if (goal === 'node_mem_total' || goal === 'node_disk_total') {
      const gb = Number(res.sample_gb ?? res.raw_value ?? 0)
      const value = Number.isFinite(gb)
        ? gb >= 1024
          ? `${(gb / 1024).toFixed(2)} TB`
          : `${gb.toFixed(1)} GB`
        : '—'
      return res.tested_node
        ? t('settings.prom.queryOkCapGb', { value, node: res.tested_node })
        : t('settings.prom.queryOkCapGbNoNode', { value })
    }
    const pct = Number(res.sample_pct ?? res.raw_value ?? 0).toFixed(2)
    return res.tested_node
      ? t('settings.prom.queryOkPct', { pct, node: res.tested_node })
      : t('settings.prom.queryOkPctNoNode', { pct })
  }

  const testPromQLGoal = async (goal: string, overrideExpr?: string) => {
    if (testingGoal[goal] && overrideExpr === undefined) return
    const reqId = (goalReqIdRef.current[goal] = (goalReqIdRef.current[goal] || 0) + 1)
    setTestingGoal((prev) => ({ ...prev, [goal]: true }))
    setGoalTestRes((prev) => ({ ...prev, [goal]: null }))
    try {
      const expr = overrideExpr ?? getExprForGoal(goal)
      const res = await api<PromQueryTestResult>('/api/v1/settings/prometheus/query-test', {
        method: 'POST',
        body: JSON.stringify({
          goal,
          expr,
          node: testNode.trim() || undefined,
          window: goal === 'vps_tx' || goal === 'vps_rx' ? testWindow : undefined,
          prometheus: prom.url.trim() ? prom : undefined,
        }),
      })
      if (goalReqIdRef.current[goal] !== reqId) return
      setGoalTestRes((prev) => ({ ...prev, [goal]: res }))
      if (res.ok && res.has_sample === false) {
        notify(
          t('settings.power.testNoSamplesToast', { ms: res.latency_ms ?? 0 }),
          'warning'
        )
      } else if (res.ok) {
        notify(
          t('settings.prom.querySampleOkToast', { value: formatGoalSample(goal, res) }),
          'success'
        )
      } else {
        notify(res.error || t('settings.prom.queryFailed'), 'error')
      }
    } catch (e: any) {
      if (goalReqIdRef.current[goal] !== reqId) return
      setGoalTestRes((prev) => ({ ...prev, [goal]: { ok: false, goal, error: e.message } }))
      notify(e.message || t('settings.prom.queryFailed'), 'error')
    } finally {
      if (goalReqIdRef.current[goal] === reqId) {
        setTestingGoal((prev) => ({ ...prev, [goal]: false }))
      }
    }
  }

  const renderGoalTestResult = (goal: string) => {
    const res = goalTestRes[goal]
    if (!res) return null
    if (!res.ok) {
      return (
        <div className="mt-1.5 rounded-lg border border-red-500/25 bg-red-500/[0.06] px-2.5 py-1.5 text-[11px] text-red-600 dark:text-red-400 break-words">
          {res.error || t('settings.prom.queryFailed')}
        </div>
      )
    }
    if (res.has_sample === false) {
      return (
        <div className="mt-1.5 rounded-lg border border-amber-500/25 bg-amber-500/[0.06] px-2.5 py-1.5 text-[11px] text-amber-700 dark:text-amber-300 tabular-nums">
          {res.tested_node
            ? t('settings.prom.queryNoSamplesNode', {
                node: res.tested_node,
                ms: res.latency_ms ?? 0,
              })
            : t('settings.prom.queryNoSamples', { ms: res.latency_ms ?? 0 })}
        </div>
      )
    }
    const isNodePct = goal === 'node_cpu' || goal === 'node_mem' || goal === 'node_disk'
    const rawPct = Number(res.sample_pct ?? res.raw_value ?? 0)
    const outOfRange = isNodePct && (rawPct < 0 || rawPct > 100)
    return (
      <div className="mt-1.5 rounded-lg border border-emerald-500/25 bg-emerald-500/[0.06] px-2.5 py-1.5 flex flex-wrap items-center justify-between gap-2 text-[11px] tabular-nums">
        <div className="flex flex-wrap items-center gap-2 min-w-0">
          <span className="font-medium text-emerald-700 dark:text-emerald-300 break-words">
            {formatGoalSample(goal, res)}
          </span>
          {outOfRange && (
            <span className="text-amber-600 dark:text-amber-400 font-normal">
              {t('settings.prom.queryPctOutOfRange')}
            </span>
          )}
        </div>
        <span className="text-[10.5px] text-[var(--text-muted)] shrink-0">
          {res.latency_ms ?? 0} ms
        </span>
      </div>
    )
  }

  const renderNodeTestBar = (withWindow: boolean) => (
    <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-2.5 space-y-2">
      <div className="flex flex-col sm:flex-row sm:items-center gap-2">
        <span className="text-[11px] text-[var(--text-muted)] shrink-0">
          {t('settings.prom.testNodeLabel')}
        </span>
        <input
          type="text"
          className="input !h-8 !min-h-0 flex-1 font-mono text-[11px]"
          placeholder={t('settings.prom.testNodePlaceholder')}
          value={testNode}
          onChange={(e) => setTestNode(e.target.value)}
        />
        {withWindow && (
          <div className="flex items-center gap-1.5 shrink-0">
            <span className="text-[11px] text-[var(--text-muted)]">
              {t('settings.prom.testWindowLabel')}
            </span>
            <FluentSelect
              size="sm"
              className="!w-24"
              value={testWindow}
              onChange={(val) => setTestWindow(val as '24h' | '7d' | '30d')}
              options={[
                { value: '24h', label: '24h' },
                { value: '7d', label: '7d' },
                { value: '30d', label: '30d' },
              ]}
            />
          </div>
        )}
      </div>
      {knownNodes.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {knownNodes.slice(0, 5).map((item) => {
            const active = testNode.trim() === item.node
            return (
              <button
                key={item.node}
                type="button"
                title={item.name}
                onClick={() => setTestNode(item.node)}
                className={`h-6 px-2 rounded-md text-[10.5px] font-mono border transition-colors cursor-pointer ${
                  active
                    ? 'border-[var(--accent)]/60 bg-[var(--accent-soft)]/35 text-[var(--accent-text)]'
                    : 'border-[var(--border)] bg-[var(--surface)]/70 text-[var(--text-muted)] hover:text-[var(--text)]'
                }`}
              >
                {item.node}
              </button>
            )
          })}
        </div>
      )}
    </div>
  )

  return (
    <SectionCard
      icon={Database}
      title={t('settings.prom.title')}
      action={
        <FluentToggle
          id="prom-enabled"
          checked={!!prom.enabled}
          onChange={(checked) => setProm({ ...prom, enabled: checked })}
          label={prom.enabled ? t('enabled') : t('settings.prom.disabled')}
        />
      }
      bodyClassName="space-y-4 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 sm:gap-4">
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
      <div className="pt-3.5 border-t border-[var(--border)] space-y-3">
        <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2">
          <div className="flex items-center justify-between sm:justify-start gap-2 min-w-0">
            <span className="text-[12px] font-semibold text-[var(--text)] whitespace-nowrap">
              {t('settings.prom.promqlTitle')}
            </span>
            {aiPromqlEnabled && (
              <button
                type="button"
                onClick={() => setAiOpen((v) => !v)}
                className="btn-secondary !h-8 !min-h-0 !py-0 !px-2.5 text-xs inline-flex items-center gap-1 whitespace-nowrap shrink-0"
              >
                <Sparkles className="w-3.5 h-3.5 text-violet-500" />
                <span>{t('settings.prom.aiAssistBtn')}</span>
              </button>
            )}
          </div>
          <SegmentedControl
            size="sm"
            className="w-full !h-8 [&>button]:flex-1 [&>button]:justify-center sm:w-auto sm:[&>button]:flex-none"
            value={promqlTab}
            onChange={switchPromqlTab}
            items={[
              { value: 'power', label: t('settings.prom.tabPower') },
              { value: 'traffic', label: t('settings.prom.tabTraffic') },
              { value: 'node', label: t('settings.prom.tabNode') },
            ]}
          />
        </div>

        {aiPromqlEnabled && aiOpen && (
          <div className="rounded-lg border border-violet-500/25 bg-violet-500/[0.04] p-3 space-y-2.5">
            <form onSubmit={runPromQLAssist} className="flex flex-row items-center gap-2">
              <input
                type="text"
                className="input !h-8 !min-h-0 flex-1 min-w-0 text-xs"
                placeholder={t('settings.prom.aiPlaceholder')}
                value={aiDesc}
                onChange={(e) => setAiDesc(e.target.value)}
              />
              <button
                type="submit"
                disabled={aiBusy || (!aiDesc.trim() && !currentTabError())}
                className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0 inline-flex items-center justify-center gap-1 whitespace-nowrap"
              >
                {aiBusy ? (
                  <Loader2 className="w-3.5 h-3.5 animate-spin" />
                ) : (
                  <Sparkles className="w-3.5 h-3.5" />
                )}
                <span>{aiBusy ? t('settings.prom.aiGenerating') : t('settings.prom.aiGenerate')}</span>
              </button>
            </form>
            {aiBusy && aiStream && (
              <AIStreamStatus
                lang={lang}
                active
                compact
                variant="surface"
                stage={aiStream.stage}
                stageLabel={aiStream.stageLabel}
                thought={aiStream.thought}
                hasOutput={Boolean(streamResult && (streamResult.summary || streamResult.items.length > 0))}
                chars={aiStream.chars}
                startedAt={aiStream.startedAt}
                onCancel={() => aiAbortRef.current?.abort()}
              />
            )}
            {aiBusy && streamResult && (streamResult.summary || streamResult.items.length > 0) && (
              <div className="space-y-2">
                {streamResult.summary && (
                  <div className="text-[11px] text-[var(--text-secondary)] px-0.5">
                    {streamResult.summary}
                  </div>
                )}
                {streamResult.items.map((item, idx) => (
                  <div
                    key={`stream-${idx}-${item.goal}`}
                    className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/80 p-3 space-y-2"
                  >
                    <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                      <FluentBadge color="info" appearance="tint" className="!text-[10.5px]">
                        {aiGoalLabel(item.goal)}
                      </FluentBadge>
                      {Array.isArray(item.matched_metrics) &&
                        item.matched_metrics.map((m) => (
                          <FluentBadge key={m} color="violet" appearance="tint" className="!text-[10px] font-mono">
                            {m}
                          </FluentBadge>
                        ))}
                    </div>
                    <div className="font-mono text-[11px] bg-[var(--surface-2)]/70 rounded px-2.5 py-1.5 break-all">
                      {item.expr}
                    </div>
                    {item.explanation && (
                      <div className="text-[11px] text-[var(--text-secondary)]">
                        {item.explanation}
                      </div>
                    )}
                  </div>
                ))}
              </div>
            )}
            {aiResult && Array.isArray(aiResult.items) && aiResult.items.length > 0 && (
              <div className="space-y-2">
                {(aiResult.items.length > 1 || aiResult.summary) && (
                  <div className="flex flex-wrap items-center justify-between gap-2 px-0.5">
                    <span className="text-[11px] text-[var(--text-secondary)] flex-1 min-w-[160px]">
                      {aiResult.summary || ''}
                    </span>
                    {aiResult.items.length > 1 && (
                      <button
                        type="button"
                        onClick={() => applyAllExprs(aiResult.items)}
                        className="btn-primary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] shrink-0"
                      >
                        {t('settings.prom.aiApplyAllBtn', { count: aiResult.items.length })}
                      </button>
                    )}
                  </div>
                )}
                <div className="space-y-2">
                  {aiResult.items.map((item) => (
                    <div
                      key={`${item.goal}:${item.expr}`}
                      className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/80 p-3 space-y-2"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                          <FluentBadge color="info" appearance="tint" className="!text-[10.5px]">
                            {aiGoalLabel(item.goal)}
                          </FluentBadge>
                          {Array.isArray(item.matched_metrics) &&
                            item.matched_metrics.map((m) => (
                              <FluentBadge key={m} color="violet" appearance="tint" className="!text-[10px] font-mono">
                                {m}
                              </FluentBadge>
                            ))}
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                          <button
                            type="button"
                            onClick={() => {
                              applyExprForGoal(item.goal, item.expr)
                              notify(t('settings.prom.aiAppliedToast'), 'success')
                            }}
                            className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px]"
                          >
                            {t('settings.prom.aiApplyBtn')}
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              applyExprForGoal(item.goal, item.expr)
                              void testPromQLGoal(item.goal, item.expr)
                            }}
                            className="btn-primary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px]"
                          >
                            {t('settings.prom.aiApplyTestBtn')}
                          </button>
                        </div>
                      </div>
                      <div className="font-mono text-[11px] bg-[var(--surface-2)]/70 rounded px-2.5 py-1.5 break-all">
                        {item.expr}
                      </div>
                      {item.explanation && (
                        <div className="text-[11px] text-[var(--text-secondary)]">
                          {item.explanation}
                        </div>
                      )}
                      {item.notes && (
                        <div className="text-[10.5px] text-[var(--text-muted)]">{item.notes}</div>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}

        {promqlTab === 'power' && (
          <div className="space-y-3">
            <FormField label={t('settings.power.exprLabel')}>
              <div className="flex flex-row items-center gap-2">
                <input
                  className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                  value={powerCfg.promql_expr}
                  onChange={(e) => {
                    setPowerCfg({ ...powerCfg, promql_expr: e.target.value })
                    clearGoalTest('power_30d')
                  }}
                />
                <button
                  type="button"
                  onClick={() => void testPromQLGoal('power_30d')}
                  disabled={!!testingGoal['power_30d']}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                >
                  {testingGoal['power_30d'] ? t('testing') : t('settings.prom.testBtn')}
                </button>
              </div>
              {renderGoalTestResult('power_30d')}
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
                    clearGoalTest('power_30d')
                  }}
                  className="h-7 px-2.5 rounded-md text-[11px] border border-[var(--border)] bg-[var(--surface-2)]/50 hover:border-[var(--accent)]/50 hover:text-[var(--accent)] transition-colors cursor-pointer"
                >
                  {t(p.labelKey)}
                </button>
              ))}
            </div>

            <FormField label={t('settings.power.ytdExprLabel')}>
              <div className="flex flex-row items-center gap-2">
                <input
                  className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                  value={powerCfg.ytd_promql_expr || ''}
                  placeholder={t('settings.power.ytdExprPlaceholder')}
                  onChange={(e) => {
                    setPowerCfg({ ...powerCfg, ytd_promql_expr: e.target.value })
                    clearGoalTest('power_ytd')
                  }}
                />
                <button
                  type="button"
                  onClick={() => void testPromQLGoal('power_ytd')}
                  disabled={!!testingGoal['power_ytd']}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                >
                  {testingGoal['power_ytd'] ? t('testing') : t('settings.prom.testBtn')}
                </button>
              </div>
              {renderGoalTestResult('power_ytd')}
            </FormField>
          </div>
        )}

        {promqlTab === 'traffic' && (
          <div className="space-y-3">
            {renderNodeTestBar(true)}
            <FormField label={t('settings.traffic.txLabel')}>
              <div className="flex flex-row items-center gap-2">
                <input
                  className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                  value={trafficCfg.vps_tx_expr}
                  onChange={(e) => {
                    setTrafficCfg({ ...trafficCfg, vps_tx_expr: e.target.value })
                    clearGoalTest('vps_tx')
                  }}
                />
                <button
                  type="button"
                  onClick={() => void testPromQLGoal('vps_tx')}
                  disabled={!!testingGoal['vps_tx']}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                >
                  {testingGoal['vps_tx'] ? t('testing') : t('settings.prom.testBtn')}
                </button>
              </div>
              {renderGoalTestResult('vps_tx')}
            </FormField>
            <FormField label={t('settings.traffic.rxLabel')}>
              <div className="flex flex-row items-center gap-2">
                <input
                  className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                  value={trafficCfg.vps_rx_expr}
                  onChange={(e) => {
                    setTrafficCfg({ ...trafficCfg, vps_rx_expr: e.target.value })
                    clearGoalTest('vps_rx')
                  }}
                />
                <button
                  type="button"
                  onClick={() => void testPromQLGoal('vps_rx')}
                  disabled={!!testingGoal['vps_rx']}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                >
                  {testingGoal['vps_rx'] ? t('testing') : t('settings.prom.testBtn')}
                </button>
              </div>
              {renderGoalTestResult('vps_rx')}
            </FormField>
          </div>
        )}

        {promqlTab === 'node' && (
          <div className="space-y-3">
            {renderNodeTestBar(false)}
            <FormField label={t('settings.prom.nodeCpuLabel')}>
              <div className="flex flex-row items-center gap-2">
                <input
                  className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                  value={prom.node_cpu_expr || ''}
                  onChange={(e) => {
                    setProm({ ...prom, node_cpu_expr: e.target.value })
                    clearGoalTest('node_cpu')
                  }}
                />
                <button
                  type="button"
                  onClick={() => void testPromQLGoal('node_cpu')}
                  disabled={!!testingGoal['node_cpu']}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                >
                  {testingGoal['node_cpu'] ? t('testing') : t('settings.prom.testBtn')}
                </button>
              </div>
              {renderGoalTestResult('node_cpu')}
            </FormField>
            <FormField label={t('settings.prom.nodeMemLabel')}>
              <div className="flex flex-row items-center gap-2">
                <input
                  className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                  value={prom.node_mem_expr || ''}
                  onChange={(e) => {
                    setProm({ ...prom, node_mem_expr: e.target.value })
                    clearGoalTest('node_mem')
                  }}
                />
                <button
                  type="button"
                  onClick={() => void testPromQLGoal('node_mem')}
                  disabled={!!testingGoal['node_mem']}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                >
                  {testingGoal['node_mem'] ? t('testing') : t('settings.prom.testBtn')}
                </button>
              </div>
              {renderGoalTestResult('node_mem')}
            </FormField>
            <FormField label={t('settings.prom.nodeDiskLabel')}>
              <div className="flex flex-row items-center gap-2">
                <input
                  className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                  value={prom.node_disk_expr || ''}
                  onChange={(e) => {
                    setProm({ ...prom, node_disk_expr: e.target.value })
                    clearGoalTest('node_disk')
                  }}
                />
                <button
                  type="button"
                  onClick={() => void testPromQLGoal('node_disk')}
                  disabled={!!testingGoal['node_disk']}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                >
                  {testingGoal['node_disk'] ? t('testing') : t('settings.prom.testBtn')}
                </button>
              </div>
              {renderGoalTestResult('node_disk')}
            </FormField>

            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/30 px-3.5 py-2.5 space-y-3">
              <button
                type="button"
                onClick={() => setCapacityOpen((v) => !v)}
                aria-expanded={capacityOpen}
                className="w-full flex items-center justify-between gap-2 text-left cursor-pointer"
              >
                <span className="text-[11.5px] font-medium text-[var(--text-secondary)]">
                  {t('settings.prom.nodeCapacityTitle')}
                </span>
                {capacityOpen ? (
                  <ChevronUp className="w-3.5 h-3.5 text-[var(--text-muted)] shrink-0" />
                ) : (
                  <ChevronDown className="w-3.5 h-3.5 text-[var(--text-muted)] shrink-0" />
                )}
              </button>
              {capacityOpen && (
                <div className="space-y-3 pt-1">
                  <FormField label={t('settings.prom.nodeCpuCoresLabel')}>
                    <div className="flex flex-row items-center gap-2">
                      <input
                        className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                        value={prom.node_cpu_cores_expr || ''}
                        onChange={(e) => {
                          setProm({ ...prom, node_cpu_cores_expr: e.target.value })
                          clearGoalTest('node_cpu_cores')
                        }}
                      />
                      <button
                        type="button"
                        onClick={() => void testPromQLGoal('node_cpu_cores')}
                        disabled={!!testingGoal['node_cpu_cores']}
                        className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                      >
                        {testingGoal['node_cpu_cores'] ? t('testing') : t('settings.prom.testBtn')}
                      </button>
                    </div>
                    {renderGoalTestResult('node_cpu_cores')}
                  </FormField>
                  <FormField label={t('settings.prom.nodeMemTotalLabel')}>
                    <div className="flex flex-row items-center gap-2">
                      <input
                        className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                        value={prom.node_mem_total_expr || ''}
                        onChange={(e) => {
                          setProm({ ...prom, node_mem_total_expr: e.target.value })
                          clearGoalTest('node_mem_total')
                        }}
                      />
                      <button
                        type="button"
                        onClick={() => void testPromQLGoal('node_mem_total')}
                        disabled={!!testingGoal['node_mem_total']}
                        className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                      >
                        {testingGoal['node_mem_total'] ? t('testing') : t('settings.prom.testBtn')}
                      </button>
                    </div>
                    {renderGoalTestResult('node_mem_total')}
                  </FormField>
                  <FormField label={t('settings.prom.nodeDiskTotalLabel')}>
                    <div className="flex flex-row items-center gap-2">
                      <input
                        className="input !h-9 !min-h-0 min-w-0 font-mono text-[11px] flex-1"
                        value={prom.node_disk_total_expr || ''}
                        onChange={(e) => {
                          setProm({ ...prom, node_disk_total_expr: e.target.value })
                          clearGoalTest('node_disk_total')
                        }}
                      />
                      <button
                        type="button"
                        onClick={() => void testPromQLGoal('node_disk_total')}
                        disabled={!!testingGoal['node_disk_total']}
                        className="btn-secondary !h-9 !min-h-0 !py-0 px-3.5 text-xs shrink-0"
                      >
                        {testingGoal['node_disk_total'] ? t('testing') : t('settings.prom.testBtn')}
                      </button>
                    </div>
                    {renderGoalTestResult('node_disk_total')}
                  </FormField>
                </div>
              )}
            </div>
          </div>
        )}
      </div>

      <div className="pt-3.5 border-t border-[var(--border)] flex justify-end gap-2">
        <button
          type="button"
          onClick={testProm}
          disabled={testingProm}
          className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs whitespace-nowrap"
        >
          {testingProm ? t('testing') : t('testConn')}
        </button>
        <button
          type="button"
          onClick={saveProm}
          disabled={saving}
          className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs whitespace-nowrap"
        >
          {saving ? t('loading') : t('save')}
        </button>
      </div>
    </SectionCard>
  )
}
