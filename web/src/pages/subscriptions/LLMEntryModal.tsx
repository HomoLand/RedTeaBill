import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Plus, Sparkles, ChevronDown, ChevronUp, ImagePlus, Inbox, Upload, X } from 'lucide-react'
import { api, apiStream, fmtBytes, isAbortError } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import { Modal } from '../../components/Modal'
import { AIStreamStatus } from '../../components/AIStreamStatus'
import {
  FluentStepper,
  FluentInfoBar,
  FluentBadge,
  type ToastFn,
} from '../../components/FluentUI'
import { SegmentedControl } from '../../components/PagePrimitives'
import {
  type BillFormState,
  type LLMDraftItem,
  type LLMParseResponse,
  type SubFormState,
  type SubscriptionItem,
} from './types'
import {
  ACCEPTED_IMAGE_TYPES,
  MAX_LLM_IMAGES,
  prepareImageAttachment,
  type AttachedImage,
} from './imageUtils'
import {
  buildBillPayload,
  buildDraftItems,
  buildSubCreatePayload,
  buildSubUpdatePayload,
  draftToBillFormPreset,
  draftToSubFormPreset,
  normalizeKey,
} from './llmDraftUtils'
import { LLMDraftCard } from './LLMDraftCard'

interface LLMEntryModalProps {
  lang: Lang
  open: boolean
  items: SubscriptionItem[]
  baseCur: string
  onClose: () => void
  onEditSub: (preset: Partial<SubFormState>) => void
  onEditBill: (draft: BillFormState) => void
  onSaved: (targetTab: 'plans' | 'bills' | 'drafts') => void | Promise<void>
  onToast?: ToastFn
}

interface StreamPreviewItem {
  name: string
  amount?: number
  currency?: string
}

function sanitizeStreamItem(value: unknown): StreamPreviewItem | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null
  const raw = value as Record<string, unknown>
  const name = typeof raw.name === 'string' ? raw.name.trim() : ''
  if (!name) return null
  const amount = typeof raw.amount === 'number' && Number.isFinite(raw.amount) ? raw.amount : undefined
  const currency =
    typeof raw.currency === 'string' && raw.currency.trim()
      ? raw.currency.trim().toUpperCase().slice(0, 10)
      : undefined
  return { name, amount, currency }
}

const MAX_STREAM_PREVIEW_BADGES = 12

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
  const bulkFileInputRef = useRef<HTMLInputElement>(null)
  const [inputMode, setInputMode] = useState<'single' | 'bulk'>('single')
  const [bulkText, setBulkText] = useState('')
  const [bulkFilename, setBulkFilename] = useState('')
  const [text, setText] = useState('')
  const [images, setImages] = useState<AttachedImage[]>([])
  const [dragOver, setDragOver] = useState(false)
  const [supportsVision, setSupportsVision] = useState(true)
  const [busy, setBusy] = useState(false)
  const [saving, setSaving] = useState(false)
  const [err, setErr] = useState('')
  const [rawResult, setRawResult] = useState<LLMParseResponse | null>(null)
  const [drafts, setDrafts] = useState<LLMDraftItem[]>([])
  const [step, setStep] = useState<'input' | 'review'>('input')
  const [showRaw, setShowRaw] = useState(false)
  const [streamState, setStreamState] = useState<{
    stage: string
    stageLabel: string
    thought: string
    chars: number
    startedAt: number
  } | null>(null)
  const [streamItems, setStreamItems] = useState<StreamPreviewItem[]>([])
  const parseAbortRef = useRef<AbortController | null>(null)
  const parseReqIdRef = useRef(0)

  const cancelParse = useCallback(() => {
    parseReqIdRef.current += 1
    parseAbortRef.current?.abort()
    parseAbortRef.current = null
    setStreamState(null)
    setStreamItems([])
    setBusy(false)
  }, [])

  useEffect(() => {
    if (!open) {
      cancelParse()
      return
    }
    setErr('')
    setRawResult(null)
    setDrafts([])
    setShowRaw(false)
    setStep('input')
    setInputMode('single')
    setImages([])
    setDragOver(false)
    setSupportsVision(true)
    setStreamState(null)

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
      parseReqIdRef.current += 1
      parseAbortRef.current?.abort()
      parseAbortRef.current = null
    }
  }, [open, cancelParse])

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

  const updateDraft = (localId: string, patch: Partial<LLMDraftItem>) => {
    setDrafts((prev) =>
      prev.map((d) => (d.localId === localId ? { ...d, ...patch } : d)),
    )
  }

  const runParse = async () => {
    if (busy) return
    const reqId = ++parseReqIdRef.current
    const controller = new AbortController()
    parseAbortRef.current = controller
    const startedAt = Date.now()
    let thoughtAcc = ''
    setBusy(true)
    setErr('')
    setRawResult(null)
    setDrafts([])
    setShowRaw(false)
    setStreamItems([])
    setStreamState({
      stage: 'thinking',
      stageLabel: t('common.aiStream.stage.thinking'),
      thought: '',
      chars: 0,
      startedAt,
    })
    try {
      const body: Record<string, any> = { text }
      if (images.length > 0) {
        body.images = images.map(({ mime_type, data }) => ({ mime_type, data }))
      }
      const res = await apiStream<LLMParseResponse>(
        '/api/v1/llm/parse-subscription',
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal: controller.signal,
        },
        {
          onStage: (stage, label) => {
            if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, stage, stageLabel: label } : prev))
          },
          onThought: (delta) => {
            if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
            thoughtAcc += delta
            setStreamState((prev) => (prev ? { ...prev, thought: thoughtAcc } : prev))
          },
          onPartial: (field, value, append) => {
            if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
            if (field === 'items' && append) {
              const safe = sanitizeStreamItem(value)
              if (safe) {
                setStreamItems((prev) => (prev.length >= 200 ? prev : [...prev, safe]))
              }
            }
          },
          onProgress: (chars) => {
            if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, chars } : prev))
          },
        },
      )
      if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
      const built = buildDraftItems(res, items, baseCur, lang, t)
      setRawResult(res)
      setDrafts(built)
      setStep('review')

      if (built.length > 1) {
        onToast?.(t('subs.llm.routedMulti', { count: built.length }), 'success')
      } else if (built.length === 1) {
        const act = built[0].action
        const toastKey =
          act === 'add_bill'
            ? 'subs.llm.routedBill'
            : act === 'create_subscription_and_bill'
              ? 'subs.llm.routedSubAndBill'
              : act === 'update_subscription'
                ? 'subs.llm.routedUpdate'
                : 'subs.llm.routedSub'
        onToast?.(t(toastKey), 'success')
      }
    } catch (e: any) {
      if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller || isAbortError(e)) return
      setErr(e.message || t('subs.llm.parseFailed'))
    } finally {
      if (reqId === parseReqIdRef.current && parseAbortRef.current === controller) {
        parseAbortRef.current = null
        setStreamState(null)
        setStreamItems([])
        setBusy(false)
      }
    }
  }

  const openFullFormForDraft = (draft: LLMDraftItem) => {
    onClose()
    if (draft.action === 'add_bill') {
      onEditBill(draftToBillFormPreset(draft, items))
    } else {
      onEditSub(draftToSubFormPreset(draft))
    }
  }

  const handleSaveSelected = async () => {
    if (saving) return
    const targets = drafts.filter((d) => d.selected && d.execStatus !== 'saved')
    if (targets.length === 0) return

    setSaving(true)
    const createdByKey = new Map<string, string>()
    let createdSubs = 0
    let updatedSubs = 0
    let loggedBills = 0
    let failedCount = 0
    let anySaved = false

    const applyPatch = (localId: string, patch: Partial<LLMDraftItem>) => {
      setDrafts((prev) =>
        prev.map((d) => (d.localId === localId ? { ...d, ...patch } : d)),
      )
    }

    const pass1 = targets.filter(
      (d) => d.action === 'create_subscription' || d.action === 'create_subscription_and_bill',
    )
    const pass2 = targets.filter((d) => d.action === 'update_subscription')
    const pass3 = targets.filter((d) => d.action === 'add_bill')

    try {
      // Pass 1: create_subscription & create_subscription_and_bill
      for (const d of pass1) {
        const name = d.name.trim()
        if (!name) {
          failedCount++
          applyPatch(d.localId, {
            execStatus: 'error',
            execError: t('subs.llm.subNameRequired'),
            expanded: true,
          })
          continue
        }
        try {
          const created = await api<SubscriptionItem>('/api/v1/subscriptions', {
            method: 'POST',
            body: JSON.stringify(buildSubCreatePayload(d)),
          })
          createdSubs++
          anySaved = true
          const createdId = created?.id || ''
          if (createdId) {
            createdByKey.set(normalizeKey(name), createdId)
          }

          if (d.action === 'create_subscription_and_bill') {
            try {
              const billPayload = buildBillPayload(d, items, createdId)
              if (!billPayload.title) billPayload.title = name
              await api('/api/v1/bills', {
                method: 'POST',
                body: JSON.stringify(billPayload),
              })
              loggedBills++
              applyPatch(d.localId, {
                execStatus: 'saved',
                execError: undefined,
                savedSubId: createdId,
                expanded: false,
              })
            } catch (billErr: any) {
              // Convert draft to add_bill linked to created sub so retry won't duplicate the subscription
              failedCount++
              applyPatch(d.localId, {
                action: 'add_bill',
                matchedSubId: createdId || 'standalone',
                advanceRenewal: false,
                updateDefault: false,
                savedSubId: createdId,
                execStatus: 'error',
                execError: t('subs.llm.subCreatedBillFailed', {
                  err: billErr?.message || t('subs.llm.billSaveFailed'),
                }),
                expanded: true,
              })
            }
          } else {
            applyPatch(d.localId, {
              execStatus: 'saved',
              execError: undefined,
              savedSubId: createdId,
              expanded: false,
            })
          }
        } catch (subErr: any) {
          failedCount++
          applyPatch(d.localId, {
            execStatus: 'error',
            execError: subErr?.message || t('subs.saveFailed'),
            expanded: true,
          })
        }
      }

      // Pass 2: update_subscription
      for (const d of pass2) {
        const existing =
          d.matchedSubId !== 'standalone'
            ? items.find((it) => it.id === d.matchedSubId) || null
            : null
        if (!existing) {
          failedCount++
          applyPatch(d.localId, {
            execStatus: 'error',
            execError: t('subs.llm.updateSubRequired'),
            expanded: true,
          })
          continue
        }
        try {
          await api(`/api/v1/subscriptions/${existing.id}`, {
            method: 'PUT',
            body: JSON.stringify(buildSubUpdatePayload(d, existing)),
          })
          updatedSubs++
          anySaved = true
          applyPatch(d.localId, {
            execStatus: 'saved',
            execError: undefined,
            expanded: false,
          })
        } catch (updErr: any) {
          failedCount++
          applyPatch(d.localId, {
            execStatus: 'error',
            execError: updErr?.message || t('subs.saveFailed'),
            expanded: true,
          })
        }
      }

      // Pass 3: add_bill (auto-links standalone bill to a same-batch newly created sub if name matches)
      for (const d of pass3) {
        let effectiveSubId = d.matchedSubId !== 'standalone' ? d.matchedSubId : ''
        if (!effectiveSubId && d.name.trim()) {
          const sameBatchId = createdByKey.get(normalizeKey(d.name))
          if (sameBatchId) effectiveSubId = sameBatchId
        }
        const billPayload = buildBillPayload(d, items, effectiveSubId)
        if (!billPayload.title && !billPayload.subscription_id) {
          failedCount++
          applyPatch(d.localId, {
            execStatus: 'error',
            execError: t('subs.llm.billTitleRequired'),
            expanded: true,
          })
          continue
        }
        try {
          const isExistingLinked =
            Boolean(billPayload.subscription_id) &&
            items.some((it) => it.id === billPayload.subscription_id)
          if (isExistingLinked && d.advanceRenewal) {
            await api<any>(`/api/v1/subscriptions/${billPayload.subscription_id}/renew`, {
              method: 'POST',
              body: JSON.stringify({
                list_amount: billPayload.list_amount,
                discount_amount: billPayload.discount_amount,
                paid_amount: billPayload.paid_amount,
                paid_date: billPayload.paid_date,
                promo_note: billPayload.promo_note,
                notes: billPayload.notes,
                update_default_amount: d.updateDefault,
              }),
            })
          } else {
            await api('/api/v1/bills', {
              method: 'POST',
              body: JSON.stringify(billPayload),
            })
          }
          loggedBills++
          anySaved = true
          if (
            d.category === 'electricity' &&
            d.syncElecYtd &&
            Number.isFinite(Number(d.ytdCumulativeKWh)) &&
            Number(d.ytdCumulativeKWh) > 0
          ) {
            try {
              const curTariff = await api<any>('/api/v1/settings/electricity')
              const parsedYear = Number(d.ytdYear)
              const safeYear =
                Number.isFinite(parsedYear) && parsedYear >= 2000 && parsedYear <= 2100
                  ? Math.trunc(parsedYear)
                  : new Date().getFullYear()
              await api('/api/v1/settings/electricity', {
                method: 'PUT',
                body: JSON.stringify({
                  ...curTariff,
                  tier_cycle: curTariff?.mode === 'tiered' ? 'annual' : curTariff?.tier_cycle || 'annual',
                  ytd_base_kwh: Math.max(0, Number(d.ytdCumulativeKWh) || 0),
                  ytd_base_year: safeYear,
                  ytd_base_month: Math.min(12, Math.max(1, Math.trunc(Number(d.ytdMonth) || new Date().getMonth() + 1))),
                }),
              })
              onToast?.(t('subs.llm.ytdCalibratedToast', { kwh: d.ytdCumulativeKWh }), 'success')
            } catch (ytdErr: any) {
              onToast?.(ytdErr?.message || t('subs.llm.ytdCalibrateFailed'), 'warning')
            }
          }
          applyPatch(d.localId, {
            execStatus: 'saved',
            execError: undefined,
            expanded: false,
          })
        } catch (billErr: any) {
          failedCount++
          applyPatch(d.localId, {
            execStatus: 'error',
            execError: billErr?.message || t('subs.llm.billSaveFailed'),
            expanded: true,
          })
        }
      }

      const targetTab: 'plans' | 'bills' =
        loggedBills > 0 && createdSubs === 0 && updatedSubs === 0 ? 'bills' : 'plans'

      if (failedCount > 0) {
        onToast?.(
          t('subs.llm.batchPartial', {
            done: createdSubs + updatedSubs + loggedBills,
            failed: failedCount,
          }),
          'warning',
        )
        if (anySaved) {
          await onSaved(targetTab)
        }
        return
      }

      const parts: string[] = []
      if (createdSubs > 0) parts.push(t('subs.llm.batchSummaryCreateSub', { count: createdSubs }))
      if (updatedSubs > 0) parts.push(t('subs.llm.batchSummaryUpdateSub', { count: updatedSubs }))
      if (loggedBills > 0) parts.push(t('subs.llm.batchSummaryBills', { count: loggedBills }))
      onToast?.(t('subs.llm.batchDone', { detail: parts.join(' · ') }), 'success')

      setText('')
      setImages([])
      onClose()
      await onSaved(targetTab)
    } finally {
      setSaving(false)
    }
  }

  const runBulkParse = async () => {
    if (!bulkText.trim() || busy) return
    const reqId = ++parseReqIdRef.current
    const controller = new AbortController()
    parseAbortRef.current = controller
    const startedAt = Date.now()
    let thoughtAcc = ''
    setBusy(true)
    setErr('')
    setStreamItems([])
    setStreamState({
      stage: 'thinking',
      stageLabel: t('common.aiStream.stage.thinking'),
      thought: '',
      chars: 0,
      startedAt,
    })
    try {
      const res = await apiStream<{ drafts?: any[]; pending_count?: number }>(
        '/api/v1/llm/import-parse',
        {
          method: 'POST',
          body: JSON.stringify({
            content: bulkText,
            filename: bulkFilename,
            save_to_drafts: true,
          }),
          signal: controller.signal,
        },
        {
          onStage: (stage, label) => {
            if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, stage, stageLabel: label } : prev))
          },
          onThought: (delta) => {
            if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
            thoughtAcc += delta
            setStreamState((prev) => (prev ? { ...prev, thought: thoughtAcc } : prev))
          },
          onPartial: (field, value, append) => {
            if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
            if (field === 'items' && append) {
              const safe = sanitizeStreamItem(value)
              if (safe) {
                setStreamItems((prev) => (prev.length >= 200 ? prev : [...prev, safe]))
              }
            }
          },
          onProgress: (chars) => {
            if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
            setStreamState((prev) => (prev ? { ...prev, chars } : prev))
          },
        },
      )
      if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller) return
      const count = Array.isArray(res.drafts) ? res.drafts.length : 0
      onToast?.(t('subs.import.aiBulkSuccess', { count }), 'success')
      setBulkText('')
      setBulkFilename('')
      onClose()
      await onSaved('drafts')
    } catch (e: any) {
      if (reqId !== parseReqIdRef.current || parseAbortRef.current !== controller || isAbortError(e)) return
      setErr(e.message || t('subs.import.aiBulkFailed'))
    } finally {
      if (reqId === parseReqIdRef.current && parseAbortRef.current === controller) {
        parseAbortRef.current = null
        setStreamState(null)
        setStreamItems([])
        setBusy(false)
      }
    }
  }

  const saveSelectedToDrafts = async () => {
    const targets = drafts.filter((d) => d.selected && d.execStatus !== 'saved')
    if (targets.length === 0 || saving) return
    setSaving(true)
    try {
      const itemsPayload = targets.map((d) => {
        const ytdFields =
          d.category === 'electricity' &&
          d.syncElecYtd &&
          Number.isFinite(Number(d.ytdCumulativeKWh)) &&
          Number(d.ytdCumulativeKWh) > 0
            ? {
                ytd_cumulative_kwh: Number(d.ytdCumulativeKWh),
                ytd_year: Math.min(
                  2100,
                  Math.max(2000, Math.trunc(Number(d.ytdYear) || new Date().getFullYear())),
                ),
                ytd_month: Math.min(
                  12,
                  Math.max(1, Math.trunc(Number(d.ytdMonth) || new Date().getMonth() + 1)),
                ),
              }
            : {}

        let subLike: Record<string, any>
        if (d.action === 'add_bill') {
          const billPayload = buildBillPayload(
            d,
            items,
            d.matchedSubId !== 'standalone' ? d.matchedSubId : '',
          )
          subLike = {
            ...billPayload,
            matched_subscription_id: billPayload.subscription_id || '',
            name: billPayload.title,
            advance_renewal: Boolean(d.advanceRenewal),
            update_default_amount: Boolean(d.updateDefault),
            ...ytdFields,
            action: 'add_bill',
          }
        } else if (d.action === 'update_subscription') {
          const existing =
            d.matchedSubId !== 'standalone'
              ? items.find((it) => it.id === d.matchedSubId) || null
              : null
          subLike = existing
            ? {
                ...buildSubUpdatePayload(d, existing),
                action: 'update_subscription',
                matched_subscription_id: existing.id,
              }
            : {
                ...buildSubCreatePayload(d),
                action: 'update_subscription',
                matched_subscription_id: d.matchedSubId !== 'standalone' ? d.matchedSubId : '',
              }
        } else {
          subLike = {
            ...buildSubCreatePayload(d),
            action: d.action,
            ...(d.action === 'create_subscription_and_bill'
              ? {
                  paid_amount: Number(d.paidAmount) || 0,
                  list_amount: Number(d.listAmount) || 0,
                  discount_amount: Number(d.discountAmount) || 0,
                  paid_date: d.paidDate,
                  period_start: d.periodStart.trim(),
                  period_end: d.periodEnd.trim(),
                  promo_note: d.promoNote,
                  usage_kwh: d.category === 'electricity' ? Math.max(0, Number(d.usageKWh) || 0) : 0,
                  ...ytdFields,
                }
              : {}),
          }
        }

        return {
          source: 'smart_entry',
          title: d.name.trim() || String(subLike.name || '').trim() || d.vendor.trim() || d.action,
          action: d.action,
          payload: subLike,
        }
      })
      await api('/api/v1/drafts', {
        method: 'POST',
        body: JSON.stringify({ items: itemsPayload }),
      })
      onToast?.(t('subs.draft.savedToast'), 'success')
      setText('')
      setImages([])
      onClose()
      await onSaved('drafts')
    } catch (e: any) {
      onToast?.(e.message || t('subs.draft.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  const canParse = !busy && (text.trim().length > 0 || images.length > 0)

  const unsavedDrafts = useMemo(
    () => drafts.filter((d) => d.execStatus !== 'saved'),
    [drafts],
  )
  const selectedDrafts = useMemo(
    () => unsavedDrafts.filter((d) => d.selected),
    [unsavedDrafts],
  )
  const allSelected = unsavedDrafts.length > 0 && selectedDrafts.length === unsavedDrafts.length

  const actionCounts = useMemo(() => {
    const counts = {
      create_subscription: 0,
      create_subscription_and_bill: 0,
      add_bill: 0,
      update_subscription: 0,
    }
    for (const d of drafts) counts[d.action]++
    return counts
  }, [drafts])

  const singleDraft = drafts.length === 1 ? drafts[0] : null
  const primaryBtnLabel = (() => {
    if (saving) return t('loading')
    if (singleDraft && selectedDrafts.length === 1) {
      if (singleDraft.action === 'add_bill') return t('subs.llm.saveBillBtn')
      if (singleDraft.action === 'create_subscription_and_bill') {
        return t('subs.llm.saveSubAndBillBtn')
      }
      if (singleDraft.action === 'update_subscription') return t('subs.llm.saveUpdateBtn')
      return t('subs.llm.saveSubBtn')
    }
    return t('subs.llm.executeBatchBtn', { count: selectedDrafts.length })
  })()

  return (
    <Modal
      open={open}
      onClose={() => !busy && !saving && onClose()}
      maxWidth={step === 'review' ? 'max-w-3xl' : 'max-w-2xl'}
      title={t('llmEntry')}
      footer={
        step === 'input' ? (
          <div className="grid grid-cols-2 gap-2 w-full sm:flex sm:w-auto sm:items-center sm:justify-end">
            <button
              type="button"
              onClick={onClose}
              disabled={busy}
              className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
            >
              {t('cancel')}
            </button>
            {inputMode === 'bulk' ? (
              <button
                type="button"
                onClick={() => void runBulkParse()}
                disabled={busy || !bulkText.trim()}
                className="btn-primary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
              >
                <Sparkles className={`w-3.5 h-3.5 shrink-0 ${busy ? 'animate-pulse' : ''}`} />
                <span>
                  {busy ? t('subs.import.aiBulkParsing') : t('subs.import.aiBulkSubmit')}
                </span>
              </button>
            ) : (
              <button
                type="button"
                onClick={runParse}
                disabled={!canParse}
                className="btn-primary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
              >
                <Sparkles className={`w-3.5 h-3.5 shrink-0 ${busy ? 'animate-pulse' : ''}`} />
                <span>{busy ? t('subs.llm.parsing') : t('subs.llm.parseBtn')}</span>
              </button>
            )}
          </div>
        ) : (
          <div className="flex w-full flex-col-reverse sm:flex-row sm:items-center sm:justify-between gap-2">
            <button
              type="button"
              onClick={() => setStep('input')}
              disabled={saving}
              className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center w-full sm:w-auto"
            >
              {t('subs.llm.back')}
            </button>
            <div className="flex flex-wrap sm:flex-nowrap items-center justify-end gap-2">
              {singleDraft &&
                singleDraft.execStatus !== 'saved' &&
                (singleDraft.action === 'create_subscription' ||
                  singleDraft.action === 'add_bill') && (
                  <button
                    type="button"
                    onClick={() => openFullFormForDraft(singleDraft)}
                    disabled={saving}
                    className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-3.5 text-xs whitespace-nowrap rounded-md justify-center flex-1 sm:flex-none"
                  >
                    {singleDraft.action === 'add_bill'
                      ? t('subs.llm.editBillBtn')
                      : t('subs.llm.editSubBtn')}
                  </button>
                )}
              {selectedDrafts.length > 0 && (
                <button
                  type="button"
                  onClick={() => void saveSelectedToDrafts()}
                  disabled={saving}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3 text-xs whitespace-nowrap rounded-md justify-center flex-1 sm:flex-none"
                >
                  <Inbox className="w-3.5 h-3.5 shrink-0" />
                  <span>{t('subs.draft.saveSelected', { count: selectedDrafts.length })}</span>
                </button>
              )}
              <button
                type="button"
                onClick={handleSaveSelected}
                disabled={saving || selectedDrafts.length === 0}
                className="btn-primary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center flex-1 sm:flex-none"
              >
                <Plus className="w-3.5 h-3.5 shrink-0" />
                <span>{primaryBtnLabel}</span>
              </button>
            </div>
          </div>
        )
      }
    >
      <div className="space-y-3">
        <FluentStepper
          steps={[
            { key: 'input', label: t('subs.llm.stepInput') },
            { key: 'review', label: t('subs.llm.stepReview') },
          ]}
          currentIndex={step === 'input' ? 0 : 1}
        />

        {step === 'input' && (
          <div
            className={`space-y-3 rounded-xl transition-all ${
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
            <SegmentedControl
              value={inputMode}
              onChange={(next) => {
                if (next === inputMode) return
                cancelParse()
                setErr('')
                setInputMode(next)
              }}
              className="!h-8 w-full [&>button]:flex-1 [&>button]:justify-center sm:w-auto sm:[&>button]:flex-none"
              items={[
                { value: 'single', label: t('subs.import.aiModeSingle') },
                { value: 'bulk', label: t('subs.import.aiModeBulk') },
              ]}
            />

            {inputMode === 'bulk' ? (
              <div className="space-y-3">
                <textarea
                  className="input font-mono text-xs"
                  rows={7}
                  placeholder={t('subs.import.aiBulkPlaceholder')}
                  value={bulkText}
                  onChange={(e) => setBulkText(e.target.value)}
                />
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <input
                      ref={bulkFileInputRef}
                      type="file"
                      accept=".csv,.md,.txt"
                      className="hidden"
                      onChange={(e) => {
                        const f = e.target.files?.[0]
                        if (!f) return
                        setBulkFilename(f.name)
                        const reader = new FileReader()
                        reader.onload = () => {
                          const raw = String(reader.result || '')
                          if (f.size > 65536 || raw.length > 65536) {
                            onToast?.(t('subs.draft.bulkTruncatedWarn'), 'warning')
                          }
                          setBulkText(raw.slice(0, 65536))
                        }
                        reader.readAsText(f)
                        e.target.value = ''
                      }}
                    />
                    <button
                      type="button"
                      onClick={() => bulkFileInputRef.current?.click()}
                      className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
                    >
                      <Upload className="w-3.5 h-3.5" />
                      <span>{t('subs.import.aiBulkLoadFile')}</span>
                    </button>
                  </div>
                  {bulkFilename && (
                    <span className="text-[11px] text-[var(--text-muted)] font-mono truncate max-w-[200px]">
                      {bulkFilename}
                    </span>
                  )}
                </div>
                {busy && streamState && (
                  <>
                    <AIStreamStatus
                      lang={lang}
                      active
                      compact
                      stage={streamState.stage}
                      stageLabel={streamState.stageLabel}
                      thought={streamState.thought}
                      hasOutput={streamItems.length > 0}
                      chars={streamState.chars}
                      startedAt={streamState.startedAt}
                      onCancel={cancelParse}
                    />
                    {streamItems.length > 0 && (
                      <div className="flex flex-wrap gap-1.5 max-h-24 overflow-y-auto">
                        {streamItems.slice(0, MAX_STREAM_PREVIEW_BADGES).map((it, idx) => (
                          <FluentBadge key={idx} color="brand" appearance="tint" className="!text-[10.5px] tabular-nums">
                            {it.name}
                            {typeof it.amount === 'number' && Number.isFinite(it.amount)
                              ? ` · ${it.amount}${it.currency ? ` ${it.currency}` : ''}`
                              : ''}
                          </FluentBadge>
                        ))}
                        {streamItems.length > MAX_STREAM_PREVIEW_BADGES && (
                          <FluentBadge color="neutral" appearance="tint" className="!text-[10.5px] tabular-nums">
                            +{streamItems.length - MAX_STREAM_PREVIEW_BADGES}
                          </FluentBadge>
                        )}
                      </div>
                    )}
                  </>
                )}
                {err && (
                  <FluentInfoBar
                    intent="error"
                    title={t('subs.import.aiBulkFailed')}
                    message={err}
                  />
                )}
              </div>
            ) : (
              <>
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
                        setRawResult(null)
                        setDrafts([])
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
              <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
                <span>{t('subs.llm.visionDisabled')}</span>
                {text && (
                  <button
                    type="button"
                    onClick={() => {
                      setText('')
                      setImages([])
                      setRawResult(null)
                      setDrafts([])
                      setErr('')
                    }}
                    className="text-xs text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer shrink-0"
                  >
                    {t('subs.llm.clearContent')}
                  </button>
                )}
              </div>
            )}

            {busy && streamState && (
              <>
                <AIStreamStatus
                  lang={lang}
                  active
                  compact
                  stage={streamState.stage}
                  stageLabel={streamState.stageLabel}
                  thought={streamState.thought}
                  hasOutput={streamItems.length > 0}
                  chars={streamState.chars}
                  startedAt={streamState.startedAt}
                  onCancel={cancelParse}
                />
                {streamItems.length > 0 && (
                  <div className="flex flex-wrap gap-1.5 max-h-24 overflow-y-auto">
                    {streamItems.slice(0, MAX_STREAM_PREVIEW_BADGES).map((it, idx) => (
                      <FluentBadge key={idx} color="brand" appearance="tint" className="!text-[10.5px] tabular-nums">
                        {it.name}
                        {typeof it.amount === 'number' && Number.isFinite(it.amount)
                          ? ` · ${it.amount}${it.currency ? ` ${it.currency}` : ''}`
                          : ''}
                      </FluentBadge>
                    ))}
                    {streamItems.length > MAX_STREAM_PREVIEW_BADGES && (
                      <FluentBadge color="neutral" appearance="tint" className="!text-[10.5px] tabular-nums">
                        +{streamItems.length - MAX_STREAM_PREVIEW_BADGES}
                      </FluentBadge>
                    )}
                  </div>
                )}
              </>
            )}

            {err && (
              <FluentInfoBar
                intent="error"
                title={t('subs.llm.parseFailed')}
                message={err}
              />
            )}
              </>
            )}
          </div>
        )}

        {step === 'review' && rawResult && (
          <div className="space-y-2.5">
            <FluentInfoBar
              intent="info"
              title={t('subs.llm.reviewTitle', { count: drafts.length })}
              message={
                <div className="space-y-1.5">
                  {rawResult.summary && <div>{rawResult.summary}</div>}
                  <div className="flex flex-wrap items-center gap-1.5">
                    {actionCounts.create_subscription > 0 && (
                      <FluentBadge color="violet" appearance="tint" className="!text-[10px]">
                        {t('subs.llm.badge.create_subscription')} · {actionCounts.create_subscription}
                      </FluentBadge>
                    )}
                    {actionCounts.create_subscription_and_bill > 0 && (
                      <FluentBadge color="success" appearance="tint" className="!text-[10px]">
                        {t('subs.llm.badge.create_subscription_and_bill')} · {actionCounts.create_subscription_and_bill}
                      </FluentBadge>
                    )}
                    {actionCounts.update_subscription > 0 && (
                      <FluentBadge color="warning" appearance="tint" className="!text-[10px]">
                        {t('subs.llm.badge.update_subscription')} · {actionCounts.update_subscription}
                      </FluentBadge>
                    )}
                    {actionCounts.add_bill > 0 && (
                      <FluentBadge color="info" appearance="tint" className="!text-[10px]">
                        {t('subs.llm.badge.add_bill')} · {actionCounts.add_bill}
                      </FluentBadge>
                    )}
                  </div>
                </div>
              }
            />

            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                {drafts.length > 1 && unsavedDrafts.length > 0 && (
                  <button
                    type="button"
                    disabled={saving}
                    onClick={() =>
                      setDrafts((prev) =>
                        prev.map((d) =>
                          d.execStatus === 'saved' ? d : { ...d, selected: !allSelected },
                        ),
                      )
                    }
                    className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-xs"
                  >
                    {allSelected ? t('subs.llm.deselectAll') : t('subs.llm.selectAll')}
                  </button>
                )}
                <span className="text-xs text-[var(--text-muted)] tabular-nums">
                  {t('subs.llm.selectedCount', {
                    selected: selectedDrafts.length,
                    total: unsavedDrafts.length,
                  })}
                </span>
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

            <div className="space-y-2">
              {drafts.map((d) => (
                <LLMDraftCard
                  key={d.localId}
                  lang={lang}
                  draft={d}
                  existingSubs={items}
                  saving={saving}
                  onChange={(patch) => updateDraft(d.localId, patch)}
                  onOpenFullForm={
                    drafts.length > 1 ? () => openFullFormForDraft(d) : undefined
                  }
                />
              ))}
            </div>

            {showRaw && (
              <pre className="text-[11px] font-mono overflow-x-auto rounded-lg bg-[var(--surface)] border border-[var(--border)] p-3 max-h-60">
                {JSON.stringify(rawResult, null, 2)}
              </pre>
            )}
          </div>
        )}
      </div>
    </Modal>
  )
}
