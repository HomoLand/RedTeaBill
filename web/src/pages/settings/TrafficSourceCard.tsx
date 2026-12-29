import React, { useState } from 'react'
import { Server } from 'lucide-react'
import { FluentInfoBar } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import { api } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import type { NotifyFn, TrafficSourceSettings } from './types'

interface TrafficSourceCardProps {
  lang: Lang
  promEnabled: boolean
  trafficCfg: TrafficSourceSettings
  setTrafficCfg: React.Dispatch<React.SetStateAction<TrafficSourceSettings>>
  onChanged: () => void
  notify: NotifyFn
}

export const TrafficSourceCard: React.FC<TrafficSourceCardProps> = ({
  lang,
  promEnabled,
  trafficCfg,
  setTrafficCfg,
  onChanged,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [saving, setSaving] = useState(false)

  const mode = trafficCfg.mode || 'provider_first'
  const usesProm = mode !== 'provider_only'

  const modeOptions = [
    {
      value: 'provider_first',
      title: t('settings.traffic.modeProviderFirstTitle'),
      desc: t('settings.traffic.modeProviderFirstDesc'),
    },
    {
      value: 'prometheus_only',
      title: t('settings.traffic.modePromOnlyTitle'),
      desc: t('settings.traffic.modePromOnlyDesc'),
    },
    {
      value: 'provider_only',
      title: t('settings.traffic.modeProviderOnlyTitle'),
      desc: t('settings.traffic.modeProviderOnlyDesc'),
    },
  ]

  const saveTrafficSource = async () => {
    setSaving(true)
    try {
      const res = await api('/api/v1/settings/traffic-source', {
        method: 'PUT',
        body: JSON.stringify(trafficCfg),
      })
      if (res) setTrafficCfg(res)
      try {
        await api('/api/v1/prometheus/sync', { method: 'POST' })
      } catch {
        // Best-effort refresh when external Prometheus is disabled or unreachable
      }
      onChanged()
      notify(t('settings.traffic.saved'), 'success')
    } catch (e: any) {
      notify(e.message || t('settings.traffic.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <SectionCard
      icon={Server}
      title={t('settings.traffic.title')}
      bodyClassName="space-y-3.5 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-2 sm:gap-2.5 items-stretch">
        {modeOptions.map((opt) => {
          const active = mode === opt.value
          return (
            <button
              key={opt.value}
              type="button"
              onClick={() => setTrafficCfg({ ...trafficCfg, mode: opt.value })}
              className={`h-full flex flex-col justify-start text-left rounded-lg border px-3 py-2 sm:px-3.5 sm:py-3 transition-colors cursor-pointer min-w-0 ${
                active
                  ? 'border-[var(--accent)]/50 bg-[var(--accent-soft)]/20'
                  : 'border-[var(--border)] bg-[var(--surface-2)]/35 hover:bg-[var(--surface-2)]/60'
              }`}
            >
              <div className="text-[12.5px] font-semibold text-[var(--text)] leading-snug">
                {opt.title}
              </div>
              <div className="text-[11px] text-[var(--text-muted)] mt-1 leading-snug">
                {opt.desc}
              </div>
            </button>
          )
        })}
      </div>

      {usesProm && !promEnabled && (
        <FluentInfoBar
          intent="info"
          title={t('settings.traffic.promDisabledTitle')}
          message={t('settings.traffic.promDisabledMsg')}
        />
      )}

      <div className="pt-3.5 border-t border-[var(--border)] flex justify-end">
        <button
          type="button"
          onClick={saveTrafficSource}
          disabled={saving}
          className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs shrink-0"
        >
          {saving ? t('loading') : t('save')}
        </button>
      </div>
    </SectionCard>
  )
}
