import React, { useEffect, useState } from 'react'
import { Sparkles, RefreshCw, ChevronDown, ChevronUp, TrendingDown } from 'lucide-react'
import { api, fmtDateTime, fmtMoney } from '../../lib/api'
import { Lang, createTranslator, type I18nKey } from '../../i18n'
import { FluentBadge, type ToastFn } from '../../components/FluentUI'

interface CostInsightItem {
  id: string
  severity: 'high' | 'medium' | 'low' | string
  category: string
  title: string
  summary: string
  evidence: string
  action: string
  estimated_monthly_saving: number
  related_targets?: string[]
}

interface CostInsightsReport {
  summary: string
  health_score: number
  potential_monthly_saving: number
  currency: string
  highlights?: string[]
  recommendations: CostInsightItem[]
  generated_at: string
  model: string
  language: string
}

interface CostInsightsCardProps {
  lang: Lang
  refreshTick: number
  onToast?: ToastFn
}

const CATEGORY_KEY_MAP: Record<string, I18nKey> = {
  low_utilization: 'dashboard.insights.catLowUtil',
  renewal_optimization: 'dashboard.insights.catRenewal',
  redundancy: 'dashboard.insights.catRedundancy',
  cost_anomaly: 'dashboard.insights.catAnomaly',
  power_efficiency: 'dashboard.insights.catPower',
  credit_management: 'dashboard.insights.catCredit',
}

export const CostInsightsCard: React.FC<CostInsightsCardProps> = ({
  lang,
  refreshTick,
  onToast,
}) => {
  const { t } = createTranslator(lang)
  const [llmEnabled, setLlmEnabled] = useState<boolean>(false)
  const [insightsEnabled, setInsightsEnabled] = useState<boolean>(false)
  const [insightsSchedule, setInsightsSchedule] = useState<string>('manual')
  const [loaded, setLoaded] = useState<boolean>(false)
  const [report, setReport] = useState<CostInsightsReport | null>(null)
  const [analyzing, setAnalyzing] = useState<boolean>(false)
  const [expanded, setExpanded] = useState<boolean>(true)

  useEffect(() => {
    let cancelled = false
    api<{ llm_enabled: boolean; insights_enabled?: boolean; insights_schedule?: string; report: CostInsightsReport | null }>('/api/v1/llm/insights')
      .then((res) => {
        if (cancelled) return
        setLlmEnabled(Boolean(res?.llm_enabled))
        setInsightsEnabled(Boolean(res?.insights_enabled))
        setInsightsSchedule(res?.insights_schedule || 'manual')
        setReport(res?.report || null)
        setLoaded(true)
      })
      .catch(() => {
        if (!cancelled) setLoaded(true)
      })
    return () => {
      cancelled = true
    }
  }, [refreshTick])

  const runAnalysis = async () => {
    if (analyzing) return
    setAnalyzing(true)
    try {
      const res = await api<{ llm_enabled: boolean; insights_enabled?: boolean; insights_schedule?: string; report: CostInsightsReport }>(
        '/api/v1/llm/insights',
        {
          method: 'POST',
          body: JSON.stringify({ lang }),
        },
      )
      setLlmEnabled(Boolean(res?.llm_enabled))
      setInsightsEnabled(res?.insights_enabled !== false)
      if (res?.insights_schedule) setInsightsSchedule(res.insights_schedule)
      setReport(res?.report || null)
      setExpanded(true)
      onToast?.(t('dashboard.insights.doneToast'), 'success')
    } catch (e: any) {
      onToast?.(e.message || t('dashboard.insights.failedToast'), 'error')
    } finally {
      setAnalyzing(false)
    }
  }

  if (!loaded || !llmEnabled || !insightsEnabled) return null

  const scoreColor = (score: number): 'success' | 'warning' | 'danger' => {
    if (score >= 80) return 'success'
    if (score >= 60) return 'warning'
    return 'danger'
  }

  const severityStyles = (sev: string) => {
    if (sev === 'high') {
      return {
        bar: 'bg-red-500',
        badge: 'danger' as const,
        label: t('dashboard.insights.sevHigh'),
      }
    }
    if (sev === 'medium') {
      return {
        bar: 'bg-amber-500',
        badge: 'warning' as const,
        label: t('dashboard.insights.sevMedium'),
      }
    }
    return {
      bar: 'bg-sky-500',
      badge: 'info' as const,
      label: t('dashboard.insights.sevLow'),
    }
  }

  const hasScheduleBadge =
    insightsSchedule === 'daily' ||
    insightsSchedule === 'weekly' ||
    insightsSchedule === 'monthly'
  const hasSavingBadge = Boolean(report && report.potential_monthly_saving > 0)
  const hasBadges = hasScheduleBadge || Boolean(report)

  const leftBadges = (
    <>
      {hasScheduleBadge && (
        <FluentBadge color="neutral" appearance="tint" className="!h-6 !py-0 !px-2 !text-[10.5px] shrink-0">
          {t(
            insightsSchedule === 'daily'
              ? 'dashboard.insights.autoDaily'
              : insightsSchedule === 'weekly'
                ? 'dashboard.insights.autoWeekly'
                : 'dashboard.insights.autoMonthly'
          )}
        </FluentBadge>
      )}
      {report && (
        <FluentBadge
          color={scoreColor(report.health_score)}
          appearance="tint"
          className="!h-6 !py-0 !px-2 tabular-nums !text-[10.5px] shrink-0"
        >
          {t('dashboard.insights.scoreBadge', { score: report.health_score })}
        </FluentBadge>
      )}
    </>
  )

  const savingBadge = hasSavingBadge && report ? (
    <FluentBadge color="success" appearance="tint" className="!h-6 !py-0 !px-2 tabular-nums !text-[10.5px] shrink-0">
      <span className="inline-flex items-center gap-1">
        <TrendingDown className="w-3 h-3 shrink-0" />
        {t('dashboard.insights.savingBadge', {
          amount: fmtMoney(report.potential_monthly_saving, report.currency || 'CNY', lang),
        })}
      </span>
    </FluentBadge>
  ) : null

  const actionButtons = (
    <>
      {report && (
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          className="btn-subtle !h-8 !py-0 !px-2 text-xs inline-flex items-center gap-1 whitespace-nowrap shrink-0"
        >
          {expanded ? (
            <>
              <ChevronUp className="w-3.5 h-3.5 shrink-0" />
              <span>{t('dashboard.insights.collapse')}</span>
            </>
          ) : (
            <>
              <ChevronDown className="w-3.5 h-3.5 shrink-0" />
              <span>{t('dashboard.insights.expand')}</span>
            </>
          )}
        </button>
      )}
      <button
        type="button"
        onClick={runAnalysis}
        disabled={analyzing}
        className="btn-primary !h-8 !min-h-0 !py-0 !px-2.5 text-xs inline-flex items-center gap-1.5 whitespace-nowrap shrink-0"
      >
        <RefreshCw className={`w-3.5 h-3.5 shrink-0 ${analyzing ? 'animate-spin' : ''}`} />
        <span>
          {analyzing
            ? t('dashboard.insights.analyzing')
            : report
              ? t('dashboard.insights.rerunBtn')
              : t('dashboard.insights.analyzeBtn')}
        </span>
      </button>
    </>
  )

  const highlights = Array.isArray(report?.highlights) ? report.highlights : []
  const highlightsGridClass =
    highlights.length === 1
      ? 'grid-cols-1'
      : highlights.length === 3
        ? 'grid-cols-1 md:grid-cols-3'
        : 'grid-cols-1 md:grid-cols-2'
  const highlightsHasOddTail = highlights.length >= 5 && highlights.length % 2 === 1

  const recs = report?.recommendations || []
  const recsGridClass = recs.length === 1 ? 'grid-cols-1' : 'grid-cols-1 lg:grid-cols-2'
  const recsHasOddTail = recs.length >= 3 && recs.length % 2 === 1

  return (
    <div className="card p-3.5 sm:p-5 space-y-3.5 sm:space-y-4">
      <div className="pb-3 border-b border-[var(--border)] flex flex-col lg:flex-row lg:items-center lg:justify-between gap-2">
        {/* Row 1: [icon] Title + primary action (always non-wrapping) */}
        <div className="flex items-center justify-between gap-2 min-w-0 lg:flex-1">
          <div className="flex items-center gap-2 min-w-0 shrink-0">
            <Sparkles className="w-4 h-4 text-violet-600 dark:text-violet-400 shrink-0" />
            <h3 className="text-sm font-semibold whitespace-nowrap truncate">
              {t('dashboard.insights.title')}
            </h3>
          </div>

          {hasBadges && (
            <div className="hidden lg:flex flex-wrap items-center gap-1.5 min-w-0 flex-1">
              {leftBadges}
              {savingBadge}
            </div>
          )}

          <div className="flex lg:hidden items-center gap-1.5 shrink-0">
            {actionButtons}
          </div>
        </div>

        {/* Row 2 (mobile/tablet): uniform-height bilaterally anchored badge strip */}
        {hasBadges && (
          <div className="flex lg:hidden flex-wrap items-center justify-between gap-1.5">
            <div className="flex items-center gap-1.5">{leftBadges}</div>
            {savingBadge}
          </div>
        )}

        <div className="hidden lg:flex items-center gap-1.5 shrink-0">
          {actionButtons}
        </div>
      </div>

      {!report ? (
        <p className="text-xs text-[var(--text-muted)] leading-relaxed">
          {t('dashboard.insights.emptyDesc')}
        </p>
      ) : (
        <div className="space-y-3">
          <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 text-xs">
            <p className="text-[var(--text-secondary)] leading-relaxed flex-1 min-w-[160px] break-words">
              {report.summary}
            </p>
            <span className="text-[10.5px] text-[var(--text-muted)] tabular-nums shrink-0">
              {t('dashboard.insights.meta', {
                model: report.model,
                time: fmtDateTime(report.generated_at),
              })}
            </span>
          </div>

          {expanded && (
            <>
              {highlights.length > 0 && (
                <div className={`grid ${highlightsGridClass} gap-2`}>
                  {highlights.map((h, i) => {
                    const spanFull = highlightsHasOddTail && i === highlights.length - 1
                    return (
                      <div
                        key={i}
                        className={`flex items-start gap-2 rounded-lg px-2.5 py-2 text-[11.5px] leading-snug bg-[var(--surface-2)]/70 border border-[var(--border)] text-[var(--text-secondary)] break-words ${
                          spanFull ? 'md:col-span-2' : ''
                        }`}
                      >
                        <span
                          aria-hidden="true"
                          className="w-1.5 h-1.5 rounded-full bg-[var(--accent)] mt-1.5 shrink-0"
                        />
                        <span className="min-w-0 flex-1">{h}</span>
                      </div>
                    )
                  })}
                </div>
              )}

              {recs.length > 0 ? (
                <div className={`grid ${recsGridClass} gap-2.5`}>
                  {recs.map((rec, idx) => {
                    const sev = severityStyles(rec.severity)
                    const catKey = CATEGORY_KEY_MAP[rec.category] || 'dashboard.insights.catAnomaly'
                    const spanFull = recsHasOddTail && idx === recs.length - 1
                    return (
                      <div
                        key={rec.id}
                        className={`relative overflow-hidden rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 pl-3.5 space-y-1.5 ${
                          spanFull ? 'lg:col-span-2' : ''
                        }`}
                      >
                        <span
                          aria-hidden="true"
                          className={`absolute left-0 top-0 bottom-0 w-[3px] ${sev.bar}`}
                        />
                        <div className="flex flex-wrap items-start justify-between gap-2">
                          <div className="min-w-0 flex-1 space-y-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <FluentBadge color={sev.badge} appearance="tint" className="!text-[10px]">
                                {sev.label}
                              </FluentBadge>
                              <FluentBadge color="neutral" appearance="tint" className="!text-[10px]">
                                {t(catKey)}
                              </FluentBadge>
                            </div>
                            <div className="font-semibold text-xs text-[var(--text)] leading-snug">
                              {rec.title}
                            </div>
                          </div>
                          {rec.estimated_monthly_saving > 0 && (
                            <span className="text-[11px] font-semibold text-emerald-600 dark:text-emerald-400 tabular-nums shrink-0 whitespace-nowrap">
                              {t('dashboard.insights.itemSaving', {
                                amount: fmtMoney(rec.estimated_monthly_saving, report.currency || 'CNY', lang),
                              })}
                            </span>
                          )}
                        </div>
                        {rec.evidence && (
                          <div className="text-[11px] text-[var(--text-muted)] leading-snug">
                            {rec.evidence}
                          </div>
                        )}
                        {rec.action && (
                          <div className="text-xs text-[var(--text-secondary)] leading-snug">
                            {rec.action}
                          </div>
                        )}
                        {Array.isArray(rec.related_targets) && rec.related_targets.length > 0 && (
                          <div className="flex flex-wrap gap-1 pt-0.5">
                            {rec.related_targets.map((tgt, idx) => (
                              <span
                                key={idx}
                                className="px-1.5 py-0.5 rounded bg-[var(--surface)] border border-[var(--border)] text-[10px] font-mono text-[var(--text-muted)] max-w-full truncate"
                                title={tgt}
                              >
                                {tgt}
                              </span>
                            ))}
                          </div>
                        )}
                      </div>
                    )
                  })}
                </div>
              ) : (
                <div className="text-xs text-[var(--text-muted)]">
                  {t('dashboard.insights.noRecs')}
                </div>
              )}
            </>
          )}
        </div>
      )}
    </div>
  )
}
