import React from 'react'
import { Globe, RefreshCw } from 'lucide-react'
import { FluentBadge, EmptyState } from '../../components/FluentUI'
import { SectionCard } from '../../components/PagePrimitives'
import { Lang, createTranslator } from '../../i18n'

interface DomainsTabProps {
  lang: Lang
  domains: any[]
  busy: boolean
  onSyncRDAP: () => void
}

export const DomainsTab: React.FC<DomainsTabProps> = ({
  lang,
  domains,
  busy,
  onSyncRDAP,
}) => {
  const { t } = createTranslator(lang)

  return (
    <SectionCard
      icon={Globe}
      title={t('infra.domains.title')}
      subtitle={t('infra.domains.subtitle')}
      action={
        <button
          type="button"
          onClick={onSyncRDAP}
          disabled={busy}
          className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
        >
          <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
          <span>{t('infra.domains.runCheck')}</span>
        </button>
      }
    >
      {domains.length === 0 ? (
        <EmptyState
          icon={Globe}
          title={t('infra.domains.emptyTitle')}
          description={t('infra.domains.emptyDesc')}
        />
      ) : (
        <div className="overflow-x-auto rounded-lg border border-[var(--border)]">
          <table className="w-full min-w-[640px] text-xs">
            <thead className="bg-[var(--surface-2)] text-[var(--text-muted)]">
              <tr>
                <th className="text-left px-4 py-3 font-medium whitespace-nowrap">
                  {t('infra.domains.colDomain')}
                </th>
                <th className="text-left px-3 py-3 font-medium whitespace-nowrap">
                  {t('infra.domains.colRegistrar')}
                </th>
                <th className="text-right px-3 py-3 font-medium whitespace-nowrap">
                  {t('infra.domains.colExpires')}
                </th>
                <th className="text-right px-3 py-3 font-medium whitespace-nowrap">
                  {t('infra.domains.colDaysLeft')}
                </th>
                <th className="text-center px-3 py-3 font-medium whitespace-nowrap">
                  {t('infra.domains.colAutoRenew')}
                </th>
                <th className="text-center px-4 py-3 font-medium whitespace-nowrap">
                  {t('infra.domains.colSource')}
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--border)]">
              {domains.map((d: any) => {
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
                      {d.registrar || '-'}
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
                    <td className="px-3 py-2.5 text-center whitespace-nowrap">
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
                    <td className="px-4 py-2.5 text-center whitespace-nowrap">
                      <FluentBadge
                        appearance="outline"
                        color="neutral"
                        className="uppercase text-[10px] whitespace-nowrap"
                      >
                        {d.source_type}
                      </FluentBadge>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
    </SectionCard>
  )
}
