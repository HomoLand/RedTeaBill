import React, { useEffect, useRef, useState } from 'react'
import { Sparkles, RefreshCw, ChevronDown, ChevronUp, TrendingDown } from 'lucide-react'
import { api, apiStream, fmtDateTime, fmtMoney, isAbortError } from '../../lib/api'
import { Lang, createTranslator, type I18nKey } from '../../i18n'
import { FluentBadge, type ToastFn } from '../../components/FluentUI'
import { AIStreamStatus } from '../../components/AIStreamStatus'
import { MarkdownContent } from '../../components/MarkdownContent'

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
  const [streamReport, setStreamReport] = useState<Partial<CostInsightsReport> | null>(null)
  const [analyzing, setAnalyzing] = useState<boolean>(false)
  const [expanded, setExpanded] = useState<boolean>(true)
  const [streamState, setStreamState] = useState<{
    stage: string
    stageLabel: string
    thought: string
    chars: number
    startedAt: number
  } | null>(null)
  const [lastThought, setLastThought] = useState<{ text: string; seconds: number } | null>(null)
  const abortRef = useRef<AbortController | null>(null)

  useEffect(() => {
    return () => {
      abortRef.current?.abort()
      abortRef.current = null
    }
  }, [])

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

  const stopAnalysis = () => {
    abortRef.current?.abort()
  }

  const runAnalysis = async () => {
    if (analyzing) return
    const controller = new AbortController()
    abortRef.current = controller
    const startedAt = Date.now()
    let thoughtAcc = ''
    let previewAcc = ''
    setAnalyzing(true)
    setLastThought(null)
    setStreamReport(null)
    setStreamState({
      stage: 'collecting',
      stageLabel: t('common.aiStream.stage.collecting'),
      thought: '',
      chars: 0,
      startedAt,
    })
    try {
      const res = await apiStream<{
        llm_enabled: boolean
        insights_enabled?: boolean
        insights_schedule?: string
        report: CostInsightsReport
      }>(
        '/api/v1/llm/insights',
        {
          method: 'POST',
          body: JSON.stringify({ lang }),
          signal: controller.signal,
        },
        {
          onStage: (stage, label) => {
            if (abortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, stage, stageLabel: label } : prev))
          },
          onThought: (delta) => {
            if (abortRef.current !== controller) return
            thoughtAcc += delta
            setStreamState((prev) => (prev ? { ...prev, thought: thoughtAcc } : prev))
          },
          onAnswerDelta: (delta) => {
            if (abortRef.current !== controller) return
            previewAcc += delta
            setStreamReport((prev) => ({ ...(prev || {}), summary: previewAcc }))
          },
          onPartial: (field, value, append) => {
            if (abortRef.current !== controller) return
            if (field === 'health_score' && typeof value === 'number' && Number.isFinite(value)) {
              const score = Math.round(Math.min(100, Math.max(0, value)))
              setStreamReport((prev) => ({ ...(prev || {}), health_score: score }))
            } else if (field === 'highlights' && append && typeof value === 'string' && value.trim()) {
              const item = value.trim()
              setStreamReport((prev) => {
                const cur = prev?.highlights || []
                if (cur.length >= 6) return prev
                return { ...(prev || {}), highlights: [...cur, item] }
              })
            } else if (
              field === 'recommendations' &&
              append &&
              value &&
              typeof value === 'object' &&
              !Array.isArray(value)
            ) {
              const raw = value as Record<string, unknown>
              const title = typeof raw.title === 'string' ? raw.title.trim() : ''
              if (!title) return
              const sev =
                raw.severity === 'high' || raw.severity === 'medium' || raw.severity === 'low'
                  ? raw.severity
                  : 'medium'
              const saving =
                typeof raw.estimated_monthly_saving === 'number' &&
                Number.isFinite(raw.estimated_monthly_saving) &&
                raw.estimated_monthly_saving > 0
                  ? raw.estimated_monthly_saving
                  : 0
              const item: CostInsightItem = {
                id: typeof raw.id === 'string' ? raw.id : '',
                severity: sev,
                category: typeof raw.category === 'string' ? raw.category : '',
                title,
                summary: typeof raw.summary === 'string' ? raw.summary : '',
                evidence: typeof raw.evidence === 'string' ? raw.evidence : '',
                action: typeof raw.action === 'string' ? raw.action : '',
                estimated_monthly_saving: saving,
                related_targets: Array.isArray(raw.related_targets)
                  ? raw.related_targets
                      .filter((x): x is string => typeof x === 'string' && x.trim().length > 0)
                      .slice(0, 6)
                  : [],
              }
              setStreamReport((prev) => {
                const cur = prev?.recommendations || []
                if (cur.length >= 12) return prev
                return { ...(prev || {}), recommendations: [...cur, item] }
              })
            }
          },
          onProgress: (chars) => {
            if (abortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, chars } : prev))
          },
        },
      )
      if (abortRef.current !== controller) return
      setLlmEnabled(Boolean(res?.llm_enabled))
      setInsightsEnabled(res?.insights_enabled !== false)
      if (res?.insights_schedule) setInsightsSchedule(res.insights_schedule)
      setReport(res?.report || null)
      setLastThought(
        thoughtAcc ? { text: thoughtAcc, seconds: Math.max(0.1, (Date.now() - startedAt) / 1000) } : null,
      )
      setExpanded(true)
      onToast?.(t('dashboard.insights.doneToast'), 'success')
    } catch (e: any) {
      if (abortRef.current !== controller || isAbortError(e)) return
      onToast?.(e.message || t('dashboard.insights.failedToast'), 'error')
    } finally {
      if (abortRef.current === controller) {
        abortRef.current = null
        setStreamState(null)
        setStreamReport(null)
        setAnalyzing(false)
      }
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
  const scheduleLabel = hasScheduleBadge
    ? t(
        insightsSchedule === 'daily'
          ? 'dashboard.insights.autoDaily'
          : insightsSchedule === 'weekly'
            ? 'dashboard.insights.autoWeekly'
            : 'dashboard.insights.autoMonthly'
      )
    : ''
  const hasStreamContent = Boolean(
    analyzing &&
      streamReport &&
      (streamReport.summary ||
        typeof streamReport.health_score === 'number' ||
        (streamReport.highlights && streamReport.highlights.length > 0) ||
        (streamReport.recommendations && streamReport.recommendations.length > 0))
  )
  const displayReport = hasStreamContent ? (streamReport as CostInsightsReport) : report
  const isStreamingReport = Boolean(hasStreamContent)

  const hasSavingBadge = Boolean(
    !isStreamingReport && report && Number.isFinite(report.potential_monthly_saving) && report.potential_monthly_saving > 0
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

  const highlights = Array.isArray(displayReport?.highlights) ? displayReport.highlights : []
  const highlightsGridClass =
    highlights.length === 1
      ? 'grid-cols-1'
      : highlights.length === 3
        ? 'grid-cols-1 md:grid-cols-3'
        : 'grid-cols-1 md:grid-cols-2'
  const highlightsHasOddTail = highlights.length >= 5 && highlights.length % 2 === 1

  const recs = Array.isArray(displayReport?.recommendations) ? displayReport.recommendations : []
  const recsGridClass = recs.length === 1 ? 'grid-cols-1' : 'grid-cols-1 lg:grid-cols-2'
  const recsHasOddTail = recs.length >= 3 && recs.length % 2 === 1

  return (
    <div className="card p-3.5 sm:p-5 space-y-3.5 sm:space-y-4">
      <div className="pb-3 border-b border-[var(--border)] flex items-center justify-between gap-2 min-w-0">
        <div className="flex items-center gap-2 min-w-0 flex-1">
          <Sparkles className="w-4 h-4 text-violet-600 dark:text-violet-400 shrink-0" />
          <h3 className="text-sm font-semibold whitespace-nowrap truncate">
            {t('dashboard.insights.title')}
          </h3>
          {displayReport && typeof displayReport.health_score === 'number' && Number.isFinite(displayReport.health_score) && (
            <FluentBadge
              color={scoreColor(displayReport.health_score)}
              appearance="tint"
              className="!h-6 !py-0 !px-2 tabular-nums !text-[10.5px] shrink-0"
            >
              {t('dashboard.insights.scoreBadge', { score: displayReport.health_score })}
            </FluentBadge>
          )}
          {savingBadge && <span className="hidden sm:inline-flex shrink-0">{savingBadge}</span>}
        </div>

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
      </div>

      {analyzing && streamState && (
        <AIStreamStatus
          lang={lang}
          active
          compact
          stage={streamState.stage}
          stageLabel={streamState.stageLabel}
          thought={streamState.thought}
          hasOutput={isStreamingReport}
          chars={streamState.chars}
          startedAt={streamState.startedAt}
          onCancel={stopAnalysis}
        />
      )}

      {!analyzing && lastThought && (
        <AIStreamStatus
          lang={lang}
          active={false}
          thought={lastThought.text}
          elapsedSeconds={lastThought.seconds}
          compact
        />
      )}

      {!displayReport ? (
        <p className="text-xs text-[var(--text-muted)] leading-relaxed">
          {t('dashboard.insights.emptyDesc')}
        </p>
      ) : (
        <div className={`space-y-3 transition-opacity ${analyzing && !isStreamingReport ? 'opacity-50' : ''}`}>
          {displayReport.summary && (
            <MarkdownContent
              content={displayReport.summary}
              streaming={isStreamingReport && highlights.length === 0 && recs.length === 0}
              className="text-xs text-[var(--text-secondary)]"
            />
          )}

          {!isStreamingReport && report && (
            <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-[var(--border)]/60">
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 min-w-0 text-[11px] text-[var(--text-muted)] tabular-nums">
                {scheduleLabel && (
                  <>
                    <span>{scheduleLabel}</span>
                    <span>·</span>
                  </>
                )}
                <span>
                  {t('dashboard.insights.meta', {
                    model: report.model,
                    time: fmtDateTime(report.generated_at),
                  })}
                </span>
                {savingBadge && <span className="sm:hidden inline-flex shrink-0">{savingBadge}</span>}
              </div>

              <button
                type="button"
                onClick={() => setExpanded((v) => !v)}
                className="btn-subtle !h-7 !py-0 !px-2 text-xs text-[var(--accent)] inline-flex items-center gap-1 whitespace-nowrap shrink-0"
              >
                {expanded ? (
                  <>
                    <span>{t('dashboard.insights.collapse')}</span>
                    <ChevronUp className="w-3.5 h-3.5 shrink-0" />
                  </>
                ) : (
                  <>
                    <span>
                      {t('dashboard.insights.expand')}
                      {recs.length > 0 ? ` (${recs.length})` : ''}
                    </span>
                    <ChevronDown className="w-3.5 h-3.5 shrink-0" />
                  </>
                )}
              </button>
            </div>
          )}

          {(isStreamingReport || expanded) && (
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
                        key={rec.id || idx}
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
                          {Number.isFinite(rec.estimated_monthly_saving) && rec.estimated_monthly_saving > 0 && (
                            <span className="text-[11px] font-semibold text-emerald-600 dark:text-emerald-400 tabular-nums shrink-0 whitespace-nowrap">
                              {t('dashboard.insights.itemSaving', {
                                amount: fmtMoney(rec.estimated_monthly_saving, displayReport.currency || 'CNY', lang),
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
                            {rec.related_targets.map((tgt, tIdx) => (
                              <span
                                key={tIdx}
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
              ) : !isStreamingReport ? (
                <div className="text-xs text-[var(--text-muted)]">
                  {t('dashboard.insights.noRecs')}
                </div>
              ) : null}
            </>
          )}
        </div>
      )}
    </div>
  )
}
