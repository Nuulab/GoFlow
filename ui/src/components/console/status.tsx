// StatusIcon and StatusPill. Glyphs are drawn on
// lucide's 24-unit grid with stroke 1.5 so they sit beside lucide icons.
import {
  CircleAlert,
  CircleHelp,
  Clock,
  FlaskConical,
  GitFork,
  GitMerge,
  Hand,
  RotateCcw,
  Shield,
  ShieldAlert,
  type LucideIcon,
} from 'lucide-react';
import type { ReactNode } from 'react';
import { cn } from '@/lib/cn';
import { statusOf, toneSolid, tonePill, toneText, type Glyph, type MachineName, type Tone } from '@/status/status-map';

const lucideGlyph: Partial<Record<Glyph, LucideIcon>> = {
  hand: Hand,
  back: RotateCcw,
  merge: GitMerge,
  fork: GitFork,
  flask: FlaskConical,
  clock: Clock,
  unknown: CircleHelp,
  alert: CircleAlert,
  shield: Shield,
  'shield-alert': ShieldAlert,
};

function pieArc(fraction: number): string {
  // Wedge from 12 o'clock clockwise, radius 5 inside the 9-radius ring.
  const r = 5;
  const angle = fraction * 2 * Math.PI;
  const x = 12 + r * Math.sin(angle);
  const y = 12 - r * Math.cos(angle);
  const large = fraction > 0.5 ? 1 : 0;
  return `M12 12 L12 ${12 - r} A${r} ${r} 0 ${large} 1 ${x.toFixed(3)} ${y.toFixed(3)} Z`;
}

export interface StatusIconProps {
  glyph: Glyph;
  tone?: Tone;
  size?: 12 | 14 | 16 | 20;
  className?: string;
  /** When set, the icon is the only content and carries this accessible name. */
  label?: string;
}

export function StatusIcon({ glyph, tone = 'neutral', size = 14, className, label }: StatusIconProps) {
  const a11y = label ? { role: 'img' as const, 'aria-label': label } : { 'aria-hidden': true as const };
  const color = toneText[tone];
  if (glyph === 'none') return null;
  if (glyph === 'live') {
    return (
      <span
        {...a11y}
        data-gf="live-dot"
        className={cn('relative inline-flex shrink-0 items-center justify-center', className)}
        style={{ width: size, height: size }}
      >
        <span className={cn('absolute size-2 rounded-full animate-live', tone === 'success' ? 'bg-success' : 'bg-info')} />
        <span className={cn('relative size-2 rounded-full', tone === 'success' ? 'bg-success' : 'bg-info')} />
      </span>
    );
  }
  if (glyph === 'hatch') {
    return (
      <span
        {...a11y}
        className={cn('inline-block shrink-0 rounded-sm border border-border bg-muted hatch-fill', className)}
        style={{ width: size, height: size }}
      />
    );
  }
  const Lucide = lucideGlyph[glyph];
  if (Lucide) {
    return <Lucide {...a11y} size={size} strokeWidth={1.5} className={cn('shrink-0', color, className)} />;
  }
  return (
    <svg
      {...a11y}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.5}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={cn('shrink-0', color, className)}
    >
      {glyph === 'dashed' && <circle cx="12" cy="12" r="9" strokeDasharray="3.5 3" />}
      {glyph !== 'dashed' && glyph !== 'check' && glyph !== 'x' && <circle cx="12" cy="12" r="9" />}
      {glyph === 'dot' && <circle cx="12" cy="12" r="3" fill="currentColor" stroke="none" />}
      {glyph === 'pie-1' && <path d={pieArc(0.25)} fill="currentColor" stroke="none" />}
      {glyph === 'pie-2' && <path d={pieArc(0.5)} fill="currentColor" stroke="none" />}
      {glyph === 'pie-3' && <path d={pieArc(0.75)} fill="currentColor" stroke="none" />}
      {glyph === 'check' && (
        <>
          <circle cx="12" cy="12" r="9.75" fill="currentColor" stroke="none" />
          <path d="M8 12.5l2.75 2.75L16.25 9.5" stroke="var(--background)" strokeWidth={2} />
        </>
      )}
      {glyph === 'x' && (
        <>
          <circle cx="12" cy="12" r="9" />
          <path d="M9 9l6 6M15 9l-6 6" />
        </>
      )}
      {glyph === 'slash' && <path d="M5.6 18.4L18.4 5.6" />}
      {glyph === 'pause' && <path d="M10 9v6M14 9v6" />}
    </svg>
  );
}

export interface StatusPillProps {
  machine: MachineName;
  value: string | null | undefined;
  /** label: glyph and word (rows); pill: tinted badge (headers, cards); solid: the few loud cases. */
  variant?: 'label' | 'pill' | 'solid' | 'outline';
  dense?: boolean;
  /** Extra context after the label ("· attempt 2"). Never replaces the word. */
  suffix?: ReactNode;
  className?: string;
  /** Overrides the glyph with a spinner-free pending state for optimistic rows. */
  pending?: boolean;
}

export function StatusPill({ machine, value, variant = 'label', dense, suffix, className, pending }: StatusPillProps) {
  const s = statusOf(machine, value);
  const title = s.known ? undefined : `Value not recognised by this console: ${s.raw || 'empty'}`;
  if (variant === 'label') {
    return (
      <span
        data-gf="status-pill"
        data-status={s.raw}
        title={title}
        aria-busy={pending || undefined}
        className={cn('inline-flex min-w-0 items-center gap-1.5 align-middle whitespace-nowrap', className)}
      >
        <StatusIcon glyph={s.glyph} tone={s.tone} size={14} />
        <span className={cn(dense ? 'text-xs text-muted-foreground' : 'text-sm text-foreground', pending && 'text-muted-foreground')}>
          {s.label}
          {!s.known && s.raw ? <span className="ml-1 font-mono text-xs text-muted-foreground">({s.raw})</span> : null}
          {suffix ? <span className="text-muted-foreground"> {suffix}</span> : null}
        </span>
      </span>
    );
  }
  return (
    <span
      data-gf="status-pill"
      data-status={s.raw}
      title={title}
      className={cn(
        'inline-flex h-5 shrink-0 items-center gap-1 whitespace-nowrap rounded-sm px-1.5 text-xs font-medium',
        variant === 'pill' && tonePill[s.tone],
        variant === 'solid' && toneSolid[s.tone],
        variant === 'outline' && cn('border', toneText[s.tone], 'border-current'),
        className,
      )}
    >
      {variant !== 'solid' && <StatusIcon glyph={s.glyph} tone={s.tone} size={12} />}
      {s.label}
      {suffix ? <span className="font-normal"> {suffix}</span> : null}
    </span>
  );
}

/** A plain tone pill for values that are not states (counts, kinds, tiers). */
export function TonePill({ tone, children, className, icon }: { tone: Tone; children: ReactNode; className?: string; icon?: ReactNode }) {
  return (
    <span className={cn('inline-flex h-5 shrink-0 items-center gap-1 whitespace-nowrap rounded-sm px-1.5 text-xs font-medium', tonePill[tone], className)}>
      {icon}
      {children}
    </span>
  );
}
