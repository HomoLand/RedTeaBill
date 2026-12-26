import React from 'react'
import { Server, Zap, AlertTriangle, ArrowUpRight } from 'lucide-react'
import { fmtMoney, formatCloudVendor } from '../../lib/api'
import { Lang } from '../../i18n/dict'
import { PageKey, SettingsSection, InfraSection } from '../../components/Layout'
import { FluentBadge, EmptyState } from '../../components/FluentUI'

interface UsageSnapshotCardProps {
  lang: Lang
  currency: string
  vpsTraffic: any[]
  electricityKWh: number
  electricityCost: number
  electricitySource?: string
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
}

function getSourceBadge(v: any, zh: boolean): {
  label: string
  color: 'success' | 'info' | 'violet'
} {
  const prov = String(v?.provider || '').toLowerCase()
  if (prov === 'virtfusion') return { label: 'VirtFusion', color: 'success' }
  if (prov === 'virtualizor') return { label: 'Virtualizor', color: 'success' }
  if (v?.source === 'provider') {
    return { label: zh ? '云厂 API' : 'Provider API', color: 'info' }
  }
  return { label: 'Prometheus', color: 'violet' }
}

export const UsageSnapshotCard: React.FC<UsageSnapshotCardProps> = ({
  lang,
  currency,
  vpsTraffic,
  electricityKWh,
  electricityCost,
  electricitySource,
  onNavigate,
}) => {
  const zh = lang === 'zh'
  const urgentCount = vpsTraffic.filter(
    (v) => Number(v?.quota_gb) > 0 && Number(v?.percent_used) >= 85,
  ).length
  const visible = vpsTraffic.slice(0, 4)

  const powerTitle = (() => {
    if (electricitySource === 'cached') {
      return zh ? '沿用上次有效读数（点击查看电费）' : 'Cached reading (view power)'
    }
    if (electricitySource === 'static' || electricitySource === 'static_fallback') {
      return zh ? '按保底功耗估算（点击查看电费）' : 'Estimated from fallback watts'
    }
    if (electricitySource === 'bill') {
      return zh ? '来自当月电费实付账单' : 'From current-month power bills'
    }
    return zh ? '查看机房电费估算与账单' : 'View homelab power usage'
  })()

  return (
    <div className="card p-5 space-y-4">
      <div className="pb-3.5 border-b border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="flex items-center gap-2">
            <Server className="w-4 h-4 text-[var(--accent)] shrink-0" />
            <h3 className="text-sm font-semibold">
              {zh ? '资源用量概览' : 'Resource Usage'}
            </h3>
          </div>
          <FluentBadge color="neutral" appearance="tint" className="tabular-nums !text-[10.5px]">
            {vpsTraffic.length}
          </FluentBadge>
          {urgentCount > 0 && (
            <FluentBadge color="danger" appearance="tint" className="!text-[10px]">
              <span className="inline-flex items-center gap-1">
                <AlertTriangle className="w-3 h-3" />
                {zh ? `告急 ${urgentCount}` : `${urgentCount} Urgent`}
              </span>
            </FluentBadge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2.5">
          <button
            type="button"
            onClick={() => onNavigate('infra', 'power')}
            title={powerTitle}
            className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-md border border-[var(--border)] bg-[var(--surface-2)]/50 text-[11px] font-medium text-[var(--text-secondary)] hover:border-amber-500/45 hover:text-amber-600 dark:hover:text-amber-400 transition-colors cursor-pointer tabular-nums"
          >
            <Zap className="w-3 h-3 text-amber-500 shrink-0" />
            <span>
              {Number(electricityKWh || 0).toFixed(0)} kWh · {fmtMoney(electricityCost, currency)}
            </span>
          </button>

          <button
            type="button"
            onClick={() => onNavigate('infra', 'vps')}
            className="inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] hover:underline cursor-pointer tabular-nums"
          >
            {zh ? `查看全部 (${vpsTraffic.length}) →` : `View all (${vpsTraffic.length}) →`}
          </button>
        </div>
      </div>

      {visible.length === 0 ? (
        <EmptyState
          icon={Server}
          title={zh ? '暂未接入 VPS 月流量或云监控数据' : 'No VPS traffic or usage data yet'}
          description={
            zh
              ? '接入 VirtFusion / Virtualizor、Prometheus 或云厂商流量包后，这里会集中展示 Top 4 节点用量。'
              : 'Connect VirtFusion / Virtualizor, Prometheus, or cloud quotas to preview top 4 nodes here.'
          }
          action={
            <button
              type="button"
              onClick={() => onNavigate('settings', 'sources')}
              className="btn-secondary text-xs h-8 inline-flex items-center gap-1"
            >
              <span>{zh ? '配置数据源' : 'Configure Sources'}</span>
              <ArrowUpRight className="w-3.5 h-3.5" />
            </button>
          }
        />
      ) : (
        <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3 items-stretch">
          {visible.map((v: any, idx: number) => {
            const quota = Number(v.quota_gb) || 0
            const used = Number(v.used_gb) || 0
            const pct = Number(v.percent_used) || 0
            const unlimited = quota <= 0
            const high = !unlimited && pct >= 85
            const mid = !unlimited && !high && pct >= 60
            const badge = getSourceBadge(v, zh)
            const prov = String(v?.provider || '').toLowerCase()
            const isPanel = prov === 'virtfusion' || prov === 'virtualizor'
            const isCloudPkg = v?.source === 'provider' && !isPanel
            const rawNode = String(v?.node_name || '').trim()
            const rawName = String(v?.name || '').trim()
            const showNode =
              rawNode.length > 0 && rawNode.toLowerCase() !== rawName.toLowerCase()
            const subText = isCloudPkg
              ? [
                  formatCloudVendor(v?.vendor, zh),
                  zh ? '共享流量包' : 'Shared Traffic Pack',
                ]
                  .filter(Boolean)
                  .join(' · ')
              : [v?.vendor, showNode ? rawNode : ''].filter(Boolean).join(' · ')

            return (
              <div
                key={v.subscription_id || `${v.name}-${idx}`}
                className={`h-full rounded-xl border bg-[var(--surface-2)]/35 p-3.5 flex flex-col gap-2.5 transition-colors ${
                  high
                    ? 'border-red-500/45 hover:border-red-500/65'
                    : 'border-[var(--border)] hover:border-[var(--accent)]/35'
                }`}
              >
                <div className="flex items-start justify-between gap-2 min-h-[34px]">
                  <div className="min-w-0">
                    <div className="font-semibold text-xs truncate" title={v.name}>
                      {v.name}
                    </div>
                    {subText && (
                      <div
                        className="text-[10px] text-[var(--text-muted)] truncate mt-0.5"
                        title={subText}
                      >
                        {subText}
                      </div>
                    )}
                  </div>
                  <FluentBadge color={badge.color} appearance="tint" className="shrink-0 !text-[10px]">
                    {badge.label}
                  </FluentBadge>
                </div>

                <div className="pt-2.5 border-t border-[var(--border)]/70 space-y-1.5">
                  <div className="flex items-center justify-between gap-2 text-[11px] tabular-nums">
                    <span className="text-[var(--text-secondary)] truncate">
                      {unlimited
                        ? `${used.toFixed(1)} GB`
                        : `${used.toFixed(1)} / ${quota.toFixed(0)} GB`}
                    </span>
                    {unlimited ? (
                      <span className="text-[10.5px] font-medium text-[var(--text-muted)] shrink-0">
                        {zh ? '不限流量' : 'Unlimited'}
                      </span>
                    ) : (
                      <span
                        className={`font-semibold shrink-0 ${
                          high
                            ? 'text-red-500'
                            : mid
                              ? 'text-amber-600 dark:text-amber-400'
                              : 'text-emerald-600 dark:text-emerald-400'
                        }`}
                      >
                        {pct.toFixed(1)}%
                      </span>
                    )}
                  </div>

                  <div className="h-1.5 rounded-full bg-[var(--surface)] overflow-hidden">
                    {unlimited ? (
                      <div className="h-full w-full rounded-full bg-[var(--border-strong)]/40" />
                    ) : (
                      <div
                        className={`h-full rounded-full transition-all duration-300 ${
                          high
                            ? 'bg-gradient-to-r from-red-500 to-rose-400'
                            : mid
                              ? 'bg-gradient-to-r from-amber-500 to-yellow-400'
                              : 'bg-gradient-to-r from-emerald-500 to-teal-400'
                        }`}
                        style={{ width: `${Math.min(Math.max(pct, 0), 100)}%` }}
                      />
                    )}
                  </div>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}
