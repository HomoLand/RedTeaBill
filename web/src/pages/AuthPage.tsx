import React, { useEffect, useRef, useState } from 'react'
import { Lock, ArrowRight, ShieldCheck, User, Globe } from 'lucide-react'
import { BrandLogo } from '../components/Layout'
import { AppFooter, type AppInfo } from '../components/AppFooter'
import { FluentInfoBar, FluentBadge, FluentSelect } from '../components/FluentUI'
import { api } from '../lib/api'
import { getCurrencyOptions } from '../lib/currencies'
import { createTranslator, translate, type Lang } from '../i18n'

interface AuthPageProps {
  mode: 'setup' | 'login'
  ssoMode?: string
  ssoName?: string
  ssoError?: string
  lang: Lang
  appInfo?: AppInfo
  onSuccess: () => void
}

export const AuthPage: React.FC<AuthPageProps> = ({ mode, ssoMode, ssoName, ssoError, lang, appInfo, onSuccess }) => {
  const { t, tList } = createTranslator(lang)
  const subtitles = tList('auth.loginSubtitles')
  const footers = tList('auth.footerQuotes')
  const [username, setUsername] = useState(mode === 'setup' ? 'admin' : '')
  const [password, setPassword] = useState('')
  const [currency, setCurrency] = useState('CNY')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [quoteIdx, setQuoteIdx] = useState(() => Math.floor(Math.random() * subtitles.length))
  const [logoPop, setLogoPop] = useState(false)
  const consumedSSOErrorRef = useRef('')

  useEffect(() => {
    const mapSSOError = (code: string) => {
      if (code === 'sso_not_allowed') return translate(lang, 'auth.ssoNotAllowed')
      if (code === 'user_disabled') return translate(lang, 'auth.userDisabled')
      return translate(lang, 'auth.ssoFailed')
    }
    const params = new URLSearchParams(window.location.search)
    const fromQuery = params.get('auth_error')
    if (fromQuery) {
      consumedSSOErrorRef.current = fromQuery
      setErr(mapSSOError(fromQuery))
      params.delete('auth_error')
      const qs = params.toString()
      const nextURL = `${window.location.pathname}${qs ? `?${qs}` : ''}${window.location.hash}`
      window.history.replaceState(null, '', nextURL)
      return
    }
    if (ssoError && consumedSSOErrorRef.current !== ssoError) {
      consumedSSOErrorRef.current = ssoError
      setErr(mapSSOError(ssoError))
    }
  }, [ssoError, lang])

  const handleCycleQuote = () => {
    setQuoteIdx((prev) => prev + 1)
    setLogoPop(false)
    requestAnimationFrame(() => setLogoPop(true))
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setErr('')
    if (!username.trim()) {
      setErr(t('auth.errUsernameRequired'))
      return
    }
    if (mode === 'setup' && (password.trim().length === 0 || password.length < 6)) {
      setErr(t('auth.errPasswordMin'))
      return
    }
    if (mode === 'login' && !password.trim()) {
      setErr(t('auth.errFailed'))
      return
    }
    setBusy(true)
    try {
      if (mode === 'setup') {
        await api('/api/v1/auth/setup', {
          method: 'POST',
          body: JSON.stringify({ username: username.trim(), password, base_currency: currency }),
        })
      } else {
        await api('/api/v1/auth/login', {
          method: 'POST',
          body: JSON.stringify({ username: username.trim(), password }),
        })
      }
      onSuccess()
    } catch (e: any) {
      setErr(e.message || t('auth.errFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="relative min-h-dvh flex flex-col items-center justify-center p-3 sm:p-4 mica-bg overflow-hidden">
      {/* Subtle warm tea ambient glow behind the Acrylic card */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -top-24 -left-24 w-96 h-96 rounded-full bg-[var(--accent)]/[0.08] blur-3xl"
      />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -bottom-28 -right-20 w-[26rem] h-[26rem] rounded-full bg-amber-500/[0.07] blur-3xl"
      />

      <div
        style={{
          backgroundColor: 'var(--surface-dialog)',
          boxShadow: 'var(--shadow-28)',
        }}
        className="relative z-10 w-full max-w-[420px] rounded-xl border border-[var(--border-strong)] backdrop-blur-2xl overflow-hidden animate-fluent-dialog"
      >
        {/* Subtle top crimson accent line */}
        <div className="h-[3px] w-full bg-gradient-to-r from-[var(--accent)] via-[#d96c3f] to-[var(--accent)]/60" />

        <div className="p-4 sm:p-7 space-y-5">
          <div className="flex flex-col items-center text-center space-y-2.5">
            <button
              type="button"
              onClick={handleCycleQuote}
              title="RedTeaBill"
              className="rounded-xl p-0.5 cursor-pointer transition-transform hover:scale-[1.03] focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]/60"
            >
              <span className={logoPop ? 'animate-fluent-pop inline-flex' : 'inline-flex'}>
                <BrandLogo className="w-11 h-11" />
              </span>
            </button>
            <div className="space-y-1 pt-0.5">
              <h1 className="text-[20px] font-semibold tracking-tight text-[var(--text)]">
                {mode === 'setup' ? t('setupTitle') : t('loginTitle')}
              </h1>
              <p className="text-xs text-[var(--text-muted)] leading-relaxed max-w-xs mx-auto">
                {mode === 'setup'
                  ? t('setupDesc')
                  : subtitles[quoteIdx % subtitles.length]}
              </p>
            </div>
            <FluentBadge color="brand" appearance="tint" className="mt-1">
              <ShieldCheck className="w-3 h-3" />
              <span>AES-256-GCM</span>
            </FluentBadge>
          </div>

          <form onSubmit={submit} className="space-y-4">
            <div>
              <label className="flex items-center gap-1.5 text-xs font-medium text-[var(--text-secondary)] mb-1.5">
                <User className="w-3.5 h-3.5 text-[var(--text-muted)]" />
                <span>{t('username')}</span>
              </label>
              <input
                className="input"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder={mode === 'setup' ? 'admin' : t('auth.usernamePlaceholder')}
                required
                autoComplete="username"
              />
            </div>

            <div>
              <label className="flex items-center gap-1.5 text-xs font-medium text-[var(--text-secondary)] mb-1.5">
                <Lock className="w-3.5 h-3.5 text-[var(--text-muted)]" />
                <span>{t('password')}</span>
              </label>
              <input
                type="password"
                className="input"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder={
                  mode === 'setup'
                    ? t('auth.passwordPlaceholderSetup')
                    : t('auth.passwordPlaceholderLogin')
                }
                required
                minLength={mode === 'setup' ? 6 : 1}
                autoComplete={mode === 'setup' ? 'new-password' : 'current-password'}
              />
            </div>

            {mode === 'setup' && (
              <div>
                <label className="flex items-center gap-1.5 text-xs font-medium text-[var(--text-secondary)] mb-1.5">
                  <Globe className="w-3.5 h-3.5 text-[var(--text-muted)]" />
                  <span>{t('baseCurrency')}</span>
                </label>
                <FluentSelect
                  value={currency}
                  onChange={setCurrency}
                  options={getCurrencyOptions(lang, true, currency)}
                />
              </div>
            )}

            {err && (
              <FluentInfoBar
                intent="error"
                title={t('auth.errTitle')}
                message={err}
                onDismiss={() => setErr('')}
              />
            )}

            <button type="submit" disabled={busy} className="btn-primary w-full py-2.5 mt-1">
              <Lock className="w-4 h-4" />
              <span>{mode === 'setup' ? t('setupBtn') : t('loginBtn')}</span>
              <ArrowRight className="w-4 h-4" />
            </button>
          </form>

          {mode === 'login' && ssoMode === 'oidc' && (
            <div className="pt-3 border-t border-[var(--border)]">
              <a href="/api/v1/auth/oidc/login" className="btn-secondary w-full py-2.5 text-center">
                {ssoName ? `${t('ssoLogin')} (${ssoName})` : t('ssoLogin')}
              </a>
            </div>
          )}
        </div>

        <div className="px-5 sm:px-7 py-3 border-t border-[var(--border)] bg-[var(--surface-subtle)] flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
          <span className="shrink-0">{t('auth.footerBrand')}</span>
          <span className="truncate text-right">{footers[quoteIdx % footers.length]}</span>
        </div>
      </div>

      <AppFooter lang={lang} appInfo={appInfo} variant="compact" />
    </div>
  )
}
