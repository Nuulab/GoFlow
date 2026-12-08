import { cn } from '@/lib/cn';

/** The console's own 16px mark: a flow loop on the accent tile. Not a vendor logo. */
export function ConsoleMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 32 32" aria-hidden className={cn('size-4 shrink-0', className)}>
      <rect width="32" height="32" rx="7" fill="var(--primary)" />
      <path
        d="M9 11h8a4 4 0 0 1 0 8h-2m8 2h-8a4 4 0 0 1 0-8h2"
        fill="none"
        stroke="var(--primary-foreground)"
        strokeWidth="2.5"
        strokeLinecap="round"
      />
    </svg>
  );
}
