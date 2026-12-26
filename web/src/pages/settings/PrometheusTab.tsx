import React, { useState } from 'react'
import { Database } from 'lucide-react'
import { FluentToggle, FluentSelect, FluentInfoBar } from '../../components/FluentUI'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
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
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [promTest, setPromTest] = useState<any>(null)

  const saveProm = async () => {
    try {
      const res = await api('/api/v1/settings/prometheus', {
        method: 'PUT',
        body: JSON.stringify(prom),
      })
      setProm(res)
      notify(zh ? 'Prometheus 配置已保存' : 'Prometheus settings saved', 'success')
    } catch (e: any) {
      notify(
        e.message || (zh ? '保存 Prometheus 配置失败' : 'Failed to save Prometheus settings'),
        'error'
      )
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
          ? zh
            ? `Prometheus 连接正常 (${res.latency_ms}ms)`
            : `Prometheus OK (${res.latency_ms}ms)`
          : res.error || (zh ? '测试失败' : 'Test failed'),
        res.ok ? 'success' : 'error'
      )
    } catch (e: any) {
      setPromTest({ ok: false, error: e.message })
      notify(e.message || (zh ? '测试请求失败' : 'Test failed'), 'error')
    }
  }

  return (
    <SectionCard
      icon={Database}
      title={zh ? '外部只读 Prometheus' : 'External Read-Only Prometheus'}
      subtitle={
        zh
          ? '配置外部只读 Prometheus 连接，供下方电量与流量采集复用。'
          : 'Configure external read-only Prometheus connection for power and traffic collectors below.'
      }
      action={
        <FluentToggle
          id="prom-enabled"
          checked={!!prom.enabled}
          onChange={(checked) => setProm({ ...prom, enabled: checked })}
          label={prom.enabled ? (zh ? '已启用' : 'Enabled') : zh ? '未启用' : 'Disabled'}
        />
      }
      bodyClassName="space-y-5 text-xs"
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <FormField label={zh ? 'Prometheus 地址' : 'Prometheus URL'}>
          <input
            className="input !h-9 !min-h-0"
            placeholder="http://prometheus.monitoring.svc:9090"
            value={prom.url}
            onChange={(e) => setProm({ ...prom, url: e.target.value })}
          />
        </FormField>
        <FormField label={zh ? '鉴权方式' : 'Auth Type'}>
          <FluentSelect
            value={prom.auth_type || 'none'}
            onChange={(val) => setProm({ ...prom, auth_type: val })}
            options={[
              { value: 'none', label: zh ? '无鉴权' : 'None' },
              { value: 'basic', label: zh ? 'Basic 认证' : 'Basic Auth' },
              { value: 'bearer', label: zh ? 'Bearer 令牌' : 'Bearer Token' },
            ]}
          />
        </FormField>
        {prom.auth_type === 'basic' && (
          <>
            <FormField label={zh ? '用户名' : 'Username'}>
              <input
                className="input !h-9 !min-h-0"
                placeholder={zh ? '请输入用户名' : 'Username'}
                value={prom.username}
                onChange={(e) => setProm({ ...prom, username: e.target.value })}
              />
            </FormField>
            <FormField label={zh ? '密码' : 'Password'}>
              <input
                className="input !h-9 !min-h-0"
                type="password"
                placeholder={zh ? '留空保留原密码' : 'Password'}
                value={prom.password}
                onChange={(e) => setProm({ ...prom, password: e.target.value })}
              />
            </FormField>
          </>
        )}
        {prom.auth_type === 'bearer' && (
          <FormField className="sm:col-span-2" label={zh ? 'Bearer 令牌' : 'Bearer Token'}>
            <input
              className="input !h-9 !min-h-0 font-mono"
              type="password"
              placeholder={zh ? '留空保留原令牌' : 'Bearer Token'}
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
              ? zh
                ? `Prometheus 连接正常 (${promTest.latency_ms} ms)`
                : `Prometheus Connected (${promTest.latency_ms} ms)`
              : zh
                ? 'Prometheus 测试失败'
                : 'Prometheus Test Failed'
          }
          message={
            promTest.ok
              ? zh
                ? 'vector(1) 探测成功，可供下方电量与流量采集复用。'
                : 'vector(1) probe succeeded; ready for power and traffic collectors below.'
              : promTest.error
          }
        />
      )}

      <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
        <span className="text-[11px] text-[var(--text-muted)]">
          {zh
            ? '认证凭据采用 AES-256-GCM 加密存储，保存前建议先测试连通性。'
            : 'Credentials are encrypted with AES-256-GCM; test before saving.'}
        </span>
        <div className="flex items-center gap-2 shrink-0">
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
