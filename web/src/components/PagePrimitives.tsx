import React from 'react'

/* -------------------------------------------------------------------------- */
/*                                SectionCard                                 */
/* -------------------------------------------------------------------------- */

export interface SectionCardProps {
  icon?: React.ComponentType<{ className?: string }>
  title: React.ReactNode
  subtitle?: React.ReactNode
  action?: React.ReactNode
  children: React.ReactNode
  className?: string
  headerClassName?: string
  bodyClassName?: string
}

export const SectionCard: React.FC<SectionCardProps> = ({
  icon: Icon,
  title,
  subtitle,
  action,
  children,
  className = '',
  headerClassName = '',
  bodyClassName = '',
}) => {
  return (
    <section className={`card p-3.5 sm:p-6 space-y-3.5 sm:space-y-4 min-w-0 ${className}`}>
      <div
        className={`pb-3.5 sm:pb-4 border-b border-[var(--border)] flex flex-wrap items-center justify-between gap-2.5 sm:gap-3 ${headerClassName}`}
      >
        <div className="min-w-[150px] flex-1">
          <div className="flex items-center gap-2 min-w-0">
            {Icon && <Icon className="w-4 h-4 text-[var(--accent)] shrink-0" />}
            <h2 className="text-sm font-semibold text-[var(--text)] truncate">{title}</h2>
          </div>
          {subtitle && (
            <p className="text-xs text-[var(--text-muted)] mt-1 leading-relaxed">{subtitle}</p>
          )}
        </div>
        {action && <div className="flex flex-wrap items-center gap-2 max-w-full">{action}</div>}
      </div>
      <div className={`min-w-0 ${bodyClassName}`}>{children}</div>
    </section>
  )
}

/* -------------------------------------------------------------------------- */
/*                                  KpiCard                                   */
/* -------------------------------------------------------------------------- */

export interface KpiCardProps {
  label: React.ReactNode
  value: React.ReactNode
  sub?: React.ReactNode
  icon: React.ComponentType<{ className?: string }>
  iconBgClass?: string
  iconClassName?: string
  valueClassName?: string
  badge?: React.ReactNode
  title?: string
  onClick?: () => void
  className?: string
}

export const KpiCard: React.FC<KpiCardProps> = ({
  label,
  value,
  sub,
  icon: Icon,
  iconBgClass = 'bg-[var(--accent-soft)]',
  iconClassName = 'text-[var(--accent)]',
  valueClassName = 'text-[var(--text)]',
  badge,
  title,
  onClick,
  className = '',
}) => {
  const baseClass = `card p-3.5 sm:p-4 h-full flex flex-col justify-between gap-2 text-left w-full min-w-0 ${
    onClick
      ? 'card-interactive cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]/60'
      : ''
  } ${className}`

  const inner = (
    <>
      <div className="flex items-start justify-between gap-2 min-w-0">
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex items-center gap-1.5 flex-wrap">
            <span className="text-xs font-medium text-[var(--text-muted)] truncate">{label}</span>
            {badge}
          </div>
          <div className={`text-xl sm:text-2xl font-bold tabular-nums tracking-tight leading-tight break-words ${valueClassName}`}>
            {value}
          </div>
        </div>
        <div
          className={`w-9 h-9 rounded-xl flex items-center justify-center shrink-0 ${iconBgClass}`}
        >
          <Icon className={`w-4 h-4 ${iconClassName}`} />
        </div>
      </div>
      {sub && (
        <div className="text-[11px] text-[var(--text-muted)] leading-snug tabular-nums">
          {sub}
        </div>
      )}
    </>
  )

  if (onClick) {
    return (
      <button type="button" onClick={onClick} title={title} className={baseClass}>
        {inner}
      </button>
    )
  }

  return (
    <div title={title} className={baseClass}>
      {inner}
    </div>
  )
}

/* -------------------------------------------------------------------------- */
/*                              SegmentedControl                              */
/* -------------------------------------------------------------------------- */

export interface SegmentedControlItem<T extends string = string> {
  value: T
  label: string
  count?: number
}

export interface SegmentedControlProps<T extends string = string> {
  items: SegmentedControlItem<T>[]
  value: T
  onChange: (value: T) => void
  size?: 'sm' | 'md'
  className?: string
}

export function SegmentedControl<T extends string = string>({
  items,
  value,
  onChange,
  size = 'md',
  className = '',
}: SegmentedControlProps<T>) {
  return (
    <div
      role="group"
      className={`inline-flex items-center gap-0.5 max-w-full overflow-x-auto no-scrollbar rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/60 p-0.5 ${
        size === 'sm' ? 'h-7' : 'h-9'
      } ${className}`}
    >
      {items.map((item) => {
        const active = item.value === value
        return (
          <button
            key={item.value}
            type="button"
            aria-pressed={active}
            onClick={() => onChange(item.value)}
            className={`inline-flex shrink-0 items-center justify-center gap-1 h-full whitespace-nowrap rounded-md transition-all cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]/60 ${
              size === 'sm' ? 'px-2 text-[11.5px]' : 'px-3 text-xs'
            } ${
              active
                ? 'bg-[var(--surface-solid)] text-[var(--text)] font-medium shadow-sm'
                : 'text-[var(--text-muted)] hover:text-[var(--text)] font-normal'
            }`}
          >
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
          </button>
        )
      })}
    </div>
  )
}

/* -------------------------------------------------------------------------- */
/*                                 FormField                                  */
/* -------------------------------------------------------------------------- */

export interface FormFieldProps {
  label: React.ReactNode
  required?: boolean
  hint?: React.ReactNode
  error?: React.ReactNode
  htmlFor?: string
  children: React.ReactNode
  className?: string
}

export const FormField: React.FC<FormFieldProps> = ({
  label,
  required = false,
  hint,
  error,
  htmlFor,
  children,
  className = '',
}) => {
  return (
    <div className={`min-w-0 ${className}`}>
      <label
        htmlFor={htmlFor}
        className="block text-xs font-medium text-[var(--text-secondary)] mb-1.5"
      >
        <span>{label}</span>
        {required && (
          <span aria-hidden="true" className="ml-0.5 text-[var(--accent)]">
            *
          </span>
        )}
      </label>
      {children}
      {error ? (
        <p className="mt-1 text-[11px] text-red-600 dark:text-red-400 leading-snug">{error}</p>
      ) : hint ? (
        <p className="mt-1 text-[11px] text-[var(--text-muted)] leading-snug">{hint}</p>
      ) : null}
    </div>
  )
}
