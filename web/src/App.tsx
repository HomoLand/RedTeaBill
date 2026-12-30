import React, { useEffect, useState, useCallback, useRef, useSyncExternalStore } from 'react'
import { Info, CheckCircle2, AlertTriangle, XCircle, X } from 'lucide-react'
import { api, getRedTeaUnitScale, setRedTeaUnitScale, subscribeRedTeaUnitScale } from './lib/api'
import { createTranslator, getNextLang, type Lang } from './i18n'
import { Layout, PageKey, SettingsSection, InfraSection, BrandLogo } from './components/Layout'
import type { AppInfo } from './components/AppFooter'
import type { ToastFn } from './components/FluentUI'
import { AuthPage } from './pages/AuthPage'
import { DashboardPage } from './pages/DashboardPage'
import { SubscriptionsPage } from './pages/SubscriptionsPage'
import { CalendarPage } from './pages/CalendarPage'
import { InfrastructurePage } from './pages/InfrastructurePage'
import { SettingsPage } from './pages/SettingsPage'
import { AIAskModal, type QANavHint } from './components/AIAskModal'

export interface AICapabilities {
  ready: boolean
  smart_entry: boolean
  vision: boolean
  insights: boolean
  digest: boolean
  renewal_advice: boolean
  promql_assist: boolean
  qa: boolean
}

interface AuthStatus {
  setup_required: boolean
  authenticated: boolean
  auth_via?: string
  user?: {
    id: string
    username: string
    email?: string
    role: string
    auth_provider?: string
    has_password?: boolean
  } | null
  sso_mode?: string
  sso_name?: string
  sso_error?: string
  base_currency?: string
  display_currency?: string
  accounting_currency?: string
  redtea_unit_scale?: 'auto' | 'bottle'
  ai?: AICapabilities
  app?: AppInfo
}

type ToastVariant = 'info' | 'success' | 'warning' | 'error'

interface ToastItem {
  id: number
  text: string
  variant: ToastVariant
}

const toastStyles: Record<
  ToastVariant,
  { accentBar: string; iconClass: string; borderClass: string; Icon: React.ComponentType<{ className?: string }> }
> = {
  info: {
    accentBar: 'bg-sky-500',
    iconClass: 'text-sky-600 dark:text-sky-400',
    borderClass: 'border-sky-500/25 dark:border-sky-400/25',
    Icon: Info,
  },
  success: {
    accentBar: 'bg-emerald-500',
    iconClass: 'text-emerald-600 dark:text-emerald-400',
    borderClass: 'border-emerald-500/25 dark:border-emerald-400/25',
    Icon: CheckCircle2,
  },
  warning: {
    accentBar: 'bg-amber-500',
    iconClass: 'text-amber-600 dark:text-amber-400',
    borderClass: 'border-amber-500/30 dark:border-amber-400/30',
    Icon: AlertTriangle,
  },
  error: {
    accentBar: 'bg-red-500',
    iconClass: 'text-red-600 dark:text-red-400',
    borderClass: 'border-red-500/30 dark:border-red-400/30',
    Icon: XCircle,
  },
}

export const App: React.FC = () => {
  const [lang, setLang] = useState<Lang>(() => {
    const saved = localStorage.getItem('rtb_lang')
    return saved === 'en' ? 'en' : 'zh'
  })
  const { t } = createTranslator(lang)
  // Subscribe so switching redtea_unit_scale immediately re-renders all child pages & charts
  useSyncExternalStore(subscribeRedTeaUnitScale, getRedTeaUnitScale)
  const [dark, setDark] = useState<boolean>(() => {
    const saved = localStorage.getItem('rtb_theme')
    if (saved === 'light') return false
    if (saved === 'dark') return true
    return window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? true
  })

  const [auth, setAuth] = useState<AuthStatus | null>(null)
  const [page, setPage] = useState<PageKey>('dashboard')
  const [settingsTab, setSettingsTab] = useState<SettingsSection>('billing')
  const [infraTab, setInfraTab] = useState<InfraSection>('cloud')
  const [billIntent, setBillIntent] = useState<{ category: string; nonce: number } | null>(null)
  const [subsNavIntent, setSubsNavIntent] = useState<{
    tab?: 'plans' | 'bills' | 'drafts'
    category?: string
    q?: string
    nonce: number
  } | null>(null)
  const [aiAskOpen, setAiAskOpen] = useState(false)
  const [refreshTick, setRefreshTick] = useState(0)
  const [syncing, setSyncing] = useState(false)
  const [toasts, setToasts] = useState<ToastItem[]>([])
  const toastIdRef = useRef(0)
  const timersRef = useRef<Map<number, number>>(new Map())

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark)
    localStorage.setItem('rtb_theme', dark ? 'dark' : 'light')
    const meta = document.querySelector('meta[name="theme-color"]')
    if (meta) {
      meta.setAttribute('content', dark ? '#1f1f1f' : '#f3f3f3')
    }
  }, [dark])

  useEffect(() => {
    localStorage.setItem('rtb_lang', lang)
    document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en'
    document.title = t('docTitle')
  }, [lang, t])

  useEffect(() => {
    const timers = timersRef.current
    return () => {
      timers.forEach((tid) => window.clearTimeout(tid))
      timers.clear()
    }
  }, [])

  const dismissToast = useCallback((id: number) => {
    const tid = timersRef.current.get(id)
    if (tid) {
      window.clearTimeout(tid)
      timersRef.current.delete(id)
    }
    setToasts((prev) => prev.filter((item) => item.id !== id))
  }, [])

  const showToast: ToastFn = useCallback(
    (text, variant = 'info') => {
      const id = ++toastIdRef.current
      setToasts((prev) => [...prev.slice(-3), { id, text, variant }])
      const duration = variant === 'error' ? 5500 : 3800
      const tid = window.setTimeout(() => {
        timersRef.current.delete(id)
        setToasts((prev) => prev.filter((item) => item.id !== id))
      }, duration)
      timersRef.current.set(id, tid)
    },
    [],
  )

  const loadAuth = useCallback(async () => {
    try {
      const res = await api<AuthStatus>('/api/v1/auth/status')
      if (res?.redtea_unit_scale) {
        setRedTeaUnitScale(res.redtea_unit_scale)
      }
      setAuth(res)
    } catch {
      setAuth({ setup_required: false, authenticated: false })
    }
  }, [])

  useEffect(() => {
    loadAuth()
  }, [loadAuth])

  const handleNavigate = useCallback((p: PageKey, subTab?: SettingsSection | InfraSection) => {
    if (p === 'settings' && subTab) setSettingsTab(subTab as SettingsSection)
    if (p === 'infra' && subTab) setInfraTab(subTab as InfraSection)
    setPage(p)
  }, [])

  const handleQuickAddBill = useCallback((category: string) => {
    setBillIntent({ category, nonce: Date.now() })
    setPage('subscriptions')
  }, [])

  const handleQANavHint = useCallback((hint: QANavHint) => {
    if (hint.page === 'subscriptions') {
      const tab =
        hint.sub_tab === 'bills'
          ? 'bills'
          : hint.sub_tab === 'drafts'
            ? 'drafts'
            : hint.sub_tab === 'plans'
              ? 'plans'
              : undefined
      setSubsNavIntent({
        tab,
        category: hint.category || undefined,
        q: hint.query || undefined,
        nonce: Date.now(),
      })
      setPage('subscriptions')
      return
    }
    if (hint.page === 'settings' && hint.sub_tab) {
      setSettingsTab(hint.sub_tab as SettingsSection)
    } else if (hint.page === 'infra' && hint.sub_tab) {
      setInfraTab(hint.sub_tab as InfraSection)
    }
    setPage(hint.page)
  }, [])

  const bumpRefresh = useCallback(() => {
    setRefreshTick((n) => n + 1)
    loadAuth()
  }, [loadAuth])

  const handleSyncAll = async () => {
    if (syncing) return
    setSyncing(true)
    try {
      const res = await api<{ ok_count: number; err_count: number }>('/api/v1/sources/sync-all', {
        method: 'POST',
      })
      setRefreshTick((n) => n + 1)
      const variant: ToastVariant =
        res.err_count > 0 && res.ok_count === 0
          ? 'error'
          : res.err_count > 0
            ? 'warning'
            : 'success'
      showToast(t('common.syncFinished', { ok: res.ok_count, err: res.err_count }), variant)
    } catch (e: any) {
      showToast(e.message || t('common.syncFailed'), 'error')
    } finally {
      setSyncing(false)
    }
  }

  const handleLogout = async () => {
    try {
      await api('/api/v1/auth/logout', { method: 'POST' })
    } finally {
      await loadAuth()
    }
  }

  if (!auth) {
    return (
      <div className="min-h-screen flex flex-col items-center justify-center gap-3 mica-bg text-sm text-[var(--text-muted)]">
        <BrandLogo />
        <span>{t('loading')}</span>
      </div>
    )
  }

  if (auth.setup_required) {
    return <AuthPage mode="setup" lang={lang} appInfo={auth.app} onSuccess={loadAuth} />
  }

  if (!auth.authenticated) {
    return (
      <AuthPage
        mode="login"
        ssoMode={auth.sso_mode}
        ssoName={auth.sso_name}
        ssoError={auth.sso_error}
        lang={lang}
        appInfo={auth.app}
        onSuccess={loadAuth}
      />
    )
  }

  return (
    <>
      <Layout
        key={auth.user?.id || 'anon'}
        page={page}
        onNavigate={handleNavigate}
        lang={lang}
        onToggleLang={() => setLang((l) => getNextLang(l))}
        dark={dark}
        onToggleDark={() => setDark((d) => !d)}
        baseCurrency={auth.display_currency || auth.base_currency || 'CNY'}
        username={auth.user?.username || 'admin'}
        onSyncAll={handleSyncAll}
        syncing={syncing}
        aiQAEnabled={Boolean(auth.ai?.qa)}
        onOpenAIAsk={() => setAiAskOpen(true)}
        onLogout={handleLogout}
        onToast={showToast}
        appInfo={auth.app}
      >
        {page === 'dashboard' && (
          <DashboardPage lang={lang} refreshTick={refreshTick} onNavigate={handleNavigate} onToast={showToast} />
        )}
        {page === 'subscriptions' && (
          <SubscriptionsPage
            lang={lang}
            baseCurrency={auth.base_currency || 'CNY'}
            aiCaps={auth.ai}
            refreshTick={refreshTick}
            onChanged={bumpRefresh}
            onToast={showToast}
            billIntent={billIntent}
            onConsumeBillIntent={() => setBillIntent(null)}
            navIntent={subsNavIntent}
            onConsumeNavIntent={() => setSubsNavIntent(null)}
          />
        )}
        {page === 'calendar' && (
          <CalendarPage
            lang={lang}
            aiEnabled={Boolean(auth.ai?.ready)}
            aiRenewalEnabled={Boolean(auth.ai?.renewal_advice)}
            refreshTick={refreshTick}
            onChanged={bumpRefresh}
            onToast={showToast}
          />
        )}
        {page === 'infra' && (
          <InfrastructurePage
            lang={lang}
            refreshTick={refreshTick}
            activeTab={infraTab}
            onTabChange={setInfraTab}
            aiEnabled={Boolean(auth.ai?.ready)}
            onChanged={bumpRefresh}
            onNavigate={handleNavigate}
            onQuickAddBill={handleQuickAddBill}
            onToast={showToast}
          />
        )}
        {page === 'settings' && (
          <SettingsPage
            lang={lang}
            currentUser={auth.user || null}
            hasPassword={auth.user?.has_password !== false}
            activeSection={settingsTab}
            onSectionChange={setSettingsTab}
            refreshTick={refreshTick}
            onChanged={bumpRefresh}
            onToast={showToast}
          />
        )}
      </Layout>

      {auth.ai?.qa && (
        <AIAskModal
          lang={lang}
          open={aiAskOpen}
          visionEnabled={Boolean(auth.ai?.vision)}
          onClose={() => setAiAskOpen(false)}
          onNavigateHint={handleQANavHint}
          onChanged={bumpRefresh}
          onToast={showToast}
        />
      )}

      {/* Fluent 2 MessageBar Toast Stack */}
      {toasts.length > 0 && (
        <div
          aria-live="polite"
          className="fixed top-16 left-1/2 -translate-x-1/2 md:top-auto md:left-auto md:translate-x-0 md:bottom-5 md:right-5 z-[60] flex flex-col gap-2 w-[min(360px,calc(100vw-1.5rem))] md:w-[min(360px,calc(100vw-2.5rem))] pointer-events-none"
        >
          {toasts.map((item) => {
            const { accentBar, iconClass, borderClass, Icon } = toastStyles[item.variant]
            return (
              <div
                key={item.id}
                role={item.variant === 'error' ? 'alert' : 'status'}
                style={{
                  backgroundColor: 'var(--surface-dialog)',
                  boxShadow: 'var(--shadow-16)',
                }}
                className={`pointer-events-auto relative flex items-start gap-2.5 overflow-hidden rounded-lg border ${borderClass} px-3.5 py-2.5 pl-4 backdrop-blur-2xl animate-fluent-toast`}
              >
                <span
                  aria-hidden="true"
                  className={`absolute left-0 top-0 bottom-0 w-[3px] ${accentBar}`}
                />
                <Icon className={`w-4 h-4 shrink-0 mt-0.5 ${iconClass}`} />
                <span className="flex-1 min-w-0 text-[12.5px] font-medium leading-snug text-[var(--text)] break-words">
                  {item.text}
                </span>
                <button
                  type="button"
                  onClick={() => dismissToast(item.id)}
                  aria-label={t('common.dismissNotification')}
                  className="shrink-0 p-0.5 -mr-1 rounded text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-hover)] transition-colors cursor-pointer"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              </div>
            )
          })}
        </div>
      )}
    </>
  )
}
export default App
