import React, { useEffect, useRef, useState } from 'react'
import { RefreshCw, Sparkles, Loader2 } from 'lucide-react'
import { api, fmtMoney } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import { Modal } from '../../components/Modal'
import { FluentBadge, FluentInfoBar, FluentToggle } from '../../components/FluentUI'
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
  const [adviceErr, setAdviceErr] = useState('')
  const adviceReqIdRef = useRef(0)

  useEffect(() => {
    adviceReqIdRef.current++
    setAdvice(null)
    setAdviceErr('')
    setAdviceBusy(false)
  }, [target?.id])

  const loadAdvice = async () => {
    if (!target || adviceBusy) return
    const reqId = ++adviceReqIdRef.current
    setAdviceBusy(true)
    setAdviceErr('')
    try {
      const res = await api<RenewalAdviceResult>('/api/v1/llm/renewal-advice', {
        method: 'POST',
        body: JSON.stringify({ subscription_id: target.id, lang }),
      })
      if (reqId !== adviceReqIdRef.current) return
      setAdvice(res)
    } catch (e: any) {
      if (reqId !== adviceReqIdRef.current) return
      setAdviceErr(e.message || t('subs.renew.adviceFailed'))
    } finally {
      if (reqId === adviceReqIdRef.current) setAdviceBusy(false)
    }
  }

  const verdictStyle = (v: string) => {
    if (v === 'renew') return { color: 'success' as const, label: t('subs.renew.verdictRenew') }
    if (v === 'downgrade') return { color: 'warning' as const, label: t('subs.renew.verdictDowngrade') }
    if (v === 'cancel') return { color: 'danger' as const, label: t('subs.renew.verdictCancel') }
    return { color: 'info' as const, label: t('subs.renew.verdictReview') }
  }

  const syncBaseFromPaid = (paidVal: number) => {
    if (!target || target.currency === baseCur) return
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
        <div className="flex flex-wrap items-center justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            disabled={busy}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            {t('cancel')}
          </button>
          <button
            type="submit"
            form="renew-confirm-form"
            disabled={busy}
            className="btn-primary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
            <span>{busy ? t('renewing') : t('subs.renew.confirmBtn')}</span>
          </button>
        </div>
      }
    >
      {target && (
        <form id="renew-confirm-form" onSubmit={onSubmit} className="space-y-3.5 text-sm">
          <FluentInfoBar
            intent="info"
            title={t('subs.renew.infoTitle', { cycle: t(`cyc_${target.billing_cycle}`) })}
            message={t('subs.renew.infoMsg')}
          />

          {aiRenewalEnabled && (
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 space-y-2.5 text-xs">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 font-medium text-[var(--text-secondary)]">
                  <Sparkles className="w-3.5 h-3.5 text-violet-500" />
                  <span>{t('subs.renew.adviceTitle')}</span>
                </div>
                <button
                  type="button"
                  onClick={loadAdvice}
                  disabled={adviceBusy}
                  className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] inline-flex items-center gap-1"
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
              {adviceErr && (
                <div className="text-[11px] text-red-600 dark:text-red-400">{adviceErr}</div>
              )}
              {advice && (
                <div className="space-y-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-1.5">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <FluentBadge
                        color={verdictStyle(advice.verdict).color}
                        appearance="tint"
                        className="!text-[10px]"
                      >
                        {verdictStyle(advice.verdict).label}
                      </FluentBadge>
                      <span className="font-semibold text-[var(--text)]">{advice.headline}</span>
                    </div>
                    {advice.estimated_annual_saving > 0 && (
                      <span className="text-[11px] font-semibold text-emerald-600 dark:text-emerald-400 tabular-nums">
                        {t('subs.renew.adviceSaving', {
                          amount: fmtMoney(advice.estimated_annual_saving, advice.currency || baseCur, lang),
                        })}
                      </span>
                    )}
                  </div>
                  <p className="text-[11.5px] text-[var(--text-secondary)] leading-relaxed">
                    {advice.summary}
                  </p>
                  {Array.isArray(advice.reasons) && advice.reasons.length > 0 && (
                    <ul className="list-disc pl-4 space-y-0.5 text-[11px] text-[var(--text-muted)]">
                      {advice.reasons.map((r, i) => (
                        <li key={i}>{r}</li>
                      ))}
                    </ul>
                  )}
                  {advice.suggested_action && (
                    <div className="text-[11px] font-medium text-[var(--text-secondary)]">
                      {advice.suggested_action}
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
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
            <FormField label={t('subs.renew.paidLabel', { cur: target.currency })}>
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

          {target.currency !== baseCur && (
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 p-3 space-y-2.5">
              <div className="text-[11px] font-medium text-[var(--text-secondary)]">
                {t('bills.modal.fxTitle')}
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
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
              <div className="text-[10.5px] text-[var(--text-muted)]">{t('bills.modal.fxHint')}</div>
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

          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 px-3.5 py-2.5">
            <FluentToggle
              id="renew-update-default"
              checked={form.update_default_amount}
              onChange={(checked) => onFormChange({ ...form, update_default_amount: checked })}
              label={t('subs.renew.updateDefault')}
              description={t('subs.renew.updateDefaultDesc')}
            />
          </div>
        </form>
      )}
    </Modal>
  )
}
