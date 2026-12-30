import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Sparkles,
  Send,
  ArrowUpRight,
  RotateCcw,
  ImagePlus,
  X,
  Check,
  Inbox,
  Ban,
  AlertTriangle,
  ThumbsUp,
  ThumbsDown,
  BarChart3,
  ArrowLeftRight,
  Square,
  CornerDownRight,
  Server,
  Building2,
  Globe,
} from 'lucide-react'
import {
  ResponsiveContainer,
  BarChart,
  Bar,
  LineChart,
  Line,
  PieChart,
  Pie,
  Cell,
  XAxis,
  YAxis,
  Tooltip,
  CartesianGrid,
} from 'recharts'
import { api, apiStream, fmtMoney, isAbortError } from '../lib/api'
import { formatVendor, isDuplicateProviderBadge } from '../lib/providers'
import { Lang, createTranslator, type I18nKey } from '../i18n'
import { Modal } from './Modal'
import { FluentBadge, FluentInfoBar, type ToastFn } from './FluentUI'
import { AIStreamStatus } from './AIStreamStatus'
import { MarkdownContent } from './MarkdownContent'
import {
  ACCEPTED_IMAGE_TYPES,
  MAX_LLM_IMAGES,
  prepareImageAttachment,
  type AttachedImage,
} from '../pages/subscriptions/imageUtils'
import type { PageKey, SettingsSection, InfraSection } from './Layout'

export interface QANavHint {
  page: PageKey
  sub_tab?: string
  category?: string
  query?: string
  label: string
}

interface QAMetric {
  label: string
  value: string
}

interface QAMatchedItem {
  name: string
  detail?: string
  amount?: string
}

interface WhatIfCandidate {
  name: string
  category: string
  vendor?: string
  amount: number
  currency: string
  billing_cycle: string
  monthly_display: number
  annual_display: number
  annual_rtb?: number
}

interface WhatIfBudgetImpact {
  current_monthly: number
  after_monthly: number
  monthly_budget: number
  current_pct: number
  after_pct: number
  delta_pct: number
  will_exceed_budget: boolean
}

interface WhatIfAssetRef {
  name: string
  category?: string
  vendor?: string
  monthly_display?: number
  net_monthly_delta?: number
  reason: string
}

interface WhatIfPeerComparison {
  name: string
  vendor?: string
  specs?: string
  monthly_cost?: number
  util_pct?: number
  note?: string
}

interface WhatIfTradeInPlan {
  replace_targets: string[]
  net_monthly_delta: number
  net_annual_rtb?: number
  latest_cancel_date?: string
  summary: string
}

interface WhatIfReport {
  verdict: 'buy' | 'caution' | 'skip' | 'replace' | string
  deal_grade?: 'gem' | 'good' | 'meh' | 'pass' | string
  headline: string
  summary: string
  candidate: WhatIfCandidate
  budget_impact: WhatIfBudgetImpact
  overlapping_assets?: WhatIfAssetRef[]
  replaceable_candidates?: WhatIfAssetRef[]
  peer_comparisons?: WhatIfPeerComparison[]
  trade_in_plan?: WhatIfTradeInPlan
  pros?: string[]
  cons?: string[]
  suggested_action?: string
  currency: string
}

interface QAVisualPoint {
  label: string
  value: number
  value2?: number
}

interface QAVisual {
  type: 'bar' | 'line' | 'pie' | 'table' | string
  title?: string
  unit?: string
  series_name?: string
  series2_name?: string
  columns?: string[]
  rows?: string[][]
  data?: QAVisualPoint[]
}

interface ActionDiff {
  field: string
  before: string
  after: string
}

interface ProposedAction {
  type: string
  summary: string
  target_id?: string
  target_name?: string
  diffs?: ActionDiff[]
}

interface ChatResponse {
  session_id: string
  action_id?: string
  intent: 'qa' | 'what_if' | 'entry' | 'mutate' | string
  answer: string
  key_metrics?: QAMetric[]
  matched_items?: QAMatchedItem[]
  suggested_nav?: QANavHint
  what_if?: WhatIfReport
  visual?: QAVisual
  proposed_actions?: ProposedAction[]
  suggestions?: string[]
  model: string
  generated_at: string
}

interface SuggestionEntity {
  kind: 'subscription' | 'vendor' | 'domain'
  name: string
  detail?: string
}

interface SuggestionsPayload {
  starters?: string[]
  entities?: SuggestionEntity[]
}

interface AutocompleteItem {
  id: string
  mode: 'slash' | 'mention' | 'fuzzy'
  kind: 'command' | 'subscription' | 'vendor' | 'domain' | 'prompt'
  label: string
  detail?: string
  insert: string
  action?: 'reset' | 'send' | 'insert'
}

interface ChatTurn {
  id: number
  message: string
  imageCount: number
  result: ChatResponse
  thought?: string
  thoughtSeconds?: number
  actionStatus?: 'pending' | 'executed' | 'drafted' | 'canceled'
  actionBusy?: boolean
  actionMsg?: string
}

interface PartialTurnData {
  intent?: string
  key_metrics?: QAMetric[]
  matched_items?: QAMatchedItem[]
  what_if?: WhatIfReport
  visual?: QAVisual
}

const VALID_VISUAL_TYPES = new Set(['bar', 'line', 'pie', 'table'])

function asStr(v: unknown): string | undefined {
  return typeof v === 'string' ? v : undefined
}

function asPrimitiveStr(v: unknown): string | undefined {
  if (typeof v === 'string') return v
  if (typeof v === 'number' && Number.isFinite(v)) return String(v)
  if (typeof v === 'boolean') return String(v)
  return undefined
}

function asFinite(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined
}

function asStrArray(v: unknown, max = 12): string[] {
  if (!Array.isArray(v)) return []
  const out: string[] = []
  for (const item of v) {
    if (typeof item === 'string' && item.trim()) {
      out.push(item)
      if (out.length >= max) break
    }
  }
  return out
}

function sanitizeKeyMetric(v: unknown): QAMetric | null {
  if (!v || typeof v !== 'object' || Array.isArray(v)) return null
  const o = v as Record<string, unknown>
  const label = asStr(o.label)?.trim()
  const value = asPrimitiveStr(o.value)?.trim()
  if (!label || !value) return null
  return { label, value }
}

function sanitizeMatchedItem(v: unknown): QAMatchedItem | null {
  if (!v || typeof v !== 'object' || Array.isArray(v)) return null
  const o = v as Record<string, unknown>
  const name = asStr(o.name)?.trim()
  if (!name) return null
  return {
    name,
    detail: asStr(o.detail),
    amount: asPrimitiveStr(o.amount),
  }
}

function sanitizeAssetRefs(v: unknown, max = 6): WhatIfAssetRef[] {
  if (!Array.isArray(v)) return []
  const out: WhatIfAssetRef[] = []
  for (const raw of v) {
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) continue
    const o = raw as Record<string, unknown>
    const name = asStr(o.name)?.trim()
    if (!name) continue
    out.push({
      name,
      category: asStr(o.category),
      vendor: asStr(o.vendor),
      monthly_display: asFinite(o.monthly_display),
      net_monthly_delta: asFinite(o.net_monthly_delta),
      reason: asStr(o.reason) || '',
    })
    if (out.length >= max) break
  }
  return out
}

function sanitizePeerComparisons(v: unknown, max = 6): WhatIfPeerComparison[] {
  if (!Array.isArray(v)) return []
  const out: WhatIfPeerComparison[] = []
  for (const raw of v) {
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) continue
    const o = raw as Record<string, unknown>
    const name = asStr(o.name)?.trim()
    if (!name) continue
    out.push({
      name,
      vendor: asStr(o.vendor),
      specs: asStr(o.specs),
      monthly_cost: asFinite(o.monthly_cost),
      util_pct: asFinite(o.util_pct),
      note: asStr(o.note),
    })
    if (out.length >= max) break
  }
  return out
}

function sanitizeTradeInPlan(v: unknown): WhatIfTradeInPlan | undefined {
  if (!v || typeof v !== 'object' || Array.isArray(v)) return undefined
  const o = v as Record<string, unknown>
  const delta = asFinite(o.net_monthly_delta)
  if (delta === undefined) return undefined
  return {
    replace_targets: asStrArray(o.replace_targets, 6),
    net_monthly_delta: delta,
    net_annual_rtb: asFinite(o.net_annual_rtb),
    latest_cancel_date: asStr(o.latest_cancel_date),
    summary: asStr(o.summary) || '',
  }
}

function sanitizeWhatIf(v: unknown): WhatIfReport | null {
  if (!v || typeof v !== 'object' || Array.isArray(v)) return null
  const o = v as Record<string, unknown>
  const headline = asStr(o.headline)?.trim() || ''
  const summary = asStr(o.summary) || ''
  if (!headline && !summary) return null

  const candRaw = o.candidate && typeof o.candidate === 'object' && !Array.isArray(o.candidate)
    ? (o.candidate as Record<string, unknown>)
    : {}
  const candidate: WhatIfCandidate = {
    name: asStr(candRaw.name) || '',
    category: asStr(candRaw.category) || '',
    vendor: asStr(candRaw.vendor),
    amount: asFinite(candRaw.amount) ?? 0,
    currency: asStr(candRaw.currency) || '',
    billing_cycle: asStr(candRaw.billing_cycle) || '',
    monthly_display: asFinite(candRaw.monthly_display) ?? 0,
    annual_display: asFinite(candRaw.annual_display) ?? 0,
    annual_rtb: asFinite(candRaw.annual_rtb),
  }

  const biRaw = o.budget_impact && typeof o.budget_impact === 'object' && !Array.isArray(o.budget_impact)
    ? (o.budget_impact as Record<string, unknown>)
    : {}
  const budget_impact: WhatIfBudgetImpact = {
    current_monthly: asFinite(biRaw.current_monthly) ?? 0,
    after_monthly: asFinite(biRaw.after_monthly) ?? 0,
    monthly_budget: asFinite(biRaw.monthly_budget) ?? 0,
    current_pct: asFinite(biRaw.current_pct) ?? 0,
    after_pct: asFinite(biRaw.after_pct) ?? 0,
    delta_pct: asFinite(biRaw.delta_pct) ?? 0,
    will_exceed_budget: Boolean(biRaw.will_exceed_budget),
  }

  return {
    verdict: asStr(o.verdict) || 'caution',
    deal_grade: asStr(o.deal_grade),
    headline,
    summary,
    candidate,
    budget_impact,
    overlapping_assets: sanitizeAssetRefs(o.overlapping_assets),
    replaceable_candidates: sanitizeAssetRefs(o.replaceable_candidates),
    peer_comparisons: sanitizePeerComparisons(o.peer_comparisons),
    trade_in_plan: sanitizeTradeInPlan(o.trade_in_plan),
    pros: asStrArray(o.pros, 6),
    cons: asStrArray(o.cons, 6),
    suggested_action: asStr(o.suggested_action),
    currency: asStr(o.currency) || 'CNY',
  }
}

function sanitizeVisual(v: unknown): QAVisual | null {
  if (!v || typeof v !== 'object' || Array.isArray(v)) return null
  const o = v as Record<string, unknown>
  const type = (asStr(o.type) || '').toLowerCase()
  if (!VALID_VISUAL_TYPES.has(type)) return null

  const title = asStr(o.title)
  const unit = asStr(o.unit)
  const series_name = asStr(o.series_name)
  const series2_name = asStr(o.series2_name)

  if (type === 'table') {
    const columns = asStrArray(o.columns, 12)
    if (columns.length === 0 || !Array.isArray(o.rows)) return null
    const rows: string[][] = []
    for (const rawRow of o.rows) {
      if (!Array.isArray(rawRow)) continue
      const row = rawRow.slice(0, columns.length).map((cell) => asPrimitiveStr(cell) ?? '')
      if (row.length > 0) rows.push(row)
      if (rows.length >= 20) break
    }
    if (rows.length === 0) return null
    return { type, title, unit, columns, rows }
  }

  if (!Array.isArray(o.data)) return null
  const data: QAVisualPoint[] = []
  for (const rawPt of o.data) {
    if (!rawPt || typeof rawPt !== 'object' || Array.isArray(rawPt)) continue
    const pt = rawPt as Record<string, unknown>
    const label = asPrimitiveStr(pt.label)
    const value = asFinite(pt.value)
    if (label === undefined || value === undefined) continue
    data.push({ label, value, value2: asFinite(pt.value2) })
    if (data.length >= 24) break
  }
  if (data.length === 0) return null
  if (type === 'pie' && data.every((p) => p.value <= 0)) return null
  return { type, title, unit, series_name, series2_name, data }
}

interface PendingTurn {
  message: string
  imageCount: number
  stage: string
  stageLabel: string
  thought: string
  answer: string
  partial: PartialTurnData
  chars: number
  startedAt: number
}

interface AIAskModalProps {
  lang: Lang
  open: boolean
  visionEnabled?: boolean
  onClose: () => void
  onNavigateHint: (hint: QANavHint) => void
  onChanged?: () => void
  onToast?: ToastFn
}

const VERDICT_COLORS: Record<string, 'success' | 'warning' | 'danger' | 'violet'> = {
  buy: 'success',
  caution: 'warning',
  skip: 'danger',
  replace: 'violet',
}

const DEAL_GRADE_COLORS: Record<string, 'violet' | 'success' | 'warning' | 'danger'> = {
  gem: 'violet',
  good: 'success',
  meh: 'warning',
  pass: 'danger',
}

const CHART_COLORS = ['#e05a47', '#8b5cf6', '#10b981', '#0ea5e9', '#f59e0b', '#ec4899']

function fmtCompactTick(val: number): string {
  const abs = Math.abs(val)
  if (abs >= 1000) {
    const k = val / 1000
    return Number.isInteger(k) ? `${k}k` : `${k.toFixed(1)}k`
  }
  return String(Math.round(val))
}

const INTENT_COLORS: Record<string, 'brand' | 'info' | 'violet' | 'warning'> = {
  qa: 'info',
  what_if: 'violet',
  entry: 'brand',
  mutate: 'warning',
}

function makeSessionID(): string {
  return `web-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
}

export const AIAskModal: React.FC<AIAskModalProps> = ({
  lang,
  open,
  visionEnabled = false,
  onClose,
  onNavigateHint,
  onChanged,
  onToast,
}) => {
  const { t } = createTranslator(lang)
  const [message, setMessage] = useState('')
  const [images, setImages] = useState<AttachedImage[]>([])
  const [sessionID, setSessionID] = useState<string>(() => makeSessionID())
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [history, setHistory] = useState<ChatTurn[]>([])
  const [pendingTurn, setPendingTurn] = useState<PendingTurn | null>(null)
  const [dynamicStarters, setDynamicStarters] = useState<string[]>([])
  const [entities, setEntities] = useState<SuggestionEntity[]>([])
  const [caretPos, setCaretPos] = useState(0)
  const [acIndex, setAcIndex] = useState(-1)
  const [acDismissedText, setAcDismissedText] = useState<string | null>(null)
  const turnIdRef = useRef(0)
  const abortRef = useRef<AbortController | null>(null)
  const mountedRef = useRef(true)
  const scrollTimerRef = useRef<number | null>(null)
  const focusTimerRef = useRef<number | null>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)
  const listEndRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      abortRef.current?.abort()
      abortRef.current = null
      if (scrollTimerRef.current !== null) {
        window.clearTimeout(scrollTimerRef.current)
        scrollTimerRef.current = null
      }
      if (focusTimerRef.current !== null) {
        window.clearTimeout(focusTimerRef.current)
        focusTimerRef.current = null
      }
    }
  }, [])

  useEffect(() => {
    if (!open && abortRef.current) {
      abortRef.current.abort()
      abortRef.current = null
      setPendingTurn(null)
      setBusy(false)
    }
    if (!open && scrollTimerRef.current !== null) {
      window.clearTimeout(scrollTimerRef.current)
      scrollTimerRef.current = null
    }
  }, [open])

  useEffect(() => {
    if (!visionEnabled && images.length > 0) {
      setImages([])
    }
  }, [visionEnabled, images.length])

  useEffect(() => {
    if (!open) return
    setErr('')
    const tid = window.setTimeout(() => inputRef.current?.focus(), 80)
    return () => window.clearTimeout(tid)
  }, [open])

  useEffect(() => {
    if (!open) return
    const controller = new AbortController()
    let active = true
    api<SuggestionsPayload>(`/api/v1/llm/suggestions?lang=${lang}`, { signal: controller.signal })
      .then((res) => {
        if (!active) return
        if (Array.isArray(res?.starters)) setDynamicStarters(res.starters.filter(Boolean))
        if (Array.isArray(res?.entities)) setEntities(res.entities.filter((e) => e && e.name))
      })
      .catch(() => {
        // Fallback silently to static i18n starters
      })
    return () => {
      active = false
      controller.abort()
    }
  }, [open, lang])

  const addFiles = useCallback(
    async (incoming: (File | Blob)[]) => {
      if (!visionEnabled) return
      const valid = incoming.filter((f) => f && f.size > 0)
      if (valid.length === 0) return
      const remaining = Math.max(0, MAX_LLM_IMAGES - images.length)
      if (remaining <= 0) {
        onToast?.(t('subs.llm.maxImages', { max: MAX_LLM_IMAGES }), 'warning')
        return
      }
      const next: AttachedImage[] = []
      for (const f of valid.slice(0, remaining)) {
        try {
          const att = await prepareImageAttachment(
            f,
            f instanceof File && f.name
              ? f.name
              : t('subs.llm.screenshotName', { index: images.length + next.length + 1 }),
            lang
          )
          next.push(att)
        } catch (e: any) {
          onToast?.(e.message || t('subs.llm.invalidType'), 'error')
        }
      }
      if (next.length > 0 && mountedRef.current) {
        setImages((prev) => [...prev, ...next].slice(0, MAX_LLM_IMAGES))
      }
    },
    [images.length, lang, onToast, visionEnabled]
  )

  // Clipboard image paste inside modal
  useEffect(() => {
    if (!open || !visionEnabled) return
    const onPaste = (e: ClipboardEvent) => {
      const list = e.clipboardData?.items
      if (!list) return
      const blobs: Blob[] = []
      for (let i = 0; i < list.length; i++) {
        if (list[i].kind === 'file' && list[i].type.startsWith('image/')) {
          const b = list[i].getAsFile()
          if (b) blobs.push(b)
        }
      }
      if (blobs.length === 0) return
      e.preventDefault()
      void addFiles(blobs)
    }
    window.addEventListener('paste', onPaste)
    return () => window.removeEventListener('paste', onPaste)
  }, [open, visionEnabled, addFiles])

  const starters = useMemo(() => {
    if (dynamicStarters.length > 0) return dynamicStarters
    return [
      t('common.aiAsk.starter1'),
      t('common.aiAsk.starter2'),
      t('common.aiAsk.starter3'),
      t('common.aiAsk.starter4'),
    ]
  }, [dynamicStarters, lang])

  const slashCommands = useMemo<AutocompleteItem[]>(
    () => [
      { id: 'cmd-qa', mode: 'slash', kind: 'command', label: '/qa', detail: t('common.aiAsk.cmd.qa.desc'), insert: t('common.aiAsk.cmd.qa.insert'), action: 'insert' },
      { id: 'cmd-whatif', mode: 'slash', kind: 'command', label: '/whatif', detail: t('common.aiAsk.cmd.whatif.desc'), insert: t('common.aiAsk.cmd.whatif.insert'), action: 'insert' },
      { id: 'cmd-log', mode: 'slash', kind: 'command', label: '/log', detail: t('common.aiAsk.cmd.log.desc'), insert: t('common.aiAsk.cmd.log.insert'), action: 'insert' },
      { id: 'cmd-mutate', mode: 'slash', kind: 'command', label: '/mutate', detail: t('common.aiAsk.cmd.mutate.desc'), insert: t('common.aiAsk.cmd.mutate.insert'), action: 'insert' },
      { id: 'cmd-due', mode: 'slash', kind: 'command', label: '/due', detail: t('common.aiAsk.cmd.due.desc'), insert: t('common.aiAsk.cmd.due.insert'), action: 'send' },
      { id: 'cmd-idle', mode: 'slash', kind: 'command', label: '/idle', detail: t('common.aiAsk.cmd.idle.desc'), insert: t('common.aiAsk.cmd.idle.insert'), action: 'send' },
      { id: 'cmd-new', mode: 'slash', kind: 'command', label: '/new', detail: t('common.aiAsk.cmd.new.desc'), insert: '', action: 'reset' },
    ],
    [lang]
  )

  const acState = useMemo<{
    mode: 'slash' | 'mention' | 'fuzzy' | null
    items: AutocompleteItem[]
    mentionStart: number
    mentionEnd: number
    defaultIndex: number
  }>(() => {
    if (busy || acDismissedText === message) {
      return { mode: null, items: [], mentionStart: 0, mentionEnd: 0, defaultIndex: -1 }
    }
    const leftTrimmed = message.trimStart()
    if (/^\/\S*$/.test(leftTrimmed)) {
      const q = leftTrimmed.toLowerCase()
      const matched = slashCommands.filter(
        (c) => c.label.toLowerCase().includes(q) || (c.detail || '').toLowerCase().includes(q)
      )
      return {
        mode: matched.length > 0 ? 'slash' : null,
        items: matched,
        mentionStart: 0,
        mentionEnd: message.length,
        defaultIndex: matched.length > 0 ? 0 : -1,
      }
    }

    const safeCaret = Math.max(0, Math.min(caretPos, message.length))
    const before = message.slice(0, safeCaret)
    const mentionMatch = before.match(/(?:^|\s)@([^\s@]*)$/)
    if (mentionMatch) {
      const q = (mentionMatch[1] || '').toLowerCase()
      const atLen = q.length + 1
      const mStart = safeCaret - atLen
      const matched = entities
        .filter((ent) => {
          if (!q) return true
          return ent.name.toLowerCase().includes(q) || (ent.detail || '').toLowerCase().includes(q)
        })
        .slice(0, 6)
        .map<AutocompleteItem>((ent, i) => ({
          id: `ent-${ent.kind}-${i}-${ent.name}`,
          mode: 'mention',
          kind: ent.kind,
          label: ent.name,
          detail: ent.detail,
          insert: ent.name,
          action: 'insert',
        }))
      return {
        mode: matched.length > 0 ? 'mention' : null,
        items: matched,
        mentionStart: mStart,
        mentionEnd: safeCaret,
        defaultIndex: matched.length > 0 ? 0 : -1,
      }
    }

    const trimmed = message.trim()
    if (trimmed.length >= 2) {
      const q = trimmed.toLowerCase()
      const lastTurnSugs = history.length > 0 ? history[history.length - 1].result.suggestions || [] : []
      const pool: AutocompleteItem[] = []
      const seenPrompt = new Set<string>()
      for (const p of [...lastTurnSugs, ...starters]) {
        const key = p.toLowerCase()
        if (seenPrompt.has(key) || key === q || !key.includes(q)) continue
        seenPrompt.add(key)
        pool.push({
          id: `sug-${pool.length}-${p}`,
          mode: 'fuzzy',
          kind: 'prompt',
          label: p,
          insert: p,
          action: 'insert',
        })
        if (pool.length >= 4) break
      }
      if (pool.length < 4) {
        let entCount = 0
        for (let i = 0; i < entities.length && entCount < 2 && pool.length < 4; i++) {
          const ent = entities[i]
          const nmLow = ent.name.toLowerCase()
          if (nmLow === q || !nmLow.includes(q)) continue
          pool.push({
            id: `fent-${ent.kind}-${i}-${ent.name}`,
            mode: 'fuzzy',
            kind: ent.kind,
            label: ent.name,
            detail: ent.detail,
            insert: ent.name,
            action: 'insert',
          })
          entCount++
        }
      }
      return {
        mode: pool.length > 0 ? 'fuzzy' : null,
        items: pool,
        mentionStart: 0,
        mentionEnd: message.length,
        defaultIndex: -1,
      }
    }

    return { mode: null, items: [], mentionStart: 0, mentionEnd: 0, defaultIndex: -1 }
  }, [busy, acDismissedText, message, caretPos, slashCommands, entities, history, starters])

  useEffect(() => {
    setAcIndex(acState.defaultIndex)
  }, [acState.mode, acState.items.length, acState.defaultIndex])

  const focusInputAt = (pos: number) => {
    if (focusTimerRef.current !== null) window.clearTimeout(focusTimerRef.current)
    focusTimerRef.current = window.setTimeout(() => {
      focusTimerRef.current = null
      if (!mountedRef.current) return
      const el = inputRef.current
      if (!el) return
      el.focus()
      try {
        el.setSelectionRange(pos, pos)
      } catch {
        // ignore selection errors
      }
      setCaretPos(pos)
    }, 0)
  }

  const applyAutocompleteItem = (item: AutocompleteItem) => {
    setAcDismissedText(null)
    if (item.mode === 'slash') {
      if (item.action === 'reset') {
        handleReset()
        return
      }
      if (item.action === 'send') {
        void submitMessage(item.insert)
        return
      }
      setMessage(item.insert)
      focusInputAt(item.insert.length)
      return
    }
    if (item.mode === 'mention') {
      const next = message.slice(0, acState.mentionStart) + item.insert + ' ' + message.slice(acState.mentionEnd)
      const nextCaret = acState.mentionStart + item.insert.length + 1
      setMessage(next)
      focusInputAt(nextCaret)
      return
    }
    setMessage(item.insert)
    focusInputAt(item.insert.length)
  }

  const handleComposerKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing || (e as any).keyCode === 229) return
    if (!acState.mode || acState.items.length === 0) return

    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setAcIndex((prev) => (prev + 1) % acState.items.length)
      return
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      setAcIndex((prev) => (prev <= 0 ? acState.items.length - 1 : prev - 1))
      return
    }
    if (e.key === 'Tab') {
      e.preventDefault()
      const idx = acIndex >= 0 && acIndex < acState.items.length ? acIndex : 0
      applyAutocompleteItem(acState.items[idx])
      return
    }
    if (e.key === 'Enter' && acIndex >= 0 && acIndex < acState.items.length) {
      e.preventDefault()
      applyAutocompleteItem(acState.items[acIndex])
      return
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      setAcDismissedText(message)
    }
  }

  const stopStream = () => {
    abortRef.current?.abort()
  }

  const submitMessage = async (rawMsg?: string, reset = false) => {
    const msg = String(rawMsg ?? message).trim()
    const imgs = rawMsg !== undefined ? [] : images
    if ((!msg && imgs.length === 0) || busy) return
    const controller = new AbortController()
    abortRef.current = controller
    const startedAt = Date.now()
    let thoughtAcc = ''
    let answerAcc = ''

    setBusy(true)
    setErr('')
    setMessage('')
    if (rawMsg === undefined) setImages([])
    setPendingTurn({
      message: msg || `[${imgs.length}]`,
      imageCount: imgs.length,
      stage: 'collecting',
      stageLabel: t('common.aiStream.stage.collecting'),
      thought: '',
      answer: '',
      partial: {},
      chars: 0,
      startedAt,
    })

    const scrollSoon = () => {
      if (scrollTimerRef.current !== null) return
      scrollTimerRef.current = window.setTimeout(() => {
        scrollTimerRef.current = null
        listEndRef.current?.scrollIntoView({ behavior: 'smooth' })
      }, 60)
    }
    scrollSoon()

    try {
      const body: Record<string, any> = {
        session_id: sessionID,
        message: msg,
        mode_hint: 'auto',
        lang,
        reset,
      }
      if (imgs.length > 0) {
        body.images = imgs.map(({ mime_type, data }) => ({ mime_type, data }))
      }
      const res = await apiStream<ChatResponse>(
        '/api/v1/llm/chat',
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal: controller.signal,
        },
        {
          onStage: (stage, label) => {
            if (!mountedRef.current || abortRef.current !== controller) return
            setPendingTurn((prev) => (prev ? { ...prev, stage, stageLabel: label } : prev))
          },
          onThought: (delta) => {
            thoughtAcc += delta
            if (!mountedRef.current || abortRef.current !== controller) return
            setPendingTurn((prev) => (prev ? { ...prev, thought: thoughtAcc } : prev))
            scrollSoon()
          },
          onAnswerDelta: (delta) => {
            answerAcc += delta
            if (!mountedRef.current || abortRef.current !== controller) return
            setPendingTurn((prev) => (prev ? { ...prev, answer: answerAcc } : prev))
            scrollSoon()
          },
          onPartial: (field, value, append) => {
            if (!mountedRef.current || abortRef.current !== controller) return
            setPendingTurn((prev) => {
              if (!prev) return prev
              const p = { ...prev.partial }
              if (field === 'intent' && typeof value === 'string' && INTENT_COLORS[value]) {
                p.intent = value
              } else if (field === 'visual') {
                const vis = sanitizeVisual(value)
                if (!vis) return prev
                p.visual = vis
              } else if (field === 'what_if') {
                const wf = sanitizeWhatIf(value)
                if (!wf) return prev
                p.what_if = wf
              } else if (field === 'key_metrics' && append) {
                const km = sanitizeKeyMetric(value)
                if (!km) return prev
                p.key_metrics = [...(p.key_metrics || []), km].slice(0, 4)
              } else if (field === 'matched_items' && append) {
                const mi = sanitizeMatchedItem(value)
                if (!mi) return prev
                p.matched_items = [...(p.matched_items || []), mi].slice(0, 8)
              } else {
                return prev
              }
              return { ...prev, partial: p }
            })
            scrollSoon()
          },
          onProgress: (chars) => {
            if (!mountedRef.current || abortRef.current !== controller) return
            setPendingTurn((prev) => (prev ? { ...prev, chars } : prev))
          },
        }
      )
      if (!mountedRef.current || abortRef.current !== controller) return
      if (res.session_id) setSessionID(res.session_id)
      const id = ++turnIdRef.current
      const hasActions =
        Boolean(res.action_id) &&
        Array.isArray(res.proposed_actions) &&
        res.proposed_actions.length > 0
      const nextTurn: ChatTurn = {
        id,
        message: msg || `[${imgs.length}]`,
        imageCount: imgs.length,
        result: res,
        thought: thoughtAcc || undefined,
        thoughtSeconds: Math.max(0.1, (Date.now() - startedAt) / 1000),
        actionStatus: hasActions ? 'pending' : undefined,
      }
      setHistory((prev) => [...prev, nextTurn].slice(-30))
      setPendingTurn(null)
      scrollSoon()
    } catch (e: any) {
      if (!mountedRef.current) return
      if (isAbortError(e)) {
        setPendingTurn(null)
        if (rawMsg === undefined) {
          if (msg) setMessage(msg)
          if (imgs.length > 0 && visionEnabled) setImages(imgs)
        }
        return
      }
      setPendingTurn(null)
      setErr(e.message || t('common.aiAsk.failed'))
    } finally {
      if (abortRef.current === controller) abortRef.current = null
      if (mountedRef.current) setBusy(false)
    }
  }

  const handleReset = () => {
    abortRef.current?.abort()
    abortRef.current = null
    setPendingTurn(null)
    setBusy(false)
    setHistory([])
    setImages([])
    setMessage('')
    setErr('')
    setSessionID(makeSessionID())
    inputRef.current?.focus()
  }

  const patchTurn = (turnId: number, patch: Partial<ChatTurn>) => {
    setHistory((prev) => prev.map((it) => (it.id === turnId ? { ...it, ...patch } : it)))
  }

  const handleActionDecision = async (
    turn: ChatTurn,
    decision: 'confirm' | 'draft' | 'cancel'
  ) => {
    const actionId = turn.result.action_id
    if (!actionId || turn.actionBusy || turn.actionStatus !== 'pending') return
    patchTurn(turn.id, { actionBusy: true, actionMsg: undefined })
    try {
      const res = await api<{
        executed?: number
        saved?: number
        pending_count?: number
        errors?: string[]
      }>(`/api/v1/llm/actions/${encodeURIComponent(actionId)}/${decision}`, {
        method: 'POST',
        body: '{}',
      })
      if (!mountedRef.current) return
      if (decision === 'confirm') {
        const count = res.executed ?? turn.result.proposed_actions?.length ?? 0
        const msg = t('common.aiAsk.action.executed', { count })
        patchTurn(turn.id, { actionBusy: false, actionStatus: 'executed', actionMsg: msg })
        onToast?.(msg, res.errors?.length ? 'warning' : 'success')
        onChanged?.()
      } else if (decision === 'draft') {
        const count = res.saved ?? turn.result.proposed_actions?.length ?? 0
        const msg = t('common.aiAsk.action.drafted', { count })
        patchTurn(turn.id, { actionBusy: false, actionStatus: 'drafted', actionMsg: msg })
        onToast?.(msg, 'success')
        onChanged?.()
      } else {
        const msg = t('common.aiAsk.action.canceled')
        patchTurn(turn.id, { actionBusy: false, actionStatus: 'canceled', actionMsg: msg })
      }
    } catch (e: any) {
      if (!mountedRef.current) return
      const errMsg = e.message || t('common.aiAsk.action.failed')
      patchTurn(turn.id, { actionBusy: false, actionMsg: errMsg })
      onToast?.(errMsg, 'error')
    }
  }

  const handleNav = (hint: QANavHint) => {
    onNavigateHint(hint)
    onClose()
  }

  const renderWhatIfCard = (wf: WhatIfReport) => {
    const verdict = VERDICT_COLORS[wf.verdict] ? wf.verdict : 'caution'
    const verdictKey = `common.aiAsk.whatIf.verdict.${verdict}` as I18nKey
    const color = VERDICT_COLORS[verdict]
    const dealGrade = wf.deal_grade && DEAL_GRADE_COLORS[wf.deal_grade] ? wf.deal_grade : undefined
    const gradeKey = dealGrade ? (`common.aiAsk.whatIf.grade.${dealGrade}` as I18nKey) : undefined
    const bi = wf.budget_impact
    const curPct = Math.max(0, Math.min(100, Number(bi?.current_pct) || 0))
    const afterPct = Math.max(0, Math.min(100, Number(bi?.after_pct) || 0))
    const cur = wf.currency || 'CNY'
    return (
      <div className="rounded-lg border border-violet-500/30 bg-violet-500/[0.04] p-2.5 space-y-2 text-xs">
        <div className="flex flex-wrap items-center justify-between gap-1.5">
          <div className="flex flex-wrap items-center gap-1.5 min-w-0">
            <FluentBadge color={color} appearance="tint" className="shrink-0 !text-[10.5px]">
              {t(verdictKey)}
            </FluentBadge>
            {dealGrade && gradeKey && (
              <FluentBadge color={DEAL_GRADE_COLORS[dealGrade]} appearance="outline" className="shrink-0 !text-[10px]">
                {t(gradeKey)}
              </FluentBadge>
            )}
            <span className="font-semibold text-[var(--text)] break-words">
              {wf.headline}
            </span>
          </div>
          {wf.candidate?.annual_rtb ? (
            <FluentBadge color="brand" appearance="outline" className="tabular-nums shrink-0 !text-[10px]">
              {t('common.aiAsk.whatIf.annualRtb', { rtb: Math.round(wf.candidate.annual_rtb) })}
            </FluentBadge>
          ) : null}
        </div>

        <MarkdownContent
          content={wf.summary}
          className="text-[11.5px] text-[var(--text-secondary)]"
        />

        {bi && bi.monthly_budget > 0 && (
          <div className="rounded-md border border-[var(--border)] bg-[var(--surface)]/70 p-2 space-y-1">
            <div className="flex flex-wrap items-center justify-between gap-1.5 text-[11px]">
              <span className="text-[var(--text-muted)]">
                {t('common.aiAsk.whatIf.budgetImpact')}
              </span>
              <span className="font-mono tabular-nums font-medium text-[var(--text)]">
                {fmtMoney(bi.current_monthly, cur, lang)} → {fmtMoney(bi.after_monthly, cur, lang)}{' '}
                <span className={bi.will_exceed_budget ? 'text-red-500' : 'text-[var(--text-muted)]'}>
                  ({Math.round(bi.current_pct)}% → {Math.round(bi.after_pct)}%)
                </span>
              </span>
            </div>
            <div className="relative h-1.5 rounded-full bg-[var(--surface-2)] overflow-hidden">
              <div
                className={`absolute left-0 top-0 bottom-0 transition-all ${
                  bi.will_exceed_budget ? 'bg-red-500/80' : 'bg-violet-500/70'
                }`}
                style={{ width: `${afterPct}%` }}
              />
              <div
                className="absolute left-0 top-0 bottom-0 bg-[var(--accent)]"
                style={{ width: `${curPct}%` }}
              />
            </div>
          </div>
        )}

        {((wf.overlapping_assets && wf.overlapping_assets.length > 0) ||
          (wf.replaceable_candidates && wf.replaceable_candidates.length > 0)) && (
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 text-[11px]">
            {wf.overlapping_assets && wf.overlapping_assets.length > 0 && (
              <div className="rounded-md border border-[var(--border)] bg-[var(--surface)]/60 p-2 space-y-0.5">
                <div className="font-medium text-amber-600 dark:text-amber-400 inline-flex items-center gap-1">
                  <AlertTriangle className="w-3 h-3" />
                  <span>{t('common.aiAsk.whatIf.overlaps')}</span>
                </div>
                {wf.overlapping_assets.map((a, i) => (
                  <div key={i} className="text-[var(--text-secondary)]">
                    <span className="font-medium text-[var(--text)]">{a.name}</span>
                    {a.reason ? ` · ${a.reason}` : ''}
                  </div>
                ))}
              </div>
            )}
            {wf.replaceable_candidates && wf.replaceable_candidates.length > 0 && (
              <div className="rounded-md border border-[var(--border)] bg-[var(--surface)]/60 p-2 space-y-0.5">
                <div className="font-medium text-violet-600 dark:text-violet-400">
                  {t('common.aiAsk.whatIf.replaceable')}
                </div>
                {wf.replaceable_candidates.map((a, i) => (
                  <div key={i} className="text-[var(--text-secondary)]">
                    <span className="font-medium text-[var(--text)]">{a.name}</span>
                    {a.reason ? ` · ${a.reason}` : ''}
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        {wf.peer_comparisons && wf.peer_comparisons.length > 0 && (
          <div className="rounded-md border border-[var(--border)] bg-[var(--surface)]/65 overflow-hidden">
            <div className="px-2 py-1 border-b border-[var(--border)]/70 text-[10.5px] font-medium text-[var(--text-muted)]">
              {t('common.aiAsk.whatIf.peers')}
            </div>
            <div className="overflow-x-auto">
              <table className="w-full text-[11px] border-collapse">
                <tbody className="divide-y divide-[var(--border)]/60">
                  {wf.peer_comparisons.map((pc, i) => (
                    <tr key={i} className="align-top">
                      <td className="px-2 py-1 font-medium text-[var(--text)] whitespace-nowrap">
                        {pc.name}
                        {pc.specs && (
                          <div className="text-[10px] font-normal text-[var(--text-muted)]">{pc.specs}</div>
                        )}
                      </td>
                      <td className="px-2 py-1 text-right font-mono tabular-nums text-[var(--text-secondary)] whitespace-nowrap">
                        {pc.monthly_cost ? fmtMoney(pc.monthly_cost, cur, lang) : '—'}
                      </td>
                      <td className="px-2 py-1 text-right font-mono tabular-nums text-[var(--text-muted)] whitespace-nowrap">
                        {pc.util_pct !== undefined && pc.util_pct !== null && Number.isFinite(Number(pc.util_pct))
                          ? `${Number(pc.util_pct).toFixed(1).replace(/\.0$/, '')}%`
                          : '—'}
                      </td>
                      <td className="px-2 py-1 text-[var(--text-secondary)] min-w-[90px]">
                        {pc.note ||
                          (pc.vendor && !isDuplicateProviderBadge(pc.name, pc.vendor)
                            ? formatVendor(pc.vendor, lang)
                            : '')}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        )}

        {wf.trade_in_plan && (
          <div className="rounded-md border border-emerald-500/30 bg-emerald-500/[0.06] p-2 space-y-1 text-[11px]">
            <div className="flex flex-wrap items-center justify-between gap-1.5">
              <span className="font-medium text-emerald-700 dark:text-emerald-300 inline-flex items-center gap-1">
                <ArrowLeftRight className="w-3 h-3" />
                <span>{t('common.aiAsk.whatIf.tradeIn')}</span>
              </span>
              <span className="font-mono tabular-nums font-semibold text-emerald-700 dark:text-emerald-300">
                {t('common.aiAsk.whatIf.perMonth', {
                  amount: `${wf.trade_in_plan.net_monthly_delta >= 0 ? '+' : ''}${fmtMoney(wf.trade_in_plan.net_monthly_delta, cur, lang)}`,
                })}
                {wf.trade_in_plan.net_annual_rtb
                  ? ` (${t('common.aiAsk.whatIf.rtbPerYear', {
                      rtb: `${wf.trade_in_plan.net_annual_rtb >= 0 ? '+' : ''}${Math.round(wf.trade_in_plan.net_annual_rtb)}`,
                    })})`
                  : ''}
              </span>
            </div>
            {wf.trade_in_plan.replace_targets?.length > 0 && (
              <div className="flex flex-wrap items-center gap-1">
                {wf.trade_in_plan.replace_targets.map((tgt, i) => (
                  <FluentBadge key={i} color="success" appearance="outline" className="!text-[10px]">
                    {tgt}
                  </FluentBadge>
                ))}
                {wf.trade_in_plan.latest_cancel_date && (
                  <span className="text-[10px] font-mono tabular-nums text-[var(--text-muted)] ml-auto">
                    {t('common.aiAsk.whatIf.cancelBy', { date: wf.trade_in_plan.latest_cancel_date })}
                  </span>
                )}
              </div>
            )}
            {wf.trade_in_plan.summary && (
              <div className="text-[var(--text-secondary)] leading-snug">{wf.trade_in_plan.summary}</div>
            )}
          </div>
        )}

        {((wf.pros && wf.pros.length > 0) || (wf.cons && wf.cons.length > 0)) && (
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 text-[11px]">
            {wf.pros && wf.pros.length > 0 && (
              <div className="space-y-0.5">
                <div className="font-medium text-emerald-600 dark:text-emerald-400 inline-flex items-center gap-1">
                  <ThumbsUp className="w-3 h-3" />
                  <span>{t('common.aiAsk.whatIf.pros')}</span>
                </div>
                {wf.pros.map((p, i) => (
                  <div key={i} className="text-[var(--text-secondary)]">• {p}</div>
                ))}
              </div>
            )}
            {wf.cons && wf.cons.length > 0 && (
              <div className="space-y-0.5">
                <div className="font-medium text-red-600 dark:text-red-400 inline-flex items-center gap-1">
                  <ThumbsDown className="w-3 h-3" />
                  <span>{t('common.aiAsk.whatIf.cons')}</span>
                </div>
                {wf.cons.map((c, i) => (
                  <div key={i} className="text-[var(--text-secondary)]">• {c}</div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    )
  }

  const renderVisualBlock = (vis: QAVisual) => {
    const typ = String(vis.type || '').toLowerCase()
    const pts = (Array.isArray(vis.data) ? vis.data : [])
      .filter((p) => p && Number.isFinite(Number(p.value)))
      .map((p) => ({
        label: String(p.label ?? ''),
        value: Number(p.value),
        value2:
          p.value2 !== undefined && p.value2 !== null && Number.isFinite(Number(p.value2))
            ? Number(p.value2)
            : undefined,
      }))
    const hasSeries2 = pts.some((p) => p.value2 !== undefined)
    const unitSuffix = vis.unit ? ` ${vis.unit}` : ''
    const fmtXAxis = (v: any) => {
      const s = String(v ?? '')
      return s.length > 10 ? `${s.slice(0, 9)}…` : s
    }
    const tooltipStyle = {
      background: 'var(--surface-dialog)',
      border: '1px solid var(--border-strong)',
      borderRadius: 8,
      fontSize: 11,
      color: 'var(--text)',
    }

    if (typ === 'table' && vis.columns?.length && vis.rows?.length) {
      return (
        <div className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/70 overflow-hidden">
          {vis.title && (
            <div className="px-2.5 py-1.5 border-b border-[var(--border)]/70 flex items-center gap-1.5 text-[11px] font-semibold text-[var(--text)]">
              <BarChart3 className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
              <span className="truncate">{vis.title}</span>
            </div>
          )}
          <div className="overflow-x-auto">
            <table className="w-full text-[11px] border-collapse">
              <thead>
                <tr className="bg-[var(--surface-2)]/60 text-[var(--text-muted)]">
                  {vis.columns.map((c, idx) => (
                    <th key={idx} className="px-2.5 py-1.5 text-left font-medium whitespace-nowrap">
                      {c}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border)]/60">
                {vis.rows.map((r, rIdx) => (
                  <tr key={rIdx}>
                    {r.map((cell, cIdx) => (
                      <td
                        key={cIdx}
                        className={`px-2.5 py-1.5 whitespace-nowrap ${
                          cIdx === 0 ? 'font-medium text-[var(--text)]' : 'text-[var(--text-secondary)] tabular-nums'
                        }`}
                      >
                        {cell}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )
    }

    if (pts.length === 0) return null
    if (typ === 'pie' && pts.every((p) => p.value <= 0)) return null

    const series1Name = vis.series_name || t('common.aiAsk.visualValue')
    const series2Name = vis.series2_name || t('common.aiAsk.visualCompare')

    return (
      <div className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/70 p-2.5 space-y-1.5">
        {(vis.title || vis.unit) && (
          <div className="flex items-center justify-between gap-2 text-[11px]">
            <span className="inline-flex items-center gap-1.5 font-semibold text-[var(--text)] min-w-0 truncate">
              <BarChart3 className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
              <span className="truncate">{vis.title || t('common.aiAsk.visualChart')}</span>
            </span>
            {vis.unit && (
              <span className="text-[10px] font-mono text-[var(--text-muted)] shrink-0">{vis.unit}</span>
            )}
          </div>
        )}
        <div className="h-[175px] w-full">
          <ResponsiveContainer width="100%" height="100%">
            {typ === 'line' ? (
              <LineChart data={pts} margin={{ top: 6, right: 8, left: 0, bottom: 2 }}>
                <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
                <XAxis
                  dataKey="label"
                  tickFormatter={fmtXAxis}
                  interval="preserveStartEnd"
                  tick={{ fontSize: 10, fill: 'var(--text-muted)' }}
                  axisLine={false}
                  tickLine={false}
                />
                <YAxis
                  width={42}
                  tickFormatter={fmtCompactTick}
                  tick={{ fontSize: 10, fill: 'var(--text-muted)' }}
                  axisLine={false}
                  tickLine={false}
                />
                <Tooltip
                  contentStyle={tooltipStyle}
                  labelStyle={{ color: 'var(--text-muted)', marginBottom: 2 }}
                  itemStyle={{ color: 'var(--text)' }}
                  formatter={(value: any, name: any) => [`${value}${unitSuffix}`, hasSeries2 ? String(name) : '']}
                />
                <Line
                  type="monotone"
                  dataKey="value"
                  name={series1Name}
                  stroke="#e05a47"
                  strokeWidth={2}
                  dot={{ r: 2.5 }}
                />
                {hasSeries2 && (
                  <Line
                    type="monotone"
                    dataKey="value2"
                    name={series2Name}
                    stroke="#8b5cf6"
                    strokeWidth={2}
                    dot={{ r: 2.5 }}
                  />
                )}
              </LineChart>
            ) : typ === 'pie' ? (
              <PieChart>
                <Tooltip
                  contentStyle={tooltipStyle}
                  itemStyle={{ color: 'var(--text)' }}
                  formatter={(value: any) => [`${value}${unitSuffix}`, '']}
                />
                <Pie
                  data={pts}
                  dataKey="value"
                  nameKey="label"
                  cx="50%"
                  cy="50%"
                  innerRadius={40}
                  outerRadius={66}
                  paddingAngle={2}
                >
                  {pts.map((_, idx) => (
                    <Cell key={idx} fill={CHART_COLORS[idx % CHART_COLORS.length]} />
                  ))}
                </Pie>
              </PieChart>
            ) : (
              <BarChart data={pts} margin={{ top: 6, right: 8, left: 0, bottom: 2 }}>
                <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
                <XAxis
                  dataKey="label"
                  tickFormatter={fmtXAxis}
                  interval="preserveStartEnd"
                  tick={{ fontSize: 10, fill: 'var(--text-muted)' }}
                  axisLine={false}
                  tickLine={false}
                />
                <YAxis
                  width={42}
                  tickFormatter={fmtCompactTick}
                  tick={{ fontSize: 10, fill: 'var(--text-muted)' }}
                  axisLine={false}
                  tickLine={false}
                />
                <Tooltip
                  contentStyle={tooltipStyle}
                  labelStyle={{ color: 'var(--text-muted)', marginBottom: 2 }}
                  itemStyle={{ color: 'var(--text)' }}
                  formatter={(value: any, name: any) => [`${value}${unitSuffix}`, hasSeries2 ? String(name) : '']}
                />
                <Bar
                  dataKey="value"
                  name={series1Name}
                  fill="#e05a47"
                  radius={[4, 4, 0, 0]}
                />
                {hasSeries2 && (
                  <Bar
                    dataKey="value2"
                    name={series2Name}
                    fill="#8b5cf6"
                    radius={[4, 4, 0, 0]}
                  />
                )}
              </BarChart>
            )}
          </ResponsiveContainer>
        </div>
        {typ === 'pie' && (
          <div className="flex flex-wrap gap-x-3 gap-y-1 pt-0.5 text-[10.5px] text-[var(--text-secondary)]">
            {pts.map((p, idx) => (
              <span key={idx} className="inline-flex items-center gap-1 tabular-nums">
                <span
                  className="w-2 h-2 rounded-full shrink-0"
                  style={{ background: CHART_COLORS[idx % CHART_COLORS.length] }}
                />
                <span className="truncate max-w-[110px]">{p.label}</span>
                <span className="text-[var(--text-muted)]">{p.value}{unitSuffix}</span>
              </span>
            ))}
          </div>
        )}
      </div>
    )
  }

  const renderProposedActions = (turn: ChatTurn) => {
    const actions = turn.result.proposed_actions
    if (!actions || actions.length === 0 || !turn.result.action_id) return null
    const canSaveDraft = actions.some((a) =>
      ['create_subscription', 'create_subscription_and_bill', 'add_bill', 'update_subscription'].includes(a.type)
    )
    const status = turn.actionStatus || 'pending'
    return (
      <div className="rounded-lg border border-amber-500/35 bg-amber-500/[0.06] p-2.5 space-y-2 text-xs">
        <div className="flex flex-wrap items-center justify-between gap-1.5">
          <span className="font-semibold text-amber-700 dark:text-amber-300">
            {t('common.aiAsk.action.title')}
          </span>
          {status !== 'pending' && (
            <FluentBadge
              appearance="tint"
              color={status === 'executed' ? 'success' : status === 'drafted' ? 'info' : 'neutral'}
              className="!text-[10px]"
            >
              {status === 'executed'
                ? t('common.aiAsk.action.statusExecuted')
                : status === 'drafted'
                  ? t('common.aiAsk.action.statusDrafted')
                  : t('common.aiAsk.action.statusCanceled')}
            </FluentBadge>
          )}
        </div>

        <div className="space-y-1.5">
          {actions.map((act, idx) => (
            <div
              key={idx}
              className="rounded-md border border-[var(--border)] bg-[var(--surface)]/75 p-2 space-y-1"
            >
              <div className="flex flex-wrap items-center gap-1.5">
                <FluentBadge appearance="outline" color="warning" className="!text-[10px] font-mono">
                  {act.type}
                </FluentBadge>
                <span className="font-medium text-[var(--text)]">
                  {act.summary || act.target_name || act.type}
                </span>
              </div>
              {act.diffs && act.diffs.length > 0 && (
                <div className="space-y-0.5 pl-1 text-[11px] font-mono">
                  {act.diffs.map((d, di) => (
                    <div key={di} className="flex flex-wrap items-center gap-1.5 text-[var(--text-secondary)]">
                      <span className="text-[var(--text-muted)]">{d.field}:</span>
                      <span className="line-through text-[var(--text-muted)]">{d.before || '—'}</span>
                      <span>→</span>
                      <span className="text-[var(--accent)] font-semibold">{d.after}</span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          ))}
        </div>

        {status === 'pending' && (
          <div className="flex flex-wrap items-center gap-2 pt-0.5">
            <button
              type="button"
              disabled={turn.actionBusy}
              onClick={() => void handleActionDecision(turn, 'confirm')}
              className="btn-primary !h-7 !min-h-0 !py-0 !px-3 text-[11px]"
            >
              <Check className="w-3 h-3" />
              <span>{t('common.aiAsk.action.confirm')}</span>
            </button>
            {canSaveDraft && (
              <button
                type="button"
                disabled={turn.actionBusy}
                onClick={() => void handleActionDecision(turn, 'draft')}
                className="btn-secondary !h-7 !min-h-0 !py-0 !px-3 text-[11px]"
              >
                <Inbox className="w-3 h-3" />
                <span>{t('common.aiAsk.action.saveDraft')}</span>
              </button>
            )}
            <button
              type="button"
              disabled={turn.actionBusy}
              onClick={() => void handleActionDecision(turn, 'cancel')}
              className="btn-secondary !h-7 !min-h-0 !py-0 !px-3 text-[11px] text-[var(--text-muted)]"
            >
              <Ban className="w-3 h-3" />
              <span>{t('common.aiAsk.action.cancel')}</span>
            </button>
          </div>
        )}

        {turn.actionMsg && status !== 'pending' && (
          <div className="text-[11px] text-[var(--text-muted)]">{turn.actionMsg}</div>
        )}
        {turn.actionMsg && status === 'pending' && (
          <div className="text-[11px] text-red-600 dark:text-red-400">{turn.actionMsg}</div>
        )}
      </div>
    )
  }

  return (
    <Modal
      open={open}
      onClose={() => !busy && onClose()}
      title={t('common.aiAsk.title')}
      maxWidth="max-w-2xl"
      bodyClassName="flex-1 min-h-0 flex flex-col overflow-hidden p-0"
      headerAction={
        history.length > 0 ? (
          <button
            type="button"
            onClick={handleReset}
            disabled={busy}
            className="btn-subtle !h-7 !py-0 !px-2 text-[11px] whitespace-nowrap shrink-0 border border-[var(--border)]/80 hover:border-[var(--border-strong)] disabled:opacity-50"
            title={t('common.aiAsk.newChat')}
          >
            <RotateCcw className="w-3.5 h-3.5 shrink-0" />
            <span>{t('common.aiAsk.newChat')}</span>
          </button>
        ) : undefined
      }
    >
      <div className="h-[min(560px,74dvh)] sm:h-[min(600px,74dvh)] flex flex-col">
        {/* Scrollable chat pane */}
        <div className="flex-1 min-h-0 overflow-y-auto px-4 py-4 sm:px-5 sm:py-5">
          {history.length === 0 && !pendingTurn && (
            <div className="h-full flex flex-col items-center justify-center text-center space-y-5">
              <div className="w-11 h-11 rounded-xl bg-violet-500/12 border border-violet-500/25 flex items-center justify-center">
                <Sparkles className="w-5 h-5 text-violet-500" />
              </div>
              <div className="text-sm font-medium text-[var(--text)]">
                {t('common.aiAsk.emptyTitle')}
              </div>
              <div className="w-full max-w-lg grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-left">
                {starters.map((s) => (
                  <button
                    key={s}
                    type="button"
                    disabled={busy}
                    onClick={() => void submitMessage(s)}
                    className="px-3 py-2.5 rounded-lg text-xs leading-snug border border-[var(--border)] bg-[var(--surface-2)]/45 hover:border-[var(--accent)]/50 hover:bg-[var(--surface-2)]/80 hover:text-[var(--accent)] transition-colors cursor-pointer disabled:opacity-50"
                  >
                    {s}
                  </button>
                ))}
              </div>
            </div>
          )}

          {(history.length > 0 || pendingTurn) && (
            <div className="space-y-3">
              {history.map((turn, turnIdx) => {
                const intent = INTENT_COLORS[turn.result.intent] ? turn.result.intent : 'qa'
                const intentKey = `common.aiAsk.intent.${intent}` as I18nKey
                const intentColor = INTENT_COLORS[intent]
                const isLastTurn = turnIdx === history.length - 1
                const followUps =
                  isLastTurn && !busy && !pendingTurn && Array.isArray(turn.result.suggestions)
                    ? turn.result.suggestions.filter(Boolean).slice(0, 3)
                    : []
                return (
                  <div key={turn.id} className="space-y-1.5">
                    {/* User bubble */}
                    <div className="flex justify-end">
                      <div className="max-w-[88%] rounded-2xl rounded-br-sm bg-[var(--accent-soft)]/70 border border-[var(--accent)]/25 px-3 py-1.5 text-xs text-[var(--text)] break-words">
                        <span>{turn.message}</span>
                        {turn.imageCount > 0 && (
                          <span className="ml-1.5 text-[10px] text-[var(--text-muted)]">
                            ({t('subs.llm.withScreenshots', { count: turn.imageCount })})
                          </span>
                        )}
                      </div>
                    </div>

                    {/* Reasoning bar sits outside the assistant answer card */}
                    {turn.thought && (
                      <AIStreamStatus
                        lang={lang}
                        active={false}
                        thought={turn.thought}
                        elapsedSeconds={turn.thoughtSeconds}
                        compact
                      />
                    )}

                    {/* Assistant bubble */}
                    <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-2.5 sm:p-3 space-y-2">
                      <div className="flex items-center justify-between gap-2">
                        <FluentBadge appearance="tint" color={intentColor} className="!text-[10px]">
                          {t(intentKey)}
                        </FluentBadge>
                        <span className="text-[10px] font-mono text-[var(--text-muted)] shrink-0 truncate max-w-[60%]">
                          {turn.result.model}
                        </span>
                      </div>

                      <MarkdownContent
                        content={turn.result.answer}
                        className="text-xs text-[var(--text-secondary)]"
                      />

                      {turn.result.what_if && (() => {
                        const wf = sanitizeWhatIf(turn.result.what_if)
                        return wf ? renderWhatIfCard(wf) : null
                      })()}

                      {turn.result.visual && (() => {
                        const vis = sanitizeVisual(turn.result.visual)
                        return vis ? renderVisualBlock(vis) : null
                      })()}

                      {Array.isArray(turn.result.key_metrics) && turn.result.key_metrics.length > 0 && (
                        <div className="flex flex-wrap gap-1.5">
                          {turn.result.key_metrics.map((m, i) => (
                            <FluentBadge
                              key={i}
                              color="brand"
                              appearance="tint"
                              className="tabular-nums !text-[10.5px]"
                            >
                              {m.label}: {m.value}
                            </FluentBadge>
                          ))}
                        </div>
                      )}

                      {Array.isArray(turn.result.matched_items) && turn.result.matched_items.length > 0 && (
                        <div className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/65 divide-y divide-[var(--border)]/70">
                          {turn.result.matched_items.map((it, i) => (
                            <div
                              key={i}
                              className="px-2.5 py-1 flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 text-[11px]"
                            >
                              <div className="min-w-0 flex-1 break-words">
                                <span className="font-medium text-[var(--text)]">{it.name}</span>
                                {it.detail && (
                                  <span className="text-[var(--text-muted)] ml-1.5">{it.detail}</span>
                                )}
                              </div>
                              {it.amount && (
                                <span className="font-semibold tabular-nums text-[var(--text-secondary)] shrink-0 ml-auto">
                                  {it.amount}
                                </span>
                              )}
                            </div>
                          ))}
                        </div>
                      )}

                      {renderProposedActions(turn)}

                      {turn.result.suggested_nav && (
                        <div className="pt-0.5">
                          <button
                            type="button"
                            onClick={() => handleNav(turn.result.suggested_nav!)}
                            className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] inline-flex items-center gap-1"
                          >
                            <span>{turn.result.suggested_nav.label}</span>
                            <ArrowUpRight className="w-3 h-3" />
                          </button>
                        </div>
                      )}
                    </div>

                    {followUps.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                        <span className="text-[10.5px] text-[var(--text-muted)] mr-0.5 shrink-0">
                          {t('common.aiAsk.followUpLabel')}
                        </span>
                        {followUps.map((sug, si) => (
                          <button
                            key={si}
                            type="button"
                            onClick={() => void submitMessage(sug)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-[11px] border border-[var(--border)] bg-[var(--surface)]/75 text-[var(--text-secondary)] hover:border-[var(--accent)]/55 hover:text-[var(--accent)] hover:bg-[var(--accent-soft)]/30 transition-colors cursor-pointer"
                          >
                            <CornerDownRight className="w-3 h-3 shrink-0 opacity-75" />
                            <span>{sug}</span>
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                )
              })}

              {pendingTurn && (() => {
                const pt = pendingTurn.partial
                const hasPendingOutput = Boolean(
                  pendingTurn.answer ||
                  pt.intent ||
                  pt.what_if ||
                  pt.visual ||
                  (pt.key_metrics && pt.key_metrics.length > 0) ||
                  (pt.matched_items && pt.matched_items.length > 0)
                )
                const pendingIntent = pt.intent && INTENT_COLORS[pt.intent] ? pt.intent : undefined
                const stillStreamingProse =
                  !pt.what_if &&
                  !pt.visual &&
                  !(pt.key_metrics && pt.key_metrics.length > 0) &&
                  !(pt.matched_items && pt.matched_items.length > 0)
                return (
                  <div className="space-y-1.5">
                    <div className="flex justify-end">
                      <div className="max-w-[88%] rounded-2xl rounded-br-sm bg-[var(--accent-soft)]/70 border border-[var(--accent)]/25 px-3 py-1.5 text-xs text-[var(--text)] break-words">
                        <span>{pendingTurn.message}</span>
                        {pendingTurn.imageCount > 0 && (
                          <span className="ml-1.5 text-[10px] text-[var(--text-muted)]">
                            ({t('subs.llm.withScreenshots', { count: pendingTurn.imageCount })})
                          </span>
                        )}
                      </div>
                    </div>
                    <AIStreamStatus
                      lang={lang}
                      active
                      compact
                      stage={pendingTurn.stage}
                      stageLabel={pendingTurn.stageLabel}
                      thought={pendingTurn.thought}
                      hasOutput={hasPendingOutput}
                      chars={pendingTurn.chars}
                      startedAt={pendingTurn.startedAt}
                      onCancel={stopStream}
                    />
                    {hasPendingOutput && (
                      <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-2.5 sm:p-3 space-y-2">
                        {pendingIntent && (
                          <div className="flex items-center justify-between gap-2">
                            <FluentBadge appearance="tint" color={INTENT_COLORS[pendingIntent]} className="!text-[10px]">
                              {t(`common.aiAsk.intent.${pendingIntent}` as I18nKey)}
                            </FluentBadge>
                          </div>
                        )}
                        {pendingTurn.answer && (
                          <MarkdownContent
                            content={pendingTurn.answer}
                            streaming={stillStreamingProse}
                            className="text-xs text-[var(--text-secondary)]"
                          />
                        )}
                        {pt.what_if && pt.what_if.headline && renderWhatIfCard(pt.what_if)}
                        {pt.visual && renderVisualBlock(pt.visual)}
                        {Array.isArray(pt.key_metrics) && pt.key_metrics.length > 0 && (
                          <div className="flex flex-wrap gap-1.5">
                            {pt.key_metrics.map((m, i) => (
                              <FluentBadge
                                key={i}
                                color="brand"
                                appearance="tint"
                                className="tabular-nums !text-[10.5px]"
                              >
                                {m.label}: {m.value}
                              </FluentBadge>
                            ))}
                          </div>
                        )}
                        {Array.isArray(pt.matched_items) && pt.matched_items.length > 0 && (
                          <div className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/65 divide-y divide-[var(--border)]/70">
                            {pt.matched_items.map((it, i) => (
                              <div
                                key={i}
                                className="px-2.5 py-1 flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 text-[11px]"
                              >
                                <div className="min-w-0 flex-1 break-words">
                                  <span className="font-medium text-[var(--text)]">{it.name}</span>
                                  {it.detail && (
                                    <span className="text-[var(--text-muted)] ml-1.5">{it.detail}</span>
                                  )}
                                </div>
                                {it.amount && (
                                  <span className="font-semibold tabular-nums text-[var(--text-secondary)] shrink-0 ml-auto">
                                    {it.amount}
                                  </span>
                                )}
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                )
              })()}

              <div ref={listEndRef} />
            </div>
          )}
        </div>

        {/* Pinned bottom composer */}
        <div className="shrink-0 border-t border-[var(--border)] bg-[var(--surface-subtle)] px-3.5 py-3 sm:px-5 sm:py-3.5 space-y-2">
          {err && (
            <FluentInfoBar
              intent="error"
              title={t('common.aiAsk.failedTitle')}
              message={err}
            />
          )}

          {/* Attached screenshot thumbnails */}
          {images.length > 0 && (
            <div className="flex flex-wrap items-center gap-2">
              {images.map((img) => (
                <div
                  key={img.id}
                  className="relative h-12 w-14 rounded-md overflow-hidden border border-[var(--border)] bg-[var(--surface-2)]"
                >
                  <img src={img.previewUrl} alt={img.name} className="h-full w-full object-cover" />
                  <button
                    type="button"
                    title={t('subs.llm.removeScreenshot')}
                    aria-label={t('subs.llm.removeScreenshot')}
                    onClick={() => setImages((prev) => prev.filter((x) => x.id !== img.id))}
                    className="absolute top-0.5 right-0.5 h-4 w-4 rounded-full bg-black/70 text-white inline-flex items-center justify-center hover:bg-red-600 cursor-pointer"
                  >
                    <X className="w-2.5 h-2.5" />
                  </button>
                </div>
              ))}
            </div>
          )}

          {/* Composer with autocomplete popover */}
          <div className="relative">
            {acState.mode && acState.items.length > 0 && (
              <div
                style={{ backgroundColor: 'var(--surface-dialog)', boxShadow: 'var(--shadow-16)' }}
                className="absolute bottom-full left-0 right-0 mb-1.5 z-20 rounded-lg border border-[var(--border-strong)] backdrop-blur-2xl overflow-hidden max-h-64 flex flex-col"
              >
                <div className="px-2.5 py-1 border-b border-[var(--border)]/70 flex items-center justify-between gap-2 text-[10px] text-[var(--text-muted)] shrink-0">
                  <span>
                    {acState.mode === 'slash'
                      ? t('common.aiAsk.ac.commands')
                      : acState.mode === 'mention'
                        ? t('common.aiAsk.ac.entities')
                        : t('common.aiAsk.ac.suggestions')}
                  </span>
                  <span className="hidden sm:inline font-mono">{t('common.aiAsk.ac.hint')}</span>
                </div>
                <div className="overflow-y-auto py-1">
                  {acState.items.map((item, idx) => {
                    const active = idx === acIndex
                    const kindLabel =
                      item.kind === 'subscription'
                        ? t('common.aiAsk.ac.kind.subscription')
                        : item.kind === 'vendor'
                          ? t('common.aiAsk.ac.kind.vendor')
                          : item.kind === 'domain'
                            ? t('common.aiAsk.ac.kind.domain')
                            : ''
                    return (
                      <button
                        key={item.id}
                        type="button"
                        onMouseDown={(e) => {
                          e.preventDefault()
                        }}
                        onClick={() => applyAutocompleteItem(item)}
                        onMouseEnter={() => setAcIndex(idx)}
                        className={`w-full px-2.5 py-1.5 flex items-center gap-2 text-left text-xs transition-colors cursor-pointer ${
                          active
                            ? 'bg-[var(--accent-soft)]/70 text-[var(--text)]'
                            : 'text-[var(--text-secondary)] hover:bg-[var(--surface-hover)]'
                        }`}
                      >
                        {item.kind === 'command' ? null : item.kind === 'subscription' ? (
                          <Server className="w-3.5 h-3.5 text-sky-500 shrink-0" />
                        ) : item.kind === 'vendor' ? (
                          <Building2 className="w-3.5 h-3.5 text-violet-500 shrink-0" />
                        ) : item.kind === 'domain' ? (
                          <Globe className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
                        ) : (
                          <CornerDownRight className="w-3.5 h-3.5 text-[var(--text-muted)] shrink-0" />
                        )}
                        <span className={`font-medium truncate ${item.kind === 'command' ? 'w-[4.5rem] font-mono text-[var(--accent)] shrink-0' : 'text-[var(--text)]'}`}>
                          {item.label}
                        </span>
                        {(() => {
                          if (!item.detail) return null
                          const displayDetail =
                            item.kind === 'subscription' || item.kind === 'domain'
                              ? formatVendor(item.detail, lang)
                              : item.detail
                          if (!displayDetail || isDuplicateProviderBadge(item.label, displayDetail)) {
                            return null
                          }
                          return (
                            <span className="text-[11px] text-[var(--text-muted)] truncate flex-1">
                              {displayDetail}
                            </span>
                          )
                        })()}
                        {kindLabel && (
                          <FluentBadge appearance="outline" color="neutral" className="!text-[9.5px] shrink-0 ml-auto">
                            {kindLabel}
                          </FluentBadge>
                        )}
                      </button>
                    )
                  })}
                </div>
              </div>
            )}
            <form
              onSubmit={(e) => {
                e.preventDefault()
                void submitMessage()
              }}
              className="flex items-center gap-2"
            >
              {visionEnabled && (
                <>
                  <input
                    ref={fileRef}
                    type="file"
                    accept={ACCEPTED_IMAGE_TYPES.join(',')}
                    multiple
                    className="hidden"
                    onChange={(e) => {
                      const files = Array.from(e.target.files || [])
                      if (files.length > 0) void addFiles(files)
                      e.target.value = ''
                    }}
                  />
                  <button
                    type="button"
                    disabled={busy || images.length >= MAX_LLM_IMAGES}
                    onClick={() => fileRef.current?.click()}
                    title={t('common.aiAsk.attachImage')}
                    aria-label={t('common.aiAsk.attachImage')}
                    className="btn-secondary !h-9 sm:!h-10 !w-9 sm:!w-10 !min-h-0 !p-0 justify-center shrink-0"
                  >
                    <ImagePlus className="w-4 h-4" />
                  </button>
                </>
              )}
              <input
                ref={inputRef}
                type="text"
                maxLength={2000}
                className="input !h-9 sm:!h-10 !min-h-0 flex-1 text-xs sm:text-sm"
                placeholder={t('common.aiAsk.placeholder')}
                value={message}
                disabled={busy}
                onChange={(e) => {
                  const val = e.target.value
                  setMessage(val)
                  setCaretPos(e.target.selectionStart ?? val.length)
                  setAcDismissedText(null)
                }}
                onClick={(e) => setCaretPos(e.currentTarget.selectionStart ?? e.currentTarget.value.length)}
                onKeyUp={(e) => setCaretPos(e.currentTarget.selectionStart ?? e.currentTarget.value.length)}
                onKeyDown={handleComposerKeyDown}
              />
              {busy ? (
                <button
                  type="button"
                  onClick={stopStream}
                  className="btn-secondary !h-9 sm:!h-10 !min-h-0 !py-0 px-3 sm:px-3.5 text-xs shrink-0 whitespace-nowrap text-red-600 dark:text-red-400 hover:!bg-red-500/10"
                >
                  <Square className="w-3 h-3 fill-current" />
                  <span>{t('common.aiStream.stop')}</span>
                </button>
              ) : (
                <button
                  type="submit"
                  disabled={!message.trim() && images.length === 0}
                  className="btn-primary !h-9 sm:!h-10 !min-h-0 !py-0 px-3 sm:px-3.5 text-xs shrink-0 whitespace-nowrap"
                >
                  <Send className="w-3.5 h-3.5" />
                  <span>{t('common.aiAsk.send')}</span>
                </button>
              )}
            </form>
          </div>
        </div>
      </div>
    </Modal>
  )
}

export type { PageKey, SettingsSection, InfraSection }
