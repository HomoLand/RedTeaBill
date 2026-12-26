import React, { useState } from 'react'
import { Server } from 'lucide-react'
import { FluentInfoBar } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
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
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [saving, setSaving] = useState(false)

  const mode = trafficCfg.mode || 'provider_first'
  const usesProm = mode !== 'provider_only'

  const modeOptions = [
    {
      value: 'provider_first',
      title: zh ? '云厂 / 面板 API 优先' : 'Provider / Panel First',
      desc: zh
        ? '优先使用公有云流量包及 VirtFusion / Virtualizor 等 VPS 面板 API，其余节点由 Prometheus 补齐。'
        : 'Prefer cloud traffic quotas and VirtFusion / Virtualizor APIs, falling back to Prometheus.',
    },
    {
      value: 'prometheus_only',
      title: zh ? '仅 Prometheus' : 'Prometheus Only',
      desc: zh
        ? '全部统一按节点网卡指标从 Prometheus 统计。'
        : 'Track all VPS traffic exclusively from Prometheus node metrics.',
    },
    {
      value: 'provider_only',
      title: zh ? '仅云厂 / 面板 API' : 'Provider / Panel Only',
      desc: zh
        ? '仅展示公有云与 VPS 面板 API 同步的流量，不查询 Prometheus。'
        : 'Show only traffic synced from cloud and VPS panel APIs without querying Prometheus.',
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
      notify(zh ? 'VPS 流量采集策略已保存' : 'Traffic collection settings saved', 'success')
    } catch (e: any) {
      notify(
        e.message || (zh ? '保存流量采集策略失败' : 'Failed to save traffic settings'),
        'error'
      )
    } finally {
      setSaving(false)
    }
  }

  return (
    <SectionCard
      icon={Server}
      title={zh ? 'VPS 流量采集' : 'VPS Traffic Collection'}
      subtitle={
        zh
          ? '管理云厂流量包 API 与外部 Prometheus 节点流量的取数优先级。'
          : 'Control priority between cloud provider traffic quotas and Prometheus.'
      }
      bodyClassName="space-y-4 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
        {modeOptions.map((opt) => {
          const active = mode === opt.value
          return (
            <button
              key={opt.value}
              type="button"
              onClick={() => setTrafficCfg({ ...trafficCfg, mode: opt.value })}
              className={`text-left rounded-xl border px-3.5 py-3 transition-colors cursor-pointer ${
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

      {usesProm && (
        <div className="space-y-3 pt-2 border-t border-[var(--border)]">
          {!promEnabled && (
            <FluentInfoBar
              intent="info"
              title={zh ? '尚未启用外部 Prometheus' : 'External Prometheus Disabled'}
              message={
                zh
                  ? '请在上方「外部只读 Prometheus」卡片开启连接后同步 VPS 节点流量。'
                  : 'Enable the external Prometheus connection above to sync VPS traffic.'
              }
            />
          )}
          <FormField
            label={
              zh
                ? 'VPS 出站 PromQL ({{node}}, {{window}})'
                : 'VPS TX PromQL ({{node}}, {{window}})'
            }
          >
            <input
              className="input !h-9 !min-h-0 font-mono text-[11px]"
              value={trafficCfg.vps_tx_expr}
              onChange={(e) =>
                setTrafficCfg({ ...trafficCfg, vps_tx_expr: e.target.value })
              }
            />
          </FormField>
          <FormField
            label={
              zh
                ? 'VPS 入站 PromQL ({{node}}, {{window}})'
                : 'VPS RX PromQL ({{node}}, {{window}})'
            }
          >
            <input
              className="input !h-9 !min-h-0 font-mono text-[11px]"
              value={trafficCfg.vps_rx_expr}
              onChange={(e) =>
                setTrafficCfg({ ...trafficCfg, vps_rx_expr: e.target.value })
              }
            />
          </FormField>
        </div>
      )}

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)]">
          {zh
            ? '保存后「用量与资源 → VPS 月流量」将按新策略汇总展示。'
            : 'Usage & Quotas → VPS Traffic will immediately reflect this strategy.'}
        </span>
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
