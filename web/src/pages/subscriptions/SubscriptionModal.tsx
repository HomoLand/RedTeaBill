import React, { useMemo } from 'react'
import { Lang, createTranslator } from '../../i18n'
import { getCurrencyOptions } from '../../lib/currencies'
import { Modal } from '../../components/Modal'
import { FluentSelect, FluentToggle } from '../../components/FluentUI'
import { FormField } from '../../components/PagePrimitives'
import {
  CATEGORIES,
  CYCLES,
  TEMPLATES,
  createEmptySubForm,
  type SubFormState,
} from './types'

interface SubscriptionModalProps {
  lang: Lang
  open: boolean
  editingId: string | null
  form: SubFormState
  saving: boolean
  onChange: (next: SubFormState) => void
  onSubmit: (e: React.FormEvent) => void
  onSaveDraft?: () => void
  onClose: () => void
}

export const SubscriptionModal: React.FC<SubscriptionModalProps> = ({
  lang,
  open,
  editingId,
  form,
  saving,
  onChange,
  onSubmit,
  onSaveDraft,
  onClose,
}) => {
  const { t } = createTranslator(lang)
  const currencyOptions = useMemo(
    () => getCurrencyOptions(lang, true, form.currency),
    [lang, form.currency],
  )

  return (
    <Modal
      open={open}
      onClose={() => !saving && onClose()}
      title={editingId ? t('edit') : t('addSub')}
      footer={
        <div
          className={`gap-2 w-full sm:flex sm:w-auto sm:items-center sm:justify-end ${
            !editingId && onSaveDraft ? 'grid grid-cols-3' : 'grid grid-cols-2'
          }`}
        >
          <button
            type="button"
            onClick={() => !saving && onClose()}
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
            form="sub-edit-form"
            disabled={saving}
            className="btn-primary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
          >
            {saving ? t('loading') : t('save')}
          </button>
        </div>
      }
    >
      <form
        id="sub-edit-form"
        onSubmit={onSubmit}
        className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 sm:gap-3 text-sm"
      >
        {!editingId && (
          <div className="sm:col-span-2 flex items-center gap-1.5 pb-2 border-b border-[var(--border)] overflow-x-auto no-scrollbar sm:flex-wrap sm:overflow-visible">
            <span className="text-xs text-[var(--text-muted)] mr-0.5 shrink-0 whitespace-nowrap">{t('quickTemplates')}:</span>
            {TEMPLATES.map((tpl) => {
              const Icon = tpl.icon
              return (
                <button
                  key={tpl.key}
                  type="button"
                  onClick={() => onChange({ ...createEmptySubForm(), ...tpl.preset })}
                  className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full border border-[var(--border)] bg-[var(--surface-2)]/60 text-xs hover:border-[var(--accent)] hover:text-[var(--accent)] transition-colors cursor-pointer shrink-0 whitespace-nowrap"
                >
                  <Icon className="w-3 h-3" />
                  <span>{t(tpl.labelKey)}</span>
                </button>
              )
            })}
          </div>
        )}

        <FormField label={t('subs.modal.name')} required>
          <input
            className="input"
            required
            value={form.name}
            onChange={(e) => onChange({ ...form, name: e.target.value })}
          />
        </FormField>

        <FormField label={t('subs.modal.vendor')}>
          <input
            className="input"
            value={form.vendor}
            onChange={(e) => onChange({ ...form, vendor: e.target.value })}
            placeholder="greencloudvps / OpenAI"
          />
        </FormField>

        <FormField label={t('subs.modal.category')}>
          <FluentSelect
            value={form.category}
            onChange={(v) => onChange({ ...form, category: v })}
            options={CATEGORIES.filter((c) => c !== 'all').map((c) => ({
              value: c,
              label: t(`cat_${c}`),
            }))}
          />
        </FormField>

        <FormField label={t('subs.modal.billingType')}>
          <FluentSelect
            value={form.billing_type}
            onChange={(v) => onChange({ ...form, billing_type: v })}
            options={[
              { value: 'fixed', label: t('subs.modal.typeFixed') },
              { value: 'prepaid', label: t('subs.modal.typePrepaid') },
              { value: 'usage', label: t('subs.modal.typeUsage') },
              { value: 'metered', label: t('subs.modal.typeMetered') },
            ]}
          />
        </FormField>

        <div className="grid grid-cols-2 gap-2.5 sm:contents">
          <FormField label={t('subs.modal.amount')}>
            <input
              className="input tabular-nums"
              type="number"
              step="any"
              min="0"
              value={form.amount}
              onChange={(e) => onChange({ ...form, amount: e.target.value })}
            />
          </FormField>

          <FormField label={t('subs.modal.currency')}>
            <FluentSelect
              value={form.currency}
              onChange={(v) => onChange({ ...form, currency: v })}
              options={currencyOptions}
            />
          </FormField>
        </div>

        <div
          className={
            form.billing_cycle === 'custom'
              ? 'grid grid-cols-2 gap-2.5'
              : undefined
          }
        >
          <FormField label={t('subs.modal.cycle')}>
            <FluentSelect
              value={form.billing_cycle}
              onChange={(v) => onChange({ ...form, billing_cycle: v })}
              options={CYCLES.map((c) => ({ value: c, label: t(`cyc_${c}`) }))}
            />
          </FormField>

          {form.billing_cycle === 'custom' && (
            <FormField label={t('subs.modal.customMonths')}>
              <input
                className="input tabular-nums"
                type="number"
                min="1"
                value={form.custom_cycle_months}
                onChange={(e) => onChange({ ...form, custom_cycle_months: e.target.value })}
              />
            </FormField>
          )}
        </div>

        <FormField label={t('subs.modal.nextRenewal')}>
          <input
            className="input tabular-nums"
            type="date"
            value={form.next_renewal_date}
            onChange={(e) => onChange({ ...form, next_renewal_date: e.target.value })}
          />
        </FormField>

        <FormField label={t('subs.modal.status')}>
          <FluentSelect
            value={form.status}
            onChange={(v) => onChange({ ...form, status: v })}
            options={[
              { value: 'active', label: t('subs.plans.statusActive') },
              { value: 'paused', label: t('subs.plans.statusPaused') },
              { value: 'retired', label: t('subs.plans.statusRetired') },
            ]}
          />
        </FormField>

        <FormField label={t('subs.modal.linkedEntity')}>
          <input
            className="input"
            value={form.linked_entity}
            onChange={(e) => onChange({ ...form, linked_entity: e.target.value })}
            placeholder="i-bp1... / UUID / example.com"
          />
        </FormField>

        <FormField
          className={form.category === 'vps' ? undefined : 'sm:col-span-2'}
          label={t('subs.modal.tags')}
        >
          <input
            className="input"
            value={form.tagsText}
            onChange={(e) => onChange({ ...form, tagsText: e.target.value })}
            placeholder="homelab, prod"
          />
        </FormField>

        {form.category === 'vps' && (
          <>
            <FormField label={t('subs.modal.trafficQuota')}>
              <input
                className="input tabular-nums"
                type="number"
                step="any"
                min="0"
                placeholder={t('subs.modal.trafficQuotaPlaceholder')}
                value={form.traffic_quota_gb}
                onChange={(e) => onChange({ ...form, traffic_quota_gb: e.target.value })}
              />
            </FormField>
            <div className="grid grid-cols-2 gap-2.5">
              <FormField label={t('subs.modal.resetDay')}>
                <input
                  className="input tabular-nums"
                  type="number"
                  min="1"
                  max="31"
                  value={form.traffic_reset_day}
                  onChange={(e) => onChange({ ...form, traffic_reset_day: e.target.value })}
                />
              </FormField>
              <FormField label={t('subs.modal.direction')}>
                <FluentSelect
                  value={form.traffic_mode}
                  onChange={(v) => onChange({ ...form, traffic_mode: v })}
                  options={[
                    { value: 'both', label: t('subs.modal.dirBoth') },
                    { value: 'tx', label: t('subs.modal.dirTx') },
                    { value: 'rx', label: t('subs.modal.dirRx') },
                    { value: 'max', label: t('subs.modal.dirMax') },
                  ]}
                />
              </FormField>
            </div>
            <FormField label={t('subs.modal.promNode')}>
              <input
                className="input"
                value={form.prometheus_node}
                onChange={(e) => onChange({ ...form, prometheus_node: e.target.value })}
                placeholder="jp-tyo-01 / 10.0.1.5"
              />
            </FormField>
          </>
        )}

        <div className="sm:col-span-2 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 px-3 py-2">
          <FluentToggle
            id="auto_renew"
            checked={Boolean(form.auto_renew)}
            onChange={(checked) => onChange({ ...form, auto_renew: checked })}
            label={t('subs.modal.autoRenew')}
          />
        </div>

        <FormField className="sm:col-span-2" label={t('subs.modal.notes')}>
          <textarea
            className="input"
            rows={2}
            value={form.notes}
            onChange={(e) => onChange({ ...form, notes: e.target.value })}
          />
        </FormField>
      </form>
    </Modal>
  )
}
