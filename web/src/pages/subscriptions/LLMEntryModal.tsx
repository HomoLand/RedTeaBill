import React, { useCallback, useEffect, useRef, useState } from 'react'
import { Plus, Sparkles, ChevronDown, ChevronUp, ImagePlus, X } from 'lucide-react'
import { api, fmtBytes, fmtMoney, formatCloudVendor } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import { Modal } from '../../components/Modal'
import {
  FluentStepper,
  FluentInfoBar,
  FluentBadge,
  FluentSelect,
  FluentToggle,
  type ToastFn,
} from '../../components/FluentUI'
import { FormField, SegmentedControl } from '../../components/PagePrimitives'
import {
  createEmptySubForm,
  round2,
  todayISO,
  type BillFormState,
  type LLMParseResult,
  type SubFormState,
  type SubscriptionItem,
} from './types'
import {
  ACCEPTED_IMAGE_TYPES,
  MAX_LLM_IMAGES,
  prepareImageAttachment,
  type AttachedImage,
} from './imageUtils'

interface LLMEntryModalProps {
  lang: Lang
  open: boolean
  items: SubscriptionItem[]
  baseCur: string
  onClose: () => void
  onEditSub: (preset: Partial<SubFormState>) => void
  onEditBill: (draft: BillFormState) => void
  onSaved: (targetTab: 'plans' | 'bills') => void | Promise<void>
  onToast?: ToastFn
}

export const LLMEntryModal: React.FC<LLMEntryModalProps> = ({
  lang,
  open,
  items,
  baseCur,
  onClose,
  onEditSub,
  onEditBill,
  onSaved,
  onToast,
}) => {
  const { t } = createTranslator(lang)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const [text, setText] = useState('')
  const [images, setImages] = useState<AttachedImage[]>([])
  const [dragOver, setDragOver] = useState(false)
  const [supportsVision, setSupportsVision] = useState(true)
  const [busy, setBusy] = useState(false)
  const [saving, setSaving] = useState(false)
  const [err, setErr] = useState('')
  const [result, setResult] = useState<LLMParseResult | null>(null)
  const [step, setStep] = useState<'input' | 'review'>('input')
  const [showRaw, setShowRaw] = useState(false)
  const [action, setAction] = useState<'create_subscription' | 'add_bill'>('create_subscription')
  const [matchedSubId, setMatchedSubId] = useState('standalone')
  const [advanceRenewal, setAdvanceRenewal] = useState(false)
  const [updateDefault, setUpdateDefault] = useState(false)

  useEffect(() => {
    if (!open) return
    setErr('')
    setResult(null)
    setShowRaw(false)
    setStep('input')
    setAction('create_subscription')
    setMatchedSubId('standalone')
    setAdvanceRenewal(false)
    setUpdateDefault(false)
    setImages([])
    setDragOver(false)
    setSupportsVision(true)

    let cancelled = false
    api<{ supports_vision?: boolean }>('/api/v1/settings/llm')
      .then((res) => {
        if (!cancelled) {
          setSupportsVision(res?.supports_vision !== false)
        }
      })
      .catch(() => {
        // Keep optimistic default when settings endpoint is unavailable
      })
    return () => {
      cancelled = true
    }
  }, [open])

  const addFiles = useCallback(
    async (incoming: (File | Blob)[]) => {
      if (!supportsVision) return
      const validFiles = incoming.filter((f) => f && f.size > 0)
      if (validFiles.length === 0) return

      const remaining = Math.max(0, MAX_LLM_IMAGES - images.length)
      if (remaining <= 0) {
        onToast?.(t('subs.llm.maxImages', { max: MAX_LLM_IMAGES }), 'warning')
        return
      }

      const toProcess = validFiles.slice(0, remaining)
      if (validFiles.length > remaining) {
        onToast?.(t('subs.llm.trimmedImages', { count: remaining }), 'warning')
      }

      const prepared: AttachedImage[] = []
      for (let i = 0; i < toProcess.length; i++) {
        const f = toProcess[i]
        try {
          const att = await prepareImageAttachment(
            f,
            f instanceof File && f.name
              ? f.name
              : t('subs.llm.screenshotName', { index: images.length + prepared.length + 1 }),
            lang,
          )
          prepared.push(att)
        } catch (e: any) {
          onToast?.(e.message || t('subs.llm.invalidType'), 'error')
        }
      }

      if (prepared.length > 0) {
        setImages((prev) => [...prev, ...prepared].slice(0, MAX_LLM_IMAGES))
        setErr('')
      }
    },
    [images.length, lang, onToast, supportsVision],
  )

  // Clipboard paste handler (Ctrl+V / Cmd+V)
  useEffect(() => {
    if (!open || step !== 'input' || !supportsVision) return
    const handlePaste = (e: ClipboardEvent) => {
      const itemsList = e.clipboardData?.items
      if (!itemsList) return
      const pastedImages: Blob[] = []
      for (let i = 0; i < itemsList.length; i++) {
        const item = itemsList[i]
        if (item.kind === 'file' && item.type.startsWith('image/')) {
          const blob = item.getAsFile()
          if (blob) pastedImages.push(blob)
        }
      }
      if (pastedImages.length === 0) return
      e.preventDefault()
      void addFiles(pastedImages)
    }
    window.addEventListener('paste', handlePaste)
    return () => window.removeEventListener('paste', handlePaste)
  }, [open, step, supportsVision, addFiles])

  const removeImage = (id: string) => {
    setImages((prev) => prev.filter((img) => img.id !== id))
  }

  const runParse = async () => {
    setBusy(true)
    setErr('')
    setResult(null)
    setShowRaw(false)
    try {
      const body: Record<string, any> = { text }
      if (images.length > 0) {
        body.images = images.map(({ mime_type, data }) => ({ mime_type, data }))
      }
      const res = await api<LLMParseResult>('/api/v1/llm/parse-subscription', {
        method: 'POST',
        body: JSON.stringify(body),
      })
      const routedAction = res?.action === 'add_bill' ? 'add_bill' : 'create_subscription'
      const mId = res?.matched_subscription_id || 'standalone'
      setResult(res)
      setAction(routedAction)
      setMatchedSubId(mId)
      setAdvanceRenewal(
        typeof res?.advance_renewal === 'boolean' ? res.advance_renewal : mId !== 'standalone',
      )
      setUpdateDefault(Boolean(res?.update_default_amount))
      setStep('review')
      onToast?.(routedAction === 'add_bill' ? t('subs.llm.routedBill') : t('subs.llm.routedSub'), 'success')
    } catch (e: any) {
      setErr(e.message || t('subs.llm.parseFailed'))
    } finally {
      setBusy(false)
    }
  }

  const resolveBillDraft = () => {
    const linked =
      matchedSubId !== 'standalone'
        ? items.find((it) => it.id === matchedSubId) || result?.matched_subscription || null
        : null
    const rawList = Number(result?.list_amount)
    const rawPaid = Number(result?.paid_amount)
    const rawAmt = Number(result?.amount)
    const rawDisc = Number(result?.discount_amount)
    const listAmt =
      rawList > 0
        ? rawList
        : linked && Number(linked.amount) > 0
        ? Number(linked.amount)
        : rawPaid > 0
        ? rawPaid
        : rawAmt > 0
        ? rawAmt
        : 0
    const paidAmt =
      rawPaid > 0
        ? rawPaid
        : rawAmt > 0
        ? rawAmt
        : Math.max(0, round2(listAmt - (rawDisc > 0 ? rawDisc : 0)))
    const discAmt = rawDisc > 0 ? rawDisc : listAmt > paidAmt ? round2(listAmt - paidAmt) : 0
    const usageKWh = Number(result?.usage_kwh) > 0 ? Number(result?.usage_kwh) : 0
    return {
      subscription_id: matchedSubId !== 'standalone' ? matchedSubId : '',
      title: String(result?.name || linked?.name || '').trim(),
      vendor: String(result?.vendor || linked?.vendor || '').trim(),
      category: result?.category || linked?.category || 'other',
      currency: result?.currency || linked?.currency || baseCur,
      list_amount: listAmt,
      discount_amount: discAmt,
      paid_amount: paidAmt,
      usage_kwh: usageKWh,
      paid_date: result?.paid_date || todayISO(),
      period_start: result?.period_start || '',
      period_end: result?.period_end || '',
      promo_note: String(result?.promo_note || '').trim(),
      notes: String(result?.notes || '').trim(),
    }
  }

  const handleApplyToForm = () => {
    if (!result) return
    onClose()
    if (action === 'add_bill') {
      const draft = resolveBillDraft()
      onEditBill({
        subscription_id: draft.subscription_id,
        title: draft.title,
        vendor: draft.vendor,
        category: draft.category,
        currency: draft.currency,
        list_amount: String(draft.list_amount),
        discount_amount: String(draft.discount_amount),
        paid_amount: String(draft.paid_amount),
        usage_kwh: draft.usage_kwh > 0 ? String(draft.usage_kwh) : '',
        paid_date: draft.paid_date,
        period_start: draft.period_start,
        period_end: draft.period_end,
        promo_note: draft.promo_note,
        notes: draft.notes,
      })
      return
    }
    onEditSub({
      ...result,
      tagsText: Array.isArray(result.tags) ? result.tags.join(', ') : '',
    })
  }

  const handleSaveDirectly = async () => {
    if (!result) return
    if (action === 'add_bill') {
      const draft = resolveBillDraft()
      if (!draft.title && !draft.subscription_id) {
        onToast?.(t('subs.llm.billTitleRequired'), 'warning')
        return
      }
      setSaving(true)
      try {
        if (draft.subscription_id && advanceRenewal) {
          const res = await api<any>(`/api/v1/subscriptions/${draft.subscription_id}/renew`, {
            method: 'POST',
            body: JSON.stringify({
              list_amount: draft.list_amount,
              discount_amount: draft.discount_amount,
              paid_amount: draft.paid_amount,
              paid_date: draft.paid_date,
              promo_note: draft.promo_note,
              notes: draft.notes,
              update_default_amount: updateDefault,
            }),
          })
          const newDate = res?.subscription?.next_renewal_date || t('subs.renewUpdated')
          onToast?.(t('subs.llm.billSavedRenewed', { title: draft.title, date: newDate }), 'success')
        } else {
          await api('/api/v1/bills', {
            method: 'POST',
            body: JSON.stringify(draft),
          })
          onToast?.(t('subs.llm.billSaved', { title: draft.title }), 'success')
        }
        setText('')
        setImages([])
        onClose()
        await onSaved('bills')
      } catch (e: any) {
        onToast?.(e.message || t('subs.llm.billSaveFailed'), 'error')
      } finally {
        setSaving(false)
      }
      return
    }

    const name = String(result.name || '').trim()
    if (!name) {
      onToast?.(t('subs.llm.subNameRequired'), 'warning')
      return
    }
    setSaving(true)
    try {
      const defaults = createEmptySubForm()
      const payload = {
        ...defaults,
        ...result,
        name,
        amount: Number(result.amount) || 0,
        custom_cycle_months: Number(result.custom_cycle_months) || 1,
        traffic_quota_gb: Number(result.traffic_quota_gb) || 0,
        traffic_reset_day: Number(result.traffic_reset_day) || 1,
        tags: Array.isArray(result.tags)
          ? result.tags.map((s) => String(s).trim()).filter(Boolean)
          : [],
      }
      delete (payload as any).tagsText
      await api('/api/v1/subscriptions', {
        method: 'POST',
        body: JSON.stringify(payload),
      })
      onToast?.(t('subs.llm.subSaved', { name }), 'success')
      setText('')
      setImages([])
      onClose()
      await onSaved('plans')
    } catch (e: any) {
      onToast?.(e.message || t('subs.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  const canParse = !busy && (text.trim().length > 0 || images.length > 0)

  const subPreviewFields = result
    ? [
        { label: t('subs.llm.preview.name'), value: result.name },
        { label: t('subs.llm.preview.vendor'), value: result.vendor ? formatCloudVendor(result.vendor, lang) : result.vendor },
        {
          label: t('subs.llm.preview.category'),
          value: result.category ? t(`cat_${result.category}`) : undefined,
        },
        {
          label: t('subs.llm.preview.amount'),
          value:
            result.amount !== undefined
              ? fmtMoney(Number(result.amount) || 0, result.currency || 'USD', lang)
              : undefined,
        },
        {
          label: t('subs.llm.preview.cycle'),
          value: result.billing_cycle
            ? `${t(`cyc_${result.billing_cycle}`)}${
                result.billing_cycle === 'custom' && result.custom_cycle_months
                  ? ` (${result.custom_cycle_months}m)`
                  : ''
              }`
            : undefined,
        },
        { label: t('subs.llm.preview.nextRenewal'), value: result.next_renewal_date },
        { label: t('subs.llm.preview.linkedEntity'), value: result.linked_entity },
        {
          label: t('subs.llm.preview.trafficQuota'),
          value:
            result.traffic_quota_gb && result.traffic_quota_gb > 0
              ? t('subs.llm.preview.trafficReset', {
                  gb: result.traffic_quota_gb,
                  day: result.traffic_reset_day || 1,
                })
              : undefined,
        },
      ].filter((f) => f.value !== undefined && f.value !== null && String(f.value).trim() !== '')
    : []

  return (
    <Modal
      open={open}
      onClose={() => !busy && !saving && onClose()}
      title={t('llmEntry')}
      subtitle={t('subs.llm.subtitle')}
      footer={
        step === 'input' ? (
          <div className="flex w-full items-center justify-end gap-2">
            <button
              type="button"
              onClick={onClose}
              disabled={busy}
              className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
            >
              {t('cancel')}
            </button>
            <button
              type="button"
              onClick={runParse}
              disabled={!canParse}
              className="btn-primary !h-9 !min-h-0 !py-0 px-4 text-xs"
            >
              <Sparkles className={`w-4 h-4 ${busy ? 'animate-pulse' : ''}`} />
              <span>{busy ? t('subs.llm.parsing') : t('subs.llm.parseBtn')}</span>
            </button>
          </div>
        ) : (
          <div className="flex w-full flex-wrap items-center justify-between gap-2">
            <button
              type="button"
              onClick={() => setStep('input')}
              disabled={saving}
              className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
            >
              {t('subs.llm.back')}
            </button>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={handleApplyToForm}
                disabled={saving}
                className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
              >
                {action === 'add_bill' ? t('subs.llm.editBillBtn') : t('subs.llm.editSubBtn')}
              </button>
              <button
                type="button"
                onClick={handleSaveDirectly}
                disabled={saving}
                className="btn-primary !h-9 !min-h-0 !py-0 px-4 text-xs"
              >
                <Plus className="w-4 h-4" />
                <span>
                  {saving
                    ? t('loading')
                    : action === 'add_bill'
                    ? t('subs.llm.saveBillBtn')
                    : t('subs.llm.saveSubBtn')}
                </span>
              </button>
            </div>
          </div>
        )
      }
    >
      <div className="space-y-4">
        <FluentStepper
          steps={[
            { key: 'input', label: t('subs.llm.stepInput') },
            { key: 'review', label: t('subs.llm.stepReview') },
          ]}
          currentIndex={step === 'input' ? 0 : 1}
        />

        {step === 'input' && (
          <div
            className={`space-y-3.5 rounded-xl transition-all ${
              dragOver && supportsVision
                ? 'p-2.5 -m-2.5 border-2 border-dashed border-[var(--accent)] bg-[var(--accent-soft)]/50'
                : ''
            }`}
            onDragOver={(e) => {
              if (!supportsVision) return
              e.preventDefault()
              setDragOver(true)
            }}
            onDragLeave={(e) => {
              if (e.currentTarget === e.target || !e.currentTarget.contains(e.relatedTarget as Node)) {
                setDragOver(false)
              }
            }}
            onDrop={(e) => {
              if (!supportsVision) return
              e.preventDefault()
              setDragOver(false)
              const files = Array.from(e.dataTransfer.files || [])
              if (files.length > 0) void addFiles(files)
            }}
          >
            <FluentInfoBar
              intent="info"
              title={t('subs.llm.infoTitle')}
              message={t('subs.llm.infoDesc')}
            />

            <textarea
              className="input"
              rows={4}
              placeholder={t('subs.llm.placeholder')}
              value={text}
              onChange={(e) => setText(e.target.value)}
            />

            {supportsVision ? (
              <div className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <input
                      ref={fileInputRef}
                      type="file"
                      accept={ACCEPTED_IMAGE_TYPES.join(',')}
                      multiple
                      className="hidden"
                      onChange={(e) => {
                        const list = Array.from(e.target.files || [])
                        if (list.length > 0) void addFiles(list)
                        e.target.value = ''
                      }}
                    />
                    <button
                      type="button"
                      onClick={() => fileInputRef.current?.click()}
                      disabled={images.length >= MAX_LLM_IMAGES}
                      className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
                    >
                      <ImagePlus className="w-3.5 h-3.5" />
                      <span>{t('subs.llm.addScreenshot')}</span>
                    </button>
                    <span className="text-[11px] text-[var(--text-muted)]">
                      {t('subs.llm.screenshotHint', { max: MAX_LLM_IMAGES })}
                    </span>
                  </div>

                  {(text || images.length > 0) && (
                    <button
                      type="button"
                      onClick={() => {
                        setText('')
                        setImages([])
                        setResult(null)
                        setErr('')
                      }}
                      className="text-xs text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer"
                    >
                      {t('subs.llm.clearContent')}
                    </button>
                  )}
                </div>

                {images.length > 0 && (
                  <div className="flex flex-wrap items-center gap-2.5">
                    {images.map((img) => (
                      <div
                        key={img.id}
                        className="group relative rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/60 p-1 flex flex-col items-center gap-1"
                      >
                        <div className="relative h-16 w-20 rounded-md overflow-hidden bg-[var(--surface)]">
                          <img
                            src={img.previewUrl}
                            alt={img.name}
                            className="h-full w-full object-cover"
                          />
                          <button
                            type="button"
                            onClick={() => removeImage(img.id)}
                            aria-label={t('subs.llm.removeScreenshot')}
                            className="absolute top-0.5 right-0.5 h-5 w-5 rounded-full bg-black/70 text-white inline-flex items-center justify-center hover:bg-red-600 transition-colors cursor-pointer"
                          >
                            <X className="w-3 h-3" />
                          </button>
                        </div>
                        <span className="text-[10px] text-[var(--text-muted)] tabular-nums leading-none">
                          {fmtBytes(img.sizeBytes)}
                        </span>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            ) : (
              <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
                <span>{t('subs.llm.visionDisabled')}</span>
                {text && (
                  <button
                    type="button"
                    onClick={() => {
                      setText('')
                      setImages([])
                      setResult(null)
                      setErr('')
                    }}
                    className="text-xs text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer shrink-0"
                  >
                    {t('subs.llm.clearContent')}
                  </button>
                )}
              </div>
            )}

            {err && (
              <FluentInfoBar
                intent="error"
                title={t('subs.llm.parseFailed')}
                message={err}
              />
            )}
          </div>
        )}

        {step === 'review' && result && (() => {
          const matched = result.matched_subscription
          const billDraft = resolveBillDraft()
          const billPreviewFields = [
            { label: t('subs.llm.preview.billTitle'), value: billDraft.title },
            { label: t('subs.llm.preview.vendor'), value: billDraft.vendor ? formatCloudVendor(billDraft.vendor, lang) : billDraft.vendor },
            {
              label: t('bills.modal.listAmount'),
              value: billDraft.list_amount > 0 ? fmtMoney(billDraft.list_amount, billDraft.currency, lang) : '—',
            },
            {
              label: t('bills.modal.discount'),
              value: billDraft.discount_amount > 0 ? `-${fmtMoney(billDraft.discount_amount, billDraft.currency, lang)}` : '—',
            },
            {
              label: t('bills.modal.paidAmount'),
              value: fmtMoney(billDraft.paid_amount, billDraft.currency, lang),
            },
            ...(billDraft.usage_kwh > 0
              ? [
                  {
                    label: t('subs.llm.preview.usage'),
                    value: `${billDraft.usage_kwh.toFixed(1)} kWh`,
                  },
                ]
              : []),
            { label: t('bills.modal.paidDate'), value: billDraft.paid_date },
            { label: t('bills.colNotes'), value: billDraft.promo_note || '—' },
            {
              label: t('bills.colPeriod'),
              value:
                billDraft.period_start && billDraft.period_end
                  ? `${billDraft.period_start} → ${billDraft.period_end}`
                  : billDraft.period_start || billDraft.period_end || '—',
            },
          ]

          return (
            <div className="space-y-3.5">
              {matched ? (
                <FluentInfoBar
                  intent="success"
                  title={t('subs.llm.matchedTitle', { name: matched.name })}
                  message={
                    <span className="tabular-nums">
                      {result.match_reason ? `${result.match_reason} · ` : ''}
                      {t('subs.llm.matchedDefault', {
                        amount: fmtMoney(matched.amount, matched.currency, lang),
                        cycle: t(`cyc_${matched.billing_cycle}`),
                      })}
                    </span>
                  }
                />
              ) : (
                <FluentInfoBar
                  intent="info"
                  title={t('subs.llm.unmatchedTitle')}
                  message={t('subs.llm.unmatchedDesc')}
                />
              )}

              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <SegmentedControl
                    value={action}
                    onChange={setAction}
                    items={[
                      { value: 'create_subscription', label: t('subs.llm.actionNewSub') },
                      { value: 'add_bill', label: t('subs.llm.actionAddBill') },
                    ]}
                  />
                  {images.length > 0 && (
                    <FluentBadge color="violet" appearance="tint">
                      {t('subs.llm.withScreenshots', { count: images.length })}
                    </FluentBadge>
                  )}
                </div>

                <button
                  type="button"
                  onClick={() => setShowRaw((v) => !v)}
                  className="inline-flex items-center gap-1 text-[11px] text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer"
                >
                  {showRaw ? (
                    <>
                      <ChevronUp className="w-3.5 h-3.5" />
                      <span>{t('subs.llm.hideRaw')}</span>
                    </>
                  ) : (
                    <>
                      <ChevronDown className="w-3.5 h-3.5" />
                      <span>{t('subs.llm.showRaw')}</span>
                    </>
                  )}
                </button>
              </div>

              <div className="space-y-3 border border-[var(--border)] rounded-xl p-4 bg-[var(--surface-2)]/50">
                {action === 'add_bill' ? (
                  <>
                    <FormField label={t('bills.modal.linkedSub')}>
                      <FluentSelect
                        value={matchedSubId}
                        onChange={(val) => {
                          setMatchedSubId(val)
                          if (val === 'standalone') {
                            setAdvanceRenewal(false)
                            setUpdateDefault(false)
                          }
                        }}
                        options={[
                          { value: 'standalone', label: t('bills.modal.standaloneOption') },
                          ...items.map((it) => ({ value: it.id, label: it.name })),
                        ]}
                      />
                    </FormField>

                    {matchedSubId !== 'standalone' && (
                      <div className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/70 px-3.5 py-2.5 space-y-2.5">
                        <FluentToggle
                          id="llm-advance-renewal"
                          checked={advanceRenewal}
                          onChange={setAdvanceRenewal}
                          label={t('subs.llm.advanceRenewal')}
                        />
                        <FluentToggle
                          id="llm-update-default"
                          checked={updateDefault}
                          onChange={setUpdateDefault}
                          label={t('subs.llm.updateDefault')}
                        />
                      </div>
                    )}

                    <div className="grid grid-cols-2 sm:grid-cols-4 gap-2.5">
                      {billPreviewFields.map((f) => (
                        <div
                          key={f.label}
                          className="rounded-lg border border-[var(--border)] bg-[var(--surface)] px-3 py-2"
                        >
                          <div className="text-[10px] text-[var(--text-muted)]">{f.label}</div>
                          <div className="text-xs font-semibold mt-0.5 break-words tabular-nums">
                            {String(f.value)}
                          </div>
                        </div>
                      ))}
                    </div>
                  </>
                ) : (
                  <>
                    <div className="flex items-center gap-2">
                      <FluentBadge color="violet" appearance="tint">
                        {t('subs.llm.subPreview')}
                      </FluentBadge>
                      {typeof result.auto_renew === 'boolean' && (
                        <FluentBadge color={result.auto_renew ? 'success' : 'neutral'} appearance="outline">
                          {result.auto_renew ? t('subs.llm.autoRenew') : t('subs.llm.manualRenew')}
                        </FluentBadge>
                      )}
                    </div>

                    <div className="grid grid-cols-2 sm:grid-cols-3 gap-2.5">
                      {subPreviewFields.map((f) => (
                        <div
                          key={f.label}
                          className="rounded-lg border border-[var(--border)] bg-[var(--surface)] px-3 py-2"
                        >
                          <div className="text-[10px] text-[var(--text-muted)]">{f.label}</div>
                          <div className="text-xs font-semibold mt-0.5 break-words tabular-nums">
                            {String(f.value)}
                          </div>
                        </div>
                      ))}
                    </div>

                    {Array.isArray(result.tags) && result.tags.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="text-[10px] text-[var(--text-muted)]">
                          {t('subs.llm.tagsLabel')}
                        </span>
                        {result.tags.map((tag) => (
                          <FluentBadge key={tag} color="neutral" appearance="tint">
                            #{tag}
                          </FluentBadge>
                        ))}
                      </div>
                    )}
                  </>
                )}

                {result.notes && (
                  <div className="text-xs text-[var(--text-muted)] bg-[var(--surface)] rounded-lg border border-[var(--border)] px-3 py-2">
                    <span className="font-medium text-[var(--text)]">{t('subs.llm.notesPrefix')}</span>
                    {result.notes}
                  </div>
                )}

                {showRaw && (
                  <pre className="text-[11px] font-mono overflow-x-auto rounded-lg bg-[var(--surface)] border border-[var(--border)] p-3">
                    {JSON.stringify(result, null, 2)}
                  </pre>
                )}
              </div>
            </div>
          )
        })()}
      </div>
    </Modal>
  )
}
