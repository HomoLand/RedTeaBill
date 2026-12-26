import React from 'react'
import { RefreshCw } from 'lucide-react'
import { Lang, translate } from '../../i18n/dict'
import { Modal } from '../../components/Modal'
import { FluentInfoBar, FluentToggle } from '../../components/FluentUI'
import { FormField } from '../../components/PagePrimitives'
import { round2, round4, type RenewFormState, type SubscriptionItem } from './types'

interface RenewModalProps {
  lang: Lang
  target: SubscriptionItem | null
  baseCur: string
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
  form,
  fxRate,
  baseAmount,
  busy,
  onFormChange,
  onFxChange,
  onSubmit,
  onClose,
}) => {
  const t = (k: string) => translate(lang, k)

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
        ? String(round4(baseAmt / paid))
        : fxRate
    onFxChange(nextRate, val, true)
  }

  return (
    <Modal
      open={!!target}
      onClose={() => !busy && onClose()}
      title={lang === 'zh' ? '记录续费并生成账单' : 'Record Renewal & Bill'}
      subtitle={
        target
          ? `${target.name} · ${t(`cyc_${target.billing_cycle}`)} · ${
              lang === 'zh' ? '当前到期' : 'Current due'
            } ${target.next_renewal_date || '-'}`
          : undefined
      }
      maxWidth="max-w-lg"
      footer={
        <div className="flex items-center justify-end gap-2">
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
            <span>
              {busy
                ? t('renewing')
                : lang === 'zh' ? '确认续费并入账' : 'Renew & Log Bill'}
            </span>
          </button>
        </div>
      }
    >
      {target && (
        <form id="renew-confirm-form" onSubmit={onSubmit} className="space-y-3.5 text-sm">
          <FluentInfoBar
            intent="info"
            title={
              lang === 'zh'
                ? `顺延「${t(`cyc_${target.billing_cycle}`)}」并写入实付账单`
                : `Advances 1 ${t(`cyc_${target.billing_cycle}`)} cycle & logs a bill`
            }
            message={
              lang === 'zh'
                ? '优惠与实付金额自动联动；默认不修改订阅原价，除非勾选下方同步开关。'
                : 'Discount & paid amount stay in sync. Default renewal price stays unchanged unless toggled below.'
            }
          />

          <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
            <FormField
              label={lang === 'zh' ? `计划原价 (${target.currency})` : `List (${target.currency})`}
            >
              <input
                className="input tabular-nums"
                type="number"
                step="0.01"
                min="0"
                value={form.list_amount}
                onChange={(e) => handleListChange(e.target.value)}
              />
            </FormField>
            <FormField
              label={lang === 'zh' ? `优惠 / 抵扣 (${target.currency})` : `Discount (${target.currency})`}
            >
              <input
                className="input tabular-nums"
                type="number"
                step="0.01"
                min="0"
                value={form.discount_amount}
                onChange={(e) => handleDiscountChange(e.target.value)}
              />
            </FormField>
            <FormField
              label={lang === 'zh' ? `本次实付 (${target.currency})` : `Paid (${target.currency})`}
            >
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

          {target.currency !== baseCur && (
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 p-3 space-y-2.5">
              <div className="text-[11px] font-medium text-[var(--text-secondary)]">
                {lang === 'zh' ? '结算汇率锁定' : 'Locked Settlement FX'}
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-[11px] text-[var(--text-muted)] mb-1">
                    {lang === 'zh'
                      ? `结算汇率 (1 ${target.currency} = ? ${baseCur})`
                      : `FX Rate (1 ${target.currency} = ? ${baseCur})`}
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

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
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
                placeholder={lang === 'zh' ? '例：BF20 / 支付宝立减' : 'e.g. BF20 / Cashback'}
              />
            </FormField>
          </div>

          <FormField label={lang === 'zh' ? '备注（可选）' : 'Note (optional)'}>
            <input
              className="input"
              value={form.notes}
              onChange={(e) => onFormChange({ ...form, notes: e.target.value })}
              placeholder={lang === 'zh' ? '例：年付续费 / 信用卡自动扣款' : 'e.g. Annual renewal'}
            />
          </FormField>

          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 px-3.5 py-2.5">
            <FluentToggle
              id="renew-update-default"
              checked={form.update_default_amount}
              onChange={(checked) => onFormChange({ ...form, update_default_amount: checked })}
              label={lang === 'zh' ? '同步更新订阅默认续费价' : 'Update subscription default price'}
              description={
                lang === 'zh'
                  ? '仅在永久涨价或换套餐时开启；临时折扣请保持关闭。'
                  : 'Turn on only for permanent price changes; keep off for one-time promos.'
              }
            />
          </div>
        </form>
      )}
    </Modal>
  )
}
