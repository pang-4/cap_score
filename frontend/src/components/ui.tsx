import type { ButtonHTMLAttributes, InputHTMLAttributes, ReactNode, SelectHTMLAttributes } from 'react'
import { Link } from 'react-router'

export function Page({ title, subtitle, back, actions, wide, children }: {
  title: string
  subtitle?: string
  back?: string
  actions?: ReactNode
  wide?: boolean
  children: ReactNode
}) {
  return (
    <div className={wide ? 'page page--wide' : 'page'}>
      <header className="page__header">
        {back && <Link to={back} className="page__back" aria-label="뒤로">‹</Link>}
        <div className="page__titles">
          <h1>{title}</h1>
          {subtitle && <p className="muted">{subtitle}</p>}
        </div>
        {actions && <div className="page__actions">{actions}</div>}
      </header>
      {children}
    </div>
  )
}

type Variant = 'primary' | 'secondary' | 'danger' | 'ghost'

export function Button({ variant = 'primary', busy, children, disabled, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: Variant
  busy?: boolean
}) {
  return (
    <button className={`btn btn--${variant}`} disabled={disabled || busy} {...rest}>
      {busy ? '처리 중…' : children}
    </button>
  )
}

export function TextField({ label, hint, error, ...rest }: InputHTMLAttributes<HTMLInputElement> & {
  label: string
  hint?: string
  error?: string
}) {
  return (
    <label className="field">
      <span className="field__label">{label}</span>
      <input className={error ? 'input input--error' : 'input'} aria-invalid={!!error} {...rest} />
      {error ? <span className="field__error" role="alert">{error}</span> : hint && <span className="field__hint">{hint}</span>}
    </label>
  )
}

export function SelectField({ label, placeholder, options, ...rest }: SelectHTMLAttributes<HTMLSelectElement> & {
  label: string
  placeholder: string
  options: { value: string | number; label: string; disabled?: boolean }[]
}) {
  return (
    <label className="field">
      <span className="field__label">{label}</span>
      <span className="select">
        <select className="input" {...rest}>
          <option value="">{placeholder}</option>
          {options.map((o) => (
            <option key={o.value} value={o.value} disabled={o.disabled}>{o.label}</option>
          ))}
        </select>
      </span>
    </label>
  )
}

export function Alert({ tone = 'error', children }: { tone?: 'error' | 'info' | 'success' | 'warning'; children: ReactNode }) {
  if (!children) return null
  return <div className={`alert alert--${tone}`} role={tone === 'error' ? 'alert' : 'status'}>{children}</div>
}

export function Card({ title, actions, children }: { title?: ReactNode; actions?: ReactNode; children: ReactNode }) {
  return (
    <section className="card">
      {(title || actions) && (
        <div className="card__head">
          {title && <h2>{title}</h2>}
          {actions && <div className="card__actions">{actions}</div>}
        </div>
      )}
      {children}
    </section>
  )
}

export function Badge({ tone = 'neutral', children }: { tone?: 'neutral' | 'good' | 'warn' | 'bad' | 'accent'; children: ReactNode }) {
  return <span className={`badge badge--${tone}`}>{children}</span>
}

export function Progress({ value, max, label }: { value: number; max: number; label?: string }) {
  const percent = max ? Math.round((value / max) * 100) : 0
  return (
    <div className="progress">
      <div className="progress__bar" role="progressbar" aria-valuenow={value} aria-valuemax={max}>
        <span style={{ width: `${percent}%` }} />
      </div>
      <span className="progress__text">{label ?? `${value} / ${max}`}</span>
    </div>
  )
}

export function Loading({ error }: { error?: string }) {
  return error ? <Alert>{error}</Alert> : <p className="muted center">불러오는 중…</p>
}

export type Column<T> = { header: string; cell: (row: T) => ReactNode; align?: 'left' | 'right' | 'center' }

export function Table<T>({ columns, rows, rowKey, rowClass }: {
  columns: Column<T>[]
  rows: T[]
  rowKey: (row: T) => string | number
  rowClass?: (row: T) => string
}) {
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>{columns.map((c) => <th key={c.header} className={c.align}>{c.header}</th>)}</tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={rowKey(row)} className={rowClass?.(row)}>
              {columns.map((c) => <td key={c.header} className={c.align}>{c.cell(row)}</td>)}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

export function Checkbox({ label, checked, onChange }: { label: string; checked: boolean; onChange: (checked: boolean) => void }) {
  return (
    <label className="checkbox">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      <span>{label}</span>
    </label>
  )
}
