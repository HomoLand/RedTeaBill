import React, { useEffect, useRef, useState } from 'react'
import { Sparkles, ArrowRight, ShieldCheck, AlertTriangle, Loader2 } from 'lucide-react'
import { Modal } from '../../components/Modal'
import { FluentBadge, type ToastFn } from '../../components/FluentUI'
import { AIStreamStatus } from '../../components/AIStreamStatus'
import { MarkdownContent } from '../../components/MarkdownContent'
import { apiStream, fmtMoney, isAbortError } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'

interface ConsolidationMove {
  source_nodes: string[]
  target_node: string
  rationale: string
  monthly_saving: number
  safe_headroom: boolean
  projected_cpu_pct?: number
  projected_mem_pct?: number
  projected_disk_pct?: number
  projected_traffic_pct?: number
  latest_cancel_date?: string
}

interface ConsolidationPlan {
  summary: string
  moves: ConsolidationMove[]
  estimated_annual_saving: number
  estimated_annual_rtb?: number
  currency: string
  model: string
}

export const ConsolidationModal: React.FC<{
  lang: Lang
  open: boolean
  onClose: () => void
  onToast?: ToastFn
}> = ({ lang, open, onClose, onToast }) => {
  const { t } = createTranslator(lang)
  const [busy, setBusy] = useState(false)
  const [plan, setPlan] = useState<ConsolidationPlan | null>(null)
  const [streamPlan, setStreamPlan] = useState<{
    summary: string
    moves: (Omit<ConsolidationMove, 'safe_headroom'> & { safe_headroom?: boolean })[]
  } | null>(null)
  const [err, setErr] = useState('')
  const [streamState, setStreamState] = useState<{
    stage: string
    stageLabel: string
    thought: string
    chars: number
    startedAt: number
  } | null>(null)
  const [lastThought, setLastThought] = useState<{ text: string; seconds: number } | null>(null)
  const reqIdRef = useRef(0)
  const abortRef = useRef<AbortController | null>(null)

  useEffect(() => {
    if (!open) {
      reqIdRef.current += 1
      abortRef.current?.abort()
      abortRef.current = null
      setPlan(null)
      setStreamPlan(null)
      setErr('')
      setBusy(false)
      setStreamState(null)
      setLastThought(null)
    }
    return () => {
      reqIdRef.current += 1
      abortRef.current?.abort()
      abortRef.current = null
    }
  }, [open])

  const run = async () => {
    if (busy) return
    const reqId = ++reqIdRef.current
    const controller = new AbortController()
    abortRef.current = controller
    const startedAt = Date.now()
    let thoughtAcc = ''
    let previewAcc = ''
    setBusy(true)
    setErr('')
    setLastThought(null)
    setStreamPlan(null)
    setStreamState({
      stage: 'thinking',
      stageLabel: t('common.aiStream.stage.thinking'),
      thought: '',
      chars: 0,
      startedAt,
    })
    try {
      const res = await apiStream<ConsolidationPlan>(
        '/api/v1/llm/consolidate',
        {
          method: 'POST',
          body: JSON.stringify({ lang }),
          signal: controller.signal,
        },
        {
          onStage: (stage, label) => {
            if (reqId !== reqIdRef.current || abortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, stage, stageLabel: label } : prev))
          },
          onThought: (delta) => {
            if (reqId !== reqIdRef.current || abortRef.current !== controller) return
            thoughtAcc += delta
            setStreamState((prev) => (prev ? { ...prev, thought: thoughtAcc } : prev))
          },
          onAnswerDelta: (delta) => {
            if (reqId !== reqIdRef.current || abortRef.current !== controller) return
            previewAcc += delta
            setStreamPlan((prev) => ({ summary: previewAcc, moves: prev?.moves || [] }))
          },
          onPartial: (field, value, append) => {
            if (reqId !== reqIdRef.current || abortRef.current !== controller) return
            if (
              field === 'moves' &&
              append &&
              value &&
              typeof value === 'object' &&
              !Array.isArray(value)
            ) {
              const raw = value as Record<string, unknown>
              const targetNode = typeof raw.target_node === 'string' ? raw.target_node.trim() : ''
              const sourceNodes = Array.isArray(raw.source_nodes)
                ? raw.source_nodes.filter((x): x is string => typeof x === 'string' && x.trim().length > 0)
                : []
              if (!targetNode || sourceNodes.length === 0) return
              const move: Omit<ConsolidationMove, 'safe_headroom'> & { safe_headroom?: boolean } = {
                source_nodes: sourceNodes,
                target_node: targetNode,
                rationale: typeof raw.rationale === 'string' ? raw.rationale : '',
                monthly_saving:
                  typeof raw.monthly_saving === 'number' &&
                  Number.isFinite(raw.monthly_saving) &&
                  raw.monthly_saving >= 0
                    ? raw.monthly_saving
                    : 0,
                safe_headroom: typeof raw.safe_headroom === 'boolean' ? raw.safe_headroom : undefined,
              }
              setStreamPlan((prev) => {
                const cur = prev?.moves || []
                if (cur.length >= 8) return prev
                return { summary: prev?.summary || previewAcc, moves: [...cur, move] }
              })
            }
          },
          onProgress: (chars) => {
            if (reqId !== reqIdRef.current || abortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, chars } : prev))
          },
        }
      )
      if (reqId !== reqIdRef.current || abortRef.current !== controller) return
      setPlan(res)
      setLastThought(
        thoughtAcc ? { text: thoughtAcc, seconds: Math.max(0.1, (Date.now() - startedAt) / 1000) } : null
      )
    } catch (e: any) {
      if (reqId !== reqIdRef.current || abortRef.current !== controller || isAbortError(e)) return
      const msg = e.message || t('infra.vps.consolidateFailed')
      setErr(msg)
      onToast?.(msg, 'error')
    } finally {
      if (reqId === reqIdRef.current && abortRef.current === controller) {
        abortRef.current = null
        setStreamState(null)
        setStreamPlan(null)
        setBusy(false)
      }
    }
  }

  return (
    <Modal
      open={open}
      onClose={() => !busy && onClose()}
      title={t('infra.vps.consolidateTitle')}
      maxWidth="max-w-2xl"
      footer={
        <div className="grid grid-cols-2 sm:flex sm:w-auto sm:justify-end gap-2 w-full">
          <button
            type="button"
            onClick={onClose}
            disabled={busy}
            className="btn-secondary !h-9 justify-center"
          >
            {t('close')}
          </button>
          <button
            type="button"
            onClick={run}
            disabled={busy}
            className="btn-primary !h-9 justify-center inline-flex items-center gap-1.5"
          >
            {busy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Sparkles className="w-3.5 h-3.5" />}
            <span>{plan ? t('infra.vps.consolidateRerun') : t('infra.vps.consolidateRun')}</span>
          </button>
        </div>
      }
    >
      <div className="space-y-3 text-xs">
        {err && (
          <div className="rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-red-700 dark:text-red-300">
            {err}
          </div>
        )}
        {!plan && !busy && !err && (
          <div className="py-8 text-center text-[var(--text-muted)] space-y-2">
            <Sparkles className="w-6 h-6 mx-auto text-violet-500" />
            <p>{t('infra.vps.consolidateEmpty')}</p>
          </div>
        )}
        {busy && streamState && (
          <AIStreamStatus
            lang={lang}
            active
            compact
            stage={streamState.stage}
            stageLabel={streamState.stageLabel}
            thought={streamState.thought}
            hasOutput={Boolean(streamPlan && (streamPlan.summary || streamPlan.moves.length > 0))}
            chars={streamState.chars}
            startedAt={streamState.startedAt}
            onCancel={() => abortRef.current?.abort()}
          />
        )}
        {busy && streamPlan && (streamPlan.summary || streamPlan.moves.length > 0) && (
          <>
            {streamPlan.summary && (
              <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/50 p-3 space-y-2">
                <MarkdownContent
                  content={streamPlan.summary}
                  streaming={streamPlan.moves.length === 0}
                  className="text-xs text-[var(--text-secondary)]"
                />
              </div>
            )}
            {streamPlan.moves.length > 0 && (
              <div className="space-y-2">
                {streamPlan.moves.map((m, i) => (
                  <div
                    key={i}
                    className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/30 p-3 space-y-2"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-1.5 font-semibold text-[var(--text)]">
                        <span>{Array.isArray(m.source_nodes) ? m.source_nodes.join(', ') : ''}</span>
                        <ArrowRight className="w-3.5 h-3.5 text-[var(--text-muted)] shrink-0" />
                        <span className="text-[var(--accent)]">{m.target_node}</span>
                      </div>
                      {typeof m.safe_headroom === 'boolean' && (
                        <FluentBadge
                          color={m.safe_headroom ? 'success' : 'warning'}
                          appearance="tint"
                          className="!text-[10px] shrink-0"
                        >
                          <span className="inline-flex items-center gap-1">
                            {m.safe_headroom ? (
                              <ShieldCheck className="w-3 h-3" />
                            ) : (
                              <AlertTriangle className="w-3 h-3" />
                            )}
                            {m.safe_headroom
                              ? t('infra.vps.headroomSafe')
                              : t('infra.vps.headroomTight')}
                          </span>
                        </FluentBadge>
                      )}
                    </div>
                    {m.rationale && (
                      <p className="text-[var(--text-secondary)] leading-snug">{m.rationale}</p>
                    )}
                  </div>
                ))}
              </div>
            )}
          </>
        )}
        {plan && (!busy || !(streamPlan && (streamPlan.summary || streamPlan.moves.length > 0))) && (
          <div className={`space-y-3 transition-opacity ${busy ? 'opacity-60' : ''}`}>
            {!busy && lastThought && (
              <AIStreamStatus
                lang={lang}
                active={false}
                thought={lastThought.text}
                elapsedSeconds={lastThought.seconds}
                compact
              />
            )}
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/50 p-3 space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-semibold text-[var(--text)]">
                  {t('infra.vps.consolidateAnnualSaving', {
                    amount: fmtMoney(plan.estimated_annual_saving, plan.currency || 'CNY', lang),
                  })}
                </span>
                <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                  {plan.estimated_annual_rtb && plan.estimated_annual_rtb > 0 ? (
                    <FluentBadge color="success" appearance="tint" className="tabular-nums !text-[10.5px]">
                      ≈ {plan.estimated_annual_rtb.toFixed(1)} RTB
                    </FluentBadge>
                  ) : null}
                  {plan.model && (
                    <span className="text-[10px] text-[var(--text-muted)] font-mono truncate max-w-[160px]">
                      {plan.model}
                    </span>
                  )}
                </div>
              </div>
              <MarkdownContent
                content={plan.summary}
                className="text-xs text-[var(--text-secondary)]"
              />
            </div>

            {plan.moves.length === 0 ? (
              <div className="text-center text-[var(--text-muted)] py-3">
                {t('infra.vps.consolidateNoMoves')}
              </div>
            ) : (
              <div className="space-y-2">
                {plan.moves.map((m, i) => (
                  <div
                    key={i}
                    className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/30 p-3 space-y-2"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-1.5 font-semibold text-[var(--text)]">
                        <span>{m.source_nodes.join(', ')}</span>
                        <ArrowRight className="w-3.5 h-3.5 text-[var(--text-muted)] shrink-0" />
                        <span className="text-[var(--accent)]">{m.target_node}</span>
                      </div>
                      <FluentBadge
                        color={m.safe_headroom ? 'success' : 'warning'}
                        appearance="tint"
                        className="!text-[10px] shrink-0"
                      >
                        <span className="inline-flex items-center gap-1">
                          {m.safe_headroom ? (
                            <ShieldCheck className="w-3 h-3" />
                          ) : (
                            <AlertTriangle className="w-3 h-3" />
                          )}
                          {m.safe_headroom
                            ? t('infra.vps.headroomSafe')
                            : t('infra.vps.headroomTight')}
                        </span>
                      </FluentBadge>
                    </div>
                    <p className="text-[var(--text-secondary)] leading-snug">{m.rationale}</p>
                    <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] tabular-nums text-[var(--text-muted)] pt-1 border-t border-[var(--border)]/50">
                      <div className="flex flex-wrap gap-x-2.5 gap-y-0.5">
                        {typeof m.projected_cpu_pct === 'number' && Number.isFinite(m.projected_cpu_pct) && (
                          <span>CPU {m.projected_cpu_pct.toFixed(0)}%</span>
                        )}
                        {typeof m.projected_mem_pct === 'number' && Number.isFinite(m.projected_mem_pct) && (
                          <span>{t('infra.vps.projMem')} {m.projected_mem_pct.toFixed(0)}%</span>
                        )}
                        {typeof m.projected_disk_pct === 'number' && Number.isFinite(m.projected_disk_pct) && (
                          <span>{t('infra.vps.projDisk')} {m.projected_disk_pct.toFixed(0)}%</span>
                        )}
                        {typeof m.projected_traffic_pct === 'number' && Number.isFinite(m.projected_traffic_pct) && (
                          <span>{t('infra.vps.projTraffic')} {m.projected_traffic_pct.toFixed(0)}%</span>
                        )}
                      </div>
                      <span className="font-semibold text-emerald-600 dark:text-emerald-400">
                        -{fmtMoney(m.monthly_saving, plan.currency || 'CNY', lang)}{t('infra.vps.perMonthSuffix')}
                      </span>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </Modal>
  )
}
