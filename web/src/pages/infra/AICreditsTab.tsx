import React from 'react'
import { Cpu } from 'lucide-react'
import { FluentBadge, EmptyState } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import type { PageKey, SettingsSection } from '../../components/Layout'
import { fmtMoney, safeJsonParse } from '../../lib/api'
import { Lang } from '../../i18n/dict'

interface FXRateLite {
  currency: string
  rate_to_usd: number
}

function toBaseCurrency(
  amount: number,
  fromCur: string,
  baseCur: string,
  rates: FXRateLite[]
): number | null {
  const from = String(fromCur || '').toUpperCase()
  const base = String(baseCur || '').toUpperCase()
  if (!from || !base || from === base) return amount
  const rateMap = new Map<string, number>([['USD', 1]])
  for (const r of rates) {
    if (Number(r.rate_to_usd) > 0) {
      rateMap.set(String(r.currency || '').toUpperCase(), Number(r.rate_to_usd))
    }
  }
  const fromRate = rateMap.get(from)
  const baseRate = rateMap.get(base)
  if (!fromRate || !baseRate) return null
  return (amount / fromRate) * baseRate
}

interface AICreditsTabProps {
  lang: Lang
  aiCredits: any[]
  baseCurrency?: string
  rates?: FXRateLite[]
  lowBalanceEnabled?: boolean
  lowBalanceThreshold?: number
  onNavigate: (p: PageKey, subTab?: SettingsSection) => void
}

export const AICreditsTab: React.FC<AICreditsTabProps> = ({
  lang,
  aiCredits,
  baseCurrency = 'CNY',
  rates = [],
  lowBalanceEnabled = true,
  lowBalanceThreshold = 30,
  onNavigate,
}) => {
  const zh = lang === 'zh'

  return (
    <SectionCard
      icon={Cpu}
      title={zh ? '模型厂商额度' : 'Model Provider Credits'}
      subtitle={
        zh
          ? '实时跟踪 OpenRouter、DeepSeek、SiliconFlow 等模型厂商剩余额度与累计消耗。'
          : 'Track remaining balances and cumulative usage across model providers.'
      }
      action={
        aiCredits.length > 0 ? (
          <FluentBadge appearance="outline" color="neutral" className="shrink-0">
            {aiCredits.length}
          </FluentBadge>
        ) : undefined
      }
    >
      {aiCredits.length === 0 ? (
        <EmptyState
          icon={Cpu}
          title={zh ? '暂无模型厂商额度快照' : 'No model provider snapshots'}
          description={
            zh
              ? '前往「系统设置 → 数据源接入」接入 OpenRouter、DeepSeek 等模型厂商即可实时查看剩余额度。'
              : 'Go to Settings → Data Sources to connect OpenRouter, DeepSeek, or other model providers.'
          }
          action={
            <button
              type="button"
              onClick={() => onNavigate('settings', 'sources')}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
            >
              {zh ? '前往接入模型厂商' : 'Connect Model Provider'}
            </button>
          }
        />
      ) : (
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
          {aiCredits.map((a: any) => {
            const extra = safeJsonParse<Record<string, any>>(a.extra_json, {})
            const usageOnly = !!extra?.usage_only
            const balBase = toBaseCurrency(
              Number(a.remaining_balance) || 0,
              a.currency,
              baseCurrency,
              rates
            )
            const low =
              lowBalanceEnabled &&
              !usageOnly &&
              balBase !== null &&
              balBase < lowBalanceThreshold
            return (
              <div
                key={a.id}
                className={`h-full flex flex-col rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-4 space-y-2.5 ${
                  low ? 'border-amber-500/40' : ''
                }`}
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="font-semibold text-sm truncate">
                    {a.account_name}
                  </span>
                  <FluentBadge
                    appearance="tint"
                    color="violet"
                    className="uppercase text-[10px]"
                  >
                    {a.provider}
                  </FluentBadge>
                </div>
                {usageOnly ? (
                  <div className="space-y-1">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[11px] text-[var(--text-muted)]">
                        {zh ? '本月消耗' : 'MTD Usage'}
                      </span>
                      <FluentBadge appearance="tint" color="info">
                        {zh ? '按量统计' : 'Usage-only'}
                      </FluentBadge>
                    </div>
                    <div className="text-2xl font-bold tabular-nums">
                      {fmtMoney(a.total_usage || 0, a.currency)}
                    </div>
                  </div>
                ) : (
                  <div className="flex items-baseline justify-between gap-2">
                    <div className="text-2xl font-bold tabular-nums">
                      {fmtMoney(a.remaining_balance, a.currency)}
                    </div>
                    {low && (
                      <FluentBadge appearance="tint" color="warning">
                        {zh ? '余额偏低' : 'Low'}
                      </FluentBadge>
                    )}
                  </div>
                )}
                <div className="text-xs text-[var(--text-muted)] flex justify-between tabular-nums mt-auto pt-2.5 border-t border-[var(--border)]">
                  <span>
                    {usageOnly
                      ? zh
                        ? '无预付预算'
                        : 'No prepaid budget'
                      : `${zh ? '累计消耗：' : 'Used: '}${fmtMoney(a.total_usage || 0, a.currency)}`}
                  </span>
                  <span>{a.synced_at?.slice(0, 10)}</span>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </SectionCard>
  )
}
