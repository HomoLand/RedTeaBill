import React, { useEffect, useState } from 'react'
import {
  ChevronDown,
  ChevronUp,
  Eye,
  EyeOff,
  KeyRound,
  Settings2,
  SlidersHorizontal,
} from 'lucide-react'
import {
  FluentBadge,
  FluentInfoBar,
  FluentSelect,
  FluentToggle,
} from '../../components/FluentUI'
import { FormField } from '../../components/PagePrimitives'

export interface SourceWizardFormProps {
  zh: boolean
  provider: any
  editingSource: any
  name: string
  onNameChange: (val: string) => void
  intervalMin: number
  onIntervalChange: (val: number) => void
  enabled: boolean
  onEnabledChange: (val: boolean) => void
  cfgValues: Record<string, any>
  onCfgChange: (next: Record<string, any>) => void
  secValues: Record<string, string>
  onSecChange: (next: Record<string, string>) => void
  testResult: any
  onSubmit: (e: React.FormEvent) => void
  previewHighlights: string[]
}

function isFieldVisible(f: any, cfgValues: Record<string, any>): boolean {
  if (!f.depends_on) return true
  const pv = cfgValues[f.depends_on]
  if (typeof pv === 'boolean') return pv
  if (typeof pv === 'number') return pv > 0
  const s = String(pv ?? '').trim()
  return Boolean(s) && s !== '0'
}

function classifyField(f: any): 'auth' | 'options' | 'advanced' {
  if (f.section === 'auth' || f.section === 'options' || f.section === 'advanced') {
    return f.section
  }
  return f.type === 'bool' ? 'options' : 'auth'
}

function hasCustomAdvancedValue(
  fields: any[],
  editingSource: any,
  cfgValues: Record<string, any>
): boolean {
  if (!editingSource) return false
  let parsedCfg: Record<string, any> = {}
  try {
    parsedCfg = JSON.parse(editingSource.config_json || '{}')
  } catch {
    parsedCfg = cfgValues
  }
  return fields.some((f) => {
    if (f.secret) {
      return Boolean(editingSource.masked_secrets?.[f.key])
    }
    const val = parsedCfg[f.key] ?? cfgValues[f.key]
    if (val === undefined || val === null) return false
    const str = String(val).trim()
    if (!str) return false
    const def = f.default !== undefined && f.default !== null ? String(f.default).trim() : ''
    return str !== def
  })
}

export const SourceWizardForm: React.FC<SourceWizardFormProps> = ({
  zh,
  provider,
  editingSource,
  name,
  onNameChange,
  intervalMin,
  onIntervalChange,
  enabled,
  onEnabledChange,
  cfgValues,
  onCfgChange,
  secValues,
  onSecChange,
  testResult,
  onSubmit,
  previewHighlights,
}) => {
  const fields: any[] = provider?.fields || []
  const authFields = fields.filter((f) => classifyField(f) === 'auth')
  const optionFields = fields.filter((f) => classifyField(f) === 'options')
  const advancedFields = fields.filter((f) => classifyField(f) === 'advanced')

  const [revealed, setRevealed] = useState<Record<string, boolean>>({})
  const [advancedOpen, setAdvancedOpen] = useState(false)

  useEffect(() => {
    setRevealed({})
    setAdvancedOpen(
      hasCustomAdvancedValue(advancedFields, editingSource, cfgValues)
    )
    // Only reset when switching provider or target source.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [provider?.provider, editingSource?.id])

  const visibleAuthFields = authFields.filter((f) => isFieldVisible(f, cfgValues))
  const visibleOptionFields = optionFields.filter((f) => isFieldVisible(f, cfgValues))
  const boolOptions = visibleOptionFields.filter((f) => f.type === 'bool')
  const inputOptions = visibleOptionFields.filter((f) => f.type !== 'bool')
  const visibleAdvancedFields = advancedFields.filter((f) => isFieldVisible(f, cfgValues))

  const allInputOptionsDependent =
    inputOptions.length > 0 && inputOptions.every((f) => Boolean(f.depends_on))

  const renderField = (f: any, spanFull: boolean) => {
    const label = zh ? f.label_zh : f.label
    const help = zh ? f.help_zh : f.help
    const isRequired = Boolean(f.required) && !editingSource
    const wrapClass = spanFull ? 'sm:col-span-2' : ''

    if (f.type === 'select') {
      const options: any[] = f.options || []
      const current = String(cfgValues[f.key] ?? f.default ?? '')
      if (options.length >= 2 && options.length <= 3) {
        const colsClass = options.length === 2 ? 'grid-cols-2' : 'grid-cols-3'
        return (
          <FormField key={f.key} className={wrapClass} label={label} required={isRequired} hint={help}>
            <div
              role="radiogroup"
              className={`grid ${colsClass} gap-1.5 p-1 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/50`}
            >
              {options.map((o: any) => {
                const val = String(o.value)
                const active = current === val
                return (
                  <button
                    key={val}
                    type="button"
                    role="radio"
                    aria-checked={active}
                    onClick={() => onCfgChange({ ...cfgValues, [f.key]: o.value })}
                    className={`h-7 rounded-md text-xs transition-all cursor-pointer truncate px-2 ${
                      active
                        ? 'bg-[var(--surface-solid)] text-[var(--text)] font-medium shadow-sm border border-[var(--border)]'
                        : 'text-[var(--text-muted)] hover:text-[var(--text)] border border-transparent'
                    }`}
                  >
                    {zh ? o.label_zh : o.label}
                  </button>
                )
              })}
            </div>
          </FormField>
        )
      }
      return (
        <FormField key={f.key} className={wrapClass} label={label} required={isRequired} hint={help}>
          <FluentSelect
            value={current}
            onChange={(val) => onCfgChange({ ...cfgValues, [f.key]: val })}
            options={options.map((o: any) => ({
              value: String(o.value),
              label: zh ? o.label_zh : o.label,
            }))}
          />
        </FormField>
      )
    }

    if (f.type === 'textarea') {
      const val = f.secret ? secValues[f.key] || '' : cfgValues[f.key] ?? ''
      const masked = f.secret ? editingSource?.masked_secrets?.[f.key] : ''
      return (
        <FormField key={f.key} className={wrapClass} label={label} required={isRequired} hint={help}>
          <textarea
            className="input font-mono text-xs"
            rows={4}
            placeholder={
              f.secret && editingSource
                ? masked
                  ? zh
                    ? `已加密保存 (${masked}) · 留空保持不变`
                    : `Saved (${masked}) · leave blank to keep`
                  : zh
                    ? '已加密保存 · 留空保持不变'
                    : 'Saved · leave blank to keep'
                : f.placeholder || ''
            }
            required={isRequired}
            value={val}
            onChange={(e) =>
              f.secret
                ? onSecChange({ ...secValues, [f.key]: e.target.value })
                : onCfgChange({ ...cfgValues, [f.key]: e.target.value })
            }
          />
        </FormField>
      )
    }

    if (f.type === 'password' || (f.secret && f.type !== 'textarea')) {
      const isRevealed = Boolean(revealed[f.key])
      const val = f.secret ? secValues[f.key] || '' : cfgValues[f.key] ?? ''
      const masked = f.secret ? editingSource?.masked_secrets?.[f.key] : ''
      return (
        <FormField key={f.key} className={wrapClass} label={label} required={isRequired} hint={help}>
          <div className="relative">
            <input
              type={isRevealed ? 'text' : 'password'}
              className="input !h-9 !min-h-0 pr-9 font-mono text-xs"
              placeholder={
                editingSource
                  ? masked
                    ? zh
                      ? `已加密保存 (${masked}) · 留空保持不变`
                      : `Saved (${masked}) · leave blank to keep`
                    : zh
                      ? '已加密保存 · 留空保持不变'
                      : 'Saved · leave blank to keep'
                  : f.placeholder || ''
              }
              required={isRequired}
              value={val}
              onChange={(e) =>
                f.secret
                  ? onSecChange({ ...secValues, [f.key]: e.target.value })
                  : onCfgChange({ ...cfgValues, [f.key]: e.target.value })
              }
            />
            <button
              type="button"
              onClick={() => setRevealed((prev) => ({ ...prev, [f.key]: !prev[f.key] }))}
              aria-label={isRevealed ? (zh ? '隐藏密钥' : 'Hide secret') : zh ? '显示密钥' : 'Show secret'}
              className="absolute right-2.5 top-1/2 -translate-y-1/2 text-[var(--text-muted)] hover:text-[var(--text)] transition-colors cursor-pointer p-0.5"
            >
              {isRevealed ? <EyeOff className="w-3.5 h-3.5" /> : <Eye className="w-3.5 h-3.5" />}
            </button>
          </div>
        </FormField>
      )
    }

    if (f.type === 'number') {
      const numVal = cfgValues[f.key] ?? ''
      return (
        <FormField key={f.key} className={wrapClass} label={label} required={isRequired} hint={help}>
          <input
            className="input !h-9 !min-h-0 tabular-nums"
            type="number"
            step="any"
            placeholder={f.placeholder || ''}
            required={isRequired}
            value={numVal}
            onChange={(e) =>
              onCfgChange({
                ...cfgValues,
                [f.key]: e.target.value === '' ? '' : Number(e.target.value),
              })
            }
          />
        </FormField>
      )
    }

    if (f.type === 'bool') {
      const checked = Boolean(cfgValues[f.key])
      return (
        <div
          key={f.key}
          onClick={() => onCfgChange({ ...cfgValues, [f.key]: !checked })}
          className={`rounded-xl border px-3.5 py-2.5 flex items-center justify-between gap-3 transition-colors cursor-pointer select-none ${
            checked
              ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)]/15'
              : 'border-[var(--border)] bg-[var(--surface-2)]/35 hover:bg-[var(--surface-2)]/60'
          }`}
        >
          <div className="min-w-0">
            <div className="text-[12.5px] font-medium text-[var(--text)] leading-snug">
              {label}
            </div>
            {help && (
              <div className="text-[11px] text-[var(--text-muted)] mt-0.5 leading-snug">
                {help}
              </div>
            )}
          </div>
          <div className="shrink-0" onClick={(e) => e.stopPropagation()}>
            <FluentToggle
              id={`f-${f.key}`}
              checked={checked}
              onChange={(next) => onCfgChange({ ...cfgValues, [f.key]: next })}
            />
          </div>
        </div>
      )
    }

    const val = cfgValues[f.key] ?? ''
    return (
      <FormField key={f.key} className={wrapClass} label={label} required={isRequired} hint={help}>
        <input
          className="input !h-9 !min-h-0"
          type="text"
          placeholder={f.placeholder || ''}
          required={isRequired}
          value={val}
          onChange={(e) => onCfgChange({ ...cfgValues, [f.key]: e.target.value })}
        />
      </FormField>
    )
  }

  return (
    <form id="source-wizard-form" onSubmit={onSubmit} className="space-y-4">
      <FluentInfoBar
        intent="info"
        title={provider.display_name}
        message={zh ? provider.description_zh : provider.description}
      />

      {/* Compact 12-col Basic Info Row */}
      <div className="grid grid-cols-1 sm:grid-cols-12 gap-3 items-end">
        <FormField
          className="sm:col-span-6"
          label={zh ? '账号备注名称' : 'Account Name'}
          required
        >
          <input
            className="input !h-9 !min-h-0"
            required
            value={name}
            onChange={(e) => onNameChange(e.target.value)}
          />
        </FormField>

        <FormField
          className="sm:col-span-3"
          label={zh ? '同步周期' : 'Sync Every'}
        >
          <div className="relative">
            <input
              className="input !h-9 !min-h-0 tabular-nums pr-11"
              type="number"
              min="5"
              value={intervalMin}
              onChange={(e) => onIntervalChange(Number(e.target.value))}
            />
            <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-[11px] text-[var(--text-muted)]">
              {zh ? '分钟' : 'min'}
            </span>
          </div>
        </FormField>

        <FormField
          className="sm:col-span-3"
          label={zh ? '定时巡检' : 'Schedule'}
        >
          <div className="h-9 flex items-center justify-between gap-2 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/40">
            <span className="text-xs text-[var(--text-secondary)] truncate">
              {enabled ? (zh ? '已启用' : 'On') : zh ? '已暂停' : 'Off'}
            </span>
            <FluentToggle
              id="wizard-src-enabled"
              checked={enabled}
              onChange={onEnabledChange}
            />
          </div>
        </FormField>
      </div>

      {/* Section 1: Credentials */}
      {visibleAuthFields.length > 0 && (
        <div className="pt-3 border-t border-[var(--border)] space-y-3">
          <div className="flex items-center gap-1.5 text-[11.5px] font-semibold tracking-wide text-[var(--text-secondary)]">
            <KeyRound className="w-3.5 h-3.5 text-[var(--accent)]" />
            <span>{zh ? '认证凭据' : 'Credentials'}</span>
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
            {visibleAuthFields.map((f) =>
              renderField(
                f,
                Boolean(f.full_width) ||
                  f.type === 'textarea' ||
                  visibleAuthFields.length === 1
              )
            )}
          </div>
        </div>
      )}

      {/* Section 2: Sync Options */}
      {visibleOptionFields.length > 0 && (
        <div className="pt-3 border-t border-[var(--border)] space-y-3">
          <div className="flex items-center gap-1.5 text-[11.5px] font-semibold tracking-wide text-[var(--text-secondary)]">
            <SlidersHorizontal className="w-3.5 h-3.5 text-[var(--accent)]" />
            <span>{zh ? '采集与同步选项' : 'Sync Options'}</span>
          </div>

          {boolOptions.length > 0 && (
            <div
              className={`grid grid-cols-1 ${boolOptions.length > 1 ? 'sm:grid-cols-2' : ''} gap-2.5`}
            >
              {boolOptions.map((f) => renderField(f, false))}
            </div>
          )}

          {inputOptions.length > 0 &&
            (allInputOptionsDependent ? (
              <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/30 p-3.5">
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
                  {inputOptions.map((f) =>
                    renderField(
                      f,
                      Boolean(f.full_width) ||
                        f.type === 'textarea' ||
                        inputOptions.length === 1
                    )
                  )}
                </div>
              </div>
            ) : (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
                {inputOptions.map((f) =>
                  renderField(
                    f,
                    Boolean(f.full_width) ||
                      f.type === 'textarea' ||
                      inputOptions.length === 1
                  )
                )}
              </div>
            ))}
        </div>
      )}

      {/* Section 3: Advanced Settings (Collapsible) */}
      {advancedFields.length > 0 && (
        <div className="pt-3 border-t border-[var(--border)] space-y-3">
          <button
            type="button"
            onClick={() => setAdvancedOpen((v) => !v)}
            aria-expanded={advancedOpen}
            className="w-full flex items-center justify-between gap-2 text-left cursor-pointer group"
          >
            <span className="inline-flex items-center gap-1.5 min-w-0">
              <Settings2 className="w-3.5 h-3.5 text-[var(--text-muted)] group-hover:text-[var(--accent)] transition-colors shrink-0" />
              <span className="text-[11.5px] font-semibold tracking-wide text-[var(--text-secondary)]">
                {zh ? '高级设置' : 'Advanced Settings'}
              </span>
              <span className="px-1.5 py-[1px] rounded-full text-[10px] font-semibold tabular-nums bg-[var(--surface-2)] text-[var(--text-muted)] border border-[var(--border)]">
                {advancedFields.length}
              </span>
              <span className="text-[11px] text-[var(--text-muted)] truncate hidden sm:inline">
                · {zh ? '默认配置已适配常规场景' : 'Defaults work for most accounts'}
              </span>
            </span>
            {advancedOpen ? (
              <ChevronUp className="w-3.5 h-3.5 text-[var(--text-muted)] shrink-0" />
            ) : (
              <ChevronDown className="w-3.5 h-3.5 text-[var(--text-muted)] shrink-0" />
            )}
          </button>

          {advancedOpen && visibleAdvancedFields.length > 0 && (
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5 pt-1">
              {visibleAdvancedFields.map((f) =>
                renderField(
                  f,
                  Boolean(f.full_width) ||
                    f.type === 'textarea' ||
                    visibleAdvancedFields.length === 1
                )
              )}
            </div>
          )}
        </div>
      )}

      {/* Test Result Banner */}
      {testResult && (
        <FluentInfoBar
          intent={testResult.ok ? 'success' : 'error'}
          title={
            testResult.ok
              ? zh
                ? `连接验证通过${testResult.latency_ms !== undefined ? ` · ${testResult.latency_ms} ms` : ''}`
                : `Connection OK${testResult.latency_ms !== undefined ? ` · ${testResult.latency_ms} ms` : ''}`
              : zh
                ? '连接验证失败'
                : 'Connection Failed'
          }
          message={
            testResult.ok ? (
              <div className="space-y-1.5 break-all">
                <div>
                  {testResult.summary ||
                    (zh ? '凭据与 API 响应正常，可以保存启用' : 'Credentials verified')}
                </div>
                {previewHighlights.length > 0 && (
                  <div className="flex flex-wrap gap-1">
                    {previewHighlights.map((h, idx) => (
                      <FluentBadge key={idx} appearance="tint" color="info">
                        {h}
                      </FluentBadge>
                    ))}
                  </div>
                )}
              </div>
            ) : (
              <span className="break-all">{testResult.error}</span>
            )
          }
          action={
            testResult.latency_ms !== undefined ? (
              <FluentBadge
                appearance="tint"
                color={testResult.ok ? 'success' : 'danger'}
                className="font-mono"
              >
                {testResult.latency_ms} ms
              </FluentBadge>
            ) : undefined
          }
        />
      )}
    </form>
  )
}
