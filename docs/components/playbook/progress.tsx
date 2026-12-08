'use client';

import { useCallback, useSyncExternalStore } from 'react';
import { Check, RotateCcw } from 'lucide-react';
import { cn } from '@/lib/cn';
import { STAGES, stageId } from './stages';

/* ───────────── Stages marked done, kept in this browser only ───────────── */

const KEY = 'goflow:factory-playbook:done';
const EVENT = 'goflow-playbook-progress';

function read(): string {
  try {
    return window.localStorage.getItem(KEY) ?? '';
  } catch {
    return '';
  }
}

function write(done: Set<number>) {
  try {
    window.localStorage.setItem(KEY, [...done].sort((a, b) => a - b).join(','));
  } catch {
    // Storage blocked: progress just isn't remembered.
  }
  window.dispatchEvent(new Event(EVENT));
}

function subscribe(onChange: () => void) {
  window.addEventListener(EVENT, onChange);
  window.addEventListener('storage', onChange);
  return () => {
    window.removeEventListener(EVENT, onChange);
    window.removeEventListener('storage', onChange);
  };
}

function useDone() {
  const raw = useSyncExternalStore(subscribe, read, () => '');
  const done = new Set(raw.split(',').filter(Boolean).map(Number));
  const toggle = useCallback((n: number) => {
    const next = new Set(read().split(',').filter(Boolean).map(Number));
    if (next.has(n)) next.delete(n);
    else next.add(n);
    write(next);
  }, []);
  const reset = useCallback(() => write(new Set()), []);
  return { done, toggle, reset };
}

/* ───────────────────────────── Shared pieces ───────────────────────────── */

function Meter({ done, current, label }: { done: Set<number>; current?: number; label: string }) {
  return (
    <div
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={STAGES.length}
      aria-valuenow={done.size}
      aria-valuetext={`${done.size} of ${STAGES.length} stages done`}
      className="flex gap-1"
    >
      {STAGES.map((s) => (
        <span
          key={s.n}
          className={cn(
            'h-1.5 flex-1 rounded-full transition-colors',
            done.has(s.n) ? 'bg-flow' : s.n === current ? 'bg-fd-primary/45' : 'bg-fd-border',
          )}
        />
      ))}
    </div>
  );
}

/* ───────────────────────── Overview of all stages ───────────────────────── */

/** Every stage as a link, with the reader's progress through them. */
export function PlaybookProgress() {
  const { done, toggle, reset } = useDone();
  return (
    <nav aria-label="Playbook stages" className="not-prose my-6 overflow-hidden rounded-2xl border bg-fd-card text-fd-card-foreground">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b px-4 py-3">
        <div className="min-w-0 flex-1">
          <p className="text-sm font-semibold tracking-tight">Nine stages, each one complete on its own</p>
          <p className="mt-0.5 text-xs text-fd-muted-foreground">
            {done.size === 0
              ? 'Mark a stage done when its exit criteria hold. Progress stays in this browser.'
              : `${done.size} of ${STAGES.length} stages done`}
          </p>
        </div>
        {done.size > 0 && (
          <button
            type="button"
            onClick={reset}
            className="inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs text-fd-muted-foreground transition-colors hover:bg-fd-accent hover:text-fd-accent-foreground"
          >
            <RotateCcw aria-hidden className="size-3" />
            Reset
          </button>
        )}
        <div className="w-full">
          <Meter done={done} label="Stages done" />
        </div>
      </div>
      <ol className="grid gap-px bg-fd-border sm:grid-cols-3">
        {STAGES.map((s) => {
          const isDone = done.has(s.n);
          return (
            <li key={s.n} className="group relative flex items-start gap-3 bg-fd-card px-4 py-3 transition-colors hover:bg-fd-accent/50">
              <span
                aria-hidden
                className={cn(
                  'mt-0.5 grid size-6 shrink-0 place-items-center rounded-full border font-mono text-[11px] font-medium',
                  isDone ? 'border-transparent bg-flow text-white' : 'bg-fd-background text-fd-muted-foreground',
                )}
              >
                {isDone ? <Check className="size-3.5" strokeWidth={3} /> : s.n}
              </span>
              <span className="min-w-0">
                <a href={`#${stageId(s.n)}`} className="block text-sm font-medium leading-snug after:absolute after:inset-0 focus-visible:outline-none">
                  <span className="sr-only">Stage {s.n}: </span>
                  {s.title}
                  {isDone && <span className="sr-only"> (done)</span>}
                </a>
                <span className="mt-0.5 block text-xs leading-snug text-fd-muted-foreground">{s.adds}</span>
              </span>
              <button
                type="button"
                onClick={() => toggle(s.n)}
                aria-pressed={isDone}
                aria-label={`Mark stage ${s.n} as done`}
                className={cn(
                  'relative z-10 ms-auto mt-0.5 grid size-5 shrink-0 place-items-center rounded border transition-colors',
                  isDone ? 'border-fd-primary/50 bg-fd-primary/15 text-fd-primary' : 'text-transparent hover:border-fd-primary/50 hover:text-fd-muted-foreground',
                )}
              >
                <Check aria-hidden className="size-3" strokeWidth={3} />
              </button>
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

/* ──────────────────────── Footer of one stage ──────────────────────── */

/** "Stage n of 8", the progress meter, and a toggle to mark the stage done. */
export function StageFooter({ stage }: { stage: number }) {
  const { done, toggle } = useDone();
  const isDone = done.has(stage);
  const next = STAGES.find((s) => s.n === stage + 1);
  return (
    <div className="not-prose mt-6 flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl border bg-fd-card/60 px-4 py-3">
      <div className="min-w-[10rem] flex-1">
        <p className="mb-1.5 font-mono text-[11px] uppercase tracking-wider text-fd-muted-foreground">
          Stage {stage} of {STAGES.length - 1}
        </p>
        <Meter done={done} current={stage} label={`Playbook progress at stage ${stage}`} />
      </div>
      <div className="flex items-center gap-2">
        {next && (
          <a
            href={`#${stageId(next.n)}`}
            className="rounded-md px-2 py-1.5 text-xs text-fd-muted-foreground transition-colors hover:text-fd-foreground"
          >
            Next: {next.title} ↓
          </a>
        )}
        <button
          type="button"
          onClick={() => toggle(stage)}
          aria-pressed={isDone}
          className={cn(
            'inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-xs font-medium transition-colors',
            isDone
              ? 'border-fd-primary/40 bg-fd-primary/10 text-fd-primary'
              : 'bg-fd-background hover:bg-fd-accent hover:text-fd-accent-foreground',
          )}
        >
          <Check aria-hidden className="size-3.5" strokeWidth={2.5} />
          {isDone ? 'Done' : 'Mark stage done'}
        </button>
      </div>
    </div>
  );
}

/** The stage number on the rail, filled once the stage is marked done. */
export function StageBadge({ stage }: { stage: number }) {
  const { done } = useDone();
  const isDone = done.has(stage);
  return (
    <span
      aria-hidden
      className={cn(
        'grid size-8 place-items-center rounded-full border font-mono text-sm font-semibold shadow-sm transition-colors',
        isDone ? 'border-transparent bg-flow text-white' : 'bg-fd-background text-fd-foreground',
      )}
    >
      {isDone ? <Check className="size-4" strokeWidth={3} /> : stage}
    </span>
  );
}
