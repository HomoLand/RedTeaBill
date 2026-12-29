import React, { useEffect, useRef, useState } from 'react'
import { Sparkles, Send, ArrowUpRight, Loader2, Trash2 } from 'lucide-react'
import { api } from '../lib/api'
import { Lang, createTranslator } from '../i18n'
import { Modal } from './Modal'
import { FluentBadge, FluentInfoBar } from './FluentUI'
import type { PageKey, SettingsSection, InfraSection } from './Layout'

export interface QANavHint {
  page: PageKey
  sub_tab?: string
  category?: string
  query?: string
  label: string
}

interface QAMetric {
  label: string
  value: string
}

interface QAMatchedItem {
  name: string
  detail?: string
  amount?: string
}

interface LedgerQAResult {
  answer: string
  key_metrics?: QAMetric[]
  matched_items?: QAMatchedItem[]
  suggested_nav?: QANavHint
  model: string
  generated_at: string
}

interface QATurn {
  id: number
  question: string
  result: LedgerQAResult
}

interface AIAskModalProps {
  lang: Lang
  open: boolean
  onClose: () => void
  onNavigateHint: (hint: QANavHint) => void
}

export const AIAskModal: React.FC<AIAskModalProps> = ({
  lang,
  open,
  onClose,
  onNavigateHint,
}) => {
  const { t } = createTranslator(lang)
  const [question, setQuestion] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [history, setHistory] = useState<QATurn[]>([])
  const turnIdRef = useRef(0)
  const mountedRef = useRef(true)
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  useEffect(() => {
    if (!open) return
    setErr('')
    const tid = window.setTimeout(() => inputRef.current?.focus(), 80)
    return () => window.clearTimeout(tid)
  }, [open])

  const starters = [
    t('common.aiAsk.starter1'),
    t('common.aiAsk.starter2'),
    t('common.aiAsk.starter3'),
    t('common.aiAsk.starter4'),
  ]

  const submitQuestion = async (rawQ?: string) => {
    const q = String(rawQ ?? question).trim()
    if (!q || busy) return
    setBusy(true)
    setErr('')
    try {
      const res = await api<LedgerQAResult>('/api/v1/llm/ask', {
        method: 'POST',
        body: JSON.stringify({ question: q, lang }),
      })
      if (!mountedRef.current) return
      const id = ++turnIdRef.current
      setHistory((prev) => [{ id, question: q, result: res }, ...prev].slice(0, 5))
      setQuestion('')
    } catch (e: any) {
      if (!mountedRef.current) return
      setErr(e.message || t('common.aiAsk.failed'))
    } finally {
      if (mountedRef.current) setBusy(false)
    }
  }

  const handleNav = (hint: QANavHint) => {
    onNavigateHint(hint)
    onClose()
  }

  return (
    <Modal
      open={open}
      onClose={() => !busy && onClose()}
      title={t('common.aiAsk.title')}
      subtitle={t('common.aiAsk.subtitle')}
      maxWidth="max-w-2xl"
    >
      <div className="space-y-4">
        <form
          onSubmit={(e) => {
            e.preventDefault()
            void submitQuestion()
          }}
          className="flex flex-col sm:flex-row gap-2"
        >
          <input
            ref={inputRef}
            type="text"
            maxLength={500}
            className="input !h-10 !min-h-0 flex-1 text-sm"
            placeholder={t('common.aiAsk.placeholder')}
            value={question}
            disabled={busy}
            onChange={(e) => setQuestion(e.target.value)}
          />
          <button
            type="submit"
            disabled={busy || !question.trim()}
            className="btn-primary !h-10 !min-h-0 !py-0 px-4 text-xs shrink-0"
          >
            {busy ? (
              <Loader2 className="w-4 h-4 animate-spin" />
            ) : (
              <Send className="w-4 h-4" />
            )}
            <span>{busy ? t('common.aiAsk.thinking') : t('common.aiAsk.send')}</span>
          </button>
        </form>

        <div className="flex flex-wrap items-center gap-1.5">
          {starters.map((s) => (
            <button
              key={s}
              type="button"
              disabled={busy}
              onClick={() => void submitQuestion(s)}
              className="px-2.5 py-1 rounded-full text-[11px] border border-[var(--border)] bg-[var(--surface-2)]/50 hover:border-[var(--accent)]/50 hover:text-[var(--accent)] transition-colors cursor-pointer disabled:opacity-50"
            >
              {s}
            </button>
          ))}
        </div>

        {err && (
          <FluentInfoBar
            intent="error"
            title={t('common.aiAsk.failedTitle')}
            message={err}
          />
        )}

        {history.length === 0 && !busy && !err && (
          <div className="rounded-xl border border-dashed border-[var(--border)] bg-[var(--surface-2)]/25 p-5 text-center space-y-1.5">
            <Sparkles className="w-5 h-5 text-violet-500 mx-auto" />
            <div className="text-xs font-medium text-[var(--text-secondary)]">
              {t('common.aiAsk.emptyTitle')}
            </div>
            <div className="text-[11px] text-[var(--text-muted)]">
              {t('common.aiAsk.emptyDesc')}
            </div>
          </div>
        )}

        {history.length > 0 && (
          <div className="space-y-3">
            <div className="flex items-center justify-between">
              <span className="text-[11px] font-medium text-[var(--text-muted)]">
                {t('common.aiAsk.historyTitle')}
              </span>
              <button
                type="button"
                onClick={() => setHistory([])}
                className="inline-flex items-center gap-1 text-[11px] text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer"
              >
                <Trash2 className="w-3 h-3" />
                <span>{t('common.aiAsk.clear')}</span>
              </button>
            </div>

            {history.map((turn) => (
              <div
                key={turn.id}
                className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-3.5 space-y-2.5"
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="text-xs font-semibold text-[var(--text)] break-words">
                    {turn.question}
                  </div>
                  <span className="text-[10px] font-mono text-[var(--text-muted)] shrink-0">
                    {turn.result.model}
                  </span>
                </div>

                <p className="text-xs text-[var(--text-secondary)] leading-relaxed whitespace-pre-wrap">
                  {turn.result.answer}
                </p>

                {Array.isArray(turn.result.key_metrics) && turn.result.key_metrics.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    {turn.result.key_metrics.map((m, i) => (
                      <FluentBadge
                        key={i}
                        color="brand"
                        appearance="tint"
                        className="tabular-nums !text-[10.5px]"
                      >
                        {m.label}: {m.value}
                      </FluentBadge>
                    ))}
                  </div>
                )}

                {Array.isArray(turn.result.matched_items) && turn.result.matched_items.length > 0 && (
                  <div className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/65 divide-y divide-[var(--border)]/70">
                    {turn.result.matched_items.map((it, i) => (
                      <div
                        key={i}
                        className="px-2.5 py-1.5 flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 text-[11px]"
                      >
                        <div className="min-w-0 flex-1 break-words">
                          <span className="font-medium text-[var(--text)]">{it.name}</span>
                          {it.detail && (
                            <span className="text-[var(--text-muted)] ml-1.5">{it.detail}</span>
                          )}
                        </div>
                        {it.amount && (
                          <span className="font-semibold tabular-nums text-[var(--text-secondary)] shrink-0 ml-auto">
                            {it.amount}
                          </span>
                        )}
                      </div>
                    ))}
                  </div>
                )}

                {turn.result.suggested_nav && (
                  <div className="pt-0.5">
                    <button
                      type="button"
                      onClick={() => handleNav(turn.result.suggested_nav!)}
                      className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] inline-flex items-center gap-1"
                    >
                      <span>{turn.result.suggested_nav.label}</span>
                      <ArrowUpRight className="w-3 h-3" />
                    </button>
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </div>
    </Modal>
  )
}

export type { PageKey, SettingsSection, InfraSection }
