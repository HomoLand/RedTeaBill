import React, { useMemo } from 'react'
import { Lang, createTranslator } from '../../i18n'
import { getCurrencyOptions } from '../../lib/currencies'
import { Modal } from '../../components/Modal'
import { FluentSelect } from '../../components/FluentUI'
import { FormField } from '../../components/PagePrimitives'
import {
  BILL_CATEGORIES,
  formatRateInput,
  round2,
  roundRate,
  type BillFormState,
  type SubscriptionItem,
} from './types'

interface BillModalProps {
  lang: Lang
  open: boolean
  editingId: string | null
  items: SubscriptionItem[]
  baseCur: string
  form: BillFormState
  fxRate: string
  baseAmount: string
  saving: boolean
  getLiveRate: (fromCur: string, toCur: string) => number
  onFormChange: (next: BillFormState) => void
  onFxChange: (rate: string, baseAmt: string, dirty: boolean) => void
  onSubmit: (e: React.FormEvent) => void
  onSaveDraft?: () => void
  onClose: () => void
}

export const BillModal: React.FC<BillModalProps> = ({
  lang,
  open,
  editingId,
  items,
  baseCur,
  form,
  fxRate,
  baseAmount,
  saving,
  getLiveRate,
  onFormChange,
  onFxChange,
  onSubmit,
  onSaveDraft,
  onClose,
}) => {
  const { t } = createTranslator(lang)
  const currencyOptions = useMemo(
    () => getCurrencyOptions(lang, true, form.currency),
    [lang, form.currency],
  )

  const syncBaseFromPaid = (paidVal: number, cur = form.currency, rateStr = fxRate) => {
    if (cur.toUpperCase() === baseCur.toUpperCase()) return
    const rate = Number(rateStr)
    if (Number.isFinite(paidVal) && paidVal >= 0 && Number.isFinite(rate) && rate > 0) {
      onFxChange(rateStr, String(round2(paidVal * rate)), false)
    }
  }

  const handleSubLink = (val: string) => {
    const subId = val === 'standalone' ? '' : val
    if (!editingId && subId) {
      const linked = items.find((it) => it.id === subId)
      if (linked) {
        const amtNum = Number(linked.amount ?? 0)
        const amt = String(amtNum)
        const cur = linked.currency || form.currency
        const rate = getLiveRate(cur, baseCur)
        onFormChange({
          ...form,
          subscription_id: subId,
          title: form.title.trim() ? form.title : linked.name,
          vendor: form.vendor.trim() ? form.vendor : linked.vendor || '',
          category: linked.category || form.category,
          currency: cur,
          list_amount: amt,
          discount_amount: '0',
          paid_amount: amt,
        })
        onFxChange(rate > 0 ? formatRateInput(rate) : '', rate > 0 ? String(round2(amtNum * rate)) : '', false)
        return
      }
    }
    onFormChange({ ...form, subscription_id: subId })
  }

  const handleCurrencyChange = (cur: string) => {
    onFormChange({ ...form, currency: cur })
    const rate = getLiveRate(cur, baseCur)
    const paid = Number(form.paid_amount)
    onFxChange(
      rate > 0 ? formatRateInput(rate) : '',
      rate > 0 && Number.isFinite(paid) && paid >= 0 ? String(round2(paid * rate)) : '',
      false,
    )
  }

  const handleListChange = (val: string) => {
    const list = Number(val)
    const disc = Number(form.discount_amount)
    const nextPaid =
      Number.isFinite(list) && list >= 0
        ? Math.max(0, round2(list - (Number.isFinite(disc) && disc >= 0 ? disc : 0)))
        : null
    onFormChange({
      ...form,
      list_amount: val,
      paid_amount: nextPaid !== null ? String(nextPaid) : form.paid_amount,
    })
    if (nextPaid !== null) syncBaseFromPaid(nextPaid)
  }

  const handleDiscountChange = (val: string) => {
    const list = Number(form.list_amount)
    const disc = Number(val)
    const nextPaid =
      Number.isFinite(list) && list >= 0 && Number.isFinite(disc) && disc >= 0
        ? Math.max(0, round2(list - disc))
        : null
    onFormChange({
      ...form,
      discount_amount: val,
      paid_amount: nextPaid !== null ? String(nextPaid) : form.paid_amount,
    })
    if (nextPaid !== null) syncBaseFromPaid(nextPaid)
  }

  const handlePaidChange = (val: string) => {
    const list = Number(form.list_amount)
    const paid = Number(val)
    onFormChange({
      ...form,
      paid_amount: val,
      discount_amount:
        Number.isFinite(list) && list >= 0 && Number.isFinite(paid) && paid >= 0
          ? String(Math.max(0, round2(list - paid)))
          : form.discount_amount,
    })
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
      open={open}
      onClose={() => !saving && onClose()}
      title={editingId ? t('bills.modal.editTitle') : t('bills.modal.addTitle')}
      maxWidth="max-w-xl"
      footer={
        <div
          className={`gap-2 w-full sm:flex sm:w-auto sm:items-center sm:justify-end ${
            !editingId && onSaveDraft ? 'grid grid-cols-3' : 'grid grid-cols-2'
          }`}
        >
          <button
            type="button"
            onClick={onClose}
            disabled={saving}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
          >
            {t('cancel')}
          </button>
          {!editingId && onSaveDraft && (
            <button
              type="button"
              onClick={onSaveDraft}
              disabled={saving}
              className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
            >
              {t('subs.draft.saveBtn')}
            </button>
          )}
          <button
            type="submit"
            form="bill-edit-form"
            disabled={saving}
            className="btn-primary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
          >
            {saving ? t('loading') : t('save')}
          </button>
        </div>
      }
    >
      <form
        id="bill-edit-form"
        onSubmit={onSubmit}
        className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 sm:gap-3 text-sm"
      >
        <FormField className="sm:col-span-2" label={t('bills.modal.linkedSub')}>
          <FluentSelect
            value={form.subscription_id || 'standalone'}
            onChange={handleSubLink}
            options={[
              { value: 'standalone', label: t('bills.modal.standaloneOption') },
              ...items.map((it) => ({ value: it.id, label: it.name })),
            ]}
          />
        </FormField>

        <FormField label={t('bills.modal.title')} required>
          <input
            className="input"
            required
            value={form.title}
            onChange={(e) => onFormChange({ ...form, title: e.target.value })}
            placeholder={
              form.category === 'electricity'
                ? t('bills.modal.titlePhElec')
                : t('bills.modal.titlePhDefault')
            }
          />
        </FormField>

        <FormField label={t('bills.modal.vendor')}>
          <input
            className="input"
            value={form.vendor}
            onChange={(e) => onFormChange({ ...form, vendor: e.target.value })}
            placeholder={form.category === 'electricity' ? t('bills.modal.vendorPhElec') : undefined}
          />
        </FormField>

        <FormField label={t('bills.modal.category')}>
          <FluentSelect
            value={form.category}
            onChange={(v) => onFormChange({ ...form, category: v })}
            options={BILL_CATEGORIES.filter((c) => c !== 'all').map((c) => ({
              value: c,
              label: t(`cat_${c}`),
            }))}
          />
        </FormField>

        <FormField label={t('bills.modal.currency')}>
          <FluentSelect
            value={form.currency}
            onChange={handleCurrencyChange}
            options={currencyOptions}
          />
        </FormField>

        {form.category === 'electricity' && (
          <FormField className="sm:col-span-2" label={t('bills.modal.usageKwh')}>
            <input
              className="input tabular-nums"
              type="number"
              step="any"
              min="0"
              value={form.usage_kwh}
              onChange={(e) => onFormChange({ ...form, usage_kwh: e.target.value })}
              placeholder="296.4"
            />
          </FormField>
        )}

        <div className="sm:col-span-2 grid grid-cols-2 sm:grid-cols-3 gap-2.5 sm:gap-3">
          <FormField label={t('bills.modal.listAmount')}>
            <input
              className="input tabular-nums"
              type="number"
              step="any"
              min="0"
              value={form.list_amount}
              onChange={(e) => handleListChange(e.target.value)}
            />
          </FormField>
          <FormField label={t('bills.modal.discount')}>
            <input
              className="input tabular-nums"
              type="number"
              step="any"
              min="0"
              value={form.discount_amount}
              onChange={(e) => handleDiscountChange(e.target.value)}
            />
          </FormField>
          <FormField className="col-span-2 sm:col-span-1" label={t('bills.modal.paidAmount')}>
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

        {form.currency.toUpperCase() !== baseCur.toUpperCase() && (
          <div className="sm:col-span-2 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 p-2.5 sm:p-3 space-y-2">
            <div className="text-[11px] font-medium text-[var(--text-secondary)]">
              {t('bills.modal.fxTitle')}
            </div>
            <div className="grid grid-cols-2 gap-2.5 sm:gap-3">
              <div>
                <label className="block text-[11px] text-[var(--text-muted)] mb-1">
                  {t('bills.modal.fxRateLabel', { from: form.currency, to: baseCur })}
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
            placeholder={t('bills.modal.promoPh')}
          />
        </FormField>

        <FormField label={t('bills.modal.periodStart')}>
          <input
            className="input tabular-nums"
            type="date"
            value={form.period_start}
            onChange={(e) => onFormChange({ ...form, period_start: e.target.value })}
          />
        </FormField>

        <FormField label={t('bills.modal.periodEnd')}>
          <input
            className="input tabular-nums"
            type="date"
            value={form.period_end}
            onChange={(e) => onFormChange({ ...form, period_end: e.target.value })}
          />
        </FormField>

        <FormField className="sm:col-span-2" label={t('bills.modal.notes')}>
          <textarea
            className="input"
            rows={2}
            value={form.notes}
            onChange={(e) => onFormChange({ ...form, notes: e.target.value })}
          />
        </FormField>
      </form>
    </Modal>
  )
}
