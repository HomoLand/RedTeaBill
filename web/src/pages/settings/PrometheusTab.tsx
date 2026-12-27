import React, { useState } from 'react'
import { Database } from 'lucide-react'
import { FluentToggle, FluentSelect, FluentInfoBar } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import type { NotifyFn, PrometheusSettings } from './types'

interface PrometheusTabProps {
  lang: Lang
  prom: PrometheusSettings
  setProm: React.Dispatch<React.SetStateAction<PrometheusSettings>>
  notify: NotifyFn
}

export const PrometheusTab: React.FC<PrometheusTabProps> = ({
  lang,
  prom,
  setProm,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [promTest, setPromTest] = useState<any>(null)

  const saveProm = async () => {
    try {
      const res = await api('/api/v1/settings/prometheus', {
        method: 'PUT',
        body: JSON.stringify(prom),
      })
      setProm(res)
      notify(t('settings.prom.saved'), 'success')
    } catch (e: any) {
      notify(e.message || t('settings.prom.saveFailed'), 'error')
    }
  }

  const testProm = async () => {
    setPromTest(null)
    try {
      const res = await api('/api/v1/settings/prometheus/test', {
        method: 'POST',
        body: JSON.stringify(prom),
      })
      setPromTest(res)
      notify(
        res.ok
          ? t('settings.prom.testOkToast', { ms: res.latency_ms })
          : res.error || t('settings.prom.testFailed'),
        res.ok ? 'success' : 'error'
      )
    } catch (e: any) {
      setPromTest({ ok: false, error: e.message })
      notify(e.message || t('settings.prom.testReqFailed'), 'error')
    }
  }

  return (
    <SectionCard
      icon={Database}
      title={t('settings.prom.title')}
      subtitle={t('settings.prom.subtitle')}
      action={
        <FluentToggle
          id="prom-enabled"
          checked={!!prom.enabled}
          onChange={(checked) => setProm({ ...prom, enabled: checked })}
          label={prom.enabled ? t('enabled') : t('settings.prom.disabled')}
        />
      }
      bodyClassName="space-y-5 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <FormField label={t('settings.prom.url')}>
          <input
            className="input !h-9 !min-h-0"
            placeholder="http://prometheus.monitoring.svc:9090"
            value={prom.url}
            onChange={(e) => setProm({ ...prom, url: e.target.value })}
          />
        </FormField>
        <FormField label={t('settings.prom.authType')}>
          <FluentSelect
            value={prom.auth_type || 'none'}
            onChange={(val) => setProm({ ...prom, auth_type: val })}
            options={[
              { value: 'none', label: t('settings.prom.authNone') },
              { value: 'basic', label: t('settings.prom.authBasic') },
              { value: 'bearer', label: t('settings.prom.authBearer') },
            ]}
          />
        </FormField>
        {prom.auth_type === 'basic' && (
          <>
            <FormField label={t('settings.prom.username')}>
              <input
                className="input !h-9 !min-h-0"
                placeholder={t('settings.prom.username')}
                value={prom.username}
                onChange={(e) => setProm({ ...prom, username: e.target.value })}
              />
            </FormField>
            <FormField label={t('settings.prom.password')}>
              <input
                className="input !h-9 !min-h-0"
                type="password"
                placeholder={t('settings.prom.passwordKeep')}
                value={prom.password}
                onChange={(e) => setProm({ ...prom, password: e.target.value })}
              />
            </FormField>
          </>
        )}
        {prom.auth_type === 'bearer' && (
          <FormField className="sm:col-span-2" label={t('settings.prom.bearerToken')}>
            <input
              className="input !h-9 !min-h-0 font-mono"
              type="password"
              placeholder={t('settings.prom.tokenKeep')}
              value={prom.bearer_token}
              onChange={(e) => setProm({ ...prom, bearer_token: e.target.value })}
            />
          </FormField>
        )}
      </div>

      {promTest && (
        <FluentInfoBar
          intent={promTest.ok ? 'success' : 'error'}
          title={
            promTest.ok
              ? t('settings.prom.testOkTitle', { ms: promTest.latency_ms })
              : t('settings.prom.testFailedTitle')
          }
          message={promTest.ok ? t('settings.prom.testOkMsg') : promTest.error}
        />
      )}

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)] min-w-[160px] flex-1">
          {t('settings.prom.footerHint')}
        </span>
        <div className="flex flex-wrap items-center gap-2 shrink-0 ml-auto">
          <button
            type="button"
            onClick={testProm}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            {t('testConn')}
          </button>
          <button
            type="button"
            onClick={saveProm}
            className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs"
          >
            {t('save')}
          </button>
        </div>
      </div>
    </SectionCard>
  )
}
