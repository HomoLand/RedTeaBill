import React, { useEffect, useRef, useState } from 'react'
import { RefreshCw, Sparkles, Loader2 } from 'lucide-react'
import { apiStream, fmtMoney, isAbortError } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import { Modal } from '../../components/Modal'
import { FluentBadge, FluentToggle } from '../../components/FluentUI'
import { AIStreamStatus } from '../../components/AIStreamStatus'
import { MarkdownContent } from '../../components/MarkdownContent'
import { FormField } from '../../components/PagePrimitives'
import { formatRateInput, round2, roundRate, type RenewFormState, type SubscriptionItem } from './types'

interface RenewalAdviceResult {
  verdict: 'renew' | 'downgrade' | 'cancel' | 'review' | string
  headline: string
  summary: string
  reasons?: string[]
  suggested_action: string
  estimated_annual_saving: number
  currency: string
  model: string
}

interface RenewModalProps {
  lang: Lang
  target: SubscriptionItem | null
  baseCur: string
  aiRenewalEnabled?: boolean
  form: RenewFormState
  fxRate: string
  baseAmount: string
  busy: boolean
  onFormChange: (next: RenewFormState) => void
  onFxChange: (rate: string, baseAmt: string, dirty: boolean) => void
  onSubmit: (e: React.FormEvent) => void
  onClose: () => void
}

export const RenewModal: React.FC<RenewModalProps> = ({
  lang,
  target,
  baseCur,
  aiRenewalEnabled,
  form,
  fxRate,
  baseAmount,
  busy,
  onFormChange,
  onFxChange,
  onSubmit,
  onClose,
}) => {
  const { t } = createTranslator(lang)
  const [advice, setAdvice] = useState<RenewalAdviceResult | null>(null)
  const [adviceBusy, setAdviceBusy] = useState(false)
  const [streamAdvice, setStreamAdvice] = useState<Partial<RenewalAdviceResult> | null>(null)
  const [adviceErr, setAdviceErr] = useState('')
  const [streamState, setStreamState] = useState<{
    stage: string
    stageLabel: string
    thought: string
    chars: number
    startedAt: number
  } | null>(null)
  const [lastThought, setLastThought] = useState<{ text: string; seconds: number } | null>(null)
  const adviceReqIdRef = useRef(0)
  const adviceAbortRef = useRef<AbortController | null>(null)

  useEffect(() => {
    adviceReqIdRef.current++
    adviceAbortRef.current?.abort()
    adviceAbortRef.current = null
    setAdvice(null)
    setStreamAdvice(null)
    setAdviceErr('')
    setAdviceBusy(false)
    setStreamState(null)
    setLastThought(null)
    return () => {
      adviceReqIdRef.current++
      adviceAbortRef.current?.abort()
      adviceAbortRef.current = null
    }
  }, [target?.id])

  const loadAdvice = async () => {
    if (!target || adviceBusy) return
    const reqId = ++adviceReqIdRef.current
    const controller = new AbortController()
    adviceAbortRef.current = controller
    const startedAt = Date.now()
    let thoughtAcc = ''
    let previewAcc = ''
    setAdviceBusy(true)
    setAdviceErr('')
    setLastThought(null)
    setStreamAdvice(null)
    setStreamState({
      stage: 'thinking',
      stageLabel: t('common.aiStream.stage.thinking'),
      thought: '',
      chars: 0,
      startedAt,
    })
    try {
      const res = await apiStream<RenewalAdviceResult>(
        '/api/v1/llm/renewal-advice',
        {
          method: 'POST',
          body: JSON.stringify({ subscription_id: target.id, lang }),
          signal: controller.signal,
        },
        {
          onStage: (stage, label) => {
            if (reqId !== adviceReqIdRef.current || adviceAbortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, stage, stageLabel: label } : prev))
          },
          onThought: (delta) => {
            if (reqId !== adviceReqIdRef.current || adviceAbortRef.current !== controller) return
            thoughtAcc += delta
            setStreamState((prev) => (prev ? { ...prev, thought: thoughtAcc } : prev))
          },
          onAnswerDelta: (delta) => {
            if (reqId !== adviceReqIdRef.current || adviceAbortRef.current !== controller) return
            previewAcc += delta
            setStreamAdvice((prev) => ({ ...(prev || {}), summary: previewAcc }))
          },
          onPartial: (field, value, append) => {
            if (reqId !== adviceReqIdRef.current || adviceAbortRef.current !== controller) return
            if (field === 'verdict' && typeof value === 'string' && value.trim()) {
              const v = value.trim().toLowerCase()
              if (v === 'renew' || v === 'downgrade' || v === 'cancel' || v === 'review') {
                setStreamAdvice((prev) => ({ ...(prev || {}), verdict: v }))
              }
            } else if (field === 'headline' && typeof value === 'string' && value.trim()) {
              setStreamAdvice((prev) => ({ ...(prev || {}), headline: value.trim() }))
            } else if (field === 'suggested_action' && typeof value === 'string' && value.trim()) {
              setStreamAdvice((prev) => ({ ...(prev || {}), suggested_action: value.trim() }))
            } else if (field === 'reasons' && append && typeof value === 'string' && value.trim()) {
              const reason = value.trim()
              setStreamAdvice((prev) => {
                const cur = prev?.reasons || []
                if (cur.length >= 6) return prev
                return { ...(prev || {}), reasons: [...cur, reason] }
              })
            }
          },
          onProgress: (chars) => {
            if (reqId !== adviceReqIdRef.current || adviceAbortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, chars } : prev))
          },
        }
      )
      if (reqId !== adviceReqIdRef.current || adviceAbortRef.current !== controller) return
      setAdvice(res)
      setLastThought(
        thoughtAcc ? { text: thoughtAcc, seconds: Math.max(0.1, (Date.now() - startedAt) / 1000) } : null
      )
    } catch (e: any) {
      if (reqId !== adviceReqIdRef.current || adviceAbortRef.current !== controller || isAbortError(e)) return
      setAdviceErr(e.message || t('subs.renew.adviceFailed'))
    } finally {
      if (reqId === adviceReqIdRef.current && adviceAbortRef.current === controller) {
        adviceAbortRef.current = null
        setStreamState(null)
        setStreamAdvice(null)
        setAdviceBusy(false)
      }
    }
  }

  const verdictStyle = (v: string) => {
    if (v === 'renew') return { color: 'success' as const, label: t('subs.renew.verdictRenew') }
    if (v === 'downgrade') return { color: 'warning' as const, label: t('subs.renew.verdictDowngrade') }
    if (v === 'cancel') return { color: 'danger' as const, label: t('subs.renew.verdictCancel') }
    return { color: 'info' as const, label: t('subs.renew.verdictReview') }
  }

  const syncBaseFromPaid = (paidVal: number) => {
    if (!target || target.currency.toUpperCase() === baseCur.toUpperCase()) return
    const rate = Number(fxRate)
    if (Number.isFinite(paidVal) && paidVal >= 0 && Number.isFinite(rate) && rate > 0) {
      onFxChange(fxRate, String(round2(paidVal * rate)), false)
    }
  }

  const handleListChange = (val: string) => {
    const list = Number(val)
    const disc = Number(form.discount_amount)
    if (Number.isFinite(list) && list >= 0) {
      const d = Number.isFinite(disc) && disc >= 0 ? disc : 0
      const paid = Math.max(0, round2(list - d))
      onFormChange({ ...form, list_amount: val, paid_amount: String(paid) })
      syncBaseFromPaid(paid)
      return
    }
    onFormChange({ ...form, list_amount: val })
  }

  const handleDiscountChange = (val: string) => {
    const list = Number(form.list_amount)
    const disc = Number(val)
    if (Number.isFinite(list) && list >= 0 && Number.isFinite(disc) && disc >= 0) {
      const paid = Math.max(0, round2(list - disc))
      onFormChange({ ...form, discount_amount: val, paid_amount: String(paid) })
      syncBaseFromPaid(paid)
      return
    }
    onFormChange({ ...form, discount_amount: val })
  }

  const handlePaidChange = (val: string) => {
    const list = Number(form.list_amount)
    const paid = Number(val)
    const nextDisc =
      Number.isFinite(list) && list >= 0 && Number.isFinite(paid) && paid >= 0
        ? String(Math.max(0, round2(list - paid)))
        : form.discount_amount
    onFormChange({ ...form, paid_amount: val, discount_amount: nextDisc })
    if (Number.isFinite(paid) && paid >= 0) syncBaseFromPaid(paid)
  }

  const handleFxRateChange = (val: string) => {
    const rate = Number(val)
    const paid = Number(form.paid_amount)
    const nextBase =
      Number.isFinite(rate) && rate > 0 && Number.isFinite(paid) && paid >= 0
        ? String(round2(paid * rate))
        : baseAmount
    onFxChange(val, nextBase, true)
  }

  const handleBaseAmountChange = (val: string) => {
    const baseAmt = Number(val)
    const paid = Number(form.paid_amount)
    const nextRate =
      Number.isFinite(baseAmt) && baseAmt > 0 && Number.isFinite(paid) && paid > 0
        ? formatRateInput(roundRate(baseAmt / paid))
        : fxRate
    onFxChange(nextRate, val, true)
  }

  return (
    <Modal
      open={!!target}
      onClose={() => !busy && onClose()}
      title={t('subs.renew.title')}
      subtitle={
        target
          ? `${target.name} · ${t(`cyc_${target.billing_cycle}`)} · ${t('subs.renew.currentDue')} ${
              target.next_renewal_date || '-'
            }`
          : undefined
      }
      maxWidth="max-w-lg"
      footer={
        <div className="grid grid-cols-2 gap-2 w-full sm:flex sm:w-auto sm:items-center sm:justify-end">
          <button
            type="button"
            onClick={onClose}
            disabled={busy}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
          >
            {t('cancel')}
          </button>
          <button
            type="submit"
            form="renew-confirm-form"
            disabled={busy}
            className="btn-primary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
          >
            <RefreshCw className={`w-3.5 h-3.5 shrink-0 ${busy ? 'animate-spin' : ''}`} />
            <span>{busy ? t('renewing') : t('subs.renew.confirmBtn')}</span>
          </button>
        </div>
      }
    >
      {target && (
        <form id="renew-confirm-form" onSubmit={onSubmit} className="space-y-3 text-sm">
          {aiRenewalEnabled && (
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-2.5 sm:p-3 space-y-2 text-xs">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 font-medium text-[var(--text-secondary)] whitespace-nowrap min-w-0">
                  <Sparkles className="w-3.5 h-3.5 text-violet-500 shrink-0" />
                  <span className="truncate">{t('subs.renew.adviceTitle')}</span>
                </div>
                <button
                  type="button"
                  onClick={loadAdvice}
                  disabled={adviceBusy}
                  className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] inline-flex items-center gap-1 whitespace-nowrap shrink-0"
                >
                  {adviceBusy ? (
                    <Loader2 className="w-3 h-3 animate-spin" />
                  ) : (
                    <Sparkles className="w-3 h-3 text-violet-500" />
                  )}
                  <span>
                    {adviceBusy
                      ? t('subs.renew.adviceLoading')
                      : advice
                        ? t('subs.renew.adviceRerun')
                        : t('subs.renew.adviceBtn')}
                  </span>
                </button>
              </div>
              {(() => {
                const hasStreamAdvice = Boolean(
                  adviceBusy &&
                    streamAdvice &&
                    (streamAdvice.verdict ||
                      streamAdvice.headline ||
                      streamAdvice.summary ||
                      (streamAdvice.reasons && streamAdvice.reasons.length > 0) ||
                      streamAdvice.suggested_action)
                )
                const shownAdvice = hasStreamAdvice ? streamAdvice : advice
                return (
                  <>
                    {adviceBusy && streamState && (
                      <AIStreamStatus
                        lang={lang}
                        active
                        compact
                        stage={streamState.stage}
                        stageLabel={streamState.stageLabel}
                        thought={streamState.thought}
                        hasOutput={hasStreamAdvice}
                        chars={streamState.chars}
                        startedAt={streamState.startedAt}
                        onCancel={() => adviceAbortRef.current?.abort()}
                      />
                    )}
                    {!adviceBusy && lastThought && advice && (
                      <AIStreamStatus
                        lang={lang}
                        active={false}
                        compact
                        thought={lastThought.text}
                        elapsedSeconds={lastThought.seconds}
                      />
                    )}
                    {adviceErr && (
                      <div className="text-[11px] text-red-600 dark:text-red-400">{adviceErr}</div>
                    )}
                    {shownAdvice && (
                      <div className={`space-y-1.5 transition-opacity ${adviceBusy && !hasStreamAdvice ? 'opacity-50' : ''}`}>
                        {(shownAdvice.verdict || shownAdvice.headline || (typeof shownAdvice.estimated_annual_saving === 'number' && shownAdvice.estimated_annual_saving > 0)) && (
                          <div className="flex flex-wrap items-center justify-between gap-1.5">
                            <div className="flex flex-wrap items-center gap-1.5">
                              {shownAdvice.verdict && (
                                <FluentBadge
                                  color={verdictStyle(shownAdvice.verdict).color}
                                  appearance="tint"
                                  className="!text-[10px]"
                                >
                                  {verdictStyle(shownAdvice.verdict).label}
                                </FluentBadge>
                              )}
                              {shownAdvice.headline && (
                                <span className="font-semibold text-[var(--text)]">{shownAdvice.headline}</span>
                              )}
                            </div>
                            {!hasStreamAdvice && typeof shownAdvice.estimated_annual_saving === 'number' && shownAdvice.estimated_annual_saving > 0 && (
                              <span className="text-[11px] font-semibold text-emerald-600 dark:text-emerald-400 tabular-nums">
                                {t('subs.renew.adviceSaving', {
                                  amount: fmtMoney(shownAdvice.estimated_annual_saving, shownAdvice.currency || baseCur, lang),
                                })}
                              </span>
                            )}
                          </div>
                        )}
                        {shownAdvice.summary && (
                          <MarkdownContent
                            content={shownAdvice.summary}
                            streaming={hasStreamAdvice && !(shownAdvice.reasons && shownAdvice.reasons.length > 0)}
                            className="text-[11.5px] text-[var(--text-secondary)]"
                          />
                        )}
                        {Array.isArray(shownAdvice.reasons) && shownAdvice.reasons.length > 0 && (
                          <ul className="list-disc pl-4 space-y-0.5 text-[11px] text-[var(--text-muted)]">
                            {shownAdvice.reasons.map((r, i) => (
                              <li key={i}>{r}</li>
                            ))}
                          </ul>
                        )}
                        {shownAdvice.suggested_action && (
                          <div className="text-[11px] font-medium text-[var(--text-secondary)]">
                            {shownAdvice.suggested_action}
                          </div>
                        )}
                      </div>
                    )}
                  </>
                )
              })()}
            </div>
          )}

          <div className="grid grid-cols-2 sm:grid-cols-3 gap-2.5 sm:gap-3">
            <FormField label={t('subs.renew.listLabel', { cur: target.currency })}>
              <input
                className="input tabular-nums"
                type="number"
                step="any"
                min="0"
                value={form.list_amount}
                onChange={(e) => handleListChange(e.target.value)}
              />
            </FormField>
            <FormField label={t('subs.renew.discountLabel', { cur: target.currency })}>
              <input
                className="input tabular-nums"
                type="number"
                step="any"
                min="0"
                value={form.discount_amount}
                onChange={(e) => handleDiscountChange(e.target.value)}
              />
            </FormField>
            <FormField className="col-span-2 sm:col-span-1" label={t('subs.renew.paidLabel', { cur: target.currency })}>
              <input
                className="input tabular-nums font-semibold"
                type="number"
                step="any"
                min="0"
                value={form.paid_amount}
                onChange={(e) => handlePaidChange(e.target.value)}
              />
            </FormField>
          </div>

          {target.currency.toUpperCase() !== baseCur.toUpperCase() && (
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 p-2.5 sm:p-3 space-y-2">
              <div className="text-[11px] font-medium text-[var(--text-secondary)]">
                {t('bills.modal.fxTitle')}
              </div>
              <div className="grid grid-cols-2 gap-2.5 sm:gap-3">
                <div>
                  <label className="block text-[11px] text-[var(--text-muted)] mb-1">
                    {t('bills.modal.fxRateLabel', { from: target.currency, to: baseCur })}
                  </label>
                  <input
                    className="input h-8 tabular-nums text-xs"
                    type="number"
                    step="any"
                    min="0"
                    value={fxRate}
                    onChange={(e) => handleFxRateChange(e.target.value)}
                  />
                </div>
                <div>
                  <label className="block text-[11px] text-[var(--text-muted)] mb-1">
                    {t('bills.modal.fxBaseLabel', { cur: baseCur })}
                  </label>
                  <input
                    className="input h-8 tabular-nums text-xs font-semibold"
                    type="number"
                    step="any"
                    min="0"
                    value={baseAmount}
                    onChange={(e) => handleBaseAmountChange(e.target.value)}
                  />
                </div>
              </div>
            </div>
          )}

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <FormField label={t('bills.modal.paidDate')}>
              <input
                className="input tabular-nums"
                type="date"
                value={form.paid_date}
                onChange={(e) => onFormChange({ ...form, paid_date: e.target.value })}
              />
            </FormField>
            <FormField label={t('bills.modal.promoNote')}>
              <input
                className="input"
                value={form.promo_note}
                onChange={(e) => onFormChange({ ...form, promo_note: e.target.value })}
                placeholder={t('subs.renew.promoPh')}
              />
            </FormField>
          </div>

          <FormField label={t('subs.renew.noteLabel')}>
            <input
              className="input"
              value={form.notes}
              onChange={(e) => onFormChange({ ...form, notes: e.target.value })}
              placeholder={t('subs.renew.notePh')}
            />
          </FormField>

          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 px-3 py-2">
            <FluentToggle
              id="renew-update-default"
              checked={form.update_default_amount}
              onChange={(checked) => onFormChange({ ...form, update_default_amount: checked })}
              label={t('subs.renew.updateDefault')}
            />
          </div>
        </form>
      )}
    </Modal>
  )
}
