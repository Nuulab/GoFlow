// Page header, KPI tiles and page layout pieces.
import * as React from 'react';
import { Link } from 'react-router';
import { Tooltip } from '@/components/ui/tooltip';
import { cn } from '@/lib/cn';
import { useDocumentTitle } from '@/app/breadcrumbs';

export function PageHeader({
  title,
  keyText,
  subtitle,
  actions,
  toolbar,
  meta,
  className,
}: {
  title: string;
  keyText?: React.ReactNode;
  subtitle?: React.ReactNode;
  actions?: React.ReactNode;
  toolbar?: React.ReactNode;
  meta?: React.ReactNode;
  className?: string;
}) {
  useDocumentTitle(title);
  return (
    <header data-gf="page-header" className={cn('flex flex-col gap-3 border-b border-border px-page pt-4 pb-3', className)}>
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <div className="flex min-w-0 flex-col gap-0.5">
          <div className="flex min-w-0 items-baseline gap-2">
            <Tooltip content={title.length > 60 ? title : undefined}>
              <h1 tabIndex={-1} id="page-title" className="truncate text-xl font-semibold tracking-tight outline-none">
                {title}
              </h1>
            </Tooltip>
            {keyText ? <span className="shrink-0 font-mono text-sm text-subtle-foreground">{keyText}</span> : null}
          </div>
          {subtitle ? <p className="truncate text-sm text-muted-foreground">{subtitle}</p> : null}
        </div>
        {actions ? <div className="flex max-w-full shrink-0 flex-wrap items-center gap-2">{actions}</div> : null}
      </div>
      {meta ? <div className="flex flex-wrap items-center gap-2">{meta}</div> : null}
      {toolbar ? <div className="flex min-h-7 flex-wrap items-center gap-x-3 gap-y-2">{toolbar}</div> : null}
    </header>
  );
}

/** One scrolling main column. The page never scrolls as a whole. */
export function PageBody({ children, className, padded = true }: { children: React.ReactNode; className?: string; padded?: boolean }) {
  return <div className={cn('min-h-0 flex-1 overflow-auto', padded && 'px-page py-4', className)}>{children}</div>;
}

export function Page({ children, className }: { children: React.ReactNode; className?: string }) {
  return <div className={cn('flex h-full min-h-0 flex-col', className)}>{children}</div>;
}

/** KPI tile: label, a 24px tabular value, an optional sub-line whose tone carries the alarm. */
export function KpiTile({
  label,
  value,
  sub,
  subTone,
  to,
  loading,
}: {
  label: string;
  value: React.ReactNode;
  sub?: React.ReactNode;
  subTone?: 'danger' | 'warn' | 'success';
  to?: string;
  loading?: boolean;
}) {
  const body = (
    <>
      <span className="text-xs font-medium text-muted-foreground">{label}</span>
      <span className="text-2xl font-semibold tabular-nums">{loading ? <span className="text-muted-foreground">…</span> : value}</span>
      {sub ? (
        <span
          className={cn(
            'truncate text-xs',
            subTone === 'danger' ? 'text-danger-text' : subTone === 'warn' ? 'text-warn-text' : subTone === 'success' ? 'text-success-text' : 'text-muted-foreground',
          )}
        >
          {sub}
        </span>
      ) : null}
    </>
  );
  const cls = 'flex min-w-0 flex-col gap-1 rounded-lg border border-border bg-card p-4';
  if (to) {
    return (
      <Link to={to} className={cn(cls, 'transition-colors duration-100 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring')}>
        {body}
      </Link>
    );
  }
  return <div className={cls}>{body}</div>;
}

export function KpiRow({ children, className }: { children: React.ReactNode; className?: string }) {
  return <div className={cn('grid grid-cols-[repeat(auto-fill,minmax(160px,1fr))] gap-3', className)}>{children}</div>;
}

export function Section({ title, actions, children, className, id }: { title: string; actions?: React.ReactNode; children: React.ReactNode; className?: string; id?: string }) {
  const hid = id ?? `section-${title.toLowerCase().replace(/[^a-z0-9]+/g, '-')}`;
  return (
    <section aria-labelledby={hid} className={cn('flex flex-col gap-3', className)}>
      <div className="flex min-h-7 items-center justify-between gap-3">
        <h2 id={hid} className="text-md font-semibold">
          {title}
        </h2>
        {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
      </div>
      {children}
    </section>
  );
}
