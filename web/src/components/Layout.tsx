import React, { useEffect, useRef, useState } from 'react'
import {
  LayoutDashboard,
  Layers,
  CalendarDays,
  Gauge,
  Settings,
  Sun,
  Moon,
  Languages,
  RefreshCw,
  LogOut,
  PanelLeftClose,
  PanelLeftOpen,
  Sparkles,
} from 'lucide-react'
import { createTranslator, getNextLang, LOCALES, type Lang } from '../i18n'
import type { ToastFn } from './FluentUI'
import { AppFooter, type AppInfo } from './AppFooter'

export type PageKey = 'dashboard' | 'subscriptions' | 'calendar' | 'infra' | 'settings'
export type SettingsSection = 'billing' | 'sources' | 'alerts' | 'llm' | 'auth'
export type InfraSection = 'cloud' | 'ai' | 'vps' | 'power' | 'domains'

interface LayoutProps {
  page: PageKey
  onNavigate: (p: PageKey, subTab?: SettingsSection | InfraSection) => void
  lang: Lang
  onToggleLang: () => void
  dark: boolean
  onToggleDark: () => void
  baseCurrency: string
  username: string
  onSyncAll: () => void
  syncing: boolean
  aiQAEnabled?: boolean
  onOpenAIAsk?: () => void
  onLogout: () => void
  onToast?: ToastFn
  appInfo?: AppInfo
  children: React.ReactNode
}

const navItems: { key: PageKey; labelKey: string; shortLabelKey: string; icon: React.ComponentType<{ className?: string }> }[] = [
  { key: 'dashboard', labelKey: 'navDashboard', shortLabelKey: 'navShortDashboard', icon: LayoutDashboard },
  { key: 'subscriptions', labelKey: 'navSubscriptions', shortLabelKey: 'navShortSubscriptions', icon: Layers },
  { key: 'calendar', labelKey: 'navCalendar', shortLabelKey: 'navShortCalendar', icon: CalendarDays },
  { key: 'infra', labelKey: 'navInfra', shortLabelKey: 'navShortInfra', icon: Gauge },
  { key: 'settings', labelKey: 'navSettings', shortLabelKey: 'navShortSettings', icon: Settings },
]

function pickRandomIndex(length: number, prev: number): number {
  if (length <= 1) return 0
  let idx = Math.floor(Math.random() * length)
  if (idx === prev) {
    idx = (idx + 1 + Math.floor(Math.random() * (length - 1))) % length
  }
  return idx
}

export const BrandLogo: React.FC<{ small?: boolean; className?: string }> = ({ small, className = '' }) => (
  <svg
    viewBox="0 0 32 32"
    className={`${small ? 'w-7 h-7' : 'w-9 h-9'} shrink-0 drop-shadow-sm ${className}`}
    aria-hidden="true"
  >
    <defs>
      <linearGradient id="rtb-crimson-grad" x1="0" y1="0" x2="1" y2="1">
        <stop offset="0%" stopColor="#D63B2C" />
        <stop offset="100%" stopColor="#A62015" />
      </linearGradient>
    </defs>
    <rect width="32" height="32" rx="8" fill="url(#rtb-crimson-grad)" />
    <rect
      x="0.5"
      y="0.5"
      width="31"
      height="31"
      rx="7.5"
      fill="none"
      stroke="rgba(255,255,255,0.22)"
    />
    {/* Subtle tea steam */}
    <path
      d="M11.5 8.5c0-1 .8-1.4.8-2.2M15.5 8.5c0-1 .8-1.4.8-2.2"
      fill="none"
      stroke="rgba(255,255,255,0.72)"
      strokeWidth="1.4"
      strokeLinecap="round"
    />
    {/* Teacup */}
    <path
      d="M8 12.2h12v6.6a5 5 0 0 1-5 5h-2a5 5 0 0 1-5-5v-6.6zm12 2h2a3 3 0 0 1 0 6h-2"
      fill="none"
      stroke="white"
      strokeWidth="2.1"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
)

export const Layout: React.FC<LayoutProps> = ({
  page,
  onNavigate,
  lang,
  onToggleLang,
  dark,
  onToggleDark,
  baseCurrency,
  username,
  onSyncAll,
  syncing,
  aiQAEnabled,
  onOpenAIAsk,
  onLogout,
  onToast,
  appInfo,
  children,
}) => {
  const [isNarrow, setIsNarrow] = useState(() =>
    typeof window !== 'undefined' ? window.innerWidth < 1024 : false
  )
  const [collapsed, setCollapsed] = useState(false)
  const [accountOpen, setAccountOpen] = useState(false)
  const [logoPop, setLogoPop] = useState(false)
  const sipCountRef = useRef(0)
  const sipTimerRef = useRef<number | null>(null)
  const lastSipIdxRef = useRef(-1)
  const lastDeepIdxRef = useRef(-1)
  const accountMenuRef = useRef<HTMLDivElement>(null)
  const { t, tList } = createTranslator(lang)

  useEffect(() => {
    if (!accountOpen) return
    const onDocClick = (e: MouseEvent) => {
      if (accountMenuRef.current && !accountMenuRef.current.contains(e.target as Node)) {
        setAccountOpen(false)
      }
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setAccountOpen(false)
    }
    document.addEventListener('mousedown', onDocClick)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDocClick)
      document.removeEventListener('keydown', onKey)
    }
  }, [accountOpen])

  useEffect(() => {
    setAccountOpen(false)
  }, [page])

  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return
    const mq = window.matchMedia('(max-width: 1023px)')
    const sync = () => setIsNarrow(mq.matches)
    sync()
    mq.addEventListener('change', sync)
    return () => mq.removeEventListener('change', sync)
  }, [])

  const isCompact = isNarrow || collapsed

  const handleLogoClick = () => {
    sipCountRef.current += 1
    if (sipTimerRef.current) {
      window.clearTimeout(sipTimerRef.current)
    }
    sipTimerRef.current = window.setTimeout(() => {
      sipCountRef.current = 0
    }, 3200)

    setLogoPop(false)
    requestAnimationFrame(() => setLogoPop(true))

    if (sipCountRef.current > 0 && sipCountRef.current % 5 === 0) {
      const n = sipCountRef.current
      let msg: string
      if (n >= 10) {
        const pool = tList('layout.deepSipQuotes')
        const idx = pickRandomIndex(pool.length, lastDeepIdxRef.current)
        lastDeepIdxRef.current = idx
        msg = pool[idx]
      } else {
        const pool = tList('layout.sipQuotes')
        const idx = pickRandomIndex(pool.length, lastSipIdxRef.current)
        lastSipIdxRef.current = idx
        msg = pool[idx]
      }
      onToast?.(msg, 'info')
    }
  }

  const activeNav = navItems.find((n) => n.key === page) || navItems[0]

  const renderSidebarContent = () => (
    <div className="flex flex-col h-full">
      {/* Brand header + subtle teacup easter egg */}
      <div
        className={`flex items-center border-b border-[var(--border)] shrink-0 h-14 ${
          isCompact ? 'justify-center px-1.5' : 'gap-2.5 px-4'
        }`}
      >
        <button
          type="button"
          onClick={handleLogoClick}
          title="RedTeaBill"
          className={`flex items-center gap-2.5 min-w-0 text-left rounded-lg py-1 -my-1 transition-opacity hover:opacity-90 cursor-pointer ${
            isCompact ? 'justify-center' : 'flex-1'
          }`}
        >
          <span className={logoPop ? 'animate-fluent-pop inline-flex' : 'inline-flex'}>
            <BrandLogo small />
          </span>
          {!isCompact && (
            <div className="min-w-0">
              <div className="font-semibold text-[14px] leading-tight tracking-tight text-[var(--text)] truncate">
                {t('brand')}
              </div>
              <div className="text-[10.5px] leading-tight text-[var(--text-muted)] truncate mt-0.5">
                {t('brandSub')}
              </div>
            </div>
          )}
        </button>
      </div>

      {/* Windows 11 NavigationView list */}
      <nav className={`flex-1 py-3 space-y-0.5 overflow-y-auto ${isCompact ? 'px-1.5 sm:px-2' : 'px-2.5'}`}>
        {navItems.map((item) => {
          const Icon = item.icon
          const active = page === item.key
          const label = t(item.labelKey)
          return (
            <button
              key={item.key}
              type="button"
              title={isCompact ? label : undefined}
              aria-label={isCompact ? label : undefined}
              onClick={() => onNavigate(item.key)}
              className={`group relative w-full flex items-center rounded-md text-[13px] transition-all duration-120 cursor-pointer ${
                isCompact ? 'justify-center h-9 px-0' : 'gap-2.5 px-3 py-2'
              } ${
                active
                  ? 'bg-[var(--surface-active)] font-semibold text-[var(--text)]'
                  : 'font-normal text-[var(--text-secondary)] hover:text-[var(--text)] hover:bg-[var(--surface-hover)]'
              }`}
            >
              {/* Signature Windows 11 3px vertical rounded accent pill */}
              {active && (
                <span
                  aria-hidden="true"
                  className="absolute left-0 top-1/2 -translate-y-1/2 w-[3px] h-4 rounded-full bg-[var(--accent)]"
                />
              )}
              <Icon
                className={`w-[17px] h-[17px] shrink-0 transition-colors ${
                  active
                    ? 'text-[var(--accent)]'
                    : 'text-[var(--text-muted)] group-hover:text-[var(--text)]'
                }`}
              />
              {!isCompact && <span className="truncate">{label}</span>}
            </button>
          )
        })}
      </nav>

      {/* Bottom account & collapse footer */}
      <div className={`border-t border-[var(--border)] space-y-1.5 shrink-0 ${isCompact ? 'px-1.5 sm:px-2.5 py-2.5' : 'p-2.5'}`}>
        {!isCompact ? (
          <div className="flex items-center justify-between gap-2 px-2 py-1.5 rounded-md bg-[var(--surface-subtle)] border border-[var(--border)]">
            <div className="flex items-center gap-2 min-w-0">
              <div className="w-6 h-6 rounded-full bg-[var(--accent-soft)] border border-[var(--accent-subtle-border)] text-[var(--accent-text)] text-[11px] font-semibold flex items-center justify-center shrink-0 uppercase">
                {(username || 'A').slice(0, 1)}
              </div>
              <span className="truncate text-xs font-medium text-[var(--text)]">{username}</span>
            </div>
            <span className="px-1.5 py-0.5 rounded bg-[var(--surface-2)] text-[var(--text-secondary)] font-mono text-[10px] shrink-0 tabular-nums">
              {baseCurrency}
            </span>
          </div>
        ) : (
          <div
            title={`${username} · ${baseCurrency}`}
            className="mx-auto w-7 h-7 rounded-full bg-[var(--accent-soft)] border border-[var(--accent-subtle-border)] text-[var(--accent-text)] text-[11px] font-semibold flex items-center justify-center uppercase"
          >
            {(username || 'A').slice(0, 1)}
          </div>
        )}

        <div className={`flex items-center ${isCompact ? 'flex-col gap-1' : 'gap-1'}`}>
          <button
            type="button"
            onClick={onLogout}
            title={isCompact ? t('logout') : undefined}
            className={`flex items-center rounded-md text-xs font-medium text-[var(--text-muted)] hover:text-red-600 dark:hover:text-red-400 hover:bg-red-500/10 transition-colors cursor-pointer ${
              isCompact ? 'justify-center w-8 h-8' : 'flex-1 gap-2 px-2.5 py-1.5'
            }`}
          >
            <LogOut className="w-3.5 h-3.5 shrink-0" />
            {!isCompact && <span>{t('logout')}</span>}
          </button>

          {!isNarrow && (
            <button
              type="button"
              onClick={() => setCollapsed((c) => !c)}
              title={isCompact ? t('layout.expandSidebar') : t('layout.collapseSidebar')}
              aria-label={isCompact ? t('layout.expandNavAria') : t('layout.collapseNavAria')}
              className="flex items-center justify-center w-8 h-8 rounded-md text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-hover)] transition-colors cursor-pointer shrink-0"
            >
              {isCompact ? (
                <PanelLeftOpen className="w-3.5 h-3.5" />
              ) : (
                <PanelLeftClose className="w-3.5 h-3.5" />
              )}
            </button>
          )}
        </div>
      </div>
    </div>
  )

  return (
    <div className="flex h-dvh overflow-hidden mica-bg text-[var(--text)]">
      {/* Docked Windows 11 NavigationView Sidebar (md+ only; mobile uses bottom tab bar) */}
      <aside
        className={`hidden md:flex flex-col shrink-0 border-r border-[var(--border)] acrylic transition-[width] duration-180 ease-out ${
          isCompact ? 'w-[60px] lg:w-[64px]' : 'w-[236px]'
        }`}
      >
        {renderSidebarContent()}
      </aside>

      {/* Main Content Area */}
      <div className="flex-1 flex flex-col min-w-0 overflow-hidden">
        {/* Acrylic Header Bar */}
        <header className="h-12 sm:h-14 border-b border-[var(--border)] acrylic flex items-center justify-between gap-2 sm:gap-3 px-2.5 sm:px-4 lg:px-6 shrink-0 z-20">
          <div className="flex items-center gap-2 sm:gap-2.5 min-w-0 flex-1">
            <button
              type="button"
              onClick={handleLogoClick}
              title="RedTeaBill"
              className="md:hidden inline-flex items-center shrink-0 cursor-pointer"
            >
              <span className={logoPop ? 'animate-fluent-pop inline-flex' : 'inline-flex'}>
                <BrandLogo small />
              </span>
            </button>
            <activeNav.icon className="hidden md:block w-4 h-4 text-[var(--accent)] shrink-0" />
            <h1 className="text-[14.5px] sm:text-[15px] font-semibold tracking-tight text-[var(--text)] truncate">
              {t(activeNav.labelKey)}
            </h1>
          </div>

          <div className="flex items-center gap-1 sm:gap-1.5 shrink-0">
            {aiQAEnabled && onOpenAIAsk && (
              <button
                type="button"
                onClick={onOpenAIAsk}
                className="btn-secondary text-xs !h-8 !min-h-0 !py-0 !px-2 sm:!px-3 whitespace-nowrap shrink-0"
                title={t('common.aiAsk.triggerBtn')}
              >
                <Sparkles className="w-3.5 h-3.5 shrink-0 text-violet-500" />
                <span className="hidden sm:inline">{t('common.aiAsk.triggerBtn')}</span>
              </button>
            )}
            <button
              type="button"
              onClick={onSyncAll}
              disabled={syncing}
              className="btn-secondary text-xs !h-8 !min-h-0 !py-0 !px-2 sm:!px-3 whitespace-nowrap shrink-0"
              title={t('syncAll')}
            >
              <RefreshCw className={`w-3.5 h-3.5 shrink-0 ${syncing ? 'animate-spin text-[var(--accent)]' : ''}`} />
              <span className="hidden sm:inline">{syncing ? t('syncing') : t('syncAll')}</span>
            </button>
            <button
              type="button"
              onClick={onToggleLang}
              className="btn-subtle text-xs !h-8 !py-0 !px-2 sm:!px-2.5 whitespace-nowrap shrink-0 border border-transparent hover:border-[var(--border)]"
              title={t('layout.switchLangTitle')}
            >
              <Languages className="w-3.5 h-3.5 shrink-0" />
              <span className="font-medium">{LOCALES[getNextLang(lang)].shortLabel}</span>
            </button>
            <button
              type="button"
              onClick={onToggleDark}
              className="btn-subtle !h-8 !w-8 !p-0 shrink-0 border border-transparent hover:border-[var(--border)]"
              title={dark ? t('layout.lightModeTitle') : t('layout.darkModeTitle')}
            >
              {dark ? (
                <Sun className="w-4 h-4 text-amber-400" />
              ) : (
                <Moon className="w-4 h-4 text-[var(--text-secondary)]" />
              )}
            </button>
            {/* Mobile compact account avatar + popover */}
            <div ref={accountMenuRef} className="relative md:hidden shrink-0">
              <button
                type="button"
                onClick={() => setAccountOpen((v) => !v)}
                aria-expanded={accountOpen}
                aria-label={username}
                className="w-7 h-7 rounded-full bg-[var(--accent-soft)] border border-[var(--accent-subtle-border)] text-[var(--accent-text)] text-[11px] font-semibold flex items-center justify-center uppercase cursor-pointer"
              >
                {(username || 'A').slice(0, 1)}
              </button>
              {accountOpen && (
                <div
                  style={{
                    backgroundColor: 'var(--surface-dialog)',
                    boxShadow: 'var(--shadow-16)',
                  }}
                  className="absolute right-0 top-10 w-60 rounded-xl border border-[var(--border)] p-2 space-y-1.5 z-50 backdrop-blur-2xl"
                >
                  <div className="flex items-center justify-between gap-2 px-2 py-1.5 rounded-lg bg-[var(--surface-subtle)] border border-[var(--border)]">
                    <span className="text-xs font-medium text-[var(--text)] truncate">
                      {username}
                    </span>
                    <span className="px-1.5 py-0.5 rounded bg-[var(--surface-2)] text-[var(--text-secondary)] font-mono text-[10px] shrink-0 tabular-nums">
                      {baseCurrency}
                    </span>
                  </div>
                  <button
                    type="button"
                    onClick={() => {
                      setAccountOpen(false)
                      onLogout()
                    }}
                    className="w-full flex items-center gap-2 px-2.5 py-1.5 rounded-lg text-xs font-medium text-red-600 dark:text-red-400 hover:bg-red-500/10 transition-colors cursor-pointer"
                  >
                    <LogOut className="w-3.5 h-3.5 shrink-0" />
                    <span>{t('logout')}</span>
                  </button>
                  <AppFooter
                    lang={lang}
                    appInfo={appInfo}
                    variant="menu"
                    onLinkClick={() => setAccountOpen(false)}
                  />
                </div>
              )}
            </div>
          </div>
        </header>

        <main className="flex-1 overflow-y-auto overflow-x-hidden main-scroll px-2.5 py-2.5 sm:px-4 sm:py-4 lg:px-6 lg:py-5">
          <div className="max-w-7xl mx-auto md:min-h-full flex flex-col min-w-0">
            <div className="flex-1 space-y-3.5 sm:space-y-4 min-w-0">{children}</div>
            <div className="hidden md:block">
              <AppFooter lang={lang} appInfo={appInfo} />
            </div>
            {page === 'settings' && (
              <div className="md:hidden">
                <AppFooter lang={lang} appInfo={appInfo} variant="mobile-settings" />
              </div>
            )}
          </div>
        </main>

        {/* Mobile Bottom Navigation Bar */}
        <nav
          aria-label="Primary"
          className="md:hidden shrink-0 border-t border-[var(--border)] acrylic pb-[env(safe-area-inset-bottom)] z-10"
        >
          <div className="grid grid-cols-5 h-[52px]">
            {navItems.map((item) => {
              const Icon = item.icon
              const active = page === item.key
              return (
                <button
                  key={item.key}
                  type="button"
                  onClick={() => onNavigate(item.key)}
                  aria-current={active ? 'page' : undefined}
                  className={`relative flex flex-col items-center justify-center gap-0.5 transition-colors cursor-pointer min-w-0 ${
                    active ? 'text-[var(--accent)] font-semibold' : 'text-[var(--text-muted)]'
                  }`}
                >
                  {active && (
                    <span
                      aria-hidden="true"
                      className="absolute top-0 left-1/2 -translate-x-1/2 w-6 h-[2.5px] rounded-full bg-[var(--accent)]"
                    />
                  )}
                  <Icon className="w-[18px] h-[18px] shrink-0" />
                  <span className="text-[10px] leading-tight truncate max-w-full px-1">
                    {t(item.shortLabelKey)}
                  </span>
                </button>
              )
            })}
          </div>
        </nav>
      </div>
    </div>
  )
}
