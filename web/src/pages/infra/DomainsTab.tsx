import React from 'react'
import { Globe, RefreshCw } from 'lucide-react'
import { FluentBadge, EmptyState } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import {
  formatProviderBadge,
  formatVendor,
  isDuplicateProviderBadge,
  type ProviderMetaInfo,
} from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'

interface DomainsTabProps {
  lang: Lang
  domains: any[]
  providerMap?: Record<string, ProviderMetaInfo>
  busy: boolean
  onSync: () => void
}

export const DomainsTab: React.FC<DomainsTabProps> = ({
  lang,
  domains,
  providerMap,
  busy,
  onSync,
}) => {
  const { t } = createTranslator(lang)
  const rows = domains.map((d: any) => {
    const registrarLabel = formatVendor(d.registrar, lang)
    const sourceLabel = formatProviderBadge(d.source_type, lang, providerMap)
    const showSourceBadge = Boolean(
      sourceLabel && !isDuplicateProviderBadge(registrarLabel, sourceLabel)
    )
    return { d, registrarLabel, sourceLabel, showSourceBadge }
  })

  return (
    <SectionCard
      icon={Globe}
      title={t('infra.domains.title')}
      action={
        <button
          type="button"
          onClick={onSync}
          disabled={busy}
          className="btn-secondary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs shrink-0 whitespace-nowrap"
        >
          <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
          <span>{t('infra.domains.syncBtn')}</span>
        </button>
      }
    >
      {rows.length === 0 ? (
        <EmptyState
          icon={Globe}
          title={t('infra.domains.emptyTitle')}
          description={t('infra.domains.emptyDesc')}
        />
      ) : (
        <>
          {/* Mobile card list */}
          <div className="sm:hidden rounded-lg border border-[var(--border)] divide-y divide-[var(--border)] overflow-hidden">
            {rows.map(({ d, registrarLabel, sourceLabel, showSourceBadge }) => {
              const urgent = d.days_until != null && d.days_until <= 7
              const warn =
                d.days_until != null && d.days_until > 7 && d.days_until <= 30
              const metaText = [
                registrarLabel || (!showSourceBadge ? '-' : ''),
                d.expires_at ? d.expires_at.slice(0, 10) : '',
              ]
                .filter(Boolean)
                .join(' · ')
              return (
                <div key={d.id} className="p-3 space-y-1 text-xs">
                  <div className="flex items-start justify-between gap-2">
                    <span className="font-semibold text-[var(--text)] break-all min-w-0">
                      {d.domain}
                    </span>
                    <div className="flex items-center gap-1 shrink-0">
                      {d.auto_renew && (
                        <FluentBadge
                          appearance="tint"
                          color="success"
                          className="text-[10px] whitespace-nowrap"
                        >
                          {t('infra.domains.auto')}
                        </FluentBadge>
                      )}
                      {d.days_until != null ? (
                        <FluentBadge
                          appearance={urgent ? 'filled' : 'tint'}
                          color={urgent ? 'danger' : warn ? 'warning' : 'success'}
                          className="text-[10.5px] whitespace-nowrap tabular-nums"
                        >
                          {d.days_until}d{urgent ? t('infra.domains.expiringSuffix') : ''}
                        </FluentBadge>
                      ) : (
                        <span className="text-[var(--text-muted)]">-</span>
                      )}
                    </div>
                  </div>
                  <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--text-muted)] tabular-nums">
                    <span className="truncate min-w-0">{metaText}</span>
                    {showSourceBadge && (
                      <FluentBadge
                        appearance="outline"
                        color="neutral"
                        className="text-[10px] whitespace-nowrap shrink-0"
                      >
                        {sourceLabel}
                      </FluentBadge>
                    )}
                  </div>
                </div>
              )
            })}
          </div>

          {/* Desktop table */}
          <div className="hidden sm:block overflow-x-auto rounded-lg border border-[var(--border)]">
            <table className="w-full min-w-[560px] text-xs">
              <thead className="bg-[var(--surface-2)] text-[var(--text-muted)]">
                <tr>
                  <th className="text-left px-4 py-2.5 font-medium whitespace-nowrap">
                    {t('infra.domains.colDomain')}
                  </th>
                  <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">
                    {t('infra.domains.colRegistrar')}
                  </th>
                  <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">
                    {t('infra.domains.colExpires')}
                  </th>
                  <th className="text-right px-3 py-2.5 font-medium whitespace-nowrap">
                    {t('infra.domains.colDaysLeft')}
                  </th>
                  <th className="text-center px-4 py-2.5 font-medium whitespace-nowrap">
                    {t('infra.domains.colAutoRenew')}
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border)]">
                {rows.map(({ d, registrarLabel, sourceLabel, showSourceBadge }) => {
                  const urgent = d.days_until != null && d.days_until <= 7
                  const warn =
                    d.days_until != null && d.days_until > 7 && d.days_until <= 30
                  return (
                    <tr
                      key={d.id}
                      className="hover:bg-[var(--surface-2)]/40 transition-colors"
                    >
                      <td className="px-4 py-2.5 font-semibold whitespace-nowrap">
                        {d.domain}
                      </td>
                      <td className="px-3 py-2.5 text-[var(--text-muted)] whitespace-nowrap">
                        <div className="inline-flex items-center gap-1.5">
                          {registrarLabel ? (
                            <span>{registrarLabel}</span>
                          ) : !showSourceBadge ? (
                            <span>-</span>
                          ) : null}
                          {showSourceBadge && (
                            <FluentBadge
                              appearance="outline"
                              color="neutral"
                              className="text-[10px] whitespace-nowrap"
                            >
                              {sourceLabel}
                            </FluentBadge>
                          )}
                        </div>
                      </td>
                      <td className="px-3 py-2.5 text-right tabular-nums whitespace-nowrap">
                        {d.expires_at ? d.expires_at.slice(0, 10) : '-'}
                      </td>
                      <td className="px-3 py-2.5 text-right tabular-nums whitespace-nowrap">
                        {d.days_until != null ? (
                          <FluentBadge
                            appearance={urgent ? 'filled' : 'tint'}
                            color={urgent ? 'danger' : warn ? 'warning' : 'success'}
                            className="whitespace-nowrap"
                          >
                            {d.days_until}d{urgent ? t('infra.domains.expiringSuffix') : ''}
                          </FluentBadge>
                        ) : (
                          '-'
                        )}
                      </td>
                      <td className="px-4 py-2.5 text-center whitespace-nowrap">
                        {d.auto_renew ? (
                          <FluentBadge
                            appearance="tint"
                            color="success"
                            className="whitespace-nowrap"
                          >
                            {t('infra.domains.auto')}
                          </FluentBadge>
                        ) : (
                          <span className="text-[var(--text-muted)]">-</span>
                        )}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </>
      )}
    </SectionCard>
  )
}
