import React, { useState } from 'react'
import { Key, Copy, Trash2, Shield, ExternalLink, Wand2, Lock } from 'lucide-react'
import {
  FluentSelect,
  FluentInfoBar,
  FluentBadge,
  FluentToggle,
  ConfirmDialog,
} from '../../components/FluentUI'
import { SectionCard, FormField, SegmentedControl } from '../../components/PagePrimitives'
import { UsersCard } from './UsersCard'
import { api } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import type { APITokenItem, AuthSettings, NotifyFn, UserItem } from './types'

function generateSecureToken(byteLen = 24): string {
  const bytes = new Uint8Array(byteLen)
  crypto.getRandomValues(bytes)
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  return `rtb_${hex}`
}

interface SecurityTabProps {
  lang: Lang
  isAdmin: boolean
  authProvider?: string
  hasPassword?: boolean
  currentUserId: string
  users: UserItem[]
  setUsers: React.Dispatch<React.SetStateAction<UserItem[]>>
  authCfg: AuthSettings
  setAuthCfg: React.Dispatch<React.SetStateAction<AuthSettings>>
  tokens: APITokenItem[]
  setTokens: React.Dispatch<React.SetStateAction<APITokenItem[]>>
  onPasswordUpdated?: () => void
  notify: NotifyFn
}

export const SecurityTab: React.FC<SecurityTabProps> = ({
  lang,
  isAdmin,
  authProvider,
  hasPassword = true,
  currentUserId,
  users,
  setUsers,
  authCfg,
  setAuthCfg,
  tokens,
  setTokens,
  onPasswordUpdated,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const isLocalUser = !authProvider || authProvider.toLowerCase() === 'local'
  const [snippetTab, setSnippetTab] = useState<'scrape' | 'servicemonitor'>('scrape')
  const [userSnippetTab, setUserSnippetTab] = useState<'scrape' | 'servicemonitor' | 'curl'>('scrape')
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
          ? t('settings.security.copiedLabel', { label })
          : t('settings.security.copied'),
        'success'
      )
    } catch {
      notify(t('settings.security.copyFailed'), 'warning')
    }
  }

  const saveAuth = async () => {
    try {
      const res = await api('/api/v1/settings/auth', {
        method: 'PUT',
        body: JSON.stringify(authCfg),
      })
      setAuthCfg(res)
      notify(t('settings.security.authSaved'), 'success')
    } catch (e: any) {
      notify(e.message || t('settings.security.authSaveFailed'), 'error')
    }
  }

  const generateMetricsToken = () => {
    const token = generateSecureToken(24)
    setAuthCfg((prev) => ({
      ...prev,
      metrics: { ...prev.metrics, mode: 'bearer', bearer_token: token },
    }))
    notify(t('settings.security.tokenGenerated'), 'info')
  }

  const createToken = async () => {
    if (!newTokName.trim()) {
      notify(t('settings.security.tokenNameReq'), 'warning')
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
      notify(t('settings.security.tokenIssuedToast'), 'success')
    } catch (e: any) {
      notify(e.message || t('settings.security.tokenCreateFailed'), 'error')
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
        t('settings.security.tokenRevokedToast', { name: revokeTarget.name }),
        'success'
      )
      setRevokeTarget(null)
    } catch (e: any) {
      notify(e.message || t('settings.security.tokenRevokeFailed'), 'error')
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
      notify(t('settings.security.pwUpdated'), 'success')
      onPasswordUpdated?.()
    } catch (err: any) {
      notify(err.message || t('settings.security.pwUpdateFailed'), 'error')
    }
  }

  const isBearerMetrics = authCfg.metrics?.mode === 'bearer'
  const scheme =
    typeof window !== 'undefined' && window.location.protocol === 'https:'
      ? 'https'
      : 'http'
  const hostHint =
    typeof window !== 'undefined' ? window.location.host : 'redteabill.example.com'
  const autoCallbackUrl =
    typeof window !== 'undefined'
      ? `${window.location.origin}/api/v1/auth/oidc/callback`
      : 'https://redteabill.example.com/api/v1/auth/oidc/callback'
  const effectiveCallbackUrl =
    (authCfg.sso?.oidc_redirect_url || '').trim() || autoCallbackUrl

  const scrapeConfigYaml = isBearerMetrics
    ? `scrape_configs:
  - job_name: redteabill-system
    metrics_path: /metrics
    scheme: ${scheme}
    authorization:
      type: Bearer
      credentials: "<YOUR_METRICS_BEARER_TOKEN>"
    static_configs:
      - targets: ["${hostHint}"]`
    : `scrape_configs:
  - job_name: redteabill-system
    metrics_path: /metrics
    scheme: ${scheme}
    static_configs:
      - targets: ["${hostHint}"]`

  const serviceMonitorYaml = isBearerMetrics
    ? `apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: redteabill-system
  namespace: redteabill
spec:
  selector:
    matchLabels:
      app.kubernetes.io/name: redteabill
  endpoints:
    - port: http
      path: /metrics
      interval: 60s
      authorization:
        type: Bearer
        credentials:
          name: redteabill-secret
          key: METRICS_BEARER_TOKEN`
    : `apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: redteabill-system
  namespace: redteabill
spec:
  selector:
    matchLabels:
      app.kubernetes.io/name: redteabill
  endpoints:
    - port: http
      path: /metrics
      interval: 60s`

  const userScrapeConfigYaml = `scrape_configs:
  - job_name: redteabill-user
    metrics_path: /api/v1/metrics
    scheme: ${scheme}
    authorization:
      type: Bearer
      credentials: "<YOUR_PERSONAL_API_TOKEN>"
    static_configs:
      - targets: ["${hostHint}"]`

  const userMetricsUrl =
    typeof window !== 'undefined'
      ? `${window.location.origin}/api/v1/metrics`
      : 'https://redteabill.example.com/api/v1/metrics'

  const mcpUrl =
    typeof window !== 'undefined'
      ? `${window.location.origin}/api/v1/mcp`
      : 'https://redteabill.example.com/api/v1/mcp'

  const mcpConfigJson = JSON.stringify(
    {
      mcpServers: {
        redteabill: {
          url: mcpUrl,
          headers: {
            Authorization: 'Bearer <YOUR_PERSONAL_API_TOKEN>',
          },
        },
      },
    },
    null,
    2
  )

  const userCurlSnippet = `curl -H "Authorization: Bearer <YOUR_PERSONAL_API_TOKEN>" \\
  "${userMetricsUrl}"`

  const userServiceMonitorYaml = `apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: redteabill-user-metrics
  namespace: redteabill
spec:
  selector:
    matchLabels:
      app.kubernetes.io/name: redteabill
  endpoints:
    - port: http
      path: /api/v1/metrics
      interval: 60s
      authorization:
        type: Bearer
        credentials:
          name: redteabill-user-token
          key: token`

  return (
    <div className="space-y-3.5 sm:space-y-4">
      {isAdmin && (
        <UsersCard
          lang={lang}
          currentUserId={currentUserId}
          users={users}
          setUsers={setUsers}
          notify={notify}
        />
      )}

      {/* Card 2: SSO & Metrics (Admin only) */}
      {isAdmin && (
      <SectionCard
        icon={Shield}
        title={t('settings.security.title')}
        action={
          <a
            href="/metrics"
            target="_blank"
            rel="noreferrer"
            title={
              isBearerMetrics
                ? t('settings.security.metricsBearerLinkTitle')
                : undefined
            }
            className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs"
          >
            <ExternalLink className="w-3.5 h-3.5" /> /metrics
          </a>
        }
        bodyClassName="space-y-5 text-xs"
      >
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <FormField label={t('settings.security.ssoMode')}>
            <FluentSelect
              value={authCfg.sso?.mode || 'disabled'}
              onChange={(val) =>
                setAuthCfg({ ...authCfg, sso: { ...authCfg.sso, mode: val } })
              }
              options={[
                { value: 'disabled', label: t('settings.security.ssoDisabled') },
                { value: 'header', label: t('settings.security.ssoHeader') },
                { value: 'oidc', label: t('settings.security.ssoOidc') },
              ]}
            />
          </FormField>
          <FormField label={t('settings.security.metricsMode')}>
            <FluentSelect
              value={authCfg.metrics?.mode || 'none'}
              onChange={(val) =>
                setAuthCfg({ ...authCfg, metrics: { ...authCfg.metrics, mode: val } })
              }
              options={[
                { value: 'none', label: t('settings.security.metricsNone') },
                { value: 'bearer', label: t('settings.security.metricsBearer') },
              ]}
            />
          </FormField>

          {authCfg.sso?.mode === 'header' && (
            <div className="sm:col-span-2 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/40 p-3 sm:p-4 grid grid-cols-1 sm:grid-cols-2 gap-4">
              <FormField label={t('settings.security.headerUser')}>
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
              <FormField label={t('settings.security.headerEmail')}>
                <input
                  className="input !h-9 !min-h-0"
                  placeholder="Remote-Email"
                  value={authCfg.sso?.header_email || ''}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      sso: { ...authCfg.sso, header_email: e.target.value },
                    })
                  }
                />
              </FormField>
              <FormField className="sm:col-span-2" label={t('settings.security.trustedProxies')}>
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
            <div className="sm:col-span-2 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/40 p-3 sm:p-4 grid grid-cols-1 sm:grid-cols-2 gap-4">
              <FormField label={t('settings.security.displayName')}>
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
              <FormField label={t('settings.security.oidcIssuer')}>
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
              <FormField label={t('settings.security.oidcClientId')}>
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
              <FormField label={t('settings.security.oidcClientSecret')}>
                <input
                  className="input !h-9 !min-h-0"
                  type="password"
                  placeholder={
                    String(authCfg.sso?.oidc_client_secret || '').includes('****')
                      ? t('settings.security.secretKeep')
                      : t('settings.security.secretEmpty')
                  }
                  value={authCfg.sso?.oidc_client_secret || ''}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      sso: { ...authCfg.sso, oidc_client_secret: e.target.value },
                    })
                  }
                />
              </FormField>
              <FormField
                className="sm:col-span-2"
                label={t('settings.security.oidcRedirectUrl')}
              >
                <div className="flex items-center gap-2">
                  <input
                    className="input !h-9 !min-h-0 font-mono text-[11px] flex-1 min-w-0"
                    placeholder={autoCallbackUrl}
                    value={authCfg.sso?.oidc_redirect_url || ''}
                    onChange={(e) =>
                      setAuthCfg({
                        ...authCfg,
                        sso: { ...authCfg.sso, oidc_redirect_url: e.target.value },
                      })
                    }
                  />
                  <button
                    type="button"
                    onClick={() => copyText(effectiveCallbackUrl, 'Redirect URI')}
                    className="btn-secondary !h-9 !w-9 !min-h-0 !p-0 justify-center shrink-0"
                    title={t('settings.security.oidcCopyRedirect')}
                    aria-label={t('settings.security.oidcCopyRedirect')}
                  >
                    <Copy className="w-3.5 h-3.5" />
                  </button>
                </div>
              </FormField>
              <FormField className="sm:col-span-2" label={t('settings.security.oidcScopes')}>
                <input
                  className="input !h-9 !min-h-0 font-mono text-[11px]"
                  placeholder="openid profile email"
                  value={authCfg.sso?.oidc_scopes || ''}
                  onChange={(e) =>
                    setAuthCfg({
                      ...authCfg,
                      sso: { ...authCfg.sso, oidc_scopes: e.target.value },
                    })
                  }
                />
              </FormField>
            </div>
          )}

          {(authCfg.sso?.mode === 'header' || authCfg.sso?.mode === 'oidc') && (
            <div className="sm:col-span-2 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/40 p-3 sm:p-4 space-y-3">
              <FluentToggle
                checked={Boolean(authCfg.sso?.auto_register)}
                onChange={(checked) =>
                  setAuthCfg({
                    ...authCfg,
                    sso: { ...authCfg.sso, auto_register: checked },
                  })
                }
                label={t('settings.security.autoRegisterLabel')}
              />
              {authCfg.sso?.auto_register && (
                <FluentInfoBar
                  intent="warning"
                  title={t('settings.security.autoRegisterWarnTitle')}
                  message={t('settings.security.autoRegisterWarning')}
                />
              )}
            </div>
          )}

          {isBearerMetrics && (
            <FormField
              className="sm:col-span-2"
              label={t('settings.security.bearerTokenLabel')}
            >
              <div className="flex flex-wrap sm:flex-nowrap items-center gap-2">
                <input
                  className="input !h-9 !min-h-0 font-mono text-[11px] flex-1 min-w-[160px] sm:min-w-0"
                  type="password"
                  placeholder={
                    String(authCfg.metrics?.bearer_token || '').includes('****')
                      ? t('settings.security.secretKeep')
                      : t('settings.security.secretEmpty')
                  }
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
                  title={t('settings.security.generateTitle')}
                >
                  <Wand2 className="w-3.5 h-3.5" />
                  <span>{t('settings.security.generateBtn')}</span>
                </button>
                {authCfg.metrics?.bearer_token &&
                  !String(authCfg.metrics.bearer_token).includes('****') && (
                    <button
                      type="button"
                      onClick={() =>
                        copyText(authCfg.metrics.bearer_token || '', 'Bearer Token')
                      }
                      className="btn-secondary !h-9 !w-9 !min-h-0 !p-0 justify-center shrink-0"
                      title={t('settings.security.copyTokenTitle')}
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
          <div className="px-3 py-2 sm:px-4 sm:py-2.5 bg-[var(--surface-2)]/60 border-b border-[var(--border)] flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2">
            <div className="flex items-center justify-between sm:justify-start gap-2 min-w-0">
              <span className="font-semibold text-xs text-[var(--text)] whitespace-nowrap">
                {t('settings.security.snippetTitle')}
              </span>
              <button
                type="button"
                onClick={() =>
                  copyText(
                    snippetTab === 'scrape' ? scrapeConfigYaml : serviceMonitorYaml,
                    snippetTab === 'scrape' ? 'system scrape_config' : 'system ServiceMonitor'
                  )
                }
                className="sm:hidden btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] shrink-0"
              >
                <Copy className="w-3.5 h-3.5" /> {t('settings.security.copyYaml')}
              </button>
              <SegmentedControl
                size="sm"
                className="hidden sm:inline-flex"
                value={snippetTab}
                onChange={setSnippetTab}
                items={[
                  { value: 'scrape', label: 'scrape_config' },
                  { value: 'servicemonitor', label: 'ServiceMonitor' },
                ]}
              />
            </div>
            <SegmentedControl
              size="sm"
              className="sm:hidden w-full [&>button]:flex-1 [&>button]:justify-center"
              value={snippetTab}
              onChange={setSnippetTab}
              items={[
                { value: 'scrape', label: 'scrape_config' },
                { value: 'servicemonitor', label: 'ServiceMonitor' },
              ]}
            />
            <button
              type="button"
              onClick={() =>
                copyText(
                  snippetTab === 'scrape' ? scrapeConfigYaml : serviceMonitorYaml,
                  snippetTab === 'scrape' ? 'system scrape_config' : 'system ServiceMonitor'
                )
              }
              className="hidden sm:inline-flex btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] shrink-0"
            >
              <Copy className="w-3.5 h-3.5" /> {t('settings.security.copyYaml')}
            </button>
          </div>
          <pre className="p-3 sm:p-4 text-[11px] sm:text-[11.5px] font-mono overflow-x-auto leading-relaxed text-[var(--text)] m-0 border-0">
            {snippetTab === 'scrape' ? scrapeConfigYaml : serviceMonitorYaml}
          </pre>
        </div>

        <div className="pt-3.5 border-t border-[var(--border)] flex justify-end">
          <button
            type="button"
            onClick={saveAuth}
            className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs shrink-0"
          >
            {t('save')}
          </button>
        </div>
      </SectionCard>
      )}

      {/* Card 3: Change / Set Local Password (local accounts only) */}
      {isLocalUser ? (
        <form onSubmit={changePassword}>
          <SectionCard
            icon={Lock}
            title={
              hasPassword
                ? t('settings.security.pwTitle')
                : t('settings.security.pwSetTitle')
            }
            bodyClassName="text-xs"
          >
            <div
              className={`grid grid-cols-1 ${
                hasPassword ? 'sm:grid-cols-[1fr_1fr_auto]' : 'sm:grid-cols-[1fr_auto]'
              } gap-4 items-end`}
            >
              {hasPassword && (
                <FormField label={t('settings.security.pwCurrent')}>
                  <input
                    className="input !h-9 !min-h-0"
                    type="password"
                    placeholder={t('settings.security.pwCurrentPlaceholder')}
                    value={pwForm.current_password}
                    onChange={(e) =>
                      setPwForm({ ...pwForm, current_password: e.target.value })
                    }
                  />
                </FormField>
              )}
              <FormField label={t('settings.security.pwNew')}>
                <input
                  className="input !h-9 !min-h-0"
                  type="password"
                  required
                  minLength={6}
                  placeholder={t('settings.security.pwNewPlaceholder')}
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
                {hasPassword
                  ? t('settings.security.pwUpdateBtn')
                  : t('settings.security.pwSetBtn')}
              </button>
            </div>
          </SectionCard>
        </form>
      ) : (
        <SectionCard
          icon={Lock}
          title={t('settings.security.pwTitle')}
          bodyClassName="text-xs"
        >
          <FluentInfoBar
            intent="info"
            title={t('settings.security.pwManagedBySsoTitle')}
            message={t('settings.security.pwManagedBySsoDesc')}
          />
        </SectionCard>
      )}

      {/* Card 4: Personal API Tokens */}
      <SectionCard
        icon={Key}
        title={t('settings.security.tokensTitle')}
        action={
          <>
            <a
              href="/api/docs"
              target="_blank"
              rel="noreferrer"
              className="btn-secondary !h-8 !min-h-0 !py-0 px-2.5 sm:px-3 text-xs whitespace-nowrap"
            >
              <ExternalLink className="w-3.5 h-3.5" /> {t('settings.security.openApiDocs')}
            </a>
            <button
              type="button"
              onClick={() => copyText(userMetricsUrl, '/api/v1/metrics')}
              title={t('settings.security.copyEndpoint')}
              className="btn-secondary !h-8 !w-8 sm:!w-auto !min-h-0 !p-0 sm:!px-3 text-xs justify-center whitespace-nowrap"
            >
              <Copy className="w-3.5 h-3.5" />
              <span className="hidden sm:inline">/api/v1/metrics</span>
            </button>
          </>
        }
        bodyClassName="space-y-5 text-xs"
      >
        <div className="grid grid-cols-1 sm:grid-cols-[1fr_auto] gap-3 items-end">
          <FormField label={t('settings.security.newTokLabel')}>
            <input
              className="input !h-9 !min-h-0"
              placeholder={t('settings.security.newTokPlaceholder')}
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
            title={t('settings.security.issuedTitle')}
            message={<span className="font-mono text-[11px] break-all">{issuedToken}</span>}
            action={
              <button
                type="button"
                onClick={() => copyText(issuedToken, 'API Token')}
                className="btn-secondary !h-8 !min-h-0 !py-0 !px-2.5 shrink-0 text-xs"
              >
                <Copy className="w-3.5 h-3.5" /> {t('common.copy')}
              </button>
            }
            onDismiss={() => setIssuedToken('')}
          />
        )}

        {tokens.length === 0 ? (
          <div className="rounded-lg border border-dashed border-[var(--border)] px-4 py-3.5 text-center text-xs text-[var(--text-muted)]">
            {t('settings.security.tokensEmpty')}
          </div>
        ) : (
          <div className="rounded-lg border border-[var(--border)] divide-y divide-[var(--border)] overflow-hidden">
            {tokens.map((tok) => (
              <div
                key={tok.id}
                className="px-3 py-2.5 sm:px-4 flex flex-wrap sm:flex-nowrap items-start sm:items-center justify-between gap-2 sm:gap-3"
              >
                <div className="flex flex-wrap items-center gap-2 min-w-[150px] sm:min-w-0 flex-1">
                  <span className="font-medium text-[var(--text)] break-all">{tok.name}</span>
                  <span className="font-mono text-[var(--text-muted)] shrink-0">
                    {tok.token_prefix}...
                  </span>
                  {tok.revoked_at && (
                    <FluentBadge appearance="tint" color="danger">
                      {t('settings.security.revoked')}
                    </FluentBadge>
                  )}
                </div>
                {!tok.revoked_at && (
                  <button
                    type="button"
                    onClick={() => setRevokeTarget(tok)}
                    className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center text-red-600 dark:text-red-400 hover:!bg-red-500/10 shrink-0 ml-auto sm:ml-0"
                    title={t('settings.security.revokeTitle')}
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                )}
              </div>
            ))}
          </div>
        )}

        {/* Per-user billing & quota Prometheus scrape snippet */}
        <div className="rounded-lg border border-[var(--border)] overflow-hidden bg-[var(--surface-solid)]">
          <div className="px-3 py-2 sm:px-4 sm:py-2.5 bg-[var(--surface-2)]/60 border-b border-[var(--border)] flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2">
            <div className="flex items-center justify-between sm:justify-start gap-2 min-w-0">
              <span className="font-semibold text-xs text-[var(--text)] whitespace-nowrap">
                {t('settings.security.userMetricsSnippetTitle')}
              </span>
              <button
                type="button"
                onClick={() =>
                  copyText(
                    userSnippetTab === 'scrape'
                      ? userScrapeConfigYaml
                      : userSnippetTab === 'servicemonitor'
                        ? userServiceMonitorYaml
                        : userCurlSnippet,
                    userSnippetTab === 'scrape'
                      ? 'user scrape_config'
                      : userSnippetTab === 'servicemonitor'
                        ? 'user ServiceMonitor'
                        : 'curl'
                  )
                }
                className="sm:hidden btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] shrink-0"
              >
                <Copy className="w-3.5 h-3.5" /> {t('settings.security.copyYaml')}
              </button>
              <SegmentedControl
                size="sm"
                className="hidden sm:inline-flex"
                value={userSnippetTab}
                onChange={setUserSnippetTab}
                items={[
                  { value: 'scrape', label: 'scrape_config' },
                  { value: 'servicemonitor', label: 'ServiceMonitor' },
                  { value: 'curl', label: 'curl' },
                ]}
              />
            </div>
            <SegmentedControl
              size="sm"
              className="sm:hidden w-full [&>button]:flex-1 [&>button]:justify-center"
              value={userSnippetTab}
              onChange={setUserSnippetTab}
              items={[
                { value: 'scrape', label: 'scrape_config' },
                { value: 'servicemonitor', label: 'ServiceMonitor' },
                { value: 'curl', label: 'curl' },
              ]}
            />
            <button
              type="button"
              onClick={() =>
                copyText(
                  userSnippetTab === 'scrape'
                    ? userScrapeConfigYaml
                    : userSnippetTab === 'servicemonitor'
                      ? userServiceMonitorYaml
                      : userCurlSnippet,
                  userSnippetTab === 'scrape'
                    ? 'user scrape_config'
                    : userSnippetTab === 'servicemonitor'
                      ? 'user ServiceMonitor'
                      : 'curl'
                )
              }
              className="hidden sm:inline-flex btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] shrink-0"
            >
              <Copy className="w-3.5 h-3.5" /> {t('settings.security.copyYaml')}
            </button>
          </div>
          <div className="px-3 sm:px-4 pt-3 text-[11px] text-[var(--text-muted)]">
            {t('settings.security.userMetricsSnippetHint')}
          </div>
          <pre className="p-3 sm:p-4 pt-2.5 text-[11px] sm:text-[11.5px] font-mono overflow-x-auto leading-relaxed text-[var(--text)] m-0 border-0">
            {userSnippetTab === 'scrape'
              ? userScrapeConfigYaml
              : userSnippetTab === 'servicemonitor'
                ? userServiceMonitorYaml
                : userCurlSnippet}
          </pre>
        </div>

        {/* MCP Server JSON Config */}
        <div className="rounded-lg border border-[var(--border)] overflow-hidden bg-[var(--surface-solid)]">
          <div className="px-3 py-2 sm:px-4 sm:py-2.5 bg-[var(--surface-2)]/60 border-b border-[var(--border)] flex flex-wrap items-center justify-between gap-2">
            <div className="min-w-[160px] sm:min-w-0 flex-1">
              <div className="font-semibold text-xs text-[var(--text)]">
                {t('settings.security.mcpTitle')}
              </div>
              <div className="text-[11px] text-[var(--text-muted)] mt-0.5">
                {t('settings.security.mcpDesc')}
              </div>
            </div>
            <button
              type="button"
              onClick={() => copyText(mcpConfigJson, 'MCP JSON')}
              className="btn-secondary !h-7 !min-h-0 !py-0 !px-2.5 text-[11px] shrink-0"
            >
              <Copy className="w-3.5 h-3.5" /> {t('settings.security.copyJson')}
            </button>
          </div>
          <pre className="p-3 sm:p-4 text-[11px] sm:text-[11.5px] font-mono overflow-x-auto leading-relaxed text-[var(--text)] m-0 border-0">
            {mcpConfigJson}
          </pre>
        </div>
      </SectionCard>

      <ConfirmDialog
        open={!!revokeTarget}
        title={t('settings.security.revokeDialogTitle')}
        message={t('settings.security.revokeDialogMsg', {
          name: revokeTarget?.name || '',
        })}
        confirmLabel={t('settings.security.revokeConfirm')}
        cancelLabel={t('cancel')}
        danger
        busy={revoking}
        onConfirm={confirmRevokeToken}
        onCancel={() => setRevokeTarget(null)}
      />
    </div>
  )
}
