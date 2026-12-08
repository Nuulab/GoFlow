import { ToggleGroup as TG } from 'radix-ui';
import * as React from 'react';
import { cn } from '@/lib/cn';

// Segmented control: 28px track in --muted with a 2px inset; selected item is --background with a hairline.
export function Segmented<T extends string>({
  value,
  onValueChange,
  items,
  label,
  className,
}: {
  value: T;
  onValueChange: (v: T) => void;
  items: { value: T; label: React.ReactNode; icon?: React.ReactNode; count?: number; title?: string }[];
  label: string;
  className?: string;
}) {
  return (
    <TG.Root
      type="single"
      value={value}
      onValueChange={(v) => v && onValueChange(v as T)}
      aria-label={label}
      className={cn('inline-flex h-7 shrink-0 items-center rounded-md bg-muted p-0.5', className)}
    >
      {items.map((it) => (
        <TG.Item
          key={it.value}
          value={it.value}
          title={it.title}
          className="inline-flex h-6 items-center gap-1.5 rounded-md border border-transparent px-2 text-sm font-medium whitespace-nowrap text-muted-foreground outline-none transition-colors duration-100 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-[state=on]:border-border data-[state=on]:bg-background data-[state=on]:text-foreground [&_svg]:size-3.5"
        >
          {it.icon}
          {it.label}
          {it.count !== undefined && it.count > 0 ? <span className="text-xs tabular-nums text-muted-foreground">{it.count > 99 ? '99+' : it.count}</span> : null}
        </TG.Item>
      ))}
    </TG.Root>
  );
}

/** Quick filter chips: multi-select toggles, 28px outline; active shows a check and --accent fill. */
export function FilterChips<T extends string>({
  value,
  onValueChange,
  items,
  label,
  className,
}: {
  value: T[];
  onValueChange: (v: T[]) => void;
  items: { value: T; label: React.ReactNode; icon?: React.ReactNode }[];
  label: string;
  className?: string;
}) {
  return (
    <TG.Root type="multiple" value={value} onValueChange={(v) => onValueChange(v as T[])} aria-label={label} className={cn('flex flex-wrap items-center gap-1', className)}>
      {items.map((it) => (
        <TG.Item
          key={it.value}
          value={it.value}
          className="group inline-flex h-7 items-center gap-1 rounded-lg border border-border bg-background px-2 text-sm whitespace-nowrap text-muted-foreground outline-none transition-colors duration-100 hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring data-[state=on]:bg-accent data-[state=on]:text-foreground [&_svg]:size-3.5"
        >
          <svg viewBox="0 0 24 24" aria-hidden className="hidden size-3 group-data-[state=on]:block" fill="none" stroke="currentColor" strokeWidth={2}>
            <path d="M5 12.5l4.5 4.5L19 7.5" />
          </svg>
          {it.icon}
          {it.label}
        </TG.Item>
      ))}
    </TG.Root>
  );
}
