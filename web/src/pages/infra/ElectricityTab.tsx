import React from 'react'
import { RefreshCw, Plus, Zap, SlidersHorizontal, Receipt, Settings2 } from 'lucide-react'
import { FluentInfoBar, FluentBadge, EmptyState } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import type { PageKey, SettingsSection } from '../../components/Layout'
import { fmtDateTime, fmtMoney } from '../../lib/api'
import { Lang } from '../../i18n/dict'

function localizeBreakdownLabel(raw: string, zh: boolean): string {
  if (!zh || !raw) return raw
  if (raw === 'Flat') return '单一电价'
  return raw
    .replace(/^Tier\s+(\d+)\s*/, '第 $1 档 ')
    .replace(/^Overflow\s*/, '超出部分 ')
}

function summarizeTariff(tariff: any, cur: string, zh: boolean): string {
  if (!tariff) return ''
  const mode = String(tariff.mode || 'tiered').toLowerCase()
  if (mode === 'flat') {
    const rate = Number(tariff.flat_rate) || 0
    return zh
      ? `单一电价 · ${rate.toFixed(2)} ${cur}/kWh`
      : `Flat · ${rate.toFixed(2)} ${cur}/kWh`
  }
  const tierCount = Array.isArray(tariff.tiers) ? tariff.tiers.length : 0
  return zh ? `阶梯电价 · ${tierCount} 档` : `Tiered · ${tierCount} tiers`
}

interface ElectricityTabProps {
  lang: Lang
  cur: string
  prometheusEnabled: boolean
  elec: any
  bills: any[]
  busy: boolean
  onSyncProm: () => void
  onNavigate: (p: PageKey, subTab?: SettingsSection) => void
  onQuickAddBill?: (category: string) => void
}

export const ElectricityTab: React.FC<ElectricityTabProps> = ({
  lang,
  cur,
  prometheusEnabled,
  elec,
  bills,
  busy,
  onSyncProm,
  onNavigate,
  onQuickAddBill,
}) => {
  const zh = lang === 'zh'
  const tariffSummary = summarizeTariff(elec?.tariff, cur, zh)

  const powerMode = String(elec?.power_source?.mode || 'prometheus_fallback')
  const usesProm = powerMode === 'prometheus' || powerMode === 'prometheus_fallback'
  const staticWatts = Number(elec?.power_source?.static_watts || 0)

  const source = String(elec?.source || (elec?.kwh_30d > 0 ? 'live' : 'none'))
  const sourceBadge = (() => {
    switch (source) {
      case 'live':
        return {
          color: 'success' as const,
          label: zh ? 'Prometheus 实时' : 'Prometheus Live',
        }
      case 'cached':
        return {
          color: 'warning' as const,
          label: zh ? '沿用上次有效读数' : 'Cached Last-Known-Good',
        }
      case 'bill':
        return {
          color: 'info' as const,
          label: zh ? '来自当月实付账单' : 'Current-Month Bills',
        }
      case 'static':
        return {
          color: 'info' as const,
          label: zh ? `静态功耗估算 · ${staticWatts} W` : `Static · ${staticWatts} W`,
        }
      case 'static_fallback':
        return {
          color: 'warning' as const,
          label: zh ? `保底功耗估算 · ${staticWatts} W` : `Fallback · ${staticWatts} W`,
        }
      default:
        return {
          color: 'neutral' as const,
          label: zh ? '暂无数据' : 'No Data',
        }
    }
  })()

  const showPromDisabledBanner = usesProm && !prometheusEnabled
  const showStaleBanner =
    usesProm && prometheusEnabled && (elec?.source === 'cached' || Boolean(elec?.stale_reason))
  const staleMessage = (() => {
    if (elec?.stale_reason === 'query_error') {
      const errText = elec?.last_error ? `（${elec.last_error}）` : ''
      if (elec?.source === 'cached' && elec?.synced_at) {
        return zh
          ? `最近一次查询失败${errText}，已沿用 ${fmtDateTime(elec.synced_at)} 的有效读数。`
          : `Last query failed${elec?.last_error ? ` (${elec.last_error})` : ''}; holding valid reading from ${fmtDateTime(elec.synced_at)}.`
      }
      return zh
        ? `最近一次查询失败${errText}，当前已启用回退估算策略。`
        : `Last query failed${elec?.last_error ? ` (${elec.last_error})` : ''}; fallback estimate is active.`
    }
    if (elec?.source === 'cached' && elec?.synced_at) {
      return zh
        ? `Prometheus 暂无新样本，已沿用 ${fmtDateTime(elec.synced_at)} 的上次有效读数（最长保留 7 天）。`
        : `No new samples from Prometheus; holding last-known-good reading from ${fmtDateTime(elec.synced_at)} (up to 7 days).`
    }
    return zh
      ? 'Prometheus 暂无可用电表样本，当前已启用回退策略（当月实付账单 / 保底功耗估算）。'
      : 'No electricity samples returned by Prometheus; using fallback (current-month bills / fallback wattage).'
  })()

  return (
    <div className="space-y-5">
      {/* Card 1: Prometheus 30d Estimate */}
      <SectionCard
        icon={Zap}
        title={
          zh
            ? 'Prometheus 实时 30d 电费估算'
            : 'Prometheus Live 30d Electricity Estimate'
        }
        subtitle={
          <span className="tabular-nums">
            {prometheusEnabled
              ? `${zh ? '最近同步：' : 'Synced: '}${
                  elec.synced_at
                    ? fmtDateTime(elec.synced_at)
                    : zh
                      ? '等待首次同步'
                      : 'pending'
                }`
              : zh
                ? '未启用外部 Prometheus 时自动回退至当月已录入账单统计。'
                : 'Falls back to recorded current-month bills when Prometheus is disabled.'}
          </span>
        }
        action={
          <>
            <button
              type="button"
              onClick={() => onNavigate('settings', 'sources')}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
            >
              <Settings2 className="w-3.5 h-3.5" />
              <span>{zh ? '采集设置' : 'Collection'}</span>
            </button>
            <button
              type="button"
              onClick={() => onNavigate('settings', 'billing')}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
            >
              <SlidersHorizontal className="w-3.5 h-3.5" />
              <span>{zh ? '电价设置' : 'Tariff Settings'}</span>
            </button>
            <button
              type="button"
              onClick={onSyncProm}
              disabled={busy}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
              <span>{zh ? '同步 Prometheus' : 'Sync Prometheus'}</span>
            </button>
          </>
        }
      >
        <div className="space-y-4">
          {showPromDisabledBanner && (
            <FluentInfoBar
              intent="info"
              title={zh ? '未启用外部 Prometheus' : 'External Prometheus Disabled'}
              message={
                zh
                  ? '前往「系统设置 → 数据源接入」配置只读采集地址与电表 PromQL，即可自动估算机房 30d 电费。'
                  : 'Configure a read-only Prometheus endpoint in Settings → Data Sources to estimate 30d electricity cost automatically.'
              }
              action={
                <button
                  type="button"
                  onClick={() => onNavigate('settings', 'sources')}
                  className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-xs shrink-0"
                >
                  {zh ? '配置 Prometheus' : 'Configure Prometheus'}
                </button>
              }
            />
          )}
          {showStaleBanner && (
            <FluentInfoBar
              intent="warning"
              title={
                elec?.source === 'cached'
                  ? zh
                    ? '已沿用上次有效读数'
                    : 'Holding Last-Known-Good Reading'
                  : elec?.stale_reason === 'query_error'
                    ? zh
                      ? 'Prometheus 查询异常，已启用回退'
                      : 'Prometheus Query Error — Fallback Active'
                    : zh
                      ? 'Prometheus 暂无样本，已启用回退'
                      : 'No Prometheus Samples — Fallback Active'
              }
              message={staleMessage}
            />
          )}
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs">
            {tariffSummary && (
              <div className="flex items-center gap-2">
                <span className="text-[var(--text-muted)]">
                  {zh ? '当前电价方案：' : 'Active tariff:'}
                </span>
                <FluentBadge appearance="tint" color="brand" className="tabular-nums">
                  {tariffSummary}
                </FluentBadge>
              </div>
            )}
            <div className="flex items-center gap-2">
              <span className="text-[var(--text-muted)]">
                {zh ? '数据来源：' : 'Data source:'}
              </span>
              <FluentBadge appearance="tint" color={sourceBadge.color} className="tabular-nums">
                {sourceBadge.label}
              </FluentBadge>
            </div>
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div className="rounded-xl bg-[var(--surface-2)] border border-[var(--border)] p-3.5">
              <div className="text-xs text-[var(--text-muted)]">
                {zh ? '近 30 天耗电量' : '30d Usage'}
              </div>
              <div className="text-2xl font-bold tabular-nums mt-0.5">
                {(elec.kwh_30d || 0).toFixed(2)} kWh
              </div>
            </div>
            <div className="rounded-xl bg-[var(--surface-2)] border border-[var(--border)] p-3.5">
              <div className="text-xs text-[var(--text-muted)]">
                {zh ? '近 30 天估算电费' : '30d Est. Cost'}
              </div>
              <div className="text-2xl font-bold tabular-nums text-amber-600 dark:text-amber-400 mt-0.5">
                {fmtMoney(elec.cost_30d || 0, cur)}
              </div>
            </div>
          </div>
          {Array.isArray(elec.breakdown) && elec.breakdown.length > 0 && (
            <div className="space-y-1 text-xs">
              {elec.breakdown.map((b: any, i: number) => (
                <div
                  key={i}
                  className="flex justify-between px-3 py-1.5 rounded-lg bg-[var(--surface-2)]/60 tabular-nums"
                >
                  <span>{localizeBreakdownLabel(b.label, zh)}</span>
                  <span>
                    {b.kwh.toFixed(1)} kWh × {Number(b.rate).toFixed(2)} = {fmtMoney(b.amount, cur)}
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      </SectionCard>

      {/* Card 2: Read-Only Actual Electricity Bills Reconciliation */}
      <SectionCard
        icon={Receipt}
        title={zh ? '电费实付账单' : 'Actual Electricity Bills'}
        subtitle={
          zh
            ? '统一归档在「订阅与账单 → 实付账单」，此处展示电费类实付记录用于核对 Prometheus 估算。'
            : 'Archived in Subscriptions & Bills → Actual Bills; shown here to reconcile Prometheus estimates.'
        }
        action={
          onQuickAddBill ? (
            <button
              type="button"
              onClick={() => onQuickAddBill('electricity')}
              className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
            >
              <Plus className="w-3.5 h-3.5" />
              <span>{zh ? '记一笔电费' : 'Add Electricity Bill'}</span>
            </button>
          ) : undefined
        }
      >
        {bills.length === 0 ? (
          <EmptyState
            icon={Receipt}
            title={zh ? '暂无电费实付账单' : 'No electricity bills recorded'}
            description={
              zh
                ? '前往「实付账单」录入电费与度数后，将自动汇总展示于此。'
                : 'Add an electricity bill in Actual Bills to compare against Prometheus estimates.'
            }
            action={
              onQuickAddBill ? (
                <button
                  type="button"
                  onClick={() => onQuickAddBill('electricity')}
                  className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
                >
                  <Plus className="w-3.5 h-3.5" />
                  <span>{zh ? '记一笔电费' : 'Add Electricity Bill'}</span>
                </button>
              ) : undefined
            }
          />
        ) : (
          <div className="rounded-lg border border-[var(--border)] divide-y divide-[var(--border)] overflow-hidden">
            {bills.map((b: any) => {
              const billBaseCur = b.base_currency || cur
              const showBase = b.currency && b.currency !== billBaseCur
              return (
                <div
                  key={b.id}
                  className="px-4 py-3 flex flex-wrap items-center justify-between gap-3 text-xs hover:bg-[var(--surface-2)]/30 transition-colors"
                >
                  <div className="min-w-0 flex flex-wrap items-center gap-2">
                    <span className="font-mono text-[11.5px] text-[var(--text-muted)] tabular-nums shrink-0">
                      {b.paid_date || '-'}
                    </span>
                    <span className="font-semibold text-[var(--text)] truncate">
                      {b.title}
                    </span>
                    {Number(b.usage_kwh) > 0 && (
                      <FluentBadge
                        appearance="tint"
                        color="warning"
                        className="tabular-nums whitespace-nowrap"
                      >
                        {Number(b.usage_kwh).toFixed(1)} kWh
                      </FluentBadge>
                    )}
                    {b.notes && (
                      <span className="text-[var(--text-muted)] truncate">
                        · {b.notes}
                      </span>
                    )}
                  </div>
                  <div className="text-right tabular-nums shrink-0">
                    <div className="font-semibold text-[var(--text)]">
                      {fmtMoney(b.paid_amount, b.currency)}
                    </div>
                    {showBase && (
                      <div className="text-[11px] text-[var(--text-muted)]">
                        ≈ {fmtMoney(b.base_amount, billBaseCur)}
                      </div>
                    )}
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </SectionCard>
    </div>
  )
}
