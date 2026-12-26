import React, { useState } from 'react'
import { Cloud, Cpu, Globe } from 'lucide-react'
import { fmtMoney, fmtDateTime, safeJsonParse } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
import { PageKey, SettingsSection, InfraSection } from '../../components/Layout'
import { FluentBadge, EmptyState } from '../../components/FluentUI'
import { SegmentedControl } from '../../components/PagePrimitives'

interface AccountsSnapshotCardProps {
  lang: Lang
  cloudAccounts: any[]
  aiAccounts: any[]
  domainsCount: number
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
}

export const AccountsSnapshotCard: React.FC<AccountsSnapshotCardProps> = ({
  lang,
  cloudAccounts,
  aiAccounts,
  domainsCount,
  onNavigate,
}) => {
  const t = (k: string) => translate(lang, k)
  const [accountFilter, setAccountFilter] = useState<'all' | 'cloud' | 'ai'>('all')

  const totalAccounts = cloudAccounts.length + aiAccounts.length
  const cloudWrapped = cloudAccounts.map((acc: any, idx: number) => ({
    kind: 'cloud' as const,
    key: `cloud-${acc.id || acc.source_id || idx}-${acc.account_name}`,
    raw: acc,
  }))
  const aiWrapped = aiAccounts.map((acc: any, idx: number) => ({
    kind: 'ai' as const,
    key: `ai-${acc.id || acc.source_id || idx}-${acc.account_name}`,
    raw: acc,
  }))

  const filteredTotal =
    accountFilter === 'cloud'
      ? cloudWrapped.length
      : accountFilter === 'ai'
        ? aiWrapped.length
        : totalAccounts

  const unifiedAccounts: Array<{ kind: 'cloud' | 'ai'; key: string; raw: any }> = (() => {
    if (accountFilter === 'cloud') return cloudWrapped.slice(0, 4)
    if (accountFilter === 'ai') return aiWrapped.slice(0, 4)
    const picked: Array<{ kind: 'cloud' | 'ai'; key: string; raw: any }> = []
    const usedKeys = new Set<string>()
    for (const item of cloudWrapped.slice(0, 2)) {
      picked.push(item)
      usedKeys.add(item.key)
    }
    for (const item of aiWrapped.slice(0, 2)) {
      picked.push(item)
      usedKeys.add(item.key)
    }
    if (picked.length < 4) {
      for (const item of [...cloudWrapped, ...aiWrapped]) {
        if (usedKeys.has(item.key)) continue
        picked.push(item)
        usedKeys.add(item.key)
        if (picked.length >= 4) break
      }
    }
    return picked
  })()

  return (
    <div className="card p-5 space-y-4">
      <div className="pb-3.5 border-b border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <div className="flex items-center gap-2">
            <Cloud className="w-4 h-4 text-[var(--accent)] shrink-0" />
            <h3 className="text-sm font-semibold">
              {lang === 'zh' ? '云账号与模型额度' : 'Cloud & Model Accounts'}
            </h3>
          </div>
          <SegmentedControl
            size="sm"
            value={accountFilter}
            onChange={setAccountFilter}
            items={[
              { value: 'all', label: lang === 'zh' ? '全部' : 'All', count: totalAccounts },
              { value: 'cloud', label: lang === 'zh' ? '公有云' : 'Cloud', count: cloudAccounts.length },
              { value: 'ai', label: lang === 'zh' ? '模型厂商' : 'Model Providers', count: aiAccounts.length },
            ]}
          />
        </div>

        <div className="flex flex-wrap items-center gap-2.5">
          <button
            type="button"
            onClick={() => onNavigate('infra', 'domains')}
            className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-md border border-[var(--border)] bg-[var(--surface-2)]/50 text-[11px] font-medium text-[var(--text-secondary)] hover:border-[var(--accent)]/45 hover:text-[var(--accent)] transition-colors cursor-pointer tabular-nums"
          >
            <Globe className="w-3 h-3" />
            <span>
              {lang === 'zh' ? `纳管域名 ${domainsCount}` : `${domainsCount} domains`}
            </span>
          </button>
          <button
            type="button"
            onClick={() => onNavigate('infra', accountFilter === 'ai' ? 'ai' : 'cloud')}
            className="inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] hover:underline cursor-pointer tabular-nums"
          >
            {lang === 'zh'
              ? `查看全部 (${filteredTotal}) →`
              : `View all (${filteredTotal}) →`}
          </button>
        </div>
      </div>

      {unifiedAccounts.length === 0 ? (
        <EmptyState
          icon={accountFilter === 'ai' ? Cpu : Cloud}
          title={
            accountFilter === 'ai'
              ? lang === 'zh' ? '暂未同步模型厂商账号' : 'No synced model provider accounts'
              : lang === 'zh' ? '暂未同步账号数据' : 'No synced accounts yet'
          }
          description={
            lang === 'zh'
              ? '前往数据源接入公有云或模型厂商后，这里会集中展示原生币种余额与消耗'
              : 'Connect cloud or model provider sources to monitor native balances and spend here'
          }
          action={
            <button type="button" onClick={() => onNavigate('settings', 'sources')} className="btn-secondary text-xs h-8">
              {t('connectSource')}
            </button>
          }
        />
      ) : (
        <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3 items-stretch">
          {unifiedAccounts.map(({ kind, key, raw: acc }) => {
            if (kind === 'cloud') {
              const hasTraffic = acc.traffic_total_gb > 0
              const isPostpaidNoBalance =
                ['aws', 'gcp', 'azure', 'hetzner'].includes(String(acc.provider).toLowerCase()) &&
                Number(acc.balance) === 0
              const trafficPct = hasTraffic
                ? Math.min(
                    100,
                    Math.max(
                      0,
                      ((acc.traffic_total_gb - acc.traffic_remaining_gb) / acc.traffic_total_gb) *
                        100,
                    ),
                  )
                : 0
              return (
                <div
                  key={key}
                  className="h-full rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-3.5 flex flex-col gap-2.5 hover:border-[var(--accent)]/35 transition-colors"
                >
                  <div className="flex items-start justify-between gap-2 min-h-[34px]">
                    <div className="min-w-0">
                      <div className="font-semibold text-xs truncate" title={acc.account_name}>
                        {acc.account_name}
                      </div>
                      {acc.synced_at && (
                        <div className="text-[10px] text-[var(--text-muted)] tabular-nums mt-0.5">
                          {fmtDateTime(acc.synced_at)}
                        </div>
                      )}
                    </div>
                    <FluentBadge color="info" appearance="tint" className="uppercase shrink-0">
                      {acc.provider}
                    </FluentBadge>
                  </div>

                  <div className="grid grid-cols-2 gap-2 pt-2.5 border-t border-[var(--border)]/70">
                    <div>
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {lang === 'zh' ? '可用余额' : 'Balance'}
                      </div>
                      {isPostpaidNoBalance ? (
                        <div
                          className="text-sm font-semibold text-[var(--text-muted)]"
                          title={lang === 'zh' ? '后付费账号无余额接口' : 'Post-paid account'}
                        >
                          —
                        </div>
                      ) : (
                        <div className="text-sm font-bold tabular-nums text-emerald-600 dark:text-emerald-400">
                          {fmtMoney(acc.balance, acc.currency)}
                        </div>
                      )}
                      {Number(acc.credit_balance) > 0 && (
                        <div className="text-[10px] text-amber-600 dark:text-amber-400 tabular-nums mt-0.5">
                          {lang === 'zh'
                            ? `含赠金 ${fmtMoney(acc.credit_balance, acc.currency)}`
                            : `incl. credits ${fmtMoney(acc.credit_balance, acc.currency)}`}
                        </div>
                      )}
                    </div>
                    <div className="text-right">
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {lang === 'zh' ? '本月 MTD' : 'MTD'}
                      </div>
                      <div className="text-sm font-bold tabular-nums">
                        {fmtMoney(acc.mtd_spend, acc.currency)}
                      </div>
                      {Number(acc.credits_applied) > 0 && (
                        <div className="text-[10px] text-emerald-600 dark:text-emerald-400 tabular-nums mt-0.5">
                          {lang === 'zh'
                            ? `赠金抵扣 ${fmtMoney(acc.credits_applied, acc.currency)}`
                            : `credits used ${fmtMoney(acc.credits_applied, acc.currency)}`}
                        </div>
                      )}
                    </div>
                  </div>

                  {hasTraffic && (
                    <div className="space-y-1 mt-auto pt-1">
                      <div className="flex items-center justify-between text-[10px] text-[var(--text-muted)] tabular-nums">
                        <span>{lang === 'zh' ? '流量包余量' : 'Traffic Left'}</span>
                        <span>
                          {Number(acc.traffic_remaining_gb || 0).toFixed(0)} /{' '}
                          {Number(acc.traffic_total_gb || 0).toFixed(0)} GB
                        </span>
                      </div>
                      <div className="h-1.5 rounded-full bg-[var(--surface)] overflow-hidden">
                        <div
                          className={`h-full rounded-full ${
                            trafficPct >= 85 ? 'bg-red-500' : 'bg-cyan-500'
                          }`}
                          style={{ width: `${trafficPct}%` }}
                        />
                      </div>
                    </div>
                  )}
                </div>
              )
            }

            const extra = safeJsonParse<Record<string, any>>(acc.extra_json, {})
            const usageOnly = Boolean(extra?.usage_only)
            const lowCredit = !usageOnly && Number(acc.remaining_balance) < 30
            return (
              <div
                key={key}
                className="h-full rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-3.5 flex flex-col gap-2.5 hover:border-violet-500/40 transition-colors"
              >
                <div className="flex items-start justify-between gap-2 min-h-[34px]">
                  <div className="min-w-0">
                    <div className="font-semibold text-xs truncate" title={acc.account_name}>
                      {acc.account_name}
                    </div>
                    {acc.synced_at && (
                      <div className="text-[10px] text-[var(--text-muted)] tabular-nums mt-0.5">
                        {fmtDateTime(acc.synced_at)}
                      </div>
                    )}
                  </div>
                  <div className="flex items-center gap-1 shrink-0">
                    {usageOnly ? (
                      <FluentBadge color="info" appearance="tint" className="!text-[10px]">
                        {lang === 'zh' ? '按量统计' : 'Usage-only'}
                      </FluentBadge>
                    ) : lowCredit ? (
                      <FluentBadge color="warning" appearance="tint" className="!text-[10px]">
                        {lang === 'zh' ? '余额偏低' : 'Low'}
                      </FluentBadge>
                    ) : null}
                    <FluentBadge color="violet" appearance="tint" className="uppercase">
                      {acc.provider}
                    </FluentBadge>
                  </div>
                </div>

                {usageOnly ? (
                  <div className="grid grid-cols-2 gap-2 pt-2.5 border-t border-[var(--border)]/70">
                    <div>
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {lang === 'zh' ? '本月消耗' : 'MTD Spend'}
                      </div>
                      <div className="text-sm font-bold tabular-nums text-[var(--text)]">
                        {fmtMoney(acc.total_usage, acc.currency)}
                      </div>
                    </div>
                    <div className="text-right">
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {lang === 'zh' ? '计费模式' : 'Billing'}
                      </div>
                      <div className="text-xs font-medium text-[var(--text-muted)] mt-0.5">
                        {lang === 'zh' ? '按量后付' : 'Post-paid'}
                      </div>
                    </div>
                  </div>
                ) : (
                  <div className="grid grid-cols-2 gap-2 pt-2.5 border-t border-[var(--border)]/70">
                    <div>
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {lang === 'zh' ? '剩余额度' : 'Remaining'}
                      </div>
                      <div
                        className={`text-sm font-bold tabular-nums ${
                          lowCredit
                            ? 'text-amber-600 dark:text-amber-400'
                            : 'text-emerald-600 dark:text-emerald-400'
                        }`}
                      >
                        {fmtMoney(acc.remaining_balance, acc.currency)}
                      </div>
                    </div>
                    <div className="text-right">
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {lang === 'zh' ? '累计消耗' : 'Total Used'}
                      </div>
                      <div className="text-sm font-bold tabular-nums">
                        {fmtMoney(acc.total_usage, acc.currency)}
                      </div>
                    </div>
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}
