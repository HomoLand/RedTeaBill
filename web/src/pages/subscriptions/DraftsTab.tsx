import React, { useEffect, useMemo, useState } from 'react'
import { Check, CheckSquare, Inbox, Pencil, Square, Trash2 } from 'lucide-react'
import { fmtDateTime, fmtMoney, safeJsonParse } from '../../lib/api'
import { formatVendor } from '../../lib/providers'
import { Lang, createTranslator, type I18nKey } from '../../i18n'
import { EmptyState, FluentBadge } from '../../components/FluentUI'

export interface EntryDraftItem {
  id: string
  source: string
  status: string
  title: string
  action: string
  payload_json: string
  note: string
  created_at: string
  updated_at: string
}

interface DraftsTabProps {
  lang: Lang
  drafts: EntryDraftItem[]
  baseCur: string
  loading: boolean
  busy: boolean
  onApplyOne: (draft: EntryDraftItem) => void
  onApplyBatch: (ids: string[]) => void
  onDeleteBatch: (ids: string[]) => void
  onEdit: (draft: EntryDraftItem) => void
  onDelete: (draft: EntryDraftItem) => void
}

const SOURCE_COLOR: Record<string, 'neutral' | 'brand' | 'info' | 'violet' | 'success' | 'warning'> = {
  manual: 'neutral',
  smart_entry: 'violet',
  import: 'info',
  ai_console: 'brand',
  telegram: 'info',
  mcp: 'success',
  email: 'info',
}

const ACTION_COLOR: Record<string, 'violet' | 'success' | 'info' | 'warning'> = {
  create_subscription: 'violet',
  create_subscription_and_bill: 'success',
  add_bill: 'info',
  update_subscription: 'warning',
}

export const DraftsTab: React.FC<DraftsTabProps> = ({
  lang,
  drafts,
  baseCur,
  loading,
  busy,
  onApplyOne,
  onApplyBatch,
  onDeleteBatch,
  onEdit,
  onDelete,
}) => {
  const { t } = createTranslator(lang)
  const [selected, setSelected] = useState<Record<string, boolean>>({})

  useEffect(() => {
    const valid = new Set(drafts.map((d) => d.id))
    setSelected((prev) => {
      let changed = false
      const next: Record<string, boolean> = {}
      for (const [id, checked] of Object.entries(prev)) {
        if (checked && valid.has(id)) {
          next[id] = true
        } else {
          changed = true
        }
      }
      return changed ? next : prev
    })
  }, [drafts])

  const selectedIds = useMemo(
    () => drafts.filter((d) => selected[d.id]).map((d) => d.id),
    [drafts, selected]
  )
  const allSelected = drafts.length > 0 && selectedIds.length === drafts.length

  const toggleAll = () => {
    if (allSelected) {
      setSelected({})
      return
    }
    const next: Record<string, boolean> = {}
    for (const d of drafts) next[d.id] = true
    setSelected(next)
  }

  const toggleOne = (id: string) => {
    setSelected((prev) => ({ ...prev, [id]: !prev[id] }))
  }

  if (loading && drafts.length === 0) {
    return (
      <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-solid)] p-8 text-center text-xs text-[var(--text-muted)]">
        {t('loading')}
      </div>
    )
  }

  if (drafts.length === 0) {
    return (
      <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-solid)] p-6">
        <EmptyState
          icon={Inbox}
          title={t('subs.draft.emptyTitle')}
          description={t('subs.draft.emptyDesc')}
        />
      </div>
    )
  }

  return (
    <div className="space-y-3.5 sm:space-y-4">
      {/* Toolbar */}
      <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 rounded-xl border border-[var(--border)] bg-[var(--surface-solid)] px-3 py-2">
        <button
          type="button"
          onClick={toggleAll}
          disabled={busy}
          className="inline-flex items-center gap-1.5 h-8 px-1 text-xs text-[var(--text-secondary)] hover:text-[var(--text)] cursor-pointer whitespace-nowrap rounded-md self-start sm:self-auto"
        >
          {allSelected ? (
            <CheckSquare className="w-4 h-4 text-[var(--accent)]" />
          ) : (
            <Square className="w-4 h-4 text-[var(--text-muted)]" />
          )}
          <span>
            {allSelected ? t('subs.llm.deselectAll') : t('subs.llm.selectAll')}
            {selectedIds.length > 0 ? ` (${selectedIds.length})` : ''}
          </span>
        </button>

        <div className="grid grid-cols-2 sm:flex sm:items-center gap-2 sm:gap-2 w-full sm:w-auto shrink-0">
          <button
            type="button"
            disabled={busy || selectedIds.length === 0}
            onClick={() => onDeleteBatch(selectedIds)}
            className="btn-secondary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs justify-center whitespace-nowrap shrink-0 text-red-600 dark:text-red-400 hover:!bg-red-500/10 disabled:opacity-45"
          >
            <Trash2 className="w-3.5 h-3.5" />
            <span>{t('subs.draft.batchDelete', { count: selectedIds.length })}</span>
          </button>

          <button
            type="button"
            disabled={busy || selectedIds.length === 0}
            onClick={() => onApplyBatch(selectedIds)}
            className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs justify-center whitespace-nowrap shrink-0"
          >
            <Check className="w-3.5 h-3.5" />
            <span>{t('subs.draft.batchApply', { count: selectedIds.length })}</span>
          </button>
        </div>
      </div>

      {/* Draft list */}
      <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-solid)] divide-y divide-[var(--border)] overflow-hidden">
        {drafts.map((d) => {
          const p = safeJsonParse<Record<string, any>>(d.payload_json, {})
          const cur = String(p.currency || baseCur || 'CNY').toUpperCase()
          const amtRaw =
            d.action === 'add_bill'
              ? Number(p.paid_amount ?? p.amount ?? 0)
              : Number(p.amount ?? p.paid_amount ?? 0)
          const vendor = String(p.vendor || '').trim()
          const category = String(p.category || '').trim()
          const cycle = String(p.billing_cycle || '').trim()
          const dateHint = String(p.paid_date || p.next_renewal_date || '').trim()
          const sourceKey = `subs.draft.source.${d.source}` as I18nKey
          const actionKey = `subs.llm.badge.${d.action}` as I18nKey
          const isChecked = Boolean(selected[d.id])

          return (
            <div
              key={d.id}
              className="px-3 py-2.5 sm:px-3.5 flex flex-wrap items-start sm:items-center justify-between gap-2 sm:gap-3 hover:bg-[var(--surface-2)]/30 transition-colors"
            >
              <div className="flex items-start gap-2 min-w-[180px] flex-1">
                <button
                  type="button"
                  onClick={() => toggleOne(d.id)}
                  className="mt-0.5 shrink-0 cursor-pointer text-[var(--text-muted)] hover:text-[var(--accent)]"
                  aria-label={d.title}
                >
                  {isChecked ? (
                    <CheckSquare className="w-4 h-4 text-[var(--accent)]" />
                  ) : (
                    <Square className="w-4 h-4" />
                  )}
                </button>
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-semibold text-[13px] text-[var(--text)] break-words">
                      {d.title}
                    </span>
                    <FluentBadge
                      appearance="tint"
                      color={ACTION_COLOR[d.action] || 'info'}
                      className="!text-[10px] !px-1.5 !py-0 whitespace-nowrap shrink-0"
                    >
                      {t(actionKey)}
                    </FluentBadge>
                    <FluentBadge
                      appearance="outline"
                      color={SOURCE_COLOR[d.source] || 'neutral'}
                      className="!text-[10px] !px-1.5 !py-0 whitespace-nowrap shrink-0"
                    >
                      {t(sourceKey)}
                    </FluentBadge>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[11.5px] text-[var(--text-muted)]">
                    {Number.isFinite(amtRaw) && amtRaw > 0 && (
                      <span className="font-medium text-[var(--text-secondary)] tabular-nums">
                        {fmtMoney(amtRaw, cur, lang)}
                      </span>
                    )}
                    {vendor && <span>{formatVendor(vendor, lang)}</span>}
                    {category && <span>{t(`cat_${category}` as I18nKey)}</span>}
                    {cycle && d.action !== 'add_bill' && <span>{t(`cyc_${cycle}` as I18nKey)}</span>}
                    {dateHint && <span className="tabular-nums">{dateHint}</span>}
                    <span className="tabular-nums opacity-75">{fmtDateTime(d.created_at)}</span>
                  </div>
                  {d.note && (
                    <div className="text-[11px] text-[var(--text-muted)] break-words">
                      {d.note}
                    </div>
                  )}
                </div>
              </div>

              <div className="flex items-center gap-1 shrink-0 ml-auto">
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => onApplyOne(d)}
                  className="btn-primary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] whitespace-nowrap"
                >
                  <Check className="w-3.5 h-3.5" />
                  <span>{t('subs.draft.applyOne')}</span>
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => onEdit(d)}
                  title={t('subs.draft.editFull')}
                  aria-label={t('subs.draft.editFull')}
                  className="btn-secondary !h-7 !w-7 !min-h-0 !p-0 justify-center"
                >
                  <Pencil className="w-3.5 h-3.5" />
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => onDelete(d)}
                  title={t('subs.draft.deleteOne')}
                  aria-label={t('subs.draft.deleteOne')}
                  className="btn-secondary !h-7 !w-7 !min-h-0 !p-0 justify-center text-red-600 dark:text-red-400 hover:!bg-red-500/10"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}
