import React, { useMemo } from 'react'
import { Lang, translate } from '../../i18n/dict'
import { getCurrencyOptions } from '../../lib/currencies'
import { Modal } from '../../components/Modal'
import { FluentSelect } from '../../components/FluentUI'
import { FormField } from '../../components/PagePrimitives'
import {
  BILL_CATEGORIES,
  round2,
  round4,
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
  onClose,
}) => {
  const t = (k: string) => translate(lang, k)
  const currencyOptions = useMemo(() => getCurrencyOptions(lang), [lang])

  const syncBaseFromPaid = (paidVal: number, cur = form.currency, rateStr = fxRate) => {
    if (cur === baseCur) return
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
        onFxChange(rate > 0 ? String(rate) : '', rate > 0 ? String(round2(amtNum * rate)) : '', false)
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
      rate > 0 ? String(rate) : '',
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
        ? String(round4(baseAmt / paid))
        : fxRate
    onFxChange(nextRate, val, true)
  }

  return (
    <Modal
      open={open}
      onClose={() => !saving && onClose()}
      title={
        editingId
          ? lang === 'zh' ? '编辑实付账单' : 'Edit Bill'
          : lang === 'zh' ? '记一笔实付账单' : 'Add Actual Bill'
      }
      subtitle={
        lang === 'zh'
          ? '可关联已有订阅或作为独立一次性支出记账'
          : 'Link to a subscription or record as a standalone expense'
      }
      maxWidth="max-w-xl"
      footer={
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            disabled={saving}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            {t('cancel')}
          </button>
          <button
            type="submit"
            form="bill-edit-form"
            disabled={saving}
            className="btn-primary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            {saving ? t('loading') : t('save')}
          </button>
        </div>
      }
    >
      <form
        id="bill-edit-form"
        onSubmit={onSubmit}
        className="grid grid-cols-1 sm:grid-cols-2 gap-3.5 text-sm"
      >
        <FormField
          className="sm:col-span-2"
          label={lang === 'zh' ? '关联订阅（可选）' : 'Linked Subscription (optional)'}
        >
          <FluentSelect
            value={form.subscription_id || 'standalone'}
            onChange={handleSubLink}
            options={[
              { value: 'standalone', label: lang === 'zh' ? '独立账单（不关联订阅）' : 'Standalone (no subscription)' },
              ...items.map((it) => ({ value: it.id, label: it.name })),
            ]}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '账单项目名称' : 'Title'} required>
          <input
            className="input"
            required
            value={form.title}
            onChange={(e) => onFormChange({ ...form, title: e.target.value })}
            placeholder={
              form.category === 'electricity'
                ? lang === 'zh' ? '2026-12 机房电费' : '2026-12 Homelab Electricity'
                : lang === 'zh' ? '例：SSL 证书续购' : 'e.g. SSL cert renewal'
            }
          />
        </FormField>

        <FormField label={lang === 'zh' ? '厂商' : 'Vendor'}>
          <input
            className="input"
            value={form.vendor}
            onChange={(e) => onFormChange({ ...form, vendor: e.target.value })}
            placeholder={
              form.category === 'electricity'
                ? lang === 'zh' ? '国家电网' : 'Power utility'
                : undefined
            }
          />
        </FormField>

        <FormField label={lang === 'zh' ? '分类' : 'Category'}>
          <FluentSelect
            value={form.category}
            onChange={(v) => onFormChange({ ...form, category: v })}
            options={BILL_CATEGORIES.filter((c) => c !== 'all').map((c) => ({
              value: c,
              label: t(`cat_${c}`),
            }))}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '币种' : 'Currency'}>
          <FluentSelect
            value={form.currency}
            onChange={handleCurrencyChange}
            options={currencyOptions}
          />
        </FormField>

        {form.category === 'electricity' && (
          <FormField
            className="sm:col-span-2"
            label={lang === 'zh' ? '耗电量 (kWh)' : 'Usage (kWh)'}
          >
            <input
              className="input tabular-nums"
              type="number"
              step="0.1"
              min="0"
              value={form.usage_kwh}
              onChange={(e) => onFormChange({ ...form, usage_kwh: e.target.value })}
              placeholder="296.4"
            />
          </FormField>
        )}

        <div className="sm:col-span-2 grid grid-cols-1 sm:grid-cols-3 gap-3">
          <FormField label={lang === 'zh' ? '原价' : 'List Amount'}>
            <input
              className="input tabular-nums"
              type="number"
              step="0.01"
              min="0"
              value={form.list_amount}
              onChange={(e) => handleListChange(e.target.value)}
            />
          </FormField>
          <FormField label={lang === 'zh' ? '优惠 / 抵扣' : 'Discount'}>
            <input
              className="input tabular-nums"
              type="number"
              step="0.01"
              min="0"
              value={form.discount_amount}
              onChange={(e) => handleDiscountChange(e.target.value)}
            />
          </FormField>
          <FormField label={lang === 'zh' ? '实付金额' : 'Paid Amount'}>
            <input
              className="input tabular-nums font-semibold"
              type="number"
              step="0.01"
              min="0"
              value={form.paid_amount}
              onChange={(e) => handlePaidChange(e.target.value)}
            />
          </FormField>
        </div>

        {form.currency !== baseCur && (
          <div className="sm:col-span-2 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 p-3 space-y-2.5">
            <div className="text-[11px] font-medium text-[var(--text-secondary)]">
              {lang === 'zh' ? '结算汇率锁定' : 'Locked Settlement FX'}
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label className="block text-[11px] text-[var(--text-muted)] mb-1">
                  {lang === 'zh'
                    ? `结算汇率 (1 ${form.currency} = ? ${baseCur})`
                    : `FX Rate (1 ${form.currency} = ? ${baseCur})`}
                </label>
                <input
                  className="input h-8 tabular-nums text-xs"
                  type="number"
                  step="0.0001"
                  min="0"
                  value={fxRate}
                  onChange={(e) => handleFxRateChange(e.target.value)}
                />
              </div>
              <div>
                <label className="block text-[11px] text-[var(--text-muted)] mb-1">
                  {lang === 'zh' ? `实扣本币金额 (${baseCur})` : `Settled Amount (${baseCur})`}
                </label>
                <input
                  className="input h-8 tabular-nums text-xs font-semibold"
                  type="number"
                  step="0.01"
                  min="0"
                  value={baseAmount}
                  onChange={(e) => handleBaseAmountChange(e.target.value)}
                />
              </div>
            </div>
            <div className="text-[10.5px] text-[var(--text-muted)]">
              {lang === 'zh'
                ? '默认按当前汇率锁定；如刷卡/支付宝实扣不同可直接改金额，入账后永不随汇率漂移。'
                : 'Locked at live rate by default; override if card settled differently. Never drifts later.'}
            </div>
          </div>
        )}

        <FormField label={lang === 'zh' ? '实付日期' : 'Paid Date'}>
          <input
            className="input tabular-nums"
            type="date"
            value={form.paid_date}
            onChange={(e) => onFormChange({ ...form, paid_date: e.target.value })}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '优惠说明（可选）' : 'Promo Note (optional)'}>
          <input
            className="input"
            value={form.promo_note}
            onChange={(e) => onFormChange({ ...form, promo_note: e.target.value })}
            placeholder={lang === 'zh' ? '例：黑五优惠 / 立减券' : 'e.g. Black Friday promo'}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '服务开始日（可选）' : 'Period Start (optional)'}>
          <input
            className="input tabular-nums"
            type="date"
            value={form.period_start}
            onChange={(e) => onFormChange({ ...form, period_start: e.target.value })}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '服务结束日（可选）' : 'Period End (optional)'}>
          <input
            className="input tabular-nums"
            type="date"
            value={form.period_end}
            onChange={(e) => onFormChange({ ...form, period_end: e.target.value })}
          />
        </FormField>

        <FormField className="sm:col-span-2" label={lang === 'zh' ? '备注' : 'Notes'}>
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
