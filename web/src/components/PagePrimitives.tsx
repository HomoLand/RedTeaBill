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
    <section className={`card p-3.5 sm:p-5 space-y-3.5 sm:space-y-4 min-w-0 ${className}`}>
      <div className={`pb-3 border-b border-[var(--border)] ${headerClassName}`}>
        <div className="flex items-center justify-between gap-2 min-w-0">
          <div className="flex items-center gap-2 min-w-0 flex-1">
            {Icon && <Icon className="w-4 h-4 text-[var(--accent)] shrink-0" />}
            <h2 className="text-sm font-semibold text-[var(--text)] whitespace-nowrap truncate">
              {title}
            </h2>
          </div>
          {action && (
            <div className="flex items-center gap-1.5 sm:gap-2 shrink-0">
              {action}
            </div>
          )}
        </div>
        {subtitle && (
          <p className="text-xs text-[var(--text-muted)] mt-1 leading-snug">
            {subtitle}
          </p>
        )}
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
  const baseClass = `card p-2.5 sm:p-4 h-full flex flex-col justify-between gap-1.5 sm:gap-2 text-left w-full min-w-0 ${
    onClick
      ? 'card-interactive cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]/60'
      : ''
  } ${className}`

  const inner = (
    <>
      <div className="space-y-1.5 sm:space-y-2 min-w-0">
        <div className="flex items-center justify-between gap-1.5 sm:gap-2 min-w-0">
          <div className="flex items-center gap-1.5 min-w-0 flex-1">
            <span className="text-[11px] sm:text-xs font-medium text-[var(--text-muted)] truncate">
              {label}
            </span>
            {badge && <span className="hidden sm:inline-flex shrink-0">{badge}</span>}
          </div>
          <div
            className={`w-6 h-6 sm:w-8 sm:h-8 rounded-lg flex items-center justify-center shrink-0 ${iconBgClass}`}
          >
            <Icon className={`w-3.5 h-3.5 sm:w-4 sm:h-4 ${iconClassName}`} />
          </div>
        </div>

        <div className="flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5 min-w-0">
          <div
            className={`text-[17px] sm:text-[22px] font-bold tabular-nums tracking-tight leading-tight break-words min-w-0 ${valueClassName}`}
          >
            {value}
          </div>
          {badge && <span className="sm:hidden inline-flex shrink-0">{badge}</span>}
        </div>
      </div>

      {sub && (
        <div className="text-[10.5px] sm:text-[11px] text-[var(--text-muted)] leading-snug tabular-nums min-w-0">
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
  dotColor?: 'warning' | 'danger'
}

export interface SegmentedControlProps<T extends string = string> {
  items: SegmentedControlItem<T>[]
  value: T
  onChange: (value: T) => void
  size?: 'sm' | 'md'
  fullWidth?: boolean
  className?: string
}

export function SegmentedControl<T extends string = string>({
  items,
  value,
  onChange,
  size = 'md',
  fullWidth = false,
  className = '',
}: SegmentedControlProps<T>) {
  return (
    <div
      role="group"
      className={`${fullWidth ? 'flex w-full' : 'inline-flex'} items-center gap-0.5 max-w-full overflow-x-auto no-scrollbar rounded-md border border-[var(--border)] bg-[var(--surface-2)]/60 p-0.5 ${
        size === 'sm' ? 'h-7' : 'h-8'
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
            className={`inline-flex ${fullWidth ? 'flex-1 min-w-0' : 'shrink-0'} items-center justify-center gap-1 h-full whitespace-nowrap rounded-[4px] transition-all cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]/60 ${
              size === 'sm' ? 'px-2 text-[11.5px]' : 'px-2.5 text-xs'
            } ${
              active
                ? 'bg-[var(--surface-solid)] text-[var(--text)] font-medium shadow-sm'
                : 'text-[var(--text-muted)] hover:text-[var(--text)] font-normal'
            }`}
          >
            <span className="truncate">{item.label}</span>
            {item.dotColor && (
              <span
                aria-hidden="true"
                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                  item.dotColor === 'danger' ? 'bg-red-500' : 'bg-amber-500'
                }`}
              />
            )}
            {typeof item.count === 'number' && (
              <span
                className={`tabular-nums rounded-full px-1.5 py-[0.5px] text-[10px] font-semibold leading-tight shrink-0 ${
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
