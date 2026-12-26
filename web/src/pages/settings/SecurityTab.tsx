import React, { useState } from 'react'
import { Key, Copy, Trash2, Shield, ExternalLink, Wand2, Lock } from 'lucide-react'
import {
  FluentSelect,
  FluentInfoBar,
  FluentBadge,
  ConfirmDialog,
} from '../../components/FluentUI'
import { SectionCard, FormField, SegmentedControl } from '../../components/PagePrimitives'
import { api } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
import type { APITokenItem, AuthSettings, NotifyFn } from './types'

function generateSecureToken(byteLen = 24): string {
  const bytes = new Uint8Array(byteLen)
  crypto.getRandomValues(bytes)
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  return `rtb_${hex}`
}

interface SecurityTabProps {
  lang: Lang
  authCfg: AuthSettings
  setAuthCfg: React.Dispatch<React.SetStateAction<AuthSettings>>
  tokens: APITokenItem[]
  setTokens: React.Dispatch<React.SetStateAction<APITokenItem[]>>
  notify: NotifyFn
}

export const SecurityTab: React.FC<SecurityTabProps> = ({
  lang,
  authCfg,
  setAuthCfg,
  tokens,
  setTokens,
  notify,
}) => {
  const t = (k: string) => translate(lang, k)
  const zh = lang === 'zh'
  const [snippetTab, setSnippetTab] = useState<'scrape' | 'servicemonitor'>('scrape')
  const [newTokName, setNewTokName] = useState('')
  const [issuedToken, setIssuedToken] = useState('')
  const [revokeTarget, setRevokeTarget] = useState<APITokenItem | null>(null)
  const [revoking, setRevoking] = useState(false)
  const [pwForm, setPwForm] = useState({ current_password: '', new_password: '' })

  const copyText = async (text: string, label?: string) => {
    try {
      await navigator.clipboard.writeText(text)
      notify(
        label
          ? zh
            ? `已复制 ${label}`
            : `Copied ${label}`
          : zh
            ? '已复制到剪贴板'
            : 'Copied to clipboard',
        'success'
      )
    } catch {
      notify(
        zh ? '复制失败，请手动选中复制' : 'Copy failed, please copy manually',
        'warning'
      )
    }
  }

  const saveAuth = async () => {
    try {
      const res = await api('/api/v1/settings/auth', {
        method: 'PUT',
        body: JSON.stringify(authCfg),
      })
      setAuthCfg(res)
      notify(zh ? 'SSO 与指标鉴权配置已保存' : 'Security settings saved', 'success')
    } catch (e: any) {
      notify(
        e.message || (zh ? '保存鉴权配置失败' : 'Failed to save security settings'),
        'error'
      )
    }
  }

  const generateMetricsToken = () => {
    const token = generateSecureToken(24)
    setAuthCfg((prev) => ({
      ...prev,
      metrics: { ...prev.metrics, mode: 'bearer', bearer_token: token },
    }))
    notify(
      zh
        ? '已生成随机 /metrics Bearer Token，记得点击保存并复制！'
        : 'Generated random Bearer token — remember to save!',
      'info'
    )
  }

  const createToken = async () => {
    if (!newTokName.trim()) {
      notify(zh ? '请先填写令牌用途备注' : 'Please enter a token name', 'warning')
      return
    }
    try {
      const res = await api('/api/v1/tokens', {
        method: 'POST',
        body: JSON.stringify({ name: newTokName.trim() }),
      })
      setIssuedToken(res.token)
      setNewTokName('')
      const tokRes = await api('/api/v1/tokens')
      setTokens(tokRes.items || [])
      notify(
        zh ? 'API 令牌已签发，明文仅展示这一次' : 'API token created — copy it now',
        'success'
      )
    } catch (e: any) {
      notify(e.message || (zh ? '创建令牌失败' : 'Failed to create token'), 'error')
    }
  }

  const confirmRevokeToken = async () => {
    if (!revokeTarget) return
    setRevoking(true)
    try {
      await api(`/api/v1/tokens/${revokeTarget.id}`, { method: 'DELETE' })
      const tokRes = await api('/api/v1/tokens')
      setTokens(tokRes.items || [])
      notify(
        zh
          ? `已吊销令牌「${revokeTarget.name}」`
          : `Revoked token "${revokeTarget.name}"`,
        'success'
      )
      setRevokeTarget(null)
    } catch (e: any) {
      notify(e.message || (zh ? '吊销失败' : 'Failed to revoke token'), 'error')
    } finally {
      setRevoking(false)
    }
  }

  const changePassword = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      await api('/api/v1/auth/password', {
        method: 'PUT',
        body: JSON.stringify(pwForm),
      })
      setPwForm({ current_password: '', new_password: '' })
      notify(zh ? '本地登录密码已更新' : 'Password updated', 'success')
    } catch (err: any) {
      notify(err.message || (zh ? '密码更新失败' : 'Password update failed'), 'error')
    }
  }

  const isBearerMetrics = authCfg.metrics?.mode === 'bearer'
  const scheme =
    typeof window !== 'undefined' && window.location.protocol === 'https:'
      ? 'https'
      : 'http'
  const hostHint =
    typeof window !== 'undefined' ? window.location.host : 'redteabill.example.com'

  const scrapeConfigYaml = isBearerMetrics
    ? `scrape_configs:
  - job_name: redteabill
    metrics_path: /metrics
    scheme: ${scheme}
    authorization:
      type: Bearer
      credentials: "<YOUR_METRICS_BEARER_TOKEN>"
    static_configs:
      - targets: ["${hostHint}"]`
    : `scrape_configs:
  - job_name: redteabill
    metrics_path: /metrics
    scheme: ${scheme}
    static_configs:
      - targets: ["${hostHint}"]`

  const serviceMonitorYaml = isBearerMetrics
    ? `apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: redteabill
spec:
  selector:
    matchLabels:
      app: redteabill
  endpoints:
    - port: http
      path: /metrics
      interval: 60s
      authorization:
        type: Bearer
        credentials:
          name: redteabill-metrics-secret
          key: token`
    : `apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: redteabill
spec:
  selector:
    matchLabels:
      app: redteabill
  endpoints:
    - port: http
      path: /metrics
      interval: 60s`

  return (
    <div className="space-y-5">
      {/* Card 1: SSO & Metrics */}
      <SectionCard
        icon={Shield}
        title={
          zh
            ? 'SSO 单点登录与 /metrics 指标鉴权'
            : 'SSO (Authentik / Authelia) & Prometheus /metrics'
        }
        subtitle={
          zh
            ? '配置外部身份源接入方式以及 Prometheus 抓取端点的访问鉴权。'
            : 'Configure external SSO login and access protection for /metrics.'
        }
        bodyClassName="space-y-5 text-xs"
      >
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <FormField label={zh ? '单点登录模式' : 'SSO Mode'}>
            <FluentSelect
              value={authCfg.sso?.mode || 'disabled'}
              onChange={(val) =>
                setAuthCfg({ ...authCfg, sso: { ...authCfg.sso, mode: val } })
              }
              options={[
                {
                  value: 'disabled',
                  label: zh ? '仅本地登录' : 'Disabled (Local Login Only)',
                },
                {
                  value: 'header',
                  label: zh
                    ? '反代请求头 (ForwardAuth)'
                    : 'Trusted Proxy Header (ForwardAuth)',
                },
                {
                  value: 'oidc',
                  label: zh
                    ? 'OIDC 单点登录'
                    : 'OIDC (Authentik / Authelia / Keycloak)',
                },
              ]}
            />
          </FormField>
          <FormField label={zh ? '指标鉴权模式' : '/metrics Auth Mode'}>
            <FluentSelect
              value={authCfg.metrics?.mode || 'none'}
              onChange={(val) =>
                setAuthCfg({ ...authCfg, metrics: { ...authCfg.metrics, mode: val } })
              }
              options={[
                {
                  value: 'none',
                  label: zh
                    ? '免鉴权（仅限集群内网）'
                    : 'Unauthenticated (Cluster-Internal)',
                },
                {
                  value: 'bearer',
                  label: zh ? 'Bearer 令牌鉴权' : 'Bearer Token Required',
                },
              ]}
            />
          </FormField>

          {authCfg.sso?.mode === 'header' && (
            <div className="sm:col-span-2 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/40 p-4 grid grid-cols-1 sm:grid-cols-2 gap-4">
              <FormField label={zh ? '用户请求头' : 'User Header'}>
                <input
                  className="input !h-9 !min-h-0"
                  value={authCfg.sso?.header_user || 'Remote-User'}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      sso: { ...authCfg.sso, header_user: e.target.value },
                    })
                  }
                />
              </FormField>
              <FormField label={zh ? '可信代理 CIDR' : 'Trusted Proxy CIDRs'}>
                <input
                  className="input !h-9 !min-h-0 font-mono text-[11px]"
                  value={authCfg.sso?.trusted_proxies || ''}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      sso: { ...authCfg.sso, trusted_proxies: e.target.value },
                    })
                  }
                />
              </FormField>
            </div>
          )}

          {authCfg.sso?.mode === 'oidc' && (
            <div className="sm:col-span-2 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/40 p-4 grid grid-cols-1 sm:grid-cols-2 gap-4">
              <FormField label={zh ? '显示名称' : 'Display Name'}>
                <input
                  className="input !h-9 !min-h-0"
                  value={authCfg.sso?.display_name || ''}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      sso: { ...authCfg.sso, display_name: e.target.value },
                    })
                  }
                />
              </FormField>
              <FormField label={zh ? 'OIDC Issuer 地址' : 'OIDC Issuer URL'}>
                <input
                  className="input !h-9 !min-h-0"
                  value={authCfg.sso?.oidc_issuer || ''}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      sso: { ...authCfg.sso, oidc_issuer: e.target.value },
                    })
                  }
                />
              </FormField>
              <FormField label={zh ? '客户端 ID' : 'Client ID'}>
                <input
                  className="input !h-9 !min-h-0"
                  value={authCfg.sso?.oidc_client_id || ''}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      sso: { ...authCfg.sso, oidc_client_id: e.target.value },
                    })
                  }
                />
              </FormField>
              <FormField label={zh ? '客户端密钥' : 'Client Secret'}>
                <input
                  className="input !h-9 !min-h-0"
                  type="password"
                  placeholder={zh ? '留空保持原密钥' : 'Leave blank to keep existing'}
                  value={authCfg.sso?.oidc_client_secret || ''}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      sso: { ...authCfg.sso, oidc_client_secret: e.target.value },
                    })
                  }
                />
              </FormField>
            </div>
          )}

          {isBearerMetrics && (
            <FormField
              className="sm:col-span-2"
              label={zh ? '指标 Bearer 令牌' : '/metrics Bearer Token'}
            >
              <div className="flex flex-wrap sm:flex-nowrap items-center gap-2">
                <input
                  className="input !h-9 !min-h-0 font-mono text-[11px] flex-1 min-w-0"
                  type="password"
                  placeholder={zh ? '留空保持原密钥' : 'Leave blank to keep existing'}
                  value={authCfg.metrics?.bearer_token || ''}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      metrics: { ...authCfg.metrics, bearer_token: e.target.value },
                    })
                  }
                />
                <button
                  type="button"
                  onClick={generateMetricsToken}
                  className="btn-secondary !h-9 !min-h-0 !py-0 px-3 text-xs whitespace-nowrap shrink-0"
                  title={zh ? '使用加密随机数生成 Token' : 'Generate random token'}
                >
                  <Wand2 className="w-3.5 h-3.5" />
                  <span>{zh ? '生成随机 Token' : 'Generate'}</span>
                </button>
                {authCfg.metrics?.bearer_token &&
                  !String(authCfg.metrics.bearer_token).includes('****') && (
                    <button
                      type="button"
                      onClick={() =>
                        copyText(authCfg.metrics.bearer_token || '', 'Bearer Token')
                      }
                      className="btn-secondary !h-9 !w-9 !min-h-0 !p-0 justify-center shrink-0"
                      title={zh ? '复制 Token' : 'Copy Token'}
                    >
                      <Copy className="w-3.5 h-3.5" />
                    </button>
                  )}
              </div>
            </FormField>
          )}
        </div>

        {/* Single-border YAML code card */}
        <div className="rounded-lg border border-[var(--border)] overflow-hidden bg-[var(--surface-solid)]">
          <div className="px-4 py-2.5 bg-[var(--surface-2)]/60 border-b border-[var(--border)] flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2.5">
              <span className="font-semibold text-xs text-[var(--text)]">
                {zh ? 'Prometheus 抓取配置参考' : 'Prometheus Scrape Snippet'}
              </span>
              <SegmentedControl
                size="sm"
                value={snippetTab}
                onChange={setSnippetTab}
                items={[
                  { value: 'scrape', label: 'scrape_config' },
                  { value: 'servicemonitor', label: 'ServiceMonitor' },
                ]}
              />
            </div>
            <button
              type="button"
              onClick={() =>
                copyText(
                  snippetTab === 'scrape' ? scrapeConfigYaml : serviceMonitorYaml,
                  snippetTab
                )
              }
              className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] shrink-0"
            >
              <Copy className="w-3 h-3" /> {zh ? '复制 YAML' : 'Copy YAML'}
            </button>
          </div>
          <pre className="p-4 text-[11.5px] font-mono overflow-x-auto leading-relaxed text-[var(--text)] m-0 border-0">
            {snippetTab === 'scrape' ? scrapeConfigYaml : serviceMonitorYaml}
          </pre>
        </div>

        <div className="pt-4 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-3">
          <span className="text-[11px] text-[var(--text-muted)]">
            {zh
              ? '修改鉴权或 SSO 设置后点击保存立即生效。'
              : 'Changes to SSO and metrics auth take effect immediately after saving.'}
          </span>
          <button
            type="button"
            onClick={saveAuth}
            className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs shrink-0"
          >
            {t('save')}
          </button>
        </div>
      </SectionCard>

      {/* Card 2: Change Local Password */}
      <form onSubmit={changePassword}>
        <SectionCard
          icon={Lock}
          title={zh ? '修改本地登录密码' : 'Change Local Password'}
          subtitle={
            zh
              ? '更新本地管理员账户密码，建议定期更换并使用强密码。'
              : 'Update the local administrator password; use a strong passphrase.'
          }
          bodyClassName="text-xs"
        >
          <div className="grid grid-cols-1 sm:grid-cols-[1fr_1fr_auto] gap-4 items-end">
            <FormField label={zh ? '当前密码' : 'Current Password'}>
              <input
                className="input !h-9 !min-h-0"
                type="password"
                placeholder={zh ? '请输入当前密码' : 'Current Password'}
                value={pwForm.current_password}
                onChange={(e) =>
                  setPwForm({ ...pwForm, current_password: e.target.value })
                }
              />
            </FormField>
            <FormField label={zh ? '新密码（至少 6 位）' : 'New Password (min 6 chars)'}>
              <input
                className="input !h-9 !min-h-0"
                type="password"
                required
                minLength={6}
                placeholder={zh ? '请输入新密码' : 'New Password'}
                value={pwForm.new_password}
                onChange={(e) =>
                  setPwForm({ ...pwForm, new_password: e.target.value })
                }
              />
            </FormField>
            <button
              type="submit"
              className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs whitespace-nowrap w-full sm:w-auto"
            >
              {zh ? '更新密码' : 'Update Password'}
            </button>
          </div>
        </SectionCard>
      </form>

      {/* Card 3: Personal API Tokens */}
      <SectionCard
        icon={Key}
        title={zh ? '个人 API 令牌' : 'Personal API Tokens'}
        subtitle={
          zh
            ? '用于 CLI 脚本、Grafana 或自动化工具调用 REST API。'
            : 'For CLI scripts, Grafana, or automated REST API integrations.'
        }
        action={
          <>
            <a
              href="/api/docs"
              target="_blank"
              rel="noreferrer"
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
            >
              <ExternalLink className="w-3.5 h-3.5" />{' '}
              {zh ? '在线 API 文档' : 'OpenAPI Docs'}
            </a>
            <a
              href="/metrics"
              target="_blank"
              rel="noreferrer"
              className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
            >
              /metrics
            </a>
          </>
        }
        bodyClassName="space-y-5 text-xs"
      >
        <div className="grid grid-cols-1 sm:grid-cols-[1fr_auto] gap-3 items-end">
          <FormField label={zh ? '新建令牌备注' : 'New Token Name'}>
            <input
              className="input !h-9 !min-h-0"
              placeholder={
                zh
                  ? '令牌用途备注，如 Grafana / CLI'
                  : 'Token name (e.g. Grafana / CLI)'
              }
              value={newTokName}
              onChange={(e) => setNewTokName(e.target.value)}
            />
          </FormField>
          <button
            type="button"
            onClick={createToken}
            className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs whitespace-nowrap w-full sm:w-auto"
          >
            {t('create')}
          </button>
        </div>

        {issuedToken && (
          <FluentInfoBar
            intent="success"
            title={
              zh
                ? '新令牌已生成（仅显示这一次，请及时保存）'
                : 'Token Issued (shown only once)'
            }
            message={<span className="font-mono text-[11px] break-all">{issuedToken}</span>}
            action={
              <button
                type="button"
                onClick={() => copyText(issuedToken, 'API Token')}
                className="btn-secondary !h-8 !min-h-0 !py-0 !px-2.5 shrink-0 text-xs"
              >
                <Copy className="w-3 h-3" /> {zh ? '复制' : 'Copy'}
              </button>
            }
            onDismiss={() => setIssuedToken('')}
          />
        )}

        {tokens.length === 0 ? (
          <div className="rounded-lg border border-dashed border-[var(--border)] px-4 py-3.5 text-center text-xs text-[var(--text-muted)]">
            {zh ? '暂无已签发的个人 API 令牌' : 'No personal API tokens issued yet'}
          </div>
        ) : (
          <div className="rounded-lg border border-[var(--border)] divide-y divide-[var(--border)] overflow-hidden">
            {tokens.map((tok) => (
              <div
                key={tok.id}
                className="px-4 py-3 flex items-center justify-between gap-3"
              >
                <div className="flex flex-wrap items-center gap-2 min-w-0">
                  <span className="font-medium text-[var(--text)]">{tok.name}</span>
                  <span className="font-mono text-[var(--text-muted)]">
                    {tok.token_prefix}...
                  </span>
                  {tok.revoked_at && (
                    <FluentBadge appearance="tint" color="danger">
                      {zh ? '已吊销' : 'revoked'}
                    </FluentBadge>
                  )}
                </div>
                {!tok.revoked_at && (
                  <button
                    type="button"
                    onClick={() => setRevokeTarget(tok)}
                    className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center text-red-500 hover:!bg-red-500/10 shrink-0"
                    title={zh ? '吊销令牌' : 'Revoke token'}
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                )}
              </div>
            ))}
          </div>
        )}
      </SectionCard>

      <ConfirmDialog
        open={!!revokeTarget}
        title={zh ? '吊销 API 令牌' : 'Revoke API Token'}
        message={
          zh
            ? `确认吊销令牌「${revokeTarget?.name || ''}」吗？使用该令牌的脚本或 Grafana 将立即失去访问权限。`
            : `Revoke token "${revokeTarget?.name || ''}"? Any clients using it will immediately lose access.`
        }
        confirmLabel={zh ? '确认吊销' : 'Revoke'}
        cancelLabel={t('cancel')}
        danger
        busy={revoking}
        onConfirm={confirmRevokeToken}
        onCancel={() => setRevokeTarget(null)}
      />
    </div>
  )
}
