import React, { useId, useState, useRef, useEffect, useCallback } from 'react'
import { createPortal } from 'react-dom'
import {
  Info,
  CheckCircle2,
  AlertTriangle,
  XCircle,
  X,
  Loader2,
  ChevronDown,
  Check,
} from 'lucide-react'
import { Modal } from './Modal'

export type ToastFn = (text: string, variant?: 'info' | 'success' | 'warning' | 'error') => void

/* -------------------------------------------------------------------------- */
/*                                FluentToggle                                */
/* -------------------------------------------------------------------------- */

export interface FluentToggleProps {
  checked: boolean
  onChange: (checked: boolean) => void
  label?: string
  description?: string
  disabled?: boolean
  id?: string
}

export const FluentToggle: React.FC<FluentToggleProps> = ({
  checked,
  onChange,
  label,
  description,
  disabled = false,
  id,
}) => {
  const autoId = useId()
  const switchId = id || autoId

  const hasDescription = Boolean(description)

  return (
    <div
      className={`inline-flex min-w-0 max-w-full ${hasDescription ? 'items-start' : 'items-center'} gap-2.5 select-none ${
        disabled ? 'opacity-50 cursor-not-allowed' : ''
      }`}
    >
      <button
        id={switchId}
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={() => {
          if (!disabled) onChange(!checked)
        }}
        className={`group relative ${hasDescription ? 'mt-0.5' : ''} inline-flex h-5 w-10 shrink-0 items-center rounded-full border transition-all duration-150 focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)] focus-visible:ring-offset-1 focus-visible:ring-offset-transparent ${
          disabled ? 'cursor-not-allowed' : 'cursor-pointer'
        } ${
          checked
            ? 'border-[var(--accent)] bg-[var(--accent)] hover:bg-[var(--accent-hover)]'
            : 'border-[var(--text-muted)]/70 bg-transparent hover:bg-[var(--surface-hover)]'
        }`}
      >
        <span
          className={`pointer-events-none block rounded-full transition-all duration-150 ${
            checked
              ? 'h-3 w-3 translate-x-[22px] bg-white group-hover:scale-110'
              : 'h-3 w-3 translate-x-[3px] bg-[var(--text-muted)] group-hover:scale-110 group-hover:bg-[var(--text)]'
          }`}
        />
      </button>

      {(label || description) && (
        <label
          htmlFor={switchId}
          className={`min-w-0 leading-snug ${disabled ? 'cursor-not-allowed' : 'cursor-pointer'}`}
        >
          {label && (
            <div className="text-[13px] font-medium text-[var(--text)] break-words">{label}</div>
          )}
          {description && (
            <div className="text-[11px] text-[var(--text-muted)] mt-0.5 break-words">{description}</div>
          )}
        </label>
      )}
    </div>
  )
}

/* -------------------------------------------------------------------------- */
/*                                 FluentPivot                                */
/* -------------------------------------------------------------------------- */

export interface FluentPivotItem<T extends string = string> {
  key: T
  label: string
  count?: number
  icon?: React.ComponentType<{ className?: string }>
}

export interface FluentPivotProps<T extends string = string> {
  items: FluentPivotItem<T>[]
  activeKey: T
  onChange: (key: T) => void
  className?: string
}

export function FluentPivot<T extends string>({
  items,
  activeKey,
  onChange,
  className = '',
}: FluentPivotProps<T>) {
  return (
    <div
      role="tablist"
      className={`flex items-center gap-0.5 sm:gap-1 max-w-full overflow-x-auto no-scrollbar border-b border-[var(--border)] ${className}`}
    >
      {items.map((item) => {
        const Icon = item.icon
        const active = item.key === activeKey
        return (
          <button
            key={item.key}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(item.key)}
            className={`relative shrink-0 inline-flex items-center gap-1.5 whitespace-nowrap px-2 sm:px-3 py-2 sm:py-2.5 text-xs sm:text-[13px] rounded-md transition-colors cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]/60 ${
              active
                ? 'font-semibold text-[var(--text)]'
                : 'font-medium text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-hover)]'
            }`}
          >
            {Icon && (
              <Icon
                className={`w-3.5 h-3.5 shrink-0 ${
                  active ? 'text-[var(--accent)]' : 'opacity-75'
                }`}
              />
            )}
            <span>{item.label}</span>
            {typeof item.count === 'number' && (
              <span
                className={`tabular-nums rounded-full px-1.5 py-[0.5px] text-[10px] font-semibold leading-tight ${
                  active
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-text)]'
                    : 'bg-[var(--surface-2)] text-[var(--text-muted)]'
                }`}
              >
                {item.count}
              </span>
            )}
            {active && (
              <span
                aria-hidden="true"
                className="absolute bottom-0 left-2 right-2 sm:left-2.5 sm:right-2.5 h-[2.5px] sm:h-[3px] rounded-full bg-[var(--accent)]"
              />
            )}
          </button>
        )
      })}
    </div>
  )
}

/* -------------------------------------------------------------------------- */
/*                                FluentSelect                                */
/* -------------------------------------------------------------------------- */

export interface FluentSelectOption<T extends string = string> {
  value: T
  label: string
  description?: string
}

export interface FluentSelectProps<T extends string = string> {
  value: T
  onChange: (value: T) => void
  options: FluentSelectOption<T>[]
  placeholder?: string
  disabled?: boolean
  className?: string
  size?: 'sm' | 'md'
  ariaLabel?: string
  title?: string
}

interface MenuCoords {
  top?: number
  bottom?: number
  left: number
  minWidth: number
  maxHeight: number
}

export function FluentSelect<T extends string = string>({
  value,
  onChange,
  options,
  placeholder = 'Select...',
  disabled = false,
  className = '',
  size = 'md',
  ariaLabel,
  title,
}: FluentSelectProps<T>) {
  const [open, setOpen] = useState(false)
  const [highlightIdx, setHighlightIdx] = useState(-1)
  const [coords, setCoords] = useState<MenuCoords | null>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const optionRefs = useRef<(HTMLButtonElement | null)[]>([])
  const listboxId = useId()

  const selectedIdx = options.findIndex((o) => o.value === value)
  const selectedOpt = selectedIdx >= 0 ? options[selectedIdx] : undefined

  const updatePosition = useCallback(() => {
    const el = triggerRef.current
    if (!el) return
    const rect = el.getBoundingClientRect()
    const viewportW = window.innerWidth
    const viewportH = window.innerHeight
    const gap = 4
    const estHeight = Math.min(240, options.length * 36 + 12)
    const spaceBelow = viewportH - rect.bottom - gap - 8
    const spaceAbove = rect.top - gap - 8
    const openUp = spaceBelow < estHeight && spaceAbove > spaceBelow
    const maxHeight = Math.max(120, Math.min(240, openUp ? spaceAbove : spaceBelow))
    const minWidth = Math.min(Math.max(rect.width, 140), viewportW - 16)
    const left = Math.max(8, Math.min(rect.left, viewportW - minWidth - 8))

    setCoords(
      openUp
        ? { bottom: viewportH - rect.top + gap, left, minWidth, maxHeight }
        : { top: rect.bottom + gap, left, minWidth, maxHeight },
    )
  }, [options.length])

  useEffect(() => {
    if (!open) return
    updatePosition()
    setHighlightIdx(selectedIdx >= 0 ? selectedIdx : 0)

    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node
      if (triggerRef.current?.contains(target) || menuRef.current?.contains(target)) return
      setOpen(false)
    }
    const onResizeOrScroll = () => updatePosition()

    document.addEventListener('mousedown', onMouseDown)
    window.addEventListener('resize', onResizeOrScroll)
    window.addEventListener('scroll', onResizeOrScroll, true)
    return () => {
      document.removeEventListener('mousedown', onMouseDown)
      window.removeEventListener('resize', onResizeOrScroll)
      window.removeEventListener('scroll', onResizeOrScroll, true)
    }
  }, [open, selectedIdx, updatePosition])

  useEffect(() => {
    if (!open || highlightIdx < 0) return
    optionRefs.current[highlightIdx]?.scrollIntoView({ block: 'nearest' })
  }, [open, highlightIdx])

  const commit = (opt: FluentSelectOption<T>) => {
    onChange(opt.value)
    setOpen(false)
    triggerRef.current?.focus()
  }

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (disabled) return
    if (!open) {
      if (e.key === 'Enter' || e.key === ' ' || e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        setOpen(true)
      }
      return
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      setOpen(false)
      triggerRef.current?.focus()
    } else if (e.key === 'Tab') {
      setOpen(false)
    } else if (e.key === 'ArrowDown') {
      e.preventDefault()
      setHighlightIdx((i) => (options.length ? (i + 1) % options.length : -1))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setHighlightIdx((i) => (options.length ? (i - 1 + options.length) % options.length : -1))
    } else if (e.key === 'Home') {
      e.preventDefault()
      setHighlightIdx(0)
    } else if (e.key === 'End') {
      e.preventDefault()
      setHighlightIdx(Math.max(0, options.length - 1))
    } else if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      if (highlightIdx >= 0 && options[highlightIdx]) {
        commit(options[highlightIdx])
      }
    }
  }

  const hasWidthClass = /\b(?:w-|min-w-|max-w-|flex-1)/.test(className)

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        role="combobox"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listboxId : undefined}
        aria-label={ariaLabel}
        title={title}
        disabled={disabled}
        onClick={() => {
          if (!disabled) setOpen((v) => !v)
        }}
        onKeyDown={handleKeyDown}
        className={`group inline-flex min-w-0 max-w-full items-center justify-between gap-2 rounded-md border border-[var(--border)] border-b-[1.5px] border-b-[var(--border-input-bottom)] bg-[var(--surface-solid)] dark:bg-white/[0.055] text-left text-[var(--text)] outline-none whitespace-nowrap transition-all duration-120 hover:border-[var(--border-strong)] hover:border-b-[var(--border-input-bottom)] dark:hover:bg-white/[0.08] disabled:opacity-55 disabled:cursor-not-allowed cursor-pointer ${
          size === 'sm' ? 'h-8 px-2.5 text-xs' : 'h-9 px-3 text-sm'
        } ${
          open
            ? 'border-[var(--border-strong)] border-b-[var(--accent)] shadow-[inset_0_-1px_0_0_var(--accent)] dark:bg-[#141414]/82'
            : 'focus-visible:border-[var(--border-strong)] focus-visible:border-b-[var(--accent)] focus-visible:shadow-[inset_0_-1px_0_0_var(--accent)]'
        } ${hasWidthClass ? '' : 'w-full'} ${className}`}
      >
        <span
          className={`truncate ${selectedOpt ? 'text-[var(--text)]' : 'text-[var(--text-muted)]'}`}
        >
          {selectedOpt ? selectedOpt.label : placeholder}
        </span>
        <ChevronDown
          className={`w-3.5 h-3.5 shrink-0 text-[var(--text-muted)] transition-transform duration-150 ${
            open ? 'rotate-180 text-[var(--accent)]' : ''
          }`}
        />
      </button>

      {open &&
        coords &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            ref={menuRef}
            id={listboxId}
            role="listbox"
            style={{
              position: 'fixed',
              top: coords.top,
              bottom: coords.bottom,
              left: coords.left,
              minWidth: coords.minWidth,
              maxWidth: 'calc(100vw - 16px)',
              maxHeight: coords.maxHeight,
              backgroundColor: 'var(--surface-dialog)',
              boxShadow: 'var(--shadow-16)',
            }}
            className="z-[70] overflow-y-auto rounded-lg border border-[var(--border-strong)] p-1 backdrop-blur-xl ring-1 ring-black/[0.04] dark:ring-white/[0.06] animate-fluent-popover"
          >
            {options.length === 0 ? (
              <div className="px-3 py-2 text-xs text-[var(--text-muted)]">—</div>
            ) : (
              options.map((opt, idx) => {
                const active = opt.value === value
                const highlighted = idx === highlightIdx
                return (
                  <button
                    key={opt.value}
                    ref={(el) => {
                      optionRefs.current[idx] = el
                    }}
                    type="button"
                    role="option"
                    aria-selected={active}
                    onMouseEnter={() => setHighlightIdx(idx)}
                    onClick={() => commit(opt)}
                    className={`relative w-full flex items-center justify-between gap-2.5 rounded-md px-2.5 pl-3 py-1.5 text-left transition-colors cursor-pointer ${
                      active
                        ? 'bg-[var(--surface-active)] font-medium text-[var(--text)]'
                        : highlighted
                          ? 'bg-[var(--surface-hover)] text-[var(--text)]'
                          : 'text-[var(--text-secondary)] hover:bg-[var(--surface-hover)] hover:text-[var(--text)]'
                    }`}
                  >
                    {active && (
                      <span
                        aria-hidden="true"
                        className="absolute left-0.5 top-1/2 -translate-y-1/2 w-[3px] h-4 rounded-full bg-[var(--accent)]"
                      />
                    )}
                    <div className="min-w-0 flex-1">
                      <div className={size === 'sm' ? 'text-xs truncate' : 'text-[13px] truncate'}>
                        {opt.label}
                      </div>
                      {opt.description && (
                        <div className="text-[11px] text-[var(--text-muted)] truncate mt-0.5">
                          {opt.description}
                        </div>
                      )}
                    </div>
                    {active && <Check className="w-3.5 h-3.5 shrink-0 text-[var(--accent)]" />}
                  </button>
                )
              })
            )}
          </div>,
          document.body,
        )}
    </>
  )
}

/* -------------------------------------------------------------------------- */
/*                                FluentStepper                               */
/* -------------------------------------------------------------------------- */

export interface FluentStepperProps {
  steps: { key: string; label: string }[]
  currentIndex: number
  className?: string
}

export const FluentStepper: React.FC<FluentStepperProps> = ({
  steps,
  currentIndex,
  className = '',
}) => {
  return (
    <div className={`flex items-center w-full min-w-0 overflow-hidden select-none ${className}`} role="list">
      {steps.map((step, idx) => {
        const done = idx < currentIndex
        const active = idx === currentIndex
        return (
          <React.Fragment key={step.key}>
            <div className="flex items-center gap-1.5 sm:gap-2 min-w-0 shrink" role="listitem" aria-current={active ? 'step' : undefined}>
              <span
                className={`flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold tabular-nums transition-all ${
                  done
                    ? 'bg-[var(--accent)] text-white'
                    : active
                      ? 'bg-[var(--accent)] text-white ring-4 ring-[var(--accent-soft)]'
                      : 'border border-[var(--border-strong)] bg-[var(--surface-2)] text-[var(--text-muted)]'
                }`}
              >
                {done ? <Check className="w-3.5 h-3.5" /> : idx + 1}
              </span>
              <span
                className={`text-[11px] sm:text-xs truncate transition-colors ${
                  active
                    ? 'font-semibold text-[var(--text)]'
                    : done
                      ? 'font-medium text-[var(--text-secondary)]'
                      : 'font-normal text-[var(--text-muted)]'
                }`}
              >
                {step.label}
              </span>
            </div>
            {idx < steps.length - 1 && (
              <div
                aria-hidden="true"
                className={`mx-1.5 sm:mx-3 h-[1.5px] flex-1 min-w-[12px] sm:min-w-[24px] rounded-full transition-colors ${
                  done ? 'bg-[var(--accent)]' : 'bg-[var(--border-strong)]'
                }`}
              />
            )}
          </React.Fragment>
        )
      })}
    </div>
  )
}

/* -------------------------------------------------------------------------- */
/*                                FluentInfoBar                               */
/* -------------------------------------------------------------------------- */

export interface FluentInfoBarProps {
  intent?: 'info' | 'success' | 'warning' | 'error'
  title: string
  message?: React.ReactNode
  action?: React.ReactNode
  onDismiss?: () => void
  persistDismissKey?: string
  className?: string
}

const infoBarStyles: Record<
  NonNullable<FluentInfoBarProps['intent']>,
  {
    container: string
    iconColor: string
    Icon: React.ComponentType<{ className?: string }>
  }
> = {
  info: {
    container:
      'bg-sky-500/[0.08] border-sky-500/20 text-[var(--text)] dark:bg-sky-400/[0.1] dark:border-sky-400/25',
    iconColor: 'text-sky-600 dark:text-sky-400',
    Icon: Info,
  },
  success: {
    container:
      'bg-emerald-500/[0.09] border-emerald-500/25 text-[var(--text)] dark:bg-emerald-400/[0.11] dark:border-emerald-400/25',
    iconColor: 'text-emerald-600 dark:text-emerald-400',
    Icon: CheckCircle2,
  },
  warning: {
    container:
      'bg-amber-500/[0.1] border-amber-500/25 text-[var(--text)] dark:bg-amber-400/[0.12] dark:border-amber-400/28',
    iconColor: 'text-amber-600 dark:text-amber-400',
    Icon: AlertTriangle,
  },
  error: {
    container:
      'bg-red-500/[0.09] border-red-500/25 text-[var(--text)] dark:bg-red-400/[0.12] dark:border-red-400/30',
    iconColor: 'text-red-600 dark:text-red-400',
    Icon: XCircle,
  },
}

export const FluentInfoBar: React.FC<FluentInfoBarProps> = ({
  intent = 'info',
  title,
  message,
  action,
  onDismiss,
  persistDismissKey,
  className = '',
}) => {
  const { container, iconColor, Icon } = infoBarStyles[intent]
  const storageKey = persistDismissKey ? `rtb_notice_dismissed:${persistDismissKey}` : ''
  const [dismissed, setDismissed] = useState<boolean>(() => {
    if (!storageKey) return false
    try {
      return localStorage.getItem(storageKey) === '1'
    } catch {
      return false
    }
  })

  if (dismissed) return null

  const canDismiss = Boolean(onDismiss || persistDismissKey)
  const handleDismiss = () => {
    if (storageKey) {
      try {
        localStorage.setItem(storageKey, '1')
      } catch {
        // ignore storage errors
      }
      setDismissed(true)
    }
    onDismiss?.()
  }

  return (
    <div
      role={intent === 'error' ? 'alert' : 'status'}
      className={`rounded-lg border px-3 py-2 sm:px-3.5 sm:py-2.5 text-[13px] backdrop-blur-md ${container} ${className}`}
    >
      {/* Top header row: icon + title + action + dismiss on one aligned midline */}
      <div className="flex items-center justify-between gap-2 sm:gap-3 min-w-0">
        <div className="flex items-center gap-2 min-w-0 flex-1">
          <Icon className={`w-4 h-4 shrink-0 ${iconColor}`} />
          <div className="font-semibold text-xs sm:text-[13px] leading-snug text-[var(--text)] min-w-0 truncate sm:whitespace-normal">
            {title}
          </div>
        </div>
        {(action || canDismiss) && (
          <div className="flex items-center gap-1.5 sm:gap-2 shrink-0 ml-auto">
            {action}
            {canDismiss && (
              <button
                type="button"
                onClick={handleDismiss}
                aria-label="Dismiss"
                className="p-1 -mr-1 rounded-md text-[var(--text-muted)] hover:text-[var(--text)] hover:bg-[var(--surface-hover)] transition-colors cursor-pointer shrink-0"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </div>
        )}
      </div>

      {/* Full-width message body underneath */}
      {message && (
        <div className="mt-1.5 sm:mt-2 text-xs text-[var(--text-secondary)] w-full">
          {message}
        </div>
      )}
    </div>
  )
}

/* -------------------------------------------------------------------------- */
/*                                 FluentBadge                                */
/* -------------------------------------------------------------------------- */

export interface FluentBadgeProps {
  appearance?: 'tint' | 'filled' | 'outline'
  color?: 'brand' | 'success' | 'warning' | 'danger' | 'neutral' | 'violet' | 'info'
  children: React.ReactNode
  className?: string
}

const badgePalette: Record<
  NonNullable<FluentBadgeProps['color']>,
  Record<NonNullable<FluentBadgeProps['appearance']>, string>
> = {
  brand: {
    tint: 'bg-[var(--accent-soft)] text-[var(--accent-text)] border-[var(--accent-subtle-border)]',
    filled: 'bg-[var(--accent)] text-white border-transparent',
    outline: 'bg-transparent text-[var(--accent-text)] border-[var(--accent)]/50',
  },
  success: {
    tint: 'bg-emerald-500/12 text-emerald-700 border-emerald-500/20 dark:bg-emerald-400/15 dark:text-emerald-300 dark:border-emerald-400/25',
    filled: 'bg-emerald-600 text-white border-transparent dark:bg-emerald-500',
    outline: 'bg-transparent text-emerald-700 border-emerald-500/45 dark:text-emerald-300 dark:border-emerald-400/45',
  },
  warning: {
    tint: 'bg-amber-500/14 text-amber-800 border-amber-500/25 dark:bg-amber-400/15 dark:text-amber-300 dark:border-amber-400/25',
    filled: 'bg-amber-500 text-neutral-950 border-transparent',
    outline: 'bg-transparent text-amber-700 border-amber-500/50 dark:text-amber-300 dark:border-amber-400/45',
  },
  danger: {
    tint: 'bg-red-500/12 text-red-700 border-red-500/22 dark:bg-red-400/15 dark:text-red-300 dark:border-red-400/28',
    filled: 'bg-red-600 text-white border-transparent dark:bg-red-500',
    outline: 'bg-transparent text-red-700 border-red-500/45 dark:text-red-300 dark:border-red-400/45',
  },
  neutral: {
    tint: 'bg-[var(--surface-2)] text-[var(--text-secondary)] border-[var(--border)]',
    filled: 'bg-neutral-700 text-white border-transparent dark:bg-neutral-600',
    outline: 'bg-transparent text-[var(--text-secondary)] border-[var(--border-strong)]',
  },
  violet: {
    tint: 'bg-violet-500/12 text-violet-700 border-violet-500/22 dark:bg-violet-400/15 dark:text-violet-300 dark:border-violet-400/28',
    filled: 'bg-violet-600 text-white border-transparent dark:bg-violet-500',
    outline: 'bg-transparent text-violet-700 border-violet-500/45 dark:text-violet-300 dark:border-violet-400/45',
  },
  info: {
    tint: 'bg-sky-500/12 text-sky-700 border-sky-500/22 dark:bg-sky-400/15 dark:text-sky-300 dark:border-sky-400/28',
    filled: 'bg-sky-600 text-white border-transparent dark:bg-sky-500',
    outline: 'bg-transparent text-sky-700 border-sky-500/45 dark:text-sky-300 dark:border-sky-400/45',
  },
}

export const FluentBadge: React.FC<FluentBadgeProps> = ({
  appearance = 'tint',
  color = 'neutral',
  children,
  className = '',
}) => {
  return (
    <span
      className={`inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-medium leading-tight whitespace-nowrap ${badgePalette[color][appearance]} ${className}`}
    >
      {children}
    </span>
  )
}

/* -------------------------------------------------------------------------- */
/*                                ConfirmDialog                               */
/* -------------------------------------------------------------------------- */

export interface ConfirmDialogProps {
  open: boolean
  title: string
  message: string
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
  busy?: boolean
  onConfirm: () => void | Promise<void>
  onCancel: () => void
}

export const ConfirmDialog: React.FC<ConfirmDialogProps> = ({
  open,
  title,
  message,
  confirmLabel = 'Confirm',
  cancelLabel = 'Cancel',
  danger = false,
  busy = false,
  onConfirm,
  onCancel,
}) => {
  return (
    <Modal
      open={open}
      title={title}
      onClose={() => {
        if (!busy) onCancel()
      }}
      maxWidth="max-w-md"
      footer={
        <div className="grid grid-cols-2 gap-2 w-full sm:w-auto sm:flex sm:items-center sm:justify-end">
          <button
            type="button"
            className="btn-secondary text-xs !h-8 !py-0 !px-3.5 justify-center"
            disabled={busy}
            onClick={onCancel}
          >
            {cancelLabel}
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={onConfirm}
            className={`inline-flex h-8 items-center justify-center gap-1.5 rounded-md border px-3.5 py-0 text-xs font-medium text-white transition-all cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed ${
              danger
                ? 'border-red-500/40 bg-red-600 hover:bg-red-700 active:bg-red-800 dark:bg-red-500 dark:hover:bg-red-600'
                : 'border-white/15 bg-[var(--accent)] hover:bg-[var(--accent-hover)] active:bg-[var(--accent-active)]'
            }`}
          >
            {busy && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
            <span>{confirmLabel}</span>
          </button>
        </div>
      }
    >
      <div className="flex items-start gap-3">
        {danger && (
          <div className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-red-500/12 text-red-600 dark:text-red-400">
            <AlertTriangle className="w-4 h-4" />
          </div>
        )}
        <p className="text-[13px] leading-relaxed text-[var(--text-secondary)]">{message}</p>
      </div>
    </Modal>
  )
}

/* -------------------------------------------------------------------------- */
/*                                 EmptyState                                 */
/* -------------------------------------------------------------------------- */

export interface EmptyStateProps {
  icon?: React.ComponentType<{ className?: string }>
  title: string
  description?: string
  action?: React.ReactNode
  className?: string
}

export const EmptyState: React.FC<EmptyStateProps> = ({
  icon: Icon,
  title,
  description,
  action,
  className = '',
}) => {
  return (
    <div className={`w-full flex flex-col items-center justify-center text-center px-4 py-6 sm:px-6 sm:py-9 rounded-xl border border-dashed border-[var(--border-strong)] bg-[var(--surface-subtle)] ${className}`}>
      {Icon && (
        <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-xl bg-[var(--accent-soft)] text-[var(--accent)] border border-[var(--accent-subtle-border)]">
          <Icon className="w-5 h-5" />
        </div>
      )}
      <div className="text-sm font-semibold text-[var(--text)]">{title}</div>
      {description && (
        <p className="mt-1 max-w-sm text-xs leading-relaxed text-[var(--text-muted)]">
          {description}
        </p>
      )}
      {action && <div className="mt-4">{action}</div>}
    </div>
  )
}
