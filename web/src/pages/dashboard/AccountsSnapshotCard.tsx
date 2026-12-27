import React, { useState } from 'react'
import { Cloud, Cpu, Globe } from 'lucide-react'
import { fmtMoney, fmtDateTime, safeJsonParse } from '../../lib/api'
import { formatProviderBadge, isPostPaidCloud } from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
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
  const { t } = createTranslator(lang)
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
    <div className="card p-3.5 sm:p-5 space-y-3.5 sm:space-y-4">
      <div className="pb-3 sm:pb-3.5 border-b border-[var(--border)] flex flex-wrap items-center justify-between gap-2.5 sm:gap-3">
        <div className="flex flex-wrap items-center gap-2.5 sm:gap-3 max-w-full">
          <div className="flex items-center gap-2">
            <Cloud className="w-4 h-4 text-[var(--accent)] shrink-0" />
            <h3 className="text-sm font-semibold">{t('dashboard.accounts.title')}</h3>
          </div>
          <SegmentedControl
            size="sm"
            value={accountFilter}
            onChange={setAccountFilter}
            items={[
              { value: 'all', label: t('dashboard.accounts.filterAll'), count: totalAccounts },
              { value: 'cloud', label: t('dashboard.accounts.filterCloud'), count: cloudAccounts.length },
              { value: 'ai', label: t('dashboard.accounts.filterAi'), count: aiAccounts.length },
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
            <span>{t('dashboard.accounts.domainsPill', { count: domainsCount })}</span>
          </button>
          <button
            type="button"
            onClick={() => onNavigate('infra', accountFilter === 'ai' ? 'ai' : 'cloud')}
            className="inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] hover:underline cursor-pointer tabular-nums"
          >
            {t('dashboard.accounts.viewAll', { count: filteredTotal })}
          </button>
        </div>
      </div>

      {unifiedAccounts.length === 0 ? (
        <EmptyState
          icon={accountFilter === 'ai' ? Cpu : Cloud}
          title={
            accountFilter === 'ai'
              ? t('dashboard.accounts.emptyAiTitle')
              : t('dashboard.accounts.emptyTitle')
          }
          description={t('dashboard.accounts.emptyDesc')}
          action={
            <button type="button" onClick={() => onNavigate('settings', 'sources')} className="btn-secondary text-xs h-8">
              {t('connectSource')}
            </button>
          }
        />
      ) : (
        <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-2.5 sm:gap-3 items-stretch">
          {unifiedAccounts.map(({ kind, key, raw: acc }) => {
            if (kind === 'cloud') {
              const hasTraffic = acc.traffic_total_gb > 0
              const isPostpaidNoBalance =
                isPostPaidCloud(acc.provider) && Number(acc.balance) === 0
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
                    <FluentBadge color="info" appearance="tint" className="shrink-0">
                      {formatProviderBadge(acc.provider, lang)}
                    </FluentBadge>
                  </div>

                  <div className="grid grid-cols-2 gap-2 pt-2.5 border-t border-[var(--border)]/70">
                    <div>
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {t('dashboard.accounts.balance')}
                      </div>
                      {isPostpaidNoBalance ? (
                        <div
                          className="text-sm font-semibold text-[var(--text-muted)]"
                          title={t('dashboard.accounts.postpaidHint')}
                        >
                          —
                        </div>
                      ) : (
                        <div className="text-sm font-bold tabular-nums text-emerald-600 dark:text-emerald-400">
                          {fmtMoney(acc.balance, acc.currency, lang)}
                        </div>
                      )}
                      {Number(acc.credit_balance) > 0 && (
                        <div className="text-[10px] text-amber-600 dark:text-amber-400 tabular-nums mt-0.5">
                          {t('dashboard.accounts.inclCredits', {
                            amount: fmtMoney(acc.credit_balance, acc.currency, lang),
                          })}
                        </div>
                      )}
                    </div>
                    <div className="text-right">
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {t('dashboard.accounts.mtd')}
                      </div>
                      <div className="text-sm font-bold tabular-nums">
                        {fmtMoney(acc.mtd_spend, acc.currency, lang)}
                      </div>
                      {Number(acc.credits_applied) > 0 && (
                        <div className="text-[10px] text-emerald-600 dark:text-emerald-400 tabular-nums mt-0.5">
                          {t('dashboard.accounts.creditsUsed', {
                            amount: fmtMoney(acc.credits_applied, acc.currency, lang),
                          })}
                        </div>
                      )}
                    </div>
                  </div>

                  {hasTraffic && (
                    <div className="space-y-1 mt-auto pt-1">
                      <div className="flex items-center justify-between text-[10px] text-[var(--text-muted)] tabular-nums">
                        <span>{t('dashboard.accounts.trafficLeft')}</span>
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
                        {t('dashboard.accounts.usageOnly')}
                      </FluentBadge>
                    ) : lowCredit ? (
                      <FluentBadge color="warning" appearance="tint" className="!text-[10px]">
                        {t('dashboard.accounts.lowBalance')}
                      </FluentBadge>
                    ) : null}
                    <FluentBadge color="violet" appearance="tint">
                      {formatProviderBadge(acc.provider, lang)}
                    </FluentBadge>
                  </div>
                </div>

                {usageOnly ? (
                  <div className="grid grid-cols-2 gap-2 pt-2.5 border-t border-[var(--border)]/70">
                    <div>
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {t('dashboard.accounts.mtdSpend')}
                      </div>
                      <div className="text-sm font-bold tabular-nums text-[var(--text)]">
                        {fmtMoney(acc.total_usage, acc.currency, lang)}
                      </div>
                    </div>
                    <div className="text-right">
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {t('dashboard.accounts.billingMode')}
                      </div>
                      <div className="text-xs font-medium text-[var(--text-muted)] mt-0.5">
                        {t('dashboard.accounts.postpaidMode')}
                      </div>
                    </div>
                  </div>
                ) : (
                  <div className="grid grid-cols-2 gap-2 pt-2.5 border-t border-[var(--border)]/70">
                    <div>
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {t('dashboard.accounts.remaining')}
                      </div>
                      <div
                        className={`text-sm font-bold tabular-nums ${
                          lowCredit
                            ? 'text-amber-600 dark:text-amber-400'
                            : 'text-emerald-600 dark:text-emerald-400'
                        }`}
                      >
                        {fmtMoney(acc.remaining_balance, acc.currency, lang)}
                      </div>
                    </div>
                    <div className="text-right">
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {t('dashboard.accounts.totalUsed')}
                      </div>
                      <div className="text-sm font-bold tabular-nums">
                        {fmtMoney(acc.total_usage, acc.currency, lang)}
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
