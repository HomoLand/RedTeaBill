import React, { useState } from 'react'
import { Sparkles, Link2, Check } from 'lucide-react'
import { FluentToggle, FluentSelect, FluentInfoBar } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, safeJsonParse } from '../../lib/api'
import {
  formatProviderBadge,
  isDuplicateProviderBadge,
  type ProviderMetaInfo,
} from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
import type {
  AISourceOption,
  LLMInsightsScopes,
  LLMSettings,
  NotifyFn,
  TelegramChannelOption,
} from './types'

const DEFAULT_INSIGHTS_SCOPES: LLMInsightsScopes = {
  subscriptions: true,
  vps: true,
  cloud: true,
  ai: true,
  electricity: true,
}

const SCOPE_ITEMS: { key: keyof LLMInsightsScopes; labelKey: string }[] = [
  { key: 'subscriptions', labelKey: 'settings.llm.scopeSubs' },
  { key: 'vps', labelKey: 'settings.llm.scopeVps' },
  { key: 'cloud', labelKey: 'settings.llm.scopeCloud' },
  { key: 'ai', labelKey: 'settings.llm.scopeAi' },
  { key: 'electricity', labelKey: 'settings.llm.scopePower' },
]

function deriveCustomBaseURL(configJSON?: string): string {
  const cfg = safeJsonParse<Record<string, any>>(configJSON, {})
  const endpoint = String(cfg.endpoint_url || '').trim()
  if (!endpoint) return ''
  try {
    const u = new URL(endpoint)
    return `${u.origin}/v1`
  } catch {
    return ''
  }
}

interface LLMTabProps {
  lang: Lang
  llmCfg: LLMSettings
  setLlmCfg: React.Dispatch<React.SetStateAction<LLMSettings>>
  aiSources: AISourceOption[]
  telegramChannels?: TelegramChannelOption[]
  providerMap?: Record<string, ProviderMetaInfo>
  onGoAlerts?: () => void
  onChanged?: () => void
  notify: NotifyFn
}

export const LLMTab: React.FC<LLMTabProps> = ({
  lang,
  llmCfg,
  setLlmCfg,
  aiSources,
  telegramChannels = [],
  providerMap,
  onGoAlerts,
  onChanged,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [llmTest, setLlmTest] = useState<any>(null)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [sendingDigest, setSendingDigest] = useState(false)

  const boundSourceId = (llmCfg.source_id || '').trim()
  const boundSource = boundSourceId
    ? aiSources.find((s) => s.id === boundSourceId)
    : undefined
  const isReusingSource = !!boundSourceId

  const handleSourceChange = (val: string) => {
    setLlmTest(null)
    if (val === 'manual') {
      setLlmCfg({ ...llmCfg, source_id: '', api_key: '' })
      return
    }
    const src = aiSources.find((s) => s.id === val)
    if (!src) return
    const key = String(src.provider || '').toLowerCase()
    const preset = providerMap?.[key]?.capabilities?.llm_preset
    if (preset?.base_url) {
      setLlmCfg({
        ...llmCfg,
        source_id: src.id,
        provider: preset.protocol || 'openai',
        api_key: '',
        base_url: preset.base_url,
        ...(preset.default_model ? { model: preset.default_model } : {}),
        ...(preset.supports_vision !== undefined
          ? { supports_vision: preset.supports_vision }
          : {}),
      })
      return
    }
    const derived = deriveCustomBaseURL(src.config_json)
    setLlmCfg({
      ...llmCfg,
      source_id: src.id,
      provider: preset?.protocol || 'openai',
      api_key: '',
      ...(derived ? { base_url: derived } : {}),
    })
  }

  const scopes: LLMInsightsScopes = {
    ...DEFAULT_INSIGHTS_SCOPES,
    ...(llmCfg.insights_scopes || {}),
  }
  const selectedScopeCount = SCOPE_ITEMS.filter((it) => scopes[it.key]).length

  const toggleScope = (key: keyof LLMInsightsScopes) => {
    setLlmCfg({
      ...llmCfg,
      insights_scopes: {
        ...scopes,
        [key]: !scopes[key],
      },
    })
  }

  const saveLLM = async () => {
    const needsScope =
      !!llmCfg.insights_enabled ||
      !!llmCfg.digest_enabled ||
      llmCfg.qa_enabled !== false
    if (needsScope && selectedScopeCount === 0) {
      notify(t('settings.llm.scopesMinOne'), 'warning')
      return
    }
    setSaving(true)
    try {
      const res = await api('/api/v1/settings/llm', {
        method: 'PUT',
        body: JSON.stringify({
          ...llmCfg,
          stream_enabled: llmCfg.stream_enabled !== false,
          smart_entry_enabled: llmCfg.smart_entry_enabled !== false,
          supports_vision: llmCfg.supports_vision !== false,
          insights_enabled: !!llmCfg.insights_enabled,
          insights_schedule: ['manual', 'daily', 'weekly', 'monthly'].includes(
            String(llmCfg.insights_schedule || '')
          )
            ? llmCfg.insights_schedule
            : 'weekly',
          insights_lang: llmCfg.insights_lang === 'en' ? 'en' : 'zh',
          insights_scopes: scopes,
          digest_enabled: !!llmCfg.digest_enabled,
          digest_schedule: llmCfg.digest_schedule === 'weekly' ? 'weekly' : 'monthly',
          digest_lang: llmCfg.digest_lang === 'en' ? 'en' : 'zh',
          renewal_advice_enabled: llmCfg.renewal_advice_enabled !== false,
          promql_assist_enabled: llmCfg.promql_assist_enabled !== false,
          qa_enabled: llmCfg.qa_enabled !== false,
          alert_attribution_enabled: llmCfg.alert_attribution_enabled !== false,
          telegram_bot_enabled: !!llmCfg.telegram_bot_enabled,
          telegram_channel_id: String(llmCfg.telegram_channel_id || '').trim(),
          telegram_allowed_chat_ids: String(llmCfg.telegram_allowed_chat_ids || '').trim(),
          offer_allowed_domains: String(llmCfg.offer_allowed_domains || '').trim(),
        }),
      })
      setLlmCfg(res)
      notify(t('settings.llm.saved'), 'success')
      onChanged?.()
    } catch (e: any) {
      notify(e.message || t('settings.llm.saveFailed'), 'error')
    } finally {
      setSaving(false)
    }
  }

  const sendDigestNow = async () => {
    if (sendingDigest) return
    setSendingDigest(true)
    try {
      const res = await api<{ ok: boolean; sent: number }>('/api/v1/llm/digest/send', {
        method: 'POST',
        body: '{}',
      })
      if (res.sent > 0) {
        notify(t('settings.llm.digestSentToast', { count: res.sent }), 'success')
      } else {
        notify(t('settings.llm.digestNoDelivery'), 'warning')
      }
    } catch (e: any) {
      notify(e.message || t('settings.llm.digestSendFailed'), 'error')
    } finally {
      setSendingDigest(false)
    }
  }

  const testLLM = async () => {
    setTesting(true)
    setLlmTest(null)
    try {
      const res = await api('/api/v1/settings/llm/test', {
        method: 'POST',
        body: JSON.stringify(llmCfg),
      })
      setLlmTest(res)
      notify(
        res.ok
          ? t('settings.llm.testOkToast', { name: res.sample?.name ?? '' })
          : res.error || t('settings.llm.testFailed'),
        res.ok ? 'success' : 'error'
      )
    } catch (e: any) {
      setLlmTest({ ok: false, error: e.message })
      notify(e.message || t('settings.llm.testFailed'), 'error')
    } finally {
      setTesting(false)
    }
  }

  const sourceSelectOptions = [
    { value: 'manual', label: t('settings.llm.manualOpt') },
    ...aiSources.map((s) => {
      const providerLabel = formatProviderBadge(s.provider, lang, providerMap)
      return {
        value: s.id,
        label: isDuplicateProviderBadge(s.name, providerLabel)
          ? t('settings.llm.reuseOptSimple', { name: s.name })
          : t('settings.llm.reuseOpt', {
              name: s.name,
              provider: providerLabel,
            }),
      }
    }),
  ]

  const maskedKeyHint =
    llmCfg.api_key || boundSource?.masked_secrets?.api_key || '****'
  const boundKey = String(boundSource?.provider || '').toLowerCase()
  const boundMeta = boundKey ? providerMap?.[boundKey] : undefined
  const keyIncompatible = boundMeta
    ? Boolean(boundMeta.capabilities?.llm_preset?.key_incompatible)
    : boundKey === 'openai'
  const openaiMissingStdKey =
    keyIncompatible && !boundSource?.masked_secrets?.api_key
  const hasLLMKey = Boolean(
    String(llmCfg.api_key || '').trim() ||
      (isReusingSource && boundSource?.masked_secrets?.api_key)
  )

  return (
    <SectionCard
      icon={Sparkles}
      title={t('settings.llm.title')}
      action={
        <FluentToggle
          id="llm-enabled"
          checked={!!llmCfg.enabled}
          onChange={(checked) => setLlmCfg({ ...llmCfg, enabled: checked })}
          label={llmCfg.enabled ? t('enabled') : t('settings.llm.disabled')}
        />
      }
      bodyClassName="space-y-4 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 sm:gap-4">
        <FormField
          className="sm:col-span-2"
          label={t('settings.llm.sourceLabel')}
        >
          <FluentSelect
            value={boundSourceId || 'manual'}
            onChange={handleSourceChange}
            options={sourceSelectOptions}
          />
        </FormField>

        <FormField label={t('settings.llm.providerLabel')}>
          <FluentSelect
            disabled={isReusingSource}
            value={llmCfg.provider || 'openai'}
            onChange={(val) =>
              setLlmCfg({
                ...llmCfg,
                provider: val,
                base_url:
                  val === 'gemini'
                    ? 'https://generativelanguage.googleapis.com'
                    : 'https://api.openai.com/v1',
                model: val === 'gemini' ? 'gemini-2.0-flash' : 'gpt-4o-mini',
                supports_vision: true,
              })
            }
            options={[
              { value: 'openai', label: t('settings.llm.providerOpenAI') },
              { value: 'gemini', label: 'Google Gemini REST' },
            ]}
          />
        </FormField>
        <FormField label={t('settings.llm.modelLabel')}>
          <input
            className="input !h-9 !min-h-0"
            value={llmCfg.model}
            onChange={(e) => setLlmCfg({ ...llmCfg, model: e.target.value })}
          />
        </FormField>
        <FormField label={t('settings.llm.baseUrlLabel')}>
          <input
            className="input !h-9 !min-h-0"
            value={llmCfg.base_url}
            onChange={(e) => setLlmCfg({ ...llmCfg, base_url: e.target.value })}
          />
        </FormField>
        {isReusingSource ? (
          <FormField label={t('settings.llm.apiKeyReusedLabel')}>
            <div className="min-h-9 py-1.5 px-3 rounded-md border border-[var(--border)] bg-[var(--surface-2)]/50 flex flex-wrap sm:flex-nowrap items-center justify-between gap-x-2 gap-y-1 text-[11.5px] text-[var(--text-secondary)]">
              <span className="inline-flex items-center gap-1.5 min-w-[140px] sm:min-w-0 flex-1">
                <Link2 className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
                <span className="min-w-0 break-words sm:truncate">
                  {boundSource
                    ? openaiMissingStdKey
                      ? t('settings.llm.openaiMissingShort', { name: boundSource.name })
                      : t('settings.llm.reusingSource', {
                          name: boundSource.name,
                          masked: maskedKeyHint,
                        })
                    : t('settings.llm.linkedSource', {
                        id: boundSourceId,
                        masked: maskedKeyHint,
                      })}
                </span>
              </span>
              <button
                type="button"
                onClick={() => handleSourceChange('manual')}
                className="text-[var(--accent)] hover:underline shrink-0 cursor-pointer whitespace-nowrap ml-auto sm:ml-0"
              >
                {t('settings.llm.useStandalone')}
              </button>
            </div>
          </FormField>
        ) : (
          <FormField label={t('settings.llm.apiKeyLabel')}>
            <input
              className="input !h-9 !min-h-0 font-mono"
              type="password"
              placeholder={t('settings.llm.apiKeyKeep')}
              value={llmCfg.api_key}
              onChange={(e) => setLlmCfg({ ...llmCfg, api_key: e.target.value })}
            />
          </FormField>
        )}
      </div>

      {openaiMissingStdKey && (
        <FluentInfoBar
          intent="warning"
          title={t('settings.llm.openaiWarnTitle')}
          message={t('settings.llm.openaiWarnMsg')}
        />
      )}

      <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 px-3 py-2.5 sm:px-4">
        <FluentToggle
          id="llm-stream-enabled"
          checked={llmCfg.stream_enabled !== false}
          onChange={(checked) =>
            setLlmCfg({ ...llmCfg, stream_enabled: checked })
          }
          label={t('settings.llm.streamLabel')}
        />
      </div>

      <div className="space-y-2">
        <div className="text-[11.5px] font-medium text-[var(--text-secondary)]">
          {t('settings.llm.featuresTitle')}
        </div>
        <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 divide-y divide-[var(--border)]">
          <div className="px-3 py-2.5 sm:px-4 space-y-2">
            <FluentToggle
              id="llm-smart-entry-enabled"
              checked={llmCfg.smart_entry_enabled !== false}
              onChange={(checked) =>
                setLlmCfg({ ...llmCfg, smart_entry_enabled: checked })
              }
              label={t('settings.llm.smartEntryLabel')}
            />
            {llmCfg.smart_entry_enabled !== false && (
              <div className="pt-2 border-t border-[var(--border)]/60 sm:pl-[50px]">
                <FluentToggle
                  id="llm-supports-vision"
                  checked={llmCfg.supports_vision !== false}
                  onChange={(checked) =>
                    setLlmCfg({ ...llmCfg, supports_vision: checked })
                  }
                  label={t('settings.llm.visionLabel')}
                />
              </div>
            )}
          </div>
          <div className="px-3 py-2.5 sm:px-4">
            <FluentToggle
              id="llm-qa-enabled"
              checked={llmCfg.qa_enabled !== false}
              onChange={(checked) =>
                setLlmCfg({ ...llmCfg, qa_enabled: checked })
              }
              label={t('settings.llm.qaLabel')}
            />
          </div>
          <div className="px-3 py-2.5 sm:px-4">
            <FluentToggle
              id="llm-renewal-advice-enabled"
              checked={llmCfg.renewal_advice_enabled !== false}
              onChange={(checked) =>
                setLlmCfg({ ...llmCfg, renewal_advice_enabled: checked })
              }
              label={t('settings.llm.renewalAdviceLabel')}
            />
          </div>
          <div className="px-3 py-2.5 sm:px-4 space-y-2">
            <FluentToggle
              id="llm-insights-enabled"
              checked={!!llmCfg.insights_enabled}
              onChange={(checked) =>
                setLlmCfg({ ...llmCfg, insights_enabled: checked })
              }
              label={t('settings.llm.insightsLabel')}
            />
            {!!llmCfg.insights_enabled && (
              <div className="grid grid-cols-2 sm:flex sm:flex-wrap items-center gap-2 pt-1 sm:pl-[50px]">
                <FluentSelect
                  size="sm"
                  className="w-full sm:!w-32 shrink-0"
                  value={llmCfg.insights_schedule || 'weekly'}
                  onChange={(val) =>
                    setLlmCfg({ ...llmCfg, insights_schedule: val })
                  }
                  options={[
                    { value: 'weekly', label: t('settings.llm.insightsWeekly') },
                    { value: 'monthly', label: t('settings.llm.insightsMonthly') },
                    { value: 'daily', label: t('settings.llm.insightsDaily') },
                    { value: 'manual', label: t('settings.llm.insightsManual') },
                  ]}
                />
                {(llmCfg.insights_schedule || 'weekly') !== 'manual' && (
                  <FluentSelect
                    size="sm"
                    className="w-full sm:!w-28 shrink-0"
                    value={llmCfg.insights_lang === 'en' ? 'en' : 'zh'}
                    onChange={(val) =>
                      setLlmCfg({ ...llmCfg, insights_lang: val })
                    }
                    options={[
                      { value: 'zh', label: t('settings.llm.digestLangZh') },
                      { value: 'en', label: t('settings.llm.digestLangEn') },
                    ]}
                  />
                )}
              </div>
            )}
          </div>
          <div className="px-3 py-2.5 sm:px-4 space-y-2">
            <FluentToggle
              id="llm-digest-enabled"
              checked={!!llmCfg.digest_enabled}
              onChange={(checked) =>
                setLlmCfg({ ...llmCfg, digest_enabled: checked })
              }
              label={t('settings.llm.digestLabel')}
            />
            {!!llmCfg.digest_enabled && (
              <div className="grid grid-cols-2 sm:flex sm:flex-wrap items-center gap-2 pt-1 sm:pl-[50px]">
                <FluentSelect
                  size="sm"
                  className="w-full sm:!w-32 shrink-0"
                  value={llmCfg.digest_schedule === 'weekly' ? 'weekly' : 'monthly'}
                  onChange={(val) =>
                    setLlmCfg({ ...llmCfg, digest_schedule: val })
                  }
                  options={[
                    { value: 'monthly', label: t('settings.llm.digestMonthly') },
                    { value: 'weekly', label: t('settings.llm.digestWeekly') },
                  ]}
                />
                <FluentSelect
                  size="sm"
                  className="w-full sm:!w-28 shrink-0"
                  value={llmCfg.digest_lang === 'en' ? 'en' : 'zh'}
                  onChange={(val) => setLlmCfg({ ...llmCfg, digest_lang: val })}
                  options={[
                    { value: 'zh', label: t('settings.llm.digestLangZh') },
                    { value: 'en', label: t('settings.llm.digestLangEn') },
                  ]}
                />
                <button
                  type="button"
                  onClick={sendDigestNow}
                  disabled={sendingDigest || !llmCfg.enabled || !hasLLMKey}
                  className="btn-secondary col-span-2 sm:col-span-1 justify-center !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0 whitespace-nowrap"
                >
                  {sendingDigest
                    ? t('settings.llm.digestSending')
                    : t('settings.llm.digestSendNow')}
                </button>
              </div>
            )}
          </div>
          <div className="px-3 py-2.5 sm:px-4">
            <FluentToggle
              id="llm-promql-assist-enabled"
              checked={llmCfg.promql_assist_enabled !== false}
              onChange={(checked) =>
                setLlmCfg({ ...llmCfg, promql_assist_enabled: checked })
              }
              label={t('settings.llm.promqlAssistLabel')}
            />
          </div>
          <div className="px-3 py-2.5 sm:px-4">
            <FluentToggle
              id="llm-alert-attr-enabled"
              checked={llmCfg.alert_attribution_enabled !== false}
              onChange={(checked) =>
                setLlmCfg({ ...llmCfg, alert_attribution_enabled: checked })
              }
              label={t('settings.llm.alertAttrLabel')}
            />
          </div>
          <div className="px-3 py-2.5 sm:px-4 space-y-2">
            <FluentToggle
              id="llm-tg-bot-enabled"
              checked={!!llmCfg.telegram_bot_enabled}
              onChange={(checked) =>
                setLlmCfg({ ...llmCfg, telegram_bot_enabled: checked })
              }
              label={t('settings.llm.tgBotLabel')}
            />
            {!!llmCfg.telegram_bot_enabled && (
              <div className="sm:ml-[50px] rounded-lg border border-[var(--border)]/70 bg-[var(--surface)]/50 p-3 space-y-2.5">
                {telegramChannels.length === 0 ? (
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-500/25 bg-amber-500/[0.06] px-3 py-2 text-[11.5px] text-amber-700 dark:text-amber-300">
                    <span>{t('settings.llm.tgBotNoChannel')}</span>
                    {onGoAlerts && (
                      <button
                        type="button"
                        onClick={onGoAlerts}
                        className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] shrink-0"
                      >
                        {t('settings.llm.tgBotGoAlerts')}
                      </button>
                    )}
                  </div>
                ) : (
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <FormField label={t('settings.llm.tgBotChannel')}>
                      <FluentSelect
                        value={llmCfg.telegram_channel_id || 'auto'}
                        onChange={(val) =>
                          setLlmCfg({
                            ...llmCfg,
                            telegram_channel_id: val === 'auto' ? '' : val,
                          })
                        }
                        options={[
                          { value: 'auto', label: t('settings.llm.tgBotChannelAuto') },
                          ...telegramChannels.map((c) => ({
                            value: c.id,
                            label: c.name,
                          })),
                        ]}
                      />
                    </FormField>
                    <FormField label={t('settings.llm.tgBotAllowedChats')}>
                      <input
                        className="input !h-9 !min-h-0 font-mono text-xs"
                        placeholder={t('settings.llm.tgBotAllowedPh')}
                        value={llmCfg.telegram_allowed_chat_ids || ''}
                        onChange={(e) =>
                          setLlmCfg({
                            ...llmCfg,
                            telegram_allowed_chat_ids: e.target.value,
                          })
                        }
                      />
                    </FormField>
                  </div>
                )}
              </div>
            )}
          </div>
        </div>
      </div>

      {(!!llmCfg.insights_enabled ||
        !!llmCfg.digest_enabled ||
        llmCfg.qa_enabled !== false) && (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="text-[11.5px] font-medium text-[var(--text-secondary)]">
                {t('settings.llm.scopesTitle')}
              </span>
              <span className="px-1.5 py-0.5 rounded bg-[var(--surface-2)] text-[10px] font-medium text-[var(--text-muted)] tabular-nums">
                {selectedScopeCount} / {SCOPE_ITEMS.length}
              </span>
            </div>
            <span className="text-[11px] text-[var(--text-muted)]">
              {t('settings.llm.scopesHint')}
            </span>
          </div>
          <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-2.5 sm:p-3 grid grid-cols-2 sm:grid-cols-5 gap-1.5 sm:gap-2">
            {SCOPE_ITEMS.map((item, idx) => {
              const active = !!scopes[item.key]
              const isOddLast = idx === SCOPE_ITEMS.length - 1 && SCOPE_ITEMS.length % 2 === 1
              return (
                <button
                  key={item.key}
                  type="button"
                  aria-pressed={active}
                  onClick={() => toggleScope(item.key)}
                  className={`h-8 inline-flex items-center justify-center gap-1.5 px-2.5 rounded-md text-[11.5px] font-medium border transition-colors cursor-pointer min-w-0 ${
                    isOddLast ? 'col-span-2 sm:col-span-1' : ''
                  } ${
                    active
                      ? 'border-[var(--accent)]/50 bg-[var(--accent-soft)]/35 text-[var(--accent-text)]'
                      : 'border-[var(--border)] bg-[var(--surface)]/60 text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-2)]/70'
                  }`}
                >
                  <span
                    className={`w-3.5 h-3.5 rounded flex items-center justify-center border shrink-0 ${
                      active
                        ? 'border-[var(--accent)] bg-[var(--accent)] text-white'
                        : 'border-[var(--border-strong)]'
                    }`}
                  >
                    {active && <Check className="w-2.5 h-2.5 stroke-[3]" />}
                  </span>
                  <span>{t(item.labelKey)}</span>
                </button>
              )
            })}
          </div>
        </div>
      )}

      {(llmCfg.qa_enabled !== false || !!llmCfg.telegram_bot_enabled) && (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-[11.5px] font-medium text-[var(--text-secondary)]">
              {t('settings.llm.offerDomainsLabel')}
            </span>
            <span className="text-[11px] text-[var(--text-muted)]">
              {t('settings.llm.offerDomainsHint')}
            </span>
          </div>
          <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 p-2.5 sm:p-3">
            <input
              className="input !h-9 !min-h-0 font-mono text-xs"
              placeholder="lowendtalk.com, lowendspirit.com, nodeseek.com, hostloc.com, lowendbox.com"
              value={llmCfg.offer_allowed_domains || ''}
              onChange={(e) =>
                setLlmCfg({ ...llmCfg, offer_allowed_domains: e.target.value })
              }
            />
          </div>
        </div>
      )}

      {llmTest && (
        <FluentInfoBar
          intent={llmTest.ok ? 'success' : 'error'}
          title={
            llmTest.ok
              ? t('settings.llm.testOkTitle')
              : t('settings.llm.testFailTitle')
          }
          message={
            llmTest.ok
              ? `${llmTest.sample?.name} · ${llmTest.sample?.amount} ${llmTest.sample?.currency}`
              : llmTest.error
          }
        />
      )}

      <div className="pt-3.5 border-t border-[var(--border)] flex justify-end gap-2">
        <button
          type="button"
          onClick={testLLM}
          disabled={testing}
          className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs whitespace-nowrap"
        >
          {testing ? t('testing') : t('testConn')}
        </button>
        <button
          type="button"
          onClick={saveLLM}
          disabled={saving}
          className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs whitespace-nowrap"
        >
          {saving ? t('loading') : t('save')}
        </button>
      </div>
    </SectionCard>
  )
}
