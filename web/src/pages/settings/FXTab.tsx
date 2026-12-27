import React, { useState } from 'react'
import { RefreshCw } from 'lucide-react'
import { FluentBadge } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import { api } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import type { FXRateItem, NotifyFn } from './types'

interface FXTabProps {
  lang: Lang
  isAdmin: boolean
  rates: FXRateItem[]
  setRates: React.Dispatch<React.SetStateAction<FXRateItem[]>>
  onChanged: () => void
  notify: NotifyFn
}

export const FXTab: React.FC<FXTabProps> = ({
  lang,
  isAdmin,
  rates,
  setRates,
  onChanged,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [ovInputs, setOvInputs] = useState<Record<string, string>>({})

  const syncFX = async () => {
    try {
      const res = await api('/api/v1/currency/sync', { method: 'POST' })
      setRates(res.items || [])
      notify(t('settings.fx.synced'), 'success')
      onChanged()
    } catch (e: any) {
      notify(e.message || t('settings.fx.syncFailed'), 'error')
    }
  }

  const setOverride = async (cur: string, val: string) => {
    const trimmed = val.trim()
    let num: number | null = null
    if (trimmed !== '') {
      num = Number(trimmed)
      if (!Number.isFinite(num) || num <= 0) {
        notify(t('settings.fx.invalidNum'), 'error')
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
          ? t('settings.fx.overrideReset', { cur })
          : t('settings.fx.overrideSaved', { num, cur }),
        'success'
      )
      onChanged()
    } catch (e: any) {
      notify(e.message || t('settings.fx.overrideFailed'), 'error')
    }
  }

  return (
    <SectionCard
      icon={RefreshCw}
      title={t('settings.fx.title')}
      subtitle={isAdmin ? t('settings.fx.subtitle') : t('settings.fx.subtitleReadOnly')}
      action={
        isAdmin ? (
          <button
            type="button"
            onClick={syncFX}
            className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
          >
            <RefreshCw className="w-3.5 h-3.5" /> {t('settings.fx.syncBtn')}
          </button>
        ) : undefined
      }
      bodyClassName="text-xs"
    >
      <div className="overflow-x-auto rounded-lg border border-[var(--border)]">
        <table className={`w-full ${isAdmin ? 'min-w-[540px]' : 'min-w-[320px]'} text-xs`}>
          <thead className="bg-[var(--surface-2)] text-[var(--text-muted)]">
            <tr>
              <th className="text-left px-3 sm:px-4 py-2.5 font-medium whitespace-nowrap">
                {t('settings.fx.colCurrency')}
              </th>
              <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">
                {t('settings.fx.colSynced')}
              </th>
              {isAdmin && (
                <>
                  <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">
                    {t('settings.fx.colOverride')}
                  </th>
                  <th className="text-right px-3 sm:px-4 py-2.5 font-medium whitespace-nowrap">
                    {t('settings.fx.colAction')}
                  </th>
                </>
              )}
            </tr>
          </thead>
          <tbody className="divide-y divide-[var(--border)]">
            {rates.map((r) => (
              <tr key={r.currency} className="hover:bg-[var(--surface-hover)] transition-colors">
                <td className="px-3 sm:px-4 py-2.5">
                  <div className="flex items-center gap-2">
                    <span className="font-semibold">{r.currency}</span>
                    {r.currency === 'RTB' && (
                      <FluentBadge appearance="tint" color="brand">
                        {t('settings.fx.badgeRtb')}
                      </FluentBadge>
                    )}
                    {r.is_override && (
                      <FluentBadge appearance="tint" color="warning">
                        {t('settings.fx.badgeOverride')}
                      </FluentBadge>
                    )}
                  </div>
                </td>
                <td className="px-3 py-2.5 text-right tabular-nums font-medium">
                  <span className="text-[var(--text-muted)] mr-1">1 USD =</span>
                  <span>
                    {Number(r.rate_to_usd) >= 100
                      ? Number(r.rate_to_usd).toFixed(2)
                      : Number(r.rate_to_usd).toFixed(4)}{' '}
                    {r.currency}
                  </span>
                </td>
                {isAdmin && (
                  <>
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
                    <td className="px-3 sm:px-4 py-2.5 text-right space-x-1.5 whitespace-nowrap">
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
                          {t('common.reset')}
                        </button>
                      )}
                    </td>
                  </>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </SectionCard>
  )
}
