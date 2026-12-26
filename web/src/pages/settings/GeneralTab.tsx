import React from 'react'
import { Coins } from 'lucide-react'
import { FluentSelect } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, fmtCurrencyUnit } from '../../lib/api'
import { getCurrencyOptions } from '../../lib/currencies'
import { Lang, translate } from '../../i18n/dict'
import type { GeneralSettings, NotifyFn } from './types'

interface GeneralTabProps {
  lang: Lang
  general: GeneralSettings
  setGeneral: React.Dispatch<React.SetStateAction<GeneralSettings>>
  onSaved: () => Promise<void>
  notify: NotifyFn
}

export const GeneralTab: React.FC<GeneralTabProps> = ({
  lang,
  general,
  setGeneral,
  onSaved,
  notify,
}) => {
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'

  const saveGeneral = async () => {
    try {
      const rtPrice = Number(general.redtea_unit_price_cny)
      await api('/api/v1/settings/general', {
        method: 'PUT',
        body: JSON.stringify({
          base_currency: general.base_currency,
          monthly_budget: Number(general.monthly_budget) || 0,
          redtea_unit_price_cny: rtPrice > 0 ? rtPrice : 4,
        }),
      })
      notify(zh ? '常规与预算设置已保存' : 'General settings saved', 'success')
      await onSaved()
    } catch (e: any) {
      notify(e.message || (zh ? '保存失败' : 'Save failed'), 'error')
    }
  }

  return (
    <SectionCard
      icon={Coins}
      title={zh ? '常规与预算红线' : 'General & Budget'}
      subtitle={
        zh
          ? '所有跨币种账单将按汇率自动折算为基准币种展示。'
          : 'All multi-currency bills convert into the base currency automatically.'
      }
      bodyClassName="space-y-5 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <FormField label={zh ? '基准展示币种' : t('baseCurrency')}>
          <FluentSelect
            value={general.base_currency}
            onChange={(val) => setGeneral({ ...general, base_currency: val })}
            options={getCurrencyOptions(lang)}
          />
        </FormField>
        <FormField
          label={
            zh
              ? `月度总预算 (${fmtCurrencyUnit(general.base_currency, lang)})`
              : `${t('monthlyBudget')} (${fmtCurrencyUnit(general.base_currency, lang)})`
          }
        >
          <input
            className="input !h-9 !min-h-0 tabular-nums"
            type="number"
            step="10"
            min="0"
            value={general.monthly_budget}
            onChange={(e) =>
              setGeneral({ ...general, monthly_budget: Number(e.target.value) })
            }
          />
        </FormField>
        <FormField
          label={zh ? '红茶单价 (CNY / 瓶)' : 'RedTea Unit Price (CNY / bottle)'}
        >
          <input
            className="input !h-9 !min-h-0 tabular-nums"
            type="number"
            step="0.5"
            min="0.1"
            value={general.redtea_unit_price_cny ?? 4}
            onChange={(e) =>
              setGeneral({ ...general, redtea_unit_price_cny: Number(e.target.value) })
            }
          />
        </FormField>
        <FormField label={zh ? '当前红茶汇率换算' : 'Current RedTea Conversion'}>
          <div className="h-9 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/50 flex items-center text-xs text-[var(--text-secondary)] tabular-nums truncate">
            {zh
              ? `1 瓶红茶 = ¥${Number(general.redtea_unit_price_cny || 4).toFixed(2)} CNY · 1 USD ≈ ${Number(general.redtea_rate_to_usd || 1.8125).toFixed(2)} 瓶红茶`
              : `1 RTB = ¥${Number(general.redtea_unit_price_cny || 4).toFixed(2)} CNY · 1 USD ≈ ${Number(general.redtea_rate_to_usd || 1.8125).toFixed(2)} RTB`}
          </div>
        </FormField>
      </div>

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)]">
          {zh
            ? '设为 0 表示不启用月度预算告警上限。'
            : 'Set to 0 to disable the monthly budget cap.'}
        </span>
        <button
          type="button"
          onClick={saveGeneral}
          className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs shrink-0"
        >
          {t('save')}
        </button>
      </div>
    </SectionCard>
  )
}
