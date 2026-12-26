import React, { useMemo } from 'react'
import { Lang, translate } from '../../i18n/dict'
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
  onClose,
}) => {
  const t = (k: string) => translate(lang, k)
  const currencyOptions = useMemo(() => getCurrencyOptions(lang), [lang])

  return (
    <Modal
      open={open}
      onClose={() => !saving && onClose()}
      title={editingId ? t('edit') : t('addSub')}
      subtitle={
        lang === 'zh'
          ? '填写周期金额与下次续费日，系统将自动折算基准币种月均摊。'
          : 'Enter billing amount and cycle to compute monthly amortization automatically.'
      }
      footer={
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            onClick={() => !saving && onClose()}
            disabled={saving}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            {t('cancel')}
          </button>
          <button
            type="submit"
            form="sub-edit-form"
            disabled={saving}
            className="btn-primary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            {saving ? t('loading') : t('save')}
          </button>
        </div>
      }
    >
      <form
        id="sub-edit-form"
        onSubmit={onSubmit}
        className="grid grid-cols-1 sm:grid-cols-2 gap-3.5 text-sm"
      >
        {!editingId && (
          <div className="sm:col-span-2 flex flex-wrap items-center gap-1.5 pb-2 border-b border-[var(--border)]">
            <span className="text-xs text-[var(--text-muted)] mr-1">{t('quickTemplates')}:</span>
            {TEMPLATES.map((tpl) => {
              const Icon = tpl.icon
              return (
                <button
                  key={tpl.key}
                  type="button"
                  onClick={() => onChange({ ...createEmptySubForm(), ...tpl.preset })}
                  className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full border border-[var(--border)] bg-[var(--surface-2)]/60 text-xs hover:border-[var(--accent)] hover:text-[var(--accent)] transition-colors cursor-pointer"
                >
                  <Icon className="w-3 h-3" />
                  <span>{lang === 'zh' ? tpl.labelZh : tpl.labelEn}</span>
                </button>
              )
            })}
          </div>
        )}

        <FormField label={lang === 'zh' ? '名称' : 'Name'} required>
          <input
            className="input"
            required
            value={form.name}
            onChange={(e) => onChange({ ...form, name: e.target.value })}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '厂商' : 'Vendor'}>
          <input
            className="input"
            value={form.vendor}
            onChange={(e) => onChange({ ...form, vendor: e.target.value })}
            placeholder="greencloudvps / OpenAI"
          />
        </FormField>

        <FormField label={lang === 'zh' ? '分类' : 'Category'}>
          <FluentSelect
            value={form.category}
            onChange={(v) => onChange({ ...form, category: v })}
            options={CATEGORIES.filter((c) => c !== 'all').map((c) => ({
              value: c,
              label: t(`cat_${c}`),
            }))}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '计费方式' : 'Billing Type'}>
          <FluentSelect
            value={form.billing_type}
            onChange={(v) => onChange({ ...form, billing_type: v })}
            options={[
              { value: 'fixed', label: lang === 'zh' ? '固定周期' : 'Fixed' },
              { value: 'prepaid', label: lang === 'zh' ? '预付' : 'Prepaid' },
              { value: 'usage', label: lang === 'zh' ? '按量' : 'Usage' },
              { value: 'metered', label: lang === 'zh' ? '计量' : 'Metered' },
            ]}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '金额' : 'Amount'}>
          <input
            className="input tabular-nums"
            type="number"
            step="0.01"
            min="0"
            value={form.amount}
            onChange={(e) => onChange({ ...form, amount: e.target.value })}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '币种' : 'Currency'}>
          <FluentSelect
            value={form.currency}
            onChange={(v) => onChange({ ...form, currency: v })}
            options={currencyOptions}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '续费周期' : 'Billing Cycle'}>
          <FluentSelect
            value={form.billing_cycle}
            onChange={(v) => onChange({ ...form, billing_cycle: v })}
            options={CYCLES.map((c) => ({ value: c, label: t(`cyc_${c}`) }))}
          />
        </FormField>

        {form.billing_cycle === 'custom' && (
          <FormField label={lang === 'zh' ? '自定义月数' : 'Custom Months'}>
            <input
              className="input tabular-nums"
              type="number"
              min="1"
              value={form.custom_cycle_months}
              onChange={(e) => onChange({ ...form, custom_cycle_months: e.target.value })}
            />
          </FormField>
        )}

        <FormField label={lang === 'zh' ? '下次续费日' : 'Next Renewal Date'}>
          <input
            className="input tabular-nums"
            type="date"
            value={form.next_renewal_date}
            onChange={(e) => onChange({ ...form, next_renewal_date: e.target.value })}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '状态' : 'Status'}>
          <FluentSelect
            value={form.status}
            onChange={(v) => onChange({ ...form, status: v })}
            options={[
              { value: 'active', label: lang === 'zh' ? '在用' : 'Active' },
              { value: 'paused', label: lang === 'zh' ? '暂停' : 'Paused' },
              { value: 'retired', label: lang === 'zh' ? '已停用' : 'Retired' },
            ]}
          />
        </FormField>

        <FormField label={lang === 'zh' ? '关联实体（节点名/域名/SIM）' : 'Linked Entity (node/domain/SIM)'}>
          <input
            className="input"
            value={form.linked_entity}
            onChange={(e) => onChange({ ...form, linked_entity: e.target.value })}
            placeholder="jp-tyo-01 / example.com"
          />
        </FormField>

        <FormField label={lang === 'zh' ? '标签（逗号分隔）' : 'Tags (comma separated)'}>
          <input
            className="input"
            value={form.tagsText}
            onChange={(e) => onChange({ ...form, tagsText: e.target.value })}
            placeholder="homelab, prod"
          />
        </FormField>

        {form.category === 'vps' && (
          <>
            <FormField label={lang === 'zh' ? '月流量上限 (GB)' : 'Monthly Traffic Quota (GB)'}>
              <input
                className="input tabular-nums"
                type="number"
                step="1"
                min="0"
                value={form.traffic_quota_gb}
                onChange={(e) => onChange({ ...form, traffic_quota_gb: e.target.value })}
              />
            </FormField>
            <div className="grid grid-cols-2 gap-2">
              <FormField label={lang === 'zh' ? '重置日' : 'Reset Day'}>
                <input
                  className="input tabular-nums"
                  type="number"
                  min="1"
                  max="31"
                  value={form.traffic_reset_day}
                  onChange={(e) => onChange({ ...form, traffic_reset_day: e.target.value })}
                />
              </FormField>
              <FormField label={lang === 'zh' ? '统计方向' : 'Direction'}>
                <FluentSelect
                  value={form.traffic_mode}
                  onChange={(v) => onChange({ ...form, traffic_mode: v })}
                  options={[
                    { value: 'both', label: lang === 'zh' ? '双向' : 'Both' },
                    { value: 'tx', label: lang === 'zh' ? '出站' : 'Outbound' },
                    { value: 'rx', label: lang === 'zh' ? '入站' : 'Inbound' },
                    { value: 'max', label: lang === 'zh' ? '单边最大值' : 'Max side' },
                  ]}
                />
              </FormField>
            </div>
          </>
        )}

        <div className="sm:col-span-2 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 px-3.5 py-2.5">
          <FluentToggle
            id="auto_renew"
            checked={Boolean(form.auto_renew)}
            onChange={(checked) => onChange({ ...form, auto_renew: checked })}
            label={lang === 'zh' ? '自动续费' : 'Auto Renew'}
            description={
              lang === 'zh'
                ? '开启后将在日历与表格标记为「自动续」'
                : 'Marks this item as auto-renewing across dashboard and calendar'
            }
          />
        </div>

        <FormField className="sm:col-span-2" label={lang === 'zh' ? '备注' : 'Notes'}>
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
