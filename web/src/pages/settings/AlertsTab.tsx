import React, { useEffect, useState } from 'react'
import {
  Plus,
  Send,
  Trash2,
  Pencil,
  Webhook,
  ChevronDown,
  ChevronUp,
  Play,
  BellRing,
  History,
  SlidersHorizontal,
} from 'lucide-react'
import { api, fmtDateTime, safeJsonParse } from '../../lib/api'
import { getCurrencyOptions } from '../../lib/currencies'
import { isDuplicateProviderBadge } from '../../lib/providers'
import { Lang, createTranslator, type I18nKey } from '../../i18n'
import { Modal } from '../../components/Modal'
import {
  FluentToggle,
  FluentBadge,
  FluentInfoBar,
  FluentSelect,
  ConfirmDialog,
  EmptyState,
  type ToastFn,
} from '../../components/FluentUI'
import { SectionCard, SegmentedControl, FormField } from '../../components/PagePrimitives'

const RULE_META_KEYS: Record<string, I18nKey> = {
  expiry_reminder: 'settings.alerts.ruleExpiryTitle',
  cloud_low_balance: 'settings.alerts.ruleCloudLowTitle',
  ai_low_balance: 'settings.alerts.ruleAILowTitle',
  monthly_budget_exceeded: 'settings.alerts.ruleBudgetTitle',
  sync_failure: 'settings.alerts.ruleSyncFailTitle',
  vps_traffic_high: 'settings.alerts.ruleVpsHighTitle',
  spend_velocity_spike: 'settings.alerts.ruleBurnSpikeTitle',
  power_tier_jump: 'settings.alerts.rulePowerTierTitle',
}

function parseDaysText(raw: string): number[] {
  const nums = raw
    .split(/[,，\s]+/)
    .map((s) => Number(s.trim()))
    .filter((n) => Number.isFinite(n) && n >= 0)
    .map((n) => Math.floor(n))
  return Array.from(new Set(nums)).sort((a, b) => b - a)
}

function formatChannelTarget(ch: any): string {
  const cfg = safeJsonParse<Record<string, any>>(ch?.config_json, {})
  if (String(ch?.type || '').toLowerCase() === 'telegram') {
    const chatId = String(cfg.chat_id || '').trim()
    return chatId ? `Chat ${chatId}` : ''
  }
  const rawUrl = String(cfg.url || '').trim()
  if (!rawUrl) return ''
  try {
    return new URL(rawUrl).host
  } catch {
    return ''
  }
}

export const AlertsTab: React.FC<{
  lang: Lang
  accountingCurrency?: string
  onToast?: ToastFn
}> = ({ lang, accountingCurrency = 'CNY', onToast }) => {
  const { t } = createTranslator(lang)
  const [channels, setChannels] = useState<any[]>([])
  const [rules, setRules] = useState<any[]>([])
  const [daysDraft, setDaysDraft] = useState<Record<string, string>>({})
  const [logs, setLogs] = useState<any[]>([])
  const [savingRules, setSavingRules] = useState(false)
  const [evaluating, setEvaluating] = useState(false)
  const [testingId, setTestingId] = useState<string | null>(null)
  const [togglingIds, setTogglingIds] = useState<Record<string, boolean>>({})
  const [expandedErr, setExpandedErr] = useState<string | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<any | null>(null)
  const [deleting, setDeleting] = useState(false)

  // Channel Create/Edit Modal
  const [modalOpen, setModalOpen] = useState(false)
  const [editingChannel, setEditingChannel] = useState<any | null>(null)
  const [chType, setChType] = useState<'telegram' | 'webhook'>('telegram')
  const [chName, setChName] = useState('')
  const [chEnabled, setChEnabled] = useState(true)
  const [tgChatID, setTgChatID] = useState('')
  const [tgToken, setTgToken] = useState('')
  const [whURL, setWhURL] = useState('')
  const [whMethod, setWhMethod] = useState('POST')
  const [whAuthHdrName, setWhAuthHdrName] = useState('')
  const [whAuthHdr, setWhAuthHdr] = useState('')
  const [whHeaders, setWhHeaders] = useState('')
  const [whTemplate, setWhTemplate] = useState('')
  const [savingCh, setSavingCh] = useState(false)

  const notify = (text: string, variant: 'info' | 'success' | 'warning' | 'error' = 'info') => {
    onToast?.(text, variant)
  }

  const loadChannels = async () => {
    try {
      const cRes = await api('/api/v1/notifications/channels')
      setChannels(cRes.items || [])
    } catch (e: any) {
      notify(e.message || t('settings.alerts.loadFailed'), 'error')
    }
  }

  const loadLogs = async () => {
    try {
      const lRes = await api('/api/v1/alerts/logs')
      setLogs(lRes.items || [])
    } catch (e: any) {
      notify(e.message || t('settings.alerts.loadFailed'), 'error')
    }
  }

  const load = async () => {
    try {
      const [cRes, rRes, lRes] = await Promise.all([
        api('/api/v1/notifications/channels'),
        api('/api/v1/alerts/rules'),
        api('/api/v1/alerts/logs'),
      ])
      const loadedRules = rRes.items || []
      setChannels(cRes.items || [])
      setRules(loadedRules)
      setLogs(lRes.items || [])
      const drafts: Record<string, string> = {}
      for (const r of loadedRules) {
        if (r.rule_type === 'expiry_reminder') {
          const parsed = safeJsonParse<any>(r.threshold_json, {})
          drafts[r.rule_type] = Array.isArray(parsed.days) ? parsed.days.join(', ') : '30, 7, 1'
        }
      }
      setDaysDraft(drafts)
    } catch (e: any) {
      notify(e.message || t('settings.alerts.loadFailed'), 'error')
    }
  }

  useEffect(() => {
    load()
  }, [])

  const openCreateModal = () => {
    setEditingChannel(null)
    setChType('telegram')
    setChName('')
    setChEnabled(true)
    setTgToken('')
    setTgChatID('')
    setWhURL('')
    setWhMethod('POST')
    setWhAuthHdrName('')
    setWhAuthHdr('')
    setWhHeaders('')
    setWhTemplate('')
    setModalOpen(true)
  }

  const openEditModal = (ch: any) => {
    const cfg = safeJsonParse<any>(ch.config_json, {})
    setEditingChannel(ch)
    setChType(ch.type === 'webhook' ? 'webhook' : 'telegram')
    setChName(ch.name || '')
    setChEnabled(!!ch.enabled)
    if (ch.type === 'telegram') {
      setTgChatID(cfg.chat_id || '')
      setTgToken('')
      setWhURL('')
      setWhMethod('POST')
      setWhAuthHdrName('')
      setWhAuthHdr('')
      setWhHeaders('')
      setWhTemplate('')
    } else {
      setTgChatID('')
      setTgToken('')
      setWhURL(cfg.url || '')
      setWhMethod(String(cfg.method || 'POST'))
      setWhAuthHdrName(String(cfg.auth_header_name || ''))
      setWhAuthHdr('')
      setWhHeaders(cfg.headers ? JSON.stringify(cfg.headers, null, 2) : '')
      setWhTemplate(cfg.template || '')
    }
    setModalOpen(true)
  }

  const submitChannel = async (e: React.FormEvent) => {
    e.preventDefault()
    let parsedHeaders: Record<string, string> | undefined
    if (chType === 'webhook' && whHeaders.trim()) {
      try {
        const obj = JSON.parse(whHeaders)
        if (!obj || typeof obj !== 'object' || Array.isArray(obj)) {
          throw new Error('not object')
        }
        parsedHeaders = obj
      } catch {
        notify(t('settings.alerts.invalidHeaders'), 'error')
        return
      }
    }

    const secrets: Record<string, string> = {}
    if (chType === 'telegram') {
      if (tgToken.trim()) secrets.bot_token = tgToken.trim()
    } else {
      if (whAuthHdr.trim()) secrets.auth_header_value = whAuthHdr.trim()
    }

    const payload: any =
      chType === 'telegram'
        ? {
            name: chName.trim() || 'Telegram Bot',
            type: 'telegram',
            enabled: chEnabled,
            config: { chat_id: tgChatID.trim() },
            ...(editingChannel && Object.keys(secrets).length === 0 ? {} : { secrets }),
          }
        : {
            name: chName.trim() || 'Webhook',
            type: 'webhook',
            enabled: chEnabled,
            config: {
              url: whURL.trim(),
              method: whMethod.trim() || 'POST',
              ...(whAuthHdrName.trim() ? { auth_header_name: whAuthHdrName.trim() } : {}),
              ...(parsedHeaders ? { headers: parsedHeaders } : {}),
              ...(whTemplate.trim() ? { template: whTemplate.trim() } : {}),
            },
            ...(editingChannel && Object.keys(secrets).length === 0 ? {} : { secrets }),
          }

    setSavingCh(true)
    try {
      if (editingChannel) {
        await api(`/api/v1/notifications/channels/${editingChannel.id}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        })
        notify(t('settings.alerts.chUpdated', { name: payload.name }), 'success')
      } else {
        await api('/api/v1/notifications/channels', {
          method: 'POST',
          body: JSON.stringify(payload),
        })
        notify(t('settings.alerts.chCreated', { name: payload.name }), 'success')
      }
      setModalOpen(false)
      await loadChannels()
    } catch (err: any) {
      notify(err.message || t('settings.alerts.chSaveFailed'), 'error')
    } finally {
      setSavingCh(false)
    }
  }

  const toggleChannelEnabled = async (ch: any, enabled: boolean) => {
    if (togglingIds[ch.id]) return
    const prevEnabled = !!ch.enabled
    setTogglingIds((prev) => ({ ...prev, [ch.id]: true }))
    setChannels((prev) =>
      prev.map((item) => (item.id === ch.id ? { ...item, enabled } : item))
    )
    try {
      const updated = await api(`/api/v1/notifications/channels/${ch.id}`, {
        method: 'PUT',
        body: JSON.stringify({ enabled }),
      })
      if (updated && updated.id) {
        setChannels((prev) =>
          prev.map((item) => (item.id === updated.id ? updated : item))
        )
      }
      notify(
        enabled
          ? t('settings.alerts.chEnabledToast', { name: ch.name })
          : t('settings.alerts.chDisabledToast', { name: ch.name }),
        enabled ? 'success' : 'info'
      )
    } catch (e: any) {
      setChannels((prev) =>
        prev.map((item) => (item.id === ch.id ? { ...item, enabled: prevEnabled } : item))
      )
      notify(e.message || t('settings.alerts.chToggleFailed'), 'error')
    } finally {
      setTogglingIds((prev) => {
        const next = { ...prev }
        delete next[ch.id]
        return next
      })
    }
  }

  const testChannel = async (ch: any) => {
    setTestingId(ch.id)
    try {
      const res = await api(`/api/v1/notifications/channels/${ch.id}/test`, { method: 'POST' })
      if (res.ok) {
        notify(t('settings.alerts.testOkToast', { name: ch.name }), 'success')
      } else {
        notify(
          t('settings.alerts.testFailToast', { name: ch.name, err: res.error }),
          'error'
        )
      }
      await loadChannels()
    } catch (e: any) {
      notify(e.message || t('settings.alerts.testReqFailed'), 'error')
    } finally {
      setTestingId(null)
    }
  }

  const confirmDelete = async () => {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      await api(`/api/v1/notifications/channels/${deleteTarget.id}`, { method: 'DELETE' })
      notify(t('settings.alerts.chDeleted', { name: deleteTarget.name }), 'success')
      setDeleteTarget(null)
      await loadChannels()
    } catch (e: any) {
      notify(e.message || t('settings.alerts.deleteFailed'), 'error')
    } finally {
      setDeleting(false)
    }
  }

  const updateRuleThreshold = (idx: number, patch: Record<string, any>) => {
    setRules((prev) => {
      const next = [...prev]
      const current = safeJsonParse<Record<string, any>>(next[idx].threshold_json, {})
      const merged = { ...current, ...patch }
      next[idx] = { ...next[idx], threshold_json: JSON.stringify(merged) }
      return next
    })
  }

  const saveRules = async () => {
    setSavingRules(true)
    try {
      const normalized = rules.map((r) => {
        if (r.rule_type === 'expiry_reminder' && daysDraft[r.rule_type] !== undefined) {
          const current = safeJsonParse<Record<string, any>>(r.threshold_json, {})
          const days = parseDaysText(daysDraft[r.rule_type])
          return {
            ...r,
            threshold_json: JSON.stringify({ ...current, days: days.length ? days : [30, 7, 1] }),
          }
        }
        if (r.rule_type === 'spend_velocity_spike') {
          const current = safeJsonParse<Record<string, any>>(r.threshold_json, {})
          const rawCur = String(current.currency || 'USD').toUpperCase()
          const mult = Number(current.multiplier)
          const minDaily = Number(current.min_daily_amount)
          return {
            ...r,
            threshold_json: JSON.stringify({
              ...current,
              multiplier: Number.isFinite(mult) && mult >= 1.5 ? mult : 3,
              min_daily_amount: Number.isFinite(minDaily) && minDaily >= 0 ? minDaily : 5,
              currency: rawCur === 'RTB' ? 'USD' : rawCur,
            }),
          }
        }
        if (r.rule_type === 'power_tier_jump') {
          const current = safeJsonParse<Record<string, any>>(r.threshold_json, {})
          const db = Number(current.days_before)
          return {
            ...r,
            threshold_json: JSON.stringify({
              ...current,
              days_before: Number.isFinite(db) && db >= 1 ? Math.floor(db) : 14,
            }),
          }
        }
        return r
      })
      await api('/api/v1/alerts/rules', {
        method: 'PUT',
        body: JSON.stringify({ rules: normalized }),
      })
      setRules(normalized)
      notify(t('settings.alerts.rulesSaved'), 'success')
    } catch (e: any) {
      notify(e.message || t('settings.alerts.rulesSaveFailed'), 'error')
    } finally {
      setSavingRules(false)
    }
  }

  const evalNow = async () => {
    setEvaluating(true)
    try {
      const res = await api('/api/v1/alerts/evaluate', { method: 'POST' })
      notify(
        t('settings.alerts.evalDone', {
          sent: res.sent,
          suffix: res.sent === 0 ? t('settings.alerts.evalNoneSuffix') : '',
        }),
        res.sent > 0 ? 'warning' : 'success'
      )
      await loadLogs()
    } catch (e: any) {
      notify(e.message || t('settings.alerts.evalFailed'), 'error')
    } finally {
      setEvaluating(false)
    }
  }

  const renderThresholdControl = (r: any, idx: number) => {
    const parsed = safeJsonParse<Record<string, any>>(r.threshold_json, {})
    switch (r.rule_type) {
      case 'expiry_reminder':
        return (
          <>
            <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {t('settings.alerts.leadDays')}
            </span>
            <input
              className="input !w-28 !h-8 !min-h-0 !py-0 px-2.5 text-xs tabular-nums text-right"
              value={
                daysDraft[r.rule_type] ??
                (Array.isArray(parsed.days) ? parsed.days.join(', ') : '30, 7, 1')
              }
              placeholder="30, 7, 1"
              onChange={(e) => {
                const raw = e.target.value
                setDaysDraft((d) => ({ ...d, [r.rule_type]: raw }))
                const days = parseDaysText(raw)
                if (days.length > 0) updateRuleThreshold(idx, { days })
              }}
            />
            <span className="w-11 text-left text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {t('settings.alerts.unitDays')}
            </span>
          </>
        )
      case 'cloud_low_balance':
      case 'ai_low_balance': {
        const rawCur = String(parsed.currency || accountingCurrency || 'CNY').toUpperCase()
        const threshCur = rawCur === 'RTB' ? 'CNY' : rawCur
        return (
          <>
            <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {t('settings.alerts.minBal')}
            </span>
            <input
              className="input !w-20 sm:!w-24 !h-8 !min-h-0 !py-0 px-2 sm:px-2.5 text-xs tabular-nums text-right"
              type="number"
              step="any"
              min="0"
              value={parsed.min_balance ?? ''}
              onChange={(e) =>
                updateRuleThreshold(idx, {
                  min_balance: Number(e.target.value),
                  currency: threshCur,
                })
              }
            />
            <FluentSelect
              size="sm"
              className="!w-20 sm:!w-24 shrink-0"
              value={threshCur}
              onChange={(val) =>
                updateRuleThreshold(idx, {
                  min_balance: Number(parsed.min_balance) || 0,
                  currency: val,
                })
              }
              options={getCurrencyOptions(lang, false, threshCur).map((o) => ({
                value: o.value,
                label: o.value,
              }))}
            />
          </>
        )
      }
      case 'monthly_budget_exceeded':
      case 'vps_traffic_high':
        return (
          <>
            <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {t('settings.alerts.limit')}
            </span>
            <input
              className="input !w-28 !h-8 !min-h-0 !py-0 px-2.5 text-xs tabular-nums text-right"
              type="number"
              step="1"
              min="1"
              value={parsed.percent ?? ''}
              onChange={(e) => updateRuleThreshold(idx, { percent: Number(e.target.value) })}
            />
            <span className="w-11 text-left text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              %
            </span>
          </>
        )
      case 'spend_velocity_spike': {
        const rawCur = String(parsed.currency || 'USD').toUpperCase()
        const threshCur = rawCur === 'RTB' ? 'USD' : rawCur
        return (
          <div className="flex flex-wrap sm:flex-nowrap items-center justify-end gap-x-2 gap-y-1.5 w-full sm:w-auto">
            <div className="flex items-center gap-1.5">
              <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
                {t('settings.alerts.multiplier')}
              </span>
              <input
                className="input !w-16 !h-8 !min-h-0 !py-0 px-2 text-xs tabular-nums text-right"
                type="number"
                step="0.5"
                min="1.5"
                value={parsed.multiplier ?? 3}
                onChange={(e) =>
                  updateRuleThreshold(idx, {
                    ...parsed,
                    multiplier: Number(e.target.value),
                    currency: threshCur,
                  })
                }
              />
            </div>
            <div className="flex items-center gap-1.5">
              <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
                {t('settings.alerts.minDaily')}
              </span>
              <input
                className="input !w-16 !h-8 !min-h-0 !py-0 px-2 text-xs tabular-nums text-right"
                type="number"
                step="any"
                min="0"
                value={parsed.min_daily_amount ?? 5}
                onChange={(e) =>
                  updateRuleThreshold(idx, {
                    ...parsed,
                    min_daily_amount: Number(e.target.value),
                    currency: threshCur,
                  })
                }
              />
              <FluentSelect
                size="sm"
                className="!w-20 shrink-0"
                value={threshCur}
                onChange={(val) =>
                  updateRuleThreshold(idx, {
                    ...parsed,
                    currency: val,
                  })
                }
                options={getCurrencyOptions(lang, false, threshCur).map((o) => ({
                  value: o.value,
                  label: o.value,
                }))}
              />
            </div>
          </div>
        )
      }
      case 'power_tier_jump':
        return (
          <>
            <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {t('settings.alerts.daysBefore')}
            </span>
            <input
              className="input !w-28 !h-8 !min-h-0 !py-0 px-2.5 text-xs tabular-nums text-right"
              type="number"
              step="1"
              min="1"
              value={parsed.days_before ?? 14}
              onChange={(e) =>
                updateRuleThreshold(idx, {
                  days_before: Math.max(1, Math.floor(Number(e.target.value) || 1)),
                })
              }
            />
            <span className="w-11 text-left text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {t('settings.alerts.unitDays')}
            </span>
          </>
        )
      case 'sync_failure':
        return (
          <>
            <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {t('settings.alerts.consecutiveFailures')}
            </span>
            <input
              className="input !w-28 !h-8 !min-h-0 !py-0 px-2.5 text-xs tabular-nums text-right"
              type="number"
              step="1"
              min="1"
              value={parsed.consecutive_failures ?? 3}
              onChange={(e) =>
                updateRuleThreshold(idx, {
                  consecutive_failures: Math.max(1, Math.floor(Number(e.target.value) || 1)),
                })
              }
            />
            <span className="w-11 text-left text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {t('settings.alerts.unitTimes')}
            </span>
          </>
        )
      default:
        return (
          <input
            className="input !w-full sm:!w-56 font-mono text-[11px] !h-8 !min-h-0 !py-0"
            value={r.threshold_json}
            onChange={(e) => {
              const next = [...rules]
              next[idx] = { ...r, threshold_json: e.target.value }
              setRules(next)
            }}
          />
        )
    }
  }

  return (
    <div className="space-y-3.5 sm:space-y-4">
      {/* Channels */}
      <SectionCard
        icon={BellRing}
        title={t('settings.alerts.chTitle')}
        action={
          <button
            type="button"
            onClick={openCreateModal}
            className="btn-primary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs shrink-0 whitespace-nowrap"
          >
            <Plus className="w-3.5 h-3.5" /> {t('settings.alerts.addChannel')}
          </button>
        }
      >
        {channels.length === 0 ? (
          <EmptyState
            icon={BellRing}
            title={t('settings.alerts.chEmptyTitle')}
            description={t('settings.alerts.chEmptyDesc')}
            action={
              <button type="button" onClick={openCreateModal} className="btn-primary text-xs">
                <Plus className="w-3.5 h-3.5" /> {t('settings.alerts.addChannel')}
              </button>
            }
          />
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 gap-3.5 items-stretch">
            {channels.map((ch) => {
              const isTelegram = String(ch.type || '').toLowerCase() === 'telegram'
              const isEnabled = !!ch.enabled
              const isErr = ch.last_test_status === 'error'
              const isOk = ch.last_test_status === 'ok'
              const ChannelIcon = isTelegram ? Send : Webhook
              const iconClass = isTelegram
                ? 'bg-sky-500/12 text-sky-600 dark:text-sky-400'
                : 'bg-violet-500/12 text-violet-600 dark:text-violet-400'
              const target = formatChannelTarget(ch)
              const statusDotClass = !isEnabled
                ? 'bg-[var(--text-muted)]/60'
                : isErr
                  ? 'bg-red-500'
                  : isOk
                    ? 'bg-emerald-500'
                    : 'bg-[var(--text-muted)]/70'
              const statusTextClass = !isEnabled
                ? 'text-[var(--text-muted)]'
                : isErr
                  ? 'text-red-600 dark:text-red-400'
                  : isOk
                    ? 'text-emerald-600 dark:text-emerald-400'
                    : 'text-[var(--text-muted)]'
              const statusLabel = !isEnabled
                ? t('settings.alerts.statusPaused')
                : isErr
                  ? t('settings.alerts.testErrorFallback')
                  : isOk
                    ? t('settings.alerts.testOk')
                    : t('settings.alerts.notTested')

              return (
                <div
                  key={ch.id}
                  className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/30 p-3 xl:p-4 h-full flex flex-col gap-2.5 transition-shadow hover:shadow-sm"
                >
                  <div className="flex items-start justify-between gap-2.5">
                    <div
                      className={`flex items-start gap-2.5 min-w-0 transition-opacity ${
                        isEnabled ? '' : 'opacity-65'
                      }`}
                    >
                      <div
                        className={`w-8 h-8 rounded-lg flex items-center justify-center shrink-0 mt-0.5 ${iconClass}`}
                      >
                        <ChannelIcon className="w-4 h-4" />
                      </div>
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 min-w-0">
                          <span className="font-semibold text-sm truncate max-w-full" title={ch.name}>
                            {ch.name}
                          </span>
                          {!isDuplicateProviderBadge(ch.name, isTelegram ? 'Telegram' : 'Webhook') && (
                            <FluentBadge
                              appearance="tint"
                              color={isTelegram ? 'info' : 'violet'}
                              className="text-[10px] shrink-0"
                            >
                              {isTelegram ? 'Telegram' : 'Webhook'}
                            </FluentBadge>
                          )}
                        </div>
                        {(target || ch.last_test_at) && (
                          <div className="flex flex-wrap items-center gap-x-1.5 text-[11px] text-[var(--text-muted)] tabular-nums mt-0.5">
                            {target && <span className="truncate max-w-full">{target}</span>}
                            {ch.last_test_at && (
                              <span>
                                {target ? '· ' : ''}
                                {fmtDateTime(ch.last_test_at)}
                              </span>
                            )}
                          </div>
                        )}
                      </div>
                    </div>
                    <div className="shrink-0 pt-0.5">
                      <FluentToggle
                        id={`ch-en-${ch.id}`}
                        checked={isEnabled}
                        disabled={!!togglingIds[ch.id]}
                        onChange={(checked) => toggleChannelEnabled(ch, checked)}
                      />
                    </div>
                  </div>

                  {ch.last_test_error && expandedErr === ch.id && (
                    <div className="text-[11px] font-mono bg-red-500/10 border border-red-500/20 text-red-600 dark:text-red-300 rounded-lg p-2.5 break-all">
                      {ch.last_test_error}
                    </div>
                  )}

                  <div className="mt-auto pt-2.5 border-t border-[var(--border)]/70 flex flex-nowrap items-center justify-between gap-2 min-w-0">
                    <div className="flex items-center gap-1 min-w-0 flex-1">
                      {isErr && ch.last_test_error ? (
                        <button
                          type="button"
                          onClick={() => setExpandedErr(expandedErr === ch.id ? null : ch.id)}
                          className={`inline-flex items-center gap-1.5 min-w-0 max-w-full text-xs font-medium cursor-pointer hover:underline ${statusTextClass}`}
                          title={t('settings.alerts.viewLastErr')}
                        >
                          <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${statusDotClass}`} />
                          <span className="truncate">{statusLabel}</span>
                          {expandedErr === ch.id ? (
                            <ChevronUp className="w-3 h-3 shrink-0" />
                          ) : (
                            <ChevronDown className="w-3 h-3 shrink-0" />
                          )}
                        </button>
                      ) : (
                        <span
                          className={`inline-flex items-center gap-1.5 min-w-0 max-w-full text-xs font-medium ${statusTextClass}`}
                          title={statusLabel}
                        >
                          <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${statusDotClass}`} />
                          <span className="truncate">{statusLabel}</span>
                        </span>
                      )}
                    </div>

                    <div className="flex items-center gap-1 xl:gap-1.5 shrink-0">
                      <button
                        type="button"
                        onClick={() => testChannel(ch)}
                        disabled={testingId === ch.id}
                        className="btn-secondary !h-7 !min-h-0 !py-0 !px-2 xl:!px-2.5 !gap-1 text-[11px] sm:text-xs whitespace-nowrap"
                      >
                        <Send className={`w-3.5 h-3.5 ${testingId === ch.id ? 'animate-pulse' : ''}`} />
                        <span>
                          {testingId === ch.id ? t('testing') : t('settings.alerts.sendTest')}
                        </span>
                      </button>
                      <button
                        type="button"
                        onClick={() => openEditModal(ch)}
                        className="btn-secondary !h-7 !w-7 !min-h-0 !p-0 justify-center"
                        title={t('edit')}
                        aria-label={t('edit')}
                      >
                        <Pencil className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => setDeleteTarget(ch)}
                        className="btn-secondary !h-7 !w-7 !min-h-0 !p-0 justify-center text-red-600 dark:text-red-400 hover:!bg-red-500/10"
                        title={t('delete')}
                        aria-label={t('delete')}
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
      </SectionCard>

      {/* Rules */}
      <SectionCard
        icon={SlidersHorizontal}
        title={t('settings.alerts.rulesTitle')}
        action={
          <>
            <button
              type="button"
              onClick={evalNow}
              disabled={evaluating}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs shrink-0 whitespace-nowrap"
            >
              <Play className={`w-3.5 h-3.5 ${evaluating ? 'animate-pulse' : ''}`} />
              <span>{evaluating ? t('loading') : t('settings.alerts.evalNow')}</span>
            </button>
            <button
              type="button"
              onClick={saveRules}
              disabled={savingRules}
              className="btn-primary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs shrink-0 whitespace-nowrap"
            >
              {savingRules ? t('loading') : t('save')}
            </button>
          </>
        }
      >
        <div className="space-y-2.5">
          {rules.map((r, idx) => {
            const titleKey = RULE_META_KEYS[r.rule_type]
            const title = titleKey ? t(titleKey) : r.rule_type
            return (
              <div
                key={r.rule_type}
                className="flex flex-wrap items-center justify-between gap-2.5 border border-[var(--border)] rounded-lg px-3 py-2.5 sm:px-4 bg-[var(--surface-2)]/25 hover:bg-[var(--surface-2)]/50 transition-colors"
              >
                <div className="min-w-[140px] flex-1">
                  <FluentToggle
                    id={`rule-${r.rule_type}`}
                    checked={!!r.enabled}
                    onChange={(checked) => {
                      const next = [...rules]
                      next[idx] = { ...r, enabled: checked }
                      setRules(next)
                    }}
                    label={title}
                  />
                </div>
                <div className="w-full sm:w-auto sm:min-w-[240px] flex flex-wrap sm:flex-nowrap items-center justify-between sm:justify-end gap-1.5 sm:gap-2 shrink-0 sm:ml-auto">
                  {renderThresholdControl(r, idx)}
                </div>
              </div>
            )
          })}
        </div>
      </SectionCard>

      {/* Delivery Logs */}
      <SectionCard
        icon={History}
        title={t('settings.alerts.logsTitle')}
        action={
          logs.length > 0 ? (
            <FluentBadge appearance="outline" color="neutral" className="shrink-0">
              {logs.length}
            </FluentBadge>
          ) : undefined
        }
      >
        {logs.length === 0 ? (
          <EmptyState
            icon={History}
            title={t('settings.alerts.logsEmptyTitle')}
            description={t('settings.alerts.logsEmptyDesc')}
          />
        ) : (
          <div className="rounded-lg border border-[var(--border)] divide-y divide-[var(--border)] overflow-hidden">
            {logs.slice(0, 20).map((l) => (
              <div
                key={l.id}
                className="px-3 py-2 sm:px-4 sm:py-2.5 text-xs flex flex-wrap sm:flex-nowrap items-start sm:items-center justify-between gap-2 sm:gap-3 hover:bg-[var(--surface-2)]/30 transition-colors"
              >
                <div className="min-w-[160px] sm:min-w-0 flex-1">
                  <div className="font-medium break-words sm:truncate">{l.title}</div>
                  <div className="text-[11px] text-[var(--text-muted)] break-words sm:truncate mt-0.5">
                    {l.message}
                  </div>
                </div>
                <FluentBadge
                  appearance="tint"
                  color={l.status === 'sent' ? 'success' : 'danger'}
                  className="shrink-0 tabular-nums max-w-full ml-auto sm:ml-0"
                >
                  {l.status === 'sent'
                    ? t('settings.alerts.logSent')
                    : t('settings.alerts.logFailed')}{' '}
                  · {l.dedup_date}
                </FluentBadge>
              </div>
            ))}
          </div>
        )}
      </SectionCard>

      {/* Create / Edit Channel Modal */}
      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={
          editingChannel
            ? `${t('edit')} · ${editingChannel.name}`
            : t('settings.alerts.addChannel')
        }
        maxWidth="max-w-lg"
        footer={
          <div className="flex flex-wrap justify-end gap-2 w-full">
            <button
              type="button"
              onClick={() => setModalOpen(false)}
              className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
            >
              {t('cancel')}
            </button>
            <button
              type="submit"
              form="channel-form"
              disabled={savingCh}
              className="btn-primary !h-9 !min-h-0 !py-0 px-4 text-xs"
            >
              {savingCh ? t('loading') : editingChannel ? t('save') : t('create')}
            </button>
          </div>
        }
      >
        <form id="channel-form" onSubmit={submitChannel} className="space-y-4 text-xs">
          {!editingChannel && (
            <SegmentedControl
              value={chType}
              onChange={setChType}
              items={[
                { value: 'telegram', label: 'Telegram Bot' },
                { value: 'webhook', label: t('settings.alerts.typeWebhook') },
              ]}
            />
          )}

          {editingChannel && (
            <FluentInfoBar
              intent="info"
              title={`${editingChannel.type.toUpperCase()}`}
              message={t('settings.alerts.typeLockedMsg')}
            />
          )}

          <FormField label={t('settings.alerts.chName')}>
            <input
              className="input !h-9 !min-h-0"
              value={chName}
              onChange={(e) => setChName(e.target.value)}
              placeholder={chType === 'telegram' ? 'My Telegram' : 'Feishu / Bark / Custom'}
            />
          </FormField>

          <FluentToggle
            id="modal-ch-enabled"
            checked={chEnabled}
            onChange={setChEnabled}
            label={t('settings.alerts.enableCh')}
          />

          {chType === 'telegram' ? (
            <>
              <FormField label={t('settings.alerts.botToken')}>
                <input
                  className="input !h-9 !min-h-0 font-mono"
                  type="password"
                  required={!editingChannel}
                  placeholder={
                    editingChannel ? t('settings.alerts.keepToken') : '123456:ABC-DEF...'
                  }
                  value={tgToken}
                  onChange={(e) => setTgToken(e.target.value)}
                />
              </FormField>
              <FormField label={t('settings.alerts.chatId')}>
                <input
                  className="input !h-9 !min-h-0 font-mono"
                  required
                  value={tgChatID}
                  onChange={(e) => setTgChatID(e.target.value)}
                />
              </FormField>
            </>
          ) : (
            <>
              <FormField label={t('settings.alerts.whUrl')}>
                <input
                  className="input !h-9 !min-h-0"
                  required
                  value={whURL}
                  onChange={(e) => setWhURL(e.target.value)}
                  placeholder="https://..."
                />
              </FormField>
              <FormField label={t('settings.alerts.whAuth')}>
                <input
                  className="input !h-9 !min-h-0"
                  type="password"
                  value={whAuthHdr}
                  onChange={(e) => setWhAuthHdr(e.target.value)}
                  placeholder={
                    editingChannel ? t('settings.alerts.keepSecret') : 'Bearer ...'
                  }
                />
              </FormField>
              <FormField label={t('settings.alerts.whHeaders')}>
                <textarea
                  className="input font-mono text-[11px]"
                  rows={2}
                  value={whHeaders}
                  onChange={(e) => setWhHeaders(e.target.value)}
                  placeholder='{"X-Custom":"value"}'
                />
              </FormField>
              <FormField label={t('settings.alerts.whTemplate')}>
                <textarea
                  className="input font-mono text-[11px]"
                  rows={2}
                  value={whTemplate}
                  onChange={(e) => setWhTemplate(e.target.value)}
                  placeholder='{"msg_type":"text","content":{"text":"{{.Title}}\n{{.Message}}"}}'
                />
              </FormField>
            </>
          )}
        </form>
      </Modal>

      <ConfirmDialog
        open={!!deleteTarget}
        title={t('settings.alerts.deleteTitle')}
        message={t('settings.alerts.deleteMsg', { name: deleteTarget?.name || '' })}
        confirmLabel={t('settings.alerts.deleteConfirm')}
        cancelLabel={t('cancel')}
        danger
        busy={deleting}
        onConfirm={confirmDelete}
        onCancel={() => setDeleteTarget(null)}
      />
    </div>
  )
}
