import type { CSSProperties, ReactNode } from 'react';

export function PageHeader({ title, subtitle, eyebrow, actions }: { title: string; subtitle?: ReactNode; eyebrow?: ReactNode; actions?: ReactNode }) {
  return (
    <header className="page-header">
      <div>
        {eyebrow && <p className="eyebrow">{eyebrow}</p>}
        <h1>{title}</h1>
        {subtitle && <p className="subtitle">{subtitle}</p>}
      </div>
      {actions && <div className="page-actions">{actions}</div>}
    </header>
  );
}

export function Card({ children, className = '', delay = 0, title, aside }: { children: ReactNode; className?: string; delay?: number; title?: ReactNode; aside?: ReactNode }) {
  return (
    <section className={`card enter ${className}`} style={{ animationDelay: `${delay}ms` } as CSSProperties}>
      {(title || aside) && (
        <div className="card-head">
          {title && <h2>{title}</h2>}
          {aside}
        </div>
      )}
      {children}
    </section>
  );
}

const TONE: Record<string, string> = {
  passing: 'good', present: 'good', passed: 'good', pass: 'good',
  failing: 'bad', missing: 'bad', failed: 'bad', fail: 'bad',
  placeholder: 'warn', partial: 'warn', 'not-exercised': 'info', 'not_checked': 'neutral', 'not checked': 'neutral',
  'not declared': 'bad', met: 'good', reference: 'info', pending: 'warn',
};

/** Coloured status label. The colour follows the status word, so "failing" is always red. */
export function Pill({ status, label }: { status: string; label?: string }) {
  const tone = TONE[status] ?? 'neutral';
  return (
    <span className={`pill pill-${tone}`} data-status={status}>
      <span className="pill-dot" aria-hidden="true" />
      {label ?? status.replace(/_/g, ' ')}
    </span>
  );
}

export function Kpi({ label, value, hint, delay = 0 }: { label: string; value: ReactNode; hint?: ReactNode; delay?: number }) {
  return (
    <div className="card kpi enter" style={{ animationDelay: `${delay}ms` } as CSSProperties}>
      <div className="kpi-label">{label}</div>
      <div className="kpi-value">{value}</div>
      {hint && <div className="kpi-hint">{hint}</div>}
    </div>
  );
}

export function Banner({ tone, children }: { tone: 'good' | 'bad' | 'info'; children: ReactNode }) {
  return <div className={`banner banner-${tone}`} role={tone === 'bad' ? 'alert' : 'status'}>{children}</div>;
}

export function Loading({ label = 'Loading' }: { label?: string }) {
  return <p className="muted" role="status"><span className="spinner" aria-hidden="true" /> {label}...</p>;
}
