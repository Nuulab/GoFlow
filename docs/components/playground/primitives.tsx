'use client';

import { useState, type ComponentProps, type ReactNode } from 'react';
import { Check, Copy } from 'lucide-react';
import { DynamicCodeBlock } from 'fumadocs-ui/components/dynamic-codeblock';
import { cn } from '@/lib/cn';

/* ───────────────────────── Frame ───────────────────────── */

export function PlaygroundFrame({
  title,
  description,
  actions,
  children,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
  className?: string;
}) {
  return (
    <section
      className={cn(
        '@container not-prose my-8 overflow-hidden rounded-2xl border bg-fd-card text-fd-card-foreground shadow-[0_1px_0_0_rgb(255_255_255/0.04)_inset,0_12px_40px_-24px_var(--glow)]',
        className,
      )}
    >
      <header className="flex flex-wrap items-center justify-between gap-3 border-b bg-fd-background/40 px-4 py-3">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span aria-hidden className="bg-flow size-2 rounded-full" />
            <h3 className="text-sm font-semibold tracking-tight">{title}</h3>
            <span className="rounded-full border px-1.5 py-px font-mono text-[10px] uppercase tracking-wider text-fd-muted-foreground">
              live
            </span>
          </div>
          {description && <p className="mt-1 text-xs text-fd-muted-foreground">{description}</p>}
        </div>
        {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
      </header>
      {children}
    </section>
  );
}

/* ───────────────────────── Form controls ───────────────────────── */

export function Field({
  label,
  hint,
  children,
  className,
}: {
  label: ReactNode;
  hint?: ReactNode;
  children: ReactNode;
  className?: string;
}) {
  return (
    <label className={cn('flex min-w-0 flex-col gap-1.5', className)}>
      <span className="text-xs font-medium text-fd-muted-foreground">{label}</span>
      {children}
      {hint && <span className="text-[11px] text-fd-muted-foreground/80">{hint}</span>}
    </label>
  );
}

const controlClass =
  'w-full min-w-0 rounded-lg border bg-fd-background px-2.5 py-1.5 text-sm outline-none transition placeholder:text-fd-muted-foreground/60 focus:border-fd-ring focus:ring-2 focus:ring-fd-ring/20 disabled:opacity-50';

export function TextInput({ className, ...props }: ComponentProps<'input'>) {
  return <input className={cn(controlClass, className)} {...props} />;
}

export function TextArea({ className, ...props }: ComponentProps<'textarea'>) {
  return <textarea className={cn(controlClass, 'resize-y font-mono text-[13px] leading-relaxed', className)} {...props} />;
}

export function Select<T extends string>({
  value,
  onChange,
  options,
  className,
  ...props
}: Omit<ComponentProps<'select'>, 'value' | 'onChange'> & {
  value: T;
  onChange: (value: T) => void;
  options: readonly { value: T; label: string }[];
}) {
  return (
    <select
      className={cn(controlClass, 'cursor-pointer pr-8', className)}
      value={value}
      onChange={(e) => onChange(e.target.value as T)}
      {...props}
    >
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  );
}

export function Segmented<T extends string>({
  value,
  onChange,
  options,
  size = 'md',
  label,
}: {
  value: T;
  onChange: (value: T) => void;
  options: readonly { value: T; label: ReactNode }[];
  size?: 'sm' | 'md';
  label?: string;
}) {
  return (
    <div role="radiogroup" aria-label={label} className="inline-flex rounded-lg border bg-fd-background p-0.5">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          onClick={() => onChange(o.value)}
          className={cn(
            'rounded-md font-medium transition-colors',
            size === 'sm' ? 'px-2 py-0.5 text-[11px]' : 'px-2.5 py-1 text-xs',
            value === o.value
              ? 'bg-fd-primary text-fd-primary-foreground shadow-sm'
              : 'text-fd-muted-foreground hover:text-fd-foreground',
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

export function Switch({
  checked,
  onChange,
  label,
  description,
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label: ReactNode;
  description?: ReactNode;
}) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5 rounded-lg p-1.5 hover:bg-fd-accent/50">
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        onClick={() => onChange(!checked)}
        className={cn(
          'relative mt-0.5 inline-flex h-4.5 w-8 shrink-0 rounded-full border transition-colors',
          checked ? 'border-transparent bg-fd-primary' : 'bg-fd-muted',
        )}
      >
        <span
          className={cn(
            'absolute top-0.5 size-3 rounded-full bg-white shadow transition-transform',
            checked ? 'translate-x-[15px]' : 'translate-x-0.5',
          )}
        />
      </button>
      <span className="min-w-0">
        <span className="block text-sm leading-tight">{label}</span>
        {description && <span className="mt-0.5 block text-[11px] text-fd-muted-foreground">{description}</span>}
      </span>
    </label>
  );
}

export function Button({
  variant = 'primary',
  size = 'md',
  className,
  ...props
}: ComponentProps<'button'> & { variant?: 'primary' | 'ghost' | 'outline'; size?: 'sm' | 'md' }) {
  return (
    <button
      type="button"
      className={cn(
        'inline-flex items-center justify-center gap-1.5 rounded-lg font-medium transition disabled:pointer-events-none disabled:opacity-50',
        size === 'sm' ? 'px-2.5 py-1 text-xs' : 'px-3.5 py-1.5 text-sm',
        variant === 'primary' && 'bg-fd-primary text-fd-primary-foreground hover:opacity-90',
        variant === 'outline' && 'border bg-fd-background hover:bg-fd-accent',
        variant === 'ghost' && 'text-fd-muted-foreground hover:bg-fd-accent hover:text-fd-foreground',
        className,
      )}
      {...props}
    />
  );
}

export function Pill({
  tone = 'neutral',
  children,
  className,
}: {
  tone?: 'neutral' | 'success' | 'error' | 'warning' | 'info';
  children: ReactNode;
  className?: string;
}) {
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 font-mono text-[11px] font-medium',
        tone === 'neutral' && 'bg-fd-muted text-fd-muted-foreground',
        tone === 'success' && 'bg-fd-success/15 text-fd-success',
        tone === 'error' && 'bg-fd-error/15 text-fd-error',
        tone === 'warning' && 'bg-fd-warning/15 text-fd-warning',
        tone === 'info' && 'bg-fd-info/15 text-fd-info',
        className,
      )}
    >
      {children}
    </span>
  );
}

export const methodTone = {
  GET: 'text-emerald-600 dark:text-emerald-400 bg-emerald-500/10',
  POST: 'text-sky-600 dark:text-sky-400 bg-sky-500/10',
  PUT: 'text-amber-600 dark:text-amber-400 bg-amber-500/10',
  DELETE: 'text-rose-600 dark:text-rose-400 bg-rose-500/10',
} as const;

export function MethodBadge({ method }: { method: keyof typeof methodTone }) {
  return (
    <span className={cn('rounded-md px-1.5 py-0.5 font-mono text-[11px] font-semibold', methodTone[method])}>
      {method}
    </span>
  );
}

/* ───────────────────────── Code ───────────────────────── */

export function CopyButton({ text, className }: { text: string; className?: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      type="button"
      aria-label={copied ? 'Copied' : 'Copy to clipboard'}
      onClick={() => {
        void navigator.clipboard.writeText(text).then(() => {
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        });
      }}
      className={cn(
        'inline-flex size-7 items-center justify-center rounded-md text-fd-muted-foreground transition hover:bg-fd-accent hover:text-fd-foreground',
        className,
      )}
    >
      {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
    </button>
  );
}

export interface CodeTab {
  label: string;
  lang: string;
  code: string;
}

/** Tabbed, syntax-highlighted code output used by every generator. */
export function CodePanel({ tabs, className }: { tabs: CodeTab[]; className?: string }) {
  const [active, setActive] = useState(0);
  const tab = tabs[Math.min(active, tabs.length - 1)];
  return (
    <div className={cn('flex min-w-0 flex-col', className)}>
      <div className="flex items-center gap-1 overflow-x-auto border-b px-2 py-1.5">
        {tabs.map((t, i) => (
          <button
            key={t.label}
            type="button"
            onClick={() => setActive(i)}
            className={cn(
              'shrink-0 rounded-md px-2 py-1 text-xs font-medium transition-colors',
              i === active ? 'bg-fd-accent text-fd-accent-foreground' : 'text-fd-muted-foreground hover:text-fd-foreground',
            )}
          >
            {t.label}
          </button>
        ))}
      </div>
      <div className="min-w-0 [&_figure]:my-0 [&_figure]:rounded-none [&_figure]:border-0 [&_figure]:bg-transparent [&_figure]:shadow-none">
        <DynamicCodeBlock lang={tab.lang} code={tab.code} />
      </div>
    </div>
  );
}

/** Pretty-prints JSON-ish values for display. */
export function toJSON(value: unknown): string {
  if (typeof value === 'string') return value;
  return JSON.stringify(value, null, 2) ?? '';
}
