import React, { useRef, useState } from 'react'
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
  Menu,
  X,
  PanelLeftClose,
  PanelLeftOpen,
} from 'lucide-react'
import { Lang, translate } from '../i18n/dict'
import type { ToastFn } from './FluentUI'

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
  onLogout: () => void
  onToast?: ToastFn
  children: React.ReactNode
}

const navItems: { key: PageKey; labelKey: string; icon: React.ComponentType<{ className?: string }> }[] = [
  { key: 'dashboard', labelKey: 'navDashboard', icon: LayoutDashboard },
  { key: 'subscriptions', labelKey: 'navSubscriptions', icon: Layers },
  { key: 'calendar', labelKey: 'navCalendar', icon: CalendarDays },
  { key: 'infra', labelKey: 'navInfra', icon: Gauge },
  { key: 'settings', labelKey: 'navSettings', icon: Settings },
]

const SIP_QUOTES_ZH = [
  '（递上一杯冰红茶）看账单别太焦虑，先喝口茶缓一缓',
  '这杯红茶有点昏睡效果，但云账单会让你瞬间清醒',
  '114514？放心，这个月的账单还没到那个数',
  '红茶可以续杯，按量实例忘记关可就真扣钱了',
  '压力马斯内！先喝一口冰红茶压压惊',
  '运维的快乐很简单：账单没暴涨，冰箱里还有冰红茶',
  '小声提醒：再点几下账单也不会自动打折哦',
  '喝口红茶休息一下，顺便检查有没有吃灰的订阅',
]

const SIP_QUOTES_EN = [
  '(Hands you an iced RedTea) Take a sip, bills can wait a second',
  'Sleepy RedTea vibes, until the cloud invoice wakes you right up',
  '114514? Relax, this month’s bill is nowhere near that number',
  'Free refills on tea—not on forgotten on-demand instances',
  'Steady on! Have a cold RedTea before checking the total',
  'Simple ops joy: flat cloud spend and iced tea in the fridge',
  'Psst: clicking the cup won’t magically apply a promo code',
  'Grab a sip and maybe spot a dusty subscription to cancel',
]

const DEEP_SIP_QUOTES_ZH = [
  '24岁，是运维，正在核对本月的云账单...',
  '隐藏成就解锁：连点红茶杯（预算 +0，心情 +114）',
  '好时代来临力！（指本月终于没忘关测试机器）',
  '杯子都被你点烫了，不如去看看有没有能省下几瓶红茶的闲置订阅',
  '哼哼啊啊啊！再点下去红茶要溢出到 Prometheus 了',
  '已进入深度喝茶模式：续费日历暂时眼不见为净 5 秒',
]

const DEEP_SIP_QUOTES_EN = [
  '24yo sysadmin carefully auditing this month’s cloud bills...',
  'Achievement unlocked: Cup Clicker (Budget +0, Mood +114)',
  'Good times are here! (Remembered to stop the test VM)',
  'The cup is getting warm—time to trim an idle subscription?',
  'Easy there! Keep clicking and tea will spill into Prometheus',
  'Deep tea mode active: ignoring the renewal calendar for 5s',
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
  onLogout,
  onToast,
  children,
}) => {
  const [mobileOpen, setMobileOpen] = useState(false)
  const [collapsed, setCollapsed] = useState(false)
  const [logoPop, setLogoPop] = useState(false)
  const sipCountRef = useRef(0)
  const sipTimerRef = useRef<number | null>(null)
  const lastSipIdxRef = useRef(-1)
  const lastDeepIdxRef = useRef(-1)
  const t = (k: string) => translate(lang, k)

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
        const pool = lang === 'zh' ? DEEP_SIP_QUOTES_ZH : DEEP_SIP_QUOTES_EN
        const idx = pickRandomIndex(pool.length, lastDeepIdxRef.current)
        lastDeepIdxRef.current = idx
        msg = pool[idx]
      } else {
        const pool = lang === 'zh' ? SIP_QUOTES_ZH : SIP_QUOTES_EN
        const idx = pickRandomIndex(pool.length, lastSipIdxRef.current)
        lastSipIdxRef.current = idx
        msg = pool[idx]
      }
      onToast?.(msg, 'info')
    }
  }

  const activeNav = navItems.find((n) => n.key === page) || navItems[0]

  const renderSidebarContent = (isCompact: boolean, isMobile: boolean) => (
    <div className="flex flex-col h-full">
      {/* Brand header + subtle teacup easter egg */}
      <div
        className={`flex items-center border-b border-[var(--border)] shrink-0 h-14 ${
          isCompact ? 'justify-center px-2' : 'gap-2.5 px-4'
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
        {isMobile && (
          <button
            type="button"
            onClick={() => setMobileOpen(false)}
            aria-label="Close menu"
            className="p-1.5 rounded-md text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-hover)] cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        )}
      </div>

      {/* Windows 11 NavigationView list */}
      <nav className={`flex-1 py-3 space-y-0.5 overflow-y-auto ${isCompact ? 'px-2' : 'px-2.5'}`}>
        {navItems.map((item) => {
          const Icon = item.icon
          const active = page === item.key
          const label = t(item.labelKey)
          return (
            <button
              key={item.key}
              type="button"
              title={isCompact ? label : undefined}
              onClick={() => {
                onNavigate(item.key)
                setMobileOpen(false)
              }}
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
      <div className="p-2.5 border-t border-[var(--border)] space-y-1.5 shrink-0">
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
              isCompact ? 'justify-center w-9 h-8' : 'flex-1 gap-2 px-2.5 py-1.5'
            }`}
          >
            <LogOut className="w-3.5 h-3.5 shrink-0" />
            {!isCompact && <span>{t('logout')}</span>}
          </button>

          {!isMobile && (
            <button
              type="button"
              onClick={() => setCollapsed((c) => !c)}
              title={
                isCompact
                  ? lang === 'zh'
                    ? '展开导航栏'
                    : 'Expand sidebar'
                  : lang === 'zh'
                    ? '收起导航栏'
                    : 'Collapse sidebar'
              }
              aria-label={isCompact ? 'Expand navigation' : 'Collapse navigation'}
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
    <div className="flex h-screen overflow-hidden mica-bg text-[var(--text)]">
      {/* Desktop Windows 11 NavigationView Sidebar */}
      <aside
        className={`hidden lg:flex lg:flex-col shrink-0 border-r border-[var(--border)] acrylic transition-[width] duration-180 ease-out ${
          collapsed ? 'lg:w-[64px]' : 'lg:w-[260px]'
        }`}
      >
        {renderSidebarContent(collapsed, false)}
      </aside>

      {/* Mobile Acrylic Drawer */}
      {mobileOpen && (
        <div className="fixed inset-0 z-50 lg:hidden flex">
          <div
            className="fixed inset-0 bg-black/40 backdrop-blur-sm animate-fluent-fade"
            onClick={() => setMobileOpen(false)}
          />
          <aside
            style={{
              backgroundColor: 'var(--surface-dialog)',
              boxShadow: 'var(--shadow-28)',
            }}
            className="relative z-10 w-[264px] max-w-[82vw] border-r border-[var(--border-strong)] backdrop-blur-2xl h-full"
          >
            {renderSidebarContent(false, true)}
          </aside>
        </div>
      )}

      {/* Main Content Area */}
      <div className="flex-1 flex flex-col min-w-0 overflow-hidden">
        {/* Acrylic Header Bar */}
        <header className="h-14 border-b border-[var(--border)] acrylic flex items-center justify-between gap-2 sm:gap-3 px-3 sm:px-4 lg:px-6 shrink-0 z-10">
          <div className="flex items-center gap-2 sm:gap-2.5 min-w-0 flex-1">
            <button
              type="button"
              onClick={() => setMobileOpen(true)}
              className="lg:hidden shrink-0 p-1.5 -ml-1 rounded-md text-[var(--text-secondary)] hover:text-[var(--text)] hover:bg-[var(--surface-hover)] cursor-pointer"
              aria-label="Open menu"
            >
              <Menu className="w-5 h-5" />
            </button>
            <activeNav.icon className="hidden sm:block w-4 h-4 text-[var(--accent)] shrink-0" />
            <h1 className="text-[14.5px] sm:text-[15px] font-semibold tracking-tight text-[var(--text)] truncate">
              {t(activeNav.labelKey)}
            </h1>
          </div>

          <div className="flex items-center gap-1 sm:gap-1.5 shrink-0">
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
              title={lang === 'zh' ? 'Switch to English' : '切换为中文'}
            >
              <Languages className="w-3.5 h-3.5 shrink-0" />
              <span className="font-medium">{lang === 'zh' ? 'EN' : '中'}</span>
            </button>
            <button
              type="button"
              onClick={onToggleDark}
              className="btn-subtle !h-8 !w-8 !p-0 shrink-0 border border-transparent hover:border-[var(--border)]"
              title={dark ? (lang === 'zh' ? '切换浅色主题' : 'Light mode') : lang === 'zh' ? '切换深色主题' : 'Dark mode'}
            >
              {dark ? (
                <Sun className="w-4 h-4 text-amber-400" />
              ) : (
                <Moon className="w-4 h-4 text-[var(--text-secondary)]" />
              )}
            </button>
          </div>
        </header>

        <main className="flex-1 overflow-y-auto main-scroll px-4 py-5 lg:px-7 lg:py-6">
          <div className="max-w-7xl mx-auto space-y-5">{children}</div>
        </main>
      </div>
    </div>
  )
}
