// Duration distribution of the listed traces: one bar per bucket on a
// log-like scale, the share of failed runs (root span error) in the danger
// tone, p50 / p95.
// A bar is a toggle that filters the list to that duration range.
import { cn } from '@/lib/cn';
import { count, duration } from '@/lib/format';
import { durationHistogram, goDuration, percentile, type DurationBucket } from '@/lib/trace-analysis';
import type { TraceSummary } from '@/types/api';

function bucketLabel(b: DurationBucket): string {
  if (b.max === undefined) return `${duration(b.min)} or more`;
  if (b.min === 0) return `under ${duration(b.max)}`;
  return `${duration(b.min)} to ${duration(b.max)}`;
}

export interface DurationRange {
  min?: string;
  max?: string;
}

export function DurationHistogram({ traces, range, onRange }: { traces: TraceSummary[]; range: DurationRange; onRange: (r: DurationRange) => void }) {
  const finished = traces.filter((t) => !t.running);
  const buckets = durationHistogram(finished.map((t) => ({ duration_ms: t.duration_ms, errors: t.root?.status === 'error' ? 1 : 0 })));
  if (!buckets.length) return null;
  const peak = Math.max(...buckets.map((b) => b.count));
  const values = finished.map((t) => t.duration_ms);
  const p50 = percentile(values, 50);
  const p95 = percentile(values, 95);
  const active = (b: DurationBucket) => range.min === (b.min ? goDuration(b.min) : undefined) && range.max === (b.max !== undefined ? goDuration(b.max) : undefined) && !!(range.min || range.max);
  return (
    <div className="flex flex-col gap-1.5 border-b border-border px-page py-3" data-gf="duration-histogram">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h2 className="text-xs font-medium text-muted-foreground" id="duration-histogram-title">
          Duration of {count(finished.length)} finished traces
        </h2>
        <p className="text-xs text-muted-foreground tabular-nums">
          p50 {duration(p50) ?? '–'} · p95 {duration(p95) ?? '–'}
        </p>
      </div>
      <div role="group" aria-labelledby="duration-histogram-title" className="flex h-16 items-end gap-0.5 sm:gap-1">
        {buckets.map((b) => {
          const on = active(b);
          const h = b.count ? Math.max(6, (b.count / peak) * 100) : 0;
          const errH = b.count ? (b.errors / b.count) * 100 : 0;
          return (
            <button
              key={b.min}
              type="button"
              aria-pressed={on}
              aria-label={`${bucketLabel(b)}: ${b.count} traces${b.errors ? `, ${b.errors} failed` : ''}. ${on ? 'Showing only these; press to show all' : 'Show only these'}`}
              title={`${bucketLabel(b)}: ${b.count} traces${b.errors ? `, ${b.errors} failed` : ''}`}
              onClick={() => onRange(on ? {} : { min: b.min ? goDuration(b.min) : undefined, max: b.max !== undefined ? goDuration(b.max) : undefined })}
              className={cn(
                'group relative flex h-full min-w-0 flex-1 items-end rounded-sm outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring',
                on && 'bg-accent ring-1 ring-ring',
              )}
            >
              <span className={cn('relative flex w-full flex-col justify-end overflow-hidden rounded-sm bg-neutral/60 group-hover:bg-neutral', on && 'bg-primary group-hover:bg-primary')} style={{ height: `${h}%` }}>
                {errH ? <span className="w-full bg-danger" style={{ height: `${errH}%` }} /> : null}
              </span>
            </button>
          );
        })}
      </div>
      <div className="flex gap-0.5 sm:gap-1" aria-hidden>
        {buckets.map((b, i) => (
          <span key={b.min} className={cn('min-w-0 flex-1 truncate text-2xs text-muted-foreground tabular-nums', i % 2 === 1 && 'max-sm:invisible')}>
            {b.min === 0 ? '0' : duration(b.min)}
          </span>
        ))}
      </div>
    </div>
  );
}
