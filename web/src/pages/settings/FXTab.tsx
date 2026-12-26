import React, { useState } from 'react'
import { RefreshCw } from 'lucide-react'
import { FluentBadge } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import { api } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
import type { FXRateItem, NotifyFn } from './types'

interface FXTabProps {
  lang: Lang
  rates: FXRateItem[]
  setRates: React.Dispatch<React.SetStateAction<FXRateItem[]>>
  onChanged: () => void
  notify: NotifyFn
}

export const FXTab: React.FC<FXTabProps> = ({
  lang,
  rates,
  setRates,
  onChanged,
  notify,
}) => {
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [ovInputs, setOvInputs] = useState<Record<string, string>>({})

  const syncFX = async () => {
    try {
      const res = await api('/api/v1/currency/sync', { method: 'POST' })
      setRates(res.items || [])
      notify(zh ? '汇率已更新' : 'FX rates refreshed', 'success')
      onChanged()
    } catch (e: any) {
      notify(e.message || (zh ? '同步汇率失败' : 'FX sync failed'), 'error')
    }
  }

  const setOverride = async (cur: string, val: string) => {
    const trimmed = val.trim()
    let num: number | null = null
    if (trimmed !== '') {
      num = Number(trimmed)
      if (!Number.isFinite(num) || num <= 0) {
        notify(
          zh ? '请输入大于 0 的有效汇率数字' : 'Please enter a valid positive number',
          'error'
        )
        return
      }
    }
    try {
      const res = await api('/api/v1/currency/override', {
        method: 'PUT',
        body: JSON.stringify({ currency: cur, manual_override: num }),
      })
      setRates(res.items || [])
      setOvInputs((prev) => ({ ...prev, [cur]: '' }))
      notify(
        num === null
          ? zh
            ? `已重置 ${cur} 手动汇率覆盖`
            : `Reset override for ${cur}`
          : zh
            ? `已设置 1 USD = ${num} ${cur}`
            : `Override saved: 1 USD = ${num} ${cur}`,
        'success'
      )
      onChanged()
    } catch (e: any) {
      notify(e.message || (zh ? '设置覆盖汇率失败' : 'Failed to save override'), 'error')
    }
  }

  return (
    <SectionCard
      icon={RefreshCw}
      title={zh ? '多币种汇率表（基准：1 USD = X）' : 'Exchange Rates (1 USD = X)'}
      subtitle={
        zh
          ? '留空覆盖值并保存即可恢复自动同步汇率。'
          : 'Leave manual override empty and save to revert to synced rate.'
      }
      action={
        <button
          type="button"
          onClick={syncFX}
          className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
        >
          <RefreshCw className="w-3.5 h-3.5" /> {zh ? '立即同步汇率' : 'Sync Rates'}
        </button>
      }
      bodyClassName="text-xs"
    >
      <div className="overflow-x-auto rounded-lg border border-[var(--border)]">
        <table className="w-full min-w-[540px] text-xs">
          <thead className="bg-[var(--surface-2)] text-[var(--text-muted)]">
            <tr>
              <th className="text-left px-4 py-2.5 font-medium whitespace-nowrap">
                {zh ? '币种' : 'Currency'}
              </th>
              <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">
                {zh ? '自动汇率 (1 USD)' : 'Synced (1 USD)'}
              </th>
              <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">
                {zh ? '手动覆写' : 'Manual Override'}
              </th>
              <th className="text-right px-4 py-2.5 font-medium whitespace-nowrap">
                {zh ? '操作' : 'Action'}
              </th>
            </tr>
          </thead>
          <tbody className="divide-y divide-[var(--border)]">
            {rates.map((r) => (
              <tr key={r.currency} className="hover:bg-[var(--surface-2)]/30 transition-colors">
                <td className="px-4 py-2.5">
                  <div className="flex items-center gap-2">
                    <span className="font-semibold">{r.currency}</span>
                    {r.currency === 'RTB' && (
                      <FluentBadge appearance="tint" color="brand">
                        {zh ? '红茶' : 'RedTea'}
                      </FluentBadge>
                    )}
                    {r.is_override && (
                      <FluentBadge appearance="tint" color="warning">
                        {zh ? '手动' : 'Override'}
                      </FluentBadge>
                    )}
                  </div>
                </td>
                <td className="px-3 py-2.5 text-right tabular-nums font-medium">
                  <span className="text-[var(--text-muted)] mr-1">1 USD =</span>
                  <span>
                    {Number(r.rate_to_usd).toFixed(4)} {r.currency}
                  </span>
                </td>
                <td className="px-3 py-2.5 text-right">
                  <input
                    className="input !h-8 !min-h-0 !w-28 text-right !py-1 text-xs inline-block tabular-nums"
                    type="number"
                    step="any"
                    min="0"
                    placeholder={r.is_override ? String(r.manual_override) : '-'}
                    value={ovInputs[r.currency] ?? ''}
                    onChange={(e) =>
                      setOvInputs({ ...ovInputs, [r.currency]: e.target.value })
                    }
                  />
                </td>
                <td className="px-4 py-2.5 text-right space-x-1.5 whitespace-nowrap">
                  <button
                    type="button"
                    onClick={() => setOverride(r.currency, ovInputs[r.currency] || '')}
                    className="btn-secondary !h-8 !min-h-0 !py-0 !px-2.5 text-[11px]"
                  >
                    {t('save')}
                  </button>
                  {r.is_override && (
                    <button
                      type="button"
                      onClick={() => setOverride(r.currency, '')}
                      className="btn-secondary !h-8 !min-h-0 !py-0 !px-2.5 text-[11px] text-amber-600 dark:text-amber-400"
                    >
                      {zh ? '重置' : 'Reset'}
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </SectionCard>
  )
}
