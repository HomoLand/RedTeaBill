import React, { useState } from 'react'
import { Sparkles, Link2 } from 'lucide-react'
import { FluentToggle, FluentSelect, FluentInfoBar } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api, safeJsonParse } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
import type { AISourceOption, LLMSettings, NotifyFn } from './types'

const PROVIDER_PRESETS: Record<
  string,
  { base_url: string; model: string; supports_vision: boolean }
> = {
  openai: {
    base_url: 'https://api.openai.com/v1',
    model: 'gpt-4o-mini',
    supports_vision: true,
  },
  openrouter: {
    base_url: 'https://openrouter.ai/api/v1',
    model: 'openai/gpt-4o-mini',
    supports_vision: true,
  },
  deepseek: {
    base_url: 'https://api.deepseek.com/v1',
    model: 'deepseek-chat',
    supports_vision: false,
  },
  siliconflow: {
    base_url: 'https://api.siliconflow.cn/v1',
    model: 'Qwen/Qwen2.5-VL-72B-Instruct',
    supports_vision: true,
  },
  moonshot: {
    base_url: 'https://api.moonshot.cn/v1',
    model: 'moonshot-v1-8k-vision-preview',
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
  notify: NotifyFn
}

export const LLMTab: React.FC<LLMTabProps> = ({
  lang,
  llmCfg,
  setLlmCfg,
  aiSources,
  notify,
}) => {
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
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
    const preset = PROVIDER_PRESETS[key]
    if (preset) {
      setLlmCfg({
        ...llmCfg,
        source_id: src.id,
        provider: 'openai',
        api_key: '',
        base_url: preset.base_url,
        model: preset.model,
        supports_vision: preset.supports_vision,
      })
      return
    }
    if (key === 'custom_ai') {
      const derived = deriveCustomBaseURL(src.config_json)
      setLlmCfg({
        ...llmCfg,
        source_id: src.id,
        provider: 'openai',
        api_key: '',
        ...(derived ? { base_url: derived } : {}),
      })
      return
    }
    setLlmCfg({
      ...llmCfg,
      source_id: src.id,
      provider: 'openai',
      api_key: '',
    })
  }

  const saveLLM = async () => {
    try {
      const res = await api('/api/v1/settings/llm', {
        method: 'PUT',
        body: JSON.stringify(llmCfg),
      })
      setLlmCfg(res)
      notify(zh ? 'AI 智能录入配置已保存' : 'AI Smart Entry settings saved', 'success')
    } catch (e: any) {
      notify(
        e.message || (zh ? '保存 AI 智能录入配置失败' : 'Failed to save AI Smart Entry settings'),
        'error'
      )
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
          ? zh
            ? `解析测试通过：${res.sample?.name}`
            : `Parse OK: ${res.sample?.name}`
          : res.error || (zh ? '测试失败' : 'Test failed'),
        res.ok ? 'success' : 'error'
      )
    } catch (e: any) {
      setLlmTest({ ok: false, error: e.message })
      notify(e.message || (zh ? '测试失败' : 'Test failed'), 'error')
    }
  }

  const sourceSelectOptions = [
    {
      value: 'manual',
      label: zh ? '手动填写独立配置' : 'Manual standalone credentials',
    },
    ...aiSources.map((s) => ({
      value: s.id,
      label: zh
        ? `复用已接入模型厂商 · ${s.name} (${s.provider})`
        : `Reuse model provider · ${s.name} (${s.provider})`,
    })),
  ]

  const maskedKeyHint =
    llmCfg.api_key || boundSource?.masked_secrets?.api_key || '****'
  const openaiMissingStdKey =
    boundSource?.provider?.toLowerCase() === 'openai' &&
    !boundSource?.masked_secrets?.api_key

  return (
    <SectionCard
      icon={Sparkles}
      title={zh ? 'AI 智能录入' : 'AI Smart Entry'}
      subtitle={
        zh
          ? '支持粘贴账单邮件、聊天记录或上传账单截图，一键抽取金额、周期与续费日。'
          : 'Parse billing emails, notes, or screenshots into structured entries.'
      }
      action={
        <FluentToggle
          id="llm-enabled"
          checked={!!llmCfg.enabled}
          onChange={(checked) => setLlmCfg({ ...llmCfg, enabled: checked })}
          label={llmCfg.enabled ? (zh ? '已启用' : 'Enabled') : zh ? '未启用' : 'Disabled'}
        />
      }
      bodyClassName="space-y-5 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <FormField
          className="sm:col-span-2"
          label={zh ? '密钥与接口来源' : 'Credential & Endpoint Source'}
          hint={
            zh
              ? '可直接复用「数据源接入」中已配置的模型厂商 API Key，避免重复保存密钥（OpenAI 需同时填写可选的标准 api_key）。'
              : 'Optionally reuse an encrypted API key from a connected model provider (OpenAI requires its optional standard api_key).'
          }
        >
          <FluentSelect
            value={boundSourceId || 'manual'}
            onChange={handleSourceChange}
            options={sourceSelectOptions}
          />
        </FormField>

        <FormField label={zh ? '模型服务商' : 'Provider'}>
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
              {
                value: 'openai',
                label: zh
                  ? 'OpenAI / 兼容接口（DeepSeek / OpenRouter / Ollama）'
                  : 'OpenAI / Compatible (DeepSeek / OpenRouter / Ollama)',
              },
              { value: 'gemini', label: 'Google Gemini REST' },
            ]}
          />
        </FormField>
        <FormField label={zh ? '模型名称' : 'Model'}>
          <input
            className="input !h-9 !min-h-0"
            value={llmCfg.model}
            onChange={(e) => setLlmCfg({ ...llmCfg, model: e.target.value })}
          />
        </FormField>
        <FormField label={zh ? '接口地址 (Base URL)' : 'Base URL'}>
          <input
            className="input !h-9 !min-h-0"
            value={llmCfg.base_url}
            onChange={(e) => setLlmCfg({ ...llmCfg, base_url: e.target.value })}
          />
        </FormField>
        {isReusingSource ? (
          <FormField
            label={zh ? 'API 密钥（已复用数据源）' : 'API Key (Reused from source)'}
          >
            <div className="h-9 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/50 flex items-center justify-between gap-2 text-[11.5px] text-[var(--text-secondary)]">
              <span className="inline-flex items-center gap-1.5 min-w-0 truncate">
                <Link2 className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
                <span className="truncate">
                  {boundSource
                    ? openaiMissingStdKey
                      ? zh
                        ? `「${boundSource.name}」缺少标准 api_key`
                        : `"${boundSource.name}" missing api_key`
                      : zh
                        ? `已复用「${boundSource.name}」加密密钥 (${maskedKeyHint})`
                        : `Reusing "${boundSource.name}" (${maskedKeyHint})`
                    : zh
                      ? `已绑定源 ${boundSourceId} (${maskedKeyHint})`
                      : `Linked source ${boundSourceId} (${maskedKeyHint})`}
                </span>
              </span>
              <button
                type="button"
                onClick={() => handleSourceChange('manual')}
                className="text-[var(--accent)] hover:underline shrink-0 cursor-pointer whitespace-nowrap"
              >
                {zh ? '改用独立密钥' : 'Use standalone'}
              </button>
            </div>
          </FormField>
        ) : (
          <FormField
            label={
              zh
                ? 'API 密钥（AES-256-GCM 加密）'
                : 'API Key (AES-256-GCM Encrypted)'
            }
          >
            <input
              className="input !h-9 !min-h-0 font-mono"
              type="password"
              placeholder={zh ? '留空保持原密钥' : 'Leave blank to keep existing'}
              value={llmCfg.api_key}
              onChange={(e) => setLlmCfg({ ...llmCfg, api_key: e.target.value })}
            />
          </FormField>
        )}
      </div>

      {openaiMissingStdKey && (
        <FluentInfoBar
          intent="warning"
          title={
            zh ? '该 OpenAI 数据源尚未配置标准 API Key' : 'OpenAI standard API key missing'
          }
          message={
            zh
              ? '账单统计使用的 Admin Key (sk-admin-...) 无法调用对话接口。请前往「系统设置 → 数据源接入」为该 OpenAI 数据源补充可选的标准 API Key (api_key) 后再复用，或点击上方「改用独立密钥」。'
              : 'The billing admin_api_key cannot call chat completions. Add the optional standard api_key to this OpenAI source in Settings → Data Sources, or switch to standalone credentials.'
          }
        />
      )}

      <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/35 px-4 py-3">
        <FluentToggle
          id="llm-supports-vision"
          checked={llmCfg.supports_vision !== false}
          onChange={(checked) => setLlmCfg({ ...llmCfg, supports_vision: checked })}
          label={zh ? '支持多模态视觉（VLM 截图识别）' : 'Multimodal Vision (VLM Screenshots)'}
          description={
            zh
              ? '开启后可在 AI 智能录入中直接 Ctrl+V 粘贴或上传账单/续费截图（GPT-4o / Gemini / Qwen-VL / Claude 等模型支持；纯文本模型请关闭）。'
              : 'Enable to paste (Ctrl+V) or upload billing/receipt screenshots in AI Smart Entry (supported by GPT-4o / Gemini / Qwen-VL / Claude; disable for text-only models).'
          }
        />
      </div>

      {llmTest && (
        <FluentInfoBar
          intent={llmTest.ok ? 'success' : 'error'}
          title={
            llmTest.ok
              ? zh
                ? '解析测试通过'
                : 'Parse Test OK'
              : zh
                ? '测试失败'
                : 'Test Failed'
          }
          message={
            llmTest.ok
              ? `${llmTest.sample?.name} · ${llmTest.sample?.amount} ${llmTest.sample?.currency}`
              : llmTest.error
          }
        />
      )}

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)]">
          {isReusingSource
            ? zh
              ? '已绑定模型厂商数据源，保存时仅记录引用，不重复存储明文密钥。'
              : 'Reusing a connected model provider stores only a reference ID.'
            : zh
              ? '密钥留空将保留已加密值，支持兼容 OpenAI 接口的本地或云端模型。'
              : 'Leave API key blank to keep the saved key; compatible with OpenAI-style models.'}
        </span>
        <div className="flex items-center gap-2 shrink-0">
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
