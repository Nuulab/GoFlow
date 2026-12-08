'use client';

import { useEffect, useState } from 'react';
import { cn } from '@/lib/cn';

type Tone = 'muted' | 'info' | 'ok' | 'warn' | 'err' | 'text';
interface Line {
  at: string;
  tag: string;
  text: string;
  tone: Tone;
}

/** A scripted, looping trace of one request flowing through GoFlow. Purely illustrative. */
const SCRIPT: Line[] = [
  { at: '0ms', tag: 'workflow', text: 'refund-request started · run_8f2c', tone: 'info' },
  { at: '4ms', tag: 'agent', text: 'support-agent thinking…', tone: 'muted' },
  { at: '212ms', tag: 'gateway', text: 'anthropic/claude-sonnet-4-5 → 503, cooling 30s', tone: 'warn' },
  { at: '611ms', tag: 'gateway', text: 'fallback openai/gpt-4o → 200 · 389ms', tone: 'ok' },
  { at: '640ms', tag: 'tool', text: 'stripe.lookup_charge {"id":"ch_3Q…"}', tone: 'text' },
  { at: '1.1s', tag: 'agent', text: 'final_answer: eligible for full refund', tone: 'ok' },
  { at: '1.1s', tag: 'workflow', text: 'awaiting approval from ops@acme.dev', tone: 'info' },
  { at: '3m12s', tag: 'hook', text: 'approved via POST /api/workflows/hooks/…', tone: 'ok' },
  { at: '3m13s', tag: 'queue', text: 'send_email enqueued · priority 5', tone: 'text' },
  { at: '3m13s', tag: 'workflow', text: 'run completed · 4 steps · $0.0021', tone: 'ok' },
];

const toneClass: Record<Tone, string> = {
  muted: 'text-fd-muted-foreground',
  info: 'text-sky-500 dark:text-sky-400',
  ok: 'text-emerald-600 dark:text-emerald-400',
  warn: 'text-amber-600 dark:text-amber-400',
  err: 'text-rose-500',
  text: 'text-fd-foreground',
};

/** `solid` gives the card a near-opaque background, for when it sits over the 3D scene. */
export function LiveRun({ compact = false, solid = false }: { compact?: boolean; solid?: boolean }) {
  const [count, setCount] = useState(0);

  useEffect(() => {
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      setCount(SCRIPT.length);
      return;
    }
    const id = setInterval(() => setCount((c) => (c >= SCRIPT.length + 4 ? 0 : c + 1)), 650);
    return () => clearInterval(id);
  }, []);

  const visible = SCRIPT.slice(0, Math.min(count, SCRIPT.length));

  return (
    <div
      className={cn(
        'relative overflow-hidden rounded-2xl border shadow-[0_30px_80px_-40px_var(--glow)] backdrop-blur-xl',
        solid ? 'bg-white/95 shadow-[0_30px_80px_-30px_rgb(0_0_0/0.55)] dark:bg-zinc-950/92' : 'bg-fd-card/80',
      )}
    >
      <div className="flex items-center gap-2 border-b px-4 py-2.5">
        <span className="flex gap-1.5" aria-hidden>
          <span className="size-2.5 rounded-full bg-fd-muted-foreground/25" />
          <span className="size-2.5 rounded-full bg-fd-muted-foreground/25" />
          <span className="size-2.5 rounded-full bg-fd-muted-foreground/25" />
        </span>
        <span className="ml-2 font-mono text-xs text-fd-muted-foreground">goflow · trace</span>
        <span className="ml-auto flex items-center gap-1.5 font-mono text-[10px] uppercase tracking-wider text-emerald-600 dark:text-emerald-400">
          <span className="size-1.5 animate-pulse rounded-full bg-current" /> live
        </span>
      </div>
      <ol
        className={cn(
          'space-y-1.5 overflow-hidden p-4 font-mono leading-relaxed',
          compact ? 'h-[11.5rem] text-[11.5px]' : 'h-[19.5rem] text-[12.5px]',
        )}
        aria-label="Example trace"
      >
        {visible.map((l, i) => (
          <li key={i} className="animate-fade-up flex gap-3">
            <span className={cn('shrink-0 text-right text-fd-muted-foreground/60 tabular-nums', compact ? 'w-10' : 'w-12')}>{l.at}</span>
            <span className={cn('shrink-0 text-fd-muted-foreground', compact ? 'w-14' : 'w-16')}>{l.tag}</span>
            <span className={cn('min-w-0 truncate', toneClass[l.tone])}>{l.text}</span>
          </li>
        ))}
        {count <= SCRIPT.length && (
          <li className="flex gap-3" aria-hidden>
            <span className="w-12" />
            <span className="animate-blink inline-block h-4 w-2 bg-fd-primary/70" />
          </li>
        )}
      </ol>
    </div>
  );
}
