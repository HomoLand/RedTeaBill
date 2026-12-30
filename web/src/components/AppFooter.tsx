import React from 'react'
import { createTranslator, type Lang } from '../i18n'

export interface AppInfo {
  version: string
  commit?: string
  build_date?: string
  repo_url: string
  license: string
  license_url: string
  copyright: string
}

export const DEFAULT_APP_INFO: AppInfo = {
  version: 'dev',
  repo_url: 'https://github.com/HomoLand/RedTeaBill',
  license: 'MITNC-1.0',
  license_url: 'https://github.com/HomoLand/RedTeaBill/blob/main/LICENSE',
  copyright: '© 2027 RedTeaBill Contributors',
}

interface AppFooterProps {
  lang: Lang
  appInfo?: Partial<AppInfo> | null
  variant?: 'default' | 'compact' | 'mobile-settings' | 'menu'
  onLinkClick?: () => void
}

const RELEASE_TAG_RE = /^v?\d+\.\d+\.\d+([-.][0-9A-Za-z.+]+)?$/
const SEMVER_START_RE = /^\d+\.\d+/
const COMMIT_HEX_RE = /^[0-9a-f]{7,40}$/i

function isSafeHttpUrl(raw?: string): boolean {
  if (!raw) return false
  try {
    const u = new URL(raw)
    return u.protocol === 'https:' || u.protocol === 'http:'
  } catch {
    return false
  }
}

function getRepoSlug(rawUrl: string): string {
  try {
    const u = new URL(rawUrl)
    const slug = u.pathname.replace(/^\/+|\/+$/g, '')
    return slug || 'GitHub'
  } catch {
    return 'GitHub'
  }
}

function pickNonEmpty(value: string | undefined, fallback: string): string {
  const trimmed = value?.trim()
  return trimmed ? trimmed : fallback
}

const GitHubMark: React.FC<{ className?: string }> = ({ className = 'w-3.5 h-3.5 shrink-0' }) => (
  <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true" className={className}>
    <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27s1.36.09 2 .27c1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z" />
  </svg>
)

export const AppFooter: React.FC<AppFooterProps> = ({
  lang,
  appInfo,
  variant = 'default',
  onLinkClick,
}) => {
  const { t } = createTranslator(lang)

  const rawVersion = pickNonEmpty(appInfo?.version, DEFAULT_APP_INFO.version)
  const rawCommit = appInfo?.commit?.trim() || ''
  const shortCommit = rawCommit.length > 7 ? rawCommit.slice(0, 7) : rawCommit
  const repoUrl = pickNonEmpty(appInfo?.repo_url, DEFAULT_APP_INFO.repo_url)
  const license = pickNonEmpty(appInfo?.license, DEFAULT_APP_INFO.license)
  const licenseUrl = pickNonEmpty(appInfo?.license_url, DEFAULT_APP_INFO.license_url)
  const copyright = pickNonEmpty(appInfo?.copyright, DEFAULT_APP_INFO.copyright)

  const safeRepoUrl = isSafeHttpUrl(repoUrl) ? repoUrl.replace(/\/+$/, '') : ''
  const safeLicenseUrl = isSafeHttpUrl(licenseUrl) ? licenseUrl : ''

  const normalizedVersion = SEMVER_START_RE.test(rawVersion) ? `v${rawVersion}` : rawVersion
  const versionLabel =
    normalizedVersion === 'dev' && shortCommit ? `dev-${shortCommit}` : normalizedVersion

  let versionHref = ''
  if (safeRepoUrl) {
    if (RELEASE_TAG_RE.test(rawVersion)) {
      const tag = rawVersion.startsWith('v') ? rawVersion : `v${rawVersion}`
      versionHref = `${safeRepoUrl}/releases/tag/${encodeURIComponent(tag)}`
    } else if (COMMIT_HEX_RE.test(rawCommit)) {
      versionHref = `${safeRepoUrl}/commit/${rawCommit}`
    } else {
      versionHref = safeRepoUrl
    }
  }

  const repoSlug = safeRepoUrl ? getRepoSlug(safeRepoUrl) : 'GitHub'

  const linkClass =
    'inline-flex items-center gap-1 rounded px-1 -mx-1 py-0.5 transition-colors hover:text-[var(--text)] focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]/50'

  const versionNode = versionHref ? (
    <a
      href={versionHref}
      target="_blank"
      rel="noopener noreferrer"
      onClick={onLinkClick}
      className={`${linkClass} font-mono tabular-nums`}
    >
      {versionLabel}
    </a>
  ) : (
    <span className="font-mono tabular-nums">{versionLabel}</span>
  )

  const licenseNode = safeLicenseUrl ? (
    <a
      href={safeLicenseUrl}
      target="_blank"
      rel="noopener noreferrer"
      onClick={onLinkClick}
      className={linkClass}
    >
      {license}
    </a>
  ) : (
    <span>{license}</span>
  )

  const repoNode = safeRepoUrl ? (
    <a
      href={safeRepoUrl}
      target="_blank"
      rel="noopener noreferrer"
      onClick={onLinkClick}
      className={linkClass}
    >
      <GitHubMark className={variant === 'menu' ? 'w-3 h-3 shrink-0' : 'w-3.5 h-3.5 shrink-0'} />
      {variant === 'default' ? (
        <>
          <span className="hidden sm:inline">{repoSlug}</span>
          <span className="sm:hidden">GitHub</span>
        </>
      ) : (
        <span>GitHub</span>
      )}
    </a>
  ) : null

  const metaLinks = (
    <div className="flex flex-wrap items-center justify-center gap-x-2 gap-y-0.5">
      {versionNode}
      <span aria-hidden="true" className="opacity-45">
        ·
      </span>
      {licenseNode}
      {repoNode && (
        <>
          <span aria-hidden="true" className="opacity-45">
            ·
          </span>
          {repoNode}
        </>
      )}
    </div>
  )

  if (variant === 'menu') {
    return (
      <div className="pt-2 mt-1 border-t border-[var(--border)] px-1.5 pb-0.5 space-y-1 text-[10.5px] text-[var(--text-muted)]">
        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
          {versionNode}
          <span aria-hidden="true" className="opacity-45">
            ·
          </span>
          {licenseNode}
          {repoNode && (
            <>
              <span aria-hidden="true" className="opacity-45">
                ·
              </span>
              {repoNode}
            </>
          )}
        </div>
        <div className="opacity-80 leading-snug">{copyright}</div>
      </div>
    )
  }

  if (variant === 'mobile-settings') {
    return (
      <footer
        aria-label={t('footer.ariaLabel')}
        className="mt-5 pt-2 pb-3 flex flex-col items-center gap-1 text-[11px] text-[var(--text-muted)] text-center"
      >
        {metaLinks}
        <div className="opacity-80">{copyright}</div>
      </footer>
    )
  }

  if (variant === 'compact') {
    return (
      <footer
        aria-label={t('footer.ariaLabel')}
        className="relative z-10 mt-4 w-full max-w-[420px] flex flex-col items-center gap-1 text-[11px] text-[var(--text-muted)] text-center"
      >
        {metaLinks}
        <div className="opacity-85">{copyright}</div>
      </footer>
    )
  }

  return (
    <footer
      aria-label={t('footer.ariaLabel')}
      className="mt-6 sm:mt-8 pt-3.5 pb-1.5 border-t border-[var(--border)] flex flex-col sm:flex-row items-center sm:justify-between gap-1.5 sm:gap-4 text-[11px] text-[var(--text-muted)]"
    >
      <div className="text-center sm:text-left">{copyright}</div>
      {metaLinks}
    </footer>
  )
}
