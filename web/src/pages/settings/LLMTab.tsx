import React, { useState } from 'react'
import { Sparkles, Link2 } from 'lucide-react'
import { FluentToggle, FluentSelect, FluentInfoBar } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, safeJsonParse } from '../../lib/api'
import { formatProviderBadge, type ProviderMetaInfo } from '../../lib/providers'
import { Lang, createTranslator } from '../../i18n'
import type { AISourceOption, LLMSettings, NotifyFn } from './types'

const FALLBACK_PROVIDER_PRESETS: Record<
  string,
  { base_url: string; default_model: string; supports_vision: boolean }
> = {
  openai: {
    base_url: 'https://api.openai.com/v1',
    default_model: 'gpt-4o-mini',
    supports_vision: true,
  },
  openrouter: {
    base_url: 'https://openrouter.ai/api/v1',
    default_model: 'openai/gpt-4o-mini',
    supports_vision: true,
  },
  deepseek: {
    base_url: 'https://api.deepseek.com/v1',
    default_model: 'deepseek-chat',
    supports_vision: false,
  },
  siliconflow: {
    base_url: 'https://api.siliconflow.cn/v1',
    default_model: 'Qwen/Qwen2.5-VL-72B-Instruct',
    supports_vision: true,
  },
  moonshot: {
    base_url: 'https://api.moonshot.cn/v1',
    default_model: 'moonshot-v1-8k-vision-preview',
    supports_vision: true,
  },
}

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
  providerMap?: Record<string, ProviderMetaInfo>
  notify: NotifyFn
}

export const LLMTab: React.FC<LLMTabProps> = ({
  lang,
  llmCfg,
  setLlmCfg,
  aiSources,
  providerMap,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [llmTest, setLlmTest] = useState<any>(null)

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
    const metaPreset = providerMap?.[key]?.capabilities?.llm_preset
    const fallbackPreset = FALLBACK_PROVIDER_PRESETS[key]
    const preset = metaPreset?.base_url ? metaPreset : fallbackPreset
    if (preset?.base_url) {
      setLlmCfg({
        ...llmCfg,
        source_id: src.id,
        provider: metaPreset?.protocol || 'openai',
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
      provider: metaPreset?.protocol || 'openai',
      api_key: '',
      ...(derived ? { base_url: derived } : {}),
    })
  }

  const saveLLM = async () => {
    try {
      const res = await api('/api/v1/settings/llm', {
        method: 'PUT',
        body: JSON.stringify(llmCfg),
      })
      setLlmCfg(res)
      notify(t('settings.llm.saved'), 'success')
    } catch (e: any) {
      notify(e.message || t('settings.llm.saveFailed'), 'error')
    }
  }

  const testLLM = async () => {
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
    }
  }

  const sourceSelectOptions = [
    { value: 'manual', label: t('settings.llm.manualOpt') },
    ...aiSources.map((s) => ({
      value: s.id,
      label: t('settings.llm.reuseOpt', {
        name: s.name,
        provider: formatProviderBadge(s.provider, lang, providerMap),
      }),
    })),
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

  return (
    <SectionCard
      icon={Sparkles}
      title={t('settings.llm.title')}
      subtitle={t('settings.llm.subtitle')}
      action={
        <FluentToggle
          id="llm-enabled"
          checked={!!llmCfg.enabled}
          onChange={(checked) => setLlmCfg({ ...llmCfg, enabled: checked })}
          label={llmCfg.enabled ? t('enabled') : t('settings.llm.disabled')}
        />
      }
      bodyClassName="space-y-5 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <FormField
          className="sm:col-span-2"
          label={t('settings.llm.sourceLabel')}
          hint={t('settings.llm.sourceHint')}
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
            value={isReusingSource ? 'openai' : llmCfg.provider || 'openai'}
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
            <div className="min-h-9 py-1.5 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/50 flex flex-wrap sm:flex-nowrap items-center justify-between gap-x-2 gap-y-1 text-[11.5px] text-[var(--text-secondary)]">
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

      <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 px-4 py-3">
        <FluentToggle
          id="llm-supports-vision"
          checked={llmCfg.supports_vision !== false}
          onChange={(checked) => setLlmCfg({ ...llmCfg, supports_vision: checked })}
          label={t('settings.llm.visionLabel')}
          description={t('settings.llm.visionDesc')}
        />
      </div>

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

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)] min-w-[160px] flex-1">
          {isReusingSource
            ? t('settings.llm.footerReused')
            : t('settings.llm.footerManual')}
        </span>
        <div className="flex flex-wrap items-center gap-2 shrink-0 ml-auto">
          <button
            type="button"
            onClick={testLLM}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            {t('testConn')}
          </button>
          <button
            type="button"
            onClick={saveLLM}
            className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs"
          >
            {t('save')}
          </button>
        </div>
      </div>
    </SectionCard>
  )
}
