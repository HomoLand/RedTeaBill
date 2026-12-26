import React, { useEffect, useState } from 'react'
import {
  Plus,
  Send,
  Trash2,
  Pencil,
  CheckCircle2,
  XCircle,
  Play,
  BellRing,
  History,
  SlidersHorizontal,
} from 'lucide-react'
import { api, safeJsonParse } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
import { Modal } from '../../components/Modal'
import {
  FluentToggle,
  FluentBadge,
  FluentInfoBar,
  ConfirmDialog,
  EmptyState,
  type ToastFn,
} from '../../components/FluentUI'
import { SectionCard, SegmentedControl, FormField } from '../../components/PagePrimitives'

const RULE_META: Record<string, { zh: string; en: string; descZh: string; descEn: string }> = {
  expiry_reminder: {
    zh: '订阅 / 域名到期提醒',
    en: 'Subscription / Domain Expiry Reminder',
    descZh: '按提前天数阶梯提醒（逗号分隔，例如 30, 7, 1）',
    descEn: 'Comma-separated lead days (e.g. 30, 7, 1)',
  },
  cloud_low_balance: {
    zh: '云账号余额低于阈值',
    en: 'Cloud Low Balance',
    descZh: '折算为基准币种后，余额低于该值时提醒',
    descEn: 'Alert when balance converted to base currency falls below this value',
  },
  ai_low_balance: {
    zh: '模型厂商余额低于阈值',
    en: 'Model Provider Low Balance',
    descZh: '折算为基准币种后，模型额度低于该值时提醒',
    descEn: 'Alert when balance converted to base currency falls below this value',
  },
  monthly_budget_exceeded: {
    zh: '月度总支出超过预算线',
    en: 'Monthly Budget Exceeded',
    descZh: '占月度预算的百分比阈值 (%)',
    descEn: 'Percent of monthly budget threshold (%)',
  },
  sync_failure: {
    zh: '账单数据源同步失败',
    en: 'Billing source sync failure',
    descZh: '账单/额度数据源连续同步失败达到该次数后提醒',
    descEn: 'Trigger after N consecutive failed billing source syncs',
  },
  vps_traffic_high: {
    zh: 'VPS 月流量超过阈值',
    en: 'VPS Monthly Traffic High',
    descZh: '达到月流量配额的百分比 (%) 时提醒',
    descEn: 'Percent of monthly VPS traffic quota (%)',
  },
}

function parseDaysText(raw: string): number[] {
  const nums = raw
    .split(/[,，\s]+/)
    .map((s) => Number(s.trim()))
    .filter((n) => Number.isFinite(n) && n >= 0)
    .map((n) => Math.floor(n))
  return Array.from(new Set(nums)).sort((a, b) => b - a)
}

export const AlertsTab: React.FC<{ lang: Lang; onToast?: ToastFn }> = ({ lang, onToast }) => {
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [channels, setChannels] = useState<any[]>([])
  const [rules, setRules] = useState<any[]>([])
  const [daysDraft, setDaysDraft] = useState<Record<string, string>>({})
  const [logs, setLogs] = useState<any[]>([])
  const [savingRules, setSavingRules] = useState(false)
  const [evaluating, setEvaluating] = useState(false)
  const [testingId, setTestingId] = useState<string | null>(null)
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
  const [whAuthHdr, setWhAuthHdr] = useState('')
  const [whHeaders, setWhHeaders] = useState('')
  const [whTemplate, setWhTemplate] = useState('')
  const [savingCh, setSavingCh] = useState(false)

  const notify = (text: string, variant: 'info' | 'success' | 'warning' | 'error' = 'info') => {
    onToast?.(text, variant)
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
      notify(e.message || (zh ? '加载告警配置失败' : 'Failed to load alerts'), 'error')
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
      setWhAuthHdr('')
      setWhHeaders('')
      setWhTemplate('')
    } else {
      setTgChatID('')
      setTgToken('')
      setWhURL(cfg.url || '')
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
        notify(
          zh ? '自定义 Headers 必须是合法 JSON 对象' : 'Custom Headers must be a valid JSON object',
          'error'
        )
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
              method: 'POST',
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
        notify(zh ? `已更新通知渠道「${payload.name}」` : `Updated channel "${payload.name}"`, 'success')
      } else {
        await api('/api/v1/notifications/channels', {
          method: 'POST',
          body: JSON.stringify(payload),
        })
        notify(zh ? `已添加通知渠道「${payload.name}」` : `Added channel "${payload.name}"`, 'success')
      }
      setModalOpen(false)
      await load()
    } catch (err: any) {
      notify(err.message || (zh ? '保存渠道失败' : 'Failed to save channel'), 'error')
    } finally {
      setSavingCh(false)
    }
  }

  const toggleChannelEnabled = async (ch: any, enabled: boolean) => {
    try {
      await api(`/api/v1/notifications/channels/${ch.id}`, {
        method: 'PUT',
        body: JSON.stringify({ enabled }),
      })
      notify(
        zh
          ? `「${ch.name}」已${enabled ? '启用' : '暂停推送'}`
          : `${ch.name} ${enabled ? 'enabled' : 'disabled'}`,
        enabled ? 'success' : 'info'
      )
      await load()
    } catch (e: any) {
      notify(e.message || (zh ? '更新状态失败' : 'Failed to update channel'), 'error')
    }
  }

  const testChannel = async (ch: any) => {
    setTestingId(ch.id)
    try {
      const res = await api(`/api/v1/notifications/channels/${ch.id}/test`, { method: 'POST' })
      if (res.ok) {
        notify(zh ? `已向「${ch.name}」发送测试消息` : `Test message sent to ${ch.name}`, 'success')
      } else {
        notify(zh ? `「${ch.name}」发送失败：${res.error}` : `Test failed: ${res.error}`, 'error')
      }
      await load()
    } catch (e: any) {
      notify(e.message || (zh ? '发送测试消息失败' : 'Failed to send test'), 'error')
    } finally {
      setTestingId(null)
    }
  }

  const confirmDelete = async () => {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      await api(`/api/v1/notifications/channels/${deleteTarget.id}`, { method: 'DELETE' })
      notify(zh ? `已删除通知渠道「${deleteTarget.name}」` : `Deleted ${deleteTarget.name}`, 'success')
      setDeleteTarget(null)
      await load()
    } catch (e: any) {
      notify(e.message || (zh ? '删除失败' : 'Delete failed'), 'error')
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
        return r
      })
      await api('/api/v1/alerts/rules', {
        method: 'PUT',
        body: JSON.stringify({ rules: normalized }),
      })
      setRules(normalized)
      notify(zh ? '预警规则已保存（按日去重防轰炸）' : 'Alert rules saved', 'success')
    } catch (e: any) {
      notify(e.message || (zh ? '保存规则失败' : 'Failed to save rules'), 'error')
    } finally {
      setSavingRules(false)
    }
  }

  const evalNow = async () => {
    setEvaluating(true)
    try {
      const res = await api('/api/v1/alerts/evaluate', { method: 'POST' })
      notify(
        zh
          ? `巡检评估完成，本次推送 ${res.sent} 条通知${res.sent === 0 ? '（当前无触发告警）' : ''}`
          : `Evaluated alerts; sent ${res.sent} notification(s)`,
        res.sent > 0 ? 'warning' : 'success'
      )
      await load()
    } catch (e: any) {
      notify(e.message || (zh ? '评估失败' : 'Evaluation failed'), 'error')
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
              {zh ? '提前天数' : 'Days'}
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
              {zh ? '天' : 'days'}
            </span>
          </>
        )
      case 'cloud_low_balance':
      case 'ai_low_balance':
        return (
          <>
            <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {zh ? '最低余额' : 'Min Bal'}
            </span>
            <input
              className="input !w-28 !h-8 !min-h-0 !py-0 px-2.5 text-xs tabular-nums text-right"
              type="number"
              step="1"
              min="0"
              value={parsed.min_balance ?? ''}
              onChange={(e) => updateRuleThreshold(idx, { min_balance: Number(e.target.value) })}
            />
            <span className="w-11 text-left text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {zh ? '基准币' : 'base'}
            </span>
          </>
        )
      case 'monthly_budget_exceeded':
      case 'vps_traffic_high':
        return (
          <>
            <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {zh ? '阈值' : 'Limit'}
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
      case 'sync_failure':
        return (
          <>
            <span className="text-[11px] text-[var(--text-muted)] shrink-0 whitespace-nowrap">
              {zh ? '连续失败' : 'Failures'}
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
              {zh ? '次' : '×'}
            </span>
          </>
        )
      default:
        return (
          <input
            className="input !w-56 font-mono text-[11px] !h-8 !min-h-0 !py-0"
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
    <div className="space-y-5">
      {/* Channels */}
      <SectionCard
        icon={BellRing}
        title={zh ? '通知渠道 (Telegram / Webhook)' : 'Notification Channels'}
        subtitle={
          zh
            ? '密钥加密存储，保存后可随时发送测试消息确认可用。'
            : 'Encrypted credentials with instant test delivery.'
        }
        action={
          <button
            type="button"
            onClick={openCreateModal}
            className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
          >
            <Plus className="w-3.5 h-3.5" /> {zh ? '新增渠道' : 'Add Channel'}
          </button>
        }
      >
        {channels.length === 0 ? (
          <EmptyState
            icon={BellRing}
            title={zh ? '尚未配置任何通知渠道' : 'No notification channels yet'}
            description={
              zh
                ? '添加 Telegram Bot 或飞书 / Bark / 通用 Webhook，到期与用量异常及时提醒。'
                : 'Add a Telegram Bot or Webhook channel to receive alerts.'
            }
            action={
              <button type="button" onClick={openCreateModal} className="btn-primary text-xs">
                <Plus className="w-3.5 h-3.5" /> {zh ? '新增渠道' : 'Add Channel'}
              </button>
            }
          />
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 gap-3.5">
            {channels.map((ch) => {
              const maskedList = Object.entries(ch.masked_secrets || {})
              return (
                <div
                  key={ch.id}
                  className="border border-[var(--border)] rounded-xl p-4 h-full flex flex-col gap-3 bg-[var(--surface-2)]/30"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-semibold text-sm truncate">{ch.name}</span>
                        <FluentBadge
                          appearance="tint"
                          color={ch.type === 'telegram' ? 'info' : 'violet'}
                          className="uppercase text-[10px]"
                        >
                          {ch.type}
                        </FluentBadge>
                      </div>
                      <div className="text-[11px] text-[var(--text-muted)] flex flex-wrap items-center gap-2">
                        {ch.last_test_status === 'ok' && (
                          <FluentBadge appearance="tint" color="success">
                            <span className="inline-flex items-center gap-1">
                              <CheckCircle2 className="w-3 h-3" /> {zh ? '测试通过' : 'OK'}
                            </span>
                          </FluentBadge>
                        )}
                        {ch.last_test_status === 'error' && (
                          <FluentBadge appearance="tint" color="danger">
                            <span className="inline-flex items-center gap-1">
                              <XCircle className="w-3 h-3" /> {ch.last_test_error || 'Error'}
                            </span>
                          </FluentBadge>
                        )}
                        {!ch.last_test_status && (
                          <span>{zh ? '尚未测试' : 'Not tested yet'}</span>
                        )}
                      </div>
                    </div>
                    <FluentToggle
                      id={`ch-en-${ch.id}`}
                      checked={!!ch.enabled}
                      onChange={(checked) => toggleChannelEnabled(ch, checked)}
                    />
                  </div>

                  {maskedList.length > 0 && (
                    <div className="flex flex-wrap gap-1.5">
                      {maskedList.map(([k, v]) => (
                        <span
                          key={k}
                          className="text-[10px] font-mono px-2 py-0.5 rounded bg-[var(--surface-2)] border border-[var(--border)] text-[var(--text-muted)]"
                        >
                          {k}: {String(v)}
                        </span>
                      ))}
                    </div>
                  )}

                  <div className="mt-auto flex items-center justify-end gap-1.5 pt-2.5 border-t border-[var(--border)]">
                    <button
                      type="button"
                      onClick={() => testChannel(ch)}
                      disabled={testingId === ch.id}
                      className="btn-secondary !h-8 !min-h-0 !py-0 !px-2.5 text-xs"
                    >
                      <Send className={`w-3 h-3 ${testingId === ch.id ? 'animate-pulse' : ''}`} />
                      <span>{testingId === ch.id ? t('testing') : zh ? '发送测试' : 'Send Test'}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => openEditModal(ch)}
                      className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center"
                      title={t('edit')}
                    >
                      <Pencil className="w-3.5 h-3.5" />
                    </button>
                    <button
                      type="button"
                      onClick={() => setDeleteTarget(ch)}
                      className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center text-red-500 hover:!bg-red-500/10"
                      title={t('delete')}
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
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
        title={zh ? '预警规则（按日去重防轰炸）' : 'Alert Rules (Daily Dedup)'}
        subtitle={
          zh
            ? '同一规则与同一资产每天最多推送一次，避免重复提醒。'
            : 'Deduplicated per rule & entity per day.'
        }
        action={
          <>
            <button
              type="button"
              onClick={evalNow}
              disabled={evaluating}
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
            >
              <Play className={`w-3 h-3 ${evaluating ? 'animate-pulse' : ''}`} />
              <span>{evaluating ? t('loading') : zh ? '立即评估' : 'Evaluate Now'}</span>
            </button>
            <button
              type="button"
              onClick={saveRules}
              disabled={savingRules}
              className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs"
            >
              {savingRules ? t('loading') : t('save')}
            </button>
          </>
        }
      >
        <div className="space-y-2.5">
          {rules.map((r, idx) => {
            const meta = RULE_META[r.rule_type]
            const title = meta ? (zh ? meta.zh : meta.en) : r.rule_type
            const desc = meta ? (zh ? meta.descZh : meta.descEn) : undefined
            return (
              <div
                key={r.rule_type}
                className="flex flex-wrap items-center justify-between gap-3 border border-[var(--border)] rounded-xl px-4 py-3 bg-[var(--surface-2)]/25 hover:bg-[var(--surface-2)]/50 transition-colors"
              >
                <FluentToggle
                  id={`rule-${r.rule_type}`}
                  checked={!!r.enabled}
                  onChange={(checked) => {
                    const next = [...rules]
                    next[idx] = { ...r, enabled: checked }
                    setRules(next)
                  }}
                  label={title}
                  description={desc}
                />
                <div className="sm:w-64 flex items-center justify-end gap-2 shrink-0 ml-auto">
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
        title={zh ? '最近告警推送记录' : 'Recent Alert History'}
        subtitle={
          zh
            ? '按时间倒序展示最近 20 条告警推送状态。'
            : 'Latest 20 alert delivery logs in reverse chronological order.'
        }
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
            title={zh ? '暂无告警记录' : 'No alert history yet'}
            description={zh ? '暂无告警记录，一切平稳。' : 'All quiet on the alert front.'}
          />
        ) : (
          <div className="rounded-lg border border-[var(--border)] divide-y divide-[var(--border)] overflow-hidden">
            {logs.slice(0, 20).map((l) => (
              <div
                key={l.id}
                className="px-4 py-3 text-xs flex items-center justify-between gap-3 hover:bg-[var(--surface-2)]/30 transition-colors"
              >
                <div className="min-w-0">
                  <div className="font-medium truncate">{l.title}</div>
                  <div className="text-[11px] text-[var(--text-muted)] truncate mt-0.5">
                    {l.message}
                  </div>
                </div>
                <FluentBadge
                  appearance="tint"
                  color={l.status === 'sent' ? 'success' : 'danger'}
                  className="shrink-0 tabular-nums"
                >
                  {zh ? (l.status === 'sent' ? '已发送' : '失败') : l.status} · {l.dedup_date}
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
            : zh
              ? '新增通知渠道'
              : 'Add Notification Channel'
        }
        subtitle={
          editingChannel
            ? zh
              ? '密钥留空将保留原加密值，仅更新填写的字段'
              : 'Leave secret fields blank to keep existing encrypted values'
            : zh
              ? '支持 Telegram Bot 与飞书 / Bark / 自定义 Webhook'
              : 'Supports Telegram Bot and generic webhooks'
        }
        maxWidth="max-w-lg"
        footer={
          <div className="flex justify-end gap-2 w-full">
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
                { value: 'webhook', label: zh ? '通用 Webhook' : 'Generic Webhook' },
              ]}
            />
          )}

          {editingChannel && (
            <FluentInfoBar
              intent="info"
              title={`${editingChannel.type.toUpperCase()}`}
              message={
                zh
                  ? '编辑模式下平台类型不可更改；如需切换类型请新建渠道。'
                  : 'Channel type is locked when editing.'
              }
            />
          )}

          <FormField label={zh ? '渠道名称' : 'Name'}>
            <input
              className="input"
              value={chName}
              onChange={(e) => setChName(e.target.value)}
              placeholder={chType === 'telegram' ? 'My Telegram' : 'Feishu / Bark / Custom'}
            />
          </FormField>

          <FluentToggle
            id="modal-ch-enabled"
            checked={chEnabled}
            onChange={setChEnabled}
            label={zh ? '启用该通知渠道' : 'Enable this channel'}
          />

          {chType === 'telegram' ? (
            <>
              <FormField label={zh ? 'Bot 令牌' : 'Bot Token'}>
                <input
                  className="input font-mono"
                  type="password"
                  required={!editingChannel}
                  placeholder={
                    editingChannel
                      ? zh
                        ? '留空保持原 Token'
                        : 'Leave blank to keep existing'
                      : '123456:ABC-DEF...'
                  }
                  value={tgToken}
                  onChange={(e) => setTgToken(e.target.value)}
                />
              </FormField>
              <FormField label={zh ? '会话 ID (Chat ID)' : 'Chat ID'}>
                <input
                  className="input font-mono"
                  required
                  value={tgChatID}
                  onChange={(e) => setTgChatID(e.target.value)}
                />
              </FormField>
            </>
          ) : (
            <>
              <FormField label={zh ? 'Webhook 地址' : 'Webhook URL'}>
                <input
                  className="input"
                  required
                  value={whURL}
                  onChange={(e) => setWhURL(e.target.value)}
                  placeholder="https://..."
                />
              </FormField>
              <FormField label={zh ? '鉴权请求头（可选）' : 'Authorization Header (Optional)'}>
                <input
                  className="input"
                  type="password"
                  value={whAuthHdr}
                  onChange={(e) => setWhAuthHdr(e.target.value)}
                  placeholder={
                    editingChannel ? (zh ? '留空保持原密钥' : 'Leave blank to keep existing') : 'Bearer ...'
                  }
                />
              </FormField>
              <FormField label={zh ? '自定义 Headers JSON（可选）' : 'Custom Headers JSON (Optional)'}>
                <textarea
                  className="input font-mono text-[11px]"
                  rows={2}
                  value={whHeaders}
                  onChange={(e) => setWhHeaders(e.target.value)}
                  placeholder='{"X-Custom":"value"}'
                />
              </FormField>
              <FormField
                label={
                  zh
                    ? '自定义消息模板（可选，Go text/template）'
                    : 'Body Template (Optional Go text/template)'
                }
              >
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
        title={zh ? '删除通知渠道' : 'Delete Channel'}
        message={
          zh
            ? `确认删除通知渠道「${deleteTarget?.name || ''}」吗？`
            : `Delete notification channel "${deleteTarget?.name || ''}"?`
        }
        confirmLabel={zh ? '确认删除' : 'Delete'}
        cancelLabel={t('cancel')}
        danger
        busy={deleting}
        onConfirm={confirmDelete}
        onCancel={() => setDeleteTarget(null)}
      />
    </div>
  )
}
