import React, { useCallback, useEffect, useRef, useState } from 'react'
import { Plus, Sparkles, ChevronDown, ChevronUp, ImagePlus, X } from 'lucide-react'
import { api, fmtBytes, fmtMoney } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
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
  const t = (k: string) => translate(lang, k)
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
        onToast?.(
          lang === 'zh'
            ? `最多添加 ${MAX_LLM_IMAGES} 张截图`
            : `Maximum ${MAX_LLM_IMAGES} screenshots allowed`,
          'warning',
        )
        return
      }

      const toProcess = validFiles.slice(0, remaining)
      if (validFiles.length > remaining) {
        onToast?.(
          lang === 'zh'
            ? `超出上限，已截取前 ${remaining} 张截图`
            : `Only added the first ${remaining} screenshot(s) (max ${MAX_LLM_IMAGES})`,
          'warning',
        )
      }

      const prepared: AttachedImage[] = []
      for (let i = 0; i < toProcess.length; i++) {
        const f = toProcess[i]
        try {
          const att = await prepareImageAttachment(
            f,
            f instanceof File && f.name
              ? f.name
              : lang === 'zh'
              ? `截图 ${images.length + prepared.length + 1}`
              : `screenshot-${images.length + prepared.length + 1}`,
          )
          prepared.push(att)
        } catch (e: any) {
          onToast?.(
            e.message ||
              (lang === 'zh' ? '仅支持 PNG / JPEG / WebP / GIF 截图' : 'Only PNG/JPEG/WebP/GIF supported'),
            'error',
          )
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
      onToast?.(
        routedAction === 'add_bill'
          ? lang === 'zh'
            ? '已识别为现有订阅付款，推荐记入实付账单'
            : 'Matched existing subscription — routed to Bills'
          : lang === 'zh'
          ? '未匹配到现有订阅，推荐新增订阅计划'
          : 'No existing match — routed to New Subscription',
        'success',
      )
    } catch (e: any) {
      setErr(e.message || 'Parse failed')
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
        onToast?.(
          lang === 'zh'
            ? '缺少账单项目名称，请点击「填入账单表单编辑」补全'
            : 'Title required — edit in form',
          'warning',
        )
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
          const newDate = res?.subscription?.next_renewal_date || ''
          onToast?.(
            lang === 'zh'
              ? `已写入账单「${draft.title}」并顺延续费日至 ${newDate || '已更新'}`
              : `Logged bill "${draft.title}" & renewed → ${newDate || 'updated'}`,
            'success',
          )
        } else {
          await api('/api/v1/bills', {
            method: 'POST',
            body: JSON.stringify(draft),
          })
          onToast?.(
            lang === 'zh' ? `已写入实付账单「${draft.title}」` : `Saved bill "${draft.title}"`,
            'success',
          )
        }
        setText('')
        setImages([])
        onClose()
        await onSaved('bills')
      } catch (e: any) {
        onToast?.(e.message || (lang === 'zh' ? '写入账单失败' : 'Failed to save bill'), 'error')
      } finally {
        setSaving(false)
      }
      return
    }

    const name = String(result.name || '').trim()
    if (!name) {
      onToast?.(
        lang === 'zh'
          ? '缺少资产名称，请点击「填入订阅表单编辑」补全'
          : 'Name is required — click Edit to complete',
        'warning',
      )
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
      onToast?.(
        lang === 'zh' ? `已直接新增订阅「${name}」` : `Added subscription "${name}"`,
        'success',
      )
      setText('')
      setImages([])
      onClose()
      await onSaved('plans')
    } catch (e: any) {
      onToast?.(e.message || (lang === 'zh' ? '保存失败' : 'Save failed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  const canParse = !busy && (text.trim().length > 0 || images.length > 0)

  const subPreviewFields = result
    ? [
        { label: lang === 'zh' ? '资产名称' : 'Name', value: result.name },
        { label: lang === 'zh' ? '厂商' : 'Vendor', value: result.vendor },
        {
          label: lang === 'zh' ? '分类' : 'Category',
          value: result.category ? t(`cat_${result.category}`) : undefined,
        },
        {
          label: lang === 'zh' ? '周期金额' : 'Amount',
          value:
            result.amount !== undefined
              ? fmtMoney(Number(result.amount) || 0, result.currency || 'USD')
              : undefined,
        },
        {
          label: lang === 'zh' ? '续费周期' : 'Cycle',
          value: result.billing_cycle
            ? `${t(`cyc_${result.billing_cycle}`)}${
                result.billing_cycle === 'custom' && result.custom_cycle_months
                  ? ` (${result.custom_cycle_months}m)`
                  : ''
              }`
            : undefined,
        },
        { label: lang === 'zh' ? '下次续费日' : 'Next Renewal', value: result.next_renewal_date },
        { label: lang === 'zh' ? '关联实体' : 'Linked Entity', value: result.linked_entity },
        {
          label: lang === 'zh' ? '流量配额' : 'Traffic Quota',
          value:
            result.traffic_quota_gb && result.traffic_quota_gb > 0
              ? `${result.traffic_quota_gb} GB / ${
                  lang === 'zh'
                    ? `每月 ${result.traffic_reset_day || 1} 日重置`
                    : `reset d${result.traffic_reset_day || 1}`
                }`
              : undefined,
        },
      ].filter((f) => f.value !== undefined && f.value !== null && String(f.value).trim() !== '')
    : []

  return (
    <Modal
      open={open}
      onClose={() => !busy && !saving && onClose()}
      title={lang === 'zh' ? 'AI 智能录入' : t('llmEntry')}
      subtitle={
        lang === 'zh'
          ? '支持文字描述与账单截图：自动匹配现有订阅或新增计划'
          : 'Text or screenshots: auto-routes existing subscriptions to Bills and new ones to Plans'
      }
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
              <span>
                {busy
                  ? lang === 'zh' ? '正在识别...' : 'Parsing...'
                  : lang === 'zh' ? '开始智能识别' : 'Parse with LLM'}
              </span>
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
              {lang === 'zh' ? '上一步' : 'Back'}
            </button>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={handleApplyToForm}
                disabled={saving}
                className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
              >
                {action === 'add_bill'
                  ? lang === 'zh' ? '填入账单表单编辑' : 'Edit in Bill Form'
                  : lang === 'zh' ? '填入订阅表单编辑' : 'Edit in Sub Form'}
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
                    ? lang === 'zh' ? '直接写入账单' : 'Save Bill'
                    : lang === 'zh' ? '直接新增订阅' : 'Add Subscription'}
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
            { key: 'input', label: lang === 'zh' ? '输入或贴图' : 'Text or Screenshot' },
            { key: 'review', label: lang === 'zh' ? '核对并入库' : 'Review & Save' },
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
              title={lang === 'zh' ? '智能识别与自动路由' : 'Multimodal recognition & routing'}
              message={
                lang === 'zh'
                  ? '可粘贴账单邮件文字，或直接 Ctrl+V / 拖拽上传最多 4 张扣款截图。已匹配现有订阅自动记入「实付账单」，否则「新增订阅计划」。'
                  : 'Paste billing text or drop/paste up to 4 receipt screenshots. Existing services route to Bills; new ones create a Subscription.'
              }
            />

            <textarea
              className="input"
              rows={4}
              placeholder={
                lang === 'zh'
                  ? '可只粘贴截图，或补充说明：\n例 1：昨天续费 GreenCloud 东京 VPS，用黑五码实付 20 USD\n例 2：新开通 Cursor Pro，每月 20 USD'
                  : 'Attach screenshots alone, or add text:\nEx 1: Renewed GreenCloud Tokyo VPS for $20 with promo BF20\nEx 2: Started Cursor Pro, $20/month'
              }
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
                      <span>{lang === 'zh' ? '添加截图' : 'Add Screenshot'}</span>
                    </button>
                    <span className="text-[11px] text-[var(--text-muted)]">
                      {lang === 'zh'
                        ? `最多 ${MAX_LLM_IMAGES} 张 · 支持 Ctrl+V 粘贴或拖拽`
                        : `Max ${MAX_LLM_IMAGES} · Ctrl+V paste or drag & drop`}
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
                      {lang === 'zh' ? '清空内容' : 'Clear'}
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
                            aria-label={lang === 'zh' ? '移除截图' : 'Remove screenshot'}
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
                <span>
                  {lang === 'zh'
                    ? '当前模型未开启多模态视觉识别，如需识图请前往「系统设置 → AI 智能录入」开启'
                    : 'Vision is disabled for the current model. Enable it in Settings → AI Smart Entry to attach screenshots.'}
                </span>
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
                    {lang === 'zh' ? '清空内容' : 'Clear'}
                  </button>
                )}
              </div>
            )}

            {err && (
              <FluentInfoBar
                intent="error"
                title={lang === 'zh' ? '解析失败' : 'Parse failed'}
                message={err}
              />
            )}
          </div>
        )}

        {step === 'review' && result && (() => {
          const matched = result.matched_subscription
          const billDraft = resolveBillDraft()
          const billPreviewFields = [
            { label: lang === 'zh' ? '账单项目' : 'Title', value: billDraft.title },
            { label: lang === 'zh' ? '厂商' : 'Vendor', value: billDraft.vendor },
            {
              label: lang === 'zh' ? '原价' : 'List Amount',
              value: billDraft.list_amount > 0 ? fmtMoney(billDraft.list_amount, billDraft.currency) : '—',
            },
            {
              label: lang === 'zh' ? '优惠 / 抵扣' : 'Discount',
              value: billDraft.discount_amount > 0 ? `-${fmtMoney(billDraft.discount_amount, billDraft.currency)}` : '—',
            },
            {
              label: lang === 'zh' ? '实付金额' : 'Paid Amount',
              value: fmtMoney(billDraft.paid_amount, billDraft.currency),
            },
            ...(billDraft.usage_kwh > 0
              ? [
                  {
                    label: lang === 'zh' ? '耗电量' : 'Usage',
                    value: `${billDraft.usage_kwh.toFixed(1)} kWh`,
                  },
                ]
              : []),
            { label: lang === 'zh' ? '实付日期' : 'Paid Date', value: billDraft.paid_date },
            { label: lang === 'zh' ? '优惠说明' : 'Promo Note', value: billDraft.promo_note || '—' },
            {
              label: lang === 'zh' ? '服务周期' : 'Period',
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
                  title={
                    lang === 'zh'
                      ? `已匹配现有订阅「${matched.name}」→ 推荐记入实付账单`
                      : `Matched "${matched.name}" → Recommended: Add Bill`
                  }
                  message={
                    <span className="tabular-nums">
                      {result.match_reason ? `${result.match_reason} · ` : ''}
                      {lang === 'zh'
                        ? `默认 ${fmtMoney(matched.amount, matched.currency)} / ${t(`cyc_${matched.billing_cycle}`)}`
                        : `Default ${fmtMoney(matched.amount, matched.currency)} / ${t(`cyc_${matched.billing_cycle}`)}`}
                    </span>
                  }
                />
              ) : (
                <FluentInfoBar
                  intent="info"
                  title={
                    lang === 'zh'
                      ? '未在当前订阅中找到匹配项 → 推荐新增订阅计划'
                      : 'No existing match found → Recommended: New Subscription'
                  }
                  message={
                    lang === 'zh'
                      ? '可直接新增为周期订阅，也可手动切换为「记入实付账单」。'
                      : 'Create as a recurring subscription, or switch to Add Bill below.'
                  }
                />
              )}

              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <SegmentedControl
                    value={action}
                    onChange={setAction}
                    items={[
                      { value: 'create_subscription', label: lang === 'zh' ? '新增订阅计划' : 'New Subscription' },
                      { value: 'add_bill', label: lang === 'zh' ? '记入实付账单' : 'Add Bill' },
                    ]}
                  />
                  {images.length > 0 && (
                    <FluentBadge color="violet" appearance="tint">
                      {lang === 'zh'
                        ? `已结合 ${images.length} 张截图`
                        : `With ${images.length} screenshot${images.length > 1 ? 's' : ''}`}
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
                      <span>{lang === 'zh' ? '隐藏原始 JSON' : 'Hide raw JSON'}</span>
                    </>
                  ) : (
                    <>
                      <ChevronDown className="w-3.5 h-3.5" />
                      <span>{lang === 'zh' ? '查看原始 JSON' : 'Show raw JSON'}</span>
                    </>
                  )}
                </button>
              </div>

              <div className="space-y-3 border border-[var(--border)] rounded-xl p-4 bg-[var(--surface-2)]/50">
                {action === 'add_bill' ? (
                  <>
                    <FormField label={lang === 'zh' ? '关联订阅' : 'Linked Subscription'}>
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
                          { value: 'standalone', label: lang === 'zh' ? '独立账单（不关联订阅）' : 'Standalone (no subscription)' },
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
                          label={lang === 'zh' ? '同时顺延该订阅的下次续费日' : 'Advance next renewal date'}
                        />
                        <FluentToggle
                          id="llm-update-default"
                          checked={updateDefault}
                          onChange={setUpdateDefault}
                          label={lang === 'zh' ? '同步更新订阅默认续费价' : 'Update default subscription price'}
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
                        {lang === 'zh' ? '订阅预览' : 'Subscription Preview'}
                      </FluentBadge>
                      {typeof result.auto_renew === 'boolean' && (
                        <FluentBadge color={result.auto_renew ? 'success' : 'neutral'} appearance="outline">
                          {result.auto_renew
                            ? lang === 'zh' ? '自动续费' : 'Auto-renew'
                            : lang === 'zh' ? '手动续费' : 'Manual'}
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
                          {lang === 'zh' ? '标签:' : 'Tags:'}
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
                    <span className="font-medium text-[var(--text)]">{lang === 'zh' ? '备注：' : 'Notes: '}</span>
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
