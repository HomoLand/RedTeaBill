import React, { useState } from 'react'
import { Coins } from 'lucide-react'
import { FluentSelect } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, fmtMoney } from '../../lib/api'
import { getCurrencyOptions } from '../../lib/currencies'
import { Lang, createTranslator } from '../../i18n'
import { computeLiveRate } from '../subscriptions/types'
import type { FXRateItem, GeneralSettings, NotifyFn } from './types'

interface GeneralTabProps {
  lang: Lang
  isAdmin: boolean
  general: GeneralSettings
  rates: FXRateItem[]
  setGeneral: React.Dispatch<React.SetStateAction<GeneralSettings>>
  onSaved: () => Promise<void>
  notify: NotifyFn
}

export const GeneralTab: React.FC<GeneralTabProps> = ({
  lang,
  isAdmin,
  general,
  rates,
  setGeneral,
  onSaved,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [saving, setSaving] = useState(false)
  const displayCur = general.display_currency || 'CNY'
  const accountingCur = general.accounting_currency || 'CNY'
  const budgetCur = general.monthly_budget_currency || accountingCur
  const budgetAmt = Number(general.monthly_budget) || 0

  const budgetConvertedPreview = (() => {
    if (budgetAmt <= 0 || budgetCur === displayCur) return ''
    const rate = computeLiveRate(rates, budgetCur, displayCur)
    if (rate <= 0) return ''
    return `≈ ${fmtMoney(budgetAmt * rate, displayCur, lang)}`
  })()

  const saveGeneral = async () => {
    setSaving(true)
    try {
      const payload: Record<string, any> = {
        display_currency: displayCur,
        accounting_currency: accountingCur,
        monthly_budget: budgetAmt,
        monthly_budget_currency: budgetCur,
      }
      if (isAdmin) {
        const rtPrice = Number(general.redtea_unit_price_cny)
        payload.redtea_unit_price_cny = rtPrice > 0 ? rtPrice : 4
      }
      await api('/api/v1/settings/general', {
        method: 'PUT',
        body: JSON.stringify(payload),
      })
      notify(t('settings.general.saved'), 'success')
      await onSaved()
    } catch (e: any) {
      notify(e.message || t('settings.general.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <SectionCard
      icon={Coins}
      title={t('settings.general.title')}
      subtitle={t('settings.general.subtitle')}
      bodyClassName="space-y-5 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <FormField
          label={t('settings.general.displayCurrency')}
          hint={t('settings.general.displayCurrencyHint')}
        >
          <FluentSelect
            value={displayCur}
            onChange={(val) => setGeneral({ ...general, display_currency: val })}
            options={getCurrencyOptions(lang, true, displayCur)}
          />
        </FormField>

        <FormField
          label={t('settings.general.accountingCurrency')}
          hint={t('settings.general.accountingCurrencyHint')}
        >
          <FluentSelect
            value={accountingCur}
            onChange={(val) => setGeneral({ ...general, accounting_currency: val })}
            options={getCurrencyOptions(lang, false, accountingCur)}
          />
        </FormField>

        <FormField
          className="sm:col-span-2"
          label={t('monthlyBudget')}
          hint={budgetConvertedPreview || undefined}
        >
          <div className="grid grid-cols-1 sm:grid-cols-[minmax(0,1fr)_190px] gap-2.5">
            <input
              className="input !h-9 !min-h-0 tabular-nums"
              type="number"
              step="any"
              min="0"
              value={general.monthly_budget}
              onChange={(e) =>
                setGeneral({ ...general, monthly_budget: Number(e.target.value) })
              }
            />
            <FluentSelect
              value={budgetCur}
              onChange={(val) => setGeneral({ ...general, monthly_budget_currency: val })}
              options={getCurrencyOptions(lang, true, budgetCur)}
            />
          </div>
        </FormField>

        <FormField
          label={t('settings.general.rtbPriceLabel')}
          hint={!isAdmin ? t('settings.general.rtbAdminOnlyHint') : undefined}
        >
          <input
            className="input !h-9 !min-h-0 tabular-nums disabled:opacity-60"
            type="number"
            step="any"
            min="0.1"
            disabled={!isAdmin}
            value={general.redtea_unit_price_cny ?? 4}
            onChange={(e) =>
              setGeneral({ ...general, redtea_unit_price_cny: Number(e.target.value) })
            }
          />
        </FormField>

        <FormField label={t('settings.general.rtbConvLabel')}>
          <div className="min-h-9 py-1.5 sm:py-0 sm:h-9 px-3 rounded-md border border-[var(--border)] bg-[var(--surface-2)]/50 flex items-center text-xs leading-snug text-[var(--text-secondary)] tabular-nums">
            {t('settings.general.rtbConvText', {
              price: Number(general.redtea_unit_price_cny || 4).toFixed(2),
              rate: Number(general.redtea_rate_to_usd || 1.8125).toFixed(2),
            })}
          </div>
        </FormField>
      </div>

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)] min-w-[160px] flex-1">
          {t('settings.general.budgetHint')}
        </span>
        <button
          type="button"
          onClick={saveGeneral}
          disabled={saving}
          className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs shrink-0 ml-auto"
        >
          {saving ? t('loading') : t('save')}
        </button>
      </div>
    </SectionCard>
  )
}
