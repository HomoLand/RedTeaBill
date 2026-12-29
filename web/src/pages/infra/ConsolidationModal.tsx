import React, { useEffect, useRef, useState } from 'react'
import { Sparkles, ArrowRight, ShieldCheck, AlertTriangle, Loader2 } from 'lucide-react'
import { Modal } from '../../components/Modal'
import { FluentBadge, type ToastFn } from '../../components/FluentUI'
import { api, fmtMoney } from '../../lib/api'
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
  const [err, setErr] = useState('')
  const reqIdRef = useRef(0)

  useEffect(() => {
    if (!open) {
      reqIdRef.current += 1
      setPlan(null)
      setErr('')
      setBusy(false)
    }
  }, [open])

  const run = async () => {
    if (busy) return
    const reqId = ++reqIdRef.current
    setBusy(true)
    setErr('')
    try {
      const res = await api<ConsolidationPlan>('/api/v1/llm/consolidate', {
        method: 'POST',
        body: JSON.stringify({ lang }),
      })
      if (reqId !== reqIdRef.current) return
      setPlan(res)
    } catch (e: any) {
      if (reqId !== reqIdRef.current) return
      const msg = e.message || t('infra.vps.consolidateFailed')
      setErr(msg)
      onToast?.(msg, 'error')
    } finally {
      if (reqId === reqIdRef.current) setBusy(false)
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
        {busy && (
          <div className="py-8 text-center text-[var(--text-muted)] inline-flex w-full items-center justify-center gap-2">
            <Loader2 className="w-4 h-4 animate-spin text-violet-500" />
            <span>{t('infra.vps.consolidateRunning')}</span>
          </div>
        )}
        {plan && !busy && (
          <>
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/50 p-3 space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-semibold text-[var(--text)]">
                  {t('infra.vps.consolidateAnnualSaving', {
                    amount: fmtMoney(plan.estimated_annual_saving, plan.currency || 'CNY', lang),
                  })}
                </span>
                {plan.estimated_annual_rtb && plan.estimated_annual_rtb > 0 ? (
                  <FluentBadge color="success" appearance="tint" className="tabular-nums !text-[10.5px]">
                    ≈ {plan.estimated_annual_rtb.toFixed(1)} RTB
                  </FluentBadge>
                ) : null}
              </div>
              <p className="text-[var(--text-secondary)] leading-relaxed">{plan.summary}</p>
              <div className="text-[10.5px] text-[var(--text-muted)] font-mono">{plan.model}</div>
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
          </>
        )}
      </div>
    </Modal>
  )
}
