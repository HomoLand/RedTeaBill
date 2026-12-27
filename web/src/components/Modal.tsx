import React, { useEffect } from 'react'
import { X } from 'lucide-react'

interface ModalProps {
  open: boolean
  title: string
  subtitle?: string
  onClose: () => void
  maxWidth?: string
  footer?: React.ReactNode
  children: React.ReactNode
}

export const Modal: React.FC<ModalProps> = ({
  open,
  title,
  subtitle,
  onClose,
  maxWidth = 'max-w-2xl',
  footer,
  children,
}) => {
  useEffect(() => {
    if (!open) return
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        onClose()
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [open, onClose])

  if (!open) return null

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-2.5 sm:p-4"
      role="dialog"
      aria-modal="true"
      aria-label={title}
    >
      {/* Fluent Acrylic Scrim */}
      <div
        className="fixed inset-0 bg-black/38 dark:bg-black/58 backdrop-blur-md animate-fluent-fade"
        onClick={onClose}
      />

      {/* WinUI 3 ContentDialog Surface */}
      <div
        style={{
          backgroundColor: 'var(--surface-dialog)',
          boxShadow: 'var(--shadow-28)',
        }}
        className={`relative z-10 w-full ${maxWidth} max-h-[92dvh] flex flex-col rounded-xl border border-[var(--border-strong)] backdrop-blur-2xl overflow-hidden animate-fluent-dialog`}
      >
        <div className="flex items-start justify-between gap-3 sm:gap-4 px-4 py-3 sm:px-5 sm:py-4 border-b border-[var(--border)] shrink-0">
          <div className="min-w-0">
            <h3 className="font-semibold text-[15px] leading-snug text-[var(--text)] truncate">
              {title}
            </h3>
            {subtitle && (
              <p className="mt-0.5 text-xs text-[var(--text-muted)] leading-relaxed">
                {subtitle}
              </p>
            )}
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close dialog"
            className="shrink-0 p-1.5 -mr-1 -mt-0.5 rounded-md text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-hover)] active:bg-[var(--surface-active)] transition-colors cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="flex-1 overflow-y-auto overflow-x-hidden p-4 sm:p-5">{children}</div>

        {footer && (
          <div className="px-4 py-3 sm:px-5 sm:py-3.5 border-t border-[var(--border)] bg-[var(--surface-subtle)] shrink-0 flex flex-wrap items-center justify-end gap-2">
            {footer}
          </div>
        )}
      </div>
    </div>
  )
}
