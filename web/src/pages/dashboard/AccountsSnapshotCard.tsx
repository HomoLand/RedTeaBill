import React, { useState } from 'react'
import { Cloud, Cpu, Globe, ChevronRight } from 'lucide-react'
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
  expiringDomainsCount?: number
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
}

export const AccountsSnapshotCard: React.FC<AccountsSnapshotCardProps> = ({
  lang,
  cloudAccounts,
  aiAccounts,
  domainsCount,
  expiringDomainsCount = 0,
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

  const filterItems = [
    { value: 'all' as const, label: t('dashboard.accounts.filterAll'), count: totalAccounts },
    { value: 'cloud' as const, label: t('dashboard.accounts.filterCloud'), count: cloudAccounts.length },
    { value: 'ai' as const, label: t('dashboard.accounts.filterAi'), count: aiAccounts.length },
  ]

  const gridColsClass =
    unifiedAccounts.length === 1
      ? 'grid-cols-1'
      : unifiedAccounts.length === 2
        ? 'grid-cols-1 sm:grid-cols-2'
        : unifiedAccounts.length === 3
          ? 'grid-cols-1 sm:grid-cols-3'
          : 'grid-cols-1 sm:grid-cols-2 xl:grid-cols-4'

  return (
    <div className="card p-3.5 sm:p-5 space-y-3.5 sm:space-y-4">
      <div className="pb-3 border-b border-[var(--border)] space-y-2.5 sm:space-y-0 sm:flex sm:items-center sm:justify-between sm:gap-3">
        {/* Row 1: [icon] Title (+ desktop SegmentedControl) + primary action (always non-wrapping) */}
        <div className="flex items-center justify-between sm:justify-start gap-2 sm:gap-2.5 min-w-0">
          <div className="flex items-center gap-2 min-w-0">
            <Cloud className="w-4 h-4 text-[var(--accent)] shrink-0" />
            <h3 className="text-sm font-semibold whitespace-nowrap truncate">
              {t('dashboard.accounts.title')}
            </h3>
          </div>
          <button
            type="button"
            onClick={() => onNavigate('infra', accountFilter === 'ai' ? 'ai' : 'cloud')}
            className="sm:hidden inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] hover:underline cursor-pointer tabular-nums whitespace-nowrap shrink-0"
          >
            {t('dashboard.accounts.viewAll', { count: filteredTotal })}
          </button>
          <div className="hidden sm:block shrink-0">
            <SegmentedControl
              size="sm"
              value={accountFilter}
              onChange={setAccountFilter}
              items={filterItems}
            />
          </div>
        </div>

        {/* Mobile Row 2: full-width equal-segment filter control */}
        <div className="sm:hidden">
          <SegmentedControl
            size="sm"
            fullWidth
            value={accountFilter}
            onChange={setAccountFilter}
            items={filterItems}
          />
        </div>

        {/* Desktop Row 1 right: View All */}
        <button
          type="button"
          onClick={() => onNavigate('infra', accountFilter === 'ai' ? 'ai' : 'cloud')}
          className="hidden sm:inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] hover:underline cursor-pointer tabular-nums whitespace-nowrap shrink-0"
        >
          {t('dashboard.accounts.viewAll', { count: filteredTotal })}
        </button>
      </div>

      {unifiedAccounts.length === 0 ? (
        <EmptyState
          icon={accountFilter === 'ai' ? Cpu : Cloud}
          title={
            accountFilter === 'ai'
              ? t('dashboard.accounts.emptyAiTitle')
              : t('dashboard.accounts.emptyTitle')
          }
          action={
            <button type="button" onClick={() => onNavigate('settings', 'sources')} className="btn-secondary text-xs !h-8 whitespace-nowrap">
              {t('connectSource')}
            </button>
          }
        />
      ) : (
        <div className={`grid ${gridColsClass} gap-2.5 sm:gap-3 items-stretch`}>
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
                  className="h-full rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 flex flex-col gap-2 hover:border-[var(--accent)]/35 transition-colors"
                >
                  <div className="flex items-start justify-between gap-2">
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

                  <div className="grid grid-cols-2 gap-2 pt-2 border-t border-[var(--border)]/70">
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
                className="h-full rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 flex flex-col gap-2 hover:border-violet-500/40 transition-colors"
              >
                <div className="flex items-start justify-between gap-2">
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
                  <div className="grid grid-cols-2 gap-2 pt-2 border-t border-[var(--border)]/70">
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
                  <div className="grid grid-cols-2 gap-2 pt-2 border-t border-[var(--border)]/70">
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

      {/* Option B: Full-width clickable domains summary strip */}
      <button
        type="button"
        onClick={() => onNavigate('infra', 'domains')}
        className="w-full flex items-center justify-between gap-2 px-3 py-2 rounded-lg border border-[var(--border)] bg-[var(--surface-subtle)] hover:border-[var(--border-strong)] hover:bg-[var(--surface-hover)] transition-colors cursor-pointer text-xs"
      >
        <span className="inline-flex items-center gap-2 min-w-0">
          <Globe className="w-3.5 h-3.5 text-sky-500 shrink-0" />
          <span className="font-medium text-[var(--text)] whitespace-nowrap">
            {t('dashboard.accounts.domainsLabel')}
          </span>
          {expiringDomainsCount > 0 && (
            <FluentBadge
              color="warning"
              appearance="tint"
              className="!h-5 !py-0 !px-1.5 !text-[10px] tabular-nums shrink-0"
            >
              {t('dashboard.accounts.domainsExpiring', { count: expiringDomainsCount })}
            </FluentBadge>
          )}
        </span>
        <span className="inline-flex items-center gap-1 shrink-0 tabular-nums">
          <span className="font-semibold text-[var(--text)]">{domainsCount}</span>
          <ChevronRight className="w-3.5 h-3.5 text-[var(--text-muted)] shrink-0" />
        </span>
      </button>
    </div>
  )
}
