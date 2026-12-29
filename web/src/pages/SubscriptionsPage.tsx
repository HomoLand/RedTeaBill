import React, { useEffect, useRef, useState } from 'react'
import { Layers, Receipt } from 'lucide-react'
import { api, fmtMoney } from '../lib/api'
import { Lang, createTranslator } from '../i18n'
import { FluentPivot, ConfirmDialog, type ToastFn } from '../components/FluentUI'
import {
  BILL_CATEGORIES,
  CATEGORIES,
  EMPTY_BILLS_SUMMARY,
  computeLiveRate,
  createEmptyBillForm,
  createEmptySubForm,
  formatRateInput,
  round2,
  todayISO,
  type BillFormState,
  type BillItem,
  type BillsSummary,
  type RenewFormState,
  type SubFormState,
  type SubscriptionItem,
} from './subscriptions/types'
import { PlansTab } from './subscriptions/PlansTab'
import { BillsTab } from './subscriptions/BillsTab'
import { SubscriptionModal } from './subscriptions/SubscriptionModal'
import { BillModal } from './subscriptions/BillModal'
import { RenewModal } from './subscriptions/RenewModal'
import { LLMEntryModal } from './subscriptions/LLMEntryModal'
import { ImportModal } from './subscriptions/ImportModal'

interface SubscriptionsPageProps {
  lang: Lang
  baseCurrency?: string
  aiCaps?: {
    ready: boolean
    smart_entry: boolean
    renewal_advice: boolean
  }
  refreshTick: number
  onChanged: () => void
  onToast?: ToastFn
  billIntent?: { category: string; nonce: number } | null
  onConsumeBillIntent?: () => void
  navIntent?: { tab?: 'plans' | 'bills'; category?: string; q?: string; nonce: number } | null
  onConsumeNavIntent?: () => void
}

export const SubscriptionsPage: React.FC<SubscriptionsPageProps> = ({
  lang,
  baseCurrency = 'CNY',
  aiCaps,
  refreshTick,
  onChanged,
  onToast,
  billIntent,
  onConsumeBillIntent,
  navIntent,
  onConsumeNavIntent,
}) => {
  const { t } = createTranslator(lang)
  const [items, setItems] = useState<SubscriptionItem[]>([])
  const [bills, setBills] = useState<BillItem[]>([])
  const [billSummary, setBillSummary] = useState<BillsSummary>(EMPTY_BILLS_SUMMARY)
  const [fxRates, setFxRates] = useState<any[]>([])
  const [billRedTeaPrice, setBillRedTeaPrice] = useState<number>(0)
  const [baseCur, setBaseCur] = useState(baseCurrency)
  const [accountingCur, setAccountingCur] = useState(
    baseCurrency && baseCurrency !== 'RTB' ? baseCurrency : 'CNY',
  )
  const [activeTab, setActiveTab] = useState<'plans' | 'bills'>('plans')
  const [plansCat, setPlansCat] = useState<string>('all')
  const [plansQuery, setPlansQuery] = useState('')
  const [billsCat, setBillsCat] = useState<string>('all')
  const [billsQuery, setBillsQuery] = useState('')
  const [billSubFilter, setBillSubFilter] = useState('all')
  const [loading, setLoading] = useState(true)
  const [billsLoading, setBillsLoading] = useState(false)

  // Subscription Create / Edit
  const [formOpen, setFormOpen] = useState(false)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [subForm, setSubForm] = useState<SubFormState>(() => createEmptySubForm())
  const [saving, setSaving] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<SubscriptionItem | null>(null)
  const [deleting, setDeleting] = useState(false)

  // Renew Modal
  const [renewTarget, setRenewTarget] = useState<SubscriptionItem | null>(null)
  const [renewForm, setRenewForm] = useState<RenewFormState>({
    list_amount: '0',
    discount_amount: '0',
    paid_amount: '0',
    paid_date: todayISO(),
    promo_note: '',
    notes: '',
    update_default_amount: false,
  })
  const [renewFxRate, setRenewFxRate] = useState('')
  const [renewBaseAmount, setRenewBaseAmount] = useState('')
  const [renewFxDirty, setRenewFxDirty] = useState(false)
  const [renewBusy, setRenewBusy] = useState(false)

  // Bill Create / Edit
  const [billModalOpen, setBillModalOpen] = useState(false)
  const [editingBillId, setEditingBillId] = useState<string | null>(null)
  const [billForm, setBillForm] = useState<BillFormState>(() => createEmptyBillForm('CNY'))
  const [billFxRate, setBillFxRate] = useState('')
  const [billBaseAmount, setBillBaseAmount] = useState('')
  const [billFxDirty, setBillFxDirty] = useState(false)
  const [billSaving, setBillSaving] = useState(false)
  const [deleteBillTarget, setDeleteBillTarget] = useState<BillItem | null>(null)
  const [deletingBill, setDeletingBill] = useState(false)

  // LLM & Import Modals
  const [llmOpen, setLlmOpen] = useState(false)
  const [smartEntryEnabled, setSmartEntryEnabled] = useState(false)
  const [importOpen, setImportOpen] = useState(false)
  const subsReqIdRef = useRef(0)
  const billsReqIdRef = useRef(0)

  const getLiveRate = (fromCur: string, toCur: string) => computeLiveRate(fxRates, fromCur, toCur)

  const load = async () => {
    const reqId = ++subsReqIdRef.current
    setLoading(true)
    try {
      const res = await api('/api/v1/subscriptions')
      if (reqId !== subsReqIdRef.current) return
      setItems(res.items || [])
      if (res.base_currency) setBaseCur(res.base_currency)
      if (res.accounting_currency) setAccountingCur(res.accounting_currency)
    } catch (e: any) {
      if (reqId !== subsReqIdRef.current) return
      onToast?.(e.message || t('subs.loadError'), 'error')
    } finally {
      if (reqId === subsReqIdRef.current) setLoading(false)
    }
  }

  const loadBills = async () => {
    const reqId = ++billsReqIdRef.current
    setBillsLoading(true)
    try {
      const res = await api('/api/v1/bills')
      if (reqId !== billsReqIdRef.current) return
      setBills(res.items || [])
      if (res.base_currency) setBaseCur(res.base_currency)
      if (res.accounting_currency) setAccountingCur(res.accounting_currency)
      if (Number(res.redtea_unit_price) > 0) setBillRedTeaPrice(Number(res.redtea_unit_price))
      if (res.summary) {
        setBillSummary({
          count: Number(res.summary.count) || 0,
          total_paid: Number(res.summary.total_paid) || 0,
          total_discount: Number(res.summary.total_discount) || 0,
          month_paid: Number(res.summary.month_paid) || 0,
          month_discount: Number(res.summary.month_discount) || 0,
          month_pending_estimate: Number(res.summary.month_pending_estimate) || 0,
          month_projected_total: Number(res.summary.month_projected_total) || 0,
        })
      }
    } catch (e: any) {
      if (reqId !== billsReqIdRef.current) return
      onToast?.(e.message || t('subs.billsLoadError'), 'error')
    } finally {
      if (reqId === billsReqIdRef.current) setBillsLoading(false)
    }
  }

  const loadRates = async () => {
    try {
      const res = await api('/api/v1/currency/rates')
      setFxRates(res.items || [])
    } catch {
      // Optional live FX lookup
    }
  }

  const loadLLMFlag = async () => {
    try {
      const res = await api<{
        enabled?: boolean
        api_key?: string
        smart_entry_enabled?: boolean
      }>('/api/v1/settings/llm')
      setSmartEntryEnabled(
        Boolean(res?.enabled && String(res?.api_key || '').trim() && res?.smart_entry_enabled !== false)
      )
    } catch {
      setSmartEntryEnabled(false)
    }
  }

  useEffect(() => {
    load()
    loadBills()
    loadRates()
    if (!aiCaps) {
      loadLLMFlag()
    }
  }, [refreshTick, aiCaps])

  useEffect(() => {
    if (!navIntent) return
    const targetTab = navIntent.tab || activeTab
    const rawCat = String(navIntent.category || '').trim()
    const nextQ = String(navIntent.q || '').trim()
    if (targetTab === 'bills') {
      const validCat = (BILL_CATEGORIES as readonly string[]).includes(rawCat) ? rawCat : 'all'
      setActiveTab('bills')
      setBillSubFilter('all')
      setBillsCat(validCat)
      setBillsQuery(nextQ)
    } else {
      const validCat = (CATEGORIES as readonly string[]).includes(rawCat) ? rawCat : 'all'
      setActiveTab('plans')
      setPlansCat(validCat)
      setPlansQuery(nextQ)
    }
    onConsumeNavIntent?.()
  }, [navIntent])

  const effectiveSmartEntry = aiCaps ? Boolean(aiCaps.smart_entry) : smartEntryEnabled
  const effectiveRenewalAdvice = Boolean(aiCaps?.renewal_advice)

  useEffect(() => {
    if (!billIntent) return
    setActiveTab('bills')
    setEditingBillId(null)
    const draft = createEmptyBillForm(accountingCur)
    draft.category = billIntent.category
    if (billIntent.category === 'electricity') {
      draft.title = t('subs.electricityDefaultTitle', { ym: todayISO().slice(0, 7) })
    }
    setBillForm(draft)
    setBillFxDirty(false)
    setBillFxRate('')
    setBillBaseAmount('')
    setBillModalOpen(true)
    onConsumeBillIntent?.()
  }, [billIntent])

  const openCreateSub = (preset?: Partial<SubFormState>) => {
    setEditingId(null)
    setSubForm({ ...createEmptySubForm(), ...(preset || {}) })
    setFormOpen(true)
  }

  const openEditSub = (it: SubscriptionItem) => {
    setEditingId(it.id)
    setSubForm({
      name: it.name || '',
      category: it.category || 'vps',
      vendor: it.vendor || '',
      billing_type: it.billing_type || 'fixed',
      currency: it.currency || accountingCur,
      amount: it.amount ?? 0,
      billing_cycle: it.billing_cycle || 'monthly',
      custom_cycle_months: it.custom_cycle_months || 1,
      next_renewal_date: it.next_renewal_date || todayISO(),
      auto_renew: Boolean(it.auto_renew),
      status: it.status || 'active',
      linked_entity: it.linked_entity || '',
      prometheus_node: it.prometheus_node || '',
      traffic_quota_gb: it.traffic_quota_gb ?? 0,
      traffic_reset_day: it.traffic_reset_day || 1,
      traffic_mode: it.traffic_mode || 'both',
      tagsText: Array.isArray(it.tags) ? it.tags.join(', ') : '',
      notes: it.notes || '',
    })
    setFormOpen(true)
  }

  const saveSub = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      const payload = {
        ...subForm,
        amount: Number(subForm.amount) || 0,
        custom_cycle_months: Number(subForm.custom_cycle_months) || 1,
        traffic_quota_gb: Number(subForm.traffic_quota_gb) || 0,
        traffic_reset_day: Number(subForm.traffic_reset_day) || 1,
        tags: String(subForm.tagsText || '')
          .split(/[,，]/)
          .map((s) => s.trim())
          .filter(Boolean),
      }
      delete (payload as any).tagsText
      if (editingId) {
        await api(`/api/v1/subscriptions/${editingId}`, { method: 'PUT', body: JSON.stringify(payload) })
        onToast?.(t('subs.updated', { name: payload.name }), 'success')
      } else {
        await api('/api/v1/subscriptions', { method: 'POST', body: JSON.stringify(payload) })
        onToast?.(t('subs.added', { name: payload.name }), 'success')
      }
      setFormOpen(false)
      await load()
      onChanged()
    } catch (e: any) {
      onToast?.(e.message || t('subs.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  const confirmDeleteSub = async () => {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      await api(`/api/v1/subscriptions/${deleteTarget.id}`, { method: 'DELETE' })
      onToast?.(t('subs.deleted', { name: deleteTarget.name }), 'success')
      setDeleteTarget(null)
      await load()
      onChanged()
    } catch (e: any) {
      onToast?.(e.message || t('subs.deleteFailed'), 'error')
    } finally {
      setDeleting(false)
    }
  }

  const openRenew = (it: SubscriptionItem) => {
    const amt = Number(it.amount ?? 0)
    const rate = getLiveRate(it.currency, accountingCur)
    setRenewTarget(it)
    setRenewForm({
      list_amount: String(amt),
      discount_amount: '0',
      paid_amount: String(amt),
      paid_date: todayISO(),
      promo_note: '',
      notes: '',
      update_default_amount: false,
    })
    setRenewFxDirty(false)
    setRenewFxRate(rate > 0 ? formatRateInput(rate) : '')
    setRenewBaseAmount(rate > 0 ? String(round2(amt * rate)) : '')
  }

  const submitRenew = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!renewTarget) return
    setRenewBusy(true)
    try {
      const listAmt = Number(renewForm.list_amount)
      const discAmt = Number(renewForm.discount_amount)
      const paidAmt = Number(renewForm.paid_amount)
      const body: Record<string, any> = {
        list_amount: Number.isFinite(listAmt) && listAmt >= 0 ? listAmt : Number(renewTarget.amount || 0),
        discount_amount: Number.isFinite(discAmt) && discAmt >= 0 ? discAmt : 0,
        paid_amount: Number.isFinite(paidAmt) && paidAmt >= 0 ? paidAmt : Number(renewTarget.amount || 0),
        paid_date: renewForm.paid_date || todayISO(),
        promo_note: renewForm.promo_note.trim(),
        notes: renewForm.notes.trim(),
        update_default_amount: renewForm.update_default_amount,
      }
      if (renewTarget.currency !== accountingCur && renewFxDirty) {
        const fx = Number(renewFxRate)
        const ba = Number(renewBaseAmount)
        if (Number.isFinite(fx) && fx > 0) body.fx_rate = fx
        if (Number.isFinite(ba) && ba > 0) body.base_amount = ba
      }
      const res = await api<any>(`/api/v1/subscriptions/${renewTarget.id}/renew`, {
        method: 'POST',
        body: JSON.stringify(body),
      })
      const newDate = res?.subscription?.next_renewal_date || t('subs.renewUpdated')
      onToast?.(t('subs.renewSuccess', { name: renewTarget.name, date: newDate }), 'success')
      setRenewTarget(null)
      await Promise.all([load(), loadBills()])
      onChanged()
    } catch (e: any) {
      onToast?.(e.message || t('subs.renewFailed'), 'error')
    } finally {
      setRenewBusy(false)
    }
  }

  const openCreateBill = (presetSubId = '') => {
    setEditingBillId(null)
    const linked = presetSubId ? items.find((it) => it.id === presetSubId) || null : null
    const draft = createEmptyBillForm(accountingCur, linked)
    const rate = getLiveRate(draft.currency, accountingCur)
    setBillForm(draft)
    setBillFxDirty(false)
    setBillFxRate(rate > 0 ? formatRateInput(rate) : '')
    setBillBaseAmount(rate > 0 ? String(round2((Number(draft.paid_amount) || 0) * rate)) : '')
    setBillModalOpen(true)
  }

  const openEditBill = (b: BillItem) => {
    setEditingBillId(b.id)
    const cur = b.currency || accountingCur
    const lockCur = b.base_currency && b.base_currency !== 'RTB' ? b.base_currency : accountingCur
    const rate = Number(b.fx_rate) > 0 ? Number(b.fx_rate) : getLiveRate(cur, lockCur)
    const baseAmt =
      Number(b.base_amount) > 0 ? Number(b.base_amount) : rate > 0 ? round2((Number(b.paid_amount) || 0) * rate) : 0
    setBillForm({
      subscription_id: b.subscription_id || '',
      title: b.title || '',
      vendor: b.vendor || '',
      category: b.category || 'other',
      currency: cur,
      list_amount: String(b.list_amount ?? b.paid_amount ?? 0),
      discount_amount: String(b.discount_amount ?? 0),
      paid_amount: String(b.paid_amount ?? 0),
      usage_kwh: b.usage_kwh && Number(b.usage_kwh) > 0 ? String(b.usage_kwh) : '',
      paid_date: b.paid_date || todayISO(),
      period_start: b.period_start || '',
      period_end: b.period_end || '',
      promo_note: b.promo_note || '',
      notes: b.notes || '',
    })
    setBillFxDirty(false)
    setBillFxRate(rate > 0 ? formatRateInput(rate) : '')
    setBillBaseAmount(baseAmt > 0 ? String(baseAmt) : '')
    setBillModalOpen(true)
  }

  const saveBill = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!billForm.title.trim()) {
      onToast?.(t('bills.titleRequired'), 'warning')
      return
    }
    setBillSaving(true)
    try {
      const payload: Record<string, any> = {
        subscription_id: billForm.subscription_id || '',
        title: billForm.title.trim(),
        vendor: billForm.vendor.trim(),
        category: billForm.category,
        currency: billForm.currency,
        list_amount: Number(billForm.list_amount) || 0,
        discount_amount: Number(billForm.discount_amount) || 0,
        paid_amount: Number(billForm.paid_amount) || 0,
        usage_kwh:
          billForm.category === 'electricity'
            ? Math.max(0, Number(billForm.usage_kwh) || 0)
            : 0,
        paid_date: billForm.paid_date || todayISO(),
        period_start: billForm.period_start.trim(),
        period_end: billForm.period_end.trim(),
        promo_note: billForm.promo_note.trim(),
        notes: billForm.notes.trim(),
      }
      if (billForm.currency !== accountingCur && billFxDirty) {
        const fx = Number(billFxRate)
        const ba = Number(billBaseAmount)
        if (Number.isFinite(fx) && fx > 0) payload.fx_rate = fx
        if (Number.isFinite(ba) && ba > 0) payload.base_amount = ba
      }
      if (editingBillId) {
        await api(`/api/v1/bills/${editingBillId}`, { method: 'PUT', body: JSON.stringify(payload) })
        onToast?.(t('bills.updated', { title: payload.title }), 'success')
      } else {
        await api('/api/v1/bills', { method: 'POST', body: JSON.stringify(payload) })
        onToast?.(t('bills.added', { title: payload.title }), 'success')
      }
      setBillModalOpen(false)
      await loadBills()
      onChanged()
    } catch (e: any) {
      onToast?.(e.message || t('bills.saveFailed'), 'error')
    } finally {
      setBillSaving(false)
    }
  }

  const confirmDeleteBill = async () => {
    if (!deleteBillTarget) return
    setDeletingBill(true)
    try {
      await api(`/api/v1/bills/${deleteBillTarget.id}`, { method: 'DELETE' })
      onToast?.(t('bills.deleted', { title: deleteBillTarget.title }), 'success')
      setDeleteBillTarget(null)
      await loadBills()
      onChanged()
    } catch (e: any) {
      onToast?.(e.message || t('bills.deleteFailed'), 'error')
    } finally {
      setDeletingBill(false)
    }
  }

  return (
    <div className="space-y-5">
      <FluentPivot
        items={[
          { key: 'plans', label: t('subs.tabPlans'), icon: Layers, count: items.length },
          { key: 'bills', label: t('subs.tabBills'), icon: Receipt, count: bills.length },
        ]}
        activeKey={activeTab}
        onChange={setActiveTab}
      />

      {activeTab === 'plans' ? (
        <PlansTab
          lang={lang}
          items={items}
          baseCur={baseCur}
          loading={loading}
          showSmartEntry={effectiveSmartEntry}
          cat={plansCat}
          onCatChange={setPlansCat}
          q={plansQuery}
          onQChange={setPlansQuery}
          onCreate={() => openCreateSub()}
          onOpenLLM={() => setLlmOpen(true)}
          onOpenImport={() => setImportOpen(true)}
          onRenew={openRenew}
          onViewBills={(sub) => {
            setBillSubFilter(sub.id)
            setActiveTab('bills')
          }}
          onEdit={openEditSub}
          onDelete={setDeleteTarget}
        />
      ) : (
        <BillsTab
          lang={lang}
          items={items}
          bills={bills}
          summary={billSummary}
          baseCur={baseCur}
          redTeaPrice={billRedTeaPrice || 4}
          loading={billsLoading}
          showSmartEntry={effectiveSmartEntry}
          getLiveRate={getLiveRate}
          subFilter={billSubFilter}
          onSubFilterChange={setBillSubFilter}
          categoryFilter={billsCat}
          onCategoryFilterChange={setBillsCat}
          query={billsQuery}
          onQueryChange={setBillsQuery}
          onCreateBill={openCreateBill}
          onOpenLLM={() => setLlmOpen(true)}
          onEditBill={openEditBill}
          onDeleteBill={setDeleteBillTarget}
        />
      )}

      <SubscriptionModal
        lang={lang}
        open={formOpen}
        editingId={editingId}
        form={subForm}
        saving={saving}
        onChange={setSubForm}
        onSubmit={saveSub}
        onClose={() => setFormOpen(false)}
      />

      <RenewModal
        lang={lang}
        target={renewTarget}
        baseCur={accountingCur}
        aiRenewalEnabled={effectiveRenewalAdvice}
        form={renewForm}
        fxRate={renewFxRate}
        baseAmount={renewBaseAmount}
        busy={renewBusy}
        onFormChange={setRenewForm}
        onFxChange={(r, ba, dirty) => {
          setRenewFxRate(r)
          setRenewBaseAmount(ba)
          setRenewFxDirty(dirty)
        }}
        onSubmit={submitRenew}
        onClose={() => setRenewTarget(null)}
      />

      <BillModal
        lang={lang}
        open={billModalOpen}
        editingId={editingBillId}
        items={items}
        baseCur={accountingCur}
        form={billForm}
        fxRate={billFxRate}
        baseAmount={billBaseAmount}
        saving={billSaving}
        getLiveRate={getLiveRate}
        onFormChange={setBillForm}
        onFxChange={(r, ba, dirty) => {
          setBillFxRate(r)
          setBillBaseAmount(ba)
          setBillFxDirty(dirty)
        }}
        onSubmit={saveBill}
        onClose={() => setBillModalOpen(false)}
      />

      <LLMEntryModal
        lang={lang}
        open={llmOpen}
        items={items}
        baseCur={accountingCur}
        onClose={() => setLlmOpen(false)}
        onEditSub={openCreateSub}
        onEditBill={(draft) => {
          setEditingBillId(null)
          const rate = getLiveRate(draft.currency, accountingCur)
          setBillForm(draft)
          setBillFxDirty(false)
          setBillFxRate(rate > 0 ? formatRateInput(rate) : '')
          setBillBaseAmount(rate > 0 ? String(round2((Number(draft.paid_amount) || 0) * rate)) : '')
          setActiveTab('bills')
          setBillModalOpen(true)
        }}
        onSaved={async (tab) => {
          setActiveTab(tab)
          await Promise.all([load(), loadBills()])
          onChanged()
        }}
        onToast={onToast}
      />

      <ImportModal
        lang={lang}
        open={importOpen}
        onClose={() => setImportOpen(false)}
        onImported={async () => {
          await load()
          onChanged()
        }}
        onToast={onToast}
      />

      <ConfirmDialog
        open={!!deleteTarget}
        title={t('subs.deleteSubTitle')}
        message={deleteTarget ? t('subs.deleteSubMsg', { name: deleteTarget.name }) : ''}
        confirmLabel={t('delete')}
        cancelLabel={t('cancel')}
        danger
        busy={deleting}
        onConfirm={confirmDeleteSub}
        onCancel={() => !deleting && setDeleteTarget(null)}
      />

      <ConfirmDialog
        open={!!deleteBillTarget}
        title={t('bills.deleteTitle')}
        message={
          deleteBillTarget
            ? t('bills.deleteMsg', {
                title: deleteBillTarget.title,
                amount: fmtMoney(deleteBillTarget.paid_amount, deleteBillTarget.currency, lang),
              })
            : ''
        }
        confirmLabel={t('delete')}
        cancelLabel={t('cancel')}
        danger
        busy={deletingBill}
        onConfirm={confirmDeleteBill}
        onCancel={() => !deletingBill && setDeleteBillTarget(null)}
      />
    </div>
  )
}
