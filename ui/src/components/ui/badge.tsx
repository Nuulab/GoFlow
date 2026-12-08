import * as React from 'react';
import { cn } from '@/lib/cn';

/** Count badge: 18px, rounded-sm, muted. */
export function CountBadge({ value, tone, className, label }: { value: number; tone?: 'danger' | 'warn'; className?: string; label?: string }) {
  if (!value) return null;
  const text = value > 99 ? '99+' : String(value);
  return (
    <span
      aria-label={label}
      title={value > 99 ? String(value) : undefined}
      className={cn(
        'inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-sm px-1 text-xs tabular-nums',
        tone === 'danger' ? 'bg-danger-subtle text-danger-text' : tone === 'warn' ? 'bg-warn-subtle text-warn-text' : 'bg-muted text-muted-foreground',
        className,
      )}
    >
      {text}
    </span>
  );
}

/** Outline chip: 20px, border, no fill. */
export function Chip({ className, ...props }: React.ComponentProps<'span'>) {
  return (
    <span
      className={cn('inline-flex h-5 shrink-0 items-center gap-1 whitespace-nowrap rounded-sm border border-border px-1.5 text-xs text-muted-foreground [&_svg]:size-3', className)}
      {...props}
    />
  );
}
