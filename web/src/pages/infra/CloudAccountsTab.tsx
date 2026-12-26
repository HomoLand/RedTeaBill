import React from 'react'
import { Cloud, Settings2 } from 'lucide-react'
import { FluentBadge, EmptyState } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import type { InfraSection, PageKey, SettingsSection } from '../../components/Layout'
import { fmtDateTime, fmtMoney, safeJsonParse } from '../../lib/api'
import { Lang } from '../../i18n/dict'

const POST_PAID_PROVIDERS = new Set(['aws', 'gcp', 'azure', 'hetzner', 'cloudflare'])

interface CloudAccountsTabProps {
  lang: Lang
  cloudAccounts: any[]
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
}

export const CloudAccountsTab: React.FC<CloudAccountsTabProps> = ({
  lang,
  cloudAccounts,
  onNavigate,
}) => {
  const zh = lang === 'zh'

  return (
    <SectionCard
      icon={Cloud}
      title={zh ? '公有云账号' : 'Cloud Accounts'}
      subtitle={
        zh
          ? '完整展示所有已同步公有云账号的余额、赠金/代金券、当月消耗、分服务明细与流量包余量。'
          : 'Full view of balances, credits/vouchers, MTD spend, top services, and traffic quotas across synced cloud accounts.'
      }
      action={
        <button
          type="button"
          onClick={() => onNavigate('settings', 'sources')}
          className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
        >
          <Settings2 className="w-3.5 h-3.5" />
          <span>{zh ? '管理数据源' : 'Manage Sources'}</span>
        </button>
      }
    >
      {cloudAccounts.length === 0 ? (
        <EmptyState
          icon={Cloud}
          title={zh ? '暂无公有云账号快照' : 'No cloud account snapshots'}
          description={
            zh
              ? '前往「系统设置 → 数据源接入」连接 AWS、GCP、阿里云、腾讯云、华为云、天翼云、Azure 或 Cloudflare 即可查看详情。'
              : 'Go to Settings → Data Sources to connect AWS, GCP, Aliyun, Tencent, Huawei, CTYun, Azure, or Cloudflare.'
          }
          action={
            <button
              type="button"
              onClick={() => onNavigate('settings', 'sources')}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
            >
              {zh ? '前往接入数据源' : 'Connect Source'}
            </button>
          }
        />
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4 items-stretch">
          {cloudAccounts.map((acc: any) => {
            const provider = String(acc.provider || '').toLowerCase()
            const cur = acc.currency || 'USD'
            const balance = Number(acc.balance) || 0
            const cash = Number(acc.cash_balance) || 0
            const credit = Number(acc.credit_balance) || 0
            const creditsApplied = Number(acc.credits_applied) || 0
            const mtd = Number(acc.mtd_spend) || 0
            const isPostPaidZero = POST_PAID_PROVIDERS.has(provider) && balance <= 0
            const showCashCreditSplit = cash > 0 && credit > 0

            const rawServices = safeJsonParse<any[]>(acc.services_json, [])
            const topServices = (Array.isArray(rawServices) ? rawServices : [])
              .filter((s) => s && Number(s.amount) > 0)
              .sort((a, b) => Number(b.amount) - Number(a.amount))
              .slice(0, 3)

            const totalGB = Number(acc.traffic_total_gb) || 0
            const remGB = Math.max(0, Number(acc.traffic_remaining_gb) || 0)
            const hasTraffic = totalGB > 0
            const usedGB = Math.max(0, totalGB - remGB)
            const pctUsed = hasTraffic ? Math.min(100, (usedGB / totalGB) * 100) : 0

            return (
              <div
                key={acc.id || `${acc.source_id}-${acc.account_name}`}
                className="h-full rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-4 flex flex-col gap-3"
              >
                {/* Header */}
                <div className="flex items-start justify-between gap-2 min-h-[38px]">
                  <div className="min-w-0">
                    <div className="font-semibold text-sm text-[var(--text)] truncate">
                      {acc.account_name}
                    </div>
                    <div className="text-[11px] text-[var(--text-muted)] tabular-nums mt-0.5 truncate">
                      {acc.synced_at
                        ? `${zh ? '同步于 ' : 'Synced '}${fmtDateTime(acc.synced_at)}`
                        : zh
                          ? '待同步'
                          : 'Pending'}
                    </div>
                  </div>
                  <FluentBadge
                    appearance="tint"
                    color="info"
                    className="uppercase text-[10px] shrink-0"
                  >
                    {acc.provider}
                  </FluentBadge>
                </div>

                {/* Metrics Block */}
                <div className="grid grid-cols-2 gap-2 pt-2.5 border-t border-[var(--border)]/70">
                  <div className="min-w-0 space-y-0.5">
                    <div className="text-[11px] leading-4 text-[var(--text-muted)]">
                      {zh ? '可用余额' : 'Balance'}
                    </div>
                    {isPostPaidZero ? (
                      <div className="text-base leading-6 font-semibold text-[var(--text-muted)] tabular-nums">
                        —
                      </div>
                    ) : (
                      <div className="text-base leading-6 font-bold text-emerald-600 dark:text-emerald-400 tabular-nums truncate">
                        {fmtMoney(balance, cur)}
                      </div>
                    )}
                    {showCashCreditSplit ? (
                      <div
                        className="h-4 text-[10.5px] leading-4 tabular-nums truncate text-[var(--text-muted)]"
                        title={
                          zh
                            ? `现金 ${fmtMoney(cash, cur)} · 含赠金 ${fmtMoney(credit, cur)}`
                            : `Cash ${fmtMoney(cash, cur)} · Credits ${fmtMoney(credit, cur)}`
                        }
                      >
                        {zh ? '现金 ' : 'Cash '}
                        {fmtMoney(cash, cur)} ·{' '}
                        <span className="text-amber-600 dark:text-amber-400">
                          {zh ? '含赠金 ' : 'Credits '}
                          {fmtMoney(credit, cur)}
                        </span>
                      </div>
                    ) : credit > 0 ? (
                      <div
                        className="h-4 text-[10.5px] leading-4 tabular-nums truncate text-amber-600 dark:text-amber-400"
                        title={
                          zh
                            ? `含赠金 ${fmtMoney(credit, cur)}`
                            : `incl. credits ${fmtMoney(credit, cur)}`
                        }
                      >
                        {zh ? '含赠金 ' : 'incl. credits '}
                        {fmtMoney(credit, cur)}
                      </div>
                    ) : (
                      <div className="h-4 text-[10.5px] leading-4 tabular-nums truncate">
                        {'\u00A0'}
                      </div>
                    )}
                  </div>
                  <div className="min-w-0 space-y-0.5 text-right">
                    <div className="text-[11px] leading-4 text-[var(--text-muted)]">
                      {zh ? '本月 MTD' : 'MTD Spend'}
                    </div>
                    <div className="text-base leading-6 font-bold text-[var(--text)] tabular-nums truncate">
                      {fmtMoney(mtd, cur)}
                    </div>
                    {creditsApplied > 0 ? (
                      <div
                        className="h-4 text-[10.5px] leading-4 tabular-nums truncate text-emerald-600 dark:text-emerald-400"
                        title={
                          zh
                            ? `赠金抵扣 ${fmtMoney(creditsApplied, cur)}`
                            : `Credits used ${fmtMoney(creditsApplied, cur)}`
                        }
                      >
                        {zh ? '赠金抵扣 ' : 'Credits used '}
                        {fmtMoney(creditsApplied, cur)}
                      </div>
                    ) : (
                      <div className="h-4 text-[10.5px] leading-4 tabular-nums truncate">
                        {'\u00A0'}
                      </div>
                    )}
                  </div>
                </div>

                {/* Top 3 Services Breakdown */}
                {topServices.length > 0 && (
                  <div className="pt-2 border-t border-[var(--border)]/50 space-y-1 text-[11px]">
                    <div className="text-[10.5px] font-medium text-[var(--text-muted)] mb-1">
                      {zh ? '分服务消耗 Top 3' : 'Top Services'}
                    </div>
                    {topServices.map((s, idx) => (
                      <div
                        key={`${s.service}-${idx}`}
                        className="flex items-center justify-between gap-2 tabular-nums"
                      >
                        <span className="text-[var(--text-secondary)] truncate">
                          {s.service}
                        </span>
                        <span className="font-medium text-[var(--text)] shrink-0">
                          {fmtMoney(Number(s.amount) || 0, s.currency || cur)}
                        </span>
                      </div>
                    ))}
                  </div>
                )}

                {/* Traffic Package Quota */}
                {hasTraffic && (
                  <div className="space-y-1 mt-auto pt-2">
                    <div className="flex items-center justify-between text-[11px] text-[var(--text-muted)] tabular-nums">
                      <span>{zh ? '流量包余量' : 'Traffic Remaining'}</span>
                      <span>
                        {remGB.toFixed(0)} / {totalGB.toFixed(0)} GB
                      </span>
                    </div>
                    <div className="h-1.5 rounded-full bg-[var(--surface-2)] overflow-hidden border border-[var(--border)]">
                      <div
                        className={`h-full rounded-full transition-all duration-500 ${
                          pctUsed >= 85
                            ? 'bg-gradient-to-r from-red-500 to-rose-400'
                            : pctUsed >= 60
                              ? 'bg-gradient-to-r from-amber-500 to-yellow-400'
                              : 'bg-gradient-to-r from-emerald-500 to-teal-400'
                        }`}
                        style={{ width: `${pctUsed}%` }}
                      />
                    </div>
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </SectionCard>
  )
}
