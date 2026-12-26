import React, { useState } from 'react'
import { Lock, ArrowRight, ShieldCheck, User, Globe } from 'lucide-react'
import { BrandLogo } from '../components/Layout'
import { FluentInfoBar, FluentBadge, FluentSelect } from '../components/FluentUI'
import { api } from '../lib/api'
import { getCurrencyOptions } from '../lib/currencies'
import { Lang, translate } from '../i18n/dict'

interface AuthPageProps {
  mode: 'setup' | 'login'
  ssoMode?: string
  ssoName?: string
  lang: Lang
  onSuccess: () => void
}

const LOGIN_SUBTITLES_ZH = [
  '口渴了，来看看这个月买了多少瓶红茶',
  '茶凉之前，先对一遍本月的云账单',
  '今天也是数着红茶瓶数过日子的运维',
  '看看本月预算还够买几箱冰红茶',
  '喝杯红茶压压惊，再打开本月账单',
  '先干了这杯红茶，再面对续费日历',
]

const LOGIN_SUBTITLES_EN = [
  'Thirsty? See how many black teas this month cost',
  'Check the cloud bill before the tea goes cold',
  'Another day counting spend in bottles of RedTea',
  'See how many cases of iced tea are left in the budget',
  'Take a sip first, then open this month’s invoice',
  'Bottoms up before facing the renewal calendar',
]

const FOOTER_QUOTES_ZH = [
  '压力马斯内 · 数据本地加密存储',
  '冰红茶常备 · 密钥本地 AES-256-GCM 加密',
  '预算有数 · 续费提前提醒不翻车',
  '好喝又好算 · 零外部数据上报',
]

const FOOTER_QUOTES_EN = [
  'Steady on · Encrypted local storage',
  'Tea ready · Local AES-256-GCM vault',
  'Clear budgets · Calm renewal reminders',
  'Sip easy · Zero external telemetry',
]

export const AuthPage: React.FC<AuthPageProps> = ({ mode, ssoMode, ssoName, lang, onSuccess }) => {
  const t = (k: string) => translate(lang, k)
  const [username, setUsername] = useState(mode === 'setup' ? 'admin' : '')
  const [password, setPassword] = useState('')
  const [currency, setCurrency] = useState('CNY')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [quoteIdx, setQuoteIdx] = useState(() => Math.floor(Math.random() * LOGIN_SUBTITLES_ZH.length))
  const [logoPop, setLogoPop] = useState(false)

  const handleCycleQuote = () => {
    setQuoteIdx((prev) => prev + 1)
    setLogoPop(false)
    requestAnimationFrame(() => setLogoPop(true))
  }

  const subtitles = lang === 'zh' ? LOGIN_SUBTITLES_ZH : LOGIN_SUBTITLES_EN
  const footers = lang === 'zh' ? FOOTER_QUOTES_ZH : FOOTER_QUOTES_EN

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setErr('')
    if (!username.trim()) {
      setErr(lang === 'zh' ? '请输入用户名' : 'Please enter your username')
      return
    }
    if (mode === 'setup' && password.length < 6) {
      setErr(lang === 'zh' ? '管理员密码至少需要 6 位字符' : 'Password must be at least 6 characters')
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
      setErr(e.message || (lang === 'zh' ? '认证失败，请检查账号或密码' : 'Authentication failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="relative min-h-screen flex items-center justify-center p-4 mica-bg overflow-hidden">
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
        className="relative z-10 w-full max-w-[420px] rounded-2xl border border-[var(--border-strong)] backdrop-blur-2xl overflow-hidden animate-fluent-dialog"
      >
        {/* Subtle top crimson accent line */}
        <div className="h-[3px] w-full bg-gradient-to-r from-[var(--accent)] via-[#d96c3f] to-[var(--accent)]/60" />

        <div className="p-7 sm:p-8 space-y-6">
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
                placeholder={mode === 'setup' ? 'admin' : lang === 'zh' ? '输入用户名' : 'Enter username'}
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
                    ? lang === 'zh'
                      ? '至少 6 位字符'
                      : 'At least 6 characters'
                    : lang === 'zh'
                      ? '输入密码'
                      : 'Enter password'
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
                  options={getCurrencyOptions(lang)}
                />
              </div>
            )}

            {err && (
              <FluentInfoBar
                intent="error"
                title={lang === 'zh' ? '验证未通过' : 'Sign-in failed'}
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

        <div className="px-7 py-3 border-t border-[var(--border)] bg-[var(--surface-subtle)] flex items-center justify-between text-[11px] text-[var(--text-muted)]">
          <span>{lang === 'zh' ? 'RedTeaBill · 红茶账单' : 'RedTeaBill'}</span>
          <span>{footers[quoteIdx % footers.length]}</span>
        </div>
      </div>
    </div>
  )
}
