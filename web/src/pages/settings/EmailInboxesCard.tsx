import React, { useEffect, useRef, useState } from 'react'
import {
  Mail,
  Plus,
  RefreshCw,
  Pencil,
  Trash2,
  Zap,
  Webhook,
  Copy,
  Check,
  BellRing,
  FilePlus2,
} from 'lucide-react'
import { api, fmtDateTime, fmtMoney } from '../../lib/api'
import { formatVendor } from '../../lib/providers'
import { Lang, createTranslator, type I18nKey } from '../../i18n'
import {
  ConfirmDialog,
  EmptyState,
  FluentBadge,
  FluentInfoBar,
  FluentSelect,
  FluentToggle,
} from '../../components/FluentUI'
import { FormField, SectionCard } from '../../components/PagePrimitives'
import { Modal } from '../../components/Modal'
import type { EmailInboxItem, EmailMessageItem, NotifyFn } from './types'

interface EmailInboxesCardProps {
  lang: Lang
  aiReady: boolean
  refreshTick: number
  onChanged: () => void
  notify: NotifyFn
}

interface InboxPreset {
  key: string
  label: string
  host: string
  port: number
  use_tls: boolean
  starttls: boolean
}

const IMAP_PRESETS: InboxPreset[] = [
  { key: 'gmail', label: 'Gmail', host: 'imap.gmail.com', port: 993, use_tls: true, starttls: false },
  { key: 'qq', label: 'QQ Mail', host: 'imap.qq.com', port: 993, use_tls: true, starttls: false },
  { key: '163', label: '163 Mail', host: 'imap.163.com', port: 993, use_tls: true, starttls: false },
  { key: 'icloud', label: 'iCloud', host: 'imap.mail.me.com', port: 993, use_tls: true, starttls: false },
  { key: 'outlook', label: 'Outlook', host: 'outlook.office365.com', port: 993, use_tls: true, starttls: false },
  { key: 'custom', label: 'Custom', host: '', port: 993, use_tls: true, starttls: false },
]

interface InboxForm {
  name: string
  host: string
  port: number
  use_tls: boolean
  starttls: boolean
  username: string
  password: string
  folder: string
  sender_filter: string
  lookback_days: number
  sync_interval_minutes: number
  enabled: boolean
}

const EMPTY_FORM: InboxForm = {
  name: '',
  host: '',
  port: 993,
  use_tls: true,
  starttls: false,
  username: '',
  password: '',
  folder: 'INBOX',
  sender_filter: '',
  lookback_days: 7,
  sync_interval_minutes: 30,
  enabled: true,
}

const STAGE_COLOR: Record<string, 'warning' | 'success' | 'info' | 'neutral'> = {
  notice: 'warning',
  paid: 'success',
  confirmed: 'info',
  irrelevant: 'neutral',
}

const MERGE_COLOR: Record<string, 'warning' | 'success' | 'info' | 'violet' | 'neutral'> = {
  awaiting_payment: 'warning',
  merged_into_paid: 'neutral',
  merged_from_notice: 'success',
  draft_created: 'info',
  merged_duplicate: 'neutral',
  enriched_existing: 'violet',
  filtered: 'neutral',
  ignored: 'neutral',
}

export const EmailInboxesCard: React.FC<EmailInboxesCardProps> = ({
  lang,
  aiReady,
  refreshTick,
  onChanged,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [inboxes, setInboxes] = useState<EmailInboxItem[]>([])
  const [messages, setMessages] = useState<EmailMessageItem[]>([])
  const [loading, setLoading] = useState(true)
  const [showWebhook, setShowWebhook] = useState(false)
  const [copiedKey, setCopiedKey] = useState<string | null>(null)

  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<EmailInboxItem | null>(null)
  const [presetKey, setPresetKey] = useState('custom')
  const [form, setForm] = useState<InboxForm>(EMPTY_FORM)
  const [saving, setSaving] = useState(false)
  const [testingAdHoc, setTestingAdHoc] = useState(false)
  const [testResult, setTestResult] = useState<{ ok: boolean; msg: string } | null>(null)

  const [busyIds, setBusyIds] = useState<Record<string, boolean>>({})
  const [deleteTarget, setDeleteTarget] = useState<EmailInboxItem | null>(null)
  const [deleting, setDeleting] = useState(false)
  const reqIdRef = useRef(0)

  const setRowBusy = (id: string, active: boolean) => {
    setBusyIds((prev) => {
      if (active) return { ...prev, [id]: true }
      const next = { ...prev }
      delete next[id]
      return next
    })
  }

  const load = async (opts?: { silent?: boolean }) => {
    const reqId = ++reqIdRef.current
    if (!opts?.silent) setLoading(true)
    try {
      const [ib, ms] = await Promise.all([
        api<{ items: EmailInboxItem[] }>('/api/v1/email/inboxes'),
        api<{ items: EmailMessageItem[] }>('/api/v1/email/messages'),
      ])
      if (reqId !== reqIdRef.current) return
      setInboxes(ib.items || [])
      setMessages(ms.items || [])
    } catch (e: any) {
      if (reqId !== reqIdRef.current) return
      notify(e.message || t('settings.email.loadFailed'), 'error')
    } finally {
      if (!opts?.silent && reqId === reqIdRef.current) {
        setLoading(false)
      }
    }
  }

  useEffect(() => {
    void load()
  }, [refreshTick])

  const openCreate = () => {
    setEditing(null)
    setPresetKey('custom')
    setForm({ ...EMPTY_FORM })
    setTestResult(null)
    setModalOpen(true)
  }

  const openEdit = (inb: EmailInboxItem) => {
    setEditing(inb)
    const matched = IMAP_PRESETS.find((p) => p.host && p.host === inb.host)
    setPresetKey(matched ? matched.key : 'custom')
    setForm({
      name: inb.name,
      host: inb.host,
      port: inb.port || 993,
      use_tls: inb.use_tls,
      starttls: inb.starttls,
      username: inb.username,
      password: '',
      folder: inb.folder || 'INBOX',
      sender_filter: inb.sender_filter || '',
      lookback_days: inb.lookback_days || 7,
      sync_interval_minutes: inb.sync_interval_minutes || 30,
      enabled: inb.enabled,
    })
    setTestResult(null)
    setModalOpen(true)
  }

  const applyPreset = (key: string) => {
    setPresetKey(key)
    const p = IMAP_PRESETS.find((x) => x.key === key)
    if (!p || !p.host) return
    setForm((prev) => ({
      ...prev,
      host: p.host,
      port: p.port,
      use_tls: p.use_tls,
      starttls: p.starttls,
    }))
  }

  const testAdHoc = async () => {
    setTestingAdHoc(true)
    setTestResult(null)
    try {
      const payload = editing ? { ...form, inbox_id: editing.id } : form
      const res = await api<{ ok: boolean; message_count?: number; error?: string }>(
        '/api/v1/email/inboxes/test',
        {
          method: 'POST',
          body: JSON.stringify(payload),
        }
      )
      if (res.ok) {
        const msg = t('settings.email.testOk', { count: res.message_count ?? 0 })
        setTestResult({ ok: true, msg })
        notify(msg, 'success')
      } else {
        const msg = res.error || t('settings.email.testFailed')
        setTestResult({ ok: false, msg })
        notify(msg, 'error')
      }
    } catch (e: any) {
      const msg = e.message || t('settings.email.testFailed')
      setTestResult({ ok: false, msg })
      notify(msg, 'error')
    } finally {
      setTestingAdHoc(false)
    }
  }

  const saveInbox = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      const payload = {
        ...form,
        port: Number(form.port) || 993,
        lookback_days: Number(form.lookback_days) || 7,
        sync_interval_minutes: Number(form.sync_interval_minutes) || 30,
      }
      if (editing) {
        await api(`/api/v1/email/inboxes/${editing.id}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        })
      } else {
        await api('/api/v1/email/inboxes', {
          method: 'POST',
          body: JSON.stringify(payload),
        })
      }
      notify(t('settings.email.saved'), 'success')
      setModalOpen(false)
      await load({ silent: true })
    } catch (e: any) {
      notify(e.message || t('settings.email.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  const toggleEnabled = async (inb: EmailInboxItem, enabled: boolean) => {
    if (busyIds[inb.id]) return
    const prevEnabled = inb.enabled
    setRowBusy(inb.id, true)
    setInboxes((prev) =>
      prev.map((item) => (item.id === inb.id ? { ...item, enabled } : item))
    )
    try {
      const updated = await api<EmailInboxItem>(`/api/v1/email/inboxes/${inb.id}`, {
        method: 'PUT',
        body: JSON.stringify({ enabled }),
      })
      if (updated?.id) {
        setInboxes((prev) =>
          prev.map((item) => (item.id === updated.id ? updated : item))
        )
      }
    } catch (e: any) {
      setInboxes((prev) =>
        prev.map((item) => (item.id === inb.id ? { ...item, enabled: prevEnabled } : item))
      )
      notify(e.message || t('settings.email.saveFailed'), 'error')
    } finally {
      setRowBusy(inb.id, false)
    }
  }

  const testById = async (inb: EmailInboxItem) => {
    if (busyIds[inb.id]) return
    setRowBusy(inb.id, true)
    try {
      const res = await api<{ ok: boolean; message_count?: number; error?: string }>(
        `/api/v1/email/inboxes/${inb.id}/test`,
        { method: 'POST', body: '{}' }
      )
      notify(
        res.ok
          ? t('settings.email.testOk', { count: res.message_count ?? 0 })
          : res.error || t('settings.email.testFailed'),
        res.ok ? 'success' : 'error'
      )
    } catch (e: any) {
      notify(e.message || t('settings.email.testFailed'), 'error')
    } finally {
      setRowBusy(inb.id, false)
    }
  }

  const syncById = async (inb: EmailInboxItem) => {
    if (busyIds[inb.id]) return
    setRowBusy(inb.id, true)
    try {
      const res = await api<{
        ok: boolean
        fetched: number
        processed: number
        drafts_created: number
        notices_sent: number
        error?: string
      }>(`/api/v1/email/inboxes/${inb.id}/sync`, { method: 'POST', body: '{}' })
      notify(
        t('settings.email.syncDone', {
          fetched: res.fetched || 0,
          drafts: res.drafts_created || 0,
          notices: res.notices_sent || 0,
        }),
        res.ok ? 'success' : 'warning'
      )
      await load({ silent: true })
      if ((res.drafts_created || 0) > 0) onChanged()
    } catch (e: any) {
      notify(e.message || t('settings.email.syncFailed'), 'error')
      await load({ silent: true })
    } finally {
      setRowBusy(inb.id, false)
    }
  }

  const confirmDelete = async () => {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      await api(`/api/v1/email/inboxes/${deleteTarget.id}`, { method: 'DELETE' })
      notify(t('settings.email.deleted'), 'success')
      setDeleteTarget(null)
      await load({ silent: true })
    } catch (e: any) {
      notify(e.message || t('settings.email.deleteFailed'), 'error')
    } finally {
      setDeleting(false)
    }
  }

  const stageNoticeDraft = async (msg: EmailMessageItem) => {
    if (busyIds[msg.id]) return
    setRowBusy(msg.id, true)
    try {
      await api(`/api/v1/email/messages/${msg.id}/stage-draft`, {
        method: 'POST',
        body: '{}',
      })
      notify(t('settings.email.stagedToast'), 'success')
      await load({ silent: true })
      onChanged()
    } catch (e: any) {
      notify(e.message || t('settings.email.stageFailed'), 'error')
    } finally {
      setRowBusy(msg.id, false)
    }
  }

  const copyText = async (key: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(key)
      notify(t('settings.security.copied'), 'success')
      window.setTimeout(() => setCopiedKey(null), 1600)
    } catch {
      notify(t('settings.security.copyFailed'), 'error')
    }
  }

  const webhookURL = `${window.location.origin}/api/v1/email/inbound`
  const curlSnippet = `curl -X POST "${webhookURL}" \\
  -H "Authorization: Bearer rtb_YOUR_TOKEN" \\
  -H "Content-Type: application/json" \\
  -d '{"from":"billing@hetzner.com","subject":"Invoice #123","text":"..."}'`

  return (
    <SectionCard
      icon={Mail}
      title={t('settings.email.title')}
      action={
        <>
          <button
            type="button"
            onClick={() => setShowWebhook((v) => !v)}
            className="btn-secondary !h-8 !min-h-0 !py-0 px-2.5 text-xs whitespace-nowrap"
          >
            <Webhook className="w-3.5 h-3.5" />
            <span>Webhook</span>
          </button>
          <button
            type="button"
            onClick={openCreate}
            className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs whitespace-nowrap"
          >
            <Plus className="w-3.5 h-3.5" />
            <span>{t('settings.email.addBtn')}</span>
          </button>
        </>
      }
      bodyClassName="space-y-3.5 text-xs"
    >
      {!aiReady && (
        <FluentInfoBar intent="warning" title={t('settings.email.aiRequired')} />
      )}

      {showWebhook && (
        <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-3 space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-semibold text-[var(--text)]">
              {t('settings.email.webhookTitle')}
            </span>
            <button
              type="button"
              onClick={() => void copyText('url', webhookURL)}
              className="btn-secondary !h-7 !min-h-0 !py-0 px-2 text-[11px]"
            >
              {copiedKey === 'url' ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
              <span>{t('settings.email.copyUrl')}</span>
            </button>
          </div>
          <code className="block rounded-md border border-[var(--border)] bg-[var(--surface)]/70 px-2.5 py-1.5 font-mono text-[11px] text-[var(--text-secondary)] break-all">
            POST {webhookURL}
          </code>
          <div className="relative">
            <pre className="rounded-md border border-[var(--border)] bg-[var(--surface)]/70 px-2.5 pr-16 py-2 font-mono text-[10.5px] text-[var(--text-secondary)] overflow-x-auto">
              {curlSnippet}
            </pre>
            <button
              type="button"
              onClick={() => void copyText('curl', curlSnippet)}
              className="absolute top-1.5 right-1.5 btn-secondary !h-6 !min-h-0 !py-0 px-2 text-[10px]"
            >
              {copiedKey === 'curl' ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
              <span>cURL</span>
            </button>
          </div>
        </div>
      )}

      {loading && inboxes.length === 0 ? (
        <div className="py-6 text-center text-[var(--text-muted)]">{t('loading')}</div>
      ) : inboxes.length === 0 ? (
        <EmptyState
          icon={Mail}
          title={t('settings.email.emptyTitle')}
          description={t('settings.email.emptyDesc')}
        />
      ) : (
        <div className="rounded-lg border border-[var(--border)] divide-y divide-[var(--border)] overflow-hidden">
          {inboxes.map((inb) => {
            const busy = Boolean(busyIds[inb.id])
            const statusColor =
              inb.last_status === 'ok'
                ? 'success'
                : inb.last_status === 'error'
                  ? 'danger'
                  : 'neutral'
            return (
              <div
                key={inb.id}
                className="p-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 bg-[var(--surface)]/45 hover:bg-[var(--surface-2)]/30 transition-colors"
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-semibold text-[13px] text-[var(--text)] truncate">
                      {inb.name}
                    </span>
                    <FluentBadge color={statusColor} appearance="tint" className="!text-[10px]">
                      {inb.last_status === 'ok'
                        ? t('settings.email.statusOk')
                        : inb.last_status === 'error'
                          ? t('settings.email.statusErr')
                          : t('settings.email.statusPending')}
                    </FluentBadge>
                    <span className="text-[10.5px] font-mono text-[var(--text-muted)] tabular-nums">
                      {inb.host}:{inb.port} · {inb.folder || 'INBOX'}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[11px] text-[var(--text-muted)] tabular-nums">
                    <span>{inb.username}</span>
                    <span>{t('settings.email.interval', { mins: inb.sync_interval_minutes })}</span>
                    {inb.last_sync_at && <span>{fmtDateTime(inb.last_sync_at)}</span>}
                    {inb.sender_filter && (
                      <span className="truncate max-w-[220px]">{inb.sender_filter}</span>
                    )}
                  </div>
                  {inb.last_error && (
                    <div className="text-[11px] text-red-600 dark:text-red-400 break-words">
                      {inb.last_error}
                    </div>
                  )}
                </div>
                <div className="w-full sm:w-auto flex items-center justify-between sm:justify-end gap-1.5 shrink-0 pt-2 sm:pt-0 border-t sm:border-t-0 border-[var(--border)]/50">
                  <FluentToggle
                    id={`email-en-${inb.id}`}
                    checked={inb.enabled}
                    disabled={busy}
                    onChange={(v) => void toggleEnabled(inb, v)}
                  />
                  <div className="flex items-center gap-1.5 shrink-0">
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => void testById(inb)}
                      className="btn-secondary !h-7 !min-h-0 !py-0 px-2 text-[11px] whitespace-nowrap"
                    >
                      <Zap className="w-3.5 h-3.5" />
                      <span>{t('settings.email.testBtn')}</span>
                    </button>
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => void syncById(inb)}
                      className="btn-secondary !h-7 !min-h-0 !py-0 px-2 text-[11px] whitespace-nowrap"
                    >
                      <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
                      <span>{t('settings.email.syncBtn')}</span>
                    </button>
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => openEdit(inb)}
                      aria-label={t('edit')}
                      className="btn-secondary !h-7 !w-7 !min-h-0 !p-0 justify-center"
                    >
                      <Pencil className="w-3.5 h-3.5" />
                    </button>
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => setDeleteTarget(inb)}
                      aria-label={t('delete')}
                      className="btn-secondary !h-7 !w-7 !min-h-0 !p-0 justify-center text-red-600 dark:text-red-400 hover:!bg-red-500/10"
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
                  </div>
                </div>
              </div>
            )
          })}
        </div>
      )}

      {messages.length > 0 && (
        <div className="space-y-2 pt-1">
          <div className="flex items-center justify-between gap-2">
            <span className="text-[11.5px] font-medium text-[var(--text-secondary)]">
              {t('settings.email.recentTitle')}
            </span>
            <span className="text-[11px] text-[var(--text-muted)] tabular-nums">
              {messages.length}
            </span>
          </div>
          <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/25 divide-y divide-[var(--border)]/80 overflow-hidden">
            {messages.slice(0, 12).map((m) => {
              const stageKey = `settings.email.stage.${m.stage}` as I18nKey
              const mergeKey = `settings.email.merge.${m.merge_status}` as I18nKey
              const canStage = m.stage === 'notice' && !m.draft_id
              return (
                <div
                  key={m.id}
                  className="px-3 py-2 flex flex-col sm:flex-row sm:items-center justify-between gap-2"
                >
                  <div className="min-w-0 flex-1 space-y-0.5">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <FluentBadge
                        appearance="tint"
                        color={STAGE_COLOR[m.stage] || 'neutral'}
                        className="!text-[10px]"
                      >
                        {t(stageKey)}
                      </FluentBadge>
                      <FluentBadge
                        appearance="outline"
                        color={MERGE_COLOR[m.merge_status] || 'neutral'}
                        className="!text-[10px]"
                      >
                        {t(mergeKey)}
                      </FluentBadge>
                      {m.notice_notified && (
                        <BellRing className="w-3 h-3 text-amber-500 shrink-0" />
                      )}
                      <span className="font-medium text-[var(--text)] truncate max-w-full">
                        {m.subject || m.from_addr}
                      </span>
                    </div>
                    <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[11px] text-[var(--text-muted)] tabular-nums">
                      {m.vendor && <span>{formatVendor(m.vendor, lang)}</span>}
                      {m.invoice_number && <span className="font-mono">#{m.invoice_number}</span>}
                      {m.amount > 0 && (
                        <span className="font-medium text-[var(--text-secondary)]">
                          {fmtMoney(m.amount, m.currency || 'USD', lang)}
                        </span>
                      )}
                      {m.due_date && <span>{m.due_date}</span>}
                      {m.paid_date && !m.due_date && <span>{m.paid_date}</span>}
                      {m.summary && <span className="truncate max-w-full sm:max-w-[320px]">{m.summary}</span>}
                    </div>
                  </div>
                  {canStage && (
                    <button
                      type="button"
                      disabled={Boolean(busyIds[m.id])}
                      onClick={() => void stageNoticeDraft(m)}
                      className="btn-secondary !h-7 !min-h-0 !py-0 px-2 text-[11px] shrink-0 whitespace-nowrap self-end sm:self-center"
                    >
                      <FilePlus2 className="w-3.5 h-3.5" />
                      <span>{t('settings.email.stageDraftBtn')}</span>
                    </button>
                  )}
                </div>
              )
            })}
          </div>
        </div>
      )}

      <Modal
        open={modalOpen}
        onClose={() => !saving && setModalOpen(false)}
        title={editing ? t('settings.email.editTitle') : t('settings.email.addTitle')}
        maxWidth="max-w-lg"
        footer={
          <div className="flex flex-wrap items-center justify-end gap-2 w-full">
            <button
              type="button"
              onClick={() => void testAdHoc()}
              disabled={testingAdHoc || saving}
              className="btn-secondary !h-9 px-3.5 text-xs"
            >
              {testingAdHoc ? t('testing') : t('testConn')}
            </button>
            <button
              type="button"
              onClick={() => setModalOpen(false)}
              disabled={saving}
              className="btn-secondary !h-9 px-3.5 text-xs"
            >
              {t('cancel')}
            </button>
            <button
              type="submit"
              form="email-inbox-form"
              disabled={saving}
              className="btn-primary !h-9 px-4 text-xs"
            >
              {saving ? t('loading') : t('save')}
            </button>
          </div>
        }
      >
        <form id="email-inbox-form" onSubmit={(e) => void saveInbox(e)} className="space-y-3 text-xs">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <FormField label={t('settings.email.presetLabel')}>
              <FluentSelect
                value={presetKey}
                onChange={applyPreset}
                options={IMAP_PRESETS.map((p) => ({
                  value: p.key,
                  label: p.key === 'custom' ? t('settings.email.presetCustom') : p.label,
                }))}
              />
            </FormField>
            <FormField label={t('settings.email.nameLabel')}>
              <input
                required
                className="input !h-9 !min-h-0"
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
                placeholder="Billing Mail"
              />
            </FormField>
            <FormField label={t('settings.email.hostLabel')}>
              <input
                required
                className="input !h-9 !min-h-0 font-mono text-xs"
                value={form.host}
                onChange={(e) => setForm({ ...form, host: e.target.value })}
                placeholder="imap.qq.com"
              />
            </FormField>
            <FormField label={t('settings.email.portLabel')}>
              <input
                type="number"
                min={1}
                max={65535}
                className="input !h-9 !min-h-0 font-mono tabular-nums"
                value={form.port}
                onChange={(e) => setForm({ ...form, port: Number(e.target.value) || 993 })}
              />
            </FormField>
            <FormField label={t('settings.email.userLabel')}>
              <input
                required
                className="input !h-9 !min-h-0"
                value={form.username}
                onChange={(e) => setForm({ ...form, username: e.target.value })}
                placeholder="you@example.com"
              />
            </FormField>
            <FormField label={t('settings.email.passLabel')}>
              <input
                type="password"
                required={!editing}
                className="input !h-9 !min-h-0 font-mono"
                value={form.password}
                onChange={(e) => setForm({ ...form, password: e.target.value })}
                placeholder={editing ? t('settings.email.passKeep') : t('settings.email.passPh')}
              />
            </FormField>
            <FormField label={t('settings.email.folderLabel')}>
              <input
                className="input !h-9 !min-h-0 font-mono"
                value={form.folder}
                onChange={(e) => setForm({ ...form, folder: e.target.value })}
              />
            </FormField>
            <FormField label={t('settings.email.intervalLabel')}>
              <div className="relative">
                <input
                  type="number"
                  min={5}
                  max={1440}
                  className="input !h-9 !min-h-0 pr-11 tabular-nums"
                  value={form.sync_interval_minutes}
                  onChange={(e) =>
                    setForm({ ...form, sync_interval_minutes: Number(e.target.value) || 30 })
                  }
                />
                <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-[11px] text-[var(--text-muted)]">
                  {t('settings.wizard.minSuffix')}
                </span>
              </div>
            </FormField>
            <FormField className="sm:col-span-2" label={t('settings.email.senderFilterLabel')}>
              <input
                className="input !h-9 !min-h-0 font-mono text-xs"
                value={form.sender_filter}
                onChange={(e) => setForm({ ...form, sender_filter: e.target.value })}
                placeholder="hetzner.com, cloudflare.com, billing@"
              />
            </FormField>
          </div>

          <div className="flex flex-wrap items-center gap-4 pt-1">
            <FluentToggle
              id="imap-tls"
              checked={form.use_tls}
              onChange={(v) => setForm({ ...form, use_tls: v, starttls: v ? false : form.starttls })}
              label="SSL/TLS"
            />
            <FluentToggle
              id="imap-starttls"
              checked={form.starttls}
              onChange={(v) => setForm({ ...form, starttls: v, use_tls: v ? false : form.use_tls })}
              label="STARTTLS"
            />
            <FluentToggle
              id="imap-enabled"
              checked={form.enabled}
              onChange={(v) => setForm({ ...form, enabled: v })}
              label={t('enabled')}
            />
          </div>

          {testResult && (
            <FluentInfoBar
              intent={testResult.ok ? 'success' : 'error'}
              title={testResult.ok ? t('settings.email.testOkTitle') : t('settings.email.testFailed')}
              message={testResult.msg}
            />
          )}
        </form>
      </Modal>

      <ConfirmDialog
        open={!!deleteTarget}
        title={t('settings.email.deleteTitle')}
        message={deleteTarget ? t('settings.email.deleteMsg', { name: deleteTarget.name }) : ''}
        confirmLabel={t('delete')}
        cancelLabel={t('cancel')}
        danger
        busy={deleting}
        onConfirm={() => void confirmDelete()}
        onCancel={() => !deleting && setDeleteTarget(null)}
      />
    </SectionCard>
  )
}
