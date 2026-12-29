import React, { useEffect, useRef, useState } from 'react'
import { Brain, ChevronDown, ChevronUp, Square } from 'lucide-react'
import { Lang, createTranslator, type I18nKey } from '../i18n'

interface AIStreamStatusProps {
  lang: Lang
  active: boolean
  stage?: string
  stageLabel?: string
  thought?: string
  hasOutput?: boolean
  chars?: number
  startedAt?: number | null
  elapsedSeconds?: number
  compact?: boolean
  variant?: 'card' | 'surface'
  onCancel?: () => void
}

export const AIStreamStatus: React.FC<AIStreamStatusProps> = ({
  lang,
  active,
  stage,
  stageLabel,
  thought = '',
  hasOutput = false,
  chars = 0,
  startedAt,
  elapsedSeconds,
  compact = false,
  variant = 'card',
  onCancel,
}) => {
  const { t } = createTranslator(lang)
  const [liveSec, setLiveSec] = useState(0)
  const [thoughtOpen, setThoughtOpen] = useState(active && Boolean(thought) && !hasOutput)
  const userToggledRef = useRef(false)
  const thoughtBoxRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!active || !startedAt || elapsedSeconds !== undefined) return
    const tick = () => setLiveSec(Math.max(0, (Date.now() - startedAt) / 1000))
    tick()
    const id = window.setInterval(tick, 100)
    return () => window.clearInterval(id)
  }, [active, startedAt, elapsedSeconds])

  // Auto-open thought panel while live thinking, auto-collapse once output streams or finishes
  useEffect(() => {
    if (userToggledRef.current) return
    if (active && thought && !hasOutput) {
      setThoughtOpen(true)
    } else if (!active || hasOutput) {
      setThoughtOpen(false)
    }
  }, [active, thought, hasOutput])

  // Reset manual toggle when a fresh run starts
  useEffect(() => {
    if (active && !thought && !hasOutput) {
      userToggledRef.current = false
    }
  }, [active, thought, hasOutput])

  // Keep thought viewport pinned to bottom during streaming
  useEffect(() => {
    if (active && thoughtOpen && thoughtBoxRef.current) {
      thoughtBoxRef.current.scrollTop = thoughtBoxRef.current.scrollHeight
    }
  }, [active, thoughtOpen, thought])

  const shownSeconds =
    elapsedSeconds !== undefined
      ? elapsedSeconds
      : active && startedAt
        ? liveSec
        : undefined

  const stageText = (() => {
    if (stageLabel) return stageLabel
    if (stage) {
      const k = `common.aiStream.stage.${stage}` as I18nKey
      const tr = t(k)
      if (tr !== k) return tr
    }
    return t('common.aiStream.stage.thinking')
  })()

  if (!active && !thought) return null

  const containerCls =
    variant === 'surface'
      ? `rounded-md border border-[var(--border)] bg-[var(--surface)]/75 ${
          compact ? 'px-2.5 py-1.5 space-y-1.5 text-[11px]' : 'px-3 py-2 space-y-1.5 text-xs'
        }`
      : `rounded-lg border border-violet-500/20 bg-violet-500/[0.04] ${
          compact ? 'px-2.5 py-1.5 space-y-1.5 text-[11px]' : 'px-3 py-2 space-y-1.5 text-xs'
        }`

  return (
    <div className={containerCls}>
      <div className="flex items-center justify-between gap-2 min-w-0">
        <div className="flex items-center gap-2 min-w-0">
          {active ? (
            <span className="relative flex h-2 w-2 shrink-0">
              <span className="animate-ping absolute inline-flex h-full w-full rounded-full bg-violet-400 opacity-75" />
              <span className="relative inline-flex rounded-full h-2 w-2 bg-violet-500" />
            </span>
          ) : (
            <Brain className="w-3.5 h-3.5 text-violet-500 shrink-0" />
          )}
          <span className="font-medium text-[var(--text)] truncate">
            {active
              ? stageText
              : shownSeconds !== undefined
                ? t('common.aiStream.thoughtDone', { sec: shownSeconds.toFixed(1) })
                : t('common.aiStream.thinkingTitle')}
          </span>
          {active && shownSeconds !== undefined && (
            <span className="text-[10.5px] font-mono tabular-nums text-[var(--text-muted)] shrink-0">
              {shownSeconds.toFixed(1)}s
            </span>
          )}
          {active && chars > 0 && !hasOutput && (
            <span className="text-[10px] font-mono tabular-nums px-1.5 py-0.5 rounded bg-[var(--surface-2)] text-[var(--text-muted)] shrink-0">
              {t('common.aiStream.charsCount', { count: chars })}
            </span>
          )}
        </div>

        <div className="flex items-center gap-1.5 shrink-0">
          {thought && (
            <button
              type="button"
              aria-expanded={thoughtOpen}
              onClick={() => {
                userToggledRef.current = true
                setThoughtOpen((v) => !v)
              }}
              className="inline-flex items-center gap-0.5 text-[10.5px] font-medium text-violet-600 dark:text-violet-300 hover:underline cursor-pointer whitespace-nowrap"
            >
              <span>
                {thoughtOpen
                  ? t('common.aiStream.collapseThought')
                  : t('common.aiStream.expandThought')}
              </span>
              {thoughtOpen ? (
                <ChevronUp className="w-3 h-3" />
              ) : (
                <ChevronDown className="w-3 h-3" />
              )}
            </button>
          )}
          {active && onCancel && (
            <button
              type="button"
              onClick={onCancel}
              title={t('common.aiStream.stop')}
              aria-label={t('common.aiStream.stop')}
              className="inline-flex items-center gap-1 h-6 px-2 rounded-md border border-[var(--border)] bg-[var(--surface)] text-[10.5px] text-[var(--text-secondary)] hover:text-red-600 hover:border-red-500/40 transition-colors cursor-pointer"
            >
              <Square className="w-2.5 h-2.5 fill-current" />
              <span>{t('common.aiStream.stop')}</span>
            </button>
          )}
        </div>
      </div>

      {thought && thoughtOpen && (
        <div
          ref={thoughtBoxRef}
          className="max-h-36 overflow-y-auto rounded-md border border-[var(--border)]/70 bg-[var(--surface)]/65 px-2.5 py-2 text-[11px] leading-relaxed text-[var(--text-muted)] whitespace-pre-wrap break-words font-mono"
        >
          {thought}
        </div>
      )}
    </div>
  )
}
