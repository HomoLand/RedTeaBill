import React, { useState } from 'react'
import { Cloud, Cpu, Globe } from 'lucide-react'
import { fmtMoney, fmtDateTime, safeJsonParse } from '../../lib/api'
import {
  extractSourceSite,
  formatProviderBadge,
  formatVendor,
  isDuplicateProviderBadge,
  isPostPaidCloud,
} from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
import { PageKey, SettingsSection, InfraSection } from '../../components/Layout'
import { FluentBadge, EmptyState } from '../../components/FluentUI'
import { SegmentedControl, type SegmentedControlItem } from '../../components/PagePrimitives'

interface AccountsSnapshotCardProps {
  lang: Lang
  cloudAccounts: any[]
  aiAccounts: any[]
  domains: any[]
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
}

type FilterKey = 'all' | 'cloud' | 'ai' | 'domains'
type UnifiedItem = { kind: 'cloud' | 'ai' | 'domain'; key: string; raw: any }

export const AccountsSnapshotCard: React.FC<AccountsSnapshotCardProps> = ({
  lang,
  cloudAccounts,
  aiAccounts,
  domains,
  onNavigate,
}) => {
  const { t } = createTranslator(lang)
  const [accountFilter, setAccountFilter] = useState<FilterKey>('all')

  const totalCount = cloudAccounts.length + aiAccounts.length + domains.length
  const cloudWrapped: UnifiedItem[] = cloudAccounts.map((acc: any, idx: number) => ({
    kind: 'cloud',
    key: `cloud-${acc.id || acc.source_id || idx}-${acc.account_name}`,
    raw: acc,
  }))
  const aiWrapped: UnifiedItem[] = aiAccounts.map((acc: any, idx: number) => ({
    kind: 'ai',
    key: `ai-${acc.id || acc.source_id || idx}-${acc.account_name}`,
    raw: acc,
  }))
  const domainWrapped: UnifiedItem[] = domains.map((d: any, idx: number) => ({
    kind: 'domain',
    key: `domain-${d.id || d.domain || idx}`,
    raw: d,
  }))

  const expiringDomains = domainWrapped.filter(
    (item) => item.raw?.days_until != null && Number(item.raw.days_until) <= 30,
  )
  const urgentDomains = domainWrapped.filter(
    (item) => item.raw?.days_until != null && Number(item.raw.days_until) <= 7,
  )

  const filteredTotal =
    accountFilter === 'cloud'
      ? cloudWrapped.length
      : accountFilter === 'ai'
        ? aiWrapped.length
        : accountFilter === 'domains'
          ? domainWrapped.length
          : totalCount

  const unifiedItems: UnifiedItem[] = (() => {
    if (accountFilter === 'cloud') return cloudWrapped.slice(0, 4)
    if (accountFilter === 'ai') return aiWrapped.slice(0, 4)
    if (accountFilter === 'domains') {
      return expiringDomains.length > 0
        ? expiringDomains.slice(0, 8)
        : domainWrapped.slice(0, 4)
    }

    const picked: UnifiedItem[] = []
    const usedKeys = new Set<string>()
    const add = (item: UnifiedItem) => {
      if (usedKeys.has(item.key) || picked.length >= 4) return
      picked.push(item)
      usedKeys.add(item.key)
    }

    if (expiringDomains.length > 0) {
      add(expiringDomains[0])
      for (const item of cloudWrapped.slice(0, 2)) add(item)
      for (const item of aiWrapped.slice(0, 1)) add(item)
    } else {
      for (const item of cloudWrapped.slice(0, 2)) add(item)
      for (const item of aiWrapped.slice(0, 2)) add(item)
    }

    if (picked.length < 4) {
      for (const item of [...cloudWrapped, ...aiWrapped, ...domainWrapped]) {
        add(item)
      }
    }
    return picked
  })()

  const filterItems: SegmentedControlItem<FilterKey>[] = [
    { value: 'all', label: t('dashboard.accounts.filterAll'), count: totalCount },
    { value: 'cloud', label: t('dashboard.accounts.filterCloud'), count: cloudAccounts.length },
    { value: 'ai', label: t('dashboard.accounts.filterAi'), count: aiAccounts.length },
    {
      value: 'domains',
      label: t('dashboard.accounts.filterDomains'),
      count: domains.length,
      dotColor:
        urgentDomains.length > 0
          ? 'danger'
          : expiringDomains.length > 0
            ? 'warning'
            : undefined,
    },
  ]

  const viewAllTarget: InfraSection =
    accountFilter === 'domains'
      ? 'domains'
      : accountFilter === 'ai'
        ? 'ai'
        : 'cloud'

  const gridColsClass =
    unifiedItems.length === 1
      ? 'grid-cols-1'
      : unifiedItems.length === 2
        ? 'grid-cols-1 sm:grid-cols-2'
        : unifiedItems.length === 3
          ? 'grid-cols-1 sm:grid-cols-3'
          : 'grid-cols-1 sm:grid-cols-2 xl:grid-cols-4'

  const renderDomainCountdown = (daysRaw: any) => {
    if (daysRaw == null) return null
    const days = Number(daysRaw)
    if (!Number.isFinite(days)) return null
    if (days < 0) {
      return (
        <FluentBadge color="danger" appearance="filled" className="!text-[10px] tabular-nums">
          {t('overdueDays')} {Math.abs(days)}d
        </FluentBadge>
      )
    }
    if (days === 0) {
      return (
        <FluentBadge color="danger" appearance="filled" className="!text-[10px]">
          {t('dueToday')}
        </FluentBadge>
      )
    }
    if (days <= 7) {
      return (
        <FluentBadge color="danger" appearance="filled" className="!text-[10px] tabular-nums">
          {days}{t('daysLeft')}
        </FluentBadge>
      )
    }
    if (days <= 30) {
      return (
        <FluentBadge color="warning" appearance="tint" className="!text-[10px] tabular-nums">
          {days}{t('daysLeft')}
        </FluentBadge>
      )
    }
    return (
      <FluentBadge color="neutral" appearance="tint" className="!text-[10px] tabular-nums">
        {days}{t('daysLeft')}
      </FluentBadge>
    )
  }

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
            onClick={() => onNavigate('infra', viewAllTarget)}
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
          onClick={() => onNavigate('infra', viewAllTarget)}
          className="hidden sm:inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] hover:underline cursor-pointer tabular-nums whitespace-nowrap shrink-0"
        >
          {t('dashboard.accounts.viewAll', { count: filteredTotal })}
        </button>
      </div>

      {unifiedItems.length === 0 ? (
        <EmptyState
          icon={
            accountFilter === 'domains'
              ? Globe
              : accountFilter === 'ai'
                ? Cpu
                : Cloud
          }
          title={
            accountFilter === 'domains'
              ? t('dashboard.accounts.emptyDomainsTitle')
              : accountFilter === 'ai'
                ? t('dashboard.accounts.emptyAiTitle')
                : t('dashboard.accounts.emptyTitle')
          }
          action={
            accountFilter !== 'domains' ? (
              <button
                type="button"
                onClick={() => onNavigate('settings', 'sources')}
                className="btn-secondary text-xs !h-8 whitespace-nowrap"
              >
                {t('connectSource')}
              </button>
            ) : (
              <button
                type="button"
                onClick={() => onNavigate('infra', 'domains')}
                className="btn-secondary text-xs !h-8 whitespace-nowrap"
              >
                {t('dashboard.accounts.viewAll', { count: domains.length })}
              </button>
            )
          }
        />
      ) : (
        <div className={`grid ${gridColsClass} gap-2.5 sm:gap-3 items-stretch`}>
          {unifiedItems.map(({ kind, key, raw }) => {
            if (kind === 'domain') {
              const registrarLabel = formatVendor(raw.registrar, lang)
              const expiresDate = raw.expires_at ? String(raw.expires_at).slice(0, 10) : '—'
              const hasPrice = Number(raw.amount) > 0
              const sourceLabel =
                raw.source_type === 'subscription'
                  ? ''
                  : formatProviderBadge(raw.source_type, lang) || ''
              const showSource =
                !hasPrice &&
                Boolean(sourceLabel && !isDuplicateProviderBadge(registrarLabel, sourceLabel))
              return (
                <div
                  key={key}
                  className="h-full rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 flex flex-col gap-2 hover:border-sky-500/40 transition-colors"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="font-semibold text-xs truncate" title={raw.domain}>
                        {raw.domain}
                      </div>
                      <div className="flex flex-wrap items-center gap-1 mt-1">
                        {registrarLabel && (
                          <FluentBadge color="neutral" appearance="outline" className="!text-[10px] !px-1.5 !py-0">
                            {registrarLabel}
                          </FluentBadge>
                        )}
                        {raw.auto_renew && (
                          <FluentBadge color="success" appearance="tint" className="!text-[10px] !px-1.5 !py-0">
                            {t('dashboard.accounts.autoRenew')}
                          </FluentBadge>
                        )}
                      </div>
                    </div>
                    <div className="shrink-0">
                      {renderDomainCountdown(raw.days_until)}
                    </div>
                  </div>

                  <div
                    className={`grid ${
                      hasPrice || showSource ? 'grid-cols-2' : 'grid-cols-1'
                    } gap-2 pt-2 mt-auto border-t border-[var(--border)]/70`}
                  >
                    <div>
                      <div className="text-[10px] text-[var(--text-muted)]">
                        {t('dashboard.accounts.domainExpires')}
                      </div>
                      <div className="text-xs font-semibold tabular-nums text-[var(--text)] mt-0.5">
                        {expiresDate}
                      </div>
                    </div>
                    {(hasPrice || showSource) && (
                      <div className="text-right min-w-0">
                        <div className="text-[10px] text-[var(--text-muted)]">
                          {hasPrice
                            ? t('dashboard.accounts.domainRenewPrice')
                            : t('dashboard.accounts.domainSource')}
                        </div>
                        <div className="text-xs font-semibold tabular-nums text-[var(--text)] mt-0.5 truncate">
                          {hasPrice
                            ? fmtMoney(raw.amount, raw.currency || 'USD', lang)
                            : sourceLabel}
                        </div>
                      </div>
                    )}
                  </div>
                </div>
              )
            }

            if (kind === 'cloud') {
              const acc = raw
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
              const providerBadge = formatProviderBadge(
                acc.provider,
                lang,
                undefined,
                extractSourceSite(acc),
              )
              const showProviderBadge = Boolean(
                providerBadge && !isDuplicateProviderBadge(acc.account_name, providerBadge),
              )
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
                    {showProviderBadge && (
                      <FluentBadge color="info" appearance="tint" className="shrink-0">
                        {providerBadge}
                      </FluentBadge>
                    )}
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

            const acc = raw
            const extra = safeJsonParse<Record<string, any>>(acc.extra_json, {})
            const usageOnly = Boolean(extra?.usage_only)
            const lowCredit = !usageOnly && Number(acc.remaining_balance) < 30
            const providerBadge = formatProviderBadge(acc.provider, lang)
            const showProviderBadge = Boolean(
              providerBadge && !isDuplicateProviderBadge(acc.account_name, providerBadge),
            )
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
                  {(usageOnly || lowCredit || showProviderBadge) && (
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
                      {showProviderBadge && (
                        <FluentBadge color="violet" appearance="tint">
                          {providerBadge}
                        </FluentBadge>
                      )}
                    </div>
                  )}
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
    </div>
  )
}
