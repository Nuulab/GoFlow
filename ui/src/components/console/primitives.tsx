// Small components used across screens: key chips, copy buttons,
// relative times, mono blocks, property rows and section titles.
import { Check, Copy, ExternalLink } from 'lucide-react';
import * as React from 'react';
import { Link } from 'react-router';
import { Button } from '@/components/ui/button';
import { Tooltip } from '@/components/ui/tooltip';
import { cn } from '@/lib/cn';
import { clockTime, isoTime, prettyJson, relativeTime, shortDate, stripAnsi } from '@/lib/format';
import { useNow } from '@/lib/hooks';
import { announce } from '@/lib/live-region';

export function CopyButton({ value, label = 'Copy', className, size = 'icon-xs' }: { value: string; label?: string; className?: string; size?: 'icon-xs' | 'icon-sm' }) {
  const [copied, setCopied] = React.useState(false);
  React.useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(false), 1500);
    return () => clearTimeout(t);
  }, [copied]);
  return (
    <Tooltip content={copied ? 'Copied' : label}>
      <Button
        type="button"
        variant="ghost"
        size={size}
        aria-label={label}
        className={cn('text-muted-foreground', className)}
        onClick={async (e) => {
          e.preventDefault();
          e.stopPropagation();
          try {
            await navigator.clipboard.writeText(value);
            setCopied(true);
            announce('Copied');
          } catch {
            announce("Couldn't copy. Select the text instead.");
          }
        }}
      >
        {copied ? <Check className="text-success-text" /> : <Copy />}
      </Button>
    </Tooltip>
  );
}

/** Key chip: mono, muted fill, a link to the record, copy on hover. Never shortened unless `short`. */
export function KeyChip({ value, to, title, className, short }: { value: string; to?: string; title?: string; className?: string; short?: boolean }) {
  const shown = short && value.length > 14 ? `${value.slice(0, 8)}…${value.slice(-4)}` : value;
  const chip = (
    <span
      data-gf="key-chip"
      className={cn(
        'inline-flex h-5 shrink-0 items-center whitespace-nowrap rounded-sm bg-muted px-1.5 font-mono text-xs font-medium text-muted-foreground transition-colors duration-100',
        to && 'hover:bg-accent hover:text-foreground',
        className,
      )}
    >
      {shown}
    </span>
  );
  return (
    <span className="group/key inline-flex shrink-0 items-center">
      <Tooltip content={title ?? (shown !== value ? value : undefined)}>
        {to ? (
          <Link to={to} className="rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={(e) => e.stopPropagation()}>
            {chip}
          </Link>
        ) : (
          chip
        )}
      </Tooltip>
      <CopyButton value={value} label={`Copy ${value}`} className="ml-0.5 opacity-0 group-hover/key:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100" />
    </span>
  );
}

/** Relative time with the full RFC 3339 value in the tooltip and <time datetime>. */
export function RelTime({ value, className, mode = 'relative' }: { value: string | null | undefined; className?: string; mode?: 'relative' | 'clock' | 'date' }) {
  const now = useNow(30_000);
  const iso = isoTime(value);
  if (!iso) return <Unknown className={className} />;
  const text = mode === 'clock' ? clockTime(value) : mode === 'date' ? shortDate(value, true, now) : relativeTime(value, now);
  return (
    <Tooltip content={iso}>
      <time dateTime={iso} className={cn('whitespace-nowrap tabular-nums', className)}>
        {text}
      </time>
    </Tooltip>
  );
}

/** "Unknown" in the neutral tone: never good, never zero. */
export function Unknown({ className, children = 'Unknown' }: { className?: string; children?: React.ReactNode }) {
  return <span className={cn('text-muted-foreground', className)}>{children}</span>;
}

/** "None" for an empty optional value. */
export function None({ className }: { className?: string }) {
  return <span className={cn('text-subtle-foreground', className)}>None</span>;
}

/** MonoBlock: Geist Mono 12/18 on --muted, max 320px then scroll, Copy at the top right. */
export function MonoBlock({
  value,
  label,
  className,
  maxHeight = 'max-h-80',
  wrap,
  json,
  emptyText = 'Not recorded',
}: {
  value: unknown;
  label?: string;
  className?: string;
  maxHeight?: string;
  wrap?: boolean;
  json?: boolean;
  emptyText?: string;
}) {
  const text = value === undefined || value === null || value === '' ? '' : stripAnsi(json ? prettyJson(value) : String(value));
  if (!text) return <p className="text-sm text-muted-foreground">{emptyText}</p>;
  return (
    <div className={cn('group/mono relative rounded-lg bg-muted', className)}>
      <pre
        aria-label={label}
        tabIndex={0}
        className={cn(
          'overflow-auto p-3 font-mono text-xs leading-[18px] text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring',
          maxHeight,
          wrap ? 'break-words whitespace-pre-wrap' : 'whitespace-pre',
        )}
      >
        {text}
      </pre>
      <div className="absolute top-1.5 right-1.5 opacity-0 transition-opacity duration-100 group-hover/mono:opacity-100 focus-within:opacity-100 [@media(hover:none)]:opacity-100">
        <CopyButton value={text} label={label ? `Copy ${label.toLowerCase()}` : 'Copy'} />
      </div>
    </div>
  );
}

export function SectionTitle({ children, actions, className, id }: { children: React.ReactNode; actions?: React.ReactNode; className?: string; id?: string }) {
  return (
    <div className={cn('flex min-h-7 items-center justify-between gap-3', className)}>
      <h2 id={id} className="text-md font-semibold">
        {children}
      </h2>
      {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
    </div>
  );
}

/** Property rows: 32px, label in a 96px column. */
export function PropertyList({ children, className, labelWidth = 'w-24' }: { children: React.ReactNode; className?: string; labelWidth?: string }) {
  return (
    <dl className={cn('flex flex-col', className)} data-label-width={labelWidth}>
      {children}
    </dl>
  );
}

export function Property({ label, children, mono, className }: { label: string; children: React.ReactNode; mono?: boolean; className?: string }) {
  return (
    <div className={cn('flex min-h-8 items-center gap-3 py-1', className)}>
      <dt className="w-24 shrink-0 text-xs text-muted-foreground">{label}</dt>
      <dd className={cn('flex min-w-0 flex-1 flex-wrap items-center gap-1.5 text-sm', mono && 'font-mono text-xs')}>{children ?? <None />}</dd>
    </div>
  );
}

/** An external link that says where it goes (a button that leads to GitHub says so). */
export function ExternalAnchor({ href, children, className }: { href: string; children: React.ReactNode; className?: string }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className={cn('inline-flex items-center gap-1 text-primary-text underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring', className)}
    >
      {children}
      <ExternalLink className="size-3" strokeWidth={1.5} aria-hidden />
      <span className="sr-only">(opens in a new tab)</span>
    </a>
  );
}

/** Text link inside content. */
export function TextLink({ to, children, className }: { to: string; children: React.ReactNode; className?: string }) {
  return (
    <Link to={to} className={cn('text-primary-text underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring', className)}>
      {children}
    </Link>
  );
}
